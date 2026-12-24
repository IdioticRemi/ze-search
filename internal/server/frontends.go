package server

import (
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const maxFrontends = 20

// frontendSiteAliases are the other domains of the sites whose addresses the
// browser knows how to map (web/src/lib/frontends.ts).
var frontendSiteAliases = map[string]string{
	"youtu.be":             "youtube.com",
	"youtube-nocookie.com": "youtube.com",
	"redd.it":              "reddit.com",
	"twitter.com":          "x.com",
}

// cleanFrontends returns the list normalized for storage, or why it is invalid.
func cleanFrontends(in []api.Frontend) ([]api.Frontend, string) {
	if in == nil {
		return nil, "front ends must be a list"
	}
	if len(in) > maxFrontends {
		return nil, "use at most 20 front ends"
	}
	out := make([]api.Frontend, 0, len(in))
	hosts := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, f := range in {
		site := normalizeDomainInput(f.Site)
		if main, ok := frontendSiteAliases[site]; ok {
			site = main
		}
		// Removing "www." can leave a whole top-level domain.
		if !strings.Contains(site, ".") {
			return nil, "enter a site like example.com"
		}
		if seen[site] {
			return nil, site + " already has a front end"
		}
		seen[site] = true
		origin, host, problem := frontendOrigin(f.Origin)
		if problem != "" {
			return nil, problem
		}
		out = append(out, api.Frontend{Site: site, Origin: origin})
		hosts = append(hosts, host)
	}
	// next is the rule that links to each front end would follow in turn.
	next := make([]int, len(out))
	for i, host := range hosts {
		next[i] = -1
		// The browser leaves addresses with a port alone, so nothing follows.
		if u, err := url.Parse(out[i].Origin); err != nil || u.Port() != "" {
			continue
		}
		best := 0
		for j, f := range out {
			domain := frontendDomain(f.Site, host)
			if i == j && domain != "" && strings.TrimPrefix(host, "www.") == domain {
				return nil, "enter an address other than " + f.Site + " itself"
			}
			if len(domain) > best {
				next[i], best = j, len(domain)
			}
		}
		// A subdomain of the same site is fine, such as old.reddit.com.
		if next[i] == i {
			next[i] = -1
		}
	}
	for i := range out {
		for j, steps := next[i], 0; j >= 0 && steps < len(out); j, steps = next[j], steps+1 {
			if j == i {
				return nil, "the front end for " + out[i].Site + " leads back to it"
			}
		}
	}
	return out, ""
}

// frontendDomain returns the domain of site that host is on, or "".
func frontendDomain(site, host string) string {
	on := func(domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }
	if on(site) {
		return site
	}
	for alias, main := range frontendSiteAliases {
		if main == site && on(alias) {
			return alias
		}
	}
	return ""
}

var (
	frontendHostRe = regexp.MustCompile(`^([a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?\.)*[a-z0-9_]([a-z0-9_-]{0,61}[a-z0-9_])?$`)
	// Browsers read a host whose last label is a number as an IPv4 address.
	numericHostRe = regexp.MustCompile(`(^|\.)([0-9]+|0x[0-9a-f]*)$`)
)

// frontendOrigin normalizes an address to scheme://host[:port]. Only its shape
// is checked: the browser opens it and the server never fetches it, so private
// and plain-http hosts are fine.
func frontendOrigin(raw string) (origin, host, problem string) {
	const invalid = "enter a full http:// or https:// address"
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", "", invalid
	}
	if u.User != nil {
		return "", "", "remove the username and password from the address"
	}
	if (u.Path != "" && u.Path != "/") || strings.ContainsAny(raw, "?#") {
		return "", "", "enter only the start of the address, without a path"
	}
	host = urlnorm.ASCIIHost(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return "", "", invalid
		}
	} else if len(host) > 253 || !frontendHostRe.MatchString(host) || numericHostRe.MatchString(host) {
		return "", "", invalid
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", "", invalid
		}
		port = strconv.FormatUint(n, 10)
	}
	origin = u.Scheme + "://"
	switch {
	case port != "" && !(u.Scheme == "http" && port == "80") && !(u.Scheme == "https" && port == "443"):
		origin += net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		origin += "[" + host + "]"
	default:
		origin += host
	}
	return origin, host, ""
}
