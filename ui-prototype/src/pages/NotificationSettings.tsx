import { PlusOutlined, ApiOutlined, EditOutlined } from '@ant-design/icons';
import { Alert, Button, Card, Drawer, Flex, Form, Input, InputNumber, Modal, Popconfirm, QRCode, Select, Space, Switch, Table, Tag, Tooltip, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, json } from '../api';

export type Receiver = {
  id: string;
  name: string;
  transport: 'webhook' | 'websocket' | 'clawbot';
  origin?: string;
  connected: boolean;
  status?: 'unbound' | 'waiting_message' | 'ready';
  account?: string;
  lastError?: string;
};
type ReceiverInput = Pick<Receiver, 'name' | 'transport'> & { url?: string; rotate?: boolean };
type ClawbotQR = { qrId: string; qrContent: string };
type ClawbotQRStatus = 'loading' | 'wait' | 'scaned' | 'confirmed' | 'expired';

export default function NotificationSettings() {
  const [rows, setRows] = useState<Receiver[]>([]);
  const [editing, setEditing] = useState<Receiver | 'new'>();
  const [credential, setCredential] = useState<{ receiver: Receiver; secret: string }>();
  const [binding, setBinding] = useState<Receiver>();
  const [qr, setQr] = useState<ClawbotQR>();
  const [qrStatus, setQrStatus] = useState<ClawbotQRStatus>('loading');
  const [qrError, setQrError] = useState('');
  const [offlineAlert, setOfflineAlert] = useState<{ enabled: boolean; receiverId: string; offlineMinutes: number; notifyRecovery: boolean }>({
    enabled: false, receiverId: '', offlineMinutes: 3, notifyRecovery: true,
  });
  const [savingAlert, setSavingAlert] = useState(false);
  const [alertSaved, setAlertSaved] = useState('');

  useEffect(() => {
    void api<typeof offlineAlert>('/alerts/offline').then(setOfflineAlert).catch(() => {});
  }, []);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [testingId, setTestingId] = useState('');
  const [saving, setSaving] = useState(false);
  const [form] = Form.useForm<ReceiverInput>();
  const transport = Form.useWatch('transport', form);

  async function refresh() {
    try { setRows(await api<Receiver[]>('/notifications')); }
    catch (e) { setError((e as Error).message); }
  }
  useEffect(() => {
    void refresh();
    const timer = window.setInterval(() => { void refresh(); }, 6000);
    return () => window.clearInterval(timer);
  }, []);

  async function requestQR(receiver: Receiver) {
    setQr(undefined);
    setQrError('');
    setQrStatus('loading');
    try {
      const next = await api<ClawbotQR>(`/notifications/${receiver.id}/clawbot/qr`, { method: 'POST' });
      setQr(next);
      setQrStatus('wait');
    } catch (e) {
      setQrError((e as Error).message);
      setQrStatus('expired');
    }
  }

  function openBind(receiver: Receiver) {
    setBinding(receiver);
    void requestQR(receiver);
  }

  useEffect(() => {
    if (!binding || !qr || (qrStatus !== 'wait' && qrStatus !== 'scaned')) return;
    let active = true;
    const timer = window.setInterval(() => {
      void api<{ status: 'wait' | 'scaned' | 'confirmed' | 'expired' }>(`/notifications/${binding.id}/clawbot/qr/${encodeURIComponent(qr.qrId)}`)
        .then((res) => {
          if (!active) return;
          setQrStatus(res.status);
          if (res.status === 'confirmed') void refresh();
        })
        .catch((e) => {
          if (!active) return;
          setQrError((e as Error).message);
          setQrStatus('expired');
        });
    }, 2000);
    return () => { active = false; window.clearInterval(timer); };
  }, [binding, qr, qrStatus]);

  async function save(values: ReceiverInput, receiver?: Receiver) {
    setSaving(true); setError('');
    try {
      const result = await api<{ receiver: Receiver; secret: string }>(receiver ? `/notifications/${receiver.id}` : '/notifications', json(receiver ? 'PUT' : 'POST', values));
      setEditing(undefined);
      setCredential(result.secret ? result : undefined);
      await refresh();
      if (!receiver && result.receiver.transport === 'clawbot') {
        openBind(result.receiver);
      }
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
    {error && !editing && <Alert closable type="error" title={error} onClose={() => setError('')} />}
    {notice && <Alert closable type="success" title={notice} onClose={() => setNotice('')} />}
    <div><Button type="primary" icon={<PlusOutlined />} onClick={() => open('new')}>新增接收端</Button></div>
    <Table<Receiver> rowKey="id" pagination={false} dataSource={rows} scroll={{ x: 680 }} columns={[
      { title: '名称', dataIndex: 'name' },
      {
        title: '方式',
        render: (_, r) => {
          if (r.transport === 'websocket') {
            return <Space><span>WebSocket</span><Tag color={r.connected ? 'green' : 'default'}>{r.connected ? '已连接' : '未连接'}</Tag></Space>;
          }
          if (r.transport === 'clawbot') {
            const tag = r.status === 'ready'
              ? <Tag color="green">已就绪</Tag>
              : r.status === 'waiting_message'
                ? <Tag color="orange">待微信发消息激活</Tag>
                : <Tag color="default">未扫码绑定</Tag>;
            return <Space wrap>
              <span>微信 ClawBot</span>
              {tag}
              {r.account && <Typography.Text type="secondary">{r.account}</Typography.Text>}
              {r.lastError && <Tooltip title={r.lastError}><Tag color="red">异常</Tag></Tooltip>}
            </Space>;
          }
          return <Space><span>Webhook</span><Typography.Text type="secondary">{r.origin}</Typography.Text></Space>;
        },
      },
      {
        title: '操作',
        render: (_, r) => <Space>
          <Button type="link" icon={<ApiOutlined />} loading={testingId === r.id} onClick={async () => {
            setTestingId(r.id); setError(''); setNotice('');
            try {
              const res = await api<{ message: string }>(`/notifications/${r.id}/test`, { method: 'POST' });
              setNotice(`${r.name}：${res.message}`);
            } catch (e) { setError(`${r.name} 测试失败：${(e as Error).message}`); }
            finally { setTestingId(''); void refresh(); }
          }}>测试</Button>
          <Button type="link" icon={<EditOutlined />} onClick={() => open(r)}>编辑</Button>
          {r.transport === 'clawbot' ? <>
            <Button type="link" onClick={() => openBind(r)}>{r.status && r.status !== 'unbound' ? '重新绑定' : '扫码绑定'}</Button>
            {r.status && r.status !== 'unbound' && <Popconfirm title="解绑后将停止接收和推送微信消息。" onConfirm={async () => {
              try { await api(`/notifications/${r.id}/clawbot/session`, { method: 'DELETE' }); await refresh(); }
              catch (e) { setError((e as Error).message); }
            }}><Button type="link">解绑</Button></Popconfirm>}
          </> : <Popconfirm title="轮换后旧凭证立即失效，当前通知无法再通过旧链接回传。" onConfirm={() => save({ name: r.name, transport: r.transport, rotate: true }, r)}>
            <Button type="link">轮换凭证</Button>
          </Popconfirm>}
          <Popconfirm title="删除后，绑定此接收端的节点需重新配置并发布。" onConfirm={async () => {
            try { await api(`/notifications/${r.id}`, { method: 'DELETE' }); await refresh(); }
            catch (e) { setError((e as Error).message); }
          }}><Button type="link" danger>删除</Button></Popconfirm>
        </Space>,
      },
    ]} />
    <Drawer
      title={editing === 'new' ? '新增通知接收端' : '编辑通知接收端'}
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
      <Form form={form} layout="vertical" onFinish={(v) => { void save(v, editing === 'new' ? undefined : editing); }}>
        <Form.Item name="name" label="接收端名称" rules={[{ required: true }]}><Input maxLength={80} /></Form.Item>
        <Form.Item name="transport" label="通知方式" rules={[{ required: true }]}><Select options={[
          { value: 'websocket', label: 'WebSocket（接收端主动连接）' },
          { value: 'webhook', label: 'HTTP Webhook（AutoHub 主动请求）' },
          { value: 'clawbot', label: '微信 ClawBot（微信扫码直连）' },
        ]} /></Form.Item>
        {transport === 'webhook' && <Form.Item name="url" label="Webhook URL" preserve={false}
          rules={[{ required: editing === 'new' || (editing !== undefined && editing.transport !== 'webhook') }]}
          extra={editing && editing !== 'new' && editing.origin ? `当前来源：${editing.origin}；留空保留完整地址。` : '使用公网 HTTPS，或部署端显式放行的局域网地址。'}>
          <Input autoComplete="off" placeholder="https://example.com/notify" />
        </Form.Item>}
        {transport === 'clawbot' && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            保存后使用个人微信扫码绑定，向机器人发任意消息激活推送；人工处理通知支持直接回复验证码或「继续」。
          </Typography.Text>
        )}
      </Form>
    </Drawer>
    <Modal title="请保存接收端凭证" open={!!credential} onOk={() => setCredential(undefined)} onCancel={() => setCredential(undefined)} cancelButtonProps={{ style: { display: 'none' } }}>
      <Flex vertical gap="small">
        <Typography.Text type="warning" style={{ fontSize: 12 }}>凭证只在创建或轮换时显示，请及时保存。</Typography.Text>
        {endpoint && <><span>连接地址</span><Typography.Text copyable code>{endpoint}</Typography.Text><span>请求头使用 Authorization: Bearer &lt;令牌&gt;</span></>}
        <Typography.Text copyable code style={{ overflowWrap: 'anywhere' }}>{credential?.secret}</Typography.Text>
      </Flex>
    </Modal>
    <Modal
      title={binding ? `扫码绑定微信 ClawBot · ${binding.name}` : '扫码绑定微信 ClawBot'}
      open={!!binding}
      onCancel={() => { setBinding(undefined); setQr(undefined); }}
      footer={[
        qrStatus !== 'confirmed' && binding && <Button key="refresh" onClick={() => void requestQR(binding)}>刷新二维码</Button>,
        <Button key="close" type="primary" onClick={() => { setBinding(undefined); setQr(undefined); }}>关闭</Button>,
      ]}
    >
      <Flex vertical align="center" gap="middle" style={{ paddingBlock: 8 }}>
        {qrError && <Alert type="error" showIcon title={qrError} style={{ width: '100%' }} />}
        {qrStatus === 'confirmed' ? (
          <Alert
            type="success"
            showIcon
            style={{ width: '100%' }}
            title="微信授权绑定成功"
            description="请在微信中向该 ClawBot 机器人发送任意一条消息（如「激活」），列表状态变为「已就绪」后即可正常收发人工处理与二维码通知。"
          />
        ) : <>
          <QRCode
            value={qr?.qrContent || 'https://ilinkai.weixin.qq.com'}
            size={220}
            status={qrStatus === 'loading' ? 'loading' : qrStatus === 'expired' ? 'expired' : 'active'}
            onRefresh={() => { if (binding) void requestQR(binding); }}
          />
          <Typography.Text type={qrStatus === 'scaned' ? 'success' : 'secondary'}>
            {qrStatus === 'loading' && '正在获取微信登录二维码…'}
            {qrStatus === 'wait' && '请使用个人微信扫描上方二维码授权绑定'}
            {qrStatus === 'scaned' && '已扫码，请在手机微信上点击确认登录'}
            {qrStatus === 'expired' && '二维码已过期，请点击刷新重新获取'}
          </Typography.Text>
        </>}
      </Flex>
    </Modal>
    <Card size="small" title="设备离线告警">
      <Flex wrap gap="middle" align="center">
        <Space>
          <span>开启告警</span>
          <Switch checked={offlineAlert.enabled} onChange={(enabled) => setOfflineAlert((a) => ({ ...a, enabled }))} />
        </Space>
        <Select
          allowClear
          style={{ width: 220 }}
          placeholder="选择通知接收端"
          value={offlineAlert.receiverId || undefined}
          onChange={(receiverId) => setOfflineAlert((a) => ({ ...a, receiverId: receiverId ?? '' }))}
          options={rows.map((r) => ({ value: r.id, label: `${r.name}（${r.transport === 'clawbot' ? '微信 ClawBot' : r.transport === 'webhook' ? 'Webhook' : 'WebSocket'}）` }))}
        />
        <Space>
          <span>持续离线超过</span>
          <InputNumber min={1} max={1440} precision={0} style={{ width: 80 }} value={offlineAlert.offlineMinutes}
            onChange={(v) => setOfflineAlert((a) => ({ ...a, offlineMinutes: v ?? 3 }))} />
          <span>分钟触发</span>
        </Space>
        <Space>
          <span>上线恢复通知</span>
          <Switch checked={offlineAlert.notifyRecovery} onChange={(notifyRecovery) => setOfflineAlert((a) => ({ ...a, notifyRecovery }))} />
        </Space>
        <Button type="primary" loading={savingAlert} onClick={async () => {
          setSavingAlert(true);
          setAlertSaved('');
          setError('');
          try {
            const saved = await api<typeof offlineAlert>('/alerts/offline', json('PUT', offlineAlert));
            setOfflineAlert(saved);
            setAlertSaved('设备离线告警配置已保存');
          } catch (e) {
            setError((e as Error).message);
          } finally {
            setSavingAlert(false);
          }
        }}>保存告警配置</Button>
      </Flex>
      {alertSaved && <Typography.Text type="success" style={{ display: 'block', marginTop: 8 }}>{alertSaved}</Typography.Text>}
    </Card>
  </Flex>;
}
