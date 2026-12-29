package dev.autohub.app

import android.content.ComponentName
import android.os.Process as AndroidProcess
import org.json.JSONObject
import java.io.File
import java.util.UUID
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

private val remotePackageRegex = Regex("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+")

private class ActiveRemoteAction {
    val cancelled = AtomicBoolean(false)
    val process = AtomicReference<java.lang.Process?>(null)
}

private val activeRemoteActions = ConcurrentHashMap<String, ActiveRemoteAction>()

private fun processPid(process: java.lang.Process): Int? = runCatching {
    val field = process.javaClass.getDeclaredField("pid")
    field.isAccessible = true
    field.getInt(process)
}.getOrNull()

internal fun killProcessTree(process: java.lang.Process) {
    val rootPid = processPid(process)
    if (rootPid != null && rootPid > 1) {
        runCatching {
            val childrenMap = HashMap<Int, MutableList<Int>>()
            File("/proc").listFiles()?.forEach { dir ->
                val pid = dir.name.toIntOrNull() ?: return@forEach
                val stat = runCatching { File(dir, "stat").readText() }.getOrNull() ?: return@forEach
                val rparen = stat.lastIndexOf(')')
                if (rparen > 0 && rparen + 2 < stat.length) {
                    val parts = stat.substring(rparen + 2).trim().split(' ')
                    val ppid = parts.getOrNull(1)?.toIntOrNull()
                    if (ppid != null) childrenMap.getOrPut(ppid) { mutableListOf() }.add(pid)
                }
            }
            val queue = ArrayDeque<Int>()
            val ordered = mutableListOf<Int>()
            queue.add(rootPid)
            while (queue.isNotEmpty()) {
                val cur = queue.removeFirst()
                ordered.add(cur)
                childrenMap[cur]?.forEach { queue.add(it) }
            }
            for (pid in ordered.asReversed()) {
                runCatching { AndroidProcess.sendSignal(pid, 9) }
            }
        }
    }
    runCatching { process.destroyForcibly() }
}

internal fun cancelActiveRemoteAction(id: String = "") {
    val key = id.trim()
    if (key.isNotEmpty()) {
        activeRemoteActions[key]?.let { tracker ->
            tracker.cancelled.set(true)
            tracker.process.getAndSet(null)?.let { killProcessTree(it) }
        }
        return
    }
    for (tracker in activeRemoteActions.values) {
        tracker.cancelled.set(true)
        tracker.process.getAndSet(null)?.let { killProcessTree(it) }
    }
}

private fun runShellCommand(vararg args: String, timeoutSeconds: Long = 10, tracker: ActiveRemoteAction? = null): String {
    if (tracker?.cancelled?.get() == true) error("远程操作已取消")
    val process = ProcessBuilder(*args).redirectErrorStream(true).start()
    tracker?.process?.set(process)
    if (tracker?.cancelled?.get() == true) {
        killProcessTree(process)
        tracker.process.compareAndSet(process, null)
        error("远程操作已取消")
    }
    try {
        val outBuf = StringBuilder()
        val reader = Thread {
            runCatching {
                process.inputStream.bufferedReader().use { br ->
                    val buf = CharArray(4096)
                    while (true) {
                        val n = br.read(buf)
                        if (n < 0) break
                        synchronized(outBuf) {
                            if (outBuf.length < 16384) {
                                outBuf.append(buf, 0, minOf(n, 16384 - outBuf.length))
                            }
                        }
                    }
                }
            }
        }.apply { isDaemon = true; start() }
        if (!process.waitFor(timeoutSeconds, TimeUnit.SECONDS)) {
            killProcessTree(process)
            reader.join(500)
            error("系统命令执行超时")
        }
        if (tracker?.cancelled?.get() == true) {
            reader.join(300)
            error("远程操作已取消")
        }
        reader.join(2000)
        val output = synchronized(outBuf) { outBuf.toString() }
        check(process.exitValue() == 0) {
            output.trim().take(300).ifEmpty { "系统命令退出码 ${process.exitValue()}" }
        }
        return output
    } finally {
        tracker?.process?.compareAndSet(process, null)
    }
}

private fun escapeInputText(raw: String): String {
    val sb = StringBuilder(raw.length + 16)
    for (ch in raw) {
        when (ch) {
            ' ' -> sb.append("%s")
            '\n', '\r' -> {}
            else -> sb.append(ch)
        }
    }
    return sb.toString()
}

internal fun executeRemoteAction(payloadJson: String): String {
    check(AndroidProcess.myUid() == 2000 || AndroidProcess.myUid() == 0) { "执行进程未以 shell 或 root 身份运行" }
    val obj = JSONObject(payloadJson)
    val actionId = obj.optString("_id").trim().ifEmpty { UUID.randomUUID().toString() }
    val tracker = ActiveRemoteAction()
    activeRemoteActions[actionId] = tracker
    try {
        obj.optJSONObject("frame")?.let { frame ->
            check(currentDisplay()==ScreenGeometry(frame.getInt("width"),frame.getInt("height"),frame.getInt("rotation"))) {
                "屏幕方向或分辨率已变化，请刷新后重新操作"
            }
        }
        val action = obj.optString("action").trim()
        when (action.lowercase()) {
            "click" -> {
                val x = obj.optInt("x", -1)
                val y = obj.optInt("y", -1)
                val screen = currentDisplay()
                check(x in 0 until screen.width && y in 0 until screen.height) { "点击坐标超出当前画面 $screen" }
                runShellCommand("/system/bin/input", "tap", x.toString(), y.toString(), tracker = tracker)
                return JSONObject().put("status", "dispatched").put("x", x).put("y", y).toString()
            }
            "swipe" -> {
                val x = obj.optInt("x", -1)
                val y = obj.optInt("y", -1)
                val endX = obj.optInt("endX", -1)
                val endY = obj.optInt("endY", -1)
                val durationMs = obj.optInt("durationMs", 300).coerceIn(100, 5000)
                val screen = currentDisplay()
                check(x in 0 until screen.width && y in 0 until screen.height &&
                    endX in 0 until screen.width && endY in 0 until screen.height) { "滑动坐标超出当前画面 $screen" }
                runShellCommand("/system/bin/input", "swipe", x.toString(), y.toString(), endX.toString(), endY.toString(), durationMs.toString(), tracker = tracker)
                return JSONObject().put("status", "dispatched").put("x", x).put("y", y).put("endX", endX).put("endY", endY).toString()
            }
            "input" -> {
                val text = obj.optString("text").trim()
                check(text.isNotEmpty() && text.length <= 500) { "输入文本不能为空且不超过 500 字" }
                val x = obj.optInt("x", 0)
                val y = obj.optInt("y", 0)
                if (x > 0 || y > 0) {
                    check(x in 0..8192 && y in 0..8192) { "输入框坐标无效" }
                    runShellCommand("/system/bin/input", "tap", x.toString(), y.toString(), tracker = tracker)
                    Thread.sleep(300)
                }
                if (!setFocusedInputText(text)) {
                    check(text.all { it.code in 0x20..0x7E || it == '\n' || it == '\r' }) {
                        "无法向当前输入框写入中文或特殊字符，请先确认已点击并聚焦输入框"
                    }
                    val escaped = escapeInputText(text)
                    check(escaped.isNotEmpty()) { "输入文本无效" }
                    runShellCommand("/system/bin/input", "text", escaped, tracker = tracker)
                }
            }
            "key" -> {
                val keyCode = obj.optInt("keyCode", -1)
                check(keyCode in 1..350) { "无效的 Android 按键码" }
                runShellCommand("/system/bin/input", "keyevent", keyCode.toString(), tracker = tracker)
            }
            "startapp" -> {
                val pkg = obj.optString("package").trim()
                check(remotePackageRegex.matches(pkg)) { "无效的 Android 包名" }
                val query = runShellCommand(
                    "/system/bin/cmd", "package", "resolve-activity", "--brief", "--user", "current",
                    "-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-p", pkg,
                    tracker = tracker,
                )
                val component = query.lineSequence().map { ComponentName.unflattenFromString(it.trim()) }
                    .lastOrNull { it?.packageName == pkg }
                    ?: error("找不到应用 $pkg 的启动入口")
                val result = runShellCommand(
                    "/system/bin/cmd", "activity", "start-activity", "--user", "current", "-W",
                    "-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-n", component.flattenToShortString(),
                    timeoutSeconds = 15,
                    tracker = tracker,
                )
                check(result.lineSequence().any { it.trim().equals("Status: ok", ignoreCase = true) }) {
                    result.trim().ifEmpty { "系统未确认打开 $pkg" }
                }
            }
            "stopapp" -> {
                val pkg = obj.optString("package").trim()
                check(remotePackageRegex.matches(pkg)) { "无效的 Android 包名" }
                runShellCommand("/system/bin/am", "force-stop", pkg, tracker = tracker)
            }
            "sleep" -> {
                var remaining = obj.optInt("durationMs", 1000).coerceIn(100, 5000).toLong()
                while (remaining > 0) {
                    if (tracker.cancelled.get()) error("远程操作已取消")
                    val step = minOf(100L, remaining)
                    Thread.sleep(step)
                    remaining -= step
                }
            }
            "webview_dom" -> {
                return WebViewCdp.captureDomSnapshot(
                    keyword = obj.optString("keyword"),
                    packageName = obj.optString("package"),
                )
            }
            "webview_action" -> {
                return WebViewCdp.executeAction(
                    op = obj.optString("op", "click"),
                    selector = obj.optString("selector"),
                    text = obj.optString("text"),
                    jsCode = obj.optString("js"),
                    index = obj.optInt("index", 0),
                    packageName = obj.optString("package"),
                )
            }
            "shell" -> {
                val command = obj.optString("command").trim()
                check(command.isNotEmpty() && command.length <= 2000) { "Shell 命令不能为空且不超过 2000 字符" }
                if (tracker.cancelled.get()) error("远程操作已取消")
                val timeoutSec = obj.optInt("timeoutSec", 0)
                val process = ProcessBuilder("/system/bin/sh", "-c", command).redirectErrorStream(true).start()
                tracker.process.set(process)
                if (tracker.cancelled.get()) {
                    killProcessTree(process)
                    tracker.process.compareAndSet(process, null)
                    error("远程操作已取消")
                }
                try {
                    val outBuf = StringBuilder()
                    val reader = Thread {
                        runCatching {
                            process.inputStream.bufferedReader().use { br ->
                                val buf = CharArray(4096)
                                while (true) {
                                    val n = br.read(buf)
                                    if (n < 0) break
                                    synchronized(outBuf) {
                                        if (outBuf.length < 16384) {
                                            outBuf.append(buf, 0, minOf(n, 16384 - outBuf.length))
                                        }
                                    }
                                }
                            }
                        }
                    }.apply { isDaemon = true; start() }
                    val finished = if (timeoutSec > 0) {
                        process.waitFor(timeoutSec.toLong(), TimeUnit.SECONDS)
                    } else {
                        process.waitFor()
                        true
                    }
                    if (tracker.cancelled.get()) {
                        killProcessTree(process)
                        reader.join(300)
                        error("远程操作已取消")
                    }
                    if (!finished) {
                        killProcessTree(process)
                        reader.join(500)
                        val partial = synchronized(outBuf) { outBuf.toString() }
                        return JSONObject()
                            .put("exitCode", -1)
                            .put("timedOut", true)
                            .put("output", if (partial.isNotEmpty()) "$partial\n...(命令执行超过 ${timeoutSec}s 已中止)" else "命令执行超过 ${timeoutSec}s 已中止")
                            .toString()
                    }
                    reader.join(2000)
                    val output = synchronized(outBuf) { outBuf.toString() }
                    val trimmed = if (output.length >= 16384) "$output\n...(输出已截断)" else output
                    return JSONObject().put("exitCode", process.exitValue()).put("output", trimmed).toString()
                } finally {
                    tracker.process.compareAndSet(process, null)
                }
            }
            "verify_idle" -> return "idle"
            "display_state" -> return displayState(tracker).apply {
                if (obj.optBoolean("readOrientationPolicy")) put("originalIgnoreOrientation", readOrientationPolicy(tracker))
                put("foreground", runCatching {
                    focusedPackage(runShellCommand("/system/bin/dumpsys","window","windows",tracker=tracker))
                }.getOrNull().orEmpty())
            }.toString()
            "clear_dirty_display" -> {
                runShellCommand("/system/bin/wm", "size", "reset", tracker = tracker)
                runCatching { runShellCommand("/system/bin/wm", "density", "reset", tracker = tracker) }
                return displayState(tracker).toString()
            }
            "set_display", "reset_display" -> {
                val reset = action == "reset_display"
                val previous = displayState(tracker)
                val size = if (reset) obj.optString("originalSize", "reset") else
                    "${obj.optInt("width", 720).coerceIn(360,2160)}x${obj.optInt("height",1280).coerceIn(640,3840)}"
                require(size == "reset" || size.matches(Regex("[0-9]{1,5}x[0-9]{1,5}")))
                val keep = !reset && obj.optString("orientation") == "keep"
                val accel = if (keep) previous.getString("accel") else if (reset) obj.optString("accel","1") else "0"
                val rot = if (keep) "" else if (reset) obj.optString("rotation") else if (obj.optString("orientation","landscape")=="landscape") "1" else "0"
                require(accel in listOf("0","1","null") && rot in listOf("","0","1","2","3","null"))
                val ignoreOrientation = when {
                    reset && obj.has("originalIgnoreOrientation") -> obj.getBoolean("originalIgnoreOrientation")
                    !reset && obj.optBoolean("ignoreAppOrientation") -> true
                    else -> null
                }
                val density = when {
                    reset && (obj.optBoolean("restoreDensity") || obj.has("originalDensity")) ->
                        obj.optString("originalDensity").takeIf { it.isNotEmpty() }
                    !reset && obj.optInt("density") != 0 -> obj.getInt("density").also { require(it in 120..640) }.toString()
                    else -> null
                }
                require(density == null || density == "reset" || density.toIntOrNull() in 72..10000)
                fun effective(state: JSONObject, key: String, physical: String) =
                    state.getString(key).takeUnless { it == "reset" } ?: state.getString(physical)
                val currentSize = if (reset) previous.getString("originalSize") else effective(previous, "originalSize", "physical")
                if (currentSize != size) {
                    runShellCommand("/system/bin/wm", "size", size, tracker = tracker)
                }
                if (density != null && previous.optString("originalDensity") != density) {
                    runShellCommand("/system/bin/wm", "density", density, tracker = tracker)
                }
                fun setting(key:String, value:String) {
                    if (value=="null") runShellCommand("/system/bin/settings","delete","system",key,tracker=tracker)
                    else runShellCommand("/system/bin/settings","put","system",key,value,tracker=tracker)
                }
                // WindowManager can reject user-rotation on older vendor builds.
                if (!keep) runCatching {
                    if (accel == "0" && rot in listOf("0","1","2","3"))
                        runShellCommand("/system/bin/wm", "user-rotation", "lock", rot, tracker = tracker)
                    else runShellCommand("/system/bin/wm", "user-rotation", "free", tracker = tracker)
                }
                if (rot.isNotEmpty()) setting("user_rotation", rot)
                setting("accelerometer_rotation", accel)
                if (ignoreOrientation != null && readOrientationPolicy(tracker) != ignoreOrientation) {
                    runShellCommand("/system/bin/wm", "set-ignore-orientation-request", ignoreOrientation.toString(), tracker = tracker)
                    check(readOrientationPolicy(tracker) == ignoreOrientation) { "无法设置应用方向策略" }
                }
                val actual = displayState(tracker)
                val sizeOK = if (reset) actual.getString("originalSize") == size else effective(actual, "originalSize", "physical") == size
                val densityOK = density == null || actual.optString("originalDensity") == density ||
                    (!reset && actual.optString("originalDensity") == "reset" && actual.optString("physicalDensity") == density)
                check(sizeOK && densityOK && actual.getString("accel")==accel &&
                    (rot.isEmpty() || actual.getString("rotation")==rot)) { "显示配置写入后校验失败：$actual" }
                return previous.put("size",size).put("reset",reset).toString()
            }
            else -> error("不支持的远程操作类型：$action")
        }
        return ""
    } finally {
        activeRemoteActions.remove(actionId, tracker)
    }
}

private fun displayState(tracker: ActiveRemoteAction): JSONObject {
    val sizes = runShellCommand("/system/bin/wm","size",tracker=tracker)
    val physical = Regex("Physical size: *([0-9]+x[0-9]+)").find(sizes)?.groupValues?.get(1)
        ?: error("无法读取物理分辨率")
    val override = Regex("Override size: *([0-9]+x[0-9]+)").find(sizes)?.groupValues?.get(1)
    check(override != null || !sizes.contains("Override")) { "无法读取覆盖分辨率" }
    val g = currentDisplay()
    fun setting(key:String) = runShellCommand("/system/bin/settings","get","system",key,tracker=tracker).trim()
    return JSONObject().put("physical",physical).put("originalSize",override ?: "reset")
        .put("accel",setting("accelerometer_rotation")).put("rotation",setting("user_rotation"))
        .put("width",g.width).put("height",g.height).put("displayRotation",g.rotation).apply {
            val densities = runCatching { runShellCommand("/system/bin/wm", "density", tracker = tracker) }.getOrNull().orEmpty()
            val base = Regex("Physical density: *([0-9]+)").find(densities)?.groupValues?.get(1)
            val overrideDpi = Regex("Override density: *([0-9]+)").find(densities)?.groupValues?.get(1)
            if (base != null && (overrideDpi != null || !densities.contains("Override"))) {
                put("physicalDensity", base).put("originalDensity", overrideDpi ?: "reset")
            }
        }
}

internal fun parseOrientationPolicy(output: String): Boolean? =
    Regex("""(?i)ignoreOrientationRequest\s*[:=]?\s*(true|false)\b""").find(output)?.groupValues?.get(1)?.toBoolean()

private fun readOrientationPolicy(tracker: ActiveRemoteAction): Boolean? = runCatching {
    parseOrientationPolicy(runShellCommand("/system/bin/wm", "get-ignore-orientation-request", tracker = tracker))
}.getOrNull()
