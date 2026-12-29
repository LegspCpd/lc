package lc

import (
	"bytes"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestNormalizeQUICPacketObfuscation(t *testing.T) {
	const password = "correct-horse-quic-envelope"
	valid := []struct {
		name string
		in   TransportConfig
		want TransportConfig
	}{
		{
			name: "legacy config stays empty",
			in:   TransportConfig{Mode: "https", Path: "/legacy", Fingerprint: FingerprintGo},
			want: TransportConfig{Mode: TransportHTTPS, Path: "/legacy", Fingerprint: FingerprintGo},
		},
		{
			name: "explicit none canonicalizes to empty",
			in:   TransportConfig{Mode: "QUIC", Path: "/quic", Fingerprint: "Go", QUICPacketObfuscation: " none "},
			want: TransportConfig{Mode: TransportQUIC, Path: "/quic", Fingerprint: FingerprintGo},
		},
		{
			name: "salamander style envelope trims surrounding password whitespace",
			in:   TransportConfig{Mode: "QUIC", Path: "/quic", Fingerprint: "Go", QUICPacketObfuscation: " Salamander ", QUICPacketPassword: "  " + password + "\t"},
			want: TransportConfig{Mode: TransportQUIC, Path: "/quic", Fingerprint: FingerprintGo, QUICPacketObfuscation: QUICPacketObfuscationSalamander, QUICPacketPassword: password},
		},
	}
	for _, test := range valid {
		t.Run(test.name, func(t *testing.T) {
			got, err := NormalizeTransport(test.in, "/unused")
			if err != nil {
				t.Fatalf("NormalizeTransport: %v", err)
			}
			if got != test.want {
				t.Fatalf("normalized = %+v, want %+v", got, test.want)
			}
		})
	}

	invalid := []struct {
		name string
		in   TransportConfig
	}{
		{"short password", TransportConfig{Mode: TransportQUIC, Fingerprint: FingerprintGo, QUICPacketObfuscation: QUICPacketObfuscationSalamander, QUICPacketPassword: "too-short"}},
		{"missing password", TransportConfig{Mode: TransportQUIC, Fingerprint: FingerprintGo, QUICPacketObfuscation: QUICPacketObfuscationSalamander}},
		{"oversize password", TransportConfig{Mode: TransportQUIC, Fingerprint: FingerprintGo, QUICPacketObfuscation: QUICPacketObfuscationSalamander, QUICPacketPassword: strings.Repeat("x", MaxQUICPacketPasswordBytes+1)}},
		{"password without envelope", TransportConfig{Mode: TransportQUIC, Fingerprint: FingerprintGo, QUICPacketPassword: password}},
		{"envelope forbidden on TCP carrier", TransportConfig{Mode: TransportHTTPS, Fingerprint: FingerprintGo, QUICPacketObfuscation: QUICPacketObfuscationSalamander, QUICPacketPassword: password}},
		{"unknown envelope", TransportConfig{Mode: TransportQUIC, Fingerprint: FingerprintGo, QUICPacketObfuscation: "rot13", QUICPacketPassword: password}},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if got, err := NormalizeTransport(test.in, "/unused"); err == nil {
				t.Fatalf("invalid envelope accepted: %+v", got)
			}
		})
	}
}

func TestQUICPacketEnvelopeAuthenticationAndRandomization(t *testing.T) {
	const password = "envelope-unit-test-secret"
	tc := TransportConfig{Mode: TransportQUIC, Fingerprint: FingerprintGo, QUICPacketObfuscation: QUICPacketObfuscationSalamander, QUICPacketPassword: password}
	obfuscator, err := newQUICPacketObfuscator(tc)
	if err != nil {
		t.Fatalf("newQUICPacketObfuscator: %v", err)
	}
	if obfuscator == nil {
		t.Fatal("enabled envelope produced no cipher")
	}
	payload := bytes.Repeat([]byte{0x5a, 0xa5, 0x00, 0xff}, 300)
	first, err := obfuscator.encryptDatagram(payload)
	if err != nil {
		t.Fatalf("encryptDatagram: %v", err)
	}
	second, err := obfuscator.encryptDatagram(payload)
	if err != nil {
		t.Fatalf("second encryptDatagram: %v", err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("two envelope encryptions of the same datagram reused identical bytes")
	}
	if bytes.Contains(first, payload) {
		t.Fatal("the UDP envelope leaked the inner payload in plaintext")
	}
	smallestQUIC, err := obfuscator.encryptDatagram(make([]byte, 1200))
	if err != nil {
		t.Fatalf("encrypt smallest QUIC initial packet: %v", err)
	}
	// The wrapped PacketConn has no DF/PMTU capability, so quic-go keeps inner
	// datagrams at its 1200-byte initial size. The outer packet must still fit
	// the 1232-byte UDP payload available on a minimum-MTU IPv6 path.
	if len(smallestQUIC) > 1232 {
		t.Fatalf("envelope expanded a 1200-byte QUIC datagram to %d bytes, exceeding the IPv6 minimum-MTU UDP payload budget", len(smallestQUIC))
	}
	if len(first) < len(payload)+obfuscator.aead.NonceSize()+obfuscator.aead.Overhead()+1 || len(first) > len(payload)+obfuscator.aead.NonceSize()+obfuscator.aead.Overhead()+1+quicPacketMaxPadding {
		t.Fatalf("unexpected envelope length %d for payload %d", len(first), len(payload))
	}
	plain, ok := obfuscator.decryptDatagram(first)
	if !ok || !bytes.Equal(plain, payload) {
		t.Fatalf("authenticated envelope did not round trip: ok=%v length=%d", ok, len(plain))
	}

	flippedNonce := append([]byte(nil), first...)
	flippedNonce[0] ^= 0x01
	flippedCiphertext := append([]byte(nil), first...)
	flippedCiphertext[len(flippedCiphertext)-1] ^= 0x80
	truncated := first[:len(first)-1]
	for name, corrupted := range map[string][]byte{
		"nonce": flippedNonce, "tag": flippedCiphertext, "truncated": truncated, "plaintext probe": []byte("not an envelope at all"),
	} {
		if decoded, accepted := obfuscator.decryptDatagram(corrupted); accepted {
			t.Fatalf("%s corruption was accepted as %x", name, decoded)
		}
	}
	wrongConfig := tc
	wrongConfig.QUICPacketPassword = "a-completely-different-password"
	wrong, err := newQUICPacketObfuscator(wrongConfig)
	if err != nil {
		t.Fatalf("wrong-key setup: %v", err)
	}
	if _, accepted := wrong.decryptDatagram(first); accepted {
		t.Fatal("a different shared secret decrypted the envelope")
	}
	if sameQUICPacketKey(obfuscator, wrong) {
		t.Fatal("different passwords derived the same packet key")
	}
}

func TestQUICPacketConnDropsGarbageAndReloadsKey(t *testing.T) {
	const password = "packet-conn-unit-test-secret"
	tc := TransportConfig{Mode: TransportQUIC, Fingerprint: FingerprintGo, QUICPacketObfuscation: QUICPacketObfuscationSalamander, QUICPacketPassword: password}
	serverRaw, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = serverRaw.Close() })
	clientRaw, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = clientRaw.Close() })
	serverConn, err := newQUICPacketConn(serverRaw, tc)
	if err != nil {
		t.Fatal(err)
	}
	clientConn, err := newQUICPacketConn(clientRaw, tc)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	if err := serverConn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := clientConn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}

	// A raw unencrypted datagram first queues behind it on the same UDP socket.
	if _, err := serverRaw.WriteTo([]byte("unencrypted QUIC-looking garbage"), clientRaw.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	reply := []byte("obfuscated reply accepted after garbage")
	if n, err := serverConn.WriteTo(reply, clientRaw.LocalAddr()); err != nil || n != len(reply) {
		t.Fatalf("server WriteTo = %d, %v; want plaintext count %d", n, err, len(reply))
	}
	buffer := make([]byte, 2048)
	n, addr, err := clientConn.ReadFrom(buffer)
	if err != nil {
		t.Fatalf("client ReadFrom: %v", err)
	}
	if n != len(reply) || !bytes.Equal(buffer[:n], reply) || addr.String() != serverRaw.LocalAddr().String() {
		t.Fatalf("client ReadFrom = %q from %v, want %q from %v", buffer[:n], addr, reply, serverRaw.LocalAddr())
	}
	payload := []byte("client payload through a random-padded authenticated envelope")
	if n, err := clientConn.WriteTo(payload, serverRaw.LocalAddr()); err != nil || n != len(payload) {
		t.Fatalf("client WriteTo = %d, %v; want plaintext count %d", n, err, len(payload))
	}
	n, addr, err = serverConn.ReadFrom(buffer)
	if err != nil {
		t.Fatalf("server ReadFrom: %v", err)
	}
	if n != len(payload) || !bytes.Equal(buffer[:n], payload) || addr.String() != clientRaw.LocalAddr().String() {
		t.Fatalf("server ReadFrom = %q from %v, want %q from %v", buffer[:n], addr, payload, clientRaw.LocalAddr())
	}

	newConfig := tc
	newConfig.QUICPacketPassword = "rotated-packet-envelope-secret"
	next, err := newQUICPacketObfuscator(newConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !serverConn.replaceObfuscator(next) {
		t.Fatal("key rotation was not detected")
	}
	equivalent, err := newQUICPacketObfuscator(newConfig)
	if err != nil {
		t.Fatal(err)
	}
	if serverConn.replaceObfuscator(equivalent) {
		t.Fatal("re-applying an equivalent key reported a profile change")
	}
	if _, err := clientConn.WriteTo(payload, serverRaw.LocalAddr()); err != nil {
		t.Fatal(err)
	}
	if err := serverConn.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := serverConn.ReadFrom(buffer); err == nil {
		t.Fatal("server accepted a packet under the retired key after rotation")
	} else {
		var timeout net.Error
		if !errors.As(err, &timeout) || !timeout.Timeout() {
			t.Fatalf("old-key packet did not time out waiting for a valid replacement: %v", err)
		}
	}
	if err := serverConn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if !clientConn.replaceObfuscator(equivalent) {
		t.Fatal("client did not notice its key rotation")
	}
	rotatedPayload := []byte("reconnected with the rotated shared secret")
	if n, err := clientConn.WriteTo(rotatedPayload, serverRaw.LocalAddr()); err != nil || n != len(rotatedPayload) {
		t.Fatalf("rotated client WriteTo = %d, %v", n, err)
	}
	n, _, err = serverConn.ReadFrom(buffer)
	if err != nil || n != len(rotatedPayload) || !bytes.Equal(buffer[:n], rotatedPayload) {
		t.Fatalf("rotated server ReadFrom = %q (%d bytes), %v", buffer[:n], n, err)
	}
}

func TestQUICPacketObfuscatedCarrierEndToEnd(t *testing.T) {
	echoAddr := startTCPEcho(t)
	payload := make([]byte, maxFramePayload+37)
	for index := range payload {
		payload[index] = byte((index*71 + 13) % 251)
	}
	obfuscated := TransportConfig{
		Mode: TransportQUIC, QUICPacketObfuscation: QUICPacketObfuscationSalamander,
		QUICPacketPassword: "integration-test-quic-envelope-secret",
	}
	proxyAddr, relay := startTransportIntegration(t, TransportQUIC, FingerprintGo, obfuscated)
	conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 15*time.Second)
	if err != nil {
		t.Fatalf("SOCKS CONNECT over obfuscated QUIC: %v", err)
	}
	defer conn.Close()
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
		t.Fatalf("reading obfuscated-QUIC echo: %v (received %d of %d)", err, len(got), len(payload))
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("obfuscated-QUIC write/half-close: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("obfuscated-QUIC echo mismatch: got %d bytes, want %d", len(got), len(payload))
	}
	var accepted, payloadBytes uint64
	for _, usage := range relay.TransportUsage() {
		if usage.Mode == TransportQUIC {
			accepted = usage.Accepted
			payloadBytes = usage.PayloadTxBytes
		}
	}
	if accepted != 1 || payloadBytes < uint64(len(payload)) {
		t.Fatalf("obfuscated QUIC telemetry accepted=%d payload_tx=%d, want one accepted session carrying at least %d payload bytes", accepted, payloadBytes, len(payload))
	}
}
