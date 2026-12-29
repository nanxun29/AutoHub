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

internal data class DisplaySnapshot(
    val physical: String = "",
    val originalSize: String = "reset",
    val originalDensity: String = "",
    val restoreDensity: Boolean = false,
    val accel: String = "",
    val rotation: String = "",
    val width: Int = 0,
    val height: Int = 0,
    val displayRotation: Int = -1,
) {
    companion object {
        fun fromJson(obj: JSONObject) = DisplaySnapshot(
            physical = obj.optString("physical"),
            originalSize = obj.optString("originalSize", "reset"),
            originalDensity = if (obj.has("originalDensity")) obj.optString("originalDensity", "reset") else "",
            restoreDensity = obj.optBoolean("restoreDensity"),
            accel = obj.optString("accel"),
            rotation = obj.optString("rotation"),
            width = obj.optInt("width", 0),
            height = obj.optInt("height", 0),
            displayRotation = obj.optInt("displayRotation", -1),
        )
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

    internal fun isDirtyOverrideMatchingTarget(originalSize: String, target: DisplayOverrideSpec): Boolean {
        if (originalSize == "reset" || !originalSize.contains('x')) return false
        val w = originalSize.substringBefore('x').toIntOrNull() ?: return false
        val h = originalSize.substringAfter('x').toIntOrNull() ?: return false
        return target.matchesSize(w, h)
    }

    internal fun isRestoreSettled(saved: DisplaySnapshot, actual: DisplaySnapshot): Boolean {
        if (actual.originalSize != saved.originalSize) return false
        if (saved.restoreDensity && saved.originalDensity.isNotEmpty()) {
            if (actual.originalDensity != saved.originalDensity) return false
        }
        if (saved.accel.isNotEmpty() && actual.accel != saved.accel) return false
        if (saved.rotation.isNotEmpty() && actual.rotation != saved.rotation) return false
        // Verify WindowManager currentDisplay() matches the restored effective size.
        val expectedEff = saved.originalSize.takeUnless { it == "reset" } ?: saved.physical
        val expW = expectedEff.substringBefore('x').toIntOrNull() ?: 0
        val expH = expectedEff.substringAfter('x').toIntOrNull() ?: 0
        if (expW > 0 && expH > 0 && actual.width > 0 && actual.height > 0) {
            if (minOf(actual.width, actual.height) != minOf(expW, expH) ||
                maxOf(actual.width, actual.height) != maxOf(expW, expH)) {
                return false
            }
        }
        return true
    }

    internal fun frameMatchesDisplayState(shotW: Int, shotH: Int, state: DisplaySnapshot, target: DisplayOverrideSpec): Boolean {
        if (!target.matchesSize(shotW, shotH)) return false
        if (state.width <= 0 || state.height <= 0) return false
        // Real/WM display geometry must agree with actual screenshot dimensions.
        if (state.width != shotW || state.height != shotH) return false
        val rot = state.displayRotation
        if (rot in 0..3) {
            val shotLandscape = shotW > shotH
            val rotLandscape = rot == 1 || rot == 3
            val physW = state.physical.substringBefore('x').toIntOrNull() ?: 0
            val physH = state.physical.substringAfter('x').toIntOrNull() ?: 0
            if (physW > 0 && physH > 0) {
                val naturalLandscape = physW > physH
                val expectedLandscape = if (naturalLandscape) !rotLandscape else rotLandscape
                if (shotLandscape != expectedLandscape) return false
            }
        }
        return true
    }

    fun markRetainedOnFailure(context: Context) {
        val marker = File(context.filesDir, RECOVERY_FILE)
        if (!marker.isFile) return
        runCatching {
            val saved = JSONObject(marker.readText()).put("retainedOnFailure", true)
            val temp = File(context.filesDir, "$RECOVERY_FILE.tmp")
            temp.outputStream().use { it.write(saved.toString().toByteArray()); it.fd.sync() }
            temp.renameTo(marker)
        }
    }

    suspend fun recoverIfNeeded(context: Context, maa: MaaConnection) = withContext(NonCancellable) {
        val marker = File(context.filesDir, RECOVERY_FILE)
        if (!marker.isFile) return@withContext
        val saved = JSONObject(marker.readText())
        val savedSnap = DisplaySnapshot.fromJson(saved)
        maa.remoteAction(JSONObject(saved.toString()).put("action", "reset_display").toString())
        // P0-3 / P1-1: Verify size + density + rotation + currentDisplay() all settled back to the recorded baseline.
        var lastActual = JSONObject()
        var settled = false
        repeat(10) { attempt ->
            if (attempt > 0) kotlinx.coroutines.delay(200)
            lastActual = JSONObject(maa.remoteAction("""{"action":"display_state"}"""))
            if (isRestoreSettled(savedSnap, DisplaySnapshot.fromJson(lastActual))) {
                settled = true
                return@repeat
            }
        }
        check(settled) { "显示恢复校验未通过，期望 $saved，实际 $lastActual" }
        check(marker.delete()) { "无法清理显示恢复记录" }
    }

    suspend fun apply(context: Context, maa: MaaConnection, spec: DisplayOverrideSpec): String {
        val marker = File(context.filesDir, RECOVERY_FILE)
        check(!marker.exists()) { "上次显示配置尚未恢复" }
        var saved = JSONObject(maa.remoteAction(JSONObject().put("action", "display_state")
            .put("readOrientationPolicy", spec.ignoreAppOrientation).toString()))
        if (spec.ignoreAppOrientation) {
            check(saved.has("originalIgnoreOrientation")) { "设备无法读取应用方向策略，请关闭「忽略应用方向请求」" }
        }
        check(saved.getString("accel") in listOf("0", "1", "null") && saved.getString("rotation") in listOf("0", "1", "2", "3", "null")) {
            "无法备份旋转配置"
        }

        // P0-4: Detect pre-existing override before recording baseline.
        var baselineNote = ""
        val initialOverride = saved.getString("originalSize")
        val initialEffective = initialOverride.takeUnless { it == "reset" } ?: saved.getString("physical")
        val preTarget = spec.resolve(initialEffective.substringBefore('x').toInt(), initialEffective.substringAfter('x').toInt())
        if (initialOverride != "reset") {
            if (isDirtyOverrideMatchingTarget(initialOverride, preTarget)) {
                // Likely leftover dirty override from an unrecovered previous session: clear it before recording baseline.
                maa.remoteAction(JSONObject().put("action", "clear_dirty_display").toString())
                kotlinx.coroutines.delay(300)
                saved = JSONObject(maa.remoteAction(JSONObject().put("action", "display_state")
                    .put("readOrientationPolicy", spec.ignoreAppOrientation).toString()))
                baselineNote = "已清理残留脏覆盖 $initialOverride 后重新记录基准；"
            } else {
                // Cloud phone / remote streaming session override: record as the true session-start baseline.
                baselineNote = "以当前会话覆盖分辨率 $initialOverride 作为恢复基准；"
            }
        }

        val original = saved.getString("originalSize").takeUnless { it == "reset" } ?: saved.getString("physical")
        val target = spec.resolve(original.substringBefore('x').toInt(), original.substringAfter('x').toInt())
        // P0-3: Always record and restore density when readable (not only when spec.density != 0).
        if (saved.has("originalDensity")) {
            check(saved.optString("originalDensity") == "reset" || saved.optInt("originalDensity") in 72..10000) { "无法备份屏幕密度" }
            saved.put("restoreDensity", true)
        } else if (spec.density != 0) {
            error("无法备份屏幕密度")
        }
        saved.remove("foreground")
        saved.put("appliedTarget", "${target.width}x${target.height}")
        saved.put("retainedOnFailure", false)
        val temp = File(context.filesDir, "$RECOVERY_FILE.tmp")
        temp.outputStream().use { it.write(saved.toString().toByteArray()); it.fd.sync() }
        check(temp.renameTo(marker)) { "无法保存显示恢复记录" }

        maa.remoteAction(JSONObject().put("action", "set_display").put("width", target.width)
            .put("ignoreAppOrientation", spec.ignoreAppOrientation).put("height", target.height)
            .put("density", spec.density).put("orientation", spec.orientation).toString())

        val png = File.createTempFile("display-", ".png", context.cacheDir)
        try {
            var last = ""
            var lastState = ""
            var matches = 0
            repeat(12) {
                kotlinx.coroutines.delay(200)
                maa.screenshot(png)
                val bounds = android.graphics.BitmapFactory.Options().apply { inJustDecodeBounds = true }
                android.graphics.BitmapFactory.decodeFile(png.path, bounds)
                val state = JSONObject(maa.remoteAction("""{"action":"display_state"}"""))
                val size = "${bounds.outWidth}x${bounds.outHeight}"
                val consistent = frameMatchesDisplayState(bounds.outWidth, bounds.outHeight, DisplaySnapshot.fromJson(state), target)
                matches = if (!consistent) 0 else if (last == size) matches + 1 else 1
                last = size
                lastState = "${state.optInt("width")}x${state.optInt("height")}@rot${state.optInt("displayRotation", -1)}"
                if (matches == 2) {
                    val pending = if (target.matches(bounds.outWidth, bounds.outHeight)) "" else "，等待应用启动后校验方向"
                    return "${baselineNote}会话基准 ${saved.getString("originalSize")}/${saved.optString("originalDensity", "reset")}，切换后截图 $last（WM $lastState）$pending"
                }
            }
            error("16:9 显示未就绪，实际截图 $last（WM $lastState），目标 $target")
        } finally {
            png.delete()
        }
    }
}
