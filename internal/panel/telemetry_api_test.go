package panel

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

func TestOverviewAndClientDTOsExposeRelayAccounting(t *testing.T) {
	api := newTestAPI(t, t.TempDir())
	if status, _, body := api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	create := func(name string) createdResponse {
		status, _, body := api.request(http.MethodPost, "/api/clients", map[string]any{"name": name})
		if status != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, status, body)
		}
		return decodeBody[createdResponse](t, body)
	}
	active := create("Measured client")
	idle := create("Idle client")

	// Use the real relay handler and its generated certificate. An ephemeral
	// listener keeps the test inside the package's loopback-only fixture.
	ts := httptest.NewUnstartedServer(api.app.RelayHandler())
	ts.EnableHTTP2 = true
	relayTLS := api.app.TLSConfig()
	relayTLS.NextProtos = []string{"h2", "http/1.1"}
	ts.TLS = relayTLS
	ts.StartTLS()
	t.Cleanup(ts.Close)

	// Export and unpack the same bundle a browser user downloads, then run
	// the real client against the API-owned relay.
	status, _, archive := api.request(http.MethodGet, "/api/clients/"+active.Client.ID+"/bundle", nil)
	if status != http.StatusOK {
		t.Fatalf("bundle: %d", status)
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	clientDir := t.TempDir()
	for _, file := range zr.File {
		if file.Name != "client.json" && file.Name != "client.key" && file.Name != "ca.pem" {
			continue
		}
		rc, openErr := file.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		data, readErr := io.ReadAll(rc)
		_ = rc.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if writeErr := os.WriteFile(filepath.Join(clientDir, file.Name), data, 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	cc, err := lc.LoadClientConfig(filepath.Join(clientDir, "client.json"))
	if err != nil {
		t.Fatal(err)
	}
	cc.ServerURL = ts.URL + cc.Transport.Path
	client, err := lc.NewClient(cc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	proxyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	serveCtx, stopServe := context.WithCancel(context.Background())
	t.Cleanup(stopServe)
	go func() { _ = client.Serve(serveCtx, proxyListener) }()

	echoListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echoListener.Close() })
	go func() {
		for {
			conn, acceptErr := echoListener.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	proxyConn, err := net.DialTimeout("tcp", proxyListener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = proxyConn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err = proxyConn.Write([]byte{5, 1, 0}); err != nil {
		t.Fatal(err)
	}
	greeting := make([]byte, 2)
	if _, err = io.ReadFull(proxyConn, greeting); err != nil || greeting[0] != 5 || greeting[1] != 0 {
		t.Fatalf("SOCKS greeting %x: %v", greeting, err)
	}
	host, portText, err := net.SplitHostPort(echoListener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(host).To4()
	port, err := strconv.Atoi(portText)
	if err != nil || ip == nil {
		t.Fatalf("echo address %q: %v", echoListener.Addr(), err)
	}
	request := []byte{5, 1, 0, 1}
	request = append(request, ip...)
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(port))
	request = append(request, portBytes[:]...)
	if _, err = proxyConn.Write(request); err != nil {
		t.Fatal(err)
	}
	replyHead := make([]byte, 4)
	if _, err = io.ReadFull(proxyConn, replyHead); err != nil || replyHead[0] != 5 || replyHead[1] != 0 {
		t.Fatalf("SOCKS connect reply %x: %v", replyHead, err)
	}
	replyTail := 6 // Four-byte IPv4 address plus two-byte port.
	if replyHead[3] == 3 {
		length := make([]byte, 1)
		if _, err = io.ReadFull(proxyConn, length); err != nil {
			t.Fatal(err)
		}
		replyTail = int(length[0]) + 2
	} else if replyHead[3] == 4 {
		replyTail = 16 + 2
	}
	if _, err = io.ReadFull(proxyConn, make([]byte, replyTail)); err != nil {
		t.Fatal(err)
	}
	_ = proxyConn.SetDeadline(time.Now().Add(20 * time.Second))
	payload := make([]byte, 32*1024+19)
	for i := range payload {
		payload[i] = byte((i*37 + 11) % 251)
	}
	writeDone := make(chan error, 1)
	go func() {
		_, writeErr := proxyConn.Write(payload)
		writeDone <- writeErr
	}()
	echoed := make([]byte, len(payload))
	if _, err = io.ReadFull(proxyConn, echoed); err != nil {
		t.Fatalf("echo read: %v", err)
	}
	if err = <-writeDone; err != nil {
		t.Fatalf("echo write: %v", err)
	}
	if !bytes.Equal(echoed, payload) {
		t.Fatal("echo payload changed in transit")
	}
	_ = proxyConn.Close()
	_ = client.Close()

	// Teardown is asynchronous on the relay. Poll the authenticated HTTP API
	// until the session is archived, then check both response shapes.
	var rawOverview []byte
	var overview overviewResponse
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, _, rawOverview = api.request(http.MethodGet, "/api/overview", nil)
		if status != http.StatusOK {
			t.Fatalf("overview: %d %s", status, rawOverview)
		}
		overview = decodeBody[overviewResponse](t, rawOverview)
		row := usageForPanelMode(t, overview.TransportUsage, lc.TransportHTTPS)
		if row.Accepted == 1 && row.Active == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("overview counters did not archive: %+v", overview.TransportUsage)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(string(rawOverview), `"payload_rx_bytes"`) || !strings.Contains(string(rawOverview), `"overhead_tx_bytes"`) {
		t.Fatalf("overview JSON lacks explicit payload/overhead fields: %s", rawOverview)
	}
	payloadBytes := uint64(len(payload))
	if overview.Traffic.PayloadRxBytes != payloadBytes || overview.Traffic.PayloadTxBytes != payloadBytes {
		t.Fatalf("overview payload totals = %+v, want %d each direction", overview.Traffic, payloadBytes)
	}
	requirePanelAccounting(t, usageForPanelMode(t, overview.TransportUsage, lc.TransportHTTPS), payloadBytes)
	for _, row := range overview.TransportUsage {
		if row.Mode != lc.TransportHTTPS && row.PayloadRxBytes+row.PayloadTxBytes+uint64(row.Accepted) != 0 {
			t.Fatalf("unselected carrier gained usage: %+v", row)
		}
	}

	status, _, rawClients := api.request(http.MethodGet, "/api/clients", nil)
	if status != http.StatusOK || !strings.Contains(string(rawClients), `"transport_traffic"`) {
		t.Fatalf("clients response lacks transport breakdown: %d %s", status, rawClients)
	}
	list := decodeBody[struct {
		Clients []clientDTO `json:"clients"`
	}](t, rawClients)
	var gotActive, gotIdle *clientDTO
	for i := range list.Clients {
		switch list.Clients[i].ID {
		case active.Client.ID:
			gotActive = &list.Clients[i]
		case idle.Client.ID:
			gotIdle = &list.Clients[i]
		}
	}
	if gotActive == nil || gotIdle == nil {
		t.Fatalf("clients response lost identities: %+v", list.Clients)
	}
	if gotActive.PayloadRxBytes != payloadBytes || gotActive.PayloadTxBytes != payloadBytes {
		t.Fatalf("active client payload = %+v, want %d each direction", gotActive, payloadBytes)
	}
	if len(gotActive.TransportTraffic) != len(overview.TransportUsage) {
		t.Fatalf("client rows = %d, overview rows = %d", len(gotActive.TransportTraffic), len(overview.TransportUsage))
	}
	for i, row := range gotActive.TransportTraffic {
		if row.Mode != overview.TransportUsage[i].Mode {
			t.Fatalf("client row order differs at %d: %q vs %q", i, row.Mode, overview.TransportUsage[i].Mode)
		}
		if row.Mode == lc.TransportHTTPS {
			requirePanelAccounting(t, row, payloadBytes)
			if row.Accepted != 1 || row.Active != 0 {
				t.Fatalf("HTTPS client session state = %+v", row)
			}
		} else if row.Accepted != 0 || row.RecordRxBytes+row.RecordTxBytes+row.PayloadRxBytes+row.PayloadTxBytes+uint64(row.Active) != 0 {
			t.Fatalf("unexpected client usage on %s: %+v", row.Mode, row)
		}
	}
	if gotIdle.Accepted() != 0 {
		t.Fatalf("idle client was charged traffic: %+v", gotIdle)
	}
}

func TestRootlessBundleAdvertisesRelayPort(t *testing.T) {
	for _, tc := range []struct{ host, listen, authority, serverName string }{
		{"relay.example.test", ":443", "relay.example.test", "relay.example.test"},
		{"relay.example.test", ":8443", "relay.example.test:8443", "relay.example.test"},
		{"203.0.113.8", ":8443", "203.0.113.8:8443", "203.0.113.8"},
		{"2001:db8::8", ":8443", "[2001:db8::8]:8443", "2001:db8::8"},
	} {
		authority, serverName := relayAuthority(tc.host, tc.listen)
		if authority != tc.authority || serverName != tc.serverName {
			t.Fatalf("relayAuthority(%q, %q) = %q, %q; want %q, %q", tc.host, tc.listen, authority, serverName, tc.authority, tc.serverName)
		}
	}

	dir := t.TempDir()
	app, err := NewApp(Options{DataDir: dir, Host: "relay.example.test", RelayListen: ":8443", Version: "test", Profile: "rootless"})
	if err != nil {
		t.Fatalf("rootless NewApp: %v", err)
	}
	api := &testAPI{t: t, srv: httptest.NewServer(app.PanelHandler()), app: app, http: &http.Client{}}
	t.Cleanup(api.srv.Close)
	t.Cleanup(app.Close)
	if status, _, body := api.request(http.MethodPost, "/api/setup", passwordRequest{Password: "correct horse battery staple"}); status != http.StatusCreated {
		t.Fatalf("setup: %d %s", status, body)
	}
	status, _, body := api.request(http.MethodPost, "/api/clients", map[string]any{"name": "Portable client"})
	if status != http.StatusCreated {
		t.Fatalf("create: %d %s", status, body)
	}
	created := decodeBody[createdResponse](t, body)
	status, _, archive := api.request(http.MethodGet, "/api/clients/"+created.Client.ID+"/bundle", nil)
	if status != http.StatusOK {
		t.Fatalf("bundle: %d %s", status, archive)
	}
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	var bundled lc.ClientConfig
	found := false
	for _, file := range zr.File {
		if file.Name != "client.json" {
			continue
		}
		rc, openErr := file.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		decodeErr := json.NewDecoder(rc).Decode(&bundled)
		_ = rc.Close()
		if decodeErr != nil {
			t.Fatal(decodeErr)
		}
		found = true
	}
	if !found {
		t.Fatal("bundle has no client.json")
	}
	overview := decodeBody[overviewResponse](t, api.mustGet(http.MethodGet, "/api/overview"))
	if bundled.ServerURL != "https://relay.example.test:8443"+overview.StreamPath || bundled.ServerName != "relay.example.test" {
		t.Fatalf("rootless bundle does not identify its non-default relay port: url=%q server_name=%q", bundled.ServerURL, bundled.ServerName)
	}
}

func (a *testAPI) mustGet(method, path string) []byte {
	a.t.Helper()
	status, _, body := a.request(method, path, nil)
	if status != http.StatusOK {
		a.t.Fatalf("%s %s: %d %s", method, path, status, body)
	}
	return body
}

func usageForPanelMode(t *testing.T, rows []lc.TransportUsage, mode string) lc.TransportUsage {
	t.Helper()
	for _, row := range rows {
		if row.Mode == mode {
			return row
		}
	}
	t.Fatalf("missing %s row: %+v", mode, rows)
	return lc.TransportUsage{}
}

func requirePanelAccounting(t *testing.T, row lc.TransportUsage, payload uint64) {
	t.Helper()
	// Accepted counts sessions, not bytes; no portable method exists on the
	// DTO, so this check is deliberately limited to byte fields.
	_ = row.Accepted
	if row.PayloadRxBytes != payload || row.PayloadTxBytes != payload {
		t.Fatalf("payload rx/tx = %d/%d, want %d each: %+v", row.PayloadRxBytes, row.PayloadTxBytes, payload, row)
	}
	if row.RecordRxBytes <= row.PayloadRxBytes || row.RecordTxBytes <= row.PayloadTxBytes {
		t.Fatalf("LC record bytes must exceed payload: %+v", row)
	}
	if row.OverheadRxBytes != row.RecordRxBytes-row.PayloadRxBytes || row.OverheadTxBytes != row.RecordTxBytes-row.PayloadTxBytes {
		t.Fatalf("overhead does not reconcile: %+v", row)
	}
}

func (c clientDTO) Accepted() uint64 {
	var total uint64
	for _, row := range c.TransportTraffic {
		total += row.Accepted
	}
	return total
}
