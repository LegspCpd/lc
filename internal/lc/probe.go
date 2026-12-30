package lc

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net"
	"time"
)

const probeNonceSize = 16

// ProbeHandshake performs one fresh, mutually authenticated LC-1 handshake on
// the client's configured carrier, waits for the relay's authenticated PONG
// after session admission, then closes that temporary session. The round trip
// also verifies that the selected carrier can deliver an encrypted control
// record after the handshake. It measures only client-to-relay control-plane
// setup: it does not use an existing shared session, resolve or contact a
// destination, transfer application payload, or measure throughput, packet
// loss, or censorship resistance. The relay must support the LC-1 liveness
// control extension; older relays will reject the probe during session setup.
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
	if err != nil {
		return time.Since(start), err
	}
	// This session is deliberately not installed in Client.sess. It exists
	// only for this authenticated setup measurement and liveness round trip.
	// Its probe-owned channel means no application stream or target is needed.
	defer func() { _ = sess.Close() }()
	nonce := make([]byte, probeNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return time.Since(start), err
	}
	// Drop any unsolicited reply already buffered before our challenge. Honest
	// relays never send PONG without a matching PING.
	select {
	case <-sess.pong:
	default:
	}
	if err := sess.conn.WriteFrame(FramePing, 0, nonce); err != nil {
		return time.Since(start), err
	}
	select {
	case <-ctx.Done():
		return time.Since(start), ctx.Err()
	case <-c.lifeCtx.Done():
		return time.Since(start), net.ErrClosed
	case <-sess.Closed():
		if err := sess.Err(); err != nil {
			return time.Since(start), err
		}
		return time.Since(start), errors.New("lc: probe session closed before relay acknowledgement")
	case reply := <-sess.pong:
		if !bytes.Equal(reply, nonce) {
			return time.Since(start), errors.New("lc: relay probe acknowledgement did not match the challenge")
		}
		if err := ctx.Err(); err != nil {
			return time.Since(start), err
		}
		if c.lifeCtx.Err() != nil {
			return time.Since(start), net.ErrClosed
		}
		return time.Since(start), nil
	}
}
