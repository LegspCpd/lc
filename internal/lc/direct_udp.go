package lc

import (
	"context"
	"net"
	"sync"
	"time"
)

const maxDirectUDPDestinations = 64

type routedUDPRequest struct {
	payload []byte
	source  *net.UDPAddr
}

// handleRoutedUDPAssociate is reached only when the user explicitly configured
// at least one lc_direct_udp_targets entry. The SOCKS5 reply must precede the
// first local datagram, so the route is chosen lazily per destination. An
// unmatched destination still uses the normal authenticated LC-1 association.
func (c *Client) handleRoutedUDPAssociate(ctx context.Context, control net.Conn) {
	local, ok := control.LocalAddr().(*net.TCPAddr)
	remote, remoteOK := control.RemoteAddr().(*net.TCPAddr)
	if !ok || !remoteOK {
		writeSOCKSFailure(control, 0x01)
		return
	}
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: local.IP, Port: 0})
	if err != nil {
		writeSOCKSFailure(control, 0x01)
		return
	}
	bind, err := encodeTarget(udp.LocalAddr().String())
	if err != nil || writeSOCKS5Success(control, bind) != nil {
		_ = udp.Close()
		return
	}
	c.relayRoutedUDP(ctx, control, udp, remote.IP)
}

func dialDirectUDP(ctx context.Context, target string) (*net.UDPConn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, directDialTimeout)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(dialCtx, "udp", target)
	if err != nil {
		return nil, err
	}
	udp, ok := raw.(*net.UDPConn)
	if !ok {
		_ = raw.Close()
		return nil, &net.OpError{Op: "dial", Net: "udp", Err: net.UnknownNetworkError("connected UDP socket unavailable")}
	}
	return udp, nil
}

// readDirectUDPReplies translates replies from one connected direct UDP
// socket into the SOCKS5 UDP response address header. Only the actual direct
// destination can deliver packets to this socket.
func readDirectUDPReplies(conn *net.UDPConn, replies chan<- []byte, done <-chan struct{}) {
	remote, ok := conn.RemoteAddr().(*net.UDPAddr)
	if !ok {
		return
	}
	source, err := encodeTarget(remote.String())
	if err != nil {
		return
	}
	buf := make([]byte, 65535)
	for {
		n, readErr := conn.Read(buf)
		if readErr != nil {
			return
		}
		if len(source)+n > maxFramePayload {
			continue
		}
		payload := make([]byte, 0, len(source)+n)
		payload = append(payload, source...)
		payload = append(payload, buf[:n]...)
		select {
		case replies <- payload:
		case <-done:
			return
		}
	}
}

func (c *Client) openRoutedRemoteUDP(ctx context.Context) (*Stream, error) {
	openCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	sess, err := c.acquireContext(openCtx)
	if err != nil {
		return nil, err
	}
	if c.transportCfg.QUICDatagrams {
		return sess.OpenNativeUDP(openCtx)
	}
	return sess.OpenUDP(openCtx)
}

// relayRoutedUDP evaluates each complete datagram against the explicitly
// configured UDP allowlist. Matched payloads go directly from the local UDP
// socket with no relay stream, quota, rate-limit or telemetry accounting. The
// first unmatched destination lazily opens one ordinary LC-1 UDP association.
// A single association is pinned to the first local UDP source, as before.
func (c *Client) relayRoutedUDP(parent context.Context, control net.Conn, local *net.UDPConn, allowedIP net.IP) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			cancel()
			close(done)
			_ = local.Close()
			_ = control.Close()
		})
	}
	defer stop()
	stopParent := context.AfterFunc(parent, stop)
	defer stopParent()
	stopLife := context.AfterFunc(c.lifeCtx, stop)
	defer stopLife()

	requests := make(chan routedUDPRequest, 16)
	replies := make(chan []byte, 16)
	go func() {
		var one [1]byte
		for {
			if _, err := control.Read(one[:]); err != nil {
				stop()
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 65535)
		for {
			n, src, err := local.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if src == nil || !src.IP.Equal(allowedIP) {
				continue
			}
			if n < 4 || buf[0] != 0 || buf[1] != 0 || buf[2] != 0 {
				continue
			}
			payload := buf[3:n]
			if _, used, parseErr := decodeTarget(payload); parseErr != nil || used > len(payload) || len(payload) > maxFramePayload {
				continue
			}
			request := routedUDPRequest{
				payload: append([]byte(nil), payload...),
				source: &net.UDPAddr{
					IP:   append(net.IP(nil), src.IP...),
					Port: src.Port,
					Zone: src.Zone,
				},
			}
			select {
			case requests <- request:
			case <-done:
				return
			}
		}
	}()

	direct := make(map[string]*net.UDPConn)
	var remote *Stream
	defer func() {
		for _, conn := range direct {
			_ = conn.Close()
		}
		if remote != nil {
			_ = remote.Close()
		}
	}()
	var peer *net.UDPAddr
	for {
		select {
		case <-done:
			return
		case request := <-requests:
			if peer == nil {
				peer = request.source
			} else if peer.Port != request.source.Port || !peer.IP.Equal(request.source.IP) {
				continue
			}
			target, used, err := decodeTarget(request.payload)
			if err != nil || used > len(request.payload) {
				continue
			}
			if c.shouldDialDirectUDP(target) {
				conn := direct[target]
				if conn == nil {
					if len(direct) >= maxDirectUDPDestinations {
						continue
					}
					conn, err = dialDirectUDP(ctx, target)
					if err != nil {
						continue
					}
					if ctx.Err() != nil {
						_ = conn.Close()
						return
					}
					direct[target] = conn
					go readDirectUDPReplies(conn, replies, done)
				}
				if _, err := conn.Write(request.payload[used:]); err != nil {
					delete(direct, target)
					_ = conn.Close()
				}
				continue
			}
			if remote == nil {
				st, openErr := c.openRoutedRemoteUDP(ctx)
				if openErr != nil {
					continue
				}
				if ctx.Err() != nil {
					_ = st.Close()
					return
				}
				remote = st
				go func(st *Stream) {
					for {
						select {
						case payload := <-st.Datagrams():
							select {
							case replies <- payload:
							case <-done:
								return
							}
						case <-st.Done():
							stop()
							return
						case <-done:
							return
						}
					}
				}(st)
			}
			if remote.kind == streamNativeUDP {
				_, err = remote.writeNativeDatagram(request.payload)
			} else {
				err = remote.sess.conn.WriteFrame(FrameUDP, remote.id, request.payload)
			}
			if err != nil {
				stop()
				return
			}
		case payload := <-replies:
			if peer == nil || len(payload)+3 > 65535 {
				continue
			}
			packet := make([]byte, len(payload)+3)
			copy(packet[3:], payload)
			if _, err := local.WriteToUDP(packet, peer); err != nil {
				select {
				case <-done:
					return
				default:
				}
			}
		}
	}
}
