import { Alert, Button, Checkbox, Collapse, Drawer, Flex, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Switch, Table, Tabs, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, displayTime, json, type Device, type Workspace as WorkspaceData } from '../api';
import type { Receiver } from './NotificationSettings';
import WebhookSettings from './WebhookSettings';

type CalendarEntry = { id:string; name:string; deviceId:string; start:string; end:string; conflict:boolean; maintenance:boolean };
type ScheduleHook = {
  type: 'action' | 'plugin';
  action?: 'WakeUp' | 'ScreenOff';
  pin?: string;
  pluginId?: string;
  actionId?: string;
};
type SchedulePolicy = {
  minBattery?: number;
  chargingOnly?: boolean;
  conflictPolicy?: 'queue' | 'skip';
  priority?: number;
  catchUpMinutes?: number;
  maintenanceStart?: string;
  maintenanceEnd?: string;
  failureLimit?: number;
  dependsOn?: string;
  groupName?: string;
};

function policyFields(value: SchedulePolicy) {
  return {
    minBattery: value.minBattery ?? 0,
    chargingOnly: value.chargingOnly || false,
    conflictPolicy: value.conflictPolicy || 'skip',
    priority: value.priority ?? 0,
    catchUpMinutes: value.catchUpMinutes ?? 0,
    maintenanceStart: value.maintenanceStart || '',
    maintenanceEnd: value.maintenanceEnd || '',
    failureLimit: value.failureLimit ?? 0,
    dependsOn: value.dependsOn || '',
    groupName: value.groupName?.trim() || '',
  } as const;
}

type Schedule = SchedulePolicy & {
  id: string;
  name: string;
  enabled: boolean;
  deviceIds: string[];
  pluginId: string;
  actionId: string;
  orchestrationId?: string;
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
  preHook?: ScheduleHook | null;
  postHook?: ScheduleHook | null;
  nextRunAt?: string;
  lastRunAt?: string;
  lastStatus: string;
  lastError: string;
};

type ScheduleForm = SchedulePolicy & {
  name: string;
  enabled: boolean;
  targetMode?: 'plugin' | 'orchestration';
  orchestrationId?: string;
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
  preHookMode?: 'none' | 'WakeUp' | 'ScreenOff' | 'plugin';
  preHookPin?: string;
  preHookPluginAction?: string;
  postHookMode?: 'none' | 'WakeUp' | 'ScreenOff' | 'plugin';
  postHookPin?: string;
  postHookPluginAction?: string;
};

function hookToForm(hook?: ScheduleHook | null): { mode: 'none' | 'WakeUp' | 'ScreenOff' | 'plugin'; pin: string; pluginAction?: string } {
  if (!hook) return { mode: 'none', pin: '' };
  if (hook.type === 'action' && (hook.action === 'WakeUp' || hook.action === 'ScreenOff')) {
    return { mode: hook.action, pin: hook.pin || '' };
  }
  if (hook.type === 'plugin' && hook.pluginId && hook.actionId) {
    return { mode: 'plugin', pin: '', pluginAction: `${hook.pluginId}:${hook.actionId}` };
  }
  return { mode: 'none', pin: '' };
}

function formToHook(mode?: string, pin?: string, pluginAction?: string): ScheduleHook | null {
  if (mode === 'WakeUp') {
    const trimmedPin = pin?.trim() || '';
    return trimmedPin ? { type: 'action', action: 'WakeUp', pin: trimmedPin } : { type: 'action', action: 'WakeUp' };
  }
  if (mode === 'ScreenOff') {
    return { type: 'action', action: 'ScreenOff' };
  }
  if (mode === 'plugin' && pluginAction && pluginAction.includes(':')) {
    const [pluginId, actionId] = pluginAction.split(':');
    return { type: 'plugin', pluginId, actionId };
  }
  return null;
}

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
  const [calendar, setCalendar] = useState<CalendarEntry[]>();
  const [conflictsOnly, filterConflicts] = useState(false);
  const [group, setGroup] = useState<string>();
  const [rows, setRows] = useState<Schedule[]>([]);
  const [orchs, setOrchs] = useState<{ id: string; name: string }[]>([]);
  const [receiverError, setReceiverError] = useState(false);
  const [receivers, setReceivers] = useState<Receiver[]>([]);
  const [editing, setEditing] = useState<Schedule | 'new'>();
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<ScheduleForm>();
  const targetMode = Form.useWatch('targetMode', form) ?? 'plugin';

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

  const groups = Array.from(new Set(rows.map(row=>row.groupName).filter((v):v is string => !!v)));
  const members = rows.filter(row => group && row.groupName === group);
  async function changeGroup(enabled:boolean) {
    try {
      await api('/schedules/group', json('POST', {name:group, enabled, ids:members.map(row=>row.id)}));
      await refresh();
    } catch (e) { setError((e as Error).message); }
  }
  async function showCalendar() {
    try {
      setCalendar(await api<CalendarEntry[]>('/schedules/calendar' + (group ? '?group='+encodeURIComponent(group) : '')));
      filterConflicts(false);
    } catch (e) { setError((e as Error).message); }
  }
  async function refresh() {
    try {
      const [s, r, oRes] = await Promise.all([
        api<Schedule[]>('/schedules'),
        api<Receiver[]>('/notifications').catch(() => null),
        api<{ orchestrations: { id: string; name: string }[] }>('/orchestrations').catch(() => ({ orchestrations: [] })),
      ]);
      setRows(s);
      setReceiverError(r === null);
      if (r) setReceivers(r);
      setOrchs(oRes.orchestrations ?? []);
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
        ...policyFields({ conflictPolicy:'queue', catchUpMinutes:30 }),
        enabled: true,
        targetMode: 'plugin',
        count: 1,
        timeOfDay: '08:00',
        timeZone: Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC',
        weekdays: [0, 1, 2, 3, 4, 5, 6],
        jitterMinutes: 5,
        retryLimit: 1,
        notifyOn: 'failed',
        preHookMode: 'none',
        preHookPin: '',
        postHookMode: 'none',
        postHookPin: '',
      });
    } else {
      const pre = hookToForm(item.preHook);
      const post = hookToForm(item.postHook);
      form.setFieldsValue({
        ...policyFields(item),
        name: item.name,
        enabled: item.enabled,
        targetMode: item.orchestrationId ? 'orchestration' : 'plugin',
        orchestrationId: item.orchestrationId || undefined,
        deviceIds: item.deviceIds,
        pluginAction: item.pluginId && item.actionId ? `${item.pluginId}:${item.actionId}` : '',
        count: item.count,
        timeOfDay: item.timeOfDay,
        timeZone: item.timeZone || '',
        weekdays: item.weekdays,
        jitterMinutes: item.jitterMinutes,
        retryLimit: item.retryLimit,
        notifyReceiverId: item.notifyReceiverId || undefined,
        notifyOn: item.notifyOn || 'failed',
        varsText: formatVarsText(item.vars),
        preHookMode: pre.mode,
        preHookPin: pre.pin,
        preHookPluginAction: pre.pluginAction,
        postHookMode: post.mode,
        postHookPin: post.pin,
        postHookPluginAction: post.pluginAction,
      });
    }
  }

  async function save(values: ScheduleForm) {
    setSaving(true);
    setError('');
    try {
      const isOrch = values.targetMode === 'orchestration';
      const [pluginId, actionId] = isOrch ? ['', ''] : (values.pluginAction || '').split(':');
      const matched = isOrch ? undefined : taskOptions.find((t) => t.value === values.pluginAction);
      const body = {
        ...policyFields(values),
        name: values.name,
        enabled: values.enabled,
        deviceIds: isOrch ? [] : values.deviceIds,
        pluginId,
        actionId,
        orchestrationId: isOrch ? (values.orchestrationId || '') : '',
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
        preHook: formToHook(values.preHookMode, values.preHookPin, values.preHookPluginAction),
        postHook: formToHook(values.postHookMode, values.postHookPin, values.postHookPluginAction),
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

  const scheduleContent = (
    <Flex vertical gap="middle">
      {receiverError && <Alert type="warning" title="通知渠道加载失败，将自动重试" action={<Button onClick={() => void refresh()}>重试</Button>} />}
      {error && !editing && <Alert closable type="error" title={error} onClose={() => setError('')} />}
      {notice && <Alert closable type="success" title={notice} onClose={() => setNotice('')} />}
      <Flex gap={8} wrap>
        <Button type="primary" onClick={() => open('new')}>新增定时计划</Button>
        <Select allowClear placeholder="全部分组" style={{minWidth:150}} value={group} onChange={setGroup} options={groups.map(value=>({value,label:value}))} />
        <Button onClick={showCalendar}>调度日历</Button>
        {!!members.length && [true,false].map(enabled => <Popconfirm key={String(enabled)} title={(enabled?'启用':'停用')+'分组中的 '+members.length+' 条计划？'} onConfirm={()=>changeGroup(enabled)}>
          <Button>{enabled?'启用分组':'停用分组'}</Button>
        </Popconfirm>)}
      </Flex>
      <Modal width={880} className="hub-modal-scroll" title="未来 14 天的调度日历" open={!!calendar} footer={null} onCancel={()=>setCalendar(undefined)}>
        <Flex vertical gap={12}>
          <Typography.Text type="secondary">按本地时间显示计划触发窗口，含随机延迟。同台设备的窗口重叠标为冲突。实际运行时长可能产生其他冲突。</Typography.Text>
          <Checkbox checked={conflictsOnly} onChange={e=>filterConflicts(e.target.checked)}>仅显示冲突或维护时段</Checkbox>
          <Table<CalendarEntry> size="small" scroll={{x:650}} rowKey={r=>r.id+r.deviceId+r.start}
            dataSource={calendar?.filter(r=>!conflictsOnly||r.conflict||r.maintenance)} columns={[
              {title:'开始',render:(_,r)=>displayTime(r.start)},
              {title:'最晚触发',render:(_,r)=>displayTime(r.end)},
              {title:'计划',dataIndex:'name'},
              {title:'设备',render:(_,r)=>devices.find(d=>d.id===r.deviceId)?.name||'设备已移除'},
              {title:'提示',render:(_,r)=><>{r.conflict&&<Tag color="orange">冲突</Tag>}{r.maintenance&&<Tag>维护</Tag>}</>},
            ]} />
        </Flex>
      </Modal>
      <Table<Schedule>
        rowKey="id"
        pagination={false}
        dataSource={group ? members : rows}
        scroll={{ x: 760 }}
        columns={[
          { title: '计划', dataIndex: 'name', render: (name, row) => <Flex vertical><strong>{name}</strong><Typography.Text type="secondary">{row.groupName || '未分组'} · 优先级 {row.priority || 0} · 忙时{row.conflictPolicy === 'queue' ? '排队' : '跳过'}</Typography.Text></Flex> },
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
                    setNotice(`「${r.name}」已提交 ${res.started} 台设备${res.skipped?.length ? `，跳过：${res.skipped.join('；')}` : ''}`);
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
      <Drawer
        title={editing === 'new' ? '新增定时计划' : '编辑定时计划'}
        open={!!editing}
        forceRender
        size={540}
        onClose={() => setEditing(undefined)}
        footer={
          <Flex justify="end">
            <Space>
              <Button onClick={() => setEditing(undefined)}>取消</Button>
              <Button type="primary" loading={saving} onClick={() => form.submit()}>保存</Button>
            </Space>
          </Flex>
        }
      >
        {error && editing && <Alert type="error" title={error} style={{ marginBottom: 12 }} />}
        <Form form={form} layout="vertical" onFinish={(v) => void save(v)}>
          <Flex gap={16} align="end">
            <Form.Item name="name" label="计划名称" rules={[{ required: true }]} style={{ flex: 1, marginBottom: 14 }}>
              <Input maxLength={80} placeholder="例如：每日云盘签到" />
            </Form.Item>
            <Form.Item name="enabled" label="启用" valuePropName="checked" style={{ marginBottom: 14 }}>
              <Switch />
            </Form.Item>
          </Flex>
          <Form.Item name="targetMode" label="执行目标">
            <Select
              options={[
                { value: 'plugin', label: '单插件任务（可广播至多台设备）' },
                { value: 'orchestration', label: '多设备联动编排' },
              ]}
            />
          </Form.Item>
          {targetMode === 'orchestration' ? (
            <Form.Item name="orchestrationId" label="多设备联动编排" rules={[{ required: true, message: '请选择联动编排' }]}>
              <Select
                placeholder="选择已创建的联动编排"
                options={orchs.map((o) => ({ value: o.id, label: o.name }))}
              />
            </Form.Item>
          ) : (
            <>
              <Form.Item name="deviceIds" label="目标设备" rules={[{ required: true, message: '请至少选择一台设备' }]}>
                <Select mode="multiple" placeholder="选择执行设备" options={devices.map((d) => ({ value: d.id, label: d.name }))} />
              </Form.Item>
              <Form.Item name="pluginAction" label="插件任务" rules={[{ required: true, message: '请选择插件任务' }]}>
                <Select placeholder="选择已发布的插件任务" options={taskOptions} />
              </Form.Item>
            </>
          )}
          <Flex gap={12} wrap>
            <Form.Item name="timeOfDay" label="触发时间 (HH:MM)" rules={[{ required: true, pattern: /^([01]\d|2[0-3]):[0-5]\d$/, message: '格式如 08:30' }]}>
              <Input style={{ width: 130 }} placeholder="08:00" />
            </Form.Item>
            <Form.Item name="count" label="执行次数"><InputNumber min={1} max={5} precision={0} style={{ width: 96 }} /></Form.Item>
          </Flex>
          <Form.Item name="weekdays" label="重复星期" rules={[{ required: true }]}>
            <Checkbox.Group options={weekdayOptions} />
          </Form.Item>

          <Collapse
            size="small"
            items={[
              {
                key: 'schedule-policy',
                label: '高级调度（时区、抖动、重试、队列策略、电量与维护时段）',
                forceRender: true,
                children: (
                  <>
                    <Space wrap style={{ width: '100%' }}>
                      <Form.Item name="timeZone" label="计划时区">
                        <Select style={{ width: 192 }} showSearch={{ optionFilterProp: 'label' }} options={[{ value: '', label: '服务器本地时间' }, ...Array.from(new Set(['UTC', Intl.DateTimeFormat().resolvedOptions().timeZone, ...zones])).map(value => ({ value, label: value }))]} />
                      </Form.Item>
                      <Form.Item name="jitterMinutes" label="随机抖动（分）"><InputNumber min={0} max={60} precision={0} style={{ width: 100 }} /></Form.Item>
                      <Form.Item name="retryLimit" label="失败重试"><InputNumber min={0} max={2} precision={0} style={{ width: 90 }} /></Form.Item>
                    </Space>
                    <Space wrap align="start">
                      <Form.Item name="groupName" label="计划分组"><Input placeholder="可选" maxLength={40} style={{ width: 140 }} /></Form.Item>
                      <Form.Item name="conflictPolicy" label="设备忙时"><Select style={{ width: 118 }} options={[{ label: '加入队列', value: 'queue' }, { label: '跳过', value: 'skip' }]} /></Form.Item>
                      <Form.Item name="priority" label="优先级 (0-9)"><InputNumber min={0} max={9} precision={0} style={{ width: 90 }} /></Form.Item>
                      <Form.Item name="catchUpMinutes" label="补偿窗口（分）" tooltip="错过执行时间后允许补发的最长期限，0 不限"><InputNumber min={0} max={1440} precision={0} style={{ width: 100 }} /></Form.Item>
                      <Form.Item name="failureLimit" label="连败暂停阈值" tooltip="设为 0 关闭"><InputNumber min={0} max={10} precision={0} style={{ width: 100 }} /></Form.Item>
                    </Space>
                    <Space wrap>
                      <Form.Item name="minBattery" label="最低电量" tooltip="0 表示不限">
                        <InputNumber min={0} max={100} precision={0} suffix="%" style={{ width: 100 }} />
                      </Form.Item>
                      <Form.Item name="chargingOnly" valuePropName="checked" label="仅充电时执行"><Switch /></Form.Item>
                    </Space>
                    <Form.Item name="dependsOn" label="前置计划" tooltip="仅当该设备上前置计划最近一次成功时派发">
                      <Select allowClear placeholder="无前置计划" options={rows.filter(row => !editing || editing === 'new' || row.id !== editing.id).map(row => ({ value: row.id, label: row.name }))} />
                    </Form.Item>
                    <Space wrap align="start">
                      <Form.Item name="maintenanceStart" label="维护开始" dependencies={['maintenanceEnd']} rules={[({ getFieldValue }) => ({ validator(_, v) { return !v && getFieldValue('maintenanceEnd') ? Promise.reject(new Error('请填写开始时间')) : Promise.resolve(); } })]}>
                        <Input type="time" />
                      </Form.Item>
                      <Form.Item name="maintenanceEnd" label="维护结束" dependencies={['maintenanceStart']} rules={[({ getFieldValue }) => ({ validator(_, v) { return getFieldValue('maintenanceStart') && (!v || v === getFieldValue('maintenanceStart')) ? Promise.reject(new Error('请填写不同的结束时间')) : Promise.resolve(); } })]}>
                        <Input type="time" />
                      </Form.Item>
                    </Space>
                  </>
                ),
              },
              {
                key: 'notify-vars',
                label: '结果通知与初始变量',
                forceRender: true,
                children: (
                  <>
                    <Form.Item name="notifyReceiverId" label="通知接收端">
                      <Select allowClear placeholder="不发送通知" options={receivers.map((r) => ({
                        value: r.id,
                        label: `${r.name}（${r.transport === 'clawbot' ? '微信 ClawBot' : r.transport === 'webhook' ? 'Webhook' : 'WebSocket'}）`,
                      }))} />
                    </Form.Item>
                    <Form.Item name="notifyOn" label="通知时机">
                      <Select options={[
                        { value: 'failed', label: '仅失败时通知' },
                        { value: 'always', label: '完成与失败均通知' },
                        { value: 'never', label: '不通知' },
                      ]} />
                    </Form.Item>
                    <Form.Item name="varsText" label="初始流程变量（每行 key=value）">
                      <Input.TextArea rows={2} placeholder={'account=13800001111\nkeyword=每日签到'} />
                    </Form.Item>
                  </>
                ),
              },
              {
                key: 'hooks',
                label: '启动前 / 结束后钩子（亮屏解锁、熄屏或插件）',
                forceRender: true,
                children: (
                  <>
                    <Form.Item name="preHookMode" label="启动前钩子（任务开始前执行）">
                      <Select
                        options={[
                          { value: 'none', label: '无' },
                          { value: 'WakeUp', label: '内置能力：亮屏解锁' },
                          { value: 'ScreenOff', label: '内置能力：息屏锁屏' },
                          { value: 'plugin', label: '执行已安装插件任务' },
                        ]}
                      />
                    </Form.Item>
                    <Form.Item noStyle shouldUpdate={(p, c) => p.preHookMode !== c.preHookMode}>
                      {({ getFieldValue }) => {
                        const mode = getFieldValue('preHookMode');
                        if (mode === 'WakeUp') {
                          return (
                            <Form.Item name="preHookPin" label="锁屏密码 / PIN（可选，支持 {{secret.xxx}}）">
                              <Input placeholder="留空仅亮屏滑动解锁，或填 {{secret.unlock_pin}}" />
                            </Form.Item>
                          );
                        }
                        if (mode === 'plugin') {
                          return (
                            <Form.Item name="preHookPluginAction" label="前置插件任务" rules={[{ required: true, message: '请选择前置插件任务' }]}>
                              <Select placeholder="选择插件任务" options={taskOptions} />
                            </Form.Item>
                          );
                        }
                        return null;
                      }}
                    </Form.Item>
                    <Form.Item name="postHookMode" label="结束后钩子（任务完成或失败后均执行）">
                      <Select
                        options={[
                          { value: 'none', label: '无' },
                          { value: 'ScreenOff', label: '内置能力：息屏锁屏' },
                          { value: 'WakeUp', label: '内置能力：亮屏解锁' },
                          { value: 'plugin', label: '执行已安装插件任务' },
                        ]}
                      />
                    </Form.Item>
                    <Form.Item noStyle shouldUpdate={(p, c) => p.postHookMode !== c.postHookMode}>
                      {({ getFieldValue }) => {
                        const mode = getFieldValue('postHookMode');
                        if (mode === 'WakeUp') {
                          return (
                            <Form.Item name="postHookPin" label="锁屏密码 / PIN（可选，支持 {{secret.xxx}}）">
                              <Input placeholder="留空仅亮屏滑动解锁，或填 {{secret.unlock_pin}}" />
                            </Form.Item>
                          );
                        }
                        if (mode === 'plugin') {
                          return (
                            <Form.Item name="postHookPluginAction" label="后置插件任务" rules={[{ required: true, message: '请选择后置插件任务' }]}>
                              <Select placeholder="选择插件任务" options={taskOptions} />
                            </Form.Item>
                          );
                        }
                        return null;
                      }}
                    </Form.Item>
                  </>
                ),
              },
            ]}
          />
        </Form>
      </Drawer>
    </Flex>
  );

  return (
    <Tabs
      defaultActiveKey="schedules"
      items={[
        { key: 'schedules', label: '定时计划', children: scheduleContent },
        { key: 'webhooks', label: 'Webhook 触发', children: <WebhookSettings devices={devices} versions={versions} /> },
      ]}
    />
  );
}
