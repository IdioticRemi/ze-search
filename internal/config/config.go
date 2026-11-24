// Package config loads deployment configuration from environment variables.
// Everything a user can change at runtime lives in SQLite instead.
package config

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/secrets"
)

type AuthMode string

const (
	// AuthNone trusts every client that can reach the server (e.g. a tailnet).
	AuthNone AuthMode = "none"
	// AuthKey enables multi-user private profiles with one account key per
	// profile, encrypted personal settings and a separate installation
	// management key.
	AuthKey AuthMode = "key"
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
	// SecretKey encrypts stored secrets (and all profile/install data in key mode).
	SecretKey string
	// LegacySecretKey optionally decrypts legacy v1 sealed fields during
	// first-time conversion to key mode when transitioning from a shorter or
	// rotated pre-upgrade ZE_SECRET_KEY.
	LegacySecretKey string
	// AllowInsecureHTTP permits an http:// loopback ZE_PUBLIC_URL in key mode
	// for local development and testing only.
	AllowInsecureHTTP bool
	// SuppressBootstrapClaim skips printing the initial 15-minute owner claim
	// link to stdout on key-mode initialization (use CLI recovery instead).
	SuppressBootstrapClaim bool
}

func Load() (*Config, error) {
	c := &Config{
		Listen:                 env("ZE_LISTEN", ":8080"),
		DataDir:                env("ZE_DATA_DIR", "./data"),
		Auth:                   AuthMode(env("ZE_AUTH", "")),
		SearXNGURL:             env("ZE_SEARXNG_URL", ""),
		SecretKey:              os.Getenv("ZE_SECRET_KEY"),
		LegacySecretKey:        os.Getenv("ZE_LEGACY_SECRET_KEY"),
		AllowInsecureHTTP:      envBool("ZE_ALLOW_INSECURE_HTTP"),
		SuppressBootstrapClaim: envBool("ZE_SUPPRESS_BOOTSTRAP_CLAIM"),
	}

	rawPub, hasPub := os.LookupEnv("ZE_PUBLIC_URL")
	rawPub = strings.TrimSpace(rawPub)
	switch c.Auth {
	case AuthNone:
		pub := rawPub
		if pub == "" {
			pub = "http://localhost:8080"
		}
		u, err := url.Parse(strings.TrimRight(pub, "/"))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("ZE_PUBLIC_URL must be an absolute http(s) URL, got %q", pub)
		}
		c.PublicURL = u
	case AuthKey:
		if !hasPub || rawPub == "" {
			return nil, fmt.Errorf("ZE_PUBLIC_URL must be set explicitly in ZE_AUTH=key mode (canonical https:// origin)")
		}
		u, err := parseCanonicalOrigin(rawPub)
		if err != nil {
			return nil, fmt.Errorf("ZE_PUBLIC_URL: %w", err)
		}
		if u.Scheme == "http" {
			if !c.AllowInsecureHTTP || !isLoopbackHost(u.Hostname()) {
				return nil, fmt.Errorf("ZE_PUBLIC_URL must use https:// in ZE_AUTH=key mode (for loopback development only, set ZE_ALLOW_INSECURE_HTTP=1 with localhost/127.0.0.1/::1)")
			}
			// Keep loopback dev mode off non-loopback interfaces.
			if rawListen, set := os.LookupEnv("ZE_LISTEN"); !set || strings.TrimSpace(rawListen) == "" {
				c.Listen = "127.0.0.1:8080"
			} else {
				host, _, err := net.SplitHostPort(c.Listen)
				if err != nil || host == "" || !isLoopbackHost(host) {
					return nil, fmt.Errorf("ZE_LISTEN must bind a loopback address when ZE_ALLOW_INSECURE_HTTP=1, got %q", c.Listen)
				}
			}
		}
		c.PublicURL = u
		if err := secrets.ValidateMasterKey(c.SecretKey); err != nil {
			return nil, fmt.Errorf("ZE_AUTH=key requires a high-entropy ZE_SECRET_KEY: %w", err)
		}
		if c.LegacySecretKey != "" && len(c.LegacySecretKey) < secrets.MinKeyLen {
			return nil, fmt.Errorf("ZE_LEGACY_SECRET_KEY must be at least %d characters", secrets.MinKeyLen)
		}
	case "":
		return nil, fmt.Errorf("ZE_AUTH must be set explicitly: %q, %q (trusted network only), %q or %q", AuthKey, AuthNone, AuthPassword, AuthProxy)
	case AuthPassword, AuthProxy:
		return nil, fmt.Errorf("ZE_AUTH=%s is not implemented yet; use %q or %q", c.Auth, AuthKey, AuthNone)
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

func parseCanonicalOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("must be an absolute http(s) origin, got %q", raw)
	}
	if u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, fmt.Errorf("must be a bare origin (scheme://host[:port]) with no path, query, fragment or credentials")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	for i := 0; i < len(host); i++ {
		if host[i] >= 128 {
			return nil, fmt.Errorf("hostname must be ASCII (punycode) to match browser Origin headers")
		}
	}
	port := u.Port()
	if (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		port = ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	return u, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.IsLoopback()
	}
	return false
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
