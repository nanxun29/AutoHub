package dev.autohub.app

internal class NestedRounds(private val resetComparison: (String) -> Unit) {
    private class Counter(val limit: Int, var hits: Int = 0)
    private val counters = mutableMapOf<String, Counter>()
    private val children = mutableMapOf<String, MutableList<String>>()

    fun add(id: String, parent: String, limit: Int) {
        require(id.isNotEmpty() && limit >= 0 && id !in counters)
        counters[id] = Counter(limit)
        if (parent.isNotEmpty()) children.getOrPut(parent) { mutableListOf() }.add(id)
    }

    @Synchronized
    fun enter(id: String): Boolean {
        val counter = counters[id] ?: return false
        if (counter.limit > 0 && counter.hits >= counter.limit) return false
        if (counter.limit > 0) counter.hits++
        for (child in children[id].orEmpty()) {
            counters.getValue(child).hits = 0
            resetComparison(child)
        }
        return true
    }
}
