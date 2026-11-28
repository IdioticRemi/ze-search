package server

import (
	"net/http"
	"slices"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/provider"
)

func (s *Server) disabledTabs() []api.Vertical {
	if p := s.tabsOff.Load(); p != nil {
		return *p
	}
	return []api.Vertical{}
}

func (s *Server) tabDisabled(v api.Vertical) bool {
	return slices.Contains(s.disabledTabs(), v)
}

func (s *Server) tabSettings() api.TabSettings {
	return api.TabSettings{Disabled: s.disabledTabs(), Served: s.search.AvailableVerticals()}
}

// GET /api/tabs (none) · /manage/api/tabs (key) · /setup/api/tabs
func (s *Server) handleGetTabs(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.tabSettings())
}

// PUT /api/tabs (none) · /manage/api/tabs (key) · /setup/api/tabs
func (s *Server) handlePutTabs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var in api.TabSettingsInput
	if err := decodeJSONMax(r, &in, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid request")
		return
	}
	for _, v := range in.Disabled {
		if v == api.VerticalWeb || !slices.Contains(provider.KnownVerticals(), v) {
			writeError(w, http.StatusBadRequest, "invalid_tab", "only Images, Maps, News and Videos can be turned off")
			return
		}
	}
	// One writer at a time, so the cache always matches what was stored last.
	s.tabsMu.Lock()
	out, err := s.store.SetDisabledVerticals(r.Context(), in.Disabled)
	if err == nil {
		s.tabsOff.Store(&out)
	}
	s.tabsMu.Unlock()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save tabs")
		return
	}
	writeJSON(w, http.StatusOK, s.tabSettings())
}
