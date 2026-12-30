package lc

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestNormalizeQUICDatagramPaddingOptIn(t *testing.T) {
	path := StreamPath
	for _, size := range []int{MinQUICDatagramPaddingSize, 512, MaxQUICDatagramFragmentSize} {
		in := TransportConfig{Mode: "quic", QUICDatagrams: true, QUICDatagramFragmentSize: size, QUICDatagramFragmentRedundancy: 2, QUICDatagramPadding: true}
		got, err := NormalizeTransport(in, path)
		if err != nil || !got.QUICDatagramPadding || got.QUICDatagramFragmentSize != size || got.QUICDatagramFragmentRedundancy != 2 || !got.QUICDatagrams {
			t.Fatalf("padding target %d: normalized=%+v err=%v", size, got, err)
		}
	}
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: 512}, path)
	if err != nil || legacy.QUICDatagramPadding {
		t.Fatalf("padding must remain opt-in: %+v err=%v", legacy, err)
	}
	for _, in := range []TransportConfig{
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramPadding: true},
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: MinQUICDatagramPaddingSize - 1, QUICDatagramPadding: true},
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: MaxQUICDatagramFragmentSize + 1, QUICDatagramPadding: true},
		{Mode: TransportQUIC, QUICDatagramFragmentSize: 512, QUICDatagramPadding: true},
		{Mode: TransportQUIC, QUICDatagramPadding: true},
		{Mode: TransportHTTPS, QUICDatagramFragmentSize: 512, QUICDatagramPadding: true},
		{Mode: TransportHTTPS, QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramPadding: true},
	} {
		if got, err := NormalizeTransport(in, path); err == nil {
			t.Fatalf("invalid padding option accepted: %+v", got)
		}
	}
}

func TestNativeDatagramPaddingEnvelope(t *testing.T) {
	payload := append([]byte("payload-with-trailing-zero-bytes"), 0, 0, 0x7f, 0)
	inner := encodeNativeDatagram(0x31, payload)
	for _, target := range []int{MinQUICDatagramPaddingSize, 512, MaxQUICDatagramFragmentSize} {
		wire, err := padNativeDatagram(inner, target)
		if err != nil {
			t.Fatalf("target %d: %v", target, err)
		}
		if len(wire) != target || binary.BigEndian.Uint32(wire[:4]) != nativeDatagramPaddingMagic || int(binary.BigEndian.Uint16(wire[4:6])) != len(inner) {
			t.Fatalf("target %d: malformed LC1P header or length: %x", target, wire[:6])
		}
		if !bytes.Equal(wire[6:6+len(inner)], inner) {
			t.Fatalf("target %d: inner bytes changed", target)
		}
		for i, b := range wire[6+len(inner):] {
			if b != 0 {
				t.Fatalf("target %d: padding byte %d = %#x, want zero", target, i, b)
			}
		}
		got, err := unpadNativeDatagram(wire)
		if err != nil || !bytes.Equal(got, inner) {
			t.Fatalf("target %d: round trip err=%v got=%x want=%x", target, err, got, inner)
		}
		// Encoding owns its storage: changing the caller's inner message must
		// not change an envelope already prepared for transmission.
		firstByte := inner[0]
		inner[0] ^= 0xff
		if bytes.Equal(wire[6:6+len(inner)], inner) {
			t.Fatalf("target %d: envelope aliases caller storage", target)
		}
		inner[0] = firstByte
		if !bytes.Equal(wire[6:6+len(inner)], inner) {
			t.Fatalf("target %d: envelope changed with caller storage", target)
		}
	}

	valid, err := padNativeDatagram(inner, 256)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []int{0, MinQUICDatagramPaddingSize - 1, MaxQUICDatagramFragmentSize + 1} {
		if _, err := padNativeDatagram(inner, target); err == nil {
			t.Fatalf("encoder accepted target %d", target)
		}
	}
	if _, err := padNativeDatagram(nil, 256); err == nil {
		t.Fatal("encoder accepted an empty inner message")
	}
	if _, err := padNativeDatagram(make([]byte, 251), 256); err == nil {
		t.Fatal("encoder accepted an inner message exceeding target minus header")
	}
	if wire, err := padNativeDatagram(make([]byte, 250), 256); err != nil || len(wire) != 256 {
		t.Fatalf("maximum inner length for target 256 rejected: len=%d err=%v", len(wire), err)
	}

	tooShort := append([]byte(nil), valid[:MinQUICDatagramPaddingSize-1]...)
	tooLong := append(append([]byte(nil), valid...), make([]byte, MaxQUICDatagramFragmentSize+1-len(valid))...)
	badMagic := append([]byte(nil), valid...)
	badMagic[0] ^= 1
	zeroLength := append([]byte(nil), valid...)
	binary.BigEndian.PutUint16(zeroLength[4:6], 0)
	overLength := append([]byte(nil), valid...)
	binary.BigEndian.PutUint16(overLength[4:6], uint16(len(valid)-nativeDatagramPaddingHeaderSize+1))
	nonZeroPadding := append([]byte(nil), valid...)
	nonZeroPadding[len(nonZeroPadding)-1] = 1
	for name, malformed := range map[string][]byte{
		"short": tooShort, "long": tooLong, "magic": badMagic, "zero-length": zeroLength,
		"over-length": overLength, "non-zero-padding": nonZeroPadding,
	} {
		if _, err := unpadNativeDatagram(malformed); err == nil {
			t.Fatalf("decoder accepted %s LC1P", name)
		}
	}
}

func TestNativeDatagramPaddingFixesWireLength(t *testing.T) {
	const target = 512
	const innerLimit = target - nativeDatagramPaddingHeaderSize
	for _, payloadLength := range []int{0, 1, innerLimit - nativeDatagramHeaderSize} {
		fake := &recordingNativeDatagrams{}
		c := &Conn{native: fake, nativeFragmentSize: target, nativeDatagramPadding: true}
		payload := bytes.Repeat([]byte{0xa5}, payloadLength)
		if sent, err := c.writeNativeDatagram(0x41, payload); err != nil || !sent || len(fake.sent) != 1 {
			t.Fatalf("unfragmented payload %d: sent=%v err=%v datagrams=%d", payloadLength, sent, err, len(fake.sent))
		}
		if len(fake.sent[0]) != target || binary.BigEndian.Uint32(fake.sent[0][:4]) != nativeDatagramPaddingMagic {
			t.Fatalf("unfragmented payload %d: wire length/header=%d/%x", payloadLength, len(fake.sent[0]), fake.sent[0][:4])
		}
		inner, err := unpadNativeDatagram(fake.sent[0])
		if err != nil || !bytes.Equal(inner, encodeNativeDatagram(0x41, payload)) {
			t.Fatalf("unfragmented payload %d: inner mismatch err=%v", payloadLength, err)
		}
	}

	// One byte over the inner limit must fragment, even though the unpadded
	// LC1D still fits in the configured fragment limit.
	payload := make([]byte, innerLimit-nativeDatagramHeaderSize+1)
	for i := range payload {
		payload[i] = byte(i*31 + 9)
	}
	payload[len(payload)-1] = 0
	fake := &recordingNativeDatagrams{}
	c := &Conn{native: fake, nativeFragmentSize: target, nativeDatagramPadding: true, nativeFragmentRedundancy: 1}
	if sent, err := c.writeNativeDatagram(0x43, payload); err != nil || !sent {
		t.Fatalf("padded fragmented send: sent=%v err=%v", sent, err)
	}
	original := encodeNativeDatagram(0x43, payload)
	expected, err := fragmentNativeDatagram(original, innerLimit, 1)
	if err != nil || len(expected) < 2 {
		t.Fatalf("fragment setup: count=%d err=%v", len(expected), err)
	}
	if len(fake.sent) != 2*len(expected) {
		t.Fatalf("wire datagrams = %d, want %d padded copies", len(fake.sent), 2*len(expected))
	}
	reassembler := newNativeDatagramReassembler()
	now := time.Unix(600, 0)
	var completed []byte
	for i, fragment := range expected {
		expectedWire, padErr := padNativeDatagram(fragment, target)
		if padErr != nil {
			t.Fatal(padErr)
		}
		for copy := 0; copy < 2; copy++ {
			wire := fake.sent[2*i+copy]
			if len(wire) != target || !bytes.Equal(wire, expectedWire) {
				t.Fatalf("fragment %d copy %d: length=%d, want %d exact padded LC1F", i, copy, len(wire), target)
			}
		}
		inner, unpadErr := unpadNativeDatagram(fake.sent[2*i])
		if unpadErr != nil {
			t.Fatal(unpadErr)
		}
		completed = reassembler.add(inner, now)
	}
	if !bytes.Equal(completed, original) {
		t.Fatal("padded LC1F copies did not reassemble the original LC1D")
	}
	id, gotPayload, err := decodeNativeDatagram(completed)
	if err != nil || id != 0x43 || !bytes.Equal(gotPayload, payload) {
		t.Fatalf("decoded reassembled payload id=%#x len=%d err=%v", id, len(gotPayload), err)
	}
}

func TestNativeDatagramPaddingSenderBounds(t *testing.T) {
	for _, invalid := range []struct {
		fragmentSize int
		redundancy   int
	}{
		{fragmentSize: 0},
		{fragmentSize: MinQUICDatagramPaddingSize - 1},
		{fragmentSize: MaxQUICDatagramFragmentSize + 1},
		{fragmentSize: 512, redundancy: -1},
		{fragmentSize: 0, redundancy: 1},
	} {
		fake := &recordingNativeDatagrams{}
		c := &Conn{native: fake, nativeFragmentSize: invalid.fragmentSize, nativeFragmentRedundancy: invalid.redundancy, nativeDatagramPadding: true}
		if sent, err := c.writeNativeDatagram(0x51, []byte("must not be sent")); err == nil || sent || len(fake.sent) != 0 {
			t.Fatalf("invalid padding sender %+v: sent=%v err=%v datagrams=%d", invalid, sent, err, len(fake.sent))
		}
	}
}

func TestNativeDatagramPaddingReceiveGate(t *testing.T) {
	now := time.Unix(700, 0)
	payload := append([]byte("padded-receive-gate"), 0, 0, 0x7e, 0)
	inner := encodeNativeDatagram(0x61, payload)
	padded, err := padNativeDatagram(inner, 256)
	if err != nil {
		t.Fatal(err)
	}
	disabled := &Session{conn: &Conn{}}
	if got := disabled.acceptNativeDatagram(padded, now); got != nil {
		t.Fatal("padding-disabled receiver accepted LC1P")
	}
	if got := disabled.acceptNativeDatagram(inner, now); !bytes.Equal(got, inner) {
		t.Fatal("padding-disabled receiver changed or dropped plain LC1D")
	}
	enabled := &Session{conn: &Conn{nativeDatagramPadding: true, nativeFragmentSize: 256}, nativeFragments: newNativeDatagramReassembler()}
	if got := enabled.acceptNativeDatagram(padded, now); !bytes.Equal(got, inner) {
		t.Fatal("padding-enabled receiver did not unwrap LC1P to the original LC1D")
	}
	if got := enabled.acceptNativeDatagram(inner, now); !bytes.Equal(got, inner) {
		t.Fatal("padding-enabled receiver dropped plain LC1D from an unpadded sender")
	}
	malformed := append([]byte(nil), padded...)
	malformed[len(malformed)-1] = 1
	if got := enabled.acceptNativeDatagram(malformed, now); got != nil {
		t.Fatal("padding-enabled receiver accepted non-zero LC1P padding")
	}

	large := encodeNativeDatagram(0x62, bytes.Repeat([]byte{0x3c, 0, 0x91}, 500))
	fragments, err := fragmentNativeDatagram(large, 250, 9)
	if err != nil || len(fragments) < 2 {
		t.Fatalf("fragment setup: count=%d err=%v", len(fragments), err)
	}
	for _, paddedFragments := range []bool{false, true} {
		session := &Session{conn: &Conn{nativeDatagramPadding: paddedFragments, nativeFragmentSize: 256}, nativeFragments: newNativeDatagramReassembler()}
		var completed []byte
		for _, fragment := range fragments {
			wire := fragment
			if paddedFragments {
				wire, err = padNativeDatagram(fragment, 256)
				if err != nil {
					t.Fatal(err)
				}
			}
			completed = session.acceptNativeDatagram(wire, now)
		}
		if !bytes.Equal(completed, large) {
			t.Fatalf("padded=%v: receiver did not restore original LC1D", paddedFragments)
		}
	}
}

func TestSOCKS5PaddedNativeQUICDatagramsEndToEnd(t *testing.T) {
	proxyAddr, relay, client := startTransportIntegrationWithClient(t, TransportQUIC, FingerprintGo, TransportConfig{
		QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFragmentRedundancy: 1, QUICDatagramPadding: true, QUICDatagramJitterMS: 5,
	})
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
	small := append([]byte("small padded native datagram"), 0, 0, 0x6b, 0)
	large := bytes.Repeat([]byte("padded-native-quic-fragment-"), 240)
	for i, payload := range [][]byte{small, large} {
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
	if !ok || sess.conn.native == nil || sess.conn.nativeFragmentSize != 512 || sess.conn.nativeFragmentRedundancy != 1 || !sess.conn.nativeDatagramPadding || sess.conn.nativeDatagramJitter != 5*time.Millisecond || sess.nativeFragments == nil {
		t.Fatal("client did not enable jittered, padded, redundant native QUIC datagram fragmentation")
	}
	var usage TransportUsage
	for _, candidate := range relay.TransportUsage() {
		if candidate.Mode == TransportQUIC {
			usage = candidate
		}
	}
	if usage.Accepted != 1 || usage.PayloadRxBytes == 0 || usage.PayloadTxBytes == 0 || usage.RecordRxBytes < usage.PayloadRxBytes || usage.RecordTxBytes < usage.PayloadTxBytes {
		t.Fatalf("padded native UDP accounting = %+v", usage)
	}
}
