package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	maxSelfUpdateAPKBytes = 256 << 20
	minSelfUpdateAPKBytes = 100_000
	selfUpdateAPKTTL      = 10 * time.Minute
	selfUpdateFilePrefix  = "autohub-selfupdate-"
)

type stagedSelfUpdate struct {
	token     string
	deviceID  string
	commandID string
	path      string
	createdAt time.Time
}

var (
	selfUpdateMu      sync.Mutex
	selfUpdateUploads = map[string]*stagedSelfUpdate{}
	selfUpdateInit    sync.Once
)

func cleanupStaleSelfUpdateFiles() {
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, selfUpdateFilePrefix) && strings.HasSuffix(name, ".apk") {
			_ = os.Remove(filepath.Join(os.TempDir(), name))
		}
	}
}

func removeStagedSelfUpdate(token string) {
	selfUpdateMu.Lock()
	entry := selfUpdateUploads[token]
	delete(selfUpdateUploads, token)
	selfUpdateMu.Unlock()
	if entry != nil && entry.path != "" {
		_ = os.Remove(entry.path)
	}
}

func cleanupDeviceSelfUpdates(deviceID string) {
	var paths []string
	selfUpdateMu.Lock()
	for token, entry := range selfUpdateUploads {
		if entry.deviceID == deviceID {
			paths = append(paths, entry.path)
			delete(selfUpdateUploads, token)
		}
	}
	selfUpdateMu.Unlock()
	for _, p := range paths {
		if p != "" {
			_ = os.Remove(p)
		}
	}
}

func (s *server) uploadSelfUpdateDevice(c *gin.Context) {
	noStore(c)
	selfUpdateInit.Do(cleanupStaleSelfUpdateFiles)
	deviceID := strings.TrimSpace(c.Param("device"))

	var src io.ReadCloser
	var filename string
	var fileSize int64
	var cleanupUpload = func() {}
	defer func() { cleanupUpload() }()

	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type"))), "application/json") {
		var in struct {
			UploadID string `json:"uploadId"`
		}
		if err := c.ShouldBindJSON(&in); err != nil || strings.TrimSpace(in.UploadID) == "" {
			fail(c, 400, "请提供有效的分片上传 uploadId")
			return
		}
		path, name, sz, clean, err := acquireChunkedUpload(in.UploadID, true)
		if err != nil {
			fail(c, 400, err.Error())
			return
		}
		cleanupUpload = clean
		f, err := os.Open(path)
		if err != nil {
			fail(c, 500, "无法读取已合并的 APK 文件")
			return
		}
		src = f
		filename = name
		fileSize = sz
	} else {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSelfUpdateAPKBytes+4<<20)
		fh, err := c.FormFile("file")
		if err != nil {
			fail(c, 400, "请上传有效的 .apk 安装包")
			return
		}
		f, err := fh.Open()
		if err != nil {
			fail(c, 400, "无法读取上传的 APK 文件")
			return
		}
		src = f
		filename = fh.Filename
		fileSize = fh.Size
	}
	defer src.Close()

	if !strings.HasSuffix(strings.ToLower(strings.TrimSpace(filename)), ".apk") {
		fail(c, 400, "仅支持上传 .apk 安装包")
		return
	}
	if fileSize < minSelfUpdateAPKBytes || fileSize > maxSelfUpdateAPKBytes {
		fail(c, 400, "APK 文件大小无效（需在 100KB 至 256MB 之间）")
		return
	}

	var header [4]byte
	if _, err := io.ReadFull(src, header[:]); err != nil || !bytes.Equal(header[:], []byte{'P', 'K', 0x03, 0x04}) {
		fail(c, 400, "上传的文件不是有效的 APK（ZIP）安装包")
		return
	}

	tmp, err := os.CreateTemp("", selfUpdateFilePrefix+"*.apk")
	if err != nil {
		fail(c, 500, "无法创建临时安装包文件")
		return
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(header[:]); err != nil {
		_ = tmp.Close()
		fail(c, 500, "写入临时安装包失败")
		return
	}
	written, err := io.Copy(tmp, io.LimitReader(src, maxSelfUpdateAPKBytes))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil || written+4 < minSelfUpdateAPKBytes {
		fail(c, 400, "APK 安装包保存失败或内容不完整")
		return
	}

	token := randomID()
	commandID := randomID()
	downloadPath := "/api/v1/device/self-update/" + token

	err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var device Device
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&device, "id = ? AND revoked = false", deviceID).Error; err != nil {
			return err
		}
		if !available(device) {
			return badRequest("设备离线")
		}
		var count int64
		if err := tx.Model(&Run{}).Where("device_id=? AND status IN ?", device.ID, busyStatuses).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("设备有未结束的任务，请等待任务结束后升级")
		}
		if err := tx.Model(&Command{}).Where("device_id=? AND kind='selfUpdate' AND acknowledged_at IS NULL", device.ID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return workflowConflict("已存在等待确认的升级命令")
		}
		return tx.Create(&Command{
			ID:       commandID,
			DeviceID: device.ID,
			Kind:     "selfUpdate",
			Payload:  encoded(gin.H{"url": downloadPath}),
		}).Error
	})
	if report(c, err) {
		return
	}

	cleanupTmp = false
	selfUpdateMu.Lock()
	selfUpdateUploads[token] = &stagedSelfUpdate{
		token:     token,
		deviceID:  deviceID,
		commandID: commandID,
		path:      tmpPath,
		createdAt: time.Now(),
	}
	selfUpdateMu.Unlock()

	time.AfterFunc(selfUpdateAPKTTL, func() {
		removeStagedSelfUpdate(token)
	})

	c.JSON(200, gin.H{"status": "queued", "commandId": commandID})
}

func (s *server) downloadSelfUpdateAPK(c *gin.Context) {
	noStore(c)
	token := strings.TrimSpace(c.Param("token"))
	deviceID := c.GetString("device")

	selfUpdateMu.Lock()
	entry := selfUpdateUploads[token]
	selfUpdateMu.Unlock()

	if entry == nil || entry.deviceID != deviceID {
		fail(c, 404, "升级安装包不存在或已过期")
		return
	}

	f, err := os.Open(entry.path)
	if err != nil {
		removeStagedSelfUpdate(token)
		fail(c, 404, "升级安装包已被清理")
		return
	}
	stat, statErr := f.Stat()
	if statErr != nil {
		_ = f.Close()
		removeStagedSelfUpdate(token)
		fail(c, 404, "无法读取升级安装包")
		return
	}

	c.Header("Content-Type", "application/vnd.android.package-archive")
	c.Header("Content-Disposition", `attachment; filename="autohub-update.apk"`)
	c.Status(200)
	written, copyErr := io.Copy(c.Writer, f)
	_ = f.Close()

	// Remove the staged APK immediately after the device finishes downloading it.
	if copyErr == nil && written == stat.Size() {
		removeStagedSelfUpdate(token)
	}
}
