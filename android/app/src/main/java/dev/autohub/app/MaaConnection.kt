package dev.autohub.app

import android.content.ComponentName
import android.content.Intent
import com.topjohnwu.superuser.Shell
import com.topjohnwu.superuser.ipc.RootService
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.withContext
import android.content.Context
import android.content.ServiceConnection
import android.content.pm.PackageManager
import android.os.IBinder
import android.os.ParcelFileDescriptor
import android.os.DeadObjectException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.TimeoutCancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeout
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import rikka.shizuku.Shizuku
import java.io.File
import java.util.zip.ZipFile

class MaaConnection(private val context: Context) {
    @Volatile private var service: IMaaService? = null
    private val args = Shizuku.UserServiceArgs(ComponentName(context, MaaService::class.java))
        .processNameSuffix("maa").daemon(false).version(BuildConfig.VERSION_CODE)

    private val prefs = context.controllerPrefs
    val root = MutableStateFlow(prefs.getBoolean("root", false))
    val boot = MutableStateFlow(context.bootEnabled)
    val status = MutableStateFlow(if (root.value) ControllerStatus.DISCONNECTED else shizukuStatus())
    private val binding = Mutex()
    private val reconnectScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    @Volatile private var reconnectJob: Job? = null
    private var connection: ServiceConnection? = null
    private val name get() = if (root.value) "Root" else "Shizuku"

    init {
        // One MaaConnection per application, not per activity.
        Shizuku.addBinderReceivedListener { refreshStatus() }
        Shizuku.addBinderDeadListener { refreshStatus() }
        Shizuku.addRequestPermissionResultListener { code, result ->
            if (!root.value && code == 100) {
                status.value = if (result == PackageManager.PERMISSION_GRANTED) ControllerStatus.GRANTED else ControllerStatus.DENIED
            }
        }
    }

    private fun shizukuStatus() = runCatching {
        shizukuPermission(Shizuku.pingBinder()) {
            Shizuku.checkSelfPermission() == PackageManager.PERMISSION_GRANTED
        }
    }.getOrDefault(ControllerStatus.DISCONNECTED)

    fun refreshStatus() {
        if (!root.value) status.value = shizukuStatus()
    }

    fun setBoot(enabled: Boolean) {
        boot.value = enabled && root.value && status.value == ControllerStatus.GRANTED
        prefs.edit().putBoolean("boot", boot.value).apply()
        if (boot.value) {
            val pkg = context.packageName
            Shell.cmd(
                "cmd deviceidle whitelist +$pkg",
                "appops set $pkg RUN_IN_BACKGROUND allow",
                "appops set $pkg RUN_ANY_IN_BACKGROUND allow",
                "appops set $pkg START_FOREGROUND allow",
            ).submit()
        }
    }

    // All binding changes and callbacks run on the main thread.
    fun selectRoot(enabled: Boolean) {
        if (root.value == enabled) return
        check(!binding.isLocked) { "正在连接执行服务" }
        reconnectJob?.cancel()
        disconnect()
        root.value = enabled
        prefs.edit().putBoolean("root", enabled).remove("approved").apply()
        if (!enabled) setBoot(false)
        status.value = if (enabled) ControllerStatus.UNAUTHORIZED else shizukuStatus()
    }

    suspend fun requestPermission() {
        if (root.value) {
            connect(userRequest = true)
        } else {
            refreshStatus()
            check(Shizuku.pingBinder()) { "请先启动 Shizuku" }
            if (status.value != ControllerStatus.GRANTED) Shizuku.requestPermission(100)
        }
    }

    private fun disconnect() {
        val old = connection ?: return
        connection = null
        service = null
        runCatching {
            if (root.value) RootService.unbind(old)
            else Shizuku.unbindUserService(args, old, true)
        }
    }

    suspend fun requireAuthorization() {
        if (root.value) connect()
        else check(shizukuStatus() == ControllerStatus.GRANTED) { "Shizuku 未连接或未授权" }
    }

    private fun ensureRootShell(): Boolean {
        val cached = Shell.getCachedShell()
        if (cached != null) {
            if (cached.isAlive && cached.isRoot) return true
            runCatching { cached.close() }
        }
        val fresh = Shell.getShell()
        return fresh.isRoot.also { if (!it) runCatching { fresh.close() } }
    }

    private fun scheduleRootReconnect() {
        if (!root.value || !prefs.getBoolean("approved", false)) return
        if (reconnectJob?.isActive == true) return
        reconnectJob = reconnectScope.launch {
            delay(1500)
            runCatching { restoreRoot() }
        }
    }

    suspend fun restoreRoot() {
        if (!root.value || !prefs.getBoolean("approved", false)) return
        var lastError: Exception? = null
        repeat(3) { attempt ->
            try {
                connect(userRequest = false)
                return
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Exception) {
                lastError = e
                if (attempt < 2) delay(3000)
            }
        }
        lastError?.let { throw it }
    }

    private suspend fun connect(userRequest: Boolean = false): IMaaService = withContext(Dispatchers.Main.immediate) {
        binding.withLock {
            if (!root.value) check(shizukuStatus() == ControllerStatus.GRANTED) { "Shizuku 未连接或未授权" }
            service?.takeIf { it.asBinder().isBinderAlive }?.let { return@withLock it }
            disconnect()
            val ready = CompletableDeferred<IMaaService>()
            val client = object : ServiceConnection {
                override fun onServiceConnected(component: ComponentName, binder: IBinder) {
                    if (connection !== this) return
                    val connected = IMaaService.Stub.asInterface(binder)
                    service = connected
                    status.value = ControllerStatus.GRANTED
                    ready.complete(connected)
                }
                override fun onServiceDisconnected(component: ComponentName) {
                    if (connection !== this) return
                    service = null
                    status.value = ControllerStatus.DISCONNECTED
                    ready.completeExceptionally(IllegalStateException("$name 服务已断开"))
                    scheduleRootReconnect()
                }
            }
            try {
                withTimeout(30000) {
                    if (root.value) {
                        check(userRequest || prefs.getBoolean("approved", false)) { "请先在首页申请 Root 授权" }
                        status.value = ControllerStatus.WAITING
                        val granted = withContext(Dispatchers.IO) { ensureRootShell() }
                        check(granted) { "Root 未授权或设备不支持 Root" }
                    }
                    connection = client
                    if (root.value) RootService.bind(Intent(context, RootController::class.java), client)
                    else Shizuku.bindUserService(args, client)
                    ready.await().also {
                        if (root.value) prefs.edit().putBoolean("approved", true).apply()
                    }
                }
            } catch (e: Exception) {
                disconnect()
                if (root.value) {
                    // Never wipe `approved` on transient background disconnects/timeouts;
                    // only user switching back to Shizuku clears it.
                    status.value = if (e is TimeoutCancellationException) ControllerStatus.TIMEOUT else ControllerStatus.FAILED
                }
                if (e is TimeoutCancellationException) error("连接 $name 执行服务超时")
                throw e
            }
        }
    }

    private suspend fun <T> withService(block: suspend (IMaaService) -> T): T {
        val runner = connect()
        return try {
            block(runner)
        } catch (_: DeadObjectException) {
            if (service === runner) service = null
            val reconnected = connect()
            block(reconnected)
        }
    }

    suspend fun run(archive: File, entry: String, stopped: () -> Boolean, intervention: IMaaIntervention, onProgress: (String) -> Unit) {
        onProgress("正在连接 $name 执行服务")
        val runner = connect()
        check(!stopped()) { "任务已停止" }
        val hasAgent = runCatching { ZipFile(archive).use { it.getEntry(AGENT_MARKER) != null } }.getOrDefault(false)
        if (hasAgent) {
            val pyDir = PythonRuntime.ensureExtracted(context, onProgress)
            runner.setPythonDirectory(pyDir.absolutePath)
        } else {
            runCatching { runner.setPythonDirectory("") }
        }
        val comment = runCatching { ZipFile(archive).use { it.comment.orEmpty() } }.getOrDefault("")
        val labels = comment.takeIf { it.startsWith(NODE_LABELS_PREFIX) }.orEmpty()
        val progress = object : IMaaProgress.Stub() {
            override fun report(message: String) { onProgress(message) }
        }
        ParcelFileDescriptor.open(archive, ParcelFileDescriptor.MODE_READ_ONLY).use { file ->
            context.assets.openFd("maa-ocr/zh-cn.ocrpack").use { ocr ->
                check(!stopped()) { "任务已停止" }
                val error = try {
                    runner.execute(file, ocr, entry, context.applicationInfo.nativeLibraryDir, labels, progress, intervention)
                } catch (_: DeadObjectException) {
                    if (service === runner) service = null
                    scheduleRootReconnect()
                    error("$name 执行服务已断开")
                }
                check(error.isEmpty()) { error }
            }
        }
    }

    fun stop() { service?.stop() }

    fun cancelRemoteAction(id: String = "") {
        runCatching { service?.cancelRemoteAction(id) }
    }

    suspend fun preview(destination: File): org.json.JSONObject = withService { runner ->
        ParcelFileDescriptor.open(destination, ParcelFileDescriptor.MODE_WRITE_ONLY or ParcelFileDescriptor.MODE_TRUNCATE).use {
            val info = runner.preview(it)
            check(info.isNotEmpty()) { "无法抓取设备画面" }
            org.json.JSONObject(info)
        }
    }

    suspend fun localSteps(target: String): String = withContext(Dispatchers.IO) {
        withService { it.localSteps(target) }
    }

    suspend fun widgetSnapshot(): ByteArray = withService { runner ->
        coroutineScope {
            val (source, destination) = ParcelFileDescriptor.createPipe()
            val result = async(Dispatchers.IO) {
                ParcelFileDescriptor.AutoCloseInputStream(source).use { input ->
                    input.readSnapshot("控件")
                }
            }
            val error = destination.use { runner.widgetSnapshot(it) }
            check(error.isEmpty()) { error }
            result.await()
        }
    }

    suspend fun ocrSnapshot(): ByteArray = withService { runner ->
        coroutineScope {
            val (source, destination) = ParcelFileDescriptor.createPipe()
            val result = async(Dispatchers.IO) {
                ParcelFileDescriptor.AutoCloseInputStream(source).use { input ->
                    input.readSnapshot("OCR ")
                }
            }
            val error = context.assets.openFd("maa-ocr/zh-cn.ocrpack").use { ocr ->
                destination.use { runner.ocrSnapshot(it, ocr, context.applicationInfo.nativeLibraryDir) }
            }
            check(error.isEmpty()) { error }
            result.await()
        }
    }

    suspend fun screenshot(destination: File) = withService { runner ->
        ParcelFileDescriptor.open(destination, ParcelFileDescriptor.MODE_WRITE_ONLY or ParcelFileDescriptor.MODE_TRUNCATE).use {
            val error = runner.screenshot(it)
            check(error.isEmpty()) { error }
        }
    }

    suspend fun remoteAction(payloadJson: String): String = withContext(Dispatchers.IO) {
        withService { runner ->
            val resp = runner.remoteAction(payloadJson)
            if (resp.isEmpty()) ""
            else if (resp.startsWith("OK:")) resp.substring(3)
            else error(resp)
        }
    }
}
