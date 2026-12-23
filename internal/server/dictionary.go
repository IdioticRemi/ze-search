package server

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/dictionary"
)

// maxDefineLen is in characters. The longest dictionary entry has 71.
const maxDefineLen = 80

// handleDefine looks a word up in the bundled dictionary. The lookup is local:
// no provider or site is contacted, and the word is never logged. It comes in
// the body to keep it out of reverse proxy logs and browser caches as well.
func (s *Server) handleDefine(w http.ResponseWriter, r *http.Request) {
	var in api.DefineRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid request")
		return
	}
	word := strings.TrimSpace(in.Word)
	if word == "" || !utf8.ValidString(word) || utf8.RuneCountInString(word) > maxDefineLen {
		writeError(w, http.StatusBadRequest, "bad_word", "word must have 1 to 80 characters")
		return
	}
	d, err := dictionary.Builtin()
	if err != nil {
		slog.Error("dictionary unavailable", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the dictionary is unavailable")
		return
	}
	def, err := d.Lookup(word)
	if err != nil {
		slog.Error("dictionary lookup failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the dictionary is unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, def)
}
