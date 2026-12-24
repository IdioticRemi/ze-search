package ai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

func TestStreamCompletionMarkers(t *testing.T) {
	cases := []struct {
		name string
		body string
		want error
	}{
		{"done marker", "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\ndata: [DONE]\n\n", nil},
		{"finish_reason without DONE", "data: {\"choices\":[{\"delta\":{\"content\":\"a\"},\"finish_reason\":\"stop\"}]}\n\n", nil},
		{"token limit", "data: {\"choices\":[{\"delta\":{\"content\":\"a\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n", ErrTruncated},
		{"clean EOF mid-answer", "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n", ErrIncomplete},
		{"in-stream error", "data: {\"error\":{\"message\":\"echo: my secret question\"}}\n\n", ErrUpstream},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got strings.Builder
			err := readSSE(strings.NewReader(c.body), func(d string) error { got.WriteString(d); return nil })
			if !errors.Is(err, c.want) && !(err == nil && c.want == nil) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if err != nil && strings.Contains(err.Error(), "secret question") {
				t.Error("upstream text must not be part of the error string")
			}
		})
	}
}

func TestTruncatedAnswerIsNotCached(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"partial\"}}]}\n\n")
	}))
	defer srv.Close()
	s, _ := newService(t, nil)
	ctx := context.Background()
	if _, err := s.Update(ctx, api.AIConfigInput{Enabled: true, BaseURL: srv.URL + "/v1", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	src := []Source{{Title: "A", URL: "https://a/", Snippet: "x"}}
	var got strings.Builder
	err := s.Answer(ctx, "q", src, func(d string) error { got.WriteString(d); return nil })
	if !errors.Is(err, ErrIncomplete) || got.String() != "partial" {
		t.Fatalf("err=%v text=%q", err, got.String())
	}
	if _, ok := s.Cached("q", src); ok {
		t.Error("incomplete answers must not be cached")
	}
}

func TestCacheKeyCoversEvidence(t *testing.T) {
	cfg := settings{BaseURL: "https://x/v1", Model: "m"}
	a := []Source{{URL: "https://a/", Title: "T", Snippet: "old"}}
	b := []Source{{URL: "https://a/", Title: "T", Snippet: "new"}}
	if cacheKey("", cfg, "q", a) == cacheKey("", cfg, "q", b) {
		t.Error("changed snippets must change the cache key")
	}
	if cacheKey("prf_a", cfg, "q", a) == cacheKey("prf_b", cfg, "q", a) {
		t.Error("different principals must not share an AI cache key")
	}
	deep := []Source{{URL: "https://a/", Title: "T", Snippet: "old", Passages: []string{"page text"}}}
	deeper := []Source{{URL: "https://a/", Title: "T", Snippet: "old", Passages: []string{"other page text"}}}
	if cacheKey("", cfg, "q", a) == cacheKey("", cfg, "q", deep) || cacheKey("", cfg, "q", deep) == cacheKey("", cfg, "q", deeper) {
		t.Error("page passages must change the cache key")
	}
}

func TestStoredKeyIsBoundToItsEndpoint(t *testing.T) {
	var sawKey atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey.Store(r.Header.Get("Authorization"))
		io.WriteString(w, `{"data":[{"id":"m"}]}`)
	}))
	defer srv.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey.Store(r.Header.Get("Authorization"))
		io.WriteString(w, `{"data":[{"id":"x"}]}`)
	}))
	defer other.Close()

	box, _ := secrets.New("0123456789abcdef-test-key")
	s, _ := newService(t, box)
	ctx := context.Background()
	if _, err := s.Update(ctx, api.AIConfigInput{BaseURL: srv.URL + "/v1", Model: "m", APIKey: ptr("sk-stored")}); err != nil {
		t.Fatal(err)
	}

	// Saved endpoint: stored key is used.
	s.Models(ctx, &api.AIModelsRequest{BaseURL: srv.URL + "/v1/"})
	if sawKey.Load() != "Bearer sk-stored" {
		t.Errorf("saved endpoint got %v", sawKey.Load())
	}
	// Different endpoint without an explicit key: no credential is sent.
	s.Models(ctx, &api.AIModelsRequest{BaseURL: other.URL + "/v1"})
	if sawKey.Load() != "" {
		t.Errorf("stored key leaked to a new endpoint: %v", sawKey.Load())
	}
	// Saving a new endpoint without a key for it is rejected…
	if _, err := s.Update(ctx, api.AIConfigInput{BaseURL: other.URL + "/v1", Model: "x"}); !errors.Is(err, ErrKeyEndpointChanged) {
		t.Errorf("endpoint change kept old key: %v", err)
	}
	// …but works with an explicit new key or explicit removal.
	if cfg, err := s.Update(ctx, api.AIConfigInput{BaseURL: other.URL + "/v1", Model: "x", APIKey: ptr("")}); err != nil || cfg.HasAPIKey {
		t.Errorf("explicit removal: %+v %v", cfg, err)
	}
}

func TestStatusDetailRedactsKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":{"message":"invalid key sk-leaky-123 for model"}}`)
	}))
	defer srv.Close()
	c, _ := NewClient(srv.URL+"/v1", "sk-leaky-123", time.Second)
	_, err := c.Models(context.Background())
	var st *ErrStatus
	if !errors.As(err, &st) || strings.Contains(st.Detail, "sk-leaky-123") || !strings.Contains(st.Detail, "[redacted]") {
		t.Fatalf("detail = %q", st.Detail)
	}
}
