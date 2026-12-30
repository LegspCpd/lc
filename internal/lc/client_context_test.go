package lc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"
)

// transientExpiredContext models the narrow interval after a context deadline
// has elapsed but before its timer callback records Err. Its nil Done channel
// is intentional: these tests exercise only dialContextError's classification.
type transientExpiredContext struct {
	context.Context
	deadline time.Time
}

func (c transientExpiredContext) Deadline() (time.Time, bool) {
	return c.deadline, true
}

func TestDialContextErrorNormalizesExpiredSocketDeadline(t *testing.T) {
	c := &Client{lifeCtx: context.Background()}
	ctx := transientExpiredContext{
		Context:  context.Background(),
		deadline: time.Now().Add(-time.Millisecond),
	}
	transportErr := fmt.Errorf("lc: read upgrade response: %w", os.ErrDeadlineExceeded)
	if err := ctx.Err(); err != nil {
		t.Fatalf("test context unexpectedly marked done: %v", err)
	}
	if got := c.dialContextError(ctx, transportErr); !errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf("dialContextError = %v, want context.DeadlineExceeded", got)
	}
}

func TestDialContextErrorPreservesEarlierNetworkTimeout(t *testing.T) {
	c := &Client{lifeCtx: context.Background()}
	ctx := transientExpiredContext{
		Context:  context.Background(),
		deadline: time.Now().Add(time.Hour),
	}
	transportErr := fmt.Errorf("lc: read upgrade response: %w", os.ErrDeadlineExceeded)
	got := c.dialContextError(ctx, transportErr)
	if !errors.Is(got, os.ErrDeadlineExceeded) || errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf("dialContextError = %v, want the independent transport timeout", got)
	}
}

func TestDialContextErrorPreservesNonTimeoutFailure(t *testing.T) {
	c := &Client{lifeCtx: context.Background()}
	ctx := transientExpiredContext{
		Context:  context.Background(),
		deadline: time.Now().Add(-time.Millisecond),
	}
	sentinel := errors.New("lc: malformed upgrade response")
	got := c.dialContextError(ctx, sentinel)
	if !errors.Is(got, sentinel) || errors.Is(got, context.DeadlineExceeded) {
		t.Fatalf("dialContextError = %v, want the original non-timeout failure", got)
	}
}
