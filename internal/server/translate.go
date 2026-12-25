package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/japanese"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/translate"
)

// SetTranslate attaches the optional translation service.
func (s *Server) SetTranslate(t *translate.Service) { s.translate = t }

func (s *Server) registerTranslateRoutes(mux routeMux) {
	mux.HandleFunc("POST /api/translate", s.requireProfile(s.handleTranslate))
	mux.HandleFunc("GET /manage/api/translate", s.requireManagement(s.handleGetTranslateConfig))
	mux.HandleFunc("PUT /manage/api/translate", s.requireManagement(s.handlePutTranslateConfig))
	mux.HandleFunc("POST /manage/api/translate/test", s.requireManagement(s.handleTestTranslate))
	if !s.keyMode() {
		mux.HandleFunc("GET /api/translate/settings", s.handleGetTranslateConfig)
		mux.HandleFunc("PUT /api/translate/settings", s.handlePutTranslateConfig)
		mux.HandleFunc("POST /api/translate/settings/test", s.handleTestTranslate)
	}
}

func (s *Server) canTranslate() bool { return s.translate != nil && s.translate.Enabled() }

// translation decides whether a search asks for a translation that this
// installation can give, and whether that is so clear that nothing should be
// searched. It asks nobody: the rules and the dictionary are local.
//
// into is the profile's language for requests that name none, if it has one.
//
// It returns nil for every other search.
func (s *Server) translation(in searchInput, into string) *api.Translation {
	r, ok := translate.Recognize(in.text)
	// The dictionary only goes between English and Japanese.
	if ok && r.Unnamed && into != "" && into != r.From && s.canTranslate() {
		r.To = into
	}
	if !ok || r.From == r.To {
		return nil
	}
	service := s.canTranslate()
	out := &api.Translation{Text: r.Text, From: r.From, To: r.To, Service: service}
	switch {
	case r.Clear:
		out.Held = service || len(s.dictionary(r.From, r.To, r.Text)) > 0
	case r.Word && r.Phrasing == "en" && r.To == "ja":
		for _, text := range []string{r.Whole, r.Text} {
			if text != "" && s.defines(text) {
				out.Text, out.Held = text, true
				break
			}
		}
		// Someone on the Images or News tab may well want pictures of "cat in
		// japanese". Maps is also asked from the Web tab, for nearby places.
		if in.vertical != provider.VerticalWeb && in.vertical != provider.VerticalMaps {
			out.Held = false
		}
	}
	if in.web {
		out.Held = false
	}
	if !out.Held && !service {
		return nil
	}
	return out
}

// asksToTranslate reports whether nothing would be searched for q. Opening the
// search box above a translation asks for suggestions for exactly that text.
func (s *Server) asksToTranslate(q, into string) bool {
	t := s.translation(searchInput{text: q, vertical: provider.VerticalWeb}, into)
	return t != nil && t.Held
}

// defines reports whether the dictionary has text as a meaning. Romaji doesn't
// count: "naruto in japanese" is hardly about the strait.
func (s *Server) defines(text string) bool {
	if s.japanese == nil {
		return false
	}
	ok, err := s.japanese.Defines(text)
	if err != nil {
		slog.Error("Japanese lookup failed", "err", err)
	}
	return ok
}

// dictionary translates a word or set phrase between English and Japanese.
func (s *Server) dictionary(from, to, text string) []api.JapaneseEntry {
	if s.japanese == nil || utf8.RuneCountInString(text) > japanese.MaxQuery {
		return nil
	}
	r := japanese.Request{Text: text}
	switch {
	case from == "ja" && to == "en" && japanese.HasJapanese(text):
		r.Kind = japanese.ToEnglish
	// "die" could be German. The dictionary knows better.
	case (from == "en" || from == translate.Auto) && to == "ja" && s.defines(text):
		r.Kind = japanese.ToJapanese
	case from == "en" && to == "ja":
		r.Kind = japanese.RomajiWord // "translate arigatou to japanese"
	default:
		return nil
	}
	entries, err := s.japanese.Answer(r)
	if err != nil {
		slog.Error("Japanese lookup failed", "err", err)
	}
	return entries
}

// handleTranslate checks the dictionary first, because short greetings are what
// translation models get wrong most. The text comes in the body to keep it out
// of reverse proxy logs and browser caches, and is never logged here.
func (s *Server) handleTranslate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.TranslateRequest
	if err := decodeJSONMax(r, &in, 32<<10); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid request")
		return
	}
	text := strings.TrimSpace(in.Text)
	switch {
	case text == "" || utf8.RuneCountInString(text) > translate.MaxText:
		writeError(w, http.StatusBadRequest, "bad_text", "text must have 1 to 2000 characters")
		return
	case in.From != translate.Auto && !slices.Contains(translate.Languages, in.From), !slices.Contains(translate.Languages, in.To), in.From == in.To:
		writeError(w, http.StatusBadRequest, "bad_language", "choose two different languages from the list")
		return
	}
	if in.From == translate.Auto && in.To != "ja" && translate.HasJapanese(text) {
		in.From = "ja"
	}
	if entries := s.dictionary(in.From, in.To, text); len(entries) > 0 {
		writeJSON(w, http.StatusOK, api.TranslateAnswer{Engine: api.TranslationEngineDictionary, From: in.From, To: in.To, Entries: entries})
		return
	}
	err := translate.ErrOff
	out := api.TranslateAnswer{Engine: api.TranslationEngineService, To: in.To, Entries: []api.JapaneseEntry{}}
	if s.translate != nil {
		out.Text, out.From, err = s.translate.Translate(r.Context(), in.From, in.To, text)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return // the page is gone
		}
		status, code, msg := translateProblem(err)
		slog.Warn("translation failed", "code", code)
		writeError(w, status, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func translateProblem(err error) (status int, code, msg string) {
	switch {
	case errors.Is(err, translate.ErrOff):
		return http.StatusConflict, "translate_off", "This installation has no translation service."
	case errors.Is(err, translate.ErrBusy):
		return http.StatusServiceUnavailable, "translate_busy", "Too many translations at once. Try again in a moment."
	case errors.Is(err, translate.ErrTimeout):
		return http.StatusGatewayTimeout, "translate_timeout", "The translation service took too long. The first use of a language can take a while: try again."
	case errors.Is(err, translate.ErrUnreachable):
		return http.StatusBadGateway, "translate_unreachable", "The translation service can't be reached."
	}
	return http.StatusBadGateway, "translate_failed", "The translation service couldn't translate this. It may not have these languages."
}

// GET /api/translate/settings (none) · /manage/api/translate (key)
func (s *Server) handleGetTranslateConfig(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var out api.TranslateConfig
	if s.translate != nil {
		out = s.translate.Config()
	}
	writeJSON(w, http.StatusOK, out)
}

// PUT /api/translate/settings (none) · /manage/api/translate (key)
func (s *Server) handlePutTranslateConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.TranslateConfigInput
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	if s.translate == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "translation is unavailable")
		return
	}
	if err := s.translate.Update(r.Context(), in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_translate_config", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.translate.Config())
}

// POST /api/translate/settings/test (none) · /manage/api/translate/test (key)
func (s *Server) handleTestTranslate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.TranslateTestInput
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	if s.translate == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "translation is unavailable")
		return
	}
	start := time.Now()
	sample, err := s.translate.Test(r.Context(), in.URL)
	out := api.TranslateTestResult{OK: err == nil, Sample: sample, TookMs: time.Since(start).Milliseconds()}
	switch {
	case err == nil:
	case errors.Is(err, translate.ErrBusy), errors.Is(err, translate.ErrTimeout), errors.Is(err, translate.ErrUnreachable):
		_, _, out.Message = translateProblem(err)
	case errors.Is(err, translate.ErrFailed):
		out.Message = "Something answered, but not with a translation between English and Japanese. Check the address and that both directions are available."
	default:
		out.Message = err.Error() // about the address
	}
	if err != nil {
		out.Sample = ""
	}
	writeJSON(w, http.StatusOK, out)
}
