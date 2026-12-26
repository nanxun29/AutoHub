package dev.autohub.app

import android.content.ComponentName
import android.os.Process
import org.json.JSONObject
import java.io.File
import java.util.concurrent.TimeUnit

private val remotePackageRegex = Regex("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+")

private fun runShellCommand(vararg args: String, timeoutSeconds: Long = 10): String {
    val process = ProcessBuilder(*args).redirectErrorStream(true).start()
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
        process.destroyForcibly()
        reader.join(500)
        error("系统命令执行超时")
    }
    reader.join(2000)
    val output = synchronized(outBuf) { outBuf.toString() }
    check(process.exitValue() == 0) {
        output.trim().take(300).ifEmpty { "系统命令退出码 ${process.exitValue()}" }
    }
    return output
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
    check(Process.myUid() == 2000 || Process.myUid() == 0) { "执行进程未以 shell 或 root 身份运行" }
    val obj = JSONObject(payloadJson)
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
            check(x in 0..8192 && y in 0..8192) { "点击坐标无效" }
            runShellCommand("/system/bin/input", "tap", x.toString(), y.toString())
        }
        "swipe" -> {
            val x = obj.optInt("x", -1)
            val y = obj.optInt("y", -1)
            val endX = obj.optInt("endX", -1)
            val endY = obj.optInt("endY", -1)
            val durationMs = obj.optInt("durationMs", 300).coerceIn(100, 5000)
            check(x in 0..8192 && y in 0..8192 && endX in 0..8192 && endY in 0..8192) { "滑动坐标无效" }
            runShellCommand("/system/bin/input", "swipe", x.toString(), y.toString(), endX.toString(), endY.toString(), durationMs.toString())
        }
        "input" -> {
            val text = obj.optString("text").trim()
            check(text.isNotEmpty() && text.length <= 500) { "输入文本不能为空且不超过 500 字" }
            val x = obj.optInt("x", 0)
            val y = obj.optInt("y", 0)
            if (x > 0 || y > 0) {
                check(x in 0..8192 && y in 0..8192) { "输入框坐标无效" }
                runShellCommand("/system/bin/input", "tap", x.toString(), y.toString())
                Thread.sleep(300)
            }
            if (!setFocusedInputText(text)) {
                check(text.all { it.code in 0x20..0x7E || it == '\n' || it == '\r' }) {
                    "无法向当前输入框写入中文或特殊字符，请先确认已点击并聚焦输入框"
                }
                val escaped = escapeInputText(text)
                check(escaped.isNotEmpty()) { "输入文本无效" }
                runShellCommand("/system/bin/input", "text", escaped)
            }
        }
        "key" -> {
            val keyCode = obj.optInt("keyCode", -1)
            check(keyCode in 1..350) { "无效的 Android 按键码" }
            runShellCommand("/system/bin/input", "keyevent", keyCode.toString())
        }
        "startapp" -> {
            val pkg = obj.optString("package").trim()
            check(remotePackageRegex.matches(pkg)) { "无效的 Android 包名" }
            val query = runShellCommand(
                "/system/bin/cmd", "package", "resolve-activity", "--brief", "--user", "current",
                "-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-p", pkg,
            )
            val component = query.lineSequence().map { ComponentName.unflattenFromString(it.trim()) }
                .lastOrNull { it?.packageName == pkg }
                ?: error("找不到应用 $pkg 的启动入口")
            val result = runShellCommand(
                "/system/bin/cmd", "activity", "start-activity", "--user", "current", "-W",
                "-a", "android.intent.action.MAIN", "-c", "android.intent.category.LAUNCHER", "-n", component.flattenToShortString(),
                timeoutSeconds = 15,
            )
            check(result.lineSequence().any { it.trim().equals("Status: ok", ignoreCase = true) }) {
                result.trim().ifEmpty { "系统未确认打开 $pkg" }
            }
        }
        "stopapp" -> {
            val pkg = obj.optString("package").trim()
            check(remotePackageRegex.matches(pkg)) { "无效的 Android 包名" }
            runShellCommand("/system/bin/am", "force-stop", pkg)
        }
        "sleep" -> {
            val durationMs = obj.optInt("durationMs", 1000).coerceIn(100, 5000)
            Thread.sleep(durationMs.toLong())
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
            val timeoutSec = obj.optInt("timeoutSec", 0)
            val process = ProcessBuilder("/system/bin/sh", "-c", command).redirectErrorStream(true).start()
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
            if (!finished) {
                process.destroyForcibly()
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
        }
        else -> error("不支持的远程操作类型：$action")
    }
    return ""
}
