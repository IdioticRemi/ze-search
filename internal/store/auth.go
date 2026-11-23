package store

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"time"

	"github.com/IdioticRemi/ze-search/internal/api"
	"github.com/IdioticRemi/ze-search/internal/secrets"
)

const (
	// ProfileSessionTTL is the fixed profile session lifetime in v1.
	ProfileSessionTTL = 30 * 24 * time.Hour
	// ManagementSessionTTL is the fixed management session lifetime (no sliding).
	ManagementSessionTTL = 15 * time.Minute
	// OwnerClaimTTL is the lifetime of the one-time bootstrap owner claim link.
	OwnerClaimTTL = 15 * time.Minute
	// InviteClaimTTL is the lifetime of a CLI-generated member invitation.
	InviteClaimTTL = 24 * time.Hour
	// RecoveryClaimTTL is the lifetime of a CLI-generated profile recovery link.
	RecoveryClaimTTL = 15 * time.Minute
)

var (
	ErrInvalidCredential         = errors.New("invalid credential")
	ErrClaimInvalid              = errors.New("claim is invalid, expired or already used")
	ErrManagementAlreadyPickedUp = errors.New("management key has already been picked up; run `management rotate-key` to issue a new key")
	ErrDuplicateProvider         = errors.New("a provider with this name already exists")
)

// ProfileSummary is the non-secret CLI view of a profile.
type ProfileSummary struct {
	ProfileID string
	CreatedAt time.Time
	Claimed   bool
}

// ProfileSession is a validated active profile session.
type ProfileSession struct {
	UserID    int64
	ProfileID string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// ManagementSession is a validated active management session.
type ManagementSession struct {
	CreatedAt time.Time
	ExpiresAt time.Time
}

// ClaimPreview describes a valid, unconsumed claim without redeeming it.
type ClaimPreview struct {
	Kind      string
	ProfileID string // empty for invite
	ExpiresAt time.Time
}

// RedeemResult is returned once when a claim or invite is atomically redeemed.
type RedeemResult struct {
	UserID           int64
	ProfileID        string
	AccountKey       string
	SessionToken     string
	SessionExpiresAt time.Time
}

// NewMemberPrefs returns neutral defaults for newly invited profiles (and fresh
// key-mode installs): no inherited owner settings, and optional outbound
// features stay off until the member explicitly enables them.
func NewMemberPrefs() api.Prefs {
	p := DefaultPrefs()
	p.Suggestions = false
	p.AIOnQuestion = false
	p.PlacesInWeb = false
	p.CurrencyRates = false
	p.HomeArea = nil
	p.TagLists = []string{}
	p.ArticlePaywallCheck = api.ArticlePaywallCheckOff
	return p
}

// ListProfiles returns non-secret management handles for all profiles.
func (s *Store) ListProfiles(ctx context.Context) ([]ProfileSummary, error) {
	if s.keyring == nil {
		return nil, ErrKeyModeUninitialized
	}
	rows, err := s.db.QueryContext(ctx, `SELECT profile_id, key_verifier IS NOT NULL, created_at FROM profiles ORDER BY created_at, user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProfileSummary
	for rows.Next() {
		var p ProfileSummary
		var created int64
		if err := rows.Scan(&p.ProfileID, &p.Claimed, &created); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// ProfileIDForUser returns the non-secret profile handle for userID.
func (s *Store) ProfileIDForUser(ctx context.Context, userID int64) (string, error) {
	if s.keyring == nil {
		return "", nil
	}
	return queryProfileID(ctx, s.db, userID)
}

// AuthenticateProfileKey verifies a permanent profile account key and returns
// its internal userID and non-secret profileID.
func (s *Store) AuthenticateProfileKey(ctx context.Context, rawKey string) (int64, string, error) {
	if s.keyring == nil || !secrets.ValidBearerKey(rawKey) {
		return 0, "", ErrInvalidCredential
	}
	verifier := s.keyring.ProfileKeyVerifier(rawKey)
	var userID int64
	var profileID string
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, profile_id FROM profiles WHERE key_verifier = ?`, verifier).
		Scan(&userID, &profileID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrInvalidCredential
	}
	if err != nil {
		return 0, "", err
	}
	return userID, profileID, nil
}

// CreateProfileSession issues a random opaque 30-day session for userID.
func (s *Store) CreateProfileSession(ctx context.Context, userID int64) (string, time.Time, error) {
	if s.keyring == nil {
		return "", time.Time{}, ErrKeyModeUninitialized
	}
	token, err := secrets.GenerateBearerKey()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now().UTC()
	expires := now.Add(ProfileSessionTTL)
	verifier := s.keyring.ProfileSessionVerifier(token)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO profile_sessions (verifier, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		verifier, userID, now.Unix(), expires.Unix()); err != nil {
		return "", time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// ValidateProfileSession verifies an opaque profile session cookie value.
func (s *Store) ValidateProfileSession(ctx context.Context, rawToken string) (ProfileSession, error) {
	if s.keyring == nil || !secrets.ValidBearerKey(rawToken) {
		return ProfileSession{}, ErrInvalidCredential
	}
	verifier := s.keyring.ProfileSessionVerifier(rawToken)
	var sess ProfileSession
	var created, expires int64
	err := s.db.QueryRowContext(ctx, `
		SELECT s.user_id, p.profile_id, s.created_at, s.expires_at
		FROM profile_sessions s
		JOIN profiles p ON p.user_id = s.user_id
		WHERE s.verifier = ?`, verifier).
		Scan(&sess.UserID, &sess.ProfileID, &created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ProfileSession{}, ErrInvalidCredential
	}
	if err != nil {
		return ProfileSession{}, err
	}
	sess.CreatedAt = time.Unix(created, 0).UTC()
	sess.ExpiresAt = time.Unix(expires, 0).UTC()
	if !s.now().UTC().Before(sess.ExpiresAt) {
		// Opportunistically clean up expired session.
		_, _ = s.db.ExecContext(ctx, `DELETE FROM profile_sessions WHERE verifier = ?`, verifier)
		return ProfileSession{}, ErrInvalidCredential
	}
	return sess, nil
}

// RevokeProfileSession revokes a single profile session token (logout).
func (s *Store) RevokeProfileSession(ctx context.Context, rawToken string) error {
	if s.keyring == nil || !secrets.ValidBearerKey(rawToken) {
		return nil
	}
	verifier := s.keyring.ProfileSessionVerifier(rawToken)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM profile_sessions WHERE verifier = ?`, verifier); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RotateProfileKey atomically replaces a profile's permanent account key and
// revokes all sessions, pending claims and the old key for that profile.
// Encrypted settings remain decryptable because they are bound to profile_id.
func (s *Store) RotateProfileKey(ctx context.Context, userID int64) (newKey, profileID string, err error) {
	if s.keyring == nil {
		return "", "", ErrKeyModeUninitialized
	}
	newKey, err = secrets.GenerateBearerKey()
	if err != nil {
		return "", "", err
	}
	newVerifier := s.keyring.ProfileKeyVerifier(newKey)
	now := s.now().UTC().Unix()

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()

	profileID, err = queryProfileID(ctx, tx, userID)
	if err != nil {
		return "", "", err
	}
	res, err := tx.ExecContext(ctx, `UPDATE profiles SET key_verifier = ?, updated_at = ? WHERE user_id = ?`, newVerifier, now, userID)
	if err != nil {
		return "", "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", "", ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM profile_sessions WHERE user_id = ?`, userID); err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE user_id = ?`, userID); err != nil {
		return "", "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", "", err
	}
	return newKey, profileID, nil
}

// DeleteProfile permanently removes a profile, its encrypted settings, verifier,
// claims and sessions. Installation management state is completely unaffected.
func (s *Store) DeleteProfile(ctx context.Context, userID int64) error {
	if s.keyring == nil {
		return ErrKeyModeUninitialized
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// ---- claims: owner bootstrap, member invitations, profile recovery ----

// CreateInvite creates a 24-hour, single-use invitation for a new member.
func (s *Store) CreateInvite(ctx context.Context) (string, time.Time, error) {
	if s.keyring == nil {
		return "", time.Time{}, ErrKeyModeUninitialized
	}
	token, err := secrets.GenerateBearerKey()
	if err != nil {
		return "", time.Time{}, err
	}
	verifier, err := s.keyring.ClaimVerifier(secrets.ClaimKindInvite, token)
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now().UTC()
	expires := now.Add(InviteClaimTTL)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO claims (verifier, kind, user_id, created_at, expires_at) VALUES (?, ?, NULL, ?, ?)`,
		verifier, secrets.ClaimKindInvite, now.Unix(), expires.Unix()); err != nil {
		return "", time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// RecoverProfile immediately revokes the profile's existing account key,
// all active sessions and any pending claims, and creates a 15-minute one-use
// recovery claim for the same encrypted profile.
func (s *Store) RecoverProfile(ctx context.Context, profileID string) (string, time.Time, error) {
	if s.keyring == nil {
		return "", time.Time{}, ErrKeyModeUninitialized
	}
	if !secrets.ValidProfileID(profileID) {
		return "", time.Time{}, ErrNotFound
	}
	token, err := secrets.GenerateBearerKey()
	if err != nil {
		return "", time.Time{}, err
	}
	verifier, err := s.keyring.ClaimVerifier(secrets.ClaimKindRecovery, token)
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now().UTC()
	expires := now.Add(RecoveryClaimTTL)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()

	var userID int64
	err = tx.QueryRowContext(ctx, `SELECT user_id FROM profiles WHERE profile_id = ?`, profileID).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, ErrNotFound
	}
	if err != nil {
		return "", time.Time{}, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE profiles SET key_verifier = NULL, updated_at = ? WHERE user_id = ?`, now.Unix(), userID); err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM profile_sessions WHERE user_id = ?`, userID); err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE user_id = ?`, userID); err != nil {
		return "", time.Time{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO claims (verifier, kind, user_id, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		verifier, secrets.ClaimKindRecovery, userID, now.Unix(), expires.Unix()); err != nil {
		return "", time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// PreviewClaim checks that a claim token is valid and unexpired without
// consuming it.
func (s *Store) PreviewClaim(ctx context.Context, kind, rawToken string) (ClaimPreview, error) {
	if s.keyring == nil || !secrets.ValidBearerKey(rawToken) {
		return ClaimPreview{}, ErrClaimInvalid
	}
	verifier, err := s.keyring.ClaimVerifier(kind, rawToken)
	if err != nil {
		return ClaimPreview{}, ErrClaimInvalid
	}
	var userID sql.NullInt64
	var expires int64
	err = s.db.QueryRowContext(ctx,
		`SELECT user_id, expires_at FROM claims WHERE verifier = ? AND kind = ?`, verifier, kind).
		Scan(&userID, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ClaimPreview{}, ErrClaimInvalid
	}
	if err != nil {
		return ClaimPreview{}, err
	}
	expTime := time.Unix(expires, 0).UTC()
	if !s.now().UTC().Before(expTime) {
		return ClaimPreview{}, ErrClaimInvalid
	}
	out := ClaimPreview{Kind: kind, ExpiresAt: expTime}
	if userID.Valid {
		pid, err := queryProfileID(ctx, s.db, userID.Int64)
		if err != nil {
			return ClaimPreview{}, ErrClaimInvalid
		}
		out.ProfileID = pid
	}
	return out, nil
}

// RedeemClaim atomically consumes a single-use claim/invite/recovery token,
// issues a fresh permanent account key and 30-day session, and (for invites)
// creates a new profile with neutral defaults.
func (s *Store) RedeemClaim(ctx context.Context, kind, rawToken string) (RedeemResult, error) {
	if s.keyring == nil || !secrets.ValidBearerKey(rawToken) {
		return RedeemResult{}, ErrClaimInvalid
	}
	verifier, err := s.keyring.ClaimVerifier(kind, rawToken)
	if err != nil {
		return RedeemResult{}, ErrClaimInvalid
	}
	accountKey, err := secrets.GenerateBearerKey()
	if err != nil {
		return RedeemResult{}, err
	}
	sessionToken, err := secrets.GenerateBearerKey()
	if err != nil {
		return RedeemResult{}, err
	}
	var newProfileID string
	if kind == secrets.ClaimKindInvite {
		newProfileID, err = secrets.GenerateProfileID()
		if err != nil {
			return RedeemResult{}, err
		}
	}

	now := s.now().UTC()
	nowUnix := now.Unix()
	sessionExpires := now.Add(ProfileSessionTTL)
	keyVerifier := s.keyring.ProfileKeyVerifier(accountKey)
	sessionVerifier := s.keyring.ProfileSessionVerifier(sessionToken)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return RedeemResult{}, err
	}
	defer tx.Rollback()

	var claimUserID sql.NullInt64
	var claimExpires int64
	err = tx.QueryRowContext(ctx,
		`SELECT user_id, expires_at FROM claims WHERE verifier = ? AND kind = ?`, verifier, kind).
		Scan(&claimUserID, &claimExpires)
	if errors.Is(err, sql.ErrNoRows) {
		return RedeemResult{}, ErrClaimInvalid
	}
	if err != nil {
		return RedeemResult{}, err
	}
	if nowUnix >= claimExpires {
		_, _ = tx.ExecContext(ctx, `DELETE FROM claims WHERE verifier = ?`, verifier)
		_ = tx.Commit(ctx)
		return RedeemResult{}, ErrClaimInvalid
	}

	// Atomically consume the single-use claim.
	res, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE verifier = ? AND kind = ? AND expires_at > ?`, verifier, kind, nowUnix)
	if err != nil {
		return RedeemResult{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return RedeemResult{}, ErrClaimInvalid
	}

	var userID int64
	var profileID string
	switch kind {
	case secrets.ClaimKindInvite:
		if claimUserID.Valid {
			return RedeemResult{}, ErrClaimInvalid
		}
		ins, err := tx.ExecContext(ctx, `INSERT INTO users (name, created_at) VALUES ('profile', ?)`, nowUnix)
		if err != nil {
			return RedeemResult{}, err
		}
		userID, err = ins.LastInsertId()
		if err != nil {
			return RedeemResult{}, err
		}
		profileID = newProfileID
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO profiles (user_id, profile_id, key_verifier, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			userID, profileID, keyVerifier, nowUnix, nowUnix); err != nil {
			return RedeemResult{}, err
		}
		if err := writeEncryptedPrefsTx(ctx, tx, s.keyring, userID, profileID, NewMemberPrefs()); err != nil {
			return RedeemResult{}, err
		}
	case secrets.ClaimKindOwner, secrets.ClaimKindRecovery:
		if !claimUserID.Valid {
			return RedeemResult{}, ErrClaimInvalid
		}
		userID = claimUserID.Int64
		profileID, err = queryProfileID(ctx, tx, userID)
		if err != nil {
			return RedeemResult{}, ErrClaimInvalid
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE profiles SET key_verifier = ?, updated_at = ? WHERE user_id = ?`,
			keyVerifier, nowUnix, userID); err != nil {
			return RedeemResult{}, err
		}
		// Ensure no stale sessions or other claims remain for this profile.
		if _, err := tx.ExecContext(ctx, `DELETE FROM profile_sessions WHERE user_id = ?`, userID); err != nil {
			return RedeemResult{}, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE user_id = ?`, userID); err != nil {
			return RedeemResult{}, err
		}
	default:
		return RedeemResult{}, ErrClaimInvalid
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO profile_sessions (verifier, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		sessionVerifier, userID, nowUnix, sessionExpires.Unix()); err != nil {
		return RedeemResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return RedeemResult{}, err
	}
	return RedeemResult{
		UserID:           userID,
		ProfileID:        profileID,
		AccountKey:       accountKey,
		SessionToken:     sessionToken,
		SessionExpiresAt: sessionExpires,
	}, nil
}

// ---- installation management authority ----

// TakeManagementKey atomically consumes the pending delivery copy of the
// install-generated management key and returns it once.
func (s *Store) TakeManagementKey(ctx context.Context) (string, error) {
	if s.keyring == nil {
		return "", ErrKeyModeUninitialized
	}
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var delivery sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT delivery_sealed FROM management_state WHERE id = 1`).Scan(&delivery)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrKeyModeUninitialized
	}
	if err != nil {
		return "", err
	}
	if !delivery.Valid || delivery.String == "" {
		return "", ErrManagementAlreadyPickedUp
	}
	rawKey, err := s.keyring.OpenManagementDelivery(delivery.String)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE management_state SET delivery_sealed = NULL, updated_at = ? WHERE id = 1`, s.now().UTC().Unix()); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return rawKey, nil
}

// RotateManagementKey atomically replaces the installation management key,
// discards any pending delivery copy, and revokes every management session.
// Profiles, profile sessions, encrypted settings and provider config are untouched.
func (s *Store) RotateManagementKey(ctx context.Context) (string, error) {
	if s.keyring == nil {
		return "", ErrKeyModeUninitialized
	}
	newKey, err := secrets.GenerateBearerKey()
	if err != nil {
		return "", err
	}
	newVerifier := s.keyring.ManagementKeyVerifier(newKey)
	now := s.now().UTC().Unix()

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx,
		`UPDATE management_state SET key_verifier = ?, delivery_sealed = NULL, updated_at = ? WHERE id = 1`,
		newVerifier, now)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrKeyModeUninitialized
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM management_sessions`); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	return newKey, nil
}

// AuthenticateManagementKey checks rawKey against management_state.key_verifier.
func (s *Store) AuthenticateManagementKey(ctx context.Context, rawKey string) error {
	if s.keyring == nil || !secrets.ValidBearerKey(rawKey) {
		return ErrInvalidCredential
	}
	var stored string
	err := s.db.QueryRowContext(ctx, `SELECT key_verifier FROM management_state WHERE id = 1`).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidCredential
	}
	if err != nil {
		return err
	}
	want := s.keyring.ManagementKeyVerifier(rawKey)
	if subtle.ConstantTimeCompare([]byte(stored), []byte(want)) != 1 {
		return ErrInvalidCredential
	}
	return nil
}

// CreateManagementSession issues a fixed 15-minute opaque management session.
func (s *Store) CreateManagementSession(ctx context.Context) (string, time.Time, error) {
	if s.keyring == nil {
		return "", time.Time{}, ErrKeyModeUninitialized
	}
	token, err := secrets.GenerateBearerKey()
	if err != nil {
		return "", time.Time{}, err
	}
	now := s.now().UTC()
	expires := now.Add(ManagementSessionTTL)
	verifier := s.keyring.ManagementSessionVerifier(token)

	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO management_sessions (verifier, created_at, expires_at) VALUES (?, ?, ?)`,
		verifier, now.Unix(), expires.Unix()); err != nil {
		return "", time.Time{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// ValidateManagementSession checks an opaque management session cookie value.
// Fixed expiry; never extends.
func (s *Store) ValidateManagementSession(ctx context.Context, rawToken string) (ManagementSession, error) {
	if s.keyring == nil || !secrets.ValidBearerKey(rawToken) {
		return ManagementSession{}, ErrInvalidCredential
	}
	verifier := s.keyring.ManagementSessionVerifier(rawToken)
	var created, expires int64
	err := s.db.QueryRowContext(ctx,
		`SELECT created_at, expires_at FROM management_sessions WHERE verifier = ?`, verifier).
		Scan(&created, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return ManagementSession{}, ErrInvalidCredential
	}
	if err != nil {
		return ManagementSession{}, err
	}
	sess := ManagementSession{
		CreatedAt: time.Unix(created, 0).UTC(),
		ExpiresAt: time.Unix(expires, 0).UTC(),
	}
	if !s.now().UTC().Before(sess.ExpiresAt) {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM management_sessions WHERE verifier = ?`, verifier)
		return ManagementSession{}, ErrInvalidCredential
	}
	return sess, nil
}

// RevokeManagementSession revokes only the given management session.
func (s *Store) RevokeManagementSession(ctx context.Context, rawToken string) error {
	if s.keyring == nil || !secrets.ValidBearerKey(rawToken) {
		return nil
	}
	verifier := s.keyring.ManagementSessionVerifier(rawToken)
	tx, err := s.beginImmediate(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM management_sessions WHERE verifier = ?`, verifier); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
