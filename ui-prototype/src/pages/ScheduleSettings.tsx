import { Alert, Button, Checkbox, Flex, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, displayTime, json, type Device, type Workspace as WorkspaceData } from '../api';
import type { Receiver } from './NotificationSettings';

type Schedule = {
  id: string;
  name: string;
  enabled: boolean;
  deviceIds: string[];
  pluginId: string;
  actionId: string;
  taskName: string;
  count: number;
  timeOfDay: string;
  timeZone?: string;
  weekdays: number[];
  jitterMinutes: number;
  retryLimit: number;
  notifyReceiverId: string;
  notifyOn: 'never' | 'failed' | 'always';
  vars?: Record<string, string>;
  nextRunAt?: string;
  lastRunAt?: string;
  lastStatus: string;
  lastError: string;
};

type ScheduleForm = {
  name: string;
  enabled: boolean;
  deviceIds: string[];
  pluginAction: string;
  count: number;
  timeOfDay: string;
  timeZone?: string;
  weekdays: number[];
  jitterMinutes: number;
  retryLimit: number;
  notifyReceiverId?: string;
  notifyOn: 'never' | 'failed' | 'always';
  varsText?: string;
};

function parseVarsText(raw?: string): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  for (const line of (raw ?? '').split(/\r?\n/)) {
    const idx = line.indexOf('=');
    if (idx <= 0) continue;
    const k = line.slice(0, idx).trim();
    const v = line.slice(idx + 1).trim();
    if (k) out[k] = v;
  }
  return Object.keys(out).length ? out : undefined;
}

function formatVarsText(vars?: Record<string, string>): string {
  if (!vars) return '';
  return Object.entries(vars).map(([k, v]) => `${k}=${v}`).join('\n');
}

const weekdayOptions = [
  { label: '日', value: 0 },
  { label: '一', value: 1 },
  { label: '二', value: 2 },
  { label: '三', value: 3 },
  { label: '四', value: 4 },
  { label: '五', value: 5 },
  { label: '六', value: 6 },
];

export default function ScheduleSettings({ devices, versions }: { devices: Device[]; versions: WorkspaceData['versions'] }) {
  const zones = (Intl as typeof Intl & { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.('timeZone') || ['Asia/Shanghai'];
  const [rows, setRows] = useState<Schedule[]>([]);
  const [receiverError, setReceiverError] = useState(false);
  const [receivers, setReceivers] = useState<Receiver[]>([]);
  const [editing, setEditing] = useState<Schedule | 'new'>();
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<ScheduleForm>();

  const latestByPlugin = new Map<string, WorkspaceData['versions'][number]>();
  for (const v of versions) {
    if (!latestByPlugin.has(v.pluginId)) latestByPlugin.set(v.pluginId, v);
  }
  const taskOptions = Array.from(latestByPlugin.values()).flatMap((v) =>
    v.manifest.tasks.map((t) => ({
      value: `${v.pluginId}:${t.id}`,
      label: `${v.manifest.name} · ${t.name}（${v.version}）`,
      taskName: t.name,
    })),
  );

  async function refresh() {
    try {
      const [s, r] = await Promise.all([
        api<Schedule[]>('/schedules'),
        api<Receiver[]>('/notifications').catch(() => null),
      ]);
      setRows(s);
      setReceiverError(r === null);
      if (r) setReceivers(r);
    } catch (e) {
      setError((e as Error).message);
    }
  }

  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => { void refresh(); }, 15000);
    return () => window.clearInterval(timer);
  }, []);

  function open(item: Schedule | 'new') {
    setError('');
    setEditing(item);
    form.resetFields();
    if (item === 'new') {
      form.setFieldsValue({
        enabled: true,
        count: 1,
        timeOfDay: '08:00',
        timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
        weekdays: [0, 1, 2, 3, 4, 5, 6],
        jitterMinutes: 5,
        retryLimit: 1,
        notifyOn: 'failed',
      });
    } else {
      form.setFieldsValue({
        name: item.name,
        enabled: item.enabled,
        deviceIds: item.deviceIds,
        pluginAction: `${item.pluginId}:${item.actionId}`,
        count: item.count,
        timeOfDay: item.timeOfDay,
        timeZone: item.timeZone || '',
        weekdays: item.weekdays,
        jitterMinutes: item.jitterMinutes,
        retryLimit: item.retryLimit,
        notifyReceiverId: item.notifyReceiverId || undefined,
        notifyOn: item.notifyOn || 'failed',
        varsText: formatVarsText(item.vars),
      });
    }
  }

  async function save(values: ScheduleForm) {
    setSaving(true);
    setError('');
    try {
      const [pluginId, actionId] = values.pluginAction.split(':');
      const matched = taskOptions.find((t) => t.value === values.pluginAction);
      const body = {
        name: values.name,
        enabled: values.enabled,
        deviceIds: values.deviceIds,
        pluginId,
        actionId,
        taskName: matched?.taskName ?? values.name,
        count: values.count,
        timeOfDay: values.timeOfDay,
        timeZone: values.timeZone || '',
        weekdays: values.weekdays,
        jitterMinutes: values.jitterMinutes,
        retryLimit: values.retryLimit,
        notifyReceiverId: values.notifyReceiverId ?? '',
        notifyOn: values.notifyReceiverId ? values.notifyOn : 'never',
        vars: parseVarsText(values.varsText),
      };
      const isEdit = editing && editing !== 'new';
      await api(isEdit ? `/schedules/${editing.id}` : '/schedules', json(isEdit ? 'PUT' : 'POST', body));
      setEditing(undefined);
      await refresh();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Flex vertical gap="middle">
      <Alert
        type="info"
        showIcon
        title="服务端统一管理所有云手机的定时计划"
        description="支持多设备同时调度、随机抖动防风控，以及任务完成/失败后自动推送到微信 ClawBot 或 Webhook（失败时附带现场截图）。历史记录自动保留最近 30 天 / 500 条。"
      />
      {receiverError && <Alert type="warning" title="通知渠道加载失败，将自动重试" action={<Button onClick={() => void refresh()}>重试</Button>} />}
      {error && !editing && <Alert closable type="error" title={error} onClose={() => setError('')} />}
      {notice && <Alert closable type="success" title={notice} onClose={() => setNotice('')} />}
      <div><Button type="primary" onClick={() => open('new')}>新增定时计划</Button></div>
      <Table<Schedule>
        rowKey="id"
        pagination={false}
        dataSource={rows}
        scroll={{ x: 760 }}
        columns={[
          { title: '名称', dataIndex: 'name' },
          {
            title: '设备',
            render: (_, r) => (
              <Space wrap size={4}>
                {r.deviceIds.map((id) => (
                  <Tag key={id}>{devices.find((d) => d.id === id)?.name ?? id.slice(0, 8)}</Tag>
                ))}
              </Space>
            ),
          },
          { title: '时间', render: (_, r) => `${r.timeOfDay} ${r.timeZone || '服务器本地时间'}${r.jitterMinutes ? ` (+0~${r.jitterMinutes}分)` : ''}` },
          { title: '下次执行（本地时间）', render: (_, r) => (r.enabled && r.nextRunAt ? displayTime(r.nextRunAt) : '已停用') },
          {
            title: '最近状态',
            render: (_, r) => {
              if (!r.lastRunAt) return <Typography.Text type="secondary">尚未执行</Typography.Text>;
              const color = r.lastStatus === 'ok' ? 'green' : r.lastStatus === 'partial' ? 'orange' : 'red';
              return (
                <Space size={4}>
                  <Tooltip title={r.lastError || displayTime(r.lastRunAt)}>
                    <Tag color={color}>{r.lastStatus === 'ok' ? '已触发' : r.lastStatus === 'partial' ? '部分跳过' : '未触发'}</Tag>
                  </Tooltip>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>{displayTime(r.lastRunAt)}</Typography.Text>
                </Space>
              );
            },
          },
          {
            title: '操作',
            render: (_, r) => (
              <Space>
                <Button type="link" onClick={async () => {
                  setError(''); setNotice('');
                  try {
                    const res = await api<{ started: number; skipped?: string[] }>(`/schedules/${r.id}/run`, { method: 'POST' });
                    setNotice(`「${r.name}」已触发 ${res.started} 台设备${res.skipped?.length ? `，跳过：${res.skipped.join('；')}` : ''}`);
                    await refresh();
                  } catch (e) { setError((e as Error).message); }
                }}>立即执行</Button>
                <Button type="link" onClick={() => open(r)}>编辑</Button>
                <Popconfirm title={`删除定时计划「${r.name}」？`} okText="删除" okButtonProps={{ danger: true }} onConfirm={async () => {
                  try { await api(`/schedules/${r.id}`, { method: 'DELETE' }); await refresh(); }
                  catch (e) { setError((e as Error).message); }
                }}><Button type="link" danger>删除</Button></Popconfirm>
              </Space>
            ),
          },
        ]}
      />
      <Modal
        title={editing === 'new' ? '新增定时计划' : '编辑定时计划'}
        open={!!editing}
        forceRender
        onCancel={() => setEditing(undefined)}
        onOk={() => form.submit()}
        confirmLoading={saving}
      >
        {error && editing && <Alert type="error" title={error} style={{ marginBottom: 12 }} />}
        <Form form={form} layout="vertical" onFinish={(v) => void save(v)}>
          <Form.Item name="name" label="计划名称" rules={[{ required: true }]}><Input maxLength={80} placeholder="例如：每日云盘签到" /></Form.Item>
          <Form.Item name="enabled" label="启用状态" valuePropName="checked"><Switch /></Form.Item>
          <Form.Item name="deviceIds" label="目标设备（可多选）" rules={[{ required: true, message: '请至少选择一台设备' }]}>
            <Select mode="multiple" placeholder="选择执行设备" options={devices.map((d) => ({ value: d.id, label: d.name }))} />
          </Form.Item>
          <Form.Item name="pluginAction" label="插件任务" rules={[{ required: true, message: '请选择插件任务' }]}>
            <Select placeholder="选择已发布的插件任务" options={taskOptions} />
          </Form.Item>
          <Space wrap style={{ width: '100%' }}>
            <Form.Item name="timeZone" label="计划时区">
              <Select style={{ width: 192 }} showSearch={{ optionFilterProp: 'label' }} options={[{ value: '', label: '服务器本地时间' }, ...Array.from(new Set(['UTC', Intl.DateTimeFormat().resolvedOptions().timeZone, ...zones])).map(value => ({ value, label: value }))]} />
            </Form.Item>
            <Form.Item name="timeOfDay" label="触发时间 (HH:MM)" rules={[{ required: true, pattern: /^([01]\d|2[0-3]):[0-5]\d$/, message: '格式如 08:30' }]}>
              <Input style={{ width: 120 }} placeholder="08:00" />
            </Form.Item>
            <Form.Item name="jitterMinutes" label="随机抖动（分钟）"><InputNumber min={0} max={60} precision={0} style={{ width: 110 }} /></Form.Item>
            <Form.Item name="count" label="执行次数"><InputNumber min={1} max={5} precision={0} style={{ width: 90 }} /></Form.Item>
            <Form.Item name="retryLimit" label="失败重试"><InputNumber min={0} max={2} precision={0} style={{ width: 90 }} /></Form.Item>
          </Space>
          <Form.Item name="weekdays" label="重复星期" rules={[{ required: true }]}>
            <Checkbox.Group options={weekdayOptions} />
          </Form.Item>
          <Form.Item name="notifyReceiverId" label="结果通知接收端（可选）">
            <Select allowClear placeholder="不发送结果通知" options={receivers.map((r) => ({
              value: r.id,
              label: `${r.name}（${r.transport === 'clawbot' ? '微信 ClawBot' : r.transport === 'webhook' ? 'Webhook' : 'WebSocket'}）`,
            }))} />
          </Form.Item>
          <Form.Item name="notifyOn" label="通知时机">
            <Select options={[
              { value: 'failed', label: '仅失败时通知（附失败截图）' },
              { value: 'always', label: '完成与失败均通知' },
              { value: 'never', label: '不通知' },
            ]} />
          </Form.Item>
          <Form.Item name="varsText" label="初始流程变量（可选，每行 key=value）">
            <Input.TextArea rows={2} placeholder={'account=13800001111\nkeyword=每日签到'} />
          </Form.Item>
        </Form>
      </Modal>
    </Flex>
  );
}
