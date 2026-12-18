package dev.autohub.app

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Test

class SnapshotReaderTest {
    @Test fun readsPartialChunksAndExactLimit() {
        for (size in listOf(0, 17, 8193, 2 * 1024 * 1024)) {
            val data = ByteArray(size) { it.toByte() }
            assertArrayEquals(data, data.inputStream().readSnapshot("控件"))
        }
    }

    @Test fun rejectsOversizeWithoutDrainingStream() {
        val input = ByteArray(2 * 1024 * 1024 + 10).inputStream()
        val error = runCatching { input.readSnapshot("OCR ") }.exceptionOrNull()
        assertEquals("OCR 快照超出大小限制", error?.message)
        assertEquals(9, input.available())
    }
}
