import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Collapse,
  Divider,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Space,
  Switch,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useCallback, useEffect, useRef, useState } from 'react';
import { api, displayTime, json } from '../api';
import { HubEmptyState, InlineHelp, MetaText, UnifiedErrorPanel, scrollToFirstFormError } from './console/feedback';
import { ACTION_ICONS } from './console/icons';
import { buildConfirmCopy, formatDuration, sanitizeSensitiveText } from './console/terminology';

export type AIConfigItem = {
  id: string;
  name: string;
  baseUrl: string;
  hasApiKey: boolean;
  apiKeyHint: string;
  model: string;
  vision: boolean;
  maxTokens?: number;
  contextWindow?: number;
  isDefault: boolean;
  updatedAt: string;
};

type ProviderPreset = {
  key: string;
  label: string;
  name: string;
  baseUrl: string;
  model: string;
  vision: boolean;
  contextWindow?: number;
};

export const AI_PROVIDER_PRESETS: ProviderPreset[] = [
  { key: 'qwen', label: '通义千问 Qwen-VL', name: '通义千问 VL', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen-vl-max', vision: true, contextWindow: 131072 },
  { key: 'zhipu', label: '智谱 GLM-4V', name: '智谱 GLM-4V', baseUrl: 'https://open.bigmodel.cn/api/paas/v4', model: 'glm-4v-plus', vision: true, contextWindow: 131072 },
  { key: 'openai', label: 'OpenAI GPT-4o', name: 'OpenAI GPT-4o', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o', vision: true, contextWindow: 128000 },
  { key: 'deepseek', label: 'DeepSeek（纯文本）', name: 'DeepSeek', baseUrl: 'https://api.deepseek.com/v1', model: 'deepseek-chat', vision: false, contextWindow: 65536 },
  { key: 'ollama', label: '本地 Ollama', name: '本地 Ollama', baseUrl: 'http://127.0.0.1:11434/v1', model: 'qwen2.5vl:7b', vision: true, contextWindow: 32768 },
];

type TestState = {
  status: 'testing' | 'ok' | 'error';
  latencyMs?: number;
  message?: string;
  ticket: number;
};

export default function AISettings() {
  const { message, modal } = App.useApp();
  const [configs, setConfigs] = useState<AIConfigItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<AIConfigItem | null>(null);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState('');
  const [dirty, setDirty] = useState(false);
  const [manualFields, setManualFields] = useState<Set<string>>(() => new Set());
  const [clearKey, setClearKey] = useState(false);
  const [testStates, setTestStates] = useState<Record<string, TestState>>({});
  const [switchingDefaultId, setSwitchingDefaultId] = useState<string | null>(null);
  const testTicketRef = useRef(0);
  const [form] = Form.useForm();

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api<{ configs: AIConfigItem[] }>('/ai/configs');
      setConfigs(res.configs ?? []);
      setLoadError('');
    } catch (err) {
      setLoadError((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void refresh(); }, [refresh]);

  const openModal = (item?: AIConfigItem) => {
    setEditing(item ?? null);
    setSaveError('');
    setDirty(false);
    setClearKey(false);
    setManualFields(new Set());
    form.setFieldsValue(item ? {
      name: item.name,
      baseUrl: item.baseUrl,
      apiKey: '',
      model: item.model,
      vision: item.vision,
      contextWindow: item.contextWindow || undefined,
      maxTokens: item.maxTokens && item.maxTokens > 0 ? item.maxTokens : undefined,
      isDefault: item.isDefault,
    } : {
      name: '',
      baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
      apiKey: '',
      model: 'qwen-vl-max',
      vision: true,
      contextWindow: 131072,
      maxTokens: undefined,
      isDefault: configs.length === 0,
    });
    setOpen(true);
  };

  // Y07: Apply provider preset without overwriting fields the user has manually edited.
  const applyPreset = (preset: ProviderPreset) => {
    const patch: Record<string, unknown> = {};
    if (!manualFields.has('name') || !form.getFieldValue('name')) patch.name = preset.name;
    if (!manualFields.has('baseUrl') || !form.getFieldValue('baseUrl')) patch.baseUrl = preset.baseUrl;
    if (!manualFields.has('model') || !form.getFieldValue('model')) patch.model = preset.model;
    if (!manualFields.has('vision')) patch.vision = preset.vision;
    if (!manualFields.has('contextWindow') && preset.contextWindow) patch.contextWindow = preset.contextWindow;
    form.setFieldsValue(patch);
    setDirty(true);
  };

  // Y12: Leave protection when closing modal with unsaved changes.
  const requestCloseModal = () => {
    if (saving) return;
    if (!dirty) {
      setOpen(false);
      return;
    }
    modal.confirm({
      title: '放弃未保存的 AI 模型配置？',
      content: '当前表单存在尚未保存的修改，关闭后将丢失这些输入。',
      okText: '放弃修改',
      okButtonProps: { danger: true },
      cancelText: '继续编辑',
      onOk: () => {
        setDirty(false);
        setOpen(false);
      },
    });
  };

  const handleSave = async () => {
    let values;
    try {
      values = await form.validateFields();
    } catch (err) {
      scrollToFirstFormError(form, (err as { errorFields?: { name: (string | number)[] }[] }).errorFields);
      return;
    }
    setSaving(true);
    setSaveError('');
    try {
      const body: Record<string, unknown> = {
        name: String(values.name).trim(),
        baseUrl: String(values.baseUrl).trim(),
        model: String(values.model).trim(),
        vision: Boolean(values.vision),
        contextWindow: values.contextWindow || 0,
        maxTokens: typeof values.maxTokens === 'number' && values.maxTokens > 0 ? Math.round(values.maxTokens) : 0,
        isDefault: Boolean(values.isDefault),
      };
      if (editing && clearKey) {
        body.clearApiKey = true;
      } else if (values.apiKey && String(values.apiKey).trim() !== '') {
        body.apiKey = String(values.apiKey).trim();
      }
      await api(editing ? `/ai/configs/${editing.id}` : '/ai/configs', json(editing ? 'PUT' : 'POST', body));
      // Invalidate any in-flight connection test for the edited config so stale responses cannot overwrite new config (Y08).
      if (editing) {
        testTicketRef.current += 1;
        setTestStates((prev) => {
          const next = { ...prev };
          delete next[editing.id];
          return next;
        });
      }
      setDirty(false);
      setOpen(false);
      await refresh();
      message.success(editing ? '已保存模型配置并同步列表' : '已添加模型配置');
    } catch (err) {
      setSaveError((err as Error).message);
    } finally {
      setSaving(false);
    }
  };

  // Y08: Connection test with monotonic ticket guard so stale responses never overwrite newer tests or configs.
  const handleTest = async (item: AIConfigItem) => {
    const ticket = ++testTicketRef.current;
    const configUpdatedAt = item.updatedAt;
    setTestStates((prev) => ({ ...prev, [item.id]: { status: 'testing', ticket } }));
    try {
      const res = await api<{ ok: boolean; reply?: string; error?: string; latencyMs: number }>(`/ai/configs/${item.id}/test`, { method: 'POST' });
      setTestStates((prev) => {
        const current = prev[item.id];
        if (!current || current.ticket !== ticket) return prev;
        // Also ignore if config was updated in the meantime.
        const latestItem = configs.find((c) => c.id === item.id);
        if (latestItem && latestItem.updatedAt !== configUpdatedAt) return prev;
        return {
          ...prev,
          [item.id]: res.ok
            ? { status: 'ok', latencyMs: res.latencyMs, message: sanitizeSensitiveText(res.reply || '连通正常'), ticket }
            : { status: 'error', latencyMs: res.latencyMs, message: sanitizeSensitiveText(res.error || '连接失败'), ticket },
        };
      });
    } catch (err) {
      setTestStates((prev) => {
        const current = prev[item.id];
        if (!current || current.ticket !== ticket) return prev;
        return {
          ...prev,
          [item.id]: { status: 'error', message: sanitizeSensitiveText((err as Error).message), ticket },
        };
      });
    }
  };

  // Y10: 1-click set default model with refresh persistence.
  const handleSetDefault = async (item: AIConfigItem) => {
    setSwitchingDefaultId(item.id);
    try {
      await api(`/ai/configs/${item.id}`, json('PUT', {
        name: item.name,
        baseUrl: item.baseUrl,
        model: item.model,
        vision: item.vision,
        contextWindow: item.contextWindow || 0,
        maxTokens: item.maxTokens || 0,
        isDefault: true,
      }));
      await refresh();
      message.success(`已将「${item.name}」设为默认模型`);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSwitchingDefaultId(null);
    }
  };

  // Y11: Impact-aware deletion confirmation.
  const confirmDelete = (item: AIConfigItem) => {
    const others = configs.filter((c) => c.id !== item.id);
    const consequences = item.isDefault
      ? [
          others.length > 0
            ? `「${item.name}」是当前全局默认模型，删除后系统会自动将默认模型切换至「${others[0].name}」。`
            : `「${item.name}」是最后一个已配置模型，删除后 AI 流程助手与失败诊断将暂时不可用。`,
        ]
      : ['删除后该服务商连接与密钥将从服务端移除，不影响已保存的流程草稿。'];
    const copy = buildConfirmCopy({
      action: '删除',
      target: item.name,
      consequences,
      irreversible: true,
    });
    modal.confirm({
      title: copy.title,
      content: copy.description,
      okText: copy.okText,
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        await api(`/ai/configs/${item.id}`, { method: 'DELETE' });
        await refresh();
        message.success(`已删除「${item.name}」`);
      },
    });
  };

  const [simple,setSimple]=useState(true);
  const [modelSearch,setModelSearch]=useState('');
  const defaultModel = configs.find((c) => c.isDefault);

  return (
    <Flex vertical gap="middle">
      {loadError && <UnifiedErrorPanel error={loadError} onRetry={() => void refresh()} />}

      {/* Y10: Explicit default model indicator */}
      {defaultModel && (
        <Alert
          type="info"
          showIcon
          title={`当前全局默认模型：${defaultModel.name}（${defaultModel.model}）`}
          description={`用于 AI 流程助手与运行失败诊断；能力：${defaultModel.vision ? '支持图像输入（Vision）' : '仅纯文本'}。切换默认模型后刷新页面保持一致。`}
        />
      )}

      <Card
        title="已配置的 AI 模型"
        extra={
          <Button type="primary" icon={ACTION_ICONS.add} onClick={() => openModal()}>
            添加模型
          </Button>
        }
      >
        {!loading && configs.length === 0 ? (
          <HubEmptyState
            kind="first_use"
            title="尚未配置 AI 模型"
            description="添加服务商与模型后，即可使用 AI 流程助手与失败现场诊断。"
            primaryAction={
              <Button type="primary" icon={ACTION_ICONS.add} onClick={() => openModal()}>
                添加第一个模型
              </Button>
            }
          />
        ) : (
          <><Flex gap={10} wrap style={{marginBottom:12}}>
            <Input.Search allowClear style={{maxWidth:320}} placeholder="查找配置、模型或服务商" value={modelSearch} onChange={e=>setModelSearch(e.target.value)}/>
            <Button onClick={()=>setSimple(v=>!v)}>{simple?'显示连接详情':'精简列表'}</Button>
          </Flex>
          <Table<AIConfigItem>
            rowKey="id"
            loading={loading}
            pagination={{pageSize:12,hideOnSinglePage:true}}
            dataSource={configs.filter(c=>[c.name,c.model,c.baseUrl].join(' ').toLowerCase().includes(modelSearch.trim().toLowerCase()))}
            scroll={{ x: simple?630:920 }}
            columns={[
              {
                title: '配置名称与状态',
                render: (_, r) => {
                  const test = testStates[r.id];
                  return (
                    <Flex vertical gap={4}>
                      <Space size={6} wrap>
                        <strong className="hub-long-text">{r.name}</strong>
                        {r.isDefault && <Tag color="blue" icon={ACTION_ICONS.starFilled}>默认模型</Tag>}
                        {r.vision ? <Tag color="green">视觉 VLM</Tag> : <Tag>纯文本</Tag>}
                      </Space>
                      {test && (
                        <Typography.Text
                          type={test.status === 'error' ? 'danger' : test.status === 'ok' ? 'success' : 'secondary'}
                          style={{ fontSize: 12 }}
                          className="hub-long-text"
                        >
                          {test.status === 'testing'
                            ? '正在测试连接…'
                            : test.status === 'ok'
                              ? `连通成功（${formatDuration(test.latencyMs)}）：${test.message}`
                              : `测试失败${test.latencyMs !== undefined ? `（${formatDuration(test.latencyMs)}）` : ''}：${test.message}`}
                        </Typography.Text>
                      )}
                    </Flex>
                  );
                },
              },
              {
                title: '模型与参数',
                render: (_, r) => (
                  <Flex vertical gap={2}>
                    <span className="hub-long-text">{r.model}</span>
                    <MetaText value={`上下文 ${r.contextWindow || 65536} · max_tokens ${r.maxTokens && r.maxTokens > 0 ? r.maxTokens : '默认 16384'}`} />
                  </Flex>
                ),
              },
              {
                title: '服务商地址', hidden:simple,
                dataIndex: 'baseUrl',
                render: (v: string) => <Typography.Text code className="hub-long-text" style={{ fontSize: 12 }}>{v}</Typography.Text>,
              },
              {
                title: 'API Key', hidden:simple,
                render: (_, r) => r.hasApiKey ? <MetaText value={`已保存（${r.apiKeyHint}）`} /> : <Tag>免密钥</Tag>,
              },
              { title: '更新时间', hidden:simple, dataIndex: 'updatedAt', render: (v: string) => displayTime(v) },
              {
                title: '操作',
                fixed: 'right',
                width: 240,
                render: (_, r) => (
                  <Space size={4} wrap>
                    <Button
                      size="small"
                      icon={ACTION_ICONS.test}
                      loading={testStates[r.id]?.status === 'testing'}
                      onClick={() => void handleTest(r)}
                    >
                      测试
                    </Button>
                    {!r.isDefault && (
                      <Button
                        size="small"
                        loading={switchingDefaultId === r.id}
                        onClick={() => void handleSetDefault(r)}
                      >
                        设为默认
                      </Button>
                    )}
                    <Button size="small" icon={ACTION_ICONS.edit} onClick={() => openModal(r)}>编辑</Button>
                    <Button size="small" danger icon={ACTION_ICONS.delete} onClick={() => confirmDelete(r)}>删除</Button>
                  </Space>
                ),
              },
            ]}
          /></>
        )}
      </Card>

      <Modal
        open={open}
        title={editing ? `编辑 AI 模型：${editing.name}` : '添加 AI 模型配置'}
        okText="保存配置"
        cancelText="取消"
        confirmLoading={saving}
        onOk={() => void handleSave()}
        onCancel={requestCloseModal}
        width={600}
        className="hub-modal-scroll"
      >
        <Flex vertical gap={12}>
          {saveError && <UnifiedErrorPanel error={saveError} onRetry={() => void handleSave()} />}

          {/* Y11: Impact notice when editing default model */}
          {editing?.isDefault && (
            <Alert
              type="warning"
              showIcon
              title="正在编辑当前全局默认模型"
              description="修改服务商地址、模型名称或关闭图像输入能力，会直接影响 AI 流程助手和失败现场诊断的后续调用。"
            />
          )}

          {/* Y07: Provider presets without overwriting manually entered values */}
          <Card size="small" title="服务商预设">
            <Flex vertical gap={8}>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                选择常用服务商可快速填入默认地址与模型；您已手动修改过的字段不会被覆盖。
              </Typography.Text>
              <Flex wrap gap={6}>
                {AI_PROVIDER_PRESETS.map((p) => (
                  <Button key={p.key} size="small" onClick={() => applyPreset(p)}>
                    {p.label}
                  </Button>
                ))}
              </Flex>
            </Flex>
          </Card>

          <Form
            form={form}
            layout="vertical"
            onValuesChange={(changed) => {
              setDirty(true);
              setManualFields((prev) => {
                const next = new Set(prev);
                for (const key of Object.keys(changed)) next.add(key);
                return next;
              });
            }}
          >
            {/* Y06 Group 1: Connection */}
            <Divider titlePlacement="start" plain style={{ marginBlock: '8px 12px' }}>1. 连接与鉴权</Divider>
            <Form.Item name="name" label="配置名称" rules={[{ required: true, whitespace: true, message: '请填写配置名称' }]}>
              <Input placeholder="例如：通义千问 Qwen-VL" />
            </Form.Item>
            <Form.Item
              name="baseUrl"
              label={<InlineHelp term="Base URL" explanation="OpenAI 兼容接口根地址，服务端会自动拼接 /chat/completions（若地址已包含则保持原样）。" />}
              rules={[{ required: true, whitespace: true, message: '请填写有效的 http/https Base URL' }]}
            >
              <Input placeholder="https://dashscope.aliyuncs.com/compatible-mode/v1" />
            </Form.Item>
            {/* Y09: Explicit key interaction: masked, leave blank to keep, explicit clear checkbox, never echo old value */}
            <Form.Item
              name="apiKey"
              label="API Key"
              extra={
                editing?.hasApiKey
                  ? clearKey
                    ? '保存后将清除已存储的密钥（适用于切换为免鉴权服务）。'
                    : `已安全保存密钥（${editing.apiKeyHint}），留空表示保持原密钥不变；输入新值将覆盖原密钥。`
                  : '本地 Ollama 等免鉴权服务可留空。'
              }
            >
              <Input.Password
                disabled={clearKey}
                placeholder={editing?.hasApiKey ? '留空保持原密钥不变，或输入新密钥覆盖' : '例如：sk-xxxxxxxxxxxxxxxx'}
                autoComplete="new-password"
              />
            </Form.Item>
            {editing?.hasApiKey && (
              <Form.Item style={{ marginTop: -8 }}>
                <Checkbox
                  checked={clearKey}
                  onChange={(e) => {
                    setClearKey(e.target.checked);
                    setDirty(true);
                    if (e.target.checked) form.setFieldValue('apiKey', '');
                  }}
                >
                  清除已保存的 API Key（显式清空，不回显旧值）
                </Checkbox>
              </Form.Item>
            )}

            {/* Y06 Group 2: Model */}
            <Divider titlePlacement="start" plain style={{ marginBlock: '8px 12px' }}>2. 模型能力与默认项</Divider>
            <Form.Item name="model" label="模型名称" rules={[{ required: true, whitespace: true, message: '请填写模型名称' }]}>
              <Input placeholder="例如：qwen-vl-max" />
            </Form.Item>
            <Flex gap={24} wrap>
              <Form.Item name="vision" label="支持图像输入（Vision）" valuePropName="checked">
                <Switch checkedChildren="支持" unCheckedChildren="仅文本" />
              </Form.Item>
              <Form.Item name="isDefault" label="设为全局默认模型" valuePropName="checked">
                <Switch />
              </Form.Item>
            </Flex>

            {/* Y06 Group 3: Parameters & Advanced */}
            <Collapse
              size="small"
              defaultActiveKey={['params']}
              items={[
                {
                  key: 'params',
                  label: '3. 参数与高级选项',
                  children: (
                    <Flex vertical gap={4}>
                      <Form.Item
                        name="contextWindow"
                        label={<InlineHelp term="上下文窗口（Token）" explanation="按模型实际支持容量填写，留空按 65536 估算，用于触发自动摘要裁剪。" />}
                      >
                        <InputNumber style={{ width: '100%' }} min={4096} max={4000000} step={4096} placeholder="65536" />
                      </Form.Item>
                      <Form.Item
                        name="maxTokens"
                        label={<InlineHelp term="最大输出（max_tokens）" explanation="留空默认 16384。思考模型（如 DeepSeek 思考版）建议设为 16384–32768。" />}
                      >
                        <InputNumber style={{ width: '100%' }} min={256} max={262144} step={1024} placeholder="默认 16384" />
                      </Form.Item>
                    </Flex>
                  ),
                },
              ]}
            />
          </Form>
        </Flex>
      </Modal>
    </Flex>
  );
}
