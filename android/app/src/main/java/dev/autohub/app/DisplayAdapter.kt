package dev.autohub.app

import android.content.Context
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.File
import java.util.zip.ZipFile

internal data class DisplayOverrideSpec(
    val mode: String,
    val width: Int,
    val height: Int,
    val orientation: String,
    val preserveNative: Boolean = false,
    val density: Int = 0,
    val ignoreAppOrientation: Boolean = false,
) {
    fun matchesSize(w: Int, h: Int) = minOf(w, h) == width && maxOf(w, h) == height

    fun matches(w: Int, h: Int) = matchesSize(w, h) && (w > h) == (orientation == "landscape")

    fun resolve(w: Int, h: Int): DisplayOverrideSpec =
        if (preserveNative && minOf(w, h) > 0 && minOf(w, h) * 16 == maxOf(w, h) * 9)
            copy(width = minOf(w, h), height = maxOf(w, h), preserveNative = false)
        else copy(preserveNative = false)

    fun acceptsFrame(w: Int, h: Int, before: ScreenGeometry?, after: ScreenGeometry?, launching: Boolean): Boolean {
        if (launching) return matchesSize(w, h)
        return matches(w, h) && before != null && before == after && before.width == w && before.height == h
    }

    companion object {
        fun parse(obj: JSONObject): DisplayOverrideSpec? {
            if (obj.optString("mode").trim() != "force_16_9") return null
            val width = obj.optInt("width", 720)
            val height = obj.optInt("height", 1280)
            val orientation = obj.optString("orientation", "landscape")
            val density = obj.optInt("density", 0)
            require(width in 360..2160 && height in 640..3840 && width * 16 == height * 9 &&
                orientation in listOf("portrait", "landscape") && (density == 0 || density in 120..640)) { "16:9 配置无效" }
            return DisplayOverrideSpec("force_16_9", width, height, orientation, obj.optBoolean("preserveNative"), density,
                obj.optBoolean("ignoreAppOrientation"))
        }
    }
}

internal object DisplayAdapter {
    private const val RECOVERY_FILE = "autohub-display-override.json"

    fun readPluginDisplaySpec(archive: File): DisplayOverrideSpec? =
        ZipFile(archive).use { zip ->
            val entry = zip.getEntry(DISPLAY_MARKER)
            val obj = if (entry != null) JSONObject(zip.getInputStream(entry).bufferedReader().use { it.readText() })
                else JSONObject(zip.getInputStream(zip.getEntry("plugin.json") ?: return@use null)
                    .bufferedReader().use { it.readText() }).optJSONObject("display") ?: return@use null
            DisplayOverrideSpec.parse(obj)
        }

    fun hasPendingRecovery(context: Context): Boolean = File(context.filesDir, RECOVERY_FILE).isFile

    suspend fun recoverIfNeeded(context: Context, maa: MaaConnection) = withContext(NonCancellable) {
        val marker = File(context.filesDir, RECOVERY_FILE)
        if (!marker.isFile) return@withContext
        val saved = JSONObject(marker.readText())
        maa.remoteAction(saved.put("action", "reset_display").toString())
        check(marker.delete()) { "无法清理显示恢复记录" }
    }

    suspend fun apply(context: Context, maa: MaaConnection, spec: DisplayOverrideSpec): String {
        val marker = File(context.filesDir, RECOVERY_FILE)
        check(!marker.exists()) { "上次显示配置尚未恢复" }
        val saved = JSONObject(maa.remoteAction(JSONObject().put("action", "display_state")
            .put("readOrientationPolicy", spec.ignoreAppOrientation).toString()))
        if (spec.ignoreAppOrientation) {
            check(saved.has("originalIgnoreOrientation")) { "设备无法读取应用方向策略，请关闭「忽略应用方向请求」" }
        }
        check(saved.getString("accel") in listOf("0","1","null") && saved.getString("rotation") in listOf("0","1","2","3","null")) {
            "无法备份旋转配置"
        }
        val original = saved.getString("originalSize").takeUnless { it == "reset" } ?: saved.getString("physical")
        val target = spec.resolve(original.substringBefore('x').toInt(), original.substringAfter('x').toInt())
        if (spec.density != 0) {
            check(saved.optString("originalDensity") == "reset" || saved.optInt("originalDensity") in 72..10000) { "无法备份屏幕密度" }
            saved.put("restoreDensity", true)
        }
        saved.remove("foreground")
        val temp = File(context.filesDir, "$RECOVERY_FILE.tmp")
        temp.outputStream().use { it.write(saved.toString().toByteArray()); it.fd.sync() }
        check(temp.renameTo(marker)) { "无法保存显示恢复记录" }
        maa.remoteAction(JSONObject().put("action","set_display").put("width",target.width)
            .put("ignoreAppOrientation", spec.ignoreAppOrientation).put("height",target.height).put("density",spec.density).put("orientation",spec.orientation).toString())
        val png = File.createTempFile("display-", ".png", context.cacheDir)
        try {
            var last = ""
            var matches = 0
            repeat(10) {
                kotlinx.coroutines.delay(200)
                maa.screenshot(png)
                val bounds = android.graphics.BitmapFactory.Options().apply { inJustDecodeBounds = true }
                android.graphics.BitmapFactory.decodeFile(png.path, bounds)
                val size = "${bounds.outWidth}x${bounds.outHeight}"
                matches = if (!target.matchesSize(bounds.outWidth, bounds.outHeight)) 0 else if (last == size) matches + 1 else 1
                last = size
                if (matches == 2) {
                    val pending = if (target.matches(bounds.outWidth, bounds.outHeight)) "" else "，等待应用启动后校验方向"
                    return "原始配置 $saved，切换后截图 $last$pending"
                }
            }
            error("16:9 显示未就绪，实际截图 $last，目标 $target")
        } finally { png.delete() }
    }
}
