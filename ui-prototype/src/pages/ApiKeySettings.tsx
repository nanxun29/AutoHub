import {
  ApiOutlined,
  CopyOutlined,
  DeleteOutlined,
  EditOutlined,
  KeyOutlined,
  PlusOutlined,
  ReloadOutlined,
} from '@ant-design/icons';
import {
  App,
  Button,
  Card,
  Checkbox,
  Drawer,
  Flex,
  Form,
  Input,
  Modal,
  Popconfirm,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { api, displayTime, json } from '../api';
import { HubEmptyState, MetaText, UnifiedErrorPanel } from './console/feedback';

type APIKeyItem = {
  id: string;
  name: string;
  tokenHint: string;
  scopes: string[];
  enabled: boolean;
  expiresAt?: string;
  callCount: number;
  lastUsedAt?: string;
  createdAt: string;
  updatedAt: string;
};

type APIKeyForm = {
  name: string;
  scopes: string[];
  enabled: boolean;
  expiryPreset: 'never' | '30' | '90' | '365';
};

const SCOPE_OPTIONS = [
  { value: 'read', label: '只读查询', color: 'default' },
  { value: 'run', label: '任务执行', color: 'blue' },
  { value: 'workflow', label: '工作流编辑', color: 'cyan' },
  { value: 'device_control', label: '真机操控', color: 'green' },
  { value: 'device_shell', label: '真机 Shell', color: 'orange' },
  { value: 'admin', label: '完全管理', color: 'red' },
];

const SCOPE_META = new Map(SCOPE_OPTIONS.map((o) => [o.value, o]));

const SCOPE_PRESETS: Array<{ label: string; scopes: string[] }> = [
  { label: '只读观察', scopes: ['read'] },
  { label: '外部 AI 操控（推荐）', scopes: ['read', 'run', 'workflow', 'device_control'] },
  { label: '外部 AI 含 Shell', scopes: ['read', 'run', 'workflow', 'device_control', 'device_shell'] },
  { label: '完全管理', scopes: ['admin'] },
];

export default function ApiKeySettings() {
  const { message } = App.useApp();
  const [rows, setRows] = useState<APIKeyItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editing, setEditing] = useState<APIKeyItem | null>(null);
  const [saving, setSaving] = useState(false);
  const [revealed, setRevealed] = useState<{ name: string; token: string } | null>(null);
  const [form] = Form.useForm<APIKeyForm>();

  const origin = typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8080';
  const mcpUrl = `${origin}/api/v1/mcp`;
  const openApiUrl = `${origin}/api/v1/openapi.json`;

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api<{ apiKeys: APIKeyItem[] }>('/api-keys');
      setRows(res.apiKeys ?? []);
      setLoadError('');
    } catch (err) {
      setLoadError((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  const copyText = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success(`已复制${label}`);
    } catch {
      message.error('复制失败，请手动复制');
    }
  };

  const openDrawer = (item?: APIKeyItem) => {
    setEditing(item ?? null);
    form.resetFields();
    if (item) {
      form.setFieldsValue({
        name: item.name,
        scopes: Array.isArray(item.scopes) && item.scopes.length > 0 ? item.scopes : ['read'],
        enabled: item.enabled,
        expiryPreset: 'never',
      });
    } else {
      form.setFieldsValue({
        name: '',
        scopes: ['read', 'run', 'workflow', 'device_control'],
        enabled: true,
        expiryPreset: 'never',
      });
    }
    setDrawerOpen(true);
  };

  const handleSave = async () => {
    let values: APIKeyForm;
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setSaving(true);
    try {
      const body: Record<string, unknown> = {
        name: values.name.trim(),
        scopes: values.scopes,
        enabled: values.enabled,
      };
      if (values.expiryPreset === 'never') {
        if (editing) body.clearExpiry = true;
      } else {
        body.expiresInDays = Number(values.expiryPreset);
      }
      const res = await api<{ apiKey: APIKeyItem; token?: string }>(
        editing ? `/api-keys/${editing.id}` : '/api-keys',
        json(editing ? 'PUT' : 'POST', body),
      );
      setDrawerOpen(false);
      await refresh();
      if (res.token) {
        setRevealed({ name: res.apiKey.name, token: res.token });
      } else {
        message.success('已保存 API 密钥');
      }
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (item: APIKeyItem, enabled: boolean) => {
    try {
      await api(`/api-keys/${item.id}`, json('PUT', {
        name: item.name,
        scopes: item.scopes,
        enabled,
      }));
      await refresh();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const handleRotate = async (item: APIKeyItem) => {
    try {
      const res = await api<{ apiKey: APIKeyItem; token: string }>(`/api-keys/${item.id}/rotate`, { method: 'POST' });
      await refresh();
      setRevealed({ name: res.apiKey.name, token: res.token });
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const handleDelete = async (item: APIKeyItem) => {
    try {
      await api(`/api-keys/${item.id}`, { method: 'DELETE' });
      await refresh();
      message.success(`已删除密钥「${item.name}」`);
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  const buildMcpSnippet = (token: string) =>
    JSON.stringify(
      {
        mcpServers: {
          autohub: {
            url: mcpUrl,
            headers: {
              Authorization: `Bearer ${token}`,
            },
          },
        },
      },
      null,
      2,
    );

  const buildCurlSnippet = (token: string) =>
    `curl -H "Authorization: Bearer ${token}" "${origin}/api/v1/workspace"`;

  return (
    <Flex vertical gap="middle">
      {loadError && <UnifiedErrorPanel error={loadError} onRetry={() => void refresh()} />}

      <Card
        title={
          <Space size={8} wrap>
            <ApiOutlined />
            <span>外部 API / MCP 密钥</span>
          </Space>
        }
        extra={
          <Space size={8} wrap>
            <Button size="small" icon={<CopyOutlined />} onClick={() => void copyText(mcpUrl, 'MCP 地址')}>
              复制 MCP 地址
            </Button>
            <Button size="small" icon={<CopyOutlined />} onClick={() => void copyText(openApiUrl, 'OpenAPI 地址')}>
              复制 OpenAPI 地址
            </Button>
            <Button type="primary" icon={<PlusOutlined />} onClick={() => openDrawer()}>
              创建密钥
            </Button>
          </Space>
        }
      >
        {!loading && rows.length === 0 ? (
          <HubEmptyState
            kind="first_use"
            title="暂无外部 API 密钥"
            description="创建 API 密钥后，外部 AI（Claude Code / Cursor / Dify / 脚本）可通过 REST API 或 MCP 协议操作本平台。"
            primaryAction={
              <Button type="primary" icon={<PlusOutlined />} onClick={() => openDrawer()}>
                创建密钥
              </Button>
            }
          />
        ) : (
          <Table<APIKeyItem>
            rowKey="id"
            size="small"
            loading={loading}
            pagination={{ pageSize: 12, hideOnSinglePage: true }}
            dataSource={rows}
            scroll={{ x: 760 }}
            columns={[
              {
                title: '名称',
                render: (_, r) => (
                  <Flex vertical gap={2}>
                    <strong>{r.name}</strong>
                    <Typography.Text code style={{ fontSize: 12 }}>{r.tokenHint}</Typography.Text>
                  </Flex>
                ),
              },
              {
                title: '权限范围',
                render: (_, r) => (
                  <Space size={[4, 4]} wrap>
                    {(r.scopes ?? []).map((s) => {
                      const meta = SCOPE_META.get(s);
                      return (
                        <Tag key={s} color={meta?.color} style={{ marginInlineEnd: 0 }}>
                          {meta?.label ?? s}
                        </Tag>
                      );
                    })}
                  </Space>
                ),
              },
              {
                title: '状态',
                width: 80,
                render: (_, r) => (
                  <Switch
                    size="small"
                    checked={r.enabled}
                    onChange={(checked) => void handleToggleEnabled(r, checked)}
                  />
                ),
              },
              {
                title: '调用统计',
                width: 170,
                render: (_, r) => (
                  <Flex vertical gap={2}>
                    <span>{r.callCount} 次</span>
                    <MetaText value={r.lastUsedAt ? `最近 ${displayTime(r.lastUsedAt)}` : '尚未使用'} />
                  </Flex>
                ),
              },
              {
                title: '有效期',
                width: 150,
                render: (_, r) => (r.expiresAt ? <MetaText value={displayTime(r.expiresAt)} /> : <Tag>永不过期</Tag>),
              },
              {
                title: '操作',
                fixed: 'right',
                width: 190,
                render: (_, r) => (
                  <Space size={4}>
                    <Button size="small" type="link" icon={<EditOutlined />} onClick={() => openDrawer(r)}>
                      编辑
                    </Button>
                    <Popconfirm
                      title={`轮换「${r.name}」的密钥？`}
                      description="旧密钥将立即失效。"
                      okText="确认轮换"
                      cancelText="取消"
                      onConfirm={() => void handleRotate(r)}
                    >
                      <Button size="small" type="link" icon={<ReloadOutlined />}>
                        轮换
                      </Button>
                    </Popconfirm>
                    <Popconfirm
                      title={`删除密钥「${r.name}」？`}
                      okText="删除"
                      okButtonProps={{ danger: true }}
                      cancelText="取消"
                      onConfirm={() => void handleDelete(r)}
                    >
                      <Button size="small" type="link" danger icon={<DeleteOutlined />}>
                        删除
                      </Button>
                    </Popconfirm>
                  </Space>
                ),
              },
            ]}
          />
        )}
      </Card>

      <Drawer
        open={drawerOpen}
        forceRender
        title={editing ? `编辑密钥：${editing.name}` : '创建外部 API 密钥'}
        size={480}
        onClose={() => !saving && setDrawerOpen(false)}
        footer={
          <Flex justify="end">
            <Space>
              <Button onClick={() => setDrawerOpen(false)}>取消</Button>
              <Button type="primary" loading={saving} onClick={() => void handleSave()}>
                保存
              </Button>
            </Space>
          </Flex>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item name="name" label="密钥名称" rules={[{ required: true, whitespace: true, message: '请填写密钥名称' }]}>
            <Input placeholder="例如：Claude Code / Cursor / 运维脚本" maxLength={80} />
          </Form.Item>

          <Flex wrap gap={6} align="center" style={{ marginBottom: 12 }}>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>快捷权限：</Typography.Text>
            {SCOPE_PRESETS.map((p) => (
              <Button key={p.label} size="small" onClick={() => form.setFieldValue('scopes', p.scopes)}>
                {p.label}
              </Button>
            ))}
          </Flex>

          <Form.Item
            name="scopes"
            label="权限范围"
            rules={[{ required: true, type: 'array', min: 1, message: '请至少选择一项权限' }]}
          >
            <Checkbox.Group
              options={SCOPE_OPTIONS.map((o) => ({ label: o.label, value: o.value }))}
            />
          </Form.Item>

          <Form.Item name="expiryPreset" label="有效期">
            <Select
              options={[
                { value: 'never', label: '永不过期' },
                { value: '30', label: '30 天' },
                { value: '90', label: '90 天' },
                { value: '365', label: '365 天' },
              ]}
            />
          </Form.Item>

          <Form.Item name="enabled" label="启用状态" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>

      <Modal
        open={Boolean(revealed)}
        title={
          <Space size={6}>
            <KeyOutlined />
            <span>{revealed ? `密钥已生成：${revealed.name}` : ''}</span>
          </Space>
        }
        width={620}
        onCancel={() => setRevealed(null)}
        footer={
          <Button type="primary" onClick={() => setRevealed(null)}>
            我已保存
          </Button>
        }
      >
        {revealed && (
          <Flex vertical gap={12}>
            <Typography.Text type="secondary">
              明文密钥仅显示这一次，关闭后无法再次查看（如需重新获取可点击「轮换」）。
            </Typography.Text>
            <Flex gap={8} align="center">
              <Input readOnly value={revealed.token} style={{ fontFamily: 'monospace' }} />
              <Button type="primary" icon={<CopyOutlined />} onClick={() => void copyText(revealed.token, '密钥')}>
                复制
              </Button>
            </Flex>
            <Tabs
              size="small"
              items={[
                {
                  key: 'mcp',
                  label: 'MCP 配置（外部 AI 推荐）',
                  children: (
                    <Flex vertical gap={8}>
                      <pre style={{ margin: 0, padding: 10, borderRadius: 6, background: 'var(--ant-color-fill-tertiary, #f5f5f5)', fontSize: 12, overflowX: 'auto' }}>
                        {buildMcpSnippet(revealed.token)}
                      </pre>
                      <div>
                        <Button size="small" icon={<CopyOutlined />} onClick={() => void copyText(buildMcpSnippet(revealed.token), 'MCP 配置')}>
                          复制 MCP 配置
                        </Button>
                      </div>
                    </Flex>
                  ),
                },
                {
                  key: 'rest',
                  label: 'REST API / cURL',
                  children: (
                    <Flex vertical gap={8}>
                      <pre style={{ margin: 0, padding: 10, borderRadius: 6, background: 'var(--ant-color-fill-tertiary, #f5f5f5)', fontSize: 12, overflowX: 'auto' }}>
                        {buildCurlSnippet(revealed.token)}
                      </pre>
                      <Space>
                        <Button size="small" icon={<CopyOutlined />} onClick={() => void copyText(buildCurlSnippet(revealed.token), 'cURL 命令')}>
                          复制 cURL
                        </Button>
                        <Button size="small" icon={<CopyOutlined />} onClick={() => void copyText(openApiUrl, 'OpenAPI 地址')}>
                          复制 OpenAPI 地址
                        </Button>
                      </Space>
                    </Flex>
                  ),
                },
              ]}
            />
          </Flex>
        )}
      </Modal>
    </Flex>
  );
}
