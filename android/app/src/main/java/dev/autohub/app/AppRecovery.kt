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
