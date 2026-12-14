package dev.autohub.app

enum class ControllerStatus(val label: String) {
    OFFLINE("未启动"), DISCONNECTED("未连接"), UNAUTHORIZED("未授权"),
    WAITING("等待 Root 授权"), GRANTED("已授权"), DENIED("已拒绝"),
    TIMEOUT("授权超时"), FAILED("未授权或连接失败");

    fun canEnableBoot(root: Boolean, paired: Boolean) = root && paired && this == GRANTED
}

internal fun shizukuPermission(connected: Boolean, granted: () -> Boolean): ControllerStatus = when {
    !connected -> ControllerStatus.OFFLINE
    granted() -> ControllerStatus.GRANTED
    else -> ControllerStatus.UNAUTHORIZED
}
