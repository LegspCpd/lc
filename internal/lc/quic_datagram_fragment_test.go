package lc

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestNormalizeQUICDatagramFragmentOptIn(t *testing.T) {
	path := StreamPath
	for _, size := range []int{MinQUICDatagramFragmentSize, 512, MaxQUICDatagramFragmentSize} {
		in := TransportConfig{Mode: "quic", QUICDatagrams: true, QUICDatagramFragmentSize: size}
		got, err := NormalizeTransport(in, path)
		if err != nil || got.QUICDatagramFragmentSize != size || !got.QUICDatagrams {
			t.Fatalf("fragment size %d: normalized=%+v err=%v", size, got, err)
		}
	}
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportQUIC, QUICDatagrams: true}, path)
	if err != nil || legacy.QUICDatagramFragmentSize != 0 {
		t.Fatalf("default must remain unfragmented: %+v err=%v", legacy, err)
	}
	for _, in := range []TransportConfig{
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: MinQUICDatagramFragmentSize - 1},
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: MaxQUICDatagramFragmentSize + 1},
		{Mode: TransportQUIC, QUICDatagramFragmentSize: 512},
		{Mode: TransportHTTPS, QUICDatagramFragmentSize: 512},
		{Mode: TransportHTTPS, QUICDatagrams: true, QUICDatagramFragmentSize: 512},
	} {
		if got, err := NormalizeTransport(in, path); err == nil {
			t.Fatalf("invalid fragmentation option accepted: %+v", got)
		}
	}
}

func TestNativeDatagramFragmentReassemblyOutOfOrder(t *testing.T) {
	payload := make([]byte, 9000)
	for i := range payload {
		payload[i] = byte((i*37 + 11) % 251)
	}
	original := encodeNativeDatagram(0x1020304050607081, payload)
	fragments, err := fragmentNativeDatagram(original, 384, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(fragments) < 2 {
		t.Fatalf("large message not split: %d fragments", len(fragments))
	}
	for i, fragment := range fragments {
		if len(fragment) > 384 || len(fragment) <= nativeDatagramFragmentHeaderSize || binary.BigEndian.Uint32(fragment) != nativeDatagramFragmentMagic {
			t.Fatalf("fragment %d has invalid wire framing: len=%d", i, len(fragment))
		}
	}
	r := newNativeDatagramReassembler()
	now := time.Unix(100, 0)
	for i := len(fragments) - 1; i >= 0; i-- {
		got := r.add(fragments[i], now)
		if i > 0 && got != nil {
			t.Fatalf("incomplete message completed after fragment %d", i)
		}
		if i == 0 {
			if !bytes.Equal(got, original) {
				t.Fatalf("reassembled %d bytes differ from original %d", len(got), len(original))
			}
			id, decoded, err := decodeNativeDatagram(got)
			if err != nil || id != 0x1020304050607081 || !bytes.Equal(decoded, payload) {
				t.Fatalf("decoded reassembled datagram: id=%x err=%v", id, err)
			}
		}
	}
	if len(r.pending) != 0 {
		t.Fatalf("completed message retained %d pending entries", len(r.pending))
	}
}

func TestNativeDatagramFragmentDiscardAndBounds(t *testing.T) {
	original := encodeNativeDatagram(0x81, bytes.Repeat([]byte("fragment"), 180))
	fragments, err := fragmentNativeDatagram(original, 320, 9)
	if err != nil || len(fragments) < 3 {
		t.Fatalf("fragment setup: count=%d err=%v", len(fragments), err)
	}
	now := time.Unix(200, 0)
	r := newNativeDatagramReassembler()
	if got := r.add(fragments[0], now); got != nil {
		t.Fatal("partial message returned data")
	}
	if got := r.add(fragments[0], now); got != nil { // duplicate is not progress
		t.Fatal("duplicate fragment completed message")
	}
	if got := r.add(fragments[1], now.Add(nativeDatagramFragmentLifetime+1)); got != nil {
		t.Fatal("expired partial message completed")
	}
	if len(r.pending) != 1 || r.pending[9] == nil {
		t.Fatal("late fragment did not start a fresh bounded entry")
	}
	r.pending = make(map[uint64]*pendingNativeDatagram)
	for _, f := range fragments[1:] {
		r.add(f, now)
	}
	if len(r.pending) != 1 {
		t.Fatal("missing first fragment should leave an incomplete entry")
	}
	badCount := append([]byte(nil), fragments[0]...)
	binary.BigEndian.PutUint16(badCount[14:16], nativeDatagramFragmentMaxCount+1)
	if r.add(badCount, now) != nil {
		t.Fatal("oversized fragment count was accepted")
	}
	badIndex := append([]byte(nil), fragments[0]...)
	binary.BigEndian.PutUint16(badIndex[12:14], 0xffff)
	if r.add(badIndex, now) != nil {
		t.Fatal("out-of-range fragment index was accepted")
	}
	if r.add(make([]byte, 16), now) != nil {
		t.Fatal("empty fragment payload was accepted")
	}
	r.pending = make(map[uint64]*pendingNativeDatagram)
	for id := uint64(1); id <= nativeDatagramFragmentMaxPending+3; id++ {
		badCount := append([]byte(nil), fragments[0]...)
		binary.BigEndian.PutUint64(badCount[4:12], id)
		if r.add(badCount, now.Add(time.Duration(id)*time.Millisecond)) != nil {
			t.Fatal("partial bounded entry returned data")
		}
	}
	if len(r.pending) > nativeDatagramFragmentMaxPending {
		t.Fatalf("pending entries = %d, cap %d", len(r.pending), nativeDatagramFragmentMaxPending)
	}
	if r.pending[1] != nil {
		t.Fatal("oldest partial entry was not evicted under pressure")
	}
	if _, err := fragmentNativeDatagram([]byte("too short"), 320, 1); err == nil {
		t.Fatal("accepted message that fits without fragmentation")
	}
	if _, err := fragmentNativeDatagram(original, 320, 0); err == nil {
		t.Fatal("accepted zero message id")
	}
	if _, err := fragmentNativeDatagram(make([]byte, maxFramePayload+nativeDatagramHeaderSize+1), 320, 1); err == nil {
		t.Fatal("accepted over-limit encoded datagram")
	}
}

func TestSOCKS5FragmentedNativeQUICDatagramsEndToEnd(t *testing.T) {
	proxyAddr, relay, client := startTransportIntegrationWithClient(t, TransportQUIC, FingerprintGo, TransportConfig{QUICDatagrams: true, QUICDatagramFragmentSize: 512})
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
		t.Fatal(err)
	}
	bindAddr, err := net.ResolveUDPAddr("udp", bindText)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	clientUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer clientUDP.Close()
	target, err := encodeTarget(echo.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	payloads := [][]byte{[]byte("small unfragmented RFC 9221 message"), bytes.Repeat([]byte("fragment-over-native-quic-"), 220)}
	for i, payload := range payloads {
		packet := append([]byte{0, 0, 0}, target...)
		packet = append(packet, payload...)
		if _, err := clientUDP.WriteToUDP(packet, bindAddr); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		if err := clientUDP.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 65535)
		n, src, err := clientUDP.ReadFromUDP(reply)
		if err != nil {
			t.Fatalf("receive %d: %v", i, err)
		}
		if n < 4 {
			t.Fatalf("payload %d reply too short", i)
		}
		source, used, decodeErr := decodeTarget(reply[3:n])
		if src.Port != bindAddr.Port || !src.IP.Equal(bindAddr.IP) || decodeErr != nil || source != echo.LocalAddr().String() || !bytes.Equal(reply[3+used:n], payload) {
			t.Fatalf("payload %d echoed incorrectly: n=%d from %v", i, n, src)
		}
	}
	sess, ok := client.currentSession()
	if !ok || sess.conn.native == nil || sess.conn.nativeFragmentSize != 512 || sess.nativeFragments == nil {
		t.Fatal("client did not enable native QUIC datagram fragmentation")
	}
	var usage TransportUsage
	for _, candidate := range relay.TransportUsage() {
		if candidate.Mode == TransportQUIC {
			usage = candidate
		}
	}
	if usage.Accepted != 1 || usage.PayloadRxBytes == 0 || usage.PayloadTxBytes == 0 || usage.RecordRxBytes < usage.PayloadRxBytes || usage.RecordTxBytes < usage.PayloadTxBytes {
		t.Fatalf("fragmented native UDP accounting = %+v", usage)
	}
}
