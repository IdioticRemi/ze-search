package config

import "testing"

func TestLoad(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		ok   bool
	}{
		{"auth must be explicit", map[string]string{}, false},
		{"none ok", map[string]string{"ZE_AUTH": "none"}, true},
		{"password not implemented yet", map[string]string{"ZE_AUTH": "password"}, false},
		{"bad public url", map[string]string{"ZE_AUTH": "none", "ZE_PUBLIC_URL": "search.local"}, false},
		{"bad proxy cidr", map[string]string{"ZE_AUTH": "none", "ZE_TRUSTED_PROXIES": "10.0.0.0/99"}, false},
		{"proxies ok", map[string]string{"ZE_AUTH": "none", "ZE_TRUSTED_PROXIES": "10.0.0.0/8, 100.64.0.0/10"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			for _, k := range []string{"ZE_AUTH", "ZE_PUBLIC_URL", "ZE_TRUSTED_PROXIES", "ZE_LISTEN", "ZE_DATA_DIR", "ZE_SEARXNG_URL"} {
				t.Setenv(k, c.env[k])
			}
			if _, err := Load(); (err == nil) != c.ok {
				t.Errorf("err = %v, want ok=%v", err, c.ok)
			}
		})
	}
}
