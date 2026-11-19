package store

import (
	"context"

	"github.com/IdioticRemi/ze-search/internal/api"
)

func (s *Store) DomainTags(ctx context.Context, userID int64) ([]api.DomainTags, error) {
	return readDomainTags(ctx, s.db, userID)
}

func readDomainTags(ctx context.Context, db policyReader, userID int64) ([]api.DomainTags, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT domain, tag, 0 FROM domain_tags WHERE user_id = ?
		UNION ALL
		SELECT domain, tag, 1 FROM domain_tag_dismissals WHERE user_id = ?
		ORDER BY 1, 2`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []api.DomainTags{}
	for rows.Next() {
		var domain string
		var tag api.DomainTag
		var dismissed bool
		if err := rows.Scan(&domain, &tag, &dismissed); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Domain != domain {
			out = append(out, api.DomainTags{Domain: domain, Tags: []api.DomainTag{}, Dismissed: []api.DomainTag{}})
		}
		site := &out[len(out)-1]
		if dismissed {
			site.Dismissed = append(site.Dismissed, tag)
		} else {
			site.Tags = append(site.Tags, tag)
		}
	}
	return out, rows.Err()
}

// SetDomainTags replaces the domain's tags and dismissals atomically,
// including removing the last one. A tag can't be both set and dismissed.
func (s *Store) SetDomainTags(ctx context.Context, userID int64, in api.DomainTags) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, table := range []string{"domain_tags", "domain_tag_dismissals"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = ? AND domain = ?`, userID, in.Domain); err != nil {
			return err
		}
		for _, tag := range [][]api.DomainTag{in.Tags, in.Dismissed}[i] {
			if _, err := tx.ExecContext(ctx, `INSERT INTO `+table+` (user_id, domain, tag) VALUES (?, ?, ?) ON CONFLICT (user_id, domain, tag) DO NOTHING`, userID, in.Domain, tag); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
