package translate

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/store"
)

func newService(t *testing.T, handler http.HandlerFunc) (*Service, *httptest.Server) {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	s, err := NewService(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	upstream := httptest.NewServer(handler)
	t.Cleanup(upstream.Close)
	if err := s.Update(context.Background(), api.TranslateConfigInput{Enabled: true, URL: upstream.URL}); err != nil {
		t.Fatal(err)
	}
	return s, upstream
}

func answer(w http.ResponseWriter, text, source string) {
	json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": text, "source_lang": source})
}

func TestTranslate(t *testing.T) {
	var got map[string]string
	s, _ := newService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/deeplx" || r.Method != "POST" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&got)
		answer(w, " こんばんは\n", "EN")
	})
	text, from, err := s.Translate(context.Background(), Auto, "ja", "good evening")
	if err != nil || text != "こんばんは" || from != "en" {
		t.Errorf("= %q %q %v", text, from, err)
	}
	if got["text"] != "good evening" || got["source_lang"] != "auto" || got["target_lang"] != "JA" {
		t.Errorf("sent %v", got)
	}
	// The settings survive a restart.
	again, err := NewService(context.Background(), s.store)
	if err != nil || !again.Enabled() || again.Config() != s.Config() {
		t.Errorf("reloaded = %+v, %v", again.Config(), err)
	}
}

// Every failure is an error of its own kind, repeats neither the text nor the
// address, and isn't remembered.
func TestFailuresThenSuccess(t *testing.T) {
	const secret = "my secret phrase"
	var respond atomic.Value
	s, upstream := newService(t, func(w http.ResponseWriter, r *http.Request) {
		respond.Load().(func(http.ResponseWriter, *http.Request))(w, r)
	})
	var elsewhere atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { elsewhere.Add(1) }))
	defer other.Close()
	for name, tc := range map[string]struct {
		respond func(http.ResponseWriter, *http.Request)
		want    error
	}{
		"an error": {func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no model for "+secret, 500) }, ErrFailed},
		"an error with status 200": {func(w http.ResponseWriter, _ *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{"code": 503, "data": secret})
		}, ErrFailed},
		"nothing":    {func(w http.ResponseWriter, _ *http.Request) { answer(w, " ", "EN") }, ErrFailed},
		"a web page": {func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("<html>")) }, ErrFailed},
		"too much":   {func(w http.ResponseWriter, _ *http.Request) { answer(w, strings.Repeat("x", maxAnswer), "EN") }, ErrFailed},
		"a redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		}, ErrFailed},
		"a hang-up": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, ErrUnreachable},
	} {
		respond.Store(tc.respond)
		_, _, err := s.Translate(context.Background(), "en", "ja", secret)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		} else if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "127.0.0.1") {
			t.Errorf("%s: %v", name, err)
		}
		respond.Store(func(w http.ResponseWriter, _ *http.Request) { answer(w, "はい", "EN") })
		if text, _, err := s.Translate(context.Background(), "en", "ja", secret); err != nil || text != "はい" {
			t.Errorf("after %s: %q %v", name, text, err)
		}
	}
	if elsewhere.Load() != 0 {
		t.Error("followed a redirect with the text")
	}
	upstream.Close()
	if _, _, err := s.Translate(context.Background(), "en", "ja", secret); !errors.Is(err, ErrUnreachable) {
		t.Errorf("stopped: %v", err)
	}
}

func TestSlowAndBusy(t *testing.T) {
	started := make(chan struct{}, maxConcurrent)
	release := make(chan struct{})
	s, _ := newService(t, func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-release:
			answer(w, "はい", "EN")
		case <-r.Context().Done():
		}
	})
	done := make(chan error, maxConcurrent)
	for range maxConcurrent {
		go func() {
			_, _, err := s.Translate(context.Background(), "en", "ja", "yes")
			done <- err
		}()
	}
	for range maxConcurrent {
		<-started
	}
	if _, _, err := s.Translate(context.Background(), "en", "ja", "yes"); !errors.Is(err, ErrBusy) {
		t.Errorf("one too many: %v", err)
	}
	close(release)
	for range maxConcurrent {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}

	hang := make(chan struct{})
	defer close(hang)
	slow, _ := newService(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-hang:
		case <-r.Context().Done():
		}
	})
	slow.timeout = 20 * time.Millisecond
	if _, _, err := slow.Translate(context.Background(), "en", "ja", "yes"); !errors.Is(err, ErrTimeout) {
		t.Errorf("slow: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := slow.Translate(ctx, "en", "ja", "yes"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestUpdate(t *testing.T) {
	s, _ := newService(t, func(http.ResponseWriter, *http.Request) { t.Error("saving contacted the service") })
	for raw, want := range map[string]string{
		"http://mtranserver:8989":            "http://mtranserver:8989/deeplx",
		" https://translate.lan/ ":           "https://translate.lan/deeplx",
		"http://linguaspark:3000/api/deeplx": "http://linguaspark:3000/api/deeplx",
		"mtranserver:8989":                   "",
		"ftp://mtranserver":                  "",
		"http://user:pass@mtranserver":       "",
		"http://mtranserver/?token=x":        "",
		"":                                   "",
	} {
		err := s.Update(context.Background(), api.TranslateConfigInput{Enabled: true, URL: raw})
		if (err == nil) != (want != "") || err == nil && s.Config().URL != want {
			t.Errorf("%q = %q, %v", raw, s.Config().URL, err)
		}
	}
	if err := s.Update(context.Background(), api.TranslateConfigInput{}); err != nil || s.Enabled() {
		t.Errorf("turning off: %v", err)
	}
	if _, _, err := s.Translate(context.Background(), "en", "ja", "yes"); !errors.Is(err, ErrOff) {
		t.Errorf("while off: %v", err)
	}
}

func TestTestButton(t *testing.T) {
	back := "The station is nearby."
	s, upstream := newService(t, func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		switch {
		case in["target_lang"] == "JA":
			answer(w, "駅は近くにあります。", "EN")
		case back != "":
			answer(w, back, "JA")
		default:
			http.Error(w, "no model", 500)
		}
	})
	if err := s.Update(context.Background(), api.TranslateConfigInput{}); err != nil {
		t.Fatal(err)
	}
	// It works before the address is saved, and saves nothing.
	if sample, err := s.Test(context.Background(), upstream.URL); err != nil || sample != "駅は近くにあります。" || s.Config().URL != "" {
		t.Errorf("= %q %v %+v", sample, err, s.Config())
	}
	for _, back = range []string{"", "駅は近くにあります。"} {
		if _, err := s.Test(context.Background(), upstream.URL); !errors.Is(err, ErrFailed) {
			t.Errorf("one direction only, back %q: %v", back, err)
		}
	}
}
