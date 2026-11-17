package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

// GET /api/ai/config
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

// GET /api/ai/answer?q=&time=&page= — server-sent events (see api.AIAnswerMeta).
// Grounded on the same (cached) results /api/search returned for the page.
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
	ctx := r.Context()
	resp, err := s.runSearch(ctx, r, in)
	if err != nil {
		writeSearchError(w, err)
		return
	}

	var sources []ai.Source
	meta := api.AIAnswerMeta{Sources: []api.AISource{}}
	for _, res := range resp.Results {
		if slices.Contains(res.Tags, api.DomainTagUnreliable) {
			continue
		}
		if len(sources) == ai.MaxSources {
			break
		}
		sources = append(sources, ai.Source{Title: res.Title, URL: res.URL, Snippet: res.Snippet})
		meta.Sources = append(meta.Sources, api.AISource{N: len(sources), Title: res.Title, URL: res.URL, Host: res.Host})
	}

	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // disable buffering in nginx-style proxies
	w.WriteHeader(http.StatusOK)

	send := func(event string, v any) error {
		b, _ := json.Marshal(v)
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b); err != nil {
			return err
		}
		return rc.Flush()
	}

	if len(sources) == 0 {
		send("error", api.AIAnswerError{Code: "no_results", Message: "There are no results to answer from."})
		return
	}

	meta.Model = s.ai.Model()
	if text, ok := s.ai.Cached(in.text, sources); ok {
		meta.Cached = true
		if send("meta", meta) == nil && send("delta", api.AIAnswerDelta{Text: text}) == nil {
			send("done", struct{}{})
		}
		return
	}
	// Sources go out before the first token so the UI can show them at once.
	if err := send("meta", meta); err != nil {
		return
	}
	err = s.ai.Answer(ctx, in.text, sources, func(delta string) error {
		return send("delta", api.AIAnswerDelta{Text: delta})
	})
	if errors.Is(err, context.Canceled) || ctx.Err() != nil {
		return // client went away; the upstream request was cancelled with it
	}
	if err != nil {
		code, msg := classifyAIError(err)
		// Only the classification is logged: upstream text can echo the
		// question, the answer or credentials.
		slog.Warn("ai answer failed", "code", code, "status", aiStatus(err))
		send("error", api.AIAnswerError{Code: code, Message: msg})
		return
	}
	send("done", struct{}{})
}

// classifyAIError maps errors to a stable code and a message that is safe
// to show (never raw upstream text, except a redacted status detail).
func classifyAIError(err error) (code, msg string) {
	var st *ai.ErrStatus
	switch {
	case errors.Is(err, ai.ErrBusy):
		return "ai_busy", "Too many AI requests right now. Try again in a moment."
	case errors.Is(err, ai.ErrIncomplete):
		return "ai_incomplete", "The AI response was cut off before it finished."
	case errors.Is(err, ai.ErrUpstream):
		return "ai_upstream", "The AI endpoint reported an error while answering."
	case errors.Is(err, context.DeadlineExceeded):
		return "ai_timeout", "The AI endpoint took too long to answer."
	case errors.As(err, &st) && (st.Code == 401 || st.Code == 403):
		return "ai_auth", "The AI endpoint rejected the API key. Check it in Settings → AI answers."
	case errors.As(err, &st) && st.Code == 429:
		return "ai_rate_limited", "The AI endpoint is rate limiting requests. Try again later."
	case errors.As(err, &st):
		return "ai_status", statusMessage(st)
	case errors.Is(err, secrets.ErrDecrypt), errors.Is(err, secrets.ErrNoKey):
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
