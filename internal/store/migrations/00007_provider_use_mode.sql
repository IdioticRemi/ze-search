-- +goose Up
ALTER TABLE provider_instances ADD COLUMN use_mode TEXT NOT NULL DEFAULT 'always';

-- +goose Down
ALTER TABLE provider_instances DROP COLUMN use_mode;
