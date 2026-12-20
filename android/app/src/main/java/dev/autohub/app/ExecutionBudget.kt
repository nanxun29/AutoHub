package dev.autohub.app

import java.util.Timer
import java.util.TimerTask

internal const val BUDGET_MARKER = "autohub-budget-v1.json"

// Serialize cancellation and timeout, so a queued callback from a finished
// pipeline can never stop the next task that reuses this service.
internal class ExecutionBudget(private val stop: () -> Unit) : AutoCloseable {
    private var timer: Timer? = null
    private var closed = false
    @Volatile var expired = false
        private set

    @Synchronized
    fun start(milliseconds: Long) {
        check(!closed && timer == null)
        if (milliseconds == 0L) return
        timer = Timer("autohub-budget", true).also {
            it.schedule(object : TimerTask() {
                override fun run() = expire()
            }, milliseconds)
        }
    }

    @Synchronized
    fun expire() {
        if (closed || expired || timer == null) return
        expired = true
        stop()
    }

    @Synchronized
    override fun close() {
        closed = true
        timer?.cancel()
        timer = null
    }
}
