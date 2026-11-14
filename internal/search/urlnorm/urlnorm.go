// Package urlnorm validates result URLs and derives the keys used for
// deduplication and display.
package urlnorm

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/url"
	"sort"
	"strings"
)

type Normalized struct {
	// URL is the safe destination (http/https only), otherwise unchanged.
	URL string
	// Key identifies "the same page" for deduplication. It ignores scheme,
	// www., fragments, trailing slashes, and known tracking parameters, but
	// keeps all other query parameters.
	Key string
	// ID is a short stable hash of Key.
	ID string
	// Host is the lowercase hostname without a leading "www.".
	Host string
	// Display is a compact breadcrumb, e.g. "github.com › tokio-rs › axum".
	Display string
}

var ErrUnsafe = errors.New("urlnorm: unsupported url")

func Parse(raw string) (Normalized, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return Normalized{}, ErrUnsafe
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")

	q := u.Query()
	for k := range q {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "utm_") || trackingParams[lk] {
			q.Del(k)
		}
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var qs strings.Builder
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			if qs.Len() > 0 {
				qs.WriteByte('&')
			}
			qs.WriteString(url.QueryEscape(k) + "=" + url.QueryEscape(v))
		}
	}

	path := strings.TrimRight(u.EscapedPath(), "/")
	key := host
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		key += ":" + p
	}
	key += path
	if qs.Len() > 0 {
		key += "?" + qs.String()
	}
	sum := sha256.Sum256([]byte(key))

	return Normalized{
		URL:     u.String(),
		Key:     key,
		ID:      hex.EncodeToString(sum[:8]),
		Host:    host,
		Display: display(host, u.Path),
	}, nil
}

var trackingParams = map[string]bool{
	"fbclid": true, "gclid": true, "dclid": true, "msclkid": true, "yclid": true,
	"mc_cid": true, "mc_eid": true, "igshid": true, "ref_src": true,
}

func display(host, path string) string {
	parts := []string{host}
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		if seg == "" {
			continue
		}
		if dec, err := url.PathUnescape(seg); err == nil {
			seg = dec
		}
		if len(parts) == 4 {
			parts = append(parts, "…")
			break
		}
		if len(seg) > 32 {
			seg = seg[:30] + "…"
		}
		parts = append(parts, seg)
	}
	return strings.Join(parts, " › ")
}

// HostMatches reports whether host equals domain or is a subdomain of it.
func HostMatches(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}
