package dev.autohub.app

import com.google.zxing.BarcodeFormat
import com.google.zxing.qrcode.QRCodeWriter
import com.google.zxing.qrcode.decoder.Decoder
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class QrSymbolTest {
    private val width = 420
    private val height = 230
    private val pixels = IntArray(width * height) { 0xFFFFFFFF.toInt() }

    @Test fun detectsOneSymbolAndKeepsItsModules() {
        place("login-fixture", 60)
        val result = checkNotNull(findQrSymbol(width, height, pixels))
        assertEquals("login-fixture", Decoder().decode(result).text)
    }

    @Test fun rejectsAnAmbiguousCaptureIncludingInvertedCodes() {
        place("login-one", 5)
        place("login-two", 225, inverted = true)
        assertNull(findQrSymbol(width, height, pixels))
    }

    @Test fun rejectsAnEmptyFrame() {
        assertNull(findQrSymbol(width, height, pixels))
    }

    private fun place(content: String, startX: Int, inverted: Boolean = false) {
        val edge = 175
        val qr = QRCodeWriter().encode(content, BarcodeFormat.QR_CODE, edge, edge)
        for (y in 0 until edge) for (x in 0 until edge) {
            pixels[(y + 20) * width + x + startX] = if (qr[x, y] xor inverted) 0xFF000000.toInt() else 0xFFFFFFFF.toInt()
        }
    }
}
