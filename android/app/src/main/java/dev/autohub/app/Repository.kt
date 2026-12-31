package dev.autohub.app

import android.os.ParcelFileDescriptor
import android.content.Context
import android.content.Intent
import android.os.SystemClock
import android.util.Base64
import androidx.room.withTransaction
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.isActive
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.asRequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.time.Instant
import java.time.OffsetDateTime
import java.util.UUID
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

class Repository(private val context: Context) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val database = LocalDatabase.create(context)
    private val store = database.records()
    private val packages = Packages(context)
    val maa = MaaConnection(context)
    private val client = OkHttpClient.Builder().connectTimeout(8, TimeUnit.SECONDS).readTimeout(12, TimeUnit.SECONDS).build()
    private val interactiveClient = client.newBuilder().callTimeout(2500, TimeUnit.MILLISECONDS).retryOnConnectionFailure(false).build()
    private var previewJob: Job? = null
    private val incoming = Channel<JSONObject>(64)
    private val runLock = Mutex()
    @Volatile private var observedRun: String? = null
    private val syncLock = Mutex()
    // Durable source remains Room. Rebuild once on startup and drop only the
    // acknowledged sequence, never a newer event appended during an upload.
    private val pendingRuns = java.util.concurrent.ConcurrentHashMap<String, Int>()
    private val syncScheduled = AtomicBoolean(false)
    private val recordLock = Mutex()
    private fun scheduleSync() {
        if (!connected.value || !syncScheduled.compareAndSet(false,true)) return
        scope.launch {
            try { sync() } finally { syncScheduled.set(false) }
        }
    }
    private val ready = Mutex(locked = true)
    private val stopRequested = AtomicBoolean(false)
    private val connection = Any()
    private var enabled = false
    @Volatile private var credentials: JSONObject? = null
    @Volatile private var socket: WebSocket? = null
    @Volatile private var lastNode = ""
    @Volatile private var lastEventMillis = 0L
    @Volatile private var activeRun: String? = null

    val connected = MutableStateFlow(false)
    val paired = MutableStateFlow(false)
    val installed = MutableStateFlow<List<JSONObject>>(emptyList())
    val history = MutableStateFlow<List<JSONObject>>(emptyList())
    val plans = MutableStateFlow<List<JSONObject>>(emptyList())
    val taskCounts = MutableStateFlow<Map<String, Int>>(emptyMap())
    val notice = MutableStateFlow("")
    val pendingEvents = MutableStateFlow(0)
    val syncIssue = MutableStateFlow("")
    val updateStage = MutableStateFlow("")
    val lastFailure = MutableStateFlow<JSONObject?>(null)
    private val unsent = java.util.concurrent.ConcurrentHashMap<String,Int>()
    fun connectionLabel() = credentials?.let { it.optString("base") + " · " + it.optString("deviceId") }.orEmpty()
    fun retryUpload() = scheduleSync()
    private fun trackPending(key: String, run: JSONObject) {
        val events = run.getJSONArray("events").length()
        val eligible = credentials != null && (!run.has("owner") || run.optString("owner") == credentials?.optString("deviceId"))
        val remaining = events - run.optInt("synced")
        if (eligible && remaining > 0) {
            unsent[key] = remaining
            pendingRuns[key] = events
        } else {
            unsent.remove(key)
            pendingRuns.remove(key)
        }
        pendingEvents.value = unsent.values.sum()
    }

    init {
        scope.launch {
            try {
                runCatching { File(context.cacheDir, "autohub-update.apk").delete() }
                credentials = store.get("credentials")?.let(::JSONObject)
                paired.value = credentials != null
                for (saved in store.list("run:")) {
                    val run = JSONObject(saved.value)
                    if (run.has("owner") && run.optString("owner") != credentials?.optString("deviceId")) continue
                    trackPending(saved.key, run)
                    if (run.optString("status") == "failed") lastFailure.value = run
                    history.value = listOf(run)
                    if (run.optString("status") == "running") record(run.getString("id"), "failed", run.optInt("currentItem"), run.optInt("progress"), "应用进程已重启，执行已中断")
                }
                refresh()
                if (DisplayAdapter.hasPendingRecovery(context)) {
                    runCatching { DisplayAdapter.recoverIfNeeded(context, maa) }.onFailure { syncIssue.value = "显示恢复失败：${it.message}" }
                }
            } finally { ready.unlock() }
        }
        scope.launch {
            ready.withLock { }
            for (message in incoming) {
                runCatching { handle(message) }.onFailure { notice.value = it.message ?: "设备操作失败" }
            }
        }
        scope.launch {
            ready.withLock { }
            while (true) {
                delay(15 * 60_000L)
                if (connected.value) runCatching { compactReceipts() }
            }
        }
        scope.launch {
            while (true) {
                delay(5000)
                if (connected.value) sync()
            }
        }
    }

    // Retain a local replay window even for commands the server has retired.
    private suspend fun compactReceipts() {
        val owner = credentials?.optString("deviceId") ?: return
        val keys = store.commandKeys(512)
        if (keys.isEmpty()) return
        val ids = keys.map { it.removePrefix("command:") }
        val payload = JSONObject().put("ids", JSONArray(ids))
        val request = deviceRequest("/commands/retired").post(payload.toString().toRequestBody(JSON_TYPE)).build()
        val retired = client.newCall(request).execute().use { JSONObject(body(it)).getJSONArray("ids") }
        if (credentials?.optString("deviceId") != owner) return
        database.withTransaction {
            for (index in 0 until retired.length()) {
                val id = retired.getString(index)
                if (id in ids) store.remove("command:$id")
            }
        }
    }

    private suspend fun refresh() {
        installed.value = store.list("plugin:").map { JSONObject(it.value) }
        plans.value = store.list("plan:").map { JSONObject(it.value) }
        taskCounts.value = store.list("count:").associate { it.key.removePrefix("count:") to it.value.toInt() }
    }

    suspend fun pair(baseUrl: String, code: String, name: String) = withContext(Dispatchers.IO) {
        ready.withLock { }
        val address = baseUrl.trim().trimEnd('/')
        val base = if ("://" in address) address else "http://$address"
        val uri = java.net.URI(base)
        require(uri.scheme in setOf("http", "https") && uri.host != null && uri.rawUserInfo == null && uri.rawQuery == null && uri.rawFragment == null && uri.path.isEmpty()) { "请输入 HTTP 或 HTTPS 服务根地址" }
        val input = JSONObject().put("code", code.trim()).put("name", name.trim())
        val request = Request.Builder().url("$base/api/v1/pair").post(input.toString().toRequestBody(JSON_TYPE)).build()
        val secret = client.newCall(request).execute().use { JSONObject(body(it)) }.put("base", base)
        database.withTransaction {
            // Never replay events belonging to an earlier binding to a new device.
            for (entry in store.list("run:")) {
                val saved = JSONObject(entry.value)
                if (!saved.has("owner")) store.put(Record(entry.key, saved.put("owner", "").toString()))
            }
            store.put(Record("credentials", secret.toString()))
        }
        credentials = secret
        pendingRuns.clear()
        unsent.clear()
        pendingEvents.value = 0
        syncIssue.value = ""
        lastFailure.value = null
        history.value = emptyList()
        paired.value = true
        notice.value = ""
        startConnection()
    }

    suspend fun selectRoot(enabled: Boolean) = runLock.withLock {
        check(activeRun == null) { "请先停止当前任务" }
        maa.selectRoot(enabled)
    }

    fun startConnection() {
        synchronized(connection) { enabled = true }
        scope.launch {
            ready.withLock { }
            if (context.bootEnabled) {
                scope.launch { runCatching { maa.restoreRoot() }.onFailure { notice.value = it.message.orEmpty() } }
            }
            reconnect()
        }
    }

    fun closeConnection() {
        synchronized(connection) { enabled = false; socket?.cancel(); socket = null; connected.value = false; previewJob?.cancel(); previewJob = null }
        scope.launch(Dispatchers.IO) { maa.cancelRemoteAction() }
    }

    private fun reconnect() {
        synchronized(connection) {
            if (!enabled || socket != null) return
            val secret = credentials ?: return
            val base = secret.getString("base").replaceFirst("https://", "wss://").replaceFirst("http://", "ws://")
            val request = Request.Builder().url("$base/api/v1/device/socket").header("Authorization", "Bearer ${secret.getString("token")}")
                .header("X-AutoHub-Version", BuildConfig.VERSION_NAME)
                .header("X-AutoHub-Capability", "coordinates-v1").header("X-AutoHub-Runtime","2").header("X-AutoHub-Restore-App","1").header("X-AutoHub-Budget","1").header("X-AutoHub-Nested-Loop", "1").header("X-AutoHub-Loop-Screen", "1").header("X-AutoHub-Interactive", "1").header("X-AutoHub-App-Tests", "1").header("X-AutoHub-Install", "2").header("X-AutoHub-Policy", "1").header("X-AutoHub-Uninstall", "1").header("X-AutoHub-Debug", "1").header("X-AutoHub-Launcher-Apps", "1").header("X-AutoHub-Widget-V2", "1").header("X-AutoHub-OCR-Preview", "1").header("X-AutoHub-Remote-Action", "1").header(WIDGET_HEADER, "1").build()
            socket = client.newWebSocket(request, object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    if (socket != webSocket) return
                    connected.value = true
                    debugBar.replay()
                    scope.launch {
                        while (socket === webSocket) {
                            runCatching { reportHealth() }
                            delay(30_000)
                        }
                    }
                    scope.launch { inventory(); sync() }
                }
                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (socket != webSocket) return
                    val message = runCatching { JSONObject(text) }.getOrNull() ?: return
                    message.put("_arrived", android.os.SystemClock.elapsedRealtime())
                    if (message.optString("kind") == "debugControl") {
                        debugBar.command(message)
                    } else if (message.optString("kind") == "preview") {
                        setPreview(webSocket, message.optString("id"))
                    } else if (message.optString("kind") == "launcherApps") {
                        val id = message.optString("id")
                        if (id.matches(Regex("[0-9a-f]{32}"))) scope.launch {
                            val result = runCatching { launcherApps(context, testApps()?.list().orEmpty()) }
                                .getOrElse { JSONObject().put("error", true) }
                            if (socket === webSocket) runCatching {
                                val body = result.toString().toRequestBody(JSON_TYPE)
                                client.newCall(deviceRequest("/launcher-apps/$id").put(body).build()).execute().close()
                            }
                        }
                    } else if (message.optString("kind") == "widgetSnapshot") {
                        scope.launch { reportWidgetSnapshot(webSocket, message.optString("id")) }
                    } else if (message.optString("kind") == "ocrSnapshot") {
                        scope.launch { reportOcrSnapshot(webSocket, message.optString("id")) }
                    } else if (message.optString("kind") == "remoteAction") {
                        val id = message.optString("id")
                        val actionJson = message.optJSONObject("action")?.toString().orEmpty()
                        scope.launch { reportRemoteAction(webSocket, id, actionJson) }
                    } else if (message.optString("kind") == "cancelRemoteAction") {
                        val id = message.optString("id")
                        scope.launch(Dispatchers.IO) { maa.cancelRemoteAction(id) }
                    } else if (incoming.trySend(message).isFailure) lost(webSocket)
                }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    val revoked = response?.code == 401 && response.header("X-AutoHub-Pairing") == "revoked"
                    response?.close()
                    if (!revoked) { lost(webSocket); return }
                    synchronized(connection) {
                        if (socket !== webSocket || credentials !== secret) return
                        closeConnection()
                        credentials = null
                    }
                    scope.launch {
                        syncLock.withLock { store.remove("credentials") }
                        runCatching { TestApps(context, secret.getString("deviceId")).revokeAll() }
                        pendingRuns.clear()
                        unsent.clear()
                        pendingEvents.value = 0
                        syncIssue.value = ""
                        updateStage.value = ""
                        lastFailure.value = null
                        history.value = emptyList()
                        paired.value = false
                        notice.value = "管理端已删除此设备，请使用新的配对码重新绑定"
                    }
                }
                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) = lost(webSocket)
            })
        }
    }

    private fun lost(webSocket: WebSocket) {
        synchronized(connection) {
            if (webSocket != socket) return
            socket = null
            connected.value = false
            previewJob?.cancel()
            previewJob = null
            webSocket.cancel()
        }
        scope.launch(Dispatchers.IO) { maa.cancelRemoteAction() }
        scope.launch { delay(2200); reconnect() }
    }

    private fun setPreview(source: WebSocket, id: String) {
        synchronized(connection) {
            if (socket !== source) return
            previewJob?.cancel()
            previewJob = if (id.matches(Regex("[a-f0-9]{32}"))) scope.launch {
                val output = File.createTempFile("autohub-live-", ".jpg", context.cacheDir)
                try {
                    while (isActive && socket === source) {
                        val capture = runCatching { maa.preview(output) }.getOrNull()
                        if (!isActive || socket !== source) break
                        val request = deviceRequest("/previews/$id")
                        val payload = if (capture == null) "{}".toRequestBody(JSON_TYPE) else {
                            request.header("X-AutoHub-Width", capture.getInt("width").toString())
                                .header("X-AutoHub-Height", capture.getInt("height").toString())
                                .header("X-AutoHub-Rotation", capture.getInt("rotation").toString())
                            output.asRequestBody("image/jpeg".toMediaType())
                        }
                        val status = runCatching { interactiveClient.newCall(request.put(payload).build()).execute().use { it.code } }.getOrDefault(0)
                        if (status in setOf(401, 404, 409, 410)) break
                        delay(if (capture == null) 1500L else 660L)
                    }
                } finally { output.delete() }
            } else null
        }
    }

    val debugBar = DebugBar(context, ::send) { stop() }

    internal fun testApps() = credentials?.getString("deviceId")?.let { TestApps(context, it) }

    private fun interventionBridge(runId: String, node: String, initialVarsJson: String = "") = object : IMaaIntervention.Stub() {
        private val binding = credentials
        override fun testUser() = android.os.Process.myUid() / 100000
        override fun openTestApp(pkg: String) = if (binding != null && credentials === binding && !stopRequested.get())
            TestApps(context, binding.getString("deviceId")).open(pkg) else null
        override fun prepareInstall(pkg: String, config: String, asset: ParcelFileDescriptor?): ParcelFileDescriptor? {
            return asset.use {
                check(binding != null && credentials === binding && !stopRequested.get()) { "任务已停止" }
                val apps = TestApps(context, binding.getString("deviceId"))
                apps.prepareInstall(pkg, JSONObject(config), asset) { credentials !== binding || stopRequested.get() }
            }
        }
        override fun isolatedNode(): String = node
        override fun holdStage(stage: String): Boolean = !stopRequested.get() && debugBar.hold(stage)
        override fun open(id: String, configuration: String, image: ByteArray): String {
            val data = JSONObject(configuration).put("id", id).put("runId", runId)
            if (image.isNotEmpty()) data.put("image", Base64.encodeToString(image, Base64.NO_WRAP))
            val payload = data.toString().toRequestBody(JSON_TYPE)
            repeat(4) { attempt ->
                if (stopRequested.get() || !connected.value || activeRun != runId) return "closed"
                val status = runCatching { interactiveClient.newCall(deviceRequest("/interventions").post(payload).build()).execute().use { it.code } }.getOrDefault(0)
                if (status in 200..299) return "ok"
                if (status !in setOf(0, 404, 409)) return "closed"
                // A new local run's first event may still be on its way to PostgreSQL.
                if (attempt < 3) SystemClock.sleep(350)
            }
            return "closed"
        }

        override fun poll(id: String): String {
            if (stopRequested.get() || activeRun != runId) return "closed"
            if (!connected.value) return ""
            return runCatching {
                interactiveClient.newCall(deviceRequest("/interventions/$id").get().build()).execute().use {
                    when (it.code) {
                        200 -> it.body?.string().orEmpty()
                        401, 404, 410 -> "closed"
                        else -> ""
                    }
                }
            }.getOrDefault("")
        }

        override fun finish(id: String, actionId: String, ok: Boolean, cancel: Boolean): Boolean {
            repeat(if (ok && !cancel) 2 else 1) {
                val data = JSONObject().put("actionId", actionId).put("ok", ok && !stopRequested.get()).put("cancel", cancel || stopRequested.get())
                val status = runCatching {
                    interactiveClient.newCall(deviceRequest("/interventions/$id").put(data.toString().toRequestBody(JSON_TYPE)).build()).execute().use { it.code }
                }.getOrDefault(0)
                if (status == 204) return true
                if (status != 0) return false
            }
            return false
        }

        override fun aiStep(payload: String, image: ByteArray): String {
            if (stopRequested.get() || activeRun != runId) return JSONObject().put("error", "任务已停止").toString()
            if (!connected.value) return JSONObject().put("error", "设备未连接到服务端").toString()
            return runCatching {
                val data = JSONObject(payload)
                if (image.isNotEmpty()) data.put("imageBase64", Base64.encodeToString(image, Base64.NO_WRAP))
                val aiClient = client.newBuilder()
                    .callTimeout(45, java.util.concurrent.TimeUnit.SECONDS)
                    .readTimeout(35, java.util.concurrent.TimeUnit.SECONDS)
                    .writeTimeout(20, java.util.concurrent.TimeUnit.SECONDS)
                    .build()
                aiClient.newCall(deviceRequest("/ai/step").post(data.toString().toRequestBody(JSON_TYPE)).build()).execute().use { resp ->
                    val text = resp.body?.string().orEmpty()
                    if (resp.isSuccessful && text.isNotEmpty()) text
                    else if (text.isNotEmpty() && text.trimStart().startsWith("{")) text
                    else JSONObject().put("error", "服务端返回 HTTP ${resp.code}").toString()
                }
            }.getOrElse { err ->
                JSONObject().put("error", err.message ?: "请求 AI 决策失败").toString()
            }
        }

        override fun initialVars(): String = initialVarsJson

        override fun httpRequest(payload: String): String {
            if (stopRequested.get() || activeRun != runId) return JSONObject().put("error", "任务已停止").toString()
            if (!connected.value) return JSONObject().put("error", "设备未连接到服务端").toString()
            return runCatching {
                val httpClient = client.newBuilder()
                    .callTimeout(45, java.util.concurrent.TimeUnit.SECONDS)
                    .readTimeout(35, java.util.concurrent.TimeUnit.SECONDS)
                    .build()
                httpClient.newCall(deviceRequest("/http-proxy").post(payload.toRequestBody(JSON_TYPE)).build()).execute().use { resp ->
                    val text = resp.body?.string().orEmpty()
                    if (text.isNotEmpty() && text.trimStart().startsWith("{")) text
                    else JSONObject().put("error", "服务端返回 HTTP ${resp.code}").toString()
                }
            }.getOrElse { err ->
                JSONObject().put("error", err.message ?: "HTTP 代理请求失败").toString()
            }
        }
        override fun sharedVar(payload: String): String {
            if (stopRequested.get() || activeRun != runId) return JSONObject().put("error", "任务已停止").toString()
            if (!connected.value) return JSONObject().put("error", "设备未连接到服务端").toString()
            return runCatching {
                val obj = JSONObject(payload)
                val op = obj.optString("op", "get").trim().lowercase()
                val ns = java.net.URLEncoder.encode(obj.optString("namespace", "default"), "UTF-8")
                val key = java.net.URLEncoder.encode(obj.optString("key"), "UTF-8")
                val httpClient = client.newBuilder()
                    .callTimeout(40, java.util.concurrent.TimeUnit.SECONDS)
                    .readTimeout(35, java.util.concurrent.TimeUnit.SECONDS)
                    .build()
                val req = when (op) {
                    "set" -> deviceRequest("/shared-vars").put(payload.toRequestBody(JSON_TYPE)).build()
                    "delete" -> deviceRequest("/shared-vars?namespace=$ns&key=$key").delete().build()
                    else -> {
                        val expected = java.net.URLEncoder.encode(obj.optString("expected"), "UTF-8")
                        val waitSec = obj.optInt("waitSeconds", 0).coerceIn(0, 30)
                        deviceRequest("/shared-vars?namespace=$ns&key=$key&expected=$expected&waitSeconds=$waitSec").get().build()
                    }
                }
                httpClient.newCall(req).execute().use { resp ->
                    if (resp.code == 204) return@use JSONObject().put("ok", true).toString()
                    val text = resp.body?.string().orEmpty()
                    if (text.isNotEmpty() && text.trimStart().startsWith("{")) text
                    else JSONObject().put("error", "服务端返回 HTTP ${resp.code}").toString()
                }
            }.getOrElse { err ->
                JSONObject().put("error", err.message ?: "共享变量请求失败").toString()
            }
        }
        override fun reportOutputs(outputsJson: String) {
            runCatching {
                val parsed = JSONObject(outputsJson)
                if (parsed.length() == 0) return
                kotlinx.coroutines.runBlocking {
                    recordLock.withLock {
                        database.withTransaction {
                            val key = "run:$runId"
                            val raw = store.get(key) ?: return@withTransaction
                            val runObj = JSONObject(raw)
                            val merged = runObj.optJSONObject("outputs") ?: JSONObject()
                            for (k in parsed.keys()) merged.put(k, parsed.optString(k))
                            runObj.put("outputs", merged)
                            store.put(Record(key, runObj.toString()))
                        }
                    }
                }
            }
        }
    }

    private fun send(value: JSONObject) { socket?.send(value.toString()) }
    private fun reportHealth() {
        val battery = context.getSystemService(android.os.BatteryManager::class.java) ?: return
        val percentage = battery.getIntProperty(android.os.BatteryManager.BATTERY_PROPERTY_CAPACITY)
        val health = JSONObject().put("deviceMillis", System.currentTimeMillis())
            .put("lastNode", if (activeRun != null) lastNode else "")
            .put("lastEventMillis", lastEventMillis).put("processId",android.os.Process.myPid())
            .put("canVerifyIdle", true).put("activeRunId", activeRun.orEmpty()).put("displayPending",DisplayAdapter.hasPendingRecovery(context))
            .put("battery", if (percentage in 0..100) percentage else -1)
            .put("charging", battery.isCharging)
            .put("freeBytes", context.filesDir.usableSpace)
            .put("controller", if (maa.root.value) "Root" else "Shizuku")
            .put("authorization", maa.status.value.name)
            .apply {
                val pyVer = PythonRuntime.bundledVersion(context)
                if (pyVer.isNotEmpty()) put("pythonRuntime", pyVer)
            }
        send(JSONObject().put("kind", "health").put("health", health))
    }

    private fun inventory() {
        val versions = JSONObject()
        installed.value.forEach { versions.put(it.getString("id"), it.getString("version")) }
        send(JSONObject().put("kind", "inventory").put("installed", versions))
    }

    private suspend fun handle(message: JSONObject) {
        val id = message.getString("id")
        if (message.getString("kind") == "screenshot") {
            reportScreenshot(id)
            return
        }
        val previous = store.get("command:$id")
        if (previous != null) {
            val ack = if (previous.startsWith("{")) JSONObject(previous) else JSONObject().put("kind","ack").put("id",id)
            send(ack)
            return
        }
        val ack = JSONObject().put("kind","ack").put("id",id).put("result","accepted")
        run {
            val payload = message.getJSONObject("payload")
            when (message.getString("kind")) {
                "selfUpdate" -> {
                    val rawUrl = payload.optString("url").trim()
                    if (rawUrl.isNotEmpty()) {
                        val apkFile = File(context.cacheDir, "autohub-update.apk")
                        runCatching {
                            updateStage.value = "正在下载更新"
                            val isServerPath = rawUrl.startsWith("/")
                            val creds = if (isServerPath) checkNotNull(credentials) { "设备未配对" } else null
                            val fullUrl = if (creds != null) creds.getString("base").trimEnd('/') + rawUrl else rawUrl
                            val reqBuilder = Request.Builder().url(fullUrl).get()
                            if (creds != null) {
                                reqBuilder.header("Authorization", "Bearer ${creds.getString("token")}")
                            }
                            client.newCall(reqBuilder.build()).execute().use { resp ->
                                check(resp.isSuccessful) { "下载更新 APK 失败（HTTP ${resp.code}）" }
                                apkFile.outputStream().use { out ->
                                    resp.body?.byteStream()?.copyTo(out)
                                }
                            }
                            check(apkFile.length() > 100_000) { "下载的 APK 文件无效" }
                            val info = context.packageManager.getPackageArchiveInfo(apkFile.absolutePath, 0)
                            check(info != null && info.packageName == context.packageName) { "安装包与当前客户端不匹配" }
                            updateStage.value = "安装包已核对 · 目标版本 " + info.versionName
                            ack.put("detail", "安装包已下载，目标版本 " + info.versionName)
                            store.put(Record("command:$id", ack.toString()))
                            send(ack)
                            kotlinx.coroutines.delay(300)
                            val tmpApk = "/data/local/tmp/autohub-update.apk"
                            val script = "cp '${apkFile.absolutePath}' '$tmpApk' && chmod 644 '$tmpApk' && rm -f '${apkFile.absolutePath}' && " +
                                "(pm install -r -d '$tmpApk' || pm install -r '$tmpApk'); " +
                                "rm -f '$tmpApk' '${apkFile.absolutePath}'; " +
                                "am start-foreground-service -n ${context.packageName}/dev.autohub.app.ConnectionService || am start -n ${context.packageName}/dev.autohub.app.MainActivity"
                            updateStage.value = "正在安装 " + info.versionName + "，安装后将重新连接"
                            notice.value = updateStage.value
                            ProcessBuilder("su", "-c", "setsid sh -c \"$script\" </dev/null >/dev/null 2>&1 &").start()
                        }.onFailure {
                            apkFile.delete()
                            notice.value = "远程升级失败：${it.message ?: it.javaClass.simpleName}"
                            updateStage.value = notice.value
                            ack.put("result", "failed").put("detail", "升级失败，请检查下载地址、安装包和 Root 权限")
                        }
                    } else {
                        ack.put("result", "failed").put("detail", "升级下载地址为空")
                    }
                }
                "install" -> {
                    val plugin = payload.getString("pluginId")
                    val version = payload.getString("version")
                    val manifest = runCatching { download(plugin, version) }.getOrElse {
                        notice.value = it.message ?: "安装失败"
                        ack.put("result","failed").put("detail",notice.value.take(350))
                        null
                    }
                    if (manifest != null) {
                        store.put(Record("plugin:$plugin", manifest.toString()))
                        ack.put("result","success")
                        refresh()
                        inventory()
                    }
                }
                "uninstall" -> {
                    val plugin = payload.getString("pluginId")
                    runCatching {
                        runLock.withLock {
                            check(activeRun == null) { "任务运行中，无法卸载" }
                            check(plans.value.none { plan -> plan.getJSONArray("tasks").objects().any { it.optString("pluginId") == plugin } }) {
                                "本地计划仍引用此插件，请先移除计划"
                            }
                            val manifest = store.get("plugin:$plugin")?.let(::JSONObject)
                            if (manifest != null) {
                                check(manifest.getString("version") == payload.getString("version")) { "设备插件版本已变化" }
                                packages.uninstall(plugin)
                                store.remove("plugin:$plugin")
                                refresh()
                            }
                        }
                    }.onSuccess { ack.put("result","success") }.onFailure {
                        notice.value = it.message ?: "卸载失败"
                        ack.put("result","failed").put("detail",notice.value.take(350))
                    }
                    inventory()
                }
                "run", "debugRun" -> {
                    payload.put("debug", message.getString("kind") == "debugRun")
                    val denied = runCatching {
                        val serverNow = message.optString("sentAt").takeIf { it.isNotBlank() }?.let { OffsetDateTime.parse(it).toInstant() }
                        val delay = android.os.SystemClock.elapsedRealtime() - message.optLong("_arrived",android.os.SystemClock.elapsedRealtime())
                        val now = serverNow?.plusMillis(delay.coerceAtLeast(0)) ?: Instant.now()
                        if (OffsetDateTime.parse(message.getString("createdAt")).toInstant().plusSeconds(30).isBefore(now)) "远程请求已过期" else null
                    }.getOrElse { it.message ?: "远程请求时间格式无效" }
                    start(payload, denied)
                }
                "stop" -> {
                    val runId = payload.getString("runId")
                    val verify = payload.optBoolean("verifyIdle")
                    if (activeRun == runId) {
                        stop()
                        if (verify) ack.put("detail", "正在停止，等待执行引擎退出")
                    } else {
                        reportStoppedIfNotRunning(runId)
                        if (verify) runLock.withLock {
                            if (activeRun != null || store.get("run:$runId") == null) {
                                ack.put("result", "failed").put("detail", "设备仍在运行或无法确认旧任务已拦截")
                            } else {
                                val verification = verifyEngineIdle(
                                    probe = { maa.remoteAction("""{"action":"verify_idle"}""") },
                                    recoverDisplay = { DisplayAdapter.recoverIfNeeded(context, maa) },
                                )
                                if (verification.idle) {
                                    ack.put("result", "success").put("detail", "idle_verified")
                                        .put("displayPending", verification.displayPending)
                                } else {
                                    ack.put("result", "failed").put("detail", "执行引擎忙或无法连接，请检查控制器授权")
                                }
                            }
                        }
                    }
                }
            }
            store.put(Record("command:$id", ack.toString()))
        }
        send(ack)
    }

    private suspend fun reportWidgetSnapshot(source: WebSocket, id: String) {
        if (!id.matches(Regex("[0-9a-f]{32}")) || socket !== source) return
        val capture = runCatching {
            if (observedRun != null && observedRun == activeRun) {
                maa.widgetSnapshot()
            } else {
                check(runLock.tryLock()) { "设备正忙，请稍后取件" }
                try {
                    check(activeRun == null) { "请在设备空闲时取件" }
                    maa.widgetSnapshot()
                } finally { runLock.unlock() }
            }
        }
        if (socket !== source) return
        val payload = capture.fold(
            onSuccess = { it.toRequestBody(JSON_TYPE) },
            onFailure = { JSONObject().put("error", it.message ?: "控件取件失败").toString().toRequestBody(JSON_TYPE) },
        )
        runCatching { client.newCall(deviceRequest("/widget-snapshots/$id").put(payload).build()).execute().close() }
    }

    private suspend fun reportOcrSnapshot(source: WebSocket, id: String) {
        if (!id.matches(Regex("[0-9a-f]{32}")) || socket !== source) return
        val capture = runCatching {
            if (observedRun != null && observedRun == activeRun) {
                maa.ocrSnapshot()
            } else {
                check(runLock.tryLock()) { "设备正忙，请稍后测试" }
                try {
                    check(activeRun == null) { "请在设备空闲时测试文字识别" }
                    maa.ocrSnapshot()
                } finally { runLock.unlock() }
            }
        }
        if (socket !== source) return
        val payload = capture.fold(
            onSuccess = { it.toRequestBody(JSON_TYPE) },
            onFailure = { JSONObject().put("error", it.message ?: "OCR 识别测试失败").toString().toRequestBody(JSON_TYPE) },
        )
        runCatching { client.newCall(deviceRequest("/ocr-snapshots/$id").put(payload).build()).execute().close() }
    }

    private suspend fun reportRemoteAction(source: WebSocket, id: String, actionJson: String) {
        if (!id.matches(Regex("[0-9a-f]{32}")) || socket !== source) return
        val outcome = runCatching {
            check(actionJson.isNotBlank()) { "远程操作参数为空" }
            val obj = JSONObject(actionJson).put("_id", id)
            val act = obj.optString("action").trim().lowercase()
            if (act == "shell") {
                maa.remoteAction(obj.toString())
            } else {
                check(runLock.tryLock()) { "设备正忙，请稍后重试" }
                try {
                    check(activeRun == null) { "设备正在执行任务，暂时无法远程操控" }
                    maa.remoteAction(obj.toString())
                } finally { runLock.unlock() }
            }
        }
        if (socket !== source) return
        val body = outcome.fold(
            onSuccess = { data -> JSONObject().put("ok", true).apply { if (data.isNotEmpty()) put("data", data) } },
            onFailure = { JSONObject().put("ok", false).put("error", it.message ?: "远程操控执行失败") },
        ).toString().toRequestBody(JSON_TYPE)
        runCatching { client.newCall(deviceRequest("/remote-actions/$id").put(body).build()).execute().close() }
    }

    private suspend fun reportScreenshot(id: String) {
        if (!id.matches(Regex("[0-9a-f]{32}"))) return
        val output = File.createTempFile("autohub-preview-", ".png", context.cacheDir)
        try {
            val capture = runCatching {
                runLock.withLock {
                    check(activeRun == null) { "设备正在执行任务，暂时无法截图" }
                    maa.screenshot(output)
                }
            }
            val payload = capture.fold(
                onSuccess = { output.asRequestBody("image/png".toMediaType()) },
                onFailure = { JSONObject().put("error", it.message ?: "设备截图失败").toString().toRequestBody(JSON_TYPE) },
            )
            client.newCall(deviceRequest("/screenshots/$id").put(payload).build()).execute().close()
        } finally {
            output.delete()
        }
    }

    private fun download(id: String, version: String): JSONObject {
        require(pluginID.matches(id) && pluginVersion.matches(version))
        return client.newCall(deviceRequest("/plugins/$id/$version").build()).execute().use { response ->
            check(response.isSuccessful) {
                val message = runCatching { JSONObject(response.body?.string().orEmpty()).optString("error") }.getOrNull()
                message?.takeIf { it.isNotBlank() } ?: "下载失败（${response.code}）"
            }
            val signature = response.header("X-AutoHub-Signature") ?: error("插件签名缺失")
            val stream = response.body?.byteStream() ?: error("插件包为空")
            packages.install(id, version, stream, signature)
        }
    }

    fun localItems(): List<JSONObject> = installed.value.flatMap { plugin ->
        plugin.getJSONArray("tasks").objects().map { action ->
            JSONObject().put("name", action.getString("name")).put("actionId", action.getString("id"))
                .put("entry", action.getString("entry")).put("pluginId", plugin.getString("id")).put("version", plugin.getString("version"))
                .put("configuration", JSONObject().put("count", 1))
        }
    }

    suspend fun startLocal(items: List<JSONObject>): Boolean = withContext(Dispatchers.IO) {
        ready.withLock { }
        if (items.isEmpty()) return@withContext false
        start(JSONObject().put("id", UUID.randomUUID().toString().replace("-", "")).put("items", JSONArray(items)))
    }

    private suspend fun start(input: JSONObject, denied: String? = null): Boolean = runLock.withLock {
        val id = input.getString("id")
        if (store.get("run:$id") != null) return false
        val blocked = denied ?: if (activeRun != null) "本机已有任务执行中" else try {
            maa.requireAuthorization()
            null
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Exception) { e.message ?: "执行服务未授权" }
        val run = JSONObject(input.toString()).put("owner", credentials?.optString("deviceId").orEmpty()).put("events", JSONArray()).put("status", "queued").put("synced", 0)
        store.put(Record("run:$id", run.toString()))
        if (blocked != null) { record(id, "failed", 0, 0, blocked); return false }
        stopRequested.set(false)
        lastNode = ""
        activeRun = id
        record(id, "running", 0, 0, "设备已开始执行任务批次")
        scope.launch { execute(id, run.items().objects(), run.optBoolean("debug"), run.optString("node"), run.optJSONObject("breakpoints"), run.optJSONObject("preHook"), run.optJSONObject("postHook"), run.optBoolean("observe")) }
        true
    }

    private suspend fun executeHook(runId: String, hook: JSONObject?, label: String, current: Int, progress: Int) {
        if (hook == null) return
        val type = hook.optString("type")
        if (type == "action") {
            val act = hook.optString("action")
            if (act == "WakeUp") {
                record(runId, "running", current, progress, "$label：亮屏解锁")
                val pin = hook.optString("pin").trim()
                val cmd = buildString {
                    append("input keyevent 224; sleep 0.25; wm dismiss-keyguard 2>/dev/null || true")
                    if (pin.isNotEmpty()) {
                        val safePin = pin.replace("'", "'\\''")
                        append("; sleep 0.3; input swipe 500 1600 500 400 200; sleep 0.35; input text '")
                        append(safePin)
                        append("'; sleep 0.15; input keyevent 66")
                    }
                }
                runCatching { maa.remoteAction(JSONObject().put("action", "shell").put("command", cmd).put("timeoutSec", 15).toString()) }
            } else if (act == "ScreenOff") {
                record(runId, "running", current, progress, "$label：息屏锁屏")
                runCatching { maa.remoteAction(JSONObject().put("action", "shell").put("command", "input keyevent 223").put("timeoutSec", 15).toString()) }
            }
        } else if (type == "plugin") {
            if (stopRequested.get()) return
            val pid = hook.optString("pluginId")
            val ver = hook.optString("version")
            val entry = hook.optString("entry")
            if (pid.isNotEmpty() && ver.isNotEmpty() && entry.isNotEmpty()) {
                val archive = packages.archive(pid, ver)
                if (archive.isFile) {
                    record(runId, "running", current, progress, "$label：执行插件 $pid")
                    runCatching {
                        DisplayAdapter.recoverIfNeeded(context, maa)
                        try {
                            DisplayAdapter.readPluginDisplaySpec(archive)?.takeIf { it.mode=="force_16_9" }?.let {
                                record(runId,"running",current,progress,DisplayAdapter.apply(context,maa,it))
                            }
                            maa.run(archive, entry, stopRequested::get, interventionBridge(runId, "", "")) { }
                        } finally {
                            DisplayAdapter.recoverIfNeeded(context,maa)
                        }
                    }
                }
            }
        }
    }

    private fun countPipelineNodes(archive: File): Int = runCatching {
        java.util.zip.ZipFile(archive).use { zip ->
            var count = 0
            val entries = zip.entries()
            while (entries.hasMoreElements()) {
                val entry = entries.nextElement()
                if (!entry.isDirectory && entry.name.startsWith("pipeline/") && entry.name.endsWith(".json")) {
                    val text = zip.getInputStream(entry).bufferedReader().use { it.readText() }
                    val obj = JSONObject(text)
                    val keys = obj.keys()
                    while (keys.hasNext()) {
                        val key = keys.next()
                        if (!key.startsWith("__autohub_")) count++
                    }
                }
            }
            count.coerceAtLeast(1)
        }
    }.getOrDefault(10)

    private fun extractReportedNode(message: String): String? {
        if (message.startsWith("节点耗时 · ")) {
            val rest = message.removePrefix("节点耗时 · ")
            val idx = rest.indexOf(" · ")
            if (idx > 0) return rest.substring(0, idx).trim().takeIf { it.isNotEmpty() }
        }
        if (message.startsWith("节点「")) {
            val end = message.indexOf('」', 3)
            if (end > 3) return message.substring(3, end).trim().takeIf { it.isNotEmpty() }
        }
        return null
    }

    private suspend fun execute(id: String, items: List<JSONObject>, debug: Boolean, node: String, breakpoints: JSONObject?, preHook: JSONObject? = null, postHook: JSONObject? = null, observe: Boolean = false) {
        var current = 0
        var progress = 0
        val totalReps = items.sumOf {
            it.optJSONObject("configuration")?.optInt("count", 1)?.coerceIn(1, 5) ?: 1
        }.coerceAtLeast(1)
        var completedReps = 0
        var displayEvidence: File? = null
        var activeDisplaySpec: DisplayOverrideSpec? = null
        var failedWithRetainedScene = false
        try {
            // P0-4 / P1-1: Recover any leftover or previously retained-on-failure display state
            // before starting a new batch so the true baseline is restored first.
            if (DisplayAdapter.hasPendingRecovery(context)) {
                record(id, "running", 0, 0, "检测到上次未恢复的显示状态，正在还原至会话基准")
                DisplayAdapter.recoverIfNeeded(context, maa)
                record(id, "running", 0, 0, "已还原上次显示基准")
            }
            if (preHook != null) {
                executeHook(id, preHook, "启动前钩子", 0, 0)
            }
            for ((index, item) in items.withIndex()) {
                check(!stopRequested.get()) { "用户停止执行" }
                current = index + 1
                val name = item.getString("name")
                val draftPkgId = item.optString("draftPackageId")
                var tempArchive: File? = null
                val archive = if (draftPkgId.isNotEmpty()) {
                    record(id, "running", current, progress, "正在下载草稿调试包：$name")
                    downloadDraftDebugPackage(draftPkgId, item.optString("draftSignature")).also { tempArchive = it }
                } else {
                    packages.archive(item.getString("pluginId"), item.getString("version")).also {
                        check(it.isFile) { "所需插件版本未安装：$name" }
                    }
                }
                val count = item.getJSONObject("configuration").getInt("count")
                require(count in 1..5) { "执行次数无效" }
                val totalNodes = countPipelineNodes(archive)
                try {
                    // P0-1: Plugin-level single adaptation — keep display state intact across consecutive tasks
                    // that share the same DisplayOverrideSpec; only restore/re-apply when switching specs.
                    val displaySpec = DisplayAdapter.readPluginDisplaySpec(archive)?.takeIf { it.mode == "force_16_9" }
                    if (displaySpec != activeDisplaySpec) {
                        if (activeDisplaySpec != null || DisplayAdapter.hasPendingRecovery(context)) {
                            DisplayAdapter.recoverIfNeeded(context, maa)
                            activeDisplaySpec = null
                            record(id, "running", current, progress, "切换插件规格，已恢复原始显示设置")
                        }
                        if (displaySpec != null) {
                            val direction = if (displaySpec.orientation == "landscape") "横屏" else "竖屏"
                            val strategy = if (displaySpec.preserveNative) "优先保留原生尺寸" else "固定短边 ${displaySpec.width}"
                            record(id, "running", current, progress, "正在适配 16:9 $direction（$strategy）")
                            record(id, "running", current, progress, DisplayAdapter.apply(context, maa, displaySpec))
                            activeDisplaySpec = displaySpec
                        }
                    }
                    repeat(count) { repetition ->
                        check(!stopRequested.get()) { "用户停止执行" }
                        val sliceStart = (completedReps * 100 / totalReps).coerceIn(0, 99)
                        val sliceEnd = (((completedReps + 1) * 100) / totalReps).coerceIn(sliceStart + 1, 100)
                        val sliceCap = (sliceEnd - 1).coerceAtLeast(sliceStart).coerceAtMost(99)
                        val visitedNodes = HashSet<String>()
                        var liveProgress = maxOf(progress, sliceStart)
                        record(id, "running", current, liveProgress, "开始 $name（${repetition+1}/$count）")
                        coroutineScope {
                            val reports = Channel<String>(Channel.UNLIMITED)
                            val itemIndex = current
                            val persist = launch {
                                for (message in reports) {
                                    val reported = extractReportedNode(message)
                                    if (reported != null && visitedNodes.add(reported)) {
                                        val span = (sliceEnd - sliceStart).coerceAtLeast(1)
                                        val frac = (visitedNodes.size.toDouble() / totalNodes.coerceAtLeast(1)).coerceAtMost(0.95)
                                        val est = sliceStart + (span * frac).toInt().coerceAtLeast(1)
                                        liveProgress = maxOf(liveProgress, est.coerceAtMost(sliceCap))
                                    }
                                    record(id, "running", itemIndex, liveProgress, message)
                                }
                            }
                            try {
                                debugBar.start(id, debug, breakpoints, observe)
                                if (observe) observedRun = id
                                val initialVars = item.optJSONObject("configuration")?.optJSONObject("vars")?.toString().orEmpty()
                                maa.run(archive, item.getString("entry"), stopRequested::get, interventionBridge(id, node, initialVars)) { reports.trySend(it) }
                            } finally {
                                observedRun = null
                                debugBar.finish()
                                reports.close()
                                persist.join()
                            }
                        }
                        completedReps += 1
                        progress = maxOf(liveProgress, (completedReps * 100 / totalReps).coerceAtMost(99))
                    }
                } finally {
                    tempArchive?.delete()
                }
                check(!stopRequested.get()) { "用户停止执行" }
                progress = maxOf(progress, (current * 100 / items.size).coerceAtMost(if (current == items.size) 100 else 99))
                record(id, "running", current, progress, "$name 已完成")
            }
            // Normal completion: restore display to session-start baseline before postHook & done.
            if (DisplayAdapter.hasPendingRecovery(context)) {
                DisplayAdapter.recoverIfNeeded(context, maa)
                activeDisplaySpec = null
                record(id, "running", current, progress, "原始显示设置已恢复")
            }
            if (postHook != null) {
                runCatching { executeHook(id, postHook, "结束后钩子", current, 100) }
            }
            check(!DisplayAdapter.hasPendingRecovery(context)) { "运行结束后显示设置未恢复" }
            record(id, "done", current, 100, "全部任务已完成")
        } catch (failure: Exception) {
            val stopped = stopRequested.get()
            if (DisplayAdapter.hasPendingRecovery(context)) {
                if (stopped) {
                    // User-initiated stop: restore display cleanly.
                    runCatching {
                        DisplayAdapter.recoverIfNeeded(context, maa)
                        record(id, "running", current, progress, "已停止并恢复原始显示设置")
                    }
                } else {
                    // P1-3: Retain display scene on failure for inspection; keep recovery marker on disk
                    // so the next run restores the original session-start baseline first.
                    failedWithRetainedScene = true
                    val state = runCatching { maa.remoteAction("""{"action":"display_state"}""") }
                        .getOrElse { "无法读取显示状态：${it.message}" }
                    var screenshot = "未采集"
                    if (connected.value) runCatching {
                        val file = File.createTempFile("display-failure-", ".jpg", context.cacheDir)
                        displayEvidence = file
                        screenshot = captureDisplayFailure(file)
                    }.onFailure { screenshot = "采集失败：${it.message}" }
                    DisplayAdapter.markRetainedOnFailure(context)
                    runCatching {
                        record(id, "running", current, progress,
                            "已保留失败显示现场（下次运行前自动恢复）· 截图 $screenshot · $state")
                    }
                }
            }
            if (postHook != null) {
                runCatching { executeHook(id, postHook, "结束后钩子", current, progress) }
            }
            val reason = failure.message ?: "执行失败"
            val last = runCatching {
                JSONObject(checkNotNull(store.get("run:$id"))).getJSONArray("events").objects().lastOrNull()?.optString("message")
            }.getOrNull().orEmpty()
            val message = when {
                stopped && DisplayAdapter.hasPendingRecovery(context) -> "批次已停止，显示设置尚未恢复：$reason"
                stopped -> "批次已停止"
                last.isBlank() || reason.startsWith(last) -> reason
                else -> "$last · $reason"
            }
            val evidence = when {
                stopped -> null
                !connected.value -> "失败时设备离线，未上传截图"
                else -> runCatching { uploadFailureImage(id, displayEvidence) }.getOrDefault("截图采集失败，请检查控制器权限")
            }
            record(id, if (stopped) "stopped" else "failed", current, progress, message, evidence)
        } finally {
            if (!failedWithRetainedScene && DisplayAdapter.hasPendingRecovery(context)) {
                runCatching { DisplayAdapter.recoverIfNeeded(context, maa) }
            }
            displayEvidence?.delete()
            runLock.withLock { if (activeRun == id) activeRun = null }
        }
    }

    private fun downloadDraftDebugPackage(draftId: String, signature: String): File {
        check(BuildConfig.PLUGIN_PUBLIC_KEY.isNotBlank()) { "APK 未配置插件签名公钥" }
        val file = File.createTempFile("autohub-draft-", ".zip", context.cacheDir)
        try {
            client.newCall(deviceRequest("/debug-packages/$draftId").build()).execute().use { response ->
                check(response.isSuccessful) { "下载草稿调试包失败（HTTP ${response.code}）" }
                val sig = signature.ifBlank { response.header("X-AutoHub-Signature").orEmpty() }
                val verifier = Ed25519Verifier(BuildConfig.PLUGIN_PUBLIC_KEY, sig)
                val body = checkNotNull(response.body) { "草稿调试包为空" }
                body.byteStream().use { input ->
                    file.outputStream().use { out ->
                        val buf = ByteArray(64 * 1024)
                        var total = 0
                        while (true) {
                            val count = input.read(buf)
                            if (count < 0) break
                            total += count
                            require(total <= ARCHIVE_LIMIT) { "草稿调试包超过 64 MiB" }
                            verifier.update(buf, 0, count)
                            out.write(buf, 0, count)
                        }
                        require(total > 0) { "草稿调试包为空" }
                    }
                }
                check(verifier.verify()) { "草稿调试包签名无效" }
            }
            return file
        } catch (e: Exception) {
            file.delete()
            throw e
        }
    }

    // livePreview rejects a stale Display.getRealSize, precisely the failure being diagnosed.
    private suspend fun captureDisplayFailure(destination: File): String {
        val raw = File.createTempFile("display-frame-", ".png", context.cacheDir)
        try {
            maa.screenshot(raw)
            val opts = android.graphics.BitmapFactory.Options().apply { inJustDecodeBounds = true }
            android.graphics.BitmapFactory.decodeFile(raw.path, opts)
            val size = "${opts.outWidth}x${opts.outHeight}"
            opts.inJustDecodeBounds = false
            opts.inSampleSize = 1
            while (maxOf(opts.outWidth, opts.outHeight) / opts.inSampleSize > 1280) opts.inSampleSize *= 2
            val image = checkNotNull(android.graphics.BitmapFactory.decodeFile(raw.path, opts))
            try {
                for (quality in listOf(80, 60, 40, 20)) {
                    destination.outputStream().use { check(image.compress(android.graphics.Bitmap.CompressFormat.JPEG, quality, it)) }
                    if (destination.length() <= 256L * 1024) break
                }
            } finally { image.recycle() }
            return size
        } finally { raw.delete() }
    }

    private suspend fun uploadFailureImage(runId: String, captured: File? = null): String {
        val binding = credentials ?: return "未配对，未上传截图"
        val run = store.get("run:$runId")?.let(::JSONObject) ?: return "缺少批次信息"
        if (run.optString("owner") != binding.optString("deviceId")) return "设备配对已变化，已跳过截图"
        val file = captured ?: File.createTempFile("autohub-fail-", ".jpg", context.cacheDir)
        try {
            if (captured == null) maa.preview(file)
            if (file.length() !in 1L..(256L * 1024)) return "截图为空或超出 256 KB 限制"
            // Local runs may not exist on the server until their first event is acknowledged.
            if (run.optInt("synced") == 0) sync("run:$runId")
            if (!connected.value || credentials !== binding) return "连接已变化，未上传截图"
            val request = deviceRequest("/runs/$runId/failure-image",binding)
                .put(file.asRequestBody("image/jpeg".toMediaType())).build()
            if (credentials !== binding) return "配对已变化，未上传截图"
            return runCatching {
                client.newCall(request).execute().use {
                    if (it.isSuccessful) "失败截图已上传，可在管理端查看" else "截图上传未成功（HTTP " + it.code + "）"
                }
            }.getOrDefault("截图上传失败，请检查网络")
        } finally { file.delete() }
    }

    fun stop() {
        stopRequested.set(true)
        scope.launch { runCatching { maa.stop() } }
    }

    private suspend fun reportStoppedIfNotRunning(runId: String) {
        val shouldRecord = runLock.withLock {
            if (activeRun == runId) {
                stop()
                return@withLock false
            }
            if (store.get("run:$runId") != null) {
                return@withLock false
            }
            val stub = JSONObject().put("id", runId).put("items", JSONArray())
                .put("owner", credentials?.optString("deviceId").orEmpty())
                .put("events", JSONArray()).put("status", "queued").put("synced", 0)
            store.put(Record("run:$runId", stub.toString()))
            true
        }
        if (shouldRecord) {
            record(runId, "stopped", 0, 0, "设备未在执行此任务，已确认停止")
        } else {
            scope.launch { sync() }
        }
    }

    private suspend fun record(id: String, status: String, item: Int, progress: Int, message: String, evidence: String? = null) = recordLock.withLock {
        val snapshot = database.withTransaction {
            val run = JSONObject(checkNotNull(store.get("run:$id")))
            val events = run.getJSONArray("events")
            // A late cleanup or failure must not rewind live node progress.
            val reportedProgress = maxOf(progress,run.optInt("progress"))
            if (id == activeRun) {
                lastEventMillis = System.currentTimeMillis()
                extractReportedNode(message)?.let { lastNode = it.take(80) }
            }
            events.put(JSONObject().put("sequence", events.length()+1).put("status", status).put("currentItem", item)
                .put("progress", reportedProgress).put("message", message.take(900)).put("time", Instant.now().toString()))
            if (evidence!=null) run.put("failureEvidence",evidence)
            run.put("status", status).put("currentItem", item).put("progress", reportedProgress)
            store.put(Record("run:$id", run.toString()))
            run
        }
        if (snapshot.has("owner") && snapshot.optString("owner") != credentials?.optString("deviceId").orEmpty()) return@withLock
        trackPending("run:$id", snapshot)
        if (status == "failed") lastFailure.value = snapshot
        val active = history.value.firstOrNull { it.optString("status") == "running" && it.optString("id") != id }
        history.value = listOfNotNull(snapshot, active)
        scheduleSync()
        Unit
    }

    private suspend fun sync(only: String? = null) = syncLock.withLock {
        if (!connected.value) return@withLock
        val binding = credentials ?: return@withLock
        var issue = ""
        for (key in (only?.let { listOf(it) } ?: pendingRuns.keys.toList())) {
            while (connected.value && credentials === binding) {
                val raw = store.get(key)
                if (raw == null) { pendingRuns.remove(key); unsent.remove(key); break }
                val run = JSONObject(raw)
                if (run.has("owner") && run.optString("owner") != credentials?.optString("deviceId")) {
                    pendingRuns.remove(key); unsent.remove(key); break
                }
                val events = run.getJSONArray("events")
                val sent = run.optInt("synced")
                if (sent >= events.length()) {
                    recordLock.withLock { if (pendingRuns.remove(key, events.length())) unsent.remove(key) }
                    break
                }
                val chunk = JSONArray()
                for (i in sent until minOf(sent + 30, events.length())) chunk.put(events.getJSONObject(i))
                val upload = JSONObject().put("runId", run.getString("id")).put("items", run.items()).put("events", chunk)
                run.optJSONObject("outputs")?.let { if (it.length() > 0) upload.put("outputs", it) }
                val request = deviceRequest("/events",binding).post(upload.toString().toRequestBody(JSON_TYPE)).build()
                val received = runCatching { client.newCall(request).execute().use { JSONObject(body(it)).getInt("sequence") } }.getOrNull()
                if (received == null || received <= sent || received > events.length()) {
                    issue = "管理端未确认日志，稍后自动重试"
                    break
                }
                recordLock.withLock {
                    val current = database.withTransaction {
                        val updated = JSONObject(checkNotNull(store.get(key)))
                        updated.put("synced", received)
                        store.put(Record(key, updated.toString()))
                        updated
                    }
                    trackPending(key,current)
                }
                if (!pendingRuns.containsKey(key)) break
            }
        }
        pendingEvents.value = unsent.values.sum()
        syncIssue.value = if (pendingEvents.value > 0) issue else ""
    }

    suspend fun savePlan(id: String, plan: JSONObject) = withContext(Dispatchers.IO) {
        store.put(Record("plan:$id", plan.toString()))
        refresh()
    }

    suspend fun saveCount(id: String, count: Int) = withContext(Dispatchers.IO) {
        require(count in 1..5)
        store.put(Record("count:$id", count.toString()))
        refresh()
    }

    suspend fun plan(id: String): JSONObject? {
        ready.withLock { }
        return store.get("plan:$id")?.let(::JSONObject)
    }

    suspend fun waitForExecution() {
        while (activeRun != null) delay(300)
    }

    fun enableForegroundConnection() {
        context.startForegroundService(Intent(context, ConnectionService::class.java))
    }

    private fun deviceRequest(path: String, secret: JSONObject = checkNotNull(credentials)): Request.Builder {
        return Request.Builder().url("${secret.getString("base")}/api/v1/device$path").header("Authorization", "Bearer ${secret.getString("token")}")
            .header("X-AutoHub-Capability", "coordinates-v1")
            .header("X-AutoHub-Runtime","2").header("X-AutoHub-Restore-App","1").header("X-AutoHub-Budget","1").header("X-AutoHub-Nested-Loop", "1").header("X-AutoHub-Loop-Screen", "1").header("X-AutoHub-Interactive", "1").header("X-AutoHub-App-Tests", "1").header("X-AutoHub-Install", "2").header("X-AutoHub-Policy", "1").header("X-AutoHub-Widget-V2", "1").header(WIDGET_HEADER, "1")
    }

    private fun body(response: Response): String {
        val value = response.body?.string().orEmpty()
        check(response.isSuccessful) { runCatching { JSONObject(value).getString("error") }.getOrDefault("请求失败（${response.code}）") }
        return value
    }

    private companion object { val JSON_TYPE = "application/json".toMediaType() }
}
