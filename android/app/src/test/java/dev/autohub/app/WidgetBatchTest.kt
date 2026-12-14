package dev.autohub.app

import org.junit.Test

class WidgetBatchTest {
    private val first = WidgetTarget(mapOf("text" to "签到"), CoordinateBox(0, 0, 80, 40))
    private val second = WidgetTarget(mapOf("text" to "分享"), CoordinateBox(0, 60, 80, 40))
    private val items = listOf(first, second)

    @Test fun matchingAndStaticBatch() {
        check(selectTarget(items, "unique", 0) == null)
        check(selectTarget(items, "first", 0) == first)
        check(selectTarget(items, "index", 2) == second)
        check(selectTarget(items, "last", 0) == second)
        check(selectTarget(items, "exists", 0) != null)
        val actions = mutableListOf<CoordinateBox>()
        val stages = mutableListOf<String>()
        WidgetBatch("a", items, "static", 2, 0, 1000) { error("must not requery") }
            .execute({ false }, { stages.add(it) }, { actions.add(it) })
        check(actions == items.map { it.box } && stages.size == 4)
    }

    @Test fun lockedRelocatesAndDynamicStops() {
        val actions = mutableListOf<CoordinateBox>()
        WidgetBatch("a", items, "locked", 2, 0, 1000) { listOf(second.copy(box = first.box)) }
            .execute({ false }, {}, { actions.add(it) })
        check(actions == listOf(first.box, first.box))
        WidgetBatch("a", items, "dynamic", 2, 0, 1000) { emptyList() }
            .execute({ false }, {}, { actions.add(it) })
        check(actions.size == 3)
    }

    @Test fun ambiguousTargetsNeverClick() {
        var clicks = 0
        val batch = WidgetBatch("a", listOf(first, first), "locked", 2, 0, 1000) { items }
        check(runCatching { batch.execute({ false }, {}, { clicks++ }) }.isFailure)
        check(clicks == 0)
    }
}
