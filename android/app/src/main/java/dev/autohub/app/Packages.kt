package dev.autohub.app

import android.content.Context
import org.json.JSONObject
import java.io.File
import java.io.InputStream
import java.util.Locale
import java.util.zip.ZipInputStream

internal const val ARCHIVE_LIMIT = 256 * 1024 * 1024
private const val MODEL_LIMIT = 48 * 1024 * 1024
private const val ENTRY_LIMIT = 16 * 1024 * 1024
private const val EXPANDED_LIMIT = 512L * 1024 * 1024
internal const val AGENT_MARKER = "autohub-agent-v1.json"
internal const val DISPLAY_MARKER = "autohub-display-v1.json"
internal val pluginID = Regex("[a-z][a-z0-9._-]{0,63}")
internal val pluginVersion = Regex("(0|[1-9][0-9]{0,7})\\.(0|[1-9][0-9]{0,7})\\.(0|[1-9][0-9]{0,7})")

private fun isAgentFile(name: String): Boolean {
    if (!name.startsWith("agent/")) return false
    val lower = name.lowercase(Locale.ROOT)
    return lower.endsWith(".py") || lower.endsWith(".json") || lower.endsWith(".yaml") ||
        lower.endsWith(".yml") || lower.endsWith(".txt") || lower.endsWith(".toml") ||
        lower.endsWith(".ini") || lower.endsWith(".cfg")
}

internal fun unpack(stream: InputStream, folder: File) {
    val used = mutableSetOf<String>()
    var total = 0L
    ZipInputStream(stream).use { zip ->
        val buffer = ByteArray(8192)
        while (true) {
            val entry = zip.nextEntry ?: break
            val name = entry.name.trimEnd('/')
            check(name.split('/').all { it.isNotEmpty() && it != "." && it != ".." && '\\' !in it && ':' !in it }) { "插件包路径无效" }
            check(used.add(name.lowercase(Locale.ROOT))) { "插件文件重复" }
            val output = File(folder, name)
            check(output.canonicalPath.startsWith(folder.canonicalPath + File.separator)) { "插件包路径无效" }
            if (entry.isDirectory) { output.mkdirs(); continue }
            val model = (name.startsWith("model/apk/") && name.endsWith(".apk")) || (name.startsWith("model/classify/") || name.startsWith("model/detect/")) && name.endsWith(".onnx")
            check(model || name == "plugin.json" || name == COORDINATE_MARKER || name == RESTORE_APP_MARKER || name == BUDGET_MARKER || name == AGENT_MARKER || name == DISPLAY_MARKER || name == "autohub-runtime-v2.json" || name == NESTED_MARKER || name == LOOP_SCREEN_MARKER || name == INTERACTIVE_MARKER || name == POLICY_MARKER || name == APP_TEST_MARKER || name == "autohub-install-v2.json" || name == WIDGET_MARKER || name == "autohub-widgets-v2.json" ||
                name.startsWith("pipeline/") && name.endsWith(".json") || name.startsWith("image/") && name.endsWith(".png", true) || isAgentFile(name)) { "插件文件类型无效：$name" }
            val entryLimit = if (model) MODEL_LIMIT else ENTRY_LIMIT
            output.parentFile?.mkdirs()
            output.outputStream().use { file ->
                var size = 0L
                while (true) {
                    val count = zip.read(buffer)
                    if (count < 0) break
                    size += count
                    total += count
                    check(size <= entryLimit && total <= EXPANDED_LIMIT) { "插件解压大小超限" }
                    file.write(buffer, 0, count)
                }
            }
        }
    }
}

class Packages(context: Context) {
    private val root = File(context.filesDir, "packages").apply { mkdirs() }

    fun archive(id: String, version: String): File {
        require(pluginID.matches(id) && pluginVersion.matches(version))
        return File(File(root, id), "$version.zip")
    }

    fun uninstall(id: String) {
        require(pluginID.matches(id))
        val folder = File(root, id)
        check(folder.canonicalFile.parentFile == root.canonicalFile)
        if (!folder.exists()) return
        val files = checkNotNull(folder.listFiles())
        for (file in files) {
            if (file.extension == "zip" && pluginVersion.matches(file.nameWithoutExtension)) {
                check(file.delete()) { "无法删除插件包" }
            }
        }
    }

    fun install(id: String, version: String, stream: InputStream, signature: String): JSONObject {
        val destination = archive(id, version)
        check(BuildConfig.PLUGIN_PUBLIC_KEY.isNotBlank()) { "APK 未配置插件签名公钥" }
        val verifier = Ed25519Verifier(BuildConfig.PLUGIN_PUBLIC_KEY, signature)
        val staging = java.nio.file.Files.createTempDirectory(root.toPath(), "staging-").toFile()
        try {
            val temporary = File(staging, "archive.zip")
            temporary.outputStream().use { file ->
                val buffer = ByteArray(64 * 1024)
                var size = 0
                while (true) {
                    val count = stream.read(buffer)
                    if (count < 0) break
                    size += count
                    require(size <= ARCHIVE_LIMIT) { "插件包超过 64 MiB" }
                    verifier.update(buffer, 0, count)
                    file.write(buffer, 0, count)
                }
                require(size > 0) { "插件包为空" }
            }
            check(verifier.verify()) { "插件签名无效" }
            val contents = File(staging, "contents").apply { mkdir() }
            temporary.inputStream().use { unpack(it, contents) }
            val manifest = JSONObject(File(contents, "plugin.json").readText())
            check(manifest.getString("id") == id && manifest.getString("version") == version) { "插件清单与分发记录不一致" }
            destination.parentFile?.mkdirs()
            java.nio.file.Files.move(temporary.toPath(), destination.toPath(), java.nio.file.StandardCopyOption.ATOMIC_MOVE, java.nio.file.StandardCopyOption.REPLACE_EXISTING)
            return manifest
        } finally { staging.deleteRecursively() }
    }
}
