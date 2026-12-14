package dev.autohub.app

import java.io.File
import org.json.JSONObject

// Only the temporary copy of the installed workflow is changed.
internal fun isolateNode(root: File, selected: String): List<String> {
    val file = File(root, "pipeline/workflow.json")
    check(file.isFile) { "单节点调试需要 AutoHub 工作流" }
    val pipeline = JSONObject(file.readText())
    val ordered = linkedSetOf<String>()
    val visiting = mutableSetOf<String>()
    fun visit(id: String) {
        if (id in ordered) return
        check(visiting.size < 100 && visiting.add(id)) { "识别依赖循环或超过 100 层" }
        val step = checkNotNull(pipeline.optJSONObject(id)) { "已安装版本找不到节点 $id" }
        val attach = step.optJSONObject("attach")
        check(attach?.has("autohubLoop") != true) { "循环控制节点需使用流程调试" }
        val coordinates = attach?.optJSONObject("autohubCoordinates")
        val roi = step.opt("roi")
        if (roi is String && roi.isNotBlank() && roi != id) visit(roi)
        coordinates?.keys()?.asSequence()?.toList()?.forEach { key ->
            if (id != selected && key != "roi") {
                coordinates.remove(key)
            } else {
                val source = coordinates.getJSONObject(key).optString("anchor")
                if (source.isNotBlank() && source != id) visit(source)
            }
        }
        step.remove("on_error")
        step.remove("next")
        if (id != selected) {
            step.put("action", "DoNothing")
            for (key in listOf("custom_action", "custom_action_param", "target", "begin", "end", "swipes", "repeat", "pre_delay", "post_delay")) {
                step.remove(key)
            }
        }
        visiting.remove(id)
        ordered.add(id)
    }
    visit(selected)
    // Each dependency is a separate recognition-only task. Keep the same
    // controller and adaptive anchor cache, and never replay a successful action.
    file.writeText(pipeline.toString())
    return ordered.toList()
}
