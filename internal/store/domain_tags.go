package store

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

func (s *Store) DomainTags(ctx context.Context, userID int64) ([]api.DomainTags, error) {
	if s.keyring != nil {
		return readEncryptedDomainTags(ctx, s.db, s.keyring, userID)
	}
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

type encDomainTagsRow struct {
	id   int64
	data api.DomainTags
}

func readEncryptedDomainTagsRows(ctx context.Context, db policyReader, kr *secrets.Keyring, userID int64) ([]encDomainTagsRow, error) {
	pid, err := queryProfileID(ctx, db, userID)
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `SELECT id, ciphertext FROM enc_domain_tags WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []encDomainTagsRow{}
	for rows.Next() {
		var id int64
		var ct string
		if err := rows.Scan(&id, &ct); err != nil {
			return nil, err
		}
		pt, err := kr.ProfileOpen(pid, "domain_tags", strconv.FormatInt(id, 10), ct)
		if err != nil {
			return nil, fmt.Errorf("decrypt domain tags %d: %w", id, err)
		}
		var payload encDomainTagsPayload
		if err := json.Unmarshal(pt, &payload); err != nil {
			return nil, fmt.Errorf("decode domain tags %d: %w", id, err)
		}
		if payload.Tags == nil {
			payload.Tags = []api.DomainTag{}
		}
		if payload.Dismissed == nil {
			payload.Dismissed = []api.DomainTag{}
		}
		out = append(out, encDomainTagsRow{
			id: id,
			data: api.DomainTags{
				Domain:    payload.Domain,
				Tags:      payload.Tags,
				Dismissed: payload.Dismissed,
			},
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b encDomainTagsRow) int { return strings.Compare(a.data.Domain, b.data.Domain) })
	return out, nil
}

func readEncryptedDomainTags(ctx context.Context, db policyReader, kr *secrets.Keyring, userID int64) ([]api.DomainTags, error) {
	rows, err := readEncryptedDomainTagsRows(ctx, db, kr, userID)
	if err != nil {
		return nil, err
	}
	out := make([]api.DomainTags, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.data)
	}
	return out, nil
}

func dedupeTags(tags []api.DomainTag) []api.DomainTag {
	if len(tags) == 0 {
		return []api.DomainTag{}
	}
	cp := slices.Clone(tags)
	slices.Sort(cp)
	return slices.Compact(cp)
}

// SetDomainTags replaces the domain's tags and dismissals atomically,
// including removing the last one. A tag can't be both set and dismissed.
func (s *Store) SetDomainTags(ctx context.Context, userID int64, in api.DomainTags) error {
	if s.keyring != nil {
		tags := dedupeTags(in.Tags)
		dismissed := dedupeTags(in.Dismissed)
		tx, err := s.beginImmediate(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		pid, err := queryProfileID(ctx, tx, userID)
		if err != nil {
			return err
		}
		existing, err := readEncryptedDomainTagsRows(ctx, tx, s.keyring, userID)
		if err != nil {
			return err
		}
		var matchID int64
		for _, row := range existing {
			if row.data.Domain == in.Domain {
				matchID = row.id
				break
			}
		}
		if len(tags) == 0 && len(dismissed) == 0 {
			if matchID != 0 {
				if _, err := tx.ExecContext(ctx, `DELETE FROM enc_domain_tags WHERE user_id = ? AND id = ?`, userID, matchID); err != nil {
					return err
				}
			}
			return tx.Commit(ctx)
		}
		payload, err := json.Marshal(encDomainTagsPayload{Domain: in.Domain, Tags: tags, Dismissed: dismissed})
		if err != nil {
			return err
		}
		if matchID != 0 {
			ct, err := s.keyring.ProfileSeal(pid, "domain_tags", strconv.FormatInt(matchID, 10), payload)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE enc_domain_tags SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, matchID); err != nil {
				return err
			}
			return tx.Commit(ctx)
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO enc_domain_tags (user_id, ciphertext) VALUES (?, '')`, userID)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		ct, err := s.keyring.ProfileSeal(pid, "domain_tags", strconv.FormatInt(id, 10), payload)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE enc_domain_tags SET ciphertext = ? WHERE user_id = ? AND id = ?`, ct, userID, id); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}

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
