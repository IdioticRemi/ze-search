package config

import (
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	strongKey := "k9xQ2mP7vL4nR8wT1yB6cF3hJ5dS0aZ9uE4iO7pW2qX"
	cases := []struct {
		name string
		env  map[string]string
		ok   bool
	}{
		{"unset auth is resolved by the caller", map[string]string{}, true},
		{"none ok", map[string]string{"ZE_AUTH": "none"}, true},
		{"password not implemented yet", map[string]string{"ZE_AUTH": "password"}, false},
		{"bad public url", map[string]string{"ZE_AUTH": "none", "ZE_PUBLIC_URL": "search.local"}, false},
		{"bad proxy cidr", map[string]string{"ZE_AUTH": "none", "ZE_TRUSTED_PROXIES": "10.0.0.0/99"}, false},
		{"proxies ok", map[string]string{"ZE_AUTH": "none", "ZE_TRUSTED_PROXIES": "10.0.0.0/8, 100.64.0.0/10"}, true},
		{"key mode requires public url", map[string]string{"ZE_AUTH": "key", "ZE_SECRET_KEY": strongKey}, false},
		{"key mode requires https by default", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "http://localhost:8080", "ZE_SECRET_KEY": strongKey}, false},
		{"key mode rejects non-loopback http even with opt-in", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "http://search.example.com", "ZE_ALLOW_INSECURE_HTTP": "1", "ZE_SECRET_KEY": strongKey}, false},
		{"key mode allows loopback http with explicit opt-in", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "http://127.0.0.1:8080", "ZE_ALLOW_INSECURE_HTTP": "1", "ZE_SECRET_KEY": strongKey}, true},
		{"key mode rejects non-loopback listen with insecure http", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "http://127.0.0.1:8080", "ZE_ALLOW_INSECURE_HTTP": "1", "ZE_LISTEN": "0.0.0.0:8080", "ZE_SECRET_KEY": strongKey}, false},
		{"key mode rejects path in public url", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://search.example.com/sub", "ZE_SECRET_KEY": strongKey}, false},
		{"key mode rejects bare query mark in public url", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://search.example.com?", "ZE_SECRET_KEY": strongKey}, false},
		{"key mode rejects non-ascii hostname", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://süch.example.com", "ZE_SECRET_KEY": strongKey}, false},
		{"key mode normalizes default port 443", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://Search.Example.COM:443", "ZE_SECRET_KEY": strongKey}, true},
		{"key mode rejects weak secret", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://search.example.com", "ZE_SECRET_KEY": "short-key-16char"}, false},
		{"key mode rejects repetitive secret", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://search.example.com", "ZE_SECRET_KEY": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, false},
		{"key mode https ok", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://search.example.com", "ZE_SECRET_KEY": strongKey}, true},
		{"key mode with legacy secret ok", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://search.example.com", "ZE_SECRET_KEY": strongKey, "ZE_LEGACY_SECRET_KEY": "old-16-char-key!"}, true},
		{"fetch stub on loopback ok", map[string]string{"ZE_AUTH": "none", "ZE_FETCH_STUB": "http://127.0.0.1:9000"}, true},
		{"fetch stub must be loopback", map[string]string{"ZE_AUTH": "none", "ZE_FETCH_STUB": "http://10.0.0.1:9000"}, false},
		{"fetch stub must be an IP, not a name", map[string]string{"ZE_AUTH": "none", "ZE_FETCH_STUB": "http://localhost:9000"}, false},
		{"key mode rejects too-short legacy secret", map[string]string{"ZE_AUTH": "key", "ZE_PUBLIC_URL": "https://search.example.com", "ZE_SECRET_KEY": strongKey, "ZE_LEGACY_SECRET_KEY": "short"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, k := range []string{"ZE_AUTH", "ZE_PUBLIC_URL", "ZE_TRUSTED_PROXIES", "ZE_LISTEN", "ZE_DATA_DIR", "ZE_SEARXNG_URL", "ZE_SECRET_KEY", "ZE_LEGACY_SECRET_KEY", "ZE_ALLOW_INSECURE_HTTP", "ZE_SUPPRESS_BOOTSTRAP_CLAIM", "ZE_SKIP_SETUP", "ZE_FETCH_STUB"} {
				t.Setenv(k, c.env[k])
			}
			cfg, err := Load()
			if (err == nil) != c.ok {
				t.Errorf("err = %v, want ok=%v", err, c.ok)
			}
			if err == nil && c.name == "unset auth is resolved by the caller" && (cfg.Auth != "" || cfg.PublicURL.String() != "http://localhost:8080") {
				t.Errorf("unset auth: Auth=%q PublicURL=%v", cfg.Auth, cfg.PublicURL)
			}
			if err == nil && c.name == "key mode normalizes default port 443" {
				if got := cfg.PublicURL.String(); got != "https://search.example.com" {
					t.Errorf("normalized PublicURL = %q, want https://search.example.com", got)
				}
			}
			if err == nil && c.name == "key mode allows loopback http with explicit opt-in" {
				if cfg.Listen != "127.0.0.1:8080" {
					t.Errorf("default insecure-http Listen = %q, want 127.0.0.1:8080", cfg.Listen)
				}
			}
		})
	}
}

func TestKeyModeIssues(t *testing.T) {
	strongKey := "k9xQ2mP7vL4nR8wT1yB6cF3hJ5dS0aZ9uE4iO7pW2qX"
	cases := []struct {
		name string
		env  map[string]string
		want []string
	}{
		{"nothing set", map[string]string{}, []string{"ZE_PUBLIC_URL", "ZE_SECRET_KEY"}},
		{"http public url", map[string]string{"ZE_PUBLIC_URL": "http://search.example.com", "ZE_SECRET_KEY": strongKey}, []string{"ZE_PUBLIC_URL"}},
		{"weak secret", map[string]string{"ZE_PUBLIC_URL": "https://search.example.com", "ZE_SECRET_KEY": "short"}, []string{"ZE_SECRET_KEY"}},
		{"loopback dev with wide listen", map[string]string{"ZE_PUBLIC_URL": "http://127.0.0.1:8080", "ZE_ALLOW_INSECURE_HTTP": "1", "ZE_LISTEN": ":8080", "ZE_SECRET_KEY": strongKey}, []string{"ZE_LISTEN"}},
		{"ready", map[string]string{"ZE_PUBLIC_URL": "https://search.example.com", "ZE_SECRET_KEY": strongKey}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, k := range []string{"ZE_PUBLIC_URL", "ZE_SECRET_KEY", "ZE_LISTEN", "ZE_ALLOW_INSECURE_HTTP"} {
				t.Setenv(k, c.env[k])
			}
			var got []string
			for _, is := range KeyModeIssues() {
				got = append(got, is.Var)
			}
			if strings.Join(got, ",") != strings.Join(c.want, ",") {
				t.Errorf("issues = %v, want %v", got, c.want)
			}
		})
	}
}
