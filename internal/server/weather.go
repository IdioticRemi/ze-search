package server

import (
	"net/http"
)

// handleWeather serves the forecast for the profile's home area. It takes no
// location: the home area comes from the preferences. With the setting off,
// the server never contacts Open-Meteo, and neither can another site make it.
func (s *Server) handleWeather(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !isAllowedFetchSite(r) {
		writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request rejected")
		return
	}
	prefs, err := s.store.Prefs(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load preferences")
		return
	}
	if !prefs.Weather {
		writeError(w, http.StatusNotFound, "weather_disabled", "the weather is turned off")
		return
	}
	if prefs.HomeArea == nil {
		writeError(w, http.StatusNotFound, "home_area_required", "set a home area to see its weather")
		return
	}
	forecast, err := s.weather.Get(r.Context(), s.principalScope(r), *prefs.HomeArea)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "weather_unavailable", "the weather is unavailable right now")
		return
	}
	writeJSON(w, http.StatusOK, forecast)
}
