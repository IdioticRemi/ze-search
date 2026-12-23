package server

import (
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/dictionary"
)

// maxDefineLen is in characters. The longest dictionary entry has 71.
const maxDefineLen = 80

// handleDefine looks a word up in the bundled dictionary. The lookup is local:
// no provider or site is contacted, and the word is never logged.
func (s *Server) handleDefine(w http.ResponseWriter, r *http.Request) {
	word := strings.TrimSpace(r.URL.Query().Get("word"))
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
	if s.keyMode() {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	writeJSON(w, http.StatusOK, def)
}
