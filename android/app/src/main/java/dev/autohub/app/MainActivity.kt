package dev.autohub.app

import android.Manifest
import android.app.PendingIntent
import android.content.pm.ServiceInfo
import android.os.Build
import android.app.Application
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.Service
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Bundle
import android.os.IBinder
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.DateRange
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.automirrored.filled.List
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter

class AutoHubApplication : Application() {
    val repository: Repository by lazy { Repository(this) }
}

class ConnectionService : Service() {
    private val repository get() = (application as AutoHubApplication).repository
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == "dev.autohub.STOP" || (intent == null && !bootEnabled)) {
            repository.maa.setBoot(false)
            stopSelf()
            return START_NOT_STICKY
        }
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel("autohub", "设备连接", NotificationManager.IMPORTANCE_LOW))
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val stop = PendingIntent.getService(this, 0, Intent(this, ConnectionService::class.java)
            .setAction("dev.autohub.STOP"), PendingIntent.FLAG_IMMUTABLE)
        val notification = Notification.Builder(this, "autohub").setSmallIcon(android.R.drawable.ic_dialog_info)
            .setContentTitle("AutoHub").setContentText(if (bootEnabled) "Root 模式 · 开机自启已开启" else "正在维护设备连接")
            .setContentIntent(open).setOngoing(true)
            .addAction(Notification.Action.Builder(null as android.graphics.drawable.Icon?,
                if (bootEnabled) "断开并关闭自启" else "断开连接", stop).build()).build()
        val type = if (bootEnabled && Build.VERSION.SDK_INT >= 34)
            ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE else ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC
        startForeground(35, notification, type)
        repository.startConnection()
        return if (bootEnabled) START_STICKY else START_NOT_STICKY
    }

    override fun onTimeout(startId: Int, fgsType: Int) { stopSelf() }
    override fun onDestroy() { repository.closeConnection(); super.onDestroy() }
}

class MainActivity : ComponentActivity() {
    override fun onResume() {
        super.onResume()
        (application as AutoHubApplication).repository.maa.refreshStatus()
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        val repository = (application as AutoHubApplication).repository
        setContent { AutoHub(repository) }
    }

    @Composable
    private fun ControllerSettings(repository: Repository, paired: Boolean, running: Boolean) {
        val maa = repository.maa
        val root by maa.root.collectAsState()
        val boot by maa.boot.collectAsState()
        val status by maa.status.collectAsState()
        val scope = rememberCoroutineScope()
        var busy by remember { mutableStateOf(false) }
        Section("控制器与权限") {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (mode in listOf(false, true)) {
                    FilterChip(selected = root == mode, enabled = !busy && !running, onClick = {
                        scope.launch {
                            runCatching {
                                repository.selectRoot(mode)
                                repository.notice.value = ""
                                if (paired) repository.enableForegroundConnection()
                            }.onFailure { repository.notice.value = it.message.orEmpty() }
                        }
                    }, label = { Text(if (mode) "Root" else "Shizuku") })
                }
            }
            Text("权限状态 · ${status.label}", color = if (status == ControllerStatus.GRANTED) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface)
            if (root) Text("仅执行服务使用 Root。请在设备的 Root 管理器中授权。")
            OutlinedButton(enabled = !busy && !running, onClick = {
                busy = true
                scope.launch {
                    repository.notice.value = ""
                    runCatching { maa.requestPermission() }.onFailure { repository.notice.value = it.message.orEmpty() }
                    busy = false
                }
            }) { Text(if (status == ControllerStatus.GRANTED) "检查权限" else if (root) "申请 Root 授权" else "申请 Shizuku 授权") }
            if (root) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("开机自启与连接保活", Modifier.weight(1f))
                    Switch(boot, enabled = boot || status.canEnableBoot(root, paired), onCheckedChange = {
                        maa.setBoot(it)
                        repository.enableForegroundConnection()
                    })
                }
                Text(if (!paired) "请先绑定设备" else if (!boot && status != ControllerStatus.GRANTED) "授权后可开启自启"
                     else "重启解锁后恢复连接，系统回收后尝试重连。可从通知栏断开。")
            }
        }
    }

    @OptIn(ExperimentalMaterial3Api::class)
    @Composable
    private fun AutoHub(repository: Repository) {
        val paired by repository.paired.collectAsState()
        val online by repository.connected.collectAsState()
        val installed by repository.installed.collectAsState()
        val history by repository.history.collectAsState()
        val plans by repository.plans.collectAsState()
        val config by repository.taskCounts.collectAsState()
        val notice by repository.notice.collectAsState()
        val scope = rememberCoroutineScope()
        var page by remember { mutableIntStateOf(0) }
        var checked by remember { mutableStateOf(setOf<String>()) }
        var options by remember { mutableStateOf<JSONObject?>(null) }
        var showLogs by remember { mutableStateOf(false) }
        var addPlan by remember { mutableStateOf(false) }
        var editingPlan by remember { mutableStateOf<JSONObject?>(null) }
        var address by remember { mutableStateOf("") }
        var code by remember { mutableStateOf("") }
        var name by remember { mutableStateOf(android.os.Build.MODEL) }
        val preferences = remember { getSharedPreferences("display", MODE_PRIVATE) }
        var dark by remember { mutableStateOf(preferences.getBoolean("dark", false)) }
        LaunchedEffect(dark) { preferences.edit().putBoolean("dark", dark).apply() }
        var search by remember { mutableStateOf("") }
        var busy by remember { mutableStateOf(false) }
        val latest = history.firstOrNull { it.optString("status") == "running" } ?: history.firstOrNull()
        val running = history.any { it.optString("status") == "running" }
        val tasks = remember(installed) { repository.localItems() }
        fun key(item: JSONObject) = "${item.getString("pluginId")}:${item.getString("actionId")}"
        val selected = tasks.filter { key(it) in checked }
        val tabs = listOf("首页", "任务", "计划", "设置")
        val icons = listOf(Icons.Default.Home, Icons.AutoMirrored.Filled.List, Icons.Default.DateRange, Icons.Default.Settings)
        LaunchedEffect(Unit) {
            if (!bootEnabled) runCatching { repository.maa.restoreRoot() }.onFailure { repository.notice.value = it.message.orEmpty() }
        }
        LaunchedEffect(paired) { if (paired) repository.enableForegroundConnection() }
        LaunchedEffect(running) { if (running) showLogs = true }

        MaterialTheme(colorScheme = if (dark) darkColorScheme(primary = Color(0xFFA9CDAE)) else lightColorScheme(primary = Color(0xFF176953), background = Color(0xFFFAF9F6))) {
            Scaffold(topBar = { TopAppBar(title = { Text(if (page == 0) "AutoHub" else tabs[page]) }, actions = {
                Text(if (online) "在线" else if (paired) "离线" else "未绑定", Modifier.padding(end = 18.dp),
                    style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
            }) }, bottomBar = {
                NavigationBar {
                    tabs.forEachIndexed { index, title -> NavigationBarItem(selected = page == index, onClick = { page = index }, icon = { Icon(icons[index], null) }, label = { Text(title) }) }
                }
            }) { padding ->
                when (page) {
                    0 -> LazyColumn(Modifier.padding(padding).fillMaxSize().padding(horizontal = 14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        item { Section(android.os.Build.MODEL) {
                            Text(when {
                                running -> "任务执行中"
                                !paired -> "配对第一台设备"
                                !online -> "正在等待连接"
                                else -> "设备待命"
                            }, style = MaterialTheme.typography.headlineSmall)
                            if (!paired) Text("在管理端选择「设备管理 → 配对设备」，然后在设置中输入配对码。")
                            if (!paired || !online) OutlinedButton(onClick = { page = 3 }) { Text("打开连接设置") }
                            if (running) Button(onClick = { repository.stop() }) { Text("停止执行") }
                            latest?.let {
                                Text("最近运行 · " + runStatus(it.optString("status")))
                                if (running) LinearProgressIndicator(progress = { it.optInt("progress") / 100f }, modifier = Modifier.fillMaxWidth())
                                it.optJSONArray("events")?.let { events -> events.optJSONObject(events.length() - 1) }?.let { event ->
                                    Text(event.optString("message"), style = MaterialTheme.typography.bodyMedium, maxLines = 2)
                                }
                            }
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Button(onClick = { showLogs = false; page = 1 }) { Text("任务列表") }
                                OutlinedButton(onClick = { showLogs = true; page = 1 }) { Text("运行日志") }
                            }
                        } }
                        if (notice.isNotBlank()) item { Text(notice, color = if (notice.startsWith("正在")) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.error) }
                        item { ControllerSettings(repository, paired, running) }
                        item { Section("资源") { Text("${installed.size} 个已安装插件"); installed.forEach { Text("${it.getString("name")} ${it.getString("version")}") } } }

                    }
                    1 -> Column(Modifier.padding(padding).fillMaxSize().padding(horizontal = 14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(if (running) "任务执行中" else "共 ${tasks.size} 项任务 · 已选 ${selected.size} 项", style = MaterialTheme.typography.titleMedium)
                        if (!showLogs) OutlinedTextField(value = search, onValueChange = { search = it },
                            label = { Text("搜索任务或插件") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            FilterChip(!showLogs, { showLogs = false }, { Text("任务列表") })
                            FilterChip(showLogs, { showLogs = true }, { Text("运行日志") })
                        }
                        if (showLogs) {
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                if (latest == null) Text("暂无运行记录") else {
                                    val progress = latest.optInt("progress")
                                    val events = latest.getJSONArray("events")
                                    val last = events.optJSONObject(events.length() - 1)
                                    val lastTime = last?.optString("time").orEmpty()
                                    val activeLog = latest.optString("status") == "running"
                                    var now by remember { mutableLongStateOf(System.currentTimeMillis()) }
                                    LaunchedEffect(activeLog) {
                                        while (activeLog) {
                                            now = System.currentTimeMillis()
                                            delay(1000)
                                        }
                                    }
                                    val elapsed = runCatching { (now - OffsetDateTime.parse(lastTime).toInstant().toEpochMilli()) / 1000 }.getOrDefault(0)
                                    val total = latest.optJSONArray("items")?.length() ?: 0
                                    val done = kotlin.math.ceil(progress * total / 100.0).toInt()
                                    Text("${runStatus(latest.optString("status"))} · 已完成 $done/$total 项任务")
                                    LinearProgressIndicator(progress = { progress / 100f }, modifier = Modifier.fillMaxWidth())
                                    if (last != null) {
                                        Text(last.optString("message"), style = MaterialTheme.typography.bodyMedium)
                                        Text("更新于 ${runTime(lastTime)}", style = MaterialTheme.typography.bodySmall)
                                    }
                                    if (activeLog && elapsed >= 30) Text("已等待 $elapsed 秒，暂无新的执行阶段")
                                    if (activeLog && paired && !online) Text("与管理端断开，日志将在重连后补传")
                                    LazyColumn(Modifier.weight(1f)) { items(events.length(), key = { events.length() - it }) { index ->
                                        val event = events.getJSONObject(events.length() - 1 - index)
                                        ListItem(headlineContent = { Text(event.getString("message")) }, supportingContent = { Text(runTime(event.getString("time"))) })
                                    } }
                                }
                            }
                        } else LazyColumn(Modifier.weight(1f)) {
                            if (tasks.isEmpty()) item { Text("暂无已安装的插件任务") }
                            items(tasks.filter { it.optString("name").contains(search, true) || it.optString("pluginId").contains(search, true) }, key = { key(it) }) { task ->
                                val id = key(task)
                                ListItem(headlineContent = { Text(task.getString("name")) }, supportingContent = { Text("${task.getString("pluginId")} · 执行 ${config[id] ?: 1} 次") },
                                    leadingContent = { Checkbox(id in checked, { checked = if (it) checked + id else checked - id }, enabled = !running) },
                                    trailingContent = { TextButton(onClick = { options = task }, enabled = !running) { Text("配置") } })
                            }
                        }
                        if (notice.isNotBlank()) Text(notice)
                        Button(onClick = {
                            if (running) repository.stop() else scope.launch {
                                val items = selected.map { JSONObject(it.toString()).put("configuration", JSONObject().put("count", config[key(it)] ?: 1)) }
                                repository.startLocal(items)
                                showLogs = true
                            }
                        }, modifier = Modifier.fillMaxWidth(), enabled = running || selected.isNotEmpty()) { Text(if (running) "停止执行" else "开始执行（${selected.size}）") }
                    }
                    2 -> LazyColumn(Modifier.padding(padding).fillMaxSize().padding(horizontal = 14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        item { Section("每日计划") {
                            Text("已启用 " + plans.count { it.optBoolean("enabled") } + " 项，共 " + plans.size + " 项")
                            Button(onClick = { if (selected.isEmpty()) { showLogs = false; page = 1 } else addPlan = true },
                                modifier = Modifier.fillMaxWidth()) { Text(if (selected.isEmpty()) "选择任务" else "为所选任务新增计划") }
                        } }
                        if (selected.isEmpty()) item { Text("先在任务页勾选计划要执行的任务。") }
                        items(plans.sortedBy { it.optString("time") }, key = { it.getString("id") }) { plan ->
                            ListItem(headlineContent = { TextButton(onClick = { editingPlan = plan }) { Text(plan.getString("time")) } }, supportingContent = { Text("每天 · ${plan.getJSONArray("tasks").length()} 项任务") }, trailingContent = {
                                Switch(plan.getBoolean("enabled"), onCheckedChange = { enabled -> scope.launch {
                                    val updated = JSONObject(plan.toString()).put("enabled", enabled)
                                    saveSchedule(this@MainActivity, repository, updated)
                                } })
                            })
                        }
                    }
                    else -> LazyColumn(Modifier.padding(padding).fillMaxSize().padding(horizontal = 14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        if (paired) item { Section("测试应用") {
                            remember(repository) { repository.testApps() }?.let { TestAppSettings(it, running) }
                        } }
                        item { Section("调试控制") {
                            val enabled by repository.debugBar.enabled.collectAsState()
                            Row(verticalAlignment = Alignment.CenterVertically) {
                                Text("运行时显示悬浮控制栏", Modifier.weight(1f))
                                Switch(checked = enabled, enabled = !running, onCheckedChange = { value ->
                                    if (value && !android.provider.Settings.canDrawOverlays(this@MainActivity)) {
                                        startActivity(Intent(android.provider.Settings.ACTION_MANAGE_OVERLAY_PERMISSION,
                                            android.net.Uri.parse("package:$packageName")))
                                    } else repository.debugBar.enable(value)
                                })
                            }
                            Text("授权后请返回开启。调试任务首阶段暂停，普通任务正常运行。悬浮栏可能遮挡识别区域。")
                        } }
                        item { Section("连接与托管") {
                            Text(if (online) "已连接" else if (paired) "等待重连" else "未绑定")
                            if (paired && !online) OutlinedButton(onClick = { repository.enableForegroundConnection() }) {
                                Text("重新连接")
                            }
                            OutlinedTextField(address, { address = it }, label = { Text("服务地址") }, placeholder = { Text("192.168.1.10:8080") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                            OutlinedTextField(code, { code = it.filter { digit -> digit in '0'..'9' }.take(6) }, label = { Text("6 位配对码") },
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number), singleLine = true, modifier = Modifier.fillMaxWidth())
                            OutlinedTextField(name, { name = it }, label = { Text("设备名称") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                            Button(enabled = !busy && !paired && address.isNotBlank() && code.length == 6, onClick = {
                                if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 101)
                                busy = true
                                scope.launch {
                                    runCatching { repository.pair(address.trim(), code, name) }.onFailure { repository.notice.value = it.message ?: "配对失败" }
                                    busy = false
                                }
                            }) { Text("绑定设备") }
                        } }
                        item { Section("显示") { Row(verticalAlignment = Alignment.CenterVertically) { Text("深色主题", Modifier.weight(1f)); Switch(dark, { dark = it }) } } }
                        if (notice.isNotBlank()) item { Text(notice, color = MaterialTheme.colorScheme.error) }
                    }
                }
            }
            options?.let { task ->
                val id = key(task)
                var count by remember(id) { mutableStateOf((config[id] ?: 1).toString()) }
                ModalBottomSheet(onDismissRequest = { options = null }) {
                    Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                        Text(task.getString("name"), style = MaterialTheme.typography.titleLarge)
                        OutlinedTextField(count, { count = it }, label = { Text("执行次数（1–5）") })
                        Button(enabled = count.toIntOrNull()?.let { it in 1..5 } == true, onClick = { scope.launch { repository.saveCount(id, count.toInt()); options = null } }) { Text("保存参数") }
                    }
                }
            }
            if (addPlan || editingPlan != null) {
                val previous = editingPlan
                fun closeEditor() { addPlan = false; editingPlan = null }
                var time by remember(previous) { mutableStateOf(previous?.getString("time") ?: "09:00") }
                val valid = Regex("(?:[01][0-9]|2[0-3]):[0-5][0-9]").matches(time)
                AlertDialog(onDismissRequest = ::closeEditor, title = { Text(if (previous == null) "新增计划" else "编辑计划") }, text = { OutlinedTextField(time, { time = it }, label = { Text("每天执行时间（HH:mm）") }) },
                    confirmButton = { TextButton(enabled = valid, onClick = { scope.launch {
                        val plan = if (previous != null) JSONObject(previous.toString()).put("time", time) else
                            JSONObject().put("id", java.util.UUID.randomUUID().toString()).put("time", time).put("enabled", true)
                                .put("tasks", org.json.JSONArray(selected.map { JSONObject(it.toString()).put("configuration", JSONObject().put("count", config[key(it)] ?: 1)) }))
                        saveSchedule(this@MainActivity, repository, plan)
                        closeEditor()
                    } }) { Text("保存") } }, dismissButton = { TextButton(onClick = ::closeEditor) { Text("取消") } })
            }
        }
    }
}

private val runTimeFormat = DateTimeFormatter.ofPattern("MM-dd HH:mm:ss").withZone(ZoneId.systemDefault())
private fun runTime(value: String): String = runCatching { runTimeFormat.format(OffsetDateTime.parse(value).toInstant()) }.getOrDefault(value)

@Composable
private fun Section(title: String, content: @Composable ColumnScope.() -> Unit) {
    Card(Modifier.fillMaxWidth()) { Column(Modifier.padding(14.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) { Text(title, style = MaterialTheme.typography.titleMedium); content() } }
}

private fun runStatus(status: String) = when (status) { "running" -> "执行中"; "done" -> "已完成"; "stopped" -> "已停止"; "failed" -> "执行失败"; else -> "等待执行" }
