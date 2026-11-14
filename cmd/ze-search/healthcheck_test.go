package main

import "testing"

func TestProbeAddr(t *testing.T) {
	cases := map[string]string{
		":8080":          "127.0.0.1:8080",
		"0.0.0.0:8080":   "127.0.0.1:8080",
		"[::]:8080":      "[::1]:8080",
		"[::1]:9000":     "[::1]:9000",
		"127.0.0.1:8080": "127.0.0.1:8080",
		"10.1.2.3:8080":  "10.1.2.3:8080",
		"[fd00::5]:8080": "[fd00::5]:8080",
	}
	for listen, want := range cases {
		if got, err := probeAddr(listen); err != nil || got != want {
			t.Errorf("probeAddr(%q) = %q, %v; want %q", listen, got, err, want)
		}
	}
	if _, err := probeAddr("8080"); err == nil {
		t.Error("missing colon should be an error")
	}
}
