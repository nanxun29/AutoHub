package dev.autohub.app

import org.junit.Assert.assertEquals
import org.junit.Test

class RecognitionPoliciesTest {
    @Test fun jumpBackIsRetainedWhenTargetHasARecognitionPolicy() {
        val gates = mapOf("close" to "gate")
        assertEquals("[JumpBack]gate", policyTarget("[JumpBack]close", gates))
        assertEquals("gate", policyTarget("close", gates))
        assertEquals("[JumpBack]other", policyTarget("[JumpBack]other", gates))
    }

    @Test fun backoffRespectsCapTimeoutAndReentry() {
        val w = ProbeWindow(false, 0, 100, 600, 0, 0, 250)
        check(w.begin(0))
        check(!w.begin(99) && w.begin(100))
        check(!w.begin(299) && w.begin(300))
        check(!w.begin(549) && w.begin(550))
        check(w.exhausted(600))
        w.finish(600, false)
        check(w.begin(601) && w.begin(701))
    }

    @Test fun resultCasesRespectPriorityAndTypes() {
        val cases = listOf(ResultCase("ge", "100"), ResultCase("gt", "0"))
        assertEquals(0, cases.indexOfFirst { it.matches("余额 1,200.50 元") })
        assertEquals(1, cases.indexOfFirst { it.matches("0.01") })
        assertEquals(-1, cases.indexOfFirst { it.matches("未知") })
        check(ResultCase("regex", "^已").matches("已完成"))
        check(ResultCase("contains", "成功").matches("支付成功"))
        check(ResultCase("ne", "1").matches("10"))
        check(ResultCase("eq", "1").matches("1"))
        check(ResultCase("le", "-1").matches("-1.0"))
        check(ResultCase("lt", "0").matches("-1"))
    }
    @Test fun repeatedChecksAndCooldown() {
        val w = ProbeWindow(true, 0, 0, 0, 0, 100)
        repeat(100) {
            val now = it * 100L
            check(w.begin(now))
            w.finish(now, true)
            check(!w.begin(now + 99))
        }
    }

    @Test fun attemptsTimeoutAndTaskBudget() {
        val w = ProbeWindow(false, 2, 10, 50, 1, 0)
        check(w.begin(0) && !w.begin(9) && w.begin(10) && w.exhausted(10))
        w.finish(10, false)
        check(w.begin(11) && w.exhausted(61))
        w.finish(61, false)
        check(w.begin(62))
        w.finish(63, true)
        check(!w.begin(100))
    }

    @Test fun repeatedIconsCanUseFollowingLabelAndClickableAncestor() {
        val box = CoordinateBox(0, 0, 20, 20)
        val nodes = listOf("首页", "我的").flatMapIndexed { i, text ->
            listOf(AndroidWidget(mapOf("clickable" to "true"), box, 0, "0/$i"),
                AndroidWidget(mapOf("resourceId" to "icon"), box, 1, "0/$i/0"),
                AndroidWidget(mapOf("text" to text), box, 1, "0/$i/1"))
        }
        assertEquals(listOf(nodes[4]), selectByXPath(nodes, "//node[@resourceId='icon' and ../node[@text='我的']]"))
        assertEquals(listOf(nodes[3]), selectByXPath(nodes, "(//node[@resourceId='icon'])[2]/ancestor::node[@clickable='true'][1]"))
        assertEquals(listOf(nodes[1]), selectByXPath(nodes, "(//node[@resourceId='icon'])[last()-1]"))
    }
}
