ALTER TABLE notification_receivers DROP CONSTRAINT IF EXISTS notification_receivers_transport_check;
ALTER TABLE notification_receivers ADD CONSTRAINT notification_receivers_transport_check
  CHECK (transport IN ('webhook', 'websocket', 'clawbot'));

CREATE TABLE IF NOT EXISTS clawbot_sessions (
  receiver_id text PRIMARY KEY REFERENCES notification_receivers(id) ON DELETE CASCADE,
  base_url text NOT NULL DEFAULT 'https://ilinkai.weixin.qq.com',
  bot_token text NOT NULL DEFAULT '',
  bot_id text NOT NULL DEFAULT '',
  user_id text NOT NULL DEFAULT '',
  context_token text NOT NULL DEFAULT '',
  updates_buf text NOT NULL DEFAULT '',
  last_error text NOT NULL DEFAULT '',
  updated_at timestamptz NOT NULL DEFAULT now()
);
