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
        assertEquals("4829", vars.resolve("{{sms_code[0:4]}}"))
        assertEquals("4829", vars.resolve("{{sms_code[:4]}}"))
        assertEquals("2916", vars.resolve("{{sms_code[2:]}}"))
        assertEquals("2916", vars.resolve("{{sms_code[-4:]}}"))
        assertEquals("", vars.resolve("{{sms_code[99]}}"))
        assertEquals("1700000000", vars.resolve("{{timestamp}}"))
    }

    @Test
    fun supportsRegexReplaceSplitAndChaining() {
        val vars = WorkflowVariables()
        vars.set("sms_raw", "【咪咕】您的验证码是 882910，5分钟内有效")
        vars.set("csv", "  apple, banana , cherry ")
        vars.set("phone", "138-0013-8000")

        assertEquals("882910", vars.resolve("""{{sms_raw | regex('\d{6}')}}"""))
        assertEquals("882910", vars.resolve("""{{sms_raw | regex('验证码是\s*(\d+)', 1)}}"""))
        assertEquals("8", vars.resolve("""{{sms_raw | regex('\d{6}')[0]}}"""))
        assertEquals("910", vars.resolve("""{{sms_raw | regex('\d{6}') | [-3:]}}"""))
        assertEquals("13800138000", vars.resolve("""{{phone | replace('-', '')}}"""))
        assertEquals("banana", vars.resolve("""{{csv | split(',')[1] | trim}}"""))
        assertEquals("BANANA", vars.resolve("""{{csv | split(',')[1] | trim | upper}}"""))
        assertEquals("6", vars.resolve("""{{sms_raw | regex('\d{6}') | len}}"""))
        assertEquals("0000", vars.resolve("""{{empty_var | default('0000')}}"""))
        assertEquals("code=8829-8000", vars.resolve("""code={{sms_raw | regex('\d{6}')[0:4]}}-{{phone[-4:]}}"""))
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
