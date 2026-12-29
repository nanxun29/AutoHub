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

    @Test fun dirtyOverrideDetectionDistinguishesTargetFromCloudSessionOverride() {
        // Leftover 720x1280 override matches target -> dirty state to clear.
        check(DisplayAdapter.isDirtyOverrideMatchingTarget("720x1280", spec))
        check(DisplayAdapter.isDirtyOverrideMatchingTarget("1280x720", spec))
        // Cloud phone streaming override (e.g. 1080x2280) != target -> keep as session baseline.
        check(!DisplayAdapter.isDirtyOverrideMatchingTarget("1080x2280", spec))
        check(!DisplayAdapter.isDirtyOverrideMatchingTarget("reset", spec))
    }

    @Test fun restoreSettlementChecksSizeDensityRotationAndWmGeometry() {
        val saved = DisplaySnapshot(
            physical = "1080x1920",
            originalSize = "1080x2280",
            originalDensity = "420",
            restoreDensity = true,
            accel = "1",
            rotation = "0",
        )
        val settled = saved.copy(width = 1080, height = 2280)
        check(DisplayAdapter.isRestoreSettled(saved, settled))
        // Density mismatch must fail settlement check.
        check(!DisplayAdapter.isRestoreSettled(saved, settled.copy(originalDensity = "320")))
        // Rotation mismatch must fail settlement check.
        check(!DisplayAdapter.isRestoreSettled(saved, settled.copy(rotation = "1")))
        // WM currentDisplay still stuck at 720x1280 must fail settlement check.
        check(!DisplayAdapter.isRestoreSettled(saved, settled.copy(width = 720, height = 1280)))
    }

    @Test fun frameConsistencyChecksScreenshotAndWmAndRotation() {
        val landscapeState = DisplaySnapshot(
            physical = "1080x1920",
            width = 1280,
            height = 720,
            displayRotation = 1,
        )
        check(DisplayAdapter.frameMatchesDisplayState(1280, 720, landscapeState, spec))
        // Screenshot says 1280x720 but WM still reports 720x1280 -> reject.
        check(!DisplayAdapter.frameMatchesDisplayState(1280, 720, landscapeState.copy(width = 720, height = 1280), spec))
        // Screenshot says 1280x720 but displayRotation is 0 (portrait on portrait-natural device) -> reject.
        check(!DisplayAdapter.frameMatchesDisplayState(1280, 720, landscapeState.copy(displayRotation = 0), spec))
    }
}
