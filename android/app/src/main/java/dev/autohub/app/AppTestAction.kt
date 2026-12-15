package dev.autohub.app

import android.os.ParcelFileDescriptor
import com.sun.jna.Pointer
import org.json.JSONObject
import java.io.File
import java.util.concurrent.TimeUnit
import kotlin.concurrent.thread

internal const val APP_TEST_MARKER = "autohub-app-tests-v1.json"

internal fun testArguments(op: String, pkg: String, user: Int, size: Long): List<String> {
    require(user >= 0 && validTestPackage(pkg)) { "测试包名或用户无效" }
    val scope = listOf("--user", user.toString())
    return when (op) {
        "InstallApp" -> {
            require(size in 1..(512L * 1024 * 1024)) { "请先在 AutoHub 设置中导入该应用的 APK" }
            listOf("install", "-r") + scope + listOf("-S", size.toString(), "-")
        }
        "ClearAppData" -> listOf("clear") + scope + pkg
        "UninstallApp" -> listOf("uninstall") + scope + pkg
        "CheckAppInstalled" -> listOf("list", "packages", "-3") + scope + pkg
        else -> error("应用测试动作无效")
    }
}

internal fun containsPackage(output: String, pkg: String) = output.lineSequence().any { it.trim() == "package:$pkg" }

internal class AppTestAction(private val work: File, private val bridge: IMaaIntervention,
    private val stopped: () -> Boolean, private val report: (String) -> Unit) {
    private val callback = CustomAction { _, _, _, _, params, _, _, _ ->
        try {
            val data = JSONObject(params.getString(0, "UTF-8"))
            run(data.getString("operation"), data.getString("package"), data.optJSONObject("install"))
            1
        } catch (e: Exception) {
            report("应用测试失败：${e.message.orEmpty().take(300)}")
            0
        }
    }

    fun register(maa: Maa, resource: Pointer) {
        check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubAppTestV1", callback, null).toInt() != 0)
        check(maa.MaaResourceRegisterCustomAction(resource, "AutoHubInstallV2", callback, null).toInt() != 0)
    }

    private fun run(op: String, pkg: String, install: JSONObject?) {
        require(validTestPackage(pkg)) { "无效测试包名" }
        val user = bridge.testUser()
        val fd = checkNotNull(if (install == null) bridge.openTestApp(pkg) else {
            require(op == "InstallApp")
            val asset = if (install.getString("source") == "asset") {
                val name = install.getString("asset")
                require(name == File(name).name && name.endsWith(".apk"))
                ParcelFileDescriptor.open(File(work, "model/apk/$name"), ParcelFileDescriptor.MODE_READ_ONLY)
            } else null
            report("准备并校验 APK · $pkg")
            asset.use { bridge.prepareInstall(pkg, install.toString(), it) }
        }) { "请在此设备的 AutoHub 设置中授权测试应用 $pkg" }
        fd.use {
            val args = testArguments(op, pkg, user, fd.statSize)
            report("应用测试 · $op · $pkg")
            if (op == "InstallApp") {
                val system = pm(listOf("list", "packages", "-s", "-u", "--user", user.toString(), pkg))
                check(!containsPackage(system, pkg)) { "不能覆盖系统应用" }
            } else {
                val found = containsPackage(pm(testArguments("CheckAppInstalled", pkg, user, 0)), pkg)
                if (!found && op == "UninstallApp") {
                    report("未找到已安装的第三方应用，跳过卸载 · $pkg")
                    return
                }
                check(found) { "当前用户未安装第三方应用 $pkg" }
                if (op == "CheckAppInstalled") return
            }
            val result = pm(args, if (op == "InstallApp") fd else null)
            check(result.lineSequence().any { line -> line.trim() == "Success" }) { result.take(300).ifEmpty { "系统未确认操作成功" } }
            report("应用测试完成 · $op · $pkg")
        }
    }

    // The package manager receives only fixed argument vectors. APK bytes come via the app's read-only descriptor.
    private fun pm(args: List<String>, apk: ParcelFileDescriptor? = null): String {
        check(!stopped()) { "任务已停止" }
        val log = File.createTempFile("pm-", ".txt", work)
        val process = ProcessBuilder(listOf("/system/bin/pm") + args).redirectErrorStream(true).redirectOutput(log).start()
        try {
            if (apk == null) process.outputStream.close() else {
                val input = ParcelFileDescriptor.AutoCloseInputStream(ParcelFileDescriptor.dup(apk.fileDescriptor))
                thread(isDaemon = true, name = "AutoHub APK") {
                    // A rejected install may close stdin early. The authoritative result is pm's exit status.
                    runCatching { input.use { src -> process.outputStream.use { src.copyTo(it) } } }
                }
            }
            val until = System.nanoTime() + TimeUnit.SECONDS.toNanos(if (apk == null) 30L else 180L)
            while (!process.waitFor(200, TimeUnit.MILLISECONDS)) {
                check(!stopped()) { "任务已停止" }
                check(System.nanoTime() < until) { "应用操作超时" }
            }
            val result = log.readText().trim()
            check(process.exitValue() == 0) { result.take(300).ifEmpty { "系统拒绝应用操作" } }
            return result
        } finally {
            if (process.isAlive) process.destroyForcibly()
            log.delete()
        }
    }
}
