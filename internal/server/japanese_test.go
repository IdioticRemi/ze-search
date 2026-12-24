package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/japanese"
	"github.com/IdioticRemi/ze-search/internal/japanese/japanesetest"
)

type fakeGitHub struct {
	files map[string][]byte
	calls atomic.Int32
}

func (f *fakeGitHub) GetPrefix(_ context.Context, url string, _ func(string) bool, _ fetch.RedirectCheck) (fetch.PrefixResponse, error) {
	f.calls.Add(1)
	if b, ok := f.files[url]; ok {
		return fetch.PrefixResponse{Body: b}, nil
	}
	return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: 404}
}

func TestJapaneseAPI(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	srv, h := newNoneModeMatrixServer(t)
	dictionary, err := os.ReadFile("../japanese/testdata/jmdict-eng-sample.json")
	if err != nil {
		t.Fatal(err)
	}
	description, archive := japanesetest.Release("1", dictionary)
	readings, err := os.ReadFile("../japanese/testdata/ipadic-sample.dict")
	if err != nil {
		t.Fatal(err)
	}
	github := &fakeGitHub{files: map[string][]byte{japanese.ReleaseURL: description, japanesetest.ArchiveURL("1"): archive, japanese.ReadingsURL: readings}}
	ja, err := japanese.New(context.Background(), japanese.Options{Dir: t.TempDir(), Store: srv.store, Release: github, Archive: github, MinWords: 1, ReadingsSHA256: japanese.SampleReadingsSHA256})
	if err != nil {
		t.Fatal(err)
	}
	defer ja.Close()
	srv.SetJapanese(ja)
	ja.Start()

	lookup := func(text string) (int, api.JapaneseAnswer) {
		t.Helper()
		body, _ := json.Marshal(api.JapaneseRequest{Text: text})
		w := do(h, "POST", "/api/japanese", string(body), nil)
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q", cc)
		}
		var out api.JapaneseAnswer
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return w.Code, out
	}
	read := func(text string) (int, api.ReadingsAnswer) {
		t.Helper()
		body, _ := json.Marshal(api.ReadingsRequest{Text: text})
		w := do(h, "POST", "/api/japanese/readings", string(body), nil)
		if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
			t.Errorf("Cache-Control = %q", cc)
		}
		var out api.ReadingsAnswer
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return w.Code, out
	}
	settings := func(method, body string) api.JapaneseStatus {
		t.Helper()
		w := do(h, method, "/api/japanese/settings", body, nil)
		var out api.JapaneseStatus
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != 200 {
			t.Fatalf("%s settings = %d %s", method, w.Code, w.Body)
		}
		return out
	}

	if s := settings("GET", ""); s.Enabled || s.Updating {
		t.Errorf("on by default: %+v", s)
	}
	if code, out := lookup("猫"); code != 200 || out.Entries == nil || len(out.Entries) != 0 || github.calls.Load() != 0 {
		t.Errorf("while off = %d %+v, %d requests", code, out, github.calls.Load())
	}
	if code, out := read("猫"); code != 200 || out.Available || out.Words == nil {
		t.Errorf("readings while off = %d %+v", code, out)
	}

	if s := settings("PUT", `{"enabled":true}`); !s.Enabled {
		t.Errorf("not turned on: %+v", s)
	}
	for deadline := time.Now().Add(10 * time.Second); settings("GET", "").Updating && time.Now().Before(deadline); {
		<-time.After(5 * time.Millisecond)
	}
	if s := settings("GET", ""); !s.Installed || s.Problem != "" || !s.Readings {
		t.Fatalf("not installed: %+v", s)
	}

	before := github.calls.Load()
	if code, out := lookup("猫"); code != 200 || len(out.Entries) == 0 || out.Entries[0].Romaji != "neko" {
		t.Errorf("猫 = %d %+v", code, out)
	}
	if _, out := lookup("good morning in japanese"); len(out.Entries) == 0 || out.Entries[0].Kana != "おはよう" {
		t.Errorf("good morning = %+v", out)
	}
	if code, out := lookup("best secretbooks in japanese"); code != 200 || out.Entries == nil || len(out.Entries) != 0 {
		t.Errorf("unknown = %d %+v, want 200 with no entries", code, out)
	}
	if code, out := lookup(strings.Repeat("猫", japanese.MaxQuery+1)); code != 200 || len(out.Entries) != 0 {
		t.Errorf("long = %d %+v", code, out)
	}
	if w := do(h, "POST", "/api/japanese", `{"text":"`+strings.Repeat("secretlong", 1000)+`"}`, nil); w.Code != 400 {
		t.Errorf("oversized = %d", w.Code)
	}
	if code, out := read("駅は近くにあります。"); code != 200 || !out.Available || len(out.Words) == 0 || out.Words[0].Ruby[0] != (api.RubyText{Text: "駅", Reading: "えき"}) {
		t.Errorf("readings = %d %+v", code, out)
	}
	if code, _ := read(strings.Repeat("猫", japanese.MaxReadings+1)); code != 400 {
		t.Errorf("readings of a long text = %d", code)
	}
	if n := github.calls.Load() - before; n != 0 {
		t.Errorf("lookups made %d outbound requests", n)
	}
	if s := logs.String(); !strings.Contains(s, "/api/japanese") || strings.Contains(s, "猫") || strings.Contains(s, "駅") || strings.Contains(s, "morning") || strings.Contains(s, "secret") {
		t.Errorf("logs:\n%s", s)
	}

	if s := settings("PUT", `{"enabled":false}`); s.Enabled || s.Installed {
		t.Errorf("not turned off: %+v", s)
	}
}
