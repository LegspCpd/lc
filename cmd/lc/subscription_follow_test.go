package main

import (
	"strings"
	"testing"
	"time"
)

func TestValidateSubscriptionFollowFlags(t *testing.T) {
	valid := []struct {
		name     string
		interval time.Duration
		timeout  time.Duration
	}{
		{name: "defaults", interval: defaultSubscriptionFollowInterval, timeout: 30 * time.Second},
		{name: "minimums", interval: 30 * time.Second, timeout: time.Second},
		{name: "maximums", interval: 24 * time.Hour, timeout: 5 * time.Minute},
	}
	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateSubscriptionFollowFlags(tc.interval, tc.timeout); err != nil {
				t.Fatalf("valid flags rejected: %v", err)
			}
		})
	}
	invalid := []struct {
		name     string
		interval time.Duration
		timeout  time.Duration
		want     string
	}{
		{name: "zero-interval", interval: 0, timeout: time.Second, want: "interval must be between 30s and 24h"},
		{name: "short-interval", interval: 30*time.Second - time.Nanosecond, timeout: time.Second, want: "interval must be between 30s and 24h"},
		{name: "long-interval", interval: 24*time.Hour + time.Nanosecond, timeout: time.Second, want: "interval must be between 30s and 24h"},
		{name: "zero-timeout", interval: time.Minute, timeout: 0, want: "timeout must be between 1s and 5m"},
		{name: "short-timeout", interval: time.Minute, timeout: time.Second - time.Nanosecond, want: "timeout must be between 1s and 5m"},
		{name: "long-timeout", interval: time.Minute, timeout: 5*time.Minute + time.Nanosecond, want: "timeout must be between 1s and 5m"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := validateSubscriptionFollowFlags(tc.interval, tc.timeout)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSubscriptionFollowRejectsBadInvocationBeforeStarting(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "missing-all", args: []string{"follow"}, want: "usage: lc subscription follow"},
		{name: "missing-dir", args: []string{"follow", "-url", "https://example.test/private-pack"}, want: "usage: lc subscription follow"},
		{name: "missing-url", args: []string{"follow", "-dir", "managed"}, want: "usage: lc subscription follow"},
		{name: "positional", args: []string{"follow", "-url", "https://example.test/private-pack", "-dir", "managed", "extra"}, want: "usage: lc subscription follow"},
		{name: "short-interval", args: []string{"follow", "-url", "https://example.test/private-pack", "-dir", "managed", "-interval", "1s"}, want: "interval must be between 30s and 24h"},
		{name: "long-timeout", args: []string{"follow", "-url", "https://example.test/private-pack", "-dir", "managed", "-timeout", "6m"}, want: "timeout must be between 1s and 5m"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runSubscription(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
	if err := runSubscription([]string{"unknown"}); err == nil || !strings.Contains(err.Error(), "export, import, fetch or follow") {
		t.Fatalf("unknown action error = %v", err)
	}
}
