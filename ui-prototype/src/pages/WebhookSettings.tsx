import { Alert, Button, Drawer, Flex, Form, Input, InputNumber, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, displayTime, json, type Device, type Workspace as WorkspaceData } from '../api';

type WebhookItem = {
  id: string;
  name: string;
  tokenHint: string;
  deviceId: string;
  pluginId: string;
  actionId: string;
  orchestrationId?: string;
  taskName: string;
  count: number;
  vars?: Record<string, string>;
  enabled: boolean;
  triggerCount: number;
  lastTriggeredAt?: string;
  createdAt: string;
  updatedAt: string;
};

type WebhookForm = {
  name: string;
  enabled: boolean;
  targetMode?: 'plugin' | 'orchestration';
  orchestrationId?: string;
  deviceId: string;
  pluginAction: string;
  count: number;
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

export default function WebhookSettings({ devices, versions }: { devices: Device[]; versions: WorkspaceData['versions'] }) {
  const [rows, setRows] = useState<WebhookItem[]>([]);
  const [orchs, setOrchs] = useState<{ id: string; name: string }[]>([]);
  const [loading, setLoading] = useState(false);
  const [editing, setEditing] = useState<WebhookItem | 'new'>();
  const [saving, setSaving] = useState(false);
  const [revealed, setRevealed] = useState<{ name: string; token: string }>();
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [form] = Form.useForm<WebhookForm>();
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

  async function refresh() {
    setLoading(true);
    try {
      const [res, oRes] = await Promise.all([
        api<{ webhooks: WebhookItem[] }>('/webhooks'),
        api<{ orchestrations: { id: string; name: string }[] }>('/orchestrations').catch(() => ({ orchestrations: [] })),
      ]);
      setRows(res.webhooks ?? []);
      setOrchs(oRes.orchestrations ?? []);
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }

  useEffect(() => {
    void refresh();
  }, []);

  function open(item: WebhookItem | 'new') {
    setError('');
    setEditing(item);
    form.resetFields();
    if (item === 'new') {
      form.setFieldsValue({ enabled: true, count: 1, targetMode: 'plugin' });
    } else {
      form.setFieldsValue({
        name: item.name,
        enabled: item.enabled,
        targetMode: item.orchestrationId ? 'orchestration' : 'plugin',
        orchestrationId: item.orchestrationId || undefined,
        deviceId: item.deviceId,
        pluginAction: item.pluginId && item.actionId ? `${item.pluginId}:${item.actionId}` : '',
        count: item.count || 1,
        varsText: formatVarsText(item.vars),
      });
    }
  }

  async function save(values: WebhookForm) {
    setSaving(true);
    setError('');
    try {
      const isOrch = values.targetMode === 'orchestration';
      const [pluginId, actionId] = isOrch ? ['', ''] : (values.pluginAction || '').split(':');
      const matched = isOrch ? undefined : taskOptions.find((t) => t.value === values.pluginAction);
      const body = {
        name: values.name.trim(),
        enabled: values.enabled,
        deviceId: isOrch ? '' : values.deviceId,
        pluginId,
        actionId,
        orchestrationId: isOrch ? (values.orchestrationId || '') : '',
        taskName: matched?.taskName ?? values.name.trim(),
        count: values.count || 1,
        vars: parseVarsText(values.varsText) ?? {},
      };
      const isEdit = editing && editing !== 'new';
      const res = await api<{ webhook: WebhookItem; token?: string }>(
        isEdit ? `/webhooks/${editing.id}` : '/webhooks',
        json(isEdit ? 'PUT' : 'POST', body),
      );
      setEditing(undefined);
      if (res.token) {
        setRevealed({ name: res.webhook.name, token: res.token });
      } else {
        setNotice(`已更新 Webhook「${res.webhook.name}」`);
      }
      await refresh();
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setSaving(false);
    }
  }

  const webhookUrl = revealed ? `${window.location.origin}/api/v1/hooks/${revealed.token}` : '';
  const curlExample = revealed ? `curl -X POST "${webhookUrl}" -H "Content-Type: application/json" -d '{"vars":{}}'` : '';

  return (
    <Flex vertical gap="middle">
      {error && !editing && <Alert closable type="error" title={error} onClose={() => setError('')} />}
      {notice && <Alert closable type="success" title={notice} onClose={() => setNotice('')} />}
      <Flex gap={8} wrap>
        <Button type="primary" onClick={() => open('new')}>新增 Webhook</Button>
        <Button onClick={() => void refresh()} loading={loading}>刷新</Button>
      </Flex>
      <Table<WebhookItem>
        rowKey="id"
        loading={loading}
        pagination={false}
        dataSource={rows}
        scroll={{ x: 760 }}
        locale={{ emptyText: '暂无 Webhook 触发器' }}
        columns={[
          {
            title: '名称与凭证',
            dataIndex: 'name',
            render: (name: string, r) => (
              <Flex vertical gap={2}>
                <Space size={6}>
                  <strong>{name}</strong>
                  <Tag color={r.enabled ? 'green' : 'default'}>{r.enabled ? '已启用' : '已停用'}</Tag>
                </Space>
                <Typography.Text type="secondary" code style={{ fontSize: 12 }}>
                  /api/v1/hooks/{r.tokenHint}
                </Typography.Text>
              </Flex>
            ),
          },
          {
            title: '目标设备',
            dataIndex: 'deviceId',
            render: (id: string) => <Tag>{devices.find((d) => d.id === id)?.name ?? id.slice(0, 8)}</Tag>,
          },
          {
            title: '触发任务',
            render: (_, r) => (
              <Flex vertical gap={2}>
                <span>{r.taskName || r.actionId}</span>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {r.pluginId} · 执行 {r.count || 1} 次
                </Typography.Text>
              </Flex>
            ),
          },
          {
            title: '触发统计',
            render: (_, r) => (
              <Flex vertical gap={2}>
                <span>累计 {r.triggerCount} 次</span>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  {r.lastTriggeredAt ? `最近：${displayTime(r.lastTriggeredAt)}` : '尚未触发'}
                </Typography.Text>
              </Flex>
            ),
          },
          {
            title: '操作',
            render: (_, r) => (
              <Space>
                <Button type="link" onClick={() => open(r)}>编辑</Button>
                <Popconfirm
                  title={`重置「${r.name}」的触发链接？旧链接将立即失效。`}
                  okText="重置"
                  onConfirm={async () => {
                    try {
                      const res = await api<{ webhook: WebhookItem; token: string }>(`/webhooks/${r.id}/rotate`, { method: 'POST' });
                      setRevealed({ name: res.webhook.name, token: res.token });
                      await refresh();
                    } catch (e) {
                      setError((e as Error).message);
                    }
                  }}
                >
                  <Button type="link">重置链接</Button>
                </Popconfirm>
                <Popconfirm
                  title={`删除 Webhook「${r.name}」？`}
                  okText="删除"
                  okButtonProps={{ danger: true }}
                  onConfirm={async () => {
                    try {
                      await api(`/webhooks/${r.id}`, { method: 'DELETE' });
                      setNotice(`已删除 Webhook「${r.name}」`);
                      await refresh();
                    } catch (e) {
                      setError((e as Error).message);
                    }
                  }}
                >
                  <Button type="link" danger>删除</Button>
                </Popconfirm>
              </Space>
            ),
          },
        ]}
      />
      <Drawer
        title={editing === 'new' ? '新增 Webhook 触发器' : '编辑 Webhook 触发器'}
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
            <Form.Item name="name" label="名称" rules={[{ required: true }]} style={{ flex: 1, marginBottom: 14 }}>
              <Input maxLength={120} placeholder="例如：快捷指令触发每日签到" />
            </Form.Item>
            <Form.Item name="enabled" label="启用" valuePropName="checked" style={{ marginBottom: 14 }}>
              <Switch />
            </Form.Item>
          </Flex>
          <Form.Item name="targetMode" label="触发目标">
            <Select
              options={[
                { value: 'plugin', label: '单设备插件任务' },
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
              <Form.Item name="deviceId" label="目标设备" rules={[{ required: true, message: '请选择目标设备' }]}>
                <Select placeholder="选择执行设备" options={devices.map((d) => ({ value: d.id, label: d.name }))} />
              </Form.Item>
              <Form.Item name="pluginAction" label="插件任务" rules={[{ required: true, message: '请选择插件任务' }]}>
                <Select placeholder="选择已发布的插件任务" options={taskOptions} />
              </Form.Item>
              <Form.Item name="count" label="默认执行次数">
                <InputNumber min={1} max={5} precision={0} style={{ width: 120 }} />
              </Form.Item>
            </>
          )}
          <Form.Item name="varsText" label="默认流程变量（每行 key=value，可选）">
            <Input.TextArea rows={2} placeholder={'keyword=测试\npin={{secret.unlock_pin}}'} />
          </Form.Item>
        </Form>
      </Drawer>
      <Modal
        title={`Webhook 触发链接 — ${revealed?.name ?? ''}`}
        open={!!revealed}
        footer={<Button type="primary" onClick={() => setRevealed(undefined)}>我已保存</Button>}
        onCancel={() => setRevealed(undefined)}
        width={600}
      >
        <Flex vertical gap={12}>
          <Typography.Text type="warning" style={{ fontSize: 12 }}>
            完整触发链接仅展示这一次，请及时复制保存；遗忘可在列表中点击「重置链接」重新生成。
          </Typography.Text>
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>触发地址（支持 GET / POST）</Typography.Text>
            <Typography.Paragraph copyable code style={{ marginTop: 4, wordBreak: 'break-all' }}>
              {webhookUrl}
            </Typography.Paragraph>
          </div>
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>cURL 调用示例</Typography.Text>
            <Typography.Paragraph copyable code style={{ marginTop: 4, wordBreak: 'break-all' }}>
              {curlExample}
            </Typography.Paragraph>
          </div>
        </Flex>
      </Modal>
    </Flex>
  );
}
