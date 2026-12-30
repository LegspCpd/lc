package lc

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestNativeQUICDatagramFrameRoundTrip(t *testing.T) {
	const id = uint64(0x1020304050607081)
	want := []byte("unreliable application payload")
	raw := encodeNativeDatagram(id, want)
	if len(raw) != nativeDatagramHeaderSize+len(want) {
		t.Fatalf("encoded length = %d", len(raw))
	}
	gotID, gotPayload, err := decodeNativeDatagram(raw)
	if err != nil || gotID != id || !bytes.Equal(gotPayload, want) {
		t.Fatalf("round trip: id=%x payload=%q err=%v", gotID, gotPayload, err)
	}
	// The decoder returns a view, not a fresh copy: the demultiplexer hands
	// it to deliverDatagram, which copies before making it visible to a relay.
	raw[len(raw)-1] ^= 0xff
	mutated := append([]byte(nil), want...)
	mutated[len(mutated)-1] ^= 0xff
	if len(gotPayload) != len(want) || !bytes.Equal(gotPayload, mutated) {
		t.Fatal("decoded payload should view the mutated carrier frame")
	}
	if !bytes.Equal(want, []byte("unreliable application payload")) {
		t.Fatal("mutating the decoded view changed the source payload")
	}
	badMagic := encodeNativeDatagram(id, want)
	badMagic[3]++
	badID := append([]byte(nil), encodeNativeDatagram(id, want)...)
	binary.BigEndian.PutUint64(badID[4:12], id-1) // even ids are never client-initiated
	for name, candidate := range map[string][]byte{
		"short": raw[:nativeDatagramHeaderSize-1], "magic": badMagic, "even id": badID,
	} {
		if _, _, err := decodeNativeDatagram(candidate); err == nil {
			t.Fatalf("%s: malformed datagram accepted", name)
		}
	}
}

func TestNormalizeNativeQUICDatagramOptIn(t *testing.T) {
	path := StreamPath
	normalized, err := NormalizeTransport(TransportConfig{Mode: TransportQUIC, QUICDatagrams: true}, path)
	if err != nil || !normalized.QUICDatagrams {
		t.Fatalf("QUIC opt-in: enabled=%v err=%v", normalized.QUICDatagrams, err)
	}
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportQUIC}, path)
	if err != nil || legacy.QUICDatagrams {
		t.Fatalf("default must stay reliable LC-1 UDP stream: enabled=%v err=%v", legacy.QUICDatagrams, err)
	}
	for _, mode := range []string{TransportHTTPS, TransportGRPC, TransportWS, TransportHTTPUpgrade} {
		if _, err := NormalizeTransport(TransportConfig{Mode: mode, QUICDatagrams: true}, path); err == nil {
			t.Fatalf("%s accepted native QUIC datagram opt-in", mode)
		}
	}
}

// TestSOCKS5NativeQUICDatagramsEndToEnd sends actual RFC 9221 frames through
// an opted-in QUIC carrier. The control stream stays reliable and the server
// still owns the upstream UDP socket, per-association demux, metering and
// admission. The default reliable LC-1 UDP path remains covered by
// TestSOCKS5UDPAssociateOverQUIC.
func TestSOCKS5NativeQUICDatagramsEndToEnd(t *testing.T) {
	proxyAddr, relay, client := startTransportIntegrationWithClient(t, TransportQUIC, FingerprintGo, TransportConfig{QUICDatagrams: true})
	echo := startUDPEcho(t)
	control, err := dialSOCKSGreeting(proxyAddr, 10*time.Second)
	if err != nil {
		t.Fatalf("SOCKS greeting: %v", err)
	}
	defer control.Close()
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
	if err := control.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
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
	payloads := [][]byte{
		[]byte("native RFC 9221 UDP"),
		bytes.Repeat([]byte("lc-native-"), 8),
	}
	for i, payload := range payloads {
		packet := make([]byte, 0, 3+len(target)+len(payload))
		packet = append(packet, 0, 0, 0)
		packet = append(packet, target...)
		packet = append(packet, payload...)
		if _, err := clientUDP.WriteToUDP(packet, bindAddr); err != nil {
			t.Fatalf("send datagram %d: %v", i, err)
		}
		if err := clientUDP.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 65535)
		n, src, err := clientUDP.ReadFromUDP(reply)
		if err != nil {
			t.Fatalf("receive native datagram %d: %v", i, err)
		}
		if src.Port != bindAddr.Port || !src.IP.Equal(bindAddr.IP) {
			t.Fatalf("reply came from %s, want SOCKS relay %s", src, bindAddr)
		}
		if n < 4 || reply[0] != 0 || reply[1] != 0 || reply[2] != 0 {
			t.Fatalf("datagram %d has an invalid SOCKS UDP header", i)
		}
		source, used, err := decodeTarget(reply[3:n])
		if err != nil || source != echo.LocalAddr().String() {
			t.Fatalf("datagram %d source=%q err=%v, want %q", i, source, err, echo.LocalAddr())
		}
		if !bytes.Equal(reply[3+used:n], payload) {
			t.Fatalf("datagram %d payload changed in transit", i)
		}
	}
	sess, ok := client.currentSession()
	if !ok || sess.conn.native == nil {
		t.Fatal("client did not attach the native QUIC datagram transport")
	}
	sess.mu.Lock()
	native := 0
	for _, st := range sess.streams {
		if st.kind == streamNativeUDP {
			native++
		}
	}
	sess.mu.Unlock()
	if native != 1 {
		t.Fatalf("native associations = %d, want 1", native)
	}
	usage := relay.TransportUsage()
	var quicUsage TransportUsage
	for _, candidate := range usage {
		if candidate.Mode == TransportQUIC {
			quicUsage = candidate
		}
	}
	if quicUsage.Accepted != 1 || quicUsage.PayloadRxBytes == 0 || quicUsage.PayloadTxBytes == 0 {
		t.Fatalf("native UDP accounting = %+v", quicUsage)
	}
	if quicUsage.RecordRxBytes < quicUsage.PayloadRxBytes || quicUsage.RecordTxBytes < quicUsage.PayloadTxBytes {
		t.Fatalf("serialized native bytes missing from transport totals = %+v", quicUsage)
	}
}
