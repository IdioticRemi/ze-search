package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/fetch"
	"github.com/IdioticRemi/ze-search/internal/tiles"
)

// GET /api/tiles/{z}/{x}/{y} — proxies OpenStreetMap raster tiles (no extension
// on the local path) through the server's hardened fetch client and bounded
// shared cache.
func (s *Server) handleTile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !isAllowedFetchSite(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	scope := s.principalScope(r)
	// Like delayed favicon loads, a pan in a stale tab must not use a new profile.
	if want := r.URL.Query().Get("_p"); s.keyMode() && want != "" && want != scope {
		http.NotFound(w, r)
		return
	}
	if s.tabDisabled(api.VerticalMaps) {
		writeError(w, http.StatusNotFound, "vertical_disabled", "this tab is turned off on this installation")
		return
	}
	z, x, y, ok := tiles.ParseCoords(r.PathValue("z"), r.PathValue("x"), r.PathValue("y"))
	if !ok {
		writeError(w, http.StatusBadRequest, "invalid_tile", "invalid tile coordinates")
		return
	}
	tile, err := s.tiles.Get(r.Context(), scope, z, x, y)
	if err != nil {
		var se *fetch.StatusError
		switch {
		case errors.Is(err, context.Canceled):
			return
		case errors.Is(err, context.DeadlineExceeded):
			writeError(w, http.StatusGatewayTimeout, "timeout", "map tile request timed out")
		case errors.Is(err, tiles.ErrBusy):
			writeError(w, http.StatusServiceUnavailable, "tile_busy", "map tile proxy is busy")
		case errors.As(err, &se) && se.StatusCode == http.StatusNotFound:
			writeError(w, http.StatusNotFound, "not_found", "map tile not found")
		case errors.As(err, &se) && se.StatusCode == http.StatusTooManyRequests:
			writeError(w, http.StatusServiceUnavailable, "tile_unavailable", "map tile upstream is rate limiting")
		default:
			// Never log raw err: upstream errors must not echo tile coordinates.
			writeError(w, http.StatusBadGateway, "tile_unavailable", "could not fetch map tile")
		}
		return
	}

	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Cache-Control", s.tileCacheControl(tile))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Write(tile.Data)
}

func (s *Server) tileCacheControl(tile tiles.Tile) string {
	if s.keyMode() || tile.ExpiresAt.IsZero() {
		return "private, no-store"
	}
	rem := tile.ExpiresAt.Sub(s.tiles.Now())
	secs := int(rem / time.Second)
	if secs <= 0 {
		return "private, no-store"
	}
	if maxSecs := int(tiles.MaxBrowserCacheTTL / time.Second); secs > maxSecs {
		secs = maxSecs
	}
	return fmt.Sprintf("private, max-age=%d", secs)
}
