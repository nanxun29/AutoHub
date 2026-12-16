ALTER TABLE schedules ADD COLUMN IF NOT EXISTS vars jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE runs ADD COLUMN IF NOT EXISTS schedule_id text NOT NULL DEFAULT '';
ALTER TABLE runs ADD COLUMN IF NOT EXISTS retry_attempt integer NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN IF NOT EXISTS offline_alerted boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS alert_settings (
    id text PRIMARY KEY,
    enabled boolean NOT NULL DEFAULT false,
    receiver_id text NOT NULL DEFAULT '',
    offline_minutes integer NOT NULL DEFAULT 3,
    notify_recovery boolean NOT NULL DEFAULT true,
    updated_at timestamptz NOT NULL DEFAULT now()
);
