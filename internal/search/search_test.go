package search

import (
	"context"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
	"github.com/IdioticRemi/ze-search/internal/store"
)

type stubProvider struct {
	results []api.Result
	err     error
	next    string
	calls   atomic.Int32
	started chan struct{} // closed on first call, if set
	entered chan struct{} // sent to on each call, if set
	gate    chan struct{} // if set, Search blocks until closed
	mu      sync.Mutex
	seen    []provider.Query
	fn      func(context.Context, provider.Query) (*provider.Response, error)
	verts   []provider.Vertical // defaults to web and news
}

func (s *stubProvider) Verticals() []provider.Vertical {
	if s.verts != nil {
		return s.verts
	}
	return []provider.Vertical{provider.VerticalWeb, provider.VerticalNews}
}

func (s *stubProvider) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	s.mu.Lock()
	s.seen = append(s.seen, q)
	s.mu.Unlock()
	if s.calls.Add(1) == 1 && s.started != nil {
		close(s.started)
	}
	if s.entered != nil {
		s.entered <- struct{}{}
	}
	if s.gate != nil {
		<-s.gate
	}
	if s.fn != nil {
		return s.fn(ctx, q)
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
	t.Run("lens emptiness controls lifetime", func(t *testing.T) {
		for _, tt := range []struct {
			domains  []string
			degraded []api.Degraded
			want     time.Duration
		}{
			{[]string{"other.com"}, nil, emptyResultTTL},
			{[]string{"other.com"}, []api.Degraded{{Provider: "bad"}}, 0},
			{[]string{"a.com"}, nil, resultTTL},
		} {
			raw := &api.SearchResponse{Results: []api.Result{res("a", "a.com", "x")}, Degraded: tt.degraded}
			if got := responseTTL(applyLens(raw, tt.domains)); got != tt.want {
				t.Fatalf("ttl=%v want=%v", got, tt.want)
			}
			if len(raw.Results) != 1 {
				t.Fatal("raw cache changed")
			}
		}
		p := &stubProvider{results: []api.Result{res("a", "a.com", "x")}}
		bad := &stubProvider{err: provider.ErrUnavailable}
		s := NewService([]provider.Instance{{ID: 1, Name: "ok", Provider: p}, {ID: 2, Name: "bad", Provider: bad}})
		req := web("q site:other.com")
		req.LensDomains = []string{"other.com"}
		for range 2 {
			if _, err := s.Search(context.Background(), req); err != nil {
				t.Fatal(err)
			}
		}
		if p.calls.Load() != 2 {
			t.Fatal("scoped empty failure was cached")
		}
	})
	for _, vertical := range []provider.Vertical{provider.VerticalWeb, provider.VerticalNews} {
		t.Run(string(vertical), func(t *testing.T) {
			empty := &stubProvider{}
			bad := &stubProvider{err: provider.ErrUnavailable}
			s := NewService([]provider.Instance{{ID: 1, Name: "empty", Provider: empty}, {ID: 2, Name: "bad", Provider: bad}})
			for range 2 {
				resp, err := s.Search(context.Background(), Request{Text: "q", Vertical: vertical})
				if err != nil || len(resp.Results) != 0 || len(resp.Degraded) != 1 {
					t.Fatalf("resp=%+v err=%v", resp, err)
				}
			}
			if n := empty.calls.Load(); n != 2 {
				t.Errorf("an empty answer with failed sources must not be cached: %d calls", n)
			}
		})
	}
}

func TestCacheAndInflightCoalescing(t *testing.T) {
	p := &stubProvider{
		results: []api.Result{res("1", "a.com", "x")},
		started: make(chan struct{}),
		gate:    make(chan struct{}),
	}
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})

	const callers = 32
	done := make(chan error, callers)
	start := make(chan struct{})
	for range callers {
		go func() { <-start; _, err := s.Search(context.Background(), web("  q  ")); done <- err }()
	}
	close(start)
	<-p.started // first request is in flight
	close(p.gate)
	for range callers {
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
	t.Run("lens copies and cache keys", func(t *testing.T) {
		p := &stubProvider{results: []api.Result{res("a", "a.com", "x"), res("sub", "sub.a.com", "x"), res("fake", "nota.com", "x"), res("b", "b.com", "x")}}
		s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
		ctx := context.Background()
		first, _ := s.Search(ctx, web("q"))
		for _, tt := range []struct {
			domains []string
			rules   []api.DomainRule
			want    string
		}{
			{[]string{"a.com"}, nil, "a,sub"},
			{[]string{"b.com"}, nil, "b"},
			{[]string{"a.com"}, []api.DomainRule{{Domain: "a.com", Action: api.DomainActionBlock}}, ""},
			{nil, nil, "a,sub,fake,b"},
		} {
			req := web("q")
			req.LensDomains = tt.domains
			req.Rules = tt.rules
			got, err := s.Search(ctx, req)
			if err != nil || ids(got.Results) != tt.want {
				t.Fatalf("got=%+v err=%v", got, err)
			}
		}
		if ids(first.Results) != "a,sub,fake,b" || p.calls.Load() != 1 {
			t.Fatal("lens mutated or bypassed shared cache")
		}
		req := web("q site:a.com")
		req.LensDomains = []string{"a.com"}
		if _, err := s.Search(ctx, req); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Search(ctx, req); err != nil {
			t.Fatal(err)
		}
		if p.calls.Load() != 2 {
			t.Fatal("plain and rewritten searches must use distinct entries")
		}
		cached, ok := s.results.Get(strings.Join([]string{"web", "q", "", "", "0", ""}, "\x00"))
		if !ok || ids(cached.Results) != "a,sub,fake,b" {
			t.Fatal("cached results changed")
		}
	})
	p := &stubProvider{results: []api.Result{res("0", "a.com", "x"), res("1", "b.com", "x"), res("2", "sub.c.com", "x"), res("3", "d.com", "x"), res("4", "e.com", "x"), res("5", "f.com", "x"), res("6", "g.com", "x")}}
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	ctx := context.Background()
	first, _ := s.Search(ctx, web("q"))
	for _, tt := range []struct {
		name   string
		rules  []api.DomainRule
		want   string
		marked string
	}{
		{"block", []api.DomainRule{{Domain: "c.com", Action: api.DomainActionBlock}}, "0,1,3,4,5,6", ""},
		{"pin", []api.DomainRule{{Domain: "f.com", Action: api.DomainActionPin}}, "5,0,1,2,3,4,6", "5"},
		{"lower", []api.DomainRule{{Domain: "a.com", Action: api.DomainActionLower}}, "1,2,3,4,5,6,0", "0"},
		{"raise", []api.DomainRule{{Domain: "g.com", Action: api.DomainActionRaise}}, "0,1,6,2,3,4,5", "6"},
		{"raise near top", []api.DomainRule{{Domain: "c.com", Action: api.DomainActionRaise}}, "2,0,1,3,4,5,6", "2"},
		{"two raised", []api.DomainRule{{Domain: "f.com", Action: api.DomainActionRaise}, {Domain: "g.com", Action: api.DomainActionRaise}}, "0,5,1,6,2,3,4", "5"},
		{"longest", []api.DomainRule{{Domain: "c.com", Action: api.DomainActionBlock}, {Domain: "sub.c.com", Action: api.DomainActionPin}}, "2,0,1,3,4,5,6", "2"},
		{"mixed", []api.DomainRule{{Domain: "f.com", Action: api.DomainActionPin}, {Domain: "g.com", Action: api.DomainActionPin}, {Domain: "a.com", Action: api.DomainActionLower}, {Domain: "c.com", Action: api.DomainActionRaise}, {Domain: "d.com", Action: api.DomainActionBlock}}, "5,6,2,1,4,0", "5"},
		{"no match", []api.DomainRule{{Domain: "com.invalid", Action: api.DomainActionPin}}, "0,1,2,3,4,5,6", ""},
		{"stored www label is significant", []api.DomainRule{{Domain: "www.c.com", Action: api.DomainActionBlock}}, "0,1,2,3,4,5,6", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := web("q")
			req.Rules = tt.rules
			got, err := s.Search(ctx, req)
			if err != nil || ids(got.Results) != tt.want {
				t.Fatalf("results=%v err=%v want=%s", ids(got.Results), err, tt.want)
			}
			if got.Hidden != len(first.Results)-len(got.Results) {
				t.Errorf("hidden=%d", got.Hidden)
			}
			cached, ok := s.results.Get(strings.Join([]string{"web", "q", "", "", "0", ""}, "\x00"))
			if !ok || cached.Hidden != 0 {
				t.Fatal("cached hidden count changed")
			}
			for _, r := range cached.Results {
				if r.Rule != "" || r.Effect != "" || r.EffectTag != "" || r.EffectSource != "" || r.OriginalIndex != nil {
					t.Fatal("cached result metadata changed")
				}
			}
			for _, r := range got.Results {
				if r.Effect != r.Rule || r.EffectTag != "" || (r.ID == tt.marked && r.Rule == "") {
					t.Errorf("wrong rule mark: %+v", r)
				}
				if r.ID == "2" && r.Rule != "" {
					domain := "c.com"
					if tt.name == "longest" {
						domain = "sub.c.com"
					}
					if r.EffectSource != domain {
						t.Errorf("rule origin = %q, want %q", r.EffectSource, domain)
					}
				}
			}
			if ids(first.Results) != "0,1,2,3,4,5,6" || p.calls.Load() != 1 {
				t.Fatal("cache changed or refetched")
			}
			for _, r := range first.Results {
				if r.Rule != "" || r.Effect != "" || r.EffectTag != "" {
					t.Fatal("cached rule mutated")
				}
			}
		})
	}
	for _, vertical := range []provider.Vertical{provider.VerticalImages, "maps", "news", "videos"} {
		req := Request{Vertical: vertical, Rules: []api.DomainRule{{Domain: "a.com", Action: api.DomainActionLower}, {Domain: "b.com", Action: api.DomainActionBlock}}}
		got := applyDomainRules(first, req)
		want := "2,3,4,5,6,0"
		if vertical == provider.VerticalImages {
			want = "0,2,3,4,5,6"
		}
		if vertical == "maps" {
			want = "0,1,2,3,4,5,6"
		}
		if ids(got.Results) != want {
			t.Errorf("%s: %s", vertical, ids(got.Results))
		}
		for _, r := range got.Results {
			var effect api.DomainAction
			if r.ID == "0" && (vertical == "news" || vertical == "videos") {
				effect = api.DomainActionLower
			}
			if r.Effect != effect || r.EffectTag != "" {
				t.Errorf("%s: metadata=%+v", vertical, r)
			}
		}
	}
	for _, tag := range []api.DomainTag{api.DomainTagPaywall, api.DomainTagConsentWall, api.DomainTagUnreliable, api.DomainTagTrusted} {
		for _, effect := range []api.TagEffect{api.TagEffectLabel, api.TagEffectLower, api.TagEffectHide, api.TagEffectRaise} {
			for _, rule := range []api.DomainAction{"", api.DomainActionPin, api.DomainActionRaise, api.DomainActionLower, api.DomainActionBlock} {
				t.Run(string(tag)+"/"+string(effect)+"/"+string(rule), func(t *testing.T) {
					req := web("q")
					req.Tags = []api.DomainTags{{Domain: "c.com", Tags: []api.DomainTag{tag}}}
					req.TagEffects = map[api.DomainTag]api.TagEffect{tag: effect}
					if rule != "" {
						req.Rules = []api.DomainRule{{Domain: "c.com", Action: rule}}
					}
					action := rule
					if action == "" {
						switch effect {
						case api.TagEffectHide:
							action = api.DomainActionBlock
						case api.TagEffectLower:
							action = api.DomainActionLower
						case api.TagEffectRaise:
							action = api.DomainActionRaise
						}
					}
					want := "0,1,2,3,4,5,6"
					switch action {
					case api.DomainActionBlock:
						want = "0,1,3,4,5,6"
					case api.DomainActionLower:
						want = "0,1,3,4,5,6,2"
					case api.DomainActionRaise, api.DomainActionPin:
						want = "2,0,1,3,4,5,6"
					}
					got, err := s.Search(ctx, req)
					if err != nil || ids(got.Results) != want || got.Hidden != 7-len(got.Results) {
						t.Fatalf("got=%+v err=%v want=%s", got, err, want)
					}
					for _, r := range got.Results {
						if r.ID != "2" {
							if r.Effect != "" || r.EffectTag != "" {
								t.Errorf("ordinary row annotated: %+v", r)
							}
							continue
						}
						var cause api.DomainTag
						if rule == "" && action != "" {
							cause = tag
						}
						var source string
						if rule != "" {
							source = "c.com"
						}
						if len(r.Tags) != 1 || r.Tags[0] != tag || r.Rule != rule || r.Effect != action || r.EffectTag != cause || r.EffectSource != source {
							t.Fatalf("metadata=%+v", r)
						}
					}
					cached, _ := s.results.Get(strings.Join([]string{"web", "q", "", "", "0", ""}, "\x00"))
					if cached.Hidden != 0 {
						t.Fatal("cached hidden mutated")
					}
					for _, r := range cached.Results {
						if len(r.Tags) != 0 || r.Rule != "" || r.Effect != "" || r.EffectTag != "" || r.OriginalIndex != nil {
							t.Fatal("cached metadata mutated")
						}
					}
					if p.calls.Load() != 1 {
						t.Fatal("effect change refetched upstream")
					}
				})
			}
		}
	}
	for _, tt := range []struct {
		vertical provider.Vertical
		effect   api.TagEffect
		want     string
		tags     int
		cause    api.DomainTag
	}{
		{provider.VerticalWeb, api.TagEffectLower, "0,1,3,4,5,6,2", 3, api.DomainTagPaywall},
		{provider.VerticalWeb, api.TagEffectHide, "0,1,3,4,5,6", 0, ""},
		{provider.VerticalImages, api.TagEffectLower, "0,1,2,3,4,5,6", 0, ""},
		{provider.VerticalImages, api.TagEffectHide, "0,1,3,4,5,6", 0, ""},
		{"maps", api.TagEffectHide, "0,1,2,3,4,5,6", 0, ""},
		{"news", api.TagEffectLower, "0,1,3,4,5,6,2", 3, api.DomainTagPaywall},
		{"videos", api.TagEffectLower, "0,1,3,4,5,6,2", 3, api.DomainTagPaywall},
	} {
		// Paywall wins a tie with Cookie wall even when the subdomain supplies Cookie wall.
		req := Request{Vertical: tt.vertical, Tags: []api.DomainTags{{Domain: "c.com", Tags: []api.DomainTag{api.DomainTagPaywall, api.DomainTagTrusted}}, {Domain: "sub.c.com", Tags: []api.DomainTag{api.DomainTagConsentWall}}}, TagEffects: map[api.DomainTag]api.TagEffect{api.DomainTagPaywall: tt.effect, api.DomainTagConsentWall: api.TagEffectLower, api.DomainTagTrusted: api.TagEffectRaise}}
		got := applyDomainRules(first, req)
		if ids(got.Results) != tt.want || got.Hidden != 7-len(got.Results) {
			t.Fatalf("%s %s: %+v", tt.vertical, tt.effect, got)
		}
		for _, r := range got.Results {
			if r.ID != "2" {
				continue
			}
			var effect api.DomainAction
			if tt.cause != "" {
				effect = api.DomainActionLower
			}
			if len(r.Tags) != tt.tags || r.Effect != effect || r.EffectTag != tt.cause {
				t.Fatalf("%s: metadata=%+v", tt.vertical, r)
			}
		}
	}
	// Reputation lists: off unless passed, and the owner's tags and
	// dismissals always win.
	bpc := reputation.NewList("bpc", map[string]api.DomainTag{"c.com": api.DomainTagPaywall, "d.com": api.DomainTagUnreliable})
	rsp := reputation.NewList("rsp", map[string]api.DomainTag{"b.com": api.DomainTagTrusted, "sub.c.com": api.DomainTagUnreliable})
	nested := reputation.NewList("nested", map[string]api.DomainTag{"c.com": api.DomainTagTrusted, "sub.c.com": api.DomainTagUnreliable})
	all := "unreliable@rsp:sub.c.com,paywall@bpc:c.com"
	for _, tt := range []struct {
		name  string
		lists []*reputation.List
		tags  []api.DomainTags
		want  string
		// For result 2 (sub.c.com): its tags, and every list match as
		// tag@list:domain, sent whether or not the owner overrides it.
		tags2, listed string
	}{
		{"lists off", nil, nil, "0,1,2,3,4,5,6", "", ""},
		{"lists apply", []*reputation.List{bpc, rsp}, nil, "1,0,4,5,6,2,3", "paywall,unreliable", all},
		{"one list", []*reputation.List{bpc}, nil, "0,1,2,4,5,6,3", "paywall", "paywall@bpc:c.com"},
		{"longest match per list", []*reputation.List{nested}, nil, "0,1,3,4,5,6,2", "unreliable", "unreliable@nested:sub.c.com"},
		{"owner tag kept", []*reputation.List{bpc, rsp}, []api.DomainTags{{Domain: "sub.c.com", Tags: []api.DomainTag{api.DomainTagPaywall}}}, "1,0,4,5,6,2,3", "paywall,unreliable", all},
		{"owner supplies same winning tag", []*reputation.List{bpc, rsp}, []api.DomainTags{{Domain: "b.com", Tags: []api.DomainTag{api.DomainTagTrusted}}}, "1,0,4,5,6,2,3", "paywall,unreliable", all},
		{"dismissal covers subdomains", []*reputation.List{bpc, rsp}, []api.DomainTags{{Domain: "c.com", Dismissed: []api.DomainTag{api.DomainTagUnreliable}}}, "1,0,2,4,5,6,3", "paywall", all},
		{"dismissal skips parents", []*reputation.List{bpc, rsp}, []api.DomainTags{{Domain: "x.d.com", Dismissed: []api.DomainTag{api.DomainTagUnreliable}}}, "1,0,4,5,6,2,3", "paywall,unreliable", all},
		{"owner opposite wins", []*reputation.List{bpc, rsp}, []api.DomainTags{{Domain: "c.com", Tags: []api.DomainTag{api.DomainTagTrusted}}}, "1,2,0,4,5,6,3", "paywall,trusted", all},
	} {
		req := Request{Vertical: provider.VerticalWeb, Lists: tt.lists, Tags: tt.tags, TagEffects: map[api.DomainTag]api.TagEffect{api.DomainTagPaywall: api.TagEffectLabel, api.DomainTagUnreliable: api.TagEffectLower, api.DomainTagTrusted: api.TagEffectRaise}}
		got := applyDomainRules(first, req)
		var tags2, listed []string
		for _, r := range got.Results {
			if r.ID == "1" {
				var effect api.DomainAction
				var cause api.DomainTag
				var source string
				if slices.Contains(tt.lists, rsp) {
					effect, cause = api.DomainActionRaise, api.DomainTagTrusted
					source = rsp.Meta.ID
					if tt.name == "owner supplies same winning tag" {
						source = ""
					}
				}
				if r.Effect != effect || r.EffectTag != cause || r.EffectSource != source || r.Rule != "" {
					t.Errorf("%s: wrong Trusted list effect: %+v", tt.name, r)
				}
			}
			if r.ID != "2" {
				continue
			}
			for _, tag := range r.Tags {
				tags2 = append(tags2, string(tag))
			}
			for _, l := range r.ListTags {
				listed = append(listed, string(l.Tag)+"@"+l.List+":"+l.Domain)
			}
			var effect api.DomainAction
			var cause api.DomainTag
			var source string
			switch {
			case slices.Contains(r.Tags, api.DomainTagUnreliable):
				effect, cause = api.DomainActionLower, api.DomainTagUnreliable
				source = rsp.Meta.ID
				if slices.Contains(tt.lists, nested) {
					source = nested.Meta.ID
				}
			case slices.Contains(r.Tags, api.DomainTagTrusted):
				effect, cause = api.DomainActionRaise, api.DomainTagTrusted
			}
			if r.Effect != effect || r.EffectTag != cause || r.EffectSource != source || r.Rule != "" {
				t.Errorf("%s: wrong list effect: %+v", tt.name, r)
			}
		}
		if ids(got.Results) != tt.want || got.Hidden != 0 || strings.Join(tags2, ",") != tt.tags2 || strings.Join(listed, ",") != tt.listed {
			t.Errorf("%s: results=%s tags=%v listed=%v", tt.name, ids(got.Results), tags2, listed)
		}
	}
	label := web("q")
	label.Lists = []*reputation.List{rsp}
	label.TagEffects = map[api.DomainTag]api.TagEffect{api.DomainTagTrusted: api.TagEffectLabel}
	labeled, err := s.Search(ctx, label)
	if err != nil || ids(labeled.Results) != "0,1,2,3,4,5,6" || labeled.Hidden != 0 {
		t.Fatalf("label-only list changed ranking: %+v, %v", labeled, err)
	}
	if r := labeled.Results[1]; !slices.Equal(r.Tags, []api.DomainTag{api.DomainTagTrusted}) || r.Effect != "" || r.EffectTag != "" {
		t.Errorf("label-only metadata: %+v", r)
	}
	cached, _ := s.results.Get(strings.Join([]string{"web", "q", "", "", "0", ""}, "\x00"))
	if r := cached.Results[1]; p.calls.Load() != 1 || len(r.Tags) != 0 || len(r.ListTags) != 0 || r.Effect != "" || r.EffectTag != "" {
		t.Errorf("list ranking changed the shared cache: %+v", r)
	}
	for _, r := range applyDomainRules(first, Request{Vertical: provider.VerticalImages, Lists: []*reputation.List{bpc}}).Results {
		if len(r.Tags) != 0 || len(r.ListTags) != 0 || r.Effect != "" || r.EffectTag != "" {
			t.Fatalf("images annotated: %+v", r)
		}
	}
	place := res("p1", "openstreetmap.org", "node/1")
	place.Kind = api.ResultKindPlace
	place.Place = &api.PlaceInfo{Lat: 51, Lon: 3, Address: "Street 9, Belgium", Country: "Belgium", CountryCode: "be"}
	p.results = []api.Result{place}
	s.SetInstances([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	for _, action := range []api.DomainAction{"", api.DomainActionBlock, api.DomainActionLower, api.DomainActionRaise, api.DomainActionPin} {
		req := web("q")
		req.Rules = []api.DomainRule{{Domain: "openstreetmap.org", Action: action}}
		req.Tags = []api.DomainTags{{Domain: "openstreetmap.org", Tags: []api.DomainTag{api.DomainTagUnreliable}}}
		req.TagEffects = map[api.DomainTag]api.TagEffect{api.DomainTagUnreliable: api.TagEffectHide}
		places, err := s.Search(ctx, req)
		if err != nil || len(places.Results) != 1 {
			t.Fatalf("site rules or tags filtered places: %+v, %v", places, err)
		}
		if r := places.Results[0]; places.Hidden != 0 || r.Rule != "" || r.Effect != "" || r.EffectTag != "" || len(r.Tags) != 0 {
			t.Fatalf("site rules or tags annotated places: %+v", places)
		}
	}
	req := web("q")
	places, err := s.Search(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	calls := p.calls.Load()
	for _, home := range []*api.HomeArea{
		{Lat: 51, Lon: 3, CountryCode: "be"},
		{Lat: 51.1, Lon: 3, CountryCode: "fr"},
		{Lat: 51, Lon: 3, Country: "Belgium"},
	} {
		req.HomeArea = home
		annotated, err := s.Search(ctx, req)
		if err != nil || annotated.Results[0].Place.DistanceM == nil {
			t.Fatalf("distance missing: %+v %v", annotated, err)
		}
		want := int(math.Round(distanceM(home.Lat, home.Lon, 51, 3)))
		if *annotated.Results[0].Place.DistanceM != want {
			t.Fatalf("distance = %d want %d", *annotated.Results[0].Place.DistanceM, want)
		}
		if (home.CountryCode == "be" || home.Country == "Belgium") && annotated.Results[0].Place.Address != "Street 9" {
			t.Fatal("same country still shown")
		}
		if home.CountryCode == "fr" && annotated.Results[0].Place.Address != "Street 9, Belgium" {
			t.Fatal("different country hidden")
		}
	}
	req.HomeArea, req.NearMe = &api.HomeArea{}, true
	filtered, _ := s.Search(ctx, req)
	if len(filtered.Results) != 0 {
		t.Fatal("distant place retained")
	}
	req.HomeArea, req.NearMe = nil, false
	unchanged, _ := s.Search(ctx, req)
	if p.calls.Load() != calls || unchanged.Results[0].Place.DistanceM != nil || unchanged.Results[0].Place.Address != "Street 9, Belgium" || places.Results[0].Place.DistanceM != nil {
		t.Fatal("home area modified shared cache or caused another upstream call")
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

func TestPrevFirstMarksTheWayBackToPageOne(t *testing.T) {
	// Numbered pages, like SearXNG: the cursor is the page number.
	p := &stubProvider{fn: func(_ context.Context, q provider.Query) (*provider.Response, error) {
		page := 1
		if q.Cursor != "" {
			page, _ = strconv.Atoi(q.Cursor)
		}
		out := &provider.Response{Results: []api.Result{res(strconv.Itoa(page), "a.com", "x")}, Next: strconv.Itoa(page + 1)}
		if page > 1 {
			out.Prev = strconv.Itoa(page - 1)
		}
		return out, nil
	}}
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	at := func(cursor string) *api.SearchResponse {
		t.Helper()
		req := web("q")
		req.Cursor = cursor
		resp, err := s.Search(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	p1 := at("")
	p2 := at(p1.Next)
	p3 := at(p2.Next)
	back := at(p3.Prev)
	// A cursor from before page numbers were recorded.
	old := at(encodeCursor(map[string]string{"1": "2"}))
	if oldNext, err := decodeCursor(old.Next); err != nil || len(oldNext) != 1 || oldNext["1"] != "3" {
		t.Errorf("old cursor's next = %v (%v), want only provider 1 at page 3", oldNext, err)
	}
	for _, tc := range []struct {
		name      string
		resp      *api.SearchResponse
		id        string
		hasPrev   bool
		prevFirst bool
	}{
		{"page 1", p1, "1", false, false},
		{"page 2", p2, "2", true, true},
		{"page 3", p3, "3", true, false},
		{"back to page 2", back, "2", true, true},
		{"old page 2 cursor", old, "2", true, false},
	} {
		if got := tc.resp.Results[0].ID; got != tc.id {
			t.Errorf("%s: result %q, want %q", tc.name, got, tc.id)
		}
		if (tc.resp.Prev != "") != tc.hasPrev || tc.resp.PrevFirst != tc.prevFirst {
			t.Errorf("%s: prev=%q prevFirst=%v, want prev=%v prevFirst=%v", tc.name, tc.resp.Prev, tc.resp.PrevFirst, tc.hasPrev, tc.prevFirst)
		}
	}
}

func TestRepeatedProviderCursorEndsPaging(t *testing.T) {
	p := &stubProvider{results: []api.Result{res("1", "a.com", "x")}, next: "2"} // stuck on "2"
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	p1, err := s.Search(context.Background(), web("q"))
	if err != nil || p1.Next == "" {
		t.Fatalf("page 1: next=%q err=%v", p1.Next, err)
	}
	req := web("q")
	req.Cursor = p1.Next
	p2, err := s.Search(context.Background(), req)
	if err != nil || p2.Next != "" {
		t.Fatalf("page 2 repeats the provider cursor: next=%q err=%v, want none", p2.Next, err)
	}
}

func TestLanguageCacheAndSingleflightIsolation(t *testing.T) {
	p := &stubProvider{results: []api.Result{res("1", "a.com", "x")}}
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	ctx := context.Background()

	for _, lang := range []string{"fr", "fr", "nl", "auto", "nl"} {
		req := web("q")
		req.Language = lang
		if _, err := s.Search(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	p.mu.Lock()
	gotLangs := make([]string, len(p.seen))
	for i, q := range p.seen {
		gotLangs[i] = q.Language
	}
	p.mu.Unlock()
	if want := []string{"fr", "nl", "auto"}; !slices.Equal(gotLangs, want) {
		t.Fatalf("provider languages = %v, want %v", gotLangs, want)
	}

	// Concurrent in-flight searches with distinct languages must not coalesce together.
	concurrent := &stubProvider{
		results: []api.Result{res("1", "a.com", "x")},
		entered: make(chan struct{}, 2),
		gate:    make(chan struct{}),
	}
	s2 := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: concurrent}})
	errs := make(chan error, 4)
	for _, lang := range []string{"fr", "fr", "nl", "nl"} {
		go func() {
			req := web("inflight")
			req.Language = lang
			_, err := s2.Search(ctx, req)
			errs <- err
		}()
	}
	<-concurrent.entered
	<-concurrent.entered
	close(concurrent.gate)
	for range 4 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if n := concurrent.calls.Load(); n != 2 {
		t.Fatalf("expected 2 upstream calls (one per language), got %d", n)
	}
}

func TestOmitDomainsPostCacheFiltering(t *testing.T) {
	ctx := context.Background()
	p := &stubProvider{
		results: []api.Result{
			res("exact", "example.com", "x"),
			res("sub", "news.example.com", "x"),
			res("lookalike", "notexample.com", "x"),
			res("suffix-trick", "example.com.evil.org", "x"),
			res("blocked", "blocked.org", "x"),
			res("other", "other.org", "x"),
		},
		next: "2",
	}
	s := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: p}})
	rules := []api.DomainRule{
		{Domain: "example.com", Action: api.DomainActionPin},
		{Domain: "blocked.org", Action: api.DomainActionBlock},
	}

	// First request with omit=example.com removes exact + subdomain (including pinned),
	// keeps lookalikes and other hosts, and keeps permanent Hidden separate from Omitted.
	req := Request{
		Text:        "Bruxelles & Gent: what changed?",
		Vertical:    provider.VerticalNews,
		Rules:       rules,
		OmitDomains: []string{"example.com"},
	}
	filtered, err := s.Search(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(filtered.Results); got != "lookalike,suffix-trick,other" {
		t.Fatalf("filtered ids = %s, want lookalike,suffix-trick,other", got)
	}
	if filtered.Omitted != 2 || filtered.Hidden != 1 || filtered.Next == "" {
		t.Fatalf("omitted=%d hidden=%d next=%q, want 2 / 1 / non-empty", filtered.Omitted, filtered.Hidden, filtered.Next)
	}

	// Omitting a subdomain never broadens to its parent or sibling.
	subReq := req
	subReq.OmitDomains = []string{"news.example.com"}
	subFiltered, err := s.Search(ctx, subReq)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(subFiltered.Results); got != "exact,lookalike,suffix-trick,other" || subFiltered.Omitted != 1 {
		t.Fatalf("subdomain omit ids=%s omitted=%d, want exact,lookalike,suffix-trick,other / 1", got, subFiltered.Omitted)
	}

	// Preserving a remaining leading www. label (from www.www.example.com) never broadens to example.com.
	wwwProvider := &stubProvider{
		results: []api.Result{
			res("www", "www.example.com", "x"),
			res("root", "example.com", "x"),
			res("sib", "sports.example.com", "x"),
		},
	}
	wwwSvc := NewService([]provider.Instance{{ID: 1, Name: "p", Provider: wwwProvider}})
	wwwResp, err := wwwSvc.Search(ctx, Request{Text: "q", Vertical: provider.VerticalNews, OmitDomains: []string{"www.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(wwwResp.Results); got != "root,sib" || wwwResp.Omitted != 1 {
		t.Fatalf("www-prefixed omit ids=%s omitted=%d, want root,sib / 1", got, wwwResp.Omitted)
	}

	// All-excluded page preserves Next cursor and counts only visible omitted rows.
	allReq := req
	allReq.OmitDomains = []string{"example.com", "notexample.com", "example.com.evil.org", "other.org"}
	allOmitted, err := s.Search(ctx, allReq)
	if err != nil {
		t.Fatal(err)
	}
	if len(allOmitted.Results) != 0 || allOmitted.Omitted != 5 || allOmitted.Hidden != 1 || allOmitted.Next == "" {
		t.Fatalf("all-omitted: len=%d omitted=%d hidden=%d next=%q", len(allOmitted.Results), allOmitted.Omitted, allOmitted.Hidden, allOmitted.Next)
	}

	// Removing omit hits the warm shared cache and restores original visible rows,
	// without revealing permanently blocked sites or calling the provider again.
	unfiltered := req
	unfiltered.OmitDomains = nil
	restored, err := s.Search(ctx, unfiltered)
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(restored.Results); got != "exact,sub,lookalike,suffix-trick,other" || restored.Omitted != 0 || restored.Hidden != 1 {
		t.Fatalf("restored ids=%s omitted=%d hidden=%d", got, restored.Omitted, restored.Hidden)
	}
	if p.calls.Load() != 1 {
		t.Fatalf("expected 1 upstream call across all omit variations, got %d", p.calls.Load())
	}
	if p.seen[0].Text != "Bruxelles & Gent: what changed?" {
		t.Fatalf("provider query text mutated to %q", p.seen[0].Text)
	}

	// Non-Web/News verticals ignore OmitDomains.
	imgProvider := &stubProvider{results: []api.Result{res("i1", "example.com", "x")}}
	imgSvc := NewService([]provider.Instance{{ID: 1, Name: "img", Provider: &verticalStub{stubProvider: imgProvider, v: provider.VerticalImages}}})
	imgResp, err := imgSvc.Search(ctx, Request{Text: "cat", Vertical: provider.VerticalImages, OmitDomains: []string{"example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(imgResp.Results) != 1 || imgResp.Omitted != 0 {
		t.Fatalf("images must ignore omit: len=%d omitted=%d", len(imgResp.Results), imgResp.Omitted)
	}
}

type verticalStub struct {
	*stubProvider
	v provider.Vertical
}

func (v *verticalStub) Verticals() []provider.Vertical { return []provider.Vertical{v.v} }

type suggestStub struct {
	*stubProvider
	suggestions []string
	suggestErr  error
	suggestHits atomic.Int32
}

func (s *suggestStub) Suggest(_ context.Context, _ string) ([]string, error) {
	s.suggestHits.Add(1)
	if s.suggestErr != nil {
		return nil, s.suggestErr
	}
	return s.suggestions, nil
}

type hookProvider struct {
	verticals []provider.Vertical
	fn        func(ctx context.Context, q provider.Query) (*provider.Response, error)
}

func (h *hookProvider) Verticals() []provider.Vertical {
	if len(h.verticals) > 0 {
		return h.verticals
	}
	return []provider.Vertical{provider.VerticalWeb}
}

func (h *hookProvider) Search(ctx context.Context, q provider.Query) (*provider.Response, error) {
	return h.fn(ctx, q)
}

type policyStub struct {
	*stubProvider
	cacheable bool
	allowAI   bool
}

func (p *policyStub) Cacheable() bool { return p.cacheable }
func (p *policyStub) AllowAI() bool   { return p.allowAI }

func TestProviderPolicyCachingAndAI(t *testing.T) {
	t.Run("non-cacheable provider bypasses search cache", func(t *testing.T) {
		noCache := &policyStub{
			stubProvider: &stubProvider{results: []api.Result{{ID: "b1", Host: "b.com", URL: "https://b.com/1", Title: "B1", Sources: []api.Source{{Provider: "brave"}}}}},
			cacheable:    false,
			allowAI:      false,
		}
		s := NewService([]provider.Instance{{ID: 1, Name: "Brave", Type: "brave", Provider: noCache}})
		for range 2 {
			resp, err := s.Search(context.Background(), web("q"))
			if err != nil || len(resp.Results) != 1 {
				t.Fatalf("resp=%+v err=%v", resp, err)
			}
		}
		if noCache.calls.Load() != 2 {
			t.Fatalf("non-cacheable provider was cached: calls=%d, want 2", noCache.calls.Load())
		}
		// AI search skips the disallowed provider without making an upstream call.
		aiReq := web("q")
		aiReq.ForAI = true
		aiResp, err := s.Search(context.Background(), aiReq)
		if err != nil || len(aiResp.Results) != 0 {
			t.Fatalf("ForAI resp=%+v err=%v, want empty", aiResp, err)
		}
		if noCache.calls.Load() != 2 {
			t.Fatalf("ForAI queried disallowed provider: calls=%d, want 2", noCache.calls.Load())
		}
		if s.AIAllowed(api.Result{Sources: []api.Source{{Provider: "brave"}}}) {
			t.Fatal("AIAllowed must return false for disallowed provider")
		}
	})

	t.Run("cacheable primary still caches when non-cacheable fallback is unused", func(t *testing.T) {
		primary := &stubProvider{results: []api.Result{{ID: "s1", Host: "s.com", URL: "https://s.com/1", Title: "S1", Sources: []api.Source{{Provider: "searxng"}}}}}
		fb := &policyStub{
			stubProvider: &stubProvider{results: []api.Result{{ID: "b1", Host: "b.com", URL: "https://b.com/1", Title: "B1", Sources: []api.Source{{Provider: "brave"}}}}},
			cacheable:    false,
			allowAI:      false,
		}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "SearX", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Brave", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		for range 2 {
			if _, err := s.Search(context.Background(), web("q")); err != nil {
				t.Fatal(err)
			}
		}
		if primary.calls.Load() != 1 || fb.calls.Load() != 0 {
			t.Fatalf("calls primary=%d fb=%d, want 1/0", primary.calls.Load(), fb.calls.Load())
		}
		// ForAI reuses the cached SearXNG search with zero upstream calls.
		aiReq := web("q")
		aiReq.ForAI = true
		aiResp, err := s.Search(context.Background(), aiReq)
		if err != nil || len(aiResp.Results) != 1 || !s.AIAllowed(aiResp.Results[0]) {
			t.Fatalf("ForAI resp=%+v err=%v", aiResp, err)
		}
		if primary.calls.Load() != 1 || fb.calls.Load() != 0 {
			t.Fatalf("ForAI missed primary cache: primary=%d fb=%d", primary.calls.Load(), fb.calls.Load())
		}
	})

	t.Run("mixed always brave + cacheable primary caches AI-safe subset without re-querying", func(t *testing.T) {
		searx := &stubProvider{results: []api.Result{{ID: "s1", Host: "s.com", URL: "https://s.com/1", Title: "S1", Sources: []api.Source{{Provider: "searxng"}}}}}
		brave := &policyStub{
			stubProvider: &stubProvider{results: []api.Result{{ID: "b1", Host: "b.com", URL: "https://b.com/1", Title: "B1", Sources: []api.Source{{Provider: "brave"}}}}},
			cacheable:    false,
			allowAI:      false,
		}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "SearX", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: searx},
			{ID: 2, Name: "Brave", Type: "brave", UseMode: api.ProviderUseAlways, Provider: brave},
		})
		resp, err := s.Search(context.Background(), web("q"))
		if err != nil || ids(resp.Results) != "s1,b1" {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		// AI request must reuse the cached SearXNG-only subset with ZERO additional upstream calls.
		aiReq := web("q")
		aiReq.ForAI = true
		aiResp, err := s.Search(context.Background(), aiReq)
		if err != nil || ids(aiResp.Results) != "s1" {
			t.Fatalf("ForAI resp=%+v err=%v, want only s1", aiResp, err)
		}
		if searx.calls.Load() != 1 || brave.calls.Load() != 1 {
			t.Fatalf("calls searx=%d brave=%d, want 1/1", searx.calls.Load(), brave.calls.Load())
		}
	})

	t.Run("ForAI never promotes paid fallback when always provider is Brave", func(t *testing.T) {
		brave := &policyStub{
			stubProvider: &stubProvider{results: []api.Result{{ID: "b1", Host: "b.com", URL: "https://b.com/1", Title: "B1", Sources: []api.Source{{Provider: "brave"}}}}},
			cacheable:    false,
			allowAI:      false,
		}
		mojeek := &stubProvider{results: []api.Result{{ID: "m1", Host: "m.com", URL: "https://m.com/1", Title: "M1", Sources: []api.Source{{Provider: "mojeek"}}}}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Brave", Type: "brave", UseMode: api.ProviderUseAlways, Provider: brave},
			{ID: 2, Name: "Mojeek", Type: "mojeek", UseMode: api.ProviderUseFallback, Provider: mojeek},
		})
		if _, err := s.Search(context.Background(), web("q")); err != nil {
			t.Fatal(err)
		}
		aiReq := web("q")
		aiReq.ForAI = true
		aiResp, err := s.Search(context.Background(), aiReq)
		if err != nil || len(aiResp.Results) != 0 {
			t.Fatalf("ForAI resp=%+v err=%v, want empty", aiResp, err)
		}
		if brave.calls.Load() != 1 || mojeek.calls.Load() != 0 {
			t.Fatalf("calls brave=%d mojeek=%d, want 1/0", brave.calls.Load(), mojeek.calls.Load())
		}
	})

	t.Run("degraded empty AI-safe subset is never cached as empty", func(t *testing.T) {
		var searxCalls atomic.Int32
		searx := &stubProvider{fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
			if searxCalls.Add(1) == 1 {
				return &provider.Response{Degraded: []api.Degraded{{Provider: "google", Reason: "timeout"}}}, nil
			}
			return &provider.Response{Results: []api.Result{{ID: "s1", Host: "s.com", URL: "https://s.com/1", Title: "S1", Sources: []api.Source{{Provider: "searxng"}}}}}, nil
		}}
		brave := &policyStub{
			stubProvider: &stubProvider{results: []api.Result{{ID: "b1", Host: "b.com", URL: "https://b.com/1", Title: "B1", Sources: []api.Source{{Provider: "brave"}}}}},
			cacheable:    false,
			allowAI:      false,
		}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "SearX", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: searx},
			{ID: 2, Name: "Brave", Type: "brave", UseMode: api.ProviderUseAlways, Provider: brave},
		})
		if _, err := s.Search(context.Background(), web("q")); err != nil {
			t.Fatal(err)
		}
		aiReq := web("q")
		aiReq.ForAI = true
		aiResp, err := s.Search(context.Background(), aiReq)
		if err != nil || ids(aiResp.Results) != "s1" {
			t.Fatalf("ForAI resp=%+v err=%v, want fresh s1", aiResp, err)
		}
		if searxCalls.Load() != 2 || brave.calls.Load() != 1 {
			t.Fatalf("calls searx=%d brave=%d, want 2/1", searxCalls.Load(), brave.calls.Load())
		}
	})

	t.Run("ForAI cache miss populates AI cache so follow-ups make zero upstream calls", func(t *testing.T) {
		searx := &stubProvider{results: []api.Result{{ID: "s1", Host: "s.com", URL: "https://s.com/1", Title: "S1", Sources: []api.Source{{Provider: "searxng"}}}}}
		brave := &policyStub{
			stubProvider: &stubProvider{results: []api.Result{{ID: "b1", Host: "b.com", URL: "https://b.com/1", Title: "B1", Sources: []api.Source{{Provider: "brave"}}}}},
			cacheable:    false,
			allowAI:      false,
		}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "SearX", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: searx},
			{ID: 2, Name: "Brave", Type: "brave", UseMode: api.ProviderUseAlways, Provider: brave},
		})
		aiReq := web("q")
		aiReq.ForAI = true
		for range 2 {
			aiResp, err := s.Search(context.Background(), aiReq)
			if err != nil || ids(aiResp.Results) != "s1" {
				t.Fatalf("ForAI resp=%+v err=%v, want s1", aiResp, err)
			}
		}
		if searx.calls.Load() != 1 || brave.calls.Load() != 0 {
			t.Fatalf("calls searx=%d brave=%d, want 1/0", searx.calls.Load(), brave.calls.Load())
		}
	})
}

func TestErrAuthAndKeyModeRedaction(t *testing.T) {
	ok := &stubProvider{results: []api.Result{res("1", "a.com", "x")}}
	authBad := &stubProvider{err: provider.ErrAuth}
	rlBad := &stubProvider{err: &provider.RateLimitedError{RetryAfter: time.Minute}}

	// None mode (HideInstanceNames=false): full operator reason in Degraded and Status.
	sNone := NewService([]provider.Instance{
		{ID: 1, Name: "Primary", Type: "searxng", Provider: ok},
		{ID: 2, Name: "PaidKey", Type: "brave", Provider: authBad},
		{ID: 3, Name: "Quota", Type: "mojeek", Provider: rlBad},
	})
	resp, err := sNone.Search(context.Background(), web("q"))
	if err != nil || len(resp.Results) != 1 {
		t.Fatalf("resp=%+v err=%v", resp, err)
	}
	if len(resp.Degraded) != 2 ||
		resp.Degraded[0] != (api.Degraded{Provider: "PaidKey", Reason: "API key rejected"}) ||
		resp.Degraded[1] != (api.Degraded{Provider: "Quota", Reason: "rate limited"}) {
		t.Fatalf("none-mode degraded = %+v", resp.Degraded)
	}
	if st := sNone.Status(2); st.State != api.ProviderStateError || st.Message != "API key rejected" {
		t.Fatalf("status(2) = %+v", st)
	}

	// Key mode (HideInstanceNames=true): Degraded redacts both name and auth/rate reason to
	// provider type + "unavailable", while admin Status keeps full diagnostic detail.
	sKey := NewService([]provider.Instance{
		{ID: 1, Name: "SecretSearX", Type: "searxng", Provider: ok},
		{ID: 2, Name: "SecretBrave", Type: "brave", Provider: authBad},
		{ID: 3, Name: "SecretMojeek", Type: "mojeek", Provider: rlBad},
	})
	req := web("q")
	req.HideInstanceNames = true
	respKey, err := sKey.Search(context.Background(), req)
	if err != nil || len(respKey.Results) != 1 {
		t.Fatalf("key resp=%+v err=%v", respKey, err)
	}
	if len(respKey.Degraded) != 2 ||
		respKey.Degraded[0] != (api.Degraded{Provider: "brave", Reason: "unavailable"}) ||
		respKey.Degraded[1] != (api.Degraded{Provider: "mojeek", Reason: "unavailable"}) {
		t.Fatalf("key-mode degraded = %+v", respKey.Degraded)
	}
	if st := sKey.Status(2); st.State != api.ProviderStateError || st.Message != "API key rejected" {
		t.Fatalf("admin status(2) = %+v, want API key rejected", st)
	}
	if st := sKey.Status(3); st.State != api.ProviderStateError || st.Message != "rate limited" {
		t.Fatalf("admin status(3) = %+v, want rate limited", st)
	}
}

func TestCooldownFailsFastWithoutUpstreamCall(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	ok := &stubProvider{results: []api.Result{res("1", "a.com", "x")}}
	flaky := &stubProvider{err: &provider.RateLimitedError{RetryAfter: 30 * time.Second}}
	s := NewService([]provider.Instance{
		{ID: 1, Name: "OK", Type: "searxng", Provider: ok},
		{ID: 2, Name: "Limited", Type: "brave", Provider: flaky},
	})
	s.now = clock

	// First search hits upstream and enters cooldown.
	resp, err := s.Search(context.Background(), web("first"))
	if err != nil || len(resp.Degraded) != 1 || resp.Degraded[0].Reason != "rate limited" {
		t.Fatalf("first: resp=%+v err=%v", resp, err)
	}
	if flaky.calls.Load() != 1 {
		t.Fatalf("first calls = %d, want 1", flaky.calls.Load())
	}

	// Second distinct query during cooldown must NOT call upstream and preserves original CheckedAt.
	firstStatus := s.Status(2)
	advance(10 * time.Second)
	resp, err = s.Search(context.Background(), web("second"))
	if err != nil || len(resp.Degraded) != 1 || resp.Degraded[0].Reason != "rate limited" {
		t.Fatalf("during cooldown: resp=%+v err=%v", resp, err)
	}
	if flaky.calls.Load() != 1 {
		t.Fatalf("upstream called during cooldown: calls=%d, want 1", flaky.calls.Load())
	}
	if st := s.Status(2); st.State != api.ProviderStateError || st.Message != "rate limited" || st.CheckedAt == nil || !st.CheckedAt.Equal(*firstStatus.CheckedAt) {
		t.Fatalf("status during cooldown = %+v, want original CheckedAt %v", st, firstStatus.CheckedAt)
	}

	// Reordering / reloading surviving instances preserves active cooldowns; removing or ClearCooldown drops them.
	s.SetInstances([]provider.Instance{
		{ID: 2, Name: "Limited", Type: "brave", Provider: flaky},
		{ID: 1, Name: "OK", Type: "searxng", Provider: ok},
	})
	if _, err := s.Search(context.Background(), web("after-reorder")); err != nil {
		t.Fatal(err)
	}
	if flaky.calls.Load() != 1 {
		t.Fatalf("reorder wiped active cooldown: calls=%d, want 1", flaky.calls.Load())
	}

	// After RetryAfter elapses, upstream is called again and succeeds.
	flaky.err = nil
	flaky.results = []api.Result{res("2", "b.com", "y")}
	advance(25 * time.Second)
	resp, err = s.Search(context.Background(), web("third"))
	if err != nil || len(resp.Degraded) != 0 || ids(resp.Results) != "2,1" {
		t.Fatalf("after cooldown: resp=%+v err=%v", resp, err)
	}
	if flaky.calls.Load() != 2 {
		t.Fatalf("after cooldown calls = %d, want 2", flaky.calls.Load())
	}

	// Pagination (page 2) also fails fast on cooldown without calling upstream.
	flaky.next = "2"
	p1, err := s.Search(context.Background(), web("paged"))
	if err != nil || p1.Next == "" {
		t.Fatalf("p1=%+v err=%v", p1, err)
	}
	callsBefore := flaky.calls.Load()
	s.recordCooldown(2, time.Minute)
	p2Req := web("paged")
	p2Req.Cursor = p1.Next
	if _, err := s.Search(context.Background(), p2Req); !errors.Is(err, ErrAllFailed) {
		t.Fatalf("page2 during cooldown err = %v, want ErrAllFailed", err)
	}
	if flaky.calls.Load() != callsBefore {
		t.Fatalf("page2 called upstream during cooldown: calls=%d want=%d", flaky.calls.Load(), callsBefore)
	}

	// ClearCooldown lifts the instance's cooldown explicitly.
	s.ClearCooldown(2)
	if _, err := s.Search(context.Background(), p2Req); err != nil {
		t.Fatalf("page2 after ClearCooldown err = %v", err)
	}
	if flaky.calls.Load() != callsBefore+1 {
		t.Fatalf("after ClearCooldown calls=%d want=%d", flaky.calls.Load(), callsBefore+1)
	}
}

func TestUseModeFallback(t *testing.T) {
	t.Run("fallback skipped when always returns results", func(t *testing.T) {
		primary := &stubProvider{results: []api.Result{res("p1", "p.com", "x")}, next: "2"}
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}, next: "2"}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		resp, err := s.Search(context.Background(), web("q"))
		if err != nil || ids(resp.Results) != "p1" || len(resp.Degraded) != 0 {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if primary.calls.Load() != 1 || fb.calls.Load() != 0 {
			t.Fatalf("calls primary=%d fb=%d, want 1/0", primary.calls.Load(), fb.calls.Load())
		}
	})

	t.Run("fallback used on always error and degraded keeps failed always", func(t *testing.T) {
		primary := &stubProvider{err: provider.ErrUnavailable}
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}, next: "fb2"}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		resp, err := s.Search(context.Background(), web("q"))
		if err != nil || ids(resp.Results) != "f1" {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if len(resp.Degraded) != 1 || resp.Degraded[0] != (api.Degraded{Provider: "Primary", Reason: "unavailable"}) {
			t.Fatalf("degraded must keep failed always entry: %+v", resp.Degraded)
		}
		if primary.calls.Load() != 1 || fb.calls.Load() != 1 {
			t.Fatalf("calls primary=%d fb=%d, want 1/1", primary.calls.Load(), fb.calls.Load())
		}

		// Second search hits cache without billing fallback again.
		if _, err := s.Search(context.Background(), web("q")); err != nil {
			t.Fatal(err)
		}
		if fb.calls.Load() != 1 {
			t.Fatalf("fallback result was not cached: calls=%d", fb.calls.Load())
		}

		// Page 2 from fallback cursor stays on fallback only (never calls primary).
		page2 := web("q")
		page2.Cursor = resp.Next
		if _, err := s.Search(context.Background(), page2); err != nil {
			t.Fatal(err)
		}
		if primary.calls.Load() != 1 || fb.calls.Load() != 2 {
			t.Fatalf("page2 calls primary=%d fb=%d, want 1/2", primary.calls.Load(), fb.calls.Load())
		}
	})

	t.Run("fallback used when always is in cooldown without upstream call", func(t *testing.T) {
		now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
		primary := &stubProvider{err: &provider.RateLimitedError{RetryAfter: time.Minute}}
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		s.now = func() time.Time { return now }

		// First query triggers cooldown on primary and falls back.
		if _, err := s.Search(context.Background(), web("q1")); err != nil {
			t.Fatal(err)
		}
		// Second distinct query skips primary (cooldown) and immediately uses fallback.
		resp, err := s.Search(context.Background(), web("q2"))
		if err != nil || ids(resp.Results) != "f1" {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if primary.calls.Load() != 1 || fb.calls.Load() != 2 {
			t.Fatalf("calls primary=%d fb=%d, want 1/2", primary.calls.Load(), fb.calls.Load())
		}
		if len(resp.Degraded) != 1 || resp.Degraded[0].Reason != "rate limited" {
			t.Fatalf("degraded = %+v", resp.Degraded)
		}
	})

	t.Run("fallback used on empty always results", func(t *testing.T) {
		primary := &stubProvider{results: []api.Result{}}
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Fallback", Type: "mojeek", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		resp, err := s.Search(context.Background(), web("niche"))
		if err != nil || ids(resp.Results) != "f1" || len(resp.Degraded) != 0 {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if primary.calls.Load() != 1 || fb.calls.Load() != 1 {
			t.Fatalf("calls primary=%d fb=%d, want 1/1", primary.calls.Load(), fb.calls.Load())
		}
	})

	t.Run("fallback per tab only asks instances serving that tab", func(t *testing.T) {
		// SearXNG fails on News; a web-only Brave fallback must not be asked,
		// a News-enabled one must.
		primary := &stubProvider{fn: func(_ context.Context, q provider.Query) (*provider.Response, error) {
			if q.Vertical == provider.VerticalNews {
				return nil, provider.ErrUnavailable
			}
			return &provider.Response{Results: []api.Result{res("p1", "p.com", "x")}}, nil
		}}
		webOnly := &stubProvider{verts: []provider.Vertical{provider.VerticalWeb}, results: []api.Result{res("w1", "w.com", "y")}}
		withNews := &stubProvider{verts: []provider.Vertical{provider.VerticalWeb, provider.VerticalNews}, results: []api.Result{res("n1", "n.com", "z")}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "SearXNG", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Brave web", Type: "brave", UseMode: api.ProviderUseFallback, Provider: webOnly},
			{ID: 3, Name: "Brave news", Type: "brave", UseMode: api.ProviderUseFallback, Provider: withNews},
		})
		resp, err := s.Search(context.Background(), Request{Text: "q", Vertical: provider.VerticalNews})
		if err != nil || ids(resp.Results) != "n1" {
			t.Fatalf("news resp=%+v err=%v", resp, err)
		}
		if webOnly.calls.Load() != 0 || withNews.calls.Load() != 1 {
			t.Fatalf("news calls webOnly=%d withNews=%d, want 0/1", webOnly.calls.Load(), withNews.calls.Load())
		}
		// Web still answers from SearXNG without billing either fallback.
		resp, err = s.Search(context.Background(), web("q"))
		if err != nil || ids(resp.Results) != "p1" || webOnly.calls.Load() != 0 || withNews.calls.Load() != 1 {
			t.Fatalf("web resp=%+v err=%v calls=%d/%d", resp, err, webOnly.calls.Load(), withNews.calls.Load())
		}
	})

	t.Run("only fallback instances configured", func(t *testing.T) {
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}}
		s := NewService([]provider.Instance{
			{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		resp, err := s.Search(context.Background(), web("q"))
		if err != nil || ids(resp.Results) != "f1" {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if fb.calls.Load() != 1 {
			t.Fatalf("calls=%d, want 1", fb.calls.Load())
		}
	})

	t.Run("pagination never switches into fallback mid-paging", func(t *testing.T) {
		primaryPage2Empty := &hookProvider{
			fn: func(_ context.Context, q provider.Query) (*provider.Response, error) {
				if q.Cursor == "" {
					return &provider.Response{Results: []api.Result{res("p1", "p.com", "x")}, Next: "2"}, nil
				}
				return &provider.Response{Results: []api.Result{}}, nil
			},
		}
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primaryPage2Empty},
			{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		p1, err := s.Search(context.Background(), web("q"))
		if err != nil || p1.Next == "" {
			t.Fatalf("p1=%+v err=%v", p1, err)
		}
		p2Req := web("q")
		p2Req.Cursor = p1.Next
		p2, err := s.Search(context.Background(), p2Req)
		if err != nil || len(p2.Results) != 0 {
			t.Fatalf("p2=%+v err=%v", p2, err)
		}
		if fb.calls.Load() != 0 {
			t.Fatalf("fallback was queried during page 2: calls=%d", fb.calls.Load())
		}
	})

	t.Run("suggestions exclude fallback and respect cooldown", func(t *testing.T) {
		fbSuggest := &suggestStub{stubProvider: &stubProvider{}, suggestions: []string{"paid-suggestion"}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Fallback", Type: "searxng", UseMode: api.ProviderUseFallback, Provider: fbSuggest},
		})
		got, err := s.Suggest(context.Background(), "hel")
		if err != nil || len(got) != 0 {
			t.Fatalf("got=%v err=%v", got, err)
		}
		if fbSuggest.suggestHits.Load() != 0 {
			t.Fatalf("fallback suggester called %d times, want 0", fbSuggest.suggestHits.Load())
		}

		// Rate-limited Suggest starts a cooldown and subsequent Suggest skips the cooled-down instance.
		now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
		primaryRL := &suggestStub{stubProvider: &stubProvider{}, suggestErr: &provider.RateLimitedError{RetryAfter: time.Minute}}
		backupAlways := &suggestStub{stubProvider: &stubProvider{}, suggestions: []string{"ok-suggestion"}}
		s2 := NewService([]provider.Instance{
			{ID: 1, Name: "A1", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primaryRL},
			{ID: 2, Name: "A2", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: backupAlways},
		})
		s2.now = func() time.Time { return now }
		if _, err := s2.Suggest(context.Background(), "first"); err == nil {
			t.Fatal("expected rate-limit error on first Suggest")
		}
		got2, err := s2.Suggest(context.Background(), "second")
		if err != nil || !slices.Equal(got2, []string{"ok-suggestion"}) {
			t.Fatalf("second Suggest = %v, %v; want [ok-suggestion]", got2, err)
		}
		if primaryRL.suggestHits.Load() != 1 || backupAlways.suggestHits.Load() != 1 {
			t.Fatalf("suggest hits primary=%d backup=%d, want 1/1", primaryRL.suggestHits.Load(), backupAlways.suggestHits.Load())
		}
	})

	t.Run("partial always success skips fallback", func(t *testing.T) {
		badAlways := &stubProvider{err: provider.ErrUnavailable}
		goodAlways := &stubProvider{results: []api.Result{res("p1", "p.com", "x")}}
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "BadAlways", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: badAlways},
			{ID: 2, Name: "GoodAlways", Type: "mojeek", UseMode: api.ProviderUseAlways, Provider: goodAlways},
			{ID: 3, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		resp, err := s.Search(context.Background(), web("q"))
		if err != nil || ids(resp.Results) != "p1" || len(resp.Degraded) != 1 {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if fb.calls.Load() != 0 {
			t.Fatalf("fallback called %d times despite an always provider succeeding", fb.calls.Load())
		}
	})

	t.Run("fallback skipped when primary exhausts totalSearchDeadline", func(t *testing.T) {
		var mu sync.Mutex
		now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
		primary := &hookProvider{
			fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
				mu.Lock()
				now = now.Add(totalSearchDeadline)
				mu.Unlock()
				return nil, context.DeadlineExceeded
			},
		}
		fb := &stubProvider{results: []api.Result{res("f1", "f.com", "y")}}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		s.now = func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		if _, err := s.Search(context.Background(), web("exhausted")); !errors.Is(err, ErrAllFailed) {
			t.Fatalf("err = %v, want ErrAllFailed", err)
		}
		if fb.calls.Load() != 0 {
			t.Fatalf("fallback called %d times with zero remaining budget", fb.calls.Load())
		}
	})

	t.Run("fallback receives only remaining totalSearchDeadline budget", func(t *testing.T) {
		var mu sync.Mutex
		now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
		primaryStarted := make(chan struct{})
		releasePrimary := make(chan struct{})
		budgetCh := make(chan time.Duration, 1)

		primary := &hookProvider{
			fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
				close(primaryStarted)
				<-releasePrimary
				mu.Lock()
				now = now.Add(7 * time.Second)
				mu.Unlock()
				return nil, context.DeadlineExceeded
			},
		}
		fb := &hookProvider{
			fn: func(ctx context.Context, _ provider.Query) (*provider.Response, error) {
				dl, ok := ctx.Deadline()
				if !ok {
					t.Error("fallback context missing deadline")
				}
				budgetCh <- time.Until(dl)
				return &provider.Response{Results: []api.Result{res("f1", "f.com", "y")}}, nil
			},
		}
		s := NewService([]provider.Instance{
			{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: primary},
			{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: fb},
		})
		s.now = func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}

		done := make(chan error, 1)
		go func() {
			_, err := s.Search(context.Background(), web("slow"))
			done <- err
		}()
		<-primaryStarted
		close(releasePrimary)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		gotBudget := <-budgetCh
		if gotBudget <= 0 || gotBudget > 3*time.Second+200*time.Millisecond {
			t.Fatalf("fallback budget = %v, want <= 3s (remaining of 10s total after 7s primary)", gotBudget)
		}
	})
}

type fakeUsageStore struct {
	mu        sync.Mutex
	rows      map[usageKey]store.ProviderUsageDelta
	flushes   int
	failErr   error
	flushedCh chan struct{}
}

func newFakeUsageStore() *fakeUsageStore {
	return &fakeUsageStore{rows: map[usageKey]store.ProviderUsageDelta{}}
}

func (f *fakeUsageStore) FlushProviderUsage(_ context.Context, deltas []store.ProviderUsageDelta) error {
	f.mu.Lock()
	if f.failErr != nil {
		err := f.failErr
		f.mu.Unlock()
		return err
	}
	f.flushes++
	for _, d := range deltas {
		k := usageKey{id: d.InstanceID, day: d.Day}
		cur := f.rows[k]
		cur.InstanceID = d.InstanceID
		cur.Day = d.Day
		addDelta(&cur, d)
		f.rows[k] = cur
	}
	ch := f.flushedCh
	f.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	return nil
}

func (f *fakeUsageStore) ProviderUsageSince(_ context.Context, sinceDay string) ([]store.ProviderUsageDelta, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.ProviderUsageDelta
	for _, d := range f.rows {
		if d.Day >= sinceDay {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *fakeUsageStore) DeleteProviderUsage(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.rows {
		if k.id == id {
			delete(f.rows, k)
		}
	}
	return nil
}

func (f *fakeUsageStore) PruneProviderUsage(_ context.Context, cutoffDay string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.rows {
		if k.day < cutoffDay {
			delete(f.rows, k)
		}
	}
	return nil
}

func TestProviderUsageStats(t *testing.T) {
	ctx := context.Background()
	var mu sync.Mutex
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	st := newFakeUsageStore()
	// Seed persisted history: 10 days ago (inside 30d, outside 7d) and 3 days ago (inside 7d & 30d).
	st.rows[usageKey{id: 1, day: "2026-11-17"}] = store.ProviderUsageDelta{
		InstanceID: 1, Day: "2026-11-17", Requests: 100, Errors: 2, LatencySumMs: 20000, LatencyCount: 98,
	}
	st.rows[usageKey{id: 1, day: "2026-11-24"}] = store.ProviderUsageDelta{
		InstanceID: 1, Day: "2026-11-24", Requests: 10, Errors: 1, LatencySumMs: 1800, LatencyCount: 9,
	}

	var p1Calls atomic.Int32
	p1 := &hookProvider{
		fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
			mu.Lock()
			now = now.Add(100 * time.Millisecond)
			mu.Unlock()
			switch p1Calls.Add(1) {
			case 1:
				return &provider.Response{Results: []api.Result{res("1", "a.com", "g")}}, nil
			case 2:
				return nil, &provider.RateLimitedError{RetryAfter: time.Minute}
			default:
				return nil, provider.ErrAuth
			}
		},
	}
	p2 := &hookProvider{
		fn: func(_ context.Context, _ provider.Query) (*provider.Response, error) {
			mu.Lock()
			now = now.Add(250 * time.Millisecond)
			mu.Unlock()
			return &provider.Response{Results: []api.Result{res("2", "b.com", "b")}}, nil
		},
	}

	s := NewService([]provider.Instance{
		{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: p1},
		{ID: 2, Name: "Fallback", Type: "brave", UseMode: api.ProviderUseFallback, Provider: p2},
	})
	s.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	s.AttachUsageStore(st)

	// 1. Primary succeeds -> hot path must NOT flush to store yet.
	if _, err := s.Search(ctx, web("q1")); err != nil {
		t.Fatal(err)
	}
	if st.flushes != 0 {
		t.Fatalf("hot path flushed %d times, want 0", st.flushes)
	}

	// 2. Primary returns 429 -> fallback runs (counts as FallbackUsed=1).
	if _, err := s.Search(ctx, web("q2")); err != nil {
		t.Fatal(err)
	}
	// 3. Primary is in cooldown -> skipped without incrementing primary Requests; fallback runs again.
	if _, err := s.Search(ctx, web("q3")); err != nil {
		t.Fatal(err)
	}
	// 4. Clear cooldown, primary returns ErrAuth -> counts Errors+AuthErrors; fallback runs a 3rd time.
	s.ClearCooldown(1)
	if _, err := s.Search(ctx, web("q4")); err != nil {
		t.Fatal(err)
	}

	// Reading UsageStats before flush must include unflushed deltas accurately.
	stats, err := s.UsageStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u1 := stats[1]
	if u1.Today.Requests != 3 || u1.Today.Errors != 2 || u1.Today.RateLimited != 1 || u1.Today.AuthErrors != 1 || u1.Today.AvgLatencyMs != 100 {
		t.Fatalf("p1 today = %+v", u1.Today)
	}
	if u1.Days7.Requests != 13 || u1.Days30.Requests != 113 {
		t.Fatalf("p1 windows d7=%+v d30=%+v", u1.Days7, u1.Days30)
	}
	u2 := stats[2]
	if u2.Today.Requests != 3 || u2.Today.FallbackUsed != 3 || u2.Today.Errors != 0 || u2.Today.AvgLatencyMs != 250 {
		t.Fatalf("p2 today = %+v", u2.Today)
	}

	// Transient flush error must restore pending deltas so next flush persists them without loss.
	st.failErr = errors.New("db busy")
	if err := s.FlushUsage(ctx); err == nil {
		t.Fatal("expected flush error")
	}
	st.failErr = nil
	if err := s.FlushUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if st.flushes != 1 {
		t.Fatalf("flushes = %d, want 1", st.flushes)
	}
	// Reading after flush must match exactly (no double counting).
	afterFlush, err := s.UsageStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if afterFlush[1] != u1 || afterFlush[2] != u2 {
		t.Fatalf("after flush mismatch: got %+v, want %+v / %+v", afterFlush, u1, u2)
	}

	// ForgetInstanceUsage drops both unflushed and persisted counters and prevents resurrection.
	if _, err := s.Search(ctx, web("q5")); err != nil {
		t.Fatal(err)
	}
	if err := s.ForgetInstanceUsage(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushUsage(ctx); err != nil {
		t.Fatal(err)
	}
	afterForget, err := s.UsageStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := afterForget[2]; exists {
		t.Fatalf("deleted instance 2 resurrected in usage stats: %+v", afterForget[2])
	}

	// In-flight search held open across deletion + ForgetInstanceUsage must not resurrect stats.
	started := make(chan struct{})
	release := make(chan struct{})
	slow := &stubProvider{results: []api.Result{res("9", "z.com", "z")}, started: started, gate: release}
	s.SetInstances([]provider.Instance{
		{ID: 9, Name: "ToDelete", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: slow},
	})
	searchDone := make(chan error, 1)
	go func() {
		_, err := s.Search(ctx, web("in-flight-delete"))
		searchDone <- err
	}()
	<-started
	// Delete provider: remove from active instances, then forget usage.
	s.SetInstances(nil)
	if err := s.ForgetInstanceUsage(ctx, 9); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-searchDone; err != nil {
		t.Fatal(err)
	}
	if err := s.FlushUsage(ctx); err != nil {
		t.Fatal(err)
	}
	afterInFlight, err := s.UsageStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := afterInFlight[9]; exists {
		t.Fatalf("in-flight search resurrected deleted instance 9: %+v", afterInFlight[9])
	}

	// Background flusher runs startup prune, flushes periodically, and stops cleanly on cancel.
	flushedCh := make(chan struct{}, 1)
	st.mu.Lock()
	st.flushedCh = flushedCh
	st.rows[usageKey{id: 1, day: "2025-01-01"}] = store.ProviderUsageDelta{InstanceID: 1, Day: "2025-01-01", Requests: 5}
	st.mu.Unlock()
	s.SetInstances([]provider.Instance{
		{ID: 1, Name: "Primary", Type: "searxng", UseMode: api.ProviderUseAlways, Provider: &stubProvider{results: []api.Result{res("10", "a.com", "g")}}},
	})
	if _, err := s.Search(ctx, web("flusher-q")); err != nil {
		t.Fatal(err)
	}
	flusherCtx, flusherCancel := context.WithCancel(ctx)
	done := s.startUsageFlusherInterval(flusherCtx, 10*time.Millisecond)
	select {
	case <-flushedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("background flusher did not flush buffered deltas")
	}
	flusherCancel()
	<-done
	st.mu.Lock()
	_, oldStillThere := st.rows[usageKey{id: 1, day: "2025-01-01"}]
	st.mu.Unlock()
	if oldStillThere {
		t.Fatal("startup prune did not remove row older than 90 days")
	}
}
