import {
  Alert,
  Button,
  Card,
  Descriptions,
  Drawer,
  Flex,
  Input,
  Modal,
  QRCode,
  Select,
  Space,
  Steps,
  Tag,
  Typography,
} from 'antd';
import React, { useEffect, useState } from 'react';
import { displayTime, type Device, type Run, type Task, type Workspace as WorkspaceData } from '../../api';
import { ACTION_ICONS, StatusTag } from './icons';
import { formatDuration } from './terminology';

// R12: Step-by-step pairing guide with expiry countdown and regeneration.
export function PairingGuidePanel({
  pair,
  devices,
  regenerating,
  onRegenerate,
}: {
  pair?: { code: string; expiresAt: string; deviceId?: string; deviceName?: string };
  devices?: Device[];
  regenerating: boolean;
  onRegenerate: (deviceId?: string) => void;
}) {
  const [now, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, []);

  const remainingMs = pair ? Date.parse(pair.expiresAt) - now : 0;
  const expired = !pair || remainingMs <= 0;
  const targetDeviceId = pair?.deviceId || undefined;
  const qrValue = pair ? `autohub://pair?url=${encodeURIComponent(window.location.origin)}&code=${pair.code}` : '';

  return (
    <Flex vertical gap={16}>
      {devices && devices.length > 0 && (
        <Flex vertical gap={6}>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            配对目标（重装 App 后可选择现有设备重新配对）
          </Typography.Text>
          <Select
            allowClear
            placeholder="新增设备（默认）"
            disabled={regenerating}
            value={targetDeviceId}
            onChange={(val) => onRegenerate(val || undefined)}
            options={devices.map((d) => ({ value: d.id, label: d.name }))}
          />
        </Flex>
      )}
      {pair?.deviceId && (
        <Alert
          type="info"
          showIcon
          title={`正在重新配对到现有设备「${pair.deviceName || pair.deviceId}」`}
          description="配对成功后将保留该设备的任务、定时计划与历史记录，旧凭据自动失效。"
        />
      )}
      <Steps
        orientation="vertical"
        size="small"
        current={expired ? 0 : 1}
        items={[
          { title: '生成一次性配对码', description: '配对码仅在有效期内可使用一次。' },
          { title: '打开手机端 AutoHub', description: '进入手机端「设置 → 连接与托管」，点击「扫码配对」扫描下方二维码，或手动输入服务地址与配对码。' },
          { title: '确认连接与权限', description: '配对成功后在手机端授予 Shizuku 或 Root 执行权限。' },
        ]}
      />
      {expired ? (
        <Alert
          type="warning"
          showIcon
          title="当前配对码已过期或尚未生成"
          description="请点击下方按钮重新生成新的配对码。"
          action={
            <Button type="primary" size="small" loading={regenerating} onClick={() => onRegenerate(targetDeviceId)}>
              重新生成
            </Button>
          }
        />
      ) : (
        <Card size="small">
          <Flex gap={16} align="center" wrap>
            <Flex vertical align="center" gap={4}>
              <QRCode value={qrValue} size={160} bordered={false} />
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                手机端扫码一键配对
              </Typography.Text>
            </Flex>
            <Flex vertical flex={1} style={{ minWidth: 200 }}>
              <Descriptions
                column={1}
                size="small"
                items={[
                  {
                    label: '配对码',
                    children: <Typography.Text copyable code style={{ fontSize: 16 }}>{pair.code}</Typography.Text>,
                  },
                  { label: '服务地址', children: <Typography.Text copyable style={{ fontSize: 12 }}>{window.location.origin}</Typography.Text> },
                  { label: '过期时间', children: displayTime(pair.expiresAt) },
                  { label: '剩余有效时间', children: <Tag color={remainingMs < 60_000 ? 'warning' : 'success'}>{formatDuration(remainingMs)}</Tag> },
                ]}
              />
              <Button style={{ marginTop: 10, alignSelf: 'flex-start' }} icon={ACTION_ICONS.refresh} loading={regenerating} onClick={() => onRegenerate(targetDeviceId)}>
                重新生成配对码
              </Button>
            </Flex>
          </Flex>
        </Card>
      )}
    </Flex>
  );
}

// S06: Pre-execution preview modal showing target device, versions, total runs, and masked parameters.
export function RunPreviewModal({
  open,
  device,
  tasks,
  data,
  debug,
  enqueue,
  loading,
  onConfirm,
  onCancel,
}: {
  open: boolean;
  device?: Device;
  tasks: Task[];
  data: WorkspaceData;
  debug: boolean;
  enqueue: boolean;
  loading: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const totalExecutions = tasks.reduce((sum, task) => {
    const rowCount = task.configuration.rows?.length || 1;
    return sum + rowCount * (task.configuration.count || 1);
  }, 0);

  return (
    <Modal
      open={open}
      title={debug ? '单步调试执行预览' : enqueue ? '加入队列执行预览' : '执行前确认与参数预览'}
      okText={debug ? '确认开始调试' : enqueue ? '确认加入队列' : '确认开始执行'}
      cancelText="取消"
      confirmLoading={loading}
      onOk={onConfirm}
      onCancel={onCancel}
      width={600}
      className="hub-modal-scroll"
      destroyOnHidden
    >
      <Flex vertical gap={12}>
        <Alert
          type="info"
          showIcon
          title={`目标设备：${device?.name || '未选择'} · 共 ${tasks.length} 项任务，合计执行 ${totalExecutions} 次`}
          description="敏感变量默认以掩码隐藏，点击眼睛图标可按需核对；提交后将等待设备确认。"
        />
        {tasks.map((task, idx) => {
          const installedVersion = device?.installed[task.pluginId] || '未安装（需先分发）';
          const rows = task.configuration.rows?.length ? task.configuration.rows : [{}];
          const baseVars = task.configuration.vars ?? {};
          return (
            <Card
              key={task.id}
              size="small"
              title={`${idx + 1}. ${task.name}`}
              extra={
                <Space size={4}>
                  <Tag>{task.pluginId}</Tag>
                  <Tag color="blue">v{installedVersion}</Tag>
                  <Tag>{rows.length} 组 × {task.configuration.count} 次</Tag>
                </Space>
              }
            >
              <Flex vertical gap={6}>
                {rows.slice(0, 5).map((row, rowIdx) => {
                  const merged = { ...baseVars, ...row };
                  const entries = Object.entries(merged);
                  return (
                    <div key={rowIdx}>
                      {rows.length > 1 && <Typography.Text strong style={{ fontSize: 12 }}>第 {rowIdx + 1} 组参数</Typography.Text>}
                      {entries.length === 0 ? (
                        <Typography.Text type="secondary" style={{ fontSize: 12, marginLeft: rows.length > 1 ? 8 : 0 }}>无自定义变量</Typography.Text>
                      ) : (
                        <Flex vertical gap={4} style={{ marginTop: 4 }}>
                          {entries.map(([k, v]) => (
                            <Flex key={k} align="center" gap={8}>
                              <Typography.Text style={{ fontSize: 12, minWidth: 96 }} className="hub-long-text">
                                {k}{Object.hasOwn(row, k) && Object.hasOwn(baseVars, k) ? '（覆盖）' : ''}
                              </Typography.Text>
                              <Input.Password
                                size="small"
                                readOnly
                                value={v}
                                aria-label={`${task.name} 第 ${rowIdx + 1} 组 ${k}`}
                                style={{ maxWidth: 240 }}
                              />
                            </Flex>
                          ))}
                        </Flex>
                      )}
                    </div>
                  );
                })}
                {rows.length > 5 && (
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    其余 {rows.length - 5} 组参数已折叠，将在提交时完整保留。
                  </Typography.Text>
                )}
              </Flex>
            </Card>
          );
        })}
      </Flex>
    </Modal>
  );
}

// S13: Batch stop modal listing exact scope first, sending per-run stop requests without auto force-stop.
export type BatchStopResult = {
  runId: string;
  deviceName: string;
  taskName: string;
  ok: boolean;
  message: string;
};

export function BatchStopModal({
  open,
  runs,
  devices,
  onStopOne,
  onClose,
}: {
  open: boolean;
  runs: Run[];
  devices: Device[];
  onStopOne: (runId: string) => Promise<void>;
  onClose: () => void;
}) {
  const [submitting, setSubmitting] = useState(false);
  const [results, setResults] = useState<BatchStopResult[] | null>(null);

  useEffect(() => {
    if (open) setResults(null);
  }, [open]);

  const stoppable = runs.filter((r) => r.status !== 'stopping' && r.status !== 'unconfirmed');
  const skipped = runs.filter((r) => r.status === 'stopping' || r.status === 'unconfirmed');

  const handleConfirm = async () => {
    setSubmitting(true);
    const out: BatchStopResult[] = [];
    for (const run of stoppable) {
      const deviceName = devices.find((d) => d.id === run.deviceId)?.name ?? run.deviceId.slice(0, 8);
      const taskName = run.items[0]?.name ?? run.id;
      try {
        await onStopOne(run.id);
        out.push({ runId: run.id, deviceName, taskName, ok: true, message: '已发送普通停止请求，等待设备确认' });
      } catch (err) {
        out.push({ runId: run.id, deviceName, taskName, ok: false, message: (err as Error).message });
      }
    }
    setResults(out);
    setSubmitting(false);
  };

  return (
    <Modal
      open={open}
      title="批量停止运行中的任务"
      onCancel={onClose}
      className="hub-modal-scroll"
      footer={
        results ? (
          <Button type="primary" onClick={onClose}>完成</Button>
        ) : (
          <Space>
            <Button onClick={onClose} disabled={submitting}>取消</Button>
            <Button type="primary" danger loading={submitting} disabled={stoppable.length === 0} onClick={() => void handleConfirm()}>
              确认发送停止请求（{stoppable.length}）
            </Button>
          </Space>
        )
      }
      destroyOnHidden
    >
      <Flex vertical gap={12}>
        <Alert
          type="warning"
          showIcon
          title="仅发送普通停止请求，不会自动强停"
          description="已处于「停止请求中」或「状态未知 · 待核实」的任务将被跳过，如需强停请在单条详情中单独核实。"
        />
        {!results ? (
          <>
            <Typography.Text strong>将发送停止请求的范围（{stoppable.length} 项）：</Typography.Text>
            {stoppable.map((r) => {
              const devName = devices.find((d) => d.id === r.deviceId)?.name ?? r.deviceId.slice(0, 8);
              return (
                <Flex key={r.id} justify="space-between" align="center" gap={8} style={{ padding: '4px 0', borderBottom: '1px solid var(--hub-border-subtle)' }}>
                  <span className="hub-long-text">{devName} · {r.items[0]?.name || r.id}</span>
                  <StatusTag kind="run" status={r.status} short />
                </Flex>
              );
            })}
            {skipped.length > 0 && (
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                已跳过 {skipped.length} 项（已在停止中或待核实状态）。
              </Typography.Text>
            )}
          </>
        ) : (
          <Flex vertical gap={8}>
            <Typography.Text strong>
              逐台反馈结果：成功发送 {results.filter((r) => r.ok).length} 项，失败 {results.filter((r) => !r.ok).length} 项
            </Typography.Text>
            {results.map((item) => (
              <Alert
                key={item.runId}
                type={item.ok ? 'success' : 'error'}
                showIcon
                title={`${item.deviceName} · ${item.taskName}`}
                description={item.message}
              />
            ))}
          </Flex>
        )}
      </Flex>
    </Modal>
  );
}

// Z03: Mobile filter drawer with Apply, Reset, Cancel, and active filter summary.
export function MobileFilterDrawer({
  open,
  title = '筛选条件',
  activeCount,
  onApply,
  onReset,
  onCancel,
  children,
}: {
  open: boolean;
  title?: string;
  activeCount: number;
  onApply: () => void;
  onReset: () => void;
  onCancel: () => void;
  children: React.ReactNode;
}) {
  return (
    <Drawer
      open={open}
      title={`${title}${activeCount > 0 ? `（已选 ${activeCount} 项）` : ''}`}
      placement="bottom"
      size="default"
      onClose={onCancel}
      footer={
        <Flex justify="space-between" gap={8}>
          <Button onClick={onReset}>重置</Button>
          <Space>
            <Button onClick={onCancel}>取消</Button>
            <Button type="primary" onClick={onApply}>应用筛选</Button>
          </Space>
        </Flex>
      }
    >
      <Flex vertical gap={12}>{children}</Flex>
    </Drawer>
  );
}
