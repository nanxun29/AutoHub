package dev.autohub.app

import org.json.JSONObject
import android.content.ComponentName
import android.os.Process
import android.os.SystemClock
import android.view.InputDevice
import android.view.InputEvent
import android.view.KeyCharacterMap
import android.view.KeyEvent
import android.view.MotionEvent
import com.sun.jna.Callback
import com.sun.jna.Pointer
import com.sun.jna.Structure
import java.io.File
import java.util.concurrent.TimeUnit

/** Exposes the MaaFramework v5.15 custom controller ABI from the controller process. */
@Structure.FieldOrder("connect", "connected", "uuid", "features", "startApp", "stopApp", "screencap",
    "click", "swipe", "touchDown", "touchMove", "touchUp", "clickKey", "inputText", "keyDown", "keyUp",
    "scroll", "relativeMove", "shell", "inactive", "info")
class ShellControllerCallbacks : Structure() {
    fun interface Check : Callback { fun call(arg: Pointer?): Byte }
    fun interface Write : Callback { fun call(arg: Pointer?, buffer: Pointer): Byte }
    fun interface Features : Callback { fun call(arg: Pointer?): Long }
    fun interface Text : Callback { fun call(value: String, arg: Pointer?): Byte }
    fun interface Point : Callback { fun call(x: Int, y: Int, arg: Pointer?): Byte }
    fun interface Swipe : Callback { fun call(x1: Int, y1: Int, x2: Int, y2: Int, time: Int, arg: Pointer?): Byte }
    fun interface Touch : Callback { fun call(contact: Int, x: Int, y: Int, pressure: Int, arg: Pointer?): Byte }
    fun interface Code : Callback { fun call(code: Int, arg: Pointer?): Byte }
    fun interface Shell : Callback { fun call(command: String, timeout: Long, arg: Pointer?, buffer: Pointer): Byte }

    @JvmField var connect: Check? = null
    @JvmField var connected: Check? = null
    @JvmField var uuid: Write? = null
    @JvmField var features: Features? = null
    @JvmField var startApp: Text? = null
    @JvmField var stopApp: Text? = null
    @JvmField var screencap: Write? = null
    @JvmField var click: Point? = null
    @JvmField var swipe: Swipe? = null
    @JvmField var touchDown: Touch? = null
    @JvmField var touchMove: Touch? = null
    @JvmField var touchUp: Code? = null
    @JvmField var clickKey: Code? = null
    @JvmField var inputText: Text? = null
    @JvmField var keyDown: Code? = null
    @JvmField var keyUp: Code? = null
    @JvmField var scroll: Point? = null
    @JvmField var relativeMove: Point? = null
    @JvmField var shell: Shell? = null
    @JvmField var inactive: Check? = null
    @JvmField var info: Write? = null
}

internal class ShellController(private val maa: Maa, private val work: File, private val report: (String) -> Unit,
    private val trackWidgetGeometry: Boolean,
    @Volatile private var launching: Boolean,
    private val cancelled: () -> Boolean,
) {
    private data class Contact(val x: Int, val y: Int, val pressure: Int)
    private val contacts = linkedMapOf<Int, Contact>()
    private val keys = mutableMapOf<Int, Long>()
    private var touchStart = 0L
    private var injectEvent: ((InputEvent) -> Boolean)? = null
    @Volatile var failure: String? = null
        private set
    @Volatile var frame: CoordinateFrame? = null
        private set

    @Volatile var widgetGeometry: ScreenGeometry? = null
        private set
    @Volatile var reuseNextScreen: Boolean = false
    @Volatile var textSetter: ((String) -> Boolean)? = null
    @Volatile var textResolver: ((String) -> String)? = null
    private val verifyScreen = File(work,"pipeline/workflow.json").let { file ->
        file.isFile && file.readText().contains("AutoHubVerifyChangeV1")
    }
    @Volatile private var beforeTouch: ByteArray? = null
    private var lastPng: ByteArray? = null
    private var lastFrame: CoordinateFrame? = null
    private var lastWidgetGeometry: ScreenGeometry? = null

    private val forcedDisplay = File(work, DISPLAY_MARKER).let { marker ->
        val obj = if (marker.isFile) JSONObject(marker.readText()) else
            File(work,"plugin.json").takeIf { it.isFile }?.let { JSONObject(it.readText()).optJSONObject("display") } ?: return@let null
        DisplayOverrideSpec.parse(obj)
    }
    @Volatile private var targetDisplay: DisplayOverrideSpec? = null

    fun pendingLaunch() = forcedDisplay != null && launching

    private fun requireTouchFrame() {
        if (forcedDisplay == null) return
        val g = currentDisplay()
        check(!launching && g == widgetGeometry && targetDisplay?.matches(g.width, g.height) == true) {
            "触摸前显示方向或尺寸已变化，拒绝使用旧坐标：$g"
        }
    }

    private fun validatedScreen(): ByteArray {
        val spec = forcedDisplay
        val deadline = SystemClock.elapsedRealtime() + 10_000
        var waiting = false
        while (true) {
            check(!cancelled()) { "任务已停止" }
            val before = if (trackWidgetGeometry || spec != null) runCatching { currentDisplay() }.getOrNull() else null
            val png = captureScreen(work)
            val dimensions = java.nio.ByteBuffer.wrap(png, 16, 8)
            val w = dimensions.int
            val h = dimensions.int
            val after = before?.let { runCatching { currentDisplay() }.getOrNull() }
            val target = targetDisplay ?: spec?.resolve(w, h)
            if (target == null || target.acceptsFrame(w, h, before, after, launching)) {
                targetDisplay = target
                widgetGeometry = before?.takeIf { it == after && it.width == w && it.height == h }
                if (waiting) report("显示已就绪，截图 ${w}x$h")
                return png
            }
            val detail = "截图 ${w}x$h，显示 $after，目标 $target"
            check(SystemClock.elapsedRealtime() < deadline) { "等待显示方向超时：$detail" }
            if (!waiting) report("等待显示方向稳定：$detail")
            waiting = true
            SystemClock.sleep(200)
        }
    }

    private fun finishLaunch() {
        if (forcedDisplay == null) return
        launching = false
        lastPng = null
        frame = null
        widgetGeometry = null
        // Even a terminal launch must verify the actual orientation before reporting success.
        validatedScreen()
    }

    val callbacks = ShellControllerCallbacks().apply {
        connect = ShellControllerCallbacks.Check { perform("初始化 Android 控制器") {
            check(Process.myUid() == 2000 || Process.myUid() == 0) { "执行进程未以 shell 或 root 身份运行" }
            injectEvent = inputInjector()
        } }
        connected = ShellControllerCallbacks.Check { if (injectEvent != null) 1 else 0 }
        features = ShellControllerCallbacks.Features { 3L } // Use touch and key down/up through Maa's gesture scheduler.
        uuid = ShellControllerCallbacks.Write { _, buffer -> maa.MaaStringBufferSet(buffer, "autohub-android") }
        startApp = ShellControllerCallbacks.Text { name, _ -> perform("打开应用") {
            launching = false
            startApp(name)
            finishLaunch()
        } }
        stopApp = ShellControllerCallbacks.Text { name, _ -> perform("关闭应用") {
            check(packageName.matches(name)) { "无效的 Android 包名" }
            command(null, "/system/bin/am", "force-stop", name)
        } }
        screencap = ShellControllerCallbacks.Write { _, buffer -> perform("获取手机截图") {
            val cached = if (reuseNextScreen && (forcedDisplay == null ||
                (!launching && lastWidgetGeometry == currentDisplay()))) lastPng else null
            if (cached != null) {
                frame = lastFrame
                widgetGeometry = lastWidgetGeometry
                check(cached.isNotEmpty() && maa.MaaImageBufferSetEncoded(buffer, cached, cached.size.toLong()).toInt() != 0) { "截图解码失败" }
                return@perform
            }
            widgetGeometry = null
            val png = validatedScreen()
            val currentFrame = CoordinateFrame.fromPng(png)
            frame = currentFrame
            lastPng = png
            lastFrame = currentFrame
            lastWidgetGeometry = widgetGeometry
            check(png.isNotEmpty() && maa.MaaImageBufferSetEncoded(buffer, png, png.size.toLong()).toInt() != 0) { "截图解码失败" }
        } }
        click = ShellControllerCallbacks.Point { x, y, _ -> perform("点击") { down(0, x, y, 1); up(0) } }
        swipe = ShellControllerCallbacks.Swipe { x1, y1, x2, y2, duration, _ -> perform("滑动") {
            requireTouchFrame()
            beforeTouch = if (verifyScreen) captureScreen(work) else null
            command(null, "/system/bin/input", "swipe", "$x1", "$y1", "$x2", "$y2", "$duration", timeoutSeconds = 70)
        } }
        touchDown = ShellControllerCallbacks.Touch { id, x, y, pressure, _ -> perform("触摸按下") { down(id, x, y, pressure) } }
        touchMove = ShellControllerCallbacks.Touch { id, x, y, pressure, _ -> perform("触摸移动") {
            check(id in contacts) { "触点尚未按下" }
            contacts[id] = Contact(x, y, pressure)
            motion(MotionEvent.ACTION_MOVE)
        } }
        touchUp = ShellControllerCallbacks.Code { id, _ -> perform("触摸抬起") { up(id) } }
        clickKey = ShellControllerCallbacks.Code { code, _ -> perform("按键") { key(code, true); key(code, false) } }
        inputText = ShellControllerCallbacks.Text { rawText, _ -> perform("输入文本") {
            val text = textResolver?.invoke(rawText) ?: rawText
            if ((textSetter ?: ::setFocusedInputText)(text)) return@perform
            if (setSystemClipboard(text)) {
                key(KeyEvent.KEYCODE_PASTE, true)
                key(KeyEvent.KEYCODE_PASTE, false)
                SystemClock.sleep(100)
                return@perform
            }
            val events = KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD).getEvents(text.toCharArray())
            checkNotNull(events) { "无法向当前输入框输入文本（含中文或非 ASCII 字符时请先聚焦输入框）" }.forEach { send(it) }
        } }
        keyDown = ShellControllerCallbacks.Code { code, _ -> perform("按键按下") { key(code, true) } }
        keyUp = ShellControllerCallbacks.Code { code, _ -> perform("按键抬起") { key(code, false) } }
        scroll = ShellControllerCallbacks.Point { _, _, _ -> 0 }
        relativeMove = ShellControllerCallbacks.Point { _, _, _ -> 0 }
        shell = ShellControllerCallbacks.Shell { _, _, _, _ -> 0 }
        inactive = ShellControllerCallbacks.Check { 1 }
        info = ShellControllerCallbacks.Write { _, buffer -> maa.MaaStringBufferSet(buffer, "{\"type\":\"autohub_shizuku\"}") }
    }

    fun verifyChange(pkg: String, timeout: Int, stopped: () -> Boolean): Boolean = perform("操作后验证") {
        val before = beforeTouch
        beforeTouch = null
        val baseline = if (pkg.isEmpty()) sampleFrame(checkNotNull(before) { "缺少触摸前截图" }) else null
        val deadline = SystemClock.elapsedRealtime() + timeout
        while (true) {
            check(!stopped()) { "任务已停止" }
            val verified = if (baseline != null) {
                val after = sampleFrame(captureScreen(work))
                screenChanged(baseline, after)
            } else focusedPackage(textCommand("/system/bin/dumpsys","window","windows",timeoutSeconds=2)) == pkg
            if (verified) break
            check(SystemClock.elapsedRealtime() < deadline) { "verification_failed · 验证超时" }
            SystemClock.sleep(250)
        }
        report(if (baseline != null) "effective · 已验证画面变化" else "effective · 已验证前台应用 $pkg")
    }.toInt() == 1

    private fun sampleFrame(png: ByteArray): IntArray {
        val options = android.graphics.BitmapFactory.Options().apply { inSampleSize = 8 }
        val bitmap = checkNotNull(android.graphics.BitmapFactory.decodeByteArray(png,0,png.size,options))
        return try {
            IntArray(32 * 32) { i -> bitmap.getPixel((i%32)*bitmap.width/32,(i/32)*bitmap.height/32) }
        } finally { bitmap.recycle() }
    }

    fun restoreApp(name: String, options: JSONObject, stopped: () -> Boolean): Boolean = perform("恢复应用") {
        launching = false
        check(packageName.matches(name)) { "无效的 Android 包名" }
        if (options.has("foregroundMs")) {
            awaitForeground(name, options.getInt("foregroundMs").coerceIn(300,60000),
                options.optInt("intervalMs",300).coerceIn(100,2000),options.optInt("retries").coerceIn(0,3),
                options.optBoolean("skipForeground",true),
                { focusedPackage(textCommand("/system/bin/dumpsys","window","windows",timeoutSeconds=2)) },
                { startApp(name) }, stopped, SystemClock::elapsedRealtime, SystemClock::sleep)
            report("已确认前台应用 $name")
        } else recoverForeground(name, {
            focusedPackage(textCommand("/system/bin/dumpsys", "window", "windows", timeoutSeconds = 2))
        }, { startApp(name) }, stopped, { SystemClock.sleep(300) })
        finishLaunch()
    }.toInt() == 1

    fun wakeUp(pin: String = ""): Boolean = perform("点亮并解锁屏幕") {
        command(null, "/system/bin/input", "keyevent", "224")
        SystemClock.sleep(250)
        runCatching { command(null, "/system/bin/wm", "dismiss-keyguard") }
        val cleanPin = pin.trim()
        if (cleanPin.isNotEmpty()) {
            SystemClock.sleep(300)
            runCatching { command(null, "/system/bin/input", "swipe", "500", "1600", "500", "400", "200") }
            SystemClock.sleep(350)
            runCatching { command(null, "/system/bin/input", "text", cleanPin) }
            SystemClock.sleep(150)
            runCatching { command(null, "/system/bin/input", "keyevent", "66") }
        }
    }.toInt() == 1

    fun screenOff(): Boolean = perform("息屏锁屏") {
        command(null, "/system/bin/input", "keyevent", "223")
    }.toInt() == 1

    fun clearInput(): Boolean = perform("清空输入框") {
        if ((textSetter ?: ::setFocusedInputText)("")) return@perform
        val now = SystemClock.uptimeMillis()
        send(KeyEvent(now, now, KeyEvent.ACTION_DOWN, KeyEvent.KEYCODE_A, 0, KeyEvent.META_CTRL_ON or KeyEvent.META_CTRL_LEFT_ON,
            KeyCharacterMap.VIRTUAL_KEYBOARD, 0, 0, InputDevice.SOURCE_KEYBOARD))
        send(KeyEvent(now, now + 20, KeyEvent.ACTION_UP, KeyEvent.KEYCODE_A, 0, KeyEvent.META_CTRL_ON or KeyEvent.META_CTRL_LEFT_ON,
            KeyCharacterMap.VIRTUAL_KEYBOARD, 0, 0, InputDevice.SOURCE_KEYBOARD))
        SystemClock.sleep(40)
        key(KeyEvent.KEYCODE_DEL, true)
        key(KeyEvent.KEYCODE_DEL, false)
    }.toInt() == 1

    fun typeKeys(text: String, intervalMs: Long = 25L): Boolean = perform("逐键输入") {
        check(text.isNotEmpty()) { "逐键输入内容为空" }
        val keyMap = KeyCharacterMap.load(KeyCharacterMap.VIRTUAL_KEYBOARD)
        val delay = intervalMs.coerceIn(0L, 500L)
        for ((index, ch) in text.withIndex()) {
            val events = keyMap.getEvents(charArrayOf(ch))
            checkNotNull(events) { "逐键输入仅支持 ASCII 字符（数字、字母、符号），无法输入「$ch」" }
            events.forEach { send(it) }
            if (delay > 0L && index < text.length - 1) {
                SystemClock.sleep(delay)
            }
        }
    }.toInt() == 1

    fun operatorInput(action: org.json.JSONObject): Boolean {
        val kind = action.getString("kind")
        val frame = action.optJSONObject("frame")
        val display = if (frame != null) currentDisplay() else null
        if (frame != null && display != ScreenGeometry(frame.getInt("width"), frame.getInt("height"), frame.getInt("rotation"))) return false
        fun x(key: String) = (action.getDouble(key) * (checkNotNull(display).width - 1)).toInt()
        fun y(key: String) = (action.getDouble(key) * (checkNotNull(display).height - 1)).toInt()
        return when (kind) {
            "continue" -> true
            "tap" -> callbacks.click?.call(x("x"), y("y"), null)?.toInt() == 1
            "swipe" -> callbacks.swipe?.call(x("x"), y("y"), x("endX"), y("endY"), action.getInt("duration"), null)?.toInt() == 1
            "text", "code" -> callbacks.inputText?.call(action.getString("text"), null)?.toInt() == 1
            else -> false
        }
    }

    private fun perform(action: String, block: () -> Unit): Byte {
        failure = null
        return try {
            block()
            1
        } catch (error: Exception) {
            val detail = (error.cause ?: error).let { it.message ?: it.javaClass.simpleName }
            failure = "$action 失败：${detail.take(300)}"
            if (action == "获取手机截图") report(failure.orEmpty())
            0
        }
    }

    private fun inputInjector(): (InputEvent) -> Boolean {
        // Input injection is a system API available to the authorized controller process.
        val type = try { Class.forName("android.hardware.input.InputManagerGlobal") }
        catch (_: ClassNotFoundException) { Class.forName("android.hardware.input.InputManager") }
        val manager = type.getDeclaredMethod("getInstance").invoke(null)
        val inject = type.getMethod("injectInputEvent", InputEvent::class.java, Int::class.javaPrimitiveType)
        return { event -> inject.invoke(manager, event, 1) == true }
    }

    private fun send(event: InputEvent) {
        check(injectEvent?.invoke(event) == true) { "Android 拒绝注入输入事件" }
    }

    private fun motion(action: Int) {
        val properties = contacts.keys.map { id ->
            MotionEvent.PointerProperties().apply { this.id = id; toolType = MotionEvent.TOOL_TYPE_FINGER }
        }.toTypedArray()
        val coords = contacts.values.map { contact -> MotionEvent.PointerCoords().apply {
            x = contact.x.toFloat()
            y = contact.y.toFloat()
            pressure = if (contact.pressure > 0) 1f else 0f
            size = 1f
        } }.toTypedArray()
        val event = MotionEvent.obtain(touchStart, SystemClock.uptimeMillis(), action, coords.size, properties, coords,
            0, 0, 1f, 1f, 0, 0, InputDevice.SOURCE_TOUCHSCREEN, 0)
        try { send(event) } finally { event.recycle() }
    }

    private fun down(id: Int, x: Int, y: Int, pressure: Int) {
        check(id in 0..31 && id !in contacts) { "触点无效或已经按下" }
        if (contacts.isEmpty()) {
            requireTouchFrame()
            beforeTouch = if (verifyScreen) captureScreen(work) else null
            touchStart = SystemClock.uptimeMillis()
        }
        val index = contacts.size
        contacts[id] = Contact(x, y, pressure)
        try {
            motion(if (index == 0) MotionEvent.ACTION_DOWN else MotionEvent.ACTION_POINTER_DOWN or (index shl MotionEvent.ACTION_POINTER_INDEX_SHIFT))
        } catch (error: Exception) {
            contacts.remove(id)
            throw error
        }
    }

    private fun up(id: Int) {
        val index = contacts.keys.indexOf(id)
        check(index >= 0) { "触点尚未按下" }
        motion(if (contacts.size == 1) MotionEvent.ACTION_UP else MotionEvent.ACTION_POINTER_UP or (index shl MotionEvent.ACTION_POINTER_INDEX_SHIFT))
        contacts.remove(id)
    }

    private fun key(code: Int, down: Boolean) {
        val now = SystemClock.uptimeMillis()
        val start = keys[code] ?: now
        send(KeyEvent(start, now, if (down) KeyEvent.ACTION_DOWN else KeyEvent.ACTION_UP, code, 0, 0,
            KeyCharacterMap.VIRTUAL_KEYBOARD, 0, 0, InputDevice.SOURCE_KEYBOARD))
        if (down) keys[code] = start else keys.remove(code)
    }

    private fun startApp(name: String) {
        check(packageName.matches(name)) { "无效的 Android 包名" }
        val query = textCommand("/system/bin/cmd", "package", "resolve-activity", "--brief", "--user", "current",
            "-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-p", name)
        val component = query.lineSequence().map { ComponentName.unflattenFromString(it.trim()) }
            .lastOrNull { it?.packageName == name }
            ?: error("当前 Android 用户下找不到 $name 的启动入口。${query.trim().take(160)}")
        val result = textCommand("/system/bin/cmd", "activity", "start-activity", "--user", "current", "-W",
            "-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-n", component.flattenToShortString(),
            timeoutSeconds = 15)
        check(result.lineSequence().any { it.trim().equals("Status: ok", ignoreCase = true) }) {
            result.trim().ifEmpty { "系统没有确认打开 $name" }
        }
    }

    private fun textCommand(vararg args: String, timeoutSeconds: Long = 8): String {
        val output = File(work, "command.txt")
        command(output, *args, timeoutSeconds = timeoutSeconds, includeOutputOnFailure = true)
        return output.readText()
    }

    private fun command(output: File?, vararg args: String, timeoutSeconds: Long = 8, includeOutputOnFailure: Boolean = false) {
        val errors = File(work, "command.err")
        val process = ProcessBuilder(*args).redirectError(errors)
            .redirectOutput(output ?: File("/dev/null")).start()
        if (!process.waitFor(timeoutSeconds, TimeUnit.SECONDS)) {
            process.destroyForcibly()
            error("系统命令超时")
        }
        check(process.exitValue() == 0) {
            listOf(errors.readText().trim(), if (includeOutputOnFailure) output?.readText()?.trim().orEmpty() else "")
                .filter(String::isNotEmpty).joinToString("\n").take(300).ifEmpty { "系统命令退出码 ${process.exitValue()}" }
        }
    }

    fun close() {
        if (contacts.isNotEmpty()) runCatching { motion(MotionEvent.ACTION_CANCEL) }
        contacts.clear()
        keys.keys.toList().forEach { runCatching { key(it, false) } }
        keys.clear()
        java.lang.ref.Reference.reachabilityFence(callbacks)
    }

    private companion object {
        val packageName = Regex("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+")
    }
}

internal fun captureScreen(work: File, limit: Long = Long.MAX_VALUE): ByteArray {
    val output = File(work, "screen.png")
    val errors = File(work, "screen.err")
    val process = ProcessBuilder("/system/bin/screencap", "-p").redirectOutput(output).redirectError(errors).start()
    if (!process.waitFor(8, TimeUnit.SECONDS)) {
        process.destroyForcibly()
        error("获取手机截图超时")
    }
    check(process.exitValue() == 0) { errors.readText().trim().take(300).ifBlank { "获取手机截图失败" } }
    check(output.length() >= 24) { "截图为空或无效" }
    check(output.length() <= limit) { "截图超过 8 MiB" }
    return output.readBytes()
}
