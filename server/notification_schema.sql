CREATE TABLE IF NOT EXISTS notification_receivers (
  id text PRIMARY KEY, name text NOT NULL UNIQUE, transport text NOT NULL CHECK (transport IN ('webhook', 'websocket')),
  url text NOT NULL DEFAULT '', credential text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now()
);