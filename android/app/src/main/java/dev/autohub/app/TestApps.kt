package dev.autohub.app

import android.content.Context
import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.ParcelFileDescriptor
import java.io.File
import java.security.MessageDigest
import org.json.JSONObject

private val testPackage = Regex("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+")
internal fun validTestPackage(pkg: String) = pkg.length <= 255 && pkg != "dev.autohub.app" && testPackage.matches(pkg)

internal data class TestCandidate(val pkg: String, val file: File?, val version: String)

// A private, per-binding directory. An empty file authorizes testing an installed app only.
// A nonempty file is the exact single APK approved on this device.
internal class TestApps(private val context: Context, binding: String) {
    private val root = File(context.noBackupFilesDir, "test-apps")
    private val dir = File(root, binding.also { require(it.matches(Regex("[a-zA-Z0-9_-]+"))) })
    private val pm = context.packageManager
    private val flags = PackageManager.PackageInfoFlags.of(0)

    fun list(): Map<String, Boolean> = dir.listFiles().orEmpty().filter { it.isFile && validTestPackage(it.name) }
        .associate { it.name to (it.length() > 0) }

    fun choices(): List<Pair<String, String>> {
        val intent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        return pm.queryIntentActivities(intent, PackageManager.ResolveInfoFlags.of(0))
            .filter { validTestPackage(it.activityInfo.packageName) &&
                it.activityInfo.applicationInfo.flags and (ApplicationInfo.FLAG_SYSTEM or ApplicationInfo.FLAG_UPDATED_SYSTEM_APP) == 0 }
            .distinctBy { it.activityInfo.packageName }
            .map { it.loadLabel(pm).toString() to it.activityInfo.packageName }
            .sortedBy { it.first }
    }

    // Only private copies for this binding. Never touch the original document or installed packages.
    fun revokeAll() {
        File(dir, ".signers").deleteRecursively()
        dir.listFiles().orEmpty().forEach { if (it.isFile && validTestPackage(it.name)) it.delete() }
        dir.delete()
    }

    fun installed(pkg: String): TestCandidate {
        require(validTestPackage(pkg)) { "请输入第三方应用包名，不能选择 AutoHub" }
        val info = runCatching { pm.getPackageInfo(pkg, flags) }.getOrNull() ?: error("找不到此应用，请检查包名或导入 APK")
        val app = checkNotNull(info.applicationInfo)
        require(app.flags and (ApplicationInfo.FLAG_SYSTEM or ApplicationInfo.FLAG_UPDATED_SYSTEM_APP) == 0) { "不能授权系统应用" }
        return TestCandidate(pkg, null, info.versionName.orEmpty())
    }

    fun stage(uri: Uri): TestCandidate {
        val tmp = File.createTempFile("test-", ".apk", context.cacheDir)
        try {
            checkNotNull(context.contentResolver.openInputStream(uri)).use { input ->
                tmp.outputStream().use { out ->
                    val buffer = ByteArray(65536)
                    var total = 0L
                    while (true) {
                        val size = input.read(buffer)
                        if (size < 0) break
                        total += size
                        require(total <= 512L * 1024 * 1024) { "APK 不能超过 512 MiB" }
                        out.write(buffer, 0, size)
                    }
                }
            }
            val info = pm.getPackageArchiveInfo(tmp.path, flags) ?: error("无法识别 APK，请选择完整的单个 APK")
            require(validTestPackage(info.packageName)) { "不能选择 AutoHub 或无效包名" }
            return TestCandidate(info.packageName, tmp, info.versionName.orEmpty())
        } catch (e: Exception) {
            tmp.delete()
            throw e
        }
    }

    private fun pin(pkg: String) = File(File(dir, ".signers"), pkg)

    private fun signer(pkg: String, file: File?): String {
        val signing = PackageManager.PackageInfoFlags.of(PackageManager.GET_SIGNING_CERTIFICATES.toLong())
        val info = if (file == null) pm.getPackageInfo(pkg, signing) else pm.getPackageArchiveInfo(file.path, signing)
        check(info != null && info.packageName == pkg) { "APK 包名不匹配或安装包无效" }
        val certs = info.signingInfo?.apkContentsSigners
        check(!certs.isNullOrEmpty()) { "无法验证 APK 签名" }
        return certs.map { MessageDigest.getInstance("SHA-256").digest(it.toByteArray()).digestHex() }.sorted().joinToString(",")
    }

    fun external(pkg: String) = validTestPackage(pkg) && pin(pkg).isFile

    fun prepareInstall(pkg: String, config: JSONObject, asset: ParcelFileDescriptor?, stopped: () -> Boolean): ParcelFileDescriptor {
        check(external(pkg) && File(dir, pkg).isFile) { "请在设置 → 测试应用中授权同签名安装" }
        val trusted = pin(pkg).readText()
        val tmp = File.createTempFile("install-", ".apk", context.cacheDir)
        try {
            when (config.getString("source")) {
                "url" -> downloadInstall(config, tmp, stopped)
                "asset" -> ParcelFileDescriptor.AutoCloseInputStream(checkNotNull(asset)).use {
                    copyInstall(it, tmp, config.optString("sha256"), stopped)
                }
                else -> error("安装来源无效")
            }
            check(signer(pkg, tmp) == trusted) { "APK 签名与设备授权不符" }
            check(!stopped() && external(pkg) && pin(pkg).readText() == trusted) { "任务已停止或授权已撤销" }
            return ParcelFileDescriptor.open(tmp, ParcelFileDescriptor.MODE_READ_ONLY)
        } finally {
            tmp.delete()
        }
    }

    fun approve(candidate: TestCandidate, allowExternal: Boolean) {
        require(validTestPackage(candidate.pkg))
        val trusted = if (allowExternal) signer(candidate.pkg, candidate.file) else null
        val pin = pin(candidate.pkg)
        check(!pin.exists() || pin.delete()) { "更新签名授权失败" }
        dir.mkdirs()
        val target = File(dir, candidate.pkg)
        if (candidate.file != null) android.system.Os.rename(candidate.file.path, target.path)
        else if (!target.exists()) check(target.createNewFile())
        if (trusted != null) {
            pin.parentFile!!.mkdirs()
            pin.writeText(trusted)
        }
    }

    fun remove(pkg: String) {
        require(validTestPackage(pkg))
        pin(pkg).delete()
        check(File(dir, pkg).delete()) { "移除授权失败" }
    }

    fun open(pkg: String): ParcelFileDescriptor? {
        if (!validTestPackage(pkg)) return null
        val file = File(dir, pkg)
        return if (file.isFile) ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY) else null
    }
}
