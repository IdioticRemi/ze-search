package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/config"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		args    []string
		want    options
		wantErr bool
	}{
		{nil, options{auth: "none"}, false},
		{[]string{"-api-only"}, options{auth: "none", apiOnly: true}, false},
		// vp forwards a literal "--"; it must not swallow the flags after it.
		{[]string{"--", "-setup", "-auth="}, options{setup: true}, false},
		{[]string{"-auth", "key"}, options{auth: "key"}, false},
		{[]string{"-bin", "bin/ze-search", "-json"}, options{auth: "none", apiOnly: true, bin: "bin/ze-search", json: true}, false},
		{[]string{"setup"}, options{}, true},
		{[]string{"--", "--", "-setup"}, options{}, true},
	}
	for _, tt := range tests {
		got, err := parseArgs(tt.args, io.Discard)
		if (err != nil) != tt.wantErr || (!tt.wantErr && got != tt.want) {
			t.Errorf("parseArgs(%q) = %+v, %v; want %+v, err %v", tt.args, got, err, tt.want, tt.wantErr)
		}
	}
}

// Each mode's env must be accepted by the real config loader, with every
// address on loopback.
func TestServerEnvLoads(t *testing.T) {
	key, err := throwawayKey()
	if err != nil {
		t.Fatal(err)
	}
	for _, auth := range []string{"none", "key"} {
		t.Run(auth, func(t *testing.T) {
			// Like the launcher, start from no inherited ZE_* at all.
			for _, kv := range os.Environ() {
				if k, _, _ := strings.Cut(kv, "="); strings.HasPrefix(strings.ToUpper(k), "ZE_") {
					t.Setenv(k, "")
					os.Unsetenv(k)
				}
			}
			env := serverEnv(options{auth: auth}, t.TempDir(), 18080, "http://127.0.0.1:15173", "http://127.0.0.1:1", key)
			for k, v := range env {
				t.Setenv(k, v)
			}
			cfg, err := config.Load()
			if err != nil {
				t.Fatalf("config.Load: %v", err)
			}
			if cfg.Listen != "127.0.0.1:18080" || cfg.PublicURL.Hostname() != "127.0.0.1" || !cfg.SkipSetup {
				t.Errorf("listen %q, public %q, skip setup %v", cfg.Listen, cfg.PublicURL, cfg.SkipSetup)
			}
		})
	}
}

func TestStubServesFixtures(t *testing.T) {
	h := stubHandler("../..")
	tests := []struct {
		path string
		code int
		has  string
	}{
		{"/search?q=x&format=json&categories=general", 200, ""},
		{"/search?q=x&format=json&categories=images", 200, ""},
		{"/search?q=x&format=json&categories=map", 200, ""},
		{"/search?q=x&format=json&categories=news", 200, ""},
		{"/search?q=x&format=json&categories=videos", 200, ""},
		{"/search?q=x&format=json&categories=music", 404, ""},
		{"/search?q=zz-empty&format=json&categories=general", 200, ""},
		{"/search?q=zz-down&format=json&categories=general", 503, ""},
		{"/search?q=x&format=json&categories=news&pageno=2", 200, "zz-page=2"},
		{"/search?q=zz-paywall&format=json&categories=news", 200, "https://paywall.example/"},
		{"/search?q=zz-fresh&format=json&categories=general", 200, "https://fresh.example/1"},
		{"/search?q=zz-fresh&format=json&categories=general", 200, "https://fresh.example/2"},
		{"/search?q=zz-infobox&format=json&categories=general", 200, `"img_src"`},
		{"/autocompleter?q=x", 200, ""},
		{"/v1/models", 200, ""},
		{"/fetch/paywall.example/a/b", 200, `"https://paywall.example/a/b"`},
		{"/fetch/api.search.brave.com/res/v1/images/search?q=x", 200, `"image_result"`},
		{"/fetch/api.search.brave.com/res/v1/music/search?q=x", 404, ""},
		{"/fetch/api.mojeek.com/search?q=x", 404, ""},
		{"/fetch/api.open-meteo.com/v1/forecast?latitude=48.9", 200, `"Europe/Paris"`},
		{"/fetch/api.open-meteo.com/v1/forecast?temperature_unit=fahrenheit", 200, `"America/New_York"`},
		{"/fetch/api.open-meteo.com/v1/forecast?latitude=-90.0", 503, ""},
		{"/stub/weather", 200, `"latitude=48.9"`},
		{"/config", 200, ""},
	}
	for _, tt := range tests {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
		if w.Code != tt.code {
			t.Errorf("%s: status %d, want %d", tt.path, w.Code, tt.code)
			continue
		}
		if tt.code == 200 && !strings.HasPrefix(tt.path, "/fetch/") && !json.Valid(w.Body.Bytes()) {
			t.Errorf("%s: body is not JSON", tt.path)
		}
		if !strings.Contains(w.Body.String(), tt.has) {
			t.Errorf("%s: body lacks %q", tt.path, tt.has)
		}
	}
}

// A shell set up for a real deployment, including its master key, must not
// leak into the dev stack.
func TestCleanEnvDropsInheritedZEVars(t *testing.T) {
	t.Setenv("ZE_SEARXNG_URL", "https://live.example")
	t.Setenv("ZE_DATA_DIR", "./data")
	t.Setenv("ZE_SECRET_KEY", "real-deployment-key")

	env := cleanEnv(map[string]string{"ZE_SEARXNG_URL": "http://127.0.0.1:1", "ZE_SKIP_SETUP": ""})
	var ze []string
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "ZE_") {
			ze = append(ze, kv)
		}
	}
	slices.Sort(ze)
	if want := []string{"ZE_SEARXNG_URL=http://127.0.0.1:1"}; !slices.Equal(ze, want) {
		t.Errorf("ZE_ env = %q, want %q", ze, want)
	}
}
