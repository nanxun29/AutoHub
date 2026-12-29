package main

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const workflowHistorySchema = `
CREATE TABLE IF NOT EXISTS workflow_history(
 plugin_id text NOT NULL REFERENCES workflow_drafts(plugin_id) ON DELETE CASCADE,
 revision bigint NOT NULL, assets_changed boolean NOT NULL, graph jsonb NOT NULL, archived_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(plugin_id,revision)
);
CREATE TABLE IF NOT EXISTS workflow_blobs(
 digest bytea PRIMARY KEY, content bytea NOT NULL
);
CREATE TABLE IF NOT EXISTS workflow_history_assets(
 plugin_id text NOT NULL,revision bigint NOT NULL,kind text NOT NULL,name text NOT NULL,
 width int NOT NULL,height int NOT NULL,digest bytea NOT NULL REFERENCES workflow_blobs(digest),
 PRIMARY KEY(plugin_id,revision,kind,name),
 FOREIGN KEY(plugin_id,revision) REFERENCES workflow_history(plugin_id,revision) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS history_digest ON workflow_history_assets(digest);
`

// Do not race a save between reusing an existing digest and inserting its reference.
func collectHistoryBlobs(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var locked bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock(760321)").Scan(&locked).Error; err != nil || !locked {
			return err
		}
		return tx.Exec("DELETE FROM workflow_blobs b WHERE NOT EXISTS (SELECT 1 FROM workflow_history_assets a WHERE a.digest=b.digest)").Error
	})
}

// Caller holds the plugin row lock. Graph-only saves can reuse the preceding
// reference list if the asset set did not change since that snapshot.
func archiveDraft(tx *gorm.DB, draft WorkflowDraft, assetsChanged bool) error {
	if draft.Revision < 1 {
		return nil
	}
	if err := tx.Exec("SELECT pg_advisory_xact_lock_shared(760321)").Error; err != nil {
		return err
	}
	op := tx.Exec("INSERT INTO workflow_history(plugin_id,revision,graph,assets_changed) SELECT plugin_id,revision,graph,? FROM workflow_drafts WHERE plugin_id=? AND revision=? ON CONFLICT DO NOTHING", assetsChanged, draft.PluginID, draft.Revision)
	if op.Error != nil || op.RowsAffected == 0 {
		return op.Error
	}
	var reusable bool
	if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM workflow_history WHERE plugin_id=? AND revision=? AND NOT assets_changed)", draft.PluginID, draft.Revision-1).Scan(&reusable).Error; err != nil {
		return err
	}
	if reusable {
		return tx.Exec("INSERT INTO workflow_history_assets SELECT plugin_id,?,kind,name,width,height,digest FROM workflow_history_assets WHERE plugin_id=? AND revision=?", draft.Revision, draft.PluginID, draft.Revision-1).Error
	}
	return tx.Exec(`WITH assets AS MATERIALIZED (
  SELECT 'png' AS kind,name,width,height,sha256(content) AS digest,content FROM workflow_images WHERE plugin_id=?
  UNION ALL
  SELECT kind,name,0,0,sha256(content),content FROM workflow_models WHERE plugin_id=?
 ), saved AS (
  INSERT INTO workflow_blobs(digest,content) SELECT digest,content FROM assets ORDER BY digest ON CONFLICT DO NOTHING
 )
 INSERT INTO workflow_history_assets(plugin_id,revision,kind,name,width,height,digest)
 SELECT ?,?,kind,name,width,height,digest FROM assets`, draft.PluginID, draft.PluginID, draft.PluginID, draft.Revision).Error
}

func (s *server) workflowHistory(c *gin.Context) {
	noStore(c)
	type summary struct {
		Revision   int64     `json:"revision"`
		Version    string    `json:"version"`
		Nodes      int       `json:"nodes"`
		Assets     int       `json:"assets"`
		ArchivedAt time.Time `json:"archivedAt"`
	}
	rows := []summary{}
	q := s.db.WithContext(c.Request.Context()).Table("workflow_history h").Where("h.plugin_id=?", c.Param("id"))
	if c.Query("before") != "" {
		before, err := strconv.ParseInt(c.Query("before"), 10, 64)
		if err != nil || before <= 0 {
			fail(c, 400, "无效的修订号")
			return
		}
		q = q.Where("h.revision<?", before)
	}
	if !report(c, q.Select(`h.revision,h.archived_at,h.graph->'manifest'->>'version' AS version,
 CASE WHEN jsonb_typeof(h.graph->'nodes')='array' THEN jsonb_array_length(h.graph->'nodes') ELSE 0 END AS nodes,
 (SELECT count(*) FROM workflow_history_assets a WHERE a.plugin_id=h.plugin_id AND a.revision=h.revision) AS assets`).
		Order("h.revision DESC").Limit(50).Scan(&rows).Error) {
		c.JSON(200, rows)
	}
}

func (s *server) restoreDraft(c *gin.Context) {
	var input struct {
		Revision, Target int64
		Upstream         bool
	}
	if !bind(c, &input) {
		return
	}
	view, err := restoreWorkflowDraft(s.db.WithContext(c.Request.Context()), c.Param("id"), input.Revision, input.Target, input.Upstream)
	if !report(c, err) {
		c.JSON(200, view)
	}
}
func restoreWorkflowDraft(db *gorm.DB, id string, revision, target int64, upstream bool) (workflowView, error) {
	var view workflowView
	err := db.Transaction(func(tx *gorm.DB) error {
		current, err := lockWorkflow(tx, id, revision)
		if err != nil {
			return err
		}
		var old WorkflowDraft
		if err := tx.Table("workflow_history").Where("plugin_id=? AND revision=?", id, target).Take(&old).Error; err != nil {
			return err
		}
		var graph Workflow
		if err := json.Unmarshal(old.Graph, &graph); err != nil {
			return err
		}
		if graph.Manifest.ID != id {
			return workflowConflict("历史版本与当前插件不一致")
		}
		if err := archiveDraft(tx, current, true); err != nil {
			return err
		}
		if err := tx.Where("plugin_id=?", id).Delete(&WorkflowImage{}).Error; err != nil {
			return err
		}
		if err := tx.Where("plugin_id=?", id).Delete(&WorkflowModel{}).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO workflow_images(plugin_id,name,content,width,height)
   SELECT plugin_id,name,b.content,width,height FROM workflow_history_assets a JOIN workflow_blobs b USING(digest)
   WHERE plugin_id=? AND revision=? AND kind='png'`, id, target).Error; err != nil {
			return err
		}
		if err := tx.Exec(`INSERT INTO workflow_models(plugin_id,kind,name,content,size)
   SELECT plugin_id,kind,name,b.content,octet_length(b.content) FROM workflow_history_assets a JOIN workflow_blobs b USING(digest)
   WHERE plugin_id=? AND revision=? AND kind<>'png'`, id, target).Error; err != nil {
			return err
		}
		if upstream {
			if err := undoUpstream(tx, current, target); err != nil {
				return err
			}
		}
		if err := persistWorkflow(tx, &current, graph); err != nil {
			return err
		}
		view, err = viewWorkflow(tx, current)
		return err
	})
	return view, err
}
