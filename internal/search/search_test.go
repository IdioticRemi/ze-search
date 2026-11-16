package search

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

type stubProvider struct {
	results []api.Result
	err     error
	next    string
	calls   atomic.Int32
	started chan struct{} // closed on first call, if set
	gate    chan struct{} // if set, Search blocks until closed
}

func (s *stubProvider) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb}
}

func (s *stubProvider) Search(context.Context, provider.Query) (*provider.Response, error) {
	if s.calls.Add(1) == 1 && s.started != nil {
		close(s.started)
	}
	if s.gate != nil {
		<-s.gate
	}
	if s.err != nil {
		return nil, s.err
	}
	return &provider.Response{Results: s.results, Next: s.next}, nil
}

func res(id, host, engine string) api.Result {
	return api.Result{ID: id, Host: host, URL: "https://" + host + "/" + id, Title: id,
		Sources: []api.Source{{Provider: "p", Engines: []string{engine}}}}
}

func web(text string) Request { return Request{Text: text, Vertical: provider.VerticalWeb} }

func ids(rs []api.Result) string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.ID
	}
	return strings.Join(out, ",")
}

func TestMergeInterleavesAndDedups(t *testing.T) {
	a := &stubProvider{results: []api.Result{res("1", "a.com", "x"), res("2", "b.com", "x")}}
	b := &stubProvider{results: []api.Result{res("2", "b.com", "y"), res("3", "c.com", "y")}}
	s := NewService([]provider.Instance{{ID: 1, Name: "A", Provider: a}, {ID: 2, Name: "B", Provider: b}})

	resp, err := s.Search(context.Background(), web("q"))
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(resp.Results); got != "1,2,3" {
		t.Fatalf("order = %s, want 1,2,3", got)
	}
	if len(resp.Results[1].Sources) != 2 {
		t.Errorf("duplicate should keep both sources: %+v", resp.Results[1].Sources)
	}
}

func TestPartialFailureIsDegradedNotFatal(t *testing.T) {
	ok := &stubProvider{results: []api.Result{res("1", "a.com", "x")}}
	bad := &stubProvider{err: &provider.RateLimitedError{RetryAfter: time.Minute}}
	s := NewService([]provider.Instance{{ID: 1, Name: "ok", Provider: ok}, {ID: 2, Name: "bad", Provider: bad}})

	resp, err := s.Search(context.Background(), web("q"))
	if err != nil || len(resp.Results) != 1 {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	if len(resp.Degraded) != 1 || resp.Degraded[0].Reason != "rate limited" {
		t.Errorf("degraded = %+v", resp.Degraded)
	}
	if st := s.Status(2); st.State != api.ProviderStateError {
		t.Errorf("status = %+v", st)
	}
}

func TestAllFailedIsErrorAndNotCached(t *testing.T) {
	bad := &stubProvider{err: provider.ErrUnavailable}
	s := NewService([]provider.Instance{{ID: 1, Name: "bad", Provider: bad}})
	for range 2 {
		if _, err := s.Search(context.Background(), web("q")); !errors.Is(err, ErrAllFailed) {
			t.Fatalf("err = %v", err)
		}
	}
	if n := bad.calls.Load(); n != 2 {
		t.Errorf("failures must not be cached: %d calls", n)
	}
}

func TestEmptyDegradedIsNotCached(t *testing.T) {
	empty := &stubProvider{}
	bad := &stubProvider{err: provider.ErrUnavailable}
	s := NewService([]provider.Instance{{ID: 1, Name: "empty", Provider: empty}, {ID: 2, Name: "bad", Provider: bad}})
	for range 2 {
		resp, err := s.Search(context.Background(), web("q"))
		if err != nil || len(resp.Results) != 0 || len(resp.Degraded) != 1 {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
	}
	if n := empty.calls.Load(); n != 2 {
		t.Errorf("an empty answer with failed sources must not be cached: %d calls", n)
	}
}

func TestCacheAndInflightCoalescing(t *testing.T) {
	p := &stubProvider{
		results: []api.Result{res("1", "a.com", "x")},
		started: make(chan struct{}),
		gate:    make(chan struct{}),
	}
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})

	done := make(chan error, 2)
	go func() { _, err := s.Search(context.Background(), web("q")); done <- err }()
	<-p.started // first request is in flight
	go func() { _, err := s.Search(context.Background(), web("  q  ")); done <- err }()
	close(p.gate)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Search(context.Background(), web("q")); err != nil {
		t.Fatal(err)
	}
	// The second goroutine may have joined the in-flight call or hit the
	// cache; either way upstream sees exactly one request.
	if n := p.calls.Load(); n != 1 {
		t.Errorf("provider called %d times, want 1", n)
	}
}

func TestDomainRulesApplyAfterCache(t *testing.T) {
	p := &stubProvider{results: []api.Result{res("1", "a.com", "x"), res("2", "sub.blocked.org", "x")}}
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	ctx := context.Background()
	first, _ := s.Search(ctx, web("q"))
	req := web("q")
	req.BlockedDomains = []string{"blocked.org"}
	blocked, _ := s.Search(ctx, req)
	if len(first.Results) != 2 || len(blocked.Results) != 1 || p.calls.Load() != 1 {
		t.Errorf("first=%d blocked=%d calls=%d", len(first.Results), len(blocked.Results), p.calls.Load())
	}
	place := res("p1", "openstreetmap.org", "node/1")
	place.Kind = api.ResultKindPlace
	p.results = []api.Result{place}
	s.SetInstances([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	req.BlockedDomains = []string{"openstreetmap.org"}
	places, err := s.Search(ctx, req)
	if err != nil || len(places.Results) != 1 {
		t.Fatalf("domain rules filtered places: %+v, %v", places, err)
	}
}

func TestCursorsRoundTripPerProvider(t *testing.T) {
	a := &stubProvider{results: []api.Result{res("1", "a.com", "x")}, next: "2"}
	b := &stubProvider{results: []api.Result{res("9", "b.com", "x")}} // no further pages
	s := NewService([]provider.Instance{{ID: 1, Name: "A", Provider: a}, {ID: 2, Name: "B", Provider: b}})
	resp, _ := s.Search(context.Background(), web("q"))
	if resp.Next == "" {
		t.Fatal("expected next cursor")
	}
	page2 := web("q")
	page2.Cursor = resp.Next
	if _, err := s.Search(context.Background(), page2); err != nil {
		t.Fatal(err)
	}
	if n := b.calls.Load(); n != 1 {
		t.Errorf("exhausted provider B queried for page 2 (%d calls)", n)
	}
	bad := web("q")
	bad.Cursor = "%%%"
	if _, err := s.Search(context.Background(), bad); !errors.Is(err, ErrBadCursor) {
		t.Errorf("bad cursor err = %v", err)
	}
}
