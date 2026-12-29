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

    @Test fun foregroundRetriesAndSkip() {
        var time = 0L
        var launches = 0
        fun attempt() = awaitForeground("com.app",600,200,1,true,
            { if (launches == 2) "com.app" else "com.other" },{ launches++ },{false},{time},{time+=it})
        attempt()
        attempt()
        check(launches == 2 && time == 600L)
        check(!screenChanged(IntArray(100),IntArray(100){if(it==0) 255 else 0}))
        check(screenChanged(IntArray(100),IntArray(100){if(it<2) 255 else 0}))
    }

    @Test fun displayOrientation() {
        val spec = DisplayOverrideSpec("force_16_9",720,1280,"landscape")
        check(spec.matches(1280,720) && !spec.matches(720,1280) && !spec.matches(1080,2280))
    }
}
