CREATE TABLE ai_chat_sessions (
    plugin_id text PRIMARY KEY REFERENCES plugins(id) ON DELETE CASCADE,
    messages jsonb NOT NULL DEFAULT '[]'::jsonb,
    updated_at timestamptz NOT NULL DEFAULT now()
);
