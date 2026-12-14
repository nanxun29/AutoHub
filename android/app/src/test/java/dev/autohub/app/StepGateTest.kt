package dev.autohub.app

import org.junit.Test

class StepGateTest {
    @Test fun repeatedStepOnlyReleasesOneStage() {
        val gate = StepGate()
        check(!gate.hold())
        gate.pause()
        check(gate.hold())
        check(gate.hold())
        gate.step()
        gate.step()
        check(!gate.hold())
        check(gate.hold())
        gate.resume()
        check(!gate.hold())
    }
}
