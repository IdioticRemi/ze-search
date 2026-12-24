package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
)

// stubModel is the only model the AI stub offers; base URL is {stub}/v1.
const stubModel = "stub-model"

// stubAnswer cites the first two sources the prompt numbered.
var stubAnswer = []string{"Axum ", "is ", "a ", "Rust ", "web ", "framework ", "[1]. ", "It ", "builds ", "on ", "Tokio ", "[2]."}

// stubTranslationAnswers are for the actions on a translation, by a word that
// only the prompt of that action has.
var stubTranslationAnswers = map[string][]string{
	"polite register": {"一番近い", "パン屋は", "どこに", "ありますか？"},
	"casual register": {"一番近い", "パン屋は", "どこ？"},
	"Explain":         {"一番近い (ichiban chikai) means “nearest”: 一番 makes 近い a superlative.\n\n", "どこですか asks where something is. ", "です keeps the question polite."},
}

func aiStub() http.Handler {
	var stalled atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"data": []map[string]string{{"id": stubModel}}})
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		prompt := ""
		if len(req.Messages) > 0 {
			prompt = req.Messages[len(req.Messages)-1].Content
		}
		answer := stubAnswer
		if len(req.Messages) > 2 {
			answer = []string{"Tokio provides ", "the async runtime ", "[2]."}
		}
		for task, text := range stubTranslationAnswers {
			if len(req.Messages) == 2 && strings.Contains(req.Messages[0].Content, task) {
				answer = text
			}
		}
		if !req.Stream {
			writeJSON(w, map[string]any{"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": strings.Join(answer, "")}, "finish_reason": "stop"}}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(prompt, "zz-ai-error") {
			fmt.Fprint(w, "data: {\"error\":{\"message\":\"Stub model failed\"}}\n\n")
			return
		}
		// Hold the first marked stream after one chunk until the browser stops it.
		hang := strings.Contains(prompt, "zz-ai-stop") && stalled.CompareAndSwap(false, true)
		flusher, _ := w.(http.Flusher)
		for _, s := range answer {
			b, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]string{"content": s}}}})
			fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
			if hang {
				<-r.Context().Done()
				return
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	return mux
}
