package lc

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
)

// Client owns a reusable outer transport and lazily maintains one multiplexed
// LC-1 session. Any local TCP connection or UDP association shares that session.
type Client struct {
	cfg            ClientConfig
	transportCfg   TransportConfig
	endpointURL    *url.URL
	tlsConfig      *tls.Config
	serverPub      ed25519.PublicKey
	clientPriv     ed25519.PrivateKey
	innerMLDSA     *innerMLDSAClientKeys
	socksAuth      *socks5Auth
	directRules    []directTargetRule
	directUDPRules []directTargetRule
	transport      *http.Transport
	http2Transport *http2.Transport
	mu             sync.Mutex
	sess           *Session
	closed         bool
	// dialSlot serializes session establishment without holding mu across
	// network I/O. Waiters can therefore cancel, and Close can interrupt an
	// in-flight handshake via lifeCtx.
	dialSlot   chan struct{}
	lifeCtx    context.Context
	cancelLife context.CancelFunc
}

// NewClient validates cfg, loads identity material, and configures the
// selected outer carrier. No network I/O occurs until the first proxy use.
func NewClient(cfg ClientConfig) (*Client, error) {
	socksAuth, err := newSOCKS5Auth(cfg.SocksUsername, cfg.SocksPassword)
	if err != nil {
		return nil, err
	}
	directRules, err := compileDirectTargetRules(cfg.DirectTargets)
	if err != nil {
		return nil, err
	}
	directUDPRules, err := compileDirectUDPTargetRules(cfg.DirectUDPTargets)
	if err != nil {
		return nil, err
	}
	// Keep only the validated private copy on the client, not another
	// password-bearing configuration value.
	cfg.SocksUsername = ""
	cfg.SocksPassword = ""
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, errors.New("lc: server_url must be an absolute https URL")
	}
	tc, err := NormalizeTransport(cfg.Transport, u.Path)
	if err != nil {
		return nil, err
	}
	// The normalized carrier path is authoritative. A client URL with no path
	// is valid only when transport.path supplies one.
	u.Path = tc.Path
	u.RawPath = ""
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	cfg.ServerURL = u.String()
	cfg.Transport = tc
	if cfg.ServerName == "" {
		return nil, errors.New("lc: server_name is required")
	}
	serverPub, err := decodePublicKey(cfg.ServerPublicKey)
	if err != nil {
		return nil, fmt.Errorf("lc: server public key: %w", err)
	}
	clientPriv, err := decodeKeyFile(cfg.ClientPrivateKeyFile, nil)
	if err != nil {
		return nil, fmt.Errorf("lc: client private key: %w", err)
	}
	derivedID := ClientID(clientPriv.Public().(ed25519.PublicKey))
	if cfg.ClientID == "" || cfg.ClientID != derivedID {
		return nil, errors.New("lc: client_id does not match the client private key")
	}
	innerMLDSA, err := loadClientInnerMLDSA(cfg, tc)
	if err != nil {
		return nil, err
	}
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: cfg.ServerName,
		// RootCAs stays nil (system roots) unless a private CA bundle is given.
	}
	if cfg.CAFile != "" {
		pem, readErr := os.ReadFile(cfg.CAFile)
		if readErr != nil {
			return nil, fmt.Errorf("lc: read ca_file: %w", readErr)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("lc: ca_file contains no PEM certificates")
		}
		tlsCfg.RootCAs = pool
	}
	if tc.TLSHybridPQ {
		if err = RequireHybridPQOuterTLS(tlsCfg); err != nil {
			return nil, err
		}
	}
	lifeCtx, cancelLife := context.WithCancel(context.Background())
	c := &Client{
		cfg:            cfg,
		transportCfg:   tc,
		endpointURL:    u,
		tlsConfig:      tlsCfg,
		serverPub:      serverPub,
		clientPriv:     clientPriv,
		innerMLDSA:     innerMLDSA,
		socksAuth:      socksAuth,
		directRules:    directRules,
		directUDPRules: directUDPRules,
		dialSlot:       make(chan struct{}, 1),
		lifeCtx:        lifeCtx,
		cancelLife:     cancelLife,
	}
	c.dialSlot <- struct{}{}
	if tc.Mode == TransportHTTPS || tc.Mode == TransportGRPC {
		if tc.Fingerprint == FingerprintGo {
			c.transport = &http.Transport{
				Proxy:                 nil, // explicit: never route the relay through an ambient proxy
				ForceAttemptHTTP2:     true,
				TLSClientConfig:       tlsCfg,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 15 * time.Second,
				IdleConnTimeout:       90 * time.Second,
				DisableCompression:    true,
			}
		} else {
			c.http2Transport = &http2.Transport{
				TLSClientConfig:    tlsCfg.Clone(),
				DisableCompression: true,
				DialTLSContext: func(ctx context.Context, _ string, addr string, _ *tls.Config) (net.Conn, error) {
					return c.dialUTLS(ctx, "tcp", addr, "h2")
				},
			}
		}
	}
	return c, nil
}

type roundTripResult struct {
	resp *http.Response
	err  error
}

// outerH2Stream adapts one HTTP/2 request/response exchange to
// io.ReadWriteCloser. Writes become request-body DATA; reads consume response DATA.
type outerH2Stream struct {
	pw       *io.PipeWriter
	cancel   context.CancelFunc
	respCh   chan roundTripResult
	respOnce sync.Once
	resp     *http.Response
	respErr  error
	grpc     bool
	done     chan struct{}
	doneOnce sync.Once
	mu       sync.Mutex
	closed   bool
}

// deliverResponse publishes the single RoundTrip result. The channel has a
// one-element buffer and this is its only producer, so delivery never waits for
// a reader (which may have stopped because Close already unblocked it).
func (s *outerH2Stream) deliverResponse(res roundTripResult) {
	s.respCh <- res
	select {
	case <-s.done:
		if res.resp != nil && res.resp.Body != nil {
			_ = res.resp.Body.Close()
		}
	default:
	}
}

func (s *outerH2Stream) awaitResponse() error {
	s.respOnce.Do(func() {
		res := <-s.respCh
		s.mu.Lock()
		defer s.mu.Unlock()
		if res.err != nil {
			s.respErr = res.err
			return
		}
		if s.closed {
			_ = res.resp.Body.Close()
			s.respErr = net.ErrClosed
			return
		}
		if res.resp.ProtoMajor != 2 {
			_ = res.resp.Body.Close()
			s.respErr = errors.New("lc: outer transport did not negotiate HTTP/2")
			return
		}
		if res.resp.StatusCode != http.StatusOK {
			_ = res.resp.Body.Close()
			s.respErr = fmt.Errorf("lc: outer carrier returned HTTP %d", res.resp.StatusCode)
			return
		}
		if s.grpc && !strings.HasPrefix(strings.ToLower(res.resp.Header.Get("Content-Type")), "application/grpc") {
			_ = res.resp.Body.Close()
			s.respErr = errors.New("lc: gRPC carrier returned a non-gRPC response")
			return
		}
		s.resp = res.resp
	})
	return s.respErr
}

func (s *outerH2Stream) Read(p []byte) (int, error) {
	if err := s.awaitResponse(); err != nil {
		return 0, err
	}
	s.mu.Lock()
	resp := s.resp
	closed := s.closed
	s.mu.Unlock()
	if closed || resp == nil {
		return 0, net.ErrClosed
	}
	return resp.Body.Read(p)
}

func (s *outerH2Stream) Write(p []byte) (int, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return 0, net.ErrClosed
	}
	return s.pw.Write(p)
}

func (s *outerH2Stream) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	resp := s.resp
	s.mu.Unlock()
	s.doneOnce.Do(func() { close(s.done) })
	_ = s.pw.Close()
	s.cancel()
	if resp != nil {
		return resp.Body.Close()
	}
	return nil
}

func (c *Client) authorization(ticket string) string {
	// Keep the original spelling for the legacy carrier so older lc relays can
	// still be reached. New carriers use the conventional Bearer scheme.
	if c.cfg.Transport.Mode == TransportHTTPS && c.cfg.Transport.Fingerprint == FingerprintGo {
		return ticket
	}
	return "Bearer " + ticket
}

func (c *Client) openH2Stream(ticket string) (io.ReadWriteCloser, error) {
	grpc := c.cfg.Transport.Mode == TransportGRPC
	pr, pw := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.ServerURL, pr)
	if err != nil {
		cancel()
		_ = pw.Close()
		return nil, err
	}
	req.Header.Set("User-Agent", browserUserAgent(c.cfg.Transport))
	req.Header.Set("Authorization", c.authorization(ticket))
	if grpc {
		// The framing is gRPC-compatible (5-byte length-prefixed messages),
		// but the service is LC's own authenticated stream, not a public API.
		req.Header.Set("Content-Type", "application/grpc")
		req.Header.Set("Accept", "application/grpc")
		req.Header.Set("TE", "trailers")
	} else {
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set("Accept", "application/octet-stream")
	}
	// Buffer the single response result. A closing session cancels RoundTrip,
	// and the transport goroutine must still be able to deliver that result
	// without racing a receiver that may already have returned from Read.
	stream := &outerH2Stream{pw: pw, cancel: cancel, respCh: make(chan roundTripResult, 1), grpc: grpc, done: make(chan struct{})}
	var rt func(*http.Request) (*http.Response, error)
	if c.transport != nil {
		rt = c.transport.RoundTrip
	} else if c.http2Transport != nil {
		rt = c.http2Transport.RoundTrip
	} else {
		cancel()
		_ = pw.Close()
		return nil, errors.New("lc: HTTP/2 carrier is not initialized")
	}
	go func() {
		resp, roundErr := rt(req)
		if roundErr != nil {
			_ = pw.CloseWithError(roundErr)
		}
		stream.deliverResponse(roundTripResult{resp: resp, err: roundErr})
	}()
	var raw io.ReadWriteCloser = stream
	if grpc {
		raw = &grpcPayloadStream{raw: stream}
	}
	return raw, nil
}

// closeOnContextDone closes closer if ctx ends before stop is called. If stop
// returns false, the callback has completed (or won), so the resource may
// already be closed. This closes the race between a successful handshake and
// a concurrent cancellation.
func closeOnContextDone(ctx context.Context, closer io.Closer) (stop func() bool) {
	done := make(chan struct{})
	stopFn := context.AfterFunc(ctx, func() {
		_ = closer.Close()
		close(done)
	})
	return func() bool {
		if stopFn() {
			return true
		}
		<-done
		return false
	}
}

func (c *Client) dialContextError(ctx context.Context, err error) error {
	if c.lifeCtx.Err() != nil {
		return net.ErrClosed
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// A socket deadline derived from ctx can fire just before the context's
	// timer marks ctx done. In that window a read returns os.ErrDeadlineExceeded
	// even though the caller's deadline has already elapsed. Preserve the
	// public cancellation contract without relabeling an independent, earlier
	// network timeout as a caller deadline.
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		var netErr net.Error
		if errors.As(err, &netErr) && netErr.Timeout() {
			return context.DeadlineExceeded
		}
	}
	return err
}

func (c *Client) dialSession(ctx context.Context) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.lifeCtx.Err() != nil {
		return nil, net.ErrClosed
	}
	// Derive an attempt context so either a caller deadline/cancel or Close can
	// interrupt the dial, without tying a completed long-lived session to that
	// attempt deadline.
	dialCtx, cancel := context.WithCancel(ctx)
	stopLife := context.AfterFunc(c.lifeCtx, cancel)
	defer func() {
		stopLife()
		cancel()
	}()
	ticket, err := makeTicket(c.clientPriv, c.cfg.ClientID, c.cfg.ServerName, time.Now())
	if err != nil {
		return nil, err
	}
	var raw io.ReadWriteCloser
	switch c.cfg.Transport.Mode {
	case TransportHTTPS, TransportGRPC:
		raw, err = c.openH2Stream(ticket)
	case TransportWS, TransportHTTPUpgrade:
		raw, err = c.dialUpgrade(dialCtx, ticket)
	case TransportQUIC:
		raw, err = c.openQUIC(dialCtx, ticket)
	default:
		err = errors.New("lc: unsupported transport mode")
	}
	if err != nil {
		return nil, c.dialContextError(dialCtx, err)
	}
	// The HTTP/2 request context must outlive this dial, so cancellation is
	// applied by closing the carrier rather than by binding the request to the
	// attempt context. The same watcher covers the inner handshake on every
	// carrier, including raw reads that have no native context parameter.
	stopWatcher := closeOnContextDone(dialCtx, raw)
	conn, err := clientHandshake(raw, ClientHandshakeConfig{
		ServerName:    c.cfg.ServerName,
		ServerPublic:  c.serverPub,
		ClientPrivate: c.clientPriv,
		Shaping:       c.transportCfg,
		InnerHybridPQ: c.transportCfg.InnerHybridPQ,
		InnerMLDSA:    c.innerMLDSA,
	})
	if !stopWatcher() {
		_ = raw.Close()
		return nil, c.dialContextError(dialCtx, context.Canceled)
	}
	if err != nil {
		_ = raw.Close()
		return nil, c.dialContextError(dialCtx, err)
	}
	if c.lifeCtx.Err() != nil {
		_ = raw.Close()
		return nil, net.ErrClosed
	}
	if carrier, ok := raw.(*quicCarrier); ok && c.transportCfg.QUICDatagrams {
		// The outer QUIC connection is now also authenticated by the pinned
		// LC-1 server handshake. Attach its RFC 9221 queue only to this conn.
		conn.native = carrier
		conn.nativeFragmentSize = c.transportCfg.QUICDatagramFragmentSize
		conn.nativeFragmentRedundancy = c.transportCfg.QUICDatagramFragmentRedundancy
		conn.nativeDatagramFEC = c.transportCfg.QUICDatagramFEC
		conn.nativeDatagramPadding = c.transportCfg.QUICDatagramPadding
		conn.nativeDatagramJitter = time.Duration(c.transportCfg.QUICDatagramJitterMS) * time.Millisecond
	}
	sess := newSession(conn, true, sessionHooks{})
	sess.start()
	return sess, nil
}

func (c *Client) acquire() (*Session, error) {
	return c.acquireContext(context.Background())
}

func (c *Client) currentSession() (*Session, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, false
	}
	if c.sess != nil {
		select {
		case <-c.sess.Closed():
			c.sess = nil
		default:
			return c.sess, true
		}
	}
	return nil, false
}

// acquireContext returns the shared session, creating it if necessary. A
// caller waiting for another dial or for the LC handshake can cancel with ctx.
func (c *Client) acquireContext(ctx context.Context) (*Session, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if sess, ok := c.currentSession(); ok {
		return sess, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.lifeCtx.Done():
		return nil, net.ErrClosed
	case <-c.dialSlot:
	}
	defer func() { c.dialSlot <- struct{}{} }()
	if sess, ok := c.currentSession(); ok {
		return sess, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.lifeCtx.Err() != nil {
		return nil, net.ErrClosed
	}
	sess, err := c.dialSession(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = sess.Close()
		return nil, net.ErrClosed
	}
	if c.sess != nil {
		select {
		case <-c.sess.Closed():
			c.sess = nil
		default:
			existing := c.sess
			c.mu.Unlock()
			_ = sess.Close()
			return existing, nil
		}
	}
	c.sess = sess
	c.mu.Unlock()
	return sess, nil
}

// Close shuts down the active session, any pending stream, idle outer
// connections, and prevents new local proxy operations.
func (c *Client) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	sess := c.sess
	c.sess = nil
	c.mu.Unlock()
	c.cancelLife()
	if sess != nil {
		_ = sess.Close()
	}
	if c.transport != nil {
		c.transport.CloseIdleConnections()
	}
	if c.http2Transport != nil {
		c.http2Transport.CloseIdleConnections()
	}
	return nil
}
