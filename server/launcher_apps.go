package main

import (
	"bytes"
	"image/png"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
)

const launcherHeader = "X-AutoHub-Launcher-Apps"

type launcherApp struct {
	Test       bool   `json:"test,omitempty"`
	APK        bool   `json:"apk,omitempty"`
	NoLauncher bool   `json:"noLauncher,omitempty"`
	Name       string `json:"name"`
	Package    string `json:"package"`
	Icon       []byte `json:"icon,omitempty"`
}

type launcherResult struct {
	AppTests  bool          `json:"appTests,omitempty"`
	Apps      []launcherApp `json:"apps"`
	Truncated bool          `json:"truncated,omitempty"`
	Error     bool          `json:"error,omitempty"`
}

type launcherRequest struct {
	id    string
	reply chan launcherResult
}

// One transient request per connected phone. Never persist inventories or icons.
type launcherPeer struct {
	runtimeV2  bool
	restoreApp bool
	policies   bool
	appTests   bool
	installV2  bool
	send       chan string
	done       chan struct{}
	pending    atomic.Pointer[launcherRequest]
}

func (s *server) listLauncherApps(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var device Device
	if report(c, s.db.First(&device, "id = ? AND revoked = false", c.Param("device")).Error) {
		return
	}
	if !available(device) {
		fail(c, 409, "设备离线")
		return
	}
	value, ok := s.launchers.Load(device.ID)
	if !ok {
		fail(c, 409, "设备未连接或不支持应用列表，请更新 Android 客户端并重新连接")
		return
	}
	peer := value.(*launcherPeer)
	req := &launcherRequest{id: randomID(), reply: make(chan launcherResult, 1)}
	if !peer.pending.CompareAndSwap(nil, req) {
		fail(c, 409, "设备正在读取应用列表，请稍后重试")
		return
	}
	defer peer.pending.CompareAndSwap(req, nil)
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	send := peer.send
	for {
		select {
		case send <- req.id:
			send = nil
		case result := <-req.reply:
			if result.Error {
				fail(c, 502, "设备无法读取应用列表")
			} else {
				result.AppTests = peer.appTests
				c.JSON(200, result)
			}
			return
		case <-c.Request.Context().Done():
			return
		case <-peer.done:
			fail(c, 409, "设备连接已断开")
			return
		case <-timer.C:
			fail(c, 504, "获取应用列表超时，请重试")
			return
		}
	}
}

func (s *server) finishLauncherApps(c *gin.Context) {
	value, ok := s.launchers.Load(c.GetString("device"))
	if !ok {
		c.Status(404)
		return
	}
	req := value.(*launcherPeer).pending.Load()
	if req == nil || req.id != c.Param("request") {
		c.Status(404)
		return
	}
	var result launcherResult
	c.Request.Body = httpMax(c, 8<<20)
	if c.ShouldBindJSON(&result) != nil || len(result.Apps) > 500 || (!result.Error && result.Apps == nil) {
		result = launcherResult{Error: true}
	}
	apps := result.Apps[:0]
	for _, app := range result.Apps {
		if !validAndroidPackage(app.Package) || len(app.Name) > 512 {
			continue
		}
		if len(app.Icon) > 0 {
			cfg, err := png.DecodeConfig(bytes.NewReader(app.Icon))
			if err != nil || len(app.Icon) > 10240 || cfg.Width > 64 || cfg.Height > 64 {
				app.Icon = nil
			}
		}
		apps = append(apps, app)
	}
	result.Apps = apps
	select {
	case req.reply <- result:
		c.Status(204)
	default:
		c.Status(409)
	}
}
