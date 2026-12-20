package dev.autohub.app

import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import org.junit.Test

class ExecutionBudgetTest {
    @Test fun stopOnceAndIgnoreLateCallbacks() {
        var calls = 0
        val active = ExecutionBudget { calls++ }
        active.start(60000)
        active.expire()
        active.expire()
        active.close()
        check(active.expired && calls == 1)
        for (limit in listOf(0L,60000L)) {
            val done = ExecutionBudget { calls++ }
            done.start(limit)
            done.close()
            done.expire()
            check(!done.expired && calls == 1)
        }
    }

    @Test fun timerRequestsStop() {
        val signal = CountDownLatch(1)
        ExecutionBudget { signal.countDown() }.use {
            it.start(20)
            check(signal.await(5, TimeUnit.SECONDS))
            check(it.expired)
        }
    }
}
