package server

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const maxQueryLen = 512

// userID resolves the requesting user. Only the owner exists while
// ZE_AUTH=none; session/proxy auth will plug in here.
func (s *Server) userID(*http.Request) int64 { return store.OwnerID }

// GET /search?q=... — address-bar entry point: bangs redirect immediately,
// everything else gets the SPA shell (whose boot script starts the API call).
func (s *Server) handleSearchPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if strings.Contains(q, "!") {
		user, err := s.store.Bangs(r.Context(), s.userID(r))
		if err != nil {
			slog.Error("load bangs", "err", err)
		}
		if target, ok := s.bangs.Resolve(q, user); ok {
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
	}
	s.serveShell(w)
}

// GET /api/search?q=&page=&time=
func (s *Server) handleSearchAPI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	qs := r.URL.Query()
	text := strings.TrimSpace(qs.Get("q"))
	if text == "" {
		writeError(w, http.StatusBadRequest, "missing_query", "q is required")
		return
	}
	if len(text) > maxQueryLen || !utf8.ValidString(text) {
		writeError(w, http.StatusBadRequest, "invalid_query", "query too long or not valid UTF-8")
		return
	}
	tr := api.TimeRange(qs.Get("time"))
	switch tr {
	case api.TimeRangeAny, api.TimeRangeDay, api.TimeRangeWeek, api.TimeRangeMonth, api.TimeRangeYear:
	default:
		writeError(w, http.StatusBadRequest, "invalid_time", "time must be day, week, month or year")
		return
	}

	uid := s.userID(r)
	prefs, err := s.store.Prefs(ctx, uid)
	if err != nil {
		slog.Error("load prefs", "err", err)
		prefs = store.DefaultPrefs()
	}
	rules, err := s.store.DomainRules(ctx, uid)
	if err != nil {
		slog.Error("load domain rules", "err", err)
	}
	var blocked []string
	for _, rule := range rules {
		if rule.Action == api.DomainActionBlock {
			blocked = append(blocked, rule.Domain)
		}
	}

	resp, err := s.search.Search(ctx, search.Request{
		Text:           text,
		Vertical:       provider.VerticalWeb,
		Cursor:         qs.Get("page"),
		Language:       prefs.Language,
		SafeSearch:     prefs.SafeSearch,
		TimeRange:      tr,
		BlockedDomains: blocked,
	})
	switch {
	case err == nil:
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, resp)
	case errors.Is(err, search.ErrBadCursor):
		writeError(w, http.StatusBadRequest, "invalid_page", "invalid page cursor")
	case errors.Is(err, search.ErrNoProviders):
		writeError(w, http.StatusServiceUnavailable, "no_providers", "no search provider is configured")
	case errors.Is(err, context.Canceled):
		// client went away
	default:
		slog.Warn("search failed", "err", err)
		writeError(w, http.StatusBadGateway, "upstream_unavailable", "search providers are not responding")
	}
}

// GET /suggest?q= — OpenSearch suggestions format, also used by the app.
// Always answers with a valid (possibly empty) suggestion list.
func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	list := []string{}
	if t := strings.TrimSpace(q); strings.HasPrefix(t, "!") && !strings.Contains(t, " ") {
		// Address-bar bang completion: "!yo" → "!yt", "!youtube"...
		for _, b := range s.bangs.Suggest(t, s.userBangs(r), 8) {
			list = append(list, "!"+b.Trigger)
		}
	} else if q != "" && len(q) <= maxQueryLen && !strings.HasPrefix(t, "!") {
		prefs, err := s.store.Prefs(r.Context(), s.userID(r))
		if err == nil && prefs.Suggestions {
			if got, err := s.search.Suggest(r.Context(), q); err == nil {
				list = got
			}
		}
	}
	w.Header().Set("Content-Type", "application/x-suggestions+json")
	w.Header().Set("Cache-Control", "private, no-store")
	json.NewEncoder(w).Encode([]any{q, list})
}

// GET /opensearch.xml
func (s *Server) handleOpenSearch(w http.ResponseWriter, _ *http.Request) {
	base := s.cfg.PublicURL.String()
	type urlEl struct {
		Type     string `xml:"type,attr"`
		Method   string `xml:"method,attr,omitempty"`
		Rel      string `xml:"rel,attr,omitempty"`
		Template string `xml:"template,attr"`
	}
	type image struct {
		Width  int    `xml:"width,attr"`
		Height int    `xml:"height,attr"`
		Type   string `xml:"type,attr"`
		URL    string `xml:",chardata"`
	}
	doc := struct {
		XMLName       xml.Name `xml:"OpenSearchDescription"`
		NS            string   `xml:"xmlns,attr"`
		MozNS         string   `xml:"xmlns:moz,attr"`
		ShortName     string   `xml:"ShortName"`
		Description   string   `xml:"Description"`
		InputEncoding string   `xml:"InputEncoding"`
		Image         image    `xml:"Image"`
		URLs          []urlEl  `xml:"Url"`
		SearchForm    string   `xml:"moz:SearchForm"`
	}{
		NS:            "http://a9.com/-/spec/opensearch/1.1/",
		MozNS:         "http://www.mozilla.org/2006/browser/search/",
		ShortName:     "ze-search",
		Description:   "Private search aggregator",
		InputEncoding: "UTF-8",
		Image:         image{Width: 64, Height: 64, Type: "image/svg+xml", URL: base + "/favicon.svg"},
		URLs: []urlEl{
			{Type: "text/html", Method: "get", Template: base + "/search?q={searchTerms}"},
			{Type: "application/x-suggestions+json", Method: "get", Template: base + "/suggest?q={searchTerms}"},
			{Type: "application/opensearchdescription+xml", Rel: "self", Template: base + "/opensearch.xml"},
		},
		SearchForm: base + "/",
	}
	w.Header().Set("Content-Type", "application/opensearchdescription+xml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write([]byte(xml.Header))
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	enc.Encode(doc)
}

// GET /fav/{host}
func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	get, missTTL := s.favicon.Get, "private, max-age=3600"
	if r.URL.Query().Get("cached") == "1" {
		// A miss may become a hit once the icon is fetched elsewhere.
		get, missTTL = s.favicon.Cached, "no-store"
	}
	data, ct, err := get(r.Context(), r.PathValue("host"))
	if err != nil {
		w.Header().Set("Cache-Control", missTTL)
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "private, max-age=604800")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Write(data)
}

// ---- prefs ----

var langRe = regexp.MustCompile(`^(auto|all|[a-z]{2,3}(-[A-Za-z0-9]{2,8})*)$`)

func (s *Server) handleGetPrefs(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.Prefs(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load preferences")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePutPrefs(w http.ResponseWriter, r *http.Request) {
	var p api.Prefs
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if p.SafeSearch < 0 || p.SafeSearch > 2 || !langRe.MatchString(p.Language) {
		writeError(w, http.StatusBadRequest, "invalid_prefs", "invalid safeSearch or language")
		return
	}
	if err := s.store.SetPrefs(r.Context(), s.userID(r), p); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save preferences")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// ---- domain rules ----

func (s *Server) handleListDomainRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.DomainRules(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load domain rules")
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) handleCreateDomainRule(w http.ResponseWriter, r *http.Request) {
	var in api.DomainRuleInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	domain := normalizeDomainInput(in.Domain)
	if domain == "" {
		writeError(w, http.StatusBadRequest, "invalid_domain", "enter a domain like example.com")
		return
	}
	if in.Action != api.DomainActionBlock {
		writeError(w, http.StatusBadRequest, "invalid_action", "unsupported action")
		return
	}
	rule, err := s.store.UpsertDomainRule(r.Context(), s.userID(r), domain, in.Action)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save rule")
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleDeleteDomainRule(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_id", "invalid id")
		return
	}
	switch err := s.store.DeleteDomainRule(r.Context(), s.userID(r), id); {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "rule not found")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "could not delete rule")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// normalizeDomainInput accepts "example.com", "www.example.com" or a pasted URL.
func normalizeDomainInput(s string) string {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Hostname()
		}
	}
	return strings.TrimPrefix(favicon.NormalizeHost(s), "www.")
}
