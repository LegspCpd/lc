package lc

import (
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"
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
)

const (
	frameHeaderSize = 16
	recordPrefix    = 4
	gcmTagSize      = 16
	paddingBucket   = 256
	maxFramePayload = 64 * 1024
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
	rw        io.ReadWriteCloser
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
}

func newConn(rw io.ReadWriteCloser, send, recv cipher.AEAD, isClient bool) *Conn {
	c := &Conn{rw: rw, send: send, recv: recv}
	if isClient {
		c.sendLabel, c.recvLabel = clientRecordLabel, serverRecordLabel
	} else {
		c.sendLabel, c.recvLabel = serverRecordLabel, clientRecordLabel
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
	return t >= FrameOpen && t <= FrameOpenUDP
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

// WriteFrame serializes, pads and encrypts exactly one frame. Padding makes
// plaintext lengths before outer encryption multiples of 256 bytes.
func (c *Conn) WriteFrame(typ FrameType, id uint64, payload []byte) error {
	if !validFrameType(typ) {
		return fmt.Errorf("lc: unknown frame type %d", typ)
	}
	if len(payload) > maxFramePayload {
		return fmt.Errorf("lc: frame payload %d exceeds %d", len(payload), maxFramePayload)
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.sendSeq == math.MaxUint64 {
		return errors.New("lc: send sequence exhausted")
	}
	plainLen := paddedRecordSize(frameHeaderSize + len(payload))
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
	return nil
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
	c.closeOnce.Do(func() { err = c.rw.Close() })
	return err
}
