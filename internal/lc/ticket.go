package lc

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	ticketPrefix = "LC1 "
	ticketLabel  = "LC1 outer ticket\x00"
)

type parsedTicket struct {
	clientID string
	issued   int64
	nonce    []byte
	sig      []byte
}

func ticketMessage(serverName string, issued int64, nonce []byte) []byte {
	name := sha256.Sum256([]byte(serverName))
	out := make([]byte, 0, len(ticketLabel)+len(name)+8+len(nonce))
	out = append(out, ticketLabel...)
	out = append(out, name[:]...)
	out = binary.BigEndian.AppendUint64(out, uint64(issued))
	out = append(out, nonce...)
	return out
}

// makeTicket creates a short-lived outer authentication header. It proves
// possession of the client key without sending that key or a reusable password.
func makeTicket(priv ed25519.PrivateKey, clientID, serverName string, now time.Time) (string, error) {
	if len(priv) != ed25519.PrivateKeySize || clientID == "" {
		return "", errors.New("lc: invalid ticket identity")
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	issued := now.Unix()
	sig := ed25519.Sign(priv, ticketMessage(serverName, issued, nonce))
	token := clientID + "." + strconv.FormatInt(issued, 10) + "." +
		base64.RawURLEncoding.EncodeToString(nonce) + "." +
		base64.RawURLEncoding.EncodeToString(sig)
	return ticketPrefix + token, nil
}

func parseTicketHeader(header string) (parsedTicket, error) {
	var t parsedTicket
	header = strings.TrimSpace(header)
	if len(header) >= 7 && strings.EqualFold(header[:7], "bearer ") {
		header = strings.TrimSpace(header[7:])
	}
	if !strings.HasPrefix(header, ticketPrefix) {
		return t, errors.New("lc: missing ticket prefix")
	}
	parts := strings.Split(strings.TrimPrefix(header, ticketPrefix), ".")
	if len(parts) != 4 {
		return t, errors.New("lc: malformed ticket")
	}
	rawID, err := hex.DecodeString(parts[0])
	if err != nil || len(rawID) != 16 {
		return t, errors.New("lc: malformed ticket id")
	}
	issued, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return t, errors.New("lc: malformed ticket time")
	}
	nonce, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(nonce) != 16 {
		return t, errors.New("lc: malformed ticket nonce")
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(parts[3])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return t, errors.New("lc: malformed ticket signature")
	}
	t.clientID = strings.ToLower(hex.EncodeToString(rawID))
	t.issued = issued
	t.nonce = nonce
	t.sig = sig
	return t, nil
}

// looksLikeTicket is used by the cover proxy to avoid forwarding a credential
// that was meant for lc, whether it used the legacy raw form or Bearer form.
func looksLikeTicket(header string) bool {
	header = strings.TrimSpace(header)
	if len(header) >= 7 && strings.EqualFold(header[:7], "bearer ") {
		header = strings.TrimSpace(header[7:])
	}
	return strings.HasPrefix(header, ticketPrefix)
}

func verifyTicketSignature(t parsedTicket, pub ed25519.PublicKey, serverName string) error {
	if !ed25519.Verify(pub, ticketMessage(serverName, t.issued, t.nonce), t.sig) {
		return fmt.Errorf("lc: invalid ticket signature")
	}
	return nil
}
