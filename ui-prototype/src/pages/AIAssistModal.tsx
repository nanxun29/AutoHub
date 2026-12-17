import {
  BugOutlined,
  CheckCircleOutlined,
  CloseCircleOutlined,
  CompassOutlined,
  DeleteOutlined,
  DownOutlined,
  EditOutlined,
  EyeOutlined,
  FileTextOutlined,
  MobileOutlined,
  RightOutlined,
  RobotOutlined,
  SendOutlined,
  StopOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Drawer,
  Flex,
  Image,
  Input,
  Popconfirm,
  Select,
  Space,
  Spin,
  Switch,
  Tag,
  Tooltip,
  Typography,
  theme,
} from 'antd';
import type { CSSProperties, KeyboardEvent, ReactNode } from 'react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { api, online, type Device, type Manifest } from '../api';
import './AIAssistModal.css';
import type { AIConfigItem } from './AISettings';
import MarkdownView from './MarkdownView';

type WorkflowPayload = { manifest: Manifest; nodes: any[] };

type SlashActionKey = 'explore' | 'edit' | 'inspect' | 'plan' | 'fix';

type SlashActionDef = {
  key: SlashActionKey;
  label: string;
  desc: string;
  icon: ReactNode;
};

const SLASH_ACTIONS: SlashActionDef[] = [
  {
    key: 'explore',
    label: '边探索真机边建节点',
    desc: '操作真机探索页面，每确认一步立刻在画布上落节点并连线',
    icon: <CompassOutlined />,
  },
  {
    key: 'edit',
    label: '增量修改画布节点',
    desc: '直接增删改画布节点与连线，实时同步并校验',
    icon: <EditOutlined />,
  },
  {
    key: 'inspect',
    label: '抓取真机画面分析',
    desc: '只读抓取控件树与 OCR 诊断分析，不操控手机也不改画布',
    icon: <EyeOutlined />,
  },
  {
    key: 'plan',
    label: '先讨论方案再动手',
    desc: '先对齐流程设计与节点拆分思路，本轮不改画布不操作真机',
    icon: <FileTextOutlined />,
  },
  {
    key: 'fix',
    label: '排查并修复流程卡点',
    desc: '检查识别器、超时重试策略与异常分支并直接给出修复',
    icon: <BugOutlined />,
  },
];

type ToolStep = {
  id: string;
  tool: string;
  label: string;
  status: 'running' | 'done';
  ok?: boolean;
  summary?: string;
  imageBase64?: string;
};

type ChatPart =
  | { type: 'text'; text: string }
  | { type: 'tool'; step: ToolStep };

type AssistResponse = {
  reply: string;
  reasoning?: string;
  summary?: string;
  workflow?: WorkflowPayload | null;
  valid: boolean;
  validationError?: string;
  repaired?: boolean;
  model: string;
  toolSteps?: Array<{
    id: string;
    tool: string;
    label: string;
    ok: boolean;
    summary: string;
    imageBase64?: string;
  }>;
};

type ChatProposal = {
  summary: string;
  workflow: WorkflowPayload;
  valid: boolean;
  validationError?: string;
  repaired?: boolean;
  applied?: boolean;
  liveSynced?: boolean;
};

type ChatMessage = {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  action?: SlashActionKey;
  parts?: ChatPart[];
  reasoning?: string;
  model?: string;
  toolSteps?: ToolStep[];
  proposal?: ChatProposal;
  createdAt: number;
};

const MAX_STORED_MESSAGES = 40;

const STAGE_LABEL: Record<string, string> = {
  calling_tool: '正在执行工具…',
  generating_workflow: '正在生成并校验修改方案…',
  repairing_workflow: '方案校验未通过，正在自动修正…',
};

const STARTER_PROMPTS = [
  '帮我梳理一下当前流程的执行逻辑，有没有容易卡住的地方？',
  '/explore 抓取当前真机画面，边探索边帮我把下一步节点建到画布上',
  '/fix 检查当前流程的识别条件、等待时间和异常兜底分支',
  '/plan 我想给这个流程加一个自动处理广告弹窗的分支，先聊聊方案',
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

function stripHeavyFields(messages: ChatMessage[]): ChatMessage[] {
  return messages.slice(-MAX_STORED_MESSAGES).map((m) => ({
    ...m,
    toolSteps: m.toolSteps?.map(({ imageBase64: _img, ...rest }) => rest),
    parts: m.parts?.map((p) =>
      p.type === 'tool'
        ? { type: 'tool', step: (({ imageBase64: _img, ...rest }) => rest)(p.step) }
        : p,
    ),
  }));
}

function saveMessages(pluginId: string, messages: ChatMessage[]): void {
  if (!pluginId) return;
  const trimmed = stripHeavyFields(messages);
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

function appendTextPart(parts: ChatPart[] | undefined, delta: string): ChatPart[] {
  const sanitized = delta.replace(/<\/?response>/g, '');
  if (!sanitized) return parts ?? [];
  const list = parts ? [...parts] : [];
  const last = list[list.length - 1];
  if (last && last.type === 'text') {
    list[list.length - 1] = { type: 'text', text: last.text + sanitized };
    return list;
  }
  const clean = sanitized.replace(/^\s+/, '');
  if (!clean) return list;
  list.push({ type: 'text', text: clean });
  return list;
}

function resolveRenderParts(msg: ChatMessage): ChatPart[] {
  if (msg.parts && msg.parts.length > 0) {
    return msg.parts;
  }
  const fallback: ChatPart[] = [];
  if (msg.toolSteps?.length) {
    for (const step of msg.toolSteps) {
      fallback.push({ type: 'tool', step });
    }
  }
  if (msg.content) {
    fallback.push({ type: 'text', text: msg.content });
  }
  return fallback;
}

function extractLeadingSlashAction(text: string): { action?: SlashActionKey; rest: string } {
  const match = text.match(/^\/(explore|edit|inspect|plan|fix)(?:\s+([\s\S]*))?$/i);
  if (!match) return { rest: text };
  return {
    action: match[1].toLowerCase() as SlashActionKey,
    rest: (match[2] ?? '').trim(),
  };
}

function ReasoningBlock({ text, streaming }: { text: string; streaming: boolean }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div className="ai-chat-reasoning">
      <button
        type="button"
        className="ai-chat-reasoning-toggle"
        onClick={() => setExpanded((prev) => !prev)}
      >
        {expanded ? <DownOutlined style={{ fontSize: 10 }} /> : <RightOutlined style={{ fontSize: 10 }} />}
        {streaming && <Spin size="small" />}
        <span>{streaming ? '正在深度思考…（点击展开）' : `思考过程（${text.length} 字，点击${expanded ? '收起' : '展开'}）`}</span>
      </button>
      {expanded && <div className="ai-chat-reasoning-body">{text}</div>}
    </div>
  );
}

export default function AIAssistModal({
  open,
  pluginId,
  graph,
  devices = [],
  locked = false,
  onClose,
  onApply,
}: {
  open: boolean;
  pluginId: string;
  graph: WorkflowPayload;
  devices?: Device[];
  locked?: boolean;
  onClose: () => void;
  onApply: (workflow: WorkflowPayload, options?: { recordUndo?: boolean }) => void;
}) {
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const [configs, setConfigs] = useState<AIConfigItem[]>([]);
  const [configId, setConfigId] = useState<string | undefined>(undefined);
  const [deviceId, setDeviceId] = useState<string | undefined>(undefined);
  const [allowControl, setAllowControl] = useState(true);
  const [liveSync, setLiveSync] = useState(true);
  const [selectedAction, setSelectedAction] = useState<SlashActionKey | undefined>(undefined);
  const [slashMenuForceOpen, setSlashMenuForceOpen] = useState(false);
  const [slashActiveIdx, setSlashActiveIdx] = useState(0);
  const [messages, setMessages] = useState<ChatMessage[]>(() => loadMessages(pluginId));
  const [input, setInput] = useState('');
  const [loading, setLoading] = useState(false);
  const [streamingId, setStreamingId] = useState<string | null>(null);
  const [streamingStage, setStreamingStage] = useState('');
  const [error, setError] = useState('');
  const listRef = useRef<HTMLDivElement | null>(null);
  const loadedPluginRef = useRef<string>(pluginId);
  const abortRef = useRef<AbortController | null>(null);

  const onlineDevices = useMemo(() => devices.filter((d) => online(d)), [devices]);

  const slashQuery = useMemo(() => {
    const match = input.match(/^\/([a-zA-Z]*)$/);
    return match ? match[1].toLowerCase() : null;
  }, [input]);

  const slashMenuOpen = !loading && (slashMenuForceOpen || slashQuery !== null);

  const filteredActions = useMemo(() => {
    if (!slashQuery) return SLASH_ACTIONS;
    return SLASH_ACTIONS.filter(
      (a) => a.key.startsWith(slashQuery) || a.label.includes(slashQuery),
    );
  }, [slashQuery]);

  useEffect(() => {
    setSlashActiveIdx(0);
  }, [slashQuery, slashMenuOpen]);

  useEffect(() => {
    if (!deviceId && onlineDevices.length === 1) {
      setDeviceId(onlineDevices[0].id);
    } else if (deviceId && !onlineDevices.some((d) => d.id === deviceId)) {
      setDeviceId(undefined);
    }
  }, [onlineDevices, deviceId]);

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

  const sendHistory = async (historyMessages: ChatMessage[], action?: SlashActionKey) => {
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
      { id: assistantId, role: 'assistant', content: '', parts: [], createdAt: Date.now() },
    ]);

    let receivedAnyData = false;
    let finished = false;
    let undoRecordedForTurn = false;
    let syncedLiveThisTurn = false;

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
            applied: syncedLiveThisTurn,
            liveSynced: syncedLiveThisTurn,
          }
        : undefined;
      const finalToolMap = new Map(
        (res.toolSteps ?? []).map((t) => [
          t.id,
          {
            id: t.id,
            tool: t.tool,
            label: t.label,
            status: 'done' as const,
            ok: t.ok,
            summary: t.summary,
            imageBase64: t.imageBase64,
          },
        ]),
      );

      setMessages((prev) =>
        prev.map((m) => {
          if (m.id !== assistantId) return m;
          let nextParts: ChatPart[] = (m.parts ?? [])
            .map((p): ChatPart => {
              if (p.type === 'tool') {
                return { type: 'tool', step: finalToolMap.get(p.step.id) ?? { ...p.step, status: 'done' } };
              }
              return { type: 'text', text: p.text.trim() };
            })
            .filter((p) => p.type === 'tool' || p.text.length > 0);

          if (nextParts.length === 0) {
            for (const step of finalToolMap.values()) {
              nextParts.push({ type: 'tool', step });
            }
            if (replyText) {
              nextParts.push({ type: 'text', text: replyText });
            }
          } else if (!nextParts.some((p) => p.type === 'text') && replyText) {
            nextParts = [...nextParts, { type: 'text', text: replyText }];
          }

          return {
            ...m,
            content: replyText,
            parts: nextParts,
            reasoning: res.reasoning || m.reasoning,
            model: res.model,
            toolSteps: finalToolMap.size > 0 ? Array.from(finalToolMap.values()) : m.toolSteps,
            proposal,
          };
        }),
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
          deviceId: deviceId ?? '',
          allowDeviceControl: Boolean(deviceId && allowControl),
          action: action ?? '',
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
          receivedAnyData = true;
          setStreamingStage('');
          setMessages((prev) =>
            prev.map((m) =>
              m.id === assistantId
                ? { ...m, content: m.content + parsed.text, parts: appendTextPart(m.parts, parsed.text) }
                : m,
            ),
          );
        } else if (eventName === 'reasoning' && typeof parsed.text === 'string' && parsed.text) {
          receivedAnyData = true;
          setMessages((prev) =>
            prev.map((m) =>
              m.id === assistantId ? { ...m, reasoning: (m.reasoning ?? '') + parsed.text } : m,
            ),
          );
        } else if (eventName === 'status' && typeof parsed.stage === 'string') {
          setStreamingStage(parsed.stage);
        } else if (eventName === 'tool_call' && parsed?.id) {
          receivedAnyData = true;
          setStreamingStage('');
          const step: ToolStep = {
            id: parsed.id,
            tool: parsed.tool,
            label: parsed.label || parsed.tool,
            status: 'running',
          };
          setMessages((prev) =>
            prev.map((m) =>
              m.id === assistantId
                ? {
                    ...m,
                    toolSteps: [...(m.toolSteps ?? []), step],
                    parts: [...(m.parts ?? []), { type: 'tool', step }],
                  }
                : m,
            ),
          );
        } else if (eventName === 'tool_result' && parsed?.id) {
          receivedAnyData = true;
          setMessages((prev) =>
            prev.map((m) => {
              if (m.id !== assistantId) return m;
              const patchStep = (s: ToolStep): ToolStep =>
                s.id === parsed.id
                  ? {
                      ...s,
                      status: 'done',
                      ok: Boolean(parsed.ok),
                      summary: parsed.summary,
                      imageBase64: parsed.imageBase64,
                    }
                  : s;
              return {
                ...m,
                toolSteps: (m.toolSteps ?? []).map(patchStep),
                parts: (m.parts ?? []).map((p) => (p.type === 'tool' ? { type: 'tool', step: patchStep(p.step) } : p)),
              };
            }),
          );
        } else if (eventName === 'workflow_update' && parsed?.workflow) {
          receivedAnyData = true;
          const wf = parsed.workflow as WorkflowPayload;
          if (liveSync && !locked) {
            onApply(wf, { recordUndo: !undoRecordedForTurn });
            undoRecordedForTurn = true;
            syncedLiveThisTurn = true;
          }
          const liveProposal: ChatProposal = {
            summary: parsed.summary || '已实时更新画布节点',
            workflow: wf,
            valid: Boolean(parsed.valid),
            validationError: parsed.validationError,
            applied: syncedLiveThisTurn,
            liveSynced: syncedLiveThisTurn,
          };
          setMessages((prev) =>
            prev.map((m) => (m.id === assistantId ? { ...m, proposal: liveProposal } : m)),
          );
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
      if (!finished && !receivedAnyData) {
        setMessages((prev) => prev.filter((m) => m.id !== assistantId));
      }
    } catch (err) {
      if ((err as Error).name === 'AbortError') {
        if (!receivedAnyData) {
          setMessages((prev) => prev.filter((m) => m.id !== assistantId));
        }
        return;
      }
      if (!receivedAnyData) {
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

  const selectSlashAction = (actionKey: SlashActionKey) => {
    setSelectedAction(actionKey);
    setSlashMenuForceOpen(false);
    if (slashQuery !== null) {
      setInput('');
    }
  };

  const handleSend = async (overrideText?: string) => {
    const rawText = (overrideText ?? input).trim();
    if ((!rawText && !selectedAction) || loading) return;

    const extracted = extractLeadingSlashAction(rawText);
    const effectiveAction = selectedAction ?? extracted.action;
    const effectiveText = extracted.action ? (extracted.rest || `/${extracted.action}`) : rawText;

    const userMsg: ChatMessage = {
      id: makeMessageId(),
      role: 'user',
      content: effectiveText,
      action: effectiveAction,
      createdAt: Date.now(),
    };
    const nextMessages = [...messages, userMsg];
    setMessages(nextMessages);
    if (overrideText === undefined) {
      setInput('');
    }
    setSelectedAction(undefined);
    setSlashMenuForceOpen(false);
    await sendHistory(nextMessages, effectiveAction);
  };

  const handleStop = () => {
    abortRef.current?.abort();
  };

  const handleRetry = () => {
    if (loading || messages.length === 0) return;
    const lastUser = [...messages].reverse().find((m) => m.role === 'user');
    void sendHistory(messages, lastUser?.action);
  };

  const handleClear = () => {
    abortRef.current?.abort();
    setMessages([]);
    setError('');
    saveMessages(pluginId, []);
  };

  const handleApplyProposal = (msgId: string, proposal: ChatProposal) => {
    onApply(proposal.workflow, { recordUndo: true });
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
    if (slashMenuOpen && filteredActions.length > 0) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setSlashActiveIdx((prev) => (prev + 1) % filteredActions.length);
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        setSlashActiveIdx((prev) => (prev - 1 + filteredActions.length) % filteredActions.length);
        return;
      }
      if ((e.key === 'Enter' || e.key === 'Tab') && !e.nativeEvent.isComposing) {
        e.preventDefault();
        selectSlashAction(filteredActions[slashActiveIdx].key);
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        setSlashMenuForceOpen(false);
        return;
      }
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      void handleSend();
    }
  };

  const activeActionMeta = selectedAction
    ? SLASH_ACTIONS.find((a) => a.key === selectedAction)
    : undefined;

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
      size={500}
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
        <div className="ai-chat-device-bar">
          <Space size={6}>
            <MobileOutlined />
            <Select
              allowClear
              size="small"
              placeholder={onlineDevices.length > 0 ? '选择联动真机' : '暂无在线真机'}
              disabled={onlineDevices.length === 0 || loading}
              style={{ width: 145 }}
              value={deviceId}
              onChange={setDeviceId}
              options={onlineDevices.map((d) => ({ value: d.id, label: d.name }))}
            />
          </Space>
          <Space size={10}>
            <Tooltip title="开启后，AI 可在对话中自主点击、滑动、打开应用切换页面。">
              <Space size={4}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>操控真机</Typography.Text>
                <Switch
                  size="small"
                  checked={Boolean(deviceId && allowControl)}
                  disabled={!deviceId || loading}
                  onChange={setAllowControl}
                />
              </Space>
            </Tooltip>
            <Tooltip title="开启后，AI 每写入或修改一个节点会实时同步到左侧画布（可按一次 Ctrl+Z 整轮撤销）。">
              <Space size={4}>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>实时同步画布</Typography.Text>
                <Switch
                  size="small"
                  checked={!locked && liveSync}
                  disabled={locked || loading}
                  onChange={setLiveSync}
                />
              </Space>
            </Tooltip>
          </Space>
        </div>

        <div className="ai-chat-messages" ref={listRef}>
          {messages.length === 0 ? (
            <div className="ai-chat-empty">
              <Typography.Text type="secondary">
                可以直接提问讨论，或在输入框敲 <code>/</code> 选择快捷指令（如 <code>/explore</code> 边操作真机边实时建节点）。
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
              const renderParts = msg.role === 'assistant' ? resolveRenderParts(msg) : [];
              const isReasoningOnly = isStreaming && Boolean(msg.reasoning) && renderParts.length === 0;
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
                    {msg.role === 'assistant' && msg.reasoning && (
                      <ReasoningBlock text={msg.reasoning} streaming={isReasoningOnly} />
                    )}

                    {msg.role === 'user' ? (
                      <div>
                        {msg.action && (
                          <Tag color="geekblue" style={{ marginBottom: 4, marginInlineEnd: 6 }}>
                            /{msg.action}
                          </Tag>
                        )}
                        <span>{msg.content}</span>
                      </div>
                    ) : renderParts.length > 0 ? (
                      <div className="ai-chat-segments">
                        {renderParts.map((part, idx) =>
                          part.type === 'text' ? (
                            <MarkdownView key={`${msg.id}-txt-${idx}`} content={part.text} />
                          ) : (
                            <div key={part.step.id} className="ai-chat-tool-item">
                              <Space size={6}>
                                {part.step.status === 'running' ? (
                                  <Spin size="small" />
                                ) : part.step.ok ? (
                                  <CheckCircleOutlined style={{ color: token.colorSuccess }} />
                                ) : (
                                  <CloseCircleOutlined style={{ color: token.colorError }} />
                                )}
                                <span>{part.step.label}</span>
                              </Space>
                              {part.step.summary && (
                                <div className="ai-chat-tool-summary">{part.step.summary}</div>
                              )}
                              {part.step.imageBase64 && (
                                <div className="ai-chat-tool-thumb">
                                  <Image
                                    src={`data:image/jpeg;base64,${part.step.imageBase64}`}
                                    width={108}
                                    alt="真机画面"
                                  />
                                </div>
                              )}
                            </div>
                          ),
                        )}
                      </div>
                    ) : isStreaming && !msg.reasoning ? (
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
                            {msg.proposal.liveSynced && (
                              <Tag color="cyan" style={{ marginInlineEnd: 0 }}>已实时同步</Tag>
                            )}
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
                              {msg.proposal.applied ? '再次应用' : '应用到画布'}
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
          {slashMenuOpen && filteredActions.length > 0 && (
            <div className="ai-slash-menu" role="listbox" aria-label="快捷指令">
              {filteredActions.map((act, idx) => (
                <button
                  key={act.key}
                  type="button"
                  role="option"
                  aria-selected={idx === slashActiveIdx}
                  className={`ai-slash-item ${idx === slashActiveIdx ? 'ai-slash-item-active' : ''}`}
                  onMouseEnter={() => setSlashActiveIdx(idx)}
                  onMouseDown={(e) => {
                    e.preventDefault();
                    selectSlashAction(act.key);
                  }}
                >
                  {act.icon}
                  <span className="ai-slash-name">/{act.key}</span>
                  <span className="ai-slash-desc">{act.desc}</span>
                </button>
              ))}
            </div>
          )}

          {activeActionMeta && (
            <div>
              <Tag
                color="processing"
                closable
                onClose={() => setSelectedAction(undefined)}
                icon={activeActionMeta.icon}
              >
                /{activeActionMeta.key} · {activeActionMeta.label}
              </Tag>
            </div>
          )}

          <Input.TextArea
            autoSize={{ minRows: 2, maxRows: 5 }}
            placeholder="输入问题，或敲 / 选择指令（如 /explore 边探索真机边建节点）…"
            value={input}
            disabled={loading}
            onChange={(e) => {
              setInput(e.target.value);
              if (!e.target.value.startsWith('/')) {
                setSlashMenuForceOpen(false);
              }
            }}
            onKeyDown={handleKeyDown}
          />
          <div className="ai-chat-composer-footer">
            <Space size={6}>
              <Tooltip title="选择快捷指令（也可直接输入 /）">
                <Button
                  size="small"
                  type={slashMenuOpen ? 'primary' : 'default'}
                  disabled={loading}
                  onClick={() => setSlashMenuForceOpen((prev) => !prev)}
                >
                  /
                </Button>
              </Tooltip>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                画布 {graph.nodes?.length ?? 0} 节点
                {deviceId ? ' · 已联动真机' : ''}
              </Typography.Text>
            </Space>
            {loading ? (
              <Button size="small" danger icon={<StopOutlined />} onClick={handleStop}>
                停止生成
              </Button>
            ) : (
              <Button
                type="primary"
                size="small"
                icon={<SendOutlined />}
                disabled={!input.trim() && !selectedAction}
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
