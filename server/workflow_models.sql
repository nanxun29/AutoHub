CREATE TABLE workflow_models (
  plugin_id text NOT NULL REFERENCES workflow_drafts(plugin_id) ON DELETE CASCADE,
  kind text NOT NULL CHECK (kind IN ('classify', 'detect')),
  name text NOT NULL,
  content bytea NOT NULL,
  size bigint NOT NULL CHECK (size > 0),
  PRIMARY KEY (plugin_id, kind, name)
);
