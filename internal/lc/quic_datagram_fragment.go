package lc

import (
	"encoding/binary"
	"errors"
	"time"
)

// Experimental application-layer fragmentation for unreliable native QUIC
// datagrams. It is not a Gecko wire implementation. Each fragment is still an
// independent RFC 9221 datagram; loss of any one discards the whole message.
const (
	nativeDatagramFragmentMagic       = uint32(0x4c433146) // "LC1F"
	nativeDatagramFragmentHeaderSize  = 16                 // magic + message id + index + count
	MinQUICDatagramFragmentSize       = 128
	MaxQUICDatagramFragmentSize       = 1200
	MaxQUICDatagramFragmentRedundancy = 2 // extra copies per fragment; three sends total
	nativeDatagramFragmentLifetime    = 5 * time.Second
	nativeDatagramFragmentMaxPending  = 32
	nativeDatagramFragmentCompleted   = 256
	nativeDatagramFragmentMaxCount    = (maxFramePayload + nativeDatagramHeaderSize + (MinQUICDatagramFragmentSize - nativeDatagramFragmentHeaderSize) - 1) / (MinQUICDatagramFragmentSize - nativeDatagramFragmentHeaderSize)
)

var errInvalidNativeDatagramFragment = errors.New("lc: invalid native QUIC datagram fragment")

// fragmentNativeDatagram splits one encoded LC1D datagram into independently
// addressed LC1F datagrams, each at most maxFragment bytes on the wire. The
// caller sends them in order, but the receiver does not depend on arrival order.
func fragmentNativeDatagram(raw []byte, maxFragment int, messageID uint64) ([][]byte, error) {
	if messageID == 0 || maxFragment < MinQUICDatagramFragmentSize || maxFragment > MaxQUICDatagramFragmentSize {
		return nil, errInvalidNativeDatagramFragment
	}
	if len(raw) == 0 || len(raw) > maxFramePayload+nativeDatagramHeaderSize || len(raw) <= maxFragment {
		return nil, errInvalidNativeDatagramFragment
	}
	chunkSize := maxFragment - nativeDatagramFragmentHeaderSize
	count := (len(raw) + chunkSize - 1) / chunkSize
	if count < 2 || count > 65535 {
		return nil, errInvalidNativeDatagramFragment
	}
	fragments := make([][]byte, count)
	for index := range fragments {
		start := index * chunkSize
		end := start + chunkSize
		if end > len(raw) {
			end = len(raw)
		}
		wire := make([]byte, nativeDatagramFragmentHeaderSize+end-start)
		binary.BigEndian.PutUint32(wire[:4], nativeDatagramFragmentMagic)
		binary.BigEndian.PutUint64(wire[4:12], messageID)
		binary.BigEndian.PutUint16(wire[12:14], uint16(index))
		binary.BigEndian.PutUint16(wire[14:16], uint16(count))
		copy(wire[nativeDatagramFragmentHeaderSize:], raw[start:end])
		fragments[index] = wire
	}
	return fragments, nil
}

type pendingNativeDatagram struct {
	parts    [][]byte
	received int
	created  time.Time
}

// nativeDatagramReassembler is owned by one session's native read loop; it is
// not shared across sessions or goroutines. Memory and lifetime are bounded,
// and incomplete or malformed messages are simply discarded.
type nativeDatagramReassembler struct {
	pending   map[uint64]*pendingNativeDatagram
	completed map[uint64]time.Time
}

func newNativeDatagramReassembler() *nativeDatagramReassembler {
	return &nativeDatagramReassembler{
		pending:   make(map[uint64]*pendingNativeDatagram),
		completed: make(map[uint64]time.Time),
	}
}

func (r *nativeDatagramReassembler) add(raw []byte, now time.Time) []byte {
	if len(raw) <= nativeDatagramFragmentHeaderSize || binary.BigEndian.Uint32(raw[:4]) != nativeDatagramFragmentMagic {
		return nil
	}
	for id, entry := range r.pending {
		if now.Sub(entry.created) > nativeDatagramFragmentLifetime {
			delete(r.pending, id)
		}
	}
	for id, completedAt := range r.completed {
		if now.Sub(completedAt) > nativeDatagramFragmentLifetime {
			delete(r.completed, id)
		}
	}
	messageID := binary.BigEndian.Uint64(raw[4:12])
	index := int(binary.BigEndian.Uint16(raw[12:14]))
	count := int(binary.BigEndian.Uint16(raw[14:16]))
	payload := raw[nativeDatagramFragmentHeaderSize:]
	if messageID == 0 || count < 2 || count > nativeDatagramFragmentMaxCount || index >= count || len(payload) > MaxQUICDatagramFragmentSize-nativeDatagramFragmentHeaderSize {
		return nil
	}
	if _, done := r.completed[messageID]; done {
		return nil
	}
	entry := r.pending[messageID]
	if entry != nil && len(entry.parts) != count {
		delete(r.pending, messageID)
		return nil
	}
	if entry == nil {
		if len(r.pending) >= nativeDatagramFragmentMaxPending {
			var oldestID uint64
			var oldest time.Time
			first := true
			for id, candidate := range r.pending {
				if first || candidate.created.Before(oldest) {
					oldestID, oldest, first = id, candidate.created, false
				}
			}
			delete(r.pending, oldestID)
		}
		entry = &pendingNativeDatagram{parts: make([][]byte, count), created: now}
		r.pending[messageID] = entry
	}
	if entry.parts[index] != nil {
		return nil
	}
	entry.parts[index] = append([]byte(nil), payload...)
	entry.received++
	if entry.received != count {
		return nil
	}
	total := 0
	for _, part := range entry.parts {
		total += len(part)
	}
	if total > maxFramePayload+nativeDatagramHeaderSize {
		delete(r.pending, messageID)
		return nil
	}
	message := make([]byte, 0, total)
	for _, part := range entry.parts {
		message = append(message, part...)
	}
	delete(r.pending, messageID)
	// QUIC itself does not retransmit application datagrams, but optional LC1F
	// redundancy can deliver the same message more than once when copies are
	// reordered. Suppress completed ids for the same bounded lifetime as partial
	// entries. This is a recent-duplicate window, not an exactly-once contract.
	r.completed[messageID] = now
	if len(r.completed) > nativeDatagramFragmentCompleted {
		var oldestID uint64
		var oldest time.Time
		first := true
		for id, completedAt := range r.completed {
			if first || completedAt.Before(oldest) {
				oldestID, oldest, first = id, completedAt, false
			}
		}
		delete(r.completed, oldestID)
	}
	return message
}
