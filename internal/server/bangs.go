package server

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/bangs"
	"github.com/IdioticRemi/ze-search/internal/store"
)

func (s *Server) userBangs(r *http.Request) []api.Bang {
	user, err := s.store.Bangs(r.Context(), s.userID(r))
	if err != nil {
		return nil
	}
	return user
}

// GET /api/bangs?q=&limit= — search custom and built-in bangs. A query
// starting with "!" is treated as a trigger prefix (autocomplete mode).
func (s *Server) handleSearchBangs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 8
	}
	var out []api.Bang
	if strings.HasPrefix(q, "!") {
		out = s.bangs.Suggest(q, s.userBangs(r), limit)
	} else {
		out = s.bangs.Search(q, s.userBangs(r), limit)
	}
	if s.keyMode() {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=60")
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/bangs/custom
func (s *Server) handleListCustomBangs(w http.ResponseWriter, r *http.Request) {
	user, err := s.store.Bangs(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load bangs")
		return
	}
	writeJSON(w, http.StatusOK, user)
}

// PUT /api/bangs/custom
func (s *Server) handlePutCustomBang(w http.ResponseWriter, r *http.Request) {
	var in api.BangInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	in.Trigger = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(in.Trigger), "!"))
	in.Name = strings.TrimSpace(in.Name)
	in.URL = strings.TrimSpace(in.URL)
	if !bangs.ValidTrigger(in.Trigger) {
		writeError(w, http.StatusBadRequest, "invalid_trigger", "use 1–32 lowercase letters, digits, '.', '_' or '-'")
		return
	}
	u, err := url.Parse(strings.ReplaceAll(in.URL, "{q}", "q"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || !strings.Contains(in.URL, "{q}") {
		writeError(w, http.StatusBadRequest, "invalid_url", "enter an http(s) URL containing {q} where the search terms go")
		return
	}
	if in.Name == "" {
		in.Name = strings.TrimPrefix(u.Hostname(), "www.")
	}
	if err := s.store.UpsertBang(r.Context(), s.userID(r), in); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save bang")
		return
	}
	s.handleListCustomBangs(w, r)
}

// DELETE /api/bangs/custom/{trigger}
func (s *Server) handleDeleteCustomBang(w http.ResponseWriter, r *http.Request) {
	switch err := s.store.DeleteBang(r.Context(), s.userID(r), r.PathValue("trigger")); {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "bang not found")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "internal", "could not delete bang")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// GET /api/bangs/lookup?t=yt — exact trigger resolution (used to show the
// active-bang chip in the search box). 404 when unknown.
func (s *Server) handleLookupBang(w http.ResponseWriter, r *http.Request) {
	// Clients cache a 404 as "deleted", so a failed read must not look like one.
	user, err := s.store.Bangs(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load bangs")
		return
	}
	b, ok := s.bangs.Lookup(r.URL.Query().Get("t"), user)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown_bang", "no such bang")
		return
	}
	if s.keyMode() {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=60")
	}
	writeJSON(w, http.StatusOK, b)
}
