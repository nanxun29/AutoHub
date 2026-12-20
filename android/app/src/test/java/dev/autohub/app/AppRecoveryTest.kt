package dev.autohub.app

import org.junit.Test

class AppRecoveryTest {
    @Test fun focusMustBeCurrentAndExact() {
        check(focusedPackage("  mCurrentFocus=Window{deadbeef u0 com.example.app/.Main}") == "com.example.app")
        check(focusedPackage("mCurrentFocus=null\nmFocusedApp=ActivityRecord{abc u0 com.example.app/.Main}") == null)
    }

    @Test fun launchOnceAndWaitForConfirmation() {
        var launches = 0
        var frames = 0
        fun attempt(stopped: Boolean) = recoverForeground("com.app", {
            if (frames >= 2) "com.app" else "com.app.other"
        }, { launches++ }, { stopped }, { frames++ })
        attempt(false)
        attempt(false)
        check(launches == 1 && frames == 2)
        check(runCatching { attempt(true) }.isFailure)
        check(runCatching { recoverForeground("com.app", { null }, { launches++ }, { false }, {}) }.isFailure)
        check(launches == 2)
    }
}
