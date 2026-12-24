package japanese

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/japanese/japanesetest"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// upstream imitates GitHub and records every request.
type upstream struct {
	mu        sync.Mutex
	responses map[string][]byte
	err       error
	truncated bool
	block     chan struct{} // requests wait for their context while set
	requests  []string
}

func (u *upstream) GetPrefix(ctx context.Context, rawURL string, _ func(string) bool, checkRedirect fetch.RedirectCheck) (fetch.PrefixResponse, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.requests = append(u.requests, rawURL)
	if u.block != nil {
		close(u.block)
		u.block = nil
		<-ctx.Done()
		return fetch.PrefixResponse{}, ctx.Err()
	}
	if to, _ := url.Parse("https://example.com/elsewhere"); checkRedirect == nil || checkRedirect(to) == nil {
		return fetch.PrefixResponse{}, errors.New("a redirect to any site would be followed")
	}
	if u.err != nil {
		return fetch.PrefixResponse{}, u.err
	}
	body, ok := u.responses[rawURL]
	if !ok {
		return fetch.PrefixResponse{}, &fetch.StatusError{StatusCode: 404}
	}
	return fetch.PrefixResponse{Body: body, Truncated: u.truncated}, nil
}

func (u *upstream) set(change func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	change()
}

func (u *upstream) count() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.requests)
}

func (u *upstream) publish(tag string, dictionary []byte) {
	description, archive := japanesetest.Release(tag, dictionary)
	u.set(func() {
		u.responses = map[string][]byte{ReleaseURL: description, japanesetest.ArchiveURL(tag): archive, ReadingsURL: mustRead("testdata/ipadic-sample.dict")}
		u.err, u.truncated = nil, false
	})
}

type env struct {
	t   *testing.T
	dir string
	st  *store.Store
	up  *upstream
	now time.Time
	*Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, dir: dir, st: st, up: &upstream{}, now: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}
	e.up.publish("1", sample(t))
	e.restart()
	t.Cleanup(func() { e.Close() })
	return e
}

func (e *env) restart() {
	e.t.Helper()
	if e.Service != nil {
		e.Close()
	}
	now := e.now
	s, err := New(context.Background(), Options{Dir: e.dir, Store: e.st, Release: e.up, Archive: e.up, Now: func() time.Time { return now }, MinWords: 10, ReadingsSHA256: SampleReadingsSHA256})
	if err != nil {
		e.t.Fatal(err)
	}
	e.Service = s
	s.Start()
}

func (e *env) enable(on bool) {
	e.t.Helper()
	if err := e.SetEnabled(context.Background(), on); err != nil {
		e.t.Fatal(err)
	}
	if on {
		e.wait()
	}
}

// wait lets a running update finish.
func (e *env) wait() {
	e.mu.RLock()
	u := e.update
	e.mu.RUnlock()
	if u != nil {
		<-u.done
	}
}

// scheduled waits for an update that is due at once. before is the number of
// requests made until then.
func (e *env) scheduled(before int) {
	e.t.Helper()
	deadline := time.After(10 * time.Second)
	for e.up.count() == before {
		select {
		case <-deadline:
			e.t.Fatal("no update started")
		case <-time.After(time.Millisecond):
		}
	}
	e.wait()
}

func (e *env) finds(word string) bool {
	e.t.Helper()
	got, err := e.Lookup(word)
	if err != nil {
		e.t.Fatalf("Lookup(%q): %v", word, err)
	}
	return len(got) > 0
}

func (e *env) files() string {
	names, err := filepath.Glob(filepath.Join(e.dir, "japanese*"))
	if err != nil {
		e.t.Fatal(err)
	}
	for i, n := range names {
		names[i] = filepath.Base(n)
	}
	return strings.Join(names, " ")
}

func installed(e *env) string { return e.readingsName() + " " + indexName }

func TestOffCostsNothing(t *testing.T) {
	e := newEnv(t)
	// Even with a file left behind, nothing is opened.
	if err := os.WriteFile(filepath.Join(e.dir, indexName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if e.finds("猫") || e.finds("cat") {
		t.Error("found a word while off")
	}
	if s := e.Status(); s != (api.JapaneseStatus{}) {
		t.Errorf("status = %+v", s)
	}
	if b, err := os.ReadFile(filepath.Join(e.dir, indexName)); err != nil || string(b) != "x" {
		t.Errorf("the file was touched: %q, %v", b, err)
	}
	if e.index != nil || e.timer != nil || e.update != nil || e.up.count() != 0 {
		t.Errorf("index %v, timer %v, update %v, %d requests", e.index, e.timer, e.update, e.up.count())
	}
}

func TestInstallLookupAndRemove(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	s := e.Status()
	if !s.Enabled || !s.Installed || s.Updating || s.Problem != "" || s.Words != e.index.foot.Words || s.Date != "2026-12-21" || s.SizeBytes == 0 {
		t.Fatalf("status = %+v", s)
	}
	if e.files() != installed(e) || !s.Readings {
		t.Errorf("files = %s", e.files())
	}
	before := e.up.count()
	if before != 3 {
		t.Errorf("%d requests to install, want the release, the archive and the file for readings", before)
	}
	if !e.finds("猫") || e.finds("unknown") {
		t.Error("lookups don't work")
	}
	if e.up.count() != before {
		t.Error("a lookup made an outbound request")
	}

	e.enable(false)
	if e.finds("猫") || e.files() != "" || e.index != nil || e.timer != nil {
		t.Errorf("after turning off: files %q, index %v", e.files(), e.index)
	}
	e.restart()
	if e.Status().Enabled || e.up.count() != before {
		t.Error("came back on after a restart")
	}
}

func TestFailedUpdateKeepsTheLastGoodCopy(t *testing.T) {
	smaller := []byte(`{"dictDate":"2027-01-01","words":[]}`)
	newer := bytes.Replace(sample(t), []byte("2026-12-21"), []byte("2027-01-20"), 1)
	corrupt := func(e *env) {
		e.up.publish("2", newer)
		e.up.set(func() {
			b := bytes.Clone(e.up.responses[japanesetest.ArchiveURL("2")])
			b[len(b)/2] ^= 1
			e.up.responses[japanesetest.ArchiveURL("2")] = b
		})
	}
	describe := func(old, new string) func(*env) {
		return func(e *env) {
			e.up.publish("2", newer)
			e.up.set(func() {
				e.up.responses[ReleaseURL] = bytes.Replace(e.up.responses[ReleaseURL], []byte(old), []byte(new), -1)
			})
		}
	}
	for _, tc := range []struct {
		name string
		harm func(*env)
		want api.JapaneseProblem
	}{
		{"offline", func(e *env) { e.up.set(func() { e.up.err = errors.New("no route") }) }, api.JapaneseProblemNetwork},
		{"archive missing", func(e *env) {
			e.up.publish("2", newer)
			e.up.set(func() { delete(e.up.responses, japanesetest.ArchiveURL("2")) })
		}, api.JapaneseProblemNetwork},
		{"corrupt download", corrupt, api.JapaneseProblemInvalid},
		{"too large", func(e *env) { e.up.publish("2", newer); e.up.set(func() { e.up.truncated = true }) }, api.JapaneseProblemInvalid},
		{"lost its words", func(e *env) { e.up.publish("2", smaller) }, api.JapaneseProblemInvalid},
		{"not a dictionary", func(e *env) { e.up.publish("2", []byte("oops")) }, api.JapaneseProblemInvalid},
		{"no checksum", describe("sha256:", "md5:"), api.JapaneseProblemInvalid},
		{"file elsewhere", describe("https://github.com/scriptin/", "https://github.com/other/"), api.JapaneseProblemInvalid},
		{"no such file", describe(`"jmdict-eng-2`, `"other-2`), api.JapaneseProblemInvalid},
		{"nonsense", func(e *env) {
			e.up.set(func() { e.up.responses[ReleaseURL] = []byte("<html>") })
		}, api.JapaneseProblemInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.enable(true)
			tc.harm(e)
			e.enable(true) // "Check for updates"
			if s := e.Status(); s.Problem != tc.want || !s.Installed || s.Date != "2026-12-21" || s.Updating {
				t.Errorf("after the failure: %+v", s)
			}
			if !e.finds("猫") || e.files() != installed(e) {
				t.Errorf("the last good copy is gone: %s", e.files())
			}
			e.restart()
			if s := e.Status(); s.Problem != tc.want || !s.Installed {
				t.Errorf("after a restart: %+v", s)
			}
			// The failure isn't kept: the next attempt starts afresh.
			e.up.publish("2", newer)
			e.enable(true)
			if s := e.Status(); s.Problem != "" || s.Date != "2027-01-20" {
				t.Errorf("after the retry: %+v", s)
			}
			if !e.finds("猫") || e.files() != installed(e) {
				t.Errorf("no lookups after the retry: %s", e.files())
			}
		})
	}
}

func TestFirstDownloadFailsThenSucceeds(t *testing.T) {
	e := newEnv(t)
	e.up.set(func() { e.up.err = errors.New("no route") })
	e.enable(true)
	if s := e.Status(); s.Installed || s.Problem != api.JapaneseProblemNetwork || e.finds("猫") {
		t.Fatalf("status = %+v", s)
	}
	// Restarts don't hammer GitHub.
	n := e.up.count()
	e.restart()
	if e.timer == nil || e.up.count() != n {
		t.Error("retried right after a restart")
	}
	e.up.publish("1", sample(t))
	e.now = e.now.Add(firstRetryAfter)
	e.restart()
	e.scheduled(n)
	if s := e.Status(); !s.Installed || s.Problem != "" || !e.finds("猫") {
		t.Fatalf("status = %+v", s)
	}
}

func TestUpdatesEveryMonth(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	n := e.up.count()
	e.now = e.now.Add(updateEvery - time.Hour)
	e.restart()
	if e.up.count() != n || e.timer == nil {
		t.Error("checked too early, or never will")
	}
	e.now = e.now.Add(time.Hour)
	e.restart()
	e.scheduled(n)
	// Nothing new: only the release description was fetched.
	if got := e.up.count(); got != n+1 {
		t.Errorf("%d requests, want 1", got-n)
	}
}

func TestDamagedFileIsDownloadedAgain(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	e.Close()
	path := filepath.Join(e.dir, indexName)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b[len(b)/3] ^= 1
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	n := e.up.count()
	e.restart()
	// The damage is noticed on first use, which answers "not found".
	if e.finds("猫") {
		t.Error("answered from a damaged file")
	}
	e.scheduled(n)
	if !e.finds("猫") {
		t.Error("not repaired")
	}
}

func TestTurningOffStopsADownload(t *testing.T) {
	for _, stop := range []string{"off", "shutdown"} {
		t.Run(stop, func(t *testing.T) {
			e := newEnv(t)
			started := make(chan struct{})
			e.up.set(func() { e.up.block = started })
			if err := e.SetEnabled(context.Background(), true); err != nil {
				t.Fatal(err)
			}
			<-started
			if s := e.Status(); !s.Updating || s.Installed {
				t.Errorf("status = %+v", s)
			}
			if stop == "off" {
				e.enable(false)
			} else {
				e.Close()
			}
			if e.files() != "" || e.update != nil {
				t.Errorf("files = %q", e.files())
			}
			// Being stopped isn't a failure.
			if s := e.Status(); s.Problem != "" || s.Enabled != (stop == "shutdown") {
				t.Errorf("status = %+v", s)
			}
		})
	}
}

// An update that finishes while the feature is turned off can't turn it on.
func TestTurningOffDuringTheEndOfAnUpdate(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	stored := func() (v settings) {
		if err := e.st.Setting(context.Background(), settingsKey, &v); err != nil {
			t.Error(err)
		}
		return v
	}
	// A failed request leaves the update nothing to do but record its result.
	// Hold the lock it needs for that, and let it queue there before the feature
	// is turned off.
	e.up.set(func() { e.up.err = errors.New("no route") })
	e.mu.Lock()
	e.startUpdate(true, false)
	running := e.update
	<-time.After(50 * time.Millisecond)
	off := make(chan error)
	go func() { off <- e.SetEnabled(context.Background(), false) }()
	<-time.After(50 * time.Millisecond)
	e.mu.Unlock()
	if err := <-off; err != nil {
		t.Fatal(err)
	}
	<-running.done
	if v := stored(); v != (settings{}) {
		t.Errorf("stored %+v", v)
	}
}

// Lookups go on while the file is replaced under them.
func TestLookupsDuringUpdates(t *testing.T) {
	e := newEnv(t)
	e.enable(true)
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					if got, err := e.Lookup("猫"); err != nil || len(got) == 0 {
						t.Errorf("Lookup = %v, %v", got, err)
						return
					}
				}
			}
		})
	}
	for _, tag := range []string{"2", "3", "4"} {
		e.up.publish(tag, sample(t))
		e.enable(true)
	}
	close(stop)
	wg.Wait()
	if v := e.Status(); v.Problem != "" || e.index.foot.Version != "4" {
		t.Errorf("status = %+v", v)
	}
}
