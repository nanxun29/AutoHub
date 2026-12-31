package dev.autohub.app

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test

class IdleVerificationTest {
    @Test fun displayFailureDoesNotHideVerifiedIdle() = runBlocking {
        var probes = 0
        val result = verifyEngineIdle({ probes++; "idle" }, { error("display") })
        assertEquals(IdleVerification(true, true), result)
        assertEquals(2, probes)
    }

    @Test fun busyEngineBlocksRecoveryAndRelease() = runBlocking {
        var recovered = false
        assertEquals(IdleVerification(false), verifyEngineIdle({ "busy" }, { recovered = true }))
        assertEquals(false, recovered)
    }

    @Test fun requireFreshConfirmationAfterRecovery() = runBlocking {
        var busy = false
        val result = verifyEngineIdle({ if (busy) error("unavailable") else "idle" }, { busy = true })
        assertEquals(IdleVerification(false), result)
        assertEquals(IdleVerification(true), verifyEngineIdle({ "idle" }, {}))
    }
}
