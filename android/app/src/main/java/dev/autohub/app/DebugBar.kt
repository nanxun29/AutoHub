package dev.autohub.app

import android.content.Context
import org.json.JSONObject
import java.util.UUID
import android.graphics.PixelFormat
import android.os.Handler
import android.os.Looper
import android.provider.Settings
import android.view.Gravity
import android.view.WindowManager
import android.widget.Button
import android.widget.LinearLayout
import android.widget.TextView
import kotlinx.coroutines.flow.MutableStateFlow

internal class StepGate {
    private enum class Mode { RUN, PAUSE, HELD, STEP }
    private var mode = Mode.RUN
    @Synchronized fun pause() { if (mode == Mode.RUN) mode = Mode.PAUSE }
    @Synchronized fun resume() { mode = Mode.RUN }
    @Synchronized fun step() { if (mode == Mode.HELD) mode = Mode.STEP }
    @Synchronized fun hold(): Boolean {
        when (mode) {
            Mode.RUN -> return false
            Mode.STEP -> { mode = Mode.PAUSE; return false }
            Mode.PAUSE -> mode = Mode.HELD
            Mode.HELD -> Unit
        }
        return true
    }
}

class DebugBar(private val context: Context, private val send: (JSONObject) -> Unit, private val stop: () -> Unit) {
    private val main = Handler(Looper.getMainLooper())
    private val wm = context.getSystemService(WindowManager::class.java)
    private val gate = StepGate()
    val enabled = MutableStateFlow(false)
    private var panel: LinearLayout? = null
    private var label: TextView? = null
    @Volatile private var active = false
    @Volatile private var last = ""

    fun enable(value: Boolean) { enabled.value = value }
    private var run = ""
    private var token = ""
    private var paused = false
    private var target = ""
    private var current = ""
    private var breaks = emptySet<String>()
    private var polling = false
    private var skipBatch = false

    @Synchronized fun replay() {
        if (active && token.isNotEmpty()) send(JSONObject().put("kind", "debugState").put("debug",
            JSONObject().put("run", run).put("token", token).put("stage", current).put("paused", paused)))
    }

    @Synchronized fun command(message: JSONObject) {
        if (!active || run != message.optString("run") || token.isEmpty() || token != message.optString("token")) return
        applyControl(message.optString("action"), message.optString("target"))
    }

    @Synchronized private fun applyControl(action: String, node: String = "") {
        if (!active) return
        when (action) {
            "pause" -> gate.pause()
            "remaining" -> {
                if (!paused || !current.contains(" · 批量 ")) return
                skipBatch = true
                gate.resume()
            }
            "step" -> if (paused) gate.step() else return
            "resume", "until" -> if (paused) gate.resume() else return
            else -> return
        }
        target = if (action == "until") node else ""
        token = ""
        last = ""
    }

    @Synchronized fun start(id: String, debug: Boolean, breakpoints: JSONObject?) {
        val overlay = enabled.value && Settings.canDrawOverlays(context)
        if (!debug && !overlay) return
        run = id
        breaks = buildSet {
            breakpoints?.keys()?.forEach { key ->
                val phases = breakpoints.getJSONArray(key)
                for (i in 0 until phases.length()) add(phases.getString(i) + " · " + key)
            }
        }
        if (debug) gate.pause()
        active = true
        if (!overlay) return
        main.post {
            if (!active) return@post
            val root = LinearLayout(context).apply {
                orientation = LinearLayout.VERTICAL
                setBackgroundColor(0xee17352b.toInt())
                setPadding(12, 6, 12, 6)
            }
            label = TextView(context).apply {
                setTextColor(android.graphics.Color.WHITE)
                text = "准备调试"
                root.addView(this)
            }
            val controls = LinearLayout(context)
            fun control(name: String, action: () -> Unit) {
                controls.addView(Button(context).apply {
                    text = name
                    minWidth = 0
                    minimumWidth = 0
                    setOnClickListener { action() }
                })
            }
            control("暂停") { applyControl("pause") }
            control("继续") { applyControl("resume") }
            control("单步") { applyControl("step") }
            control("停止", stop)
            root.addView(controls)
            val params = WindowManager.LayoutParams(-2, -2, WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
                WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE, PixelFormat.TRANSLUCENT)
            params.gravity = Gravity.TOP or Gravity.CENTER_HORIZONTAL
            runCatching { wm.addView(root, params); panel = root }.onFailure {
                active = false
                gate.resume()
                stop()
            }
        }
    }
    @Synchronized fun hold(stage: String): Boolean {
        if (!active) return false
        if (stage == "batch-end") {
            if (skipBatch) gate.pause()
            skipBatch = false
            polling = false
            return false
        }
        if (skipBatch && stage.contains(" · 批量 ")) return false
        if (!polling && (stage.startsWith("重试识别 · ") || stage.substringBeforeLast(" · 批量 ") in breaks || (target.isNotEmpty() && stage.substringAfter(" · ") == target))) {
            gate.pause()
            target = ""
        }
        val held = gate.hold()
        polling = held
        val state = (if (held) "已暂停" else "运行中") + " · " + stage
        if (last != state) {
            last = state
            if (token.isEmpty() || paused != held) token = UUID.randomUUID().toString()
            paused = held
            current = stage
            replay()
            main.post { label?.text = state }
        }
        return held
    }
    @Synchronized fun finish() {
        if (active) send(JSONObject().put("kind", "debugState"))
        active = false
        token = ""
        paused = false
        polling = false
        skipBatch = false
        breaks = emptySet()
        target = ""
        gate.resume()
        last = ""
        main.post {
            panel?.let { runCatching { wm.removeView(it) } }
            panel = null
            label = null
        }
    }
}
