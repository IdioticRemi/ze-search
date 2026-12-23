package urlnorm

import (
	"strings"
	"testing"
)

func TestKeyIgnoresNoiseButKeepsMeaningfulParams(t *testing.T) {
	a, err := Parse("https://www.Example.com/watch/?v=abc&utm_source=x#t=10")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Parse("http://example.com/watch?v=abc")
	c, _ := Parse("https://example.com/watch?v=def")

	if a.Key != b.Key {
		t.Errorf("expected same key: %q vs %q", a.Key, b.Key)
	}
	if a.Key == c.Key {
		t.Errorf("different v= must not collide: %q", a.Key)
	}
	if a.Host != "example.com" {
		t.Errorf("host = %q", a.Host)
	}
	d, err := Parse("https://www。www.example.com/watch")
	if err != nil || d.Host != "www.example.com" {
		t.Fatalf("repeated www host: %q, err=%v", d.Host, err)
	}
	e, err := Parse("https://ｗｗｗ。Example.com./watch?v=abc")
	if err != nil || e.Host != b.Host || e.Key != b.Key {
		t.Fatalf("fullwidth www host: %q, key=%q, err=%v", e.Host, e.Key, err)
	}
}

func TestRejectsUnsafeSchemes(t *testing.T) {
	for _, raw := range []string{"javascript:alert(1)", "data:text/html,x", "ftp://x.org/", "https://user:pw@x.org/"} {
		if _, err := Parse(raw); err == nil {
			t.Errorf("%q should be rejected", raw)
		}
	}
}

func TestDisplay(t *testing.T) {
	n, _ := Parse("https://github.com/tokio-rs/axum")
	if n.Display != "github.com › tokio-rs › axum" {
		t.Errorf("display = %q", n.Display)
	}
}

func TestHostMatches(t *testing.T) {
	if !HostMatches("docs.example.com", "example.com") || HostMatches("badexample.com", "example.com") {
		t.Fatal("HostMatches wrong")
	}
}

// IDNA encoding is quadratic; a hostile page's metadata can name any host.
func TestOverlongHostIsNotEncoded(t *testing.T) {
	host := strings.Repeat("日本語", 200) + ".example"
	if got := ASCIIHost(host); got != host {
		t.Errorf("encoded an overlong host to %d bytes", len(got))
	}
}
