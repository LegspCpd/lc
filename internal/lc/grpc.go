package lc

import (
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

// gRPC streams exchange length-prefixed messages. Each message has a one-byte
// compression flag and a four-byte big-endian length. LC does not negotiate
// compression, so only flag 0 is accepted. The byte stream inside is LC-1;
// no third-party gRPC service or protobuf definition is involved.
const (
	grpcMaxMessage = 4 << 20
	grpcMaxWrite   = 32 << 10
)

type grpcPayloadStream struct {
	raw    io.ReadWriteCloser
	rmu    sync.Mutex
	wmu    sync.Mutex
	remain []byte
}

func (g *grpcPayloadStream) Read(p []byte) (int, error) {
	g.rmu.Lock()
	defer g.rmu.Unlock()
	if len(p) == 0 {
		return 0, nil
	}
	for len(g.remain) == 0 {
		var header [5]byte
		if _, err := io.ReadFull(g.raw, header[:]); err != nil {
			return 0, err
		}
		if header[0] != 0 {
			return 0, errors.New("lc: compressed gRPC carrier message is unsupported")
		}
		n := binary.BigEndian.Uint32(header[1:])
		if n > grpcMaxMessage {
			return 0, errors.New("lc: gRPC carrier message exceeds size limit")
		}
		if n == 0 {
			continue
		}
		g.remain = make([]byte, int(n))
		if _, err := io.ReadFull(g.raw, g.remain); err != nil {
			g.remain = nil
			return 0, err
		}
	}
	n := copy(p, g.remain)
	g.remain = g.remain[n:]
	if len(g.remain) == 0 {
		g.remain = nil
	}
	return n, nil
}

func (g *grpcPayloadStream) Write(p []byte) (int, error) {
	g.wmu.Lock()
	defer g.wmu.Unlock()
	written := 0
	for len(p) > 0 {
		n := len(p)
		if n > grpcMaxWrite {
			n = grpcMaxWrite
		}
		frame := make([]byte, 5+n)
		frame[0] = 0
		binary.BigEndian.PutUint32(frame[1:5], uint32(n))
		copy(frame[5:], p[:n])
		if err := writeAll(g.raw, frame); err != nil {
			return written, err
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

func (g *grpcPayloadStream) Close() error {
	return g.raw.Close()
}

func writeAll(w io.Writer, p []byte) error {
	for len(p) > 0 {
		n, err := w.Write(p)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}
