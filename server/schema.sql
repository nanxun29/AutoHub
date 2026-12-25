CREATE TABLE IF NOT EXISTS devices (
  id text PRIMARY KEY, name text NOT NULL, token_hash text NOT NULL UNIQUE,
  last_seen timestamptz NOT NULL DEFAULT now(), revoked boolean NOT NULL DEFAULT false,
  installed jsonb NOT NULL DEFAULT '{}'
);
CREATE TABLE IF NOT EXISTS pairing_codes (
  hash text PRIMARY KEY, expires_at timestamptz NOT NULL,
  target_device_id text NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS plugins (
  id text PRIMARY KEY, draft jsonb NOT NULL, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS versions (
  plugin_id text NOT NULL REFERENCES plugins(id), version text NOT NULL,
  manifest jsonb NOT NULL, archive bytea NOT NULL, signature text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (plugin_id, version)
);
CREATE TABLE IF NOT EXISTS tasks (
  id text PRIMARY KEY, device_id text NOT NULL REFERENCES devices(id),
  plugin_id text NOT NULL REFERENCES plugins(id), action_id text NOT NULL,
  name text NOT NULL, configuration jsonb NOT NULL, position bigserial NOT NULL UNIQUE
);
CREATE TABLE IF NOT EXISTS runs (
  id text PRIMARY KEY, device_id text NOT NULL REFERENCES devices(id), source text NOT NULL,
  items jsonb NOT NULL, status text NOT NULL, current_item int NOT NULL DEFAULT 0,
  progress int NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS active_remote_device_run ON runs(device_id)
  WHERE source = 'web' AND status IN ('queued', 'running', 'stopping');
CREATE TABLE IF NOT EXISTS run_events (
  stream_id bigserial UNIQUE NOT NULL, device_id text NOT NULL REFERENCES devices(id),
  run_id text NOT NULL REFERENCES runs(id), sequence int NOT NULL,
  status text NOT NULL, current_item int NOT NULL,
  progress int NOT NULL CHECK (progress BETWEEN 0 AND 100), message text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (run_id, sequence)
);
CREATE TABLE IF NOT EXISTS commands (
  id text PRIMARY KEY, device_id text NOT NULL REFERENCES devices(id),
  kind text NOT NULL, payload jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  acknowledged_at timestamptz
);
