package lc

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

// This file is an experimental, opt-in LC-1 inner handshake. It combines the
// existing ephemeral X25519 exchange with an ephemeral ML-KEM-768 encapsulation
// from Go's standard library. Authentication remains Ed25519. The proprietary
// transcript layout and key labels below are lc-specific and have not been
// independently audited; they are not an implementation of TLS, MLS, or Noise.
//
// Classic LC-1 remains the default and its bytes are unchanged. An enabled peer
// sends and accepts only the hybrid hello. In particular, there is no trial of
// the other handshake and no downgrade on a mismatch.
const (
	innerPQVersion             = uint16(2)
	innerPQSuite               = uint16(2)
	innerPQHeaderSize          = 9
	innerPQClientHelloUnsigned = innerPQHeaderSize + 32 + 32 + mlkem.EncapsulationKeySize768 + 32
	innerPQClientHelloSize     = innerPQClientHelloUnsigned + ed25519.SignatureSize
	innerPQServerHelloUnsigned = innerPQHeaderSize + 32 + 32 + mlkem.CiphertextSize768 + 32
	innerPQServerHelloSize     = innerPQServerHelloUnsigned + ed25519.SignatureSize
	innerPQSharedSecretSize    = 32 + mlkem.SharedKeySize
)

var (
	innerPQHelloMagic    = []byte("LCQH")
	innerPQFinishedMagic = []byte("LCQF")
)

func validateInnerPQHello(msg []byte, kind byte) error {
	if len(msg) < innerPQHeaderSize {
		return errors.New("hybrid hello header is too short")
	}
	if !bytes.Equal(msg[:4], innerPQHelloMagic) {
		return errors.New("incompatible inner handshake: hybrid LC-1 hello required")
	}
	if msg[4] != kind {
		return errors.New("unexpected hybrid hello type")
	}
	if binary.BigEndian.Uint16(msg[5:7]) != innerPQVersion || binary.BigEndian.Uint16(msg[7:9]) != innerPQSuite {
		return errors.New("unsupported hybrid LC-1 version or suite")
	}
	return nil
}

func innerPQFinished(kind byte, tag []byte) []byte {
	return joinBytes(innerPQFinishedMagic, []byte{kind}, tag)
}

// deriveInnerPQTrafficKeys uses the concatenation of the X25519 and ML-KEM
// shared secrets as HKDF input keying material, with the SHA-512 transcript
// and pinned server name as salt input. Distinct magic, version, signature
// labels, and HKDF labels keep this experiment separate from classic LC-1.
func deriveInnerPQTrafficKeys(shared, transcriptHash, serverNameHash []byte) (trafficKeys, error) {
	var out trafficKeys
	if len(shared) != innerPQSharedSecretSize {
		return out, errors.New("invalid hybrid shared secret size")
	}
	salt := sha256.Sum256(joinBytes(transcriptHash, serverNameHash))
	prk := hkdfExtract(salt[:], shared)
	rawClient := hkdfExpand(prk, []byte("LC1 hybrid c2s aes-256-gcm key"), 32)
	rawServer := hkdfExpand(prk, []byte("LC1 hybrid s2c aes-256-gcm key"), 32)
	var err error
	if out.clientAEAD, err = makeAEAD(rawClient); err != nil {
		return out, err
	}
	if out.serverAEAD, err = makeAEAD(rawServer); err != nil {
		return out, err
	}
	clientFinKey := hkdfExpand(prk, []byte("LC1 hybrid client finished"), 32)
	serverFinKey := hkdfExpand(prk, []byte("LC1 hybrid server finished"), 32)
	out.clientFin = hmacSHA256(clientFinKey, transcriptHash)
	out.serverFin = hmacSHA256(serverFinKey, transcriptHash)
	return out, nil
}

func clientInnerPQHandshake(rw io.ReadWriteCloser, cfg ClientHandshakeConfig) (*Conn, error) {
	if len(cfg.ServerPublic) != ed25519.PublicKeySize || len(cfg.ClientPrivate) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid client handshake keys")
	}
	xeph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("client hybrid X25519 key: %w", err)
	}
	decapsulationKey, err := mlkem.GenerateKey768()
	if err != nil {
		return nil, fmt.Errorf("client ML-KEM-768 key: %w", err)
	}
	nonce := make([]byte, 32)
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("client hybrid nonce: %w", err)
	}
	clientPub := cfg.ClientPrivate.Public().(ed25519.PublicKey)
	chUnsigned := make([]byte, 0, innerPQClientHelloUnsigned)
	chUnsigned = append(chUnsigned, innerPQHelloMagic...)
	chUnsigned = append(chUnsigned, 1)
	chUnsigned = binary.BigEndian.AppendUint16(chUnsigned, innerPQVersion)
	chUnsigned = binary.BigEndian.AppendUint16(chUnsigned, innerPQSuite)
	chUnsigned = append(chUnsigned, nonce...)
	chUnsigned = append(chUnsigned, xeph.PublicKey().Bytes()...)
	chUnsigned = append(chUnsigned, decapsulationKey.EncapsulationKey().Bytes()...)
	chUnsigned = append(chUnsigned, clientPub...)
	nameHash := serverNameDigest(cfg.ServerName)
	clientSig := ed25519.Sign(cfg.ClientPrivate, joinBytes([]byte("LC1 hybrid client signature\x00"), nameHash, chUnsigned))
	ch := joinBytes(chUnsigned, clientSig)
	if err = writeAll(rw, ch); err != nil {
		return nil, fmt.Errorf("send hybrid ClientHello: %w", err)
	}

	sh, err := readExact(rw, innerPQServerHelloSize)
	if err != nil {
		return nil, fmt.Errorf("read hybrid ServerHello: %w", err)
	}
	if err = validateInnerPQHello(sh, 2); err != nil {
		return nil, err
	}
	serverNonce := sh[9:41]
	serverX25519Bytes := sh[41:73]
	ciphertext := sh[73:1161]
	serverID := sh[1161:1193]
	serverSig := sh[1193:1257]
	if !hmac.Equal(serverID, cfg.ServerPublic) {
		return nil, errors.New("hybrid server identity does not match pinned key")
	}
	signed := joinBytes([]byte("LC1 hybrid server signature\x00"), nameHash, ch, sh[:innerPQServerHelloUnsigned])
	if !ed25519.Verify(cfg.ServerPublic, signed, serverSig) {
		return nil, errors.New("invalid hybrid server signature")
	}
	serverX25519, err := ecdh.X25519().NewPublicKey(serverX25519Bytes)
	if err != nil {
		return nil, fmt.Errorf("server hybrid X25519 key: %w", err)
	}
	xShared, err := xeph.ECDH(serverX25519)
	if err != nil {
		return nil, fmt.Errorf("client hybrid X25519 agreement: %w", err)
	}
	mlkemShared, err := decapsulationKey.Decapsulate(ciphertext)
	if err != nil {
		return nil, fmt.Errorf("client ML-KEM-768 decapsulation: %w", err)
	}
	shared := joinBytes(xShared, mlkemShared)
	transcript := sha512.Sum512(joinBytes(ch, sh))
	keys, err := deriveInnerPQTrafficKeys(shared, transcript[:], nameHash)
	if err != nil {
		return nil, err
	}
	serverFinished, err := readExact(rw, finishedSize)
	if err != nil {
		return nil, fmt.Errorf("read hybrid server Finished: %w", err)
	}
	if !bytes.Equal(serverFinished[:5], innerPQFinished(4, nil)) ||
		!hmac.Equal(serverFinished[5:], keys.serverFin) {
		return nil, errors.New("hybrid server Finished verification failed")
	}
	if err = writeAll(rw, innerPQFinished(3, keys.clientFin)); err != nil {
		return nil, fmt.Errorf("send hybrid client Finished: %w", err)
	}
	_ = serverNonce // retained in the signed ServerHello and transcript
	return newConnWithShaping(rw, keys.clientAEAD, keys.serverAEAD, true, cfg.Shaping), nil
}

func serverInnerPQHandshake(rw io.ReadWriteCloser, cfg ServerHandshakeConfig) (*Conn, error) {
	if len(cfg.ServerPrivate) != ed25519.PrivateKeySize || len(cfg.AllowedClients) == 0 {
		return nil, errors.New("invalid server handshake configuration")
	}
	// Read and reject the fixed header before requesting the large ML-KEM
	// fields. An enabled server therefore rejects a classic hello immediately
	// instead of waiting for bytes that a classic client will never send.
	ch := make([]byte, innerPQClientHelloSize)
	if _, err := io.ReadFull(rw, ch[:innerPQHeaderSize]); err != nil {
		return nil, fmt.Errorf("read hybrid ClientHello header: %w", err)
	}
	if err := validateInnerPQHello(ch[:innerPQHeaderSize], 1); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rw, ch[innerPQHeaderSize:]); err != nil {
		return nil, fmt.Errorf("read hybrid ClientHello: %w", err)
	}
	clientID := ch[1257:1289]
	clientPub, ok := cfg.AllowedClients[string(clientID)]
	if !ok {
		return nil, errors.New("unknown client identity")
	}
	nameHash := serverNameDigest(cfg.ServerName)
	clientSigned := joinBytes([]byte("LC1 hybrid client signature\x00"), nameHash, ch[:innerPQClientHelloUnsigned])
	if !ed25519.Verify(clientPub, clientSigned, ch[innerPQClientHelloUnsigned:]) {
		return nil, errors.New("invalid hybrid client signature")
	}
	clientX25519, err := ecdh.X25519().NewPublicKey(ch[41:73])
	if err != nil {
		return nil, fmt.Errorf("client hybrid X25519 key: %w", err)
	}
	clientMLKEM, err := mlkem.NewEncapsulationKey768(ch[73:1257])
	if err != nil {
		return nil, fmt.Errorf("client ML-KEM-768 key: %w", err)
	}
	xeph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("server hybrid X25519 key: %w", err)
	}
	mlkemShared, ciphertext := clientMLKEM.Encapsulate()
	nonce := make([]byte, 32)
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("server hybrid nonce: %w", err)
	}
	serverPub := cfg.ServerPrivate.Public().(ed25519.PublicKey)
	shUnsigned := make([]byte, 0, innerPQServerHelloUnsigned)
	shUnsigned = append(shUnsigned, innerPQHelloMagic...)
	shUnsigned = append(shUnsigned, 2)
	shUnsigned = binary.BigEndian.AppendUint16(shUnsigned, innerPQVersion)
	shUnsigned = binary.BigEndian.AppendUint16(shUnsigned, innerPQSuite)
	shUnsigned = append(shUnsigned, nonce...)
	shUnsigned = append(shUnsigned, xeph.PublicKey().Bytes()...)
	shUnsigned = append(shUnsigned, ciphertext...)
	shUnsigned = append(shUnsigned, serverPub...)
	serverSig := ed25519.Sign(cfg.ServerPrivate, joinBytes([]byte("LC1 hybrid server signature\x00"), nameHash, ch, shUnsigned))
	sh := joinBytes(shUnsigned, serverSig)
	xShared, err := xeph.ECDH(clientX25519)
	if err != nil {
		return nil, fmt.Errorf("server hybrid X25519 agreement: %w", err)
	}
	shared := joinBytes(xShared, mlkemShared)
	transcript := sha512.Sum512(joinBytes(ch, sh))
	keys, err := deriveInnerPQTrafficKeys(shared, transcript[:], nameHash)
	if err != nil {
		return nil, err
	}
	if err = writeAll(rw, joinBytes(sh, innerPQFinished(4, keys.serverFin))); err != nil {
		return nil, fmt.Errorf("send hybrid ServerHello and Finished: %w", err)
	}
	clientFinished, err := readExact(rw, finishedSize)
	if err != nil {
		return nil, fmt.Errorf("read hybrid client Finished: %w", err)
	}
	if !bytes.Equal(clientFinished[:5], innerPQFinished(3, nil)) ||
		!hmac.Equal(clientFinished[5:], keys.clientFin) {
		return nil, errors.New("hybrid client Finished verification failed")
	}
	conn := newConnWithShaping(rw, keys.serverAEAD, keys.clientAEAD, false, cfg.Shaping)
	conn.clientID = ClientID(clientPub)
	return conn, nil
}
