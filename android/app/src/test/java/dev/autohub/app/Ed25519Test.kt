package dev.autohub.app

import org.junit.Test

class Ed25519Test {
    @Test fun verifiesRfc8032VectorsAndRejectsTampering() {
        val vectors = listOf(
            Triple(
                "MCowBQYDK2VwAyEA11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo=",
                byteArrayOf(),
                "5VZDAMNgrHKQhuLMgG6CioSHfx645dl02HPgZSJJAVVfuIIVkKM7rMYeOXAc+bRr0lv18FlbviRlUUFDjnoQCw==",
            ),
            Triple(
                "MCowBQYDK2VwAyEAPUAXw+hDiVqStwqnTRt+vJyYLM8uxJaMwM1V8Sr0Zgw=",
                byteArrayOf(0x72),
                "kqAJqfDUyrhyDoILX2QlQKKye1QWUD+Ps3YiI+vbadoIWsHkPhWZbkWPNhPQ8R2MOHsurrQwKu6wDSkWErsMAA==",
            ),
            Triple(
                "MCowBQYDK2VwAyEA/FHNjmIYoaONpH7QAjDwWAgW7RO6MwOsXeuRFUiQgCU=",
                byteArrayOf(0xaf.toByte(), 0x82.toByte()),
                "YpHWV97sJAJIJ+acOr4BowzlSKKEdDpEXjaA19taw6wY/5tTjRbykK5n92CYTcZZSnwV6XFu0o3AJ77O6h7ECg==",
            ),
        )

        for ((publicKey, message, signature) in vectors) {
            val verifier = Ed25519Verifier(publicKey, signature)
            for (index in message.indices) {
                verifier.update(message, index, 1)
            }
            check(verifier.verify())

            val tampered = Ed25519Verifier(publicKey, signature)
            tampered.update(message, 0, message.size)
            tampered.update(byteArrayOf(0), 0, 1)
            check(!tampered.verify())
        }
    }

    @Test fun rejectsMalformedPublicKeyAndInvalidSignatures() {
        check(runCatching { Ed25519Verifier("not-a-valid-key", "AAAA") }.isFailure)
        val validKey = "MCowBQYDK2VwAyEA11qYAYKxCrfVS/7TyWQHOg7hcvPapiMlrwIaaPcHURo="
        check(!Ed25519Verifier(validKey, "not-base64!").verify())
        check(!Ed25519Verifier(validKey, "AAAA").verify())
    }
}
