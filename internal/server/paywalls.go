package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/paywall"
)

func validArticlePaywallCheck(v api.ArticlePaywallCheck) bool {
	switch v {
	case api.ArticlePaywallCheckOff, api.ArticlePaywallCheckNews, api.ArticlePaywallCheckWebAndNews:
		return true
	default:
		return false
	}
}

func (s *Server) loadPaywallPolicy(ctx context.Context, uid int64) (paywall.Policy, error) {
	prefs, rules, tags, err := s.store.PaywallPolicyInputs(ctx, uid)
	if err != nil {
		return paywall.Policy{}, err
	}
	return s.paywallPolicyFrom(prefs, rules, tags), nil
}

// POST /api/paywall-checks — resolves server-issued opaque handles and returns
// those whose articles declare restricted access via Schema.org JSON-LD.
func (s *Server) handlePaywallChecks(w http.ResponseWriter, r *http.Request) {
	var req api.PaywallChecksRequest
	if err := decodeJSONMax(r, &req, 4<<10); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body", err.Error())
		return
	}
	if req.Handles == nil || len(req.Handles) > paywall.MaxCandidates {
		writeError(w, http.StatusBadRequest, "invalid_handles", "handles must be a list of at most three nonempty handles")
		return
	}
	distinct := make([]string, 0, len(req.Handles))
	seen := make(map[string]struct{}, len(req.Handles))
	for _, h := range req.Handles {
		if strings.TrimSpace(h) == "" || len(h) > 128 {
			writeError(w, http.StatusBadRequest, "invalid_handles", "handles must be nonempty strings")
			return
		}
		if _, dup := seen[h]; dup {
			continue
		}
		seen[h] = struct{}{}
		distinct = append(distinct, h)
	}

	w.Header().Set("Cache-Control", "no-store")
	if len(distinct) == 0 || s.paywalls == nil {
		writeJSON(w, http.StatusOK, api.PaywallChecksResponse{Restricted: []string{}})
		return
	}

	uid := s.userID(r)
	policy, err := s.loadPaywallPolicy(r.Context(), uid)
	if err != nil {
		slog.Error("load paywall policy", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "could not load preferences")
		return
	}
	if policy.Scope == api.ArticlePaywallCheckOff {
		writeJSON(w, http.StatusOK, api.PaywallChecksResponse{Restricted: []string{}})
		return
	}

	reload := func(ctx context.Context) (paywall.Policy, error) {
		return s.loadPaywallPolicy(ctx, uid)
	}
	restricted := s.paywalls.CheckScoped(r.Context(), uid, s.principalScope(r), distinct, policy, reload)
	if restricted == nil {
		restricted = []string{}
	}
	writeJSON(w, http.StatusOK, api.PaywallChecksResponse{Restricted: restricted})
}

func (s *Server) paywallPolicyFrom(prefs api.Prefs, rules []api.DomainRule, tags []api.DomainTags) paywall.Policy {
	return paywall.Policy{
		Scope:      prefs.ArticlePaywallCheck,
		Rules:      rules,
		Tags:       tags,
		TagEffects: prefs.TagEffects,
		Lists:      enabledLists(prefs.TagLists),
	}
}
