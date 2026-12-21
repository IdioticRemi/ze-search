package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/IdioticRemi/ze-search/internal/ai"
	"github.com/IdioticRemi/ze-search/internal/alerts"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/config"
	"github.com/IdioticRemi/ze-search/internal/favicon"
	"github.com/IdioticRemi/ze-search/internal/imgproxy"
	"github.com/IdioticRemi/ze-search/internal/pages"
	"github.com/IdioticRemi/ze-search/internal/paywall"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/rates"
	"github.com/IdioticRemi/ze-search/internal/search"
	"github.com/IdioticRemi/ze-search/internal/secrets"
	"github.com/IdioticRemi/ze-search/internal/store"
)

const (
	alertFreeType = "alerthttp"
	alertPaidType = "alerthttp-paid"
)

func init() {
	none := func(json.RawMessage, json.RawMessage) (provider.Provider, error) { return nil, errors.New("test only") }
	provider.Register(api.ProviderType{Type: alertFreeType, Name: "Free Test", PrivacyNote: "test privacy"}, none)
	provider.Register(api.ProviderType{Type: alertPaidType, Name: "Paid Test", Metered: true}, none)
}

func newAlertsServer(t *testing.T, withBox bool, instances ...provider.Instance) (http.Handler, *store.Store, *fakeProvider) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	var box *secrets.Box
	if withBox {
		box, _ = secrets.New("server-alerts-test-secret-key-0123")
	}
	st.SetSecretBox(box)
	fp := &fakeProvider{}
	if len(instances) == 0 {
		instances = []provider.Instance{{ID: 1, Name: "Private instance name", Type: alertFreeType, Provider: fp}}
	}
	pub, _ := url.Parse("https://search.test")
	cfg := &config.Config{PublicURL: pub, Auth: config.AuthNone}
	aiSvc, err := ai.NewService(ctx, st, box)
	if err != nil {
		t.Fatal(err)
	}
	sr := search.NewService(instances)
	srv, err := New(cfg, st, box, sr, favicon.NewService(st), aiSvc,
		imgproxy.New([]byte(strings.Repeat("k", 32)), fakeImages{}, fakeImages{}),
		rates.New(st, &fakeRates{}, time.Now), pages.New(fakePages{}), paywall.New(&fakePaywallFetcher{}, time.Now),
		fstest.MapFS{"index.html": {Data: []byte(`<html><head><script id="ze-boot">` + bootJS + `</script></head></html>`)}})
	if err != nil {
		t.Fatal(err)
	}
	srv.SetAlerts(alerts.New(st, sr), alerts.ManualCheckCooldown)
	return srv.Handler(), st, fp
}

func decode[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func TestAlertsUnavailableWithoutSecretKey(t *testing.T) {
	h, _, fp := newAlertsServer(t, false)
	w := do(h, "GET", "/api/alerts/status", "", nil)
	st := decode[api.AlertsStatus](t, w.Body.Bytes())
	if w.Code != 200 || st.Available || st.Reason != "storage_unprotected" {
		t.Fatalf("status %d %+v", w.Code, st)
	}
	w = do(h, "POST", "/api/alerts/watches", `{"query":"x","vertical":"web","confirm":true}`, sameOriginHdr)
	if w.Code != http.StatusConflict || responseErrorCode(w) != "alerts_unavailable" {
		t.Fatalf("create without key: %d %s", w.Code, w.Body)
	}
	if fp.calls != 0 {
		t.Fatalf("provider called: %d", fp.calls)
	}
}

func TestAlertsStatusExplainsProviders(t *testing.T) {
	free, paid, fb := &fakeProvider{}, &fakeProvider{}, &fakeProvider{}
	h, _, _ := newAlertsServer(t, true,
		provider.Instance{ID: 1, Name: "Private instance name", Type: alertFreeType, Provider: free},
		provider.Instance{ID: 2, Name: "Paid one", Type: alertPaidType, Provider: paid},
		provider.Instance{ID: 3, Name: "Fallback one", Type: alertFreeType + "-fb", UseMode: api.ProviderUseFallback, Provider: fb},
	)
	w := do(h, "GET", "/api/alerts/status", "", nil)
	if strings.Contains(w.Body.String(), "Private instance name") {
		t.Fatal("status leaks instance names")
	}
	st := decode[api.AlertsStatus](t, w.Body.Bytes())
	if !st.Available || st.Frequency != "daily" || len(st.Verticals) != 2 {
		t.Fatalf("status %+v", st)
	}
	web := st.Verticals[0]
	if !web.Available || len(web.Providers) != 1 || web.Providers[0].Name != "Free Test" || web.Providers[0].PrivacyNote != "test privacy" {
		t.Fatalf("web providers %+v", web)
	}
	if len(web.Excluded) != 2 || web.Excluded[0].Reason != "metered" || web.Excluded[1].Reason != "fallback" {
		t.Fatalf("web excluded %+v", web.Excluded)
	}
}

func TestWatchLifecycleAPI(t *testing.T) {
	h, st, fp := newAlertsServer(t, true)
	post := func(body string) (int, string) {
		w := do(h, "POST", "/api/alerts/watches", body, sameOriginHdr)
		return w.Code, responseErrorCode(w)
	}
	for _, tc := range []struct{ body, code string }{
		{`{"query":"rust","vertical":"web"}`, "confirm_required"},
		{`{"query":"!gh rust","vertical":"web","confirm":true}`, "invalid_query"},
		{`{"query":"rust !gh","vertical":"web","confirm":true}`, "invalid_query"},
		{`{"query":"   ","vertical":"web","confirm":true}`, "invalid_query"},
		{`{"query":"cats","vertical":"images","confirm":true}`, "invalid_type"},
		{`{"query":"` + strings.Repeat("a", 600) + `","vertical":"web","confirm":true}`, "invalid_query"},
	} {
		if code, ec := post(tc.body); code != 400 || ec != tc.code {
			t.Errorf("%s: %d %s, want 400 %s", tc.body[:min(len(tc.body), 40)], code, ec, tc.code)
		}
	}
	// The confirmation must name the providers the query will be sent to.
	for _, shown := range []string{`[]`, `["` + alertFreeType + `","` + alertPaidType + `"]`} {
		if code, ec := post(`{"query":"rust","vertical":"news","confirm":true,"providers":` + shown + `}`); code != 409 || ec != "providers_changed" {
			t.Errorf("providers %s: %d %s, want 409 providers_changed", shown, code, ec)
		}
	}
	w := do(h, "POST", "/api/alerts/watches", `{"query":"  rust   async ","vertical":"news","confirm":true,"providers":["`+alertFreeType+`"]}`, sameOriginHdr)
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	wt := decode[api.Watch](t, w.Body.Bytes())
	if wt.Query != "rust async" || wt.Vertical != api.VerticalNews || wt.Frequency != "daily" || wt.Status != api.WatchStatusPending || wt.Paused {
		t.Fatalf("created %+v", wt)
	}
	if code, ec := post(`{"query":"Rust Async","vertical":"news","confirm":true,"providers":["` + alertFreeType + `"]}`); code != 409 || ec != "duplicate_watch" {
		t.Fatalf("duplicate: %d %s", code, ec)
	}
	// Creating a watch does not search inline; the worker does it.
	if fp.calls != 0 {
		t.Fatalf("create searched inline: %d", fp.calls)
	}

	id := strconv.FormatInt(wt.ID, 10)
	w = do(h, "PUT", "/api/alerts/watches/"+id, `{"paused":true}`, sameOriginHdr)
	if w.Code != 200 || !decode[api.Watch](t, w.Body.Bytes()).Paused {
		t.Fatalf("pause: %d %s", w.Code, w.Body)
	}
	if w := do(h, "POST", "/api/alerts/watches/"+id+"/check", "", sameOriginHdr); w.Code != 409 || responseErrorCode(w) != "watch_paused" {
		t.Fatalf("check paused: %d %s", w.Code, w.Body)
	}
	w = do(h, "PUT", "/api/alerts/watches/"+id, `{"paused":false}`, sameOriginHdr)
	if w.Code != 200 || decode[api.Watch](t, w.Body.Bytes()).Paused {
		t.Fatalf("resume: %d %s", w.Code, w.Body)
	}

	// Record a run with one item so the inbox endpoints have data.
	recs, err := st.DueWatches(context.Background(), time.Now().Add(time.Minute), 10, 10)
	if err != nil || len(recs) != 1 {
		t.Fatalf("due %d %v", len(recs), err)
	}
	if _, err := st.CommitWatchRun(context.Background(), recs[0], store.WatchRunResult{
		Status: api.WatchStatusOK, RanAt: time.Now(), NextRunAt: time.Now().Add(alerts.Interval),
		NewItems: []store.WatchItemPayload{{Title: "New", URL: "https://n.example/1", Host: "n.example"}},
	}); err != nil {
		t.Fatal(err)
	}
	if w := do(h, "POST", "/api/alerts/watches/"+id+"/check", "", sameOriginHdr); w.Code != http.StatusTooManyRequests {
		t.Fatalf("check right after a run: %d %s", w.Code, w.Body)
	}
	list := decode[[]api.Watch](t, do(h, "GET", "/api/alerts/watches", "", nil).Body.Bytes())
	if len(list) != 1 || list[0].Unread != 1 || list[0].CheckAvailableAt == nil {
		t.Fatalf("list %+v", list)
	}
	items := decode[api.AlertItemsResponse](t, do(h, "GET", "/api/alerts/items?unread=1", "", nil).Body.Bytes())
	if len(items.Items) != 1 || items.Unread != 1 || items.Items[0].Query != "rust async" {
		t.Fatalf("items %+v", items)
	}
	if w := do(h, "POST", "/api/alerts/items/read", `{}`, sameOriginHdr); w.Code != 400 {
		t.Fatalf("empty read: %d", w.Code)
	}
	w = do(h, "POST", "/api/alerts/items/read", `{"ids":[`+strconv.FormatInt(items.Items[0].ID, 10)+`]}`, sameOriginHdr)
	if sum := decode[api.AlertsSummary](t, w.Body.Bytes()); w.Code != 200 || sum.Unread != 0 || sum.Watches != 1 {
		t.Fatalf("mark read: %d %+v", w.Code, sum)
	}

	if w := do(h, "DELETE", "/api/alerts/watches/"+id, "", sameOriginHdr); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := do(h, "DELETE", "/api/alerts/watches/"+id, "", sameOriginHdr); w.Code != 404 {
		t.Fatalf("delete again: %d", w.Code)
	}
	if sum := decode[api.AlertsSummary](t, do(h, "GET", "/api/alerts/summary", "", nil).Body.Bytes()); sum.Watches != 0 || sum.Unread != 0 {
		t.Fatalf("summary after delete %+v", sum)
	}
}

func TestWatchCreationRefusedWithoutEligibleProviders(t *testing.T) {
	paid := &fakeProvider{}
	h, _, _ := newAlertsServer(t, true, provider.Instance{ID: 2, Type: alertPaidType, Provider: paid})
	w := do(h, "POST", "/api/alerts/watches", `{"query":"x","vertical":"web","confirm":true}`, sameOriginHdr)
	if w.Code != 409 || responseErrorCode(w) != "no_eligible_providers" {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
}
