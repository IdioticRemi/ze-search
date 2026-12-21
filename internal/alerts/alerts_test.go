package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/search/urlnorm"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	freeType      = "alerttest"
	otherFreeType = "alerttest-other"
	paidType      = "alerttest-paid"
)

func init() {
	noFactory := func(json.RawMessage, json.RawMessage) (provider.Provider, error) {
		return nil, errors.New("test only")
	}
	provider.Register(api.ProviderType{Type: freeType, Name: "Alert test"}, noFactory)
	provider.Register(api.ProviderType{Type: otherFreeType, Name: "Alert test other"}, noFactory)
	provider.Register(api.ProviderType{Type: paidType, Name: "Alert test paid", Metered: true}, noFactory)
}

// fakeProvider answers from an in-memory URL list. It never touches the network.
type fakeProvider struct {
	mu      sync.Mutex
	urls    []string
	err     error
	down    []string // upstream engines reported unresponsive
	calls   int
	queries []string
	// gate, when set, blocks Search until it is closed (or ctx ends);
	// entered is signalled as soon as a call is waiting.
	gate    chan struct{}
	entered chan struct{}
}

func (f *fakeProvider) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb, provider.VerticalNews}
}

func (f *fakeProvider) set(urls ...string) {
	f.mu.Lock()
	f.urls, f.err, f.down = urls, nil, nil
	f.mu.Unlock()
}

func (f *fakeProvider) fail(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *fakeProvider) setDown(engines ...string) {
	f.mu.Lock()
	f.down = engines
	f.mu.Unlock()
}

func (f *fakeProvider) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeProvider) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	f.mu.Lock()
	f.calls++
	f.queries = append(f.queries, q.Text)
	gate, entered := f.gate, f.entered
	urls, err, down := append([]string(nil), f.urls...), f.err, f.down
	f.mu.Unlock()
	if gate != nil {
		if entered != nil {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err != nil {
		return nil, err
	}
	resp := &provider.Response{}
	for _, raw := range urls {
		// "URL @engine @engine" attributes a result to upstream engines.
		parts := strings.Split(raw, " @")
		n, err := urlnorm.Parse(parts[0])
		if err != nil {
			continue
		}
		var sources []api.Source
		if len(parts) > 1 {
			sources = []api.Source{{Provider: "searxng", Engines: parts[1:]}}
		}
		resp.Results = append(resp.Results, api.Result{ID: n.ID, Kind: api.ResultKindWeb, Title: "Title " + n.Host, URL: n.URL, Host: n.Host, DisplayURL: n.Display, Snippet: "snippet", Sources: sources})
	}
	for _, e := range down {
		resp.Degraded = append(resp.Degraded, api.Degraded{Provider: "searxng", Engine: e})
	}
	return resp, nil
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type env struct {
	st    *store.Store
	svc   *search.Service
	w     *Worker
	clock *fakeClock
}

const testSecret = "alerts-test-secret-0123456789abcdef"

func newEnv(t *testing.T, instances ...provider.Instance) *env {
	t.Helper()
	return openEnv(t, t.TempDir(), &fakeClock{t: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}, instances...)
}

func openEnv(t *testing.T, dir string, clock *fakeClock, instances ...provider.Instance) *env {
	t.Helper()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	box, err := secrets.New(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	st.SetSecretBox(box)
	st.SetClock(clock.Now)
	return withStore(st, clock, instances...)
}

func withStore(st *store.Store, clock *fakeClock, instances ...provider.Instance) *env {
	svc := search.NewService(instances)
	svc.SetClock(clock.Now)
	w := New(st, svc)
	w.SetClock(clock.Now, nil)
	return &env{st: st, svc: svc, w: w, clock: clock}
}

func free(id int64, p provider.Provider) provider.Instance {
	return provider.Instance{ID: id, Name: "Free", Type: freeType, UseMode: api.ProviderUseAlways, Provider: p}
}

func (e *env) watch(t *testing.T, userID int64, q string) api.Watch {
	t.Helper()
	w, err := e.st.CreateWatch(context.Background(), userID, store.WatchDef{Query: q, Vertical: api.VerticalWeb, Providers: []string{freeType}})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (e *env) run(t *testing.T) int {
	t.Helper()
	n, err := e.w.RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) items(t *testing.T, userID int64) []api.AlertItem {
	t.Helper()
	got, err := e.st.AlertItems(context.Background(), userID, 0, false, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	return got.Items
}

func (e *env) get(t *testing.T, userID, id int64) api.Watch {
	t.Helper()
	w, err := e.st.Watch(context.Background(), userID, id)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestBaselineThenOneNewItemThenRepeat(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1", "https://b.example/2")
	e := newEnv(t, free(1, p))
	w := e.watch(t, store.OwnerID, "rust  async")

	if n := e.run(t); n != 1 {
		t.Fatalf("baseline run handled %d", n)
	}
	if got := e.items(t, store.OwnerID); len(got) != 0 {
		t.Fatalf("baseline must not file items, got %d", len(got))
	}
	if got := e.get(t, store.OwnerID, w.ID); got.Status != api.WatchStatusOK || got.LastCheckedAt == nil {
		t.Fatalf("after baseline: %+v", got)
	}
	if p.queries[0] != "rust async" {
		t.Fatalf("query sent = %q", p.queries[0])
	}

	// Not due again until a day later: no traffic.
	e.clock.Advance(23 * time.Hour)
	if n := e.run(t); n != 0 || p.callCount() != 1 {
		t.Fatalf("ran early: n=%d calls=%d", n, p.callCount())
	}

	e.clock.Advance(time.Hour)
	p.set("https://a.example/1", "https://c.example/new", "https://b.example/2")
	e.run(t)
	got := e.items(t, store.OwnerID)
	if len(got) != 1 || got[0].URL != "https://c.example/new" || got[0].Query != "rust async" || got[0].Read {
		t.Fatalf("want one unread new item, got %+v", got)
	}

	// Same results again: deduplicated across polls.
	e.clock.Advance(Interval)
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 1 {
		t.Fatalf("repeat poll filed duplicates: %d items", len(got))
	}
	ctx := context.Background()
	if sum, _ := e.st.AlertsSummary(ctx, store.OwnerID); sum.Unread != 1 || sum.Watches != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	if err := e.st.MarkAlertItemsRead(ctx, store.OwnerID, api.AlertReadInput{IDs: []int64{got[0].ID}}); err != nil {
		t.Fatal(err)
	}
	if sum, _ := e.st.AlertsSummary(ctx, store.OwnerID); sum.Unread != 0 {
		t.Fatalf("after mark read: %+v", sum)
	}
}

func TestInboxPagesThroughOlderItems(t *testing.T) {
	p := &fakeProvider{}
	e := newEnv(t, free(1, p))
	e.watch(t, store.OwnerID, "pages")
	e.run(t)
	e.clock.Advance(Interval)
	p.set("https://a.example/1", "https://a.example/2", "https://a.example/3")
	e.run(t)
	ctx := context.Background()
	page, err := e.st.AlertItems(ctx, store.OwnerID, 0, false, 0, 2)
	if err != nil || len(page.Items) != 2 || !page.More {
		t.Fatalf("first page: %+v %v", page, err)
	}
	rest, err := e.st.AlertItems(ctx, store.OwnerID, 0, false, page.Items[1].ID, 2)
	if err != nil || len(rest.Items) != 1 || rest.More || rest.Items[0].ID >= page.Items[1].ID {
		t.Fatalf("older page: %+v %v", rest, err)
	}
}

func TestURLVariantsAreNotNew(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://example.com/post/1", "https://example.com/post/2")
	e := newEnv(t, free(1, p))
	e.watch(t, store.OwnerID, "variants")
	e.run(t)

	e.clock.Advance(Interval)
	p.set("http://www.example.com/post/1/?utm_source=feed#top", "https://EXAMPLE.com/post/2?fbclid=abc")
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 0 {
		t.Fatalf("URL variants filed as new: %+v", got)
	}
}

func TestPartialFailureKeepsBaselineAndRecoveryDoesNotFlood(t *testing.T) {
	a, b := &fakeProvider{}, &fakeProvider{}
	a.set("https://a.example/1", "https://a.example/2")
	b.fail(provider.ErrUnavailable)
	e := newEnv(t, free(1, a), free(2, b))
	w := e.watch(t, store.OwnerID, "partial")

	// Baseline while B is down: A is baselined, B isn't.
	e.run(t)
	if got := e.get(t, store.OwnerID, w.ID); got.Status != api.WatchStatusPartial {
		t.Fatalf("status = %s, want partial", got.Status)
	}

	// B recovers with links never seen before: absorbed silently.
	// A has one genuinely new link.
	e.clock.Advance(Interval)
	b.set("https://b.example/1", "https://b.example/2", "https://b.example/3")
	a.set("https://a.example/1", "https://a.example/2", "https://a.example/3")
	e.run(t)
	got := e.items(t, store.OwnerID)
	if len(got) != 1 || got[0].URL != "https://a.example/3" {
		t.Fatalf("recovery flooded or lost items: %+v", got)
	}

	// Everything fails: baseline kept, nothing fabricated, backoff applied.
	e.clock.Advance(Interval)
	a.fail(provider.ErrUnavailable)
	b.fail(provider.ErrUnavailable)
	e.run(t)
	wt := e.get(t, store.OwnerID, w.ID)
	if wt.Status != api.WatchStatusFailed || wt.NextCheckAt.Sub(e.clock.Now()) != 15*time.Minute {
		t.Fatalf("after total failure: status=%s next=%v", wt.Status, wt.NextCheckAt)
	}
	if got := e.items(t, store.OwnerID); len(got) != 1 {
		t.Fatalf("failure changed inbox: %d", len(got))
	}

	// Still failing: the backoff doubles.
	e.clock.Advance(15 * time.Minute)
	e.run(t)
	if wt := e.get(t, store.OwnerID, w.ID); wt.Status != api.WatchStatusFailed || wt.NextCheckAt.Sub(e.clock.Now()) != 30*time.Minute {
		t.Fatalf("second failure: status=%s next=%v", wt.Status, wt.NextCheckAt)
	}

	// Both recover with the old links: nothing new, failures reset.
	e.clock.Advance(30 * time.Minute)
	a.set("https://a.example/1", "https://a.example/2", "https://a.example/3")
	b.set("https://b.example/1", "https://b.example/2", "https://b.example/3")
	e.run(t)
	wt = e.get(t, store.OwnerID, w.ID)
	if wt.Status != api.WatchStatusOK || len(e.items(t, store.OwnerID)) != 1 {
		t.Fatalf("after recovery: status=%s items=%d", wt.Status, len(e.items(t, store.OwnerID)))
	}
	if wt.NextCheckAt.Sub(e.clock.Now()) != Interval {
		t.Fatalf("recovered watch next run = %v", wt.NextCheckAt)
	}
}

// SearXNG usually answers with some upstream engines unresponsive. Those
// answers are used, but an engine that was down during the baseline is
// baselined on its own when it comes back instead of flooding the inbox.
func TestDegradedEngineRecoveryDoesNotFlood(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1 @google", "https://a.example/2 @google")
	p.setDown("brave")
	e := newEnv(t, free(1, p))
	w := e.watch(t, store.OwnerID, "engines")
	e.run(t)
	if wt := e.get(t, store.OwnerID, w.ID); wt.Status != api.WatchStatusOK {
		t.Fatalf("degraded baseline status = %s, want ok", wt.Status)
	}

	// Brave answers again with links Google never had, plus one new Google link.
	e.clock.Advance(Interval)
	p.set("https://a.example/1 @google @brave", "https://b.example/x @brave", "https://b.example/y @brave", "https://a.example/3 @google")
	e.run(t)
	got := e.items(t, store.OwnerID)
	if len(got) != 1 || got[0].URL != "https://a.example/3" {
		t.Fatalf("recovered engine flooded the inbox: %+v", got)
	}

	// Now Brave is baselined too, so its genuinely new links count.
	e.clock.Advance(Interval)
	p.set("https://a.example/1 @google @brave", "https://b.example/x @brave", "https://b.example/z @brave")
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 2 || got[0].URL != "https://b.example/z" {
		t.Fatalf("after brave baseline: %+v", got)
	}

	// A degraded answer (Brave down again) never removes what was seen.
	e.clock.Advance(Interval)
	p.set("https://a.example/1 @google")
	p.setDown("brave")
	e.run(t)
	e.clock.Advance(Interval)
	p.set("https://a.example/1 @google @brave", "https://b.example/x @brave", "https://b.example/z @brave")
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 2 {
		t.Fatalf("degraded poll cleared the baseline: %d items", len(got))
	}
}

// A query with no results yet is the classic alert: the empty first answer is
// the baseline, so the first links that appear later are filed.
func TestEmptyBaselineFilesFirstLinks(t *testing.T) {
	p := &fakeProvider{}
	e := newEnv(t, free(1, p))
	e.watch(t, store.OwnerID, "not yet announced")
	e.run(t)
	e.clock.Advance(Interval)
	p.set("https://a.example/first @google")
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 1 || got[0].URL != "https://a.example/first" {
		t.Fatalf("first links after an empty baseline: %+v", got)
	}
}

// SearXNG answers 200 with no results both when nothing matches while some
// engine is suspended and when every engine is down. Such an answer is
// "partial" (no backoff: a suspended engine would keep it there forever); it
// never clears what was seen, and its down engines stay pending.
func TestEmptyDegradedAnswerIsPartialAndKeepsBaseline(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1 @google")
	e := newEnv(t, free(1, p))
	w := e.watch(t, store.OwnerID, "captcha")
	e.run(t)

	e.clock.Advance(Interval)
	p.set()
	p.setDown("google", "brave")
	e.run(t)
	if wt := e.get(t, store.OwnerID, w.ID); wt.Status != api.WatchStatusPartial || wt.NextCheckAt.Sub(e.clock.Now()) != Interval {
		t.Fatalf("all engines down: status=%s next=%v", wt.Status, wt.NextCheckAt)
	}

	e.clock.Advance(Interval)
	p.set("https://a.example/1 @google", "https://a.example/2 @google")
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 1 || got[0].URL != "https://a.example/2" {
		t.Fatalf("after recovery: %+v", got)
	}
}

// An instance whose Brave engine is always suspended still baselines on an
// empty answer: later Google links are new, Brave's first answer is absorbed.
func TestEmptyBaselineWithSuspendedEngine(t *testing.T) {
	p := &fakeProvider{}
	p.setDown("brave")
	e := newEnv(t, free(1, p))
	w := e.watch(t, store.OwnerID, "not yet announced")
	e.run(t)
	if wt := e.get(t, store.OwnerID, w.ID); wt.Status != api.WatchStatusPartial {
		t.Fatalf("baseline status = %s", wt.Status)
	}
	e.clock.Advance(Interval)
	p.set("https://a.example/first @google", "https://b.example/old @brave")
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 1 || got[0].URL != "https://a.example/first" {
		t.Fatalf("after baseline with a suspended engine: %+v", got)
	}
}

// A watch only polls the provider types its owner confirmed, even when the
// operator adds another eligible provider later.
func TestWatchPollsOnlyConfirmedProviders(t *testing.T) {
	confirmed, added := &fakeProvider{}, &fakeProvider{}
	confirmed.set("https://a.example/1")
	added.set("https://b.example/1")
	e := newEnv(t, free(1, confirmed), provider.Instance{ID: 2, Type: otherFreeType, UseMode: api.ProviderUseAlways, Provider: added})
	e.watch(t, store.OwnerID, "consent")
	e.run(t)
	if confirmed.callCount() != 1 || added.callCount() != 0 {
		t.Fatalf("calls: confirmed=%d added=%d", confirmed.callCount(), added.callCount())
	}
}

// A provider coming back must not hide a new link that an already baselined
// provider returns too.
func TestRecoveringProviderDoesNotHideSharedNewLink(t *testing.T) {
	a, b := &fakeProvider{}, &fakeProvider{}
	a.fail(provider.ErrUnavailable)
	b.set("https://b.example/1")
	e := newEnv(t, free(1, a), free(2, b))
	e.watch(t, store.OwnerID, "shared")
	e.run(t)

	e.clock.Advance(Interval)
	a.set("https://a.example/old", "https://shared.example/new")
	b.set("https://b.example/1", "https://shared.example/new")
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 1 || got[0].URL != "https://shared.example/new" {
		t.Fatalf("shared new link: %+v", got)
	}
}

// Due watches are loaded in batches; each one is rechecked right before its
// poll, so deleting a watch or turning its tab off while an earlier watch is
// being polled keeps its query from being sent.
func TestStaleBatchIsRecheckedBeforeEachPoll(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	ctx := context.Background()
	e.watch(t, store.OwnerID, "first")
	second := e.watch(t, store.OwnerID, "second")
	if _, err := e.st.CreateWatch(ctx, store.OwnerID, store.WatchDef{Query: "third", Vertical: api.VerticalNews, Providers: []string{freeType}}); err != nil {
		t.Fatal(err)
	}
	e.w.PerProfile = 3
	p.mu.Lock()
	p.gate, p.entered = make(chan struct{}), make(chan struct{}, 1)
	p.mu.Unlock()
	done := make(chan error, 1)
	go func() { _, err := e.w.RunOnce(ctx); done <- err }()
	<-p.entered
	if err := e.st.DeleteWatch(ctx, store.OwnerID, second.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.SetDisabledVerticals(ctx, []api.Vertical{api.VerticalNews}); err != nil {
		t.Fatal(err)
	}
	close(p.gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queries) != 1 || p.queries[0] != "first" {
		t.Fatalf("queries sent = %q", p.queries)
	}
}

func TestRateLimitCooldownSkipsProviderAndBacksOff(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	w := e.watch(t, store.OwnerID, "cooldown")
	e.run(t) // baseline

	e.clock.Advance(Interval)
	p.fail(&provider.RateLimitedError{RetryAfter: 40 * time.Minute})
	e.run(t)
	if p.callCount() != 2 {
		t.Fatalf("calls = %d", p.callCount())
	}
	wt := e.get(t, store.OwnerID, w.ID)
	if wt.Status != api.WatchStatusFailed || wt.NextCheckAt.Sub(e.clock.Now()) != 15*time.Minute {
		t.Fatalf("rate limited: %+v", wt)
	}

	// Retry inside the provider's cooldown: no request reaches it.
	e.clock.Advance(15 * time.Minute)
	p.set("https://a.example/1", "https://a.example/2")
	e.run(t)
	if p.callCount() != 2 {
		t.Fatalf("provider called during cooldown: %d", p.callCount())
	}
	if wt := e.get(t, store.OwnerID, w.ID); wt.NextCheckAt.Sub(e.clock.Now()) != 30*time.Minute {
		t.Fatalf("second backoff = %v", wt.NextCheckAt.Sub(e.clock.Now()))
	}

	// After the cooldown it answers and the new link is filed once.
	e.clock.Advance(30 * time.Minute)
	e.run(t)
	if got := e.items(t, store.OwnerID); len(got) != 1 || got[0].URL != "https://a.example/2" {
		t.Fatalf("after cooldown: %+v", got)
	}
}

func TestRestartDoesNotCatchUpOrStorm(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	dir := t.TempDir()
	clock := &fakeClock{t: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
	e := openEnv(t, dir, clock, free(1, p))
	const n = 15
	for i := range n {
		e.watch(t, store.OwnerID, "restart "+strconv.Itoa(i))
	}
	e.w.PerProfile = n
	for e.run(t) > 0 {
	}
	if p.callCount() != n {
		t.Fatalf("baseline calls = %d", p.callCount())
	}
	e.st.Close()

	// Down for three days, then restart with a fresh worker and store.
	clock.Advance(3 * Interval)
	e2 := openEnv(t, dir, clock, free(1, p))
	e2.w.PerProfile = n
	if got := e2.run(t); got != DefaultPerTick {
		t.Fatalf("first tick after restart handled %d, want bound %d", got, DefaultPerTick)
	}
	for e2.run(t) > 0 {
	}
	if p.callCount() != 2*n {
		t.Fatalf("catch-up ran missed days: calls=%d want %d", p.callCount(), 2*n)
	}
	// Each watch is next due a day after its catch-up run, not immediately.
	clock.Advance(Interval - time.Minute)
	if got := e2.run(t); got != 0 {
		t.Fatalf("watches due again early: %d", got)
	}
}

func TestPerProfileBound(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	for i := range 5 {
		e.watch(t, store.OwnerID, "bound "+strconv.Itoa(i))
	}
	if got := e.run(t); got != DefaultPerProfile {
		t.Fatalf("one profile used %d slots in a tick, want %d", got, DefaultPerProfile)
	}
}

func TestPauseResumeAndDeleteStopPolling(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	ctx := context.Background()
	w := e.watch(t, store.OwnerID, "pause")
	e.run(t)

	if _, err := e.st.SetWatchPaused(ctx, store.OwnerID, w.ID, true); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(5 * Interval)
	if n := e.run(t); n != 0 || p.callCount() != 1 {
		t.Fatalf("paused watch polled: n=%d calls=%d", n, p.callCount())
	}
	if _, err := e.st.RequestWatchCheck(ctx, store.OwnerID, w.ID, ManualCheckCooldown); !errors.Is(err, store.ErrWatchPaused) {
		t.Fatalf("check on paused = %v", err)
	}
	resumed, err := e.st.SetWatchPaused(ctx, store.OwnerID, w.ID, false)
	if err != nil || resumed.NextCheckAt == nil || resumed.NextCheckAt.After(e.clock.Now()) {
		t.Fatalf("resume: %+v %v", resumed, err)
	}
	e.run(t)
	if p.callCount() != 2 {
		t.Fatalf("resumed watch ran %d times total", p.callCount())
	}
	// Check now is refused right after a run, allowed after the cooldown.
	if _, err := e.st.RequestWatchCheck(ctx, store.OwnerID, w.ID, ManualCheckCooldown); !errors.Is(err, store.ErrCheckTooSoon) {
		t.Fatalf("early check = %v", err)
	}
	e.clock.Advance(ManualCheckCooldown)
	if _, err := e.st.RequestWatchCheck(ctx, store.OwnerID, w.ID, ManualCheckCooldown); err != nil {
		t.Fatal(err)
	}
	if e.run(t) != 1 {
		t.Fatal("requested check did not run")
	}

	if err := e.st.DeleteWatch(ctx, store.OwnerID, w.ID); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(2 * Interval)
	if n := e.run(t); n != 0 || p.callCount() != 3 {
		t.Fatalf("deleted watch polled: n=%d calls=%d", n, p.callCount())
	}
}

func TestDeleteOrPauseInFlightDiscardsRun(t *testing.T) {
	for _, tc := range []string{"delete", "pause"} {
		t.Run(tc, func(t *testing.T) {
			p := &fakeProvider{}
			p.set("https://a.example/1")
			e := newEnv(t, free(1, p))
			ctx := context.Background()
			w := e.watch(t, store.OwnerID, "in flight")
			e.run(t)
			before := e.get(t, store.OwnerID, w.ID)

			e.clock.Advance(Interval)
			p.set("https://a.example/1", "https://a.example/2")
			p.mu.Lock()
			p.gate, p.entered = make(chan struct{}), make(chan struct{}, 1)
			p.mu.Unlock()
			done := make(chan error, 1)
			go func() { _, err := e.w.RunOnce(ctx); done <- err }()
			<-p.entered

			// A concurrent run never overlaps the one in flight.
			if _, err := e.w.RunOnce(ctx); !errors.Is(err, ErrBusy) {
				t.Fatalf("overlapping run = %v", err)
			}
			if tc == "delete" {
				if err := e.st.DeleteWatch(ctx, store.OwnerID, w.ID); err != nil {
					t.Fatal(err)
				}
			} else if _, err := e.st.SetWatchPaused(ctx, store.OwnerID, w.ID, true); err != nil {
				t.Fatal(err)
			}
			close(p.gate)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if got := e.items(t, store.OwnerID); len(got) != 0 {
				t.Fatalf("in-flight run filed items after %s: %+v", tc, got)
			}
			if tc == "pause" {
				if wt := e.get(t, store.OwnerID, w.ID); !wt.Paused || !wt.LastCheckedAt.Equal(*before.LastCheckedAt) {
					t.Fatalf("paused watch was updated by the in-flight run: %+v", wt)
				}
			}
		})
	}
}

func TestShutdownStopsWorkerAndStoresNothing(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	w := e.watch(t, store.OwnerID, "shutdown")
	p.mu.Lock()
	p.gate, p.entered = make(chan struct{}), make(chan struct{}, 1)
	p.mu.Unlock()

	tick := make(chan time.Time)
	e.w.SetClock(e.clock.Now, func(time.Duration) <-chan time.Time { return tick })
	ctx, cancel := context.WithCancel(context.Background())
	done := e.w.Start(ctx)
	tick <- e.clock.Now()
	<-p.entered
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not stop on shutdown")
	}
	if wt := e.get(t, store.OwnerID, w.ID); wt.LastCheckedAt != nil || wt.Status != api.WatchStatusPending {
		t.Fatalf("canceled run was recorded: %+v", wt)
	}
}

func TestWakeRunsWithoutWaitingForTick(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	never := make(chan time.Time)
	e.w.SetClock(e.clock.Now, func(time.Duration) <-chan time.Time { return never })
	p.mu.Lock()
	p.entered = make(chan struct{}, 1)
	p.gate = make(chan struct{})
	close(p.gate)
	p.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	done := e.w.Start(ctx)
	e.watch(t, store.OwnerID, "wake")
	e.w.Wake()
	select {
	case <-p.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Wake did not trigger a run")
	}
	cancel()
	<-done
}

func TestNoTrafficWithoutWatches(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	for range 3 {
		e.run(t)
		e.clock.Advance(Interval)
	}
	if p.callCount() != 0 {
		t.Fatalf("provider called without watches: %d", p.callCount())
	}
}

func TestIneligibleProvidersAreNeverPolled(t *testing.T) {
	paid, fallback := &fakeProvider{}, &fakeProvider{}
	paid.set("https://p.example/1")
	fallback.set("https://f.example/1")
	e := newEnv(t,
		provider.Instance{ID: 1, Type: paidType, UseMode: api.ProviderUseAlways, Provider: paid},
		provider.Instance{ID: 2, Type: freeType, UseMode: api.ProviderUseFallback, Provider: fallback},
	)
	w := e.watch(t, store.OwnerID, "ineligible")
	e.run(t)
	if paid.callCount()+fallback.callCount() != 0 {
		t.Fatalf("ineligible providers were queried: paid=%d fallback=%d", paid.callCount(), fallback.callCount())
	}
	wt := e.get(t, store.OwnerID, w.ID)
	if wt.Status != api.WatchStatusUnavailable || wt.NextCheckAt.Sub(e.clock.Now()) != unavailableRetry {
		t.Fatalf("status=%s next=%v", wt.Status, wt.NextCheckAt)
	}
}

func TestDisabledTabMakesWatchUnavailable(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	ctx := context.Background()
	if _, err := e.st.SetDisabledVerticals(ctx, []api.Vertical{api.VerticalNews}); err != nil {
		t.Fatal(err)
	}
	w, err := e.st.CreateWatch(ctx, store.OwnerID, store.WatchDef{Query: "tab off", Vertical: api.VerticalNews, Providers: []string{freeType}})
	if err != nil {
		t.Fatal(err)
	}
	e.run(t)
	// Nothing was searched, so "last checked" (and the Check now cooldown) is untouched.
	if wt := e.get(t, store.OwnerID, w.ID); p.callCount() != 0 || wt.Status != api.WatchStatusUnavailable || wt.LastCheckedAt != nil {
		t.Fatalf("disabled tab polled: calls=%d watch=%+v", p.callCount(), wt)
	}
}

func TestSiteRulesApplyToNewItems(t *testing.T) {
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := newEnv(t, free(1, p))
	ctx := context.Background()
	e.watch(t, store.OwnerID, "rules")
	e.run(t)
	if _, err := e.st.UpsertDomainRule(ctx, store.OwnerID, "blocked.example", api.DomainActionBlock); err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(Interval)
	p.set("https://a.example/1", "https://blocked.example/x", "https://ok.example/y")
	e.run(t)
	got := e.items(t, store.OwnerID)
	if len(got) != 1 || got[0].Host != "ok.example" {
		t.Fatalf("site rules not applied: %+v", got)
	}
}

func TestUnprotectedStorageRefusesWatches(t *testing.T) {
	st, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if st.AlertsProtected() {
		t.Fatal("none mode without ZE_SECRET_KEY claims protection")
	}
	if _, err := st.CreateWatch(context.Background(), store.OwnerID, store.WatchDef{Query: "x", Vertical: api.VerticalWeb}); !errors.Is(err, store.ErrAlertsUnprotected) {
		t.Fatalf("create = %v", err)
	}
}

func TestEvaluateBoundsNewItemsAndSeen(t *testing.T) {
	var many []api.Result
	for i := range store.MaxWatchSeen + 50 {
		n, _ := urlnorm.Parse("https://many.example/p/" + strconv.Itoa(i))
		many = append(many, api.Result{ID: n.ID, URL: n.URL})
	}
	prev := store.WatchState{Baselined: []int64{1}}
	state, items, status := Evaluate(prev, &search.PollResult{Healthy: map[int64][]api.Result{1: many}})
	if status != api.WatchStatusOK || len(items) != MaxNewPerRun || len(state.Seen) != store.MaxWatchSeen {
		t.Fatalf("status=%s items=%d seen=%d", status, len(items), len(state.Seen))
	}
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour}
	for i, w := range want {
		if got := Backoff(i + 1); got != w {
			t.Errorf("Backoff(%d) = %v, want %v", i+1, got, w)
		}
	}
	if got := Backoff(30); got != Interval {
		t.Errorf("Backoff(30) = %v", got)
	}
}

func TestProfilesAreSeparate(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{t: time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)}
	st, boot, err := store.OpenKeyMode(ctx, store.KeyModeOptions{DataDir: t.TempDir(), SecretKey: testSecret, Now: clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	owner, err := st.RedeemClaim(ctx, secrets.ClaimKindOwner, boot.OwnerClaimToken)
	if err != nil {
		t.Fatal(err)
	}
	inv, _, err := st.CreateInvite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.RedeemClaim(ctx, secrets.ClaimKindInvite, inv)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{}
	p.set("https://a.example/1")
	e := withStore(st, clock, free(1, p))

	ow := e.watch(t, owner.UserID, "owner topic")
	mw := e.watch(t, member.UserID, "member topic")
	// Same query in another profile is not a duplicate.
	e.watch(t, member.UserID, "owner topic")
	e.w.PerProfile = 5
	e.run(t)

	if _, err := st.Watch(ctx, member.UserID, ow.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("member read owner's watch: %v", err)
	}
	if err := st.DeleteWatch(ctx, owner.UserID, mw.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("owner deleted member's watch: %v", err)
	}
	if _, err := st.SetWatchPaused(ctx, owner.UserID, mw.ID, true); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("owner paused member's watch: %v", err)
	}

	clock.Advance(Interval)
	p.set("https://a.example/1", "https://a.example/2")
	e.run(t)
	oi, mi := e.items(t, owner.UserID), e.items(t, member.UserID)
	if len(oi) != 1 || len(mi) != 2 {
		t.Fatalf("owner items=%d member items=%d", len(oi), len(mi))
	}
	for _, it := range oi {
		if it.WatchID != ow.ID {
			t.Fatalf("owner sees foreign item %+v", it)
		}
	}
	// Marking someone else's items read does nothing.
	if err := st.MarkAlertItemsRead(ctx, owner.UserID, api.AlertReadInput{IDs: []int64{mi[0].ID}}); err != nil {
		t.Fatal(err)
	}
	if sum, _ := st.AlertsSummary(ctx, member.UserID); sum.Unread != 2 || sum.Watches != 2 {
		t.Fatalf("member summary = %+v", sum)
	}

	// Deleting a profile removes its watches and items; the other is untouched.
	if err := st.DeleteProfile(ctx, member.UserID); err != nil {
		t.Fatal(err)
	}
	clock.Advance(Interval)
	calls := p.callCount()
	e.run(t)
	if p.callCount() != calls+1 {
		t.Fatalf("deleted profile's watches still polled: %d calls", p.callCount()-calls)
	}
	if sum, _ := st.AlertsSummary(ctx, member.UserID); sum.Watches != 0 || sum.Unread != 0 {
		t.Fatalf("deleted profile kept alerts: %+v", sum)
	}
}
