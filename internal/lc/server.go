package lc

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Observer receives coarse, lock-free session telemetry from a relay. Hooks
// must not block because they run on connection setup and teardown paths.
type Observer interface {
	SessionOpened(clientID string)
	SessionClosed(clientID string, rxBytes, txBytes uint64)
}

// Server is an authenticated LC-1 relay exposed as an ordinary HTTPS origin.
type Server struct {
	mu          sync.RWMutex
	cfg         ServerConfig
	identity    ed25519.PrivateKey
	allowed     map[string]ed25519.PublicKey // client id (hex) -> public key, for outer tickets
	allowedKeys map[string]ed25519.PublicKey // raw public key -> public key, for the inner handshake
	streamPath  string
	observer    Observer
	tickets     *ticketCache
	cover       http.Handler
	dialTimeout time.Duration
}

type ticketCache struct {
	mu    sync.Mutex
	seen  map[string]int64
	nowFn func() time.Time
}

func (c *ticketCache) consume(clientID string, nonce []byte, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	nowUnix := now.Unix()
	for k, expiry := range c.seen {
		if expiry < nowUnix {
			delete(c.seen, k)
		}
	}
	key := clientID + ":" + hex.EncodeToString(nonce)
	if _, exists := c.seen[key]; exists {
		return false
	}
	// A ticket is accepted only within +/-90 seconds, so retain the nonce a
	// little longer than its complete validity interval.
	c.seen[key] = nowUnix + int64(TicketSkew)*2
	return true
}

// NewServer validates configuration and loads the relay identity and allowed
// client public keys. The TLS certificate is supplied to net/http by the CLI.
func NewServer(cfg ServerConfig) (*Server, error) {
	if cfg.ServerName == "" || cfg.IdentityFile == "" {
		return nil, errors.New("lc: server_name and identity_file are required")
	}
	streamPath := cfg.StreamPath
	if streamPath == "" {
		streamPath = StreamPath
	}
	if !strings.HasPrefix(streamPath, "/") || strings.ContainsAny(streamPath, "?# ") {
		return nil, errors.New("lc: stream_path must be an absolute URL path without spaces, query, or fragment")
	}
	identity, err := decodeKeyFile(cfg.IdentityFile, nil)
	if err != nil {
		return nil, fmt.Errorf("lc: server identity: %w", err)
	}
	s := &Server{
		cfg:        cfg,
		identity:   identity,
		streamPath: streamPath,
		tickets:    &ticketCache{seen: make(map[string]int64), nowFn: time.Now},
	}
	allowed, allowedKeys, err := validateClients(cfg.Clients)
	if err != nil {
		return nil, err
	}
	s.allowed, s.allowedKeys = allowed, allowedKeys
	s.dialTimeout = 10 * time.Second
	if cfg.DialTimeoutSec > 0 {
		s.dialTimeout = time.Duration(cfg.DialTimeoutSec) * time.Second
	}
	if cfg.CoverUpstream != "" {
		target, parseErr := url.Parse(cfg.CoverUpstream)
		if parseErr != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
			return nil, errors.New("lc: cover_upstream must be an absolute http(s) URL")
		}
		rp := httputil.NewSingleHostReverseProxy(target)
		originalDirector := rp.Director
		rp.Director = func(req *http.Request) {
			originalDirector(req)
			if strings.HasPrefix(req.Header.Get("Authorization"), ticketPrefix) {
				req.Header.Del("Authorization")
			}
		}
		s.cover = rp
	} else {
		s.cover = http.HandlerFunc(coverFallback)
	}
	return s, nil
}

func validateClients(clients map[string]string) (map[string]ed25519.PublicKey, map[string]ed25519.PublicKey, error) {
	allowed := make(map[string]ed25519.PublicKey, len(clients))
	allowedKeys := make(map[string]ed25519.PublicKey, len(clients))
	for id, encoded := range clients {
		if rawID, decodeErr := hex.DecodeString(id); decodeErr != nil || len(rawID) != 16 {
			return nil, nil, fmt.Errorf("lc: invalid client id %q", id)
		}
		pub, decodeErr := decodePublicKey(encoded)
		if decodeErr != nil {
			return nil, nil, fmt.Errorf("lc: client %s: %w", id, decodeErr)
		}
		if ClientID(pub) != id {
			return nil, nil, fmt.Errorf("lc: client id %s does not match its public key", id)
		}
		allowed[id] = pub
		allowedKeys[string(pub)] = pub
	}
	return allowed, allowedKeys, nil
}

// ReloadClients atomically swaps the admitted client set. Existing sessions
// keep the immutable maps they started with; new tickets use the new set.
func (s *Server) ReloadClients(clients map[string]string) error {
	allowed, allowedKeys, err := validateClients(clients)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.cfg.Clients = clients
	s.allowed, s.allowedKeys = allowed, allowedKeys
	s.mu.Unlock()
	return nil
}

// SetObserver installs or removes telemetry hooks.
func (s *Server) SetObserver(o Observer) {
	s.mu.Lock()
	s.observer = o
	s.mu.Unlock()
}

func coverFallback(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = io.WriteString(w, "<!doctype html><html><head><title>Welcome</title></head><body><h1>It works!</h1></body></html>\n")
		}
		return
	}
	http.NotFound(w, r)
}

func (s *Server) authenticate(header string) bool {
	_, ok := s.authenticateClient(header)
	return ok
}

func (s *Server) authenticateClient(header string) (string, bool) {
	t, err := parseTicketHeader(header)
	if err != nil {
		return "", false
	}
	s.mu.RLock()
	pub, ok := s.allowed[t.clientID]
	s.mu.RUnlock()
	if !ok {
		return "", false
	}
	now := s.tickets.nowFn()
	delta := now.Unix() - t.issued
	if delta < -int64(TicketSkew) || delta > int64(TicketSkew) {
		return "", false
	}
	if err := verifyTicketSignature(t, pub, s.cfg.ServerName); err != nil {
		return "", false
	}
	if !s.tickets.consume(t.clientID, t.nonce, now) {
		return "", false
	}
	return t.clientID, true
}

// Handler returns the HTTPS origin handler. Without a valid, fresh outer
// ticket, even the stream path is indistinguishable from an ordinary unknown
// URL and is dispatched to the configured cover handler.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == s.streamPath {
			if clientID, ok := s.authenticateClient(r.Header.Get("Authorization")); ok {
				s.serveSession(w, r, clientID)
				return
			}
		}
		if s.cover == nil {
			http.NotFound(w, r)
			return
		}
		s.cover.ServeHTTP(w, r)
	})
}

type serverHTTPStream struct {
	r       io.ReadCloser
	w       http.ResponseWriter
	flusher http.Flusher
	rx      atomic.Uint64
	tx      atomic.Uint64
}

func (s *serverHTTPStream) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.rx.Add(uint64(n))
	}
	return n, err
}

func (s *serverHTTPStream) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if n > 0 {
		s.tx.Add(uint64(n))
	}
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return n, err
}

func (s *serverHTTPStream) Close() error { return s.r.Close() }

func (s *Server) serveSession(w http.ResponseWriter, r *http.Request, clientID string) {
	// Sending response headers immediately lets the client's HTTP/2 RoundTrip
	// return while the two CONNECT-like halves exchange the inner handshake.
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	rw := &serverHTTPStream{r: r.Body, w: w, flusher: flusher}
	s.mu.RLock()
	allowedKeys := s.allowedKeys
	observer := s.observer
	s.mu.RUnlock()
	if observer != nil {
		observer.SessionOpened(clientID)
		defer func() { observer.SessionClosed(clientID, rw.rx.Load(), rw.tx.Load()) }()
	}
	conn, err := serverHandshake(rw, ServerHandshakeConfig{
		ServerName:     s.cfg.ServerName,
		ServerPrivate:  s.identity,
		AllowedClients: allowedKeys,
	})
	if err != nil {
		return
	}
	hooks := sessionHooks{onOpen: s.handleOpen, onOpenUDP: s.handleOpenUDP}
	sess := newSession(conn, false, hooks)
	sess.start()
	<-sess.Closed()
	// net/http response writers are only valid while the handler is running.
	// Keep this handler alive until the record reader and all stream relays,
	// including their nested UDP reader goroutines, have fully returned.
	sess.wait()
}

func (s *Server) handleOpen(st *Stream, payload []byte) {
	target, n, err := decodeTarget(payload)
	if err != nil || n != len(payload) {
		_ = st.Reset("invalid target")
		return
	}
	dialer := net.Dialer{Timeout: s.dialTimeout, KeepAlive: 30 * time.Second}
	upstream, err := dialer.Dial("tcp", target)
	if err != nil {
		_ = st.Reset("connect failed")
		return
	}
	if !st.confirmOpen() {
		_ = upstream.Close()
		_ = st.Close()
		return
	}
	relayTCP(upstream, st)
}

func (s *Server) handleOpenUDP(st *Stream) {
	udp, err := net.ListenUDP("udp", nil)
	if err != nil {
		_ = st.Reset("udp bind failed")
		return
	}
	if !st.confirmOpen() {
		_ = udp.Close()
		_ = st.Close()
		return
	}
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		buf := make([]byte, 65535)
		for {
			n, src, readErr := udp.ReadFromUDP(buf)
			if readErr != nil {
				return
			}
			source, encErr := encodeTarget(net.JoinHostPort(src.IP.String(), strconv.Itoa(src.Port)))
			if encErr != nil || len(source)+n > maxFramePayload {
				continue
			}
			payload := make([]byte, 0, len(source)+n)
			payload = append(payload, source...)
			payload = append(payload, buf[:n]...)
			if writeErr := st.sess.conn.WriteFrame(FrameUDP, st.id, payload); writeErr != nil {
				return
			}
		}
	}()
	// Defers run in reverse: stop the relay, unblock the UDP reader, join it.
	defer readerWG.Wait()
	defer udp.Close()
	defer st.Close()
	for {
		select {
		case payload := <-st.udpIn:
			target, used, parseErr := decodeTarget(payload)
			if parseErr != nil || used > len(payload) {
				continue
			}
			dst, resolveErr := net.ResolveUDPAddr("udp", target)
			if resolveErr != nil {
				continue
			}
			// Datagram boundaries are retained; a full send buffer may drop.
			_, _ = udp.WriteToUDP(payload[used:], dst)
		case <-st.Done():
			return
		case <-st.sess.Closed():
			return
		}
	}
}

// relayTCP joins a local/upstream TCP connection to an LC-1 stream and
// propagates half-close in both directions. Errors abort both sides so neither
// copy goroutine can remain blocked forever.
func relayTCP(conn net.Conn, st *Stream) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := io.Copy(st, conn)
		if err != nil {
			_ = st.Close()
			_ = conn.Close()
			return
		}
		_ = st.CloseWrite()
	}()
	go func() {
		defer wg.Done()
		_, err := io.Copy(conn, st)
		if err != nil {
			_ = st.Close()
			_ = conn.Close()
			return
		}
		if half, ok := conn.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		} else {
			_ = conn.Close()
		}
	}()
	wg.Wait()
	_ = st.Close()
	_ = conn.Close()
}
