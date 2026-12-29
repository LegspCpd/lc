//go:build linux || android

package main

import (
	"testing"
)

func TestUpdateTokenEnvironmentSelection(t *testing.T) {
	const (
		lcUpdate = "explicit-update-token"
		github   = "github-actions-token"
		gh       = "gh-cli-token"
	)
	cases := []struct {
		name, lcToken, githubToken, ghToken, apiBase, want string
	}{
		{"explicit override wins", lcUpdate, github, gh, "", lcUpdate},
		{"github fallback", " \t", github, gh, "", github},
		{"gh fallback trimmed", "", " ", "  " + gh + "\n", "", gh},
		{"anonymous when unset", " ", "\n", "", "", ""},
		{"custom endpoint never reads ambient tokens", lcUpdate, github, gh, "http://127.0.0.1:12345", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LC_UPDATE_TOKEN", tc.lcToken)
			t.Setenv("GITHUB_TOKEN", tc.githubToken)
			t.Setenv("GH_TOKEN", tc.ghToken)
			if got := updateToken(tc.apiBase); got != tc.want {
				t.Fatalf("updateToken(%q) = %q, want %q", tc.apiBase, got, tc.want)
			}
		})
	}
}
