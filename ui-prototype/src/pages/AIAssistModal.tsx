import { CheckCircleOutlined, DeleteOutlined, RobotOutlined, SendOutlined, StopOutlined, ThunderboltOutlined } from '@ant-design/icons';
import { Alert, App, Button, Drawer, Flex, Input, Popconfirm, Select, Space, Spin, Tag, Tooltip, Typography, theme } from 'antd';
import type { CSSProperties, KeyboardEvent } from 'react';
import { useEffect, useRef, useState } from 'react';
import { api, type Manifest } from '../api';
import './AIAssistModal.css';
import type { AIConfigItem } from './AISettings';
import MarkdownView from './MarkdownView';

type WorkflowPayload = { manifest: Manifest; nodes: any[] };

type AssistResponse = {
  reply: string;
  summary?: string;
  workflow?: WorkflowPayload | null;
  valid: boolean;
  validationError?: string;
  repaired?: boolean;
  model: string;
};

type ChatProposal = {
  summary: string;
  workflow: WorkflowPayload;
  valid: boolean;
  validationError?: string;
  repaired?: boolean;
  applied?: boolean;
};

type ChatMessage = {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  model?: string;
  proposal?: ChatProposal;
  createdAt: number;
};

const MAX_STORED_MESSAGES = 40;

const STAGE_LABEL: Record<string, string> = {
  generating_workflow: '正在生成并校验修改方案…',
  repairing_workflow: '方案校验未通过，正在自动修正…',
};

const STARTER_PROMPTS = [
  '帮我梳理一下当前流程的执行逻辑，有没有容易卡住的地方？',
  '如果运行中途弹出广告或更新弹窗，怎么设计兜底分支比较稳妥？',
  '在当前流程末尾加一个「AI 视觉操作」节点，用来关闭可能弹出的广告或更新提示弹窗',
  '帮我检查当前流程结构，把缺少的等待或返回操作补齐',
];

function storageKey(pluginId: string): string {
  return `autohub:ai-chat:${pluginId}`;
}

function loadMessages(pluginId: string): ChatMessage[] {
  if (!pluginId) return [];
  try {
    const raw = window.localStorage.getItem(storageKey(pluginId));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter(
      (item): item is ChatMessage =>
        item &&
        typeof item === 'object' &&
        (item.role === 'user' || item.role === 'assistant') &&
        typeof item.content === 'string',
    );
  } catch {
    return [];
  }
}

function saveMessages(pluginId: string, messages: ChatMessage[]): void {
  if (!pluginId) return;
  const trimmed = messages.slice(-MAX_STORED_MESSAGES);
  try {
    if (trimmed.length === 0) {
      window.localStorage.removeItem(storageKey(pluginId));
      return;
    }
    window.localStorage.setItem(storageKey(pluginId), JSON.stringify(trimmed));
  } catch {
    try {
      const compact = trimmed.map((msg, idx) =>
        idx < trimmed.length - 3 && msg.proposal ? { ...msg, proposal: undefined } : msg,
      );
      window.localStorage.setItem(storageKey(pluginId), JSON.stringify(compact));
    } catch {
      // Ignore storage failures in restricted environments
    }
  }
}

function makeMessageId(): string {
  return `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

export default function AIAssistModal({
  open,
  pluginId,
  graph,
  locked = false,
  onClose,
  onApply,
}: {
  open: boolean;
  pluginId: string;
  graph: WorkflowPayload;
  locked?: boolean;
  onClose: () => void;
  onApply: (workflow: WorkflowPayload) => void;
}) {
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const [configs, setConfigs] = useState<AIConfigItem[]>([]);
  const [configId, setConfigId] = useState<string | undefined>(undefined);
  const [messages, setMessages] = useState<ChatMessage[]>(() => loadMessages(pluginId));
  const [input, setInput] = useState('');
  const [loading, setLoading] = useState(false);
  const [streamingId, setStreamingId] = useState<string | null>(null);
  const [streamingStage, setStreamingStage] = useState('');
  const [error, setError] = useState('');
  const listRef = useRef<HTMLDivElement | null>(null);
  const loadedPluginRef = useRef<string>(pluginId);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    if (loadedPluginRef.current !== pluginId) {
      abortRef.current?.abort();
      abortRef.current = null;
      loadedPluginRef.current = pluginId;
      setMessages(loadMessages(pluginId));
      setStreamingId(null);
      setStreamingStage('');
      setLoading(false);
      setError('');
    }
  }, [pluginId]);

  useEffect(() => {
    if (!streamingId) {
      saveMessages(pluginId, messages);
    }
  }, [pluginId, messages, streamingId]);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  useEffect(() => {
    if (!open) return;
    api<{ configs: AIConfigItem[] }>('/ai/configs')
      .then((res) => setConfigs(res.configs ?? []))
      .catch(() => setConfigs([]));
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const el = listRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [open, messages, loading, streamingStage]);

  const sendHistory = async (historyMessages: ChatMessage[]) => {
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;

    const assistantId = makeMessageId();
    setLoading(true);
    setStreamingId(assistantId);
    setStreamingStage('');
    setError('');
    setMessages((prev) => [
      ...prev,
      { id: assistantId, role: 'assistant', content: '', createdAt: Date.now() },
    ]);

    let receivedAnyText = false;
    let finished = false;

    const applyFinalResult = (res: AssistResponse) => {
      finished = true;
      const replyText = (res.reply || res.summary || '已收到你的消息。').trim();
      const proposal: ChatProposal | undefined = res.workflow
        ? {
            summary: res.summary || '已生成工作流修改方案',
            workflow: res.workflow,
            valid: res.valid,
            validationError: res.validationError,
            repaired: res.repaired,
            applied: false,
          }
        : undefined;
      setMessages((prev) =>
        prev.map((m) =>
          m.id === assistantId
            ? { ...m, content: replyText, model: res.model, proposal }
            : m,
        ),
      );
    };

    try {
      const historyPayload = historyMessages.slice(-20).map((m) => ({
        role: m.role,
        content: m.proposal?.summary
          ? `${m.content}\n[已提供修改方案：${m.proposal.summary}]`
          : m.content,
      }));
      const response = await fetch(`/api/v1/plugins/${encodeURIComponent(pluginId)}/ai-assist`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'text/event-stream',
        },
        body: JSON.stringify({
          configId: configId ?? '',
          messages: historyPayload,
          graph,
          stream: true,
        }),
        signal: controller.signal,
      });

      if (!response.ok) {
        if (response.status === 401) {
          window.dispatchEvent(new Event('autohub:unauthorized'));
        }
        const body = await response.json().catch(() => undefined) as { error?: string } | undefined;
        throw new Error(body?.error ?? `请求失败（${response.status}）`);
      }

      const contentType = (response.headers.get('Content-Type') ?? '').toLowerCase();
      if (!contentType.includes('text/event-stream') || !response.body) {
        const res = (await response.json()) as AssistResponse;
        applyFinalResult(res);
        return;
      }

      const reader = response.body.getReader();
      const decoder = new TextDecoder('utf-8');
      let buffer = '';

      const handleEventBlock = (block: string) => {
        const lines = block.split('\n');
        let eventName = 'message';
        const dataLines: string[] = [];
        for (const rawLine of lines) {
          const line = rawLine.replace(/\r$/, '');
          if (line.startsWith('event:')) {
            eventName = line.slice(6).trim();
          } else if (line.startsWith('data:')) {
            dataLines.push(line.slice(5).trimStart());
          }
        }
        if (dataLines.length === 0) return;
        const dataStr = dataLines.join('\n');
        let parsed: any;
        try {
          parsed = JSON.parse(dataStr);
        } catch {
          return;
        }
        if (eventName === 'delta' && typeof parsed.text === 'string' && parsed.text) {
          receivedAnyText = true;
          setMessages((prev) =>
            prev.map((m) => (m.id === assistantId ? { ...m, content: m.content + parsed.text } : m)),
          );
        } else if (eventName === 'status' && typeof parsed.stage === 'string') {
          setStreamingStage(parsed.stage);
        } else if (eventName === 'done') {
          applyFinalResult(parsed as AssistResponse);
        } else if (eventName === 'error') {
          throw new Error(parsed.error || 'AI 生成失败');
        }
      };

      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        let sepIndex: number;
        while ((sepIndex = buffer.indexOf('\n\n')) >= 0) {
          const block = buffer.slice(0, sepIndex);
          buffer = buffer.slice(sepIndex + 2);
          if (block.trim()) {
            handleEventBlock(block);
          }
        }
      }
      if (buffer.trim()) {
        handleEventBlock(buffer);
      }
      if (!finished && !receivedAnyText) {
        setMessages((prev) => prev.filter((m) => m.id !== assistantId));
      }
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        if (!receivedAnyText) {
          setMessages((prev) => prev.filter((m) => m.id !== assistantId));
        }
        return;
      }
      if (!receivedAnyText) {
        setMessages((prev) => prev.filter((m) => m.id !== assistantId));
      }
      setError((err as Error).message);
    } finally {
      if (abortRef.current === controller) {
        abortRef.current = null;
      }
      setLoading(false);
      setStreamingId(null);
      setStreamingStage('');
    }
  };

  const handleSend = async (overrideText?: string) => {
    const text = (overrideText ?? input).trim();
    if (!text || loading) return;
    const userMsg: ChatMessage = {
      id: makeMessageId(),
      role: 'user',
      content: text,
      createdAt: Date.now(),
    };
    const nextMessages = [...messages, userMsg];
    setMessages(nextMessages);
    if (overrideText === undefined) {
      setInput('');
    }
    await sendHistory(nextMessages);
  };

  const handleStop = () => {
    abortRef.current?.abort();
  };

  const handleRetry = () => {
    if (loading || messages.length === 0) return;
    void sendHistory(messages);
  };

  const handleClear = () => {
    abortRef.current?.abort();
    setMessages([]);
    setError('');
    saveMessages(pluginId, []);
  };

  const handleApplyProposal = (msgId: string, proposal: ChatProposal) => {
    onApply(proposal.workflow);
    setMessages((prev) =>
      prev.map((m) =>
        m.id === msgId && m.proposal
          ? { ...m, proposal: { ...m.proposal, applied: true } }
          : m,
      ),
    );
    message.success('已应用到画布（可按 Ctrl+Z 撤销，也可继续对话微调）');
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      void handleSend();
    }
  };

  const themeVars = {
    '--ai-chat-user-bg': token.colorPrimary,
    '--ai-chat-user-text': token.colorTextLightSolid,
    '--ai-chat-assistant-bg': token.colorFillAlter,
    '--ai-chat-card-bg': token.colorBgContainer,
    '--ai-chat-code-bg': token.colorFillTertiary,
    '--ai-chat-border': token.colorBorderSecondary,
    '--ai-chat-muted': token.colorTextSecondary,
  } as CSSProperties;

  return (
    <Drawer
      open={open}
      placement="right"
      size={480}
      mask={false}
      onClose={onClose}
      title={
        <Space size={6}>
          <RobotOutlined />
          <span>AI 流程助手</span>
        </Space>
      }
      extra={
        <Space size={6}>
          {configs.length > 0 && (
            <Select
              allowClear
              size="small"
              placeholder="默认模型"
              style={{ width: 150 }}
              value={configId}
              onChange={setConfigId}
              options={configs.map((c) => ({ value: c.id, label: `${c.name} (${c.model})` }))}
            />
          )}
          {messages.length > 0 && (
            <Popconfirm title="清空当前插件的对话记录？" okText="清空" cancelText="取消" onConfirm={handleClear}>
              <Tooltip title="清空对话">
                <Button size="small" type="text" icon={<DeleteOutlined />} disabled={loading} />
              </Tooltip>
            </Popconfirm>
          )}
        </Space>
      }
      styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', overflow: 'hidden' } }}
    >
      <div className="ai-chat-container" style={themeVars}>
        <div className="ai-chat-messages" ref={listRef}>
          {messages.length === 0 ? (
            <div className="ai-chat-empty">
              <Typography.Text type="secondary">
                可以直接提问、分析当前流程逻辑或讨论优化思路；当你明确要求改流程时，我会自动附带可一键应用的修改方案。
              </Typography.Text>
              <div className="ai-chat-starter-list">
                {STARTER_PROMPTS.map((prompt) => (
                  <Button
                    key={prompt}
                    type="dashed"
                    className="ai-chat-starter-btn"
                    onClick={() => void handleSend(prompt)}
                  >
                    {prompt}
                  </Button>
                ))}
              </div>
            </div>
          ) : (
            messages.map((msg) => {
              const isStreaming = msg.id === streamingId;
              return (
                <div
                  key={msg.id}
                  className={`ai-chat-row ${msg.role === 'user' ? 'ai-chat-row-user' : 'ai-chat-row-assistant'}`}
                >
                  <div
                    className={`ai-chat-bubble ${
                      msg.role === 'user' ? 'ai-chat-bubble-user' : 'ai-chat-bubble-assistant'
                    }`}
                  >
                    {msg.role === 'user' ? (
                      <div>{msg.content}</div>
                    ) : msg.content ? (
                      <MarkdownView content={msg.content} />
                    ) : isStreaming ? (
                      <Space size={8}>
                        <Spin size="small" />
                        <Typography.Text type="secondary">AI 正在思考…</Typography.Text>
                      </Space>
                    ) : null}

                    {isStreaming && streamingStage && (
                      <div className="ai-chat-stage">
                        <Spin size="small" />
                        <span>{STAGE_LABEL[streamingStage] ?? '处理中…'}</span>
                      </div>
                    )}

                    {msg.proposal && (
                      <div className="ai-chat-proposal">
                        <Flex align="center" justify="space-between" gap={6} wrap>
                          <Space size={4} wrap>
                            <Tag color={msg.proposal.valid ? 'success' : 'warning'} style={{ marginInlineEnd: 0 }}>
                              {msg.proposal.valid ? '校验通过' : '有校验提示'}
                            </Tag>
                            {msg.proposal.repaired && (
                              <Tag color="blue" style={{ marginInlineEnd: 0 }}>已自修正</Tag>
                            )}
                            <Tag style={{ marginInlineEnd: 0 }}>
                              节点数：{msg.proposal.workflow.nodes?.length ?? 0}
                            </Tag>
                          </Space>
                          <Tooltip title={locked ? '当前草稿已锁定，暂不可应用修改' : undefined}>
                            <Button
                              size="small"
                              type={msg.proposal.applied ? 'default' : 'primary'}
                              icon={msg.proposal.applied ? <CheckCircleOutlined /> : <ThunderboltOutlined />}
                              disabled={locked}
                              onClick={() => handleApplyProposal(msg.id, msg.proposal!)}
                            >
                              {msg.proposal.applied ? '已应用（再次应用）' : '应用到画布'}
                            </Button>
                          </Tooltip>
                        </Flex>
                        <Typography.Text style={{ fontSize: 12.5 }}>{msg.proposal.summary}</Typography.Text>
                        {msg.proposal.validationError && (
                          <Typography.Text type="danger" style={{ fontSize: 12 }}>
                            校验提示：{msg.proposal.validationError}
                          </Typography.Text>
                        )}
                      </div>
                    )}
                  </div>
                  {msg.role === 'assistant' && msg.model && (
                    <div className="ai-chat-meta">
                      <span>{msg.model}</span>
                    </div>
                  )}
                </div>
              );
            })
          )}
          {error && (
            <Alert
              showIcon
              type="error"
              message={error}
              action={
                <Button size="small" onClick={handleRetry} disabled={loading}>
                  重试
                </Button>
              }
            />
          )}
        </div>

        <div className="ai-chat-composer">
          <Input.TextArea
            autoSize={{ minRows: 2, maxRows: 5 }}
            placeholder="和 AI 聊聊当前流程，或直接描述想新增/修改的节点…（Enter 发送，Shift+Enter 换行）"
            value={input}
            disabled={loading}
            onChange={(e) => setInput(e.target.value)}
            onKeyDown={handleKeyDown}
          />
          <div className="ai-chat-composer-footer">
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              当前画布 {graph.nodes?.length ?? 0} 个节点
            </Typography.Text>
            {loading ? (
              <Button size="small" danger icon={<StopOutlined />} onClick={handleStop}>
                停止生成
              </Button>
            ) : (
              <Button
                type="primary"
                size="small"
                icon={<SendOutlined />}
                disabled={!input.trim()}
                onClick={() => void handleSend()}
              >
                发送
              </Button>
            )}
          </div>
        </div>
      </div>
    </Drawer>
  );
}
