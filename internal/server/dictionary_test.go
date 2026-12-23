package server

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func TestDefineAPI(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)

	h, fp, _ := newTestServer(t)
	define := func(word string) (int, api.Definition) {
		t.Helper()
		body, err := json.Marshal(api.DefineRequest{Word: word})
		if err != nil {
			t.Fatal(err)
		}
		w := do(h, "POST", "/api/define", string(body), nil)
		var def api.Definition
		if w.Code == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &def); err != nil {
				t.Fatal(err)
			}
			if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Cache-Control = %q", cc)
			}
		}
		return w.Code, def
	}

	if code, def := define("mice"); code != 200 || def.InflectedForm != "mice" || len(def.Groups) != 1 || def.Groups[0].Word != "mouse" {
		t.Errorf("mice = %d %+v", code, def)
	}
	if code, def := define("function in python"); code != 200 || def.Groups == nil || len(def.Groups) != 0 {
		t.Errorf("unknown = %d %+v, want 200 with no groups", code, def)
	}
	// 80 characters, not bytes.
	if code, _ := define(strings.Repeat("é", 80)); code != 200 {
		t.Errorf("80 characters = %d", code)
	}
	for _, bad := range []string{"", "  ", strings.Repeat("a", 81)} {
		if code, _ := define(bad); code != 400 {
			t.Errorf("%q = %d, want 400", bad, code)
		}
	}

	if fp.calls != 0 {
		t.Errorf("a lookup reached a provider %d times", fp.calls)
	}
	if s := logs.String(); !strings.Contains(s, "/api/define") || strings.Contains(s, "mice") || strings.Contains(s, "python") {
		t.Errorf("logs:\n%s", s)
	}
}
