package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"google.golang.org/protobuf/encoding/protowire"
	"gorm.io/gorm"
)

type WorkflowModel struct {
	PluginID string `gorm:"primaryKey" json:"-"`
	Kind     string `gorm:"primaryKey" json:"kind"`
	Name     string `gorm:"primaryKey" json:"name"`
	Content  []byte `json:"-"`
	Size     int64  `json:"size"`
}

type workflowAssets struct {
	Images []WorkflowImage
	Models []WorkflowModel
}

func validModel(kind, name string) bool {
	if kind == "apk" {
		return len(name) <= 180 && apkFilename.MatchString(name)
	}
	return (kind == "classify" || kind == "detect") && len(name) <= 180 && path.Clean(name) == name &&
		!strings.HasPrefix(name, "/") && !strings.HasPrefix(name, "../") && !strings.ContainsAny(name, "\\:\x00\r\n") && path.Ext(name) == ".onnx"
}

func modelArchivePath(name string) (kind, filename string, ok bool) {
	prefix, tail, split := strings.Cut(name, "/")
	if prefix != "model" || !split {
		return "", "", false
	}
	kind, filename, split = strings.Cut(tail, "/")
	return kind, filename, split && validModel(kind, filename)
}

func workflowModelNames(models []WorkflowModel) map[string]bool {
	names := map[string]bool{}
	for _, model := range models {
		names[model.Kind+"/"+model.Name] = true
	}
	return names
}

func validONNX(data []byte) bool {
	root := data
	var version, graph bool
	for len(data) > 0 {
		number, kind, tag := protowire.ConsumeTag(data)
		if tag < 0 {
			return false
		}
		field := protowire.ConsumeFieldValue(number, kind, data[tag:])
		if field < 0 {
			return false
		}
		// ONNX ModelProto stores ir_version and graph in fields 1 and 7.
		switch number {
		case 1:
			value, _ := protowire.ConsumeVarint(data[tag:])
			version = kind == protowire.VarintType && value > 0
		case 7:
			value, _ := protowire.ConsumeBytes(data[tag:])
			graph = kind == protowire.BytesType && len(value) > 0
		}
		data = data[tag+field:]
	}
	return version && graph && inlineONNX(root, onnxModel, 0)
}

type onnxMessage uint8

const (
	onnxModel onnxMessage = iota + 1
	onnxGraph
	onnxNode
	onnxAttribute
	onnxTensor
	onnxSparse
	onnxTraining
	onnxFunction
)

// Follow tensor-bearing fields from the ONNX schema, including constant
// attributes, control-flow graphs and local functions.
var onnxChildren = map[onnxMessage]map[protowire.Number]onnxMessage{
	onnxModel:     {7: onnxGraph, 20: onnxTraining, 25: onnxFunction},
	onnxGraph:     {1: onnxNode, 5: onnxTensor, 15: onnxSparse},
	onnxNode:      {5: onnxAttribute},
	onnxAttribute: {5: onnxTensor, 6: onnxGraph, 10: onnxTensor, 11: onnxGraph, 22: onnxSparse, 23: onnxSparse},
	onnxSparse:    {1: onnxTensor, 2: onnxTensor},
	onnxTraining:  {1: onnxGraph, 2: onnxGraph},
	onnxFunction:  {7: onnxNode, 11: onnxAttribute},
}

func inlineONNX(data []byte, message onnxMessage, depth int) bool {
	if depth > 64 {
		return false
	}
	for len(data) > 0 {
		number, kind, tag := protowire.ConsumeTag(data)
		if tag < 0 {
			return false
		}
		value := data[tag:]
		field := protowire.ConsumeFieldValue(number, kind, value)
		if field < 0 {
			return false
		}
		if message == onnxTensor {
			switch number {
			case 13: // external_data
				return false
			case 14: // data_location
				location, _ := protowire.ConsumeVarint(value)
				if kind != protowire.VarintType || location != 0 {
					return false
				}
			}
		}
		if child := onnxChildren[message][number]; child != 0 {
			payload, _ := protowire.ConsumeBytes(value)
			if kind != protowire.BytesType || !inlineONNX(payload, child, depth+1) {
				return false
			}
		}
		data = value[field:]
	}
	return true
}

func workflowModels(tx *gorm.DB, id string, content bool) ([]WorkflowModel, error) {
	models := []WorkflowModel{}
	query := tx.Where("plugin_id = ?", id).Order("kind, name")
	if !content {
		query = query.Omit("content")
	}
	err := query.Find(&models).Error
	return models, err
}

func (s *server) addWorkflowModel(c *gin.Context)    { s.mutateWorkflowModel(c, true) }
func (s *server) deleteWorkflowModel(c *gin.Context) { s.mutateWorkflowModel(c, false) }

func (s *server) mutateWorkflowModel(c *gin.Context, upload bool) {
	id, kind, name := c.Param("id"), c.Query("kind"), c.Query("name")
	revision, err := strconv.ParseInt(c.Query("revision"), 10, 64)
	if err != nil || revision < 1 || !validModel(kind, name) {
		fail(c, 400, "请检查资源类型和文件名")
		return
	}
	model := WorkflowModel{PluginID: id, Kind: kind, Name: name}
	if upload {
		uploadID := strings.TrimSpace(c.GetHeader("X-Upload-Id"))
		if uploadID == "" {
			uploadID = strings.TrimSpace(c.Query("uploadId"))
		}
		if uploadID != "" {
			assembledPath, _, _, clean, acqErr := acquireChunkedUpload(uploadID, true)
			if acqErr != nil {
				fail(c, 400, acqErr.Error())
				return
			}
			defer clean()
			model.Content, err = os.ReadFile(assembledPath)
			if err != nil {
				fail(c, 500, "无法读取已合并的资源文件")
				return
			}
		} else {
			model.Content, err = io.ReadAll(c.Request.Body)
			if err != nil {
				fail(c, 400, "资源读取失败")
				return
			}
		}
		model.Size = int64(len(model.Content))
		if !validResource(kind, model.Content) {
			fail(c, 400, "请上传有效的单个 APK 或自包含 ONNX 模型")
			return
		}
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
		if upload {
			var matches int64
			if err := tx.Model(&WorkflowModel{}).Where("plugin_id = ? AND kind = ? AND lower(name) = lower(?)", id, kind, name).
				Count(&matches).Error; err != nil {
				return err
			}
			if matches != 0 {
				return workflowConflict("该类型下已存在同名资源")
			}
			if err := tx.Create(&model).Error; err != nil {
				return err
			}
		} else {
			refs, err := workflowResourceReferences(draft.Graph, func(n WorkflowNode) bool {
				return kind == "apk" && n.Install != nil && n.Install.Asset == name || modelKind(n.Recognition) == kind && n.Model == name
			})
			if err != nil {
				return err
			}
			if len(refs) > 0 {
				return workflowConflict("资源仍被以下节点引用：" + strings.Join(refs, "、"))
			}
			result := tx.Delete(&model)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return gorm.ErrRecordNotFound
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

func workflowResourceReferences(data JSON, matches func(WorkflowNode) bool) ([]string, error) {
	var graph Workflow
	if err := json.Unmarshal(data, &graph); err != nil {
		return nil, err
	}
	nodes := map[string]WorkflowNode{}
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
	}
	var usesResource func(WorkflowNode, map[string]bool) bool
	usesResource = func(node WorkflowNode, visited map[string]bool) bool {
		found := false
		visitRecognition(node, func(reco WorkflowNode, ref string) {
			if found {
				return
			}
			if ref == "" {
				found = matches(reco)
			} else if target, exists := nodes[ref]; exists && !visited[ref] {
				visited[ref] = true
				found = usesResource(target, visited)
			}
		})
		return found
	}
	references := []string{}
	for _, node := range graph.Nodes {
		visited := map[string]bool{node.ID: true}
		if usesResource(node, visited) || node.Loop != nil && node.Loop.Condition != nil &&
			usesResource(*node.Loop.Condition, map[string]bool{node.ID: true}) {
			label := node.Label
			if label == "" {
				label = node.ID
			}
			references = append(references, fmt.Sprintf("%s（%s）", label, node.ID))
		}
	}
	return references, nil
}
