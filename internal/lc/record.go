package lc

import (
	"crypto/cipher"
	cryptorand "crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// FrameType identifies a multiplexed LC-1 frame carried inside a record.
type FrameType uint8

const (
	FrameOpen         FrameType = 1
	FrameData         FrameType = 2
	FrameFin          FrameType = 3
	FrameReset        FrameType = 4
	FrameWindowUpdate FrameType = 5
	FrameUDP          FrameType = 6
	FrameOpened       FrameType = 7
	FrameOpenUDP      FrameType = 8
	// FrameChaff is an authenticated, ignored cover record emitted by the
	// idle-cover loop when idle_cover_ms is enabled for this connection's
	// outgoing direction. Older peers reject this extension instead of
	// silently ignoring it.
	FrameChaff FrameType = 9
	// FramePing and FramePong are the authenticated liveness extension used
	// by ProbeHandshake. They are never interleaved with stream data: their
	// stream id is zero and their payload is a fixed-size probe nonce.
	FramePing FrameType = 10
	FramePong FrameType = 11
	// FrameOpenNativeUDP opens a SOCKS5 UDP association whose payload uses
	// RFC 9221 QUIC datagrams rather than LC-1 FrameUDP records. The reliable
	// OPEN/RESET exchange still provides association identity and lifecycle.
	FrameOpenNativeUDP FrameType = 12
)

const (
	frameHeaderSize = 16
	recordPrefix    = 4
	gcmTagSize      = 16
	paddingBucket   = 256
	maxFramePayload = 64 * 1024
	maxRecordPlain  = ((frameHeaderSize + maxFramePayload + paddingBucket - 1) / paddingBucket) * paddingBucket
)

var (
	errConnClosed     = errors.New("lc: connection closed")
	clientRecordLabel = []byte("LC1 record c2s\x00")
	serverRecordLabel = []byte("LC1 record s2c\x00")
)

// Frame is the decoded, authenticated form of one record.
type Frame struct {
	Type     FrameType
	Flags    uint8
	StreamID uint64
	Payload  []byte
}

// Conn is the encrypted LC-1 record layer. One goroutine writes at a time;
// a single reader consumes records in order. Any authentication or framing
// failure is fatal to the session.
type Conn struct {
	rw io.ReadWriteCloser
	// native is non-nil only when both the outer carrier and local policy
	// enable native QUIC datagrams on this authenticated connection.
	native nativeDatagramTransport
	// nativeFragmentSize is an opt-in maximum LC1F wire size; zero preserves
	// unfragmented LC1D datagrams.
	nativeFragmentSize int
	// nativeFragmentRedundancy is the number of extra LC1F copies per fragment.
	// It is read-only after construction and only applies when fragmenting.
	nativeFragmentRedundancy int
	// nativeDatagramFEC appends one LC1E XOR parity frame to each fragmented
	// outbound message. Inbound parity is accepted only when enabled.
	nativeDatagramFEC bool
	// nativeDatagramPadding wraps each outbound LC1D/LC1F in a fixed-length
	// or LC1E frame in a fixed-length LC1P envelope of nativeFragmentSize
	// bytes. Inbound LC1P is accepted
	// only when this is enabled; ordinary LC1D/LC1F remain accepted.
	nativeDatagramPadding bool
	// nativeDatagramJitter is the optional inclusive upper bound for a
	// per-message pre-send delay. The two hooks are nil in production and
	// let unit tests observe sampling and waiting without wall-clock sleeps.
	nativeDatagramJitter       time.Duration
	nativeDatagramJitterSample func(time.Duration) time.Duration
	nativeDatagramJitterWait   func(time.Duration) error
	// fragmentSeq assigns distinct message ids within this authenticated conn.
	fragmentSeq atomic.Uint64
	// clientID is set by the server after the inner handshake proves the
	// client's key. It is never taken from an unauthenticated outer request.
	clientID  string
	send      cipher.AEAD
	recv      cipher.AEAD
	sendLabel []byte
	recvLabel []byte
	sendSeq   uint64
	recvSeq   uint64
	// Scratch space lives on Conn because slice arguments passed through the
	// cipher.AEAD interface escape; per-call arrays would allocate each time.
	// The writer's fields are guarded by writeMu, the reader's by its single
	// documented reader goroutine.
	sendNonce [12]byte
	sendAAD   [32]byte
	recvNonce [12]byte
	recvAAD   [32]byte
	writeMu   sync.Mutex
	closeOnce sync.Once
	// paddingBlocks is the maximum number of extra 256-byte zero blocks added
	// at random to each record. Zero preserves the original wire sizes.
	paddingBlocks int
	// idleCover is zero when chaff is disabled. lastWrite lets chaff fill only
	// quiet periods; it is updated after every successfully written record.
	idleCover time.Duration
	// The following are read-only after construction. writeJitter delays real
	// records, coverBurst controls how many CHAFF records an idle event emits,
	// and openingPad emits authenticated CHAFF records before real traffic.
	// The payload length is random within [16, coverPayloadMax].
	writeJitter     time.Duration
	coverBurst      int
	coverPayloadMax int
	openingPad      int
	lastWrite       atomic.Int64
	done            chan struct{}
	coverWG         sync.WaitGroup
}

func newConn(rw io.ReadWriteCloser, send, recv cipher.AEAD, isClient bool) *Conn {
	return newConnWithShaping(rw, send, recv, isClient, TransportConfig{})
}

func newConnWithShaping(rw io.ReadWriteCloser, send, recv cipher.AEAD, isClient bool, tc TransportConfig) *Conn {
	c := &Conn{
		rw: rw, send: send, recv: recv, paddingBlocks: tc.PaddingBlocks,
		writeJitter: time.Duration(tc.JitterMS) * time.Millisecond,
		coverBurst:  tc.ChaffBurst, coverPayloadMax: 241, openingPad: tc.OpeningPadCount,
		done: make(chan struct{}),
	}
	if c.coverBurst < 1 {
		c.coverBurst = 1
	}
	if tc.TrafficProfile == TrafficBrowser {
		c.coverPayloadMax = MaxCoverPayload
	}
	if isClient {
		c.sendLabel, c.recvLabel = clientRecordLabel, serverRecordLabel
	} else {
		c.sendLabel, c.recvLabel = serverRecordLabel, clientRecordLabel
	}
	c.lastWrite.Store(time.Now().UnixNano())
	if tc.IdleCoverMS > 0 {
		c.idleCover = time.Duration(tc.IdleCoverMS) * time.Millisecond
		c.coverWG.Add(1)
		go c.idleCoverLoop()
	}
	return c
}

func paddedRecordSize(n int) int {
	if n <= 0 {
		return paddingBucket
	}
	return (n + paddingBucket - 1) / paddingBucket * paddingBucket
}

func validFrameType(t FrameType) bool {
	return t >= FrameOpen && t <= FrameOpenNativeUDP
}

// recordWritePool holds complete wire buffers. A frame is encrypted in place
// behind its four-byte length prefix and handed to the transport in one Write.
// The pool is dropped freely by the garbage collector under memory pressure.
var recordWritePool = sync.Pool{
	New: func() any {
		buf := make([]byte, recordPrefix+paddedRecordSize(frameHeaderSize+maxFramePayload)+gcmTagSize)
		// Store a pointer so the pool itself does not box a slice header on
		// every Put/Get (staticcheck SA6002).
		return &buf
	},
}

// randomPaddingBlocks returns a uniform value in [0, max] from the system CSPRNG.
func randomPaddingBlocks(max int) (int, error) {
	if max <= 0 {
		return 0, nil
	}
	rangeSize := max + 1
	// randomPaddingBlocks is only called with max <= MaxPaddingBlocks (64), so
	// one byte is sufficient. Reject the incomplete tail to avoid modulo bias.
	cutoff := 256 - 256%rangeSize
	var b [1]byte
	for {
		if _, err := cryptorand.Read(b[:]); err != nil {
			return 0, err
		}
		if int(b[0]) < cutoff {
			return int(b[0]) % rangeSize, nil
		}
	}
}

// WriteFrame serializes, pads and encrypts exactly one frame. Plaintext
// lengths are always padded to 256-byte buckets. A positive padding_blocks
// setting adds a random number of whole empty blocks, bounded so every record
// still fits the original LC-1 maximum ciphertext size.
func (c *Conn) WriteFrame(typ FrameType, id uint64, payload []byte) error {
	if !validFrameType(typ) {
		return fmt.Errorf("lc: unknown frame type %d", typ)
	}
	if len(payload) > maxFramePayload {
		return fmt.Errorf("lc: frame payload %d exceeds %d", len(payload), maxFramePayload)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if typ != FrameChaff && c.openingPad > 0 {
		// Emit opening padding only once. It uses authenticated CHAFF records
		// so the receiver authenticates their length and discards the bytes.
		count := c.openingPad
		c.openingPad = 0
		for i := 0; i < count; i++ {
			if err := c.writeWireFrameLocked(FrameChaff, 0, nil, true); err != nil {
				return err
			}
		}
	}
	if typ != FrameChaff {
		if err := c.waitWriteJitter(); err != nil {
			return err
		}
	}
	return c.writeWireFrameLocked(typ, id, payload, false)
}

func (c *Conn) waitWriteJitter() error {
	if c.writeJitter <= 0 {
		return nil
	}
	delay := randomDurationBelow(c.writeJitter + 1)
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-c.done:
		return errConnClosed
	}
}

// writeWireFrameLocked writes one encrypted record. The caller holds writeMu;
// opening is true only for synthetic records generated before the first real
// write, where a random authenticated payload length selects the record size.
func (c *Conn) writeWireFrameLocked(typ FrameType, id uint64, payload []byte, opening bool) error {
	if opening {
		maxLen := 16
		if c.coverPayloadMax > 16 {
			maxLen = c.coverPayloadMax
		}
		n, err := randomIntBelow(maxLen - 15)
		if err != nil {
			return fmt.Errorf("lc: opening padding length: %w", err)
		}
		payload = make([]byte, 16+n)
		if _, err = cryptorand.Read(payload); err != nil {
			return fmt.Errorf("lc: opening padding bytes: %w", err)
		}
		id = 0
	}
	if c.sendSeq == math.MaxUint64 {
		return errors.New("lc: send sequence exhausted")
	}
	basePlainLen := paddedRecordSize(frameHeaderSize + len(payload))
	extraLimit := c.paddingBlocks
	if headroom := (maxRecordPlain - basePlainLen) / paddingBucket; extraLimit > headroom {
		extraLimit = headroom
	}
	if extraLimit > MaxPaddingBlocks {
		extraLimit = MaxPaddingBlocks
	}
	extra, err := randomPaddingBlocks(extraLimit)
	if err != nil {
		return fmt.Errorf("lc: random record padding: %w", err)
	}
	plainLen := basePlainLen + extra*paddingBucket
	sealedLen := plainLen + gcmTagSize
	bufPtr := recordWritePool.Get().(*[]byte)
	defer recordWritePool.Put(bufPtr)
	buf := *bufPtr
	plain := buf[recordPrefix : recordPrefix+plainLen]
	plain[0] = byte(typ)
	plain[1] = 0 // flags
	plain[2], plain[3] = 0, 0
	binary.BigEndian.PutUint64(plain[4:12], id)
	binary.BigEndian.PutUint32(plain[12:16], uint32(len(payload)))
	copy(plain[frameHeaderSize:], payload)
	clear(plain[frameHeaderSize+len(payload):]) // reused buffers may contain old ciphertext

	prefix := buf[:recordPrefix]
	binary.BigEndian.PutUint32(prefix, uint32(sealedLen))
	labelLen := copy(c.sendAAD[:], c.sendLabel)
	copy(c.sendAAD[labelLen:], prefix)
	aad := c.sendAAD[:labelLen+recordPrefix]
	binary.BigEndian.PutUint64(c.sendNonce[4:], c.sendSeq)
	sealed := c.send.Seal(plain[:0], c.sendNonce[:], plain, aad)
	if len(sealed) != sealedLen {
		return errors.New("lc: unexpected sealed record length")
	}
	if err := writeAll(c.rw, buf[:recordPrefix+sealedLen]); err != nil {
		return fmt.Errorf("lc: write record: %w", err)
	}
	c.sendSeq++
	c.lastWrite.Store(time.Now().UnixNano())
	return nil
}

// idleCoverLoop sends one to coverBurst authenticated CHAFF frames after a
// randomized quiet period in [idleCover, 2*idleCover). Any real write
// postpones it. Chaff gives away no payload or stream state; it reduces the
// observability of completely idle intervals. A zero cover payload budget
// selects the bounded legacy behavior; browser mode raises that budget.
func (c *Conn) idleCoverLoop() {
	defer c.coverWG.Done()
	for {
		jittered := c.idleCover + randomDurationBelow(c.idleCover)
		timer := time.NewTimer(jittered)
		select {
		case <-c.done:
			timer.Stop()
			return
		case <-timer.C:
		}
		last := time.Unix(0, c.lastWrite.Load())
		if wait := c.idleCover - time.Since(last); wait > 0 {
			timer.Reset(wait)
			select {
			case <-c.done:
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		select {
		case <-c.done:
			return
		default:
		}
		burst := c.coverBurst
		if burst > 1 {
			n, err := randomIntBelow(burst)
			if err != nil {
				return
			}
			burst = 1 + n
		}
		for i := 0; i < burst; i++ {
			// Random payload bytes prevent a recognisable all-zero chaff body.
			n, err := randomIntBelow(c.coverPayloadMax - 15)
			if err != nil {
				return
			}
			payload := make([]byte, 16+n)
			if _, err := cryptorand.Read(payload); err != nil {
				return
			}
			if err := c.WriteFrame(FrameChaff, 0, payload); err != nil {
				return
			}
		}
	}
}

// randomIntBelow returns an unbiased value in [0, n) from the system CSPRNG.
func randomIntBelow(n int) (int, error) {
	if n <= 1 {
		return 0, nil
	}
	limit := uint64(n)
	cutoff := ^uint64(0) - (^uint64(0) % limit)
	var b [8]byte
	for {
		if _, err := cryptorand.Read(b[:]); err != nil {
			return 0, err
		}
		v := binary.BigEndian.Uint64(b[:])
		if v < cutoff {
			return int(v % limit), nil
		}
	}
}

// randomDurationBelow returns a pseudo-independent duration in [0, d) using
// the system CSPRNG. The timing distribution is not a cryptographic secret;
// using the CSPRNG merely avoids adding a second PRNG state to this package.
func randomDurationBelow(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	var b [8]byte
	if _, err := cryptorand.Read(b[:]); err != nil {
		return 0
	}
	return time.Duration(binary.BigEndian.Uint64(b[:]) % uint64(d))
}

// ReadFrame reads and authenticates the next record.
func (c *Conn) ReadFrame() (Frame, error) {
	var f Frame
	if c.recvSeq == math.MaxUint64 {
		return f, errors.New("lc: receive sequence exhausted")
	}
	var prefix [recordPrefix]byte
	if _, err := io.ReadFull(c.rw, prefix[:]); err != nil {
		return f, err
	}
	n := binary.BigEndian.Uint32(prefix[:])
	maxCipher := paddedRecordSize(frameHeaderSize+maxFramePayload) + gcmTagSize
	if n < frameHeaderSize+gcmTagSize || int(n) > maxCipher {
		return f, fmt.Errorf("lc: invalid record length %d", n)
	}
	sealed := make([]byte, int(n))
	if _, err := io.ReadFull(c.rw, sealed); err != nil {
		return f, err
	}
	labelLen := copy(c.recvAAD[:], c.recvLabel)
	copy(c.recvAAD[labelLen:], prefix[:])
	aad := c.recvAAD[:labelLen+recordPrefix]
	binary.BigEndian.PutUint64(c.recvNonce[4:], c.recvSeq)
	// Decrypt in place; the returned Frame owns this buffer through Payload.
	plain, err := c.recv.Open(sealed[:0], c.recvNonce[:], sealed, aad)
	if err != nil {
		return f, errors.New("lc: record authentication failed")
	}
	c.recvSeq++
	if len(plain) < frameHeaderSize || len(plain)%paddingBucket != 0 {
		return f, errors.New("lc: malformed plaintext record")
	}
	typ := FrameType(plain[0])
	if !validFrameType(typ) {
		return f, fmt.Errorf("lc: unknown frame type %d", typ)
	}
	if plain[2] != 0 || plain[3] != 0 {
		return f, errors.New("lc: nonzero reserved header bits")
	}
	payloadLen := binary.BigEndian.Uint32(plain[12:16])
	if payloadLen > maxFramePayload || int(payloadLen) > len(plain)-frameHeaderSize {
		return f, errors.New("lc: invalid payload length")
	}
	end := frameHeaderSize + int(payloadLen)
	for _, b := range plain[end:] {
		if b != 0 {
			return f, errors.New("lc: nonzero padding")
		}
	}
	return Frame{
		Type:     typ,
		Flags:    plain[1],
		StreamID: binary.BigEndian.Uint64(plain[4:12]),
		Payload:  plain[frameHeaderSize:end],
	}, nil
}

// Close closes the underlying outer stream and is safe to call repeatedly.
func (c *Conn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		close(c.done)
		err = c.rw.Close()
		c.coverWG.Wait()
	})
	return err
}
