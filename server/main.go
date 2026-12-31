package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

//go:embed schema.sql
var schema string

//go:embed workflow_schema.sql
var workflowSchema string

//go:embed workflow_models.sql
var workflowModelsSchema string

//go:embed notification_schema.sql
var notificationSchema string

//go:embed clawbot_schema.sql
var clawbotSchema string

//go:embed schedules_schema.sql
var schedulesSchema string

//go:embed ai_schema.sql
var aiSchema string

//go:embed ops_schema.sql
var opsSchema string

//go:embed ai_sessions_schema.sql
var aiSessionsSchema string

//go:embed ai_max_tokens_schema.sql
var aiMaxTokensSchema string

//go:embed orchestrations_schema.sql
var orchestrationsSchema string

//go:embed ai_providers_schema.sql
var aiProvidersSchema string

//go:embed api_keys_schema.sql
var apiKeysSchema string

type server struct {
	jobs             jobRegistry
	upstreamDownload func(context.Context, string, string, string) ([]byte, string, error)
	uninstallPeers   sync.Map
	launchers        sync.Map // device ID -> *launcherPeer
	db               *gorm.DB
	key              ed25519.PrivateKey
	admin            string
	secure           bool
	screens          screenshotStore
	interactive      interactiveStore
	widgets          widgetSnapshotStore
	ocr              ocrSnapshotStore
	remoteActions    remoteActionStore
	debug            debugHub
	clawbot          *clawbotManager
	draftDebug       draftDebugStore
	sharedVars       sharedVarHub
	orchestrator     orchestratorHub
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "keygen" {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(base64.StdEncoding.EncodeToString(key.Seed()))
		return
	}
	seed, err := base64.StdEncoding.DecodeString(os.Getenv("AUTOHUB_SIGNING_SEED"))
	if err != nil || len(seed) != ed25519.SeedSize {
		log.Fatal("AUTOHUB_SIGNING_SEED must be a base64 Ed25519 seed (generate with keygen)")
	}
	privateKey := ed25519.NewKeyFromSeed(seed)
	if len(os.Args) == 2 && os.Args[1] == "public-key" {
		der, err := x509.MarshalPKIXPublicKey(privateKey.Public())
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(base64.StdEncoding.EncodeToString(der))
		return
	}
	admin := os.Getenv("AUTOHUB_ADMIN_TOKEN")
	if len(admin) < 6 {
		log.Fatal("AUTOHUB_ADMIN_TOKEN must be at least 6 characters")
	}
	cert, key := os.Getenv("AUTOHUB_TLS_CERT"), os.Getenv("AUTOHUB_TLS_KEY")
	if (cert == "") != (key == "") {
		log.Fatal("configure both TLS files")
	}
	address := os.Getenv("AUTOHUB_ADDR")
	if address == "" {
		address = ":8080"
	}
	dsn := os.Getenv("AUTOHUB_DATABASE_URL")
	if dsn == "" {
		log.Fatal("AUTOHUB_DATABASE_URL is required")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		log.Fatalf("connect PostgreSQL: %v", err)
	}
	if err = migrate(db); err != nil {
		log.Fatalf("database migration: %v", err)
	}
	app := &server{db: db, key: privateKey, admin: admin, secure: cert != "", clawbot: newClawbotManager()}
	app.clawbot.startAll(app)
	httpServer := &http.Server{Addr: address, Handler: app.routes(os.Getenv("AUTOHUB_WEB_DIR")), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := taskStartup(ctx, db); err != nil {
		log.Fatalf("recover agent tasks: %v", err)
	}
	if err := app.restoreJobs(ctx); err != nil {
		log.Fatalf("recover background jobs: %v", err)
	}
	app.startBackgroundLoops(ctx)
	go app.publishLoop(ctx)
	go app.checkSources(ctx)
	go func() {
		<-ctx.Done()
		app.clawbot.stopAll()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
	}()
	log.Printf("AutoHub listening on %s", address)
	if cert == "" {
		err = httpServer.ListenAndServe()
	} else {
		err = httpServer.ListenAndServeTLS(cert, key)
	}
	if !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func migrate(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(760318)").Error; err != nil {
			return err
		}
		if err := tx.Exec("CREATE TABLE IF NOT EXISTS schema_migrations (version integer PRIMARY KEY)").Error; err != nil {
			return err
		}
		for index, migration := range []string{schema, workflowSchema, workflowModelsSchema, notificationSchema, clawbotSchema, schedulesSchema, aiSchema, opsSchema, aiSessionsSchema, aiMaxTokensSchema, assistTaskSchema, agentSchema, runOriginSchema, memorySchema, "ALTER TABLE ai_chat_sessions ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1", workflowHistorySchema, "ALTER TABLE commands ADD COLUMN IF NOT EXISTS result text NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS result_message text NOT NULL DEFAULT ''", retentionSchema, "ALTER TABLE devices ADD COLUMN IF NOT EXISTS client_version text NOT NULL DEFAULT '', ADD COLUMN IF NOT EXISTS connected_at timestamptz", schedulePolicySchema, healthSchema, "ALTER TABLE ai_chat_sessions ADD COLUMN IF NOT EXISTS compact jsonb", eventDeliverySchema, "ALTER TABLE project_memories ADD COLUMN IF NOT EXISTS expires_at timestamptz", "ALTER TABLE versions ADD COLUMN IF NOT EXISTS shared boolean NOT NULL DEFAULT false", aiThreadsSchema, aiSearchSettingsSchema, aiSandboxSettingsSchema, "ALTER TABLE pairing_codes ADD COLUMN IF NOT EXISTS target_device_id text NOT NULL DEFAULT ''", globalSecretsSchema, webhooksSchema, "ALTER TABLE devices ADD COLUMN IF NOT EXISTS auto_update_plugins boolean NOT NULL DEFAULT true", "ALTER TABLE schedules ADD COLUMN IF NOT EXISTS pre_hook jsonb, ADD COLUMN IF NOT EXISTS post_hook jsonb", orchestrationsSchema, "ALTER TABLE tasks ADD COLUMN IF NOT EXISTS enabled boolean NOT NULL DEFAULT true", aiProvidersSchema, upstreamSchema, jobSchema, apiKeysSchema} {
			version := index + 1
			var applied int64
			if err := tx.Table("schema_migrations").Where("version = ?", version).Count(&applied).Error; err != nil {
				return err
			}
			if applied > 0 {
				continue
			}
			for _, statement := range strings.Split(migration, ";") {
				if strings.TrimSpace(statement) != "" {
					if err := tx.Exec(statement).Error; err != nil {
						return err
					}
				}
			}
			if err := tx.Exec("INSERT INTO schema_migrations VALUES (?)", version).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func randomID() string {
	var data [16]byte
	if _, err := rand.Read(data[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(data[:])
}

func digest(value string) string {
	hashed := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hashed[:])
}
func equal(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(digest(a)), []byte(digest(b))) == 1
}
func fail(c *gin.Context, status int, message string) {
	c.AbortWithStatusJSON(status, gin.H{"error": message})
}
func internal(c *gin.Context, err error) {
	log.Printf("%s %s: %v", c.Request.Method, c.FullPath(), err)
	fail(c, 500, "服务暂时无法完成请求")
}

func (s *server) routes(web string) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	_ = r.SetTrustedProxies(nil)
	r.GET("/healthz", func(c *gin.Context) {
		sql, err := s.db.DB()
		if err != nil || sql.PingContext(c.Request.Context()) != nil {
			fail(c, 503, "数据库未连接")
			return
		}
		c.JSON(200, gin.H{"status": "ok"})
	})
	api := r.Group("/api/v1")
	api.Use(sameOrigin)
	api.POST("/session", s.login)
	api.POST("/pair", s.pairDevice)
	api.POST("/hooks/:token", s.triggerWebhook)
	api.GET("/hooks/:token", s.triggerWebhook)
	api.GET("/notifications/:receiver/socket", s.receiverSocket)
	api.POST("/interventions/:id/resolve", s.resolveIntervention)
	device := api.Group("/device", s.requireDevice)
	device.GET("/socket", s.socket)
	device.PUT("/launcher-apps/:request", s.finishLauncherApps)
	device.GET("/plugins/:id/:version", s.download)
	device.GET("/debug-packages/:id", s.downloadDraftDebugPackage)
	device.POST("/events", s.receiveEvents)
	device.POST("/commands/retired", s.retiredCommands)
	device.PUT("/runs/:id/failure-image", s.uploadFailureImage)
	device.PUT("/screenshots/:capture", s.finishScreenshot)
	device.PUT("/widget-snapshots/:snapshot", s.finishWidgetSnapshot)
	device.PUT("/ocr-snapshots/:snapshot", s.finishOcrSnapshot)
	device.PUT("/remote-actions/:id", s.finishRemoteAction)
	device.PUT("/previews/:preview", s.finishPreview)
	device.POST("/interventions", s.createIntervention)
	device.GET("/interventions/:id", s.pollIntervention)
	device.PUT("/interventions/:id", s.finishIntervention)
	device.POST("/ai/step", s.deviceAIStep)
	device.POST("/http-proxy", s.deviceHTTPProxy)
	device.PUT("/shared-vars", s.deviceSetSharedVar)
	device.GET("/shared-vars", s.deviceGetSharedVar)
	device.DELETE("/shared-vars", s.deviceDeleteSharedVar)
	device.GET("/self-update/:token", s.downloadSelfUpdateAPK)
	admin := api.Group("", s.requireAdmin, decompressGzipBody())
	admin.POST("/uploads/init", s.initChunkedUpload)
	admin.PUT("/uploads/:id/chunks/:index", s.putChunkedUploadPart)
	admin.POST("/uploads/:id/complete", s.completeChunkedUpload)
	admin.DELETE("/uploads/:id", s.abortChunkedUpload)
	admin.GET("/shared-vars", s.adminListSharedVars)
	admin.PUT("/shared-vars", s.adminSetSharedVar)
	admin.DELETE("/shared-vars", s.adminDeleteSharedVar)
	admin.GET("/orchestrations", s.listOrchestrations)
	admin.POST("/orchestrations", s.saveOrchestration)
	admin.PUT("/orchestrations/:id", s.saveOrchestration)
	admin.DELETE("/orchestrations/:id", s.deleteOrchestration)
	admin.POST("/orchestrations/:id/run", s.triggerOrchestration)
	admin.GET("/orchestration-runs", s.listOrchestrationRuns)
	admin.GET("/orchestration-runs/:id", s.getOrchestrationRun)
	admin.POST("/orchestration-runs/:id/stop", s.stopOrchestrationRunHandler)
	admin.POST("/session/refresh", s.renewSession)
	admin.DELETE("/session", func(c *gin.Context) { s.cookie(c, "", -1); c.Status(204) })
	admin.GET("/workspace", s.workspace)
	admin.GET("/notifications", s.listReceivers)
	admin.POST("/notifications", s.saveReceiver)
	admin.PUT("/notifications/:receiver", s.saveReceiver)
	admin.DELETE("/notifications/:receiver", s.deleteReceiver)
	admin.POST("/notifications/:receiver/test", s.testReceiver)
	admin.POST("/notifications/:receiver/clawbot/qr", s.clawbotCreateQR)
	admin.GET("/notifications/:receiver/clawbot/qr/:qrId", s.clawbotPollQR)
	admin.DELETE("/notifications/:receiver/clawbot/session", s.clawbotUnbind)
	admin.POST("/devices/:device/previews", s.startPreview)
	admin.POST("/devices/:device/previews/:preview/gesture", s.recordPreviewGesture)
	admin.GET("/devices/:device/previews/:preview", s.readPreview)
	admin.DELETE("/devices/:device/previews/:preview", s.endPreview)
	admin.GET("/devices/:device/interventions", s.listInterventions)
	admin.GET("/interventions/:id/image", s.interventionImage)
	admin.POST("/interventions/:id/control", s.controlIntervention)
	admin.POST("/pairing-codes", s.createPairingCode)
	admin.PUT("/plugins/:id", s.savePlugin)
	admin.GET("/plugins/:id/upstream", s.getUpstream)
	admin.POST("/plugins/:id/upstream", s.updateUpstream)
	admin.DELETE("/plugins/:id", s.deletePlugin)
	admin.GET("/devices/:device/plugins", s.inventory)
	admin.DELETE("/devices/:device/plugins/:plugin", s.uninstall)
	admin.POST("/plugins/inspect", s.inspectPlugin)
	admin.POST("/plugins/import", s.importPlugin)
	admin.POST("/plugins/import-mfw/prepare", s.prepareMfwImport)
	admin.POST("/plugins/import-mfw/inspect", s.inspectMfwProject)
	admin.POST("/devices/:device/display", s.controlDeviceDisplay)
	admin.POST("/plugins/:id/publish", s.publish)
	admin.PUT("/plugins/:id/versions/:version/sharing", s.shareVersion)
	admin.POST("/plugins/:id/versions/:version/fork", s.forkVersion)
	admin.GET("/plugins/:id/versions/:version/download", s.downloadPluginVersion)
	admin.POST("/plugins/:id/debug-run", s.startDraftDebugRun)
	admin.POST("/plugins/:id/ai-assist", s.assistWorkflowWithAI)
	admin.GET("/ai-jobs", s.allJobs)
	admin.GET("/plugins/:id/ai-tasks/:task", s.assistTask)
	admin.DELETE("/plugins/:id/ai-tasks/:task", s.controlTask)
	admin.GET("/plugins/:id/ai-tasks", s.listAssistTasks)
	admin.GET("/plugins/:id/ai-tasks/:task/events", s.taskEvents)
	admin.POST("/plugins/:id/ai-tasks/:task/input", s.controlTask)
	admin.POST("/plugins/:id/ai-tasks/:task/pause", s.controlTask)
	admin.POST("/plugins/:id/ai-tasks/:task/resume", s.assistWorkflowWithAI)
	admin.GET("/plugins/:id/memories", s.projectNotes)
	admin.POST("/plugins/:id/memories", s.projectNotes)
	admin.PUT("/plugins/:id/memories/:note", s.projectNotes)
	admin.DELETE("/plugins/:id/memories/:note", s.projectNotes)
	admin.POST("/ai/summarize", s.summarizeProject)
	admin.GET("/plugins/:id/ai-session", s.getAIChatSession)
	admin.PUT("/plugins/:id/ai-session", s.saveAIChatSession)
	admin.DELETE("/plugins/:id/ai-session", s.deleteAIChatSession)
	admin.GET("/plugins/:id/ai-sessions", s.listAIChatThreads)
	admin.POST("/plugins/:id/ai-sessions", s.createAIChatThread)
	admin.GET("/plugins/:id/ai-sessions/:sessionId", s.getAIChatThread)
	admin.PUT("/plugins/:id/ai-sessions/:sessionId", s.saveAIChatThread)
	admin.PATCH("/plugins/:id/ai-sessions/:sessionId", s.renameAIChatThread)
	admin.DELETE("/plugins/:id/ai-sessions/:sessionId", s.deleteAIChatThread)
	admin.POST("/plugins/:id/ai-sessions/:sessionId/runs", s.startAISessionRun)
	admin.POST("/plugins/:id/ai-sessions/:sessionId/input", s.steerSession)
	admin.GET("/plugins/:id/ai-sessions/:sessionId/jobs", s.sessionJobs)
	admin.GET("/plugins/:id/ai-sessions/:sessionId/jobs/:job", s.sessionJobs)
	admin.GET("/plugins/:id/ai-sessions/:sessionId/jobs/:job/frame", s.sessionJobs)
	admin.POST("/plugins/:id/ai-sessions/:sessionId/jobs/:job", s.controlJob)
	admin.GET("/plugins/:id/ai-sessions/:sessionId/stream", s.streamAISessionRun)
	admin.POST("/plugins/:id/ai-sessions/:sessionId/stop", s.stopAISessionRun)
	admin.GET("/ai/providers", s.listAIProviders)
	admin.POST("/ai/providers", s.saveAIProvider)
	admin.PUT("/ai/providers/:id", s.saveAIProvider)
	admin.DELETE("/ai/providers/:id", s.deleteAIProvider)
	admin.POST("/ai/providers/:id/models", s.addAIProviderModel)
	admin.POST("/ai/providers/fetch-models", s.fetchAIProviderModels)
	admin.POST("/ai/providers/:id/fetch-models", s.fetchAIProviderModels)
	admin.GET("/ai/configs", s.listAIConfigs)
	admin.POST("/ai/configs", s.saveAIConfig)
	admin.PUT("/ai/configs/:id", s.saveAIConfig)
	admin.DELETE("/ai/configs/:id", s.deleteAIConfig)
	admin.POST("/ai/configs/:id/test", s.testAIConfig)
	admin.GET("/ai/search-config", s.getAISearchConfig)
	admin.PUT("/ai/search-config", s.saveAISearchConfig)
	admin.POST("/ai/search-config/test", s.testAISearchConfig)
	admin.GET("/ai/sandbox-config", s.getAISandboxConfig)
	admin.GET("/ai/media/:id", s.getAIMedia)
	admin.PUT("/ai/sandbox-config", s.saveAISandboxConfig)
	admin.POST("/ai/sandbox-config/test", s.testAISandboxConfig)
	admin.GET("/secrets", s.listGlobalSecrets)
	admin.POST("/secrets", s.saveGlobalSecret)
	admin.PUT("/secrets/:name", s.saveGlobalSecret)
	admin.DELETE("/secrets/:name", s.deleteGlobalSecret)
	admin.GET("/webhooks", s.listWebhooks)
	admin.POST("/webhooks", s.saveWebhook)
	admin.PUT("/webhooks/:id", s.saveWebhook)
	admin.DELETE("/webhooks/:id", s.deleteWebhook)
	admin.POST("/webhooks/:id/rotate", s.rotateWebhookToken)
	admin.PUT("/devices/:device/auto-update", s.updateDeviceAutoUpdate)
	admin.GET("/settings/retention", s.retention)
	admin.PUT("/settings/retention", s.retention)
	admin.POST("/settings/retention/preview", s.retention)
	admin.GET("/backup/project", s.exportProject)
	admin.POST("/backup/project", s.restoreProject)
	admin.GET("/backup/export", s.exportConfigBackup)
	admin.POST("/backup/import", s.importConfigBackup)
	admin.GET("/alerts/offline", s.getOfflineAlert)
	admin.PUT("/alerts/offline", s.saveOfflineAlert)
	workflow := admin.Group("/plugins/:id/workflow")
	admin.POST("/workflows/json/snippet", s.readWorkflowSnippet)
	admin.POST("/workflows/json/export", s.exportWorkflowJSON)
	admin.POST("/workflows/json/apply", s.applyWorkflowJSON)
	workflow.GET("", s.getWorkflow)
	workflow.GET("/history", s.workflowHistory)
	workflow.POST("/restore", s.restoreDraft)
	workflow.PUT("", s.saveWorkflow)
	workflow.POST("/convert", s.convertWorkflow)
	workflow.POST("/validate", s.validateWorkflow)
	workflow.POST("/publish", s.publishWorkflow)
	workflow.GET("/export", s.exportWorkflowArchive)
	workflow.GET("/images", s.getWorkflowImage)
	workflow.POST("/images", s.addWorkflowImage)
	workflow.DELETE("/images", s.deleteWorkflowImage)
	workflow.POST("/models", s.addWorkflowModel)
	workflow.DELETE("/models", s.deleteWorkflowModel)
	admin.PATCH("/devices/:device", s.renameDevice)
	admin.DELETE("/devices/:device", s.removeDevice)
	admin.POST("/devices/:device/install", s.install)
	admin.POST("/devices/batch-install", s.batchInstallPlugin)
	admin.POST("/devices/:device/self-update", s.selfUpdateDevice)
	admin.POST("/devices/:device/self-update/upload", s.uploadSelfUpdateDevice)
	admin.GET("/devices/:device/self-update", s.updateStatus)
	admin.POST("/devices/:device/widget-snapshots", s.startWidgetSnapshot)
	admin.POST("/devices/:device/webview-dom", s.captureWebViewDom)
	admin.GET("/devices/:device/widget-snapshots/:snapshot", s.readWidgetSnapshot)
	admin.DELETE("/devices/:device/widget-snapshots/:snapshot", s.deleteWidgetSnapshot)
	admin.POST("/devices/:device/ocr-snapshots", s.startOcrSnapshot)
	admin.GET("/devices/:device/ocr-snapshots/:snapshot", s.readOcrSnapshot)
	admin.DELETE("/devices/:device/ocr-snapshots/:snapshot", s.deleteOcrSnapshot)
	admin.POST("/devices/:device/launcher-apps", s.listLauncherApps)
	admin.POST("/devices/:device/screenshots", s.startScreenshot)
	admin.POST("/devices/:device/screenshot-sync", s.captureScreenshotSyncHandler)
	admin.POST("/devices/:device/actions", s.externalDeviceAction)
	admin.POST("/devices/:device/shell", s.externalDeviceShell)
	admin.GET("/devices/:device/runtime", s.externalDeviceRuntime)
	admin.GET("/api-keys", s.listAPIKeys)
	admin.POST("/api-keys", s.saveAPIKey)
	admin.PUT("/api-keys/:id", s.saveAPIKey)
	admin.POST("/api-keys/:id/rotate", s.rotateAPIKey)
	admin.DELETE("/api-keys/:id", s.deleteAPIKey)
	admin.GET("/openapi.json", s.openAPISpec)
	admin.POST("/mcp", s.handleMCP)
	admin.GET("/screenshots/:capture", s.screenshotStatus)
	admin.GET("/screenshots/:capture/image", s.screenshotImage)
	admin.POST("/tasks", s.saveTask)
	admin.POST("/tasks/batch", s.saveTasksBatch)
	admin.PUT("/tasks/:id", s.saveTask)
	admin.PATCH("/tasks/:id/enabled", s.toggleTaskEnabled)
	admin.POST("/tasks/:id/copy", s.copyTaskToDevices)
	admin.DELETE("/tasks/:id", s.deleteTask)
	admin.GET("/runs", s.runHistory)
	admin.POST("/runs", s.startRun)
	admin.POST("/runs/stop-all", s.stopAllRuns)
	admin.POST("/runs/:id/rerun", s.rerunRun)
	admin.DELETE("/runs", s.deleteRuns)
	admin.DELETE("/runs/:id", s.deleteRun)
	admin.GET("/runs/:id/failure-image", s.readFailureImage)
	admin.POST("/runs/:id/ai-diagnose", s.diagnoseRunWithAI)
	admin.GET("/schedules", s.listSchedules)
	admin.GET("/schedules/calendar", s.scheduleCalendar)
	admin.POST("/schedules/group", s.scheduleGroup)
	admin.POST("/schedules", s.saveSchedule)
	admin.PUT("/schedules/:id", s.saveSchedule)
	admin.DELETE("/schedules/:id", s.deleteSchedule)
	admin.POST("/schedules/:id/run", s.triggerScheduleNow)
	admin.POST("/runs/:id/stop", s.stopRun)
	admin.POST("/runs/:id/verify-idle", s.verifyIdleHandler)
	admin.GET("/runs/:id/debug", s.debugRun)
	admin.POST("/runs/:id/debug", s.debugRun)
	admin.GET("/runs/:id/events", s.runEvents)
	admin.GET("/activity", s.activity)
	admin.GET("/events", s.stream)
	s.registerDashboardRoutes(admin)
	s.registerDiagnosticsRoutes(admin)
	if web != "" {
		r.NoRoute(func(c *gin.Context) {
			if strings.HasPrefix(c.Request.URL.Path, "/api/") {
				fail(c, 404, "接口不存在")
				return
			}
			c.FileFromFS(c.Request.URL.Path, http.Dir(web))
		})
	}
	return r
}

func sameOrigin(c *gin.Context) {
	if extractAPIKeyHeader(c) != "" {
		c.Next()
		return
	}
	if origin := c.GetHeader("Origin"); origin != "" {
		parsed, err := url.Parse(origin)
		if err != nil || parsed.Host != c.Request.Host {
			fail(c, 403, "请求来源不匹配")
			return
		}
	}
	c.Next()
}

func (s *server) cookie(c *gin.Context, value string, age int) {
	c.SetSameSite(http.SameSiteStrictMode)
	c.SetCookie("autohub_session", value, age, "/api/v1", "", s.secure, true)
}

func (s *server) sessionToken() string { return digest("AutoHub session:" + s.admin) }

func (s *server) login(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	var body struct {
		Token string `json:"token"`
	}
	if c.ShouldBindJSON(&body) != nil || !equal(body.Token, s.admin) {
		fail(c, 401, "管理员令牌无效")
		return
	}
	s.renewSession(c)
}

// Called only after successful login or through requireAdmin on explicit activity.
// Passive workspace polling and event streams must not extend an idle session.
func (s *server) renewSession(c *gin.Context) {
	s.cookie(c, s.sessionToken(), 8*60*60)
	c.Status(204)
}

func (s *server) requireAdmin(c *gin.Context) {
	if token := extractAPIKeyHeader(c); token != "" {
		if s.authenticateAPIKey(c, token) {
			c.Next()
		}
		return
	}
	session, _ := c.Cookie("autohub_session")
	if !equal(session, s.sessionToken()) {
		fail(c, 401, "请先登录")
		return
	}
	c.Next()
}

func (s *server) requireDevice(c *gin.Context) {
	token, found := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
	var device Device
	if !found || token == "" {
		fail(c, 401, "设备凭证无效")
		return
	}
	err := s.db.Where("token_hash = ?", digest(token)).First(&device).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		internal(c, err)
		return
	}
	if device.Revoked {
		c.Header("X-AutoHub-Pairing", "revoked")
	}
	if err != nil || device.Revoked {
		fail(c, 401, "设备凭证无效")
		return
	}
	c.Set("device", device.ID)
	c.Next()
}
