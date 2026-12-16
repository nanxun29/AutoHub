package dev.autohub.app

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Point
import android.os.SystemClock
import android.view.Display
import com.sun.jna.Pointer
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.OutputStream
import java.util.UUID
import kotlin.math.roundToInt

internal const val INTERACTIVE_MARKER = "autohub-interactive-v1.json"
private const val INTERACTIVE_ACTION = "AutoHubInterventionV1"
internal data class ScreenGeometry(val width: Int, val height: Int, val rotation: Int)

@Suppress("DEPRECATION")
internal fun currentDisplay(): ScreenGeometry {
    val manager = Class.forName("android.hardware.display.DisplayManagerGlobal")
    val global = manager.getMethod("getInstance").invoke(null)
    val display = manager.getMethod("getRealDisplay", Int::class.javaPrimitiveType).invoke(global, Display.DEFAULT_DISPLAY) as Display
    val point = Point()
    display.getRealSize(point)
    return ScreenGeometry(point.x, point.y, display.rotation)
}

internal fun livePreview(work: File, stream: OutputStream): JSONObject {
    val geometry = currentDisplay()
    val bitmap = screenBitmap(work)
    try {
        check(geometry == currentDisplay() && geometry.width == bitmap.width && geometry.height == bitmap.height)
        val scale = minOf(1f, 960f / maxOf(bitmap.width, bitmap.height))
        val scaled = Bitmap.createScaledBitmap(bitmap, (bitmap.width * scale).roundToInt().coerceAtLeast(1),
            (bitmap.height * scale).roundToInt().coerceAtLeast(1), true)
        try {
            check(scaled.compress(Bitmap.CompressFormat.JPEG, 67, stream))
        } finally { if (scaled !== bitmap) scaled.recycle() }
    } finally { bitmap.recycle() }
    return JSONObject().put("width", geometry.width).put("height", geometry.height).put("rotation", geometry.rotation)
}

private fun screenBitmap(work: File): Bitmap {
    val bytes = captureScreen(work, 32L * 1024 * 1024)
    return checkNotNull(BitmapFactory.decodeByteArray(bytes, 0, bytes.size)) { "无法解码实机画面" }
}

// Rectify only the symbol's sampled modules and add a quiet zone. Nothing outside the QR or its
// decoded string is retained or sent. ZXing's decoder is used only to validate the detected symbol.
private fun extractQr(work: File, roi: JSONArray?): ByteArray {
    val bitmap = screenBitmap(work)
    try {
        val x = ((roi?.getDouble(0) ?: 0.0) * bitmap.width).roundToInt().coerceIn(0, bitmap.width - 1)
        val y = ((roi?.getDouble(1) ?: 0.0) * bitmap.height).roundToInt().coerceIn(0, bitmap.height - 1)
        val w = ((roi?.getDouble(2) ?: 1.0) * bitmap.width).roundToInt().coerceIn(1, bitmap.width - x)
        val h = ((roi?.getDouble(3) ?: 1.0) * bitmap.height).roundToInt().coerceIn(1, bitmap.height - y)
        val region = Bitmap.createBitmap(bitmap, x, y, w, h)
        try {
            val pixels = IntArray(w * h)
            region.getPixels(pixels, 0, w, 0, 0, w, h)
            val qr = checkNotNull(findQrSymbol(w, h, pixels)) { "未找到唯一有效的二维码，请限定识别区域" }
            val size = qr.width + 8
            val module = (600 / size).coerceIn(3, 8)
            val edge = size * module
            val output = Bitmap.createBitmap(edge, edge, Bitmap.Config.ARGB_8888)
            try {
                val data = IntArray(edge * edge) { index ->
                    val a = (index % edge) / module - 4
                    val b = (index / edge) / module - 4
                    if (a in 0 until qr.width && b in 0 until qr.height && qr[a, b]) android.graphics.Color.BLACK else android.graphics.Color.WHITE
                }
                output.setPixels(data, 0, edge, 0, 0, edge, edge)
                val buffer = ByteArrayOutputStream()
                check(output.compress(Bitmap.CompressFormat.PNG, 100, buffer) && buffer.size() <= 192 * 1024)
                return buffer.toByteArray()
            } finally { output.recycle() }
        } finally { if (region !== bitmap) region.recycle() }
    } finally { bitmap.recycle() }
}

internal class InteractivePipeline(
    private val controller: ShellController,
    private val work: File,
    private val bridge: IMaaIntervention,
    private val variables: WorkflowVariables,
    private val stopped: () -> Boolean,
    private val report: (String) -> Unit,
) {
    private val action = CustomAction { _, _, _, _, params, _, _, _ -> execute(params.getString(0, "UTF-8")) }

    fun register(maa: Maa, resource: Pointer) {
        check(maa.MaaResourceRegisterCustomAction(resource, INTERACTIVE_ACTION, action, null).toInt() != 0) { "无法注册人工处理动作" }
    }

    private fun execute(config: String): Byte {
        val id = UUID.randomUUID().toString().replace("-", "")
        var waiting = false
        try {
            check(!stopped()) { "任务已停止" }
            val settings = JSONObject(config)
            val rawPrompt = settings.optString("prompt")
            if (rawPrompt.isNotEmpty()) {
                settings.put("prompt", variables.resolve(rawPrompt))
            }
            val saveAs = settings.optString("saveAs").trim()
            val autoInput = settings.optBoolean("autoInput", true)
            val seconds = settings.getInt("seconds").coerceIn(30, 600)
            val qr = settings.optString("mode") == "qr"
            val image = if (qr) extractQr(work, settings.optJSONArray("region")) else ByteArray(0)
            val mode = if (qr) (if (settings.optBoolean("wait")) "manual" else "notify") else settings.getString("mode")
            settings.put("mode", mode)
            check(!stopped()) { "任务已停止" }
            waiting = mode != "notify" // A lost HTTP response may still have created the wait.
            check(bridge.open(id, settings.toString(), image) == "ok") { "无法创建人工处理请求，请检查 AutoHub 连接或接收端配置" }
            if (!waiting) {
                report("二维码通知已交给 AutoHub")
                return 1
            }
            val deadline = SystemClock.elapsedRealtime() + seconds * 1000L
            report(if (mode == "code") "等待人工提交验证码" else "等待用户确认继续")
            while (!stopped() && SystemClock.elapsedRealtime() < deadline) {
                val since = SystemClock.elapsedRealtime()
                val reply = bridge.poll(id)
                if (reply == "closed") break
                if (reply.isNotEmpty()) {
                    val request = JSONObject(reply)
                    val kind = request.getString("kind")
                    val final = kind == "code" || kind == "continue"
                    val fresh = SystemClock.elapsedRealtime() - since < request.optLong("ttlMs")
                    val codeText = if (kind == "code") request.optString("text") else ""
                    if (kind == "code" && fresh && !stopped()) {
                        variables.set("last_code", codeText)
                        if (saveAs.isNotEmpty()) variables.set(saveAs, codeText)
                    }
                    val ok = fresh && !stopped() && SystemClock.elapsedRealtime() < deadline && (
                        (kind == "code" && !autoInput) ||
                        runCatching { controller.operatorInput(request) }.getOrDefault(false)
                    )
                    val confirmed = bridge.finish(id, request.getString("id"), ok, false)
                    if (final) {
                        check(ok && confirmed && !stopped()) { "人工处理未能确认" }
                        waiting = false
                        report(if (kind == "code" && !autoInput) "已接收验证码并存入变量${if (saveAs.isNotEmpty()) "「$saveAs」" else "「last_code」"}" else "人工处理已完成，继续流程")
                        return 1
                    }
                }
                SystemClock.sleep(450)
            }
            if (!stopped()) report("人工处理超时或请求已失效")
        } catch (error: Exception) {
            if (!stopped()) report(if (error is org.json.JSONException) "人工处理配置无效" else "人工处理失败 · ${error.message ?: "请求不可用"}")
        } finally {
            if (waiting) runCatching { bridge.finish(id, "", false, true) }
        }
        return 0
    }
}