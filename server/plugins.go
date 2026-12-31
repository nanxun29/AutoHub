package main

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	maxImage = 16 << 20
)

var identifier = regexp.MustCompile(`^[a-z][a-z0-9._-]{0,63}$`)
var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})\.(0|[1-9][0-9]{0,7})$`)

const restoreAppAction = "AutoHubRestoreAppV1"
const restoreAppMarker = "autohub-restore-app-v1.json"
const restoreAppHeader = "X-AutoHub-Restore-App"
const budgetMarker = "autohub-budget-v1.json"
const agentMarker = "autohub-agent-v1.json"
const runtimeMarker = "autohub-runtime-v2.json"
const runtimeHeader = "X-AutoHub-Runtime"
const displayMarker = "autohub-display-v1.json"

func parseAgentMarker(body []byte) (string, error) {
	var marker struct {
		Version int    `json:"version"`
		Entry   string `json:"entry"`
	}
	if json.Unmarshal(body, &marker) != nil || marker.Version != 1 || strings.TrimSpace(marker.Entry) == "" {
		return "", errors.New("Python Agent 标记无效")
	}
	return strings.TrimSpace(marker.Entry), nil
}

func isAgentArchivePath(name string) bool {
	if !strings.HasPrefix(name, "agent/") || path.Clean(name) != name || strings.ContainsAny(name, `\:`) {
		return false
	}
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".py", ".json", ".yaml", ".yml", ".txt", ".toml", ".ini", ".cfg":
		return true
	default:
		return false
	}
}

func validateManifest(m Manifest) error {
	if m.BudgetSeconds < 0 || m.BudgetSeconds > 86400 {
		return errors.New("任务总时限须为 0 至 86400 秒")
	}
	if !identifier.MatchString(m.ID) || !versionPattern.MatchString(m.Version) || strings.TrimSpace(m.Name) == "" || len(m.Name) > 240 || len(m.Description) > 4000 || len(m.Tasks) == 0 {
		return errors.New("插件标识、名称、版本或任务列表无效")
	}
	seen := map[string]bool{}
	for _, action := range m.Tasks {
		if !identifier.MatchString(action.ID) || seen[action.ID] || strings.TrimSpace(action.Name) == "" || len(action.Name) > 240 || strings.TrimSpace(action.Entry) == "" || len(action.Entry) > 128 {
			return errors.New("任务标识必须唯一，且须填写任务名称和 Pipeline 入口")
		}
		seen[action.ID] = true
	}
	return nil
}

func validateArchive(data []byte) (Manifest, error) {
	var manifest Manifest
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(archive.File) == 0 {
		return manifest, errors.New("ZIP 无效或内容为空")
	}
	seen, entries := map[string]bool{}, map[string]bool{}
	resources := map[string]bool{}
	required := map[string]string{}
	recognitionNodes := map[string]WorkflowNode{}
	adaptiveNodes := map[string]WorkflowNode{}
	hasCoordinateMarker := false
	var hasInstall, usesInstall bool
	var hasAppTests, usesAppTests, hasPolicy, usesPolicy bool
	var hasRestore, usesRestore, hasRuntime, usesRuntime bool
	var hasBudget, hasNested, usesNested bool
	var hasAgent, usesAgentCustom bool
	// Pipeline entries can precede the marker. Validate its body during the full pass.
	declaresAgent := slices.ContainsFunc(archive.File, func(f *zip.File) bool { return f.Name == agentMarker && !f.FileInfo().IsDir() })
	var hasLoopScreenMarker, usesLoopScreen, hasInteractiveMarker, usesInteractive, hasWidgetMarker, usesWidget, hasV2, needsV2 bool
	for _, file := range archive.File {
		name := strings.TrimSuffix(file.Name, "/")
		if name == "" || name == "." || name == ".." || path.Clean(name) != name || strings.HasPrefix(name, "../") || strings.HasPrefix(name, "/") || strings.ContainsAny(name, `\:`) || seen[strings.ToLower(name)] {
			return manifest, errors.New("ZIP 包含不安全或重复的路径")
		}
		seen[strings.ToLower(name)] = true
		if file.FileInfo().IsDir() {
			continue
		}
		if !file.Mode().IsRegular() {
			return manifest, errors.New("ZIP 内容类型不支持")
		}
		pipeline := strings.HasPrefix(name, "pipeline/") && strings.HasSuffix(name, ".json")
		kind, _, isModel := modelArchivePath(name)
		image := strings.HasPrefix(name, "image/") && strings.HasSuffix(strings.ToLower(name), ".png")
		agentFile := isAgentArchivePath(name)
		if name != "plugin.json" && name != policyMarker && name != appTestMarker && name != installMarker && name != coordinateMarker && name != restoreAppMarker && name != budgetMarker && name != agentMarker && name != displayMarker && name != runtimeMarker && name != nestedLoopMarker && name != loopScreenMarker && name != interactiveMarker && name != widgetMarker && name != widgetV2Marker && !pipeline && !isModel && !image && !agentFile {
			return manifest, fmt.Errorf("不支持的插件文件 %s", name)
		}
		reader, err := file.Open()
		if err != nil {
			return manifest, errors.New("无法读取插件文件")
		}
		body, readErr := io.ReadAll(reader)
		_ = reader.Close()
		if readErr != nil || uint64(len(body)) != file.UncompressedSize64 {
			return manifest, errors.New("插件文件校验失败")
		}
		if isModel && kind == "apk" {
			usesInstall = true
		}
		if isModel && !validResource(kind, body) {
			return manifest, fmt.Errorf("%s：模型或 APK 资源无效", name)
		}
		if isModel || image {
			resources[name] = true
		}
		if name == coordinateMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("百分比坐标版本标记无效")
			}
			hasCoordinateMarker = true
		} else if name == restoreAppMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("应用恢复版本标记无效")
			}
			hasRestore = true
		} else if name == budgetMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("任务时限版本标记无效")
			}
			hasBudget = true
		} else if name == nestedLoopMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("嵌套循环版本标记无效")
			}
			hasNested = true
		} else if name == loopScreenMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("循环画面判定版本标记无效")
			}
			hasLoopScreenMarker = true
		} else if name == widgetV2Marker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":2}`)) {
				return manifest, errors.New("控件 V2 标记无效")
			}
			hasV2 = true
		} else if name == widgetMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("Android 控件识别版本标记无效")
			}
			hasWidgetMarker = true
		} else if name == policyMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("识别策略版本标记无效")
			}
			hasPolicy = true
		} else if name == installMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":2}`)) {
				return manifest, errors.New("APK 安装版本标记无效")
			}
			hasInstall = true
		} else if name == appTestMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("应用测试版本标记无效")
			}
			hasAppTests = true
		} else if name == interactiveMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":1}`)) {
				return manifest, errors.New("人工处理版本标记无效")
			}
			hasInteractiveMarker = true
		} else if name == agentMarker {
			if _, err := parseAgentMarker(body); err != nil {
				return manifest, err
			}
			hasAgent = true
		} else if name == runtimeMarker {
			if !bytes.Equal(bytes.TrimSpace(body), []byte(`{"version":2}`)) {
				return manifest, errors.New("运行时版本无效")
			}
			hasRuntime = true
		} else if name == displayMarker {
			var dm DisplayConfig
			if json.Unmarshal(body, &dm) != nil {
				return manifest, errors.New("分辨率适配标记无效")
			}
		} else if name == "plugin.json" {
			if json.Unmarshal(body, &manifest) != nil {
				return manifest, errors.New("plugin.json 无效")
			}
		} else if pipeline {
			var nodes map[string]json.RawMessage
			if json.Unmarshal(body, &nodes) != nil {
				return manifest, fmt.Errorf("Pipeline 文件 %s 无效", name)
			}
			for entry, raw := range nodes {
				location := name + " · " + entry
				var node struct {
					Action            string                     `json:"action"`
					CustomAction      string                     `json:"custom_action"`
					Package           string                     `json:"package"`
					CustomRecognition string                     `json:"custom_recognition"`
					Attach            map[string]json.RawMessage `json:"attach"`
				}
				if err := json.Unmarshal(raw, &node); err != nil {
					return manifest, fmt.Errorf("%s：节点格式无效", location)
				}
				if _, ok := node.Attach["autohubPolicy"]; ok {
					if name != "pipeline/workflow.json" {
						return manifest, errors.New("识别策略必须位于工作流中")
					}
					usesPolicy = true
					authored, err := readPipelineNodeWithAgent(entry, raw, false, declaresAgent)
					if err != nil {
						return manifest, err
					}
					if authored.Policy != nil && authored.Policy.Verify {
						usesRuntime = true
					}
					usesWidget = usesWidget || usesWidgetRecognition(authored)
					needsV2 = needsV2 || usesWidgetV2(authored)
				}
				if _, exists := node.Attach["autohubCoordinates"]; exists {
					authored, err := readPipelineNodeWithAgent(entry, raw, false, declaresAgent)
					if err == nil {
						err = validateRelativePositions(authored)
					}
					if err != nil || len(authored.Coordinates) == 0 || name != "pipeline/workflow.json" {
						return manifest, fmt.Errorf("%s：百分比坐标无效或文件不受支持：%v", location, err)
					}
					adaptiveNodes[entry] = authored
				}
				if node.CustomRecognition == nestedRecognition || node.CustomRecognition == loopScreenRecognition {
					if name != "pipeline/workflow.json" || node.Action != "DoNothing" {
						return manifest, fmt.Errorf("%s：循环画面判定位置无效", location)
					}
					if node.CustomRecognition == nestedRecognition {
						usesNested = true
					} else {
						usesLoopScreen = true
					}
					recognitionNodes[entry] = WorkflowNode{ID: entry, Recognition: "Custom"}
					entries[entry] = true
					continue
				}
				switch node.Action {
				case "Custom":
					authored, err := readPipelineNodeWithAgent(entry, raw, false, declaresAgent)
					if err == nil && name == "pipeline/workflow.json" {
						if authored.Action == "VerifyChange" || authored.Launch != nil {
							usesRuntime = true
						}
						if authored.Action == "RestoreApp" || (authored.Action == "StartApp" && authored.Launch != nil) {
							usesRestore = true
						} else if isAppTest(authored.Action) {
							usesAppTests = true
							usesInstall = usesInstall || authored.Install != nil
						} else if authored.Intervention != nil {
							usesInteractive = true
						} else if authored.Action == "VerifyChange" || authored.Action == "Sleep" || authored.Action == "AIAct" || authored.Action == "SetVariable" || authored.Action == "WakeUp" || authored.Action == "ScreenOff" || authored.Action == "ClearInput" || authored.Action == "TypeKeys" || authored.Action == "WebView" || authored.Action == "HttpRequest" || authored.Action == "SharedVar" {
						} else if strings.TrimSpace(node.CustomAction) != "" {
							usesAgentCustom = true
						} else {
							return manifest, errors.New("不支持的自定义动作")
						}
					} else if strings.TrimSpace(node.CustomAction) != "" {
						usesAgentCustom = true
					} else {
						return manifest, fmt.Errorf("%s：自定义动作无效：%v", location, err)
					}
				case "", "DoNothing", "Click", "Swipe", "Screencap", "LongPress", "ClickKey", "Key", "InputText", "MultiSwipe", "StopTask", "TouchDown", "TouchMove", "TouchUp", "Shell", "Command":
				case "StartApp", "StopApp":
					if !validAndroidPackage(node.Package) {
						return manifest, fmt.Errorf("%s · %s：请填写有效的 Android 应用包名", name, entry)
					}
				default:
					return manifest, fmt.Errorf("试点环境不支持 Pipeline 动作 %s", node.Action)
				}
				reco, err := validateZIPRecognition(raw, location, required, 0)
				if err != nil {
					return manifest, err
				}
				if reco.CustomRecognition != "" {
					usesAgentCustom = true
				}
				usesWidget = usesWidget || usesWidgetRecognition(reco)
				needsV2 = needsV2 || usesWidgetV2(reco)
				reco.ID = entry
				recognitionNodes[entry] = reco
				entries[entry] = true
			}
		}
	}
	if usesAgentCustom && !hasAgent {
		return manifest, errors.New("使用了外部自定义识别或动作，但插件缺少 Python Agent（autohub-agent-v1.json）")
	}
	if hasCoordinateMarker != (len(adaptiveNodes) != 0) {
		return manifest, errors.New("百分比坐标与插件版本标记不匹配")
	}
	if hasWidgetMarker != usesWidget || hasV2 != needsV2 {
		return manifest, errors.New("Android 控件识别与插件版本标记不匹配")
	}
	if hasPolicy != usesPolicy {
		return manifest, errors.New("识别策略版本标记与 Pipeline 不一致")
	}
	if hasInstall != usesInstall {
		return manifest, errors.New("APK 安装来源版本不匹配")
	}
	if hasAppTests != usesAppTests {
		return manifest, errors.New("应用测试版本标记与 Pipeline 不一致")
	}
	if hasInteractiveMarker != usesInteractive {
		return manifest, errors.New("人工处理版本标记与 Pipeline 不一致")
	}
	if hasRuntime != usesRuntime {
		return manifest, errors.New("操作验证能力标记与插件内容不一致")
	}
	if hasRestore != usesRestore {
		return manifest, errors.New("应用恢复标记与配置不匹配")
	}
	if hasBudget != (manifest.BudgetSeconds > 0) {
		return manifest, errors.New("任务时限标记与配置不匹配")
	}
	if hasNested != usesNested {
		return manifest, errors.New("嵌套循环标记与流程不匹配")
	}
	if hasLoopScreenMarker != usesLoopScreen {
		return manifest, errors.New("循环画面判定与插件版本标记不匹配")
	}
	for key, location := range required {
		if resources[key] {
			continue
		}
		// Raw Pipeline archives can point template recognition at an image directory.
		if strings.HasPrefix(key, "image/") {
			prefix := strings.TrimRight(key, "/") + "/"
			found := false
			for name := range resources {
				if strings.HasPrefix(name, prefix) {
					found = true
					break
				}
			}
			if found {
				continue
			}
		}
		return manifest, fmt.Errorf("%s：找不到识别资源 %s", location, key)
	}
	if err := validateRecognitionReferences(recognitionNodes); err != nil {
		return manifest, err
	}
	if err := validateManifest(manifest); err != nil {
		return manifest, err
	}
	for _, action := range manifest.Tasks {
		if !entries[action.Entry] {
			return manifest, fmt.Errorf("缺少 Pipeline 入口 %s", action.Entry)
		}
	}
	if hasNested || hasPolicy || hasAppTests || hasCoordinateMarker || hasLoopScreenMarker || hasInteractiveMarker || hasWidgetMarker {
		if _, _, err := importWorkflow(data); err != nil {
			return manifest, err
		}
	}
	return manifest, nil
}

func versionLess(a, b string) bool {
	from, to := strings.Split(a, "."), strings.Split(b, ".")
	for i := range 3 {
		left, _ := strconv.Atoi(from[i])
		right, _ := strconv.Atoi(to[i])
		if left != right {
			return left < right
		}
	}
	return false
}

func (s *server) savePlugin(c *gin.Context) {
	var manifest Manifest
	c.Request.Body = httpMax(c, 64<<10)
	if c.ShouldBindJSON(&manifest) != nil || manifest.ID != c.Param("id") {
		fail(c, 400, "插件标识无效")
		return
	}
	if err := validateManifest(manifest); err != nil {
		fail(c, 400, err.Error())
		return
	}
	plugin := Plugin{ID: manifest.ID, Draft: encoded(manifest)}
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&plugin)
		if result.Error != nil || result.RowsAffected == 1 {
			return result.Error
		}
		if err := lockPlugin(tx, manifest.ID); err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&WorkflowDraft{}).Where("plugin_id = ?", manifest.ID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("请在节点编辑器中修改在线草稿")
		}
		return tx.Model(&plugin).Update("draft", plugin.Draft).Error
	})
	if report(c, err) {
		return
	}
	c.JSON(200, plugin)
}

func readPackage(c *gin.Context, expectedID string, consume bool) (Manifest, []byte, bool) {
	var data []byte
	var err error
	uploadID := strings.TrimSpace(c.GetHeader("X-Upload-Id"))
	if uploadID == "" {
		uploadID = strings.TrimSpace(c.Query("uploadId"))
	}
	if uploadID != "" {
		path, _, _, clean, acqErr := acquireChunkedUpload(uploadID, consume)
		if acqErr != nil {
			fail(c, 400, acqErr.Error())
			return Manifest{}, nil, false
		}
		defer clean()
		data, err = os.ReadFile(path)
		if err != nil {
			fail(c, 500, "无法读取已合并的插件包")
			return Manifest{}, nil, false
		}
	} else {
		data, err = io.ReadAll(c.Request.Body)
		if err != nil {
			fail(c, 400, "插件包无法读取")
			return Manifest{}, nil, false
		}
	}
	manifest, err := validateArchive(data)
	if err != nil {
		fail(c, 400, err.Error())
		return Manifest{}, nil, false
	}
	if expectedID != "" && manifest.ID != expectedID {
		fail(c, 400, "包内插件标识不匹配")
		return Manifest{}, nil, false
	}
	return manifest, data, true
}

func (s *server) inspectPlugin(c *gin.Context) {
	manifest, _, ok := readPackage(c, c.Query("pluginId"), false)
	if !ok {
		return
	}
	if _, err := previousVersion(s.db.WithContext(c.Request.Context()), manifest); report(c, err) {
		return
	}
	c.JSON(200, manifest)
}

func (s *server) publish(c *gin.Context) { s.storePackage(c, c.Param("id"), false) }

func (s *server) importPlugin(c *gin.Context) { s.storePackage(c, c.Query("pluginId"), true) }

// previousVersion validates ordering and returns the newest released manifest, if any.
func previousVersion(tx *gorm.DB, manifest Manifest) (Version, error) {
	var versions []Version
	if err := tx.Select("version", "manifest").Where("plugin_id = ?", manifest.ID).Find(&versions).Error; err != nil {
		return Version{}, err
	}
	var latest Version
	for _, existing := range versions {
		if !versionLess(existing.Version, manifest.Version) {
			return Version{}, badRequest("发布版本必须高于已发布版本")
		}
		if latest.Version == "" || versionLess(latest.Version, existing.Version) {
			latest = existing
		}
	}
	return latest, nil
}

func (s *server) storePackage(c *gin.Context, expectedID string, fromArchive bool) {
	manifest, data, ok := readPackage(c, expectedID, true)
	if !ok {
		return
	}
	version := s.signedVersion(manifest, data)
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if fromArchive {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&Plugin{ID: manifest.ID, Draft: version.Manifest}).Error; err != nil {
				return err
			}
		}
		var plugin Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&plugin, "id = ?", manifest.ID).Error; err != nil {
			return err
		}
		var draft Manifest
		if err := json.Unmarshal(plugin.Draft, &draft); err != nil {
			return err
		}
		if !fromArchive && !reflect.DeepEqual(draft, manifest) {
			return badRequest("包内清单与草稿不一致")
		}
		latest, err := previousVersion(tx, manifest)
		if err != nil {
			return err
		}
		var workflowCount int64
		if err := tx.Model(&WorkflowDraft{}).Where("plugin_id = ?", manifest.ID).Count(&workflowCount).Error; err != nil {
			return err
		}
		if !fromArchive && workflowCount > 0 {
			return workflowConflict("请在节点编辑器中发布，或使用上传插件 ZIP")
		}
		if fromArchive && latest.Version != "" && workflowCount == 0 {
			var previous Manifest
			if err := json.Unmarshal(latest.Manifest, &previous); err != nil {
				return err
			}
			if reflect.DeepEqual(draft, previous) {
				if err := tx.Model(&plugin).Update("draft", version.Manifest).Error; err != nil {
					return err
				}
			}
		}
		return tx.Create(&version).Error
	})
	if report(c, err) {
		return
	}
	go s.autoUpdatePluginOnDevices(manifest.ID, manifest.Version)
	c.JSON(201, version)
}

func (s *server) signedVersion(manifest Manifest, data []byte) Version {
	return Version{PluginID: manifest.ID, Version: manifest.Version, Manifest: encoded(manifest), Archive: data,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(s.key, data))}
}

func (s *server) download(c *gin.Context) {
	var version Version
	if report(c, s.db.First(&version, "plugin_id = ? AND version = ?", c.Param("id"), c.Param("version")).Error) {
		return
	}
	if archiveNeedsCoordinates(version.Archive) && c.GetHeader(coordinateCapabilityHeader) != coordinateCapability {
		fail(c, 409, "该插件使用百分比坐标，请升级 Android AutoHub")
		return
	}
	if archiveHasMarker(version.Archive, runtimeMarker) && c.GetHeader(runtimeHeader) != "2" {
		fail(c, 409, "应用启动等待或操作验证需要新版 Android AutoHub")
		return
	}
	if archiveHasMarker(version.Archive, restoreAppMarker) && c.GetHeader(restoreAppHeader) != "1" {
		fail(c, 409, "恢复应用需要新版 Android AutoHub")
		return
	}
	if archiveHasMarker(version.Archive, budgetMarker) && c.GetHeader("X-AutoHub-Budget") != "1" {
		fail(c, 409, "该插件设置了任务总时限，请升级 Android AutoHub")
		return
	}
	if archiveHasMarker(version.Archive, nestedLoopMarker) && c.GetHeader(nestedHeader) != "1" {
		fail(c, 409, "该插件使用嵌套循环，请升级 Android AutoHub")
		return
	}
	if archiveHasMarker(version.Archive, loopScreenMarker) && c.GetHeader(loopScreenCapabilityHeader) != "1" {
		fail(c, 409, "该插件使用循环画面判定，请升级 Android AutoHub")
		return
	}
	if archiveHasMarker(version.Archive, policyMarker) && c.GetHeader(policyHeader) != "1" {
		fail(c, 409, "请升级到支持识别策略的 Android 客户端")
		return
	}
	if archiveHasMarker(version.Archive, installMarker) && c.GetHeader(installHeader) != "2" {
		fail(c, 409, "请升级支持远程及插件 APK 安装的 Android 客户端")
		return
	}
	if archiveHasMarker(version.Archive, appTestMarker) && c.GetHeader(appTestHeader) != "1" {
		fail(c, 409, "请升级到支持应用测试的 Android 客户端")
		return
	}
	if archiveHasMarker(version.Archive, interactiveMarker) && c.GetHeader(interactiveHeader) != interactiveVersion {
		fail(c, 409, "该插件使用人工处理或二维码通知，请升级 Android AutoHub")
		return
	}
	if archiveHasMarker(version.Archive, widgetV2Marker) && c.GetHeader("X-AutoHub-Widget-V2") != "1" {
		fail(c, 409, "请升级到支持控件 V2 的 Android 客户端")
		return
	}
	if archiveHasMarker(version.Archive, widgetMarker) && c.GetHeader(widgetCapabilityHeader) != "1" {
		fail(c, 409, widgetUpgradeMessage)
		return
	}
	c.Header("X-AutoHub-Signature", version.Signature)
	c.Data(200, "application/zip", version.Archive)
}

func archiveNeedsCoordinates(data []byte) bool {
	return archiveHasMarker(data, coordinateMarker)
}

func archiveHasMarker(data []byte, marker string) bool {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	for _, file := range archive.File {
		if file.Name == marker {
			return true
		}
	}
	return false
}
