package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/japanese"
)

// SetJapanese attaches the optional Japanese dictionary.
func (s *Server) SetJapanese(j *japanese.Service) { s.japanese = j }

func (s *Server) registerJapaneseRoutes(mux routeMux) {
	mux.HandleFunc("POST /api/japanese", s.requireProfile(s.handleJapanese))
	mux.HandleFunc("POST /api/japanese/readings", s.requireProfile(s.handleReadings))
	mux.HandleFunc("GET /manage/api/japanese", s.requireManagement(s.handleGetJapaneseSettings))
	mux.HandleFunc("PUT /manage/api/japanese", s.requireManagement(s.handlePutJapaneseSettings))
	if !s.keyMode() {
		mux.HandleFunc("GET /api/japanese/settings", s.handleGetJapaneseSettings)
		mux.HandleFunc("PUT /api/japanese/settings", s.handlePutJapaneseSettings)
	}
}

// handleJapanese answers a query that asks for a Japanese word, and has no
// entries for any other. The lookup is local: nothing is contacted and the
// text is never logged. It comes in the body to keep it out of reverse proxy
// logs and browser caches as well.
func (s *Server) handleJapanese(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.JapaneseRequest
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid request")
		return
	}
	out := api.JapaneseAnswer{Entries: []api.JapaneseEntry{}}
	if s.japanese != nil {
		entries, err := s.japanese.Answer(japanese.Recognize(in.Text))
		if err != nil {
			slog.Error("Japanese lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "the Japanese dictionary is unavailable")
			return
		}
		out.Entries = append(out.Entries, entries...)
	}
	writeJSON(w, http.StatusOK, out)
}

// handleReadings finds how the kanji in a Japanese text are read. Devices only
// ask while they show readings, so nothing is analysed otherwise. As with
// lookups, nothing is contacted and the text is never logged.
func (s *Server) handleReadings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.ReadingsRequest
	if err := decodeJSONMax(r, &in, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid request")
		return
	}
	if utf8.RuneCountInString(in.Text) > japanese.MaxReadings {
		writeError(w, http.StatusBadRequest, "bad_text", "the text is too long for readings")
		return
	}
	out := api.ReadingsAnswer{Words: []api.ReadingsWord{}}
	if s.japanese != nil {
		var err error
		out, err = s.japanese.Readings(r.Context(), in.Text)
		switch {
		case errors.Is(err, context.Canceled):
			return // the page is gone
		case errors.Is(err, japanese.ErrBusy):
			writeError(w, http.StatusServiceUnavailable, "readings_busy", "Too many texts at once. Try again in a moment.")
			return
		case err != nil:
			slog.Error("Japanese readings failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "the readings are unavailable")
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/japanese/settings (none) · /manage/api/japanese (key)
func (s *Server) handleGetJapaneseSettings(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var out api.JapaneseStatus
	if s.japanese != nil {
		out = s.japanese.Status()
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /api/japanese/settings (none) · /manage/api/japanese (key)
func (s *Server) handlePutJapaneseSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.JapaneseSettingsInput
	if err := decodeJSONMax(r, &in, 1<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	if s.japanese == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "the Japanese dictionary is unavailable")
		return
	}
	if err := s.japanese.SetEnabled(r.Context(), in.Enabled); err != nil {
		slog.Error("could not change the Japanese dictionary", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not change the Japanese dictionary")
		return
	}
	writeJSON(w, http.StatusOK, s.japanese.Status())
}
