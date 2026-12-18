package dev.autohub.app

import android.net.LocalSocket
import android.net.LocalSocketAddress
import android.os.Process
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.DataInputStream
import java.io.File
import java.io.OutputStream
import java.security.SecureRandom
import java.util.concurrent.TimeUnit

internal const val WEBVIEW_ACTION = "AutoHubWebView"

internal data class WebViewSocketInfo(
    val socketName: String,
    val pid: Int,
    val packageName: String,
)

private data class DiscoveryResult(
    val sockets: List<WebViewSocketInfo>,
    val diagnostic: String,
)

internal object WebViewCdp {
    private val socketPattern = Regex("""@([A-Za-z0-9_.:-]*devtools_remote[A-Za-z0-9_.:-]*)""")
    private val trailingPidPattern = Regex("""_(\d+)$""")
    private val focusedPkgPattern = Regex("""([A-Za-z][A-Za-z0-9_]*(?:\.[A-Za-z0-9_]+)+)/""")
    private val random = SecureRandom()

    private fun runCmdSilent(vararg args: String, timeoutSec: Long = 3): String {
        return try {
            val proc = ProcessBuilder(*args).redirectErrorStream(false).start()
            val out = proc.inputStream.bufferedReader().use { it.readText() }
            if (!proc.waitFor(timeoutSec, TimeUnit.SECONDS)) {
                proc.destroyForcibly()
                return ""
            }
            out
        } catch (_: Throwable) {
            ""
        }
    }

    private fun readProcNetUnix(): Pair<String, String> {
        val directErr: String
        try {
            val text = File("/proc/net/unix").readText()
            if (text.isNotEmpty()) return text to "direct(${text.length}B)"
            directErr = "empty"
        } catch (e: Throwable) {
            directErr = e.javaClass.simpleName + ":" + (e.message ?: "")
        }
        val catText = runCmdSilent("/system/bin/cat", "/proc/net/unix")
        if (catText.isNotEmpty()) return catText to "cat(${catText.length}B)"
        val suText = runCmdSilent("su", "-c", "cat /proc/net/unix")
        if (suText.isNotEmpty()) return suText to "su(${suText.length}B)"
        return "" to "denied($directErr)"
    }

    private fun detectForegroundPackage(): String {
        val winOut = runCmdSilent("/system/bin/dumpsys", "window")
        for (line in winOut.lineSequence()) {
            if (line.contains("mCurrentFocus") || line.contains("mFocusedApp")) {
                val m = focusedPkgPattern.find(line)
                if (m != null) {
                    val pkg = m.groupValues[1]
                    if (pkg != "dev.autohub.app" && pkg != "com.android.systemui") return pkg
                }
            }
        }
        return ""
    }

    private fun canConnectAbstract(socketName: String): Boolean {
        return try {
            LocalSocket().use { sock ->
                sock.connect(LocalSocketAddress(socketName, LocalSocketAddress.Namespace.ABSTRACT))
                true
            }
        } catch (_: Throwable) {
            false
        }
    }

    private fun probeByPids(preferredPackage: String, fgPackage: String): Pair<List<WebViewSocketInfo>, Int> {
        val psOut = runCmdSilent("/system/bin/ps", "-A", "-o", "PID,NAME")
        if (psOut.isBlank()) return emptyList<WebViewSocketInfo>() to 0
        val candidates = ArrayList<Pair<Int, String>>()
        for (line in psOut.lineSequence()) {
            val trimmed = line.trim()
            if (trimmed.isEmpty() || trimmed.startsWith("PID")) continue
            val parts = trimmed.split(Regex("\\s+"), limit = 2)
            if (parts.size < 2) continue
            val pid = parts[0].toIntOrNull() ?: continue
            val name = parts[1].trim()
            if (!name.contains('.') || name.startsWith("dev.autohub.app")) continue
            candidates.add(pid to name)
        }
        val pref = preferredPackage.trim()
        val sorted = candidates.sortedWith(
            compareByDescending<Pair<Int, String>> { pref.isNotEmpty() && it.second.startsWith(pref) }
                .thenByDescending { fgPackage.isNotEmpty() && it.second.startsWith(fgPackage) }
                .thenByDescending { it.first },
        ).take(80)

        val found = ArrayList<WebViewSocketInfo>()
        val seen = LinkedHashSet<String>()
        val prefixes = listOf(
            "webview_devtools_remote_",
            "xweb_devtools_remote_",
            "tencent_tbs_devtools_remote_",
        )
        for ((pid, pkg) in sorted) {
            for (prefix in prefixes) {
                val sockName = "$prefix$pid"
                if (seen.contains(sockName)) continue
                if (canConnectAbstract(sockName)) {
                    seen.add(sockName)
                    found.add(WebViewSocketInfo(sockName, pid, pkg))
                }
            }
        }
        if (seen.add("chrome_devtools_remote") && canConnectAbstract("chrome_devtools_remote")) {
            found.add(WebViewSocketInfo("chrome_devtools_remote", 0, fgPackage))
        }
        return found to sorted.size
    }

    private fun discoverSocketsWithDiag(preferredPackage: String = ""): DiscoveryResult {
        val (raw, procStatus) = readProcNetUnix()
        val seen = LinkedHashSet<String>()
        val results = ArrayList<WebViewSocketInfo>()
        if (raw.isNotEmpty()) {
            for (match in socketPattern.findAll(raw)) {
                val name = match.groupValues[1]
                if (!seen.add(name)) continue
                val pid = trailingPidPattern.find(name)?.groupValues?.get(1)?.toIntOrNull() ?: 0
                val pkg = if (pid > 0) {
                    runCatching {
                        File("/proc/$pid/cmdline").readBytes()
                            .takeWhile { it != 0.toByte() }
                            .toByteArray()
                            .toString(Charsets.UTF_8)
                            .trim()
                    }.getOrDefault("")
                } else {
                    ""
                }
                results.add(WebViewSocketInfo(name, pid, pkg))
            }
        }
        val fgPkg = if (results.isEmpty() || preferredPackage.isBlank()) detectForegroundPackage() else ""
        var probedCount = 0
        if (results.isEmpty()) {
            val (probed, count) = probeByPids(preferredPackage, fgPkg)
            probedCount = count
            results.addAll(probed)
        }
        val pref = preferredPackage.trim().ifEmpty { fgPkg }
        val sorted = results.sortedWith(
            compareByDescending<WebViewSocketInfo> { pref.isNotEmpty() && it.packageName.startsWith(pref) }
                .thenByDescending { it.socketName.startsWith("webview_devtools_remote_") }
                .thenByDescending { it.pid },
        )
        val diag = "uid=${Process.myUid()}, proc=$procStatus, fg=${fgPkg.ifEmpty { "-" }}, probed=$probedCount"
        return DiscoveryResult(sorted, diag)
    }

    fun discoverSockets(preferredPackage: String = ""): List<WebViewSocketInfo> =
        discoverSocketsWithDiag(preferredPackage).sockets

    private fun openSocket(socketName: String, timeoutMs: Int = 8000): LocalSocket {
        val socket = LocalSocket()
        socket.connect(LocalSocketAddress(socketName, LocalSocketAddress.Namespace.ABSTRACT))
        socket.soTimeout = timeoutMs
        return socket
    }

    private fun httpGet(socketName: String, path: String): String {
        openSocket(socketName).use { sock ->
            val req = "GET $path HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n"
            sock.outputStream.write(req.toByteArray(Charsets.UTF_8))
            sock.outputStream.flush()
            val input = BufferedInputStream(sock.inputStream)
            val raw = input.readBytes()
            val text = raw.toString(Charsets.UTF_8)
            val sep = text.indexOf("\r\n\r\n")
            if (sep < 0) return text
            val headers = text.substring(0, sep)
            val body = text.substring(sep + 4)
            return if (headers.contains("transfer-encoding: chunked", ignoreCase = true)) {
                decodeChunked(body)
            } else {
                body
            }
        }
    }

    private fun decodeChunked(body: String): String {
        val out = StringBuilder()
        var pos = 0
        while (pos < body.length) {
            val lineEnd = body.indexOf("\r\n", pos)
            if (lineEnd < 0) break
            val sizeHex = body.substring(pos, lineEnd).trim().substringBefore(';')
            val size = sizeHex.toIntOrNull(16) ?: break
            if (size == 0) break
            val dataStart = lineEnd + 2
            val dataEnd = (dataStart + size).coerceAtMost(body.length)
            out.append(body, dataStart, dataEnd)
            pos = dataEnd + 2
        }
        return out.toString()
    }

    private fun resolveTarget(preferredPackage: String = ""): Pair<WebViewSocketInfo, JSONObject> {
        val discovery = discoverSocketsWithDiag(preferredPackage)
        val sockets = discovery.sockets
        check(sockets.isNotEmpty()) {
            "未检测到可调试的 WebView（${discovery.diagnostic}）。请在 KernelSU 中开启目标应用的 WebView 调试并打开 H5 页面"
        }
        var lastError: String? = null
        for (sock in sockets) {
            val pagesJson = try {
                httpGet(sock.socketName, "/json")
            } catch (e: Throwable) {
                lastError = "${sock.socketName}: ${e.message}"
                continue
            }
            val arr = runCatching { JSONArray(pagesJson) }.getOrNull() ?: continue
            val pages = ArrayList<JSONObject>()
            for (i in 0 until arr.length()) {
                val item = arr.optJSONObject(i) ?: continue
                if (item.optString("type") == "page" && item.optString("webSocketDebuggerUrl").isNotBlank()) {
                    pages.add(item)
                }
            }
            if (pages.isEmpty()) continue
            val best = pages.sortedWith(
                compareByDescending<JSONObject> {
                    val desc = it.optString("description")
                    desc.contains("\"visible\":true") || desc.contains("\"visible\": true")
                }.thenByDescending {
                    val url = it.optString("url")
                    url.isNotBlank() && !url.startsWith("about:blank")
                },
            ).first()
            return sock to best
        }
        error(lastError ?: "已发现 WebView 调试端口（${sockets.joinToString { it.socketName }}），但当前没有活跃的 H5 页面")
    }

    private fun writeWsFrame(out: OutputStream, opcode: Int, payload: ByteArray) {
        val header = ByteArrayOutputStream()
        header.write(0x80 or (opcode and 0x0F))
        val mask = ByteArray(4).also { random.nextBytes(it) }
        when {
            payload.size <= 125 -> header.write(0x80 or payload.size)
            payload.size <= 65535 -> {
                header.write(0x80 or 126)
                header.write((payload.size shr 8) and 0xFF)
                header.write(payload.size and 0xFF)
            }
            else -> {
                header.write(0x80 or 127)
                val len = payload.size.toLong()
                for (shift in 56 downTo 0 step 8) {
                    header.write(((len ushr shift) and 0xFF).toInt())
                }
            }
        }
        header.write(mask)
        val masked = ByteArray(payload.size) { i -> (payload[i].toInt() xor mask[i % 4].toInt()).toByte() }
        out.write(header.toByteArray())
        out.write(masked)
        out.flush()
    }

    private fun readWsMessage(input: DataInputStream, out: OutputStream): String? {
        val full = ByteArrayOutputStream()
        while (true) {
            val b0 = input.read()
            if (b0 < 0) return null
            val b1 = input.read()
            if (b1 < 0) return null
            val fin = (b0 and 0x80) != 0
            val opcode = b0 and 0x0F
            val masked = (b1 and 0x80) != 0
            var length = (b1 and 0x7F).toLong()
            if (length == 126L) {
                length = input.readUnsignedShort().toLong()
            } else if (length == 127L) {
                length = input.readLong()
            }
            check(length in 0..(4 * 1024 * 1024)) { "WebView CDP 返回数据过大" }
            val maskKey = if (masked) ByteArray(4).also { input.readFully(it) } else null
            val data = ByteArray(length.toInt())
            input.readFully(data)
            if (maskKey != null) {
                for (i in data.indices) {
                    data[i] = (data[i].toInt() xor maskKey[i % 4].toInt()).toByte()
                }
            }
            when (opcode) {
                0x8 -> return null // Close
                0x9 -> writeWsFrame(out, 0xA, data) // Ping -> Pong
                0xA -> continue // Pong
                else -> {
                    full.write(data)
                    if (fin) return full.toString(Charsets.UTF_8.name())
                }
            }
        }
    }

    private fun cdpEvaluate(socketName: String, wsUrl: String, expression: String): JSONObject {
        val wsPath = run {
            val idx = wsUrl.indexOf("/devtools/")
            if (idx >= 0) wsUrl.substring(idx) else "/devtools/page/1"
        }
        openSocket(socketName, timeoutMs = 12_000).use { sock ->
            val keyBytes = ByteArray(16).also { random.nextBytes(it) }
            val wsKey = Base64.encodeToString(keyBytes, Base64.NO_WRAP)
            val handshake = "GET $wsPath HTTP/1.1\r\n" +
                "Host: localhost\r\n" +
                "Upgrade: websocket\r\n" +
                "Connection: Upgrade\r\n" +
                "Sec-WebSocket-Key: $wsKey\r\n" +
                "Sec-WebSocket-Version: 13\r\n\r\n"
            val out = sock.outputStream
            out.write(handshake.toByteArray(Charsets.UTF_8))
            out.flush()

            val bin = BufferedInputStream(sock.inputStream)
            val headerBuf = ByteArrayOutputStream()
            var matchState = 0
            while (matchState < 4) {
                val b = bin.read()
                check(b >= 0) { "WebView CDP 握手被关闭" }
                headerBuf.write(b)
                matchState = when {
                    matchState == 0 && b == '\r'.code -> 1
                    matchState == 1 && b == '\n'.code -> 2
                    matchState == 2 && b == '\r'.code -> 3
                    matchState == 3 && b == '\n'.code -> 4
                    b == '\r'.code -> 1
                    else -> 0
                }
            }
            val headerText = headerBuf.toString(Charsets.UTF_8.name())
            check(headerText.startsWith("HTTP/1.1 101")) {
                "WebView CDP 握手失败：${headerText.lineSequence().firstOrNull().orEmpty()}"
            }

            val cmd = JSONObject()
                .put("id", 1)
                .put("method", "Runtime.evaluate")
                .put(
                    "params",
                    JSONObject()
                        .put("expression", expression)
                        .put("returnByValue", true)
                        .put("awaitPromise", true),
                )
            writeWsFrame(out, 0x1, cmd.toString().toByteArray(Charsets.UTF_8))

            val din = DataInputStream(bin)
            while (true) {
                val msg = readWsMessage(din, out) ?: error("WebView CDP 连接已断开")
                val obj = runCatching { JSONObject(msg) }.getOrNull() ?: continue
                if (obj.optInt("id", -1) != 1) continue
                obj.optJSONObject("error")?.let { err ->
                    error("WebView CDP 错误：${err.optString("message", err.toString())}")
                }
                val result = obj.optJSONObject("result") ?: JSONObject()
                result.optJSONObject("exceptionDetails")?.let { ex ->
                    val desc = ex.optJSONObject("exception")?.optString("description")
                        ?: ex.optString("text", "JS 执行异常")
                    error("WebView JS 异常：$desc")
                }
                return result.optJSONObject("result") ?: JSONObject()
            }
        }
    }

    fun captureDomSnapshot(keyword: String = "", packageName: String = ""): String {
        val (sock, page) = resolveTarget(packageName)
        val kwJson = JSONObject.quote(keyword.trim().lowercase())
        val js = """
            (function() {
              const kw = $kwJson;
              function cssSelector(el) {
                if (el.id) return '#' + CSS.escape(el.id);
                const parts = [];
                let cur = el;
                for (let d = 0; cur && cur.nodeType === 1 && d < 5; d++) {
                  let seg = cur.tagName.toLowerCase();
                  if (cur.id) { parts.unshift('#' + CSS.escape(cur.id)); break; }
                  const cls = (typeof cur.className === 'string' ? cur.className : '').trim().split(/\s+/).filter(Boolean).slice(0, 2);
                  if (cls.length) seg += '.' + cls.map(c => CSS.escape(c)).join('.');
                  const parent = cur.parentElement;
                  if (parent) {
                    const sibs = Array.from(parent.children).filter(c => c.tagName === cur.tagName);
                    if (sibs.length > 1) seg += ':nth-of-type(' + (sibs.indexOf(cur) + 1) + ')';
                  }
                  parts.unshift(seg);
                  cur = parent;
                }
                return parts.join(' > ');
              }
              const items = [];
              const all = document.querySelectorAll('a,button,input,textarea,select,[role="button"],[onclick],[contenteditable="true"],div,span,p,li,h1,h2,h3,h4,label');
              for (const el of all) {
                const style = window.getComputedStyle(el);
                if (style.display === 'none' || style.visibility === 'hidden' || parseFloat(style.opacity || '1') === 0) continue;
                const r = el.getBoundingClientRect();
                if (r.width < 2 || r.height < 2 || r.bottom < 0 || r.right < 0 || r.top > window.innerHeight || r.left > window.innerWidth) continue;
                const tag = el.tagName.toLowerCase();
                const isInteractive = ['a','button','input','textarea','select'].includes(tag) || el.getAttribute('role') === 'button' || el.hasAttribute('onclick') || el.isContentEditable || style.cursor === 'pointer';
                const ownText = Array.from(el.childNodes).filter(n => n.nodeType === 3).map(n => (n.textContent || '').trim()).join(' ').trim();
                const fullText = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim();
                const text = (isInteractive ? fullText : ownText).slice(0, 120);
                const placeholder = (el.getAttribute('placeholder') || '').slice(0, 80);
                const val = (typeof el.value === 'string' ? el.value : '').slice(0, 80);
                if (!isInteractive && !text && !placeholder) continue;
                const sel = cssSelector(el);
                if (kw) {
                  const hay = (text + ' ' + placeholder + ' ' + val + ' ' + sel + ' ' + (el.id || '')).toLowerCase();
                  if (!hay.includes(kw)) continue;
                }
                items.push({
                  tag,
                  text,
                  selector: sel,
                  id: el.id || undefined,
                  type: el.getAttribute('type') || undefined,
                  placeholder: placeholder || undefined,
                  value: val || undefined,
                  clickable: isInteractive,
                  disabled: Boolean(el.disabled || el.getAttribute('aria-disabled') === 'true'),
                  rect: [Math.round(r.left), Math.round(r.top), Math.round(r.width), Math.round(r.height)]
                });
                if (items.length >= 200) break;
              }
              return JSON.stringify({
                url: location.href,
                title: document.title,
                viewport: { width: window.innerWidth, height: window.innerHeight, dpr: window.devicePixelRatio || 1 },
                total: items.length,
                elements: items
              });
            })()
        """.trimIndent()
        val evalRes = cdpEvaluate(sock.socketName, page.optString("webSocketDebuggerUrl"), js)
        val rawStr = evalRes.optString("value", "{}")
        val obj = runCatching { JSONObject(rawStr) }.getOrElse { JSONObject().put("raw", rawStr) }
        obj.put("socket", sock.socketName)
        obj.put("packageName", sock.packageName)
        return obj.toString()
    }

    fun executeAction(
        op: String,
        selector: String = "",
        text: String = "",
        jsCode: String = "",
        index: Int = 0,
        packageName: String = "",
    ): String {
        val (sock, page) = resolveTarget(packageName)
        val wsUrl = page.optString("webSocketDebuggerUrl")
        val normalizedOp = op.trim().lowercase()
        val selJson = JSONObject.quote(selector.trim())
        val textJson = JSONObject.quote(text)
        val idx = index.coerceAtLeast(0)

        val script = when (normalizedOp) {
            "eval" -> {
                val expr = jsCode.trim()
                check(expr.isNotEmpty()) { "WebView eval 缺少 JS 表达式" }
                """
                    (async function() {
                      const __r = await (async () => { $expr })();
                      if (__r === undefined || __r === null) return '';
                      return typeof __r === 'string' ? __r : JSON.stringify(__r);
                    })()
                """.trimIndent()
            }
            "click", "exists", "input" -> {
                """
                    (function() {
                      const sel = $selJson;
                      const targetText = $textJson;
                      const op = ${JSONObject.quote(normalizedOp)};
                      const idx = $idx;
                      function isVisible(el) {
                        const s = window.getComputedStyle(el);
                        if (s.display === 'none' || s.visibility === 'hidden' || parseFloat(s.opacity || '1') === 0) return false;
                        const r = el.getBoundingClientRect();
                        return r.width > 1 && r.height > 1;
                      }
                      let list = [];
                      if (sel) {
                        list = Array.from(document.querySelectorAll(sel)).filter(isVisible);
                        if (!list.length) list = Array.from(document.querySelectorAll(sel));
                      } else if (op === 'input') {
                        const ae = document.activeElement;
                        if (ae && (ae.tagName === 'INPUT' || ae.tagName === 'TEXTAREA' || ae.isContentEditable)) {
                          list = [ae];
                        } else {
                          list = Array.from(document.querySelectorAll('input:not([type="hidden"]):not([type="checkbox"]):not([type="radio"]),textarea,[contenteditable="true"]')).filter(isVisible);
                        }
                      } else if (targetText) {
                        const all = Array.from(document.querySelectorAll('button,a,input,textarea,[role="button"],[onclick],span,div,p,li,label'));
                        const exact = all.filter(el => isVisible(el) && ((el.innerText || el.textContent || '').trim() === targetText || (el.getAttribute('placeholder') || '').trim() === targetText));
                        const fuzzy = exact.length ? exact : all.filter(el => isVisible(el) && ((el.innerText || el.textContent || '').includes(targetText) || (el.getAttribute('placeholder') || '').includes(targetText)));
                        // Prefer deepest matching element
                        list = fuzzy.filter(el => !fuzzy.some(other => other !== el && el.contains(other)));
                      }
                      const el = list[idx];
                      if (!el) return JSON.stringify({ ok: false, error: '未在 WebView 中找到匹配元素' });
                      if (op === 'exists') {
                        const r = el.getBoundingClientRect();
                        return JSON.stringify({ ok: true, value: (el.innerText || el.textContent || el.value || '').trim(), rect: [Math.round(r.left), Math.round(r.top), Math.round(r.width), Math.round(r.height)] });
                      }
                      el.scrollIntoView({ block: 'center', inline: 'center' });
                      if (op === 'click') {
                        el.focus && el.focus();
                        ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'].forEach(ev => {
                          el.dispatchEvent(new MouseEvent(ev, { bubbles: true, cancelable: true, view: window }));
                        });
                        if (typeof el.click === 'function') el.click();
                        const r = el.getBoundingClientRect();
                        return JSON.stringify({ ok: true, value: (el.innerText || el.textContent || '').trim().slice(0, 80), rect: [Math.round(r.left), Math.round(r.top), Math.round(r.width), Math.round(r.height)] });
                      }
                      if (op === 'input') {
                        el.focus && el.focus();
                        if (el.isContentEditable) {
                          el.textContent = targetText;
                        } else {
                          const proto = el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
                          const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
                          if (setter) setter.call(el, targetText);
                          else el.value = targetText;
                        }
                        el.dispatchEvent(new Event('input', { bubbles: true }));
                        el.dispatchEvent(new Event('change', { bubbles: true }));
                        return JSON.stringify({ ok: true, value: targetText });
                      }
                      return JSON.stringify({ ok: false, error: '不支持的操作: ' + op });
                    })()
                """.trimIndent()
            }
            else -> error("不支持的 WebView 操作：$op")
        }

        val evalRes = cdpEvaluate(sock.socketName, wsUrl, script)
        val rawValue = evalRes.optString("value", "")
        if (normalizedOp == "eval") {
            return rawValue
        }
        val parsed = runCatching { JSONObject(rawValue) }.getOrNull()
        check(parsed != null && parsed.optBoolean("ok", false)) {
            parsed?.optString("error")?.ifBlank { null } ?: "WebView 操作失败"
        }
        return parsed.optString("value", "")
    }
}
