CREATE TABLE workflow_drafts (
  plugin_id text PRIMARY KEY REFERENCES plugins(id) ON DELETE CASCADE,
  graph jsonb NOT NULL,
  revision bigint NOT NULL CHECK (revision > 0)
);
CREATE TABLE workflow_images (
  plugin_id text NOT NULL REFERENCES workflow_drafts(plugin_id) ON DELETE CASCADE,
  name text NOT NULL,
  content bytea NOT NULL,
  width int NOT NULL,
  height int NOT NULL,
  PRIMARY KEY (plugin_id, name)
);
