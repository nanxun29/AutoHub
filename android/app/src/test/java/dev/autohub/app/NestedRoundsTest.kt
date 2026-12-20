package dev.autohub.app

import org.junit.Assert.*
import org.junit.Test

class NestedRoundsTest {
    @Test fun resetsOnlyDirectChildren() {
        val resets = mutableListOf<String>()
        val rounds = NestedRounds { resets.add(it) }
        rounds.add("outer", "", 2)
        rounds.add("inner", "outer", 3)
        rounds.add("other", "outer", 1)
        rounds.add("deep", "inner", 1)
        repeat(2) {
            assertTrue(rounds.enter("outer"))
            assertTrue(rounds.enter("other"))
            repeat(3) {
                assertTrue(rounds.enter("inner"))
                assertTrue(rounds.enter("deep"))
                assertFalse(rounds.enter("deep"))
                assertFalse(rounds.enter("other"))
            }
            assertFalse(rounds.enter("inner"))
        }
        assertFalse(rounds.enter("outer"))
        assertEquals(6, resets.count { it == "deep" })
        assertEquals(2, resets.count { it == "inner" })
    }

    @Test fun unlimitedParent() {
        val rounds = NestedRounds {}
        rounds.add("outer", "", 0)
        rounds.add("child", "outer", 1)
        repeat(100) {
            assertTrue(rounds.enter("outer"))
            assertTrue(rounds.enter("child"))
            assertFalse(rounds.enter("child"))
        }
    }
}
