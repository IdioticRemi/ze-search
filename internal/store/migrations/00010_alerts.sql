-- +goose Up
-- Explicit, profile-owned search watches (alerts). Independent of any query
-- history: a row exists only because the user created it. The query, the
-- vertical, the dedup state and every found link are sealed (profile key in
-- key mode, ZE_SECRET_KEY in none mode); plaintext columns hold scheduling
-- metadata only. 00009 is reserved for the saved library.
CREATE TABLE watches (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    ciphertext  TEXT    NOT NULL,
    state       TEXT    NOT NULL DEFAULT '',
    paused      INTEGER NOT NULL DEFAULT 0,
    revision    INTEGER NOT NULL DEFAULT 0,
    status      TEXT    NOT NULL DEFAULT 'pending',
    failures    INTEGER NOT NULL DEFAULT 0,
    next_run_at INTEGER NOT NULL,
    last_run_at INTEGER,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE INDEX idx_watches_user ON watches (user_id);
CREATE INDEX idx_watches_due ON watches (paused, next_run_at);

CREATE TABLE watch_items (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    watch_id   INTEGER NOT NULL REFERENCES watches (id) ON DELETE CASCADE,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    ciphertext TEXT    NOT NULL,
    found_at   INTEGER NOT NULL,
    read_at    INTEGER
);
CREATE INDEX idx_watch_items_user ON watch_items (user_id, read_at);
CREATE INDEX idx_watch_items_watch ON watch_items (watch_id, found_at);

-- +goose Down
DROP TABLE watch_items;
DROP TABLE watches;
