package dev.autohub.app

import java.io.File
import org.junit.Test

class InstallDownloadTest {
    @Test fun checksumFailureAndCancellationAbortInstallation() {
        val file = File.createTempFile("install", ".apk")
        try {
            val digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
            copyInstall("abc".byteInputStream(), file, digest.uppercase()) { false }
            check(file.readText() == "abc")
            check(runCatching { copyInstall("ab".byteInputStream(), file, digest) { false } }.isFailure)
            check(runCatching { copyInstall("".byteInputStream(), file, "") { false } }.isFailure)
            check(runCatching { copyInstall("abc".byteInputStream(), file, "") { true } }.isFailure)
        } finally {
            file.delete()
        }
    }

    @Test fun retriesTransientErrorsAndChecksDownloadedBytes() {
        val file = File.createTempFile("install", ".apk")
        val digest = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        try {
            java.net.ServerSocket(0, 2, java.net.InetAddress.getByName("127.0.0.1")).use { server ->
                val request = okhttp3.Request.Builder().url("http://127.0.0.1:${server.localPort}/test.apk").build()
                check(runCatching { fetchInstall(request, file, "", 2, 0) { false } }.isFailure)
                val worker = kotlin.concurrent.thread(isDaemon = true) {
                    for ((status, body) in listOf("503 Retry" to "error", "200 OK" to "abc", "200 OK" to "xyz")) {
                        server.accept().use { client ->
                            client.soTimeout = 3000
                            val reader = client.getInputStream().bufferedReader()
                            while (!reader.readLine().isNullOrEmpty()) Unit
                            val response = "HTTP/1.1 $status\r\nContent-Length: ${body.length}\r\nConnection: close\r\n\r\n$body"
                            client.getOutputStream().write(response.toByteArray())
                        }
                    }
                }
                fetchInstall(request, file, digest, 4, 1) { false }
                check(file.readText() == "abc")
                val error = runCatching { fetchInstall(request, file, digest, 4, 0) { false } }.exceptionOrNull()
                check(error?.message == "APK SHA256 不匹配")
                worker.join(3000)
            }
        } finally {
            file.delete()
        }
    }
}
