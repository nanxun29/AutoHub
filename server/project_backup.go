package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const projectBackupLimit = 2 << 30
const backupDomain = "AutoHub project archive v1\n"

// Only constants in this list can enter a SQL identifier or projection.
// The same dependency order is used for export, preview and restore.
type archivePart struct{ group, table, fields, condition string }

var projectParts = []archivePart{
	{"plugins", "plugins", "id,draft,updated_at", ""},
	{"plugins", "versions", "plugin_id,version,manifest,archive,signature,created_at,shared", ""},
	{"plugins", "workflow_drafts", "plugin_id,graph,revision", ""},
	{"plugins", "workflow_images", "plugin_id,name,content,width,height", ""},
	{"plugins", "workflow_models", "plugin_id,kind,name,content,size", ""},
	{"plugins", "workflow_history", "plugin_id,revision,assets_changed,graph,archived_at", ""},
	{"plugins", "plugin_upstreams", "plugin_id,state,pending", ""},
	{"plugins", "upstream_records", "plugin_id,revision,state,label", ""},
	{"plugins", "workflow_blobs", "digest,content", "WHERE EXISTS(SELECT 1 FROM workflow_history_assets a WHERE a.digest=workflow_blobs.digest)"},
	{"plugins", "workflow_history_assets", "plugin_id,revision,kind,name,width,height,digest", ""},
	{"memory", "project_memories", "id,plugin_id,content,source,revision,updated_at,expires_at", ""},
	{"config", "ai_providers", "id,name,base_url,api_key,updated_at", ""},
	{"config", "ai_configs", "id,provider_id,name,base_url,api_key,model,vision,is_default,updated_at,max_tokens,context_window", ""},
	{"config", "ai_search_settings", "id,search_order,searxng_url,tavily_api_key,updated_at", ""},
	{"config", "ai_sandbox_settings", "id,enabled,base_url,api_key,updated_at", ""},
	{"config", "global_secrets", "name,value,is_secret,description,updated_at", ""},
	{"config", "api_keys", "id,name,token_hash,token_hint,scopes,enabled,expires_at,call_count,last_used_at,created_at,updated_at", ""},
	{"config", "notification_receivers", "id,name,transport,url,credential,updated_at", ""},
	{"devices", "devices", "id,name,token_hash,revoked,auto_update_plugins", ""},
	{"tasks", "tasks", "id,device_id,plugin_id,action_id,name,configuration", "ORDER BY position"},
	{"schedules", "schedules", "id,name,device_ids,plugin_id,action_id,task_name,count,time_of_day,time_zone,weekdays,jitter_minutes,retry_limit,notify_receiver_id,notify_on,vars,pre_hook,post_hook,updated_at,conflict_policy,catch_up_minutes,priority,maintenance_start,maintenance_end,failure_limit,depends_on,group_name,min_battery,charging_only", ""},
	{"schedules", "webhooks", "id,name,token_hash,token_hint,device_id,plugin_id,action_id,task_name,count,vars,enabled,trigger_count,last_triggered_at,created_at,updated_at", ""},
	{"history", "runs", "id,device_id,source,items,status,current_item,progress,created_at,updated_at,priority", "WHERE status IN ('done','failed','stopped')"},
	{"history", "run_events", "device_id,run_id,sequence,status,current_item,progress,message,created_at,server_event", "WHERE EXISTS(SELECT 1 FROM runs r WHERE r.id=run_events.run_id AND r.status IN ('done','failed','stopped')) ORDER BY stream_id"},
	{"media", "run_failure_images", "run_id,image,created_at", "WHERE EXISTS(SELECT 1 FROM runs r WHERE r.id=run_failure_images.run_id AND r.status IN ('done','failed','stopped'))"},
}

type archiveIndex struct {
	Version   int               `json:"version"`
	CreatedAt time.Time         `json:"createdAt"`
	Secrets   bool              `json:"secrets"`
	Files     map[string]string `json:"files"`
}

func archiveGroups(c *gin.Context) map[string]bool {
	groups := map[string]bool{}
	for _, key := range strings.Split(c.Query("groups"), ",") {
		if key != "" {
			groups[key] = true
		}
	}
	return groups
}
func archiveFile(c *gin.Context) (*os.File, func()) {
	f, err := os.CreateTemp("", "autohub-project-*.zip")
	if report(c, err) {
		return nil, nil
	}
	return f, func() { f.Close(); os.Remove(f.Name()) }
}

func (s *server) exportProject(c *gin.Context) {
	noStore(c)
	groups := archiveGroups(c)
	index := archiveIndex{Version: 1, CreatedAt: time.Now().UTC(), Secrets: c.Query("secrets") == "1", Files: map[string]string{}}
	if groups["devices"] && !index.Secrets {
		fail(c, 400, "设备配对凭证需要显式选择敏感信息")
		return
	}
	file, clean := archiveFile(c)
	if file == nil {
		return
	}
	defer clean()
	z := zip.NewWriter(file)
	var size int64
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		for _, part := range projectParts {
			if !groups[part.group] {
				continue
			}
			name := part.table + ".jsonl"
			w, err := z.Create(name)
			if err != nil {
				return err
			}
			h := sha256.New()
			dst := io.MultiWriter(w, h)
			fields := part.fields
			if !index.Secrets {
				fields = strings.Replace(fields, ",api_key,", ",''::text AS api_key,", 1)
				fields = strings.Replace(fields, ",tavily_api_key,", ",''::text AS tavily_api_key,", 1)
				fields = strings.Replace(fields, ",credential,", ",''::text AS credential,", 1)
				if part.table == "global_secrets" {
					fields = strings.Replace(fields, ",value,", ",CASE WHEN is_secret THEN ''::text ELSE value END AS value,", 1)
				}
				if part.table == "webhooks" {
					fields = strings.Replace(fields, ",token_hash,", ",''::text AS token_hash,", 1)
				}
			}
			rows, err := tx.Raw("SELECT row_to_json(r) FROM (SELECT " + fields + " FROM " + part.table + " " + part.condition + ") r").Rows()
			if err != nil {
				return err
			}
			for rows.Next() {
				var data []byte
				if err := rows.Scan(&data); err != nil {
					rows.Close()
					return err
				}
				size += int64(len(data)) + 1
				if size > projectBackupLimit || len(data) > 256<<20 {
					rows.Close()
					return badRequest("备份展开后超过限制，请分组导出")
				}
				if _, err := dst.Write(append(data, '\n')); err != nil {
					rows.Close()
					return err
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			index.Files[name] = hex.EncodeToString(h.Sum(nil))
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if report(c, err) {
		return
	}
	if len(index.Files) == 0 {
		fail(c, 400, "请选择备份内容")
		return
	}
	data, _ := json.Marshal(index)
	for name, raw := range map[string][]byte{"manifest.json": data, "manifest.sig": ed25519.Sign(s.key, append([]byte(backupDomain), data...))} {
		w, err := z.Create(name)
		if report(c, err) {
			return
		}
		if _, err = w.Write(raw); report(c, err) {
			return
		}
	}
	if report(c, z.Close()) {
		return
	}
	if _, err := file.Seek(0, io.SeekStart); report(c, err) {
		return
	}
	c.Header("Content-Disposition", "attachment; filename=autohub-project-"+index.CreatedAt.Format("20060102-150405")+".zip")
	c.DataFromReader(200, -1, "application/zip", file, nil)
}

func readProjectArchive(file *os.File, size int64, key ed25519.PublicKey) (archiveIndex, map[string]*zip.File, error) {
	var index archiveIndex
	invalid := badRequest("备份损坏、版本不支持或签名与当前服务端不匹配")
	z, err := zip.NewReader(file, size)
	if err != nil || len(z.File) > len(projectParts)+2 {
		return index, nil, invalid
	}
	files := map[string]*zip.File{}
	var total uint64
	for _, entry := range z.File {
		if files[entry.Name] != nil || entry.UncompressedSize64 > projectBackupLimit {
			return index, nil, invalid
		}
		total += entry.UncompressedSize64
		if total > projectBackupLimit+65536 {
			return index, nil, invalid
		}
		files[entry.Name] = entry
	}
	read := func(name string) []byte {
		f := files[name]
		if f == nil || f.UncompressedSize64 > 32768 {
			return nil
		}
		r, err := f.Open()
		if err != nil {
			return nil
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, 32769))
		if err != nil {
			return nil
		}
		return b
	}
	data := read("manifest.json")
	if !ed25519.Verify(key, append([]byte(backupDomain), data...), read("manifest.sig")) || json.Unmarshal(data, &index) != nil || index.Version != 1 || len(index.Files)+2 != len(files) {
		return index, nil, invalid
	}
	for name, digest := range index.Files {
		f := files[name]
		if f == nil {
			return index, nil, invalid
		}
		r, err := f.Open()
		if err != nil {
			return index, nil, invalid
		}
		h := sha256.New()
		_, err = io.Copy(h, io.LimitReader(r, int64(f.UncompressedSize64)+1))
		r.Close()
		if err != nil || hex.EncodeToString(h.Sum(nil)) != digest {
			return index, nil, invalid
		}
	}
	return index, files, nil
}

type restoreCount struct {
	Rows  int64 `json:"rows"`
	Added int64 `json:"added"`
}

var previewRollback = errors.New("rollback backup preview")

func stageBackupRows(tx *gorm.DB, part archivePart, file *zip.File) error {
	if err := tx.Exec("CREATE TEMP TABLE import_" + part.table + " ON COMMIT DROP AS SELECT " + part.fields + " FROM " + part.table + " WITH NO DATA").Error; err != nil {
		return err
	}
	// Older project archives predate source tracking.
	if file == nil {
		if part.table == "plugin_upstreams" || part.table == "upstream_records" {
			return nil
		}
		return badRequest("备份缺少 " + part.table)
	}
	r, err := file.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64<<10), (256<<20)+2)
	var batch bytes.Buffer
	count := 0
	flush := func() error {
		if count == 0 {
			return nil
		}
		batch.WriteByte(']')
		err := tx.Exec("INSERT INTO import_"+part.table+" SELECT "+part.fields+" FROM jsonb_populate_recordset(NULL::"+part.table+",?::jsonb)", batch.String()).Error
		count = 0
		batch.Reset()
		return err
	}
	for scanner.Scan() {
		if count == 0 {
			batch.WriteByte('[')
		} else {
			batch.WriteByte(',')
		}
		batch.Write(scanner.Bytes())
		count++
		if count >= 250 || batch.Len() > 2<<20 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return flush()
}

// Conflicts are resolved at the aggregate root. A colliding project cannot
// acquire another draft's binary assets, and existing runs keep their events.
func prepareBackupRows(tx *gorm.DB, part archivePart, selected map[string]bool, secrets bool) error {
	table := "import_" + part.table
	predicate := ""
	switch part.table {
	case "plugins", "devices", "runs", "tasks", "project_memories":
		predicate = "EXISTS (SELECT 1 FROM " + part.table + " x WHERE x.id=t.id)"
	case "schedules", "notification_receivers":
		predicate = "EXISTS (SELECT 1 FROM " + part.table + " x WHERE x.id=t.id OR x.name=t.name)"
	case "ai_providers", "ai_configs", "ai_search_settings", "ai_sandbox_settings", "api_keys":
		predicate = "EXISTS (SELECT 1 FROM " + part.table + " x WHERE x.id=t.id)"
	case "global_secrets":
		predicate = "EXISTS (SELECT 1 FROM global_secrets x WHERE x.name=t.name)"
		if !secrets {
			predicate += " OR (t.is_secret AND t.value='')"
		}
	case "webhooks":
		predicate = "EXISTS (SELECT 1 FROM webhooks x WHERE x.id=t.id) OR NOT EXISTS (SELECT 1 FROM devices d WHERE d.id=t.device_id) OR NOT EXISTS (SELECT 1 FROM plugins p WHERE p.id=t.plugin_id)"
	case "workflow_blobs":
		predicate = "EXISTS (SELECT 1 FROM workflow_blobs x WHERE x.digest=t.digest) OR NOT EXISTS (SELECT 1 FROM import_workflow_history_assets a JOIN import_plugins p ON p.id=a.plugin_id WHERE a.digest=t.digest)"
	case "run_events":
		predicate = "NOT EXISTS (SELECT 1 FROM import_runs r WHERE r.id=t.run_id)"
	case "run_failure_images":
		if selected["history"] {
			predicate = "NOT EXISTS (SELECT 1 FROM import_runs r WHERE r.id=t.run_id)"
		} else {
			predicate = "NOT EXISTS (SELECT 1 FROM runs r WHERE r.id=t.run_id AND r.status IN ('failed','done','stopped')) OR EXISTS(SELECT 1 FROM run_failure_images f WHERE f.run_id=t.run_id)"
		}
	default:
		predicate = "NOT EXISTS (SELECT 1 FROM import_plugins p WHERE p.id=t.plugin_id)"
	}
	if err := tx.Exec("DELETE FROM " + table + " t WHERE " + predicate).Error; err != nil {
		return err
	}
	switch part.table {
	case "api_keys":
		if !secrets {
			return tx.Exec("UPDATE import_api_keys SET token_hash=encode(sha256((gen_random_uuid()::text || gen_random_uuid()::text)::bytea),'hex'), token_hint='需轮换'").Error
		}
	case "ai_providers":
		if !secrets {
			return tx.Exec("UPDATE import_ai_providers SET api_key=''").Error
		}
	case "ai_configs":
		if !secrets {
			if err := tx.Exec("UPDATE import_ai_configs SET api_key=''").Error; err != nil {
				return err
			}
		}
		return tx.Exec("UPDATE import_ai_configs SET is_default=false WHERE EXISTS(SELECT 1 FROM ai_configs WHERE is_default)").Error
	case "ai_search_settings":
		if !secrets {
			return tx.Exec("UPDATE import_ai_search_settings SET tavily_api_key=''").Error
		}
	case "ai_sandbox_settings":
		if !secrets {
			return tx.Exec("UPDATE import_ai_sandbox_settings SET api_key=''").Error
		}
	case "notification_receivers":
		if !secrets {
			return tx.Exec("UPDATE import_notification_receivers SET credential=encode(sha256((gen_random_uuid()::text || gen_random_uuid()::text)::bytea),'hex')").Error
		}
	case "webhooks":
		if !secrets {
			return tx.Exec("UPDATE import_webhooks SET token_hash=encode(sha256((gen_random_uuid()::text || gen_random_uuid()::text)::bytea),'hex'), enabled=false").Error
		}
	case "schedules":
		var deps []Schedule
		if err := tx.Table(table).Find(&deps).Error; err != nil {
			return err
		}
		for _, sc := range deps {
			if err := sc.validate(); err != nil {
				return err
			}
			if _, err := scheduleLocation(sc.TimeZone); err != nil {
				return badRequest("计划时区不受支持")
			}
		}
	}
	return nil
}

func (s *server) restoreProject(c *gin.Context) {
	noStore(c)
	file, clean := archiveFile(c)
	if file == nil {
		return
	}
	defer clean()
	size, err := io.Copy(file, io.LimitReader(c.Request.Body, projectBackupLimit+1))
	if err != nil || size > projectBackupLimit {
		fail(c, 400, "无法读取文件或备份超过 2 GiB")
		return
	}
	index, files, err := readProjectArchive(file, size, s.key.Public().(ed25519.PublicKey))
	if report(c, err) {
		return
	}
	groups := archiveGroups(c)
	available := map[string]bool{}
	for _, p := range projectParts {
		if files[p.table+".jsonl"] != nil {
			available[p.group] = true
		}
	}
	if len(groups) == 0 {
		groups = available
	}
	includeSecrets := index.Secrets && c.Query("secrets") == "1"
	if groups["devices"] && !includeSecrets {
		if c.Query("groups") != "" {
			fail(c, 400, "恢复设备绑定需要选择敏感信息")
			return
		}
		groups = map[string]bool{}
		for key := range available {
			if key != "devices" {
				groups[key] = true
			}
		}
	}
	if c.Query("inspect") == "1" {
		c.JSON(200, gin.H{"createdAt": index.CreatedAt, "groups": available, "secrets": index.Secrets})
		return
	}
	if len(groups) == 0 {
		fail(c, 400, "请至少选择一类数据")
		return
	}
	for name := range groups {
		if !available[name] {
			fail(c, 400, "备份缺少所选内容")
			return
		}
	}
	results := map[string]restoreCount{}
	confirm := c.Query("confirm")
	var stamp string
	err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(760322)").Error; err != nil {
			return err
		}
		for _, p := range projectParts {
			if !groups[p.group] {
				continue
			}
			if err := stageBackupRows(tx, p, files[p.table+".jsonl"]); err != nil {
				return err
			}
		}
		for _, p := range projectParts {
			if !groups[p.group] {
				continue
			}
			var result restoreCount
			t := "import_" + p.table
			if err := tx.Table(t).Count(&result.Rows).Error; err != nil {
				return err
			}
			if err := prepareBackupRows(tx, p, groups, includeSecrets); err != nil {
				return err
			}
			if err := tx.Table(t).Count(&result.Added).Error; err != nil {
				return err
			}
			results[p.table] = result
		}
		// Validate references before preview, including cross-group dependencies.
		exists := func(table, group string) string {
			body := "SELECT id FROM " + table
			if groups[group] {
				body += " UNION ALL SELECT id FROM import_" + table
			}
			return "(" + body + ")"
		}
		for _, p := range projectParts {
			if !groups[p.group] {
				continue
			}
			var checks []string
			switch p.table {
			case "project_memories", "schedules", "tasks":
				checks = append(checks, "plugin_id NOT IN "+exists("plugins", "plugins"))
			}
			switch p.table {
			case "tasks", "runs", "run_events":
				checks = append(checks, "device_id NOT IN "+exists("devices", "devices"))
			case "schedules":
				checks = append(checks, "(depends_on<>'' AND depends_on NOT IN "+exists("schedules", "schedules")+")", "EXISTS (SELECT 1 FROM jsonb_array_elements_text(device_ids) d WHERE d.value NOT IN "+exists("devices", "devices")+")")
			}
			if len(checks) > 0 {
				var missing int64
				if err := tx.Table("import_" + p.table).Where(strings.Join(checks, " OR ")).Count(&missing).Error; err != nil {
					return err
				}
				if missing > 0 {
					return badRequest("恢复 " + p.table + " 缺少关联数据，请同时选择所需插件、设备绑定或前置计划")
				}
			}
		}
		hash := sha256.Sum256(encoded([]any{index, groups, includeSecrets, results}))
		stamp = hex.EncodeToString(hash[:])
		if confirm == "" {
			return previewRollback
		}
		if stamp != confirm {
			return workflowConflict("恢复范围或现有记录已变化，请重新预览")
		}
		for _, p := range projectParts {
			if !groups[p.group] {
				continue
			}
			fields, projection := p.fields, p.fields
			if p.table == "devices" {
				fields += ",last_seen"
				projection += ",'1970-01-01'::timestamptz"
			}
			if p.table == "schedules" {
				fields += ",enabled"
				projection += ",false"
			}
			row := tx.Exec("INSERT INTO " + p.table + " (" + fields + ") SELECT " + projection + " FROM import_" + p.table)
			if row.Error != nil {
				return row.Error
			}
			if row.RowsAffected != results[p.table].Added {
				return workflowConflict("写入数量与预览不一致，已回滚")
			}
			if p.table == "run_failure_images" {
				if err := tx.Exec("UPDATE runs SET has_failure_image=true WHERE id IN (SELECT run_id FROM import_run_failure_images)").Error; err != nil {
					return err
				}
			}
		}
		if groups["schedules"] {
			var rows []Schedule
			if err := tx.Table("import_schedules").Find(&rows).Error; err != nil {
				return err
			}
			for _, sc := range rows {
				if err := sc.checkDependency(tx); err != nil {
					return err
				}
			}
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if !errors.Is(err, previewRollback) && report(c, err) {
		return
	}
	c.JSON(200, gin.H{"counts": results, "stamp": stamp, "applied": err == nil})
}
