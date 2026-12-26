package dev.autohub.app

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.MultiFormatReader
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer
import java.io.InputStream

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

    fun decodeSampledBitmapFromFile(path: String, maxDim: Int = 1600): Bitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(path, bounds)
        val opts = BitmapFactory.Options().apply {
            inSampleSize = computeInSampleSize(bounds.outWidth, bounds.outHeight, maxDim)
        }
        return runCatching { BitmapFactory.decodeFile(path, opts) }.getOrNull()
    }

    fun decodeSampledBitmapFromStream(openStream: () -> InputStream?, maxDim: Int = 1600): Bitmap? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        openStream()?.use { BitmapFactory.decodeStream(it, null, bounds) }
        val opts = BitmapFactory.Options().apply {
            inSampleSize = computeInSampleSize(bounds.outWidth, bounds.outHeight, maxDim)
        }
        return runCatching {
            openStream()?.use { BitmapFactory.decodeStream(it, null, opts) }
        }.getOrNull()
    }

    private fun computeInSampleSize(width: Int, height: Int, maxDim: Int): Int {
        var sample = 1
        var w = width
        var h = height
        while (w > maxDim * 2 || h > maxDim * 2) {
            w /= 2
            h /= 2
            sample *= 2
        }
        return sample.coerceAtLeast(1)
    }

    fun decodeQrFromBitmap(bitmap: Bitmap): String? {
        val hints = mapOf(DecodeHintType.TRY_HARDER to true)
        val reader = MultiFormatReader()
        val scaled = buildScaledDown(bitmap)
        try {
            val candidates = if (scaled != null) listOf(bitmap, scaled) else listOf(bitmap)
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
        } finally {
            scaled?.recycle()
        }
    }

    private fun buildScaledDown(bitmap: Bitmap): Bitmap? {
        val maxDim = maxOf(bitmap.width, bitmap.height)
        if (maxDim <= 1024) return null
        val scale = 1024f / maxDim.toFloat()
        val w = (bitmap.width * scale).toInt().coerceAtLeast(1)
        val h = (bitmap.height * scale).toInt().coerceAtLeast(1)
        return Bitmap.createScaledBitmap(bitmap, w, h, true)
    }
}
