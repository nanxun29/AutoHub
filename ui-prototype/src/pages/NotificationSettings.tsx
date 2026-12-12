import { Alert, Button, Flex, Form, Input, Modal, Popconfirm, Select, Space, Table, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, json } from '../api';

export type Receiver = { id: string; name: string; transport: 'webhook' | 'websocket'; origin?: string; connected: boolean };
type ReceiverInput = Pick<Receiver, 'name' | 'transport'> & { url?: string; rotate?: boolean };

export default function NotificationSettings() {
  const [rows, setRows] = useState<Receiver[]>([]);
  const [editing, setEditing] = useState<Receiver | 'new'>();
  const [credential, setCredential] = useState<{ receiver: Receiver; secret: string }>();
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<ReceiverInput>();
  const transport = Form.useWatch('transport', form);
  async function refresh() {
    try { setRows(await api<Receiver[]>('/notifications')); }
    catch (e) { setError((e as Error).message); }
  }
  useEffect(() => { void refresh(); const timer = window.setInterval(() => { void refresh(); }, 6000); return () => window.clearInterval(timer); }, []);

  async function save(values: ReceiverInput, receiver?: Receiver) {
    setSaving(true); setError('');
    try {
      const result = await api<{ receiver: Receiver; secret: string }>(receiver ? `/notifications/${receiver.id}` : '/notifications', json(receiver ? 'PUT' : 'POST', values));
      setEditing(undefined);
      setCredential(result.secret ? result : undefined);
      await refresh();
    } catch (e) { setError((e as Error).message); }
    finally { setSaving(false); }
  }
  function open(receiver: Receiver | 'new') {
    setError(''); setEditing(receiver);
    form.resetFields();
    form.setFieldsValue(receiver === 'new' ? { transport: 'websocket' } : { name: receiver.name, transport: receiver.transport });
  }
  const endpoint = credential?.receiver.transport === 'websocket'
    ? `${location.origin.replace(/^http/, 'ws')}/api/v1/notifications/${credential.receiver.id}/socket` : undefined;
  return <Flex vertical gap="middle">
    <Alert type="info" showIcon title="接收端没有公网 IP 时，选择 WebSocket，由接收端主动连接 AutoHub。" description="流程节点通过名称选择接收端；修改名称不会改变节点绑定。二维码只发送给配置的接收端。" />
    {error && !editing && <Alert closable type="error" title={error} onClose={() => setError('')} />}
    <div><Button type="primary" onClick={() => open('new')}>新增接收端</Button></div>
    <Table<Receiver> rowKey="id" pagination={false} dataSource={rows} scroll={{ x: 640 }} columns={[
      { title: '名称', dataIndex: 'name' },
      { title: '方式', render: (_, r) => r.transport === 'websocket'
        ? <Space><span>WebSocket</span><Tag color={r.connected ? 'green' : 'default'}>{r.connected ? '已连接' : '未连接'}</Tag></Space>
        : <Space><span>Webhook</span><Typography.Text type="secondary">{r.origin}</Typography.Text></Space> },
      { title: '操作', render: (_, r) => <Space>
        <Button type="link" onClick={() => open(r)}>编辑</Button>
        <Popconfirm title="轮换后旧凭证立即失效，当前通知无法再通过旧链接回传。" onConfirm={() => save({ name: r.name, transport: r.transport, rotate: true }, r)}>
          <Button type="link">轮换凭证</Button>
        </Popconfirm>
        <Popconfirm title="删除后，绑定此接收端的节点需重新配置并发布。" onConfirm={async () => {
          try { await api(`/notifications/${r.id}`, { method: 'DELETE' }); await refresh(); }
          catch (e) { setError((e as Error).message); }
        }}><Button type="link" danger>删除</Button></Popconfirm>
      </Space> },
    ]} />
    <Modal title={editing === 'new' ? '新增通知接收端' : '编辑通知接收端'} open={!!editing} forceRender onCancel={() => setEditing(undefined)}
      onOk={() => form.submit()} confirmLoading={saving}>
      {error && editing && <Alert type="error" title={error} />}
      <Form form={form} layout="vertical" onFinish={(v) => { void save(v, editing === 'new' ? undefined : editing); }}>
        <Form.Item name="name" label="接收端名称" rules={[{ required: true }]}><Input maxLength={80} /></Form.Item>
        <Form.Item name="transport" label="通知方式" rules={[{ required: true }]}><Select options={[
          { value: 'websocket', label: 'WebSocket（接收端主动连接）' }, { value: 'webhook', label: 'HTTP Webhook（AutoHub 主动请求）' },
        ]} /></Form.Item>
        {transport === 'webhook' && <Form.Item name="url" label="Webhook URL" preserve={false}
          rules={[{ required: editing === 'new' || (editing !== undefined && editing.transport !== 'webhook') }]}
          extra={editing && editing !== 'new' && editing.origin ? `当前来源：${editing.origin}；留空保留完整地址。` : '使用公网 HTTPS，或部署端显式放行的局域网地址。'}>
          <Input autoComplete="off" placeholder="https://example.com/notify" />
        </Form.Item>}
      </Form>
    </Modal>
    <Modal title="请保存接收端凭证" open={!!credential} onOk={() => setCredential(undefined)} onCancel={() => setCredential(undefined)} cancelButtonProps={{ style: { display: 'none' } }}>
      <Flex vertical gap="small">
        <Alert type="warning" title="凭证只在创建或轮换时显示。" />
        {endpoint && <><span>连接地址</span><Typography.Text copyable code>{endpoint}</Typography.Text><span>请求头使用 Authorization: Bearer &lt;令牌&gt;</span></>}
        <Typography.Text copyable code style={{ overflowWrap: 'anywhere' }}>{credential?.secret}</Typography.Text>
      </Flex>
    </Modal>
  </Flex>;
}