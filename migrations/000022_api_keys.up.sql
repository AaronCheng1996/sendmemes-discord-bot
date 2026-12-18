-- api_keys holds one credential per external client, each limited to the
-- scopes it needs (entity.APIScopes). Only a hash of the secret is stored; the
-- secret is shown once, when the key is made. The single ingest key in
-- app_settings keeps working beside these.
CREATE TABLE IF NOT EXISTS api_keys (
    id           bigserial   PRIMARY KEY,
    name         text        NOT NULL,
    prefix       text        NOT NULL,
    key_hash     text        NOT NULL UNIQUE,
    scopes       text[]      NOT NULL DEFAULT '{}',
    created_by   text        NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT NOW(),
    last_used_at timestamptz,
    revoked_at   timestamptz
);
