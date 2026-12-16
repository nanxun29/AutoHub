package dev.autohub.app

import android.content.res.AssetFileDescriptor
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Base64
import com.sun.jna.Native
import com.sun.jna.NativeLibrary
import com.sun.jna.Pointer
import com.sun.jna.ptr.ByteByReference
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.OutputStream
import java.util.concurrent.atomic.AtomicLong
import kotlin.math.roundToInt

private const val MAA_SUCCEEDED = 3000

internal fun captureOcrSnapshot(work: File, ocr: AssetFileDescriptor, libraryDirectory: String, output: OutputStream) {
    val png = captureScreen(work, 32L * 1024 * 1024)
    val bitmap = checkNotNull(BitmapFactory.decodeByteArray(png, 0, png.size)) { "无法解码实机画面" }
    val width = bitmap.width
    val height = bitmap.height
    val jpeg = ByteArrayOutputStream()
    try {
        val scale = minOf(1f, 960f / maxOf(width, height))
        val scaled = Bitmap.createScaledBitmap(
            bitmap,
            (width * scale).roundToInt().coerceAtLeast(1),
            (height * scale).roundToInt().coerceAtLeast(1),
            true,
        )
        try {
            check(scaled.compress(Bitmap.CompressFormat.JPEG, 67, jpeg)) { "无法压缩预览画面" }
        } finally {
            if (scaled !== bitmap) scaled.recycle()
        }
    } finally {
        bitmap.recycle()
    }
    check(jpeg.size() <= 512 * 1024) { "实机画面超出大小限制" }

    prepareOCR(ocr, work)
    val pipelineDir = File(work, "pipeline").apply { mkdirs() }
    File(pipelineDir, "ocr.json").writeText(
        """{"AutoHubOCRPreview":{"recognition":"OCR","threshold":0.0,"action":"DoNothing"}}""",
    )

    val library = File(libraryDirectory, "libMaaFramework.so")
    check(library.isFile) { "APK 缺少 MaaFramework ARM64 原生库" }
    System.setProperty("jna.boot.library.path", libraryDirectory)
    NativeLibrary.addSearchPath("MaaFramework", libraryDirectory)
    val maa = Native.load(library.absolutePath, Maa::class.java)
    val resource = checkNotNull(maa.MaaResourceCreate()) { "无法初始化 Maa 资源" }
    val callbacks = ShellControllerCallbacks().apply {
        connect = ShellControllerCallbacks.Check { 1 }
        connected = ShellControllerCallbacks.Check { 1 }
        uuid = ShellControllerCallbacks.Write { _, buffer -> maa.MaaStringBufferSet(buffer, "autohub-ocr") }
        features = ShellControllerCallbacks.Features { 3L }
        screencap = ShellControllerCallbacks.Write { _, buffer ->
            if (maa.MaaImageBufferSetEncoded(buffer, png, png.size.toLong()).toInt() != 0) 1 else 0
        }
        startApp = ShellControllerCallbacks.Text { _, _ -> 0 }
        stopApp = ShellControllerCallbacks.Text { _, _ -> 0 }
        click = ShellControllerCallbacks.Point { _, _, _ -> 0 }
        swipe = ShellControllerCallbacks.Swipe { _, _, _, _, _, _ -> 0 }
        touchDown = ShellControllerCallbacks.Touch { _, _, _, _, _ -> 0 }
        touchMove = ShellControllerCallbacks.Touch { _, _, _, _, _ -> 0 }
        touchUp = ShellControllerCallbacks.Code { _, _ -> 0 }
        clickKey = ShellControllerCallbacks.Code { _, _ -> 0 }
        inputText = ShellControllerCallbacks.Text { _, _ -> 0 }
        keyDown = ShellControllerCallbacks.Code { _, _ -> 0 }
        keyUp = ShellControllerCallbacks.Code { _, _ -> 0 }
        scroll = ShellControllerCallbacks.Point { _, _, _ -> 0 }
        relativeMove = ShellControllerCallbacks.Point { _, _, _ -> 0 }
        shell = ShellControllerCallbacks.Shell { _, _, _, _ -> 0 }
        inactive = ShellControllerCallbacks.Check { 1 }
        info = ShellControllerCallbacks.Write { _, buffer -> maa.MaaStringBufferSet(buffer, "{\"type\":\"autohub_ocr\"}") }
    }
    var controller: Pointer? = null
    var tasker: Pointer? = null
    val detailBuf = checkNotNull(maa.MaaStringBufferCreate()) { "无法创建结果缓冲区" }
    val box = checkNotNull(maa.MaaRectCreate()) { "无法创建坐标缓冲区" }
    val recoId = AtomicLong(0L)
    val sink = MaaEventSink { _, event, details, _ ->
        if ((event == "Node.Recognition.Succeeded" || event == "Node.Recognition.Failed") && details != null) {
            runCatching {
                val id = JSONObject(details).optLong("reco_id")
                if (id > 0L) recoId.set(id)
            }
        }
    }
    try {
        val bundle = maa.MaaResourcePostBundle(resource, work.absolutePath)
        check(bundle != 0L && maa.MaaResourceWait(resource, bundle) == MAA_SUCCEEDED) { "加载 OCR 模型失败" }
        controller = checkNotNull(maa.MaaCustomControllerCreate(callbacks, null)) { "无法创建 OCR 控制器" }
        val conn = maa.MaaControllerPostConnection(controller)
        check(conn != 0L && maa.MaaControllerWait(controller, conn) == MAA_SUCCEEDED) { "连接 OCR 控制器失败" }
        tasker = checkNotNull(maa.MaaTaskerCreate()) { "无法创建 OCR 执行器" }
        check(maa.MaaTaskerBindResource(tasker, resource).toInt() != 0 && maa.MaaTaskerBindController(tasker, controller).toInt() != 0) {
            "无法绑定 OCR 资源"
        }
        check(maa.MaaTaskerAddContextSink(tasker, sink, null) > 0L) { "无法订阅 OCR 事件" }
        val task = maa.MaaTaskerPostTask(tasker, "AutoHubOCRPreview", "{}")
        check(task != 0L) { "启动 OCR 识别失败" }
        maa.MaaTaskerWait(tasker, task)

        val items = JSONArray()
        val id = recoId.get()
        if (id > 0L) {
            val hit = ByteByReference()
            if (maa.MaaTaskerGetRecognitionDetail(tasker, id, null, null, hit, box, detailBuf, null, null).toInt() != 0) {
                val raw = maa.MaaStringBufferGet(detailBuf)?.getString(0, "UTF-8").orEmpty()
                val detail = runCatching { JSONObject(raw) }.getOrNull()
                val all = detail?.optJSONArray("all")
                if (all != null) {
                    val count = minOf(all.length(), 500)
                    for (i in 0 until count) {
                        val entry = all.optJSONObject(i) ?: continue
                        val b = entry.optJSONArray("box") ?: continue
                        if (b.length() < 4) continue
                        val x0 = b.optInt(0).coerceIn(0, (width - 1).coerceAtLeast(0))
                        val y0 = b.optInt(1).coerceIn(0, (height - 1).coerceAtLeast(0))
                        val x1 = (b.optInt(0) + b.optInt(2)).coerceIn(x0 + 1, width)
                        val y1 = (b.optInt(1) + b.optInt(3)).coerceIn(y0 + 1, height)
                        items.put(
                            JSONObject()
                                .put("text", entry.optString("text"))
                                .put("score", entry.optDouble("score", 0.0))
                                .put("bounds", JSONArray(listOf(x0, y0, x1, y1))),
                        )
                    }
                }
            }
        }
        val payload = JSONObject()
            .put("width", width)
            .put("height", height)
            .put("rotation", 0)
            .put("image", Base64.encodeToString(jpeg.toByteArray(), Base64.NO_WRAP))
            .put("items", items)
            .toString()
            .toByteArray(Charsets.UTF_8)
        check(payload.size <= 2 * 1024 * 1024) { "OCR 快照超出大小限制" }
        output.write(payload)
    } finally {
        tasker?.let(maa::MaaTaskerDestroy)
        controller?.let(maa::MaaControllerDestroy)
        maa.MaaRectDestroy(box)
        maa.MaaStringBufferDestroy(detailBuf)
        maa.MaaResourceDestroy(resource)
        java.lang.ref.Reference.reachabilityFence(callbacks)
        java.lang.ref.Reference.reachabilityFence(sink)
    }
}
