package dev.autohub.app

import com.sun.jna.Pointer
import com.sun.jna.ptr.ByteByReference
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.nio.ByteBuffer
import kotlin.math.roundToInt

internal const val COORDINATE_MARKER = "autohub-coordinates-v1.json"
private const val ADAPTIVE_RECOGNITION = "AutoHubCoordinatesRecognitionV1"
private const val ADAPTIVE_ACTION = "AutoHubCoordinatesActionV1"

internal data class CoordinateFrame(val width: Int, val height: Int) {
    val orientation get() = if (width > height) "landscape" else "portrait"
    val area get() = CoordinateBox(0, 0, width, height)

    companion object {
        fun fromPng(png: ByteArray): CoordinateFrame {
            val sizes = ByteBuffer.wrap(png, 16, 8)
            val width = sizes.int
            val height = sizes.int
            check(width in 1..8192 && height in 1..8192) { "截图尺寸无效" }
            val scale = 720.0 / minOf(width, height)
            return CoordinateFrame((width * scale).roundToInt(), (height * scale).roundToInt())
        }
    }
}

internal data class CoordinateBox(val x: Int, val y: Int, val width: Int, val height: Int) {
    fun point(values: JSONArray): JSONArray = JSONArray()
        .put(x + (width * values.getDouble(0)).roundToInt().coerceIn(0, width - 1))
        .put(y + (height * values.getDouble(1)).roundToInt().coerceIn(0, height - 1))

    fun region(values: JSONArray): JSONArray {
        val left = (width * values.getDouble(0)).roundToInt().coerceIn(0, width - 1)
        val top = (height * values.getDouble(1)).roundToInt().coerceIn(0, height - 1)
        val right = (width * (values.getDouble(0) + values.getDouble(2))).roundToInt().coerceIn(left + 1, width)
        val bottom = (height * (values.getDouble(1) + values.getDouble(3))).roundToInt().coerceIn(top + 1, height)
        return JSONArray().put(x + left).put(y + top).put(right - left).put(bottom - top)
    }

    fun intersect(frame: CoordinateFrame): CoordinateBox {
        val left = x.coerceIn(0, frame.width)
        val top = y.coerceIn(0, frame.height)
        val right = (x + width).coerceIn(0, frame.width)
        val bottom = (y + height).coerceIn(0, frame.height)
        check(right > left && bottom > top) { "识别框为空或已经移出可用画面" }
        return CoordinateBox(left, top, right - left, bottom - top)
    }
}

internal class AdaptiveCoordinates(
    private val maa: Maa,
    private val local: ShellController,
    private val report: (String) -> Unit,
) {
    private data class AdaptiveNode(val original: JSONObject, val coordinates: JSONObject, val helper: String?)
    private data class Hit(val box: CoordinateBox, val frame: CoordinateFrame)
    private val nodes = mutableMapOf<String, AdaptiveNode>()
    private val anchors = mutableMapOf<String, Hit>()
    private val issues = mutableMapOf<String, String>()
    private val actionFields = listOf("target", "begin", "end", "swipes", "duration")

    fun register(resource: Pointer) {
        check(maa.MaaResourceRegisterCustomRecognition(resource, ADAPTIVE_RECOGNITION, recognition, null).toInt() != 0 &&
            maa.MaaResourceRegisterCustomAction(resource, ADAPTIVE_ACTION, action, null).toInt() != 0) { "无法注册百分比坐标支持" }
    }

    fun prepare(root: File): Boolean {
        if (!File(root, COORDINATE_MARKER).isFile) return false
        val file = File(root, "pipeline/workflow.json")
        val pipeline = JSONObject(file.readText())
        val ids = pipeline.keys().asSequence().toList()
        var helperIndex = 0
        for (id in ids) {
            val step = pipeline.getJSONObject(id)
            val coordinates = step.optJSONObject("attach")?.optJSONObject("autohubCoordinates") ?: continue
            val original = JSONObject(step.toString())
            val roi = coordinates.optJSONObject("roi")
            val helper = if (roi != null) {
                var helperId: String
                do { helperId = "__autohub_coordinate_roi_${helperIndex++}" } while (pipeline.has(helperId))
                val source = JSONObject(original.toString())
                for (field in actionFields + listOf("next", "on_error", "attach", "timeout")) source.remove(field)
                source.put("action", "DoNothing")
                pipeline.put(helperId, source)
                step.put("recognition", "Custom").put("custom_recognition", ADAPTIVE_RECOGNITION)
                step.remove("inverse")
                helperId
            } else null
            if (coordinates.keys().asSequence().any { it != "roi" }) {
                actionFields.forEach(step::remove)
                step.put("action", "Custom").put("custom_action", ADAPTIVE_ACTION)
            }
            nodes[id] = AdaptiveNode(original, coordinates, helper)
        }
        check(nodes.isNotEmpty()) { "插件缺少百分比坐标配置" }
        file.writeText(pipeline.toString())
        return true
    }

    private fun box(pointer: Pointer) = CoordinateBox(maa.MaaRectGetX(pointer), maa.MaaRectGetY(pointer),
        maa.MaaRectGetW(pointer), maa.MaaRectGetH(pointer))

    private fun reference(id: String, point: JSONObject, frame: CoordinateFrame, self: CoordinateBox? = null): CoordinateBox {
        check(frame.orientation == point.getString("orientation")) { "屏幕方向与取点截图不同" }
        return when (point.getString("mode")) {
            "screen" -> frame.area
            "anchor" -> {
                val anchor = point.getString("anchor")
                if (anchor == id) checkNotNull(self) { "当前节点没有识别框" }.intersect(frame)
                else {
                    val hit = checkNotNull(anchors[anchor]) { "参照节点「$anchor」尚未识别命中" }
                    check(hit.frame == frame) { "参照节点「$anchor」命中后截图尺寸发生变化" }
                    hit.box.intersect(frame)
                }
            }
            else -> error("未知的百分比坐标模式")
        }
    }

    private fun attempt(id: String, block: () -> Byte): Byte = try {
        block().also { issues.remove(id) }
    } catch (error: Exception) {
        val message = error.message ?: "百分比坐标换算失败"
        if (issues.put(id, message) != message) report("节点「$id」· $message")
        0
    }

    val recognition = CustomRecognition { context, _, node, _, _, image, _, _, outBox, detail ->
        val id = node.getString(0, "UTF-8")
        attempt(id) {
            val config = nodes.getValue(id)
            val point = config.coordinates.getJSONObject("roi")
            val frame = CoordinateFrame(maa.MaaImageBufferWidth(image), maa.MaaImageBufferHeight(image))
            check(frame.width > 0 && frame.height > 0) { "截图为空" }
            val region = reference(id, point, frame).region(point.getJSONArray("values"))
            val helper = checkNotNull(config.helper)
            val override = JSONObject().put(helper, JSONObject().put("roi", region))
            val result = maa.MaaContextRunRecognition(context, helper, override.toString(), image)
            val hit = ByteByReference()
            if (result == 0L || maa.MaaTaskerGetRecognitionDetail(
                    maa.MaaContextGetTasker(context), result, null, null, hit, outBox, detail, null, null
                ).toInt() == 0) 0 else hit.value
        }
    }

    val action = CustomAction { context, _, node, _, _, _, recognized, _ ->
        runAction(context, node.getString(0, "UTF-8"), recognized)
    }

    fun runAction(context: Pointer, id: String, recognized: Pointer): Byte =
        attempt(id) {
            val config = nodes.getValue(id)
            val tasker = maa.MaaContextGetTasker(context)
            val controller = maa.MaaTaskerGetController(tasker)
            val previousFrame = local.frame
            val capture = maa.MaaControllerPostScreencap(controller)
            check(capture != 0L && maa.MaaControllerWait(controller, capture) == 3000) { local.failure ?: "无法获取当前截图尺寸" }
            val frame = checkNotNull(local.frame) { "无法读取当前截图尺寸" }
            val positions = JSONObject()
            for (field in actionFields) config.original.opt(field)?.let { positions.put(field, it) }
            val originalTracks = positions.optJSONArray("swipes")
            positions.remove("swipes")
            if (originalTracks != null) positions.put("swipes", JSONArray(originalTracks.toString()))
            for (key in config.coordinates.keys()) {
                if (key == "roi") continue
                val position = config.coordinates.getJSONObject(key)
                if (position.optString("anchor") == id) check(previousFrame == frame) { "识别后截图尺寸发生变化" }
                val point = reference(id, position, frame, box(recognized)).point(position.getJSONArray("values"))
                if (key.startsWith("swipes.")) {
                    val parts = key.split('.')
                    positions.getJSONArray("swipes").getJSONObject(parts[1].toInt()).put(parts[2], point)
                } else positions.put(key, point)
            }
            val result = maa.MaaContextRunActionDirect(context, config.original.getString("action"),
                positions.toString(), recognized, "{}")
            val success = ByteByReference()
            check(result != 0L && maa.MaaTaskerGetActionDetail(tasker, result, null, null, null, success, null).toInt() != 0 &&
                success.value.toInt() != 0) { local.failure ?: "换算后的动作执行失败" }
            1
        }
    fun remember(context: Pointer, message: String, details: String) {
        if (message != "Node.PipelineNode.Succeeded" && message != "Node.PipelineNode.Failed") return
        val node = JSONObject(details).optJSONObject("node_details") ?: return
        val id = node.optString("name")
        if (id.isBlank() || node.optLong("reco_id") == 0L) return
        val frame = local.frame ?: return
        val pointer = maa.MaaRectCreate() ?: return
        try {
            val hit = ByteByReference()
            if (maa.MaaTaskerGetRecognitionDetail(maa.MaaContextGetTasker(context), node.getLong("reco_id"),
                    null, null, hit, pointer, null, null, null).toInt() != 0 && hit.value.toInt() != 0) {
                anchors[id] = Hit(box(pointer), frame)
            }
        } finally {
            maa.MaaRectDestroy(pointer)
        }
    }
}
