package lc

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// LC-1 deliberately composes standard, independently analyzed primitives.
// X25519 gives ephemeral forward secrecy, Ed25519 authenticates both peers,
// HKDF-SHA256 separates traffic keys, and AES-256-GCM protects every record.
// This file has no third-party dependencies.
const (
	lcVersion     = uint16(1)
	lcSuite       = uint16(1)
	handshakeSize = 169 // 4 magic + 1 type + 2 version + 2 suite + 3*32 keys/nonces + 64 signature
	finishedSize  = 37  // 4 magic + 1 type + 32 HMAC
)

var (
	helloMagic    = []byte("LC1H")
	finishedMagic = []byte("LC1F")
)

type ClientHandshakeConfig struct {
	ServerName    string
	ServerPublic  ed25519.PublicKey
	ClientPrivate ed25519.PrivateKey
	Shaping       TransportConfig
	// InnerHybridPQ replaces classic LC-1 with the opt-in hybrid X25519 +
	// ML-KEM-768 handshake. It is deliberately not negotiated or downgraded.
	InnerHybridPQ bool
	// InnerMLDSA selects the experimental hybrid KEX handshake with an
	// additional independent ML-DSA-65 identity signature from each peer.
	InnerMLDSA *innerMLDSAClientKeys
}

type ServerHandshakeConfig struct {
	ServerName    string
	ServerPrivate ed25519.PrivateKey
	// AllowedClients is keyed by the raw 32-byte Ed25519 public key.
	AllowedClients map[string]ed25519.PublicKey
	Shaping        TransportConfig
	// InnerHybridPQ requires the hybrid inner handshake and rejects classic
	// ClientHello messages without falling back.
	InnerHybridPQ bool
	// InnerMLDSA requires both Ed25519 and pinned ML-DSA-65 identities.
	InnerMLDSA *innerMLDSAServerKeys
}

type trafficKeys struct {
	clientAEAD cipher.AEAD
	serverAEAD cipher.AEAD
	clientFin  []byte
	serverFin  []byte
}

func joinBytes(parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func hmacSHA256(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		_, _ = m.Write(p)
	}
	return m.Sum(nil)
}

func hkdfExtract(salt, ikm []byte) []byte {
	return hmacSHA256(salt, ikm)
}

// hkdfExpand implements RFC 5869 expansion for SHA-256 and up to 255 blocks.
func hkdfExpand(prk []byte, info []byte, size int) []byte {
	if size <= 0 || size > 255*sha256.Size {
		panic("lc: invalid HKDF output size")
	}
	out := make([]byte, 0, size)
	var previous []byte
	for counter := byte(1); len(out) < size; counter++ {
		block := hmacSHA256(prk, previous, info, []byte{counter})
		take := size - len(out)
		if take > len(block) {
			take = len(block)
		}
		out = append(out, block[:take]...)
		previous = block
	}
	return out
}

func makeAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func deriveTrafficKeys(shared, transcriptHash, serverNameHash []byte) (trafficKeys, error) {
	var out trafficKeys
	salt := sha256.Sum256(joinBytes(transcriptHash, serverNameHash))
	prk := hkdfExtract(salt[:], shared)
	rawClient := hkdfExpand(prk, []byte("LC1 c2s aes-256-gcm key"), 32)
	rawServer := hkdfExpand(prk, []byte("LC1 s2c aes-256-gcm key"), 32)
	var err error
	if out.clientAEAD, err = makeAEAD(rawClient); err != nil {
		return out, err
	}
	if out.serverAEAD, err = makeAEAD(rawServer); err != nil {
		return out, err
	}
	clientFinKey := hkdfExpand(prk, []byte("LC1 client finished"), 32)
	serverFinKey := hkdfExpand(prk, []byte("LC1 server finished"), 32)
	out.clientFin = hmacSHA256(clientFinKey, transcriptHash)
	out.serverFin = hmacSHA256(serverFinKey, transcriptHash)
	return out, nil
}

func validateHello(msg []byte, kind byte) error {
	if len(msg) != handshakeSize {
		return fmt.Errorf("hello length %d, want %d", len(msg), handshakeSize)
	}
	if !bytes.Equal(msg[:4], helloMagic) || msg[4] != kind {
		return errors.New("unexpected hello header")
	}
	if binary.BigEndian.Uint16(msg[5:7]) != lcVersion || binary.BigEndian.Uint16(msg[7:9]) != lcSuite {
		return errors.New("unsupported lc version or suite")
	}
	return nil
}

func serverNameDigest(serverName string) []byte {
	sum := sha256.Sum256([]byte("LC1 server name\x00" + serverName))
	return sum[:]
}

func finishedMessage(kind byte, tag []byte) []byte {
	return joinBytes(finishedMagic, []byte{kind}, tag)
}

// clientHandshake performs the client half of LC-1 over an already protected
// outer stream (HTTPS/HTTP2). Signatures bind both roles, both identities, the
// pinned server name, and both ephemeral public keys.
func clientHandshake(rw io.ReadWriteCloser, cfg ClientHandshakeConfig) (*Conn, error) {
	if cfg.InnerMLDSA != nil {
		return clientInnerMLDSAHandshake(rw, cfg)
	}
	if cfg.InnerHybridPQ {
		return clientInnerPQHandshake(rw, cfg)
	}
	if len(cfg.ServerPublic) != ed25519.PublicKeySize || len(cfg.ClientPrivate) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid client handshake keys")
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("client ephemeral key: %w", err)
	}
	nonce := make([]byte, 32)
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("client nonce: %w", err)
	}
	clientPub := cfg.ClientPrivate.Public().(ed25519.PublicKey)
	chUnsigned := make([]byte, 0, handshakeSize-64)
	chUnsigned = append(chUnsigned, helloMagic...)
	chUnsigned = append(chUnsigned, 1)
	chUnsigned = binary.BigEndian.AppendUint16(chUnsigned, lcVersion)
	chUnsigned = binary.BigEndian.AppendUint16(chUnsigned, lcSuite)
	chUnsigned = append(chUnsigned, nonce...)
	chUnsigned = append(chUnsigned, eph.PublicKey().Bytes()...)
	chUnsigned = append(chUnsigned, clientPub...)
	nameHash := serverNameDigest(cfg.ServerName)
	clientSig := ed25519.Sign(cfg.ClientPrivate, joinBytes([]byte("LC1 client signature\x00"), nameHash, chUnsigned))
	ch := joinBytes(chUnsigned, clientSig)
	if err = writeAll(rw, ch); err != nil {
		return nil, fmt.Errorf("send ClientHello: %w", err)
	}

	sh, err := readExact(rw, handshakeSize)
	if err != nil {
		return nil, fmt.Errorf("read ServerHello: %w", err)
	}
	if err = validateHello(sh, 2); err != nil {
		return nil, err
	}
	serverNonce := sh[9:41]
	serverEphBytes := sh[41:73]
	serverID := sh[73:105]
	serverSig := sh[105:169]
	if !hmac.Equal(serverID, cfg.ServerPublic) {
		return nil, errors.New("server identity does not match pinned key")
	}
	signed := joinBytes([]byte("LC1 server signature\x00"), nameHash, ch, sh[:105])
	if !ed25519.Verify(cfg.ServerPublic, signed, serverSig) {
		return nil, errors.New("invalid server signature")
	}
	serverEph, err := ecdh.X25519().NewPublicKey(serverEphBytes)
	if err != nil {
		return nil, fmt.Errorf("server ephemeral key: %w", err)
	}
	shared, err := eph.ECDH(serverEph)
	if err != nil {
		return nil, fmt.Errorf("client key agreement: %w", err)
	}
	transcript := sha256.Sum256(joinBytes(ch, sh))
	keys, err := deriveTrafficKeys(shared, transcript[:], nameHash)
	if err != nil {
		return nil, err
	}
	serverFinished, err := readExact(rw, finishedSize)
	if err != nil {
		return nil, fmt.Errorf("read server Finished: %w", err)
	}
	if !bytes.Equal(serverFinished[:5], append(append([]byte{}, finishedMagic...), 4)) ||
		!hmac.Equal(serverFinished[5:], keys.serverFin) {
		return nil, errors.New("server Finished verification failed")
	}
	if err = writeAll(rw, finishedMessage(3, keys.clientFin)); err != nil {
		return nil, fmt.Errorf("send client Finished: %w", err)
	}
	_ = serverNonce // retained in the transcript through the signed ServerHello
	return newConnWithShaping(rw, keys.clientAEAD, keys.serverAEAD, true, cfg.Shaping), nil
}

// serverHandshake performs the server half of LC-1. Invalid, replayed, or
// unexpected handshakes only terminate this already-authenticated h2 stream.
func serverHandshake(rw io.ReadWriteCloser, cfg ServerHandshakeConfig) (*Conn, error) {
	if cfg.InnerMLDSA != nil {
		return serverInnerMLDSAHandshake(rw, cfg)
	}
	if cfg.InnerHybridPQ {
		return serverInnerPQHandshake(rw, cfg)
	}
	if len(cfg.ServerPrivate) != ed25519.PrivateKeySize || len(cfg.AllowedClients) == 0 {
		return nil, errors.New("invalid server handshake configuration")
	}
	ch, err := readExact(rw, handshakeSize)
	if err != nil {
		return nil, fmt.Errorf("read ClientHello: %w", err)
	}
	if err = validateHello(ch, 1); err != nil {
		return nil, err
	}
	clientPub, ok := cfg.AllowedClients[string(ch[73:105])]
	if !ok {
		return nil, errors.New("unknown client identity")
	}
	nameHash := serverNameDigest(cfg.ServerName)
	clientSigned := joinBytes([]byte("LC1 client signature\x00"), nameHash, ch[:105])
	if !ed25519.Verify(clientPub, clientSigned, ch[105:169]) {
		return nil, errors.New("invalid client signature")
	}
	clientEph, err := ecdh.X25519().NewPublicKey(ch[41:73])
	if err != nil {
		return nil, fmt.Errorf("client ephemeral key: %w", err)
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("server ephemeral key: %w", err)
	}
	nonce := make([]byte, 32)
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("server nonce: %w", err)
	}
	serverPub := cfg.ServerPrivate.Public().(ed25519.PublicKey)
	shUnsigned := make([]byte, 0, handshakeSize-64)
	shUnsigned = append(shUnsigned, helloMagic...)
	shUnsigned = append(shUnsigned, 2)
	shUnsigned = binary.BigEndian.AppendUint16(shUnsigned, lcVersion)
	shUnsigned = binary.BigEndian.AppendUint16(shUnsigned, lcSuite)
	shUnsigned = append(shUnsigned, nonce...)
	shUnsigned = append(shUnsigned, eph.PublicKey().Bytes()...)
	shUnsigned = append(shUnsigned, serverPub...)
	serverSig := ed25519.Sign(cfg.ServerPrivate, joinBytes([]byte("LC1 server signature\x00"), nameHash, ch, shUnsigned))
	sh := joinBytes(shUnsigned, serverSig)
	shared, err := eph.ECDH(clientEph)
	if err != nil {
		return nil, fmt.Errorf("server key agreement: %w", err)
	}
	transcript := sha256.Sum256(joinBytes(ch, sh))
	keys, err := deriveTrafficKeys(shared, transcript[:], nameHash)
	if err != nil {
		return nil, err
	}
	if err = writeAll(rw, joinBytes(sh, finishedMessage(4, keys.serverFin))); err != nil {
		return nil, fmt.Errorf("send ServerHello and Finished: %w", err)
	}
	clientFinished, err := readExact(rw, finishedSize)
	if err != nil {
		return nil, fmt.Errorf("read client Finished: %w", err)
	}
	if !bytes.Equal(clientFinished[:5], append(append([]byte{}, finishedMagic...), 3)) ||
		!hmac.Equal(clientFinished[5:], keys.clientFin) {
		return nil, errors.New("client Finished verification failed")
	}
	conn := newConnWithShaping(rw, keys.serverAEAD, keys.clientAEAD, false, cfg.Shaping)
	conn.clientID = ClientID(clientPub)
	return conn, nil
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

func readExact(r io.Reader, n int) ([]byte, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}
