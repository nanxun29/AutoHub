package dev.autohub.app

internal const val RESTORE_APP_MARKER = "autohub-restore-app-v1.json"

private val focusedComponent = Regex("""\bu\d+\s+([a-zA-Z][\w.]*)/""")

internal fun focusedPackage(dump: String): String? {
    val focus = dump.lineSequence().map { it.trim() }.firstOrNull { it.startsWith("mCurrentFocus=") }
        ?: return null
    return focusedComponent.find(focus)?.groupValues?.get(1)
}

internal fun recoverForeground(
    target: String,
    focused: () -> String?,
    launch: () -> Unit,
    stopped: () -> Boolean,
    waitForFrame: () -> Unit,
) {
    check(!stopped()) { "任务已停止" }
    if (focused() == target) return
    check(!stopped()) { "任务已停止" }
    launch()
    repeat(5) {
        check(!stopped()) { "任务已停止" }
        waitForFrame()
        check(!stopped()) { "任务已停止" }
        if (focused() == target) return
    }
    error("无法确认 $target 已恢复到前台")
}

internal fun awaitForeground(
    name: String, timeout: Int, interval: Int, retries: Int, skip: Boolean,
    focused: () -> String?, launch: () -> Unit, stopped: () -> Boolean,
    now: () -> Long, sleep: (Long) -> Unit,
) {
    check(!stopped()) { "任务已停止" }
    if (skip && focused() == name) return
    var last: String? = null
    repeat(retries + 1) {
        check(!stopped()) { "任务已停止" }
        launch()
        val deadline = now() + timeout
        do {
            check(!stopped()) { "任务已停止" }
            last = focused()
            if (last == name) return
            val left = deadline - now()
            if (left <= 0) break
            sleep(minOf(interval.toLong(), left))
        } while (true)
    }
    error("前台验证超时，目标 $name，实际 ${last ?: "未知"}")
}

// Require a visible RGB delta in at least 2% of samples to ignore small animations.
internal fun screenChanged(before: IntArray, after: IntArray): Boolean {
    require(before.size == after.size && before.isNotEmpty())
    val changed = before.indices.count { i ->
        (0..16 step 8).any { shift ->
            kotlin.math.abs(((before[i] shr shift) and 255) - ((after[i] shr shift) and 255)) >= 32
        }
    }
    return changed * 100 >= before.size * 2
}
