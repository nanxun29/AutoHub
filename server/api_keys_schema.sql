CREATE TABLE IF NOT EXISTS api_keys (
    id text PRIMARY KEY,
    name text NOT NULL,
    token_hash text NOT NULL UNIQUE,
    token_hint text NOT NULL DEFAULT '',
    scopes jsonb NOT NULL DEFAULT '["read"]'::jsonb,
    enabled boolean NOT NULL DEFAULT true,
    expires_at timestamptz,
    call_count bigint NOT NULL DEFAULT 0,
    last_used_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
