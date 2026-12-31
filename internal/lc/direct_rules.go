package lc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxDirectTargetRules    = 64
	maxDirectTargetRuleSize = 512
	directDialTimeout       = 20 * time.Second
)

type directRuleKind uint8

const (
	directDomainExact directRuleKind = iota
	directDomainSuffix
	directAddressExact
	directAddressPrefix
)

// directTargetRule is a deliberately small, locally evaluated allowlist. It
// never resolves a domain to decide whether a CIDR rule applies.
type directTargetRule struct {
	kind    directRuleKind
	domain  string
	address netip.Addr
	prefix  netip.Prefix
	port    uint16
	anyPort bool
}

// canonicalDirectDomain accepts lowercase ASCII DNS names after case folding.
// At least one label is allowed; trailing root dot is stripped.
func canonicalDirectDomain(raw string) (string, error) {
	raw = strings.TrimSuffix(raw, ".")
	if raw == "" || len(raw) > 253 {
		return "", errors.New("domain must contain 1..253 bytes")
	}
	var out strings.Builder
	out.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		switch {
		case b >= 'A' && b <= 'Z':
			out.WriteByte(b + ('a' - 'A'))
		case (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '-' || b == '.':
			out.WriteByte(b)
		default:
			return "", errors.New("domain must use ASCII letters, digits, hyphens and dots")
		}
	}
	domain := out.String()
	for _, label := range strings.Split(domain, ".") {
		if len(label) == 0 || len(label) > 63 {
			return "", errors.New("domain labels must contain 1..63 bytes")
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return "", errors.New("domain labels cannot start or end with a hyphen")
		}
	}
	return domain, nil
}

func parseDirectTargetRule(entry string) (directTargetRule, error) {
	var rule directTargetRule
	if len(entry) == 0 || len(entry) > maxDirectTargetRuleSize {
		return rule, fmt.Errorf("rule must contain 1..%d bytes", maxDirectTargetRuleSize)
	}
	if strings.TrimSpace(entry) != entry || strings.ContainsAny(entry, " \t\r\n") {
		return rule, errors.New("rule cannot contain whitespace")
	}
	separator := strings.LastIndexByte(entry, ':')
	if separator <= 0 || separator == len(entry)-1 {
		return rule, errors.New("rule must have selector:port form")
	}
	selector, portText := entry[:separator], entry[separator+1:]
	if portText == "*" {
		rule.anyPort = true
	} else {
		for i := 0; i < len(portText); i++ {
			if portText[i] < '0' || portText[i] > '9' {
				return directTargetRule{}, errors.New("port must be decimal 1..65535 or *")
			}
		}
		port, err := strconv.ParseUint(portText, 10, 16)
		if err != nil || port == 0 {
			return directTargetRule{}, errors.New("port must be decimal 1..65535 or *")
		}
		rule.port = uint16(port)
	}

	switch {
	case strings.HasPrefix(selector, "["):
		if !strings.HasSuffix(selector, "]") {
			return directTargetRule{}, errors.New("bracketed IPv6 selector is malformed")
		}
		inside := selector[1 : len(selector)-1]
		if inside == "" || strings.ContainsAny(inside, "[]/%") {
			return directTargetRule{}, errors.New("bracketed IPv6 selector is malformed")
		}
		address, err := netip.ParseAddr(inside)
		if err != nil || !address.Is6() || address.Zone() != "" {
			return directTargetRule{}, errors.New("brackets must contain a literal IPv6 address without a zone")
		}
		rule.kind = directAddressExact
		rule.address = address.Unmap()
	case strings.Contains(selector, "/"):
		if strings.ContainsAny(selector, "[]%") {
			return directTargetRule{}, errors.New("CIDR selector cannot contain brackets or zones")
		}
		prefix, err := netip.ParsePrefix(selector)
		if err != nil || !prefix.IsValid() || prefix.Addr().Is4In6() {
			return directTargetRule{}, errors.New("CIDR selector is not an IPv4 or IPv6 prefix")
		}
		rule.kind = directAddressPrefix
		rule.prefix = prefix.Masked()
	case strings.HasPrefix(selector, "*."):
		domain, err := canonicalDirectDomain(selector[2:])
		if err != nil {
			return directTargetRule{}, fmt.Errorf("wildcard suffix: %w", err)
		}
		rule.kind = directDomainSuffix
		rule.domain = domain
	default:
		if address, err := netip.ParseAddr(selector); err == nil {
			if address.Is6() {
				return directTargetRule{}, errors.New("literal IPv6 addresses must be enclosed in brackets")
			}
			if address.Zone() != "" {
				return directTargetRule{}, errors.New("address zones are not supported")
			}
			rule.kind = directAddressExact
			rule.address = address.Unmap()
		} else {
			if strings.ContainsAny(selector, ":[]*") {
				return directTargetRule{}, errors.New("selector is not a valid domain, IP address or CIDR")
			}
			domain, err := canonicalDirectDomain(selector)
			if err != nil {
				return directTargetRule{}, err
			}
			rule.kind = directDomainExact
			rule.domain = domain
		}
	}
	return rule, nil
}

func compileDirectRulesFor(field string, entries []string) ([]directTargetRule, error) {
	if len(entries) > maxDirectTargetRules {
		return nil, fmt.Errorf("lc: %s accepts at most %d rules", field, maxDirectTargetRules)
	}
	rules := make([]directTargetRule, 0, len(entries))
	for i, entry := range entries {
		rule, err := parseDirectTargetRule(entry)
		if err != nil {
			return nil, fmt.Errorf("lc: %s[%d]: %w", field, i, err)
		}
		duplicate := false
		for _, existing := range rules {
			if existing == rule {
				duplicate = true
				break
			}
		}
		if !duplicate {
			rules = append(rules, rule)
		}
	}
	return rules, nil
}

func compileDirectTargetRules(entries []string) ([]directTargetRule, error) {
	return compileDirectRulesFor("lc_direct_targets", entries)
}

func compileDirectUDPTargetRules(entries []string) ([]directTargetRule, error) {
	return compileDirectRulesFor("lc_direct_udp_targets", entries)
}

func (rule directTargetRule) matchesPort(port uint16) bool {
	return rule.anyPort || rule.port == port
}

// directRulesMatch inspects only the SOCKS destination already supplied by
// the local caller. It performs no DNS lookup and no dial.
func directRulesMatch(rules []directTargetRule, target string) bool {
	if len(rules) == 0 {
		return false
	}
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return false
	}
	portNumber, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || portNumber == 0 {
		return false
	}
	port := uint16(portNumber)
	address, addressErr := netip.ParseAddr(host)
	isAddress := addressErr == nil && address.Zone() == ""
	if isAddress {
		address = address.Unmap()
	} else {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
	}
	for _, rule := range rules {
		if !rule.matchesPort(port) {
			continue
		}
		switch rule.kind {
		case directAddressExact:
			if isAddress && address == rule.address {
				return true
			}
		case directAddressPrefix:
			if isAddress && rule.prefix.Contains(address) {
				return true
			}
		case directDomainExact:
			if !isAddress && host == rule.domain {
				return true
			}
		case directDomainSuffix:
			if !isAddress && len(host) > len(rule.domain)+1 && strings.HasSuffix(host, "."+rule.domain) {
				return true
			}
		}
	}
	return false
}

func (c *Client) shouldDialDirect(target string) bool {
	return directRulesMatch(c.directRules, target)
}

// shouldDialDirectUDP uses a separate allowlist from TCP. Enabling direct UDP
// never follows from a TCP rule, and an empty UDP list keeps the original
// relay-created-before-success SOCKS5 behavior.
func (c *Client) shouldDialDirectUDP(target string) bool {
	return directRulesMatch(c.directUDPRules, target)
}

// handleDirectCONNECT is an explicit, opt-in bypass for a matched local TCP
// CONNECT. It does not acquire or fall back from a relay session, so matched
// traffic produces no relay records, quota or rate-limit usage.
func (c *Client) handleDirectCONNECT(ctx context.Context, conn net.Conn, target string) {
	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx, cancel := context.WithTimeout(ctx, directDialTimeout)
	stopLife := context.AfterFunc(c.lifeCtx, cancel)
	remote, err := (&net.Dialer{}).DialContext(dialCtx, "tcp", target)
	lifeActive := stopLife()
	cancel()
	if err != nil {
		writeSOCKSFailure(conn, 0x05)
		return
	}
	if !lifeActive {
		_ = remote.Close()
		return
	}
	defer remote.Close()
	closeBoth := func() {
		_ = conn.Close()
		_ = remote.Close()
	}
	if ctx.Err() != nil || c.lifeCtx.Err() != nil {
		return
	}
	stopRequest := context.AfterFunc(ctx, closeBoth)
	defer stopRequest()
	stopLife = context.AfterFunc(c.lifeCtx, closeBoth)
	defer stopLife()
	if err := writeSOCKS5Success(conn, []byte{1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	relayDirectTCP(conn, remote)
}

// relayDirectTCP has the same half-close intent as relayTCP without creating
// an LC Stream, telemetry record or protocol frame.
func relayDirectTCP(local, remote net.Conn) {
	var once sync.Once
	closeBoth := func() {
		once.Do(func() {
			_ = local.Close()
			_ = remote.Close()
		})
	}
	defer closeBoth()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, err := io.Copy(remote, local); err != nil {
			closeBoth()
			return
		}
		if half, ok := remote.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		} else {
			_ = remote.Close()
		}
	}()
	go func() {
		defer wg.Done()
		if _, err := io.Copy(local, remote); err != nil {
			closeBoth()
			return
		}
		if half, ok := local.(interface{ CloseWrite() error }); ok {
			_ = half.CloseWrite()
		} else {
			_ = local.Close()
		}
	}()
	wg.Wait()
}
