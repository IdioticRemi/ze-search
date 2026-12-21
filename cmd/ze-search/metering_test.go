package main

import (
	"testing"

	"github.com/IdioticRemi/ze-search/internal/provider"
)

func TestProviderIsMetered(t *testing.T) {
	tests := []struct {
		typ  string
		want bool
	}{
		{"searxng", false},
		{"marginalia", false},
		{"brave", true},
		{"mojeek", true},
		{"unknown-provider", true},
		{"", true},
	}
	for _, tc := range tests {
		if got := provider.IsMetered(tc.typ); got != tc.want {
			t.Errorf("provider.IsMetered(%q) = %v, want %v", tc.typ, got, tc.want)
		}
	}
}
