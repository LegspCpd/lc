package lc

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	initialWindow = 256 * 1024
	maxDataChunk  = 16 * 1024
	udpQueueSize  = 256
)

// ResetError reports an abnormal stream or session termination.
type ResetError struct {
	Reason string
}

func (e *ResetError) Error() string {
	if e.Reason == "" {
		return "lc: stream reset"
	}
	return "lc: stream reset: " + e.Reason
}

type streamKind uint8

const (
	streamTCP streamKind = iota
	streamUDP
	streamNativeUDP
)

type sessionHooks struct {
	onOpen          func(*Stream, []byte)
	onOpenUDP       func(*Stream)
	onOpenNativeUDP func(*Stream)
}

// Session multiplexes TCP streams and UDP associations over one LC-1 Conn.
type Session struct {
	conn       *Conn
	roleClient bool
	hooks      sessionHooks
	// telemetry is set by the server before the session starts and is
	// immutable afterwards. Client sessions and direct library users leave
	// it nil; stream relaying then takes the original uncounted path.
	telemetry *transportSession
	// nativeFragments is touched only by nativeReadLoop after start.
	nativeFragments *nativeDatagramReassembler
	mu              sync.Mutex
	streams         map[uint64]*Stream
	nextID          uint64
	closed          bool
	closeErr        error
	closedCh        chan struct{}
	pong            chan []byte // buffered liveness replies for the owning probe
	closeOnce       sync.Once
	wg              sync.WaitGroup // record reader and server-side stream handlers
}

func newSession(conn *Conn, isClient bool, hooks sessionHooks) *Session {
	return &Session{
		conn:       conn,
		roleClient: isClient,
		hooks:      hooks,
		streams:    make(map[uint64]*Stream),
		nextID:     1,
		closedCh:   make(chan struct{}),
		pong:       make(chan []byte, 1),
	}
}

func (s *Session) start() {
	if s.conn.native != nil {
		if s.conn.nativeFragmentSize != 0 {
			s.nativeFragments = newNativeDatagramReassembler()
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.nativeReadLoop()
		}()
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.readLoop()
	}()
}

// nativeReadLoop demultiplexes unreliable RFC 9221 datagrams by association
// id. A malformed or late datagram is dropped, never fatal to the reliable
// control session. ReceiveDatagram unblocks when the outer QUIC conn closes.
func (s *Session) nativeReadLoop() {
	for {
		raw, err := s.conn.native.ReceiveDatagram(context.Background())
		if err != nil {
			return
		}
		raw = s.acceptNativeDatagram(raw, time.Now())
		if raw == nil {
			continue
		}
		id, payload, decodeErr := decodeNativeDatagram(raw)
		if decodeErr != nil {
			continue
		}
		st := s.lookup(id)
		if st == nil || st.kind != streamNativeUDP {
			continue
		}
		st.deliverDatagram(payload)
	}
}

// acceptNativeDatagram optionally removes LC1P and reassembles LC1F before
// the ordinary LC1D association lookup. A peer with padding enabled still
// accepts plain LC1D/LC1F from a sender that has not opted in. Conversely,
// padding-disabled peers drop LC1P, so padded senders require an updated peer.
func (s *Session) acceptNativeDatagram(raw []byte, now time.Time) []byte {
	if len(raw) >= 4 && binary.BigEndian.Uint32(raw[:4]) == nativeDatagramPaddingMagic {
		if !s.conn.nativeDatagramPadding {
			return nil
		}
		inner, err := unpadNativeDatagram(raw)
		if err != nil {
			return nil
		}
		raw = inner
	}
	if len(raw) >= 4 {
		magic := binary.BigEndian.Uint32(raw[:4])
		if magic == nativeDatagramParityMagic && !s.conn.nativeDatagramFEC {
			return nil
		}
		if magic == nativeDatagramFragmentMagic || magic == nativeDatagramParityMagic {
			if s.nativeFragments == nil {
				return nil
			}
			raw = s.nativeFragments.add(raw, now)
		}
	}
	return raw
}

// wait blocks until the record reader and every stream hook have returned.
// Callers that own the outer transport use it to keep that transport alive
// until no handler can still write to it. It must only be called after Closed.
func (s *Session) wait() { s.wg.Wait() }

// Closed is closed when the session terminates.
func (s *Session) Closed() <-chan struct{} { return s.closedCh }

// Err returns the terminal session error, if any.
func (s *Session) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeErr
}

func (s *Session) readLoop() {
	for {
		f, err := s.conn.ReadFrame()
		if err != nil {
			s.fail(err)
			return
		}
		if err := s.handleFrame(f); err != nil {
			s.fail(err)
			return
		}
	}
}

func (s *Session) handleFrame(f Frame) error {
	switch f.Type {
	case FrameChaff:
		if f.Flags != 0 || f.StreamID != 0 {
			return errors.New("lc: malformed CHAFF frame")
		}
		// Authenticated cover traffic has no effect on streams or flow credit.
		return nil
	case FramePing:
		// Only the relay answers liveness challenges, and only after the
		// session has completed its mutually authenticated handshake and any
		// admission policy. This is deliberately session-level, not a carrier
		// reachability shortcut.
		if s.roleClient || f.Flags != 0 || f.StreamID != 0 || len(f.Payload) != probeNonceSize {
			return errors.New("lc: malformed or unexpected PING frame")
		}
		return s.conn.WriteFrame(FramePong, 0, f.Payload)
	case FramePong:
		if !s.roleClient || f.Flags != 0 || f.StreamID != 0 || len(f.Payload) != probeNonceSize {
			return errors.New("lc: malformed or unexpected PONG frame")
		}
		select {
		case s.pong <- append([]byte(nil), f.Payload...):
		default:
			// Only the owning probe consumes replies. Never let an unsolicited
			// frame grow memory or block the authenticated record reader.
		}
		return nil
	case FrameOpen:
		if s.roleClient || s.hooks.onOpen == nil {
			return errors.New("lc: unexpected OPEN frame")
		}
		if f.StreamID == 0 || f.StreamID%2 == 0 {
			return errors.New("lc: invalid client stream id")
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return errors.New("lc: session is closed")
		}
		if _, exists := s.streams[f.StreamID]; exists {
			s.mu.Unlock()
			return errors.New("lc: duplicate stream id")
		}
		st := newStream(s, f.StreamID, streamTCP)
		s.streams[f.StreamID] = st
		hook := s.hooks.onOpen
		// Register while holding s.mu: fail marks the session closed under the
		// same lock, so no Add can race with wait after Closed is observed.
		s.wg.Add(1)
		s.mu.Unlock()
		payload := append([]byte(nil), f.Payload...)
		go func() {
			defer s.wg.Done()
			hook(st, payload)
		}()
	case FrameOpenUDP:
		if s.roleClient || s.hooks.onOpenUDP == nil {
			return errors.New("lc: unexpected OPEN_UDP frame")
		}
		if f.StreamID == 0 || f.StreamID%2 == 0 {
			return errors.New("lc: invalid client stream id")
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return errors.New("lc: session is closed")
		}
		if _, exists := s.streams[f.StreamID]; exists {
			s.mu.Unlock()
			return errors.New("lc: duplicate stream id")
		}
		st := newStream(s, f.StreamID, streamUDP)
		s.streams[f.StreamID] = st
		hook := s.hooks.onOpenUDP
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			hook(st)
		}()
	case FrameOpenNativeUDP:
		if s.roleClient {
			return errors.New("lc: unexpected OPEN_NATIVE_UDP frame")
		}
		if f.StreamID == 0 || f.StreamID%2 == 0 {
			return errors.New("lc: invalid client stream id")
		}
		if s.hooks.onOpenNativeUDP == nil {
			// The peer may be newer than this relay or native datagrams may
			// have been disabled. Refuse only this unreliable association;
			// keep TCP streams and reliable UDP associations on the session.
			return s.conn.WriteFrame(FrameReset, f.StreamID, []byte("native QUIC datagrams disabled"))
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return errors.New("lc: session is closed")
		}
		if _, exists := s.streams[f.StreamID]; exists {
			s.mu.Unlock()
			return errors.New("lc: duplicate stream id")
		}
		st := newStream(s, f.StreamID, streamNativeUDP)
		s.streams[f.StreamID] = st
		hook := s.hooks.onOpenNativeUDP
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			hook(st)
		}()
	case FrameOpened:
		if !s.roleClient {
			return errors.New("lc: unexpected OPENED frame")
		}
		if st := s.lookup(f.StreamID); st != nil {
			st.confirmOpen()
		}
	case FrameData:
		if st := s.lookup(f.StreamID); st != nil {
			if st.kind != streamTCP {
				return errors.New("lc: DATA on a UDP stream")
			}
			if err := st.deliverData(f.Payload); err != nil {
				return err
			}
		}
	case FrameFin:
		if st := s.lookup(f.StreamID); st != nil {
			if st.kind != streamTCP {
				return errors.New("lc: FIN on a UDP stream")
			}
			if err := st.markPeerFin(); err != nil {
				return err
			}
		}
	case FrameWindowUpdate:
		if len(f.Payload) != 4 {
			return errors.New("lc: malformed WINDOW_UPDATE")
		}
		n := binary.BigEndian.Uint32(f.Payload)
		if n == 0 {
			return errors.New("lc: zero WINDOW_UPDATE")
		}
		if st := s.lookup(f.StreamID); st != nil {
			if err := st.applyCredit(n); err != nil {
				return err
			}
		}
	case FrameReset:
		reason := string(f.Payload)
		if len(reason) > 256 {
			reason = reason[:256]
		}
		if st := s.lookup(f.StreamID); st != nil {
			st.peerReset(reason)
			s.remove(f.StreamID)
		}
	case FrameUDP:
		if st := s.lookup(f.StreamID); st != nil {
			if st.kind != streamUDP {
				return errors.New("lc: UDP on a TCP stream")
			}
			st.deliverDatagram(f.Payload)
		}
	default:
		return fmt.Errorf("lc: unexpected frame type %d", f.Type)
	}
	return nil
}

func (s *Session) lookup(id uint64) *Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	return s.streams[id]
}

func (s *Session) remove(id uint64) {
	s.mu.Lock()
	delete(s.streams, id)
	s.mu.Unlock()
}

func (s *Session) fail(err error) {
	if err == nil {
		err = errors.New("lc: session terminated")
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		s.closeErr = err
		all := make([]*Stream, 0, len(s.streams))
		for _, st := range s.streams {
			all = append(all, st)
		}
		s.mu.Unlock()
		// Closing the outer transport first unblocks any concurrent record write.
		_ = s.conn.Close()
		for _, st := range all {
			st.peerReset(err.Error())
		}
		close(s.closedCh)
	})
}

// Close terminates this session and all of its streams.
func (s *Session) Close() error {
	s.fail(errors.New("lc: session closed locally"))
	return nil
}

func (s *Session) openStream(ctx context.Context, typ FrameType, payload []byte, kind streamKind) (*Stream, error) {
	if !s.roleClient {
		return nil, errors.New("lc: server cannot initiate proxy streams")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.closed {
		err := s.closeErr
		s.mu.Unlock()
		return nil, err
	}
	if s.nextID > ^uint64(0)-2 {
		s.mu.Unlock()
		return nil, errors.New("lc: stream id space exhausted")
	}
	id := s.nextID
	s.nextID += 2
	st := newStream(s, id, kind)
	s.streams[id] = st
	s.mu.Unlock()
	if err := s.conn.WriteFrame(typ, id, payload); err != nil {
		s.fail(err)
		return nil, err
	}
	select {
	case err := <-st.opened:
		if err != nil {
			s.remove(id)
			return nil, err
		}
		return st, nil
	case <-ctx.Done():
		_ = st.closeWith("open timeout", true)
		return nil, ctx.Err()
	case <-s.closedCh:
		s.remove(id)
		return nil, s.Err()
	}
}

// OpenTCP requests a TCP tunnel to target (host:port) and waits for the relay
// to confirm that its upstream dial succeeded.
func (s *Session) OpenTCP(ctx context.Context, target string) (*Stream, error) {
	payload, err := encodeTarget(target)
	if err != nil {
		return nil, err
	}
	return s.openStream(ctx, FrameOpen, payload, streamTCP)
}

// OpenUDP opens a best-effort datagram association.
func (s *Session) OpenUDP(ctx context.Context) (*Stream, error) {
	return s.openStream(ctx, FrameOpenUDP, nil, streamUDP)
}

// OpenNativeUDP opens a SOCKS5-style UDP association whose data uses
// unreliable RFC 9221 QUIC datagrams. It requires an opted-in QUIC session;
// control messages remain on the reliable LC-1 stream. There is no silent
// fallback to reliable UDP records: both peers must enable the feature.
func (s *Session) OpenNativeUDP(ctx context.Context) (*Stream, error) {
	if s.conn.native == nil {
		return nil, errors.New("lc: native QUIC datagrams are not enabled on this session")
	}
	return s.openStream(ctx, FrameOpenNativeUDP, nil, streamNativeUDP)
}

// Stream is one multiplexed, flow-controlled byte stream or UDP association.
// It implements io.ReadWriteCloser, with CloseWrite for TCP half-closing.
type Stream struct {
	sess *Session
	id   uint64
	kind streamKind

	mu          sync.Mutex
	cond        *sync.Cond
	writePathMu sync.Mutex
	recvBuf     bytes.Buffer
	recvCredit  int
	sendCredit  int
	recvEOF     bool
	sentFin     bool
	terminal    bool
	peerGone    bool
	resetErr    error

	opened    chan error
	openOnce  sync.Once
	done      chan struct{}
	doneOnce  sync.Once
	closeOnce sync.Once
	udpIn     chan []byte
}

func newStream(sess *Session, id uint64, kind streamKind) *Stream {
	st := &Stream{
		sess:       sess,
		id:         id,
		kind:       kind,
		recvCredit: initialWindow,
		sendCredit: initialWindow,
		opened:     make(chan error, 1),
		done:       make(chan struct{}),
		udpIn:      make(chan []byte, udpQueueSize),
	}
	st.cond = sync.NewCond(&st.mu)
	return st
}

func (s *Stream) openResult(err error) {
	s.openOnce.Do(func() {
		s.opened <- err
	})
}

func (s *Stream) confirmOpen() bool {
	s.mu.Lock()
	alive := !s.terminal && s.resetErr == nil
	s.mu.Unlock()
	if !alive {
		return false
	}
	if !s.sess.roleClient {
		// The server confirms an OPEN only after binding or dialing the
		// upstream succeeded. The client's openStream waits for this frame.
		if err := s.sess.conn.WriteFrame(FrameOpened, s.id, nil); err != nil {
			s.sess.fail(err)
			return false
		}
	}
	s.openResult(nil)
	return true
}

func (s *Stream) closeDone() {
	s.doneOnce.Do(func() { close(s.done) })
}

// Done is closed on reset or final close. UDP relays select on it.
func (s *Stream) Done() <-chan struct{} { return s.done }

// Datagrams yields source-address-prefixed datagrams received for a UDP stream.
func (s *Stream) Datagrams() <-chan []byte { return s.udpIn }

// ID returns the multiplexed stream identifier (diagnostics and tests).
func (s *Stream) ID() uint64 { return s.id }

func (s *Stream) deliverData(payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminal || s.resetErr != nil {
		return nil
	}
	if s.recvEOF {
		return errors.New("lc: DATA received after FIN")
	}
	if len(payload) > s.recvCredit {
		return errors.New("lc: peer exceeded the flow-control window")
	}
	s.recvCredit -= len(payload)
	_, _ = s.recvBuf.Write(payload)
	s.cond.Broadcast()
	return nil
}

func (s *Stream) markPeerFin() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminal || s.resetErr != nil {
		return nil
	}
	if s.recvEOF {
		return errors.New("lc: duplicate FIN")
	}
	s.recvEOF = true
	s.cond.Broadcast()
	return nil
}

func (s *Stream) applyCredit(n uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminal || s.resetErr != nil {
		return nil
	}
	if int64(s.sendCredit)+int64(n) > int64(initialWindow) {
		return errors.New("lc: flow-control credit overflow")
	}
	s.sendCredit += int(n)
	s.cond.Broadcast()
	return nil
}

func (s *Stream) deliverDatagram(payload []byte) {
	copyOf := append([]byte(nil), payload...)
	s.mu.Lock()
	alive := !s.terminal && s.resetErr == nil
	s.mu.Unlock()
	if !alive {
		return
	}
	select {
	case s.udpIn <- copyOf:
	default:
		// UDP is lossy. Dropping under pressure keeps the multiplexed session
		// responsive for other streams and mirrors a congested UDP path.
	}
}

// writeNativeDatagram sends one unreliable association datagram. sent=false,
// err=nil means the payload exceeded the current QUIC packet allowance and
// was dropped without affecting the association.
func (s *Stream) writeNativeDatagram(payload []byte) (bool, error) {
	if s.kind != streamNativeUDP {
		return false, errors.New("lc: native datagram write on a non-native stream")
	}
	s.mu.Lock()
	alive := !s.terminal && s.resetErr == nil
	s.mu.Unlock()
	if !alive {
		return false, net.ErrClosed
	}
	return s.sess.conn.writeNativeDatagram(s.id, payload)
}

// Read consumes received TCP bytes and returns flow-control credit only for
// bytes actually delivered to the caller.
func (s *Stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	for s.recvBuf.Len() == 0 && !s.recvEOF && s.resetErr == nil && !s.terminal {
		s.cond.Wait()
	}
	if s.resetErr != nil {
		err := s.resetErr
		s.mu.Unlock()
		return 0, err
	}
	if s.terminal {
		s.mu.Unlock()
		return 0, net.ErrClosed
	}
	if s.recvBuf.Len() == 0 {
		s.mu.Unlock()
		return 0, io.EOF
	}
	n, _ := s.recvBuf.Read(p)
	s.recvCredit += n
	s.mu.Unlock()
	if n > 0 {
		var update [4]byte
		binary.BigEndian.PutUint32(update[:], uint32(n))
		if err := s.sess.conn.WriteFrame(FrameWindowUpdate, s.id, update[:]); err != nil {
			s.sess.fail(err)
			return n, nil
		}
	}
	return n, nil
}

// Write copies p into authenticated DATA frames while respecting the peer's
// 256 KiB initial credit window. Large writes are split into 16 KiB chunks.
func (s *Stream) Write(p []byte) (int, error) {
	if s.kind != streamTCP {
		return 0, errors.New("lc: Write is only valid for TCP streams")
	}
	s.writePathMu.Lock()
	defer s.writePathMu.Unlock()
	written := 0
	for len(p) > 0 {
		s.mu.Lock()
		for s.sendCredit <= 0 && !s.terminal && !s.sentFin && s.resetErr == nil {
			s.cond.Wait()
		}
		if s.resetErr != nil {
			err := s.resetErr
			s.mu.Unlock()
			return written, err
		}
		if s.sentFin {
			s.mu.Unlock()
			return written, io.ErrClosedPipe
		}
		if s.terminal {
			s.mu.Unlock()
			return written, net.ErrClosed
		}
		n := len(p)
		if n > maxDataChunk {
			n = maxDataChunk
		}
		if n > s.sendCredit {
			n = s.sendCredit
		}
		s.sendCredit -= n
		s.mu.Unlock()
		if err := s.sess.conn.WriteFrame(FrameData, s.id, p[:n]); err != nil {
			s.sess.fail(err)
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

// CloseWrite half-closes the sending direction. Reads remain available.
func (s *Stream) CloseWrite() error {
	if s.kind != streamTCP {
		return nil
	}
	s.writePathMu.Lock()
	defer s.writePathMu.Unlock()
	s.mu.Lock()
	if s.sentFin || s.terminal || s.resetErr != nil {
		s.mu.Unlock()
		return nil
	}
	s.sentFin = true
	s.mu.Unlock()
	if err := s.sess.conn.WriteFrame(FrameFin, s.id, nil); err != nil {
		s.sess.fail(err)
		return err
	}
	return nil
}

func (s *Stream) peerReset(reason string) {
	s.mu.Lock()
	if s.resetErr == nil {
		s.resetErr = &ResetError{Reason: reason}
	}
	s.terminal = true
	s.peerGone = true
	s.cond.Broadcast()
	err := s.resetErr
	s.mu.Unlock()
	s.openResult(err)
	s.closeDone()
}

func (s *Stream) closeWith(reason string, force bool) error {
	var result error
	s.closeOnce.Do(func() {
		s.mu.Lock()
		normal := s.sentFin && s.recvEOF
		peerGone := s.peerGone
		s.terminal = true
		s.cond.Broadcast()
		s.mu.Unlock()
		err := error(net.ErrClosed)
		if force {
			err = &ResetError{Reason: reason}
		}
		s.openResult(err)
		s.closeDone()
		if !peerGone && (force || !normal) {
			if len(reason) > 256 {
				reason = reason[:256]
			}
			if wErr := s.sess.conn.WriteFrame(FrameReset, s.id, []byte(reason)); wErr != nil && force {
				result = wErr
			}
		}
		s.sess.remove(s.id)
	})
	return result
}

// Reset aborts both directions and asks the peer to discard the stream.
func (s *Stream) Reset(reason string) error {
	if reason == "" {
		reason = "reset"
	}
	return s.closeWith(reason, true)
}

// Close is idempotent. A graceful Close emits no RESET when both FINs have
// crossed; aborting an unfinished stream sends RESET.
func (s *Stream) Close() error {
	return s.closeWith("closed", false)
}
