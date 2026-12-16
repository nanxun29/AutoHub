package dev.autohub.app

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class PipelineDiagnosticsTest {
    @Test fun filtersInternalHelpersListenersAndLoopHeadsFromCandidates() {
        assertTrue(isInternalNode("__autohub_loop_abc_round"))
        assertTrue(isInternalNode("__autohub_policy_1"))
        assertFalse(isInternalNode("click_sign_in"))

        val visible = filterDiagnosticCandidates(
            candidates = listOf(
                "__autohub_policy_1",
                "global_popup",
                "__autohub_loop_1_condition",
                "loop_head",
                "start_step",
                "__autohub_loop_1_return",
            ),
            listenerIds = setOf("global_popup"),
            loopHeads = setOf("loop_head"),
        )
        assertEquals(listOf("start_step"), visible)
    }
}
