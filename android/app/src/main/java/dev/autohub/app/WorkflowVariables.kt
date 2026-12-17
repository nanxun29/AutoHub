package dev.autohub.app

import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

internal const val SET_VAR_ACTION = "AutoHubSetVar"

internal class WorkflowVariables(
    private val nowMillis: () -> Long = System::currentTimeMillis,
) {
    private val values = ConcurrentHashMap<String, String>()

    fun set(name: String, value: String) {
        val key = name.trim()
        if (key.isNotEmpty()) values[key] = value
    }

    fun get(name: String): String? {
        val key = name.trim()
        values[key]?.let { return it }
        return when (key) {
            "date" -> SimpleDateFormat("yyyy-MM-dd", Locale.US).format(Date(nowMillis()))
            "time" -> SimpleDateFormat("HH:mm:ss", Locale.US).format(Date(nowMillis()))
            "timestamp" -> (nowMillis() / 1000L).toString()
            else -> null
        }
    }

    fun increment(name: String, deltaText: String): String {
        val key = name.trim()
        val delta = deltaText.trim().toLongOrNull() ?: 1L
        val current = values[key]?.trim()?.toLongOrNull() ?: 0L
        val next = (current + delta).toString()
        if (key.isNotEmpty()) values[key] = next
        return next
    }

    fun resolve(template: String, onMissing: ((String) -> Unit)? = null): String {
        if (!template.contains("{{")) return template
        return placeholderPattern.replace(template) { match ->
            val name = match.groupValues[1]
            val indexStr = match.groupValues[2]
            val raw = get(name)
            if (raw == null) {
                onMissing?.invoke(name)
                ""
            } else if (indexStr.isEmpty()) {
                raw
            } else {
                val idx = indexStr.toIntOrNull()
                if (idx == null || raw.isEmpty()) ""
                else {
                    val actual = if (idx < 0) raw.length + idx else idx
                    if (actual in raw.indices) raw[actual].toString() else ""
                }
            }
        }
    }

    companion object {
        private val placeholderPattern = Regex("""\{\{\s*([A-Za-z_][A-Za-z0-9_]{0,47})(?:\[\s*(-?\d+)\s*\])?\s*\}\}""")

        fun extractText(rawText: String, regexPattern: String?): String {
            val pattern = regexPattern?.trim().orEmpty()
            if (pattern.isEmpty()) return rawText
            val match = runCatching { Regex(pattern).find(rawText) }.getOrNull() ?: return ""
            return if (match.groupValues.size > 1) match.groupValues[1] else match.value
        }
    }
}
