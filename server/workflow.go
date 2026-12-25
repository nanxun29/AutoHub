package main

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type workflowConflict string

func (e workflowConflict) Error() string { return string(e) }

type WorkflowDraft struct {
	PluginID string `gorm:"primaryKey"`
	Graph    JSON
	Revision int64
}

type workflowView struct {
	Workflow
	Revision int64           `json:"revision"`
	Images   []WorkflowImage `json:"images"`
	Models   []WorkflowModel `json:"models"`
}

func workflowImages(tx *gorm.DB, id string, content bool) ([]WorkflowImage, error) {
	images := []WorkflowImage{}
	query := tx.Where("plugin_id = ?", id).Order("name")
	if !content {
		query = query.Omit("content")
	}
	err := query.Find(&images).Error
	return images, err
}

func viewWorkflow(tx *gorm.DB, draft WorkflowDraft) (workflowView, error) {
	view := workflowView{Revision: draft.Revision}
	if err := json.Unmarshal(draft.Graph, &view.Workflow); err != nil {
		return view, err
	}
	if view.Nodes == nil {
		view.Nodes = []WorkflowNode{}
	}
	if view.Manifest.Tasks == nil {
		view.Manifest.Tasks = []Action{}
	}
	var err error
	view.Images, err = workflowImages(tx, draft.PluginID, false)
	if err == nil {
		view.Models, err = workflowModels(tx, draft.PluginID, false)
	}
	return view, err
}

func lockPlugin(tx *gorm.DB, id string) error {
	var plugin Plugin
	return tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&plugin, "id = ?", id).Error
}

func lockWorkflow(tx *gorm.DB, id string, revision int64) (WorkflowDraft, error) {
	var draft WorkflowDraft
	if err := lockPlugin(tx, id); err != nil {
		return draft, err
	}
	if err := tx.First(&draft, "plugin_id = ?", id).Error; err != nil {
		return draft, err
	}
	if revision != draft.Revision {
		return draft, workflowConflict("草稿已在其他窗口更新，请刷新后重试")
	}
	return draft, nil
}

func persistWorkflow(tx *gorm.DB, draft *WorkflowDraft, graph Workflow) error {
	if err := archiveDraft(tx, *draft, false); err != nil {
		return err
	}
	draft.Graph = encoded(graph)
	draft.Revision++
	if draft.Revision == 1 {
		if err := tx.Create(draft).Error; err != nil {
			return err
		}
	} else if err := tx.Model(draft).Updates(map[string]any{"graph": draft.Graph, "revision": draft.Revision}).Error; err != nil {
		return err
	}
	return tx.Model(&Plugin{ID: draft.PluginID}).Update("draft", encoded(graph.Manifest)).Error
}

func (s *server) getWorkflow(c *gin.Context) {
	var view workflowView
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		id := c.Param("id")
		if err := lockPlugin(tx, id); err != nil {
			return err
		}
		var draft WorkflowDraft
		if err := tx.First(&draft, "plugin_id = ?", id).Error; err != nil {
			return err
		}
		var err error
		view, err = viewWorkflow(tx, draft)
		return err
	})
	if !report(c, err) {
		c.JSON(200, view)
	}
}

func (s *server) saveWorkflow(c *gin.Context) {
	var input struct {
		Workflow
		Revision int64 `json:"revision"`
	}
	c.Request.Body = httpMax(c, 512<<10)
	if c.ShouldBindJSON(&input) != nil || input.Manifest.ID != c.Param("id") || input.Revision < 0 {
		fail(c, 400, "草稿请求无效")
		return
	}
	if report(c, validateDraft(input.Workflow)) {
		return
	}
	var view workflowView
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		id := input.Manifest.ID
		draft := WorkflowDraft{PluginID: id}
		if input.Revision == 0 {
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Plugin{ID: id, Draft: encoded(input.Manifest)})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return workflowConflict("插件标识已存在，请从插件中心打开草稿或转换已发布版本")
			}
		} else {
			var err error
			draft, err = lockWorkflow(tx, id, input.Revision)
			if err != nil {
				return err
			}
		}
		if err := persistWorkflow(tx, &draft, input.Workflow); err != nil {
			return err
		}
		var err error
		view, err = viewWorkflow(tx, draft)
		return err
	})
	if !report(c, err) {
		c.JSON(200, view)
	}
}

func (s *server) validateWorkflow(c *gin.Context) { s.releaseWorkflow(c, false) }
func (s *server) publishWorkflow(c *gin.Context)  { s.releaseWorkflow(c, true) }

func (s *server) releaseWorkflow(c *gin.Context, publish bool) {
	var input struct {
		Revision int64 `json:"revision"`
	}
	if !bind(c, &input) {
		return
	}
	var release Version
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		draft, err := lockWorkflow(tx, c.Param("id"), input.Revision)
		if err != nil {
			return err
		}
		var graph Workflow
		if err := json.Unmarshal(draft.Graph, &graph); err != nil {
			return err
		}
		images, err := workflowImages(tx, draft.PluginID, true)
		if err != nil {
			return err
		}
		models, err := workflowModels(tx, draft.PluginID, true)
		if err != nil {
			return err
		}
		data, err := packageWorkflow(graph, images, models...)
		if err != nil {
			if !publish {
				if all := validateWorkflowAll(graph, images, models...); len(all) > 1 {
					return multiValidationError{issues: all}
				}
			}
			return err
		}
		if _, err := previousVersion(tx, graph.Manifest); err != nil {
			return err
		}
		if !publish {
			return nil
		}
		release = s.signedVersion(graph.Manifest, data)
		return tx.Create(&release).Error
	})
	if report(c, err) {
		return
	}
	if publish {
		go s.autoUpdatePluginOnDevices(release.PluginID, release.Version)
		c.JSON(201, release)
	} else {
		c.Status(204)
	}
}

func (s *server) exportWorkflowArchive(c *gin.Context) {
	noStore(c)
	id := strings.TrimSpace(c.Param("id"))
	var data []byte
	var filename string
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var draft WorkflowDraft
		if err := tx.First(&draft, "plugin_id = ?", id).Error; err != nil {
			return err
		}
		var graph Workflow
		if err := json.Unmarshal(draft.Graph, &graph); err != nil {
			return err
		}
		images, err := workflowImages(tx, draft.PluginID, true)
		if err != nil {
			return err
		}
		models, err := workflowModels(tx, draft.PluginID, true)
		if err != nil {
			return err
		}
		archive, err := packageWorkflow(graph, images, models...)
		if err != nil {
			if all := validateWorkflowAll(graph, images, models...); len(all) > 1 {
				return multiValidationError{issues: all}
			}
			return err
		}
		data = archive
		ver := strings.TrimSpace(graph.Manifest.Version)
		if ver == "" {
			ver = "draft"
		}
		filename = draft.PluginID + "-" + ver + "-draft.zip"
		return nil
	})
	if report(c, err) {
		return
	}
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	c.Data(200, "application/zip", data)
}

func (s *server) convertWorkflow(c *gin.Context) {
	var input struct {
		Version string `json:"version"`
	}
	if !bind(c, &input) {
		return
	}
	if !versionPattern.MatchString(input.Version) {
		fail(c, 400, "请选择已发布版本")
		return
	}
	var view workflowView
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		id := c.Param("id")
		if err := lockPlugin(tx, id); err != nil {
			return err
		}
		var existing WorkflowDraft
		err := tx.First(&existing, "plugin_id = ?", id).Error
		if err == nil {
			return workflowConflict("该插件已有在线草稿，请打开节点编辑器")
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var release Version
		if err := tx.First(&release, "plugin_id = ? AND version = ?", id, input.Version).Error; err != nil {
			return err
		}
		graph, assets, err := importWorkflow(release.Archive)
		if err != nil {
			return err
		}
		draft := WorkflowDraft{PluginID: id}
		if err := persistWorkflow(tx, &draft, graph); err != nil {
			return err
		}
		images := assets.Images
		for i := range images {
			images[i].PluginID = id
		}
		if len(images) > 0 {
			if err := tx.CreateInBatches(&images, 8).Error; err != nil {
				return err
			}
		}
		for i := range assets.Models {
			assets.Models[i].PluginID = id
			if err := tx.Create(&assets.Models[i]).Error; err != nil {
				return err
			}
		}
		view, err = viewWorkflow(tx, draft)
		return err
	})
	if !report(c, err) {
		c.JSON(201, view)
	}
}

func (s *server) shareVersion(c *gin.Context) {
	var input struct {
		Shared *bool `json:"shared"`
	}
	if !bind(c, &input) {
		return
	}
	if input.Shared == nil {
		fail(c, 400, "请明确指定发布状态")
		return
	}
	res := s.db.WithContext(c.Request.Context()).Model(&Version{}).Where("plugin_id=? AND version=?", c.Param("id"), c.Param("version")).Update("shared", *input.Shared)
	if report(c, res.Error) {
		return
	}
	if res.RowsAffected != 1 {
		fail(c, 404, "版本不存在")
		return
	}
	c.JSON(200, gin.H{"shared": *input.Shared})
}

func (s *server) forkVersion(c *gin.Context) {
	var input struct {
		ID string `json:"id"`
	}
	if !bind(c, &input) {
		return
	}
	var view workflowView
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		id := input.ID
		var release Version
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&release, "plugin_id=? AND version=? AND shared=true", c.Param("id"), c.Param("version")).Error; err != nil {
			return err
		}
		graph, assets, err := importWorkflow(release.Archive)
		if err != nil {
			return err
		}
		graph.Manifest.ID = id
		graph.Manifest.Version = "1.0.0"
		graph.Manifest.Description = "来源 " + release.PluginID + "@" + release.Version + " · " + graph.Manifest.Description
		if err := validateDraft(graph); err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Plugin{ID: id, Draft: encoded(graph.Manifest)})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return workflowConflict("插件标识已存在，请使用新标识")
		}
		draft := WorkflowDraft{PluginID: id}
		if err := persistWorkflow(tx, &draft, graph); err != nil {
			return err
		}
		images := assets.Images
		for i := range images {
			images[i].PluginID = id
		}
		if len(images) > 0 {
			if err := tx.CreateInBatches(&images, 8).Error; err != nil {
				return err
			}
		}
		for i := range assets.Models {
			assets.Models[i].PluginID = id
			if err := tx.Create(&assets.Models[i]).Error; err != nil {
				return err
			}
		}
		view, err = viewWorkflow(tx, draft)
		return err
	})
	if !report(c, err) {
		c.JSON(201, view)
	}
}

func (s *server) getWorkflowImage(c *gin.Context) {
	var image WorkflowImage
	err := s.db.WithContext(c.Request.Context()).First(&image, "plugin_id = ? AND name = ?", c.Param("id"), c.Query("name")).Error
	if report(c, err) {
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(200, "image/png", image.Content)
}

func (s *server) addWorkflowImage(c *gin.Context) {
	data, err := io.ReadAll(httpMax(c, maxImage))
	if err != nil {
		fail(c, 413, "图片超过 16 MiB 或无法读取")
		return
	}
	image, err := decodeWorkflowImage(c.Query("name"), data)
	if report(c, err) {
		return
	}
	s.mutateWorkflowImage(c, &image)
}

func (s *server) deleteWorkflowImage(c *gin.Context) { s.mutateWorkflowImage(c, nil) }

func (s *server) mutateWorkflowImage(c *gin.Context, image *WorkflowImage) {
	id, name := c.Param("id"), c.Query("name")
	revision, err := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || revision < 1 || !imageName(name) {
		fail(c, 400, "图片名称或草稿版本无效")
		return
	}
	var view workflowView
	err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		draft, err := lockWorkflow(tx, id, revision)
		if err != nil {
			return err
		}
		if err := archiveDraft(tx, draft, true); err != nil {
			return err
		}
		if image == nil {
			references, err := workflowResourceReferences(draft.Graph, func(n WorkflowNode) bool { return slices.Contains(imageReferences(n), name) })
			if err != nil {
				return err
			}
			if len(references) > 0 {
				return workflowConflict("图片仍被以下节点引用：" + strings.Join(references, "、"))
			}
			result := tx.Delete(&WorkflowImage{}, "plugin_id = ? AND name = ?", id, name)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return gorm.ErrRecordNotFound
			}
		} else {
			var stats struct {
				Count   int
				Size    int64
				Matches int
			}
			if err := tx.Model(&WorkflowImage{}).Where("plugin_id = ?", id).
				Select("count(*) as count, coalesce(sum(octet_length(content)), 0) as size, count(*) filter (where lower(name) = lower(?)) as matches", name).
				Scan(&stats).Error; err != nil {
				return err
			}
			if stats.Matches > 0 {
				return workflowConflict("已存在同名 PNG")
			}
			if stats.Count >= 997 || stats.Size+int64(len(image.Content)) > 64<<20 {
				return badRequest("图片资源数量或总大小超限")
			}
			image.PluginID = id
			if err := tx.Create(image).Error; err != nil {
				return err
			}
		}
		draft.Revision++
		if err := tx.Model(&draft).Update("revision", draft.Revision).Error; err != nil {
			return err
		}
		view, err = viewWorkflow(tx, draft)
		return err
	})
	if !report(c, err) {
		c.JSON(200, view)
	}
}
