package dev.autohub.app

import org.junit.Assert.assertEquals
import org.junit.Test

class WorkflowVariablesTest {
    @Test
    fun resolvesVariablesAndCharacterSlices() {
        val vars = WorkflowVariables { 1700000000000L }
        vars.set("sms_code", "482916")
        assertEquals("482916", vars.resolve("{{sms_code}}"))
        assertEquals("4-8-6", vars.resolve("{{sms_code[0]}}-{{sms_code[1]}}-{{sms_code[-1]}}"))
        assertEquals("", vars.resolve("{{sms_code[99]}}"))
        assertEquals("1700000000", vars.resolve("{{timestamp}}"))
    }

    @Test
    fun reportsMissingVariablesAndReplacesWithEmpty() {
        val vars = WorkflowVariables()
        val missing = mutableListOf<String>()
        assertEquals("hi !", vars.resolve("hi {{unknown_var}}!") { missing.add(it) })
        assertEquals(listOf("unknown_var"), missing)
    }

    @Test
    fun incrementsNumericVariables() {
        val vars = WorkflowVariables()
        assertEquals("1", vars.increment("count", ""))
        assertEquals("3", vars.increment("count", "2"))
        assertEquals("3", vars.get("count"))
    }

    @Test
    fun extractsRegexCaptureGroup() {
        assertEquals("882910", WorkflowVariables.extractText("验证码：882910，5分钟有效", """(\d{6})"""))
        assertEquals("882910", WorkflowVariables.extractText("验证码：882910", """\d+"""))
        assertEquals("hello", WorkflowVariables.extractText("hello", ""))
    }
}
