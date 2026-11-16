package rates

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/store"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/eurofxref-daily.xml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeGetter serves body (or err) and counts requests; no network.
type fakeGetter struct {
	body  []byte
	err   error
	calls int
	urls  []string
}

func (f *fakeGetter) Get(_ context.Context, url string) ([]byte, http.Header, error) {
	f.calls++
	f.urls = append(f.urls, url)
	if f.err != nil {
		return nil, nil, f.err
	}
	return f.body, nil, nil
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time          { return c.t }
func (c *clock) advance(d time.Duration) { c.t = c.t.Add(d) }

func openStore(t *testing.T, dir string) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestParse(t *testing.T) {
	r, err := Parse(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	if r.Base != "EUR" || r.Date != "2026-11-16" || len(r.Rates) != 29 {
		t.Errorf("parsed %s %s with %d rates", r.Base, r.Date, len(r.Rates))
	}
	if r.Rates["USD"] != 1.1014 || r.Rates["JPY"] != 175.78 || r.Rates["GBP"] != 0.8345 {
		t.Errorf("rates = %v", r.Rates)
	}
}

func TestParseRejectsInvalidFiles(t *testing.T) {
	good := string(fixture(t))
	cut := func(n int) string {
		// Keep only the first n currency lines.
		lines := strings.Split(good, "\n")
		var out []string
		kept := 0
		for _, l := range lines {
			if strings.Contains(l, "currency=") {
				if kept >= n {
					continue
				}
				kept++
			}
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	for name, body := range map[string]string{
		"missing date":      strings.Replace(good, "time='2026-11-16'", "", 1),
		"bad date":          strings.Replace(good, "time='2026-11-16'", "time='16/11/2026'", 1),
		"too few rates":     cut(19),
		"negative rate":     strings.Replace(good, "rate='1.1014'", "rate='-1.1014'", 1),
		"invalid duplicate": strings.Replace(good, "<Cube currency='USD'", "<Cube currency='USD' rate='-1'/><Cube currency='USD'", 1),
		"zero rate":         strings.Replace(good, "rate='1.1014'", "rate='0'", 1),
		"infinite rate":     strings.Replace(good, "rate='1.1014'", "rate='Inf'", 1),
		"NaN rate":          strings.Replace(good, "rate='1.1014'", "rate='NaN'", 1),
		"text rate":         strings.Replace(good, "rate='1.1014'", "rate='one'", 1),
		"lower code":        strings.Replace(good, "currency='USD'", "currency='usd'", 1),
		"long code":         strings.Replace(good, "currency='USD'", "currency='USDT'", 1),
		"not xml":           "<html><body>Service unavailable</body></html>",
		"empty":             "",
	} {
		if _, err := Parse([]byte(body)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := Parse([]byte(cut(20))); err != nil {
		t.Errorf("20 rates: %v", err)
	}
}

func TestRefreshIsLazyBoundedAndBacksOff(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)}
	g := &fakeGetter{body: fixture(t)}
	s := New(openStore(t, t.TempDir()), g, c.now)

	if g.calls != 0 {
		t.Fatal("fetched before anything asked")
	}
	expect := func(step string, calls int, wantErr error) {
		t.Helper()
		r, err := s.Get(ctx)
		if !errors.Is(err, wantErr) {
			t.Fatalf("%s: err = %v, want %v", step, err, wantErr)
		}
		if err == nil && r.Date != "2026-11-16" {
			t.Fatalf("%s: date = %q", step, r.Date)
		}
		if g.calls != calls {
			t.Fatalf("%s: %d fetches, want %d", step, g.calls, calls)
		}
	}
	expect("first use", 1, nil)
	if g.urls[0] != URL {
		t.Errorf("fetched %q", g.urls[0])
	}
	c.advance(6*time.Hour - time.Second)
	expect("still fresh", 1, nil)
	c.advance(time.Second)
	g.err = errors.New("connection refused")
	expect("stale: one attempt, stale served", 2, nil)
	expect("same request again", 2, nil)
	c.advance(30*time.Minute - time.Second)
	expect("backing off", 2, nil)
	c.advance(time.Second)
	g.err = nil
	g.body = []byte("<html>maintenance</html>")
	expect("an invalid file is a failure", 3, nil)
	c.advance(30 * time.Minute)
	g.body = fixture(t)
	expect("recovered", 4, nil)
	c.advance(time.Hour)
	expect("fresh again", 4, nil)
}

func TestNoSnapshotIsUnavailable(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)}
	g := &fakeGetter{err: errors.New("no network")}
	s := New(openStore(t, t.TempDir()), g, c.now)
	for i := range 3 {
		if _, err := s.Get(context.Background()); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("get %d: err = %v", i, err)
		}
	}
	if g.calls != 1 {
		t.Errorf("%d fetches during back-off, want 1", g.calls)
	}
	c.advance(backoff)
	s.Get(context.Background())
	if g.calls != 2 {
		t.Errorf("%d fetches after back-off, want 2", g.calls)
	}
}

func TestSnapshotSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	c := &clock{t: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)}
	st := openStore(t, dir)
	if _, err := New(st, &fakeGetter{body: fixture(t)}, c.now).Get(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st = openStore(t, dir)

	// A new process with no network: the stored snapshot is fresh enough.
	offline := &fakeGetter{err: errors.New("no network")}
	c.advance(time.Hour)
	s := New(st, offline, c.now)
	if r, err := s.Get(ctx); err != nil || r.Rates["USD"] != 1.1014 {
		t.Fatalf("after restart: %v %v", r.Rates["USD"], err)
	}
	if offline.calls != 0 {
		t.Errorf("fetched %d times with a fresh stored snapshot", offline.calls)
	}
	// A cancelled first read must not permanently discard the persisted data.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	restarted := New(st, offline, c.now)
	restarted.load(cancelled)
	if _, err := restarted.Get(ctx); err != nil || offline.calls != 0 {
		t.Fatalf("cancelled startup read lost stored rates: %v, %d fetches", err, offline.calls)
	}
	// Days later, still offline: the old snapshot is served with its real date.
	c.advance(7 * 24 * time.Hour)
	if r, err := s.Get(ctx); err != nil || r.Date != "2026-11-16" {
		t.Fatalf("offline for a week: %q %v", r.Date, err)
	}
	if offline.calls != 1 {
		t.Errorf("%d fetches, want 1", offline.calls)
	}
}

func TestClockGoingBackwardsIsStale(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)}
	g := &fakeGetter{body: fixture(t)}
	s := New(openStore(t, t.TempDir()), g, c.now)
	s.Get(ctx)
	c.advance(-48 * time.Hour)
	s.Get(ctx)
	if g.calls != 2 {
		t.Errorf("%d fetches, want 2: a snapshot from the future is not fresh", g.calls)
	}
}

func TestRefreshRechecksAfterAnotherCallerFinishes(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprint(fails), func(t *testing.T) {
			entered, release := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			now := func() time.Time {
				if calls.Add(1) == 1 {
					close(entered)
					<-release
				}
				return time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
			}
			g := &fakeGetter{body: fixture(t)}
			if fails {
				g.err = errors.New("offline")
			}
			s := New(openStore(t, t.TempDir()), g, now)
			done := make(chan struct{})
			go func() { defer close(done); s.Get(context.Background()) }()
			<-entered
			s.Get(context.Background())
			close(release)
			<-done
			if g.calls != 1 {
				t.Fatalf("%d refreshes, want one", g.calls)
			}
		})
	}
}
