package lc

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

const (
	socksVersion = 5
	socksConnect = 1
	socksUDP     = 3
)

// ListenAndServe exposes the client as a local SOCKS5 proxy supporting CONNECT
// and UDP ASSOCIATE. It returns when ctx is canceled or the listener fails.
func (c *Client) ListenAndServe(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return c.Serve(ctx, ln)
}

// Serve is ListenAndServe with a caller-supplied listener (useful for tests).
func (c *Client) Serve(ctx context.Context, ln net.Listener) error {
	if ctx == nil {
		ctx = context.Background()
	}
	stopped := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
		case <-stopped:
		}
	}()
	defer close(stopped)
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var temporary interface{ Temporary() bool }
			if errors.As(err, &temporary) && temporary.Temporary() {
				time.Sleep(25 * time.Millisecond)
				continue
			}
			return err
		}
		go c.handleSOCKS5(ctx, conn)
	}
}

func writeSOCKSFailure(conn net.Conn, code byte) {
	_, _ = conn.Write([]byte{socksVersion, code, 0, 1, 0, 0, 0, 0, 0, 0})
}

func writeSOCKS5Success(conn net.Conn, bind []byte) error {
	msg := make([]byte, 0, 3+len(bind))
	msg = append(msg, socksVersion, 0, 0)
	msg = append(msg, bind...)
	_, err := conn.Write(msg)
	return err
}

func readSOCKS5Address(r io.Reader, atyp byte) ([]byte, error) {
	var body []byte
	switch atyp {
	case 1:
		body = make([]byte, 6)
	case 4:
		body = make([]byte, 18)
	case 3:
		var length [1]byte
		if _, err := io.ReadFull(r, length[:]); err != nil {
			return nil, err
		}
		if length[0] == 0 {
			return nil, errors.New("lc: zero-length SOCKS domain")
		}
		body = make([]byte, int(length[0])+2)
	default:
		return nil, errors.New("lc: unknown SOCKS address type")
	}
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return append([]byte{atyp}, body...), nil
}

func readSOCKS5Target(r io.Reader, atyp byte) (string, error) {
	wire, err := readSOCKS5Address(r, atyp)
	if err != nil {
		return "", err
	}
	target, _, err := decodeTarget(wire)
	return target, err
}

func (c *Client) handleSOCKS5(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	if !negotiateSOCKS5(conn, c.socksAuth) {
		return
	}
	c.handleSOCKS5Request(ctx, conn)
}

// handleSOCKS5Request reads and serves a request after the optional local
// greeting succeeded. Fleet authenticates once at its shared listener and uses
// this method only after selecting the child that will own the stream.
func (c *Client) handleSOCKS5Request(ctx context.Context, conn net.Conn) {
	var request [4]byte
	if _, err := io.ReadFull(conn, request[:]); err != nil {
		return
	}
	if request[0] != socksVersion || request[2] != 0 {
		writeSOCKSFailure(conn, 0x01)
		return
	}
	var target string
	var addressErr error
	if request[1] == socksConnect {
		target, addressErr = readSOCKS5Target(conn, request[3])
	} else {
		// UDP ASSOCIATE normally carries 0.0.0.0:0; only drain its address.
		_, addressErr = readSOCKS5Address(conn, request[3])
	}
	if addressErr != nil {
		writeSOCKSFailure(conn, 0x08)
		return
	}
	_ = conn.SetDeadline(time.Time{})
	switch request[1] {
	case socksConnect:
		if c.shouldDialDirect(target) {
			c.handleDirectCONNECT(ctx, conn, target)
		} else {
			c.handleCONNECT(ctx, conn, target)
		}
	case socksUDP:
		c.handleUDPAssociate(ctx, conn)
	default:
		writeSOCKSFailure(conn, 0x07)
	}
}

func (c *Client) handleCONNECT(ctx context.Context, conn net.Conn, target string) {
	sess, err := c.acquire()
	if err != nil {
		writeSOCKSFailure(conn, 0x01)
		return
	}
	openCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	st, err := sess.OpenTCP(openCtx, target)
	cancel()
	if err != nil {
		writeSOCKSFailure(conn, 0x05)
		return
	}
	if err := writeSOCKS5Success(conn, []byte{1, 0, 0, 0, 0, 0, 0}); err != nil {
		_ = st.Close()
		return
	}
	relayTCP(conn, st)
}

func (c *Client) handleUDPAssociate(ctx context.Context, control net.Conn) {
	if len(c.directUDPRules) != 0 {
		c.handleRoutedUDPAssociate(ctx, control)
		return
	}
	local, ok := control.LocalAddr().(*net.TCPAddr)
	if !ok {
		writeSOCKSFailure(connCode(control), 0x01)
		return
	}
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: local.IP, Port: 0})
	if err != nil {
		writeSOCKSFailure(control, 0x01)
		return
	}
	sess, err := c.acquire()
	if err != nil {
		_ = udp.Close()
		writeSOCKSFailure(control, 0x01)
		return
	}
	openCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	var st *Stream
	if c.transportCfg.QUICDatagrams {
		st, err = sess.OpenNativeUDP(openCtx)
	} else {
		st, err = sess.OpenUDP(openCtx)
	}
	cancel()
	if err != nil {
		_ = udp.Close()
		writeSOCKSFailure(control, 0x01)
		return
	}
	bind, err := encodeTarget(udp.LocalAddr().String())
	if err != nil || writeSOCKS5Success(control, bind) != nil {
		_ = udp.Close()
		_ = st.Close()
		return
	}
	remote, ok := control.RemoteAddr().(*net.TCPAddr)
	if !ok {
		_ = udp.Close()
		_ = st.Close()
		return
	}
	relayUDP(control, udp, st, remote.IP)
}

// connCode is a tiny helper kept separate so a non-TCP LocalAddr takes the
// same SOCKS5 failure path without unsafe type assertions.
func connCode(c net.Conn) net.Conn { return c }

// relayUDP bridges one SOCKS5 UDP association to either best-effort LC-1 UDP
// records or opted-in RFC 9221 QUIC datagrams. In both cases delivery is
// unreliable and the association ends when its TCP control connection closes.
func relayUDP(control net.Conn, udp *net.UDPConn, st *Stream, allowedIP net.IP) {
	var once sync.Once
	done := make(chan struct{})
	stop := func() {
		once.Do(func() {
			close(done)
			_ = udp.Close()
			_ = st.Close()
			_ = control.Close()
		})
	}
	defer stop()
	var peerMu sync.Mutex
	var peer *net.UDPAddr
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		var b [1]byte
		for {
			if _, err := control.Read(b[:]); err != nil {
				stop()
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		buf := make([]byte, 65535)
		for {
			n, src, err := udp.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if src == nil || !src.IP.Equal(allowedIP) {
				continue
			}
			if n < 4 || buf[0] != 0 || buf[1] != 0 || buf[2] != 0 {
				// FRAG != 0 is unsupported by design; malformed headers are dropped.
				continue
			}
			payload := buf[3:n]
			if _, used, parseErr := decodeTarget(payload); parseErr != nil || used > len(payload) || len(payload) > maxFramePayload {
				continue
			}
			copyOf := append([]byte(nil), payload...)
			peerMu.Lock()
			if peer != nil && (peer.Port != src.Port || !peer.IP.Equal(src.IP)) {
				peerMu.Unlock()
				continue
			}
			if peer == nil {
				peer = &net.UDPAddr{IP: append(net.IP(nil), src.IP...), Port: src.Port, Zone: src.Zone}
			}
			peerMu.Unlock()
			if st.kind == streamNativeUDP {
				// A packet too large for the current QUIC MTU is dropped, just
				// like an oversized UDP send; it must not tear down control.
				if _, writeErr := st.writeNativeDatagram(copyOf); writeErr != nil {
					stop()
					return
				}
			} else if writeErr := st.sess.conn.WriteFrame(FrameUDP, st.id, copyOf); writeErr != nil {
				stop()
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case payload := <-st.Datagrams():
				peerMu.Lock()
				dst := peer
				peerMu.Unlock()
				if dst == nil || len(payload)+3 > 65535 {
					continue
				}
				packet := make([]byte, len(payload)+3)
				copy(packet[3:], payload)
				if _, writeErr := udp.WriteToUDP(packet, dst); writeErr != nil {
					select {
					case <-done:
						return
					default:
					}
				}
			case <-done:
				return
			case <-st.Done():
				stop()
				return
			}
		}
	}()
	wg.Wait()
}
