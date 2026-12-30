package lc

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	quic "github.com/quic-go/quic-go"
)

type probeOutcome struct {
	elapsed time.Duration
	err     error
}

func trustProbeServer(t *testing.T, cc ClientConfig, ts *httptest.Server) {
	t.Helper()
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err := os.WriteFile(cc.CAFile, certPEM, 0o600); err != nil {
		t.Fatalf("trust probe server: %v", err)
	}
}

func startSilentH2Probe(t *testing.T, mode, fingerprint string) (*Client, <-chan struct{}) {
	t.Helper()
	cc, _ := startFleetChildConfig(t)
	started := make(chan struct{})
	var once sync.Once
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		// Send response headers, then deliberately never send an LC-1 server
		// hello or any response DATA. The client's inner read must be cancelable.
		if mode == TransportGRPC {
			w.Header().Set("Content-Type", "application/grpc")
		}
		w.WriteHeader(http.StatusOK)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		_, _ = io.Copy(io.Discard, r.Body)
	}))
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	trustProbeServer(t, cc, ts)
	cc.ServerURL = ts.URL + StreamPath
	cc.Transport = TransportConfig{Mode: mode, Path: StreamPath, Fingerprint: fingerprint}
	client, err := NewClient(cc)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, started
}

func startSilentUpgradeProbe(t *testing.T, mode, fingerprint string) (*Client, <-chan struct{}) {
	t.Helper()
	cc, _ := startFleetChildConfig(t)
	started := make(chan struct{})
	var once sync.Once
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(started) })
		// The real TLS handshake and Upgrade request arrive, but the server
		// withholds the HTTP 101 response and the LC-1 hello.
		<-r.Context().Done()
	}))
	ts.StartTLS()
	t.Cleanup(ts.Close)
	trustProbeServer(t, cc, ts)
	cc.ServerURL = ts.URL + StreamPath
	cc.Transport = TransportConfig{Mode: mode, Path: StreamPath, Fingerprint: fingerprint}
	client, err := NewClient(cc)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, started
}

func startSilentQUICProbe(t *testing.T, fingerprint string) (*Client, <-chan struct{}) {
	t.Helper()
	cc, _ := startFleetChildConfig(t)
	started := make(chan struct{})
	var once sync.Once
	certSource := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(certSource.Close)
	serverTLS := certSource.TLS.Clone()
	serverTLS.MinVersion = tls.VersionTLS13
	serverTLS.NextProtos = []string{QUICALPN}
	listener, err := quic.ListenAddr("127.0.0.1:0", serverTLS, nil)
	if err != nil {
		t.Fatalf("listen silent QUIC: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, acceptErr := listener.Accept(ctx)
			if acceptErr != nil {
				return
			}
			go func(conn *quic.Conn) {
				stream, streamErr := conn.AcceptStream(ctx)
				if streamErr != nil {
					_ = conn.CloseWithError(quicNoError, "probe test cleanup")
					return
				}
				// QUIC/TLS and the LC stream are established; withhold the
				// inner LC-1 hello and drain whatever the client sends.
				once.Do(func() { close(started) })
				_, _ = io.Copy(io.Discard, stream)
				_ = conn.CloseWithError(quicNoError, "probe test finished")
			}(conn)
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = listener.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	trustProbeServer(t, cc, certSource)
	addr := listener.Addr().(*net.UDPAddr)
	cc.ServerURL = "https://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(addr.Port)) + StreamPath
	cc.Transport = TransportConfig{Mode: TransportQUIC, Path: StreamPath, Fingerprint: fingerprint}
	client, err := NewClient(cc)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, started
}

func TestProbeHandshakeAcrossCarriers(t *testing.T) {
	cases := []struct {
		mode        string
		fingerprint string
	}{
		{TransportHTTPS, FingerprintGo},
		{TransportGRPC, FingerprintChrome},
		{TransportWS, FingerprintFirefox},
		{TransportHTTPUpgrade, FingerprintGo},
		{TransportQUIC, FingerprintGo},
	}
	for _, tc := range cases {
		t.Run(tc.mode+"/"+tc.fingerprint, func(t *testing.T) {
			_, relay, client := startTransportIntegrationWithClient(t, tc.mode, tc.fingerprint)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			elapsed, err := client.ProbeHandshake(ctx)
			if err != nil {
				t.Fatalf("ProbeHandshake: %v", err)
			}
			if elapsed <= 0 || elapsed > 10*time.Second {
				t.Fatalf("probe duration = %s", elapsed)
			}
			client.mu.Lock()
			reused := client.sess != nil
			client.mu.Unlock()
			if reused {
				t.Fatal("probe installed its temporary session as the shared proxy session")
			}
			// The client completes the mutually authenticated handshake, then
			// closes its temporary session. Admission is accounted by the
			// server's independent session goroutine, which can observe the
			// finished handshake just after ProbeHandshake has already returned.
			// Wait briefly for that cumulative admission record rather than
			// turning scheduler timing into a flaky carrier-specific failure.
			deadline := time.Now().Add(3 * time.Second)
			for {
				var accepted uint64
				for _, usage := range relay.TransportUsage() {
					if usage.Mode == tc.mode {
						accepted = usage.Accepted
					}
				}
				if accepted > 0 {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("relay did not admit the authenticated %s probe session", tc.mode)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestProbeControlSamplesAcrossCarriers(t *testing.T) {
	cases := []struct {
		mode        string
		fingerprint string
	}{
		{TransportHTTPS, FingerprintGo},
		{TransportGRPC, FingerprintChrome},
		{TransportWS, FingerprintFirefox},
		{TransportHTTPUpgrade, FingerprintGo},
		{TransportQUIC, FingerprintGo},
	}
	for _, tc := range cases {
		t.Run(tc.mode+"/"+tc.fingerprint, func(t *testing.T) {
			_, _, client := startTransportIntegrationWithClient(t, tc.mode, tc.fingerprint)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			result, err := client.ProbeControl(ctx, MaxProbeSamples)
			if err != nil {
				t.Fatalf("ProbeControl: %v", err)
			}
			if result.FirstReply <= 0 || result.FirstReply > 10*time.Second {
				t.Fatalf("first reply duration = %s", result.FirstReply)
			}
			if len(result.RTT) != MaxProbeSamples {
				t.Fatalf("RTT sample count = %d, want %d", len(result.RTT), MaxProbeSamples)
			}
			for i, rtt := range result.RTT {
				if rtt <= 0 || rtt > 10*time.Second {
					t.Fatalf("RTT sample %d = %s", i, rtt)
				}
			}
			client.mu.Lock()
			reused := client.sess != nil
			client.mu.Unlock()
			if reused {
				t.Fatal("multi-sample probe installed its temporary session as the shared proxy session")
			}
		})
	}
}

func TestProbeControlRejectsInvalidSampleCounts(t *testing.T) {
	var client Client
	for _, samples := range []int{-1, 0, MaxProbeSamples + 1} {
		result, err := client.ProbeControl(context.Background(), samples)
		if err == nil || !strings.Contains(err.Error(), "probe samples") {
			t.Errorf("ProbeControl(%d) error = %v", samples, err)
		}
		if result.FirstReply != 0 || len(result.RTT) != 0 {
			t.Errorf("ProbeControl(%d) returned measurements for invalid input: %+v", samples, result)
		}
	}
}

func TestProbeHandshakeCancellationAcrossCarriers(t *testing.T) {
	cases := []struct {
		name        string
		mode        string
		fingerprint string
	}{
		{"https", TransportHTTPS, FingerprintGo},
		{"grpc-utls", TransportGRPC, FingerprintChrome},
		{"ws-utls", TransportWS, FingerprintChrome},
		{"httpupgrade", TransportHTTPUpgrade, FingerprintGo},
		{"quic", TransportQUIC, FingerprintGo},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var client *Client
			var started <-chan struct{}
			switch tc.mode {
			case TransportHTTPS, TransportGRPC:
				client, started = startSilentH2Probe(t, tc.mode, tc.fingerprint)
			case TransportWS, TransportHTTPUpgrade:
				client, started = startSilentUpgradeProbe(t, tc.mode, tc.fingerprint)
			default:
				client, started = startSilentQUICProbe(t, tc.fingerprint)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			result := make(chan probeOutcome, 1)
			go func() {
				elapsed, err := client.ProbeHandshake(ctx)
				result <- probeOutcome{elapsed: elapsed, err: err}
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("probe never reached the silent carrier handshake")
			}
			select {
			case got := <-result:
				if !errors.Is(got.err, context.DeadlineExceeded) {
					t.Fatalf("probe error = %v, want context.DeadlineExceeded", got.err)
				}
				if got.elapsed <= 0 || got.elapsed > 3*time.Second {
					t.Fatalf("canceled probe returned after %s", got.elapsed)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("canceled probe remained blocked")
			}
		})
	}
}

func TestProbeWaiterCancelsAndCloseInterruptsDial(t *testing.T) {
	client, started := startSilentH2Probe(t, TransportHTTPS, FingerprintGo)
	first := make(chan probeOutcome, 1)
	go func() {
		elapsed, err := client.ProbeHandshake(context.Background())
		first <- probeOutcome{elapsed: elapsed, err: err}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first probe never reached the silent relay")
	}
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancelWait()
	waitStart := time.Now()
	_, err := client.ProbeHandshake(waitCtx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued probe error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(waitStart); elapsed > 2*time.Second {
		t.Fatalf("queued probe cancellation took %s", elapsed)
	}
	closeDone := make(chan error, 1)
	go func() { closeDone <- client.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close blocked on the in-flight handshake")
	}
	select {
	case got := <-first:
		if !errors.Is(got.err, net.ErrClosed) {
			t.Fatalf("in-flight probe error after Close = %v, want net.ErrClosed", got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not interrupt the in-flight probe")
	}
	if _, err := client.ProbeHandshake(context.Background()); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("probe after Close error = %v, want net.ErrClosed", err)
	}
}

func TestLivenessFramesValidateRoleShapeAndBuffer(t *testing.T) {
	nonce := []byte("0123456789abcdef")
	if len(nonce) != probeNonceSize {
		t.Fatal("test nonce has wrong length")
	}
	server := &Session{}
	client := &Session{roleClient: true, pong: make(chan []byte, 1)}
	bad := []struct {
		name   string
		target *Session
		frame  Frame
	}{
		{"client sends ping", client, Frame{Type: FramePing, Payload: nonce}},
		{"ping has flags", server, Frame{Type: FramePing, Flags: 1, Payload: nonce}},
		{"ping has stream id", server, Frame{Type: FramePing, StreamID: 1, Payload: nonce}},
		{"ping is short", server, Frame{Type: FramePing, Payload: nonce[:len(nonce)-1]}},
		{"ping is long", server, Frame{Type: FramePing, Payload: append(append([]byte{}, nonce...), 0)}},
		{"server sends pong", server, Frame{Type: FramePong, Payload: nonce}},
		{"pong has flags", client, Frame{Type: FramePong, Flags: 1, Payload: nonce}},
		{"pong has stream id", client, Frame{Type: FramePong, StreamID: 1, Payload: nonce}},
		{"pong is short", client, Frame{Type: FramePong, Payload: nonce[:len(nonce)-1]}},
		{"pong is long", client, Frame{Type: FramePong, Payload: append(append([]byte{}, nonce...), 0)}},
	}
	for _, tc := range bad {
		if err := tc.target.handleFrame(tc.frame); err == nil {
			t.Errorf("%s was accepted", tc.name)
		}
	}
	// A valid reply is copied out of the record layer and delivered once.
	if err := client.handleFrame(Frame{Type: FramePong, Payload: nonce}); err != nil {
		t.Fatalf("valid PONG rejected: %v", err)
	}
	nonce[0] ^= 0xff
	if got := <-client.pong; !bytes.Equal(got, []byte("0123456789abcdef")) {
		t.Fatalf("delivered PONG = %q", got)
	}
	// Unsolicited replies are bounded: they neither block the reader nor
	// accumulate without a matching probe.
	for i := 0; i < 3; i++ {
		if err := client.handleFrame(Frame{Type: FramePong, Payload: nonce}); err != nil {
			t.Fatalf("shape-valid unsolicited PONG rejected: %v", err)
		}
	}
	if len(client.pong) != 1 {
		t.Fatalf("buffered PONG count = %d, want 1", len(client.pong))
	}
}
