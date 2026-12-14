package dev.autohub.app

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ControllerStatusTest {
    @Test fun disconnectedShizukuDoesNotQueryPermission() {
        assertEquals(ControllerStatus.OFFLINE, shizukuPermission(false) { error("No binder") })
        assertEquals(ControllerStatus.UNAUTHORIZED, shizukuPermission(true) { false })
        assertEquals(ControllerStatus.GRANTED, shizukuPermission(true) { true })
    }

    @Test fun bootRequiresBoundDeviceAndConfirmedRoot() {
        for (status in ControllerStatus.entries) {
            assertFalse(status.canEnableBoot(false, true))
            assertFalse(status.canEnableBoot(true, false))
            if (status != ControllerStatus.GRANTED) assertFalse(status.canEnableBoot(true, true))
        }
        assertTrue(ControllerStatus.GRANTED.canEnableBoot(true, true))
    }
}
