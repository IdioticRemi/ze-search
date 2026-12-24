package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/japanese"
	"github.com/IdioticRemi/ze-search/internal/japanese/japanesetest"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/translate"
)

type translateEnv struct {
	t          *testing.T
	srv        *Server
	h          http.Handler
	web, maps  *fakeProvider
	aiCalls    atomic.Int32
	translated atomic.Int32
	broken     atomic.Bool
	logs       bytes.Buffer
}

type mapsOnly struct{ *fakeProvider }

func (mapsOnly) Verticals() []provider.Vertical { return []provider.Vertical{provider.VerticalMaps} }

// newTranslateEnv counts everything a search could reach.
func newTranslateEnv(t *testing.T, service, dictionary bool) *translateEnv {
	t.Helper()
	ctx := context.Background()
	e := &translateEnv{t: t, web: &fakeProvider{}, maps: &fakeProvider{maps: true}}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&e.logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	e.srv, e.h = newNoneModeMatrixServer(t)
	e.srv.search = search.NewService([]provider.Instance{{ID: 1, Name: "Web", Type: "fake", Provider: e.web}, {ID: 2, Name: "Maps", Type: "fake", Provider: mapsOnly{e.maps}}})

	aiEndpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		e.aiCalls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	t.Cleanup(aiEndpoint.Close)
	if _, err := e.srv.ai.Update(ctx, api.AIConfigInput{Enabled: true, BaseURL: aiEndpoint.URL, Model: "m"}); err != nil {
		t.Fatal(err)
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.translated.Add(1)
		if e.broken.Load() {
			http.Error(w, "can't translate secretphrase", http.StatusInternalServerError)
			return
		}
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		text := "<b>翻訳</b>"
		if in["target_lang"] == "EN" {
			text = "translation"
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": text, "source_lang": "AUTO"})
	}))
	t.Cleanup(upstream.Close)
	tr, err := translate.NewService(ctx, e.srv.store)
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetTranslate(tr)
	if service {
		if err := tr.Update(ctx, api.TranslateConfigInput{Enabled: true, URL: upstream.URL}); err != nil {
			t.Fatal(err)
		}
	}

	if dictionary {
		sample, err := os.ReadFile("../japanese/testdata/jmdict-eng-sample.json")
		if err != nil {
			t.Fatal(err)
		}
		description, archive := japanesetest.Release("1", sample)
		github := &fakeGitHub{files: map[string][]byte{japanese.ReleaseURL: description, japanesetest.ArchiveURL("1"): archive}}
		ja, err := japanese.New(ctx, japanese.Options{Dir: t.TempDir(), Store: e.srv.store, Release: github, Archive: github, MinWords: 1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ja.Close)
		e.srv.SetJapanese(ja)
		if err := ja.SetEnabled(ctx, true); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(10 * time.Second); !ja.Status().Installed && time.Now().Before(deadline); {
			<-time.After(5 * time.Millisecond)
		}
	}
	return e
}

func (e *translateEnv) search(q, params string) api.SearchResponse {
	e.t.Helper()
	w := do(e.h, "GET", "/api/search?q="+url.QueryEscape(q)+params, "", nil)
	var out api.SearchResponse
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
		e.t.Fatalf("%q%s = %d %s", q, params, w.Code, w.Body)
	}
	return out
}

func (e *translateEnv) searches() int { return e.web.calls + e.maps.calls }

func TestClearTranslationsReachNobody(t *testing.T) {
	e := newTranslateEnv(t, true, true)
	const q = "translate my secretphrase is here to japanese?"
	for _, params := range []string{"", "&type=images", "&type=news", "&type=videos", "&type=maps", "&time=day", "&lang=en", "&web=0", "&web=", "&ai=1"} {
		got := e.search(q, params)
		if tr := got.Translation; tr == nil || !tr.Held || !tr.Service || tr.Text != "my secretphrase is here" || tr.From != "en" || tr.To != "ja" {
			t.Errorf("%s: translation = %+v", params, tr)
		}
		if got.Results == nil || len(got.Results) != 0 || got.Query != q {
			t.Errorf("%s: %+v", params, got)
		}
	}
	// Automatic AI answers and follow-ups search first.
	do(e.h, "GET", "/api/ai/answer?q="+url.QueryEscape(q), "", nil)
	body, _ := json.Marshal(api.AIFollowUpRequest{Q: q, Messages: []api.AITurn{{Role: "assistant", Content: "a"}, {Role: "user", Content: "b"}}})
	do(e.h, "POST", "/api/ai/followup", string(body), nil)
	for _, typed := range []string{"translate ", "translate my secretphrase", "translate\u00a0my secretphrase", "U\u0308bersetze secretphrase", q, "where is my secretphrase in japanese", "猫 in english", "cat in japanese", "traduire bonjour", "vertaal hallo", "übersetze hallo"} {
		if w := do(e.h, "GET", "/suggest?q="+url.QueryEscape(typed), "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), "[]") {
			t.Errorf("suggest %q = %d %s", typed, w.Code, w.Body)
		}
	}
	if n, ai := e.searches(), e.aiCalls.Load(); n != 0 || ai != 0 || len(e.web.suggested) != 0 || e.translated.Load() != 0 {
		t.Errorf("%d searches, %d AI requests, suggestions for %q, %d translations", n, ai, e.web.suggested, e.translated.Load())
	}
	// Too long to search is too long to send in part.
	long := do(e.h, "GET", "/api/search?q="+url.QueryEscape("translate "+strings.Repeat("secretphrase ", 60)+"to japanese"), "", nil)
	if long.Code != 400 || !strings.Contains(long.Body.String(), "too long to translate") || e.searches() != 0 {
		t.Errorf("long = %d %s", long.Code, long.Body)
	}

	// "Search the web" makes exactly one search, and still offers to translate.
	got := e.search(q, "&web=1")
	if e.searches() != 1 || len(got.Results) == 0 || got.Translation == nil || got.Translation.Held {
		t.Errorf("web=1: %d searches, %+v", e.searches(), got.Translation)
	}
	do(e.h, "GET", "/api/ai/answer?web=1&q="+url.QueryEscape(q), "", nil)
	if e.aiCalls.Load() != 1 {
		t.Errorf("asked for: %d AI requests", e.aiCalls.Load())
	}
	if strings.Contains(e.logs.String(), "secretphrase") {
		t.Errorf("logs:\n%s", &e.logs)
	}
}

func TestWhatIsHeldBack(t *testing.T) {
	for _, tc := range []struct {
		query, params       string
		service, dictionary bool
		want                string // held, offer or nothing
	}{
		{"cat in japanese", "", true, true, "held"},
		{"cat in japanese", "", false, true, "held"},
		{"cat in japanese", "", true, false, "offer"},
		{"cat in japanese", "", false, false, ""},
		{"what's up in japanese", "", false, true, "held"},
		{"japanese word for cat", "", false, true, "held"},
		{"passport in japanese", "", true, true, "offer"},
		{"how do you say passport in japanese", "", true, true, "held"},
		{"translate voy a ir a casa to english", "", true, false, "held"},
		{"translate vou a casa a pé to english", "", true, false, "held"},
		{"cat in japanese", "&type=images", true, true, "search"},
		{"cat in japanese", "&type=maps", true, true, "held"},
		{"猫 in english", "", false, true, "held"},
		{"猫 in english", "", true, false, "held"},
		{"translate cat to japanese", "", false, true, "held"},
		{"translate arigatou to japanese", "", false, true, "held"},
		{"translate where is my unknownword to japanese", "", false, true, ""},
		{"translate cat to french", "", false, true, ""},
		{"translate cat to french", "", true, false, "held"},
		// The dictionary is in English.
		{"stop en japonais", "", false, true, ""},
		{"stop en japonais", "", true, true, "offer"},
		// Ordinary searches.
		{"best books in japanese", "", true, true, "offer"},
		{"subtitles in french", "", true, true, "offer"},
		{"hotels in french polynesia", "", true, true, ""},
		{"translate english to japanese", "", true, true, ""},
		{"arigatou", "", true, true, ""},
		{"猫", "", true, true, ""},
		{"japanese for cat", "", true, true, ""},
	} {
		e := envs(t, tc.service, tc.dictionary)
		before := e.searches()
		got := e.search(tc.query, tc.params)
		searched := e.searches() - before
		state := ""
		if tr := got.Translation; tr != nil && tr.Held {
			state = "held"
		} else if tr != nil {
			state = "offer"
		}
		wantSearched := 1
		if tc.want == "held" {
			wantSearched = 0
		}
		if want := strings.TrimPrefix(tc.want, "search"); state != want || searched != wantSearched {
			t.Errorf("%q%s (service %v, dictionary %v) = %q with %d searches, want %q", tc.query, tc.params, tc.service, tc.dictionary, state, searched, tc.want)
		}
	}
}

// Only requests are refused for their length: the browser leaves deciding to the
// server when a long text names a language at its end.
func TestLongText(t *testing.T) {
	long := strings.Repeat("some long text ", 45)
	for _, tc := range []struct {
		query    string
		service  bool
		code     int
		searches int
	}{
		{"i am here, " + long + "in japanese？", true, 400, 0},
		{"translate " + long, true, 400, 0},
		{"i am here, " + strings.Repeat(long, 30) + "in japanese", true, 400, 0},
		{"translate " + long + "to japanese", false, 200, 1},
		{long + "written in english", true, 200, 1},
		{long + "written in english", false, 200, 1},
		{long, true, 400, 0}, // the browser cuts these
	} {
		e := newTranslateEnv(t, tc.service, false)
		w := do(e.h, "GET", "/api/search?q="+url.QueryEscape(tc.query), "", nil)
		if w.Code != tc.code || e.searches() != tc.searches || len(e.web.last.Text) > maxQueryLen {
			t.Errorf("%.20s…%s (service %v) = %d with %d searches", tc.query, tc.query[len(tc.query)-12:], tc.service, w.Code, e.searches())
		}
	}
}

var sharedEnvs = map[[2]bool]*translateEnv{}

// envs shares environments within one test, because building a dictionary for
// every row is slow.
func envs(t *testing.T, service, dictionary bool) *translateEnv {
	key := [2]bool{service, dictionary}
	if sharedEnvs[key] == nil {
		sharedEnvs[key] = newTranslateEnv(t, service, dictionary)
		t.Cleanup(func() { delete(sharedEnvs, key) })
	}
	return sharedEnvs[key]
}

func TestTranslateAPI(t *testing.T) {
	e := newTranslateEnv(t, true, true)
	ask := func(from, to, text string) (int, api.TranslateAnswer, string) {
		t.Helper()
		body, _ := json.Marshal(api.TranslateRequest{Text: text, From: from, To: to})
		w := do(e.h, "POST", "/api/translate", string(body), nil)
		var out api.TranslateAnswer
		var failed api.ErrorResponse
		json.Unmarshal(w.Body.Bytes(), &out)
		json.Unmarshal(w.Body.Bytes(), &failed)
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q", cc)
		}
		return w.Code, out, failed.Code
	}
	// Set phrases come from the dictionary, without asking the service.
	if code, out, _ := ask("en", "ja", "good morning"); code != 200 || out.Engine != "dictionary" || len(out.Entries) == 0 || out.Entries[0].Kana != "おはよう" || e.translated.Load() != 0 {
		t.Errorf("good morning = %d %+v", code, out)
	}
	if _, out, _ := ask("auto", "en", "猫"); out.Engine != "dictionary" || out.From != "ja" {
		t.Errorf("猫 = %+v", out)
	}
	// Words of another language never go to the English dictionary.
	if _, out, _ := ask("fr", "ja", "stop"); out.Engine != "service" {
		t.Errorf("French = %+v", out)
	}
	if code, out, _ := ask("en", "ja", "where is my secretphrase"); code != 200 || out.Text != "<b>翻訳</b>" || out.Entries == nil {
		t.Errorf("service = %d %+v", code, out)
	}
	for _, bad := range [][3]string{{"en", "en", "x"}, {"en", "xx", "x"}, {"en", "auto", "x"}, {"", "ja", "x"}, {"en", "ja", " "}, {"en", "ja", strings.Repeat("あ", translate.MaxText+1)}} {
		if code, _, _ := ask(bad[0], bad[1], bad[2]); code != 400 {
			t.Errorf("%.20q = %d", bad, code)
		}
	}
	// A failure is followed by a success once the service is back.
	e.broken.Store(true)
	if code, _, kind := ask("en", "fr", "secretphrase"); code != 502 || kind != "translate_failed" {
		t.Errorf("broken = %d %s", code, kind)
	}
	e.broken.Store(false)
	if code, _, _ := ask("en", "fr", "secretphrase"); code != 200 {
		t.Errorf("retry = %d", code)
	}
	if e.searches() != 0 || e.aiCalls.Load() != 0 || strings.Contains(e.logs.String(), "secretphrase") {
		t.Errorf("%d searches, %d AI requests, logs:\n%s", e.searches(), e.aiCalls.Load(), &e.logs)
	}

	put := do(e.h, "PUT", "/api/translate/settings", `{"enabled":true,"url":""}`, nil)
	if put.Code != 400 {
		t.Errorf("enabled without an address = %d", put.Code)
	}
	var tested api.TranslateTestResult
	address := e.srv.translate.Config().URL
	w := do(e.h, "POST", "/api/translate/settings/test", `{"url":"`+address+`"}`, nil)
	if json.Unmarshal(w.Body.Bytes(), &tested); !tested.OK || tested.Sample == "" {
		t.Errorf("test = %s", w.Body)
	}
	do(e.h, "PUT", "/api/translate/settings", `{"enabled":false,"url":"`+address+`"}`, nil)
	if code, _, kind := ask("en", "fr", "x"); code != 409 || kind != "translate_off" {
		t.Errorf("off = %d %s", code, kind)
	}
}

func TestAIBangSearchesOnRequest(t *testing.T) {
	e := newTranslateEnv(t, true, false)
	w := do(e.h, "GET", "/search?q="+url.QueryEscape("!ai translate cat to japanese"), "", nil)
	if to, _ := url.Parse(w.Header().Get("Location")); to == nil || to.Query().Get("web") != "1" || to.Query().Get("ai") != "1" {
		t.Errorf("redirects to %q", w.Header().Get("Location"))
	}
}
