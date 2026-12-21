package dev.autohub.app

import android.accessibilityservice.AccessibilityServiceInfo
import android.app.UiAutomation
import android.os.Bundle
import android.os.HandlerThread
import android.os.Looper
import android.os.Process
import android.util.Base64
import android.view.accessibility.AccessibilityNodeInfo
import android.view.accessibility.AccessibilityWindowInfo
import com.sun.jna.Pointer
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.io.File
import java.io.OutputStream
import java.util.concurrent.Callable
import java.util.concurrent.ExecutionException
import java.util.concurrent.ScheduledThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import kotlin.math.ceil
import kotlin.math.floor

internal const val WIDGET_MARKER = "autohub-widgets-v1.json"
internal const val WIDGET_HEADER = "X-AutoHub-Android-Widget"
private const val WIDGET_RECOGNITION = "AutoHubAndroidWidgetV1"
private val selectorFields = listOf("resourceId", "text", "description", "packageName", "className")
private val widgetWorker = ScheduledThreadPoolExecutor(1) { task ->
    Thread(task, "autohub-widget-query").apply { isDaemon = true }
}.apply { removeOnCancelPolicy = true }

internal fun validWidgetSelector(fields: Map<String, String>) =
    selectorFields.take(3).any { !fields[it].isNullOrBlank() } ||
        (!fields["className"].isNullOrBlank() && !fields["packageName"].isNullOrBlank())

internal data class AndroidWidget(val attributes: Map<String, String>, val bounds: CoordinateBox, val depth: Int, val path: String = "") {
    fun json(): JSONObject = JSONObject(attributes).put("treePath", path).put("depth", depth).put("bounds", JSONArray(listOf(
        bounds.x, bounds.y, bounds.x + bounds.width, bounds.y + bounds.height,
    )))
}

internal fun widgetBoundsInImage(bounds: CoordinateBox, display: ScreenGeometry, image: CoordinateFrame): CoordinateBox {
    val scaleX = image.width.toDouble() / display.width
    val scaleY = image.height.toDouble() / display.height
    val left = floor(bounds.x * scaleX).toInt()
    val top = floor(bounds.y * scaleY).toInt()
    val right = ceil((bounds.x + bounds.width) * scaleX).toInt()
    val bottom = ceil((bounds.y + bounds.height) * scaleY).toInt()
    return CoordinateBox(left, top, right - left, bottom - top).intersect(image)
}

internal fun matchingWidgetBoxes(widgets: List<AndroidWidget>, selector: Map<String, String>, display: ScreenGeometry,
    image: CoordinateFrame, roi: CoordinateBox): List<CoordinateBox> = widgets.mapNotNull { widget ->
    if (!selector.all { (key, value) -> widget.attributes[key] == value }) return@mapNotNull null
    val box = widgetBoundsInImage(widget.bounds, display, image)
    val x = box.x + box.width / 2
    val y = box.y + box.height / 2
    box.takeIf { x >= roi.x && x < roi.x + roi.width && y >= roi.y && y < roi.y + roi.height }
}

internal data class WidgetTree(val window: Int, val geometry: ScreenGeometry, val widgets: List<AndroidWidget>)

internal class WidgetTreeSession : Closeable {
    // Binder operations and disposal share one worker across the controller process.
    private var automation: UiAutomation? = null
    private var callbacks: HandlerThread? = null
    @Volatile private var closed = false
    @Volatile var released = false
        private set

    fun <T> query(timeoutSeconds: Long, block: (WidgetTreeSession) -> T): T {
        check(!closed) { "控件树会话已关闭，请重试" }
        val operation = widgetWorker.submit(Callable {
            check(!closed)
            block(this)
        })
        return try {
            operation.get(timeoutSeconds, TimeUnit.SECONDS)
        } catch (_: TimeoutException) {
            operation.cancel(true)
            close()
            error("读取 Android 控件树超时")
        } catch (error: ExecutionException) {
            throw error.cause ?: error
        } catch (error: InterruptedException) {
            operation.cancel(true)
            close()
            throw error
        }
    }

    private fun connect(): UiAutomation {
        automation?.let { return it }
        check(Process.myUid() == 2000 || Process.myUid() == 0) { "请授权 Root 或 Shizuku" }
        val thread = HandlerThread("autohub-widget-events").apply { start() }
        callbacks = thread
        try {
            val connection = Class.forName("android.app.UiAutomationConnection").getConstructor().newInstance()
            val service = UiAutomation::class.java.getConstructor(Looper::class.java,
                Class.forName("android.app.IUiAutomationConnection")).newInstance(thread.looper, connection)
            automation = service
            UiAutomation::class.java.getMethod("connect", Int::class.javaPrimitiveType)
                .invoke(service, UiAutomation.FLAG_DONT_SUPPRESS_ACCESSIBILITY_SERVICES)
            val info = service.serviceInfo
            info.flags = info.flags or AccessibilityServiceInfo.FLAG_INCLUDE_NOT_IMPORTANT_VIEWS or
                AccessibilityServiceInfo.FLAG_REPORT_VIEW_IDS or AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS
            service.serviceInfo = info
            return service
        } catch (error: Exception) {
            release()
            throw IllegalStateException("执行服务无法打开 Android 控件树", error)
        }
    }

    @Suppress("DEPRECATION")
    fun watch(target:String,onEvent: (android.view.accessibility.AccessibilityEvent) -> Unit) {
        val service=connect()
        val options=service.serviceInfo
        options.packageNames=arrayOf(target)
        options.eventTypes=android.view.accessibility.AccessibilityEvent.TYPE_VIEW_CLICKED or
            android.view.accessibility.AccessibilityEvent.TYPE_VIEW_SCROLLED
        service.serviceInfo=options
        service.setOnAccessibilityEventListener { event -> onEvent(event) }
    }

    private fun activeAppRoot(service: UiAutomation): AccessibilityNodeInfo {
        val windows = service.windows
        try {
            val appWindow = windows
                .filter { it.type == AccessibilityWindowInfo.TYPE_APPLICATION && it.root != null }
                .sortedByDescending { (if (it.isActive) 4 else 0) + (if (it.isFocused) 2 else 0) }
                .firstOrNull()
            val appRoot = appWindow?.root
            if (appRoot != null) return appRoot
        } finally {
            windows.forEach { it.recycle() }
        }
        return checkNotNull(service.rootInActiveWindow) { "活动窗口未提供 Android 控件树" }
    }

    @Suppress("DEPRECATION")
    private fun findFirstEditable(root: AccessibilityNodeInfo, depth: Int = 0): AccessibilityNodeInfo? {
        if (depth > 40) return null
        if (root.isVisibleToUser && root.isEditable && !root.isPassword) return root
        for (i in 0 until root.childCount) {
            val child = root.getChild(i) ?: continue
            val found = findFirstEditable(child, depth + 1)
            if (found != null) {
                if (found !== child) child.recycle()
                return found
            }
            child.recycle()
        }
        return null
    }

    private fun refreshCache(service: UiAutomation) {
        if (android.os.Build.VERSION.SDK_INT >= 34) {
            service.clearCache()
            return
        }
        // Older releases have a shared cache. Some vendor builds hide both
        // overloads, in which case rely on normal accessibility events.
        try {
            val type = Class.forName("android.view.accessibility.AccessibilityInteractionClient")
            val client = type.getMethod("getInstance").invoke(null)
            val shared = type.methods.firstOrNull { it.name == "clearCache" && it.parameterCount == 0 }
            if (shared != null) {
                shared.invoke(client)
            } else {
                val id = UiAutomation::class.java.getMethod("getConnectionId").invoke(service)
                type.getMethod("clearCache", Int::class.javaPrimitiveType).invoke(client, id)
            }
        } catch (_: ReflectiveOperationException) {
            // Cache invalidation is optional for reading the active window.
        } catch (_: SecurityException) {
            // Hidden APIs may be restricted by the device.
        }
    }

    @Suppress("DEPRECATION")
    fun setFocusedText(text: String): Boolean {
        val service = connect()
        refreshCache(service)
        val root = activeAppRoot(service)
        try {
            val focused = root.findFocus(AccessibilityNodeInfo.FOCUS_INPUT)
            val editable = if (focused != null && focused.isEditable) null else findFirstEditable(root)
            try {
                val args = Bundle().apply {
                    putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text)
                }
                if (focused != null && focused.isEditable && focused.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) {
                    return true
                }
                if (editable != null && editable.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) {
                    return true
                }
                if (setSystemClipboard(text)) {
                    if (focused != null && focused.performAction(AccessibilityNodeInfo.ACTION_PASTE)) return true
                    if (editable != null && editable.performAction(AccessibilityNodeInfo.ACTION_PASTE)) return true
                }
                return false
            } finally {
                if (focused != null && focused !== root) focused.recycle()
                if (editable != null && editable !== root && editable !== focused) editable.recycle()
            }
        } finally {
            root.recycle()
        }
    }

    @Suppress("DEPRECATION")
    fun read(): WidgetTree {
        val geometry = currentDisplay()
        val service = connect()
        refreshCache(service)
        val root = activeAppRoot(service)
        try {
            val widgets = ArrayList<AndroidWidget>()
            var visited = 0
            fun visit(node: AccessibilityNodeInfo, depth: Int, visibleDepth: Int, path: String) {
                check(!closed && !Thread.currentThread().isInterrupted) { "控件树采集已取消" }
                check(++visited <= 4000 && depth <= 80) { "当前窗口的控件树超出读取限制" }
                if (node.isPassword) return
                var childDepth = visibleDepth
                if (node.isVisibleToUser) {
                    val bounds = android.graphics.Rect().also(node::getBoundsInScreen)
                    val attributes = selectorFields.zip(listOf(node.viewIdResourceName, node.text, node.contentDescription,
                        node.packageName, node.className)).mapNotNull { (key, value) ->
                        value?.toString()?.takeIf { it.isNotBlank() && it.toByteArray(Charsets.UTF_8).size <= 1024 }?.let { key to it }
                    }.toMap()
                    if (validWidgetSelector(attributes) && bounds.intersect(0, 0, geometry.width, geometry.height)) {
                        widgets.add(AndroidWidget(attributes + mapOf(
                            "clickable" to node.isClickable.toString(), "enabled" to node.isEnabled.toString(),
                            "selected" to node.isSelected.toString(), "checked" to node.isChecked.toString()), CoordinateBox(bounds.left, bounds.top, bounds.width(), bounds.height()), visibleDepth, path))
                        childDepth++
                        check(widgets.size <= 1000) { "当前窗口的可见控件数量超限" }
                    }
                }
                for (index in 0 until node.childCount) {
                    val child = node.getChild(index) ?: continue
                    try { visit(child, depth + 1, childDepth, "$path/$index") } finally { child.recycle() }
                }
            }
            visit(root, 0, 0, "0")
            check(currentDisplay() == geometry) { "设备屏幕方向或尺寸已变化" }
            return WidgetTree(root.windowId, geometry, widgets)
        } finally { root.recycle() }
    }

    private fun release() {
        automation?.let { service -> runCatching { UiAutomation::class.java.getMethod("disconnect").invoke(service) } }
        automation = null
        callbacks?.quitSafely()
        callbacks = null
    }

    @Synchronized override fun close() {
        if (closed) return
        closed = true
        widgetWorker.execute {
            release()
            released = true
        }
    }
}

internal fun setSystemClipboard(text: String): Boolean {
    return runCatching {
        val sm = Class.forName("android.os.ServiceManager")
        val binder = sm.getMethod("getService", String::class.java).invoke(null, "clipboard") as? android.os.IBinder ?: return false
        val stub = Class.forName("android.content.IClipboard\$Stub")
        val service = stub.getMethod("asInterface", android.os.IBinder::class.java).invoke(null, binder) ?: return false
        val clip = android.content.ClipData.newPlainText("autohub", text)
        val uid = Process.myUid()
        val pkgs = if (uid == 0) listOf("root", "android", "com.android.shell") else listOf("com.android.shell", "dev.autohub.app")
        val methods = service.javaClass.methods.filter { it.name == "setPrimaryClip" }
        for (pkg in pkgs) {
            for (method in methods) {
                val params = method.parameterTypes
                val args: Array<Any?> = when {
                    params.size == 3 && params[0] == android.content.ClipData::class.java && params[1] == String::class.java && params[2] == Int::class.javaPrimitiveType ->
                        arrayOf(clip, pkg, 0)
                    params.size == 4 && params[0] == android.content.ClipData::class.java && params[1] == String::class.java && params[2] == String::class.java && params[3] == Int::class.javaPrimitiveType ->
                        arrayOf(clip, pkg, null, 0)
                    params.size == 5 && params[0] == android.content.ClipData::class.java && params[1] == String::class.java && params[2] == String::class.java && params[3] == Int::class.javaPrimitiveType && params[4] == Int::class.javaPrimitiveType ->
                        arrayOf(clip, pkg, null, 0, 0)
                    params.size == 2 && params[0] == android.content.ClipData::class.java && params[1] == String::class.java ->
                        arrayOf(clip, pkg)
                    else -> continue
                }
                val ok = runCatching {
                    method.invoke(service, *args)
                    true
                }.getOrDefault(false)
                if (ok) return true
            }
        }
        false
    }.getOrDefault(false)
}

internal fun setFocusedInputText(text: String): Boolean = runCatching {
    WidgetTreeSession().use { session -> session.query(5) { it.setFocusedText(text) } }
}.getOrDefault(false)

internal data class CapturedWidgetSnapshot(val tree: WidgetTree, val image: ByteArray, val unstable: Boolean)

internal fun captureWidgetSnapshotWithRetry(
    maxAttempts: Int = 2,
    readTree: () -> WidgetTree,
    captureImage: () -> Pair<ScreenGeometry, ByteArray>,
): CapturedWidgetSnapshot {
    require(maxAttempts >= 1)
    for (attempt in 1..maxAttempts) {
        val start = readTree()
        val (screenGeometry, image) = captureImage()
        check(start.geometry == screenGeometry) { "设备屏幕方向或尺寸已变化" }
        val end = readTree()
        check(end.geometry == start.geometry) { "设备屏幕方向或尺寸已变化" }
        if (start.window != end.window) {
            if (attempt < maxAttempts) continue
            throw IllegalStateException("抓取期间页面窗口已切换，请重试")
        }
        if (start == end) {
            return CapturedWidgetSnapshot(start, image, unstable = false)
        }
        if (attempt == maxAttempts) {
            return CapturedWidgetSnapshot(end, image, unstable = true)
        }
    }
    throw IllegalStateException("无法抓取控件快照")
}

internal fun captureWidgetSnapshot(output: OutputStream) {
    WidgetTreeSession().use { session ->
        val data = session.query(12) { reader ->
            val captured = captureWidgetSnapshotWithRetry(
                maxAttempts = 2,
                readTree = { reader.read() },
                captureImage = {
                    val image = ByteArrayOutputStream()
                    val work = java.nio.file.Files.createTempDirectory(File("/data/local/tmp").toPath(), "autohub-widget-").toFile()
                    val screen = try {
                        livePreview(work, image)
                    } finally { work.deleteRecursively() }
                    check(image.size() <= 512 * 1024) { "实机画面超出取件大小限制" }
                    ScreenGeometry(screen.getInt("width"), screen.getInt("height"), screen.getInt("rotation")) to image.toByteArray()
                },
            )
            val payload = JSONObject().put("width", captured.tree.geometry.width).put("height", captured.tree.geometry.height)
                .put("rotation", captured.tree.geometry.rotation).put("widgets", JSONArray(captured.tree.widgets.map(AndroidWidget::json)))
                .put("image", Base64.encodeToString(captured.image, Base64.NO_WRAP))
            if (captured.unstable) payload.put("unstable", true)
            payload.toString().toByteArray(Charsets.UTF_8)
        }
        check(data.size <= 2 * 1024 * 1024) { "控件快照超出大小限制" }
        output.write(data)
    }
}

internal class WidgetRecognition(private val maa: Maa, private val local: ShellController,
    private val stopped: () -> Boolean, private val report: (String) -> Unit) : Closeable {
    private var session = WidgetTreeSession()
    private val issues = mutableMapOf<String, String>()
    @Volatile var reuseNodes: Set<String> = emptySet()
    private var lastTree: WidgetTree? = null

    fun register(resource: Pointer) {
        for (name in listOf(WIDGET_RECOGNITION, "AutoHubAndroidWidgetV2"))
            check(maa.MaaResourceRegisterCustomRecognition(resource, name, recognition, null).toInt() != 0) {
            "无法注册 Android 控件识别"
        }
    }

    private val batches = mutableMapOf<String, WidgetBatch>()
    private val plans = mutableMapOf<String, JSONObject>()
    fun isBatch(id: String) = id in plans
    var inBatch = false
        private set

    fun prepareBatches(root: File, resource: Pointer, bridge: IMaaIntervention) {
        val file = File(root, "pipeline/workflow.json")
        if (!file.isFile) return
        val pipeline = JSONObject(file.readText())
        for (id in pipeline.keys()) {
            val step = pipeline.optJSONObject(id) ?: continue
            if (step.optString("custom_recognition") != "AutoHubAndroidWidgetV2") continue
            if (step.optJSONObject("custom_recognition_param")?.optString("strategy") != "all") continue
            if (step.optString("action") == "DoNothing") continue
            check(step.optString("action") in listOf("Click", "LongPress") && !step.has("target")) { "批量操作仅支持按识别位置点击或长按" }
            plans[id] = JSONObject(step.toString())
            step.put("action", "Custom").put("custom_action", "AutoHubBatchV2")
        }
        if (plans.isEmpty()) return
        file.writeText(pipeline.toString())
        intervention = bridge
        check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubBatchV2", batchAction, null).toInt() != 0)
    }
    private lateinit var intervention: IMaaIntervention
    private val batchAction = CustomAction { context, _, node, _, _, _, _, _ ->
        val id = node.getString(0, "UTF-8")
        inBatch = true
        try {
            val plan = plans.getValue(id)
            val batch = checkNotNull(batches.remove(id)) { "批量识别结果已失效" }
            val args = JSONObject()
            if (plan.has("duration")) args.put("duration", plan.getInt("duration"))
            batch.execute(stopped, { stage ->
                while (!stopped() && intervention.holdStage(stage)) android.os.SystemClock.sleep(120)
            }) { rect ->
                val box = checkNotNull(maa.MaaRectCreate())
                try {
                    check(maa.MaaRectSet(box, rect.x, rect.y, rect.width, rect.height).toInt() != 0)
                    val result = maa.MaaContextRunActionDirect(context, plan.getString("action"), args.toString(), box, "{}")
                    val ok = com.sun.jna.ptr.ByteByReference()
                    check(result != 0L && maa.MaaTaskerGetActionDetail(maa.MaaContextGetTasker(context), result,
                        null, null, null, ok, null).toInt() != 0 && ok.value.toInt() != 0) { "批量动作失败" }
                } finally { maa.MaaRectDestroy(box) }
            }
            1
        } catch (e: Exception) {
            issue(id, e.message ?: "批量操作失败")
            0
        } finally {
            inBatch = false
            runCatching { intervention.holdStage("batch-end") }
        }
    }

    private val recognition = CustomRecognition { _, _, node, _, params, image, roi, _, box, detail ->
        if (stopped()) return@CustomRecognition 0
        val id = node.getString(0, "UTF-8")
        try {
            val input = JSONObject(params.getString(0, "UTF-8"))
            val selector = selectorFields.mapNotNull { key -> input.optString(key).takeIf { it.isNotEmpty() }?.let { key to it } }.toMap()
            val textMode = input.optString("textMode")
            val text = selector["text"]
            val regex = if (textMode == "regex" && text != null) Regex(text) else null
            val xpath = input.optString("xpath")
            check(xpath.isNotBlank() || validWidgetSelector(selector)) { "请指定资源 ID、文本、内容描述或包名与类名组合" }
            val geometry = checkNotNull(local.widgetGeometry) { "无法取得当前任务截图的屏幕方向" }
            if (session.released) session = WidgetTreeSession()
            val cached = if (id in reuseNodes) lastTree?.takeIf { it.geometry == geometry } else null
            val tree = cached ?: session.query(7, WidgetTreeSession::read).also { lastTree = it }
            check(geometry == tree.geometry) { "任务截图的方向或尺寸已变化" }
            val frame = CoordinateFrame(maa.MaaImageBufferWidth(image), maa.MaaImageBufferHeight(image))
            check(frame.width > 0 && frame.height > 0) { "任务截图尺寸无效" }
            val region = CoordinateBox(maa.MaaRectGetX(roi), maa.MaaRectGetY(roi), maa.MaaRectGetW(roi), maa.MaaRectGetH(roi))
            fun candidates(snapshot: WidgetTree): List<WidgetTarget> {
                check(snapshot.geometry == geometry && snapshot.window == tree.window) { "控件窗口或屏幕方向已变化" }
                return selectByXPath(snapshot.widgets, xpath).mapNotNull { widget ->
                    val value = widget.attributes["text"]
                    if (text != null && (value == null || !when (textMode) {
                        "contains" -> value.contains(text)
                        "prefix" -> value.startsWith(text)
                        "suffix" -> value.endsWith(text)
                        "regex" -> regex!!.containsMatchIn(value)
                        else -> value == text
                    })) return@mapNotNull null
                    val rect = matchingWidgetBoxes(listOf(widget), selector - "text", geometry, frame, region).singleOrNull()
                    rect?.let { WidgetTarget(widget.attributes, it) }
                }
            }
            val matches = candidates(tree)
            if (stopped()) return@CustomRecognition 0
            val strategy = input.optString("strategy")
            val target = selectTarget(matches, strategy, input.optInt("index"))
            val hit = target?.box
            if (strategy == "all" && id in plans && hit != null) {
                batches[id] = WidgetBatch(id, matches, input.optString("batch", "static"),
                    input.optInt("limit", 50), input.optInt("interval", 500), input.optInt("timeout", 60000)) {
                    if (session.released) session = WidgetTreeSession()
                    candidates(session.query(7, WidgetTreeSession::read))
                }
            }
            if (hit == null) {
                issue(id, if (matches.isEmpty()) "未找到匹配控件" else "匹配到 ${matches.size} 个控件，请缩小识别范围")
                0
            } else {
                issues.remove(id)
                val widgetText = target.identity["text"].orEmpty().ifEmpty { target.identity["description"].orEmpty() }
                maa.MaaStringBufferSet(detail, JSONObject().put("text", widgetText).toString())
                maa.MaaRectSet(box, hit.x, hit.y, hit.width, hit.height)
            }
        } catch (error: Exception) {
            if (!stopped()) issue(id, error.message ?: "无法读取 Android 控件树")
            0
        }
    }

    private fun issue(node: String, message: String) {
        if (issues.put(node, message) != message) report("控件识别「$node」· $message")
    }

    fun setFocusedText(text: String): Boolean = runCatching {
        if (session.released) session = WidgetTreeSession()
        session.query(5) { it.setFocusedText(text) }
    }.getOrDefault(false)

    override fun close() = session.close()
}
