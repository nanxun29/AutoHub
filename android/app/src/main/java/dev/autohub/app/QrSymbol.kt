package dev.autohub.app

import com.google.zxing.DecodeHintType
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.ResultPoint
import com.google.zxing.common.BitMatrix
import com.google.zxing.common.DetectorResult
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.multi.qrcode.detector.MultiDetector
import com.google.zxing.qrcode.decoder.Decoder

internal fun findQrSymbol(width: Int, height: Int, pixels: IntArray): BitMatrix? {
    val source = RGBLuminanceSource(width, height, pixels)
    val hints = mapOf(DecodeHintType.TRY_HARDER to true)
    val detected = listOf(source, source.invert()).flatMap { luminance ->
        runCatching { MultiDetector(HybridBinarizer(luminance).blackMatrix).detectMulti(hints).asList() }.getOrDefault(emptyList())
    }.filter { runCatching { Decoder().decode(it.bits.clone()) }.isSuccess }
    val unique = mutableListOf<DetectorResult>()
    for (symbol in detected) {
        if (unique.none { ResultPoint.distance(symbol.points[1], it.points[1]) < 6f }) unique.add(symbol)
    }
    return unique.singleOrNull()?.bits
}
