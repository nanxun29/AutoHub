package dev.autohub.app

import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream

// Query only launcher activities in the current profile, on explicit editor requests.
@Suppress("DEPRECATION") // The Int flags overload also works on Android 11 and 12.
internal fun launcherApps(context: Context, tests: Map<String, Boolean>): JSONObject {
    val pm = context.packageManager
    val intent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
    val entries = pm.queryIntentActivities(intent, 0)
        .associateBy { it.activityInfo.packageName }
    val apps = JSONArray()
    val bitmap = Bitmap.createBitmap(48, 48, Bitmap.Config.ARGB_8888)
    val canvas = Canvas(bitmap)
    val bytes = ByteArrayOutputStream()
    val packages = tests.keys + entries.keys
    for (pkg in packages.take(500)) {
        val entry = entries[pkg]
        val app = JSONObject().put("package", pkg).put("name", pkg)
            .put("test", pkg in tests).put("apk", tests[pkg] == true).put("noLauncher", entry == null)
        apps.put(app)
        if (entry == null) continue
        val label = runCatching { entry.loadLabel(pm).toString().trim().take(120) }.getOrNull()
        app.put("name", label?.ifBlank { pkg } ?: pkg)
        // A missing or malformed icon must not discard the other applications.
        runCatching {
            bitmap.eraseColor(0)
            val icon = entry.loadIcon(pm)
            icon.setBounds(0, 0, bitmap.width, bitmap.height)
            icon.draw(canvas)
            bytes.reset()
            if (bitmap.compress(Bitmap.CompressFormat.PNG, 100, bytes) && bytes.size() <= 10240) {
                app.put("icon", Base64.encodeToString(bytes.toByteArray(), Base64.NO_WRAP))
            }
        }
    }
    bitmap.recycle()
    return JSONObject().put("apps", apps).put("truncated", packages.size > apps.length())
}
