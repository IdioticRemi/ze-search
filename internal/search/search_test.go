package search

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/reputation"
)

type stubProvider struct {
	results []api.Result
	err     error
	next    string
	calls   atomic.Int32
	started chan struct{} // closed on first call, if set
	gate    chan struct{} // if set, Search blocks until closed
	mu      sync.Mutex
	seen    []provider.Query
}

func (s *stubProvider) Verticals() []provider.Vertical {
	return []provider.Vertical{provider.VerticalWeb, provider.VerticalNews}
}

func (s *stubProvider) Search(_ context.Context, q provider.Query) (*provider.Response, error) {
	s.mu.Lock()
	s.seen = append(s.seen, q)
	s.mu.Unlock()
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
	for concurrent.calls.Load() < 2 {
		time.Sleep(time.Millisecond)
	}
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
