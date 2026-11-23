package store

import (
	"context"
	"database/sql"

	"github.com/IdioticRemi/ze-search/internal/api"
)

// PaywallPolicyInputs reads the opt-in, rules, tags and dismissals from a
// single SQLite snapshot. Each outbound authorization takes a fresh snapshot.
func (s *Store) PaywallPolicyInputs(ctx context.Context, userID int64) (api.Prefs, []api.DomainRule, []api.DomainTags, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Prefs{}, nil, nil, err
	}
	defer tx.Rollback()

	if s.keyring != nil {
		prefs, err := readEncryptedPrefs(ctx, tx, s.keyring, userID)
		if err != nil {
			return api.Prefs{}, nil, nil, err
		}
		if prefs.ArticlePaywallCheck == api.ArticlePaywallCheckOff {
			return prefs, nil, nil, nil
		}
		rules, err := readEncryptedDomainRules(ctx, tx, s.keyring, userID)
		if err != nil {
			return api.Prefs{}, nil, nil, err
		}
		tags, err := readEncryptedDomainTags(ctx, tx, s.keyring, userID)
		if err != nil {
			return api.Prefs{}, nil, nil, err
		}
		return prefs, rules, tags, nil
	}

	prefs, err := readPrefs(ctx, tx, userID)
	if err != nil {
		return api.Prefs{}, nil, nil, err
	}
	if prefs.ArticlePaywallCheck == api.ArticlePaywallCheckOff {
		return prefs, nil, nil, nil
	}
	rules, err := readDomainRules(ctx, tx, userID)
	if err != nil {
		return api.Prefs{}, nil, nil, err
	}
	tags, err := readDomainTags(ctx, tx, userID)
	if err != nil {
		return api.Prefs{}, nil, nil, err
	}
	return prefs, rules, tags, nil
}
