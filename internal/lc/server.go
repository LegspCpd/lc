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

// SessionPermit represents one authenticated session's admission slot. A
// controller closes Revoked to terminate the session promptly; the relay then
// closes its streams and calls ReleaseSession exactly once for that permit.
type SessionPermit interface {
	Revoked() <-chan struct{}
}

// SessionAccess is an optional interface implemented by an Observer that also
// enforces per-client admission policy. AcquireSession runs after the inner
// handshake identifies the client and before any session frame is processed.
// Returning false closes the carrier without opening a session. Implementations
// must serialize admission with ReleaseSession so a limit cannot be exceeded.
type SessionAccess interface {
	AcquireSession(clientID string) (SessionPermit, bool)
	ReleaseSession(permit SessionPermit)
}

// PayloadObserver is an optional extension for observers that enforce a
// budget on application payload. It is called after each successful payload
// write with that write's byte count. Returning false terminates the session.
// The callback runs on relay data paths and must be concurrency-safe and must
// not call back into the relay. It may synchronously checkpoint durable usage.
// Bytes are actual payload delivered just before the refusal, not a billing
// counter; outer carrier overhead, control bytes and failed writes are excluded.
type PayloadObserver interface {
	PayloadTransferred(clientID string, payloadBytes uint64) bool
}

// PayloadPacer is an optional extension implemented by a PayloadObserver that
// shapes application payload before it is written. PacePayload may block; it
// must return promptly when cancel closes. For an ordinary stream it may grant
// a prefix of payloadBytes, and the caller will ask again for the remainder.
// With whole set, only a grant of the full request is accepted; this is used
// for an indivisible UDP datagram. A zero grant, a short whole grant or an
// error stops the relay. Pacing is local backpressure only: it changes no wire
// bytes or peer-advertised window. Overhead outside application payload is not
// shaped. Implementations run on relay data paths, must be concurrency-safe,
// and must not call back into the relay.
type PayloadPacer interface {
	PacePayload(clientID string, payloadBytes uint64, whole bool, cancel <-chan struct{}) (uint64, error)
}

// Server is an authenticated LC-1 relay exposed as an ordinary HTTPS origin.
type Server struct {
	mu             sync.RWMutex
	cfg            ServerConfig
	identity       ed25519.PrivateKey
	allowed        map[string]ed25519.PublicKey // client id (hex) -> public key, for outer tickets
	allowedKeys    map[string]ed25519.PublicKey // raw public key -> public key, for the inner handshake
	innerMLDSA     *innerMLDSAServerKeys        // immutable opt-in additional authentication material
	streamPath     string
	transport      TransportConfig
	quicServer     *QUICServer
	observer       Observer
	tickets        *ticketCache
	cover          http.Handler
	dialTimeout    time.Duration
	usageMu        sync.Mutex
	usage          map[string]*transportUsage
	clientUsage    map[string]map[string]*transportUsage
	liveTransports map[*transportSession]struct{}
}

// transportModes is also the stable display order for the panel counters.
var transportModes = []string{
	TransportHTTPS, TransportGRPC, TransportWS, TransportHTTPUpgrade, TransportQUIC,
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
	tc, err := NormalizeTransport(cfg.Transport, streamPath)
	if err != nil {
		return nil, err
	}
	streamPath = tc.Path
	cfg.StreamPath = streamPath
	cfg.Transport = tc
	identity, err := decodeKeyFile(cfg.IdentityFile, nil)
	if err != nil {
		return nil, fmt.Errorf("lc: server identity: %w", err)
	}
	s := &Server{
		cfg:            cfg,
		identity:       identity,
		streamPath:     streamPath,
		transport:      tc,
		tickets:        &ticketCache{seen: make(map[string]int64), nowFn: time.Now},
		usage:          make(map[string]*transportUsage, len(transportModes)),
		clientUsage:    make(map[string]map[string]*transportUsage),
		liveTransports: make(map[*transportSession]struct{}),
	}
	for _, mode := range transportModes {
		s.usage[mode] = &transportUsage{}
	}
	allowed, allowedKeys, err := validateClients(cfg.Clients)
	if err != nil {
		return nil, err
	}
	s.allowed, s.allowedKeys = allowed, allowedKeys
	innerMLDSA, err := loadServerInnerMLDSA(cfg, tc, allowed)
	if err != nil {
		return nil, err
	}
	s.innerMLDSA = innerMLDSA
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
			if looksLikeTicket(req.Header.Get("Authorization")) {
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
	if s.innerMLDSA != nil {
		// ML-DSA-65 public keys are pinned by id in the immutable startup
		// material. A live client change must not silently drop this stronger
		// authentication or pair an existing id with an unpinned key.
		for id, pub := range allowed {
			if _, ok := s.innerMLDSA.allowed[string(pub)]; !ok {
				return fmt.Errorf("lc: client %s has no pinned ML-DSA-65 identity; update keys and restart", id)
			}
		}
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

// ReloadTransport atomically selects the carrier accepted for new connections.
// Existing authenticated streams finish under the carrier on which they began.
func (s *Server) ReloadTransport(tc TransportConfig) (TransportConfig, error) {
	legacy := StreamPath
	s.mu.RLock()
	if s.cfg.StreamPath != "" {
		legacy = s.cfg.StreamPath
	}
	s.mu.RUnlock()
	normalized, err := NormalizeTransport(tc, legacy)
	if err != nil {
		return TransportConfig{}, err
	}
	packetObfuscator, err := newQUICPacketObfuscator(normalized)
	if err != nil {
		return TransportConfig{}, err
	}
	s.mu.Lock()
	s.transport = normalized
	s.streamPath = normalized.Path
	s.cfg.Transport = normalized
	s.cfg.StreamPath = normalized.Path
	quicServer := s.quicServer
	s.mu.Unlock()
	if quicServer != nil {
		quicServer.replacePacketObfuscator(packetObfuscator)
	}
	return normalized, nil
}

func (s *Server) transportSnapshot() TransportConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.transport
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
		tc := s.transportSnapshot()
		if r.URL.Path == tc.Path && r.ProtoMajor == 2 && r.Method == http.MethodPost {
			switch tc.Mode {
			case TransportHTTPS:
				if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/octet-stream") {
					if clientID, ok := s.authenticateClient(r.Header.Get("Authorization")); ok {
						s.serveSession(w, r, clientID, tc.Mode)
						return
					}
				}
			case TransportGRPC:
				if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/grpc") {
					if clientID, ok := s.authenticateClient(r.Header.Get("Authorization")); ok {
						s.serveSession(w, r, clientID, tc.Mode)
						return
					}
				}
			}
		}
		if r.URL.Path == tc.Path && r.ProtoMajor == 1 && r.Method == http.MethodGet {
			upgrade := strings.ToLower(strings.TrimSpace(r.Header.Get("Upgrade")))
			connection := strings.ToLower(r.Header.Get("Connection"))
			if strings.Contains(connection, "upgrade") {
				valid := false
				switch tc.Mode {
				case TransportWS:
					valid = upgrade == "websocket" && r.Header.Get("Sec-WebSocket-Key") != "" && r.Header.Get("Sec-WebSocket-Version") == "13"
				case TransportHTTPUpgrade:
					valid = upgrade == "httpupgrade"
				}
				if valid {
					if clientID, ok := s.authenticateClient(r.Header.Get("Authorization")); ok {
						s.serveUpgrade(w, r, clientID, tc.Mode)
						return
					}
				}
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
}

func (s *serverHTTPStream) Read(p []byte) (int, error) {
	return s.r.Read(p)
}

func (s *serverHTTPStream) Write(p []byte) (int, error) {
	n, err := s.w.Write(p)
	if s.flusher != nil {
		s.flusher.Flush()
	}
	return n, err
}

func (s *serverHTTPStream) Close() error { return s.r.Close() }

// countingReadWriteCloser measures bytes at the outer carrier boundary. It is
// used for every carrier so observer traffic accounting does not depend on
// which framing (HTTP/2, gRPC messages, WebSocket, or HTTP Upgrade) is active.
type countingReadWriteCloser struct {
	io.ReadWriteCloser
	rx atomic.Uint64
	tx atomic.Uint64
}

func (c *countingReadWriteCloser) Read(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Read(p)
	if n > 0 {
		c.rx.Add(uint64(n))
	}
	return n, err
}

func (c *countingReadWriteCloser) Write(p []byte) (int, error) {
	n, err := c.ReadWriteCloser.Write(p)
	if n > 0 {
		c.tx.Add(uint64(n))
	}
	return n, err
}

func (s *Server) serveSession(w http.ResponseWriter, r *http.Request, clientID string, mode string) {
	// Sending response headers immediately lets the client's HTTP/2 RoundTrip
	// return while the two CONNECT-like halves exchange the inner handshake.
	contentType := "application/octet-stream"
	if mode == TransportGRPC {
		contentType = "application/grpc"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	rw := &serverHTTPStream{r: r.Body, w: w, flusher: flusher}
	if mode == TransportGRPC {
		// Strip gRPC's five-byte message prefix before counting, as the
		// original Observer wrapper did. Both the compatibility totals and
		// transport telemetry therefore measure LC-1 record bytes, not gRPC
		// message framing.
		records := &countingReadWriteCloser{ReadWriteCloser: &grpcPayloadStream{raw: rw}}
		s.serveCarrierCounted(records, mode)
		return
	}
	s.serveCarrier(rw, mode)
}

func (s *Server) serveCarrier(carrier io.ReadWriteCloser, mode string) {
	counted := &countingReadWriteCloser{ReadWriteCloser: carrier}
	s.serveCarrierCounted(counted, mode)
}

// serveCarrierCounted runs one admitted-carrier candidate. records counts
// LC-1 bytes at the record boundary for both telemetry and the compatible
// Observer totals.
func (s *Server) serveCarrierCounted(records *countingReadWriteCloser, mode string) {
	s.mu.RLock()
	allowedKeys := s.allowedKeys
	innerMLDSA := s.innerMLDSA
	s.mu.RUnlock()
	transport := s.transportSnapshot()
	conn, err := serverHandshake(records, ServerHandshakeConfig{
		ServerName:     s.cfg.ServerName,
		ServerPrivate:  s.identity,
		AllowedClients: allowedKeys,
		Shaping:        transport,
		InnerHybridPQ:  transport.InnerHybridPQ,
		InnerMLDSA:     innerMLDSA,
	})
	if err != nil {
		return
	}
	if mode == TransportQUIC && s.transportSnapshot().QUICDatagrams {
		if endpoint, ok := records.ReadWriteCloser.(nativeDatagramTransport); ok {
			conn.native = &countedNativeDatagrams{endpoint: endpoint, records: records}
			transport := s.transportSnapshot()
			conn.nativeFragmentSize = transport.QUICDatagramFragmentSize
			conn.nativeFragmentRedundancy = transport.QUICDatagramFragmentRedundancy
			conn.nativeDatagramFEC = transport.QUICDatagramFEC
			conn.nativeDatagramPadding = transport.QUICDatagramPadding
			conn.nativeDatagramJitter = time.Duration(transport.QUICDatagramJitterMS) * time.Millisecond
		}
	}
	// Count and publish a session only after the inner key exchange has named
	// an allowed client. In particular, QUIC has no outer ticket: its outer TLS
	// proves possession of the relay certificate, not the client's identity.
	s.mu.RLock()
	observer := s.observer
	s.mu.RUnlock()
	var revoked <-chan struct{}
	if access, ok := observer.(SessionAccess); ok {
		permit, admitted := access.AcquireSession(conn.clientID)
		if !admitted || permit == nil {
			if admitted {
				access.ReleaseSession(permit)
			}
			_ = conn.Close()
			return
		}
		defer access.ReleaseSession(permit)
		revoked = permit.Revoked()
	}
	// Only authenticated, admitted sessions contribute transport usage.
	// Finish the meter before releasing the admission permit so a rapid next
	// session never overlaps this one in the live snapshot.
	meter := s.beginTransport(mode, conn.clientID, records)
	if quota, ok := observer.(PayloadObserver); ok {
		meter.onPayload = quota.PayloadTransferred
	}
	if pacer, ok := observer.(PayloadPacer); ok {
		meter.onPace = pacer.PacePayload
	}
	defer s.finishTransport(meter)
	if observer != nil {
		observer.SessionOpened(conn.clientID)
		defer func() { observer.SessionClosed(conn.clientID, records.rx.Load(), records.tx.Load()) }()
	}
	hooks := sessionHooks{onOpen: s.handleOpen, onOpenUDP: s.handleOpenUDP}
	if conn.native != nil {
		hooks.onOpenNativeUDP = s.handleOpenNativeUDP
	}
	sess := newSession(conn, false, hooks)
	sess.telemetry = meter
	meter.done = sess.Closed()
	sess.start()
	if revoked == nil {
		<-sess.Closed()
	} else {
		select {
		case <-sess.Closed():
		case <-revoked:
			_ = sess.Close()
			<-sess.Closed()
		}
	}
	// net/http response writers are only valid while the handler is running.
	// Keep this handler alive until the record reader and all stream relays,
	// including their nested UDP reader goroutines, have fully returned.
	sess.wait()
}

func (s *Server) serveUpgrade(w http.ResponseWriter, r *http.Request, clientID, mode string) {
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "upgrade unavailable", http.StatusInternalServerError)
		return
	}
	raw, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}
	_ = raw.SetDeadline(time.Time{})
	closeRaw := true
	defer func() {
		if closeRaw {
			_ = raw.Close()
		}
	}()
	if mode == TransportWS {
		accept := wsAcceptKey(r.Header.Get("Sec-WebSocket-Key"))
		_, err = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)
	} else {
		_, err = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: httpupgrade\r\nConnection: Upgrade\r\n\r\n")
	}
	if err == nil {
		err = rw.Flush()
	}
	if err != nil {
		return
	}
	closeRaw = false
	var carrier io.ReadWriteCloser
	if mode == TransportWS {
		carrier = newWSConn(raw, rw.Reader, false)
	} else {
		carrier = &bufferedUpgradeConn{raw: raw, br: rw.Reader}
	}
	defer carrier.Close()
	s.serveCarrier(carrier, mode)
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
	s.handleUDPAssociation(st, false)
}

func (s *Server) handleOpenNativeUDP(st *Stream) {
	s.handleUDPAssociation(st, true)
}

func (s *Server) handleUDPAssociation(st *Stream, native bool) {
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
			if meter := st.sess.telemetry; meter != nil && meter.onPace != nil {
				granted, paceErr := meter.onPace(meter.clientID, uint64(n), true, st.Done())
				if paceErr != nil || granted != uint64(n) {
					select {
					case <-st.Done():
						// This association closed while its datagram was waiting.
						// Do not disturb other streams sharing the session.
					default:
						_ = st.sess.Close()
					}
					return
				}
			}
			payload := make([]byte, 0, len(source)+n)
			payload = append(payload, source...)
			payload = append(payload, buf[:n]...)
			if native {
				sent, sendErr := st.writeNativeDatagram(payload)
				if sendErr != nil {
					return
				}
				if !sent {
					// RFC 9221 datagrams cannot be fragmented. The current
					// path-MTU allowance may be smaller than maxFramePayload.
					continue
				}
			} else if writeErr := st.sess.conn.WriteFrame(FrameUDP, st.id, payload); writeErr != nil {
				return
			}
			if meter := st.sess.telemetry; meter != nil {
				if err := meter.addPayload(&meter.payloadTx, uint64(n)); err != nil {
					_ = st.sess.Close()
					return
				}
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
			if meter := st.sess.telemetry; meter != nil && meter.onPace != nil {
				datagram := uint64(len(payload) - used)
				granted, paceErr := meter.onPace(meter.clientID, datagram, true, st.Done())
				if paceErr != nil || granted != datagram {
					select {
					case <-st.Done():
						return
					default:
						_ = st.sess.Close()
					}
					return
				}
			}
			// Datagram boundaries are retained; a full send buffer may drop.
			written, _ := udp.WriteToUDP(payload[used:], dst)
			if written > 0 {
				if meter := st.sess.telemetry; meter != nil {
					if err := meter.addPayload(&meter.payloadRx, uint64(written)); err != nil {
						_ = st.sess.Close()
						return
					}
				}
			}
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
		var err error
		if meter := st.sess.telemetry; meter != nil {
			_, err = copyPayload(st, conn, meter, &meter.payloadTx, st.Done())
		} else {
			_, err = io.Copy(st, conn)
		}
		if err != nil {
			_ = st.Close()
			_ = conn.Close()
			return
		}
		_ = st.CloseWrite()
	}()
	go func() {
		defer wg.Done()
		var err error
		if meter := st.sess.telemetry; meter != nil {
			_, err = copyPayload(conn, st, meter, &meter.payloadRx, st.Done())
		} else {
			_, err = io.Copy(conn, st)
		}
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
