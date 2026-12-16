package dev.autohub.app

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.os.SystemClock
import com.sun.jna.Pointer
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File

internal const val AI_ACT_ACTION = "AutoHubAIAct"

internal class AiPipeline(
    private val controller: ShellController,
    private val work: File,
    private val bridge: IMaaIntervention,
    private val variables: WorkflowVariables,
    private val stopped: () -> Boolean,
    private val report: (String) -> Unit,
) {
    private val action = CustomAction { _, _, _, _, params, _, _, _ -> execute(params.getString(0, "UTF-8")) }

    fun register(maa: Maa, resource: Pointer) {
        check(maa.MaaResourceRegisterCustomAction(resource, AI_ACT_ACTION, action, null).toInt() != 0) {
            "无法注册 AI 视觉操作动作"
        }
    }

    private fun sleepInterruptible(ms: Long) {
        val deadline = SystemClock.elapsedRealtime() + ms
        while (!stopped()) {
            val left = deadline - SystemClock.elapsedRealtime()
            if (left <= 0) break
            SystemClock.sleep(minOf(left, 50L))
        }
    }

    private fun captureJpegAndSize(): Triple<ByteArray, Int, Int> {
        val png = captureScreen(work)
        val bitmap = checkNotNull(BitmapFactory.decodeByteArray(png, 0, png.size)) { "无法解码当前屏幕截图" }
        try {
            val origW = bitmap.width
            val origH = bitmap.height
            val maxSide = maxOf(origW, origH)
            val scaled = if (maxSide > 1080) {
                val ratio = 1080f / maxSide.toFloat()
                Bitmap.createScaledBitmap(bitmap, (origW * ratio).toInt().coerceAtLeast(1), (origH * ratio).toInt().coerceAtLeast(1), true)
            } else {
                bitmap
            }
            try {
                val out = ByteArrayOutputStream()
                scaled.compress(Bitmap.CompressFormat.JPEG, 75, out)
                return Triple(out.toByteArray(), origW, origH)
            } finally {
                if (scaled !== bitmap) scaled.recycle()
            }
        } finally {
            bitmap.recycle()
        }
    }

    private fun execute(config: String): Byte {
        try {
            check(!stopped()) { "任务已停止" }
            val cfg = JSONObject(config)
            val prompt = variables.resolve(cfg.optString("prompt")).trim()
            check(prompt.isNotEmpty()) { "AI 操作目标为空" }
            val maxSteps = cfg.optInt("maxSteps", 3).coerceIn(1, 8)
            val configId = cfg.optString("configId").trim()
            val history = mutableListOf<String>()

            for (step in 1..maxSteps) {
                if (stopped()) return 0
                report("AI 第 $step/$maxSteps 步：正在分析当前画面")
                val (jpeg, width, height) = captureJpegAndSize()
                if (stopped()) return 0

                val payload = JSONObject()
                    .put("prompt", prompt)
                    .put("step", step)
                    .put("maxSteps", maxSteps)
                    .put("width", width)
                    .put("height", height)
                    .put("history", JSONArray(history))
                if (configId.isNotEmpty()) payload.put("configId", configId)

                val rawReply = bridge.aiStep(payload.toString(), jpeg)
                if (stopped()) return 0
                check(rawReply.isNotEmpty()) { "服务端未返回 AI 决策" }
                val decision = JSONObject(rawReply)
                val err = decision.optString("error").trim()
                if (err.isNotEmpty()) {
                    report("AI 视觉操作失败 · $err")
                    return 0
                }
                val act = decision.optString("action").trim().lowercase()
                val reason = decision.optString("reason").trim()
                val suffix = if (reason.isNotEmpty()) "（$reason）" else ""

                when (act) {
                    "done" -> {
                        report("AI 第 $step/$maxSteps 步：目标已完成$suffix")
                        return 1
                    }
                    "fail" -> {
                        report("AI 第 $step/$maxSteps 步：无法完成$suffix")
                        return 0
                    }
                    "click" -> {
                        val x = decision.optInt("x")
                        val y = decision.optInt("y")
                        val desc = "点击 ($x, $y)$suffix"
                        report("AI 第 $step/$maxSteps 步：$desc")
                        check(controller.callbacks.click?.call(x, y, null)?.toInt() == 1) { "点击执行失败" }
                        history.add("第${step}步：$desc")
                    }
                    "swipe" -> {
                        val x = decision.optInt("x")
                        val y = decision.optInt("y")
                        val endX = decision.optInt("endX")
                        val endY = decision.optInt("endY")
                        val duration = decision.optInt("durationMs", 300).coerceIn(100, 5000)
                        val desc = "滑动 ($x,$y)->($endX,$endY)$suffix"
                        report("AI 第 $step/$maxSteps 步：$desc")
                        check(controller.callbacks.swipe?.call(x, y, endX, endY, duration, null)?.toInt() == 1) { "滑动执行失败" }
                        history.add("第${step}步：$desc")
                    }
                    "input" -> {
                        val x = decision.optInt("x")
                        val y = decision.optInt("y")
                        val text = decision.optString("text")
                        val desc = "输入「${text.take(20)}」$suffix"
                        report("AI 第 $step/$maxSteps 步：$desc")
                        if (x > 0 || y > 0) {
                            controller.callbacks.click?.call(x, y, null)
                            sleepInterruptible(300)
                        }
                        check(controller.callbacks.inputText?.call(text, null)?.toInt() == 1) { "输入文本失败" }
                        history.add("第${step}步：$desc")
                    }
                    "back" -> {
                        val desc = "按返回键$suffix"
                        report("AI 第 $step/$maxSteps 步：$desc")
                        check(controller.callbacks.clickKey?.call(4, null)?.toInt() == 1) { "返回键执行失败" }
                        history.add("第${step}步：$desc")
                    }
                    "wait" -> {
                        val duration = decision.optInt("durationMs", 1000).coerceIn(100, 5000)
                        val desc = "等待 ${duration}ms$suffix"
                        report("AI 第 $step/$maxSteps 步：$desc")
                        sleepInterruptible(duration.toLong())
                        history.add("第${step}步：$desc")
                    }
                    else -> {
                        report("AI 第 $step/$maxSteps 步：未知动作 $act")
                        return 0
                    }
                }
                sleepInterruptible(650)
            }
            if (!stopped()) report("AI 视觉操作已达最大步数（$maxSteps 步）仍未完成")
        } catch (error: Exception) {
            if (!stopped()) report("AI 视觉操作失败 · ${error.message ?: error.javaClass.simpleName}")
        }
        return 0
    }
}
