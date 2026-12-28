package dev.autohub.app

import android.content.Context
import java.io.BufferedInputStream
import java.io.File
import java.util.zip.GZIPInputStream

internal object PythonRuntime {
    private const val ASSET_PACK = "python-runtime.pypack"
    private const val ASSET_TAR_FALLBACK = "python-runtime.tar"
    private const val ASSET_VER = "python-runtime.version"

    fun bundledVersion(context: Context): String = runCatching {
        context.assets.open(ASSET_VER).bufferedReader().use { it.readText().trim() }
    }.getOrDefault("")

    fun runtimeDir(context: Context): File = File(context.filesDir, "python-runtime")

    fun ensureExtracted(context: Context, onProgress: (String) -> Unit = {}): File {
        val version = bundledVersion(context)
        check(version.isNotEmpty()) { "当前 APK 未内嵌 Python 运行时" }
        val root = runtimeDir(context)
        val stamp = File(root, ".version")
        val pyBin = findPythonBinary(root)
        if (stamp.isFile && stamp.readText().trim() == version && pyBin != null && pyBin.canExecute()) {
            return root
        }
        onProgress("正在初始化内置 Python 运行时（$version）…")
        val staging = File(context.filesDir, "python-runtime-staging-${System.currentTimeMillis()}")
        staging.mkdirs()
        try {
            val packStream = runCatching { context.assets.open(ASSET_PACK) }.getOrNull()
            if (packStream != null) {
                packStream.use { raw ->
                    GZIPInputStream(BufferedInputStream(raw, 65536)).use { gz ->
                        extractTar(gz, staging)
                    }
                }
            } else {
                context.assets.open(ASSET_TAR_FALLBACK).use { raw ->
                    extractTar(BufferedInputStream(raw, 65536), staging)
                }
            }
            val extractedBin = findPythonBinary(staging)
            extractedBin?.setExecutable(true, false)
            extractedBin?.parentFile?.listFiles()?.forEach { it.setExecutable(true, false) }
            File(staging, ".version").writeText(version)
            root.deleteRecursively()
            check(staging.renameTo(root)) { "无法启用 Python 运行时目录" }
            return root
        } finally {
            if (staging.exists()) staging.deleteRecursively()
        }
    }

    fun findPythonBinary(root: File): File? {
        val candidates = listOf(
            File(root, "bin/python3"),
            File(root, "prefix/bin/python3"),
            File(root, "bundle/bin/python3"),
            File(root, "arm64-v8a/bundle/bin/python3"),
        )
        return candidates.firstOrNull { it.isFile }
    }

    fun findPythonHome(root: File): File {
        val candidates = listOf(
            File(root, "prefix"),
            File(root, "bundle/prefix"),
            File(root, "arm64-v8a/bundle/prefix"),
            root,
        )
        return candidates.firstOrNull { it.isDirectory && File(it, "lib").isDirectory } ?: root
    }

    fun findSitePackages(root: File): List<File> {
        val out = mutableListOf<File>()
        listOf(
            File(root, "site-packages"),
            File(root, "bundle/site-packages"),
            File(root, "arm64-v8a/bundle/site-packages"),
            File(root, "prefix/lib/python3.13/site-packages"),
            File(root, "arm64-v8a/bundle/prefix/lib/python3.13/site-packages"),
            File(root, "lib/python3.13/site-packages"),
        ).filterTo(out) { it.isDirectory }
        return out
    }

    // Minimal POSIX/USTAR tar extractor (no external dependency required).
    private fun extractTar(input: java.io.InputStream, dest: File) {
        val header = ByteArray(512)
        val buf = ByteArray(65536)
        val destCanon = dest.canonicalPath + File.separator
        var pendingLongName: String? = null
        while (true) {
            val read = readFully(input, header)
            if (read < 512 || header.all { it == 0.toByte() }) break
            val typeFlag = header[156].toInt().toChar()
            val size = parseOctal(header, 124, 12)
            val rawName = pendingLongName ?: buildTarName(header)
            pendingLongName = null

            if (typeFlag == 'L') {
                val nameBytes = ByteArray(size.toInt())
                readFully(input, nameBytes)
                skipPadding(input, size)
                pendingLongName = String(nameBytes).trimEnd('\u0000', '\n', '\r')
                continue
            }
            if (typeFlag == 'x' || typeFlag == 'g') {
                skipExact(input, size)
                skipPadding(input, size)
                continue
            }

            val cleanName = rawName.trimStart('/').trimEnd('/')
            if (cleanName.isNotEmpty() && !cleanName.contains("..")) {
                val target = File(dest, cleanName)
                if (target.canonicalPath.startsWith(destCanon)) {
                    when (typeFlag) {
                        '5' -> target.mkdirs()
                        '0', '\u0000' -> {
                            target.parentFile?.mkdirs()
                            target.outputStream().use { out ->
                                var remaining = size
                                while (remaining > 0) {
                                    val chunk = input.read(buf, 0, minOf(buf.size.toLong(), remaining).toInt())
                                    if (chunk <= 0) break
                                    out.write(buf, 0, chunk)
                                    remaining -= chunk
                                }
                            }
                            val mode = parseOctal(header, 100, 8)
                            if ((mode and 0x49L) != 0L) target.setExecutable(true, false)
                            skipPadding(input, size)
                            continue
                        }
                        '2' -> {
                            val linkTarget = parseString(header, 157, 100)
                            if (linkTarget.isNotEmpty()) {
                                target.parentFile?.mkdirs()
                                runCatching {
                                    java.nio.file.Files.deleteIfExists(target.toPath())
                                    java.nio.file.Files.createSymbolicLink(target.toPath(), java.nio.file.Paths.get(linkTarget))
                                }
                            }
                        }
                    }
                }
            }
            skipExact(input, size)
            skipPadding(input, size)
        }
    }

    private fun buildTarName(header: ByteArray): String {
        val name = parseString(header, 0, 100)
        val prefix = parseString(header, 345, 155)
        return if (prefix.isNotEmpty()) "$prefix/$name" else name
    }

    private fun parseString(buf: ByteArray, offset: Int, len: Int): String {
        var end = offset
        val limit = offset + len
        while (end < limit && buf[end] != 0.toByte()) end++
        return String(buf, offset, end - offset)
    }

    private fun parseOctal(buf: ByteArray, offset: Int, len: Int): Long {
        val s = parseString(buf, offset, len).trim()
        if (s.isEmpty()) return 0L
        return s.toLongOrNull(8) ?: 0L
    }

    private fun readFully(input: java.io.InputStream, out: ByteArray): Int {
        var total = 0
        while (total < out.size) {
            val n = input.read(out, total, out.size - total)
            if (n < 0) break
            total += n
        }
        return total
    }

    private fun skipExact(input: java.io.InputStream, count: Long) {
        var remaining = count
        val scratch = ByteArray(8192)
        while (remaining > 0) {
            val n = input.read(scratch, 0, minOf(scratch.size.toLong(), remaining).toInt())
            if (n <= 0) break
            remaining -= n
        }
    }

    private fun skipPadding(input: java.io.InputStream, size: Long) {
        val rem = (size % 512L).toInt()
        if (rem != 0) skipExact(input, (512 - rem).toLong())
    }
}
