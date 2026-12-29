CREATE TABLE IF NOT EXISTS ai_providers (
    id text PRIMARY KEY,
    name text NOT NULL,
    base_url text NOT NULL,
    api_key text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE ai_configs ADD COLUMN IF NOT EXISTS provider_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_ai_configs_provider_id ON ai_configs (provider_id);
