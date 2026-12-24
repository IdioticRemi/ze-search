package ai

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/cache"
	"github.com/IdioticRemi/ze-search/internal/translate"
)

func TestTranslationLanguage(t *testing.T) {
	for _, tc := range []struct {
		action   api.AITranslationAction
		from, to string
		want     string
	}{
		{"polite", "en", "ja", "ja"},
		{"casual", "auto", "fr", "fr"},
		{"explain", "en", "ja", "en"},
		{"explain", "ja", "en", "en"},
		{"explain", "fr", "en", "en"},
		{"explain", "en", "fr", "en"},
		{"explain", "ja", "fr", "fr"},
		{"explain", "fr", "ja", "fr"},
		{"explain", "auto", "ja", ""},
		{"explain", "auto", "nl", "nl"},
	} {
		in := api.AITranslationRequest{Action: tc.action, Phrase: "a", Translation: "b", From: tc.from, To: tc.to}
		if got := TranslationLanguage(in); got != tc.want {
			t.Errorf("%s %s→%s = %q, want %q", tc.action, tc.from, tc.to, got, tc.want)
		}
	}
	for _, lang := range translate.Languages {
		system := BuildTranslation(api.AITranslationRequest{Action: api.AITranslationPolite, From: "auto", To: lang})[0].Content
		if languageNames[lang] == "" || !strings.Contains(system, "into "+languageNames[lang]) {
			t.Errorf("%s has no name in the prompt", lang)
		}
	}
}

// The token limit only fails translations: a search answer that it cuts off is
// still shown and cached.
func TestTokenLimit(t *testing.T) {
	for name, reply := range map[string]struct{ kind, body, text string }{
		"stream":        {"text/event-stream", "data: {\"choices\":[{\"delta\":{\"content\":\"a\"},\"finish_reason\":\"length\"}]}\n\ndata: [DONE]\n\n", "a"},
		"json":          {"application/json", `{"choices":[{"message":{"content":"a"},"finish_reason":"length"}]}`, "a"},
		"second choice": {"application/json", `{"choices":[{"message":{"content":null},"finish_reason":"length"},{"message":{"content":"a"},"finish_reason":"length"}]}`, "a"},
		"empty json":    {"application/json", `{"choices":[{"message":{"content":null},"finish_reason":"length"}]}`, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", reply.kind)
			io.WriteString(w, reply.body)
		}))
		defer srv.Close()
		s := &Service{cfg: settings{Enabled: true, BaseURL: srv.URL, Model: "m"}, answers: cache.NewLRU[string](1), sem: make(chan struct{}, 1), scopes: map[string]*aiScopeSlot{}}
		ignore := func(string) error { return nil }
		if err := s.Answer(t.Context(), "q", nil, ignore); err != nil {
			t.Errorf("%s: answer = %v", name, err)
		}
		if got, _ := s.Cached("q", nil); got != reply.text {
			t.Errorf("%s: cached %q", name, got)
		}
		if err := s.FollowUp(t.Context(), "q", nil, nil, ignore); err != nil {
			t.Errorf("%s: follow-up = %v", name, err)
		}
		if err := s.TranslationScoped(t.Context(), "", api.AITranslationRequest{Action: "polite", From: "en", To: "ja"}, ignore); !errors.Is(err, ErrTruncated) {
			t.Errorf("%s: translation = %v", name, err)
		}
	}
}
