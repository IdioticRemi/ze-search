package ai

import (
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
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
