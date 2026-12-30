package lc

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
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

func TestNormalizeQUICDatagramFragmentRedundancyOptIn(t *testing.T) {
	path := StreamPath
	for extra := 1; extra <= MaxQUICDatagramFragmentRedundancy; extra++ {
		in := TransportConfig{Mode: "quic", QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFragmentRedundancy: extra}
		got, err := NormalizeTransport(in, path)
		if err != nil || got.QUICDatagramFragmentRedundancy != extra || got.QUICDatagramFragmentSize != 512 || !got.QUICDatagrams {
			t.Fatalf("fragment redundancy %d: normalized=%+v err=%v", extra, got, err)
		}
	}
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: 512}, path)
	if err != nil || legacy.QUICDatagramFragmentRedundancy != 0 {
		t.Fatalf("default must remain one copy per fragment: %+v err=%v", legacy, err)
	}
	for _, in := range []TransportConfig{
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFragmentRedundancy: -1},
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFragmentRedundancy: MaxQUICDatagramFragmentRedundancy + 1},
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentRedundancy: 1},
		{Mode: TransportHTTPS, QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFragmentRedundancy: 1},
	} {
		if got, err := NormalizeTransport(in, path); err == nil {
			t.Fatalf("invalid redundancy option accepted: %+v", got)
		}
	}
}

type recordingNativeDatagrams struct {
	sent [][]byte
}

func (r *recordingNativeDatagrams) SendDatagram(p []byte) error {
	r.sent = append(r.sent, append([]byte(nil), p...))
	return nil
}

func (r *recordingNativeDatagrams) ReceiveDatagram(context.Context) ([]byte, error) {
	return nil, io.EOF
}

func TestNativeDatagramFragmentRedundancySurvivesOneLostCopy(t *testing.T) {
	payload := make([]byte, 9000)
	for i := range payload {
		payload[i] = byte((i*29 + 7) % 251)
	}
	const maxFragment = 384
	fake := &recordingNativeDatagrams{}
	c := &Conn{native: fake, nativeFragmentSize: maxFragment, nativeFragmentRedundancy: 1}
	sent, err := c.writeNativeDatagram(0x91, payload)
	if err != nil || !sent {
		t.Fatalf("redundant fragmented send: sent=%v err=%v", sent, err)
	}
	original := encodeNativeDatagram(0x91, payload)
	expected, err := fragmentNativeDatagram(original, maxFragment, 1)
	if err != nil || len(expected) < 2 {
		t.Fatalf("fragment setup: count=%d err=%v", len(expected), err)
	}
	if len(fake.sent) != 2*len(expected) {
		t.Fatalf("wire datagrams = %d, want %d (two copies of %d fragments)", len(fake.sent), 2*len(expected), len(expected))
	}
	r := newNativeDatagramReassembler()
	now := time.Unix(300, 0)
	var completed []byte
	for i, fragment := range expected {
		if !bytes.Equal(fake.sent[2*i], fragment) || !bytes.Equal(fake.sent[2*i+1], fragment) {
			t.Fatalf("fragment %d copies differ from LC1F encoding", i)
		}
		// Lose the first copy of every fragment. The adjacent second copy
		// alone must recover the original message.
		completed = r.add(fake.sent[2*i+1], now)
		if i < len(expected)-1 && completed != nil {
			t.Fatalf("message completed after only %d of %d fragments", i+1, len(expected))
		}
	}
	if !bytes.Equal(completed, original) {
		t.Fatal("second copies did not reassemble the original message")
	}
	// A reordered second wave arriving after completion must not deliver a
	// duplicate or create a stale partial entry.
	for i := len(fake.sent) - 1; i >= 0; i-- {
		if got := r.add(fake.sent[i], now.Add(time.Millisecond)); got != nil {
			t.Fatal("completed message was delivered twice")
		}
	}
	if len(r.pending) != 0 || len(r.completed) != 1 {
		t.Fatalf("duplicate cleanup left pending=%d completed=%d", len(r.pending), len(r.completed))
	}
}

func TestNativeDatagramFragmentDuplicateWindowExpires(t *testing.T) {
	original := encodeNativeDatagram(0x93, bytes.Repeat([]byte("recent-duplicate-window"), 40))
	fragments, err := fragmentNativeDatagram(original, 320, 11)
	if err != nil || len(fragments) < 2 {
		t.Fatalf("fragment setup: count=%d err=%v", len(fragments), err)
	}
	r := newNativeDatagramReassembler()
	now := time.Unix(400, 0)
	for _, f := range fragments {
		r.add(f, now)
	}
	for i := len(fragments) - 1; i >= 0; i-- {
		if r.add(fragments[i], now.Add(time.Second)) != nil {
			t.Fatal("recent duplicate escaped completed-id window")
		}
	}
	if len(r.pending) != 0 || len(r.completed) != 1 {
		t.Fatalf("duplicate handling retained pending=%d completed=%d", len(r.pending), len(r.completed))
	}
	late := now.Add(nativeDatagramFragmentLifetime + time.Second)
	var got []byte
	for _, f := range fragments {
		got = r.add(f, late)
	}
	if !bytes.Equal(got, original) || len(r.completed) != 1 {
		t.Fatal("expired duplicate window did not permit a fresh bounded reassembly")
	}
}

func TestNativeDatagramFragmentRedundancyCopiesAndBounds(t *testing.T) {
	payload := bytes.Repeat([]byte("wire-copy-"), 800)
	for _, extra := range []int{0, 1, MaxQUICDatagramFragmentRedundancy} {
		fake := &recordingNativeDatagrams{}
		c := &Conn{native: fake, nativeFragmentSize: 384, nativeFragmentRedundancy: extra}
		if sent, err := c.writeNativeDatagram(0x95, payload); err != nil || !sent {
			t.Fatalf("extra=%d: sent=%v err=%v", extra, sent, err)
		}
		expected, err := fragmentNativeDatagram(encodeNativeDatagram(0x95, payload), 384, 1)
		if err != nil || len(expected) < 2 {
			t.Fatalf("extra=%d: fragment setup count=%d err=%v", extra, len(expected), err)
		}
		if len(fake.sent) != (1+extra)*len(expected) {
			t.Fatalf("extra=%d: sent %d datagrams, want %d", extra, len(fake.sent), (1+extra)*len(expected))
		}
		for i, fragment := range expected {
			for copy := 0; copy <= extra; copy++ {
				if !bytes.Equal(fake.sent[i*(1+extra)+copy], fragment) {
					t.Fatalf("extra=%d fragment %d copy %d changed LC1F bytes", extra, i, copy)
				}
			}
		}
	}

	// Unfragmented LC1D is not copied, even when redundancy is enabled.
	small := []byte("one unfragmented message")
	fake := &recordingNativeDatagrams{}
	c := &Conn{native: fake, nativeFragmentSize: 384, nativeFragmentRedundancy: MaxQUICDatagramFragmentRedundancy}
	if sent, err := c.writeNativeDatagram(0x96, small); err != nil || !sent || len(fake.sent) != 1 || !bytes.Equal(fake.sent[0], encodeNativeDatagram(0x96, small)) {
		t.Fatalf("unfragmented send copied or changed: sent=%v err=%v datagrams=%d", sent, err, len(fake.sent))
	}
	for _, invalid := range []struct {
		fragmentSize int
		redundancy   int
	}{
		{fragmentSize: 384, redundancy: -1},
		{fragmentSize: 384, redundancy: MaxQUICDatagramFragmentRedundancy + 1},
		{fragmentSize: 0, redundancy: 1},
	} {
		fake := &recordingNativeDatagrams{}
		c := &Conn{native: fake, nativeFragmentSize: invalid.fragmentSize, nativeFragmentRedundancy: invalid.redundancy}
		if sent, err := c.writeNativeDatagram(0x97, payload); err == nil || sent || len(fake.sent) != 0 {
			t.Fatalf("invalid sender redundancy accepted: %+v sent=%v err=%v datagrams=%d", invalid, sent, err, len(fake.sent))
		}
	}
}

func TestNativeDatagramFragmentCompletedWindowIsBounded(t *testing.T) {
	r := newNativeDatagramReassembler()
	now := time.Unix(500, 0)
	originals := make(map[uint64][]byte)
	allFragments := make(map[uint64][][]byte)
	for id := uint64(1); id <= nativeDatagramFragmentCompleted+3; id++ {
		original := encodeNativeDatagram(id, bytes.Repeat([]byte("completed-capacity-"), 40))
		fragments, err := fragmentNativeDatagram(original, 320, id)
		if err != nil || len(fragments) < 2 {
			t.Fatalf("id %d fragment setup count=%d err=%v", id, len(fragments), err)
		}
		originals[id] = original
		allFragments[id] = fragments
		var got []byte
		for _, fragment := range fragments {
			got = r.add(fragment, now.Add(time.Duration(id)*time.Millisecond))
		}
		if !bytes.Equal(got, original) {
			t.Fatalf("id %d did not complete exactly once", id)
		}
		if len(r.completed) > nativeDatagramFragmentCompleted || len(r.pending) != 0 {
			t.Fatalf("id %d: pending=%d completed=%d exceeds bounds", id, len(r.pending), len(r.completed))
		}
	}
	if len(r.completed) != nativeDatagramFragmentCompleted {
		t.Fatalf("completed window = %d, want %d", len(r.completed), nativeDatagramFragmentCompleted)
	}
	for _, evicted := range []uint64{1, 2, 3} {
		if _, ok := r.completed[evicted]; ok {
			t.Fatalf("oldest completed id %d survived capacity pressure", evicted)
		}
	}
	if _, ok := r.completed[4]; !ok {
		t.Fatal("newer completed id was evicted before oldest entries")
	}
	// A recent duplicate of a retained id is ignored. An evicted id may be
	// rebuilt if a complete group arrives again; this is not exactly-once.
	for _, fragment := range allFragments[4] {
		if got := r.add(fragment, now.Add(time.Second)); got != nil {
			t.Fatal("retained completed id was delivered again")
		}
	}
	var got []byte
	for _, fragment := range allFragments[1] {
		got = r.add(fragment, now.Add(time.Second))
	}
	if !bytes.Equal(got, originals[1]) || len(r.completed) != nativeDatagramFragmentCompleted || len(r.pending) != 0 {
		t.Fatalf("evicted id did not rebuild boundedly: matched=%v pending=%d completed=%d", bytes.Equal(got, originals[1]), len(r.pending), len(r.completed))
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
	proxyAddr, relay, client := startTransportIntegrationWithClient(t, TransportQUIC, FingerprintGo, TransportConfig{QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFragmentRedundancy: 1})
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
	if !ok || sess.conn.native == nil || sess.conn.nativeFragmentSize != 512 || sess.conn.nativeFragmentRedundancy != 1 || sess.nativeFragments == nil {
		t.Fatal("client did not enable redundant native QUIC datagram fragmentation")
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
