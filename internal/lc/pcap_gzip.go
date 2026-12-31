package lc

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"os"
)

// Offline diagnostic captures may be gzip-compressed. The file layer detects
// gzip from its magic bytes, never from the file name. Decompression remains
// streaming and bounded: a tiny archive of highly repetitive records must not
// let an offline diagnostic consume unbounded CPU or I/O.
const maxTrafficDecompressedBytes int64 = 4 << 30

var errTrafficDecompressedLimit = errors.New("lc traffic: decompressed gzip capture exceeds the decompressed byte safety limit")

// trafficCaptureFile owns both the underlying file and, when present, the
// gzip reader layered over it.
type trafficCaptureFile struct {
	file   *os.File
	reader io.Reader
	gzip   *gzip.Reader
}

func (f *trafficCaptureFile) Read(p []byte) (int, error) { return f.reader.Read(p) }

func (f *trafficCaptureFile) Close() error {
	var gzipErr error
	if f.gzip != nil {
		gzipErr = f.gzip.Close()
	}
	fileErr := f.file.Close()
	if fileErr != nil {
		return fileErr
	}
	return gzipErr
}

// trafficDecompressedLimitReader serves at most remaining decompressed bytes.
// Once the budget is used it probes for one more byte so a capture that ends
// exactly at the limit still succeeds, while an oversized one fails loudly
// instead of looking like a clean EOF.
type trafficDecompressedLimitReader struct {
	reader    io.Reader
	remaining int64
}

func (r *trafficDecompressedLimitReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.remaining <= 0 {
		var probe [1]byte
		n, err := r.reader.Read(probe[:])
		if n > 0 {
			return 0, errTrafficDecompressedLimit
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:int(r.remaining)]
	}
	n, err := r.reader.Read(p)
	r.remaining -= int64(n)
	return n, err
}

// openTrafficCaptureFile opens a classic pcap or pcapng file for the offline
// diagnostics. Gzip input is decompressed to the same byte stream the raw
// readers already understand; other inputs are read unchanged through the
// buffered file. The caller must close the returned reader.
func openTrafficCaptureFile(path string) (io.ReadCloser, error) {
	return openTrafficCaptureFileLimited(path, maxTrafficDecompressedBytes)
}

func openTrafficCaptureFileLimited(path string, decompressedLimit int64) (io.ReadCloser, error) {
	if decompressedLimit <= 0 {
		return nil, errors.New("lc traffic: gzip decompressed byte limit must be positive")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	buffered := bufio.NewReader(file)
	magic, _ := buffered.Peek(2)
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		compressed, err := gzip.NewReader(buffered)
		if err != nil {
			_ = file.Close()
			return nil, err
		}
		return &trafficCaptureFile{
			file:   file,
			reader: &trafficDecompressedLimitReader{reader: compressed, remaining: decompressedLimit},
			gzip:   compressed,
		}, nil
	}
	return &trafficCaptureFile{file: file, reader: buffered}, nil
}
