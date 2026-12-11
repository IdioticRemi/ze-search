// Command reputation-update regenerates the bundled reputation lists in
// internal/reputation/data from their upstream sources:
//
//   - Wikipedia "Reliable sources/Perennial sources" (CC BY-SA 4.0), read
//     through the MediaWiki API.
//   - Bypass Paywalls Clean's sites.js (MIT), read from the release zip.
//     The file is JavaScript: it is parsed with regular expressions and never
//     executed.
//
// It is the only code that contacts these sources. The server never does.
//
//	go run ./tools/reputation-update
package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/reputation"
)

const (
	outDir    = "internal/reputation/data"
	userAgent = "ze-search reputation-update (https://github.com/IdioticRemi/ze-search)"

	rspPage   = "Wikipedia:Reliable sources/Perennial sources"
	rspSource = "https://en.wikipedia.org/wiki/Wikipedia:Reliable_sources/Perennial_sources"
	wikiAPI   = "https://en.wikipedia.org/w/api.php"

	bpcSource  = "https://gitflic.ru/project/magnolia1234/bypass-paywalls-chrome-clean"
	bpcZip     = "https://gitflic.ru/project/magnolia1234/bpc_uploads/blob/raw?file=bypass-paywalls-chrome-clean-master.zip"
	bpcLicense = "https://gitflic.ru/project/magnolia1234/bypass-paywalls-chrome-clean/blob/raw?file=LICENSE"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "reputation-update:", err)
		os.Exit(1)
	}
}

func run() error {
	today := time.Now().UTC().Format("2006-01-02")
	if err := updateRSP(today); err != nil {
		return fmt.Errorf("wikipedia-rsp: %w", err)
	}
	if err := updateBPC(today); err != nil {
		return fmt.Errorf("bpc-paywalls: %w", err)
	}
	return nil
}

// ---- Wikipedia perennial sources ----

type wikiPages struct {
	Query struct {
		Pages []struct {
			Title     string `json:"title"`
			Missing   bool   `json:"missing"`
			Revisions []struct {
				RevID int64 `json:"revid"`
				Slots struct {
					Main struct {
						Content string `json:"content"`
					} `json:"main"`
				} `json:"slots"`
			} `json:"revisions"`
		} `json:"pages"`
	} `json:"query"`
}

type wikiPage struct {
	title   string
	revID   int64
	content string
}

func parseWikiPages(b []byte) ([]wikiPage, error) {
	var w wikiPages
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, err
	}
	var out []wikiPage
	for _, p := range w.Query.Pages {
		if p.Missing || len(p.Revisions) == 0 {
			return nil, fmt.Errorf("page %q is missing", p.Title)
		}
		out = append(out, wikiPage{p.Title, p.Revisions[0].RevID, p.Revisions[0].Slots.Main.Content})
	}
	return out, nil
}

func fetchWiki(titles ...string) ([]wikiPage, error) {
	q := url.Values{
		"action": {"query"}, "prop": {"revisions"}, "rvprop": {"ids|content"}, "rvslots": {"main"},
		"format": {"json"}, "formatversion": {"2"}, "titles": {strings.Join(titles, "|")},
	}
	b, err := get(wikiAPI + "?" + q.Encode())
	if err != nil {
		return nil, err
	}
	return parseWikiPages(b)
}

// The list is split over numbered subpages transcluded by the main page.
var subpageRe = regexp.MustCompile(`\{\{\s*(?:WP|Wikipedia):Reliable sources/Perennial sources/(\d+)\s*[|}]`)

func rspSubpages(main string) []string {
	var out []string
	for _, m := range subpageRe.FindAllStringSubmatch(main, -1) {
		t := rspPage + "/" + m[1]
		if !slices.Contains(out, t) {
			out = append(out, t)
		}
	}
	return out
}

var (
	statusRe = regexp.MustCompile(`\{\{\s*WP:RSPSTATUS\s*\|\s*([a-z]+)`)
	usesRe   = regexp.MustCompile(`\{\{\s*WP:RSPUSES\s*\|([^}]*)\}\}`)
)

// rspTag maps an RSP status to a tag: only "generally reliable" and
// "deprecated"/"blacklisted" carry a tag. "Generally unreliable" also covers
// user-generated sites such as YouTube, Reddit and Wikipedia itself, so it is
// deliberately left untagged so "hide unreliable" does not drop them.
func rspTag(status string) api.DomainTag {
	switch status {
	case "gr":
		return api.DomainTagTrusted
	case "d", "b":
		return api.DomainTagUnreliable
	}
	return ""
}

// parseRSP turns the table rows into domain tags. A domain listed in rows
// that map to different outcomes (e.g. per-topic rows for one outlet) is
// dropped, as are path-scoped entries.
func parseRSP(pages []string) map[string]api.DomainTag {
	outcomes := map[string]map[api.DomainTag]bool{}
	for _, page := range pages {
		for _, row := range strings.Split(page, "\n|-")[1:] {
			statuses := statusRe.FindAllStringSubmatch(row, -1)
			if len(statuses) == 0 {
				continue
			}
			for _, uses := range usesRe.FindAllStringSubmatch(row, -1) {
				for _, d := range strings.Split(uses[1], "|") {
					d = strings.ToLower(strings.TrimSpace(d))
					if d == "" || strings.Contains(d, "=") {
						continue // named template parameter
					}
					d = strings.TrimPrefix(d, "www.")
					if outcomes[d] == nil {
						outcomes[d] = map[api.DomainTag]bool{}
					}
					for _, s := range statuses {
						outcomes[d][rspTag(s[1])] = true
					}
				}
			}
		}
	}
	out := map[string]api.DomainTag{}
	for d, tags := range outcomes {
		if len(tags) != 1 || !reputation.ValidDomain(d) {
			continue
		}
		for t := range tags {
			if t != "" {
				out[d] = t
			}
		}
	}
	return out
}

func updateRSP(today string) error {
	main, err := fetchWiki(rspPage)
	if err != nil {
		return err
	}
	titles := rspSubpages(main[0].content)
	if len(titles) == 0 {
		return errors.New("no subpages found on the main page")
	}
	pages, err := fetchWiki(titles...)
	if err != nil {
		return err
	}
	var contents, revs []string
	for _, p := range pages {
		contents = append(contents, p.content)
		revs = append(revs, fmt.Sprintf("%s@%d", strings.TrimPrefix(p.title, rspPage+"/"), p.revID))
	}
	slices.Sort(revs)
	domains := parseRSP(contents)
	if n := countTag(domains, api.DomainTagTrusted); n < 100 {
		return fmt.Errorf("suspiciously few trusted domains (%d)", n)
	}
	if n := countTag(domains, api.DomainTagUnreliable); n < 100 {
		return fmt.Errorf("suspiciously few unreliable domains (%d)", n)
	}
	f := reputation.File{
		Source: rspSource, Licence: "CC BY-SA 4.0", Generated: today,
		Revision: "subpage@revid " + strings.Join(revs, " "), Domains: domains,
	}
	attribution := fmt.Sprintf(`wikipedia-rsp.json is derived from the English Wikipedia page
%q
(%s), written by Wikipedia contributors, revisions %s.

Changes: the table was reduced to a map of domains to site tags. Generally
reliable sources became "trusted"; deprecated and blacklisted sources became
"unreliable". All other statuses, path-scoped entries and domains with
conflicting statuses were left out.

wikipedia-rsp.json is licensed under the Creative Commons
Attribution-ShareAlike 4.0 International licence:
https://creativecommons.org/licenses/by-sa/4.0/
This licence covers that data file only, not the rest of ze-search.
`, rspPage, rspSource, strings.Join(revs, " "))
	return write("wikipedia-rsp", f, []byte(attribution))
}

// ---- Bypass Paywalls Clean ----

var (
	bpcDomainRe  = regexp.MustCompile(`\bdomain:\s*"([^"#]+)"`)
	bpcGroupRe   = regexp.MustCompile(`\bgroup:\s*\[([^\]]*)\]`)
	bpcStringRe  = regexp.MustCompile(`"([^"]+)"`)
	bpcExtraRe   = regexp.MustCompile(`(?s)\bdefaultSites\[[^\]]+\]\s*=\s*\{(.*?)\n  \};`)
	bpcAssignRe  = regexp.MustCompile(`\bdefaultSites\[[^\]]+\]\s*=\s*\{`)
	bpcVersionRe = regexp.MustCompile(`"version":\s*"([^"]+)"`)
)

// The site entries end where the generic paywall-script vendors begin.
const bpcVendorMarker = `"* Block general paywall-scripts`

// parseBPC extracts the supported sites from sites.js. It reads the
// defaultSites literal up to the vendor section, plus sites added later in
// the file with defaultSites[...] = {...}.
func parseBPC(js string) (map[string]api.DomainTag, error) {
	if !strings.HasPrefix(strings.TrimSpace(js), "var defaultSites = {") {
		return nil, errors.New("sites.js does not start with defaultSites")
	}
	end := strings.Index(js, bpcVendorMarker)
	if end < 0 {
		return nil, errors.New("vendor section marker not found")
	}
	regions := []string{js[:end]}
	extra := bpcExtraRe.FindAllStringSubmatch(js[end:], -1)
	// A reformatted block would slip past the regex and drop its sites.
	if want := len(bpcAssignRe.FindAllStringIndex(js[end:], -1)); len(extra) != want {
		return nil, fmt.Errorf("parsed %d of %d defaultSites[...] blocks; the layout changed", len(extra), want)
	}
	for _, m := range extra {
		regions = append(regions, m[1])
	}
	out := map[string]api.DomainTag{}
	add := func(d string) {
		d = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "www.")
		if reputation.ValidDomain(d) {
			out[d] = api.DomainTagPaywall
		}
	}
	for _, r := range regions {
		for _, m := range bpcDomainRe.FindAllStringSubmatch(r, -1) {
			add(m[1])
		}
		for _, g := range bpcGroupRe.FindAllStringSubmatch(r, -1) {
			for _, m := range bpcStringRe.FindAllStringSubmatch(g[1], -1) {
				add(m[1])
			}
		}
	}
	return out, nil
}

// readZip returns the named top-level files of the single directory in the
// release zip, without extracting anything to disk.
func readZip(b []byte, names ...string) (map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, f := range zr.File {
		dir, name, ok := strings.Cut(f.Name, "/")
		if !ok || dir == "" || !slices.Contains(names, name) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(rc, 4<<20))
		rc.Close()
		if err != nil {
			return nil, err
		}
		out[name] = data
	}
	for _, n := range names {
		if out[n] == nil {
			return nil, fmt.Errorf("%s not found in zip", n)
		}
	}
	return out, nil
}

func updateBPC(today string) error {
	z, err := get(bpcZip)
	if err != nil {
		return err
	}
	files, err := readZip(z, "sites.js", "manifest.json")
	if err != nil {
		return err
	}
	domains, err := parseBPC(string(files["sites.js"]))
	if err != nil {
		return err
	}
	if len(domains) < 300 {
		return fmt.Errorf("suspiciously few sites (%d)", len(domains))
	}
	version := "unknown"
	if m := bpcVersionRe.FindSubmatch(files["manifest.json"]); m != nil {
		version = string(m[1])
	}
	lic, err := get(bpcLicense)
	if err != nil {
		return err
	}
	if !bytes.Contains(lic, []byte("MIT License")) {
		return errors.New("upstream licence is no longer MIT; review before updating")
	}
	f := reputation.File{
		Source: bpcSource, Licence: "MIT", Generated: today,
		Revision: "v" + version, Domains: domains,
	}
	return write("bpc-paywalls", f, lic)
}

// ---- shared ----

func countTag(m map[string]api.DomainTag, t api.DomainTag) int {
	n := 0
	for _, v := range m {
		if v == t {
			n++
		}
	}
	return n
}

func write(id string, f reputation.File, licence []byte) error {
	// One domain per line keeps updates reviewable as diffs.
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, id+".json"), append(b, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, "LICENSE."+id), licence, 0o644); err != nil {
		return err
	}
	fmt.Printf("updated %s: %d domains (%d KB)\n", id, len(f.Domains), len(b)/1024)
	return nil
}

func get(u string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	c := &http.Client{Timeout: 60 * time.Second}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, 32<<20))
}
