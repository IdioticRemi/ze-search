-- +goose Up
-- Saved library. `data` holds the item or collection as JSON in ZE_AUTH=none
-- and as AES-256-GCM ciphertext under the profile key in ZE_AUTH=key, so key
-- mode keeps no plaintext lookup columns (addresses, titles, names, tags).
CREATE TABLE saved_items (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    data       TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX idx_saved_items_user ON saved_items (user_id);

CREATE TABLE saved_collections (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    data       TEXT    NOT NULL,
    position   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_saved_collections_user ON saved_collections (user_id);

-- Many-to-many membership. Deleting a collection keeps its items.
CREATE TABLE saved_memberships (
    item_id       INTEGER NOT NULL REFERENCES saved_items (id) ON DELETE CASCADE,
    collection_id INTEGER NOT NULL REFERENCES saved_collections (id) ON DELETE CASCADE,
    PRIMARY KEY (item_id, collection_id)
);
CREATE INDEX idx_saved_memberships_collection ON saved_memberships (collection_id);

-- +goose Down
DROP TABLE saved_memberships;
DROP TABLE saved_collections;
DROP TABLE saved_items;
