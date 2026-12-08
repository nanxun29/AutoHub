package dev.autohub.app

import android.content.Context
import android.content.Intent
import androidx.room.withTransaction
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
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
    private val incoming = Channel<JSONObject>(64)
    private val runLock = Mutex()
    private val syncLock = Mutex()
    private val ready = Mutex(locked = true)
    private val stopRequested = AtomicBoolean(false)
    private val connection = Any()
    private var enabled = false
    @Volatile private var credentials: JSONObject? = null
    @Volatile private var socket: WebSocket? = null
    @Volatile private var activeRun: String? = null

    val connected = MutableStateFlow(false)
    val paired = MutableStateFlow(false)
    val installed = MutableStateFlow<List<JSONObject>>(emptyList())
    val history = MutableStateFlow<List<JSONObject>>(emptyList())
    val plans = MutableStateFlow<List<JSONObject>>(emptyList())
    val taskCounts = MutableStateFlow<Map<String, Int>>(emptyMap())
    val notice = MutableStateFlow("")

    init {
        scope.launch {
            try {
                credentials = store.get("credentials")?.let(::JSONObject)
                paired.value = credentials != null
                for (saved in store.list("run:")) {
                    val run = JSONObject(saved.value)
                    if (run.optString("status") == "running") record(run.getString("id"), "failed", run.optInt("currentItem"), run.optInt("progress"), "应用进程已重启，执行已中断")
                }
                refresh()
            } finally { ready.unlock() }
        }
        scope.launch {
            ready.withLock { }
            for (message in incoming) {
                runCatching { handle(message) }.onFailure { notice.value = it.message ?: "设备操作失败" }
            }
        }
        scope.launch {
            while (true) {
                delay(5000)
                if (connected.value) sync()
            }
        }
    }

    private suspend fun refresh() {
        installed.value = store.list("plugin:").map { JSONObject(it.value) }
        history.value = store.list("run:").asReversed().map { JSONObject(it.value) }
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
        store.put(Record("credentials", secret.toString()))
        credentials = secret
        paired.value = true
        startConnection()
    }

    fun startConnection() {
        synchronized(connection) { enabled = true }
        scope.launch { ready.withLock { }; reconnect() }
    }

    fun closeConnection() {
        synchronized(connection) { enabled = false; socket?.cancel(); socket = null; connected.value = false }
    }

    private fun reconnect() {
        synchronized(connection) {
            if (!enabled || socket != null) return
            val secret = credentials ?: return
            val base = secret.getString("base").replaceFirst("https://", "wss://").replaceFirst("http://", "ws://")
            val request = Request.Builder().url("$base/api/v1/device/socket").header("Authorization", "Bearer ${secret.getString("token")}")
                .header("X-AutoHub-Capability", "coordinates-v1").header("X-AutoHub-Loop-Screen", "1").build()
            socket = client.newWebSocket(request, object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    if (socket != webSocket) return
                    connected.value = true
                    scope.launch { inventory(); sync() }
                }
                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (socket != webSocket) return
                    val message = runCatching { JSONObject(text) }.getOrNull() ?: return
                    if (incoming.trySend(message).isFailure) lost(webSocket)
                }
                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { response?.close(); lost(webSocket) }
                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) = lost(webSocket)
            })
        }
    }

    private fun lost(webSocket: WebSocket) {
        synchronized(connection) {
            if (webSocket != socket) return
            socket = null
            connected.value = false
            webSocket.cancel()
        }
        scope.launch { delay(2200); reconnect() }
    }

    private fun send(value: JSONObject) { socket?.send(value.toString()) }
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
        if (store.get("command:$id") == null) {
            val payload = message.getJSONObject("payload")
            when (message.getString("kind")) {
                "install" -> {
                    val plugin = payload.getString("pluginId")
                    val version = payload.getString("version")
                    val manifest = runCatching { download(plugin, version) }.getOrElse {
                        notice.value = it.message ?: "安装失败"
                        null
                    }
                    if (manifest != null) {
                        store.put(Record("plugin:$plugin", manifest.toString()))
                        refresh()
                        inventory()
                    }
                }
                "run" -> {
                    val stale = Instant.parse(message.getString("createdAt")).plusSeconds(30).isBefore(Instant.now())
                    start(payload, if (stale) "远程请求已过期" else null)
                }
                "stop" -> if (activeRun == payload.getString("runId")) stop()
            }
            store.put(Record("command:$id", "1"))
        }
        send(JSONObject().put("kind", "ack").put("id", id))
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
            check(response.isSuccessful) { "下载失败（${response.code}）" }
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
        val blocked = denied ?: if (activeRun != null) "本机已有任务执行中" else if (!maa.authorized()) "Shizuku 未连接或未授权" else null
        val run = JSONObject(input.toString()).put("events", JSONArray()).put("status", "queued").put("synced", 0)
        store.put(Record("run:$id", run.toString()))
        if (blocked != null) { record(id, "failed", 0, 0, blocked); return false }
        stopRequested.set(false)
        activeRun = id
        record(id, "running", 0, 0, "设备已开始执行任务批次")
        scope.launch { execute(id, run.items().objects()) }
        true
    }

    private suspend fun execute(id: String, items: List<JSONObject>) {
        var current = 0
        var progress = 0
        try {
            for ((index, item) in items.withIndex()) {
                check(!stopRequested.get()) { "用户停止执行" }
                current = index + 1
                val name = item.getString("name")
                val archive = packages.archive(item.getString("pluginId"), item.getString("version"))
                check(archive.isFile) { "所需插件版本未安装：$name" }
                val count = item.getJSONObject("configuration").getInt("count")
                require(count in 1..5) { "执行次数无效" }
                repeat(count) { repetition ->
                    check(!stopRequested.get()) { "用户停止执行" }
                    record(id, "running", current, progress, "开始 $name（${repetition+1}/$count）")
                    coroutineScope {
                        val reports = Channel<String>(Channel.UNLIMITED)
                        val itemIndex = current
                        val itemProgress = progress
                        val persist = launch {
                            for (message in reports) record(id, "running", itemIndex, itemProgress, message)
                        }
                        try {
                            maa.run(archive, item.getString("entry"), stopRequested::get) { reports.trySend(it) }
                        } finally {
                            reports.close()
                            persist.join()
                        }
                    }
                }
                check(!stopRequested.get()) { "用户停止执行" }
                progress = current * 100 / items.size
                record(id, "running", current, progress, "$name 已完成")
            }
            record(id, "done", current, 100, "全部任务已完成")
        } catch (failure: Exception) {
            val stopped = stopRequested.get()
            val reason = failure.message ?: "执行失败"
            val last = runCatching {
                JSONObject(checkNotNull(store.get("run:$id"))).getJSONArray("events").objects().lastOrNull()?.optString("message")
            }.getOrNull().orEmpty()
            val message = when {
                stopped -> "批次已停止"
                last.isBlank() || reason.startsWith(last) -> reason
                else -> "$last · $reason"
            }
            record(id, if (stopped) "stopped" else "failed", current, progress, message)
        } finally {
            runLock.withLock { if (activeRun == id) activeRun = null }
        }
    }

    fun stop() {
        stopRequested.set(true)
        scope.launch { runCatching { maa.stop() } }
    }

    private suspend fun record(id: String, status: String, item: Int, progress: Int, message: String) {
        database.withTransaction {
            val run = JSONObject(checkNotNull(store.get("run:$id")))
            val events = run.getJSONArray("events")
            events.put(JSONObject().put("sequence", events.length()+1).put("status", status).put("currentItem", item)
                .put("progress", progress).put("message", message.take(900)).put("time", Instant.now().toString()))
            run.put("status", status).put("currentItem", item).put("progress", progress)
            store.put(Record("run:$id", run.toString()))
        }
        refresh()
        scope.launch { sync() }
    }

    private suspend fun sync() = syncLock.withLock {
        if (!connected.value) return@withLock
        for (entry in store.list("run:")) {
            while (connected.value) {
                val run = JSONObject(checkNotNull(store.get(entry.key)))
                val events = run.getJSONArray("events").objects()
                val sent = run.optInt("synced")
                if (sent >= events.size) break
                val upload = JSONObject().put("runId", run.getString("id")).put("items", run.items()).put("events", JSONArray(events.drop(sent).take(30)))
                val request = deviceRequest("/events").post(upload.toString().toRequestBody(JSON_TYPE)).build()
                val received = runCatching { client.newCall(request).execute().use { JSONObject(body(it)).getInt("sequence") } }.getOrElse { return@withLock }
                if (received <= sent) return@withLock
                database.withTransaction {
                    val current = JSONObject(checkNotNull(store.get(entry.key)))
                    current.put("synced", received)
                    store.put(Record(entry.key, current.toString()))
                }
            }
        }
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

    private fun deviceRequest(path: String): Request.Builder {
        val secret = checkNotNull(credentials)
        return Request.Builder().url("${secret.getString("base")}/api/v1/device$path").header("Authorization", "Bearer ${secret.getString("token")}")
            .header("X-AutoHub-Capability", "coordinates-v1")
            .header("X-AutoHub-Loop-Screen", "1")
    }

    private fun body(response: Response): String {
        val value = response.body?.string().orEmpty()
        check(response.isSuccessful) { runCatching { JSONObject(value).getString("error") }.getOrDefault("请求失败（${response.code}）") }
        return value
    }

    private companion object { val JSON_TYPE = "application/json".toMediaType() }
}
