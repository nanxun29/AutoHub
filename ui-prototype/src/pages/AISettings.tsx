import { ApiOutlined, DeleteOutlined, DownloadOutlined, EditOutlined, PlusOutlined, RobotOutlined, StarFilled, UploadOutlined } from '@ant-design/icons';
import { Alert, App, Button, Card, Empty, Flex, Form, Input, InputNumber, Modal, Popconfirm, Space, Switch, Table, Tag, Typography, Upload } from 'antd';
import { useCallback, useEffect, useState } from 'react';
import { api, displayTime, json } from '../api';

export type AIConfigItem = {
  id: string;
  name: string;
  baseUrl: string;
  hasApiKey: boolean;
  apiKeyHint: string;
  model: string;
  vision: boolean;
  maxTokens?: number;
  isDefault: boolean;
  updatedAt: string;
};

const PRESETS = [
  { label: '通义千问 Qwen-VL', name: '通义千问 VL', baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen-vl-max', vision: true },
  { label: '智谱 GLM-4V', name: '智谱 GLM-4V', baseUrl: 'https://open.bigmodel.cn/api/paas/v4', model: 'glm-4v-plus', vision: true },
  { label: 'OpenAI GPT-4o', name: 'OpenAI GPT-4o', baseUrl: 'https://api.openai.com/v1', model: 'gpt-4o', vision: true },
  { label: 'DeepSeek (纯文本)', name: 'DeepSeek', baseUrl: 'https://api.deepseek.com/v1', model: 'deepseek-chat', vision: false },
  { label: '本地 Ollama', name: '本地 Ollama', baseUrl: 'http://127.0.0.1:11434/v1', model: 'qwen2.5vl:7b', vision: true },
];

export default function AISettings() {
  const { message } = App.useApp();
  const [configs, setConfigs] = useState<AIConfigItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [open, setOpen] = useState(false);
  const [editing, setEditing] = useState<AIConfigItem | null>(null);
  const [saving, setSaving] = useState(false);
  const [testingId, setTestingId] = useState<string | null>(null);
  const [form] = Form.useForm();

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api<{ configs: AIConfigItem[] }>('/ai/configs');
      setConfigs(res.configs ?? []);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setLoading(false);
    }
  }, [message]);

  useEffect(() => { void refresh(); }, [refresh]);

  const openModal = (item?: AIConfigItem) => {
    setEditing(item ?? null);
    form.setFieldsValue(item ? {
      name: item.name,
      baseUrl: item.baseUrl,
      apiKey: '',
      model: item.model,
      vision: item.vision,
      maxTokens: item.maxTokens && item.maxTokens > 0 ? item.maxTokens : undefined,
      isDefault: item.isDefault,
    } : {
      name: '',
      baseUrl: 'https://dashscope.aliyuncs.com/compatible-mode/v1',
      apiKey: '',
      model: 'qwen-vl-max',
      vision: true,
      maxTokens: undefined,
      isDefault: configs.length === 0,
    });
    setOpen(true);
  };

  const handleSave = async () => {
    const values = await form.validateFields();
    setSaving(true);
    try {
      const body: Record<string, unknown> = {
        name: values.name,
        baseUrl: values.baseUrl,
        model: values.model,
        vision: Boolean(values.vision),
        maxTokens: typeof values.maxTokens === 'number' && values.maxTokens > 0 ? Math.round(values.maxTokens) : 0,
        isDefault: Boolean(values.isDefault),
      };
      if (values.apiKey && String(values.apiKey).trim() !== '') {
        body.apiKey = String(values.apiKey).trim();
      }
      await api(editing ? `/ai/configs/${editing.id}` : '/ai/configs', json(editing ? 'PUT' : 'POST', body));
      message.success(editing ? '已更新模型配置' : '已添加模型配置');
      setOpen(false);
      await refresh();
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const handleTest = async (item: AIConfigItem) => {
    setTestingId(item.id);
    try {
      const res = await api<{ ok: boolean; reply?: string; error?: string; latencyMs: number }>(`/ai/configs/${item.id}/test`, { method: 'POST' });
      if (res.ok) {
        message.success(`连通成功（${res.latencyMs}ms）：${res.reply || 'OK'}`);
      } else {
        message.error(`测试失败（${res.latencyMs}ms）：${res.error || '未知错误'}`);
      }
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setTestingId(null);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await api(`/ai/configs/${id}`, { method: 'DELETE' });
      message.success('已删除模型配置');
      await refresh();
    } catch (err) {
      message.error((err as Error).message);
    }
  };

  return (
    <Flex vertical gap="middle">
      <Alert
        showIcon
        type="info"
        icon={<RobotOutlined />}
        message="OpenAI 兼容多模态模型网关"
        description="API Key 仅保存在服务端数据库，不下发到手机端。支持运行时「AI 视觉操作」节点、失败现场一键 AI 诊断以及编辑器 AI 编排助手。建议配置支持视觉（Vision）的模型（如 Qwen-VL、GLM-4V、GPT-4o、Gemini）。"
      />
      <Card
        title="已配置的 AI 模型"
        extra={
          <Space wrap>
            <Button icon={<DownloadOutlined />} onClick={() => { window.open('/api/v1/backup/export', '_blank'); }}>导出配置备份</Button>
            <Upload accept=".json,application/json" showUploadList={false} beforeUpload={(file) => {
              void file.text().then(async (raw) => {
                const parsed = JSON.parse(raw);
                const res = await api<{ importedReceivers?: number; importedAiConfigs: number; importedSchedules: number }>('/backup/import', json('POST', parsed));
                message.success(`已恢复 ${res.importedReceivers ?? 0} 个通知接收端、${res.importedAiConfigs} 个 AI 模型与 ${res.importedSchedules} 条定时计划`);
                await refresh();
              }).catch((err) => message.error((err as Error).message || '备份文件导入失败'));
              return Upload.LIST_IGNORE;
            }}>
              <Button icon={<UploadOutlined />}>导入配置备份</Button>
            </Upload>
            <Button type="primary" icon={<PlusOutlined />} onClick={() => openModal()}>添加模型</Button>
          </Space>
        }
      >
        <Table<AIConfigItem>
          rowKey="id"
          loading={loading}
          pagination={false}
          dataSource={configs}
          locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂未配置 AI 模型，点击右上角添加" /> }}
          scroll={{ x: 760 }}
          columns={[
            {
              title: '配置名称',
              render: (_, r) => (
                <Space size={6}>
                  <strong>{r.name}</strong>
                  {r.isDefault && <Tag color="blue" icon={<StarFilled />}>默认</Tag>}
                  {r.vision ? <Tag color="green">视觉 VLM</Tag> : <Tag>纯文本</Tag>}
                  {r.maxTokens && r.maxTokens > 0 ? <Tag>max {r.maxTokens}</Tag> : null}
                </Space>
              ),
            },
            { title: '模型', dataIndex: 'model' },
            {
              title: 'Base URL',
              dataIndex: 'baseUrl',
              render: (v: string) => <Typography.Text code style={{ fontSize: 12 }}>{v}</Typography.Text>,
            },
            {
              title: 'API Key',
              render: (_, r) => r.hasApiKey ? <Typography.Text type="secondary">{r.apiKeyHint}</Typography.Text> : <Tag>无密钥</Tag>,
            },
            { title: '更新时间', dataIndex: 'updatedAt', render: (v: string) => displayTime(v) },
            {
              title: '操作',
              render: (_, r) => (
                <Space size={4}>
                  <Button size="small" icon={<ApiOutlined />} loading={testingId === r.id} onClick={() => handleTest(r)}>测试</Button>
                  <Button size="small" icon={<EditOutlined />} onClick={() => openModal(r)}>编辑</Button>
                  <Popconfirm title={`确认删除「${r.name}」？`} onConfirm={() => handleDelete(r.id)}>
                    <Button size="small" danger icon={<DeleteOutlined />} />
                  </Popconfirm>
                </Space>
              ),
            },
          ]}
        />
      </Card>

      <Modal
        open={open}
        title={editing ? '编辑 AI 模型配置' : '添加 AI 模型配置'}
        okText="保存"
        confirmLoading={saving}
        onOk={handleSave}
        onCancel={() => setOpen(false)}
        width={560}
      >
        {!editing && (
          <Flex wrap gap={6} style={{ marginBottom: 14 }}>
            <Typography.Text type="secondary" style={{ lineHeight: '24px' }}>快速填入：</Typography.Text>
            {PRESETS.map((p) => (
              <Button key={p.label} size="small" onClick={() => form.setFieldsValue({ name: p.name, baseUrl: p.baseUrl, model: p.model, vision: p.vision })}>
                {p.label}
              </Button>
            ))}
          </Flex>
        )}
        <Form form={form} layout="vertical">
          <Form.Item name="name" label="配置名称" rules={[{ required: true, message: '请填写配置名称' }]}>
            <Input placeholder="例如：通义千问 Qwen-VL" />
          </Form.Item>
          <Form.Item name="baseUrl" label="Base URL（OpenAI 兼容接口地址）" rules={[{ required: true, message: '请填写 Base URL' }]}
            extra="服务端会自动拼接 /chat/completions（若地址已包含则保持原样）">
            <Input placeholder="https://dashscope.aliyuncs.com/compatible-mode/v1" />
          </Form.Item>
          <Form.Item name="model" label="模型名称" rules={[{ required: true, message: '请填写模型名称' }]}>
            <Input placeholder="例如：qwen-vl-max / glm-4v-plus / gpt-4o" />
          </Form.Item>
          <Form.Item name="apiKey" label="API Key" extra={editing?.hasApiKey ? `已保存密钥（${editing.apiKeyHint}），留空则保持不变` : '本地 Ollama 等免鉴权服务可留空'}>
            <Input.Password placeholder="sk-..." autoComplete="new-password" />
          </Form.Item>
          <Form.Item
            name="maxTokens"
            label="最大输出 Token（max_tokens，可选）"
            extra="留空默认 16384。思考模型（如 DeepSeek 思考版）的思考过程与回复共用此额度，建议设 16384~32768 避免思考中途被截断。"
          >
            <InputNumber
              style={{ width: '100%' }}
              min={256}
              max={262144}
              step={1024}
              placeholder="默认 16384（留空自动）"
            />
          </Form.Item>
          <Flex gap={24}>
            <Form.Item name="vision" label="支持图像输入（Vision）" valuePropName="checked">
              <Switch checkedChildren="支持" unCheckedChildren="仅文本" />
            </Form.Item>
            <Form.Item name="isDefault" label="设为全局默认模型" valuePropName="checked">
              <Switch />
            </Form.Item>
          </Flex>
        </Form>
      </Modal>
    </Flex>
  );
}
