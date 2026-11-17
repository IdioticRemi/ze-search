-- A dismissal records "not this tag" for a domain: it suppresses the same tag
-- from every bundled reputation list for the domain and its subdomains. It
-- lives in its own table so a binary from before lists, which reads every
-- domain_tags row as an owner tag, can't turn "not trusted" into "trusted".
-- +goose Up
CREATE TABLE domain_tag_dismissals (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    domain     TEXT    NOT NULL,
    tag        TEXT    NOT NULL,
    created_at INTEGER NOT NULL DEFAULT (unixepoch()),
    UNIQUE (user_id, domain, tag)
);

-- +goose Down
DROP TABLE domain_tag_dismissals;
