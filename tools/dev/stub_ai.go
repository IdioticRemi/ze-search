package main

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// stubModel is the only model the AI stub offers; base URL is {stub}/v1.
const stubModel = "stub-model"

// stubAnswer is streamed word by word for every chat completion, citing the
// first two sources the prompt numbered.
var stubAnswer = []string{"Axum ", "is ", "a ", "Rust ", "web ", "framework ", "[1]. ", "It ", "builds ", "on ", "Tokio ", "[2]."}

func aiStub() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"data": []map[string]string{{"id": stubModel}}})
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream bool `json:"stream"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		if !req.Stream {
			text := ""
			for _, s := range stubAnswer {
				text += s
			}
			writeJSON(w, map[string]any{"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": text}, "finish_reason": "stop"}}})
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		for _, s := range stubAnswer {
			b, _ := json.Marshal(map[string]any{"choices": []map[string]any{{"delta": map[string]string{"content": s}}}})
			fmt.Fprintf(w, "data: %s\n\n", b)
			if flusher != nil {
				flusher.Flush()
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	})
	return mux
}
