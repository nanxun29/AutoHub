CREATE TABLE ai_configs (
    id text PRIMARY KEY,
    name text NOT NULL,
    base_url text NOT NULL,
    api_key text NOT NULL DEFAULT '',
    model text NOT NULL,
    vision boolean NOT NULL DEFAULT true,
    is_default boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now()
);
