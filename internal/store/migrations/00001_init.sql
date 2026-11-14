-- +goose Up
CREATE TABLE users (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch())
);
-- Single-owner for now; every per-user table already references users(id).
INSERT INTO users (id, name) VALUES (1, 'owner');

CREATE TABLE provider_instances (
    id         INTEGER PRIMARY KEY,
    type       TEXT    NOT NULL,
    name       TEXT    NOT NULL UNIQUE,
    -- Non-secret JSON config, validated by the provider type.
    config     TEXT    NOT NULL DEFAULT '{}',
    -- Secret JSON config (API keys...). Write-only through the API.
    secrets    TEXT    NOT NULL DEFAULT '{}',
    enabled    INTEGER NOT NULL DEFAULT 1,
    position   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);

CREATE TABLE prefs (
    user_id INTEGER PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    data    TEXT    NOT NULL
);

CREATE TABLE domain_rules (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    domain     TEXT    NOT NULL,
    action     TEXT    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (user_id, domain)
);

CREATE TABLE bangs (
    id      INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    trigger TEXT    NOT NULL,
    name    TEXT    NOT NULL,
    url     TEXT    NOT NULL,
    UNIQUE (user_id, trigger)
);

-- Favicon cache. data IS NULL records a failed lookup (negative cache).
CREATE TABLE favicons (
    host         TEXT PRIMARY KEY,
    content_type TEXT,
    data         BLOB,
    fetched_at   INTEGER NOT NULL
);

-- +goose Down
DROP TABLE favicons;
DROP TABLE bangs;
DROP TABLE domain_rules;
DROP TABLE prefs;
DROP TABLE provider_instances;
DROP TABLE users;
