package dev.autohub.app

import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.Locale

internal const val NODE_LABELS_PREFIX = "AutoHub-Node-Labels/1\n"

internal fun isInternalNode(id: String): Boolean = id.startsWith("__autohub_")

internal fun filterDiagnosticCandidates(
    candidates: List<String>,
    listenerIds: Set<String>,
    loopHeads: Set<String>,
): List<String> = candidates.filter { !isInternalNode(it) && it !in listenerIds && it !in loopHeads }

internal data class LaunchStep(
    val recognition: String, val action: String, val custom: String = "", val next: List<String> = emptyList(),
    val hasErrorBranch: Boolean = false, val enabled: Boolean = true,
)

// Maa takes a screenshot even for DirectHit. Only deterministic non-visual
// steps leading to a launch may consume a frame in the desktop orientation.
internal fun hasLaunchPrefix(entry: String, lookup: (String) -> LaunchStep?): Boolean {
    val seen = mutableSetOf<String>()
    var id = entry
    while (seen.add(id)) {
        val step = lookup(id) ?: return false
        if (!step.enabled || step.recognition !in listOf("", "DirectHit")) return false
        when (step.action) {
            "StartApp" -> return true
            "Custom" -> when (step.custom) {
                "AutoHubRestoreAppV1" -> return true
                "AutoHubSleep", "AutoHubWakeUp", SET_VAR_ACTION -> Unit
                else -> return false
            }
            "", "DoNothing", "StopApp" -> Unit
            else -> return false
        }
        if (step.hasErrorBranch) return false
        id = step.next.singleOrNull() ?: return false
    }
    return false
}

internal class PipelineDiagnostics(private val report: (String) -> Unit) {
    private val nodes = mutableMapOf<String, JSONObject>()
    private val labels = mutableMapOf<String, String>()
    private val loopStages = mutableMapOf<String, Pair<String, String>>()
    private val loopHeads = mutableSetOf<String>()
    private val listenerIds = mutableSetOf<String>()
    private val rounds = mutableMapOf<String, Int>()
    private var wait = ""
    private var hit = false
    private var branch = false
    private var hasAction = false
    private var last = ""
    private var lastDispatchedNode = ""

    fun inspect(root: File, comment: String): Boolean {
        var needsOCR = false
        File(root, "pipeline").walkTopDown().filter { it.isFile && it.extension == "json" }.forEach { file ->
            // Diagnostics are optional for third-party Pipeline files. Maa still loads the original file.
            val pipeline = runCatching { JSONObject(file.readText()) }.getOrNull() ?: return@forEach
            needsOCR = needsOCR || usesOCR(pipeline)
            // Match Go's UTF-8 string ordering independently of JSONObject iteration order.
            val names = pipeline.keys().asSequence().sortedWith { left, right -> compareNodeIds(left, right) }.toList()
            names.forEach { name -> pipeline.optJSONObject(name)?.let { nodes[name] = it } }
            names.forEach { name ->
                val head = pipeline.optJSONObject(name) ?: return@forEach
                val attach = head.optJSONObject("attach")
                if (attach?.optJSONObject("autohubPolicy")?.optString("mode") == "listener") {
                    listenerIds.add(name)
                }
                val loop = attach?.optJSONObject("autohubLoop") ?: return@forEach
                loopHeads.add(name)
                val mode = loop.optString("mode")
                references(head.opt("next")).forEach { helper ->
                    val role = helper.substringAfterLast('_')
                    val status = when (role) {
                        "round" -> "round"
                        "condition" -> if (mode == "screen") "列表区域连续两轮无明显变化" else "满足退出条件"
                        "limit" -> if (mode == "count") "完成固定轮次" else "达到次数上限"
                        else -> return@forEach
                    }
                    loopStages[helper] = name to status
                }
            }
            if (file.relativeTo(root).invariantSeparatorsPath == "pipeline/workflow.json" && comment.startsWith(NODE_LABELS_PREFIX)) {
                val authored = comment.removePrefix(NODE_LABELS_PREFIX).split('\n')
                if (authored.size == names.size) names.zip(authored).forEach { (name, label) ->
                    if (label.isNotBlank()) labels[name] = label
                }
            }
        }
        return needsOCR
    }

    fun startsWithLaunch(entry: String) = hasLaunchPrefix(entry) { id ->
        val node = nodes[id] ?: return@hasLaunchPrefix null
        val custom = node.optJSONObject("action")?.optJSONObject("param")?.optString("custom_action")
            ?: node.optString("custom_action")
        LaunchStep(type(node, "recognition"), type(node, "action"), custom,
            references(node.opt("next")), references(node.opt("on_error")).isNotEmpty(),
            node.optBoolean("enabled", true) && node.optJSONObject("attach")?.has("autohubPolicy") != true)
    }

    private fun compareNodeIds(left: String, right: String): Int {
        val a = left.codePoints().iterator()
        val b = right.codePoints().iterator()
        while (a.hasNext() && b.hasNext()) {
            val difference = a.nextInt().compareTo(b.nextInt())
            if (difference != 0) return difference
        }
        return a.hasNext().compareTo(b.hasNext())
    }

    @Synchronized
    fun stage(message: String) {
        if (last == message) return
        last = message
        report(message.take(900))
    }

    @Synchronized
    fun failure(reason: String): String = if (last.isEmpty() || reason == last) reason else "$last · $reason"

    private val started = mutableMapOf<String, Long>()
    private fun finishTiming(id: String, result: String) {
        val start = started.remove(id) ?: return
        val elapsed = (System.nanoTime() - start).coerceAtLeast(0L) / 1_000_000
        report("节点耗时 · $id · $elapsed ms · $result")
    }

    @Synchronized
    fun native(event: String, json: String, controllerError: () -> String?) {
        val details = runCatching { JSONObject(json) }.getOrNull() ?: return
        val id = details.optString("name").takeIf(String::isNotBlank) ?: return
        val name = display(id)
        when (event) {
            "Node.PipelineNode.Starting" -> {
                wait = ""; hit = false
                if (isInternal(id) || id in loopHeads) return
                val owner = nodes[id]
                val candidates = if (!hasAction && !branch) listOf(id) else references(owner?.opt(if (branch) "on_error" else "next"))
                awaiting(name, candidates)
            }
            "Node.NextList.Starting" -> {
                if (isInternal(id) || id in loopHeads) return
                val candidates = references(details.opt("list"))
                awaiting(name, candidates)
            }
            "Node.NextList.Succeeded" -> hit = true
            "Node.Recognition.Starting" -> {
                if (!isInternal(id) && id !in loopHeads && id !in loopStages) started[id] = System.nanoTime()
            }
            "Node.Action.Starting" -> {
                hasAction = true
                if (id in loopStages || isInternal(id) || id in loopHeads) return
                if (id !in started) started[id] = System.nanoTime()
                val recoType = type(nodes[id], "recognition")
                if (lastDispatchedNode.isNotEmpty() && lastDispatchedNode != name &&
                    recoType.isNotEmpty() && !recoType.equals("DirectHit", true)) {
                    stage("节点「$lastDispatchedNode」· 操作已确认生效 · effective（后续命中「$name」）")
                    lastDispatchedNode = ""
                }
                if (id in listenerIds) {
                    if (isDoNothing(id)) stage("全局监听命中「$name」")
                    else stage("全局监听命中「$name」· 正在${action(id)}")
                } else {
                    if (isDoNothing(id)) stage("识别命中「$name」")
                    else stage("节点「$name」· 正在${action(id)}")
                }
            }
            "Node.Action.Succeeded" -> {
                finishTiming(id, "成功")
                branch = false
                val loop = loopStages[id]
                if (loop != null) {
                    val (head, status) = loop
                    val count = rounds[head] ?: 0
                    if (status == "round") {
                        rounds[head] = count + 1
                        stage("循环「${display(head)}」· 第 ${count + 1} 轮")
                    } else stage("循环「${display(head)}」· $status（$count 轮）")
                } else if (!isInternal(id) && id !in loopHeads && !isDoNothing(id)) {
                    val prefix = if (id in listenerIds) "全局监听" else "节点"
                    val isInteractive = type(nodes[id], "action").lowercase(Locale.ROOT) in
                        setOf("click", "longpress", "swipe", "multiswipe", "startapp")
                    val status = if (isInteractive) {
                        lastDispatchedNode = name
                        "已下发，效果未验证 · dispatched"
                    } else {
                        "成功"
                    }
                    stage("$prefix「$name」· ${action(id)}$status")
                }
            }
            "Node.Action.Failed" -> {
                finishTiming(id, "失败")
                branch = true
                lastDispatchedNode = ""
                val detail = controllerError()?.let { " · $it" }.orEmpty()
                val prefix = if (id in listenerIds) "全局监听" else "节点"
                stage("$prefix「$name」· ${action(id)}失败$detail")
            }
            "Node.PipelineNode.Failed" -> {
                if (!hit) {
                    lastDispatchedNode = ""
                    if (!isInternal(id) && id !in loopHeads) {
                        val spent = if (wait.isEmpty()) name else wait
                        val hint = if (type(nodes[id],"recognition") == "DirectHit") " · 直接命中不校验页面，请检查后继条件和截图尺寸" else ""
                        stage("识别超时或未命中「$spent」$hint")
                    }
                    branch = true
                }
            }
        }
    }

    private fun isInternal(id: String) = isInternalNode(id)

    private fun isDoNothing(id: String) = type(nodes[id], "action").let { it.isBlank() || it.equals("DoNothing", true) }

    private fun awaiting(owner: String, candidates: List<String>) {
        val visible = filterDiagnosticCandidates(candidates, listenerIds, loopHeads)
        if (visible.isEmpty()) return
        val destination = visible.take(6).joinToString("、") { id ->
            val recognition = type(nodes[id], "recognition")
            val label = display(id)
            if (recognition == "OCR") "$label（OCR）" else label
        }
        if (wait == destination) return
        wait = destination
        val phase = if (branch) "进入异常分支，等待识别" else "等待识别"
        stage("节点「$owner」· $phase「$destination」")
    }

    private fun display(id: String) = (labels[id] ?: id).take(128)

    private fun action(id: String): String {
        val value = type(nodes[id], "action").ifBlank { "DoNothing" }
        return actions[value.lowercase(Locale.ROOT)] ?: "执行 $value"
    }

    private fun type(node: JSONObject?, key: String): String = when (val value = node?.opt(key)) {
        is JSONObject -> value.optString("type")
        is String -> value
        else -> ""
    }

    private fun references(value: Any?): List<String> = when (value) {
        is JSONArray -> (0 until value.length()).flatMap { references(value.opt(it)) }
        is JSONObject -> listOf(value.optString("name")).filter(String::isNotBlank)
        is String -> listOf(value).filter(String::isNotBlank)
        else -> emptyList()
    }

    private fun usesOCR(value: Any?): Boolean = when (value) {
        is JSONObject -> type(value, "recognition") == "OCR" || value.keys().asSequence().any { usesOCR(value.opt(it)) }
        is JSONArray -> (0 until value.length()).any { usesOCR(value.opt(it)) }
        else -> false
    }

    private companion object {
        val actions = mapOf(
            "startapp" to "打开应用", "stopapp" to "关闭应用", "click" to "点击", "longpress" to "长按",
            "swipe" to "滑动", "multiswipe" to "多段滑动", "clickkey" to "按键",
            "inputtext" to "输入文本", "stoptask" to "停止任务", "donothing" to "空操作",
        )
    }
}
