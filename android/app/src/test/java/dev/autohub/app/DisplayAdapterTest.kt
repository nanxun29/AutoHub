package dev.autohub.app

import org.junit.Test

class DisplayAdapterTest {
    private val spec = DisplayOverrideSpec("force_16_9", 720, 1280, "landscape")
    private val desktop = ScreenGeometry(720, 1280, 0)
    private val game = ScreenGeometry(1280, 720, 1)

    @Test fun onlyDeterministicLaunchPathsMayUseDesktopFrames() {
        val first = LaunchStep("DirectHit", "DoNothing", next = listOf("app"))
        val app = LaunchStep("DirectHit", "StartApp", hasErrorBranch = true)
        fun allowed(start: LaunchStep, target: LaunchStep = app) =
            hasLaunchPrefix("start", mapOf("start" to start, "app" to target)::get)
        check(allowed(app))
        check(allowed(first))
        check(allowed(first, LaunchStep("DirectHit", "Custom", "AutoHubRestoreAppV1")))
        check(!allowed(first, app.copy(recognition = "OCR")))
        check(!allowed(first.copy(action = "Click")))
        check(!allowed(first.copy(next = listOf("start"))))
        check(!allowed(first.copy(next = listOf("app", "other"))))
        check(!allowed(first.copy(enabled = false)))
    }

    @Test fun unsupportedOrientationPolicyIsNeverAssumedFalse() {
        check(parseOrientationPolicy("ignoreOrientationRequest true for displayId=0") == true)
        check(parseOrientationPolicy("ignoreOrientationRequest=false") == false)
        check(parseOrientationPolicy("Unknown command: get-ignore-orientation-request") == null)
    }

    @Test fun portraitDesktopCanLaunchButCannotDriveGame() {
        check(spec.acceptsFrame(720, 1280, desktop, desktop, true))
        check(!spec.acceptsFrame(720, 1280, desktop, desktop, false))
        check(!spec.acceptsFrame(1080, 2280, desktop, desktop, true))
        check(spec.acceptsFrame(1280, 720, game, game, false))
    }

    @Test fun staleOrRotatingDisplayIsRejectedAfterLaunch() {
        check(!spec.acceptsFrame(1280, 720, desktop, desktop, false))
        check(!spec.acceptsFrame(1280, 720, desktop, game, false))
        check(!spec.acceptsFrame(1280, 720, game, game.copy(rotation = 3), false))
        check(!spec.acceptsFrame(1280, 720, null, null, false))
        check(spec.copy(orientation = "portrait").acceptsFrame(720, 1280, desktop, desktop, false))
    }

    @Test fun nativeRatioIsOptionalAndDoesNotAcceptWideOverride() {
        val adaptive = spec.copy(preserveNative = true)
        check(adaptive.resolve(1080, 1920).matches(1920, 1080))
        check(adaptive.resolve(1920, 1080).matches(1920, 1080))
        check(adaptive.resolve(1080, 2280) == spec)
        check(spec.resolve(1080, 1920) == spec)
    }
}
