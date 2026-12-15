package dev.autohub.app

import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import java.io.File
import java.io.IOException
import java.io.InputStream
import java.security.MessageDigest
import java.util.concurrent.TimeUnit

internal fun ByteArray.digestHex() = joinToString("") { "%02x".format(it) }

internal fun copyInstall(input: InputStream, file: File, expected: String, stopped: () -> Boolean) {
    val digest = MessageDigest.getInstance("SHA-256")
    file.outputStream().use { out ->
        var total = 0L
        val buffer = ByteArray(65536)
        while (true) {
            check(!stopped()) { "任务已停止" }
            val n = input.read(buffer)
            if (n < 0) break
            total += n
            check(total <= 512L * 1024 * 1024) { "APK 超过 512 MiB" }
            digest.update(buffer, 0, n)
            out.write(buffer, 0, n)
        }
        check(total > 0) { "APK 为空" }
    }
    check(expected.isEmpty() || digest.digest().digestHex().equals(expected, true)) { "APK SHA256 不匹配" }
}

// Use an isolated client so AutoHub credentials never reach a download host.
private val downloads by lazy {
    OkHttpClient.Builder().followRedirects(false).followSslRedirects(false)
        .retryOnConnectionFailure(false).build()
}

internal fun downloadInstall(config: JSONObject, file: File, stopped: () -> Boolean) {
    val sha = config.optString("sha256")
    val headers = config.optJSONObject("headers")
    val request = runCatching {
        val builder = Request.Builder().url(config.getString("url"))
        headers?.keys()?.forEach { key -> builder.header(key, headers.getString(key)) }
        builder.build()
    }.getOrNull() ?: error("下载地址或请求头无效")
    val timeout = config.optInt("timeoutSeconds", 120).coerceIn(1, 600)
    val retries = config.optInt("retries").coerceIn(0, 5)
    fetchInstall(request, file, sha, timeout, retries, stopped)
}

internal fun fetchInstall(request: Request, file: File, sha: String, timeout: Int, retries: Int, stopped: () -> Boolean) {
    check(request.isHttps || (sha.length == 64 && request.headers.size == 0)) { "HTTP 下载必须校验 SHA256 且不携带请求头" }
    val client = downloads.newBuilder().callTimeout(timeout.toLong(), TimeUnit.SECONDS)
        .readTimeout(minOf(timeout, 30).toLong(), TimeUnit.SECONDS).build()
    for (attempt in 0..retries) {
        check(!stopped()) { "任务已停止" }
        try {
            client.newCall(request).execute().use { response ->
                if (response.code in 500..599 || response.code == 429) throw IOException()
                check(response.code == 200) { "APK 下载 HTTP ${response.code}，请使用直链" }
                val body = checkNotNull(response.body) { "APK 为空" }
                check(body.contentLength() <= 512L * 1024 * 1024) { "APK 超过 512 MiB" }
                copyInstall(body.byteStream(), file, sha, stopped)
                return
            }
        } catch (_: IOException) {
            check(attempt < retries) { "APK 下载失败，请检查网络或下载地址" }
            Thread.sleep(500L * (attempt + 1))
        }
    }
}
