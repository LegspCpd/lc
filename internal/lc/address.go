package lc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strconv"
)

// encodeTarget uses the SOCKS5 address encoding for host:port targets. The
// same compact form is reused in OPEN and UDP frames.
func encodeTarget(target string) ([]byte, error) {
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return nil, fmt.Errorf("lc: invalid target %q: %w", target, err)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return nil, fmt.Errorf("lc: invalid target port %q", portText)
	}
	if host == "" {
		return nil, errors.New("lc: empty target host")
	}
	out := make([]byte, 0, 1+1+len(host)+2)
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			out = append(out, 1)
			out = append(out, v4...)
		} else {
			out = append(out, 4)
			out = append(out, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return nil, errors.New("lc: domain name exceeds 255 bytes")
		}
		out = append(out, 3, byte(len(host)))
		out = append(out, host...)
	}
	out = binary.BigEndian.AppendUint16(out, uint16(port))
	return out, nil
}

// decodeTarget parses one SOCKS5-style address from the start of b and returns
// the canonical host:port plus the number of bytes consumed.
func decodeTarget(b []byte) (string, int, error) {
	if len(b) < 1 {
		return "", 0, errors.New("lc: truncated address")
	}
	var host string
	var n int
	switch b[0] {
	case 1:
		if len(b) < 7 {
			return "", 0, errors.New("lc: truncated IPv4 address")
		}
		host = net.IP(b[1:5]).String()
		n = 7
	case 4:
		if len(b) < 19 {
			return "", 0, errors.New("lc: truncated IPv6 address")
		}
		host = net.IP(b[1:17]).String()
		n = 19
	case 3:
		if len(b) < 2 {
			return "", 0, errors.New("lc: truncated domain length")
		}
		length := int(b[1])
		if length == 0 || len(b) < 2+length+2 {
			return "", 0, errors.New("lc: truncated domain address")
		}
		host = string(b[2 : 2+length])
		n = 2 + length + 2
	default:
		return "", 0, fmt.Errorf("lc: unknown address type %d", b[0])
	}
	port := binary.BigEndian.Uint16(b[n-2 : n])
	if port == 0 {
		return "", 0, errors.New("lc: zero destination port")
	}
	return net.JoinHostPort(host, strconv.Itoa(int(port))), n, nil
}
