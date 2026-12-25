package dev.autohub.app

import android.graphics.Bitmap
import android.net.Uri
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.MultiFormatReader
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer

data class PairingQrPayload(
    val address: String,
    val code: String
)

object QrScanner {
    fun parsePairingQr(raw: String): PairingQrPayload? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty()) return null
        val uri = runCatching { Uri.parse(trimmed) }.getOrNull() ?: return null
        if (!uri.scheme.equals("autohub", ignoreCase = true) ||
            !uri.host.equals("pair", ignoreCase = true)
        ) {
            return null
        }
        val url = uri.getQueryParameter("url")?.trim().orEmpty()
        val code = uri.getQueryParameter("code")?.trim().orEmpty()
        if (url.isEmpty() || !code.matches(Regex("^\\d{6}$"))) {
            return null
        }
        return PairingQrPayload(address = url, code = code)
    }

    fun decodeQrFromBitmap(bitmap: Bitmap): String? {
        val candidates = listOf(bitmap) + buildScaledDown(bitmap)
        val hints = mapOf(DecodeHintType.TRY_HARDER to true)
        val reader = MultiFormatReader()
        for (bmp in candidates) {
            val width = bmp.width
            val height = bmp.height
            if (width <= 0 || height <= 0) continue
            val pixels = IntArray(width * height)
            bmp.getPixels(pixels, 0, width, 0, 0, width, height)
            val source = RGBLuminanceSource(width, height, pixels)
            val binaryBitmap = BinaryBitmap(HybridBinarizer(source))
            val text = runCatching { reader.decode(binaryBitmap, hints).text }.getOrNull()
            if (!text.isNullOrBlank()) {
                return text
            }
        }
        return null
    }

    private fun buildScaledDown(bitmap: Bitmap): List<Bitmap> {
        val maxDim = maxOf(bitmap.width, bitmap.height)
        if (maxDim <= 1024) return emptyList()
        val scale = 1024f / maxDim.toFloat()
        val w = (bitmap.width * scale).toInt().coerceAtLeast(1)
        val h = (bitmap.height * scale).toInt().coerceAtLeast(1)
        return listOf(Bitmap.createScaledBitmap(bitmap, w, h, true))
    }
}
