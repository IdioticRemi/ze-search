-- +goose Up
-- Daily per-instance provider usage counters. No foreign key because key mode
-- stores instances in enc_provider_instances while none mode uses provider_instances.
-- Stores aggregate numeric counters only — never queries, URLs, or results.
CREATE TABLE provider_usage_daily (
    instance_id    INTEGER NOT NULL,
    day            TEXT    NOT NULL,
    requests       INTEGER NOT NULL DEFAULT 0,
    errors         INTEGER NOT NULL DEFAULT 0,
    rate_limited   INTEGER NOT NULL DEFAULT 0,
    auth_errors    INTEGER NOT NULL DEFAULT 0,
    fallback_used  INTEGER NOT NULL DEFAULT 0,
    latency_sum_ms INTEGER NOT NULL DEFAULT 0,
    latency_count  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (instance_id, day)
);

-- +goose Down
DROP TABLE provider_usage_daily;
