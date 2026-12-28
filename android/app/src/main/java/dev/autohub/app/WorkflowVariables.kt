package dev.autohub.app

import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.concurrent.ConcurrentHashMap

internal const val SET_VAR_ACTION = "AutoHubSetVar"
internal const val TYPE_KEYS_ACTION = "AutoHubTypeKeys"
internal const val SHARED_VAR_ACTION = "AutoHubSharedVar"

internal class WorkflowVariables(
    private val nowMillis: () -> Long = System::currentTimeMillis,
) {
    private val values = ConcurrentHashMap<String, String>()

    fun set(name: String, value: String) {
        val key = name.trim()
        if (key.isNotEmpty()) values[key] = value
    }

    fun snapshotNonSecretJson(): String {
        val obj = org.json.JSONObject()
        for ((k, v) in values) {
            val key = k.trim()
            if (key.isEmpty() || key.startsWith("secret.", ignoreCase = true) || key.startsWith("__")) continue
            obj.put(key, v)
        }
        return obj.toString()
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
        val out = StringBuilder(template.length)
        var i = 0
        while (i < template.length) {
            val open = template.indexOf("{{", i)
            if (open < 0) {
                out.append(template, i, template.length)
                break
            }
            out.append(template, i, open)
            val close = findClosingBraces(template, open + 2)
            if (close < 0) {
                out.append(template, open, template.length)
                break
            }
            val expr = template.substring(open + 2, close).trim()
            val evaluated = evaluateExpression(expr, onMissing)
            if (evaluated != null) {
                out.append(evaluated)
            } else {
                out.append(template, open, close + 2)
            }
            i = close + 2
        }
        return out.toString()
    }

    private fun evaluateExpression(expr: String, onMissing: ((String) -> Unit)?): String? {
        if (expr.isEmpty()) return null
        val segments = splitTopLevel(expr, '|')
        val head = segments.first().trim()
        val (baseName, headBracket) = splitTrailingBracket(head)
        if (!isValidVarName(baseName)) return null
        val raw = get(baseName)
        if (raw == null) {
            onMissing?.invoke(baseName)
        }
        var current = raw ?: ""
        if (headBracket != null) {
            current = applyIndexOrSlice(current, headBracket)
        }
        for (idx in 1 until segments.size) {
            current = applyPipe(current, segments[idx].trim())
        }
        return current
    }

    private fun applyPipe(value: String, rawStage: String): String {
        if (rawStage.isEmpty()) return value
        if (rawStage.startsWith("[") && rawStage.endsWith("]")) {
            return applyIndexOrSlice(value, rawStage.substring(1, rawStage.length - 1))
        }
        val (callPart, trailingBracket) = splitTrailingBracket(rawStage)
        val parenIdx = callPart.indexOf('(')
        val fnName: String
        val args: List<String>
        if (parenIdx >= 0 && callPart.endsWith(")")) {
            fnName = callPart.substring(0, parenIdx).trim().lowercase(Locale.US)
            val argBody = callPart.substring(parenIdx + 1, callPart.length - 1).trim()
            args = if (argBody.isEmpty()) emptyList() else splitTopLevel(argBody, ',').map { unquote(it.trim()) }
        } else {
            fnName = callPart.trim().lowercase(Locale.US)
            args = emptyList()
        }

        if (fnName == "split") {
            val sep = args.getOrNull(0) ?: ""
            val parts = if (sep.isEmpty()) value.map { it.toString() } else value.split(sep)
            return if (trailingBracket != null) {
                applyListIndex(parts, trailingBracket)
            } else {
                parts.firstOrNull().orEmpty()
            }
        }

        val transformed = when (fnName) {
            "trim" -> value.trim()
            "lower" -> value.lowercase(Locale.US)
            "upper" -> value.uppercase(Locale.US)
            "len", "length" -> value.length.toString()
            "default" -> if (value.isEmpty()) args.getOrNull(0).orEmpty() else value
            "regex", "match" -> {
                val pattern = args.getOrNull(0).orEmpty()
                val groupIdx = args.getOrNull(1)?.toIntOrNull()
                extractText(value, pattern, groupIdx)
            }
            "replace" -> {
                val pattern = args.getOrNull(0).orEmpty()
                val replacement = args.getOrNull(1).orEmpty()
                if (pattern.isEmpty()) value else runCatching { Regex(pattern).replace(value, replacement) }.getOrDefault(value)
            }
            "slice", "substr" -> {
                val start = args.getOrNull(0)?.toIntOrNull()
                val end = args.getOrNull(1)?.toIntOrNull()
                applySlice(value, start, end)
            }
            else -> value
        }
        return if (trailingBracket != null) applyIndexOrSlice(transformed, trailingBracket) else transformed
    }

    companion object {
        private fun isValidVarName(name: String): Boolean {
            val bare = if (name.startsWith("secret.")) name.removePrefix("secret.") else name
            if (bare.isEmpty() || bare.length > 64) return false
            val first = bare[0]
            if (!(first in 'A'..'Z' || first in 'a'..'z' || first == '_')) return false
            for (i in 1 until bare.length) {
                val c = bare[i]
                if (!(c in 'A'..'Z' || c in 'a'..'z' || c in '0'..'9' || c == '_')) return false
            }
            return true
        }

        private fun findClosingBraces(s: String, start: Int): Int {
            var quote: Char? = null
            var i = start
            while (i < s.length - 1) {
                val c = s[i]
                if (quote != null) {
                    if (c == '\\' && i + 1 < s.length) {
                        i += 2
                        continue
                    }
                    if (c == quote) quote = null
                } else {
                    if (c == '\'' || c == '"') {
                        quote = c
                    } else if (c == '}' && s[i + 1] == '}') {
                        return i
                    }
                }
                i++
            }
            return -1
        }

        private fun splitTopLevel(input: String, delimiter: Char): List<String> {
            val parts = ArrayList<String>()
            val cur = StringBuilder()
            var quote: Char? = null
            var parenDepth = 0
            var bracketDepth = 0
            var i = 0
            while (i < input.length) {
                val c = input[i]
                if (quote != null) {
                    cur.append(c)
                    if (c == '\\' && i + 1 < input.length) {
                        cur.append(input[i + 1])
                        i += 2
                        continue
                    }
                    if (c == quote) quote = null
                } else {
                    when (c) {
                        '\'', '"' -> {
                            quote = c
                            cur.append(c)
                        }
                        '(' -> {
                            parenDepth++
                            cur.append(c)
                        }
                        ')' -> {
                            if (parenDepth > 0) parenDepth--
                            cur.append(c)
                        }
                        '[' -> {
                            bracketDepth++
                            cur.append(c)
                        }
                        ']' -> {
                            if (bracketDepth > 0) bracketDepth--
                            cur.append(c)
                        }
                        delimiter -> {
                            if (parenDepth == 0 && bracketDepth == 0) {
                                parts.add(cur.toString())
                                cur.setLength(0)
                            } else {
                                cur.append(c)
                            }
                        }
                        else -> cur.append(c)
                    }
                }
                i++
            }
            parts.add(cur.toString())
            return parts
        }

        private fun splitTrailingBracket(segment: String): Pair<String, String?> {
            val trimmed = segment.trim()
            if (!trimmed.endsWith("]")) return trimmed to null
            var quote: Char? = null
            var depth = 0
            var openIdx = -1
            var i = 0
            while (i < trimmed.length) {
                val c = trimmed[i]
                if (quote != null) {
                    if (c == '\\' && i + 1 < trimmed.length) {
                        i += 2
                        continue
                    }
                    if (c == quote) quote = null
                } else if (c == '\'' || c == '"') {
                    quote = c
                } else if (c == '[') {
                    if (depth == 0) openIdx = i
                    depth++
                } else if (c == ']') {
                    depth--
                }
                i++
            }
            if (openIdx <= 0 || depth != 0) return trimmed to null
            return trimmed.substring(0, openIdx).trim() to trimmed.substring(openIdx + 1, trimmed.length - 1).trim()
        }

        private fun unquote(raw: String): String {
            if (raw.length >= 2 && ((raw.startsWith("'") && raw.endsWith("'")) || (raw.startsWith("\"") && raw.endsWith("\"")))) {
                val inner = raw.substring(1, raw.length - 1)
                val out = StringBuilder(inner.length)
                var i = 0
                while (i < inner.length) {
                    if (inner[i] == '\\' && i + 1 < inner.length) {
                        val next = inner[i + 1]
                        if (next == '\'' || next == '"' || next == '\\') {
                            out.append(next)
                            i += 2
                            continue
                        }
                    }
                    out.append(inner[i])
                    i++
                }
                return out.toString()
            }
            return raw
        }

        private fun applyIndexOrSlice(raw: String, spec: String): String {
            if (raw.isEmpty()) return ""
            val colon = spec.indexOf(':')
            if (colon >= 0) {
                val startStr = spec.substring(0, colon).trim()
                val endStr = spec.substring(colon + 1).trim()
                val start = if (startStr.isEmpty()) null else startStr.toIntOrNull() ?: return ""
                val end = if (endStr.isEmpty()) null else endStr.toIntOrNull() ?: return ""
                return applySlice(raw, start, end)
            }
            val idx = spec.trim().toIntOrNull() ?: return ""
            val actual = if (idx < 0) raw.length + idx else idx
            return if (actual in raw.indices) raw[actual].toString() else ""
        }

        private fun applySlice(raw: String, start: Int?, end: Int?): String {
            val len = raw.length
            val from = (if (start == null) 0 else if (start < 0) len + start else start).coerceIn(0, len)
            val to = (if (end == null) len else if (end < 0) len + end else end).coerceIn(0, len)
            return if (from < to) raw.substring(from, to) else ""
        }

        private fun applyListIndex(items: List<String>, spec: String): String {
            if (items.isEmpty()) return ""
            val colon = spec.indexOf(':')
            if (colon >= 0) {
                val startStr = spec.substring(0, colon).trim()
                val endStr = spec.substring(colon + 1).trim()
                val start = if (startStr.isEmpty()) 0 else startStr.toIntOrNull() ?: return ""
                val end = if (endStr.isEmpty()) items.size else endStr.toIntOrNull() ?: return ""
                val from = (if (start < 0) items.size + start else start).coerceIn(0, items.size)
                val to = (if (end < 0) items.size + end else end).coerceIn(0, items.size)
                return if (from < to) items.subList(from, to).joinToString("") else ""
            }
            val idx = spec.trim().toIntOrNull() ?: return ""
            val actual = if (idx < 0) items.size + idx else idx
            return if (actual in items.indices) items[actual] else ""
        }

        fun extractText(rawText: String, regexPattern: String?, groupIndex: Int? = null): String {
            val pattern = regexPattern?.trim().orEmpty()
            if (pattern.isEmpty()) return rawText
            val match = runCatching { Regex(pattern).find(rawText) }.getOrNull() ?: return ""
            if (groupIndex != null) {
                return if (groupIndex in match.groupValues.indices) match.groupValues[groupIndex] else ""
            }
            return if (match.groupValues.size > 1) match.groupValues[1] else match.value
        }
    }
}
