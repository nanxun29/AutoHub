package dev.autohub.app

import kotlinx.coroutines.CancellationException

// The caller holds runLock and has fenced late delivery of this run in Room.
// Display recovery has its own persistent marker and is retried before the next run.
internal data class IdleVerification(val idle: Boolean, val displayPending: Boolean = false)

internal suspend fun verifyEngineIdle(
    probe: suspend () -> String,
    recoverDisplay: suspend () -> Unit,
): IdleVerification {
    suspend fun idle(): Boolean = try {
        probe() == "idle"
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        false
    }
    if (!idle()) return IdleVerification(false)
    val pending = try {
        recoverDisplay()
        false
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        true
    }
    return IdleVerification(idle(), pending)
}
