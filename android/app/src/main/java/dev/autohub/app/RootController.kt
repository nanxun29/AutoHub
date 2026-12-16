package dev.autohub.app

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.os.IBinder
import android.os.Process
import com.topjohnwu.superuser.Shell
import com.topjohnwu.superuser.ipc.RootService

// Bound only through libsu. The application, network client and database keep their app UID.
class RootController : RootService() {
    private val controller = MaaService()

    override fun onBind(intent: Intent): IBinder {
        check(Process.myUid() == 0) { "执行服务未获得 Root 权限" }
        return controller
    }

    override fun onDestroy() {
        controller.destroy()
        super.onDestroy()
    }
}

internal val Context.controllerPrefs get() = getSharedPreferences("controller", Context.MODE_PRIVATE)
internal val Context.bootEnabled get() = controllerPrefs.getBoolean("root", false) &&
    controllerPrefs.getBoolean("boot", false)

class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val action = intent.action
        val isPackageReplaced = action == Intent.ACTION_MY_PACKAGE_REPLACED
        val isBoot = action == Intent.ACTION_BOOT_COMPLETED || action == "android.intent.action.QUICKBOOT_POWERON"
        if (!isPackageReplaced && (!isBoot || !context.bootEnabled)) return
        try {
            context.startForegroundService(Intent(context, ConnectionService::class.java))
        } catch (e: IllegalStateException) {
            android.util.Log.w("AutoHub", "系统限制开机启动，尝试通过 Root 拉起保活服务", e)
            val pkg = context.packageName
            Shell.cmd(
                "cmd deviceidle whitelist +$pkg",
                "appops set $pkg RUN_IN_BACKGROUND allow",
                "appops set $pkg RUN_ANY_IN_BACKGROUND allow",
                "appops set $pkg START_FOREGROUND allow",
                "am start-foreground-service -n $pkg/${ConnectionService::class.java.name}",
            ).submit()
        }
    }
}
