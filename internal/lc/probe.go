package lc

import (
	"context"
	"net"
	"time"
)

// ProbeHandshake performs one fresh, mutually authenticated LC-1 handshake on
// the client's configured carrier, then closes that temporary session. It
// measures only this client-to-relay control-plane setup. It does not use an
// existing shared session, resolve or contact a destination, transfer payload,
// or measure throughput, packet loss, or censorship resistance.
//
// Concurrent calls and ordinary proxy acquisition are serialized with the
// same dial slot. Canceling ctx interrupts waits and in-flight I/O; Close also
// interrupts a probe with net.ErrClosed.
func (c *Client) ProbeHandshake(ctx context.Context) (time.Duration, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now()
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	select {
	case <-ctx.Done():
		return time.Since(start), ctx.Err()
	case <-c.lifeCtx.Done():
		return time.Since(start), net.ErrClosed
	case <-c.dialSlot:
	}
	defer func() { c.dialSlot <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		return time.Since(start), err
	}
	if c.lifeCtx.Err() != nil {
		return time.Since(start), net.ErrClosed
	}
	sess, err := c.dialSession(ctx)
	elapsed := time.Since(start)
	if err != nil {
		return elapsed, err
	}
	// This session is deliberately not installed in Client.sess. It exists
	// only for this authenticated setup measurement.
	_ = sess.Close()
	return elapsed, nil
}
