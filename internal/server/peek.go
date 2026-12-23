package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/pages"
)

// peekFailures explains each way a page can fail. They are all 422: the
// request was fine, but this page can't be shown. (Reverse proxies tend to
// replace the body of a 502 or 504.)
var peekFailures = []struct {
	err       error
	code, msg string
}{
	{pages.ErrNotHTML, "not_web_page", "This link isn't a web page. It may be a PDF, an image or a download."},
	{pages.ErrUnreadable, "no_text", "No readable text on this page. It may need JavaScript, a sign-in or a consent choice."},
	{pages.ErrRestricted, "restricted", "The publisher marks this article as restricted, so Peek doesn't show its text."},
	{pages.ErrRefused, "site_refused", "The site refused to send this page to ze-search."},
	{pages.ErrMissing, "page_missing", "The site says this page doesn't exist any more."},
	{pages.ErrSiteError, "site_error", "The site had a problem sending this page."},
	{pages.ErrTimeout, "timeout", "The site took too long to answer."},
	{pages.ErrBlocked, "blocked", "This link leads to an address ze-search isn't allowed to read."},
	{pages.ErrBusy, "busy", "Other pages are still being read. Try again in a moment."},
	{pages.ErrUnreachable, "unreachable", "Couldn't connect to the site."},
}

// POST /api/peek — the text of one result page, fetched by the server because
// the user asked for it. Addresses and page text are never logged.
func (s *Server) handlePeek(w http.ResponseWriter, r *http.Request) {
	var in api.PeekRequest
	if err := decodeJSONMax(r, &in, 16<<10); err != nil || in.URL == "" || in.Signature == "" {
		writeError(w, http.StatusBadRequest, "invalid_body", "invalid peek request")
		return
	}
	prefs, err := s.store.Prefs(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load preferences")
		return
	}
	if !prefs.Peek {
		writeError(w, http.StatusConflict, "peek_disabled", "Peek is turned off in Settings.")
		return
	}
	article, err := s.peek.Read(r.Context(), s.principalScope(r), in.URL, in.Signature)
	if errors.Is(err, context.Canceled) {
		return // the user moved on
	}
	if errors.Is(err, pages.ErrBadSignature) {
		writeError(w, http.StatusForbidden, "invalid_signature", "These results are out of date. Reload the page to peek.")
		return
	}
	if err != nil {
		for _, f := range peekFailures {
			if errors.Is(err, f.err) {
				writeError(w, http.StatusUnprocessableEntity, f.code, f.msg)
				return
			}
		}
		writeError(w, http.StatusInternalServerError, "internal", "could not read this page")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, article)
}
