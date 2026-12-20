package dev.autohub.app

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.SystemClock
import com.sun.jna.Pointer
import com.sun.jna.ptr.ByteByReference
import java.io.File
import kotlin.math.abs
import kotlin.math.roundToInt
import org.json.JSONObject

internal const val NESTED_MARKER = "autohub-nested-loop-v1.json"
private const val NESTED_ROUND = "AutoHubNestedRoundV1"
internal const val LOOP_SCREEN_MARKER = "autohub-loop-screen-v1.json"
private const val LOOP_SCREEN_RECOGNITION = "AutoHubLoopScreenV1"
private const val LOOP_SCREEN_ACTION = "AutoHubLoopSwipeV1"

internal class LoopScreen(
    private val maa: Maa,
    private val work: File,
    private val adaptive: AdaptiveCoordinates,
    private val stopped: () -> Boolean,
    private val report: (String) -> Unit,
) {
    private data class Comparison(val loop: String, val region: JSONObject, val originalType: String, val params: String,
        val adaptiveAction: Boolean, var unchanged: Int = 0)

    private val swipes = mutableMapOf<String, Comparison>()
    private val loops = mutableMapOf<String, Comparison>()

    private val rounds = NestedRounds { loops[it]?.unchanged = 0 }

    fun prepare(): Boolean {
        val screen = File(work, LOOP_SCREEN_MARKER).isFile
        val nested = File(work, NESTED_MARKER).isFile
        if (!screen && !nested) return false
        val file = File(work, "pipeline/workflow.json")
        val pipeline = JSONObject(file.readText())
        for (id in pipeline.keys()) {
            val node = pipeline.getJSONObject(id)
            if (node.optString("custom_recognition") == NESTED_ROUND) {
                check(nested)
                val params = node.getJSONObject("custom_recognition_param")
                val owner = params.getString("loop")
                val config = pipeline.getJSONObject(owner).getJSONObject("attach").getJSONObject("autohubLoop")
                rounds.add(owner, params.getString("parent"), config.optInt("limit"))
            }
            val loop = pipeline.optJSONObject(id)?.optJSONObject("attach")?.optJSONObject("autohubLoop") ?: continue
            if (loop.optString("mode") != "screen") continue
            val swipeId = loop.getString("swipe")
            val swipe = pipeline.getJSONObject(swipeId)
            val type = swipe.getString("action")
            val positions = JSONObject()
            for (key in listOf("begin", "end", "duration", "swipes")) swipe.remove(key)?.let { positions.put(key, it) }
            val comparison = Comparison(id, loop.getJSONObject("region"), type, positions.toString(), type == "Custom")
            check(swipes.put(swipeId, comparison) == null) { "同一滑动节点不能用于多个画面判定循环" }
            loops[id] = comparison
            swipe.put("action", "Custom").put("custom_action", LOOP_SCREEN_ACTION)
        }
        check(screen == swipes.isNotEmpty()) { "插件缺少画面判定配置" }
        file.writeText(pipeline.toString())
        return true
    }

    fun register(resource: Pointer) {
        check(maa.MaaResourceRegisterCustomRecognition(resource, NESTED_ROUND, roundRecognition, null).toInt() != 0)
        check(maa.MaaResourceRegisterCustomRecognition(resource, LOOP_SCREEN_RECOGNITION, recognition, null).toInt() != 0 &&
            maa.MaaResourceRegisterCustomAction(resource, LOOP_SCREEN_ACTION, action, null).toInt() != 0) { "无法注册循环画面判定" }
    }

    private val roundRecognition = CustomRecognition { _, _, _, _, params, _, roi, _, box, detail ->
        val id = JSONObject(params.getString(0, "UTF-8")).getString("loop")
        if (stopped() || !rounds.enter(id)) 0 else {
            maa.MaaStringBufferSet(detail, "{}")
            maa.MaaRectSet(box, maa.MaaRectGetX(roi), maa.MaaRectGetY(roi),
                maa.MaaRectGetW(roi).coerceAtLeast(1), maa.MaaRectGetH(roi).coerceAtLeast(1))
        }
    }

    private val recognition = CustomRecognition { _, _, _, _, params, _, roi, _, box, detail ->
        val id = JSONObject(params.getString(0, "UTF-8")).optString("loop")
        if ((loops[id]?.unchanged ?: 0) < 2) 0 else {
            maa.MaaStringBufferSet(detail, "{}")
            maa.MaaRectSet(box, maa.MaaRectGetX(roi), maa.MaaRectGetY(roi),
                maa.MaaRectGetW(roi).coerceAtLeast(1), maa.MaaRectGetH(roi).coerceAtLeast(1))
        }
    }

    private val action = CustomAction { context, _, node, _, _, _, box, _ ->
        val id = node.getString(0, "UTF-8")
        val config = swipes.getValue(id)
        try {
            val before = sample(config.region)
            if (config.adaptiveAction) {
                check(adaptive.runAction(context, id, box).toInt() != 0) { "滑动执行失败" }
            } else {
                val result = maa.MaaContextRunActionDirect(context, config.originalType, config.params, box, "{}")
                val success = ByteByReference()
                check(result != 0L && maa.MaaTaskerGetActionDetail(maa.MaaContextGetTasker(context),
                    result, null, null, null, success, null).toInt() != 0 && success.value.toInt() != 0) { "滑动执行失败" }
            }
            val after = stableSample(config.region)
            config.unchanged = if (after != null && before.similar(after)) config.unchanged + 1 else 0
            if (config.unchanged > 0) report("列表区域滑动后无明显变化（${config.unchanged}/2）")
            1
        } catch (error: Exception) {
            if (!stopped()) report("画面判定失败 · ${error.message ?: "无法读取截图"}")
            0
        }
    }

    private fun stableSample(region: JSONObject): Fingerprint? {
        val deadline = SystemClock.elapsedRealtime() + 4000
        var previous = sample(region)
        while (SystemClock.elapsedRealtime() < deadline) {
            SystemClock.sleep(350)
            val current = sample(region)
            if (previous.similar(current)) return current
            previous = current
        }
        return null
    }

    private fun sample(region: JSONObject): Fingerprint {
        check(!stopped()) { "任务已停止" }
        val png = captureScreen(work, 32L * 1024 * 1024)
        val bitmap = checkNotNull(BitmapFactory.decodeByteArray(png, 0, png.size)) { "无法解码设备截图" }
        try {
            val direction = if (bitmap.width > bitmap.height) "landscape" else "portrait"
            check(region.getString("orientation") == direction) { "屏幕方向与取点截图不同" }
            val values = region.getJSONArray("values")
            val x = (values.getDouble(0) * bitmap.width).roundToInt().coerceIn(0, bitmap.width - 1)
            val y = (values.getDouble(1) * bitmap.height).roundToInt().coerceIn(0, bitmap.height - 1)
            val width = (values.getDouble(2) * bitmap.width).roundToInt().coerceIn(1, bitmap.width - x)
            val height = (values.getDouble(3) * bitmap.height).roundToInt().coerceIn(1, bitmap.height - y)
            val crop = Bitmap.createBitmap(bitmap, x, y, width, height)
            try {
                val reduced = Bitmap.createScaledBitmap(crop, 64, 64, true)
                try {
                    val pixels = IntArray(64 * 64)
                    reduced.getPixels(pixels, 0, 64, 0, 0, 64, 64)
                    return Fingerprint(bitmap.width, bitmap.height, pixels)
                } finally {
                    if (reduced !== crop) reduced.recycle()
                }
            } finally {
                if (crop !== bitmap) crop.recycle()
            }
        } finally {
            bitmap.recycle()
        }
    }

    private data class Fingerprint(val width: Int, val height: Int, val pixels: IntArray) {
        fun similar(other: Fingerprint): Boolean {
            check(width == other.width && height == other.height) { "滑动前后屏幕尺寸发生变化" }
            var changed = 0
            for (i in pixels.indices) {
                val left = pixels[i]
                val right = other.pixels[i]
                if (abs((left and 255) - (right and 255)) > 16 ||
                    abs((left shr 8 and 255) - (right shr 8 and 255)) > 16 ||
                    abs((left shr 16 and 255) - (right shr 16 and 255)) > 16) {
                    if (++changed > pixels.size / 50) return false
                }
            }
            return true
        }
    }
}
