package server

import (
	"net/http"
	"slices"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/reputation"
)

func validTagEffect(tag api.DomainTag, effect api.TagEffect) bool {
	switch tag {
	case api.DomainTagPaywall, api.DomainTagConsentWall, api.DomainTagUnreliable:
		return effect == api.TagEffectLabel || effect == api.TagEffectLower || effect == api.TagEffectHide
	case api.DomainTagTrusted:
		return effect == api.TagEffectLabel || effect == api.TagEffectRaise
	}
	return false
}

func (s *Server) handleListDomainTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.store.DomainTags(r.Context(), s.userID(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not load site tags")
		return
	}
	writeJSON(w, http.StatusOK, tags)
}

func (s *Server) handlePutDomainTags(w http.ResponseWriter, r *http.Request) {
	var body struct {
		api.DomainTags
		// Absent from tabs opened before lists existed.
		Dismissed *[]api.DomainTag `json:"dismissed"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	in := body.DomainTags
	in.Domain = normalizeDomainInput(in.Domain)
	if in.Domain == "" {
		writeError(w, http.StatusBadRequest, "invalid_domain", "enter a domain like example.com")
		return
	}
	if body.Dismissed != nil {
		in.Dismissed = *body.Dismissed
	} else {
		// Keep the stored dismissals rather than silently clearing them,
		// except for a tag the owner now sets.
		sites, err := s.store.DomainTags(r.Context(), s.userID(r))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "internal", "could not load site tags")
			return
		}
		for _, site := range sites {
			if site.Domain == in.Domain {
				for _, tag := range site.Dismissed {
					if !slices.Contains(in.Tags, tag) {
						in.Dismissed = append(in.Dismissed, tag)
					}
				}
			}
		}
	}
	for _, tag := range slices.Concat(in.Tags, in.Dismissed) {
		if !validTagEffect(tag, api.TagEffectLabel) {
			writeError(w, http.StatusBadRequest, "invalid_tags", "unknown site tag")
			return
		}
	}
	for _, tag := range in.Dismissed {
		if slices.Contains(in.Tags, tag) {
			writeError(w, http.StatusBadRequest, "invalid_tags", "a tag can't be both set and dismissed")
			return
		}
	}
	if slices.Contains(in.Tags, api.DomainTagTrusted) && slices.Contains(in.Tags, api.DomainTagUnreliable) {
		writeError(w, http.StatusBadRequest, "invalid_tags", "choose trusted or unreliable, not both")
		return
	}
	in.Tags = normalizeTags(in.Tags)
	in.Dismissed = normalizeTags(in.Dismissed)
	if err := s.store.SetDomainTags(r.Context(), s.userID(r), in); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save site tags")
		return
	}
	writeJSON(w, http.StatusOK, in)
}

func normalizeTags(tags []api.DomainTag) []api.DomainTag {
	tags = slices.Compact(slices.Sorted(slices.Values(tags)))
	if tags == nil {
		tags = []api.DomainTag{}
	}
	return tags
}

func (s *Server) handleListTagLists(w http.ResponseWriter, r *http.Request) {
	out := []api.TagList{}
	for _, l := range reputation.All() {
		out = append(out, l.Meta)
	}
	writeJSON(w, http.StatusOK, out)
}

// knownLists drops duplicates and ids this build doesn't bundle (a list
// removed in a later version), so saving prefs never fails because of them.
func knownLists(ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if reputation.Get(id) != nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// enabledLists resolves the owner's list ids, skipping lists that a newer
// build no longer bundles.
func enabledLists(ids []string) []*reputation.List {
	var out []*reputation.List
	for _, id := range ids {
		if l := reputation.Get(id); l != nil {
			out = append(out, l)
		}
	}
	return out
}
