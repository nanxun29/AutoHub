package dev.autohub.app

import java.math.BigInteger
import java.security.MessageDigest
import java.util.Base64

internal class Ed25519Verifier(publicKeySpkiBase64: String, signatureBase64: String) {
    private val publicKey: ByteArray
    private val pointA: Point?
    private val pointR: Point?
    private val scalarS: BigInteger?
    private val digest: MessageDigest = MessageDigest.getInstance("SHA-512")
    private val validInputs: Boolean

    init {
        val spki = decodeBase64(publicKeySpkiBase64)
        require(spki != null && spki.size == SPKI_PREFIX.size + 32 && SPKI_PREFIX.indices.all { spki[it] == SPKI_PREFIX[it] }) {
            "插件签名公钥格式无效"
        }
        publicKey = spki.copyOfRange(SPKI_PREFIX.size, spki.size)
        val sig = decodeBase64(signatureBase64)
        val decodedA = decodePoint(publicKey)
        if (sig != null && sig.size == 64 && decodedA != null) {
            val rBytes = sig.copyOfRange(0, 32)
            val sBytes = sig.copyOfRange(32, 64)
            val s = littleEndianToBigInt(sBytes)
            val decodedR = decodePoint(rBytes)
            if (s < L && decodedR != null) {
                pointA = decodedA
                pointR = decodedR
                scalarS = s
                digest.update(rBytes)
                digest.update(publicKey)
                validInputs = true
            } else {
                pointA = null
                pointR = null
                scalarS = null
                validInputs = false
            }
        } else {
            pointA = null
            pointR = null
            scalarS = null
            validInputs = false
        }
    }

    fun update(buffer: ByteArray, offset: Int, length: Int) {
        if (validInputs) {
            digest.update(buffer, offset, length)
        }
    }

    fun verify(): Boolean {
        if (!validInputs) return false
        val a = pointA ?: return false
        val r = pointR ?: return false
        val s = scalarS ?: return false
        val k = littleEndianToBigInt(digest.digest()).mod(L)
        val lhs = scalarMult(BASE_POINT, s)
        val rhs = add(r, scalarMult(a, k))
        return pointEquals(lhs, rhs)
    }

    private data class Point(
        val x: BigInteger,
        val y: BigInteger,
        val z: BigInteger,
        val t: BigInteger,
    )

    private companion object {
        // RFC 8410 Ed25519 SubjectPublicKeyInfo DER header (12 bytes) before the 32-byte raw key.
        val SPKI_PREFIX = byteArrayOf(0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00)
        val TWO: BigInteger = BigInteger.valueOf(2)
        val P: BigInteger = BigInteger.ONE.shiftLeft(255).subtract(BigInteger.valueOf(19))
        val L: BigInteger = BigInteger.ONE.shiftLeft(252).add(BigInteger("27742317777372353535851937790883648493"))
        val D: BigInteger = BigInteger("52036cee2b6ffe738cc740797779e89800700a4d4141d8ab75eb4dca135978a3", 16)
        val TWO_D: BigInteger = D.shiftLeft(1).mod(P)
        val SQRT_MINUS_1: BigInteger = BigInteger("2b8324804fc1df0b2b4d00993dfbd7a72f431806ad2fe478c4ee1b274a0ea0b0", 16)
        val P_MINUS_5_DIV_8: BigInteger = P.subtract(BigInteger.valueOf(5)).shiftRight(3)
        val BASE_X: BigInteger = BigInteger("216936d3cd6e53fec0a4e231fdd6dc5c692cc7609525a7b2c9562d608f25d51a", 16)
        val BASE_Y: BigInteger = BigInteger("6666666666666666666666666666666666666666666666666666666666666658", 16)
        val BASE_POINT = Point(BASE_X, BASE_Y, BigInteger.ONE, BASE_X.multiply(BASE_Y).mod(P))
        val IDENTITY = Point(BigInteger.ZERO, BigInteger.ONE, BigInteger.ONE, BigInteger.ZERO)

        fun decodeBase64(value: String): ByteArray? =
            runCatching { Base64.getDecoder().decode(value.trim()) }.getOrNull()

        fun littleEndianToBigInt(bytes: ByteArray): BigInteger =
            BigInteger(1, bytes.reversedArray())

        fun decodePoint(encoded: ByteArray): Point? {
            if (encoded.size != 32) return null
            val sign = (encoded[31].toInt() ushr 7) and 1
            val yBytes = encoded.copyOf()
            yBytes[31] = (yBytes[31].toInt() and 0x7F).toByte()
            val y = littleEndianToBigInt(yBytes)
            if (y >= P) return null
            val y2 = y.multiply(y).mod(P)
            val u = y2.subtract(BigInteger.ONE).mod(P)
            val v = D.multiply(y2).add(BigInteger.ONE).mod(P)
            val v3 = v.multiply(v).mod(P).multiply(v).mod(P)
            val v7 = v3.multiply(v3).mod(P).multiply(v).mod(P)
            var x = u.multiply(v3).mod(P)
                .multiply(u.multiply(v7).mod(P).modPow(P_MINUS_5_DIV_8, P))
                .mod(P)
            val vx2 = v.multiply(x).mod(P).multiply(x).mod(P)
            if (vx2 != u) {
                if (vx2 == P.subtract(u).mod(P)) {
                    x = x.multiply(SQRT_MINUS_1).mod(P)
                } else {
                    return null
                }
            }
            if (x == BigInteger.ZERO && sign == 1) return null
            if (x.testBit(0) != (sign == 1)) {
                x = P.subtract(x)
            }
            return Point(x, y, BigInteger.ONE, x.multiply(y).mod(P))
        }

        fun add(p1: Point, p2: Point): Point {
            val a = p1.y.subtract(p1.x).multiply(p2.y.subtract(p2.x)).mod(P)
            val b = p1.y.add(p1.x).multiply(p2.y.add(p2.x)).mod(P)
            val c = TWO_D.multiply(p1.t).mod(P).multiply(p2.t).mod(P)
            val d = TWO.multiply(p1.z).mod(P).multiply(p2.z).mod(P)
            val e = b.subtract(a).mod(P)
            val f = d.subtract(c).mod(P)
            val g = d.add(c).mod(P)
            val h = b.add(a).mod(P)
            return Point(
                e.multiply(f).mod(P),
                g.multiply(h).mod(P),
                f.multiply(g).mod(P),
                e.multiply(h).mod(P),
            )
        }

        fun scalarMult(point: Point, scalar: BigInteger): Point {
            var result = IDENTITY
            var current = point
            val bits = scalar.bitLength()
            for (i in 0 until bits) {
                if (scalar.testBit(i)) {
                    result = add(result, current)
                }
                current = add(current, current)
            }
            return result
        }

        fun pointEquals(p1: Point, p2: Point): Boolean =
            p1.x.multiply(p2.z).subtract(p2.x.multiply(p1.z)).mod(P) == BigInteger.ZERO &&
                p1.y.multiply(p2.z).subtract(p2.y.multiply(p1.z)).mod(P) == BigInteger.ZERO
    }
}
