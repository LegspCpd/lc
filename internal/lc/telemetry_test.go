package lc

import (
	"bytes"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func usageForMode(t *testing.T, rows []TransportUsage, mode string) TransportUsage {
	t.Helper()
	for _, row := range rows {
		if row.Mode == mode {
			return row
		}
	}
	t.Fatalf("transport usage has no row for %q: %+v", mode, rows)
	return TransportUsage{}
}

func requireZeroUsage(t *testing.T, usage TransportUsage) {
	t.Helper()
	if usage.Active != 0 || usage.Accepted != 0 || usage.RecordRxBytes != 0 || usage.RecordTxBytes != 0 ||
		usage.PayloadRxBytes != 0 || usage.PayloadTxBytes != 0 || usage.OverheadRxBytes != 0 || usage.OverheadTxBytes != 0 {
		t.Fatalf("expected an empty usage row, got %+v", usage)
	}
}

func TestTransportUsageLiveAndArchivedTotals(t *testing.T) {
	server := &Server{
		usage:          make(map[string]*transportUsage),
		clientUsage:    make(map[string]map[string]*transportUsage),
		liveTransports: make(map[*transportSession]struct{}),
	}
	firstWire := &countingReadWriteCloser{}
	firstWire.rx.Store(1300)
	firstWire.tx.Store(1700)
	first := server.beginTransport(TransportWS, "client-a", firstWire)
	first.payloadRx.Add(1000)
	first.payloadTx.Add(1100)

	live := usageForMode(t, server.TransportUsage(), TransportWS)
	if live.Active != 1 || live.Accepted != 1 || live.RecordRxBytes != 1300 || live.RecordTxBytes != 1700 ||
		live.PayloadRxBytes != 1000 || live.PayloadTxBytes != 1100 || live.OverheadRxBytes != 300 || live.OverheadTxBytes != 600 {
		t.Fatalf("live relay usage = %+v", live)
	}
	clientLive := usageForMode(t, server.ClientTransportUsage("client-a"), TransportWS)
	if clientLive != live {
		t.Fatalf("live client usage %+v differs from relay usage %+v", clientLive, live)
	}
	requireZeroUsage(t, usageForMode(t, server.TransportUsage(), TransportGRPC))
	requireZeroUsage(t, usageForMode(t, server.ClientTransportUsage("client-b"), TransportWS))
	requireZeroUsage(t, usageForMode(t, server.ClientTransportUsage("unknown"), TransportHTTPS))

	firstWire.rx.Add(21)
	firstWire.tx.Add(40)
	first.payloadRx.Add(25)
	first.payloadTx.Add(35)
	server.finishTransport(first)
	server.finishTransport(first) // teardown must not archive the same bytes twice
	archived := usageForMode(t, server.TransportUsage(), TransportWS)
	if archived.Active != 0 || archived.Accepted != 1 || archived.RecordRxBytes != 1321 || archived.RecordTxBytes != 1740 ||
		archived.PayloadRxBytes != 1025 || archived.PayloadTxBytes != 1135 || archived.OverheadRxBytes != 296 || archived.OverheadTxBytes != 605 {
		t.Fatalf("archived relay usage = %+v", archived)
	}
	if got := usageForMode(t, server.ClientTransportUsage("client-a"), TransportWS); got != archived {
		t.Fatalf("archived client usage %+v differs from relay usage %+v", got, archived)
	}

	secondWire := &countingReadWriteCloser{}
	secondWire.rx.Store(500)
	secondWire.tx.Store(450)
	second := server.beginTransport(TransportWS, "client-a", secondWire)
	second.payloadRx.Add(100)
	second.payloadTx.Add(90)
	duringSecond := usageForMode(t, server.TransportUsage(), TransportWS)
	if duringSecond.Active != 1 || duringSecond.Accepted != 2 || duringSecond.RecordRxBytes != 1821 || duringSecond.RecordTxBytes != 2190 ||
		duringSecond.PayloadRxBytes != 1125 || duringSecond.PayloadTxBytes != 1225 || duringSecond.OverheadRxBytes != 696 || duringSecond.OverheadTxBytes != 965 {
		t.Fatalf("usage with a second live session = %+v", duringSecond)
	}
	server.finishTransport(second)
	final := usageForMode(t, server.TransportUsage(), TransportWS)
	if final.Active != 0 || final.Accepted != 2 || final.RecordRxBytes != 1821 || final.RecordTxBytes != 2190 ||
		final.PayloadRxBytes != 1125 || final.PayloadTxBytes != 1225 || final.OverheadRxBytes != 696 || final.OverheadTxBytes != 965 {
		t.Fatalf("final archived usage = %+v", final)
	}
	if final.OverheadRxBytes != final.RecordRxBytes-final.PayloadRxBytes || final.OverheadTxBytes != final.RecordTxBytes-final.PayloadTxBytes {
		t.Fatalf("overhead must reconcile record and payload bytes: %+v", final)
	}
}

func waitForStoppedUsage(t *testing.T, relay *Server, mode, clientID string, accepted uint64) TransportUsage {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		global := usageForMode(t, relay.TransportUsage(), mode)
		client := usageForMode(t, relay.ClientTransportUsage(clientID), mode)
		if global.Accepted == accepted && global.Active == 0 {
			if client != global {
				t.Fatalf("stopped client usage %+v differs from relay usage %+v", client, global)
			}
			return global
		}
		if time.Now().After(deadline) {
			t.Fatalf("session usage did not settle: relay=%+v client=%+v", global, client)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func requirePayloadAccounting(t *testing.T, usage TransportUsage, rx, tx uint64) {
	t.Helper()
	if usage.PayloadRxBytes != rx || usage.PayloadTxBytes != tx {
		t.Fatalf("payload rx/tx = %d/%d, want %d/%d: %+v", usage.PayloadRxBytes, usage.PayloadTxBytes, rx, tx, usage)
	}
	if usage.RecordRxBytes <= usage.PayloadRxBytes || usage.RecordTxBytes <= usage.PayloadTxBytes {
		t.Fatalf("record bytes must include framing beyond payload: %+v", usage)
	}
	if usage.OverheadRxBytes != usage.RecordRxBytes-usage.PayloadRxBytes || usage.OverheadTxBytes != usage.RecordTxBytes-usage.PayloadTxBytes {
		t.Fatalf("overhead does not reconcile with record and payload: %+v", usage)
	}
}

func TestTransportPayloadAccountingAcrossCarriers(t *testing.T) {
	echoAddr := startTCPEcho(t)
	payload := make([]byte, 32*1024+37)
	for i := range payload {
		payload[i] = byte((i*43 + 7) % 251)
	}
	for _, mode := range transportModes {
		mode := mode
		t.Run(mode, func(t *testing.T) {
			proxyAddr, relay, client := startTransportIntegrationWithClient(t, mode, FingerprintGo)
			legacy := &recordingObserver{}
			relay.SetObserver(legacy)
			conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 15*time.Second)
			if err != nil {
				t.Fatalf("SOCKS CONNECT: %v", err)
			}
			writeDone := make(chan error, 1)
			go func() {
				if _, writeErr := conn.Write(payload); writeErr != nil {
					writeDone <- writeErr
					return
				}
				if half, ok := conn.(interface{ CloseWrite() error }); ok {
					writeDone <- half.CloseWrite()
				} else {
					writeDone <- nil
				}
			}()
			if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
				t.Fatal(err)
			}
			got, readErr := io.ReadAll(conn)
			_ = conn.Close()
			if readErr != nil {
				t.Fatalf("reading echo: %v (received %d of %d)", readErr, len(got), len(payload))
			}
			if err := <-writeDone; err != nil {
				t.Fatalf("write/half-close: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("echo mismatch: got %d bytes, want %d", len(got), len(payload))
			}
			if err := client.Close(); err != nil {
				t.Fatalf("close client: %v", err)
			}
			usage := waitForStoppedUsage(t, relay, mode, client.cfg.ClientID, 1)
			requirePayloadAccounting(t, usage, uint64(len(payload)), uint64(len(payload)))
			if legacy.rx.Load() != usage.RecordRxBytes || legacy.tx.Load() != usage.RecordTxBytes {
				t.Fatalf("legacy observer rx/tx = %d/%d, record usage = %d/%d",
					legacy.rx.Load(), legacy.tx.Load(), usage.RecordRxBytes, usage.RecordTxBytes)
			}
			for _, other := range transportModes {
				if other != mode {
					requireZeroUsage(t, usageForMode(t, relay.TransportUsage(), other))
				}
			}
		})
	}
}

func TestUDPPayloadAccounting(t *testing.T) {
	proxyAddr, relay, client := startTransportIntegrationWithClient(t, TransportHTTPS, FingerprintGo)
	echo := startUDPEcho(t)
	control, err := dialSOCKSGreeting(proxyAddr, 10*time.Second)
	if err != nil {
		t.Fatalf("SOCKS greeting: %v", err)
	}
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("UDP ASSOCIATE request: %v", err)
	}
	bindText, err := readSOCKSReply(control)
	if err != nil {
		t.Fatalf("UDP ASSOCIATE reply: %v", err)
	}
	bindAddr, err := net.ResolveUDPAddr("udp", bindText)
	if err != nil {
		t.Fatalf("relay UDP address %q: %v", bindText, err)
	}
	clientUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("client UDP socket: %v", err)
	}
	defer clientUDP.Close()
	target, err := encodeTarget(echo.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	payloads := [][]byte{[]byte("payload accounting datagram"), bytes.Repeat([]byte("lc-udp-accounting-"), 160)}
	var payloadTotal uint64
	for i, payload := range payloads {
		payloadTotal += uint64(len(payload))
		packet := append([]byte{0, 0, 0}, target...)
		packet = append(packet, payload...)
		if _, err := clientUDP.WriteToUDP(packet, bindAddr); err != nil {
			t.Fatalf("send datagram %d: %v", i, err)
		}
		if err := clientUDP.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 65535)
		n, _, err := clientUDP.ReadFromUDP(reply)
		if err != nil {
			t.Fatalf("receive datagram %d: %v", i, err)
		}
		if n < 4 || !bytes.HasSuffix(reply[:n], payload) {
			t.Fatalf("datagram %d changed in transit", i)
		}
	}
	_ = control.Close()
	_ = client.Close()
	usage := waitForStoppedUsage(t, relay, TransportHTTPS, client.cfg.ClientID, 1)
	requirePayloadAccounting(t, usage, payloadTotal, payloadTotal)
}

type denyAccessObserver struct {
	attempts atomic.Int32
	opened   atomic.Int32
}

// recordingObserver exists only to pin the old SessionClosed totals to the
// same LC-1 record boundary as the detailed usage rows. In particular, gRPC's
// five-byte message prefixes must not leak into either measurement.
type recordingObserver struct {
	rx atomic.Uint64
	tx atomic.Uint64
}

func (o *recordingObserver) SessionOpened(string) {}
func (o *recordingObserver) SessionClosed(_ string, rx, tx uint64) {
	o.rx.Add(rx)
	o.tx.Add(tx)
}

func (o *denyAccessObserver) SessionOpened(string)                 { o.opened.Add(1) }
func (o *denyAccessObserver) SessionClosed(string, uint64, uint64) {}
func (o *denyAccessObserver) AcquireSession(string) (SessionPermit, bool) {
	o.attempts.Add(1)
	return nil, false
}
func (o *denyAccessObserver) ReleaseSession(SessionPermit) {}

func TestAdmissionRejectionDoesNotCountTransportUsage(t *testing.T) {
	proxyAddr, relay, client := startTransportIntegrationWithClient(t, TransportHTTPS, FingerprintGo)
	observer := &denyAccessObserver{}
	relay.SetObserver(observer)
	echoAddr := startTCPEcho(t)
	if conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 5*time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("SOCKS CONNECT unexpectedly succeeded for a rejected session")
	}
	_ = client.Close()
	deadline := time.Now().Add(5 * time.Second)
	for observer.attempts.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("relay never attempted session admission")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, usage := range relay.TransportUsage() {
		requireZeroUsage(t, usage)
	}
	if observer.opened.Load() != 0 {
		t.Fatalf("observer reported %d opened sessions after rejection", observer.opened.Load())
	}
	rows := relay.ClientTransportUsage(client.cfg.ClientID)
	if len(rows) != len(transportModes) {
		t.Fatalf("rejected client rows = %d, want %d", len(rows), len(transportModes))
	}
	for i, usage := range rows {
		if usage.Mode != transportModes[i] {
			t.Fatalf("row %d mode = %q, want %q", i, usage.Mode, transportModes[i])
		}
		requireZeroUsage(t, usage)
	}
}
