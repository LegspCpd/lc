package lc

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	maxSubscriptionFetchTimeout    = 5 * time.Minute
	maxSubscriptionFetchTokenBytes = 8 << 10
	maxSubscriptionFetchCABytes    = 1 << 20
)

// FetchSubscription performs one explicit HTTPS GET for an lc-only plain or
// standard-base64 subscription pack and returns only after ParseSubscription
// accepts the bounded response. It does not import or persist the pack.
//
// The URL must use HTTPS and may not contain userinfo or a fragment. Redirects,
// ambient HTTP proxies, compressed responses, and non-200 statuses are refused;
// the bearer token, when supplied by bearerFile, is therefore sent only in the
// single request. caFile, when non-empty, replaces the system trust roots for
// this fetch. The caller owns the returned secret bytes and should keep them
// out of logs and persistent unprotected storage.
func FetchSubscription(ctx context.Context, rawURL, caFile, bearerFile string, timeout time.Duration) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout < time.Second || timeout > maxSubscriptionFetchTimeout {
		return nil, errors.New("lc subscription fetch: timeout must be between 1s and 5m")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, errors.New("lc subscription fetch: invalid URL")
	}
	if u.Scheme != "https" || u.Opaque != "" || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("lc subscription fetch: URL must be an HTTPS address without credentials or a fragment")
	}
	roots, err := loadSubscriptionFetchRoots(caFile)
	if err != nil {
		return nil, err
	}
	token, err := loadSubscriptionBearer(bearerFile)
	if err != nil {
		return nil, err
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if roots != nil {
		// An explicit trust bundle replaces, rather than extends, system roots.
		tlsConfig.RootCAs = roots
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          1,
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       10 * time.Second,
		TLSClientConfig:       tlsConfig,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableCompression:    true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("lc subscription fetch: invalid request URL")
	}
	req.Header.Set("Accept", "text/plain, application/octet-stream;q=0.9")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("User-Agent", "lc-subscription-fetch/1")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, sanitizedSubscriptionFetchError(requestCtx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("lc subscription fetch: server returned HTTP %d; only 200 is accepted", resp.StatusCode)
	}
	if encoding := strings.TrimSpace(resp.Header.Get("Content-Encoding")); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, errors.New("lc subscription fetch: response Content-Encoding is not identity")
	}
	if resp.ContentLength > maxSubscriptionInputBytes {
		return nil, errors.New("lc subscription fetch: response exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSubscriptionInputBytes+1))
	if err != nil {
		return nil, sanitizedSubscriptionFetchError(requestCtx, err)
	}
	if len(data) == 0 {
		return nil, errors.New("lc subscription fetch: response is empty")
	}
	if len(data) > maxSubscriptionInputBytes {
		return nil, errors.New("lc subscription fetch: response exceeds size limit")
	}
	if _, err := ParseSubscription(data); err != nil {
		return nil, err
	}
	return data, nil
}

// sanitizedSubscriptionFetchError deliberately omits *url.Error text: its URL
// can contain a subscription query token. It also never includes request
// headers or response bodies.
func sanitizedSubscriptionFetchError(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("lc subscription fetch: request timed out")
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return errors.New("lc subscription fetch: request canceled")
	}
	var verificationErr *tls.CertificateVerificationError
	if errors.As(err, &verificationErr) {
		return errors.New("lc subscription fetch: TLS certificate verification failed")
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return errors.New("lc subscription fetch: connection timed out")
	}
	return errors.New("lc subscription fetch: HTTPS exchange failed")
}

func loadSubscriptionFetchRoots(path string) (*x509.CertPool, error) {
	if path == "" {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("lc subscription fetch: open CA file: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSubscriptionFetchCABytes+1))
	if err != nil {
		return nil, fmt.Errorf("lc subscription fetch: read CA file: %w", err)
	}
	if len(raw) > maxSubscriptionFetchCABytes {
		return nil, errors.New("lc subscription fetch: CA file exceeds size limit")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return nil, errors.New("lc subscription fetch: CA file contains no PEM certificate")
	}
	return roots, nil
}

func loadSubscriptionBearer(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("lc subscription fetch: open bearer file: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSubscriptionFetchTokenBytes+1))
	if err != nil {
		return "", fmt.Errorf("lc subscription fetch: read bearer file: %w", err)
	}
	token := bytes.TrimSpace(raw)
	if len(token) == 0 {
		return "", errors.New("lc subscription fetch: bearer file is empty")
	}
	if len(token) > maxSubscriptionFetchTokenBytes {
		return "", errors.New("lc subscription fetch: bearer token exceeds size limit")
	}
	for _, b := range token {
		if b < 0x21 || b > 0x7e {
			return "", errors.New("lc subscription fetch: bearer token contains invalid characters")
		}
	}
	return string(token), nil
}
