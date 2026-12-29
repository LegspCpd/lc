package lc

import (
	"bytes"
	"errors"
	"io"
	"sync/atomic"
	"testing"
)

func TestPayloadWriterCountsDeliveredBytesBeforeQuotaRefusal(t *testing.T) {
	var counter atomic.Uint64
	var observed []uint64
	session := &transportSession{clientID: "metered"}
	session.onPayload = func(id string, n uint64) bool {
		if id != "metered" {
			t.Fatalf("observer received client id %q", id)
		}
		observed = append(observed, n)
		return counter.Load() < 5
	}
	var dst bytes.Buffer
	writer := payloadWriter{dst: &dst, counter: &counter, session: session}
	if n, err := writer.Write([]byte("abcd")); err != nil || n != 4 || dst.String() != "abcd" || counter.Load() != 4 {
		t.Fatalf("accepted payload: n=%d err=%v buffer=%q counter=%d", n, err, dst.String(), counter.Load())
	}
	n, err := writer.Write([]byte("ef"))
	if n != 2 || !errors.Is(err, ErrPayloadQuota) || dst.String() != "abcdef" || counter.Load() != 6 {
		t.Fatalf("refused payload was not delivered atomically before error: n=%d err=%v buffer=%q counter=%d", n, err, dst.String(), counter.Load())
	}
	if len(observed) != 2 || observed[0] != 4 || observed[1] != 2 {
		t.Fatalf("observer callbacks = %v", observed)
	}
	if session.payloadTx.Load() != 0 || session.payloadRx.Load() != 0 {
		t.Fatal("caller-selected direction counter was unexpectedly updated")
	}
}

func TestCopyPayloadPropagatesQuotaAfterAcceptedChunk(t *testing.T) {
	var counter atomic.Uint64
	session := &transportSession{clientID: "metered", onPayload: func(_ string, _ uint64) bool { return false }}
	var dst bytes.Buffer
	copied, err := copyPayload(&dst, bytes.NewReader(bytes.Repeat([]byte{'z'}, 64)), session, &counter, nil)
	if copied != 64 || !errors.Is(err, ErrPayloadQuota) {
		t.Fatalf("copyPayload = %d, %v; want delivered 64 and ErrPayloadQuota", copied, err)
	}
	if int64(dst.Len()) != copied || counter.Load() != uint64(copied) {
		t.Fatalf("buffer=%d counter=%d copied=%d", dst.Len(), counter.Load(), copied)
	}
}

func TestPayloadAccountingIgnoresZeroAndPreservesWriteFailure(t *testing.T) {
	var counter atomic.Uint64
	called := 0
	session := &transportSession{clientID: "metered", onPayload: func(string, uint64) bool {
		called++
		return false
	}}
	if err := session.addPayload(&counter, 0); err != nil || called != 0 || counter.Load() != 0 {
		t.Fatalf("zero-byte accounting: err=%v calls=%d counter=%d", err, called, counter.Load())
	}
	if err := session.addPayload(&session.payloadTx, 7); !errors.Is(err, ErrPayloadQuota) || called != 1 || session.payloadTx.Load() != 7 {
		t.Fatalf("direction accounting: err=%v calls=%d tx=%d", err, called, session.payloadTx.Load())
	}

	sentinel := errors.New("short write")
	writer := payloadWriter{dst: shortWriter{n: 3, err: sentinel}, counter: &counter, session: session}
	n, err := writer.Write([]byte("hello"))
	if n != 3 || !errors.Is(err, sentinel) || errors.Is(err, ErrPayloadQuota) || counter.Load() != 3 || called != 2 {
		t.Fatalf("underlying short write: n=%d err=%v counter=%d calls=%d", n, err, counter.Load(), called)
	}
}

type shortWriter struct {
	n   int
	err error
}

func (w shortWriter) Write([]byte) (int, error) { return w.n, w.err }

var _ io.Writer = shortWriter{}
