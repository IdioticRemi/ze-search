package server

import (
	"net/http"
)

// handleRates serves the ECB reference rates for currency conversion. With the
// setting off, the server never contacts the ECB.
func (s *Server) handleRates(w http.ResponseWriter, r *http.Request) {
	prefs, err := s.store.Prefs(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load preferences")
		return
	}
	if !prefs.CurrencyRates {
		writeError(w, http.StatusNotFound, "rates_disabled", "currency conversion is turned off")
		return
	}
	rates, err := s.rates.Get(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "rates_unavailable", "exchange rates are unavailable right now")
		return
	}
	if s.keyMode() {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	writeJSON(w, http.StatusOK, rates)
}
