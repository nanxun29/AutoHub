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

    fun readPluginDisplaySpec(archive: File): DisplayOverrideSpec? = runCatching {
        ZipFile(archive).use { zip ->
            val entry = zip.getEntry(DISPLAY_MARKER) ?: return@use null
            val obj = JSONObject(zip.getInputStream(entry).bufferedReader().use { it.readText() })
            val mode = obj.optString("mode").trim()
            if (mode.isEmpty() || mode == "none") return@use null
            val width = obj.optInt("width", 720).coerceIn(360, 2160)
            val height = obj.optInt("height", 1280).coerceIn(640, 3840)
            val orientation = obj.optString("orientation", "landscape").trim()
            DisplayOverrideSpec(mode, width, height, orientation)
        }
    }.getOrNull()

    fun hasPendingRecovery(context: Context): Boolean = File(context.filesDir, RECOVERY_FILE).isFile

    suspend fun recoverIfNeeded(context: Context, maa: MaaConnection) = withContext(NonCancellable) {
        val marker = File(context.filesDir, RECOVERY_FILE)
        if (!marker.isFile) return@withContext
        val saved = runCatching { JSONObject(marker.readText()) }.getOrNull()
        val ok = runCatching {
            val payload = JSONObject().put("action", "reset_display")
            if (saved != null) {
                if (saved.has("accel")) payload.put("accel", saved.optString("accel"))
                if (saved.has("rotation")) payload.put("rotation", saved.optString("rotation"))
            }
            maa.remoteAction(payload.toString())
        }.isSuccess
        if (ok) {
            marker.delete()
        }
    }

    suspend fun apply(context: Context, maa: MaaConnection, spec: DisplayOverrideSpec): Boolean {
        if (spec.mode != "force_16_9") return false
        val marker = File(context.filesDir, RECOVERY_FILE)
        // Write recovery marker BEFORE modifying display so any crash/partial failure still triggers restore.
        runCatching { marker.writeText(JSONObject().toString()) }
        val payload = JSONObject()
            .put("action", "set_display")
            .put("width", spec.width)
            .put("height", spec.height)
            .put("orientation", spec.orientation)
        val raw = maa.remoteAction(payload.toString())
        val saved = runCatching { JSONObject(raw) }.getOrElse { JSONObject() }
        runCatching { marker.writeText(saved.toString()) }
        return true
    }

    suspend fun restore(context: Context, maa: MaaConnection) {
        recoverIfNeeded(context, maa)
    }
}
