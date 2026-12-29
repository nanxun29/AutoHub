package dev.autohub.app

import android.content.res.AssetFileDescriptor
import android.os.ParcelFileDescriptor
import com.sun.jna.Callback
import com.sun.jna.Library
import com.sun.jna.Native
import com.sun.jna.NativeLibrary
import com.sun.jna.Pointer
import com.sun.jna.ptr.ByteByReference
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean
import java.util.zip.ZipInputStream

/** Shared by the Shizuku and Root execution services. */
class MaaService : IMaaService.Stub() {
    private val running = AtomicBoolean(false)
    // Snapshot readers own independent capture resources and never release the automation lock.
    private val snapshotting = AtomicBoolean(false)
    private val handles = Any()
    private var active: Pair<Maa, Pointer>? = null
    private var stopped = false

    private val localRecorder=LocalSteps()
    override fun localSteps(target:String):String {
        if(target.isBlank())return localRecorder.stop()
        localRecorder.start(target)
        return ""
    }
    override fun destroy() { localRecorder.stop(); stop() }

    @Volatile private var pythonDirectory: String = ""

    override fun setPythonDirectory(dir: String?) {
        pythonDirectory = dir.orEmpty()
    }

    override fun stop() {
        cancelActiveRemoteAction()
        MaaAgentSession.stopActive()
        synchronized(handles) {
            stopped = true
            active?.let { (maa, tasker) -> maa.MaaTaskerPostStop(tasker) }
        }
    }

    override fun screenshot(output: ParcelFileDescriptor): String =
        ParcelFileDescriptor.AutoCloseOutputStream(output).use { stream ->
            if (!running.compareAndSet(false, true)) return@use "设备正在执行任务，暂时无法截图"
            var work: File? = null
            try {
                work = java.nio.file.Files.createTempDirectory(File("/data/local/tmp").toPath(), "autohub-preview-").toFile()
                stream.write(captureScreen(work, 8L * 1024 * 1024))
                ""
            } catch (error: Exception) {
                error.message ?: "设备截图失败"
            } finally {
                work?.deleteRecursively()
                running.set(false)
            }
        }

    private val previewing = AtomicBoolean(false)

    override fun preview(output: ParcelFileDescriptor): String =
        ParcelFileDescriptor.AutoCloseOutputStream(output).use { stream ->
            if (!previewing.compareAndSet(false, true)) return@use ""
            var work: File? = null
            try {
                work = java.nio.file.Files.createTempDirectory(File("/data/local/tmp").toPath(), "autohub-live-").toFile()
                livePreview(work, stream).toString()
            } catch (_: Exception) {
                ""
            } finally {
                work?.deleteRecursively()
                previewing.set(false)
            }
        }

    override fun widgetSnapshot(output: ParcelFileDescriptor): String =
        ParcelFileDescriptor.AutoCloseOutputStream(output).use { stream ->
            if (!snapshotting.compareAndSet(false, true)) return@use "正在采集快照"
            try {
                captureWidgetSnapshot(stream)
                ""
            } catch (error: Exception) {
                error.message ?: "控件取件失败"
            } finally {
                snapshotting.set(false)
            }
        }

    override fun ocrSnapshot(output: ParcelFileDescriptor, ocr: AssetFileDescriptor, libraryDirectory: String): String =
        ParcelFileDescriptor.AutoCloseOutputStream(output).use { stream ->
            if (!snapshotting.compareAndSet(false, true)) {
                runCatching { ocr.close() }
                return@use "正在采集快照"
            }
            var work: File? = null
            try {
                work = java.nio.file.Files.createTempDirectory(File("/data/local/tmp").toPath(), "autohub-ocr-").toFile()
                captureOcrSnapshot(work, ocr, libraryDirectory, stream)
                ""
            } catch (error: Exception) {
                error.message ?: "OCR 识别测试失败"
            } catch (error: LinkageError) {
                error.message ?: "无法加载 Maa 原生库"
            } finally {
                runCatching { ocr.close() }
                work?.deleteRecursively()
                snapshotting.set(false)
            }
        }

    override fun remoteAction(payloadJson: String): String {
        val isShell = runCatching {
            org.json.JSONObject(payloadJson).optString("action").trim().equals("shell", ignoreCase = true)
        }.getOrDefault(false)
        if (!isShell && !running.compareAndSet(false, true)) return "设备正在执行任务，暂时无法远程操控"
        return try {
            val data = executeRemoteAction(payloadJson)
            if (data.isNotEmpty()) "OK:$data" else ""
        } catch (error: Exception) {
            error.message ?: "远程操控执行失败"
        } finally {
            if (!isShell) running.set(false)
        }
    }

    override fun cancelRemoteAction(id: String?) {
        cancelActiveRemoteAction(id.orEmpty())
    }

    override fun execute(archive: ParcelFileDescriptor, ocr: AssetFileDescriptor, entry: String, libraryDirectory: String,
        labelComment: String, progress: IMaaProgress, intervention: IMaaIntervention): String {
        if (!running.compareAndSet(false, true)) { archive.close(); ocr.close(); return "执行引擎正忙" }
        val diagnostics = PipelineDiagnostics { message -> runCatching { progress.report(message) } }
        val budget = ExecutionBudget { stop() }
        var work: File? = null
        try {
            synchronized(handles) { stopped = false }
            diagnostics.stage("正在解包插件")
            val root = java.nio.file.Files.createTempDirectory(File("/data/local/tmp").toPath(), "autohub-").toFile()
            work = root
            ParcelFileDescriptor.AutoCloseInputStream(archive).use { unpack(it, root) }
            if (diagnostics.inspect(root, labelComment)) {
                diagnostics.stage("正在准备 OCR 模型")
                prepareOCR(ocr, root)
            }
            diagnostics.stage("正在加载 MaaFramework 原生库")
            val library = File(libraryDirectory, "libMaaFramework.so")
            check(library.isFile) { "APK 缺少 MaaFramework ARM64 原生库" }
            System.setProperty("jna.boot.library.path", libraryDirectory)
            NativeLibrary.addSearchPath("MaaFramework", libraryDirectory)
            val maa = ReentrantSafeMaa(Native.load(library.absolutePath, Maa::class.java))
            diagnostics.stage("正在加载 Pipeline 和插件资源")
            val resource = checkNotNull(maa.MaaResourceCreate()) { "无法初始化 Maa 资源" }
            val usesWidgets = File(root, WIDGET_MARKER).isFile
            val local = ShellController(maa, root, diagnostics::stage, usesWidgets,
                diagnostics.startsWithLaunch(intervention.isolatedNode().orEmpty().ifEmpty { entry })) {
                synchronized(handles) { stopped }
            }
            val widget = if (usesWidgets) WidgetRecognition(maa, local, { synchronized(handles) { stopped } }, diagnostics::stage) else null
            local.textSetter = widget?.let { w -> { text -> w.setFocusedText(text) } }
            val variables = WorkflowVariables()
            runCatching {
                val initJson = intervention.initialVars().orEmpty().trim()
                if (initJson.startsWith("{")) {
                    val obj = org.json.JSONObject(initJson)
                    for (k in obj.keys()) {
                        variables.set(k, obj.optString(k))
                    }
                }
            }
            local.textResolver = { raw -> variables.resolve(raw) { missing -> diagnostics.stage("变量「$missing」未设置，按空值处理") } }
            val adaptive = AdaptiveCoordinates(maa, local, diagnostics::stage)
            val policies = RecognitionPolicies(maa, diagnostics::stage, variables).apply { pendingLaunch = local::pendingLaunch }
            val loopScreen = LoopScreen(maa, root, adaptive, { synchronized(handles) { stopped } }, diagnostics::stage)
            val appTests = AppTestAction(root, intervention, { synchronized(handles) { stopped } }, diagnostics::stage)
            val interactive = InteractivePipeline(local, root, intervention, variables, { synchronized(handles) { stopped } }, diagnostics::stage)
            val aiPipeline = AiPipeline(local, root, intervention, variables, { synchronized(handles) { stopped } }, diagnostics::stage)
            var controller: Pointer? = null
            var tasker: Pointer? = null
            val checkAndroid = CustomRecognition { _, _, _, _, _, _, roi, _, box, detail ->
                val written = maa.MaaRectSet(box, maa.MaaRectGetX(roi), maa.MaaRectGetY(roi),
                    maa.MaaRectGetW(roi).coerceAtLeast(1), maa.MaaRectGetH(roi).coerceAtLeast(1))
                maa.MaaStringBufferSet(detail, "{}")
                written
            }
            val sleepAction = CustomAction { _, _, _, _, params, _, _, _ ->
                val raw = params.getString(0, "UTF-8")
                val cfg = runCatching { org.json.JSONObject(raw) }.getOrNull()
                val minMs = cfg?.optInt("minMs", 1000)?.coerceIn(100, 300000) ?: 1000
                val maxMs = cfg?.optInt("maxMs", minMs)?.coerceIn(minMs, 300000) ?: minMs
                val total = if (maxMs > minMs) kotlin.random.Random.nextInt(minMs, maxMs + 1) else minMs
                val deadline = android.os.SystemClock.elapsedRealtime() + total
                while (!synchronized(handles) { stopped }) {
                    val left = deadline - android.os.SystemClock.elapsedRealtime()
                    if (left <= 0) break
                    android.os.SystemClock.sleep(minOf(left, 50L))
                }
                if (synchronized(handles) { stopped }) 0 else 1
            }
            val verifyChangeAction = CustomAction { _, _, _, _, params, _, _, _ ->
                runCatching {
                    val cfg = org.json.JSONObject(params.getString(0, "UTF-8"))
                    if (local.verifyChange(cfg.optString("package"),cfg.optInt("timeoutMs",5000).coerceIn(300,60000)) {
                        synchronized(handles) { stopped }
                    }) 1.toByte() else 0.toByte()
                }.getOrDefault(0.toByte())
            }
            val restoreAppAction = CustomAction { _, _, _, _, params, _, _, _ ->
                runCatching {
                    val options = org.json.JSONObject(params.getString(0, "UTF-8"))
                    if (local.restoreApp(options.getString("package"), options) { synchronized(handles) { stopped } }) 1.toByte() else 0.toByte()
                }.getOrDefault(0.toByte())
            }
            val wakeUpAction = CustomAction { _, _, _, _, params, _, _, _ ->
                val rawPin = runCatching {
                    val s = params?.getString(0, "UTF-8").orEmpty()
                    if (s.isNotBlank()) org.json.JSONObject(s).optString("pin") else ""
                }.getOrDefault("")
                val resolvedPin = if (rawPin.isNotEmpty()) variables.resolve(rawPin) else ""
                if (local.wakeUp(resolvedPin)) 1.toByte() else 0.toByte()
            }
            val screenOffAction = CustomAction { _, _, _, _, _, _, _, _ ->
                if (local.screenOff()) 1.toByte() else 0.toByte()
            }
            val clearInputAction = CustomAction { _, _, _, _, _, _, _, _ ->
                if (local.clearInput()) 1.toByte() else 0.toByte()
            }
            val typeKeysAction = CustomAction { _, _, _, _, params, _, _, _ ->
                runCatching {
                    val cfg = org.json.JSONObject(params.getString(0, "UTF-8"))
                    val rawText = cfg.optString("text")
                    val resolved = variables.resolve(rawText)
                    val intervalMs = cfg.optLong("intervalMs", 25L)
                    if (resolved.isEmpty()) {
                        diagnostics.stage("逐键输入失败 · 渲染后的文本为空")
                        return@runCatching 0.toByte()
                    }
                    if (local.typeKeys(resolved, intervalMs)) 1.toByte() else 0.toByte()
                }.getOrElse {
                    diagnostics.stage("逐键输入异常 · ${it.message ?: it.javaClass.simpleName}")
                    0.toByte()
                }
            }
            val webViewAction = CustomAction { _, _, _, _, params, _, _, _ ->
                runCatching {
                    val cfg = org.json.JSONObject(params.getString(0, "UTF-8"))
                    val op = cfg.optString("op", "click").trim()
                    val selector = variables.resolve(cfg.optString("selector"))
                    val text = variables.resolve(cfg.optString("text"))
                    val jsCode = variables.resolve(cfg.optString("js"))
                    val index = cfg.optInt("index", 0)
                    val pkg = variables.resolve(cfg.optString("packageName"))
                    diagnostics.stage("正在执行 WebView 操作 ($op)")
                    val result = WebViewCdp.executeAction(
                        op = op,
                        selector = selector,
                        text = text,
                        jsCode = jsCode,
                        index = index,
                        packageName = pkg,
                    )
                    val saveAs = cfg.optString("saveAs").trim()
                    if (saveAs.isNotEmpty()) {
                        val extracted = WorkflowVariables.extractText(result, cfg.optString("saveRegex"))
                        variables.set(saveAs, extracted)
                        variables.set("last_text", extracted)
                    }
                    1.toByte()
                }.getOrElse {
                    diagnostics.stage("WebView 操作失败 · ${it.message ?: it.javaClass.simpleName}")
                    0.toByte()
                }
            }
            val httpAction = CustomAction { _, _, _, _, params, _, _, _ ->
                runCatching {
                    val cfg = org.json.JSONObject(params.getString(0, "UTF-8"))
                    val method = cfg.optString("method", "GET")
                    val url = variables.resolve(cfg.optString("url")).trim()
                    val body = variables.resolve(cfg.optString("body"))
                    val headers = org.json.JSONObject()
                    cfg.optJSONObject("headers")?.let { h ->
                        for (k in h.keys()) headers.put(k, variables.resolve(h.optString(k)))
                    }
                    val reqPayload = org.json.JSONObject()
                        .put("method", method)
                        .put("url", url)
                        .put("headers", headers)
                        .put("body", body)
                        .put("timeoutSeconds", cfg.optInt("timeoutSeconds", 15))
                    diagnostics.stage("正在发送 HTTP $method 请求")
                    val respText = intervention.httpRequest(reqPayload.toString())
                    val resp = org.json.JSONObject(respText)
                    val err = resp.optString("error").trim()
                    if (err.isNotEmpty()) {
                        diagnostics.stage("HTTP 请求失败 · $err")
                        return@runCatching 0.toByte()
                    }
                    val ok = resp.optBoolean("ok", false)
                    val status = resp.optInt("statusCode", 0)
                    val respBody = resp.optString("body")
                    val saveAs = cfg.optString("saveAs").trim()
                    if (saveAs.isNotEmpty()) {
                        val extracted = WorkflowVariables.extractText(respBody, cfg.optString("saveRegex"))
                        variables.set(saveAs, extracted)
                        variables.set("last_text", extracted)
                    }
                    diagnostics.stage("HTTP 请求完成（HTTP $status）")
                    if (ok) 1.toByte() else 0.toByte()
                }.getOrElse {
                    diagnostics.stage("HTTP 请求异常 · ${it.message ?: it.javaClass.simpleName}")
                    0.toByte()
                }
            }
            val sharedVarAction = CustomAction { _, _, _, _, params, _, _, _ ->
                runCatching {
                    val cfg = org.json.JSONObject(params.getString(0, "UTF-8"))
                    val op = cfg.optString("op", "get").trim().lowercase()
                    val rawNs = variables.resolve(cfg.optString("namespace")).trim()
                    val ns = rawNs.ifEmpty {
                        variables.get("orchestration_run_id")?.trim().orEmpty().ifEmpty { "default" }
                    }
                    val key = variables.resolve(cfg.optString("key")).trim()
                    if (key.isEmpty()) {
                        diagnostics.stage("共享变量缺少键名")
                        return@runCatching 0.toByte()
                    }
                    when (op) {
                        "set" -> {
                            val value = variables.resolve(cfg.optString("value"))
                            val ttl = cfg.optInt("ttlSeconds", 3600)
                            val payload = org.json.JSONObject()
                                .put("op", "set")
                                .put("namespace", ns)
                                .put("key", key)
                                .put("value", value)
                                .put("ttlSeconds", ttl)
                            val resp = org.json.JSONObject(intervention.sharedVar(payload.toString()))
                            val err = resp.optString("error").trim()
                            if (err.isNotEmpty()) {
                                diagnostics.stage("写入共享变量失败 · $err")
                                return@runCatching 0.toByte()
                            }
                            diagnostics.stage("已写入共享变量「$ns/$key」")
                            1.toByte()
                        }
                        "delete" -> {
                            val payload = org.json.JSONObject()
                                .put("op", "delete")
                                .put("namespace", ns)
                                .put("key", key)
                            val resp = org.json.JSONObject(intervention.sharedVar(payload.toString()))
                            val err = resp.optString("error").trim()
                            if (err.isNotEmpty()) {
                                diagnostics.stage("删除共享变量失败 · $err")
                                return@runCatching 0.toByte()
                            }
                            diagnostics.stage("已删除共享变量「$ns/$key」")
                            1.toByte()
                        }
                        "get", "wait" -> {
                            val expected = variables.resolve(cfg.optString("expected"))
                            val totalTimeout = if (op == "wait") cfg.optInt("timeoutSeconds", 60).coerceIn(1, 600) else 0
                            val deadline = System.currentTimeMillis() + totalTimeout * 1000L
                            var foundValue: String? = null
                            if (op == "wait") {
                                diagnostics.stage("正在等待共享变量「$ns/$key」（最长 ${totalTimeout}s）")
                            }
                            while (true) {
                                if (synchronized(handles) { stopped }) return@runCatching 0.toByte()
                                val remainSec = if (op == "wait") {
                                    ((deadline - System.currentTimeMillis() + 999L) / 1000L).toInt().coerceIn(0, 25)
                                } else 0
                                val payload = org.json.JSONObject()
                                    .put("op", "get")
                                    .put("namespace", ns)
                                    .put("key", key)
                                    .put("expected", expected)
                                    .put("waitSeconds", remainSec)
                                val resp = org.json.JSONObject(intervention.sharedVar(payload.toString()))
                                val err = resp.optString("error").trim()
                                if (err.isNotEmpty()) {
                                    diagnostics.stage("读取共享变量失败 · $err")
                                    return@runCatching 0.toByte()
                                }
                                if (resp.optBoolean("found", false)) {
                                    foundValue = resp.optString("value")
                                    break
                                }
                                if (op != "wait" || System.currentTimeMillis() >= deadline) break
                            }
                            if (foundValue == null) {
                                diagnostics.stage(if (op == "wait") "等待共享变量「$ns/$key」超时" else "共享变量「$ns/$key」不存在")
                                return@runCatching 0.toByte()
                            }
                            val saveAs = cfg.optString("saveAs").trim()
                            val extracted = WorkflowVariables.extractText(foundValue, cfg.optString("saveRegex"))
                            if (saveAs.isNotEmpty()) {
                                variables.set(saveAs, extracted)
                            }
                            variables.set("last_text", extracted)
                            diagnostics.stage("已获取共享变量「$ns/$key」")
                            1.toByte()
                        }
                        else -> 0.toByte()
                    }
                }.getOrElse {
                    diagnostics.stage("共享变量操作异常 · ${it.message ?: it.javaClass.simpleName}")
                    0.toByte()
                }
            }
            val setVarAction = CustomAction { _, _, _, _, params, _, _, _ ->
                runCatching {
                    val cfg = org.json.JSONObject(params.getString(0, "UTF-8"))
                    val name = cfg.optString("name").trim()
                    if (name.isEmpty()) return@runCatching 0.toByte()
                    val op = cfg.optString("op", "set").trim().lowercase()
                    val rawVal = cfg.optString("value")
                    val regex = cfg.optString("regex").trim()
                    if (op == "inc") {
                        variables.increment(name, variables.resolve(rawVal))
                    } else {
                        val interpolated = variables.resolve(rawVal)
                        val finalVal = if (regex.isNotEmpty()) WorkflowVariables.extractText(interpolated, regex) else interpolated
                        variables.set(name, finalVal)
                    }
                    diagnostics.stage("已设置变量「$name」")
                    1.toByte()
                }.getOrDefault(0.toByte())
            }
            val reuseNodes = mutableSetOf<String>()
            val executionHooks = mutableMapOf<String, org.json.JSONObject>()
            val saveAsRules = mutableMapOf<String, Pair<String, String>>()
            var usesCoordinates = false
            val contextSink = MaaEventSink { context, event, details, _ ->
                if (event != null && details != null) {
                    if (event == "Node.Recognition.Starting") {
                        val nodeId = runCatching { org.json.JSONObject(details).optString("name") }.getOrDefault("")
                        local.reuseNextScreen = nodeId in reuseNodes
                    }
                    if (event == "Node.Recognition.Succeeded" && saveAsRules.isNotEmpty() && context != null) {
                        runCatching {
                            val obj = org.json.JSONObject(details)
                            val nodeId = obj.optString("name")
                            val rule = saveAsRules[nodeId]
                            val recoId = obj.optLong("reco_id", 0L)
                            if (rule != null && recoId != 0L) {
                                val buf = maa.MaaStringBufferCreate()
                                val box = maa.MaaRectCreate()
                                try {
                                    val hit = ByteByReference()
                                    if (buf != null && box != null && maa.MaaTaskerGetRecognitionDetail(
                                            maa.MaaContextGetTasker(context), recoId, null, null, hit, box, buf, null, null
                                        ).toInt() != 0) {
                                        val detailStr = maa.MaaStringBufferGet(buf)?.getString(0, "UTF-8").orEmpty().ifEmpty { "{}" }
                                        val detail = org.json.JSONObject(detailStr)
                                        val rawText = detail.optJSONObject("best")?.optString("text").orEmpty()
                                            .ifEmpty { detail.optJSONArray("all")?.optJSONObject(0)?.optString("text").orEmpty() }
                                            .ifEmpty { detail.optString("text").orEmpty() }
                                        val extracted = WorkflowVariables.extractText(rawText, rule.second)
                                        variables.set(rule.first, extracted)
                                        variables.set("last_text", extracted)
                                        diagnostics.stage("已提取变量「${rule.first}」")
                                    }
                                } finally {
                                    if (box != null) maa.MaaRectDestroy(box)
                                    if (buf != null) maa.MaaStringBufferDestroy(buf)
                                }
                            }
                        }
                    }
                    if (context != null && usesCoordinates) runCatching { adaptive.remember(context, event, details) }
                    if (executionHooks.isNotEmpty() && event.startsWith("Node.Action.")) runCatching {
                        val node = org.json.JSONObject(details).optString("name")
                        val hooks = executionHooks[node] ?: return@runCatching
                        val key = when (event) {
                            "Node.Action.Starting" -> "before"
                            "Node.Action.Succeeded" -> "after"
                            "Node.Action.Failed" -> "failure"
                            else -> return@runCatching
                        }
                        hooks.optString(key).takeIf { it.isNotBlank() }?.let { variables.set(it, node) }
                        if (key == "after" && hooks.optBoolean("checkpoint")) {
                            variables.set("last_checkpoint", node)
                            progress.report("执行检查点 · $node")
                        }
                    }
                    val stage = when (event) {
                        "Node.Recognition.Starting" -> "识别前"
                        "Node.Action.Starting" -> "动作前"
                        "Node.Action.Succeeded" -> "动作后"
                        else -> null
                    }
                    if (stage != null && widget?.inBatch != true) runCatching {
                        val id = org.json.JSONObject(details).optString("name").take(128)
                        if (id.startsWith("__autohub_")) return@runCatching
                        if (stage == "动作前" && widget?.isBatch(id) == true) return@runCatching
                        val label = "$stage · $id"
                        while (!synchronized(handles) { stopped } && intervention.holdStage(label)) {
                            android.os.SystemClock.sleep(120)
                        }
                    }.onFailure { stop() }
                    runCatching { diagnostics.native(event, details) { local.failure } }
                }
            }
            try {
                val isolated = intervention.isolatedNode().orEmpty()
                runCatching {
                    val wf = File(root, "pipeline/workflow.json")
                    if (wf.isFile) {
                        val obj = org.json.JSONObject(wf.readText())
                        for (k in obj.keys()) {
                            val attach = obj.optJSONObject(k)?.optJSONObject("attach") ?: continue
                            if (attach.optBoolean("autohubReuse")) {
                                reuseNodes.add(k)
                            }
                            attach.optJSONObject("autohubHooks")?.let { executionHooks[k] = it }
                            val saveAs = attach.optString("autohubSaveAs").trim()
                            if (saveAs.isNotEmpty()) {
                                saveAsRules[k] = saveAs to attach.optString("autohubSaveRegex")
                            }
                        }
                    }
                }
                widget?.reuseNodes = reuseNodes.toSet()
                val startNodes = if (isolated.isEmpty()) listOf(policies.prepare(root, entry, resource)) else isolateNode(root, isolated)
                usesCoordinates = adaptive.prepare(root)
                if (usesCoordinates) adaptive.register(resource)
                widget?.register(resource)
                widget?.prepareBatches(root, resource, intervention)
                if (loopScreen.prepare()) loopScreen.register(resource)
                if (File(root, APP_TEST_MARKER).isFile) appTests.register(maa, resource)
                if (File(root, INTERACTIVE_MARKER).isFile) interactive.register(maa, resource)
                check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubSleep", sleepAction, null).toInt() != 0) {
                    "无法注册内置等待动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, SET_VAR_ACTION, setVarAction, null).toInt() != 0) {
                    "无法注册内置变量设置动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubVerifyChangeV1", verifyChangeAction, null).toInt() != 0)
                check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubRestoreAppV1", restoreAppAction, null).toInt() != 0)
                check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubWakeUp", wakeUpAction, null).toInt() != 0) {
                    "无法注册内置亮屏动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubScreenOff", screenOffAction, null).toInt() != 0) {
                    "无法注册内置息屏动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubClearInput", clearInputAction, null).toInt() != 0) {
                    "无法注册内置清空输入框动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, TYPE_KEYS_ACTION, typeKeysAction, null).toInt() != 0) {
                    "无法注册内置逐键输入动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, WEBVIEW_ACTION, webViewAction, null).toInt() != 0) {
                    "无法注册内置 WebView DOM 动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubHttp", httpAction, null).toInt() != 0) {
                    "无法注册内置 HTTP 请求动作"
                }
                check(maa.MaaResourceRegisterCustomAction(resource, SHARED_VAR_ACTION, sharedVarAction, null).toInt() != 0) {
                    "无法注册内置共享变量动作"
                }
                aiPipeline.register(maa, resource)
                val bundle = maa.MaaResourcePostBundle(resource, root.absolutePath)
                check(bundle != 0L && maa.MaaResourceWait(resource, bundle) == SUCCEEDED) { "加载 Pipeline 失败" }
                synchronized(handles) { check(!stopped) { "任务已停止" } }
                diagnostics.stage("正在连接 Android 本机控制器")
                controller = checkNotNull(maa.MaaCustomControllerCreate(local.callbacks, null)) { "无法创建 Android 本机控制器" }
                val connect = maa.MaaControllerPostConnection(controller)
                check(connect != 0L && maa.MaaControllerWait(controller, connect) == SUCCEEDED) {
                    local.failure ?: "Android 本机控制器连接失败"
                }
                tasker = checkNotNull(maa.MaaTaskerCreate()) { "无法创建 Maa 执行器" }
                check(maa.MaaTaskerBindResource(tasker, resource).toInt() != 0 && maa.MaaTaskerBindController(tasker, controller).toInt() != 0) { "无法绑定 Maa 资源或控制器" }
                check(maa.MaaTaskerAddContextSink(tasker, contextSink, null) > 0L) { "无法订阅 Maa 执行事件" }
                var agentSession: MaaAgentSession? = null
                try {
                    if (File(root, AGENT_MARKER).isFile) {
                        val pyDir = pythonDirectory.trim()
                        check(pyDir.isNotEmpty()) { "Python 运行时目录未初始化" }
                        agentSession = MaaAgentSession.startIfPresent(
                            workDir = root,
                            pythonRoot = File(pyDir),
                            libraryDirectory = libraryDirectory,
                            maa = maa,
                            resource = resource,
                            controller = controller,
                            tasker = tasker,
                            report = diagnostics::stage,
                        )
                    }
                    // Register built-in CheckIsAndroid after Python Agent connects so third-party agents
                    // that define their own CheckIsAndroid (e.g. narutomobile) don't fail AgentClient::connect
                    // with a duplicate custom recognition name error.
                    val checkAndroidRegistered = maa.MaaResourceRegisterCustomRecognition(resource, "CheckIsAndroid", checkAndroid, null).toInt() != 0
                    if (agentSession == null) {
                        check(checkAndroidRegistered) { "无法注册内置 Android 识别" }
                    }
                    if (File(root, BUDGET_MARKER).isFile) {
                        val seconds = org.json.JSONObject(File(root, "plugin.json").readText()).getInt("budgetSeconds")
                        require(seconds in 1..86400) { "任务总时限无效" }
                        budget.start(seconds * 1000L)
                    }
                    diagnostics.stage("正在启动 Pipeline")
                    for (startNode in startNodes) {
                        while (true) {
                            val task = synchronized(handles) {
                                check(!stopped) { "任务已停止" }
                                active = maa to tasker
                                maa.MaaTaskerPostTask(tasker, startNode, "{}")
                            }
                            val success = task != 0L && maa.MaaTaskerWait(tasker, task) == SUCCEEDED
                            policies.verificationFailure?.let { error(it) }
                            if (success) break
                            check(isolated.isNotEmpty() && startNode != isolated) { "Maa Pipeline 执行失败或已停止" }
                            diagnostics.stage("上游识别失败「$startNode」，请调整页面后重试或停止")
                            while (!synchronized(handles) { stopped } && intervention.holdStage("重试识别 · $startNode")) {
                                android.os.SystemClock.sleep(120)
                            }
                        }
                    }
                } finally {
                    runCatching { intervention.reportOutputs(variables.snapshotNonSecretJson()) }
                    agentSession?.close()
                }
            } finally {
                budget.close()
                synchronized(handles) { active = null }
                tasker?.let(maa::MaaTaskerDestroy)
                controller?.let(maa::MaaControllerDestroy)
                widget?.close()
                local.close()
                maa.MaaResourceDestroy(resource)
                maa.close()
                java.lang.ref.Reference.reachabilityFence(sharedVarAction)
                java.lang.ref.Reference.reachabilityFence(verifyChangeAction)
                java.lang.ref.Reference.reachabilityFence(restoreAppAction)
                java.lang.ref.Reference.reachabilityFence(checkAndroid)
                java.lang.ref.Reference.reachabilityFence(sleepAction)
                java.lang.ref.Reference.reachabilityFence(contextSink)
                java.lang.ref.Reference.reachabilityFence(adaptive)
                java.lang.ref.Reference.reachabilityFence(policies)
                java.lang.ref.Reference.reachabilityFence(loopScreen)
                java.lang.ref.Reference.reachabilityFence(appTests)
                java.lang.ref.Reference.reachabilityFence(interactive)
                java.lang.ref.Reference.reachabilityFence(widget)
                java.lang.ref.Reference.reachabilityFence(setVarAction)
                java.lang.ref.Reference.reachabilityFence(wakeUpAction)
                java.lang.ref.Reference.reachabilityFence(screenOffAction)
                java.lang.ref.Reference.reachabilityFence(clearInputAction)
                java.lang.ref.Reference.reachabilityFence(typeKeysAction)
                java.lang.ref.Reference.reachabilityFence(webViewAction)
                java.lang.ref.Reference.reachabilityFence(httpAction)
                java.lang.ref.Reference.reachabilityFence(aiPipeline)
            }
            return if (budget.expired) diagnostics.failure("任务超过总时限，已请求停止") else ""
        } catch (failure: Exception) {
            return diagnostics.failure(if (budget.expired) "任务超过总时限，已请求停止" else failure.message ?: "Maa 执行失败")
        } catch (failure: LinkageError) {
            return diagnostics.failure(failure.message ?: failure.cause?.message ?: "无法加载 Maa 原生库")
        } finally {
            runCatching { archive.close() }
            runCatching { ocr.close() }
            work?.deleteRecursively()
            running.set(false)
        }
    }

    private companion object { const val SUCCEEDED = 3000 }
}

// Re-entering MaaFramework from a JNA callback on a native C++ thread causes JNA to detach
// the thread on inner callback return while outer Java frames are still active, aborting ART.
// Offloading reentrant MaaContextRun* calls to a JVM-managed thread keeps JNA from detaching.
private class ReentrantSafeMaa(private val delegate: Maa) : Maa by delegate {
    private val pool = java.util.concurrent.Executors.newCachedThreadPool { task ->
        Thread(task, "autohub-maa-worker").apply { isDaemon = true }
    }
    private val managed = ThreadLocal.withInitial { false }

    private fun <T> runManaged(block: () -> T): T {
        if (managed.get() == true) return block()
        return try {
            pool.submit<T> {
                managed.set(true)
                try {
                    block()
                } finally {
                    managed.remove()
                }
            }.get()
        } catch (e: java.util.concurrent.ExecutionException) {
            throw e.cause ?: e
        }
    }

    override fun MaaContextRunRecognition(context: Pointer, entry: String, override: String, image: Pointer): Long =
        runManaged { delegate.MaaContextRunRecognition(context, entry, override, image) }

    override fun MaaContextRunActionDirect(taskerContext: Pointer, type: String, params: String, box: Pointer, detail: String): Long =
        runManaged { delegate.MaaContextRunActionDirect(taskerContext, type, params, box, detail) }

    fun close() {
        pool.shutdownNow()
    }
}

internal fun prepareOCR(ocr: AssetFileDescriptor, root: File) {
    val folder = File(root, "model/ocr").apply { mkdirs() }
    val remaining = mutableSetOf("det.onnx", "rec.onnx", "keys.txt")
    ZipInputStream(ocr.createInputStream()).use { zip ->
        while (true) {
            val entry = zip.nextEntry ?: break
            check(!entry.isDirectory && remaining.remove(entry.name)) { "内置 OCR 模型文件无效" }
            File(folder, entry.name).outputStream().use { zip.copyTo(it) }
        }
    }
    check(remaining.isEmpty()) { "内置 OCR 模型不完整" }
}

fun interface CustomRecognition : Callback {
    fun invoke(context: Pointer, taskId: Long, node: Pointer, name: Pointer, params: Pointer,
        image: Pointer, roi: Pointer, argument: Pointer?, box: Pointer, detail: Pointer): Byte
}

fun interface MaaEventSink : Callback {
    fun invoke(handle: Pointer?, message: String?, details: String?, argument: Pointer?)
}

fun interface CustomAction : Callback {
    fun invoke(context: Pointer, taskId: Long, node: Pointer, name: Pointer, params: Pointer,
        recognitionId: Long, box: Pointer, argument: Pointer?): Byte
}

interface Maa : Library {
    fun MaaResourceCreate(): Pointer?
    fun MaaResourcePostBundle(resource: Pointer, path: String): Long
    fun MaaResourceWait(resource: Pointer, task: Long): Int
    fun MaaResourceRegisterCustomRecognition(resource: Pointer, name: String, recognition: CustomRecognition, argument: Pointer?): Byte
    fun MaaResourceRegisterCustomAction(resource: Pointer, name: String, action: CustomAction, argument: Pointer?): Byte
    fun MaaRectCreate(): Pointer?
    fun MaaRectDestroy(rect: Pointer)
    fun MaaRectSet(rect: Pointer, x: Int, y: Int, width: Int, height: Int): Byte
    fun MaaRectGetX(rect: Pointer): Int
    fun MaaRectGetY(rect: Pointer): Int
    fun MaaRectGetW(rect: Pointer): Int
    fun MaaRectGetH(rect: Pointer): Int
    fun MaaStringBufferCreate(): Pointer?
    fun MaaStringBufferDestroy(buffer: Pointer)
    fun MaaStringBufferGet(buffer: Pointer): Pointer?
    fun MaaStringBufferSet(buffer: Pointer, value: String): Byte
    fun MaaResourceDestroy(resource: Pointer)
    fun MaaCustomControllerCreate(callbacks: ShellControllerCallbacks, arg: Pointer?): Pointer?
    fun MaaImageBufferSetEncoded(buffer: Pointer, data: ByteArray, size: Long): Byte
    fun MaaImageBufferWidth(buffer: Pointer): Int
    fun MaaImageBufferHeight(buffer: Pointer): Int
    fun MaaControllerPostConnection(controller: Pointer): Long
    fun MaaControllerPostScreencap(controller: Pointer): Long
    fun MaaControllerWait(controller: Pointer, task: Long): Int
    fun MaaControllerDestroy(controller: Pointer)
    fun MaaTaskerCreate(): Pointer?
    fun MaaTaskerAddContextSink(tasker: Pointer, sink: MaaEventSink, argument: Pointer?): Long
    fun MaaTaskerBindResource(tasker: Pointer, resource: Pointer): Byte
    fun MaaTaskerBindController(tasker: Pointer, controller: Pointer): Byte
    fun MaaTaskerPostTask(tasker: Pointer, entry: String, override: String): Long
    fun MaaTaskerGetController(tasker: Pointer): Pointer
    fun MaaContextGetTasker(context: Pointer): Pointer
    fun MaaContextRunRecognition(context: Pointer, entry: String, override: String, image: Pointer): Long
    fun MaaContextRunActionDirect(taskerContext: Pointer, type: String, params: String, box: Pointer, detail: String): Long
    fun MaaTaskerGetRecognitionDetail(tasker: Pointer, id: Long, name: Pointer?, algorithm: Pointer?, hit: ByteByReference,
        box: Pointer, detail: Pointer?, raw: Pointer?, draws: Pointer?): Byte
    fun MaaTaskerGetActionDetail(tasker: Pointer, id: Long, name: Pointer?, action: Pointer?, box: Pointer?,
        success: ByteByReference, detail: Pointer?): Byte
    fun MaaTaskerWait(tasker: Pointer, task: Long): Int
    fun MaaTaskerPostStop(tasker: Pointer): Long
    fun MaaTaskerDestroy(tasker: Pointer)
}
