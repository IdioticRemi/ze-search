package server

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/store"
)

var siteOperator = regexp.MustCompile(`(?i)\bsite:`)

func rewriteLensQuery(text string, domains []string) string {
	if siteOperator.MatchString(text) || len(domains) == 0 {
		return text
	}
	filters := make([]string, 0, len(domains))
	for _, domain := range domains {
		filters = append(filters, "site:"+domain)
	}
	rewritten := text + " " + strings.Join(filters, " OR ")
	// Never truncate a domain or silently search only part of a lens. The
	// post-filter still guarantees the scope when long inputs cannot be rewritten.
	if len(rewritten) > 900 {
		return text
	}
	return rewritten
}

// Engines can echo the injected suffix in spelling corrections and related
// queries. Strip only that exact suffix; omit ambiguous operators rather than
// turning provider syntax into the owner's next search text.
func cleanLensSuggestions(entries []string, display, rewritten string) []string {
	normalize := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	display = normalize(display)
	suffix := strings.TrimPrefix(normalize(rewritten), display)
	out := make([]string, 0, len(entries))
	seen := map[string]bool{}
	for _, entry := range entries {
		entry = strings.TrimSpace(strings.TrimSuffix(normalize(entry), suffix))
		if entry == "" || strings.EqualFold(entry, display) || siteOperator.MatchString(entry) || seen[entry] {
			continue
		}
		seen[entry] = true
		out = append(out, entry)
	}
	return out
}

func (s *Server) handleListLenses(w http.ResponseWriter, r *http.Request) {
	lenses, err := s.store.Lenses(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, 500, "internal", "could not load lenses")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, lenses)
}

func (s *Server) handleSaveLens(w http.ResponseWriter, r *http.Request) {
	var in api.LensInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, 400, "invalid_body", err.Error())
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if !utf8.ValidString(in.Name) || utf8.RuneCountInString(in.Name) < 1 || utf8.RuneCountInString(in.Name) > 30 {
		writeError(w, 400, "invalid_name", "Use a name with 1 to 30 characters.")
		return
	}
	if len(in.Domains) < 1 || len(in.Domains) > 10 {
		writeError(w, 400, "invalid_domains", "Enter 1 to 10 domains, one per line.")
		return
	}
	domains := []string{}
	seen := map[string]bool{}
	for _, raw := range in.Domains {
		domain := normalizeDomainInput(raw)
		if domain == "" {
			writeError(w, 400, "invalid_domains", "Enter domains like example.com or paste URLs.")
			return
		}
		if !seen[domain] {
			domains = append(domains, domain)
			seen[domain] = true
		}
	}
	in.Domains = domains
	var lens api.Lens
	var err error
	if r.Method == http.MethodPost {
		lens, err = s.store.CreateLens(r.Context(), s.userID(r), in)
	} else {
		id, valid := lensPathID(w, r)
		if !valid {
			return
		}
		lens, err = s.store.UpdateLens(r.Context(), s.userID(r), id, in)
	}
	if lensStoreError(w, err) {
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	writeJSON(w, status, lens)
}

func lensPathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, 400, "invalid_id", "invalid id")
		return 0, false
	}
	return id, true
}

func lensStoreError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, store.ErrDuplicateLens):
		writeError(w, 400, "duplicate_name", "A lens with this name already exists.")
	case errors.Is(err, store.ErrNotFound):
		writeError(w, 404, "not_found", "lens not found")
	case err != nil:
		writeError(w, 500, "internal", "could not save lens")
	default:
		return false
	}
	return true
}

func (s *Server) handleDeleteLens(w http.ResponseWriter, r *http.Request) {
	id, ok := lensPathID(w, r)
	if !ok {
		return
	}
	if lensStoreError(w, s.store.DeleteLens(r.Context(), s.userID(r), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
