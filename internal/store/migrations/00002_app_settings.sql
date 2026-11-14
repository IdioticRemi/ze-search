-- +goose Up
-- Instance-wide settings stored as JSON documents by key (e.g. "ai").
-- Secret fields inside values are sealed with internal/secrets.
CREATE TABLE app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT    NOT NULL,
    updated_at INTEGER NOT NULL DEFAULT (unixepoch())
);

-- +goose Down
DROP TABLE app_settings;
