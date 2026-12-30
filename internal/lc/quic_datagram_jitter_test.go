package lc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestNormalizeQUICDatagramJitterOptIn(t *testing.T) {
	path := StreamPath
	for _, millis := range []int{0, 1, 25, MaxQUICDatagramJitterMS} {
		in := TransportConfig{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramJitterMS: millis}
		got, err := NormalizeTransport(in, path)
		if err != nil || got.QUICDatagramJitterMS != millis || !got.QUICDatagrams || got.QUICDatagramFragmentSize != 0 || got.QUICDatagramPadding {
			t.Fatalf("jitter %d ms: normalized=%+v err=%v", millis, got, err)
		}
	}
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportQUIC}, path)
	if err != nil || legacy.QUICDatagramJitterMS != 0 {
		t.Fatalf("default native datagram jitter must stay disabled: %+v err=%v", legacy, err)
	}
	combined, err := NormalizeTransport(TransportConfig{
		Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramFragmentSize: 512,
		QUICDatagramFragmentRedundancy: 2, QUICDatagramPadding: true, QUICDatagramJitterMS: MaxQUICDatagramJitterMS,
	}, path)
	if err != nil || combined.QUICDatagramJitterMS != MaxQUICDatagramJitterMS || combined.QUICDatagramFragmentSize != 512 || combined.QUICDatagramFragmentRedundancy != 2 || !combined.QUICDatagramPadding {
		t.Fatalf("jitter must compose with native fragmentation, redundancy and padding: %+v err=%v", combined, err)
	}
	for _, in := range []TransportConfig{
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramJitterMS: -1},
		{Mode: TransportQUIC, QUICDatagrams: true, QUICDatagramJitterMS: MaxQUICDatagramJitterMS + 1},
		{Mode: TransportQUIC, QUICDatagramJitterMS: 1},
		{Mode: TransportHTTPS, QUICDatagramJitterMS: 1},
		{Mode: TransportHTTPS, QUICDatagrams: true, QUICDatagramJitterMS: 1},
		{Mode: TransportGRPC, QUICDatagrams: true, QUICDatagramJitterMS: 1},
	} {
		if got, err := NormalizeTransport(in, path); err == nil {
			t.Fatalf("invalid native datagram jitter accepted: %+v", got)
		}
	}
}

type jitterObservedNativeDatagrams struct {
	events []string
	sent   [][]byte
}

func (r *jitterObservedNativeDatagrams) SendDatagram(p []byte) error {
	r.events = append(r.events, "send")
	r.sent = append(r.sent, append([]byte(nil), p...))
	return nil
}

func (r *jitterObservedNativeDatagrams) ReceiveDatagram(context.Context) ([]byte, error) {
	return nil, io.EOF
}

func TestNativeDatagramJitterDelaysWholeMessageOnceBeforeFirstSend(t *testing.T) {
	const maximum = 250 * time.Millisecond
	const sampled = 37 * time.Millisecond
	for _, tc := range []struct {
		name         string
		payload      []byte
		fragmentSize int
		redundancy   int
	}{
		{name: "unfragmented", payload: []byte("one delayed native datagram")},
		{name: "fragmented redundant copies", payload: bytes.Repeat([]byte("one-delay-per-message-"), 400), fragmentSize: 384, redundancy: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &jitterObservedNativeDatagrams{}
			c := &Conn{native: fake, nativeFragmentSize: tc.fragmentSize, nativeFragmentRedundancy: tc.redundancy, nativeDatagramJitter: maximum}
			var bounds []time.Duration
			var waits []time.Duration
			c.nativeDatagramJitterSample = func(upper time.Duration) time.Duration {
				bounds = append(bounds, upper)
				return sampled
			}
			c.nativeDatagramJitterWait = func(delay time.Duration) error {
				fake.events = append(fake.events, "wait")
				waits = append(waits, delay)
				return nil
			}
			sent, err := c.writeNativeDatagram(0x43, tc.payload)
			if err != nil || !sent {
				t.Fatalf("send: sent=%v err=%v", sent, err)
			}
			if len(bounds) != 1 || bounds[0] != maximum+time.Nanosecond {
				t.Fatalf("jitter sampling bounds = %v, want exactly [%v]", bounds, maximum+time.Nanosecond)
			}
			if len(waits) != 1 || waits[0] != sampled {
				t.Fatalf("waits = %v, want exactly [%v]", waits, sampled)
			}
			raw := encodeNativeDatagram(0x43, tc.payload)
			expected := [][]byte{raw}
			if tc.fragmentSize > 0 {
				var fragmentErr error
				expected, fragmentErr = fragmentNativeDatagram(raw, tc.fragmentSize, 1)
				if fragmentErr != nil || len(expected) < 2 {
					t.Fatalf("fragment setup: count=%d err=%v", len(expected), fragmentErr)
				}
			}
			copies := tc.redundancy + 1
			if len(fake.sent) != copies*len(expected) || len(fake.events) != 1+len(fake.sent) || fake.events[0] != "wait" {
				t.Fatalf("wire sends=%d events=%v, want one wait before all %d copies of %d encoded messages", len(fake.sent), fake.events, copies, len(expected))
			}
			for i, fragment := range expected {
				for copy := 0; copy < copies; copy++ {
					if !bytes.Equal(fake.sent[i*copies+copy], fragment) {
						t.Fatalf("encoded datagram %d copy %d changed by sender-side jitter", i, copy)
					}
				}
			}
		})
	}
}

func TestNativeDatagramJitterZeroIsNoOp(t *testing.T) {
	fake := &jitterObservedNativeDatagrams{}
	c := &Conn{native: fake}
	sampleCalled, waitCalled := false, false
	c.nativeDatagramJitterSample = func(time.Duration) time.Duration {
		sampleCalled = true
		return time.Millisecond
	}
	c.nativeDatagramJitterWait = func(time.Duration) error {
		waitCalled = true
		return nil
	}
	sent, err := c.writeNativeDatagram(0x43, []byte("no jitter configured"))
	if err != nil || !sent || len(fake.sent) != 1 || len(fake.events) != 1 || fake.events[0] != "send" {
		t.Fatalf("default send: sent=%v err=%v datagrams=%d events=%v", sent, err, len(fake.sent), fake.events)
	}
	if sampleCalled || waitCalled {
		t.Fatalf("disabled jitter invoked hooks: sample=%v wait=%v", sampleCalled, waitCalled)
	}
}

func TestNativeDatagramJitterWaitHonorsConnClose(t *testing.T) {
	fake := &jitterObservedNativeDatagrams{}
	done := make(chan struct{})
	c := &Conn{native: fake, nativeDatagramJitter: 500 * time.Millisecond, done: done}
	sampled := false
	c.nativeDatagramJitterSample = func(upper time.Duration) time.Duration {
		sampled = true
		return upper - time.Nanosecond
	}
	close(done)
	sent, err := c.writeNativeDatagram(0x43, []byte("cancel this delayed datagram"))
	if sent || !errors.Is(err, errConnClosed) || !sampled || len(fake.sent) != 0 {
		t.Fatalf("closed connection: sent=%v err=%v sampled=%v datagrams=%d", sent, err, sampled, len(fake.sent))
	}
}
