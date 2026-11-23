package paywall

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
)

const (
	// MaxCandidates is the maximum number of eligible links selected per
	// search page and accepted in a single POST /api/paywall-checks request.
	MaxCandidates = 3

	maxHandles       = 1024
	handleTTL        = 5 * time.Minute
	maxVerdicts      = 1024
	verdictTTL       = time.Hour
	transientTTL     = time.Minute
	hostCooldownTTL  = 10 * time.Minute
	maxRetryAfterTTL = time.Hour
	maxHostCooldowns = 512

	maxBodyBytes  = 1 << 20 // 1 MiB decoded HTML prefix
	fetchTimeout  = 3 * time.Second
	waitGrace     = 500 * time.Millisecond
	maxRedirects  = 1
	globalLimit   = 4
	perScopeLimit = 2
)

// Getter fetches an untrusted public HTTPS URL; *fetch.Client in production.
type Getter interface {
	GetPrefix(ctx context.Context, rawURL string, acceptMedia func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error)
}

// PolicyLoader returns the requesting user's latest Policy (used to re-check
// opt-outs, blocks and dismissals before following a redirect hop).
type PolicyLoader func(context.Context) (Policy, error)

// Policy carries the requesting user's live settings, rules, tags and lists
// used both when issuing handles and when re-validating them on POST.
type Policy struct {
	Scope      api.ArticlePaywallCheck
	Rules      []api.DomainRule
	Tags       []api.DomainTags
	TagEffects map[api.DomainTag]api.TagEffect
	Lists      []*reputation.List
}

// AllowsVertical reports whether the policy permits checks for vertical.
func (p Policy) AllowsVertical(v provider.Vertical) bool {
	switch p.Scope {
	case api.ArticlePaywallCheckNews:
		return v == provider.VerticalNews
	case api.ArticlePaywallCheckWebAndNews:
		return v == provider.VerticalWeb || v == provider.VerticalNews
	default:
		return false
	}
}

func (p Policy) hostPolicy() *search.HostPolicy {
	return search.NewHostPolicy(p.Rules, p.Tags, p.TagEffects, p.Lists)
}

// AllowsHost reports whether rawHost is eligible for automatic paywall checks:
// not blocked (explicitly or by a hide-effect tag), not carrying an effective
// Paywall tag, and not covered by an owner Paywall dismissal (including parents).
func (p Policy) AllowsHost(rawHost string) bool {
	return hostAllowed(p.hostPolicy(), urlnorm.HostKey(rawHost))
}

func hostAllowed(hp *search.HostPolicy, normHost string) bool {
	if normHost == "" {
		return false
	}
	res := hp.Resolve(normHost)
	if res.Effect == api.DomainActionBlock {
		return false
	}
	if slices.Contains(res.Tags, api.DomainTagPaywall) || res.Dismissed[api.DomainTagPaywall] {
		return false
	}
	return true
}

type handleEntry struct {
	userID   int64
	scope    string
	vertical provider.Vertical
	url      string
	dedupKey string
	normHost string
	rank     int
}

type verdictKind uint8

const (
	verdictRestricted verdictKind = iota + 1
	verdictNotRestricted
	verdictNoEvidence
	verdictTransient
)

type flight struct {
	done       chan struct{}
	restricted bool
}

// Service issues short-lived opaque handles for eligible search results and
// performs bounded, cached paywall metadata checks on demand.
type Service struct {
	get Getter
	now func() time.Time

	handles      *cache.LRU[handleEntry]
	verdicts     *cache.LRU[verdictKind]
	hostCooldown *cache.LRU[struct{}]

	globalSem    chan struct{}
	hostMu       sync.Mutex
	activeHosts  map[string]struct{}
	activeScopes map[string]int

	flightMu sync.Mutex
	flights  map[string]*flight
}

// NewDefault constructs a Service using internal/fetch with the production
// bounds (public HTTPS on port 443, <=1 same-host/www redirect, 3s timeout,
// 1 MiB decoded HTML prefix, text/html Accept header).
func NewDefault() *Service {
	return New(fetch.New(fetch.Options{
		Timeout:      fetchTimeout,
		MaxSize:      maxBodyBytes,
		MaxRedirects: maxRedirects,
		Accept:       "text/html",
	}), time.Now)
}

// New constructs a Service with an injectable fetcher and clock (for tests).
func New(get Getter, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{
		get:          get,
		now:          now,
		handles:      cache.NewLRUWithClock[handleEntry](maxHandles, now),
		verdicts:     cache.NewLRUWithClock[verdictKind](maxVerdicts, now),
		hostCooldown: cache.NewLRUWithClock[struct{}](maxHostCooldowns, now),
		globalSem:    make(chan struct{}, globalLimit),
		activeHosts:  map[string]struct{}{},
		activeScopes: map[string]int{},
		flights:      map[string]*flight{},
	}
}

// AttachHandles returns a shallow copy of resp with opaque PaywallCheck handles
// attached to up to MaxCandidates eligible rows in final display order. The
// input response is never mutated (it may be shared with the search cache).
func (s *Service) AttachHandles(userID int64, vertical provider.Vertical, resp *api.SearchResponse, policy Policy) *api.SearchResponse {
	return s.AttachHandlesScoped(userID, "", vertical, resp, policy)
}

// AttachHandlesScoped binds issued handles to both userID and principal scope
// (profileID in key mode).
func (s *Service) AttachHandlesScoped(userID int64, scope string, vertical provider.Vertical, resp *api.SearchResponse, policy Policy) *api.SearchResponse {
	if resp == nil || len(resp.Results) == 0 || !policy.AllowsVertical(vertical) {
		return resp
	}
	hp := policy.hostPolicy()
	var cp *api.SearchResponse
	seen := make(map[string]struct{}, MaxCandidates)
	selected := 0

	for i, r := range resp.Results {
		if selected >= MaxCandidates {
			break
		}
		if r.Kind != "" && r.Kind != api.ResultKindWeb {
			continue
		}
		if slices.Contains(r.Tags, api.DomainTagPaywall) {
			continue
		}
		cleanURL, dedupKey, normHost, ok := eligibleURL(r.URL)
		if !ok {
			continue
		}
		if !hostAllowed(hp, normHost) {
			continue
		}
		if _, dup := seen[dedupKey]; dup {
			continue
		}
		seen[dedupKey] = struct{}{}
		handle, err := s.issueHandle(handleEntry{
			userID:   userID,
			scope:    scope,
			vertical: vertical,
			url:      cleanURL,
			dedupKey: dedupKey,
			normHost: normHost,
			rank:     selected,
		})
		if err != nil {
			continue
		}
		if cp == nil {
			cloned := *resp
			cloned.Results = slices.Clone(resp.Results)
			cp = &cloned
		}
		cp.Results[i].PaywallCheck = handle
		selected++
	}
	if cp == nil {
		return resp
	}
	return cp
}

// Check evaluates up to MaxCandidates server-issued handles for userID under
// policy and returns the subset with positive restricted-access evidence.
// If reload is non-nil, it is re-queried before opening the initial publisher
// request and again before following any redirect hop.
func (s *Service) Check(ctx context.Context, userID int64, handles []string, policy Policy, reload PolicyLoader) []string {
	return s.CheckScoped(ctx, userID, "", handles, policy, reload)
}

// CheckScoped isolates cached verdicts, in-flight fetches and per-profile
// admission caps by scope (profileID in key mode, empty in none mode).
func (s *Service) CheckScoped(ctx context.Context, userID int64, scope string, handles []string, policy Policy, reload PolicyLoader) []string {
	out := []string{}
	if len(handles) == 0 || policy.Scope == api.ArticlePaywallCheckOff || ctx.Err() != nil {
		return out
	}

	hp := policy.hostPolicy()
	type candidate struct {
		handle string
		entry  handleEntry
		key    string
	}
	var cands []candidate
	seenHandle := make(map[string]struct{}, len(handles))
	for _, h := range handles {
		if h == "" {
			continue
		}
		if _, dup := seenHandle[h]; dup {
			continue
		}
		seenHandle[h] = struct{}{}
		entry, ok := s.handles.Get(h)
		if !ok || entry.userID != userID || entry.scope != scope {
			continue
		}
		if !policy.AllowsVertical(entry.vertical) || !hostAllowed(hp, entry.normHost) {
			continue
		}
		vkey := urlDigest(entry.dedupKey)
		if scope != "" {
			vkey = scope + "\x00" + vkey
		}
		cands = append(cands, candidate{
			handle: h,
			entry:  entry,
			key:    vkey,
		})
	}
	if len(cands) == 0 {
		return out
	}

	// Deterministic priority: use the rank recorded when handles were issued
	// so POST array order cannot override display order.
	sort.SliceStable(cands, func(i, j int) bool {
		return cands[i].entry.rank < cands[j].entry.rank
	})

	restricted := make(map[string]bool, len(cands))
	var uncached []candidate

	// Pass 1: serve cache hits immediately without consuming host capacity.
	for _, c := range cands {
		if v, ok := s.verdicts.Get(c.key); ok {
			if v == verdictRestricted {
				restricted[c.handle] = true
			}
			continue
		}
		uncached = append(uncached, c)
	}

	type pending struct {
		handle string
		fl     *flight
	}
	var waits []pending
	consideredHost := make(map[string]bool, len(uncached))

	// Pass 2: join identical in-flight URLs first, then give at most the
	// highest-ranked remaining URL per normalized host one non-blocking
	// admission attempt without waiting.
	for _, c := range uncached {
		if ctx.Err() != nil {
			break
		}
		s.flightMu.Lock()
		if v, ok := s.verdicts.Get(c.key); ok {
			s.flightMu.Unlock()
			if v == verdictRestricted {
				restricted[c.handle] = true
			}
			continue
		}
		if fl := s.flights[c.key]; fl != nil {
			s.flightMu.Unlock()
			waits = append(waits, pending{handle: c.handle, fl: fl})
			continue
		}
		if consideredHost[c.entry.normHost] {
			s.flightMu.Unlock()
			continue
		}
		// Mark this host considered before trying acquisition so a lower-ranked
		// URL on the same host cannot overtake rank-0 if capacity frees mid-loop.
		consideredHost[c.entry.normHost] = true
		if _, cooling := s.hostCooldown.Get(c.entry.normHost); cooling {
			s.flightMu.Unlock()
			continue
		}
		if !s.tryAcquire(scope, c.entry.normHost) {
			s.flightMu.Unlock()
			continue
		}
		fl := &flight{done: make(chan struct{})}
		s.flights[c.key] = fl
		s.flightMu.Unlock()

		go s.runFetch(fl, scope, c.key, c.entry.url, c.entry.normHost, c.entry.vertical, policy, reload)
		waits = append(waits, pending{handle: c.handle, fl: fl})
	}

	waitCtx, waitCancel := context.WithTimeout(ctx, fetchTimeout+waitGrace)
	defer waitCancel()
waitLoop:
	for _, w := range waits {
		select {
		case <-w.fl.done:
			if w.fl.restricted {
				restricted[w.handle] = true
			}
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return out
			}
			break waitLoop
		}
	}
	if ctx.Err() != nil {
		return out
	}
	// Harvest any later flights that already finished before waitCtx expired.
	for _, w := range waits {
		select {
		case <-w.fl.done:
			if w.fl.restricted {
				restricted[w.handle] = true
			}
		default:
		}
	}

	for _, c := range cands {
		if restricted[c.handle] {
			out = append(out, c.handle)
		}
	}
	return out
}

var errPolicyDenied = errors.New("paywall: denied by live policy")

func (s *Service) runFetch(fl *flight, scope, key, rawURL, normHost string, vertical provider.Vertical, policy Policy, reload PolicyLoader) {
	defer func() {
		s.flightMu.Lock()
		if s.flights[key] == fl {
			delete(s.flights, key)
		}
		s.flightMu.Unlock()
		s.release(scope, normHost)
		close(fl.done)
	}()

	// Server-owned fetch timeout so one tab aborting cannot poison another
	// request coalescing on the same URL.
	fctx, cancel := context.WithTimeout(context.Background(), fetchTimeout)
	defer cancel()

	// Recheck live policy right before dialing so an opt-out or rule/tag
	// edit committed after POST validation cannot start a publisher GET.
	if reload != nil {
		live, err := reload(fctx)
		if err != nil || !live.AllowsVertical(vertical) || !hostAllowed(live.hostPolicy(), normHost) {
			return
		}
		policy = live
	}

	checkRedirect := func(target *url.URL) error {
		targetNorm := urlnorm.HostKey(target.Hostname())
		if targetNorm == "" || targetNorm != normHost {
			return fetch.ErrRedirectBlocked
		}
		live := policy
		if reload != nil {
			reloaded, err := reload(fctx)
			if err != nil {
				return errPolicyDenied
			}
			live = reloaded
		}
		if !live.AllowsVertical(vertical) || !live.AllowsHost(target.Hostname()) {
			return errPolicyDenied
		}
		return nil
	}

	res, err := s.get.GetPrefix(fctx, rawURL, isHTMLMediaType, checkRedirect)
	if err != nil {
		s.recordError(key, normHost, err)
		return
	}

	candidates := []string{rawURL}
	if res.FinalURL != "" && res.FinalURL != rawURL {
		candidates = append(candidates, res.FinalURL)
	}
	if Classify(res.Body, res.Header.Get("Content-Type"), candidates, res.Truncated) {
		fl.restricted = true
		s.verdicts.Set(key, verdictRestricted, verdictTTL)
		return
	}
	if res.Truncated {
		s.verdicts.Set(key, verdictNoEvidence, verdictTTL)
		return
	}
	s.verdicts.Set(key, verdictNotRestricted, verdictTTL)
}

func (s *Service) recordError(key, normHost string, err error) {
	var se *fetch.StatusError
	switch {
	case errors.As(err, &se):
		switch {
		case se.StatusCode == http.StatusForbidden, se.StatusCode == http.StatusTooManyRequests:
			// Use the host cooldown (honoring Retry-After up to 1h) as the retry
			// boundary for both the triggering URL and sibling URLs on that host.
			s.hostCooldown.Set(normHost, struct{}{}, retryAfterDuration(se.RetryAfter, s.now()))
		case se.StatusCode >= 400 && se.StatusCode < 500:
			s.verdicts.Set(key, verdictNoEvidence, verdictTTL)
		case se.StatusCode >= 500:
			s.verdicts.Set(key, verdictTransient, transientTTL)
		default:
			s.verdicts.Set(key, verdictNoEvidence, verdictTTL)
		}
	case errors.Is(err, fetch.ErrMediaType), errors.Is(err, fetch.ErrRedirectBlocked), errors.Is(err, fetch.ErrForbiddenAddr):
		s.verdicts.Set(key, verdictNoEvidence, verdictTTL)
	case errors.Is(err, context.Canceled), errors.Is(err, errPolicyDenied):
		// Never cache caller cancellations or live policy denials.
	default:
		// Timeouts and network/TLS errors enter the short failure cooldown.
		s.verdicts.Set(key, verdictTransient, transientTTL)
	}
}

func (s *Service) tryAcquire(scope, normHost string) bool {
	select {
	case s.globalSem <- struct{}{}:
	default:
		return false
	}
	s.hostMu.Lock()
	if _, busy := s.activeHosts[normHost]; busy || (scope != "" && s.activeScopes[scope] >= perScopeLimit) {
		s.hostMu.Unlock()
		<-s.globalSem
		return false
	}
	s.activeHosts[normHost] = struct{}{}
	if scope != "" {
		s.activeScopes[scope]++
	}
	s.hostMu.Unlock()
	return true
}

func (s *Service) release(scope, normHost string) {
	s.hostMu.Lock()
	delete(s.activeHosts, normHost)
	if scope != "" {
		if n := s.activeScopes[scope] - 1; n <= 0 {
			delete(s.activeScopes, scope)
		} else {
			s.activeScopes[scope] = n
		}
	}
	s.hostMu.Unlock()
	<-s.globalSem
}

func (s *Service) issueHandle(entry handleEntry) (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	handle := base64.RawURLEncoding.EncodeToString(buf[:])
	s.handles.Set(handle, entry, handleTTL)
	return handle, nil
}

func isHTMLMediaType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && strings.EqualFold(mt, "text/html")
}

func retryAfterDuration(header string, now time.Time) time.Duration {
	d := hostCooldownTTL
	header = strings.TrimSpace(header)
	if header == "" {
		return d
	}
	maxSecs := int64(maxRetryAfterTTL / time.Second)
	if secs, err := strconv.ParseInt(header, 10, 64); err == nil {
		if secs >= maxSecs {
			return maxRetryAfterTTL
		}
		if secs > 0 {
			if parsed := time.Duration(secs) * time.Second; parsed > d {
				d = parsed
			}
		}
	} else if errors.Is(err, strconv.ErrRange) && !strings.HasPrefix(header, "-") {
		return maxRetryAfterTTL
	} else if t, err := http.ParseTime(header); err == nil {
		if parsed := t.Sub(now); parsed > d {
			d = parsed
		}
	}
	if d > maxRetryAfterTTL {
		d = maxRetryAfterTTL
	}
	return d
}

// eligibleURL validates a result URL for paywall checking: public HTTPS on
// default port 443 with no credentials. It returns the fragment-stripped URL,
// a canonical deduplication key (preserving path and query), and the
// IDNA-canonicalized, www.-normalized hostname.
func eligibleURL(raw string) (cleanURL, dedupKey, normHost string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return "", "", "", false
	}
	rawHost := strings.TrimSpace(u.Hostname())
	if rawHost == "" {
		return "", "", "", false
	}
	if p := u.Port(); p != "" && p != "443" {
		return "", "", "", false
	}
	// Preserve any leading "www." label (including after IDNA maps Unicode
	// label separators like U+3002 to ".") while canonicalizing to ASCII punycode.
	fetchHost := urlnorm.ASCIIHost(rawHost)
	if fetchHost == "" {
		return "", "", "", false
	}
	if addr, err := netip.ParseAddr(fetchHost); err == nil && !fetch.IsPublic(addr) {
		return "", "", "", false
	}
	norm := strings.TrimPrefix(fetchHost, "www.")
	if norm == "" {
		return "", "", "", false
	}
	u.Scheme = "https"
	u.Host = fetchHost
	if strings.Contains(fetchHost, ":") {
		u.Host = "[" + fetchHost + "]"
	}
	u.Fragment = ""
	u.RawFragment = ""
	clean := u.String()
	dedup := normalizeComparableURL(u)
	if dedup == "" {
		return "", "", "", false
	}
	return clean, dedup, norm, true
}

func urlDigest(canonical string) string {
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}
