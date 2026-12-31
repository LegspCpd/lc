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

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
)

// This is a separate experimental inner handshake, enabled only when both
// endpoints explicitly select the hybrid KEX and configure independent
// ML-DSA-65 material. It keeps the ephemeral X25519 + ML-KEM-768 exchange and
// record protection of inner_pq.go, but adds ML-DSA-65 to every identity
// signature. It is an lc-specific composition, not TLS, a standardized
// post-quantum authentication suite, or a claim of audit or downgrade safety.
// No fallback is attempted when either side expects a different hello.
const (
	innerMLDSAVersion             = uint16(3)
	innerMLDSASuite               = uint16(3)
	innerMLDSAHeaderSize          = 9
	innerMLDSAClientHelloUnsigned = innerMLDSAHeaderSize + 32 + 32 + mlkem.EncapsulationKeySize768 + ed25519.PublicKeySize
	innerMLDSAClientEdSigOffset   = innerMLDSAClientHelloUnsigned
	innerMLDSAClientPQSigOffset   = innerMLDSAClientEdSigOffset + ed25519.SignatureSize
	innerMLDSAClientHelloSize     = innerMLDSAClientPQSigOffset + mldsa65.SignatureSize
	innerMLDSAServerHelloUnsigned = innerMLDSAHeaderSize + 32 + 32 + mlkem.CiphertextSize768 + ed25519.PublicKeySize
	innerMLDSAServerEdSigOffset   = innerMLDSAServerHelloUnsigned
	innerMLDSAServerPQSigOffset   = innerMLDSAServerEdSigOffset + ed25519.SignatureSize
	innerMLDSAServerHelloSize     = innerMLDSAServerPQSigOffset + mldsa65.SignatureSize
	innerMLDSASharedSecretSize    = 32 + mlkem.SharedKeySize
)

var (
	innerMLDSAHelloMagic    = []byte("LCMH")
	innerMLDSAFinishedMagic = []byte("LCMF")
)

func validateInnerMLDSAHello(msg []byte, kind byte) error {
	if len(msg) < innerMLDSAHeaderSize {
		return errors.New("ML-DSA hybrid hello header is too short")
	}
	if !bytes.Equal(msg[:4], innerMLDSAHelloMagic) {
		return errors.New("incompatible inner handshake: ML-DSA-65 hybrid LC-1 hello required")
	}
	if msg[4] != kind {
		return errors.New("unexpected ML-DSA hybrid hello type")
	}
	if binary.BigEndian.Uint16(msg[5:7]) != innerMLDSAVersion || binary.BigEndian.Uint16(msg[7:9]) != innerMLDSASuite {
		return errors.New("unsupported ML-DSA hybrid LC-1 version or suite")
	}
	return nil
}

func innerMLDSAFinished(kind byte, tag []byte) []byte {
	return joinBytes(innerMLDSAFinishedMagic, []byte{kind}, tag)
}

func innerMLDSAClientEdMessage(nameHash, unsigned []byte) []byte {
	return joinBytes([]byte("LC1 hybrid-mldsa client Ed25519 signature\x00"), nameHash, unsigned)
}

func innerMLDSAClientPQMessage(nameHash, unsigned []byte) []byte {
	return joinBytes([]byte("LC1 hybrid-mldsa client ML-DSA-65 signature\x00"), nameHash, unsigned)
}

func innerMLDSAServerEdMessage(nameHash, ch, unsigned []byte) []byte {
	return joinBytes([]byte("LC1 hybrid-mldsa server Ed25519 signature\x00"), nameHash, ch, unsigned)
}

func innerMLDSAServerPQMessage(nameHash, ch, unsigned []byte) []byte {
	return joinBytes([]byte("LC1 hybrid-mldsa server ML-DSA-65 signature\x00"), nameHash, ch, unsigned)
}

func signInnerMLDSA(key *mldsa65.PrivateKey, message []byte) ([]byte, error) {
	signature := make([]byte, mldsa65.SignatureSize)
	if err := mldsa65.SignTo(key, message, nil, true, signature); err != nil {
		return nil, err
	}
	return signature, nil
}

// deriveInnerMLDSATrafficKeys keeps the hybrid shared secrets and transcript
// construction, but uses distinct labels for this hybrid-signature suite.
func deriveInnerMLDSATrafficKeys(shared, transcriptHash, serverNameHash []byte) (trafficKeys, error) {
	var out trafficKeys
	if len(shared) != innerMLDSASharedSecretSize {
		return out, errors.New("invalid ML-DSA hybrid shared secret size")
	}
	salt := sha256.Sum256(joinBytes(transcriptHash, serverNameHash))
	prk := hkdfExtract(salt[:], shared)
	rawClient := hkdfExpand(prk, []byte("LC1 hybrid-mldsa c2s aes-256-gcm key"), 32)
	rawServer := hkdfExpand(prk, []byte("LC1 hybrid-mldsa s2c aes-256-gcm key"), 32)
	var err error
	if out.clientAEAD, err = makeAEAD(rawClient); err != nil {
		return out, err
	}
	if out.serverAEAD, err = makeAEAD(rawServer); err != nil {
		return out, err
	}
	clientFinKey := hkdfExpand(prk, []byte("LC1 hybrid-mldsa client finished"), 32)
	serverFinKey := hkdfExpand(prk, []byte("LC1 hybrid-mldsa server finished"), 32)
	out.clientFin = hmacSHA256(clientFinKey, transcriptHash)
	out.serverFin = hmacSHA256(serverFinKey, transcriptHash)
	return out, nil
}

func clientInnerMLDSAHandshake(rw io.ReadWriteCloser, cfg ClientHandshakeConfig) (*Conn, error) {
	if len(cfg.ServerPublic) != ed25519.PublicKeySize || len(cfg.ClientPrivate) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid client handshake keys")
	}
	if cfg.InnerMLDSA == nil || cfg.InnerMLDSA.private == nil || cfg.InnerMLDSA.serverPublic == nil {
		return nil, errors.New("invalid ML-DSA-65 authentication configuration")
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
	chUnsigned := make([]byte, 0, innerMLDSAClientHelloUnsigned)
	chUnsigned = append(chUnsigned, innerMLDSAHelloMagic...)
	chUnsigned = append(chUnsigned, 1)
	chUnsigned = binary.BigEndian.AppendUint16(chUnsigned, innerMLDSAVersion)
	chUnsigned = binary.BigEndian.AppendUint16(chUnsigned, innerMLDSASuite)
	chUnsigned = append(chUnsigned, nonce...)
	chUnsigned = append(chUnsigned, xeph.PublicKey().Bytes()...)
	chUnsigned = append(chUnsigned, decapsulationKey.EncapsulationKey().Bytes()...)
	chUnsigned = append(chUnsigned, clientPub...)
	if len(chUnsigned) != innerMLDSAClientHelloUnsigned {
		return nil, errors.New("internal ML-DSA hybrid ClientHello layout error")
	}
	nameHash := serverNameDigest(cfg.ServerName)
	clientEdSig := ed25519.Sign(cfg.ClientPrivate, innerMLDSAClientEdMessage(nameHash, chUnsigned))
	clientPQSig, err := signInnerMLDSA(cfg.InnerMLDSA.private, innerMLDSAClientPQMessage(nameHash, chUnsigned))
	if err != nil {
		return nil, fmt.Errorf("client ML-DSA-65 signature: %w", err)
	}
	ch := joinBytes(chUnsigned, clientEdSig, clientPQSig)
	if len(ch) != innerMLDSAClientHelloSize {
		return nil, errors.New("internal ML-DSA hybrid ClientHello size error")
	}
	if err = writeAll(rw, ch); err != nil {
		return nil, fmt.Errorf("send hybrid ML-DSA ClientHello: %w", err)
	}

	sh, err := readExact(rw, innerMLDSAServerHelloSize)
	if err != nil {
		return nil, fmt.Errorf("read hybrid ML-DSA ServerHello: %w", err)
	}
	if err = validateInnerMLDSAHello(sh, 2); err != nil {
		return nil, err
	}
	serverX25519Bytes := sh[41:73]
	ciphertext := sh[73:1161]
	serverID := sh[1161:1193]
	serverEdSig := sh[innerMLDSAServerEdSigOffset : innerMLDSAServerEdSigOffset+ed25519.SignatureSize]
	serverPQSig := sh[innerMLDSAServerPQSigOffset:]
	serverUnsigned := sh[:innerMLDSAServerHelloUnsigned]
	if !hmac.Equal(serverID, cfg.ServerPublic) {
		return nil, errors.New("hybrid ML-DSA server identity does not match pinned Ed25519 key")
	}
	if !ed25519.Verify(cfg.ServerPublic, innerMLDSAServerEdMessage(nameHash, ch, serverUnsigned), serverEdSig) {
		return nil, errors.New("invalid hybrid ML-DSA server Ed25519 signature")
	}
	if !mldsa65.Verify(cfg.InnerMLDSA.serverPublic, innerMLDSAServerPQMessage(nameHash, ch, serverUnsigned), nil, serverPQSig) {
		return nil, errors.New("invalid hybrid ML-DSA-65 server signature")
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
	keys, err := deriveInnerMLDSATrafficKeys(shared, transcript[:], nameHash)
	if err != nil {
		return nil, err
	}
	serverFinished, err := readExact(rw, finishedSize)
	if err != nil {
		return nil, fmt.Errorf("read hybrid ML-DSA server Finished: %w", err)
	}
	if !bytes.Equal(serverFinished[:5], innerMLDSAFinished(4, nil)) ||
		!hmac.Equal(serverFinished[5:], keys.serverFin) {
		return nil, errors.New("hybrid ML-DSA server Finished verification failed")
	}
	if err = writeAll(rw, innerMLDSAFinished(3, keys.clientFin)); err != nil {
		return nil, fmt.Errorf("send hybrid ML-DSA client Finished: %w", err)
	}
	return newConnWithShaping(rw, keys.clientAEAD, keys.serverAEAD, true, cfg.Shaping), nil
}

func serverInnerMLDSAHandshake(rw io.ReadWriteCloser, cfg ServerHandshakeConfig) (*Conn, error) {
	if len(cfg.ServerPrivate) != ed25519.PrivateKeySize || len(cfg.AllowedClients) == 0 {
		return nil, errors.New("invalid server handshake configuration")
	}
	if cfg.InnerMLDSA == nil || cfg.InnerMLDSA.private == nil || len(cfg.InnerMLDSA.allowed) == 0 {
		return nil, errors.New("invalid server ML-DSA-65 authentication configuration")
	}
	// Reject an old or differently negotiated hello from its fixed header,
	// without waiting for large signature fields the peer will never send.
	ch := make([]byte, innerMLDSAClientHelloSize)
	if _, err := io.ReadFull(rw, ch[:innerMLDSAHeaderSize]); err != nil {
		return nil, fmt.Errorf("read hybrid ML-DSA ClientHello header: %w", err)
	}
	if err := validateInnerMLDSAHello(ch[:innerMLDSAHeaderSize], 1); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(rw, ch[innerMLDSAHeaderSize:]); err != nil {
		return nil, fmt.Errorf("read hybrid ML-DSA ClientHello: %w", err)
	}
	clientID := ch[1257:1289]
	clientPub, ok := cfg.AllowedClients[string(clientID)]
	if !ok {
		return nil, errors.New("unknown client identity")
	}
	clientMLDSAPub, ok := cfg.InnerMLDSA.allowed[string(clientPub)]
	if !ok || clientMLDSAPub == nil {
		return nil, errors.New("client has no pinned ML-DSA-65 public key")
	}
	nameHash := serverNameDigest(cfg.ServerName)
	clientUnsigned := ch[:innerMLDSAClientHelloUnsigned]
	clientEdSig := ch[innerMLDSAClientEdSigOffset : innerMLDSAClientEdSigOffset+ed25519.SignatureSize]
	clientPQSig := ch[innerMLDSAClientPQSigOffset:]
	if !ed25519.Verify(clientPub, innerMLDSAClientEdMessage(nameHash, clientUnsigned), clientEdSig) {
		return nil, errors.New("invalid hybrid ML-DSA client Ed25519 signature")
	}
	if !mldsa65.Verify(clientMLDSAPub, innerMLDSAClientPQMessage(nameHash, clientUnsigned), nil, clientPQSig) {
		return nil, errors.New("invalid hybrid ML-DSA-65 client signature")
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
	shUnsigned := make([]byte, 0, innerMLDSAServerHelloUnsigned)
	shUnsigned = append(shUnsigned, innerMLDSAHelloMagic...)
	shUnsigned = append(shUnsigned, 2)
	shUnsigned = binary.BigEndian.AppendUint16(shUnsigned, innerMLDSAVersion)
	shUnsigned = binary.BigEndian.AppendUint16(shUnsigned, innerMLDSASuite)
	shUnsigned = append(shUnsigned, nonce...)
	shUnsigned = append(shUnsigned, xeph.PublicKey().Bytes()...)
	shUnsigned = append(shUnsigned, ciphertext...)
	shUnsigned = append(shUnsigned, serverPub...)
	if len(shUnsigned) != innerMLDSAServerHelloUnsigned {
		return nil, errors.New("internal ML-DSA hybrid ServerHello layout error")
	}
	serverEdSig := ed25519.Sign(cfg.ServerPrivate, innerMLDSAServerEdMessage(nameHash, ch, shUnsigned))
	serverPQSig, err := signInnerMLDSA(cfg.InnerMLDSA.private, innerMLDSAServerPQMessage(nameHash, ch, shUnsigned))
	if err != nil {
		return nil, fmt.Errorf("server ML-DSA-65 signature: %w", err)
	}
	sh := joinBytes(shUnsigned, serverEdSig, serverPQSig)
	if len(sh) != innerMLDSAServerHelloSize {
		return nil, errors.New("internal ML-DSA hybrid ServerHello size error")
	}
	xShared, err := xeph.ECDH(clientX25519)
	if err != nil {
		return nil, fmt.Errorf("server hybrid X25519 agreement: %w", err)
	}
	shared := joinBytes(xShared, mlkemShared)
	transcript := sha512.Sum512(joinBytes(ch, sh))
	keys, err := deriveInnerMLDSATrafficKeys(shared, transcript[:], nameHash)
	if err != nil {
		return nil, err
	}
	if err = writeAll(rw, joinBytes(sh, innerMLDSAFinished(4, keys.serverFin))); err != nil {
		return nil, fmt.Errorf("send hybrid ML-DSA ServerHello and Finished: %w", err)
	}
	clientFinished, err := readExact(rw, finishedSize)
	if err != nil {
		return nil, fmt.Errorf("read hybrid ML-DSA client Finished: %w", err)
	}
	if !bytes.Equal(clientFinished[:5], innerMLDSAFinished(3, nil)) ||
		!hmac.Equal(clientFinished[5:], keys.clientFin) {
		return nil, errors.New("hybrid ML-DSA client Finished verification failed")
	}
	conn := newConnWithShaping(rw, keys.serverAEAD, keys.clientAEAD, false, cfg.Shaping)
	conn.clientID = ClientID(clientPub)
	return conn, nil
}
