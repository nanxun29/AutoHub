package dev.autohub.app

internal data class WidgetTarget(val identity: Map<String, String>, val box: CoordinateBox)

internal fun selectTarget(items: List<WidgetTarget>, strategy: String, index: Int): WidgetTarget? =
    when (strategy) {
        "first", "exists", "all" -> items.firstOrNull()
        "last" -> items.lastOrNull()
        "index" -> items.getOrNull(index - 1)
        "", "unique" -> items.singleOrNull()
        else -> error("未知匹配策略")
    }

internal class WidgetBatch(
    private val id: String,
    private val initial: List<WidgetTarget>,
    private val mode: String,
    private val limit: Int,
    private val interval: Int,
    private val timeout: Int,
    private val read: () -> List<WidgetTarget>
) {
    fun execute(stopped: () -> Boolean, pause: (String) -> Unit, act: (CoordinateBox) -> Unit) {
        require(mode in listOf("static", "locked", "dynamic"))
        require(limit in 1..1000 && interval in 0..60000 && timeout in 1..600000)
        if (mode == "locked") check(initial.distinctBy { it.identity }.size == initial.size) {
            "初始目标属性相同，无法锁定身份"
        }
        var deadline = System.nanoTime() + timeout * 1_000_000L
        fun available() {
            check(!stopped()) { "已停止批量操作" }
            check(System.nanoTime() < deadline) { "批量执行超时" }
        }
        fun checkpoint(phase: String, index: Int) {
            val before = System.nanoTime()
            pause("$phase · $id · 批量 $index")
            deadline += System.nanoTime() - before
            available()
        }
        var count = 0
        while (true) {
            available()
            if (mode != "dynamic" && count >= initial.size) return
            if (count > 0) {
                var wait = interval
                while (wait > 0) {
                    available()
                    val part = minOf(100, wait)
                    Thread.sleep(part.toLong())
                    wait -= part
                }
            }
            val target = when {
                count == 0 || mode == "static" -> initial[count]
                mode == "dynamic" -> read().firstOrNull() ?: return
                else -> read().singleOrNull { it.identity == initial[count].identity }
                    ?: error("目标丢失或无法唯一定位")
            }
            check(count < limit) { "批量执行达到次数上限" }
            available()
            checkpoint("动作前", count + 1)
            act(target.box)
            count++
            checkpoint("动作后", count)
        }
    }
}
