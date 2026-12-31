package lc

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func TestNativeDatagramParityRecoversAnySingleMissingFrame(t *testing.T) {
	cases := []struct {
		name        string
		maxFragment int
		padding     bool
		payloadSize int
	}{
		{"minimum-unpadded", 128, false, 1030},
		{"minimum-padded", 134, true, 1036},
		{"middle-unpadded", 384, false, 5003},
		{"maximum-padded", 1200, true, 10000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			payload := make([]byte, tc.payloadSize)
			for i := range payload {
				payload[i] = byte((i*73 + 19) % 251)
			}
			// A zero suffix must survive both XOR padding and final-frame trim.
			for i := len(payload) - 8; i < len(payload); i++ {
				payload[i] = 0
			}
			original := encodeNativeDatagram(0x81f0, payload)
			limit := tc.maxFragment
			if tc.padding {
				limit -= nativeDatagramPaddingHeaderSize
			}
			fragments, err := fragmentNativeDatagram(original, limit, 23)
			if err != nil || len(fragments) < 3 {
				t.Fatalf("fragment setup: count=%d err=%v", len(fragments), err)
			}
			parity, err := nativeDatagramParityFrame(fragments)
			if err != nil {
				t.Fatal(err)
			}
			if len(parity) != limit || binary.BigEndian.Uint32(parity[:4]) != nativeDatagramParityMagic {
				t.Fatalf("parity wire: len=%d want=%d", len(parity), limit)
			}
			id, count, lastLength, _, ok := parseNativeDatagramParity(parity)
			if !ok || id != 23 || count != len(fragments) || lastLength != len(fragments[len(fragments)-1])-nativeDatagramFragmentHeaderSize {
				t.Fatalf("parsed parity: ok=%v id=%d count=%d last=%d", ok, id, count, lastLength)
			}
			for missing := range fragments {
				r := newNativeDatagramReassembler()
				now := time.Unix(1000, 0)
				got := r.add(parity, now)
				for index, fragment := range fragments {
					if index == missing {
						continue
					}
					next := r.add(fragment, now)
					if next != nil {
						if got != nil {
							t.Fatalf("missing %d produced two completed messages", missing)
						}
						got = next
					}
				}
				if !bytes.Equal(got, original) {
					t.Fatalf("missing frame %d: recovered %d bytes, want %d", missing, len(got), len(original))
				}
				if len(r.pending) != 0 || len(r.completed) != 1 {
					t.Fatalf("missing %d: pending=%d completed=%d", missing, len(r.pending), len(r.completed))
				}
				if r.add(fragments[missing], now) != nil {
					t.Fatalf("missing %d: completed id accepted a late copy", missing)
				}
			}
		})
	}
}

func TestNativeDatagramParityLateAndDuplicateArrival(t *testing.T) {
	original := encodeNativeDatagram(0x91, bytes.Repeat([]byte("single-erasure"), 220))
	fragments, err := fragmentNativeDatagram(original, 320, 41)
	if err != nil || len(fragments) < 3 {
		t.Fatalf("fragment setup: count=%d err=%v", len(fragments), err)
	}
	parity, err := nativeDatagramParityFrame(fragments)
	if err != nil {
		t.Fatal(err)
	}
	r := newNativeDatagramReassembler()
	now := time.Unix(1100, 0)
	if r.add(parity, now) != nil || r.add(parity, now) != nil {
		t.Fatal("parity alone or a duplicate completed a message")
	}
	var got []byte
	for index, fragment := range fragments {
		if index == 1 || index == 2 {
			continue
		}
		if r.add(fragment, now) != nil {
			t.Fatalf("frame %d completed with two data frames absent", index)
		}
	}
	if got = r.add(fragments[1], now); !bytes.Equal(got, original) {
		t.Fatal("parity did not recover the only remaining missing data frame")
	}
	if len(r.pending) != 0 || len(r.completed) != 1 {
		t.Fatalf("completed recovery retained pending=%d completed=%d", len(r.pending), len(r.completed))
	}
	if r.add(fragments[1], now) != nil || r.add(parity, now) != nil {
		t.Fatal("late duplicate revived a completed message")
	}

	// A parity frame arriving after all data frames except one can finish it.
	r = newNativeDatagramReassembler()
	for index, fragment := range fragments {
		if index == 0 {
			continue
		}
		if r.add(fragment, now) != nil {
			t.Fatal("completed without data frame zero or parity")
		}
	}
	if got = r.add(parity, now); !bytes.Equal(got, original) {
		t.Fatal("late parity did not recover data frame zero")
	}

	// Without parity, one missing data frame remains unrecovered.
	r = newNativeDatagramReassembler()
	for index, fragment := range fragments {
		if index == 0 {
			continue
		}
		if r.add(fragment, now) != nil {
			t.Fatal("completed without parity")
		}
	}
	if len(r.pending) != 1 || len(r.completed) != 0 {
		t.Fatalf("unprotected loss: pending=%d completed=%d", len(r.pending), len(r.completed))
	}
}

func TestNativeDatagramParityRejectsMalformedWithoutPendingState(t *testing.T) {
	original := encodeNativeDatagram(0xa1, bytes.Repeat([]byte("parity-validation"), 90))
	fragments, err := fragmentNativeDatagram(original, 256, 51)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := nativeDatagramParityFrame(fragments)
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(change func([]byte)) []byte {
		candidate := append([]byte(nil), valid...)
		change(candidate)
		return candidate
	}
	payloadLength := len(valid) - nativeDatagramParityHeaderSize
	small := make([]byte, nativeDatagramParityHeaderSize+minNativeDatagramParityPayload)
	binary.BigEndian.PutUint32(small[:4], nativeDatagramParityMagic)
	binary.BigEndian.PutUint64(small[4:12], 52)
	binary.BigEndian.PutUint16(small[12:14], 2)
	binary.BigEndian.PutUint16(small[14:16], 1)
	oversized := append(append([]byte(nil), valid[:nativeDatagramParityHeaderSize]...), make([]byte, maxNativeDatagramParityPayload+1)...)
	tests := []struct {
		name string
		raw  []byte
	}{
		{"short-header", valid[:nativeDatagramParityHeaderSize]},
		{"unknown-magic", mutate(func(b []byte) { binary.BigEndian.PutUint32(b[:4], 0xd1d1d1d1) })},
		{"zero-message-id", mutate(func(b []byte) { clear(b[4:12]) })},
		{"count-one", mutate(func(b []byte) { binary.BigEndian.PutUint16(b[12:14], 1) })},
		{"count-too-large", mutate(func(b []byte) { binary.BigEndian.PutUint16(b[12:14], uint16(nativeDatagramFragmentMaxCount+1)) })},
		{"last-length-zero", mutate(func(b []byte) { binary.BigEndian.PutUint16(b[14:16], 0) })},
		{"last-length-too-large", mutate(func(b []byte) { binary.BigEndian.PutUint16(b[14:16], uint16(payloadLength+1)) })},
		{"payload-too-short", valid[:nativeDatagramParityHeaderSize+minNativeDatagramParityPayload-1]},
		{"payload-too-large", oversized},
		{"total-too-short", small},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := newNativeDatagramReassembler()
			if got := r.add(tc.raw, time.Unix(1200, 0)); got != nil || len(r.pending) != 0 || len(r.completed) != 0 {
				t.Fatalf("malformed parity changed receiver state: got=%d pending=%d completed=%d", len(got), len(r.pending), len(r.completed))
			}
		})
	}
	if _, err := nativeDatagramParityFrame(fragments[:1]); err == nil {
		t.Fatal("accepted parity for a single data frame")
	}
	badCount := append([]byte(nil), fragments[1]...)
	binary.BigEndian.PutUint16(badCount[14:16], uint16(len(fragments)+1))
	if _, err := nativeDatagramParityFrame([][]byte{fragments[0], badCount}); err == nil {
		t.Fatal("accepted parity input with inconsistent count")
	}
}

func TestNativeDatagramParityReceiveGate(t *testing.T) {
	original := encodeNativeDatagram(0xb1, bytes.Repeat([]byte("receiver-policy"), 150))
	fragments, err := fragmentNativeDatagram(original, 320, 61)
	if err != nil {
		t.Fatal(err)
	}
	parity, err := nativeDatagramParityFrame(fragments)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1300, 0)
	disabled := &Session{conn: &Conn{nativeFragmentSize: 320}, nativeFragments: newNativeDatagramReassembler()}
	if got := disabled.acceptNativeDatagram(parity, now); got != nil || len(disabled.nativeFragments.pending) != 0 {
		t.Fatal("FEC-disabled receiver accepted LC1E")
	}
	for _, fragment := range fragments[1:] {
		if got := disabled.acceptNativeDatagram(fragment, now); got != nil {
			t.Fatal("FEC-disabled receiver completed from data except one frame")
		}
	}
	enabled := &Session{conn: &Conn{nativeFragmentSize: 320, nativeDatagramFEC: true}, nativeFragments: newNativeDatagramReassembler()}
	if got := enabled.acceptNativeDatagram(parity, now); got != nil {
		t.Fatal("parity alone completed a message")
	}
	var got []byte
	for index, fragment := range fragments[1:] {
		got = enabled.acceptNativeDatagram(fragment, now)
		if index < len(fragments)-2 && got != nil {
			t.Fatal("message completed with more than parity alone missing")
		}
	}
	if !bytes.Equal(got, original) {
		t.Fatal("FEC-enabled receiver did not restore original LC1D")
	}
}

func TestNativeDatagramFECSenderWireShapeAndBounds(t *testing.T) {
	for _, tc := range []struct {
		name       string
		size       int
		padding    bool
		redundancy int
		payload    int
	}{
		{"single-parity", 128, false, 0, 1500},
		{"parity-with-copies-and-padding", 256, true, 2, 5000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := make([]byte, tc.payload)
			for i := range payload {
				payload[i] = byte((i*17 + 3) % 256)
			}
			fake := &recordingNativeDatagrams{}
			c := &Conn{native: fake, nativeFragmentSize: tc.size, nativeFragmentRedundancy: tc.redundancy, nativeDatagramFEC: true, nativeDatagramPadding: tc.padding}
			sent, err := c.writeNativeDatagram(0x71, payload)
			if err != nil || !sent {
				t.Fatalf("send: sent=%v err=%v", sent, err)
			}
			limit := tc.size
			if tc.padding {
				limit -= nativeDatagramPaddingHeaderSize
			}
			original := encodeNativeDatagram(0x71, payload)
			fragments, err := fragmentNativeDatagram(original, limit, 1)
			if err != nil {
				t.Fatal(err)
			}
			parity, err := nativeDatagramParityFrame(fragments)
			if err != nil {
				t.Fatal(err)
			}
			wantCount := len(fragments)*(tc.redundancy+1) + 1
			if len(fake.sent) != wantCount {
				t.Fatalf("sent %d frames, want %d (%d data copies plus one parity)", len(fake.sent), wantCount, tc.redundancy+1)
			}
			for index, fragment := range fragments {
				want := fragment
				if tc.padding {
					want, err = padNativeDatagram(fragment, tc.size)
					if err != nil {
						t.Fatal(err)
					}
				}
				for copyIndex := 0; copyIndex <= tc.redundancy; copyIndex++ {
					got := fake.sent[index*(tc.redundancy+1)+copyIndex]
					if !bytes.Equal(got, want) {
						t.Fatalf("fragment %d copy %d differs", index, copyIndex)
					}
				}
			}
			last := fake.sent[len(fake.sent)-1]
			if tc.padding {
				if len(last) != tc.size || binary.BigEndian.Uint32(last[:4]) != nativeDatagramPaddingMagic {
					t.Fatalf("padded parity wire: len=%d", len(last))
				}
				last, err = unpadNativeDatagram(last)
				if err != nil {
					t.Fatal(err)
				}
			}
			if !bytes.Equal(last, parity) {
				t.Fatal("last frame is not the expected LC1E parity")
			}
			r := newNativeDatagramReassembler()
			now := time.Unix(1400, 0)
			if got := r.add(last, now); got != nil {
				t.Fatal("parity alone completed message")
			}
			if got := r.add(fragments[0], now); got != nil {
				t.Fatal("one data frame completed message")
			}
		})
	}

	smallFake := &recordingNativeDatagrams{}
	small := &Conn{native: smallFake, nativeFragmentSize: 320, nativeDatagramFEC: true}
	if sent, err := small.writeNativeDatagram(0x72, []byte("fits without fragmentation")); err != nil || !sent || len(smallFake.sent) != 1 || binary.BigEndian.Uint32(smallFake.sent[0][:4]) != nativeDatagramMagic {
		t.Fatalf("small datagram must stay plain LC1D without parity: sent=%d err=%v", len(smallFake.sent), err)
	}
	if small.fragmentSeq.Load() != 0 {
		t.Fatal("unfragmented message consumed a fragment sequence number")
	}
	invalidFake := &recordingNativeDatagrams{}
	invalid := &Conn{native: invalidFake, nativeDatagramFEC: true}
	if sent, err := invalid.writeNativeDatagram(0x73, make([]byte, 1500)); err == nil || sent || len(invalidFake.sent) != 0 {
		t.Fatalf("FEC without fragmentation was not rejected: sent=%v err=%v writes=%d", sent, err, len(invalidFake.sent))
	}
}

func TestNormalizeQUICDatagramFECOptIn(t *testing.T) {
	for _, in := range []TransportConfig{
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFEC: true},
		{Mode: "quic", QUICDatagrams: true, QUICDatagramFragmentSize: 134, QUICDatagramFragmentRedundancy: 1, QUICDatagramFEC: true, QUICDatagramPadding: true, QUICDatagramJitterMS: 3},
	} {
		got, err := NormalizeTransport(in, StreamPath)
		if err != nil || !got.QUICDatagramFEC || got.QUICDatagramFragmentSize != in.QUICDatagramFragmentSize || got.QUICDatagramPadding != in.QUICDatagramPadding || got.QUICDatagramFragmentRedundancy != in.QUICDatagramFragmentRedundancy || got.QUICDatagramJitterMS != in.QUICDatagramJitterMS {
			t.Fatalf("FEC opt-in: got=%+v err=%v", got, err)
		}
	}
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: 512}, StreamPath)
	if err != nil || legacy.QUICDatagramFEC {
		t.Fatalf("default must not enable FEC: got=%+v err=%v", legacy, err)
	}
	for _, in := range []TransportConfig{
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFEC: true},
		{Mode: TransportQUIC, QUICDatagramFragmentSize: 512, QUICDatagramFEC: true},
		{Mode: TransportHTTPS, QUICDatagramFEC: true},
		{Mode: TransportHTTPS, QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFEC: true},
	} {
		if got, err := NormalizeTransport(in, StreamPath); err == nil {
			t.Fatalf("FEC accepted without QUIC native fragmentation: %+v", got)
		}
	}
}

func TestSOCKS5ParityNativeQUICDatagramsEndToEnd(t *testing.T) {
	proxyAddr, relay, client := startTransportIntegrationWithClient(t, TransportQUIC, FingerprintGo, TransportConfig{
		QUICDatagrams: true, QUICDatagramFragmentSize: 512, QUICDatagramFragmentRedundancy: 1, QUICDatagramFEC: true, QUICDatagramPadding: true, QUICDatagramJitterMS: 5,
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
	large := bytes.Repeat([]byte("single-erasure-native-quic-"), 240)
	for i, payload := range [][]byte{[]byte("small datagram without parity"), large} {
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
	if !ok || sess.conn.native == nil || !sess.conn.nativeDatagramFEC || !sess.conn.nativeDatagramPadding || sess.conn.nativeFragmentSize != 512 || sess.conn.nativeFragmentRedundancy != 1 || sess.conn.nativeDatagramJitter != 5*time.Millisecond || sess.nativeFragments == nil {
		t.Fatal("client did not retain the complete FEC/padding/redundancy/jitter policy")
	}
	var usage TransportUsage
	for _, candidate := range relay.TransportUsage() {
		if candidate.Mode == TransportQUIC {
			usage = candidate
		}
	}
	if usage.Accepted != 1 || usage.PayloadRxBytes == 0 || usage.PayloadTxBytes == 0 || usage.RecordRxBytes < usage.PayloadRxBytes || usage.RecordTxBytes < usage.PayloadTxBytes {
		t.Fatalf("FEC native UDP accounting = %+v", usage)
	}
}
