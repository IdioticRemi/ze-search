package server

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// Saved library limits. Provider text is shortened; text the owner typed is
// validated so nothing they wrote is silently cut.
const (
	savedMaxURL        = 2048
	savedMaxTitle      = 300
	savedMaxSnippet    = 600
	savedMaxShort      = 200
	savedMaxNotes      = 4000
	savedMaxTags       = 20
	savedMaxTag        = 40
	savedMaxCollection = 60
	savedMaxLookup     = 200
	savedBodyLimit     = 32 << 10
)

// savedTrigger routes `!saved` to the library unless a custom bang uses it.
const savedTrigger = "saved"

// savedBangQuery reports whether q is a `!saved` library search (the bang as
// the first or last word) and returns the remaining text. A custom bang with
// the same trigger keeps precedence.
func savedBangQuery(q string, user []api.Bang) (string, bool) {
	words := strings.Fields(q)
	if len(words) == 0 {
		return "", false
	}
	idx := -1
	switch bang := "!" + savedTrigger; {
	case strings.EqualFold(words[0], bang):
		idx = 0
	case strings.HasPrefix(words[0], "!") && len(words[0]) > 1:
		// A leading bang wins, as in bangs.Resolve ("!g cats !saved").
		return "", false
	case strings.EqualFold(words[len(words)-1], bang):
		idx = len(words) - 1
	default:
		return "", false
	}
	for _, b := range user {
		if b.Trigger == savedTrigger {
			return "", false
		}
	}
	return strings.Join(append(append([]string{}, words[:idx]...), words[idx+1:]...), " "), true
}

func savedLibraryURL(text string) string {
	if text == "" {
		return "/saved"
	}
	return "/saved?" + url.Values{"q": {text}}.Encode()
}

// savedKey is an item's stable identity: the result address (the original
// image for images), ignoring scheme, www., fragments and tracking parameters.
func savedKey(kind api.SavedKind, pageURL string, image *api.SavedImage) (string, bool) {
	raw := pageURL
	if kind == api.SavedKindImage && image != nil && image.OriginalURL != "" {
		raw = image.OriginalURL
	}
	return savedLookupKey(raw)
}

func savedLookupKey(raw string) (string, bool) {
	if len(raw) > savedMaxURL {
		return "", false
	}
	n, err := urlnorm.Parse(raw)
	if err != nil {
		return "", false
	}
	return n.Key, true
}

func cleanText(s string, max int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if utf8.RuneCountInString(s) > max {
		s = strings.TrimSpace(string([]rune(s)[:max-1])) + "…"
	}
	return s
}

// selfHosts are the names this server answers on: the request's Host and the
// configured public URL (a proxy may rewrite Host). Ports are ignored, so
// "app:443" and "app" match.
func (s *Server) selfHosts(r *http.Request) []string {
	hosts := []string{hostname(r.Host)}
	if s.cfg != nil && s.cfg.PublicURL != nil {
		hosts = append(hosts, hostname(s.cfg.PublicURL.Host))
	}
	return hosts
}

func hostname(hostport string) string {
	return strings.TrimSuffix(strings.ToLower((&url.URL{Host: hostport}).Hostname()), ".")
}

// safeHTTPURL accepts an external http(s) address. Addresses on this server
// (signed /img and /fav proxy links, app pages) expire or point back at the
// app, so they are never stored.
func safeHTTPURL(raw string, self []string) (string, bool) {
	if raw == "" || len(raw) > savedMaxURL {
		return "", false
	}
	n, err := urlnorm.Parse(raw)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(n.URL)
	if err != nil {
		return "", false
	}
	for _, h := range self {
		if h != "" && hostname(u.Host) == h {
			return "", false
		}
	}
	return n.URL, true
}

// validNotes keeps line breaks but no other control characters.
func validNotes(s string) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > savedMaxNotes {
		return "", false
	}
	for _, r := range s {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}

func validTags(in []string) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		t := strings.Join(strings.Fields(strings.TrimLeft(strings.TrimSpace(raw), "#")), " ")
		if t == "" {
			continue
		}
		if !utf8.ValidString(t) || utf8.RuneCountInString(t) > savedMaxTag || strings.ContainsAny(t, ",") || strings.IndexFunc(t, unicode.IsControl) >= 0 {
			return nil, false
		}
		k := strings.ToLower(t)
		if !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out, len(out) <= savedMaxTags
}

func validTitle(s string) (string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	return s, utf8.ValidString(s) && utf8.RuneCountInString(s) <= savedMaxTitle && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validCollectionName(s string) (string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	n := utf8.RuneCountInString(s)
	return s, utf8.ValidString(s) && n >= 1 && n <= savedMaxCollection && strings.IndexFunc(s, unicode.IsControl) < 0
}

func validCollectionIDs(ids []int64) ([]int64, bool) {
	out := []int64{}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 {
			return nil, false
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, len(out) <= store.MaxSavedCollections
}

// savedItemFromInput validates a save request and applies provider policy:
// when the result's provider forbids keeping its content, only the address and
// what the owner typed are kept (Limited).
//
// Sources come from the client: the server keeps no copy of past responses to
// check them against. Text a client attributes to a retainable provider is
// the owner's own library entry, no different from notes they typed.
func (s *Server) savedItemFromInput(in api.SavedInput, self []string) (string, api.SavedItem, string, string) {
	switch in.Kind {
	case api.SavedKindWeb, api.SavedKindNews, api.SavedKindImage, api.SavedKindPlace, api.SavedKindVideo:
	default:
		return "", api.SavedItem{}, "invalid_kind", "Unknown kind of result."
	}
	pageURL, ok := safeHTTPURL(in.URL, self)
	n, err := urlnorm.Parse(pageURL)
	if !ok || err != nil {
		return "", api.SavedItem{}, "invalid_url", "Enter an external http(s) address up to 2048 characters."
	}
	it := api.SavedItem{Kind: in.Kind, URL: n.URL, Host: n.Host}
	if in.Image != nil {
		orig, ok := safeHTTPURL(in.Image.OriginalURL, self)
		if in.Image.OriginalURL != "" && !ok {
			return "", api.SavedItem{}, "invalid_url", "The image address must be an http(s) URL."
		}
		if orig != "" {
			it.Image = &api.SavedImage{OriginalURL: orig}
			if in.Image.Width > 0 && in.Image.Width <= 1<<16 && in.Image.Height > 0 && in.Image.Height <= 1<<16 {
				it.Image.Width, it.Image.Height = in.Image.Width, in.Image.Height
			}
		}
	}
	key, ok := savedKey(in.Kind, it.URL, it.Image)
	if !ok {
		return "", api.SavedItem{}, "invalid_url", "Enter an http(s) address up to 2048 characters."
	}
	notes, ok := validNotes(in.Notes)
	if !ok {
		return "", api.SavedItem{}, "invalid_notes", "Notes can be up to 4000 characters."
	}
	tags, ok := validTags(in.Tags)
	if !ok {
		return "", api.SavedItem{}, "invalid_tags", "Use up to 20 tags of 1 to 40 characters, without commas."
	}
	colls, ok := validCollectionIDs(in.CollectionIDs)
	if !ok {
		return "", api.SavedItem{}, "unknown_collection", "Choose an existing collection."
	}
	it.Notes, it.Tags, it.CollectionIDs = notes, tags, colls

	if s.search == nil || !s.search.RetainAllowed(in.Sources) {
		// Keep the destination and the owner's own words only. Dimensions of
		// the image are provider metadata too.
		it.Limited = true
		if it.Image != nil {
			it.Image = &api.SavedImage{OriginalURL: it.Image.OriginalURL}
		}
		return key, it, "", ""
	}
	it.Title = cleanText(in.Title, savedMaxTitle)
	it.Snippet = cleanText(in.Snippet, savedMaxSnippet)
	it.Publisher = cleanText(in.Publisher, savedMaxShort)
	if in.Published != nil && !in.Published.IsZero() {
		t := in.Published.UTC()
		it.Published = &t
	}
	if p := in.Place; p != nil {
		if math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || p.Lat < -90 || p.Lat > 90 || p.Lon < -180 || p.Lon > 180 {
			return "", api.SavedItem{}, "invalid_place", "The place has invalid coordinates."
		}
		place := &api.SavedPlace{
			Lat: p.Lat, Lon: p.Lon,
			Category:     cleanText(p.Category, savedMaxShort),
			Address:      cleanText(p.Address, savedMaxShort),
			OpeningHours: cleanText(p.OpeningHours, savedMaxShort),
			Phone:        cleanText(p.Phone, 40),
		}
		if web, ok := safeHTTPURL(p.Website, self); ok {
			place.Website = web
		}
		it.Place = place
	}
	if v := in.Video; v != nil && (v.DurationSec > 0 || v.Author != "") {
		it.Video = &api.SavedVideo{Author: cleanText(v.Author, savedMaxShort)}
		if v.DurationSec > 0 && v.DurationSec < 1<<24 {
			it.Video.DurationSec = v.DurationSec
		}
	}
	return key, it, "", ""
}

func savedStoreError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "That saved item or collection no longer exists.")
	case errors.Is(err, store.ErrUnknownCollection):
		writeError(w, http.StatusBadRequest, "unknown_collection", "That collection no longer exists.")
	case errors.Is(err, store.ErrDuplicateCollection):
		writeError(w, http.StatusBadRequest, "duplicate_name", "A collection with this name already exists.")
	case errors.Is(err, store.ErrSavedLimit):
		writeError(w, http.StatusConflict, "library_full", "Your saved library is full. Remove something first.")
	default:
		writeError(w, http.StatusInternalServerError, "internal", "Couldn't update your saved library.")
	}
	return true
}

// GET /api/saved
func (s *Server) handleListSaved(w http.ResponseWriter, r *http.Request) {
	lib, err := s.store.SavedLibrary(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "Couldn't load your saved library.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, lib)
}

// POST /api/saved — idempotent: saving the same address returns the item.
func (s *Server) handleCreateSaved(w http.ResponseWriter, r *http.Request) {
	var in api.SavedInput
	if err := decodeJSONMax(r, &in, savedBodyLimit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	key, it, code, msg := s.savedItemFromInput(in, s.selfHosts(r))
	if code != "" {
		writeError(w, http.StatusBadRequest, code, msg)
		return
	}
	saved, created, err := s.store.SaveItem(r.Context(), s.userID(r), key, it)
	if savedStoreError(w, err) {
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
}

// PATCH /api/saved/{id}
func (s *Server) handleUpdateSaved(w http.ResponseWriter, r *http.Request) {
	id, ok := lensPathID(w, r)
	if !ok {
		return
	}
	var in api.SavedUpdate
	if err := decodeJSONMax(r, &in, savedBodyLimit); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if in.Title != nil {
		t, ok := validTitle(*in.Title)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_title", "Titles can be up to 300 characters.")
			return
		}
		in.Title = &t
	}
	if in.Notes != nil {
		n, ok := validNotes(*in.Notes)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_notes", "Notes can be up to 4000 characters.")
			return
		}
		in.Notes = &n
	}
	if in.Tags != nil {
		t, ok := validTags(*in.Tags)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_tags", "Use up to 20 tags of 1 to 40 characters, without commas.")
			return
		}
		in.Tags = &t
	}
	if in.CollectionIDs != nil {
		c, ok := validCollectionIDs(*in.CollectionIDs)
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown_collection", "Choose an existing collection.")
			return
		}
		in.CollectionIDs = &c
	}
	for _, ids := range []*[]int64{&in.AddCollectionIDs, &in.RemoveCollectionIDs} {
		c, ok := validCollectionIDs(*ids)
		if !ok {
			writeError(w, http.StatusBadRequest, "unknown_collection", "Choose an existing collection.")
			return
		}
		*ids = c
	}
	it, err := s.store.UpdateSavedItem(r.Context(), s.userID(r), id, in)
	if savedStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, it)
}

// DELETE /api/saved/{id}
func (s *Server) handleDeleteSaved(w http.ResponseWriter, r *http.Request) {
	id, ok := lensPathID(w, r)
	if !ok {
		return
	}
	if savedStoreError(w, s.store.DeleteSavedItem(r.Context(), s.userID(r), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// POST /api/saved/lookup — which of the visible results are saved.
func (s *Server) handleLookupSaved(w http.ResponseWriter, r *http.Request) {
	var in api.SavedLookupRequest
	if err := decodeJSONMax(r, &in, 512<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if len(in.URLs) > savedMaxLookup {
		writeError(w, http.StatusBadRequest, "too_many_urls", "Look up at most 200 addresses at once.")
		return
	}
	keys := make([]string, 0, len(in.URLs))
	keyOf := make(map[string]string, len(in.URLs))
	for _, raw := range in.URLs {
		if k, ok := savedLookupKey(raw); ok {
			keys = append(keys, k)
			keyOf[raw] = k
		}
	}
	found, err := s.store.LookupSaved(r.Context(), s.userID(r), keys)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "Couldn't check saved results.")
		return
	}
	out := api.SavedLookupResponse{Saved: []api.SavedRef{}}
	seen := map[string]bool{}
	for _, raw := range in.URLs {
		ref, ok := found[keyOf[raw]]
		if !ok || seen[raw] {
			continue
		}
		seen[raw] = true
		ref.URL = raw
		out.Saved = append(out.Saved, ref)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) decodeCollectionInput(w http.ResponseWriter, r *http.Request) (api.SavedCollectionInput, bool) {
	var in api.SavedCollectionInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return in, false
	}
	name, ok := validCollectionName(in.Name)
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_name", "Use a name with 1 to 60 characters.")
		return in, false
	}
	in.Name = name
	return in, true
}

// POST /api/saved/collections
func (s *Server) handleCreateSavedCollection(w http.ResponseWriter, r *http.Request) {
	in, ok := s.decodeCollectionInput(w, r)
	if !ok {
		return
	}
	c, err := s.store.CreateSavedCollection(r.Context(), s.userID(r), in.Name, in.ItemID)
	if savedStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusCreated, c)
}

// PUT /api/saved/collections/{id}
func (s *Server) handleRenameSavedCollection(w http.ResponseWriter, r *http.Request) {
	id, ok := lensPathID(w, r)
	if !ok {
		return
	}
	in, ok := s.decodeCollectionInput(w, r)
	if !ok {
		return
	}
	c, err := s.store.RenameSavedCollection(r.Context(), s.userID(r), id, in.Name)
	if savedStoreError(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// DELETE /api/saved/collections/{id} — the collection's items stay saved.
func (s *Server) handleDeleteSavedCollection(w http.ResponseWriter, r *http.Request) {
	id, ok := lensPathID(w, r)
	if !ok {
		return
	}
	if savedStoreError(w, s.store.DeleteSavedCollection(r.Context(), s.userID(r), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
