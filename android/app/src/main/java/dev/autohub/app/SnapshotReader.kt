package dev.autohub.app

import java.io.ByteArrayOutputStream
import java.io.InputStream

private const val SNAPSHOT_LIMIT = 2 * 1024 * 1024

// InputStream.readNBytes is unavailable before API 33. Bound pipe reads even
// when the remote writer does not provide a content length.
internal fun InputStream.readSnapshot(label: String): ByteArray {
    val output = ByteArrayOutputStream()
    val buffer = ByteArray(DEFAULT_BUFFER_SIZE)
    while (true) {
        val remaining = SNAPSHOT_LIMIT - output.size()
        val count = read(buffer, 0, minOf(buffer.size, remaining + 1))
        if (count < 0) return output.toByteArray()
        check(count <= remaining) { "${label}快照超出大小限制" }
        output.write(buffer, 0, count)
    }
}
