package lc

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	quic "github.com/quic-go/quic-go"
)

// QUIC transport constants. A QUIC connection carries exactly one lc session
// on one bidirectional stream; LC-1 still provides client identity, record
// encryption, muxing and optional shaping inside that stream. No 0-RTT data
// or application-level keepalives are enabled. RFC 9221 datagrams are an
// opt-in, unreliable transport for SOCKS5 UDP associations.
const (
	quicHandshakeTimeout = 10 * time.Second
	quicSessionIdleTime  = 120 * time.Second
	quicOpenStreamWait   = 10 * time.Second
)

const (
	quicNoError       quic.ApplicationErrorCode = 0
	quicRejectedError quic.ApplicationErrorCode = 1
)

func serverQUICConfig() *quic.Config {
	return &quic.Config{
		HandshakeIdleTimeout:  quicHandshakeTimeout,
		MaxIdleTimeout:        quicSessionIdleTime,
		MaxIncomingStreams:    1,
		MaxIncomingUniStreams: -1,
		// Advertise datagram support on the listener. Whether a particular
		// authenticated session may use it is still gated by its transport
		// configuration; the client advertises RFC 9221 only when opted in.
		EnableDatagrams: true,
	}
}

func clientQUICConfigWithDatagrams(enabled bool) *quic.Config {
	return &quic.Config{
		HandshakeIdleTimeout:  quicHandshakeTimeout,
		MaxIdleTimeout:        quicSessionIdleTime,
		MaxIncomingStreams:    -1,
		MaxIncomingUniStreams: -1,
		EnableDatagrams:       enabled,
	}
}

func clientQUICConfig() *quic.Config { return clientQUICConfigWithDatagrams(false) }

func quicServerTLSConfig(base *tls.Config) (*tls.Config, error) {
	if base == nil {
		return nil, errors.New("lc: QUIC requires a TLS configuration with a certificate")
	}
	cfg := base.Clone()
	if len(cfg.Certificates) == 0 && cfg.GetCertificate == nil && cfg.GetConfigForClient == nil {
		return nil, errors.New("lc: QUIC requires a TLS certificate")
	}
	cfg.MinVersion = tls.VersionTLS13
	cfg.NextProtos = []string{QUICALPN}
	return cfg, nil
}

func quicClientTLSConfig(base *tls.Config) (*tls.Config, error) {
	if base == nil {
		return nil, errors.New("lc: QUIC requires a client TLS configuration")
	}
	cfg := base.Clone()
	cfg.MinVersion = tls.VersionTLS13
	cfg.NextProtos = []string{QUICALPN}
	return cfg, nil
}

// quicCarrier adapts one QUIC bidirectional stream to the stream interface
// expected by the LC-1 handshake and record layer.
type quicCarrier struct {
	stream    *quic.Stream
	conn      *quic.Conn
	cleanup   func()
	closeOnce sync.Once
}

func (c *quicCarrier) Read(p []byte) (int, error) { return c.stream.Read(p) }
func (c *quicCarrier) Write(p []byte) (int, error) {
	return c.stream.Write(p)
}

func (c *quicCarrier) SendDatagram(p []byte) error { return c.conn.SendDatagram(p) }
func (c *quicCarrier) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	return c.conn.ReceiveDatagram(ctx)
}

// Close ends both directions of the stream and closes the QUIC connection.
// For the dialing side cleanup also releases its exclusive UDP transport.
func (c *quicCarrier) Close() error {
	c.closeOnce.Do(func() {
		_ = c.stream.Close()
		_ = c.conn.CloseWithError(quicNoError, "lc: session closed")
		if c.cleanup != nil {
			c.cleanup()
		}
	})
	return nil
}

// QUICServer owns the relay's UDP listener and the QUIC connections accepted
// from it. The relay may change its selected carrier at runtime; existing
// QUIC sessions continue with the shaping parameters they authenticated with.
// Changing only the inner LC-1 shaping leaves the outer session alone.
// Enabling, disabling, or changing the outer packet-envelope key closes old
// QUIC sessions so peers reconnect with a fresh bundle.
type QUICServer struct {
	relay      *Server
	listener   *quic.Listener
	transport  *quic.Transport
	packetConn *quicPacketConn
	mu         sync.Mutex
	conns      map[*quic.Conn]struct{}
	closing    bool
	serving    bool
	serveDone  chan struct{}
	wg         sync.WaitGroup
	closeOnce  sync.Once
	closeError error
}

// ListenQUIC binds a UDP listener for the relay. Starting Serve is what
// actually accepts sessions. The certificate is cloned so the server may add
// its non-HTTP ALPN without changing the TCP relay's TLS configuration.
func (s *Server) ListenQUIC(addr string, tlsConfig *tls.Config) (*QUICServer, error) {
	cfg, err := quicServerTLSConfig(tlsConfig)
	if err != nil {
		return nil, err
	}
	rawConn, err := net.ListenPacket("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("lc: listen QUIC/UDP: %w", err)
	}
	packetConn, err := newQUICPacketConn(rawConn, s.transportSnapshot())
	if err != nil {
		_ = rawConn.Close()
		return nil, err
	}
	transport := &quic.Transport{Conn: packetConn}
	listener, err := transport.Listen(cfg, serverQUICConfig())
	if err != nil {
		_ = transport.Close()
		_ = rawConn.Close()
		return nil, fmt.Errorf("lc: listen QUIC/UDP: %w", err)
	}
	server := &QUICServer{
		relay: s, listener: listener, transport: transport, packetConn: packetConn,
		conns: make(map[*quic.Conn]struct{}),
	}
	s.mu.Lock()
	s.quicServer = server
	s.mu.Unlock()
	return server, nil
}

// Addr reports the bound UDP address, including an ephemeral port when the
// caller listened on :0.
func (q *QUICServer) Addr() net.Addr { return q.listener.Addr() }

// Serve accepts QUIC connections until ctx is canceled, Close is called, or
// the listener fails. On every exit it stops accepting and closes all sessions
// it accepted before returning.
func (q *QUICServer) Serve(ctx context.Context) error {
	if q == nil {
		return errors.New("lc: nil QUIC server")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	q.mu.Lock()
	if q.serving {
		q.mu.Unlock()
		return errors.New("lc: QUIC server is already serving")
	}
	if q.closing {
		q.mu.Unlock()
		return errors.New("lc: QUIC server is closed")
	}
	q.serving = true
	q.serveDone = make(chan struct{})
	q.mu.Unlock()

	defer func() {
		q.mu.Lock()
		q.closing = true
		q.mu.Unlock()
		_ = q.listener.Close()
		if q.transport != nil {
			_ = q.transport.Close()
		}
		q.closeSessions("lc: relay shutting down")
		// Serve is the only goroutine that calls wg.Add. No more Adds can
		// happen after the accept loop has returned, so waiting here is safe.
		q.wg.Wait()
		q.mu.Lock()
		q.serving = false
		close(q.serveDone)
		q.mu.Unlock()
	}()

	for {
		conn, err := q.listener.Accept(ctx)
		if err != nil {
			q.mu.Lock()
			closing := q.closing
			q.mu.Unlock()
			if closing || ctx.Err() != nil || errors.Is(err, quic.ErrServerClosed) {
				return nil
			}
			return fmt.Errorf("lc: accept QUIC: %w", err)
		}
		q.mu.Lock()
		if q.closing {
			q.mu.Unlock()
			_ = conn.CloseWithError(quicNoError, "lc: relay shutting down")
			return nil
		}
		q.conns[conn] = struct{}{}
		q.wg.Add(1)
		q.mu.Unlock()
		go func() {
			defer q.wg.Done()
			q.serveConn(conn)
			q.mu.Lock()
			delete(q.conns, conn)
			q.mu.Unlock()
		}()
	}
}

func (q *QUICServer) closeSessions(reason string) {
	q.mu.Lock()
	conns := make([]*quic.Conn, 0, len(q.conns))
	for conn := range q.conns {
		conns = append(conns, conn)
	}
	q.mu.Unlock()
	for _, conn := range conns {
		_ = conn.CloseWithError(quicNoError, reason)
	}
}

// replacePacketObfuscator updates the complete outer datagram key profile.
// Existing QUIC sessions cannot continue across an enable/disable/key change,
// so those sessions are closed. Re-applying the same key (for example after
// changing only LC-1 padding) preserves live outer connections.
func (q *QUICServer) replacePacketObfuscator(next *quicPacketObfuscator) {
	if q == nil || q.packetConn == nil {
		return
	}
	if q.packetConn.replaceObfuscator(next) {
		q.closeSessions("lc: QUIC packet obfuscation changed; reconnect with a fresh bundle")
	}
}

// Close stops the UDP listener and terminates accepted sessions. It is
// idempotent and safe to call before Serve starts, while it is running, or
// after it has returned.
func (q *QUICServer) Close() error {
	if q == nil {
		return nil
	}
	q.closeOnce.Do(func() {
		q.mu.Lock()
		q.closing = true
		q.mu.Unlock()
		if err := q.listener.Close(); err != nil && !errors.Is(err, quic.ErrServerClosed) {
			q.closeError = err
		}
		if q.transport != nil {
			_ = q.transport.Close()
		}
		q.closeSessions("lc: relay shutting down")
		q.mu.Lock()
		serving, done := q.serving, q.serveDone
		q.mu.Unlock()
		if serving {
			<-done
		}
	})
	return q.closeError
}

func (q *QUICServer) serveConn(conn *quic.Conn) {
	reject := func(reason string) {
		_ = conn.CloseWithError(quicRejectedError, reason)
	}
	state := conn.ConnectionState()
	if !state.TLS.HandshakeComplete || state.TLS.Version != tls.VersionTLS13 || state.TLS.NegotiatedProtocol != QUICALPN || state.Used0RTT {
		reject("lc: invalid QUIC/TLS session")
		return
	}
	if q.relay.transportSnapshot().Mode != TransportQUIC {
		reject("lc: QUIC carrier is not selected")
		return
	}
	acceptCtx, cancel := context.WithTimeout(conn.Context(), quicOpenStreamWait)
	stream, err := conn.AcceptStream(acceptCtx)
	cancel()
	if err != nil {
		reject("lc: no QUIC stream opened")
		return
	}
	carrier := &quicCarrier{stream: stream, conn: conn}
	q.relay.serveCarrier(carrier, TransportQUIC)
	// serveCarrier returns only after the inner session has ended, or after a
	// failed inner handshake. In both cases this outer connection is finished;
	// do not leave unauthenticated streams registered until the idle timeout.
	_ = conn.CloseWithError(quicNoError, "lc: QUIC session finished")
}

// openQUIC creates one authenticated transport connection at the UDP endpoint
// derived from the configured https URL. The URL's path and ticket are not
// sent on the QUIC carrier; they remain part of the compatible bundle format.
func (c *Client) openQUIC(parent context.Context, _ string) (io.ReadWriteCloser, error) {
	tlsCfg, err := quicClientTLSConfig(c.tlsConfig)
	if err != nil {
		return nil, err
	}
	port := c.endpointURL.Port()
	if port == "" {
		port = "443"
	}
	addr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(c.endpointURL.Hostname(), port))
	if err != nil {
		return nil, fmt.Errorf("lc: resolve QUIC endpoint: %w", err)
	}
	packetConn, err := net.ListenPacket("udp", ":0")
	if err != nil {
		return nil, fmt.Errorf("lc: open QUIC UDP socket: %w", err)
	}
	wrappedConn, err := newQUICPacketConn(packetConn, c.transportCfg)
	if err != nil {
		_ = packetConn.Close()
		return nil, err
	}
	transport := &quic.Transport{Conn: wrappedConn}
	cleanup := func() {
		_ = transport.Close()
		_ = packetConn.Close()
	}
	dialCtx, cancel := context.WithTimeout(parent, quicHandshakeTimeout)
	conn, err := transport.Dial(dialCtx, addr, tlsCfg, clientQUICConfigWithDatagrams(c.transportCfg.QUICDatagrams))
	cancel()
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("lc: dial QUIC: %w", err)
	}
	state := conn.ConnectionState()
	if !state.TLS.HandshakeComplete || state.TLS.Version != tls.VersionTLS13 || state.TLS.NegotiatedProtocol != QUICALPN || state.Used0RTT {
		_ = conn.CloseWithError(quicRejectedError, "lc: invalid QUIC/TLS session")
		cleanup()
		return nil, errors.New("lc: QUIC did not negotiate a fresh TLS 1.3 session with the lc ALPN")
	}
	streamCtx, cancelStream := context.WithTimeout(parent, quicOpenStreamWait)
	stream, err := conn.OpenStreamSync(streamCtx)
	cancelStream()
	if err != nil {
		_ = conn.CloseWithError(quicNoError, "lc: stream setup failed")
		cleanup()
		return nil, fmt.Errorf("lc: open QUIC stream: %w", err)
	}
	return &quicCarrier{stream: stream, conn: conn, cleanup: cleanup}, nil
}
