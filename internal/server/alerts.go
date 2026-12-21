package server

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IdioticRemi/ze-search/internal/alerts"
	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
	"github.com/IdioticRemi/ze-search/internal/store"
)

// alertsRuntime is the optional background worker plus "Check now" policy.
type alertsRuntime struct {
	worker   *alerts.Worker
	cooldown time.Duration
}

// SetAlerts attaches the alerts worker. checkCooldown is the minimum gap
// between runs for "Check now" (dev and e2e stacks use 0).
func (s *Server) SetAlerts(w *alerts.Worker, checkCooldown time.Duration) {
	s.alerts = alertsRuntime{worker: w, cooldown: checkCooldown}
}

func (s *Server) registerAlertRoutes(mux routeMux) {
	mux.HandleFunc("GET /api/alerts/status", s.requireProfile(s.handleAlertsStatus))
	mux.HandleFunc("GET /api/alerts/summary", s.requireProfile(s.handleAlertsSummary))
	mux.HandleFunc("GET /api/alerts/watches", s.requireProfile(s.handleListWatches))
	mux.HandleFunc("POST /api/alerts/watches", s.requireProfile(s.handleCreateWatch))
	mux.HandleFunc("PUT /api/alerts/watches/{id}", s.requireProfile(s.handlePatchWatch))
	mux.HandleFunc("DELETE /api/alerts/watches/{id}", s.requireProfile(s.handleDeleteWatch))
	mux.HandleFunc("POST /api/alerts/watches/{id}/check", s.requireProfile(s.handleCheckWatch))
	mux.HandleFunc("GET /api/alerts/items", s.requireProfile(s.handleListAlertItems))
	mux.HandleFunc("POST /api/alerts/items/read", s.requireProfile(s.handleMarkAlertItemsRead))
}

func (s *Server) alertsStatus() api.AlertsStatus {
	out := api.AlertsStatus{
		Available:  s.store.AlertsProtected(),
		Frequency:  "daily",
		MaxWatches: store.MaxWatchesPerProfile,
		Verticals:  []api.AlertVertical{},
	}
	if !out.Available {
		out.Reason = "storage_unprotected"
	}
	for _, v := range alerts.Verticals {
		av := api.AlertVertical{Vertical: v, Providers: []api.AlertProvider{}, Excluded: []api.AlertProvider{}}
		eligible, excluded := s.search.WatchProviders(v)
		// Provider types only: instance names are installation configuration.
		seen := map[string]bool{}
		for _, in := range eligible {
			if seen[in.Type] {
				continue
			}
			seen[in.Type] = true
			av.Providers = append(av.Providers, alertProvider(in.Type, ""))
		}
		ids := make([]int64, 0, len(excluded))
		for id := range excluded {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			typ := s.search.InstanceType(id)
			if seen[typ] {
				continue
			}
			seen[typ] = true
			av.Excluded = append(av.Excluded, alertProvider(typ, string(excluded[id])))
		}
		switch {
		case s.tabDisabled(v):
			av.Reason = "tab_disabled"
		case len(av.Providers) == 0 && len(av.Excluded) > 0:
			av.Reason = "no_eligible_providers"
		case len(av.Providers) == 0:
			av.Reason = "no_providers"
		}
		av.Available = av.Reason == ""
		out.Verticals = append(out.Verticals, av)
	}
	return out
}

func alertProvider(typ, reason string) api.AlertProvider {
	p := api.AlertProvider{Type: typ, Name: typ, Reason: reason}
	if info, ok := provider.TypeInfo(typ); ok {
		p.Name, p.PrivacyNote = info.Name, info.PrivacyNote
	}
	return p
}

func (s *Server) handleAlertsStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.alertsStatus())
}

func (s *Server) handleAlertsSummary(w http.ResponseWriter, r *http.Request) {
	sum, err := s.store.AlertsSummary(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load alerts")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sum)
}

// hasBangWord matches the client's bang detection: any "!x" word redirects
// a search, so such a query can't be watched.
func hasBangWord(q string) bool {
	for _, w := range strings.Fields(q) {
		if len(w) > 1 && w[0] == '!' {
			return true
		}
	}
	return false
}

func (s *Server) decorateWatch(wt api.Watch) api.Watch {
	wt.Due = !wt.Paused && wt.NextCheckAt != nil && !wt.NextCheckAt.After(time.Now())
	if wt.Paused || wt.LastCheckedAt == nil || s.alerts.cooldown <= 0 {
		return wt
	}
	if at := wt.LastCheckedAt.Add(s.alerts.cooldown); at.After(time.Now()) {
		wt.CheckAvailableAt = &at
	}
	return wt
}

func (s *Server) handleListWatches(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.Watches(r.Context(), s.userID(r))
	if err != nil {
		slog.Error("list watches", "reason", "store_error")
		writeError(w, http.StatusInternalServerError, "internal", "could not load watches")
		return
	}
	for i := range list {
		list[i] = s.decorateWatch(list[i])
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, list)
}

func writeWatchError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "this watch no longer exists")
	case errors.Is(err, store.ErrAlertsUnprotected):
		writeError(w, http.StatusConflict, "alerts_unavailable", "alerts need ZE_SECRET_KEY so watched queries are stored encrypted")
	case errors.Is(err, store.ErrWatchLimit):
		writeError(w, http.StatusConflict, "watch_limit", "you can watch up to "+strconv.Itoa(store.MaxWatchesPerProfile)+" searches")
	case errors.Is(err, store.ErrDuplicateWatch):
		writeError(w, http.StatusConflict, "duplicate_watch", "you're already watching this search")
	case errors.Is(err, store.ErrWatchPaused):
		writeError(w, http.StatusConflict, "watch_paused", "resume this watch to check it")
	case errors.Is(err, store.ErrCheckTooSoon):
		writeError(w, http.StatusTooManyRequests, "checked_recently", "this watch was checked recently; try again later")
	default:
		slog.Error("watch request failed", "reason", "store_error")
		writeError(w, http.StatusInternalServerError, "internal", "could not update watch")
	}
}

func (s *Server) handleCreateWatch(w http.ResponseWriter, r *http.Request) {
	var in api.WatchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request body")
		return
	}
	if !in.Confirm {
		writeError(w, http.StatusBadRequest, "confirm_required", "review and confirm the watch before creating it")
		return
	}
	if !alerts.Watchable(in.Vertical) {
		writeError(w, http.StatusBadRequest, "invalid_type", "only Web and News searches can be watched")
		return
	}
	q := store.NormalizeWatchQuery(in.Query)
	if q == "" || len(q) > maxQueryLen || !utf8.ValidString(q) || hasBangWord(q) {
		writeError(w, http.StatusBadRequest, "invalid_query", "enter a search to watch (bangs can't be watched)")
		return
	}
	if !s.store.AlertsProtected() {
		writeWatchError(w, store.ErrAlertsUnprotected)
		return
	}
	var confirmed []string
	for _, av := range s.alertsStatus().Verticals {
		if av.Vertical != in.Vertical {
			continue
		}
		if !av.Available {
			writeError(w, http.StatusConflict, av.Reason, "watches can't run on this tab right now")
			return
		}
		// The user confirmed a specific provider list; never send the query
		// to a different set than the one they saw.
		shown := slices.Clone(in.Providers)
		slices.Sort(shown)
		current := make([]string, 0, len(av.Providers))
		for _, p := range av.Providers {
			current = append(current, p.Type)
		}
		slices.Sort(current)
		if !slices.Equal(slices.Compact(shown), current) {
			writeError(w, http.StatusConflict, "providers_changed", "the providers for this tab changed; review them and confirm again")
			return
		}
		confirmed = current
	}
	wt, err := s.store.CreateWatch(r.Context(), s.userID(r), store.WatchDef{Query: q, Vertical: in.Vertical, Providers: confirmed})
	if err != nil {
		writeWatchError(w, err)
		return
	}
	if s.alerts.worker != nil {
		s.alerts.worker.Wake()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, s.decorateWatch(wt))
}

func watchID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusNotFound, "not_found", "this watch no longer exists")
		return 0, false
	}
	return id, true
}

func (s *Server) handlePatchWatch(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	var in api.WatchPatch
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request body")
		return
	}
	wt, err := s.store.SetWatchPaused(r.Context(), s.userID(r), id, in.Paused)
	if err != nil {
		writeWatchError(w, err)
		return
	}
	if !in.Paused && s.alerts.worker != nil {
		s.alerts.worker.Wake()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.decorateWatch(wt))
}

func (s *Server) handleDeleteWatch(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteWatch(r.Context(), s.userID(r), id); err != nil {
		writeWatchError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCheckWatch(w http.ResponseWriter, r *http.Request) {
	id, ok := watchID(w, r)
	if !ok {
		return
	}
	wt, err := s.store.RequestWatchCheck(r.Context(), s.userID(r), id, s.alerts.cooldown)
	if err != nil {
		writeWatchError(w, err)
		return
	}
	if s.alerts.worker != nil {
		s.alerts.worker.Wake()
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, s.decorateWatch(wt))
}

func (s *Server) handleListAlertItems(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	var wid int64
	if raw := qs.Get("watch"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_watch", "invalid watch")
			return
		}
		wid = v
	}
	limit := 100
	if raw := qs.Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_limit", "invalid limit")
			return
		}
		limit = min(v, store.MaxWatchItems)
	}
	var before int64
	if raw := qs.Get("before"); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || v <= 0 {
			writeError(w, http.StatusBadRequest, "invalid_before", "invalid cursor")
			return
		}
		before = v
	}
	out, err := s.store.AlertItems(r.Context(), s.userID(r), wid, qs.Get("unread") == "1", before, limit)
	if err != nil {
		slog.Error("list alert items", "reason", "store_error")
		writeError(w, http.StatusInternalServerError, "internal", "could not load alerts")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMarkAlertItemsRead(w http.ResponseWriter, r *http.Request) {
	var in api.AlertReadInput
	if err := decodeJSON(r, &in); err != nil || (!in.All && len(in.IDs) == 0) || len(in.IDs) > store.MaxWatchItems {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request body")
		return
	}
	if err := s.store.MarkAlertItemsRead(r.Context(), s.userID(r), in); err != nil {
		writeWatchError(w, err)
		return
	}
	sum, err := s.store.AlertsSummary(r.Context(), s.userID(r))
	if err != nil {
		writeWatchError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sum)
}
