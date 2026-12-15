package dev.autohub.app

import org.junit.Assert.*
import org.junit.Test

class AppTestActionTest {
    @Test fun commandsAreScopedAndBounded() {
        val pkg = "com.example.test"
        assertEquals(listOf("clear", "--user", "10", pkg), testArguments("ClearAppData", pkg, 10, 0))
        assertEquals(listOf("uninstall", "--user", "10", pkg), testArguments("UninstallApp", pkg, 10, 0))
        assertEquals(listOf("install", "-r", "--user", "10", "-S", "200", "-"), testArguments("InstallApp", pkg, 10, 200))
        assertTrue(runCatching { testArguments("InstallApp", pkg, 0, 0) }.isFailure)
        assertTrue(runCatching { testArguments("Shell", pkg, 0, 0) }.isFailure)
        for (name in listOf("android", "dev.autohub.app", "../other", "a.b;foo", "--user", "")) {
            assertFalse(validTestPackage(name))
        }
        assertFalse(containsPackage("package:com.example.test.extra",pkg))
        assertTrue(containsPackage("package:other.app\npackage:com.example.test\n",pkg))
    }
}
