package lc

import (
	"context"
	"encoding/binary"
	"errors"
	"time"

	quic "github.com/quic-go/quic-go"
)

// RFC 9221 application datagrams are an optional transport for UDP
// associations. They are carried and protected by the same authenticated QUIC
// connection as the LC-1 control stream, but are not LC-1 records: they are
// unreliable, unfragmented, and never retransmitted.
const (
	nativeDatagramMagic      = uint32(0x4c433144) // "LC1D"
	nativeDatagramHeaderSize = 12                 // magic + big-endian uint64 stream id
)

var errMalformedNativeDatagram = errors.New("lc: malformed native QUIC datagram")

// nativeDatagramTransport is implemented by quicCarrier. It is kept separate
// from io.ReadWriteCloser so ordinary carriers do not gain a datagram path.
type nativeDatagramTransport interface {
	SendDatagram(p []byte) error
	ReceiveDatagram(ctx context.Context) ([]byte, error)
}

func encodeNativeDatagram(id uint64, payload []byte) []byte {
	raw := make([]byte, nativeDatagramHeaderSize+len(payload))
	binary.BigEndian.PutUint32(raw[:4], nativeDatagramMagic)
	binary.BigEndian.PutUint64(raw[4:nativeDatagramHeaderSize], id)
	copy(raw[nativeDatagramHeaderSize:], payload)
	return raw
}

func decodeNativeDatagram(raw []byte) (uint64, []byte, error) {
	if len(raw) < nativeDatagramHeaderSize || binary.BigEndian.Uint32(raw[:4]) != nativeDatagramMagic {
		return 0, nil, errMalformedNativeDatagram
	}
	id := binary.BigEndian.Uint64(raw[4:nativeDatagramHeaderSize])
	if id == 0 || id%2 == 0 {
		return 0, nil, errMalformedNativeDatagram
	}
	return id, raw[nativeDatagramHeaderSize:], nil
}

// waitNativeDatagramJitter delays one outbound native message before any of
// its fragments or copies reach the carrier. The CSPRNG sample is inclusive
// of the configured maximum at nanosecond granularity, independent per call.
func (c *Conn) waitNativeDatagramJitter() error {
	maximum := c.nativeDatagramJitter
	if maximum <= 0 {
		return nil
	}
	sample := c.nativeDatagramJitterSample
	if sample == nil {
		sample = randomDurationBelow
	}
	delay := sample(maximum + time.Nanosecond)
	if delay <= 0 {
		return nil
	}
	wait := c.nativeDatagramJitterWait
	if wait != nil {
		return wait(delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-c.done:
		return errConnClosed
	}
}

// Conn.writeNativeDatagram returns sent=false, err=nil for a payload that
// cannot fit in the current QUIC packet. Like a congested UDP socket, that is
// a dropped datagram, not a reason to terminate its association.
func (c *Conn) writeNativeDatagram(id uint64, payload []byte) (bool, error) {
	if c.native == nil {
		return false, errors.New("lc: native QUIC datagrams are not enabled on this connection")
	}
	if len(payload) > maxFramePayload {
		return false, errors.New("lc: native datagram payload is too large")
	}
	if c.nativeFragmentRedundancy < 0 || c.nativeFragmentRedundancy > MaxQUICDatagramFragmentRedundancy {
		return false, errors.New("lc: native datagram fragment redundancy is out of range")
	}
	if c.nativeFragmentRedundancy > 0 && c.nativeFragmentSize == 0 {
		return false, errors.New("lc: native datagram fragment redundancy requires fragmentation")
	}
	if c.nativeDatagramFEC && c.nativeFragmentSize == 0 {
		return false, errors.New("lc: native datagram FEC requires fragmentation")
	}
	if c.nativeDatagramPadding && (c.nativeFragmentSize < MinQUICDatagramPaddingSize || c.nativeFragmentSize > MaxQUICDatagramFragmentSize) {
		return false, errors.New("lc: native datagram padding requires a fragment size of 134-1200 bytes")
	}
	raw := encodeNativeDatagram(id, payload)
	innerLimit := c.nativeFragmentSize
	if c.nativeDatagramPadding {
		// The padded LC1P datagram, not the inner LC1F fragment, is limited to
		// nativeFragmentSize bytes. Leave room for the six-byte envelope.
		innerLimit -= nativeDatagramPaddingHeaderSize
	}
	if c.nativeFragmentSize > 0 && len(raw) > innerLimit {
		messageID := c.fragmentSeq.Add(1)
		fragments, err := fragmentNativeDatagram(raw, innerLimit, messageID)
		if err != nil {
			return false, err
		}
		var parity []byte
		if c.nativeDatagramFEC {
			parity, err = nativeDatagramParityFrame(fragments)
			if err != nil {
				return false, err
			}
		}
		if err := c.waitNativeDatagramJitter(); err != nil {
			return false, err
		}
		for _, fragment := range fragments {
			wire := fragment
			if c.nativeDatagramPadding {
				wire, err = padNativeDatagram(fragment, c.nativeFragmentSize)
				if err != nil {
					return false, err
				}
			}
			// Copies are adjacent so each duplicate is suppressed by the
			// receiver's pending entry. The completed-id window also covers
			// reordering across the message boundary. Redundancy is fixed
			// per fragment, not a retransmission after detecting loss.
			for copy := 0; copy <= c.nativeFragmentRedundancy; copy++ {
				if err := c.native.SendDatagram(wire); err != nil {
					var tooLarge *quic.DatagramTooLargeError
					if errors.As(err, &tooLarge) {
						// Some copies may already be queued. The peer cannot
						// complete the message and will expire its partial entry.
						return false, nil
					}
					return false, err
				}
			}
		}
		if parity != nil {
			wire := parity
			if c.nativeDatagramPadding {
				wire, err = padNativeDatagram(parity, c.nativeFragmentSize)
				if err != nil {
					return false, err
				}
			}
			if err := c.native.SendDatagram(wire); err != nil {
				var tooLarge *quic.DatagramTooLargeError
				if errors.As(err, &tooLarge) {
					return false, nil
				}
				return false, err
			}
		}
		return true, nil
	}
	if c.nativeDatagramPadding {
		var err error
		raw, err = padNativeDatagram(raw, c.nativeFragmentSize)
		if err != nil {
			return false, err
		}
	}
	if err := c.waitNativeDatagramJitter(); err != nil {
		return false, err
	}
	err := c.native.SendDatagram(raw)
	if err != nil {
		var tooLarge *quic.DatagramTooLargeError
		if errors.As(err, &tooLarge) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// countedNativeDatagrams accounts for accepted RFC 9221 frames at the QUIC
// application boundary. Their bytes belong in the session's transport usage,
// alongside LC-1 record bytes, so payload never exceeds the serialized total.
// The record counters still exclude QUIC packet headers and TLS protection.
type countedNativeDatagrams struct {
	endpoint nativeDatagramTransport
	records  *countingReadWriteCloser
}

func (c *countedNativeDatagrams) SendDatagram(p []byte) error {
	err := c.endpoint.SendDatagram(p)
	if err == nil {
		c.records.tx.Add(uint64(len(p)))
	}
	return err
}

func (c *countedNativeDatagrams) ReceiveDatagram(ctx context.Context) ([]byte, error) {
	p, err := c.endpoint.ReceiveDatagram(ctx)
	if len(p) > 0 {
		c.records.rx.Add(uint64(len(p)))
	}
	return p, err
}
