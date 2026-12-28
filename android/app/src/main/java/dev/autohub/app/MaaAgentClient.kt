package dev.autohub.app

import com.sun.jna.Library
import com.sun.jna.Native
import com.sun.jna.NativeLibrary
import com.sun.jna.Pointer
import org.json.JSONObject
import java.io.File
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicReference

private interface MaaAgentNative : Library {
    fun MaaAgentClientCreateV2(identifier: Pointer?): Pointer?
    fun MaaAgentClientCreateTcp(port: Short): Pointer?
    fun MaaAgentClientDestroy(client: Pointer)
    fun MaaAgentClientIdentifier(client: Pointer, buffer: Pointer): Byte
    fun MaaAgentClientBindResource(client: Pointer, resource: Pointer): Byte
    fun MaaAgentClientRegisterResourceSink(client: Pointer, resource: Pointer): Byte
    fun MaaAgentClientRegisterControllerSink(client: Pointer, controller: Pointer): Byte
    fun MaaAgentClientRegisterTaskerSink(client: Pointer, tasker: Pointer): Byte
    fun MaaAgentClientConnect(client: Pointer): Byte
    fun MaaAgentClientDisconnect(client: Pointer): Byte
    fun MaaAgentClientConnected(client: Pointer): Byte
    fun MaaAgentClientSetTimeout(client: Pointer, milliseconds: Long): Byte
}

internal class MaaAgentSession private constructor(
    private val native: MaaAgentNative,
    private val client: Pointer,
    private val process: Process,
) : AutoCloseable {
    companion object {
        private val activeSession = AtomicReference<MaaAgentSession?>(null)

        fun stopActive() {
            activeSession.getAndSet(null)?.close()
        }

        fun startIfPresent(
            workDir: File,
            pythonRoot: File,
            libraryDirectory: String,
            maa: Maa,
            resource: Pointer,
            controller: Pointer,
            tasker: Pointer,
            report: (String) -> Unit,
        ): MaaAgentSession? {
            val marker = File(workDir, AGENT_MARKER)
            if (!marker.isFile) return null
            val cfg = JSONObject(marker.readText())
            val entryRel = cfg.optString("entry", "agent/main.py").trim().ifEmpty { "agent/main.py" }
            val entryFile = File(workDir, entryRel)
            check(entryFile.isFile) { "插件缺少 Python Agent 入口：$entryRel" }

            val pyBin = File(libraryDirectory, "libpython3_exec.so").takeIf { it.isFile }
                ?: PythonRuntime.findPythonBinary(pythonRoot)
                ?: error("内置 Python 运行时未找到 python3 可执行文件")
            val pyHome = PythonRuntime.findPythonHome(pythonRoot)
            val siteDirs = PythonRuntime.findSitePackages(pythonRoot)

            val libFile = File(libraryDirectory, "libMaaAgentClient.so")
            check(libFile.isFile) { "APK 缺少 libMaaAgentClient.so 原生库" }
            NativeLibrary.addSearchPath("MaaAgentClient", libraryDirectory)
            val agentNative = Native.load("MaaAgentClient", MaaAgentNative::class.java)

            // Ensure TMPDIR exists in app process too (Android has no /tmp).
            val tmpDir = File(workDir, ".tmp").apply { mkdirs() }
            runCatching { android.system.Os.setenv("TMPDIR", tmpDir.absolutePath, true) }

            // Prefer TCP loopback (127.0.0.1:<ephemeral>) on Android to avoid AF_UNIX /tmp path issues.
            val client = checkNotNull(
                runCatching { agentNative.MaaAgentClientCreateTcp(0.toShort()) }.getOrNull()
                    ?: agentNative.MaaAgentClientCreateV2(null),
            ) { "无法创建 MaaAgentClient" }
            runCatching { agentNative.MaaAgentClientSetTimeout(client, 25_000L) }
            var process: Process? = null
            val abandoned = java.util.concurrent.atomic.AtomicBoolean(false)
            val connectFinished = java.util.concurrent.atomic.AtomicBoolean(true)
            val clientDestroyed = java.util.concurrent.atomic.AtomicBoolean(false)
            fun destroyClientOnce() {
                if (clientDestroyed.compareAndSet(false, true)) {
                    runCatching { agentNative.MaaAgentClientDisconnect(client) }
                    runCatching { agentNative.MaaAgentClientDestroy(client) }
                }
            }
            try {
                val idBuf = checkNotNull(maa.MaaStringBufferCreate()) { "无法创建标识符缓冲区" }
                val socketId = try {
                    check(agentNative.MaaAgentClientIdentifier(client, idBuf).toInt() != 0) { "无法获取 Agent Socket ID" }
                    maa.MaaStringBufferGet(idBuf)?.getString(0, "UTF-8").orEmpty()
                } finally {
                    maa.MaaStringBufferDestroy(idBuf)
                }
                check(socketId.isNotBlank()) { "Agent Socket ID 为空" }

                check(agentNative.MaaAgentClientBindResource(client, resource).toInt() != 0) { "无法绑定 Agent 资源" }
                agentNative.MaaAgentClientRegisterResourceSink(client, resource)
                agentNative.MaaAgentClientRegisterControllerSink(client, controller)
                agentNative.MaaAgentClientRegisterTaskerSink(client, tasker)

                val pb = ProcessBuilder(pyBin.absolutePath, "-u", entryFile.absolutePath, socketId)
                    .directory(workDir)
                    .redirectErrorStream(true)
                val env = pb.environment()
                env["PYTHONHOME"] = pyHome.absolutePath
                val pythonPathParts = mutableListOf<String>()
                entryFile.parentFile?.absolutePath?.let { pythonPathParts.add(it) }
                pythonPathParts.add(workDir.absolutePath)
                siteDirs.forEach { pythonPathParts.add(it.absolutePath) }
                env["PYTHONPATH"] = pythonPathParts.joinToString(File.pathSeparator)

                val ldParts = mutableListOf(libraryDirectory)
                File(pyHome, "lib").takeIf { it.isDirectory }?.let { ldParts.add(it.absolutePath) }
                siteDirs.flatMap { dir ->
                    listOf("chaquopy/lib", "numpy.libs", "pillow.libs").map { File(dir, it) }
                }.filter { it.isDirectory }.forEach { ldParts.add(it.absolutePath) }
                env["LD_LIBRARY_PATH"] = ldParts.joinToString(File.pathSeparator)
                env["MAAFW_BINARY_PATH"] = libraryDirectory
                env["PYTHONUNBUFFERED"] = "1"
                env["HOME"] = workDir.absolutePath
                env["TMPDIR"] = tmpDir.absolutePath

                report("正在启动 Python Agent（$entryRel）…")
                val proc = pb.start()
                process = proc

                val ansiRegex = Regex("\u001B\\[[;\\d]*[ -/]*[@-~]")
                val recentLogs = java.util.Collections.synchronizedList(ArrayList<String>())
                Thread {
                    runCatching {
                        proc.inputStream.bufferedReader().useLines { lines ->
                            lines.forEach { rawLine ->
                                val trimmed = rawLine.replace(ansiRegex, "").trim()
                                if (trimmed.isNotEmpty()) {
                                    synchronized(recentLogs) {
                                        if (recentLogs.size >= 15) recentLogs.removeAt(0)
                                        recentLogs.add(trimmed.take(240))
                                    }
                                    if (trimmed.contains("ERROR", true) ||
                                        trimmed.contains("Traceback", true) ||
                                        trimmed.contains("ImportError", true) ||
                                        trimmed.contains("ModuleNotFoundError", true) ||
                                        trimmed.contains("导入模块失败") ||
                                        trimmed.contains("AgentServer", true)
                                    ) {
                                        report("Agent · ${trimmed.take(200)}")
                                    }
                                }
                            }
                        }
                    }
                }.apply { isDaemon = true; start() }

                val deadline = System.currentTimeMillis() + 26_000L
                val connectResult = AtomicReference<Boolean?>(null)
                connectFinished.set(false)
                val connectThread = Thread {
                    try {
                        val ok = runCatching { agentNative.MaaAgentClientConnect(client).toInt() != 0 }.getOrDefault(false)
                        connectResult.set(ok)
                    } finally {
                        connectFinished.set(true)
                        if (abandoned.get()) {
                            destroyClientOnce()
                        }
                    }
                }.apply { isDaemon = true; start() }

                var earlyExitCode: Int? = null
                var timedOut = false
                while (connectResult.get() == null) {
                    if (!proc.isAlive) {
                        earlyExitCode = runCatching { proc.exitValue() }.getOrDefault(-1)
                        Thread.sleep(250)
                        break
                    }
                    if (System.currentTimeMillis() >= deadline) {
                        timedOut = true
                        break
                    }
                    Thread.sleep(100)
                }
                if (connectResult.get() != null) {
                    connectThread.join(1000)
                }

                val connected = connectResult.get() == true && earlyExitCode == null
                if (!connected) {
                    val tail = synchronized(recentLogs) { recentLogs.takeLast(6).joinToString(" | ") }
                    val detail = if (tail.isNotBlank()) "：$tail" else "（请检查脚本依赖或错误日志）"
                    val exitCode = earlyExitCode ?: if (!proc.isAlive) runCatching { proc.exitValue() }.getOrNull() else null
                    if (timedOut) {
                        error("连接 Python Agent 超时（25s）$detail")
                    }
                    if (exitCode != null) {
                        error("Python Agent 进程启动后退出（exit=$exitCode）$detail")
                    }
                    error("Python Agent 握手失败$detail")
                }
                runCatching { agentNative.MaaAgentClientSetTimeout(client, 60_000L) }
                report("Python Agent 已连接")
                val session = MaaAgentSession(agentNative, client, proc)
                activeSession.set(session)
                return session
            } catch (err: Throwable) {
                process?.let { killProcessTree(it) }
                abandoned.set(true)
                if (connectFinished.get()) {
                    destroyClientOnce()
                }
                throw err
            }
        }
    }

    override fun close() {
        activeSession.compareAndSet(this, null)
        runCatching { native.MaaAgentClientDisconnect(client) }
        runCatching {
            if (!process.waitFor(2, TimeUnit.SECONDS)) {
                killProcessTree(process)
            }
        }
        runCatching { native.MaaAgentClientDestroy(client) }
    }
}
