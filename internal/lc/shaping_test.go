package lc

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"testing"
	"time"
)

func TestNormalizeTransportShaping(t *testing.T) {
	valid := []TransportConfig{
		{},
		{PaddingBlocks: MaxPaddingBlocks},
		{IdleCoverMS: MinIdleCoverMS},
		{IdleCoverMS: MaxIdleCoverMS, PaddingBlocks: 17},
	}
	for _, in := range valid {
		got, err := NormalizeTransport(in, "/legacy")
		if err != nil {
			t.Fatalf("valid shaping %+v rejected: %v", in, err)
		}
		if got.PaddingBlocks != in.PaddingBlocks || got.IdleCoverMS != in.IdleCoverMS {
			t.Fatalf("shaping changed during normalization: got %+v, in %+v", got, in)
		}
	}
	invalid := []TransportConfig{
		{PaddingBlocks: -1},
		{PaddingBlocks: MaxPaddingBlocks + 1},
		{IdleCoverMS: -1},
		{IdleCoverMS: MinIdleCoverMS - 1},
		{IdleCoverMS: MaxIdleCoverMS + 1},
	}
	for _, in := range invalid {
		if _, err := NormalizeTransport(in, "/legacy"); err == nil {
			t.Fatalf("invalid shaping %+v was accepted", in)
		}
	}
}

func TestRandomPaddingIsBoundedAndLegacyReadable(t *testing.T) {
	wire := &bufferRWC{}
	writer := newConnWithShaping(wire, recordTestAEAD(t, 11), recordTestAEAD(t, 12), true, TransportConfig{PaddingBlocks: MaxPaddingBlocks})
	var want []Frame
	// Many small records make it overwhelmingly likely that the CSPRNG draws
	// several different extra-padding counts. This is a distribution sanity
	// check, not a statistical proof about the RNG.
	for i := 0; i < 192; i++ {
		payload := []byte{byte(i), 0xa5, byte(i * 7)}
		if err := writer.WriteFrame(FrameData, uint64(i+1), payload); err != nil {
			t.Fatalf("small WriteFrame %d: %v", i, err)
		}
		want = append(want, Frame{Type: FrameData, StreamID: uint64(i + 1), Payload: payload})
	}
	for _, size := range []int{4096, 16384, maxFramePayload - 1, maxFramePayload} {
		payload := bytes.Repeat([]byte{0x3c}, size)
		if err := writer.WriteFrame(FrameData, uint64(len(want)+1), payload); err != nil {
			t.Fatalf("WriteFrame size %d: %v", size, err)
		}
		want = append(want, Frame{Type: FrameData, StreamID: uint64(len(want) + 1), Payload: payload})
	}

	raw := append([]byte(nil), wire.Bytes()...)
	smallSizes := make(map[int]struct{})
	recordIndex := 0
	for off := 0; off < len(raw); {
		if len(raw)-off < recordPrefix {
			t.Fatalf("truncated record prefix at %d", off)
		}
		sealedLen := int(binary.BigEndian.Uint32(raw[off:]))
		if sealedLen < frameHeaderSize+gcmTagSize || sealedLen > maxRecordPlain+gcmTagSize {
			t.Fatalf("record at %d has out-of-envelope sealed length %d", off, sealedLen)
		}
		if (sealedLen-gcmTagSize)%paddingBucket != 0 {
			t.Fatalf("record at %d has unaligned sealed length %d", off, sealedLen)
		}
		if recordIndex < 192 {
			if sealedLen > 256+MaxPaddingBlocks*paddingBucket+gcmTagSize {
				t.Fatalf("small record %d has size %d beyond configured padding bound", recordIndex, sealedLen)
			}
			smallSizes[sealedLen] = struct{}{}
		}
		recordIndex++
		off += recordPrefix + sealedLen
	}
	if recordIndex != len(want) {
		t.Fatalf("wire contains %d records, want %d", recordIndex, len(want))
	}
	if len(smallSizes) < 2 {
		t.Fatalf("random padding produced only %d distinct sizes across 192 small records", len(smallSizes))
	}

	// A receiver with shaping disabled still accepts the randomized lengths:
	// padding remains zero-filled and inside the original LC-1 envelope.
	readBack := &bufferRWC{}
	_, _ = readBack.Write(raw)
	legacyReader := newConn(readBack, recordTestAEAD(t, 12), recordTestAEAD(t, 11), false)
	for i, expected := range want {
		frame, err := legacyReader.ReadFrame()
		if err != nil {
			t.Fatalf("legacy ReadFrame %d: %v", i, err)
		}
		if frame.Type != expected.Type || frame.StreamID != expected.StreamID || !bytes.Equal(frame.Payload, expected.Payload) {
			t.Fatalf("legacy reader changed frame %d", i)
		}
	}
	if _, err := legacyReader.ReadFrame(); err != io.EOF {
		t.Fatalf("trailing record read = %v, want EOF", err)
	}
}

func TestIdleCoverEmitsAuthenticatedChaff(t *testing.T) {
	clientRaw, serverRaw := net.Pipe()
	client := newConnWithShaping(clientRaw, recordTestAEAD(t, 21), recordTestAEAD(t, 22), true, TransportConfig{IdleCoverMS: MinIdleCoverMS})
	server := newConn(serverRaw, recordTestAEAD(t, 22), recordTestAEAD(t, 21), false)
	_ = serverRaw.SetReadDeadline(time.Now().Add(2 * time.Second))
	frame, err := server.ReadFrame()
	if err != nil {
		_ = client.Close()
		_ = server.Close()
		t.Fatalf("read idle cover: %v", err)
	}
	if frame.Type != FrameChaff || frame.Flags != 0 || frame.StreamID != 0 || len(frame.Payload) < 16 || len(frame.Payload) > 256 {
		_ = client.Close()
		_ = server.Close()
		t.Fatalf("invalid cover frame: %+v (payload %d bytes)", frame, len(frame.Payload))
	}
	_ = clientRaw.SetReadDeadline(time.Time{})
	if err := client.Close(); err != nil {
		t.Fatalf("client close: %v", err)
	}
	if err := server.Close(); err != nil {
		t.Fatalf("server close: %v", err)
	}
}

func TestSessionIgnoresOnlyWellFormedChaff(t *testing.T) {
	s := &Session{}
	if err := s.handleFrame(Frame{Type: FrameChaff, Payload: []byte{1, 2, 3}}); err != nil {
		t.Fatalf("valid CHAFF rejected: %v", err)
	}
	for _, bad := range []Frame{
		{Type: FrameChaff, StreamID: 3},
		{Type: FrameChaff, Flags: 1},
	} {
		if err := s.handleFrame(bad); err == nil {
			t.Fatalf("malformed CHAFF accepted: %+v", bad)
		}
	}
}
