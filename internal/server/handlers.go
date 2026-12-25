package server

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
	"github.com/IdioticRemi/ze-search/internal/store"
	"github.com/IdioticRemi/ze-search/internal/translate"
)

const (
	maxQueryLen    = 512
	maxOmitDomains = 8
)

// userID resolves the authenticated user's internal ID (OwnerID in none mode).
func (s *Server) userID(r *http.Request) int64 { return s.principal(r).userID }

// principalScope returns the non-secret isolation scope (profileID in key mode,
// empty in none mode) used to isolate caches, flights and admission caps.
func (s *Server) principalScope(r *http.Request) string { return s.principal(r).profileID }

// GET /search?q=... — address-bar entry point: bangs redirect immediately when
// authenticated; everything else gets the SPA shell.
func (s *Server) handleSearchPage(w http.ResponseWriter, r *http.Request) {
	if s.keyMode() && !isAllowedFetchSite(r) {
		// Reject cross-site top-level GETs to /search so external pages cannot
		// trigger private custom bang redirects or same-origin #ze-boot search/AI
		// prefetches using a SameSite=Lax profile cookie.
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	p, ok := s.optionalProfile(r)
	if s.keyMode() {
		if want := strings.TrimSpace(r.URL.Query().Get("_p")); want != "" && (!ok || p.profileID != want) {
			// Profile switched between /access handoff and /search arrival: never
			// resolve another profile's custom bangs or serve ?q= for #ze-boot.
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	if !ok {
		// Unauthenticated in key mode: never resolve bangs or touch user data.
		s.serveShellNoStore(w)
		return
	}
	q := r.URL.Query().Get("q")
	// Web/News links with a valid search-scoped omit filter (such as "Find other
	// coverage") carry literal headline text, so keep !bang / !ai tokens as
	// text on direct open and reload instead of redirecting away.
	t := r.URL.Query().Get("type")
	omits := r.URL.Query()["omit"]
	qs := r.URL.Query()
	lastParam := func(key string) string {
		vals := qs[key]
		if len(vals) == 0 {
			return ""
		}
		return vals[len(vals)-1]
	}
	lastType := lastParam("type")
	nonWeb := lastType == string(provider.VerticalImages) || lastType == string(provider.VerticalMaps) || lastType == string(provider.VerticalNews) || lastType == string(provider.VerticalVideos)
	skipBangs := lastParam("compare") == "1" && !nonWeb && lastParam("page") == ""
	if !skipBangs && (t == "" || t == string(provider.VerticalWeb) || t == string(provider.VerticalNews)) && len(omits) == 1 {
		_, skipBangs = parseOmitValue(omits[0])
	}
	if !skipBangs {
		if rest, ok := stripAIBang(q); ok {
			// `!ai` is handled in-app: search for the rest and ask for an answer.
			w.Header().Set("Cache-Control", "no-store")
			target := "/"
			if rest != "" {
				params := url.Values{"q": {rest}, "ai": {"1"}}
				if _, ok := translate.Recognize(rest); ok {
					params.Set("web", "1") // asking the AI by name is explicit enough
				}
				if lens := r.URL.Query().Get("lens"); lens != "" {
					params.Set("lens", lens)
				}
				if langs := r.URL.Query()["lang"]; len(langs) == 1 && validSearchLanguage(langs[0]) {
					params.Set("lang", langs[0])
				}
				if wantProfile := strings.TrimSpace(r.URL.Query().Get("_p")); s.keyMode() && wantProfile != "" {
					params.Set("_p", wantProfile)
				}
				target = "/search?" + params.Encode()
			}
			http.Redirect(w, r, target, http.StatusFound)
			return
		}
		if strings.Contains(q, "!") {
			user, err := s.store.Bangs(r.Context(), p.userID)
			if err != nil {
				slog.Error("load bangs", "err", err)
			}
			if text, ok := savedBangQuery(q, user); ok {
				// `!saved` searches the library in the browser, never a provider.
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, savedLibraryURL(text), http.StatusFound)
				return
			}
			if target, ok := s.bangs.Resolve(q, user); ok {
				w.Header().Set("Cache-Control", "no-store")
				http.Redirect(w, r, target, http.StatusFound)
				return
			}
		}
	}
	s.serveShell(w)
}

// searchInput is the validated query of /api/search and /api/ai/answer.
type searchInput struct {
	text     string
	cursor   string
	time     api.TimeRange
	lang     string
	vertical provider.Vertical
	lens     *api.Lens
	omit     []string
	bounds   *api.MapBounds
	web      bool // "Search the web": search even if it asks for a translation
}

func validSearchLanguage(lang string) bool {
	switch lang {
	case "auto", "all", "en", "fr", "nl", "de", "es", "it", "pt", "ja":
		return true
	default:
		return false
	}
}

func resolveSearchLanguage(override, saved string) string {
	if override != "" {
		return override
	}
	if saved != "" {
		return saved
	}
	return "auto"
}

// loadLens resolves a lens id from a query or an AI follow-up body; on
// failure it writes the error and returns false.
func (s *Server) loadLens(w http.ResponseWriter, r *http.Request, raw string) (*api.Lens, bool) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_lens", "this lens no longer exists")
		return nil, false
	}
	lens, err := s.store.Lens(r.Context(), s.userID(r), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "invalid_lens", "this lens no longer exists")
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load lens")
		return nil, false
	}
	return &lens, true
}

// parseSearchInput validates q, page, time, lang, type and lens before either endpoint runs.
func (s *Server) parseSearchInput(w http.ResponseWriter, r *http.Request) (searchInput, bool) {
	qs := r.URL.Query()
	in := searchInput{text: strings.TrimSpace(qs.Get("q")), cursor: qs.Get("page"), time: api.TimeRange(qs.Get("time")), vertical: provider.VerticalWeb, web: qs.Get("web") == "1"}
	if qs.Has("lens") {
		lens, ok := s.loadLens(w, r, qs.Get("lens"))
		if !ok {
			return in, false
		}
		in.lens = lens
	}
	if qs.Has("lang") {
		langs := qs["lang"]
		if len(langs) != 1 || !validSearchLanguage(langs[0]) {
			writeError(w, http.StatusBadRequest, "invalid_lang", "unsupported language override")
			return in, false
		}
		in.lang = langs[0]
	}
	if qs.Has("omit") {
		omits := qs["omit"]
		if len(omits) != 1 {
			writeError(w, http.StatusBadRequest, "invalid_omit", "invalid excluded site filter")
			return in, false
		}
		parsed, ok := parseOmitValue(omits[0])
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_omit", "invalid excluded site filter")
			return in, false
		}
		in.omit = parsed
	}
	if t := qs.Get("type"); t != "" {
		known := make([]string, 0)
		valid := false
		for _, v := range provider.KnownVerticals() {
			known = append(known, string(v))
			if t == string(v) {
				in.vertical = v
				valid = true
			}
		}
		if !valid {
			writeError(w, http.StatusBadRequest, "invalid_type", "type must be "+strings.Join(known, " or "))
			return in, false
		}
	}
	if s.tabDisabled(in.vertical) {
		writeError(w, http.StatusNotFound, "vertical_disabled", "this tab is turned off on this installation")
		return in, false
	}
	if qs.Has("bbox") {
		bboxes := qs["bbox"]
		if in.vertical != provider.VerticalMaps || len(bboxes) != 1 {
			writeError(w, http.StatusBadRequest, "invalid_bbox", "invalid map area bounds")
			return in, false
		}
		b, err := provider.ParseBounds(bboxes[0])
		if err != nil {
			msg := "invalid map area bounds"
			if errors.Is(err, provider.ErrDatelineBounds) {
				msg = "area cannot cross the date line"
			}
			writeError(w, http.StatusBadRequest, "invalid_bbox", msg)
			return in, false
		}
		in.bounds = &b
	}
	if len(in.text) > maxQueryLen && utf8.ValidString(in.text) && translate.MayAsk(in.text) {
		// The browser cuts other long searches itself. This one it left whole,
		// because only the end says whether it asks for a translation.
		tr := s.translation(in, "") // any language holds it the same
		unknown := translate.StartsWithVerb(in.text) || len(in.text) > translate.MaxRecognized
		if tr != nil && tr.Held || !in.web && s.canTranslate() && unknown {
			writeError(w, http.StatusBadRequest, "invalid_query", "this text is too long to translate here; try a shorter part of it")
			return in, false
		}
		cut := maxQueryLen
		for !utf8.RuneStart(in.text[cut]) {
			cut--
		}
		in.text = strings.TrimSpace(in.text[:cut])
	}
	if code, msg := checkSearchText(in); code != "" {
		writeError(w, http.StatusBadRequest, code, msg)
		return in, false
	}
	return in, true
}

// checkSearchText validates q, time and lang; it returns an error code and message,
// or "" when valid. Shared with the AI follow-up body.
func checkSearchText(in searchInput) (code, msg string) {
	if in.text == "" {
		return "missing_query", "q is required"
	}
	if len(in.text) > maxQueryLen || !utf8.ValidString(in.text) {
		return "invalid_query", "query too long or not valid UTF-8"
	}
	switch in.time {
	case api.TimeRangeAny, api.TimeRangeDay, api.TimeRangeWeek, api.TimeRangeMonth, api.TimeRangeYear:
	default:
		return "invalid_time", "time must be day, week, month or year"
	}
	if in.lang != "" && !validSearchLanguage(in.lang) {
		return "invalid_lang", "unsupported language override"
	}
	return "", ""
}

// runSearch applies the user's prefs and domain rules. Responses are cached
// by the search service, so the AI answer reuses the results the page shows.
func (s *Server) runSearch(ctx context.Context, r *http.Request, in searchInput, forAI bool) (*api.SearchResponse, error) {
	resp, _, err := s.runSearchWithPolicy(ctx, r, in, forAI)
	return resp, err
}

func (s *Server) runSearchWithPolicy(ctx context.Context, r *http.Request, in searchInput, forAI bool) (*api.SearchResponse, paywall.Policy, error) {
	p := s.principal(r)
	uid := p.userID
	prefs, err := s.store.Prefs(ctx, uid)
	if err != nil {
		if s.keyMode() {
			return nil, paywall.Policy{}, err
		}
		slog.Error("load prefs", "err", err)
		prefs = store.DefaultPrefs()
	}
	// Every search and AI answer passes here, so this is what keeps a clear
	// translation request from all providers.
	translation := s.translation(in, prefs.TranslateTo)
	if translation != nil && translation.Held {
		return &api.SearchResponse{Query: in.text, Results: []api.Result{}, Answers: []api.Answer{}, Suggestions: []string{}, Corrections: []string{}, Degraded: []api.Degraded{}, Translation: translation}, paywall.Policy{}, nil
	}
	rules, err := s.store.DomainRules(ctx, uid)
	if err != nil {
		if s.keyMode() {
			return nil, paywall.Policy{}, err
		}
		slog.Error("load domain rules", "err", err)
	}
	tags, err := s.store.DomainTags(ctx, uid)
	if err != nil {
		if s.keyMode() {
			return nil, paywall.Policy{}, err
		}
		slog.Error("load site tags", "err", err)
	}
	policy := s.paywallPolicyFrom(prefs, rules, tags)
	text, near := in.text, false
	var lensDomains []string
	if in.lens != nil {
		if in.vertical == provider.VerticalWeb || in.vertical == provider.VerticalImages {
			lensDomains = in.lens.Domains
			text = rewriteLensQuery(text, lensDomains)
		}
	}
	homeArea := prefs.HomeArea
	if in.vertical == provider.VerticalMaps {
		if in.bounds != nil {
			var wasNear bool
			text, wasNear = stripNearbyPhrase(text)
			// An explicit viewport replaces "near me": never send or apply the
			// home location as a proximity filter for bounded area searches.
			if wasNear {
				homeArea = nil
			}
			if wasNear && text == "" {
				if !s.search.CanSearchBoundedMaps() {
					return nil, policy, search.ErrBoundedMapsUnsupported
				}
				out := &api.SearchResponse{Query: in.text, Results: []api.Result{}, Answers: []api.Answer{}, Suggestions: []string{}, Corrections: []string{}, Degraded: []api.Degraded{}}
				return out, policy, nil
			}
		} else {
			label := ""
			if prefs.HomeArea != nil {
				label = prefs.HomeArea.Label
			}
			text, near = nearbyQuery(text, label)
			if near && text == "" {
				out := &api.SearchResponse{Query: in.text, Results: []api.Result{}, Answers: []api.Answer{}, Suggestions: []string{}, Corrections: []string{}, Degraded: []api.Degraded{}}
				if prefs.HomeArea == nil {
					out.Hint = "home_area_required"
				}
				return out, policy, nil
			}
		}
	}
	var omitDomains []string
	if in.vertical == provider.VerticalWeb || in.vertical == provider.VerticalNews {
		omitDomains = in.omit
	}
	resp, err := s.search.Search(ctx, search.Request{
		Scope:       p.profileID,
		Text:        text,
		Vertical:    in.vertical,
		Cursor:      in.cursor,
		Language:    resolveSearchLanguage(in.lang, prefs.Language),
		SafeSearch:  prefs.SafeSearch,
		TimeRange:   in.time,
		Bounds:      in.bounds,
		Rules:       rules,
		Tags:        tags,
		TagEffects:  prefs.TagEffects,
		Lists:       policy.Lists,
		HomeArea:    homeArea,
		NearMe:      near,
		LensDomains: lensDomains,
		OmitDomains: omitDomains,

		HideInstanceNames: s.keyMode(),
		ForAI:             forAI,
	})
	if err != nil {
		return nil, policy, err
	}
	cp := *resp
	cp.Query = in.text
	if in.vertical == provider.VerticalWeb && in.cursor == "" {
		cp.Translation = translation
	}
	if len(lensDomains) > 0 && text != in.text {
		cp.Corrections = cleanLensSuggestions(resp.Corrections, in.text, text)
		cp.Suggestions = cleanLensSuggestions(resp.Suggestions, in.text, text)
	}
	return &cp, policy, nil
}

func writeSearchError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, search.ErrBadCursor):
		writeError(w, http.StatusBadRequest, "invalid_page", "invalid page cursor")
	case errors.Is(err, search.ErrBadBounds):
		msg := "invalid map area bounds"
		if errors.Is(err, provider.ErrDatelineBounds) {
			msg = "area cannot cross the date line"
		}
		writeError(w, http.StatusBadRequest, "invalid_bbox", msg)
	case errors.Is(err, search.ErrBoundedMapsUnsupported):
		writeError(w, http.StatusNotImplemented, "area_search_unsupported", "area search requires a configured bounded maps provider (such as Nominatim)")
	case errors.Is(err, search.ErrNoProviders):
		writeError(w, http.StatusServiceUnavailable, "no_providers", "no search provider is configured")
	case errors.Is(err, context.Canceled):
		// client went away
	case errors.Is(err, context.DeadlineExceeded):
		slog.Warn("search failed", "reason", "deadline_exceeded")
		writeError(w, http.StatusGatewayTimeout, "timeout", "search timed out")
	case errors.Is(err, search.ErrAllFailed):
		// Never log raw err: upstream errors must not echo provider hosts or queries.
		slog.Warn("search failed", "reason", "all_providers_failed")
		writeError(w, http.StatusBadGateway, "upstream_unavailable", "search providers are not responding")
	default:
		reason := "internal"
		if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrInvalidCredential) {
			reason = "store_error"
		}
		slog.Error("search failed", "reason", reason)
		writeError(w, http.StatusInternalServerError, "internal", "could not complete search")
	}
}

// GET /api/search?q=&page=&time=
func (s *Server) handleSearchAPI(w http.ResponseWriter, r *http.Request) {
	scope := s.principalScope(r)
	if s.keyMode() {
		if want := strings.TrimSpace(r.URL.Query().Get("_p")); want != "" && want != scope {
			writeError(w, http.StatusConflict, "profile_mismatch", "your session switched to another profile; reload to continue")
			return
		}
	}
	in, ok := s.parseSearchInput(w, r)
	if !ok {
		return
	}
	resp, policy, err := s.runSearchWithPolicy(r.Context(), r, in, false)
	if err != nil {
		writeSearchError(w, err)
		return
	}
	if in.vertical == provider.VerticalImages {
		resp = s.proxyImages(resp, scope)
	}
	if in.vertical == provider.VerticalVideos {
		resp = s.proxyVideos(resp, scope)
	}
	resp = s.proxyInfobox(resp, scope)
	if s.paywalls != nil && (in.vertical == provider.VerticalWeb || in.vertical == provider.VerticalNews) {
		resp = s.paywalls.AttachHandlesScoped(s.userID(r), scope, in.vertical, resp, policy)
	}
	if in.vertical == provider.VerticalWeb || in.vertical == provider.VerticalNews {
		resp = s.peek.Sign(scope, resp)
	}
	if scope != "" {
		w.Header().Set(profileHeaderName, scope)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

// proxyImages points image URLs at the signed same-origin proxy. The
// response may be shared with the search cache, so results and their image
// payloads are copied, never mutated.
func (s *Server) proxyImages(resp *api.SearchResponse, scope string) *api.SearchResponse {
	cp := *resp
	cp.Results = make([]api.Result, 0, len(resp.Results))
	for _, r := range resp.Results {
		if r.Image == nil {
			continue
		}
		img := *r.Image
		img.Thumbnail = s.images.URLScoped(scope, imgproxy.Thumb, r.Image.Thumbnail)
		img.Src = s.images.URLScoped(scope, imgproxy.Full, r.Image.Src)
		if img.Thumbnail == "" {
			continue
		}
		r.Image = &img
		cp.Results = append(cp.Results, r)
	}
	return &cp
}

// Videos without thumbnails still belong in the list. Copy payloads before
// signing so a cache hit never signs an already proxied URL.
func (s *Server) proxyVideos(resp *api.SearchResponse, scope string) *api.SearchResponse {
	cp := *resp
	cp.Results = make([]api.Result, len(resp.Results))
	copy(cp.Results, resp.Results)
	for i, r := range cp.Results {
		if r.Video == nil {
			continue
		}
		video := *r.Video
		video.Thumbnail = s.images.URLScoped(scope, imgproxy.Thumb, video.Thumbnail)
		cp.Results[i].Video = &video
	}
	return &cp
}

// proxyInfobox signs the infobox photo for this profile, on a copy like
// proxyVideos.
func (s *Server) proxyInfobox(resp *api.SearchResponse, scope string) *api.SearchResponse {
	if resp.Infobox == nil || resp.Infobox.Image == "" {
		return resp
	}
	cp, box := *resp, *resp.Infobox
	box.Image = s.images.URLScoped(scope, imgproxy.Thumb, box.Image)
	cp.Infobox = &box
	return &cp
}

// GET /img?m=&u=&s= — signed image proxy (see internal/imgproxy).
func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	// Images are only for our own pages: refuse cross-site embedding before
	// doing any outbound work (the signature alone doesn't prevent replay).
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	qs := r.URL.Query()
	mode, raw := imgproxy.Mode(qs.Get("m")), qs.Get("u")
	scope := s.principalScope(r)
	sig := qs.Get("s")
	if err := s.images.VerifyScoped(scope, mode, raw, sig); err != nil {
		// Preserve compatibility with pre-upgrade signed media URLs strictly for
		// the migrated owner profile; other profiles never accept unscoped URLs.
		if !s.keyMode() || s.principal(r).userID != store.OwnerID || s.images.Verify(mode, raw, sig) != nil {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
	}
	img, err := s.images.GetScoped(r.Context(), scope, mode, raw)
	if err != nil {
		// Never log err: fetch errors embed the image URL.
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", img.ContentType)
	if s.keyMode() || imgproxy.Uncacheable(raw) {
		h.Set("Cache-Control", "private, no-store")
	} else {
		h.Set("Cache-Control", "private, max-age=86400")
	}
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Write(img.Data)
}

// GET /suggest?q= — OpenSearch suggestions format, also used by the app.
// Always answers with a valid (possibly empty) suggestion list. Unauthenticated
// requests in key mode immediately return empty suggestions without outbound work.
func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	list := []string{}
	if !s.keyMode() || isAllowedFetchSite(r) {
		p, ok := s.optionalProfile(r)
		if ok {
			prefs, err := s.store.Prefs(r.Context(), p.userID)
			if err == nil {
				t := strings.TrimSpace(q)
				if strings.HasPrefix(t, "!") && !strings.Contains(t, " ") {
					// In key mode, honor prefs.Suggestions for bang completion too;
					// in none mode preserve local bang completion regardless.
					if !s.keyMode() || prefs.Suggestions {
						userBangs, _ := s.store.Bangs(r.Context(), p.userID)
						for _, b := range s.bangs.Suggest(t, userBangs, 8) {
							list = append(list, "!"+b.Trigger)
						}
					}
				} else if q != "" && len(q) <= maxQueryLen && !strings.HasPrefix(t, "!") && prefs.Suggestions && !looksSensitive(q) && !translate.StartsWithVerb(q) && !s.asksToTranslate(q, prefs.TranslateTo) {
					if got, err := s.search.SuggestScoped(r.Context(), p.profileID, q); err == nil {
						list = got
					}
				}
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
	scope := s.principalScope(r)
	if s.keyMode() {
		// A delayed icon load from another profile's results must not fetch
		// under the profile another tab switched to.
		if want := strings.TrimSpace(r.URL.Query().Get("_p")); want != "" && want != scope {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
	}
	get, missTTL := s.favicon.GetScoped, "private, max-age=3600"
	if s.keyMode() {
		missTTL = "no-store"
	}
	if r.URL.Query().Get("cached") == "1" {
		// A miss may become a hit once the icon is fetched elsewhere.
		get, missTTL = s.favicon.CachedScoped, "no-store"
	}
	data, ct, err := get(r.Context(), scope, r.PathValue("host"))
	if err != nil {
		w.Header().Set("Cache-Control", missTTL)
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	if s.keyMode() {
		h.Set("Cache-Control", "private, no-store")
	} else {
		h.Set("Cache-Control", "private, max-age=604800")
	}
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
	p.TagLists = knownLists(p.TagLists)
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handlePutPrefs(w http.ResponseWriter, r *http.Request) {
	var p api.Prefs
	var raw json.RawMessage
	if err := decodeJSON(r, &raw); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	// encoding/json replaces invalid UTF-8 in strings; reject it before decode.
	if !utf8.Valid(raw) {
		writeError(w, http.StatusBadRequest, "invalid_prefs", "preferences must be valid UTF-8")
		return
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if p.SafeSearch < 0 || p.SafeSearch > 2 || !langRe.MatchString(p.Language) {
		writeError(w, http.StatusBadRequest, "invalid_prefs", "invalid safeSearch or language")
		return
	}
	for tag, effect := range p.TagEffects {
		if !validTagEffect(tag, effect) {
			writeError(w, http.StatusBadRequest, "invalid_prefs", "invalid site tag effect")
			return
		}
	}
	if p.TranslateTo != "" && !slices.Contains(translate.Languages, p.TranslateTo) {
		writeError(w, http.StatusBadRequest, "invalid_prefs", "invalid translation language")
		return
	}
	if p.TagEffects == nil {
		p.TagEffects = make(map[api.DomainTag]api.TagEffect)
	}
	for tag, effect := range store.DefaultPrefs().TagEffects {
		if _, ok := p.TagEffects[tag]; !ok {
			p.TagEffects[tag] = effect
		}
	}
	// Tabs opened before newer prefs existed, or unrelated settings saves, omit
	// tagLists / articlePaywallCheck / shortcuts / peek / frontends / weather / translateTo: preserve stored values atomically in the
	// store write transaction so concurrent cross-device opt-outs are never lost.
	var fields map[string]json.RawMessage
	json.Unmarshal(raw, &fields)
	_, hasTagLists := fields["tagLists"]
	_, hasPaywallCheck := fields["articlePaywallCheck"]
	_, hasPeek := fields["peek"]
	_, hasWeather := fields["weather"]
	_, hasTranslateTo := fields["translateTo"]
	if hasPaywallCheck && !validArticlePaywallCheck(p.ArticlePaywallCheck) {
		writeError(w, http.StatusBadRequest, "invalid_prefs", "invalid article paywall check setting")
		return
	}
	_, hasShortcuts := fields["shortcuts"]
	if hasShortcuts {
		shortcuts, problem := cleanShortcuts(p.Shortcuts)
		if problem != "" {
			writeError(w, http.StatusBadRequest, "invalid_prefs", problem)
			return
		}
		p.Shortcuts = shortcuts
	}
	_, hasFrontends := fields["frontends"]
	if hasFrontends {
		frontends, problem := cleanFrontends(p.Frontends)
		if problem != "" {
			writeError(w, http.StatusBadRequest, "invalid_prefs", problem)
			return
		}
		p.Frontends = frontends
	}
	if hasTagLists {
		p.TagLists = knownLists(p.TagLists)
	}
	if p.HomeArea != nil {
		h := p.HomeArea
		h.Label = strings.TrimSpace(h.Label)
		h.CountryCode = strings.ToLower(strings.TrimSpace(h.CountryCode))
		if !validHomeArea(*h) {
			writeError(w, http.StatusBadRequest, "invalid_prefs", "invalid home area")
			return
		}
	}
	saved, err := s.store.UpdatePrefs(r.Context(), s.userID(r), p, store.PreservePrefs{TagLists: !hasTagLists, ArticlePaywallCheck: !hasPaywallCheck, Shortcuts: !hasShortcuts, Peek: !hasPeek, Frontends: !hasFrontends, Weather: !hasWeather, TranslateTo: !hasTranslateTo})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save preferences")
		return
	}
	saved.TagLists = knownLists(saved.TagLists)
	writeJSON(w, http.StatusOK, saved)
}

func validHomeArea(h api.HomeArea) bool {
	if !utf8.ValidString(h.Label) || utf8.RuneCountInString(h.Label) < 1 || utf8.RuneCountInString(h.Label) > 80 ||
		math.IsNaN(h.Lat) || math.IsInf(h.Lat, 0) || math.Abs(h.Lat) > 90 ||
		math.IsNaN(h.Lon) || math.IsInf(h.Lon, 0) || math.Abs(h.Lon) > 180 {
		return false
	}
	for _, c := range h.Label + h.Country {
		if unicode.IsControl(c) {
			return false
		}
	}
	if !utf8.ValidString(h.Country) || utf8.RuneCountInString(h.Country) > 80 {
		return false
	}
	if h.CountryCode != "" && (len(h.CountryCode) != 2 || h.CountryCode[0] < 'a' || h.CountryCode[0] > 'z' || h.CountryCode[1] < 'a' || h.CountryCode[1] > 'z') {
		return false
	}
	return true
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
	if in.Action != api.DomainActionBlock && in.Action != api.DomainActionLower && in.Action != api.DomainActionRaise && in.Action != api.DomainActionPin {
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
	return strings.TrimPrefix(favicon.NormalizeHost(urlnorm.ASCIIHost(s)), "www.")
}

// normalizeOmitHost validates and normalizes a single canonical hostname for
// the omit filter, preserving any remaining leading labels (matching
// HostPolicy) and rejecting URLs, ports, paths, percent-escapes and bad hosts.
func normalizeOmitHost(raw string) string {
	if raw == "" || raw != strings.TrimSpace(raw) || strings.ContainsAny(raw, " \t\r\n:/?#@\\%") || strings.HasSuffix(raw, "..") {
		return ""
	}
	return favicon.NormalizeHost(urlnorm.ASCIIHost(raw))
}

// parseOmitValue parses a comma-separated list of omitted hostnames, returning
// deduplicated canonical hosts in sorted order, capped at maxOmitDomains.
func parseOmitValue(raw string) ([]string, bool) {
	if raw == "" || len(raw) > 2048 {
		return nil, false
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		host := normalizeOmitHost(part)
		if host == "" {
			return nil, false
		}
		if _, dup := seen[host]; dup {
			continue
		}
		if len(out) >= maxOmitDomains {
			return nil, false
		}
		seen[host] = struct{}{}
		out = append(out, host)
	}
	slices.Sort(out)
	return out, true
}

// stripAIBang removes a leading or trailing `!ai` token.
func stripAIBang(q string) (string, bool) {
	words := strings.Fields(q)
	if len(words) == 0 {
		return "", false
	}
	switch {
	case strings.EqualFold(words[0], "!ai"):
		return strings.Join(words[1:], " "), true
	case strings.EqualFold(words[len(words)-1], "!ai"):
		return strings.Join(words[:len(words)-1], " "), true
	}
	return "", false
}

func (s *Server) handleVerticals(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	out := make([]api.Vertical, 0)
	for _, v := range s.search.AvailableVerticals() {
		if !s.tabDisabled(v) {
			out = append(out, v)
		}
	}
	mapArea := !s.tabDisabled(api.VerticalMaps) && s.search.CanSearchBoundedMaps()
	writeJSON(w, http.StatusOK, api.VerticalsResponse{Verticals: out, MapAreaSearch: mapArea})
}
