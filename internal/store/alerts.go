package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

// Alerts persist explicit, profile-owned watches. Everything that reveals what
// a user watches (query, vertical, dedup keys, found links) is sealed; the
// plaintext columns are scheduling metadata. In none mode the legacy
// ZE_SECRET_KEY box seals them, and without one alerts are unavailable rather
// than stored in plaintext.

const (
	// MaxWatchesPerProfile bounds stored watches and therefore daily outbound polls.
	MaxWatchesPerProfile = 20
	// MaxWatchSeen bounds the dedup set kept per watch (most recently seen win).
	MaxWatchSeen = 1000
	// MaxWatchItems bounds inbox items kept per watch (oldest are pruned).
	MaxWatchItems = 200
	// WatchReadRetention prunes read items after this long.
	WatchReadRetention = 30 * 24 * time.Hour
)

var (
	ErrAlertsUnprotected = errors.New("alerts need encrypted storage (set ZE_SECRET_KEY)")
	ErrWatchLimit        = errors.New("watch limit reached")
	ErrDuplicateWatch    = errors.New("already watching this query")
	ErrWatchPaused       = errors.New("watch is paused")
	ErrCheckTooSoon      = errors.New("checked too recently")
)

// WatchDef is the sealed definition of a watch.
type WatchDef struct {
	Query    string       `json:"query"`
	Vertical api.Vertical `json:"vertical"`
	// Providers are the provider types the user confirmed; polls never
	// contact any other type, even if one becomes eligible later.
	Providers []string `json:"providers"`
}

// WatchState is the sealed dedup state of a watch. Seen holds normalized
// result IDs, oldest first. Baselined lists provider instances that have
// answered at least once (even with no results), so their later results are
// new. Pending lists "instance/engine" upstream engines that were unresponsive
// when their instance was baselined: their first answer is absorbed silently,
// so an engine (or provider) recovering later never floods the inbox.
type WatchState struct {
	Seen      []string `json:"seen"`
	Baselined []int64  `json:"baselined"`
	Pending   []string `json:"pending,omitempty"`
}

// WatchItemPayload is the sealed body of one inbox item.
type WatchItemPayload struct {
	Title      string     `json:"title"`
	URL        string     `json:"url"`
	Host       string     `json:"host"`
	DisplayURL string     `json:"displayUrl"`
	Snippet    string     `json:"snippet"`
	Published  *time.Time `json:"published,omitempty"`
}

// WatchRecord is a due watch handed to the worker.
type WatchRecord struct {
	ID        int64
	UserID    int64
	ProfileID string
	Def       WatchDef
	State     WatchState
	Revision  int64
	Failures  int
	LastRunAt *time.Time
}

// WatchRunResult is what one worker run commits.
type WatchRunResult struct {
	State    WatchState
	Status   api.WatchStatus
	Failures int
	// RanAt is when providers were searched; zero when nothing was sent
	// (unavailable), which keeps the previous last-checked time.
	RanAt     time.Time
	NextRunAt time.Time
	NewItems  []WatchItemPayload
}

// SetSecretBox enables sealed alerts in none mode (ZE_SECRET_KEY). Key mode
// always uses per-profile keys and ignores it.
func (s *Store) SetSecretBox(b *secrets.Box) { s.alertBox = b }

// AlertsProtected reports whether watch data can be stored encrypted.
func (s *Store) AlertsProtected() bool { return s.keyring != nil || s.alertBox != nil }

// alertCodec seals and opens alert records for one user.
type alertCodec struct {
	kr  *secrets.Keyring
	box *secrets.Box
	pid string
}

func (s *Store) alertCodec(ctx context.Context, db policyReader, userID int64) (alertCodec, error) {
	if s.keyring != nil {
		pid, err := queryProfileID(ctx, db, userID)
		if err != nil {
			return alertCodec{}, err
		}
		return alertCodec{kr: s.keyring, pid: pid}, nil
	}
	if s.alertBox == nil {
		return alertCodec{}, ErrAlertsUnprotected
	}
	return alertCodec{box: s.alertBox}, nil
}

// legacyAlertPurpose binds none-mode ciphertexts to their record (also used
// by the key-mode cutover to open them).
func legacyAlertPurpose(kind string, id int64) string {
	return "alerts|" + kind + "|" + strconv.FormatInt(id, 10)
}

func (c alertCodec) seal(kind string, id int64, v any) (string, error) {
	pt, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if c.kr != nil {
		return c.kr.ProfileSeal(c.pid, kind, strconv.FormatInt(id, 10), pt)
	}
	return c.box.Seal(legacyAlertPurpose(kind, id), pt)
}

func (c alertCodec) open(kind string, id int64, ct string, dst any) error {
	var pt []byte
	var err error
	if c.kr != nil {
		pt, err = c.kr.ProfileOpen(c.pid, kind, strconv.FormatInt(id, 10), ct)
	} else {
		pt, err = c.box.Open(legacyAlertPurpose(kind, id), ct)
	}
	if err != nil {
		return fmt.Errorf("decrypt %s %d: %w", kind, id, err)
	}
	if err := json.Unmarshal(pt, dst); err != nil {
		return fmt.Errorf("decode %s %d: %w", kind, id, err)
	}
	return nil
}

const (
	kindWatch      = "watch"
	kindWatchState = "watch_state"
	kindWatchItem  = "watch_item"
)

// NormalizeWatchQuery collapses whitespace the way search does.
func NormalizeWatchQuery(q string) string { return strings.Join(strings.Fields(q), " ") }

func unixPtr(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := time.Unix(v.Int64, 0).UTC()
	return &t
}

type watchRow struct {
	id, userID, revision int64
	latest               int64
	ct, state, status    string
	paused               bool
	failures             int
	nextRun, created     int64
	lastRun              sql.NullInt64
	unread, items        int
}

const watchCols = `w.id, w.user_id, w.ciphertext, w.state, w.paused, w.revision, w.status, w.failures, w.next_run_at, w.last_run_at, w.created_at,
	(SELECT COUNT(*) FROM watch_items i WHERE i.watch_id = w.id AND i.read_at IS NULL),
	(SELECT COUNT(*) FROM watch_items i WHERE i.watch_id = w.id),
	(SELECT COALESCE(MAX(i.id), 0) FROM watch_items i WHERE i.watch_id = w.id)`

func scanWatchRow(sc interface{ Scan(...any) error }) (watchRow, error) {
	var r watchRow
	err := sc.Scan(&r.id, &r.userID, &r.ct, &r.state, &r.paused, &r.revision, &r.status, &r.failures, &r.nextRun, &r.lastRun, &r.created, &r.unread, &r.items, &r.latest)
	return r, err
}

func (c alertCodec) watchFromRow(r watchRow) (api.Watch, WatchDef, error) {
	var def WatchDef
	if err := c.open(kindWatch, r.id, r.ct, &def); err != nil {
		return api.Watch{}, def, err
	}
	w := api.Watch{
		ID:            r.id,
		Query:         def.Query,
		Vertical:      def.Vertical,
		Frequency:     "daily",
		Paused:        r.paused,
		Status:        api.WatchStatus(r.status),
		LastCheckedAt: unixPtr(r.lastRun),
		Providers:     append([]string{}, def.Providers...),
		Unread:        r.unread,
		Items:         r.items,
		LatestItemID:  r.latest,
		CreatedAt:     time.Unix(r.created, 0).UTC(),
	}
	if !r.paused {
		next := time.Unix(r.nextRun, 0).UTC()
		w.NextCheckAt = &next
	}
	return w, def, nil
}

func (s *Store) readWatches(ctx context.Context, db policyReader, c alertCodec, userID int64) ([]api.Watch, []WatchDef, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+watchCols+` FROM watches w WHERE w.user_id = ? ORDER BY w.id`, userID)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out := []api.Watch{}
	var defs []WatchDef
	for rows.Next() {
		r, err := scanWatchRow(rows)
		if err != nil {
			return nil, nil, err
		}
		w, def, err := c.watchFromRow(r)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, w)
		defs = append(defs, def)
	}
	return out, defs, rows.Err()
}

// Watches lists a profile's watches, oldest first.
func (s *Store) Watches(ctx context.Context, userID int64) ([]api.Watch, error) {
	c, err := s.alertCodec(ctx, s.db, userID)
	if errors.Is(err, ErrAlertsUnprotected) {
		// Nothing can have been stored without protection.
		return []api.Watch{}, nil
	}
	if err != nil {
		return nil, err
	}
	out, _, err := s.readWatches(ctx, s.db, c, userID)
	return out, err
}

// Watch returns one of a profile's watches.
func (s *Store) Watch(ctx context.Context, userID, id int64) (api.Watch, error) {
	c, err := s.alertCodec(ctx, s.db, userID)
	if err != nil {
		return api.Watch{}, err
	}
	r, err := scanWatchRow(s.db.QueryRowContext(ctx, `SELECT `+watchCols+` FROM watches w WHERE w.user_id = ? AND w.id = ?`, userID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return api.Watch{}, ErrNotFound
	}
	if err != nil {
		return api.Watch{}, err
	}
	w, _, err := c.watchFromRow(r)
	return w, err
}

// CreateWatch stores an explicit watch due immediately (its first run only
// records a baseline).
func (s *Store) CreateWatch(ctx context.Context, userID int64, def WatchDef) (api.Watch, error) {
	def.Query = NormalizeWatchQuery(def.Query)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return api.Watch{}, err
	}
	defer tx.Rollback()
	c, err := s.alertCodec(ctx, tx, userID)
	if err != nil {
		return api.Watch{}, err
	}
	_, defs, err := s.readWatches(ctx, tx, c, userID)
	if err != nil {
		return api.Watch{}, err
	}
	if len(defs) >= MaxWatchesPerProfile {
		return api.Watch{}, ErrWatchLimit
	}
	for _, d := range defs {
		if d.Vertical == def.Vertical && strings.EqualFold(d.Query, def.Query) {
			return api.Watch{}, ErrDuplicateWatch
		}
	}
	now := s.now().UTC().Unix()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO watches (user_id, ciphertext, next_run_at, created_at, updated_at) VALUES (?, '', ?, ?, ?)`,
		userID, now, now, now)
	if err != nil {
		return api.Watch{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return api.Watch{}, err
	}
	ct, err := c.seal(kindWatch, id, def)
	if err != nil {
		return api.Watch{}, err
	}
	st, err := c.seal(kindWatchState, id, WatchState{})
	if err != nil {
		return api.Watch{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE watches SET ciphertext = ?, state = ? WHERE id = ?`, ct, st, id); err != nil {
		return api.Watch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return api.Watch{}, err
	}
	return s.Watch(ctx, userID, id)
}

// SetWatchPaused pauses or resumes a watch. Any in-flight run is discarded
// (revision bump). A resumed overdue watch runs once soon, never per missed day.
func (s *Store) SetWatchPaused(ctx context.Context, userID, id int64, paused bool) (api.Watch, error) {
	now := s.now().UTC().Unix()
	res, err := s.db.ExecContext(ctx,
		`UPDATE watches SET paused = ?, revision = revision + 1, updated_at = ?,
		 next_run_at = CASE WHEN ? = 0 AND next_run_at < ? THEN ? ELSE next_run_at END
		 WHERE user_id = ? AND id = ?`,
		paused, now, paused, now, now, userID, id)
	if err != nil {
		return api.Watch{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return api.Watch{}, ErrNotFound
	}
	return s.Watch(ctx, userID, id)
}

// DeleteWatch removes a watch and its inbox items.
func (s *Store) DeleteWatch(ctx context.Context, userID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM watches WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// RequestWatchCheck makes a watch due now unless it ran within minInterval.
func (s *Store) RequestWatchCheck(ctx context.Context, userID, id int64, minInterval time.Duration) (api.Watch, error) {
	var paused bool
	var last sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT paused, last_run_at FROM watches WHERE user_id = ? AND id = ?`, userID, id).Scan(&paused, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Watch{}, ErrNotFound
	}
	if err != nil {
		return api.Watch{}, err
	}
	if paused {
		return api.Watch{}, ErrWatchPaused
	}
	now := s.now().UTC()
	if last.Valid && now.Before(time.Unix(last.Int64, 0).Add(minInterval)) {
		return api.Watch{}, ErrCheckTooSoon
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE watches SET next_run_at = MIN(next_run_at, ?) WHERE user_id = ? AND id = ? AND paused = 0`, now.Unix(), userID, id); err != nil {
		return api.Watch{}, err
	}
	return s.Watch(ctx, userID, id)
}

// HasDueWatches reports whether any unpaused watch is due at now. It lets the
// worker skip all other work (prefs, provider checks) for installations or
// profiles without watches.
func (s *Store) HasDueWatches(ctx context.Context, now time.Time) (bool, error) {
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM watches WHERE paused = 0 AND next_run_at <= ? LIMIT 1`, now.UTC().Unix()).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// DueWatches returns at most limit unpaused due watches, at most perProfile
// per user, oldest due first. In key mode only claimed profiles count (a
// profile awaiting recovery keeps its watches but they do not run). Records
// that can't be decrypted are postponed a day and skipped.
func (s *Store) DueWatches(ctx context.Context, now time.Time, limit, perProfile int) ([]WatchRecord, error) {
	active := ``
	if s.keyring != nil {
		active = ` AND EXISTS (SELECT 1 FROM profiles p WHERE p.user_id = w.user_id AND p.key_verifier IS NOT NULL)`
	} else if s.alertBox == nil {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, ciphertext, state, revision, failures, last_run_at FROM (
		SELECT w.*, ROW_NUMBER() OVER (PARTITION BY w.user_id ORDER BY w.next_run_at, w.id) AS rn
		FROM watches w WHERE w.paused = 0 AND w.next_run_at <= ?`+active+`
	) WHERE rn <= ? ORDER BY next_run_at, id LIMIT ?`, now.UTC().Unix(), perProfile, limit)
	if err != nil {
		return nil, err
	}
	type raw struct {
		rec       WatchRecord
		ct, state string
	}
	var raws []raw
	for rows.Next() {
		var r raw
		var last sql.NullInt64
		if err := rows.Scan(&r.rec.ID, &r.rec.UserID, &r.ct, &r.state, &r.rec.Revision, &r.rec.Failures, &last); err != nil {
			rows.Close()
			return nil, err
		}
		r.rec.LastRunAt = unixPtr(last)
		raws = append(raws, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	codecs := map[int64]alertCodec{}
	out := make([]WatchRecord, 0, len(raws))
	for _, r := range raws {
		c, ok := codecs[r.rec.UserID]
		if !ok {
			c, err = s.alertCodec(ctx, s.db, r.rec.UserID)
			if err != nil {
				return nil, err
			}
			codecs[r.rec.UserID] = c
		}
		r.rec.ProfileID = c.pid
		if err := c.open(kindWatch, r.rec.ID, r.ct, &r.rec.Def); err == nil && r.state != "" {
			err = c.open(kindWatchState, r.rec.ID, r.state, &r.rec.State)
			if err != nil {
				r.rec.Def = WatchDef{}
			}
		}
		if r.rec.Def.Query == "" {
			// Corrupt or undecryptable: never poll garbage, don't spin on it.
			if _, err := s.db.ExecContext(ctx, `UPDATE watches SET status = ?, next_run_at = ? WHERE id = ?`,
				api.WatchStatusFailed, now.Add(24*time.Hour).UTC().Unix(), r.rec.ID); err != nil {
				return nil, err
			}
			continue
		}
		out = append(out, r.rec)
	}
	return out, nil
}

// WatchRunnable rechecks, just before a poll, that rec is still the active
// revision of an unpaused watch whose profile still exists (and, in key mode,
// is claimed). The batch from DueWatches can go stale while earlier watches
// are polled; this keeps a deleted or paused watch's query from being sent.
func (s *Store) WatchRunnable(ctx context.Context, rec WatchRecord) (bool, error) {
	active := ``
	if s.keyring != nil {
		active = ` AND EXISTS (SELECT 1 FROM profiles p WHERE p.user_id = w.user_id AND p.key_verifier IS NOT NULL)`
	}
	var one int
	err := s.db.QueryRowContext(ctx, `SELECT 1 FROM watches w WHERE w.id = ? AND w.user_id = ? AND w.paused = 0 AND w.revision = ?`+active,
		rec.ID, rec.UserID, rec.Revision).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// CommitWatchRun records a run unless the watch was deleted, paused or
// changed while it was in flight (then it reports false and stores nothing).
func (s *Store) CommitWatchRun(ctx context.Context, rec WatchRecord, res WatchRunResult) (bool, error) {
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	c, err := s.alertCodec(ctx, tx, rec.UserID)
	if errors.Is(err, ErrNotFound) {
		return false, nil // profile deleted mid-run
	}
	if err != nil {
		return false, err
	}
	state, err := c.seal(kindWatchState, rec.ID, res.State)
	if err != nil {
		return false, err
	}
	ran := s.now().UTC().Unix()
	var lastRun any // nil keeps last_run_at: nothing was searched
	if !res.RanAt.IsZero() {
		ran = res.RanAt.UTC().Unix()
		lastRun = ran
	}
	upd, err := tx.ExecContext(ctx,
		`UPDATE watches SET state = ?, status = ?, failures = ?, last_run_at = COALESCE(?, last_run_at), next_run_at = ?
		 WHERE id = ? AND user_id = ? AND paused = 0 AND revision = ?`,
		state, res.Status, res.Failures, lastRun, res.NextRunAt.UTC().Unix(), rec.ID, rec.UserID, rec.Revision)
	if err != nil {
		return false, err
	}
	if n, _ := upd.RowsAffected(); n == 0 {
		return false, nil
	}
	for _, item := range res.NewItems {
		ins, err := tx.ExecContext(ctx, `INSERT INTO watch_items (watch_id, user_id, ciphertext, found_at) VALUES (?, ?, '', ?)`, rec.ID, rec.UserID, ran)
		if err != nil {
			return false, err
		}
		id, err := ins.LastInsertId()
		if err != nil {
			return false, err
		}
		ct, err := c.seal(kindWatchItem, id, item)
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE watch_items SET ciphertext = ? WHERE id = ?`, ct, id); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM watch_items WHERE watch_id = ? AND (
			(read_at IS NOT NULL AND read_at < ?) OR
			id NOT IN (SELECT id FROM watch_items WHERE watch_id = ? ORDER BY id DESC LIMIT ?))`,
		rec.ID, ran-int64(WatchReadRetention/time.Second), rec.ID, MaxWatchItems); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// AlertItems returns up to limit inbox items, newest first, optionally for one
// watch and/or unread only, and older than item before when it is non-zero.
func (s *Store) AlertItems(ctx context.Context, userID, watchID int64, unreadOnly bool, before int64, limit int) (api.AlertItemsResponse, error) {
	out := api.AlertItemsResponse{Items: []api.AlertItem{}}
	// One read transaction: the rows and the unread count come from the same
	// snapshot, so a run committing in between can't make them disagree.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	c, err := s.alertCodec(ctx, tx, userID)
	if errors.Is(err, ErrAlertsUnprotected) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	watches, defs, err := s.readWatches(ctx, tx, c, userID)
	if err != nil {
		return out, err
	}
	byID := make(map[int64]WatchDef, len(defs))
	for i, w := range watches {
		byID[w.ID] = defs[i]
	}
	q := `SELECT id, watch_id, ciphertext, found_at, read_at FROM watch_items WHERE user_id = ?`
	args := []any{userID}
	if watchID != 0 {
		q += ` AND watch_id = ?`
		args = append(args, watchID)
	}
	if unreadOnly {
		q += ` AND read_at IS NULL`
	}
	if before > 0 {
		q += ` AND id < ?`
		args = append(args, before)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, wid, found int64
		var ct string
		var read sql.NullInt64
		if err := rows.Scan(&id, &wid, &ct, &found, &read); err != nil {
			return out, err
		}
		var p WatchItemPayload
		if err := c.open(kindWatchItem, id, ct, &p); err != nil {
			return out, err
		}
		if len(out.Items) == limit {
			out.More = true
			break
		}
		def := byID[wid]
		out.Items = append(out.Items, api.AlertItem{
			ID: id, WatchID: wid, Query: def.Query, Vertical: def.Vertical,
			Title: p.Title, URL: p.URL, Host: p.Host, DisplayURL: p.DisplayURL, Snippet: p.Snippet, Published: p.Published,
			FoundAt: time.Unix(found, 0).UTC(), Read: read.Valid,
		})
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM watch_items WHERE user_id = ? AND read_at IS NULL),
		(SELECT COALESCE(MAX(id), 0) FROM watch_items WHERE user_id = ?)`, userID, userID).Scan(&out.Unread, &out.LatestID)
	return out, err
}

// MarkAlertItemsRead marks the given items (or all, optionally of one watch) read.
func (s *Store) MarkAlertItemsRead(ctx context.Context, userID int64, in api.AlertReadInput) error {
	now := s.now().UTC().Unix()
	switch {
	case in.All && in.WatchID != 0:
		_, err := s.db.ExecContext(ctx, `UPDATE watch_items SET read_at = ? WHERE user_id = ? AND watch_id = ? AND read_at IS NULL`, now, userID, in.WatchID)
		return err
	case in.All:
		_, err := s.db.ExecContext(ctx, `UPDATE watch_items SET read_at = ? WHERE user_id = ? AND read_at IS NULL`, now, userID)
		return err
	}
	for _, id := range in.IDs {
		if _, err := s.db.ExecContext(ctx, `UPDATE watch_items SET read_at = ? WHERE user_id = ? AND id = ? AND read_at IS NULL`, now, userID, id); err != nil {
			return err
		}
	}
	return nil
}

// AlertsSummary counts a profile's watches and unread items (no decryption).
func (s *Store) AlertsSummary(ctx context.Context, userID int64) (api.AlertsSummary, error) {
	var out api.AlertsSummary
	if !s.AlertsProtected() {
		return out, nil // as Watches and AlertItems: nothing is readable
	}
	err := s.db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM watches WHERE user_id = ?), (SELECT COUNT(*) FROM watch_items WHERE user_id = ? AND read_at IS NULL)`,
		userID, userID).Scan(&out.Watches, &out.Unread)
	return out, err
}
