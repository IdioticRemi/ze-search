package main

import (
	"archive/zip"
	"bytes"
	"maps"
	"os"
	"slices"
	"testing"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// Fixtures are excerpts of the real sources saved on 2026-11-17.

func TestParseRSP(t *testing.T) {
	b, err := os.ReadFile("testdata/rsp-main.json")
	if err != nil {
		t.Fatal(err)
	}
	main, err := parseWikiPages(b)
	if err != nil {
		t.Fatal(err)
	}
	if got := rspSubpages(main[0].content); len(got) != 8 || got[0] != rspPage+"/1" || got[7] != rspPage+"/8" {
		t.Fatalf("subpages = %q", got)
	}

	b, err = os.ReadFile("testdata/rsp-pages.json")
	if err != nil {
		t.Fatal(err)
	}
	pages, err := parseWikiPages(b)
	if err != nil || len(pages) != 2 || pages[0].revID != 1001 {
		t.Fatalf("pages = %+v, %v", pages, err)
	}
	got := parseRSP([]string{pages[0].content, pages[1].content})
	want := map[string]api.DomainTag{
		// Generally reliable.
		"abcnews.com": api.DomainTagTrusted, "abcnews.go.com": api.DomainTagTrusted,
		"reuters.com": api.DomainTagTrusted, "spiegel.de": api.DomainTagTrusted,
		// Deprecated and blacklisted, path-scoped pressreader.com entries dropped.
		"breitbart.com": api.DomainTagUnreliable, "biggovernment.com": api.DomainTagUnreliable,
		"dailymail.co.uk": api.DomainTagUnreliable, "thisismoney.co.uk": api.DomainTagUnreliable,
		"mailplus.co.uk": api.DomainTagUnreliable, "dailym.ai": api.DomainTagUnreliable,
		"dailymail.com.au": api.DomainTagUnreliable, "travelmail.co.uk": api.DomainTagUnreliable,
		"mailonline.pressreader.com": api.DomainTagUnreliable, "dailymail.com": api.DomainTagUnreliable,
		// Not listed: 112.ua (generally unreliable), dw.com/en (path),
		// foxnews.com (rows disagree), foxbusiness.com (no consensus).
	}
	if !maps.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

func TestParseBPC(t *testing.T) {
	js, err := os.ReadFile("testdata/sites.js")
	if err != nil {
		t.Fatal(err)
	}
	// Read it through a zip shaped like the release archive.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range map[string][]byte{
		"bypass-paywalls-chrome-clean-master/sites.js":             js,
		"bypass-paywalls-chrome-clean-master/manifest.json":        []byte(`{"version": "4.4.9.6"}`),
		"bypass-paywalls-chrome-clean-master/custom/manifest.json": []byte(`{"version": "0"}`),
	} {
		w, _ := zw.Create(name)
		w.Write(data)
	}
	zw.Close()
	files, err := readZip(buf.Bytes(), "sites.js", "manifest.json")
	if err != nil || string(files["manifest.json"]) != `{"version": "4.4.9.6"}` {
		t.Fatalf("readZip: %v %q", err, files["manifest.json"])
	}
	if _, err := readZip(buf.Bytes(), "missing.js"); err == nil {
		t.Fatal("missing file not reported")
	}

	got, err := parseBPC(string(files["sites.js"]))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"11freunde.de", "60millions-mag.com", "abcmais.com", "actu.fr",
		// The Advance Local group.
		"al.com", "cleveland.com", "lehighvalleylive.com", "masslive.com", "mlive.com", "nj.com",
		"oregonlive.com", "pennlive.com", "silive.com", "syracuse.com",
		// Added after the literal, for Chromium builds.
		"nypost.com", "nypost.djservices.io",
	}
	slices.Sort(want)
	if keys := slices.Sorted(maps.Keys(got)); !slices.Equal(keys, want) {
		t.Errorf("got  %v\nwant %v", keys, want)
	}
	for _, tag := range got {
		if tag != api.DomainTagPaywall {
			t.Fatalf("tag = %q", tag)
		}
	}
	// Script vendors (cdn.ampproject.org, amplitude.com) must not be tagged,
	// and a changed layout must fail loudly rather than tag nothing.
	if _, err := parseBPC(`var defaultSites = { "A": { domain: "a.com" } };`); err == nil {
		t.Fatal("missing vendor marker not reported")
	}
	if _, err := parseBPC(string(js) + `
defaultSites['X'] = { domain: 'x.com' };
`); err == nil {
		t.Fatal("unparsed defaultSites block not reported")
	}
	if _, err := parseBPC(`<html>404</html>`); err == nil {
		t.Fatal("non-JS input not reported")
	}
}
