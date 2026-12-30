package lc

import (
	"crypto/subtle"
	"errors"
	"io"
	"net"
)

const (
	socksMethodNoAuth           = 0x00
	socksMethodUsernamePassword = 0x02
	socksMethodNoAcceptable     = 0xff
	socksAuthVersion            = 0x01
	socksAuthSuccess            = 0x00
	socksAuthFailure            = 0x01
)

// socks5Auth is an immutable private copy of optional local proxy
// credentials. These credentials authenticate only the local SOCKS5 endpoint;
// they are distinct from the relay's LC-1 client identity.
type socks5Auth struct {
	username []byte
	password []byte
}

// newSOCKS5Auth returns nil for the default unauthenticated listener. Both
// fields must be present together because RFC 1929 has no empty username or
// password encoding. Errors intentionally contain neither value.
func newSOCKS5Auth(username, password string) (*socks5Auth, error) {
	if username == "" && password == "" {
		return nil, nil
	}
	if username == "" || password == "" {
		return nil, errors.New("lc: lc_socks_username and lc_socks_password must both be non-empty")
	}
	if len(username) > 255 || len(password) > 255 {
		return nil, errors.New("lc: local SOCKS5 username and password must each be at most 255 bytes")
	}
	return &socks5Auth{username: []byte(username), password: []byte(password)}, nil
}

func (a *socks5Auth) accepts(username, password []byte) bool {
	if a == nil {
		return false
	}
	userOK := subtle.ConstantTimeCompare(username, a.username)
	passwordOK := subtle.ConstantTimeCompare(password, a.password)
	return userOK&passwordOK == 1
}

// negotiateSOCKS5 performs method selection and, when configured, the RFC 1929
// username/password exchange. With no configured credential it retains the
// original NO AUTHENTICATION REQUIRED behavior. With a credential it requires
// method 0x02 even if the client also offers no-authentication.
func negotiateSOCKS5(conn net.Conn, auth *socks5Auth) bool {
	var greeting [2]byte
	if _, err := io.ReadFull(conn, greeting[:]); err != nil || greeting[0] != socksVersion {
		return false
	}
	methods := make([]byte, int(greeting[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return false
	}
	method := byte(socksMethodNoAuth)
	if auth != nil {
		method = socksMethodUsernamePassword
	}
	offered := false
	for _, candidate := range methods {
		if candidate == method {
			offered = true
			break
		}
	}
	if !offered {
		_, _ = conn.Write([]byte{socksVersion, socksMethodNoAcceptable})
		return false
	}
	if _, err := conn.Write([]byte{socksVersion, method}); err != nil {
		return false
	}
	if auth == nil {
		return true
	}
	return authenticateSOCKS5UserPass(conn, auth)
}

// authenticateSOCKS5UserPass implements the RFC 1929 client request and
// reply. Lengths are read as single octets, so no untrusted allocation can
// exceed 255 bytes. The caller closes conn on every false return.
func authenticateSOCKS5UserPass(conn net.Conn, auth *socks5Auth) bool {
	reject := func() bool {
		_, _ = conn.Write([]byte{socksAuthVersion, socksAuthFailure})
		return false
	}
	var head [2]byte
	if _, err := io.ReadFull(conn, head[:]); err != nil {
		return false
	}
	if head[0] != socksAuthVersion || head[1] == 0 {
		return reject()
	}
	username := make([]byte, int(head[1]))
	if _, err := io.ReadFull(conn, username); err != nil {
		return false
	}
	var passwordLength [1]byte
	if _, err := io.ReadFull(conn, passwordLength[:]); err != nil {
		return false
	}
	if passwordLength[0] == 0 {
		return reject()
	}
	password := make([]byte, int(passwordLength[0]))
	if _, err := io.ReadFull(conn, password); err != nil {
		return false
	}
	if !auth.accepts(username, password) {
		return reject()
	}
	_, err := conn.Write([]byte{socksAuthVersion, socksAuthSuccess})
	return err == nil
}
