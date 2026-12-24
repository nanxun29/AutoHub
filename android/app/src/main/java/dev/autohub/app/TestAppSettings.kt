package dev.autohub.app

import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.verticalScroll
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
internal fun TestAppSettings(apps: TestApps, running: Boolean) {
    var entries by remember(apps) { mutableStateOf(apps.list()) }
    var pkg by remember { mutableStateOf("") }
    var candidate by remember { mutableStateOf<TestCandidate?>(null) }
    var error by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val enabled = !running && !busy
    fun cancel() {
        candidate?.file?.delete()
        candidate = null
    }
    DisposableEffect(apps) { onDispose { candidate?.file?.delete() } }
    fun choose(name: String) {
        error = ""
        runCatching { apps.installed(name) }.onSuccess { candidate = it }.onFailure { error = it.message.orEmpty() }
    }
    var showChoices by remember { mutableStateOf(false) }
    if (showChoices) {
        var query by remember { mutableStateOf("") }
        val choices by produceState<List<Pair<String, String>>?>(null, apps) {
            value = withContext(Dispatchers.IO) { runCatching { apps.choices() }.getOrDefault(emptyList()) }
        }
        AlertDialog(onDismissRequest = { showChoices = false }, title = { Text("选择第三方应用") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(query, { query = it }, label = { Text("名称或包名") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                    val filtered = choices.orEmpty().filter { (title, name) ->
                        title.contains(query, ignoreCase = true) || name.contains(query, ignoreCase = true)
                    }
                    if (choices == null) LinearProgressIndicator(Modifier.fillMaxWidth())
                    else if (filtered.isEmpty()) Text("没有匹配的可启动应用，也可以手动填写包名")
                    LazyColumn(Modifier.heightIn(max = 300.dp).fillMaxWidth()) {
                        items(filtered, key = { it.second }) { (title, name) ->
                            TextButton(enabled = enabled, onClick = { showChoices = false; choose(name) }, modifier = Modifier.fillMaxWidth()) {
                                Column(Modifier.fillMaxWidth()) {
                                    Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    Text(name, style = MaterialTheme.typography.bodySmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
            },
            confirmButton = { TextButton(onClick = { showChoices = false }) { Text("取消") } })
    }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) {
            busy = true
            error = ""
            scope.launch {
                try {
                    candidate = withContext(Dispatchers.IO) { apps.stage(uri) }
                } catch (e: Exception) { error = e.message ?: "导入失败" }
                finally { busy = false }
            }
        }
    }
    Text("仅授权测试用的第三方应用。授权同签名安装时可用已安装应用或单个 APK 作为签名依据，撤销授权会移除本地安装包，不会卸载应用。")
    OutlinedButton(enabled = enabled, onClick = { picker.launch(arrayOf("*/*")) }) {
        Text(if (busy) "正在读取…" else "导入测试 APK")
    }
    OutlinedButton(enabled = enabled, onClick = { showChoices = true }) { Text("从已安装应用选择") }
    OutlinedTextField(pkg, { pkg = it.trim() }, label = { Text("已安装应用包名") }, singleLine = true, modifier = Modifier.fillMaxWidth())
    if (pkg.isNotEmpty()) OutlinedButton(enabled = enabled, onClick = { choose(pkg) }) { Text("按包名添加") }
    if (error.isNotEmpty()) Text(error, color = MaterialTheme.colorScheme.error)
    entries.forEach { (name, hasApk) ->
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Text(
                name + (if (apps.external(name)) " · 同签名安装" else "") + if (hasApk) " · 含 APK" else "",
                Modifier.weight(1f),
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            TextButton(enabled = enabled, onClick = {
                runCatching { apps.remove(name) }.onSuccess { entries = apps.list() }.onFailure { error = it.message.orEmpty() }
            }) { Text("撤销") }
        }
    }
    candidate?.let { item ->
        var external by remember(item) { mutableStateOf(false) }
        AlertDialog(onDismissRequest = ::cancel, title = { Text("授权应用测试？") },
            text = {
                Column(
                    Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    Text("${item.pkg}  ${item.version}\n授权后，此设备的自动化任务可卸载该应用、清除全部数据，或安装已导入的 APK。数据不可恢复，请只使用可信的测试应用。")
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .toggleable(value = external, role = Role.Checkbox, onValueChange = { external = it })
                            .padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Checkbox(checked = external, onCheckedChange = null)
                        Text("允许任务通过网址或插件安装同包名、同签名的 APK")
                    }
                }
            },
            confirmButton = { TextButton(enabled = enabled, onClick = {
                runCatching { apps.approve(item, external) }.onSuccess {
                    entries = apps.list()
                    pkg = ""
                    candidate = null
                }.onFailure { error = it.message.orEmpty(); cancel() }
            }) { Text("确认授权") } },
            dismissButton = { TextButton(onClick = ::cancel) { Text("取消") } })
    }
}
