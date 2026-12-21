package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const maxCompareSources = 32

// GET /api/compare/sources — lists enabled Web provider instances without
// calling any upstream or exposing configuration/secrets/endpoints.
func (s *Server) handleCompareSources(w http.ResponseWriter, r *http.Request) {
	scope := s.principalScope(r)
	if scope != "" {
		w.Header().Set(profileHeaderName, scope)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, api.CompareSourcesResponse{
		Sources: s.search.CompareSources(s.keyMode()),
	})
}

// POST /api/compare — runs an isolated first-page Web comparison across the
// explicitly selected source IDs.
func (s *Server) handleCompare(w http.ResponseWriter, r *http.Request) {
	scope := s.principalScope(r)
	var req api.CompareRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	in := searchInput{
		text: strings.TrimSpace(req.Q),
		time: req.Time,
		lang: strings.TrimSpace(req.Lang),
	}
	if code, msg := checkSearchText(in); code != "" {
		writeError(w, http.StatusBadRequest, code, msg)
		return
	}
	if req.Lens != "" {
		lens, ok := s.loadLens(w, r, req.Lens)
		if !ok {
			return
		}
		in.lens = lens
	}
	if req.Omit != "" {
		parsed, ok := parseOmitValue(req.Omit)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_omit", "invalid excluded site filter")
			return
		}
		in.omit = parsed
	}
	if len(req.SourceIDs) == 0 || len(req.SourceIDs) > maxCompareSources {
		writeError(w, http.StatusBadRequest, "invalid_source", "select at least one available Web source")
		return
	}

	p := s.principal(r)
	uid := p.userID
	ctx := r.Context()
	prefs, err := s.store.Prefs(ctx, uid)
	if err != nil {
		if s.keyMode() {
			writeSearchError(w, err)
			return
		}
		slog.Error("load prefs", "err", err)
		prefs = store.DefaultPrefs()
	}
	rules, err := s.store.DomainRules(ctx, uid)
	if err != nil {
		if s.keyMode() {
			writeSearchError(w, err)
			return
		}
		slog.Error("load domain rules", "err", err)
	}
	tags, err := s.store.DomainTags(ctx, uid)
	if err != nil {
		if s.keyMode() {
			writeSearchError(w, err)
			return
		}
		slog.Error("load site tags", "err", err)
	}
	policy := s.paywallPolicyFrom(prefs, rules, tags)
	text := in.text
	var lensDomains []string
	if in.lens != nil {
		lensDomains = in.lens.Domains
		text = rewriteLensQuery(text, lensDomains)
	}

	resp, err := s.search.Compare(ctx, search.CompareRequest{
		Scope:             p.profileID,
		Text:              text,
		Language:          resolveSearchLanguage(in.lang, prefs.Language),
		SafeSearch:        prefs.SafeSearch,
		TimeRange:         in.time,
		Rules:             rules,
		Tags:              tags,
		TagEffects:        prefs.TagEffects,
		Lists:             policy.Lists,
		LensDomains:       lensDomains,
		OmitDomains:       in.omit,
		HideInstanceNames: s.keyMode(),
		SourceIDs:         req.SourceIDs,
		OptInSourceIDs:    req.OptInSourceIDs,
	})
	if err != nil {
		switch {
		case errors.Is(err, search.ErrCompareSourceChanged):
			writeError(w, http.StatusConflict, "source_changed", "one or more selected sources now require explicit opt-in; review your selection and try again")
		case errors.Is(err, search.ErrInvalidCompareSource):
			writeError(w, http.StatusBadRequest, "invalid_source", "one or more selected sources are no longer available")
		case errors.Is(err, search.ErrNoProviders):
			writeError(w, http.StatusServiceUnavailable, "no_providers", "no search provider is configured")
		case errors.Is(err, context.Canceled):
			// client went away
		default:
			writeSearchError(w, err)
		}
		return
	}
	resp.Query = in.text
	if scope != "" {
		w.Header().Set(profileHeaderName, scope)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}
