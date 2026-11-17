-- A dismissed row records "not this tag" for a domain: it suppresses the same
-- tag from every bundled reputation list for the domain and its subdomains.
-- +goose Up
ALTER TABLE domain_tags ADD COLUMN dismissed INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE domain_tags DROP COLUMN dismissed;
