package lc

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// startIntegration starts a real TLS 1.3 + HTTP/2 relay with an ephemeral test
// certificate, a generated LC-1 client identity, and a local SOCKS5 listener.
func startIntegration(t *testing.T) string {
	return startIntegrationWithAuth(t, "", "")
}

// startIntegrationWithAuth is startIntegration with optional local SOCKS5
// credentials. They authenticate only the local listener, not the LC-1 relay.
func startIntegrationWithAuth(t *testing.T, socksUsername, socksPassword string) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewUnstartedServer(relay.Handler())
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)

	cc, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cc.ServerURL = ts.URL + StreamPath
	cc.ServerName = "example.com"
	cc.CAFile = filepath.Join(dir, "test-ca.pem")
	cc.SocksUsername = socksUsername
	cc.SocksPassword = socksPassword
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err := os.WriteFile(cc.CAFile, certPEM, 0o600); err != nil {
		t.Fatalf("write test CA: %v", err)
	}
	client, err := NewClient(cc)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	proxyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("SOCKS listener: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = client.Serve(ctx, proxyListener) }()
	return proxyListener.Addr().String()
}

func dialSOCKSGreeting(proxyAddr string, timeout time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", proxyAddr, timeout)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if reply[0] != 5 || reply[1] != 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("SOCKS greeting reply %x", reply)
	}
	return conn, nil
}

func readSOCKSReply(r io.Reader) (string, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return "", err
	}
	if hdr[0] != 5 {
		return "", fmt.Errorf("SOCKS reply version %d", hdr[0])
	}
	if hdr[1] != 0 {
		return "", fmt.Errorf("SOCKS request failed with reply code %d", hdr[1])
	}
	wire, err := readSOCKS5Address(r, hdr[3])
	if err != nil {
		return "", err
	}
	var host string
	var port uint16
	switch wire[0] {
	case 1:
		host = net.IP(wire[1:5]).String()
		port = binary.BigEndian.Uint16(wire[5:7])
	case 4:
		host = net.IP(wire[1:17]).String()
		port = binary.BigEndian.Uint16(wire[17:19])
	case 3:
		length := int(wire[1])
		host = string(wire[2 : 2+length])
		port = binary.BigEndian.Uint16(wire[2+length : 4+length])
	default:
		return "", fmt.Errorf("SOCKS reply address type %d", hdr[3])
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port))), nil
}

func dialSOCKSConnect(proxyAddr, target string, timeout time.Duration) (net.Conn, error) {
	conn, err := dialSOCKSGreeting(proxyAddr, timeout)
	if err != nil {
		return nil, err
	}
	addr, err := encodeTarget(target)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	req := append([]byte{5, 1, 0}, addr...)
	if _, err := conn.Write(req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := readSOCKSReply(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func startTCPEcho(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("TCP echo listen: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return ln.Addr().String()
}

func TestSOCKS5TCPEndToEnd(t *testing.T) {
	proxyAddr := startIntegration(t)
	echoAddr := startTCPEcho(t)
	conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 15*time.Second)
	if err != nil {
		t.Fatalf("SOCKS CONNECT: %v", err)
	}
	defer conn.Close()

	// Larger than the per-stream 256 KiB window, so this also exercises
	// bidirectional WINDOW_UPDATE flow control and HTTP/2 backpressure.
	payload := make([]byte, 1<<20)
	for i := range payload {
		payload[i] = byte((i*131 + 17) % 251)
	}
	writeDone := make(chan error, 1)
	go func() {
		if _, writeErr := conn.Write(payload); writeErr != nil {
			writeDone <- writeErr
			return
		}
		if half, ok := conn.(interface{ CloseWrite() error }); ok {
			writeDone <- half.CloseWrite()
		} else {
			writeDone <- nil
		}
	}()
	if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("reading echo: %v (received %d of %d bytes)", err, len(got), len(payload))
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("writing payload / half-close: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo mismatch: got %d bytes, want %d", len(got), len(payload))
	}
}

func startUDPEcho(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("UDP echo listen: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	go func() {
		buf := make([]byte, 65535)
		for {
			n, src, readErr := conn.ReadFromUDP(buf)
			if readErr != nil {
				return
			}
			_, _ = conn.WriteToUDP(buf[:n], src)
		}
	}()
	return conn
}

func TestSOCKS5UDPAssociateEndToEnd(t *testing.T) {
	proxyAddr := startIntegration(t)
	echo := startUDPEcho(t)
	control, err := dialSOCKSGreeting(proxyAddr, 10*time.Second)
	if err != nil {
		t.Fatalf("SOCKS greeting: %v", err)
	}
	defer control.Close()
	// UDP ASSOCIATE with the conventional all-zero address and port.
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("UDP ASSOCIATE request: %v", err)
	}
	bindText, err := readSOCKSReply(control)
	if err != nil {
		t.Fatalf("UDP ASSOCIATE reply: %v", err)
	}
	bindAddr, err := net.ResolveUDPAddr("udp", bindText)
	if err != nil {
		t.Fatalf("relay UDP address %q: %v", bindText, err)
	}
	if err := control.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	clientUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("client UDP socket: %v", err)
	}
	defer clientUDP.Close()
	target, err := encodeTarget(echo.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	payloads := [][]byte{
		[]byte("small UDP datagram"),
		bytes.Repeat([]byte("lc-udp-boundary-"), 150),
	}
	for i, payload := range payloads {
		packet := make([]byte, 0, 3+len(target)+len(payload))
		packet = append(packet, 0, 0, 0) // RSV, RSV, FRAG=0
		packet = append(packet, target...)
		packet = append(packet, payload...)
		if _, err := clientUDP.WriteToUDP(packet, bindAddr); err != nil {
			t.Fatalf("send datagram %d: %v", i, err)
		}
		if err := clientUDP.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 65535)
		n, src, err := clientUDP.ReadFromUDP(reply)
		if err != nil {
			t.Fatalf("receive datagram %d: %v", i, err)
		}
		if src.Port != bindAddr.Port || !src.IP.Equal(bindAddr.IP) {
			t.Fatalf("reply came from %s, want SOCKS relay %s", src, bindAddr)
		}
		if n < 4 || reply[0] != 0 || reply[1] != 0 || reply[2] != 0 {
			t.Fatalf("datagram %d has an invalid SOCKS UDP header", i)
		}
		source, used, err := decodeTarget(reply[3:n])
		if err != nil {
			t.Fatalf("datagram %d source address: %v", i, err)
		}
		if source != echo.LocalAddr().String() {
			t.Fatalf("datagram %d source = %q, want %q", i, source, echo.LocalAddr().String())
		}
		if !bytes.Equal(reply[3+used:n], payload) {
			t.Fatalf("datagram %d payload changed in transit", i)
		}
	}
}
