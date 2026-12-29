package lc

import (
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"

	"golang.org/x/crypto/blake2b"
	"golang.org/x/crypto/chacha20poly1305"
)

// quicPacketKeyDomain separates the packet-envelope key from any other use of
// the same human passphrase. The envelope is deliberately simple: every UDP
// datagram is independent and carries its own random ChaCha20-Poly1305 nonce.
// Its random padding is 0..3 bytes per datagram. Keeping the complete envelope
// overhead to 32 bytes lets quic-go's smallest 1200-byte initial packets fit an
// IPv6 minimum-MTU path. The wrapper is a plain PacketConn (no GSO/PMTU), so
// quic-go does not inflate its inner datagrams past that initial size. This is
// packet camouflage; the larger payload shaping budget lives inside LC-1.
// It is not a replacement for QUIC's TLS or LC-1 authentication.
const (
	quicPacketKeyDomain   = "lc experimental quic packet salamander v1\x00"
	maxQUICWireDatagram   = 65507
	quicPacketMaxPadding  = 3 // must be 2^n-1: sampled with a bitmask below
	quicPacketPaddingByte = 1
)

type quicPacketObfuscator struct {
	aead cipher.AEAD
	key  [32]byte
}

// newQUICPacketObfuscator returns nil for an unobfuscated carrier. Callers
// validate TransportConfig with NormalizeTransport first; the checks here also
// protect direct construction from silently weakening an enabled envelope.
func newQUICPacketObfuscator(tc TransportConfig) (*quicPacketObfuscator, error) {
	switch tc.QUICPacketObfuscation {
	case "":
		if tc.QUICPacketPassword != "" {
			return nil, errors.New("lc: QUIC packet password set without an enabled envelope")
		}
		return nil, nil
	case QUICPacketObfuscationSalamander:
		if tc.Mode != TransportQUIC {
			return nil, errors.New("lc: QUIC packet envelope requires the QUIC carrier")
		}
		if size := len(tc.QUICPacketPassword); size < MinQUICPacketPasswordBytes || size > MaxQUICPacketPasswordBytes {
			return nil, errors.New("lc: invalid QUIC packet password length")
		}
		key := blake2b.Sum256(append([]byte(quicPacketKeyDomain), tc.QUICPacketPassword...))
		aead, err := chacha20poly1305.New(key[:])
		if err != nil {
			return nil, fmt.Errorf("lc: initialize QUIC packet envelope: %w", err)
		}
		return &quicPacketObfuscator{aead: aead, key: key}, nil
	default:
		return nil, errors.New("lc: unsupported QUIC packet envelope")
	}
}

func sameQUICPacketKey(a, b *quicPacketObfuscator) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.key == b.key
}

// encryptDatagram emits nonce || AEAD(0x00 padding_length || payload || random
// padding). Only the receiver's authenticated Open reveals the original length.
func (o *quicPacketObfuscator) encryptDatagram(payload []byte) ([]byte, error) {
	overhead := o.aead.NonceSize() + quicPacketPaddingByte + quicPacketMaxPadding + o.aead.Overhead()
	if len(payload) > maxQUICWireDatagram-overhead {
		return nil, errors.New("lc: QUIC packet too large for the obfuscated UDP envelope")
	}
	var random [chacha20poly1305.NonceSize + 1 + quicPacketMaxPadding]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, fmt.Errorf("lc: random padding for QUIC packet: %w", err)
	}
	nonce := random[:o.aead.NonceSize()]
	paddingSource := random[o.aead.NonceSize():]
	padding := int(paddingSource[0] & quicPacketMaxPadding)
	plain := make([]byte, quicPacketPaddingByte+len(payload)+padding)
	plain[0] = byte(padding)
	copy(plain[quicPacketPaddingByte:], payload)
	if padding > 0 {
		copy(plain[quicPacketPaddingByte+len(payload):], paddingSource[1:1+padding])
	}
	wire := make([]byte, len(nonce), len(nonce)+len(plain)+o.aead.Overhead())
	copy(wire, nonce)
	return o.aead.Seal(wire, nonce, plain, nil), nil
}

// decryptDatagram returns a false result for every authentication or framing
// failure. Invalid input is dropped without a plaintext fallback.
func (o *quicPacketObfuscator) decryptDatagram(wire []byte) ([]byte, bool) {
	nonceSize := o.aead.NonceSize()
	if len(wire) < nonceSize+o.aead.Overhead()+quicPacketPaddingByte {
		return nil, false
	}
	plain, err := o.aead.Open(nil, wire[:nonceSize], wire[nonceSize:], nil)
	if err != nil || len(plain) < quicPacketPaddingByte {
		return nil, false
	}
	padding := int(plain[0])
	if padding > len(plain)-quicPacketPaddingByte {
		return nil, false
	}
	return plain[quicPacketPaddingByte : len(plain)-padding], true
}

// quicPacketConn wraps the relay's or client's real UDP socket before handing
// it to quic-go. The atomic obfuscator can be swapped on a running listener;
// each datagram is handled entirely under one key, and a key-profile change
// causes the QUIC server to close its old outer sessions so peers reconnect.
type quicPacketConn struct {
	net.PacketConn
	obfuscator atomic.Pointer[quicPacketObfuscator]
	readPool   sync.Pool
}

func newQUICPacketConn(raw net.PacketConn, tc TransportConfig) (*quicPacketConn, error) {
	obfuscator, err := newQUICPacketObfuscator(tc)
	if err != nil {
		return nil, err
	}
	conn := &quicPacketConn{PacketConn: raw}
	conn.obfuscator.Store(obfuscator)
	conn.readPool.New = func() any {
		buffer := make([]byte, maxQUICWireDatagram)
		return &buffer
	}
	return conn, nil
}

// replaceObfuscator swaps the complete datagram key profile. It reports
// whether the effective profile changed; a different key invalidates old
// outer QUIC sessions, while re-applying the same profile leaves them alone.
func (c *quicPacketConn) replaceObfuscator(next *quicPacketObfuscator) bool {
	if c == nil {
		return false
	}
	previous := c.obfuscator.Swap(next)
	return !sameQUICPacketKey(previous, next)
}

// ReadFrom always reads a complete encrypted datagram into a private buffer so
// an envelope can never be truncated to the caller's inner-packet buffer. Each
// invalid datagram is consumed before continuing, rather than causing quic-go
// to discard an unrelated packet already copied into its caller-sized buffer.
func (c *quicPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	buffer := c.readPool.Get().(*[]byte)
	defer c.readPool.Put(buffer)
	for {
		n, addr, err := c.PacketConn.ReadFrom(*buffer)
		if err != nil {
			return 0, addr, err
		}
		obfuscator := c.obfuscator.Load()
		payload := (*buffer)[:n]
		if obfuscator != nil {
			var ok bool
			payload, ok = obfuscator.decryptDatagram(payload)
			if !ok {
				// Invalid ciphertext, padding, tag or a packet from an old key.
				// Keep waiting for the next datagram just like the UDP socket.
				continue
			}
		}
		if len(payload) > len(p) {
			return 0, addr, io.ErrShortBuffer
		}
		copy(p, payload)
		return len(payload), addr, nil
	}
}

func (c *quicPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	obfuscator := c.obfuscator.Load()
	if obfuscator == nil {
		return c.PacketConn.WriteTo(p, addr)
	}
	wire, err := obfuscator.encryptDatagram(p)
	if err != nil {
		return 0, err
	}
	n, err := c.PacketConn.WriteTo(wire, addr)
	if err != nil {
		return 0, err
	}
	if n != len(wire) {
		return 0, io.ErrShortWrite
	}
	// PacketConn callers account the plaintext datagram they supplied, not the
	// envelope overhead. On the wire the UDP socket still sent all of wire.
	return len(p), nil
}
