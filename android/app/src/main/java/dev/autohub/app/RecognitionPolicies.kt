package dev.autohub.app

import com.sun.jna.Pointer
import com.sun.jna.ptr.ByteByReference
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

internal const val POLICY_MARKER = "autohub-policy-v1.json"
private const val RECOGNIZER = "AutoHubPolicyV1"

// One instance per task and node. Only ordinary steps restart their attempt window.
internal class ProbeWindow(
    private val listener: Boolean, private val attempts: Int, private val interval: Long,
    private val timeout: Long, private val maxHits: Int, private val cooldown: Long,
    private val backoffMax: Long = 0
) {
    private var start: Long? = null
    private var last: Long? = null
    private var hit: Long? = null
    private var count = 0
    private var hits = 0
    private var waitMs = interval

    fun exhausted(now: Long) = (attempts > 0 && count >= attempts) ||
        (timeout > 0 && now - (start ?: now) >= timeout) ||
        (maxHits > 0 && hits >= maxHits) || (hit?.let { now - it < cooldown } == true)

    fun begin(now: Long): Boolean {
        if (exhausted(now) || last?.let { now - it < waitMs } == true) return false
        if (start == null) start = now
        if (last != null && backoffMax > 0) waitMs = (waitMs * 2).coerceAtMost(backoffMax)
        last = now
        count++
        return true
    }

    fun finish(now: Long, matched: Boolean) {
        if (matched || !listener) waitMs = interval
        if (matched) {
            hits++
            hit = now
        }
        if (!listener) {
            start = null
            last = null
            count = 0
        }
    }
}

internal fun policyTarget(link: String, gates: Map<String, String>): String {
    val target = link.removePrefix("[JumpBack]")
    val gate = gates[target] ?: return link
    return if (target == link) gate else "[JumpBack]$gate"
}

private fun JSONObject.links(key: String): List<String> = when (val v = opt(key)) {
    is JSONArray -> List(v.length()) { v.getString(it) }
    is String -> listOf(v)
    else -> emptyList()
}

internal class ResultCase(private val op: String, private val rawValue: String, private val resolve: (String) -> String = { it }) {
    fun matches(text: String): Boolean {
        val value = resolve(rawValue)
        return when (op) {
            "eq" -> text == value
            "ne" -> text != value
            "contains" -> text.contains(value)
            "regex" -> runCatching { Regex(value).containsMatchIn(text) }.getOrDefault(false)
            else -> {
                val number = decimal.find(text)?.value?.replace(",", "")?.toBigDecimalOrNull()
                val threshold = value.toBigDecimalOrNull()
                if (number == null || threshold == null) false else when (op) {
                    "gt" -> number > threshold
                    "ge" -> number >= threshold
                    "lt" -> number < threshold
                    "le" -> number <= threshold
                    else -> false
                }
            }
        }
    }

    companion object {
        private val decimal = Regex("""[+-]?(?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?""")
    }
}

internal class RecognitionPolicies(
    private val maa: Maa,
    private val report: (String) -> Unit,
    private val variables: WorkflowVariables = WorkflowVariables(),
) {
    private val listenerIds = mutableSetOf<String>()
    var pendingLaunch: () -> Boolean = { false }
    @Volatile var verificationFailure: String? = null
        private set
    private val checks = mutableMapOf<String, String>()
    private val windows = mutableMapOf<String, ProbeWindow>()
    private val probes = mutableMapOf<String, String>()
    private val misses = mutableMapOf<String, String>()

    private val conditions = mutableMapOf<String, List<String>>()
    private val comparisons = mutableMapOf<String, List<ResultCase>>()
    private val routes = mutableMapOf<String, Pair<String, Int>>()
    private val choices = mutableMapOf<String, Int>()

    private val recognition = CustomRecognition { context, _, node, _, _, image, _, _, box, detail ->
        val name = node.getString(0, "UTF-8")
        // Dispatch the previously selected case without running OCR again.
        routes[name]?.let { (owner, index) ->
            if (choices[owner] != index) return@CustomRecognition 0
            maa.MaaStringBufferSet(detail, "{}")
            return@CustomRecognition maa.MaaRectSet(box, 0, 0, 1, 1)
        }
        if (name in listenerIds && pendingLaunch()) return@CustomRecognition 0
        val id = misses[name] ?: name
        val now = android.os.SystemClock.elapsedRealtime()
        val window = windows.getValue(id)
        if (name != id) {
            if (!window.exhausted(now)) 0 else {
                if (id in checks) {
                    val reason = "verification_failed · 节点「$id」操作后验证超时或未命中"
                    if (checks[id] == "stop") verificationFailure = reason
                    report(reason)
                }
                window.finish(now, false)
                maa.MaaStringBufferSet(detail, "{}")
                maa.MaaRectSet(box, 0, 0, 1, 1)
            }
        } else if (!window.begin(now)) 0 else {
            fun matches(probe: String): Boolean {
                val result = maa.MaaContextRunRecognition(context, probe, "{}", image)
                val hit = ByteByReference()
                if (result == 0L || maa.MaaTaskerGetRecognitionDetail(
                        maa.MaaContextGetTasker(context), result, null, null, hit, box, detail, null, null
                    ).toInt() == 0) {
                    report("节点「$id」识别失败")
                    return false
                }
                return hit.value.toInt() != 0
            }
            val tests = conditions[id]
            val rules = comparisons[id]
            val selected = when {
                tests != null -> tests.indexOfFirst { matches(it) }
                !matches(probes.getValue(id)) -> -1
                rules == null -> 0
                else -> {
                    val text = runCatching {
                        val json = maa.MaaStringBufferGet(detail)!!.getString(0, "UTF-8")
                        JSONObject(json).getJSONObject("best").getString("text")
                    }.getOrNull()
                    if (text == null) -1 else rules.indexOfFirst { it.matches(text) }
                }
            }
            if (selected < 0) 0 else {
                if (tests != null || rules != null) {
                    choices[id] = selected
                    report("节点「$id」命中 Case ${selected + 1}")
                }
                if (id in checks) report("verified · 节点「$id」操作后验证通过")
                window.finish(android.os.SystemClock.elapsedRealtime(), true)
                1
            }
        }
    }

    // Only rewrite the unpacked execution copy. A gate owns retries, so waiting never
    // blocks the callback thread and the engine can still interrupt or stop a task.
    fun prepare(root: File, entry: String, resource: Pointer): String {
        if (!File(root, POLICY_MARKER).isFile) return entry
        val file = File(root, "pipeline/workflow.json")
        val graph = JSONObject(file.readText())
        val ids = graph.keys().asSequence().toList()
        val policies = ids.mapNotNull { id ->
            graph.getJSONObject(id).optJSONObject("attach")?.optJSONObject("autohubPolicy")?.let { id to it }
        }.toMap()
        val listeners = policies.filterValues { it.getString("mode") == "listener" }.keys.sorted()
        listenerIds.addAll(listeners)
        check(policies.isNotEmpty() && entry !in listeners)
        val handlers = mutableSetOf<String>()
        val pending = ArrayDeque(listeners)
        while (pending.isNotEmpty()) {
            val id = pending.removeFirst()
            if (!handlers.add(id)) continue
            val step = graph.optJSONObject(id) ?: continue
            pending.addAll((step.links("next") + step.links("on_error")).map { it.removePrefix("[JumpBack]") })
            policies[id]?.optJSONArray("cases")?.let { cases ->
                repeat(cases.length()) { pending.add(cases.getJSONObject(it).getString("target")) }
            }
            policies[id]?.optString("onMiss")?.takeIf { it.isNotEmpty() }?.let { pending.add(it) }
        }
        var index = 0
        fun add(step: JSONObject): String {
            var name: String
            do { name = "__autohub_policy_${index++}" } while (graph.has(name))
            graph.put(name, step)
            return name
        }
        fun helper() = JSONObject().put("recognition", "DirectHit").put("action", "DoNothing")
            .put("pre_delay", 0).put("post_delay", 0)
        fun custom(step: JSONObject) = step.put("recognition", "Custom").put("custom_recognition", RECOGNIZER)
        val gates = mutableMapOf<String, String>()
        val owners = mutableMapOf<String, String>()
        for ((id, p) in policies) {
            if (p.optBoolean("verify")) checks[id] = p.getString("miss")
            val listener = id in listeners
            windows[id] = ProbeWindow(listener, p.optInt("attempts"), p.optLong("intervalMs"),
                p.optLong("timeoutMs"), p.optInt("maxHits"), p.optLong("cooldownMs"), p.optLong("backoffMaxMs"))
            val probe = graph.getJSONObject(id)
            val outer = custom(JSONObject())
            for (key in listOf("action", "custom_action", "custom_action_param", "target", "begin", "end",
                    "swipes", "duration", "package", "key", "input_text", "next", "on_error", "timeout", "post_delay")) {
                if (probe.has(key)) outer.put(key, probe.remove(key))
            }
            val coords = probe.getJSONObject("attach").optJSONObject("autohubCoordinates")
            probe.remove("attach")
            if (coords != null) {
                val roi = coords.remove("roi")
                if (roi != null) probe.put("attach", JSONObject().put("autohubCoordinates", JSONObject().put("roi", roi)))
                if (coords.length() > 0) outer.put("attach", JSONObject().put("autohubCoordinates", coords))
            }
            probes[id] = add(probe.put("action", "DoNothing"))
            graph.put(id, outer)
            if (listener) continue
            p.optJSONArray("cases")?.let { array ->
                val cases = List(array.length()) { array.getJSONObject(it) }
                if (p.getString("mode") == "conditions") {
                    conditions[id] = cases.map { add(it.getJSONObject("probe").put("action", "DoNothing")) }
                } else {
                    comparisons[id] = cases.map { ResultCase(it.getString("op"), it.getString("value")) { raw -> variables.resolve(raw) } }
                }
                val exits = cases.mapIndexed { index, case ->
                    val exit = add(custom(helper()).put("next", JSONArray().put(case.getString("target"))))
                    routes[exit] = id to index
                    owners[exit] = id
                    exit
                }
                outer.put("next", JSONArray(exits)).put("pre_delay", 0).put("post_delay", 0)
            }
            val miss = custom(helper())
            when (p.getString("miss")) {
                "skip" -> for (key in listOf("next", "timeout", "on_error")) outer.opt(key)?.let { miss.put(key, it) }
                "branch" -> miss.put("next", JSONArray().put(p.getString("onMiss")))
                "stop" -> miss.put("action", "StopTask")
                else -> error("未知未命中策略")
            }
            val fallback = add(miss)
            misses[fallback] = id
            owners[fallback] = id
            val gate = helper().put("timeout", -1).put("rate_limit", p.optInt("intervalMs").coerceIn(50, 250))
            gates[id] = add(gate)
            owners[gates.getValue(id)] = id
            gate.put("next", JSONArray().put(id).put(fallback))
        }
        val start = gates[entry] ?: add(helper().put("next", JSONArray().put(entry)))
        val gateIds = gates.values.toSet()
        val prefix = listeners.map { "[JumpBack]$it" }
        for (id in (ids + owners.keys + start).distinct()) {
            val step = graph.getJSONObject(id)
            for (key in listOf("next", "on_error")) {
                var links = step.links(key)
                if (links.isEmpty()) continue
                if (id !in gateIds) links = links.map { policyTarget(it, gates) }
                // A leading gate scans the listeners itself before probing.
                if (key == "next" && links.first() !in gateIds && links.first() !in routes && (owners[id] ?: id) !in handlers) {
                    links = prefix + links
                }
                step.put(key, JSONArray(links))
            }
        }
        check(maa.MaaResourceRegisterCustomRecognition(resource, RECOGNIZER, recognition, null).toInt() != 0)
        file.writeText(graph.toString())
        return start
    }
}
