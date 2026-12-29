package lc

import (
	"bytes"
	"errors"
	"io"
	"sync/atomic"
	"testing"
)

func TestPayloadWriterAppliesGrantedPrefixesAndForwardsSessionCancellation(t *testing.T) {
	var counter atomic.Uint64
	var observed []uint64
	done := make(chan struct{})
	session := &transportSession{clientID: "shaped", done: done, onPayload: func(id string, n uint64) bool {
		if id != "shaped" {
			t.Fatalf("observer got client id %q", id)
		}
		observed = append(observed, n)
		return true
	}}
	var requested []uint64
	grants := []uint64{3, 2, 5}
	session.onPace = func(id string, n uint64, whole bool, cancel <-chan struct{}) (uint64, error) {
		if id != "shaped" || whole || cancel != done || len(requested) >= len(grants) {
			t.Fatalf("unexpected pace call: id=%q want=%d whole=%v", id, n, whole)
		}
		requested = append(requested, n)
		return grants[len(requested)-1], nil
	}
	var dst bytes.Buffer
	writer := payloadWriter{dst: &dst, counter: &counter, session: session}
	n, err := writer.Write([]byte("abcdefghij"))
	if n != 10 || err != nil || dst.String() != "abcdefghij" || counter.Load() != 10 {
		t.Fatalf("paced write: n=%d err=%v dst=%q counter=%d", n, err, dst.String(), counter.Load())
	}
	if len(requested) != 3 || requested[0] != 10 || requested[1] != 7 || requested[2] != 5 {
		t.Fatalf("pace requests = %v, want [10 7 5]", requested)
	}
	if len(observed) != 3 || observed[0] != 3 || observed[1] != 2 || observed[2] != 5 {
		t.Fatalf("accepted payload prefix sizes = %v, want [3 2 5]", observed)
	}
}

func TestPayloadWriterRejectsInvalidPacerGrantsAndPropagatesErrors(t *testing.T) {
	for _, grant := range []uint64{0, 6} {
		var dst bytes.Buffer
		var counter atomic.Uint64
		session := &transportSession{clientID: "shaped", onPayload: func(string, uint64) bool { return true }}
		session.onPace = func(string, uint64, bool, <-chan struct{}) (uint64, error) {
			return grant, nil
		}
		n, err := (payloadWriter{dst: &dst, counter: &counter, session: session}).Write([]byte("hello"))
		if err == nil || !errors.Is(err, ErrPayloadPacing) {
			t.Fatalf("grant %d: err=%v, want ErrPayloadPacing", grant, err)
		}
		if n != 0 || dst.Len() != 0 || counter.Load() != 0 {
			t.Fatalf("invalid grant %d wrote data: n=%d dst=%q counter=%d", grant, n, dst.String(), counter.Load())
		}
	}

	sentinel := errors.New("pacing stopped")
	var dst bytes.Buffer
	var counter atomic.Uint64
	session := &transportSession{clientID: "shaped", onPayload: func(string, uint64) bool { return true }}
	calls := 0
	session.onPace = func(_ string, _ uint64, _ bool, _ <-chan struct{}) (uint64, error) {
		calls++
		if calls == 1 {
			return 2, nil
		}
		return 0, sentinel
	}
	n, err := (payloadWriter{dst: &dst, counter: &counter, session: session}).Write([]byte("hello"))
	if n != 2 || !errors.Is(err, sentinel) || dst.String() != "he" || counter.Load() != 2 || calls != 2 {
		t.Fatalf("pacer failure after prefix: n=%d err=%v dst=%q counter=%d calls=%d", n, err, dst.String(), counter.Load(), calls)
	}

	calls = 0
	dst.Reset()
	counter.Store(0)
	session = &transportSession{clientID: "shaped", onPayload: func(string, uint64) bool { return true }}
	session.onPace = func(_ string, _ uint64, _ bool, _ <-chan struct{}) (uint64, error) {
		calls++
		if calls == 1 {
			return 2, nil
		}
		return 6, nil
	}
	n, err = (payloadWriter{dst: &dst, counter: &counter, session: session}).Write([]byte("hello"))
	if n != 2 || !errors.Is(err, ErrPayloadPacing) || dst.String() != "he" || counter.Load() != 2 || calls != 2 {
		t.Fatalf("overlong grant after prefix: n=%d err=%v dst=%q counter=%d calls=%d", n, err, dst.String(), counter.Load(), calls)
	}
}

func TestPayloadWriterUsesStreamCancellationInsteadOfSessionCancellation(t *testing.T) {
	sessionDone := make(chan struct{})
	streamDone := make(chan struct{})
	entered := make(chan struct{})
	session := &transportSession{clientID: "shaped", done: sessionDone, onPayload: func(string, uint64) bool {
		t.Fatal("payload was accepted after its stream was cancelled")
		return false
	}}
	session.onPace = func(id string, want uint64, whole bool, cancel <-chan struct{}) (uint64, error) {
		if id != "shaped" || want != 5 || whole || cancel != streamDone {
			t.Errorf("unexpected pace call: id=%q want=%d whole=%v", id, want, whole)
		}
		close(entered)
		select {
		case <-cancel:
			return 0, ErrPayloadPacing
		case <-sessionDone:
			t.Error("pacer used the still-open session lifetime for a closed stream")
			return 0, ErrPayloadPacing
		}
	}
	var dst bytes.Buffer
	var counter atomic.Uint64
	done := make(chan error, 1)
	go func() {
		_, err := (payloadWriter{dst: &dst, counter: &counter, session: session, cancel: streamDone}).Write([]byte("hello"))
		done <- err
	}()
	<-entered
	close(streamDone)
	if err := <-done; !errors.Is(err, ErrPayloadPacing) {
		t.Fatalf("cancelled stream returned %v, want ErrPayloadPacing", err)
	}
	if dst.Len() != 0 || counter.Load() != 0 {
		t.Fatalf("cancelled stream wrote data: dst=%q counter=%d", dst.String(), counter.Load())
	}
	select {
	case <-sessionDone:
		t.Fatal("session cancellation channel was unexpectedly closed")
	default:
	}
}

func TestPayloadWriterPropagatesQuotaAndUnderlyingWriteErrors(t *testing.T) {
	var counter atomic.Uint64
	var session *transportSession
	delivered := 0
	session = &transportSession{clientID: "shaped"}
	session.onPayload = func(_ string, n uint64) bool {
		delivered += int(n)
		return delivered <= 4
	}
	paceCalls := 0
	session.onPace = func(_ string, want uint64, whole bool, _ <-chan struct{}) (uint64, error) {
		if whole || want == 0 {
			t.Fatalf("unexpected stream pace: want=%d whole=%v", want, whole)
		}
		paceCalls++
		if want > 2 {
			want = 2
		}
		return want, nil
	}
	var dst bytes.Buffer
	n, err := (payloadWriter{dst: &dst, counter: &counter, session: session}).Write([]byte("abcde"))
	if n != 5 || !errors.Is(err, ErrPayloadQuota) || dst.String() != "abcde" || counter.Load() != 5 || paceCalls != 3 {
		t.Fatalf("quota revocation during paced write: n=%d err=%v dst=%q counter=%d pace=%d", n, err, dst.String(), counter.Load(), paceCalls)
	}

	sentinel := errors.New("short sink")
	session = &transportSession{clientID: "shaped", onPayload: func(string, uint64) bool { return true }}
	session.onPace = func(_ string, want uint64, whole bool, _ <-chan struct{}) (uint64, error) {
		if want != 5 || whole {
			t.Fatalf("unexpected stream request: want=%d whole=%v", want, whole)
		}
		return 5, nil
	}
	n, err = (payloadWriter{dst: shortWriter{n: 3, err: sentinel}, counter: &counter, session: session}).Write([]byte("hello"))
	if n != 3 || !errors.Is(err, sentinel) || errors.Is(err, ErrPayloadPacing) || errors.Is(err, ErrPayloadQuota) {
		t.Fatalf("sink error with successful pacing: n=%d err=%v", n, err)
	}

	paceCalls = 0
	session.onPace = func(_ string, want uint64, whole bool, _ <-chan struct{}) (uint64, error) {
		paceCalls++
		if want != 5 || whole {
			t.Fatalf("unexpected stream request for short nil writer: want=%d whole=%v", want, whole)
		}
		return 5, nil
	}
	n, err = (payloadWriter{dst: shortWriter{n: 3}, counter: &counter, session: session}).Write([]byte("hello"))
	if n != 3 || !errors.Is(err, io.ErrShortWrite) || paceCalls != 1 {
		t.Fatalf("short sink without error: n=%d err=%v pace=%d; want io.ErrShortWrite after one grant", n, err, paceCalls)
	}
}
