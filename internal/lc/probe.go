package lc

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"time"
)

const (
	probeNonceSize = 16
	// MaxProbeSamples bounds the sequential authenticated control replies a
	// caller can request on one temporary probe session.
	MaxProbeSamples = 10
)

// ProbeControlResult distinguishes the original probe duration from the
// individual control-plane round trips. FirstReply runs from before dialing
// through the first matching PONG, including carrier setup and LC-1 mutual
// authentication. Each RTT runs from writing one fresh PING to receiving its
// matching encrypted PONG on that already-admitted session. RTT contains only
// completed samples, including partial samples returned alongside an error.
type ProbeControlResult struct {
	FirstReply time.Duration
	RTT        []time.Duration
}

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
	result, err := c.ProbeControl(ctx, 1)
	return result.FirstReply, err
}

// ProbeControl performs one fresh, mutually authenticated LC-1 setup followed
// by samples sequential encrypted PING/PONG exchanges on the same temporary
// session. Each challenge is a new random nonce and each reply must match it
// exactly. It measures control-plane responsiveness only, not throughput,
// packet loss, jitter guarantees, a proxy destination or data-path health.
// samples must be in 1..MaxProbeSamples; an invalid count fails before taking
// the dial slot. The context deadline covers setup and every requested reply.
// Cancellation and Close interrupt the wait without installing the session in
// Client.sess. Completed RTT samples may be returned with an error.
func (c *Client) ProbeControl(ctx context.Context, samples int) (ProbeControlResult, error) {
	result := ProbeControlResult{}
	if samples < 1 || samples > MaxProbeSamples {
		return result, fmt.Errorf("lc: probe samples %d is outside 1..%d", samples, MaxProbeSamples)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now()
	if err := ctx.Err(); err != nil {
		result.FirstReply = time.Since(start)
		return result, err
	}
	select {
	case <-ctx.Done():
		result.FirstReply = time.Since(start)
		return result, ctx.Err()
	case <-c.lifeCtx.Done():
		result.FirstReply = time.Since(start)
		return result, net.ErrClosed
	case <-c.dialSlot:
	}
	defer func() { c.dialSlot <- struct{}{} }()
	if err := ctx.Err(); err != nil {
		result.FirstReply = time.Since(start)
		return result, err
	}
	if c.lifeCtx.Err() != nil {
		result.FirstReply = time.Since(start)
		return result, net.ErrClosed
	}
	sess, err := c.dialSession(ctx)
	if err != nil {
		result.FirstReply = time.Since(start)
		return result, err
	}
	// This session is deliberately not installed in Client.sess. It exists
	// only for this authenticated setup measurement and its bounded control
	// round trips.
	// Its probe-owned channel means no application stream or target is needed.
	defer func() { _ = sess.Close() }()
	result.RTT = make([]time.Duration, 0, samples)
	fail := func(err error) (ProbeControlResult, error) {
		if result.FirstReply == 0 {
			result.FirstReply = time.Since(start)
		}
		return result, err
	}
	for sample := 0; sample < samples; sample++ {
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if c.lifeCtx.Err() != nil {
			return fail(net.ErrClosed)
		}
		nonce := make([]byte, probeNonceSize)
		if _, err := rand.Read(nonce); err != nil {
			return fail(err)
		}
		// Drop any unsolicited reply already buffered before our challenge.
		// Honest relays never send PONG without a matching PING.
		select {
		case <-sess.pong:
		default:
		}
		sent := time.Now()
		if err := sess.conn.WriteFrame(FramePing, 0, nonce); err != nil {
			return fail(err)
		}
		select {
		case <-ctx.Done():
			return fail(ctx.Err())
		case <-c.lifeCtx.Done():
			return fail(net.ErrClosed)
		case <-sess.Closed():
			if err := sess.Err(); err != nil {
				return fail(err)
			}
			return fail(errors.New("lc: probe session closed before relay acknowledgement"))
		case reply := <-sess.pong:
			if !bytes.Equal(reply, nonce) {
				return fail(errors.New("lc: relay probe acknowledgement did not match the challenge"))
			}
			rtt := time.Since(sent)
			if rtt <= 0 {
				rtt = time.Nanosecond
			}
			result.RTT = append(result.RTT, rtt)
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if c.lifeCtx.Err() != nil {
			return fail(net.ErrClosed)
		}
		if sample == 0 {
			result.FirstReply = time.Since(start)
		}
	}
	return result, nil
}
