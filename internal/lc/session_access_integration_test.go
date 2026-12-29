package lc

import (
	"bytes"
	"context"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// scriptedAccess is an in-memory SessionAccess controller for exercising the
// carrier lifecycle independently of the panel's persistent policy store.
type scriptedAccess struct {
	mu       sync.Mutex
	enabled  bool
	max      int
	known    map[*scriptedPermit]string
	active   map[*scriptedPermit]struct{}
	acquired int
	rejected int
	released int
	opened   int
	closed   int
}

type scriptedPermit struct {
	id   string
	done chan struct{}
	once sync.Once
}

func (p *scriptedPermit) Revoked() <-chan struct{} { return p.done }
func (p *scriptedPermit) revoke()                  { p.once.Do(func() { close(p.done) }) }

type scriptedAccessSnapshot struct {
	acquired, rejected, released, opened, closed, active int
}

func newScriptedAccess(enabled bool, max int) *scriptedAccess {
	return &scriptedAccess{enabled: enabled, max: max, known: make(map[*scriptedPermit]string), active: make(map[*scriptedPermit]struct{})}
}

func (a *scriptedAccess) AcquireSession(clientID string) (SessionPermit, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.enabled || (a.max > 0 && len(a.active) >= a.max) {
		a.rejected++
		return nil, false
	}
	p := &scriptedPermit{id: clientID, done: make(chan struct{})}
	a.known[p] = clientID
	a.active[p] = struct{}{}
	a.acquired++
	return p, true
}

func (a *scriptedAccess) ReleaseSession(permit SessionPermit) {
	p, ok := permit.(*scriptedPermit)
	if !ok || p == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, known := a.known[p]; !known {
		return
	}
	delete(a.known, p)
	delete(a.active, p)
	p.revoke()
	a.released++
}

func (a *scriptedAccess) SessionOpened(string) {
	a.mu.Lock()
	a.opened++
	a.mu.Unlock()
}

func (a *scriptedAccess) SessionClosed(string, uint64, uint64) {
	a.mu.Lock()
	a.closed++
	a.mu.Unlock()
}

func (a *scriptedAccess) setEnabled(enabled bool) {
	a.mu.Lock()
	a.enabled = enabled
	a.mu.Unlock()
}

func (a *scriptedAccess) revokeAll() {
	a.mu.Lock()
	for p := range a.active {
		delete(a.active, p)
		p.revoke()
	}
	a.mu.Unlock()
}

func (a *scriptedAccess) snapshot() scriptedAccessSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	return scriptedAccessSnapshot{
		acquired: a.acquired, rejected: a.rejected, released: a.released,
		opened: a.opened, closed: a.closed, active: len(a.active),
	}
}

func (a *scriptedAccess) waitFor(t *testing.T, description string, ready func(scriptedAccessSnapshot) bool) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		state := a.snapshot()
		if ready(state) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; state=%+v", description, state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func startGateIntegration(t *testing.T, access *scriptedAccess) ClientConfig {
	t.Helper()
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	relay.SetObserver(access)
	ts := httptest.NewUnstartedServer(relay.Handler())
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)

	cc, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cc.ServerURL = ts.URL + StreamPath
	cc.ServerName = "example.com"
	cc.CAFile = filepath.Join(dir, "test-ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err := os.WriteFile(cc.CAFile, certPEM, 0o600); err != nil {
		t.Fatalf("write test CA: %v", err)
	}
	return cc
}

func startGateClient(t *testing.T, cfg ClientConfig) (string, *Client) {
	t.Helper()
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = client.Close()
		t.Fatalf("SOCKS listener: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		_ = client.Close()
		cancel()
		_ = listener.Close()
	})
	go func() { _ = client.Serve(ctx, listener) }()
	return listener.Addr().String(), client
}

func assertEcho(t *testing.T, conn net.Conn, text string) {
	t.Helper()
	payload := []byte(text)
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set echo deadline: %v", err)
	}
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write echo payload: %v", err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read echo payload: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		t.Fatalf("clear echo deadline: %v", err)
	}
}

func TestRelayEnforcesSessionAccessAndRevokesTraffic(t *testing.T) {
	access := newScriptedAccess(true, 1)
	cfg := startGateIntegration(t, access)
	echoAddr := startTCPEcho(t)

	firstProxy, firstClient := startGateClient(t, cfg)
	firstConn, err := dialSOCKSConnect(firstProxy, echoAddr, 8*time.Second)
	if err != nil {
		t.Fatalf("admitted client did not establish a relay session: %v", err)
	}
	defer firstConn.Close()
	assertEcho(t, firstConn, "before-revoke")
	access.waitFor(t, "first admitted session", func(s scriptedAccessSnapshot) bool {
		return s.acquired == 1 && s.opened == 1 && s.active == 1
	})

	secondProxy, secondClient := startGateClient(t, cfg)
	if denied, err := dialSOCKSConnect(secondProxy, echoAddr, 5*time.Second); err == nil {
		_ = denied.Close()
		t.Fatal("a second session was admitted despite the limit of one")
	}
	access.waitFor(t, "rejected excess session", func(s scriptedAccessSnapshot) bool { return s.rejected >= 1 })
	if state := access.snapshot(); state.opened != 1 || state.acquired != 1 || state.active != 1 {
		t.Fatalf("rejected carrier reached the opened-session path: %+v", state)
	}
	_ = secondClient.Close()

	access.revokeAll()
	if err := firstConn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set revoked-stream deadline: %v", err)
	}
	if n, err := firstConn.Read(make([]byte, 1)); err == nil {
		t.Fatalf("revoked stream delivered %d bytes instead of closing", n)
	}
	_ = firstConn.Close()
	_ = firstClient.Close()
	access.waitFor(t, "relay teardown and permit release", func(s scriptedAccessSnapshot) bool {
		return s.closed == 1 && s.released == 1 && s.active == 0
	})

	// A released slot is reusable, including when the new admission is a
	// different client instance after the first one has gone away.
	thirdProxy, thirdClient := startGateClient(t, cfg)
	thirdConn, err := dialSOCKSConnect(thirdProxy, echoAddr, 8*time.Second)
	if err != nil {
		t.Fatalf("released slot was not reusable: %v", err)
	}
	defer thirdConn.Close()
	assertEcho(t, thirdConn, "after-release")
	access.waitFor(t, "replacement admitted session", func(s scriptedAccessSnapshot) bool {
		return s.acquired == 2 && s.opened == 2 && s.active == 1
	})

	// Disabling future admission must not interrupt an already admitted
	// session; the admitted stream continues to carry data in both directions.
	access.setEnabled(false)
	fourthProxy, fourthClient := startGateClient(t, cfg)
	if denied, err := dialSOCKSConnect(fourthProxy, echoAddr, 5*time.Second); err == nil {
		_ = denied.Close()
		t.Fatal("a disabled client was admitted")
	}
	assertEcho(t, thirdConn, "still-connected-while-disabled")
	if state := access.snapshot(); state.acquired != 2 || state.opened != 2 || state.released != 1 {
		t.Fatalf("disabling disturbed an existing session: %+v", state)
	}
	_ = fourthClient.Close()
	_ = thirdClient.Close()
	access.waitFor(t, "final teardown", func(s scriptedAccessSnapshot) bool {
		return s.closed == 2 && s.released == 2 && s.active == 0
	})
}
