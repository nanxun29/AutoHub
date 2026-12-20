ALTER TABLE runs ADD COLUMN IF NOT EXISTS has_failure_image boolean NOT NULL DEFAULT false;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS notify_receiver_id text NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN IF NOT EXISTS notify_on text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS run_failure_images (
  run_id text PRIMARY KEY REFERENCES runs(id) ON DELETE CASCADE,
  image bytea NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS schedules (
  id text PRIMARY KEY,
  name text NOT NULL UNIQUE,
  enabled boolean NOT NULL DEFAULT true,
  device_ids jsonb NOT NULL DEFAULT '[]',
  plugin_id text NOT NULL DEFAULT '',
  action_id text NOT NULL DEFAULT '',
  task_name text NOT NULL DEFAULT '',
  count int NOT NULL DEFAULT 1,
  time_of_day text NOT NULL DEFAULT '08:00',
  weekdays jsonb NOT NULL DEFAULT '[0,1,2,3,4,5,6]',
  jitter_minutes int NOT NULL DEFAULT 0,
  retry_limit int NOT NULL DEFAULT 0,
  notify_receiver_id text NOT NULL DEFAULT '',
  notify_on text NOT NULL DEFAULT 'failed',
  next_run_at timestamptz,
  last_run_at timestamptz,
  last_status text NOT NULL DEFAULT '',
  last_error text NOT NULL DEFAULT '',
  updated_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE schedules ADD COLUMN IF NOT EXISTS time_zone text NOT NULL DEFAULT '';
