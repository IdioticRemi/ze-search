package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/translate"
)

// GET /api/ai/status — profile-safe AI availability flags.
func (s *Server) handleGetAIStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.ai.Capabilities())
}

// GET /api/ai/config (none mode) or GET /manage/api/ai/config (key mode)
func (s *Server) handleGetAIConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.ai.Config())
}

// PUT /api/ai/config
func (s *Server) handlePutAIConfig(w http.ResponseWriter, r *http.Request) {
	var in api.AIConfigInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	cfg, err := s.ai.Update(r.Context(), in)
	switch {
	case errors.Is(err, secrets.ErrNoKey):
		writeError(w, http.StatusBadRequest, "no_secret_key", "set ZE_SECRET_KEY on the server to store API keys")
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_ai_config", err.Error())
	default:
		writeJSON(w, http.StatusOK, cfg)
	}
}

// POST /api/ai/models — model discovery for the saved or an unsaved endpoint.
func (s *Server) handleAIModels(w http.ResponseWriter, r *http.Request) {
	var in api.AIModelsRequest
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
			return
		}
	}
	models, err := s.ai.Models(r.Context(), &in)
	if err != nil {
		msg := "Couldn't list models: check the endpoint URL."
		var st *ai.ErrStatus
		switch {
		case errors.As(err, &st):
			msg = statusMessage(st)
		case errors.Is(err, ai.ErrNotConfigured):
			msg = "Enter an endpoint URL first."
		case errors.Is(err, secrets.ErrDecrypt):
			msg = "The stored API key can't be decrypted; enter it again."
		}
		writeError(w, http.StatusBadGateway, "models_failed", msg)
		return
	}
	writeJSON(w, http.StatusOK, api.AIModelsResponse{Models: models})
}

// GET /api/ai/answer?q=&time=&page=&deep= — server-sent events (see api.AIAnswerMeta).
// Grounded on the same (cached) results /api/search returned for the page.
// deep=1 ("Go deeper") also reads the top result pages, when the owner has
// turned that on.
func (s *Server) handleAIAnswer(w http.ResponseWriter, r *http.Request) {
	in, ok := s.parseSearchInput(w, r)
	if !ok {
		return
	}
	if in.vertical != provider.VerticalWeb {
		writeError(w, http.StatusBadRequest, "invalid_type", "AI answers use web results only")
		return
	}
	if !s.ai.Ready() {
		writeError(w, http.StatusConflict, "ai_disabled", "AI answers are not enabled")
		return
	}
	deep := r.URL.Query().Get("deep") == "1"
	// GETs skip the sameOrigin middleware, so refuse cross-site navigations
	// in key mode (and whenever deep=1) before triggering outbound AI/page work.
	if deep || s.keyMode() {
		switch r.Header.Get("Sec-Fetch-Site") {
		case "", "same-origin", "none":
		default:
			writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
			return
		}
	}
	if deep && !s.ai.ReadPages() {
		writeError(w, http.StatusConflict, "pages_disabled", "reading pages is not enabled")
		return
	}
	ctx, cancelStream := s.watchStreamSession(r)
	defer cancelStream()
	scope := s.principalScope(r)
	sources, meta, err := s.aiSources(ctx, r, in)
	if err != nil {
		if s.keyMode() && r.Context().Err() == nil && !s.sessionStillValid(r.Context(), r) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "session was revoked; sign in again")
			return
		}
		writeSearchError(w, err)
		return
	}
	if !s.sessionStillValid(ctx, r) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "session was revoked; sign in again")
		return
	}
	valid := func() bool { return s.sessionStillValid(ctx, r) }
	send := startEvents(w)
	if len(sources) == 0 {
		send("error", api.AIAnswerError{Code: "no_results", Message: "There are no results to answer from."})
		return
	}
	if deep {
		if !valid() || send("meta", meta) != nil || !s.readPages(ctx, scope, valid, send, in.text, sources) || ctx.Err() != nil || !valid() {
			// Nothing read: the browser keeps its snippet answer.
			if ctx.Err() == nil && valid() {
				send("done", struct{}{})
			}
			return
		}
	}
	if text, ok := s.ai.CachedScoped(scope, in.text, sources); ok {
		// A deep answer already sent its meta before reading pages.
		if !valid() {
			return
		}
		meta.Cached = !deep
		// Re-check between events: the session can be revoked while meta flushes.
		if (deep || send("meta", meta) == nil) && valid() && send("delta", api.AIAnswerDelta{Text: text}) == nil && valid() {
			send("done", struct{}{})
		}
		return
	}
	streamAnswer(ctx, s.keyMode(), valid, send, meta, !deep, "ai answer failed", func(emit func(string) error) error {
		return s.ai.AnswerScoped(ctx, scope, in.text, sources, emit)
	})
}

// maxFollowUpBody fits the largest valid thread: five clipped answers and
// five questions, even with every character escaped.
const maxFollowUpBody = 512 << 10

// POST /api/ai/followup — the same events as /api/ai/answer, answering the
// last question of a thread the browser keeps in memory (api.AIFollowUpRequest).
// The server stores nothing: it rebuilds the sources from the cached search,
// so the browser can't supply evidence and citation numbers stay the same.
func (s *Server) handleAIFollowUp(w http.ResponseWriter, r *http.Request) {
	var body api.AIFollowUpRequest
	if err := decodeJSONMax(r, &body, maxFollowUpBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid follow-up request")
		return
	}
	in := searchInput{text: strings.TrimSpace(body.Q), time: body.Time, lang: body.Lang, vertical: provider.VerticalWeb, web: body.Web}
	if _, msg := checkSearchText(in); msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_followup", msg)
		return
	}
	turns, msg := followUpTurns(body.Messages)
	if msg != "" {
		writeError(w, http.StatusBadRequest, "invalid_followup", msg)
		return
	}
	if body.Lens != "" {
		lens, ok := s.loadLens(w, r, body.Lens)
		if !ok {
			return
		}
		in.lens = lens
	}
	if body.Omit != "" {
		omitted, ok := parseOmitValue(body.Omit)
		if !ok {
			writeError(w, http.StatusBadRequest, "invalid_followup", "invalid excluded site filter")
			return
		}
		in.omit = omitted
	}
	if !s.ai.Ready() {
		writeError(w, http.StatusConflict, "ai_disabled", "AI answers are not enabled")
		return
	}
	ctx, cancelStream := s.watchStreamSession(r)
	defer cancelStream()
	sources, meta, err := s.aiSources(ctx, r, in)
	if err != nil {
		if s.keyMode() && r.Context().Err() == nil && !s.sessionStillValid(r.Context(), r) {
			writeError(w, http.StatusUnauthorized, "unauthenticated", "session was revoked; sign in again")
			return
		}
		writeSearchError(w, err)
		return
	}
	if !s.sessionStillValid(ctx, r) {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "session was revoked; sign in again")
		return
	}
	send := startEvents(w)
	if len(sources) == 0 {
		send("error", api.AIAnswerError{Code: "no_results", Message: "There are no results to answer from."})
		return
	}
	streamAnswer(ctx, s.keyMode(), func() bool { return s.sessionStillValid(ctx, r) }, send, meta, true, "ai follow-up failed", func(emit func(string) error) error {
		return s.ai.FollowUpScoped(ctx, s.principalScope(r), in.text, sources, turns, emit)
	})
}

// maxAITranslationBody fits the longest valid request, even if every
// character is escaped.
const maxAITranslationBody = 128 << 10

// POST /api/ai/translation — asks for a polite or casual version of a
// translation, or for an explanation. It never searches, and sends the AI
// endpoint nothing but the phrase, its translation and their languages.
func (s *Server) handleAITranslation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.AITranslationRequest
	if err := decodeJSONMax(r, &in, maxAITranslationBody); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	in.Phrase, in.Translation = strings.TrimSpace(in.Phrase), strings.TrimSpace(in.Translation)
	switch in.Action {
	case api.AITranslationPolite, api.AITranslationCasual, api.AITranslationExplain:
	default:
		writeError(w, http.StatusBadRequest, "bad_action", "unknown action")
		return
	}
	switch {
	case in.Phrase == "" || in.Translation == "":
		writeError(w, http.StatusBadRequest, "bad_text", "phrase and translation are required")
		return
	case utf8.RuneCountInString(in.Phrase) > translate.MaxText || utf8.RuneCountInString(in.Translation) > ai.MaxTranslationChars:
		writeError(w, http.StatusBadRequest, "bad_text", "This is too long to send to the AI.")
		return
	case in.From != translate.Auto && !slices.Contains(translate.Languages, in.From), !slices.Contains(translate.Languages, in.To):
		writeError(w, http.StatusBadRequest, "bad_language", "unknown language")
		return
	}
	if !s.ai.Ready() {
		writeError(w, http.StatusConflict, "ai_disabled", "AI answers are not enabled")
		return
	}
	ctx, cancelStream := s.watchStreamSession(r)
	defer cancelStream()
	valid := func() bool { return s.sessionStillValid(ctx, r) }
	if !valid() {
		writeError(w, http.StatusUnauthorized, "unauthenticated", "session was revoked; sign in again")
		return
	}
	meta := api.AITranslationMeta{Model: s.shownModel(), Lang: ai.TranslationLanguage(in)}
	streamAnswer(ctx, s.keyMode(), valid, startEvents(w), meta, true, "ai translation failed", func(emit func(string) error) error {
		return s.ai.TranslationScoped(ctx, s.principalScope(r), in, emit)
	})
}

// shownModel is empty in key mode: installation AI configuration (model name,
// endpoint URL, API key) is operator-owned there and hidden from profiles.
func (s *Server) shownModel() string {
	if s.keyMode() {
		return ""
	}
	return s.ai.Model()
}

// watchStreamSession cancels an open AI stream context promptly when the
// initiating profile session is revoked (e.g. CLI recovery, key rotation,
// logout or profile deletion), aborting the upstream LLM request as well.
func (s *Server) watchStreamSession(r *http.Request) (context.Context, context.CancelFunc) {
	if !s.keyMode() {
		return r.Context(), func() {}
	}
	tok := s.principal(r).sessionToken
	if tok == "" {
		return r.Context(), func() {}
	}
	ctx, cancel := context.WithCancel(r.Context())
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := s.store.ValidateProfileSession(ctx, tok); err != nil {
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() {
		close(done)
		cancel()
	}
}

func (s *Server) sessionStillValid(ctx context.Context, r *http.Request) bool {
	if !s.keyMode() {
		return true
	}
	tok := s.principal(r).sessionToken
	if tok == "" {
		return false
	}
	_, err := s.store.ValidateProfileSession(ctx, tok)
	return err == nil
}

// followUpTurns validates a thread: alternating turns that start with the
// first answer and end with a new question, within the size limits. It
// returns a message describing the first problem, or "".
func followUpTurns(msgs []api.AITurn) ([]ai.Message, string) {
	if len(msgs) == 0 {
		return nil, "messages is required"
	}
	if msgs[len(msgs)-1].Role != "user" {
		return nil, "the last message must be a question"
	}
	if len(msgs)/2 > ai.MaxFollowUps {
		return nil, fmt.Sprintf("at most %d follow-up questions", ai.MaxFollowUps)
	}
	turns := make([]ai.Message, 0, len(msgs))
	for i, m := range msgs {
		want := "assistant"
		if i%2 == 1 {
			want = "user"
		}
		if m.Role != want {
			return nil, "messages must alternate, starting with the answer"
		}
		if !utf8.ValidString(m.Content) {
			return nil, "messages must be valid UTF-8"
		}
		n := utf8.RuneCountInString(m.Content)
		switch {
		case want == "user" && strings.TrimSpace(m.Content) == "":
			return nil, "questions can't be empty"
		case want == "user" && n > ai.MaxQuestionChars:
			return nil, fmt.Sprintf("questions are limited to %d characters", ai.MaxQuestionChars)
		case want == "assistant" && n > ai.MaxAssistantChars:
			return nil, fmt.Sprintf("answers are limited to %d characters", ai.MaxAssistantChars)
		}
		turns = append(turns, ai.Message{Role: m.Role, Content: m.Content})
	}
	return turns, ""
}

// aiSources runs the cached search and picks the evidence for AI answers:
// the first MaxSources results, skipping sites tagged Unreliable. First
// answers and follow-ups share it so citation numbers can't drift apart.
func (s *Server) aiSources(ctx context.Context, r *http.Request, in searchInput) ([]ai.Source, api.AIAnswerMeta, error) {
	meta := api.AIAnswerMeta{Model: s.shownModel(), Sources: []api.AISource{}}
	resp, err := s.runSearch(ctx, r, in, true)
	if err != nil {
		return nil, meta, err
	}
	var sources []ai.Source
	for _, res := range resp.Results {
		if slices.Contains(res.Tags, api.DomainTagUnreliable) || !s.search.AIAllowed(res) {
			continue
		}
		if len(sources) == ai.MaxSources {
			break
		}
		sources = append(sources, ai.Source{Title: res.Title, URL: res.URL, Snippet: res.Snippet})
		meta.Sources = append(meta.Sources, api.AISource{N: len(sources), Title: res.Title, URL: res.URL, Host: res.Host})
	}
	return sources, meta, nil
}

// readPages reads the first pages.MaxPages https sources and attaches the
// passages it found to them. It sends the two "status" events and reports
// whether any page was read. Unread sources keep their snippets.
func (s *Server) readPages(ctx context.Context, scope string, valid func() bool, send sendEvent, question string, sources []ai.Source) bool {
	if ctx.Err() != nil || (valid != nil && !valid()) {
		return false
	}
	var idx []int
	var urls []string
	for i, src := range sources {
		if len(urls) == pages.MaxPages {
			break
		}
		if u, err := url.Parse(src.URL); err == nil && u.Scheme == "https" {
			idx = append(idx, i)
			urls = append(urls, src.URL)
		}
	}
	if send("status", api.AIAnswerStatus{Reading: len(urls)}) != nil {
		return false
	}
	read := []int{}
	if len(urls) > 0 {
		for k, passages := range s.pages.ReadScoped(ctx, scope, question, urls) {
			if len(passages) > 0 {
				sources[idx[k]].Passages = passages
				read = append(read, idx[k]+1)
			}
		}
	}
	if ctx.Err() != nil || (valid != nil && !valid()) {
		return false
	}
	return send("status", api.AIAnswerStatus{Read: read}) == nil && len(read) > 0
}

type sendEvent func(event string, v any) error

// startEvents commits a 200 text/event-stream response; errors after this
// point travel as "error" events.
func startEvents(w http.ResponseWriter) sendEvent {
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // disable buffering in nginx-style proxies
	w.WriteHeader(http.StatusOK)
	return func(event string, v any) error {
		b, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return err
		}
		return rc.Flush()
	}
}

// streamAnswer sends meta (unless already sent), then the model's deltas,
// then done or error. In key mode, valid() re-verifies the session before
// flushing events so CLI recovery or key rotation terminates open streams.
func streamAnswer(ctx context.Context, keyMode bool, valid func() bool, send sendEvent, meta any, sendMeta bool, logMsg string, run func(emit func(string) error) error) {
	if valid != nil && !valid() {
		return
	}
	// Sources go out before the first token so the UI can show them at once.
	if sendMeta && send("meta", meta) != nil {
		return
	}
	err := run(func(delta string) error {
		if ctx.Err() != nil || (valid != nil && !valid()) {
			return context.Canceled
		}
		return send("delta", api.AIAnswerDelta{Text: delta})
	})
	if errors.Is(err, context.Canceled) || ctx.Err() != nil || (valid != nil && !valid()) {
		return // client went away or session was revoked; the upstream request was cancelled with it
	}
	if err != nil {
		code, msg := classifyAIError(err, keyMode)
		// Only the classification is logged: upstream text can echo the
		// question, the answer or credentials.
		slog.Warn(logMsg, "code", code, "status", aiStatus(err))
		send("error", api.AIAnswerError{Code: code, Message: msg})
		return
	}
	send("done", struct{}{})
}

// classifyAIError maps errors to a stable code and a message that is safe
// to show (never raw upstream text, except a redacted status detail).
func classifyAIError(err error, keyMode bool) (code, msg string) {
	var st *ai.ErrStatus
	switch {
	case errors.Is(err, ai.ErrBusy):
		return "ai_busy", "Too many AI requests right now. Try again in a moment."
	case errors.Is(err, ai.ErrIncomplete):
		return "ai_incomplete", "The AI response was cut off before it finished."
	case errors.Is(err, ai.ErrTruncated):
		if keyMode {
			return "ai_truncated", "The AI reached its token limit before it finished."
		}
		return "ai_truncated", "The AI reached its token limit before it finished. You can raise it in Settings → AI answers."
	case errors.Is(err, ai.ErrUpstream):
		return "ai_upstream", "The AI endpoint reported an error while answering."
	case errors.Is(err, context.DeadlineExceeded):
		return "ai_timeout", "The AI endpoint took too long to answer."
	case errors.As(err, &st) && (st.Code == 401 || st.Code == 403):
		if keyMode {
			return "ai_auth", "The AI endpoint rejected the configured API key."
		}
		return "ai_auth", "The AI endpoint rejected the API key. Check it in Settings → AI answers."
	case errors.As(err, &st) && st.Code == 429:
		return "ai_rate_limited", "The AI endpoint is rate limiting requests. Try again later."
	case errors.As(err, &st):
		if keyMode {
			// Upstream error bodies can echo installation model names or internal
			// endpoint URLs; hide raw details from personal profiles in key mode.
			return "ai_status", fmt.Sprintf("The AI endpoint returned HTTP %d.", st.Code)
		}
		return "ai_status", statusMessage(st)
	case errors.Is(err, secrets.ErrDecrypt), errors.Is(err, secrets.ErrNoKey):
		if keyMode {
			return "ai_key", "The configured AI API key can't be used."
		}
		return "ai_key", "The stored API key can't be used. Re-enter it in Settings → AI answers."
	default:
		return "ai_failed", "Couldn't reach the AI endpoint."
	}
}

func statusMessage(st *ai.ErrStatus) string {
	if st.Detail != "" {
		return fmt.Sprintf("The AI endpoint returned HTTP %d: %s", st.Code, st.Detail)
	}
	return fmt.Sprintf("The AI endpoint returned HTTP %d.", st.Code)
}

func aiStatus(err error) int {
	var st *ai.ErrStatus
	if errors.As(err, &st) {
		return st.Code
	}
	return 0
}
