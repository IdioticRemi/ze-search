package server

import (
	"net/http"
	"slices"

	"github.com/IdioticRemi/ze-search/internal/api"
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
	var in api.DomainTags
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	in.Domain = normalizeDomainInput(in.Domain)
	if in.Domain == "" {
		writeError(w, http.StatusBadRequest, "invalid_domain", "enter a domain like example.com")
		return
	}
	for _, tag := range in.Tags {
		if !validTagEffect(tag, api.TagEffectLabel) {
			writeError(w, http.StatusBadRequest, "invalid_tags", "unknown site tag")
			return
		}
	}
	if slices.Contains(in.Tags, api.DomainTagTrusted) && slices.Contains(in.Tags, api.DomainTagUnreliable) {
		writeError(w, http.StatusBadRequest, "invalid_tags", "choose trusted or unreliable, not both")
		return
	}
	slices.Sort(in.Tags)
	in.Tags = slices.Compact(in.Tags)
	if in.Tags == nil {
		in.Tags = []api.DomainTag{}
	}
	if err := s.store.SetDomainTags(r.Context(), s.userID(r), in); err != nil {
		writeError(w, http.StatusInternalServerError, "internal", "could not save site tags")
		return
	}
	writeJSON(w, http.StatusOK, in)
}
