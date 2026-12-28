import { App, Badge, Button, Descriptions, Flex, Tag, Typography } from 'antd';
import React, { useState } from 'react';
import { api, displayTime, json, online, type Device } from '../api';
import { formatBytes } from './console/terminology';

const labels: Record<string, string> = {
  screen: '画面采集', remote: '远程操作', debug: '单步调试', interactive: '人工处理',
  loopScreen: '循环识别', widget: '控件', widgetV2: '控件 V2', ocr: 'OCR 预览',
  apps: '应用列表', appTests: '应用测试', install: '应用安装', uninstall: '插件卸载', recognition: '识别策略',
};
const auth: Record<string, string> = {
  OFFLINE: '未启动', DISCONNECTED: '未连接', UNAUTHORIZED: '未授权', WAITING: '等待授权',
  GRANTED: '已授权', DENIED: '已拒绝', TIMEOUT: '授权超时', FAILED: '授权或连接失败',
};

export default function DeviceHealth({
  device,
  compact,
  unconfirmed = false,
}: {
  device: Device;
  compact?: boolean;
  unconfirmed?: boolean;
}) {
  const { message } = App.useApp();
  const [resettingDisplay, setResettingDisplay] = useState(false);
  const h = device.health;
  const live = online(device);
  const stale = !h || Date.now() - Date.parse(h.reportedAt) > 90_000;
  const low = h && h.battery >= 0 && h.battery < 20 && !h.charging;
  const permMissing = Boolean(live && !stale && h && h.authorization !== 'GRANTED');
  const issue = unconfirmed
    ? '断联待核实'
    : !live
      ? '离线'
      : stale
        ? '暂无近期报告'
        : permMissing
          ? `${h!.controller} ${auth[h!.authorization] || '权限未知'}`
          : low
            ? '电量偏低'
            : h && h.freeBytes < 512 * 1024 * 1024
              ? '存储不足'
              : '';
  const battery = !h || h.battery < 0 ? '电量未知' : `${h.battery}%${h.charging ? ' · 充电中' : ''}`;

  if (compact) {
    return (
      <Badge
        status={unconfirmed ? 'warning' : !live || stale ? 'default' : issue ? 'warning' : 'success'}
        text={issue || battery}
      />
    );
  }

  const capabilities = Object.entries(labels).filter(([key]) => device.capabilities?.[key]);
  const checkSteps = unconfirmed
    ? ['先在手机端确认当前任务是否已结束', '恢复网络连接后，在「执行记录」中核实或强停对应记录']
    : !live
      ? ['确认手机端 AutoHub 正在运行且未被系统省电策略限制', '检查手机网络与管理端连通性']
      : permMissing
        ? [`在手机端打开 AutoHub 重新授予 ${h?.controller || '执行'} 权限`, '授权后等待 30 秒刷新确认']
        : stale
          ? ['等待手机端下一次健康心跳（每 30 秒上报）或升级客户端版本']
          : [];

  const handleResetDisplay = async () => {
    setResettingDisplay(true);
    try {
      await api(`/devices/${encodeURIComponent(device.id)}/display`, json('POST', { op: 'reset' }));
      message.success('已恢复设备默认分辨率与旋转设置');
    } catch (err) {
      message.error(err instanceof Error ? err.message : '恢复默认分辨率失败');
    } finally {
      setResettingDisplay(false);
    }
  };

  return (
    <Flex vertical gap={12}>
      {checkSteps.length > 0 && (
        <Typography.Text type={unconfirmed || permMissing ? 'warning' : 'secondary'} style={{ fontSize: 12 }}>
          {issue ? `${issue}：` : ''}{checkSteps.join('；')}
        </Typography.Text>
      )}
      {(h || device.clientVersion) && <Descriptions
        title="设备状态"
        size="small"
        column={2}
        extra={live && device.capabilities?.remote ? (
          <Button size="small" loading={resettingDisplay} onClick={() => void handleResetDisplay()}>
            恢复默认分辨率
          </Button>
        ) : undefined}
        items={[
          { key: 'version', label: '手机端版本', children: device.clientVersion || '未上报' },
          { key: 'state', label: '健康状态', children: issue || '正常' },
          { key: 'controller', label: '执行权限', children: h ? `${h.controller} · ${auth[h.authorization] || '权限未知'}` : '未上报' },
          { key: 'battery', label: '电量', children: battery },
          { key: 'space', label: '可用空间', children: h ? formatBytes(h.freeBytes) : '未上报' },
          { key: 'python', label: 'Python 运行时', children: h?.pythonRuntime || '未内置' },
          {key:'clock',label:'设备时钟',children:!h?.deviceMillis?'未上报':Math.abs(h.clockOffsetSeconds??0)>60?
            <span style={{color:'var(--ant-color-warning,#d48806)'}}>比服务器{(h.clockOffsetSeconds??0)>0?'快':'慢'}约 {Math.abs(h.clockOffsetSeconds??0)} 秒，建议开启自动校时</span>:'与服务器相差不超过 1 分钟'},
          { key: 'time', label: '状态更新', children: h ? displayTime(h.reportedAt) : '未上报' },
        ]}
      />}
      {capabilities.length > 0 && <>
      <Typography.Text type="secondary">支持的功能</Typography.Text>
      <Flex wrap gap={6}>
        {capabilities.map(([key, label]) => <Tag key={key}>{label}</Tag>)}
      </Flex>
      </>}
    </Flex>
  );
}
