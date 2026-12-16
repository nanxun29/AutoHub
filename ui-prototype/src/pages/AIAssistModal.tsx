import { RobotOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Alert, App, Button, Flex, Input, Modal, Select, Space, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, json, type Manifest } from '../api';
import type { AIConfigItem } from './AISettings';

type WorkflowPayload = { manifest: Manifest; nodes: any[] };

type AssistResponse = {
  summary: string;
  workflow: WorkflowPayload;
  valid: boolean;
  validationError?: string;
  repaired?: boolean;
  model: string;
};

const QUICK_PROMPTS = [
  '在当前流程末尾加一个「AI 视觉操作」节点，用来关闭可能弹出的广告或更新提示弹窗',
  '给当前流程补充一个异常兜底分支，先等待 1 秒再用 AI 关闭未知弹窗',
  '帮我检查当前流程结构，把缺少的等待或返回操作补齐',
];

export default function AIAssistModal({
  open,
  pluginId,
  graph,
  onClose,
  onApply,
}: {
  open: boolean;
  pluginId: string;
  graph: WorkflowPayload;
  onClose: () => void;
  onApply: (workflow: WorkflowPayload) => void;
}) {
  const { message } = App.useApp();
  const [configs, setConfigs] = useState<AIConfigItem[]>([]);
  const [configId, setConfigId] = useState<string | undefined>(undefined);
  const [instruction, setInstruction] = useState('');
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<AssistResponse | null>(null);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    api<{ configs: AIConfigItem[] }>('/ai/configs')
      .then((res) => setConfigs(res.configs ?? []))
      .catch(() => setConfigs([]));
  }, [open]);

  const handleGenerate = async () => {
    if (!instruction.trim()) {
      message.warning('请输入编排指令');
      return;
    }
    setLoading(true);
    setError('');
    setResult(null);
    try {
      const res = await api<AssistResponse>(
        `/plugins/${encodeURIComponent(pluginId)}/ai-assist`,
        json('POST', { configId: configId ?? '', instruction: instruction.trim(), graph }),
      );
      setResult(res);
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setLoading(false);
    }
  };

  return (
    <Modal
      open={open}
      title={<Space><RobotOutlined /><span>AI 流程编排助手</span></Space>}
      onCancel={onClose}
      width={620}
      footer={[
        <Button key="close" onClick={onClose}>关闭</Button>,
        <Button key="gen" type={result ? 'default' : 'primary'} icon={<ThunderboltOutlined />} loading={loading} onClick={handleGenerate}>
          {result ? '重新生成' : '生成修改方案'}
        </Button>,
        result && (
          <Button
            key="apply"
            type="primary"
            onClick={() => {
              onApply(result.workflow);
              message.success('已应用到画布（可按 Ctrl+Z 撤销）');
              onClose();
            }}
          >
            一键应用到画布
          </Button>
        ),
      ]}
    >
      <Flex vertical gap="middle">
        <Flex align="center" justify="space-between" gap={8} wrap>
          <Typography.Text type="secondary">用自然语言描述想要新增、修改或修复的流程，服务端会自动校验草稿结构。</Typography.Text>
          {configs.length > 0 && (
            <Select
              allowClear
              size="small"
              placeholder="使用全局默认模型"
              style={{ width: 200 }}
              value={configId}
              onChange={setConfigId}
              options={configs.map((c) => ({ value: c.id, label: `${c.name} (${c.model})` }))}
            />
          )}
        </Flex>
        <Input.TextArea
          rows={4}
          placeholder="例如：在点击签到之后增加一个 2 秒等待，再加一个 OCR 识别“已签到”的校验节点；异常时走 AI 视觉操作关闭弹窗。"
          value={instruction}
          onChange={(e) => setInstruction(e.target.value)}
        />
        <Flex wrap gap={6}>
          {QUICK_PROMPTS.map((p) => (
            <Button key={p} size="small" type="dashed" onClick={() => setInstruction(p)}>{p.slice(0, 26)}…</Button>
          ))}
        </Flex>
        {error && <Alert showIcon type="error" message={error} />}
        {result && (
          <Alert
            showIcon
            type={result.valid ? 'success' : 'warning'}
            message={
              <Space size={6} wrap>
                <span>{result.valid ? '生成并通过 AutoHub 校验' : '已生成草稿（仍有校验提示，应用后可手动微调）'}</span>
                <Tag>{result.model}</Tag>
                {result.repaired && <Tag color="blue">已自动自修正</Tag>}
                <Tag>节点数：{result.workflow.nodes?.length ?? 0}</Tag>
              </Space>
            }
            description={
              <Flex vertical gap={4} style={{ marginTop: 4 }}>
                <Typography.Text>{result.summary}</Typography.Text>
                {result.validationError && (
                  <Typography.Text type="danger" style={{ fontSize: 12 }}>校验提示：{result.validationError}</Typography.Text>
                )}
              </Flex>
            }
          />
        )}
      </Flex>
    </Modal>
  );
}
