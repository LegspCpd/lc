package lc

import "encoding/binary"

// Experimental application-layer erasure coding for fragmented, unreliable
// native QUIC datagrams. LC1E carries the XOR of zero-padded LC1F payloads
// for one message. It is not encryption (RFC 9221 datagrams already use QUIC
// packet protection), not retransmission, and not a commitment to recover
// arbitrary loss patterns. With the parity frame and all but one data frame,
// the receiver can reconstruct one missing data frame before its normal
// lifetime expires. Independently of redundancy, one parity frame is sent
// once per fragmented message.
const (
	nativeDatagramParityMagic      = uint32(0x4c433145) // "LC1E"
	nativeDatagramParityHeaderSize = 16                 // magic + message id + count + last payload length
	minNativeDatagramParityPayload = MinQUICDatagramFragmentSize - nativeDatagramFragmentHeaderSize
	maxNativeDatagramParityPayload = MaxQUICDatagramFragmentSize - nativeDatagramFragmentHeaderSize
)

var errInvalidNativeDatagramParity = errInvalidNativeDatagramFragment

// nativeDatagramParityFrame computes one LC1E frame from the LC1F frames of
// one message. Its payload uses the data frames' chunk size, including the
// zero padding omitted by a shorter final data frame. The final payload
// length is explicit so recovery can trim that last frame exactly.
func nativeDatagramParityFrame(fragments [][]byte) ([]byte, error) {
	count := len(fragments)
	if count < 2 || count > nativeDatagramFragmentMaxCount || count > 0xffff {
		return nil, errInvalidNativeDatagramParity
	}
	first := fragments[0]
	if len(first) <= nativeDatagramFragmentHeaderSize {
		return nil, errInvalidNativeDatagramParity
	}
	messageID := binary.BigEndian.Uint64(first[4:12])
	chunkSize := len(first) - nativeDatagramFragmentHeaderSize
	if messageID == 0 || chunkSize < minNativeDatagramParityPayload || chunkSize > maxNativeDatagramParityPayload {
		return nil, errInvalidNativeDatagramParity
	}
	parity := make([]byte, chunkSize)
	lastLength := 0
	for index, fragment := range fragments {
		if len(fragment) <= nativeDatagramFragmentHeaderSize || binary.BigEndian.Uint32(fragment[:4]) != nativeDatagramFragmentMagic ||
			binary.BigEndian.Uint64(fragment[4:12]) != messageID || int(binary.BigEndian.Uint16(fragment[12:14])) != index ||
			int(binary.BigEndian.Uint16(fragment[14:16])) != count {
			return nil, errInvalidNativeDatagramParity
		}
		payload := fragment[nativeDatagramFragmentHeaderSize:]
		if index < count-1 {
			if len(payload) != chunkSize {
				return nil, errInvalidNativeDatagramParity
			}
		} else {
			if len(payload) == 0 || len(payload) > chunkSize {
				return nil, errInvalidNativeDatagramParity
			}
			lastLength = len(payload)
		}
		for offset, value := range payload {
			parity[offset] ^= value
		}
	}
	total := chunkSize*(count-1) + lastLength
	if total <= chunkSize+nativeDatagramFragmentHeaderSize || total > maxFramePayload+nativeDatagramHeaderSize {
		return nil, errInvalidNativeDatagramParity
	}
	wire := make([]byte, nativeDatagramParityHeaderSize+chunkSize)
	binary.BigEndian.PutUint32(wire[:4], nativeDatagramParityMagic)
	binary.BigEndian.PutUint64(wire[4:12], messageID)
	binary.BigEndian.PutUint16(wire[12:14], uint16(count))
	binary.BigEndian.PutUint16(wire[14:16], uint16(lastLength))
	copy(wire[nativeDatagramParityHeaderSize:], parity)
	return wire, nil
}

// parseNativeDatagramParity validates the complete bounded frame before an
// entry or any payload allocation is changed.
func parseNativeDatagramParity(raw []byte) (messageID uint64, count, lastLength int, parity []byte, ok bool) {
	if len(raw) <= nativeDatagramParityHeaderSize || binary.BigEndian.Uint32(raw[:4]) != nativeDatagramParityMagic {
		return 0, 0, 0, nil, false
	}
	messageID = binary.BigEndian.Uint64(raw[4:12])
	count = int(binary.BigEndian.Uint16(raw[12:14]))
	lastLength = int(binary.BigEndian.Uint16(raw[14:16]))
	parity = raw[nativeDatagramParityHeaderSize:]
	if messageID == 0 || count < 2 || count > nativeDatagramFragmentMaxCount || lastLength == 0 || lastLength > len(parity) ||
		len(parity) < minNativeDatagramParityPayload || len(parity) > maxNativeDatagramParityPayload {
		return 0, 0, 0, nil, false
	}
	total := len(parity)*(count-1) + lastLength
	if total <= len(parity)+nativeDatagramFragmentHeaderSize || total > maxFramePayload+nativeDatagramHeaderSize {
		return 0, 0, 0, nil, false
	}
	return messageID, count, lastLength, parity, true
}

// recoverNativeDatagramParity reconstructs parts[missing] in place. Existing
// data frames must fit within the parity payload's chunk size; the missing
// frame is rebuilt with its LC1F header and exact original payload length.
func recoverNativeDatagramParity(parts [][]byte, messageID uint64, count int, parity []byte, lastLength, missing int) bool {
	if messageID == 0 || count != len(parts) || missing < 0 || missing >= count || parts[missing] != nil || len(parity) == 0 {
		return false
	}
	recovered := append([]byte(nil), parity...)
	for index, frame := range parts {
		if index == missing || frame == nil {
			continue
		}
		if len(frame) <= nativeDatagramFragmentHeaderSize {
			return false
		}
		payload := frame[nativeDatagramFragmentHeaderSize:]
		if len(payload) > len(recovered) {
			return false
		}
		for offset, value := range payload {
			recovered[offset] ^= value
		}
	}
	length := len(recovered)
	if missing == len(parts)-1 {
		if lastLength <= 0 || lastLength > len(recovered) {
			return false
		}
		length = lastLength
	}
	wire := make([]byte, nativeDatagramFragmentHeaderSize+length)
	binary.BigEndian.PutUint32(wire[:4], nativeDatagramFragmentMagic)
	binary.BigEndian.PutUint64(wire[4:12], messageID)
	binary.BigEndian.PutUint16(wire[12:14], uint16(missing))
	binary.BigEndian.PutUint16(wire[14:16], uint16(count))
	copy(wire[nativeDatagramFragmentHeaderSize:], recovered[:length])
	parts[missing] = wire
	return true
}
