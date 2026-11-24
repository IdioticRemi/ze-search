-- +goose Up
-- Metadata describing store mode, cryptographic version and one-time bootstrap state.
CREATE TABLE store_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- Non-secret management handles and keyed account-key verifiers for key mode.
-- key_verifier is NULL while a profile is unclaimed or awaiting recovery.
CREATE TABLE profiles (
    user_id      INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    profile_id   TEXT    NOT NULL UNIQUE,
    key_verifier TEXT    UNIQUE,
    created_at   INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at   INTEGER NOT NULL DEFAULT (unixepoch())
);

CREATE TABLE profile_sessions (
    verifier   TEXT    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX idx_profile_sessions_user ON profile_sessions (user_id);

-- One-time expiring claims: owner_claim, invite, recovery.
-- Only the domain-separated keyed verifier is persisted.
CREATE TABLE claims (
    verifier   TEXT    PRIMARY KEY,
    kind       TEXT    NOT NULL,
    user_id    INTEGER REFERENCES users (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX idx_claims_user ON claims (user_id);

-- Installation-wide management authority, independent of all user profiles.
CREATE TABLE management_state (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    key_verifier    TEXT    NOT NULL,
    delivery_sealed TEXT,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);

CREATE TABLE management_sessions (
    verifier   TEXT    PRIMARY KEY,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);

-- Encrypted personal tables (AES-256-GCM per-profile key, no plaintext lookup columns).
CREATE TABLE enc_prefs (
    user_id    INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    ciphertext TEXT    NOT NULL,
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);

CREATE TABLE enc_domain_rules (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    ciphertext TEXT    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX idx_enc_domain_rules_user ON enc_domain_rules (user_id);

CREATE TABLE enc_domain_tags (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    ciphertext TEXT    NOT NULL
);
CREATE INDEX idx_enc_domain_tags_user ON enc_domain_tags (user_id);

CREATE TABLE enc_bangs (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    ciphertext TEXT    NOT NULL
);
CREATE INDEX idx_enc_bangs_user ON enc_bangs (user_id);

CREATE TABLE enc_lenses (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    position   INTEGER NOT NULL DEFAULT 0,
    ciphertext TEXT    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
CREATE INDEX idx_enc_lenses_user ON enc_lenses (user_id);

-- Encrypted installation-owned provider instances (sealed under install subkey).
CREATE TABLE enc_provider_instances (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    type       TEXT    NOT NULL,
    enabled    INTEGER NOT NULL DEFAULT 1,
    position   INTEGER NOT NULL DEFAULT 0,
    ciphertext TEXT    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);

-- +goose Down
DROP TABLE enc_provider_instances;
DROP TABLE enc_lenses;
DROP TABLE enc_bangs;
DROP TABLE enc_domain_tags;
DROP TABLE enc_domain_rules;
DROP TABLE enc_prefs;
DROP TABLE management_sessions;
DROP TABLE management_state;
DROP TABLE claims;
DROP TABLE profile_sessions;
DROP TABLE profiles;
DROP TABLE store_meta;
