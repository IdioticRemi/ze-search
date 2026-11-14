// Package config loads deployment configuration from environment variables.
// Everything a user can change at runtime lives in SQLite instead.
package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strings"
)

type AuthMode string

const (
	// AuthNone trusts every client that can reach the server (e.g. a tailnet).
	AuthNone AuthMode = "none"
	// AuthPassword requires an owner login. Not implemented yet.
	AuthPassword AuthMode = "password"
	// AuthProxy trusts an identity header from TrustedProxies. Not implemented yet.
	AuthProxy AuthMode = "proxy"
)

type Config struct {
	Listen    string
	PublicURL *url.URL
	DataDir   string
	Auth      AuthMode
	// SearXNGURL seeds the first provider instance on an empty database.
	SearXNGURL     string
	TrustedProxies []netip.Prefix
	// SecretKey encrypts stored secrets (AI API keys). Optional; without it
	// API keys can't be saved.
	SecretKey string
}

func Load() (*Config, error) {
	c := &Config{
		Listen:     env("ZE_LISTEN", ":8080"),
		DataDir:    env("ZE_DATA_DIR", "./data"),
		Auth:       AuthMode(env("ZE_AUTH", "")),
		SearXNGURL: env("ZE_SEARXNG_URL", ""),
		SecretKey:  os.Getenv("ZE_SECRET_KEY"),
	}

	pub := env("ZE_PUBLIC_URL", "http://localhost:8080")
	u, err := url.Parse(strings.TrimRight(pub, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("ZE_PUBLIC_URL must be an absolute http(s) URL, got %q", pub)
	}
	c.PublicURL = u

	switch c.Auth {
	case AuthNone:
	case "":
		return nil, fmt.Errorf("ZE_AUTH must be set explicitly: %q (trusted network only), %q or %q", AuthNone, AuthPassword, AuthProxy)
	case AuthPassword, AuthProxy:
		return nil, fmt.Errorf("ZE_AUTH=%s is not implemented yet; use %q on a trusted network", c.Auth, AuthNone)
	default:
		return nil, fmt.Errorf("unknown ZE_AUTH %q", c.Auth)
	}

	for _, s := range strings.FieldsFunc(env("ZE_TRUSTED_PROXIES", ""), func(r rune) bool { return r == ',' || r == ' ' }) {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, fmt.Errorf("ZE_TRUSTED_PROXIES: %w", err)
		}
		c.TrustedProxies = append(c.TrustedProxies, p)
	}
	return c, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
