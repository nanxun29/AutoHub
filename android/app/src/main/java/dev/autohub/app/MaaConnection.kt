package dev.autohub.app

import android.content.ComponentName
import android.content.Context
import android.content.ServiceConnection
import android.content.pm.PackageManager
import android.os.IBinder
import android.os.ParcelFileDescriptor
import android.os.DeadObjectException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.TimeoutCancellationException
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

    fun authorized(): Boolean = runCatching { Shizuku.pingBinder() && Shizuku.checkSelfPermission() == PackageManager.PERMISSION_GRANTED }.getOrDefault(false)

    fun requestPermission() {
        check(Shizuku.pingBinder()) { "请先启动 Shizuku" }
        if (!authorized()) Shizuku.requestPermission(100)
    }

    private val binding = Mutex()

    private suspend fun connect(): IMaaService = binding.withLock {
        service?.takeIf { it.asBinder().isBinderAlive }?.let { return@withLock it }
        check(authorized()) { "Shizuku 未连接或未授权" }
        val ready = CompletableDeferred<IMaaService>()
        val connection = object : ServiceConnection {
            override fun onServiceConnected(name: ComponentName, binder: IBinder) {
                val connected = IMaaService.Stub.asInterface(binder)
                service = connected
                ready.complete(connected)
            }
            override fun onServiceDisconnected(name: ComponentName) { service = null }
        }
        Shizuku.bindUserService(args, connection)
        try { withTimeout(12000) { ready.await() } }
        catch (failure: TimeoutCancellationException) {
            runCatching { Shizuku.unbindUserService(args, connection, true) }
            error("连接 Shizuku 执行服务超时")
        }
        catch (failure: Exception) { runCatching { Shizuku.unbindUserService(args, connection, true) }; throw failure }
    }

    suspend fun run(archive: File, entry: String, stopped: () -> Boolean, intervention: IMaaIntervention, onProgress: (String) -> Unit) {
        onProgress("正在连接 Shizuku 执行服务")
        val runner = connect()
        check(!stopped()) { "任务已停止" }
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
                    error("Shizuku 执行服务已断开")
                }
                check(error.isEmpty()) { error }
            }
        }
    }

    fun stop() { service?.stop() }

    suspend fun preview(destination: File): org.json.JSONObject {
        val runner = connect()
        return ParcelFileDescriptor.open(destination, ParcelFileDescriptor.MODE_WRITE_ONLY or ParcelFileDescriptor.MODE_TRUNCATE).use {
            val info = runner.preview(it)
            check(info.isNotEmpty()) { "无法抓取设备画面" }
            org.json.JSONObject(info)
        }
    }

    suspend fun widgetSnapshot(): ByteArray = coroutineScope {
        val runner = connect()
        val (source, destination) = ParcelFileDescriptor.createPipe()
        val result = async(Dispatchers.IO) {
            ParcelFileDescriptor.AutoCloseInputStream(source).use { input ->
                input.readNBytes(2 * 1024 * 1024 + 1).also {
                    check(it.size <= 2 * 1024 * 1024) { "控件快照超出大小限制" }
                }
            }
        }
        val error = destination.use { runner.widgetSnapshot(it) }
        check(error.isEmpty()) { error }
        result.await()
    }

    suspend fun screenshot(destination: File) {
        val runner = connect()
        ParcelFileDescriptor.open(destination, ParcelFileDescriptor.MODE_WRITE_ONLY or ParcelFileDescriptor.MODE_TRUNCATE).use {
            val error = runner.screenshot(it)
            check(error.isEmpty()) { error }
        }
    }
}
