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
		if site == "" {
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
	for i, host := range hosts {
		for j, f := range out {
			switch covers, exact := frontendCovers(f.Site, host); {
			case i == j && exact:
				return nil, "enter an address other than " + f.Site + " itself"
			// A subdomain of the same site is fine, such as old.reddit.com.
			case i != j && covers:
				return nil, host + " is on " + f.Site + ", which has its own front end"
			}
		}
	}
	return out, ""
}

// frontendCovers reports whether links to host belong to site, and whether
// host is one of the site's main addresses rather than another subdomain.
func frontendCovers(site, host string) (covers, exact bool) {
	key := strings.TrimPrefix(host, "www.")
	if main, ok := frontendSiteAliases[key]; ok {
		key = main
	}
	if key == site {
		return true, true
	}
	if strings.HasSuffix(host, "."+site) {
		return true, false
	}
	for alias, main := range frontendSiteAliases {
		if main == site && strings.HasSuffix(host, "."+alias) {
			return true, false
		}
	}
	return false, false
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
