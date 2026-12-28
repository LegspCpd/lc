package lc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestNormalizeTransport(t *testing.T) {
	tests := []struct {
		name    string
		in      TransportConfig
		legacy  string
		want    TransportConfig
		wantErr bool
	}{
		{name: "legacy default", legacy: "/abc", want: TransportConfig{Mode: TransportHTTPS, Path: "/abc", Fingerprint: FingerprintGo}},
		{name: "aliases", in: TransportConfig{Mode: "H2", Fingerprint: "GO"}, legacy: "/x", want: TransportConfig{Mode: TransportHTTPS, Path: "/x", Fingerprint: FingerprintGo}},
		{name: "websocket", in: TransportConfig{Mode: "WebSocket", Path: "/ws-endpoint", Fingerprint: "Chrome"}, want: TransportConfig{Mode: TransportWS, Path: "/ws-endpoint", Fingerprint: FingerprintChrome}},
		{name: "http upgrade", in: TransportConfig{Mode: "http-upgrade", Path: "/up", Fingerprint: "firefox"}, want: TransportConfig{Mode: TransportHTTPUpgrade, Path: "/up", Fingerprint: FingerprintFirefox}},
		{name: "grpc", in: TransportConfig{Mode: "grpc", Path: "/svc", Fingerprint: "safari"}, want: TransportConfig{Mode: TransportGRPC, Path: "/svc", Fingerprint: FingerprintSafari}},
		{name: "quic", in: TransportConfig{Mode: "QUIC", Fingerprint: "Go"}, legacy: "/udp", want: TransportConfig{Mode: TransportQUIC, Path: "/udp", Fingerprint: FingerprintGo}},
		{name: "empty path defaults", in: TransportConfig{Mode: "grpc", Fingerprint: "golang"}, want: TransportConfig{Mode: TransportGRPC, Path: StreamPath, Fingerprint: FingerprintGo}},
		{name: "bad mode", in: TransportConfig{Mode: "socks5"}, wantErr: true},
		{name: "quic does not emulate a TCP TLS stack", in: TransportConfig{Mode: "quic", Fingerprint: "chrome"}, wantErr: true},
		{name: "bad fingerprint", in: TransportConfig{Mode: "https", Fingerprint: "netscape"}, wantErr: true},
		{name: "relative path", in: TransportConfig{Mode: "ws", Path: "relative"}, wantErr: true},
		{name: "query injection", in: TransportConfig{Mode: "ws", Path: "/ok?next=x"}, wantErr: true},
		{name: "space injection", in: TransportConfig{Mode: "ws", Path: "/bad path"}, wantErr: true},
		{name: "CRLF injection", in: TransportConfig{Mode: "ws", Path: "/bad\r\nX: y"}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeTransport(tc.in, tc.legacy)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

type memoryRWC struct {
	data []byte
}

func (m *memoryRWC) Read(p []byte) (int, error) {
	if len(m.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, m.data)
	m.data = m.data[n:]
	return n, nil
}
func (m *memoryRWC) Write(p []byte) (int, error) { m.data = append(m.data, p...); return len(p), nil }
func (m *memoryRWC) Close() error                { return nil }

func TestGRPCFramingRoundTripAndLimits(t *testing.T) {
	payload := bytes.Repeat([]byte("lc-grpc-frame-"), 6000)
	sink := &memoryRWC{}
	w := &grpcPayloadStream{raw: sink}
	n, err := w.Write(payload)
	if err != nil || n != len(payload) {
		t.Fatalf("Write = %d, %v", n, err)
	}
	encoded := append([]byte(nil), sink.data...)
	if len(encoded) < 5 || encoded[0] != 0 {
		t.Fatalf("invalid initial gRPC header: %x", encoded[:min(len(encoded), 5)])
	}
	first := int(binary.BigEndian.Uint32(encoded[1:5]))
	if first <= 0 || first > grpcMaxWrite {
		t.Fatalf("first frame length = %d", first)
	}
	r := &grpcPayloadStream{raw: &memoryRWC{data: encoded}}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(r, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("gRPC framer changed payload bytes")
	}
	badCompression := append([]byte(nil), encoded...)
	badCompression[0] = 1
	if _, err := (&grpcPayloadStream{raw: &memoryRWC{data: badCompression}}).Read(make([]byte, 1)); err == nil {
		t.Fatal("compressed flag must be rejected")
	}
	oversized := []byte{0, 0, 0x40, 0x00, 0x01}
	if _, err := (&grpcPayloadStream{raw: &memoryRWC{data: oversized}}).Read(make([]byte, 1)); err == nil {
		t.Fatal("oversized frame must be rejected")
	}
}

func TestWSBinaryFramingAcrossMasksAndChunks(t *testing.T) {
	clientRaw, serverRaw := net.Pipe()
	defer clientRaw.Close()
	defer serverRaw.Close()
	client := newWSConn(clientRaw, nil, true)
	server := newWSConn(serverRaw, nil, false)
	payload := bytes.Repeat([]byte{0x00, 0xff, 0x5a, 0xa5, 0x13}, 7000)
	got := make([]byte, len(payload))
	readDone := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(client, got)
		readDone <- err
	}()
	if _, err := server.Write(payload); err != nil {
		t.Fatalf("server Write: %v", err)
	}
	if err := <-readDone; err != nil {
		t.Fatalf("client ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("WebSocket framing changed payload bytes")
	}
}

func TestWSPingPongIsTransparentToPayload(t *testing.T) {
	clientRaw, serverRaw := net.Pipe()
	defer clientRaw.Close()
	defer serverRaw.Close()
	client := newWSConn(clientRaw, nil, true)
	server := newWSConn(serverRaw, nil, false)
	got := make([]byte, 4)
	readDone := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(client, got)
		readDone <- err
	}()
	if err := server.writeControl(wsOpPing, []byte("probe")); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	op, payload, err := server.readFrame()
	if err != nil {
		t.Fatalf("read pong: %v", err)
	}
	if op != wsOpPong || string(payload) != "probe" {
		t.Fatalf("got opcode %#x payload %q", op, payload)
	}
	if _, err := server.Write([]byte("data")); err != nil {
		t.Fatalf("write data after ping: %v", err)
	}
	if err := <-readDone; err != nil {
		t.Fatalf("read payload: %v", err)
	}
	if string(got) != "data" {
		t.Fatalf("got payload %q", got)
	}
}

func TestWSRejectsUnmaskedClientFrame(t *testing.T) {
	clientRaw, serverRaw := net.Pipe()
	defer clientRaw.Close()
	defer serverRaw.Close()
	server := newWSConn(serverRaw, nil, false)
	writeDone := make(chan error, 1)
	go func() {
		_, err := clientRaw.Write([]byte{0x82, 0x01, 'x'}) // unmasked client frame
		writeDone <- err
	}()
	if _, err := server.Read(make([]byte, 1)); err == nil {
		t.Fatal("unmasked client frame must be rejected")
	}
	_ = clientRaw.Close()
	select {
	case <-writeDone:
	case <-time.After(time.Second):
		t.Fatal("invalid frame write did not finish")
	}
}

func TestOuterH2DeliversResultAfterEarlyClose(t *testing.T) {
	pr, pw := io.Pipe()
	_ = pr.Close()
	cancel := func() {}
	stream := &outerH2Stream{
		pw:     pw,
		cancel: cancel,
		respCh: make(chan roundTripResult, 1),
		done:   make(chan struct{}),
	}
	// Close first: this is the cancellation path that used to leave a reader
	// waiting on respCh with nobody left to send the RoundTrip error.
	if err := stream.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	delivered := make(chan struct{})
	go func() {
		stream.deliverResponse(roundTripResult{err: errors.New("round trip cancelled")})
		close(delivered)
	}()
	select {
	case <-delivered:
	case <-time.After(time.Second):
		t.Fatal("result delivery blocked after Close")
	}
	result := make(chan error, 1)
	go func() { result <- stream.awaitResponse() }()
	select {
	case err := <-result:
		if err == nil || err.Error() != "round trip cancelled" {
			t.Fatalf("awaitResponse error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("awaitResponse stayed blocked after Close and result delivery")
	}
}
