package lc

import "encoding/binary"

// LC1P is an opt-in, fixed-length envelope around one complete native
// datagram (LC1D, LC1F or LC1E). It does not encrypt: QUIC already protects the
// datagram. Padding only removes length variation among this peer's outbound
// native datagrams; it does not hide timing, direction, counts, reliable
// streams, or outer QUIC packet sizes.
const (
	nativeDatagramPaddingMagic      = uint32(0x4c433150) // "LC1P"
	nativeDatagramPaddingHeaderSize = 6                  // magic + big-endian uint16 inner length
	// The fragment limit is also the exact padded wire length. LC1P consumes
	// six bytes, so the inner LC1F limit must still be at least the normal
	// 128-byte minimum fragment size.
	MinQUICDatagramPaddingSize = MinQUICDatagramFragmentSize + nativeDatagramPaddingHeaderSize
)

// padNativeDatagram wraps one complete LC1D, LC1F or LC1E message and pads it with
// zero bytes to exactly target bytes. The inner length is explicit, so an
// inner message ending in zero bytes is preserved. Callers own both slices.
func padNativeDatagram(inner []byte, target int) ([]byte, error) {
	if target < MinQUICDatagramPaddingSize || target > MaxQUICDatagramFragmentSize || len(inner) == 0 || len(inner) > target-nativeDatagramPaddingHeaderSize {
		return nil, errMalformedNativeDatagram
	}
	wire := make([]byte, target)
	binary.BigEndian.PutUint32(wire[:4], nativeDatagramPaddingMagic)
	binary.BigEndian.PutUint16(wire[4:nativeDatagramPaddingHeaderSize], uint16(len(inner)))
	copy(wire[nativeDatagramPaddingHeaderSize:], inner)
	return wire, nil
}

// unpadNativeDatagram returns a view of the inner LC1D, LC1F or LC1E bytes. It
// rejects malformed lengths and non-zero padding. The caller still validates
// the inner message, including whether this receiver enabled LC1F handling.
func unpadNativeDatagram(wire []byte) ([]byte, error) {
	if len(wire) < MinQUICDatagramPaddingSize || len(wire) > MaxQUICDatagramFragmentSize || binary.BigEndian.Uint32(wire[:4]) != nativeDatagramPaddingMagic {
		return nil, errMalformedNativeDatagram
	}
	innerLength := int(binary.BigEndian.Uint16(wire[4:nativeDatagramPaddingHeaderSize]))
	if innerLength == 0 || innerLength > len(wire)-nativeDatagramPaddingHeaderSize {
		return nil, errMalformedNativeDatagram
	}
	innerEnd := nativeDatagramPaddingHeaderSize + innerLength
	for _, padding := range wire[innerEnd:] {
		if padding != 0 {
			return nil, errMalformedNativeDatagram
		}
	}
	return wire[nativeDatagramPaddingHeaderSize:innerEnd], nil
}
