package lc

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// This file implements only what the LC raw carriers need from RFC 6455 and
// the HTTP/1.1 Upgrade convention: binary streams, masking, ping/pong, close,
// and unfragmented data messages. LC never sends or accepts text messages or
// extensions. Clients must mask frames; servers must not.
const (
	wsOpContinuation = 0x0
	wsOpText         = 0x1
	wsOpBinary       = 0x2
	wsOpClose        = 0x8
	wsOpPing         = 0x9
	wsOpPong         = 0xa

	wsMaxPayload = 16 << 20
	wsWriteChunk = 32 << 10
	wsGUID       = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
)

// bufferedUpgradeConn preserves bytes already read past the HTTP headers.
type bufferedUpgradeConn struct {
	raw io.ReadWriteCloser
	br  *bufio.Reader
}

func (b *bufferedUpgradeConn) Read(p []byte) (int, error)  { return b.br.Read(p) }
func (b *bufferedUpgradeConn) Write(p []byte) (int, error) { return b.raw.Write(p) }
func (b *bufferedUpgradeConn) Close() error                { return b.raw.Close() }

type wsConn struct {
	raw      io.ReadWriteCloser
	br       *bufio.Reader
	isClient bool
	rmu      sync.Mutex
	wmu      sync.Mutex
	buf      []byte
	closed   bool
}

func newWSConn(raw io.ReadWriteCloser, br *bufio.Reader, isClient bool) *wsConn {
	if br == nil {
		br = bufio.NewReaderSize(raw, 32<<10)
	}
	return &wsConn{raw: raw, br: br, isClient: isClient}
}

func wsAcceptKey(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

func (w *wsConn) writeFrameLocked(opcode byte, payload []byte) error {
	if len(payload) > wsWriteChunk {
		return errors.New("lc: WebSocket frame writer given oversized frame")
	}
	header := make([]byte, 2)
	header[0] = 0x80 | opcode // FIN, RSV1/2/3 all zero
	maskBit := byte(0)
	if w.isClient {
		maskBit = 0x80
	}
	switch {
	case len(payload) < 126:
		header[1] = maskBit | byte(len(payload))
	case len(payload) <= 0xffff:
		header[1] = maskBit | 126
		header = append(header, byte(len(payload)>>8), byte(len(payload)))
	default:
		header[1] = maskBit | 127
		var ext [8]byte
		binary.BigEndian.PutUint64(ext[:], uint64(len(payload)))
		header = append(header, ext[:]...)
	}
	body := payload
	if w.isClient {
		var key [4]byte
		if _, err := io.ReadFull(rand.Reader, key[:]); err != nil {
			return err
		}
		header = append(header, key[:]...)
		body = make([]byte, len(payload))
		for i := range payload {
			body[i] = payload[i] ^ key[i&3]
		}
	}
	frame := make([]byte, 0, len(header)+len(body))
	frame = append(frame, header...)
	frame = append(frame, body...)
	return writeAll(w.raw, frame)
}

func (w *wsConn) writeData(p []byte) error {
	w.wmu.Lock()
	defer w.wmu.Unlock()
	for len(p) > 0 {
		n := len(p)
		if n > wsWriteChunk {
			n = wsWriteChunk
		}
		if err := w.writeFrameLocked(wsOpBinary, p[:n]); err != nil {
			return err
		}
		p = p[n:]
	}
	return nil
}

func (w *wsConn) writeControl(opcode byte, payload []byte) error {
	if len(payload) > 125 {
		return errors.New("lc: WebSocket control frame too large")
	}
	w.wmu.Lock()
	defer w.wmu.Unlock()
	return w.writeFrameLocked(opcode, payload)
}

func (w *wsConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if err := w.writeData(p); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *wsConn) readFrame() (opcode byte, payload []byte, err error) {
	var base [2]byte
	if _, err = io.ReadFull(w.br, base[:]); err != nil {
		return 0, nil, err
	}
	fin := base[0]&0x80 != 0
	if base[0]&0x70 != 0 {
		return 0, nil, errors.New("lc: WebSocket reserved bits are set")
	}
	opcode = base[0] & 0x0f
	masked := base[1]&0x80 != 0
	if masked == w.isClient {
		return 0, nil, errors.New("lc: invalid WebSocket frame masking")
	}
	control := opcode&0x08 != 0
	if control && (!fin || base[1]&0x7f > 125) {
		return 0, nil, errors.New("lc: invalid WebSocket control frame")
	}
	length := uint64(base[1] & 0x7f)
	switch length {
	case 126:
		var ext [2]byte
		if _, err = io.ReadFull(w.br, ext[:]); err != nil {
			return 0, nil, err
		}
		length = uint64(binary.BigEndian.Uint16(ext[:]))
		if length < 126 {
			return 0, nil, errors.New("lc: non-minimal WebSocket frame length")
		}
	case 127:
		var ext [8]byte
		if _, err = io.ReadFull(w.br, ext[:]); err != nil {
			return 0, nil, err
		}
		if ext[0]&0x80 != 0 {
			return 0, nil, errors.New("lc: invalid WebSocket frame length")
		}
		length = binary.BigEndian.Uint64(ext[:])
		if length <= 0xffff {
			return 0, nil, errors.New("lc: non-minimal WebSocket frame length")
		}
	}
	if length > wsMaxPayload {
		return 0, nil, errors.New("lc: WebSocket frame exceeds size limit")
	}
	var mask [4]byte
	if masked {
		if _, err = io.ReadFull(w.br, mask[:]); err != nil {
			return 0, nil, err
		}
	}
	payload = make([]byte, int(length))
	if _, err = io.ReadFull(w.br, payload); err != nil {
		return 0, nil, err
	}
	if masked {
		for i := range payload {
			payload[i] ^= mask[i&3]
		}
	}
	return opcode, payload, nil
}

func (w *wsConn) Read(p []byte) (int, error) {
	w.rmu.Lock()
	defer w.rmu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	for len(w.buf) == 0 {
		opcode, payload, err := w.readFrame()
		if err != nil {
			return 0, err
		}
		switch opcode {
		case wsOpBinary:
			if len(payload) == 0 {
				continue
			}
			w.buf = payload
		case wsOpPing:
			if err := w.writeControl(wsOpPong, payload); err != nil {
				return 0, err
			}
		case wsOpPong:
			continue
		case wsOpClose:
			return 0, io.EOF
		case wsOpContinuation, wsOpText:
			return 0, fmt.Errorf("lc: unsupported WebSocket opcode %#x", opcode)
		default:
			return 0, fmt.Errorf("lc: unknown WebSocket opcode %#x", opcode)
		}
	}
	n := copy(p, w.buf)
	w.buf = w.buf[n:]
	if len(w.buf) == 0 {
		w.buf = nil
	}
	return n, nil
}

func (w *wsConn) Close() error {
	w.wmu.Lock()
	if w.closed {
		w.wmu.Unlock()
		return nil
	}
	w.closed = true
	_ = w.writeFrameLocked(wsOpClose, []byte{0x03, 0xe8}) // normal closure, 1000
	w.wmu.Unlock()
	return w.raw.Close()
}

// dialUpgrade performs the HTTP/1.1 Upgrade handshake over a raw TLS 1.3
// connection. It is used only for ws and httpupgrade, never for h2 modes.
func (c *Client) dialUpgrade(parent context.Context, ticket string) (io.ReadWriteCloser, error) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	raw, err := c.dialRawTLS(ctx)
	if err != nil {
		return nil, err
	}
	// The TLS dialer honors context only until the handshake completes. Keep
	// cancellation effective while writing the Upgrade request and waiting for
	// its response, then detach the watcher before returning a live session.
	stopWatcher := closeOnContextDone(ctx, raw)
	ok := false
	defer func() {
		if !ok {
			stopWatcher()
			_ = raw.Close()
		}
	}()
	deadline := time.Now().Add(15 * time.Second)
	if contextDeadline, hasDeadline := ctx.Deadline(); hasDeadline && contextDeadline.Before(deadline) {
		deadline = contextDeadline
	}
	_ = raw.SetDeadline(deadline)
	mode := c.transportCfg.Mode
	key := ""
	var b64 [16]byte
	if _, err := io.ReadFull(rand.Reader, b64[:]); err != nil {
		return nil, err
	}
	key = base64.StdEncoding.EncodeToString(b64[:])
	var req strings.Builder
	fmt.Fprintf(&req, "GET %s HTTP/1.1\r\n", c.endpointURL.RequestURI())
	fmt.Fprintf(&req, "Host: %s\r\n", c.endpointURL.Host)
	fmt.Fprintf(&req, "User-Agent: %s\r\n", browserUserAgent(c.transportCfg))
	fmt.Fprintf(&req, "Authorization: %s\r\n", c.authorization(ticket))
	req.WriteString("Connection: Upgrade\r\n")
	if mode == TransportWS {
		req.WriteString("Upgrade: websocket\r\n")
		req.WriteString("Sec-WebSocket-Version: 13\r\n")
		fmt.Fprintf(&req, "Sec-WebSocket-Key: %s\r\n", key)
	} else {
		req.WriteString("Upgrade: httpupgrade\r\n")
	}
	req.WriteString("\r\n")
	if err := writeAll(raw, []byte(req.String())); err != nil {
		return nil, err
	}
	br := bufio.NewReaderSize(raw, 32<<10)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		return nil, fmt.Errorf("lc: read upgrade response: %w", err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("lc: upgrade carrier returned HTTP %d", resp.StatusCode)
	}
	// The public carrier name is "ws", while the HTTP Upgrade token defined
	// by RFC 6455 is "websocket". httpupgrade uses its own mode name.
	expectedUpgrade := mode
	if mode == TransportWS {
		expectedUpgrade = "websocket"
	}
	if !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Upgrade")), expectedUpgrade) {
		_ = resp.Body.Close()
		return nil, errors.New("lc: upgrade response selected the wrong protocol")
	}
	if mode == TransportWS && resp.Header.Get("Sec-WebSocket-Accept") != wsAcceptKey(key) {
		_ = resp.Body.Close()
		return nil, errors.New("lc: invalid Sec-WebSocket-Accept")
	}
	if !stopWatcher() {
		return nil, ctx.Err()
	}
	_ = raw.SetDeadline(time.Time{})
	buffered := &bufferedUpgradeConn{raw: raw, br: br}
	ok = true
	if mode == TransportWS {
		return newWSConn(buffered, nil, true), nil
	}
	return buffered, nil
}
