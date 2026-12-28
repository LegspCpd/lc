package lc

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"io"
	"testing"
)

func recordTestAEAD(tb testing.TB, fill byte) cipher.AEAD {
	tb.Helper()
	block, err := aes.NewCipher(bytes.Repeat([]byte{fill}, 32))
	if err != nil {
		tb.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		tb.Fatal(err)
	}
	return aead
}

type bufferRWC struct{ bytes.Buffer }

func (*bufferRWC) Close() error { return nil }

// TestRecordInPlaceRoundTrip exercises empty, boundary-sized and maximum
// payloads through the pooled in-place writer and in-place reader.
func TestRecordInPlaceRoundTrip(t *testing.T) {
	wire := &bufferRWC{}
	writer := newConn(wire, recordTestAEAD(t, 1), recordTestAEAD(t, 2), true)
	sizes := []int{0, 1, 15, 16, 17, 255, 256, 257, 4096, 16384, maxFramePayload - 1, maxFramePayload}
	for i, size := range sizes {
		payload := bytes.Repeat([]byte{byte(i + 1)}, size)
		id := uint64(i*2 + 1)
		if err := writer.WriteFrame(FrameData, id, payload); err != nil {
			t.Fatalf("WriteFrame size %d: %v", size, err)
		}
	}
	readBack := &bufferRWC{}
	_, _ = readBack.Write(wire.Bytes())
	reader := newConn(readBack, recordTestAEAD(t, 2), recordTestAEAD(t, 1), false)
	for i, size := range sizes {
		frame, err := reader.ReadFrame()
		if err != nil {
			t.Fatalf("ReadFrame size %d: %v", size, err)
		}
		want := bytes.Repeat([]byte{byte(i + 1)}, size)
		if frame.Type != FrameData || frame.StreamID != uint64(i*2+1) || !bytes.Equal(frame.Payload, want) {
			t.Fatalf("size %d: frame type=%d id=%d payload=%d bytes, want payload=%d", size, frame.Type, frame.StreamID, len(frame.Payload), size)
		}
	}
	if _, err := reader.ReadFrame(); err != io.EOF {
		t.Fatalf("trailing record read = %v, want EOF", err)
	}
}

type discardRWC struct{}

func (discardRWC) Read([]byte) (int, error)    { return 0, io.EOF }
func (discardRWC) Write(p []byte) (int, error) { return len(p), nil }
func (discardRWC) Close() error                { return nil }

func BenchmarkRecordWriteFrame(b *testing.B) {
	payload := bytes.Repeat([]byte{0x5a}, 16*1024)
	aead := recordTestAEAD(b, 1)
	conn := newConn(discardRWC{}, aead, aead, true)
	b.ReportAllocs()
	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := conn.WriteFrame(FrameData, 1, payload); err != nil {
			b.Fatal(err)
		}
	}
}

type replayRWC struct {
	data []byte
	off  int
}

func (r *replayRWC) Read(p []byte) (int, error) {
	if r.off >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.off:])
	r.off += n
	return n, nil
}

func (r *replayRWC) Write(p []byte) (int, error) { return len(p), nil }
func (r *replayRWC) Close() error                { return nil }

func BenchmarkRecordReadFrame(b *testing.B) {
	const payloadSize = 16 * 1024
	const queued = 256
	payload := bytes.Repeat([]byte{0xa5}, payloadSize)
	wire := &bufferRWC{}
	writer := newConn(wire, recordTestAEAD(b, 1), recordTestAEAD(b, 2), true)
	for i := 0; i < queued; i++ {
		if err := writer.WriteFrame(FrameData, uint64(i+1), payload); err != nil {
			b.Fatal(err)
		}
	}
	reader := newConn(&replayRWC{data: wire.Bytes()}, recordTestAEAD(b, 2), recordTestAEAD(b, 1), false)
	b.ReportAllocs()
	b.SetBytes(payloadSize)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%queued == 0 {
			reader.rw.(*replayRWC).off = 0
			reader.recvSeq = 0
		}
		frame, err := reader.ReadFrame()
		if err != nil {
			b.Fatal(err)
		}
		if len(frame.Payload) != payloadSize {
			b.Fatalf("payload length = %d", len(frame.Payload))
		}
	}
}
