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
)

internal object DisplayAdapter {
    private const val RECOVERY_FILE = "autohub-display-override.json"

    fun readPluginDisplaySpec(archive: File): DisplayOverrideSpec? =
        ZipFile(archive).use { zip ->
            val entry = zip.getEntry(DISPLAY_MARKER)
            val obj = if (entry != null) JSONObject(zip.getInputStream(entry).bufferedReader().use { it.readText() })
                else JSONObject(zip.getInputStream(zip.getEntry("plugin.json") ?: return@use null)
                    .bufferedReader().use { it.readText() }).optJSONObject("display") ?: return@use null
            val mode = obj.optString("mode").trim()
            if (mode.isEmpty() || mode == "none") return@use null
            val width = obj.optInt("width", 720).coerceIn(360, 2160)
            val height = obj.optInt("height", 1280).coerceIn(640, 3840)
            val orientation = obj.optString("orientation", "landscape").trim()
            if (mode=="force_16_9") require(width*16==height*9 && orientation in listOf("portrait","landscape")) { "16:9 配置无效" }
            DisplayOverrideSpec(mode, width, height, orientation)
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
        val saved = JSONObject(maa.remoteAction("""{"action":"display_state"}"""))
        check(saved.getString("accel") in listOf("0","1","null") && saved.getString("rotation") in listOf("0","1","2","3","null")) {
            "无法备份旋转配置"
        }
        saved.remove("foreground")
        val temp = File(context.filesDir, "$RECOVERY_FILE.tmp")
        temp.outputStream().use { it.write(saved.toString().toByteArray()); it.fd.sync() }
        check(temp.renameTo(marker)) { "无法保存显示恢复记录" }
        maa.remoteAction(JSONObject().put("action","set_display").put("width",spec.width)
            .put("height",spec.height).put("orientation",spec.orientation).toString())
        val png = File.createTempFile("display-", ".png", context.cacheDir)
        try {
            var last = ""
            var matches = 0
            repeat(10) {
                kotlinx.coroutines.delay(200)
                maa.screenshot(png)
                val bounds = android.graphics.BitmapFactory.Options().apply { inJustDecodeBounds = true }
                android.graphics.BitmapFactory.decodeFile(png.path, bounds)
                last = "${bounds.outWidth}x${bounds.outHeight}"
                matches = if (spec.matches(bounds.outWidth,bounds.outHeight)) matches + 1 else 0
                if (matches == 2) return "原始配置 $saved，切换后截图 $last"
            }
            error("16:9 显示未就绪，实际截图 $last，目标 $spec")
        } finally { png.delete() }
    }
}

internal fun DisplayOverrideSpec.matches(w:Int,h:Int):Boolean =
    if (orientation == "landscape") w == height && h == width else w == width && h == height
