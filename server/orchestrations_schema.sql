CREATE TABLE IF NOT EXISTS shared_vars (
  namespace text NOT NULL DEFAULT 'default',
  var_key text NOT NULL,
  value text NOT NULL DEFAULT '',
  updated_by text NOT NULL DEFAULT '',
  expires_at timestamptz NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (namespace, var_key)
);
CREATE INDEX IF NOT EXISTS shared_vars_expires_idx ON shared_vars(expires_at);

CREATE TABLE IF NOT EXISTS orchestrations (
  id text PRIMARY KEY,
  name text NOT NULL,
  description text NOT NULL DEFAULT '',
  stages jsonb NOT NULL DEFAULT '[]'::jsonb,
  notify_receiver_id text NOT NULL DEFAULT '',
  notify_on text NOT NULL DEFAULT '',
  updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS orchestration_runs (
  id text PRIMARY KEY,
  orchestration_id text NOT NULL,
  orchestration_name text NOT NULL DEFAULT '',
  source text NOT NULL DEFAULT 'web',
  status text NOT NULL DEFAULT 'running',
  current_stage integer NOT NULL DEFAULT 0,
  total_stages integer NOT NULL DEFAULT 0,
  stages jsonb NOT NULL DEFAULT '[]'::jsonb,
  step_states jsonb NOT NULL DEFAULT '{}'::jsonb,
  initial_vars jsonb NOT NULL DEFAULT '{}'::jsonb,
  error text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS orchestration_runs_created_idx ON orchestration_runs(created_at DESC);
CREATE INDEX IF NOT EXISTS orchestration_runs_orch_idx ON orchestration_runs(orchestration_id, created_at DESC);

ALTER TABLE runs ADD COLUMN IF NOT EXISTS outputs jsonb;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS orchestration_run_id text NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN IF NOT EXISTS orchestration_id text NOT NULL DEFAULT '';
ALTER TABLE webhooks ADD COLUMN IF NOT EXISTS orchestration_id text NOT NULL DEFAULT '';
