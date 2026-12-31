import { jobLabel, useAgentJobs } from './AgentJobs';
import { HistoryOutlined } from '@ant-design/icons';
import {
  BlockOutlined,
  BorderLeftOutlined,
  BorderRightOutlined,
  CheckOutlined, EllipsisOutlined, MessageOutlined, PlusOutlined, SearchOutlined, PushpinOutlined, PushpinFilled,
  AppstoreOutlined,
  ArrowDownOutlined, ArrowUpOutlined,
  BugOutlined,
  CheckCircleFilled,
  CheckCircleOutlined,
  ClockCircleOutlined,
  CloseCircleOutlined,
  CloseOutlined,
  CompassOutlined,
  CompressOutlined,
  CopyOutlined,
  DatabaseOutlined,
  DeleteOutlined,
  DownOutlined,
  EditOutlined,
  EyeOutlined,
  FileTextOutlined,
  LoadingOutlined,
  MobileOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  RightOutlined,
  RobotOutlined,
  RollbackOutlined,
  SendOutlined,
  ThunderboltOutlined,
} from '@ant-design/icons';
import {
  Alert,
  App,
  Button,
  Drawer,
  Dropdown,
  Flex,
  Image,
  Input,
  Popconfirm, Popover, Segmented,
  Select,
  Space,
  Spin,
  Switch,
  Tag,
  Tooltip,
  Typography,
  theme,
  Progress, type MenuProps,
} from 'antd';
import type { ClipboardEvent, CSSProperties, KeyboardEvent, MouseEvent as ReactMouseEvent, ReactNode, TouchEvent, WheelEvent } from 'react';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import AgentContext, { type Usage } from './AgentContext';
import { applies, persistSummary, restoreSummary, type StoredSummary, type Compact } from './chatSummary';
import { api, json, online, type Device, type Manifest } from '../api';
import { useResponsiveAIDrawer } from './console/useSoftKeyboard';
import './AIAssistModal.css';
import { presentTurn, toolSummary, type ChatPart, type ToolStep } from './assistantTurn';
import {readAssistantStream} from './assistantStream';
import { buildGroupedModelOptions, type AIConfigItem } from './AISettings';
import MarkdownView from './MarkdownView';

import type { WorkflowDefaults } from './WorkflowAuxPanels';
type WorkflowPayload = { defaults?: WorkflowDefaults; taskDefaults?: Record<string, WorkflowDefaults>; manifest: Manifest; nodes: any[]; subflows?: any[]; agentFiles?: Record<string, string> };

type SlashActionKey = 'context' | 'compact' | 'explore' | 'edit' | 'inspect' | 'plan' | 'fix';

type SlashActionDef = {
  key: SlashActionKey;
  label: string;
  desc: string;
  icon: ReactNode;
};

const SLASH_ACTIONS: SlashActionDef[] = [
  {key:'context',label:'上下文与项目记忆',desc:'查看用量和管理当前插件的记忆',icon:<DatabaseOutlined />},
  {key:'compact',label:'压缩对话',desc:'保留最近消息和重要约束',icon:<CompressOutlined />},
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

type ChatQuestionOption = {
  label: string;
  description?: string;
};

type ChatQuestion = {
  id: string;
  question: string;
  options?: ChatQuestionOption[];
  multiSelect?: boolean;
  allowCustom?: boolean;
  answered?: string;
};

type AssistResponse = {
  turnMs?: number;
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
  question?: ChatQuestion | null;
};

function nodeChanges(before:WorkflowPayload,after:WorkflowPayload){
  const index=(g:WorkflowPayload)=>{
    const map=new Map<string,any>();
    for(const scope of [{id:'',nodes:g.nodes},...(g.subflows??[])]){
      for(const n of scope.nodes??[])if(n?.id)map.set(JSON.stringify([scope.id,n.id]),n);
    }
    return map;
  };
  const old=index(before),next=index(after);
  const added:string[]=[],removed:string[]=[],changed:string[]=[];
  for(const [id,n] of next){
    if(!old.has(id))added.push(n.label||n.id);
    else if(JSON.stringify(old.get(id))!==JSON.stringify(n))changed.push(n.label||n.id);
  }
  for(const [id,n] of old)if(!next.has(id))removed.push(n.label||n.id);
  return [added,changed,removed].map((list,i)=>list.length?['新增','修改','删除'][i]+' '+list.length+' 个节点 · '+list.slice(0,5).join('、')+(list.length>5?'…':''):'').filter(Boolean);
}

type ChatProposal = {
  changes?:string[];
  summary: string;
  workflow: WorkflowPayload;
  valid: boolean;
  validationError?: string;
  repaired?: boolean;
  applied?: boolean;
  liveSynced?: boolean;
};

type ChatMessage = {
  turnMs?: number;
  attachmentId?: string;
  reasoningMs?: number;
  id: string;
  role: 'user' | 'assistant';
  content: string;
  action?: SlashActionKey;
  imageBase64?: string;
  parts?: ChatPart[];
  reasoning?: string;
  model?: string;
  toolSteps?: ToolStep[];
  proposal?: ChatProposal;
  question?: ChatQuestion;
  createdAt: number;
};

function compressImageFileToDataURL(file: File, maxEdge = 1600): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error('读取图片失败'));
    reader.onload = () => {
      const dataUrl = typeof reader.result === 'string' ? reader.result : '';
      if (!dataUrl) {
        reject(new Error('图片内容为空'));
        return;
      }
      const img = new window.Image();
      img.onerror = () => reject(new Error('无法解析该图片格式'));
      img.onload = () => {
        const scale = Math.min(1, maxEdge / Math.max(img.width || 1, img.height || 1));
        const w = Math.max(1, Math.round(img.width * scale));
        const h = Math.max(1, Math.round(img.height * scale));
        const canvas = document.createElement('canvas');
        canvas.width = w;
        canvas.height = h;
        const ctx = canvas.getContext('2d');
        if (!ctx) {
          resolve(dataUrl);
          return;
        }
        ctx.drawImage(img, 0, 0, w, h);
        resolve(canvas.toDataURL('image/jpeg', 0.85));
      };
      img.src = dataUrl;
    };
    reader.readAsDataURL(file);
  });
}

function imageDataSrc(raw: string): string {
  if (raw.startsWith('data:image/')) return raw;
  const mime = raw.startsWith('iVBORw0KGgo') ? 'image/png' : 'image/jpeg';
  return `data:${mime};base64,${raw}`;
}

const MAX_STORED_MESSAGES = 40;

const STAGE_LABEL: Record<string, string> = {
  calling_tool: '正在执行工具…',
  generating_workflow: '正在生成并校验修改方案…',
  repairing_workflow: '方案校验未通过，正在自动修正…',
};

const STARTER_PROMPTS = [
  {label:'梳理流程',text:'梳理当前流程，指出可能卡住的步骤和原因。'},
  {label:'检查分支',text:'/fix 检查识别条件、等待时间和异常处理分支。'},
  {label:'规划下一步',text:'/plan 根据当前画布，给出下一步的实现方案。'},
  {label:'从真机建节点',text:'/explore 查看当前真机画面，帮我建立下一步节点。'},
];

type PermissionMode = 'edit' | 'readonly';

const UNSAVED_SESSION_KEY = 'autohub:ai-chat:__unsaved__';
const PERMISSION_MODE_KEY = 'autohub:ai-permission-mode';

function loadPermissionMode(): PermissionMode {
  try {
    return window.localStorage.getItem(PERMISSION_MODE_KEY) === 'readonly' ? 'readonly' : 'edit';
  } catch {
    return 'edit';
  }
}

function savePermissionMode(mode: PermissionMode): void {
  try {
    window.localStorage.setItem(PERMISSION_MODE_KEY, mode);
  } catch {
    // Ignore storage failures
  }
}

function storageKey(pluginId: string, saved: boolean): string {
  if (!saved || !pluginId.trim()) return UNSAVED_SESSION_KEY;
  return `autohub:ai-chat:${pluginId.trim()}`;
}

function loadMessages(pluginId: string, saved: boolean): ChatMessage[] {
  try {
    const raw = window.localStorage.getItem(storageKey(pluginId, saved));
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
  return messages.slice(-MAX_STORED_MESSAGES).map(({ imageBase64: _uImg, ...m }) => ({
    ...m,
    toolSteps: m.toolSteps?.map(({ imageBase64: _img, ...rest }) => rest),
    parts: m.parts?.map((p) =>
      p.type === 'tool'
        ? { type: 'tool', step: (({ imageBase64: _img, ...rest }) => rest)(p.step) }
        : p,
    ),
  }));
}

function saveMessages(pluginId: string, saved: boolean, messages: ChatMessage[]): void {
  const key = storageKey(pluginId, saved);
  const trimmed = stripHeavyFields(messages);
  try {
    if (trimmed.length === 0) {
      window.localStorage.removeItem(key);
      return;
    }
    window.localStorage.setItem(key, JSON.stringify(trimmed));
  } catch {
    try {
      const compact = trimmed.map((msg, idx) =>
        idx < trimmed.length - 3 && msg.proposal ? { ...msg, proposal: undefined } : msg,
      );
      window.localStorage.setItem(key, JSON.stringify(compact));
    } catch {
      // Ignore storage failures in restricted environments
    }
  }
}

function makeMessageId(): string {
  return `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`;
}

type ChatSessionMeta = {
  id: string;
  title: string;
  messageCount: number;
  revision: number;
  running?: boolean;
  createdAt: string;
  updatedAt: string;
};

type LocalSessionRecord = ChatSessionMeta & {
  messages: ChatMessage[];
};

const DEFAULT_SESSION_TITLE = '新对话';

function deriveSessionTitle(messages: ChatMessage[]): string {
  for (const m of messages) {
    if (m.role !== 'user') continue;
    let text = (m.content || '').trim();
    const refIdx = text.indexOf('\n\n引用节点（');
    if (refIdx >= 0) text = text.slice(0, refIdx).trim();
    const nlIdx = text.search(/[\r\n]/);
    if (nlIdx >= 0) text = text.slice(0, nlIdx).trim();
    text = text.replace(/\s+/g, ' ').trim();
    if (text) {
      const chars = Array.from(text);
      return chars.length > 24 ? chars.slice(0, 24).join('') : text;
    }
  }
  return DEFAULT_SESSION_TITLE;
}

function formatSessionTime(iso?: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const diffMs = Date.now() - d.getTime();
  if (diffMs >= 0 && diffMs < 60_000) return '刚刚';
  if (diffMs >= 0 && diffMs < 3600_000) return `${Math.floor(diffMs / 60_000)} 分钟前`;
  const now = new Date();
  const sameDay =
    d.getFullYear() === now.getFullYear() &&
    d.getMonth() === now.getMonth() &&
    d.getDate() === now.getDate();
  if (sameDay) {
    return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' });
  }
  return d.toLocaleString('zh-CN', { month: 'numeric', day: 'numeric', hour: '2-digit', minute: '2-digit' });
}

function activeSessionStorageKey(scopeKey: string): string {
  return `autohub:ai-active-session:${scopeKey}`;
}

function localThreadsStorageKey(scopeKey: string): string {
  return `autohub:ai-threads:${scopeKey}`;
}

function readActiveSessionId(scopeKey: string): string {
  try {
    return window.localStorage.getItem(activeSessionStorageKey(scopeKey)) || '';
  } catch {
    return '';
  }
}

function writeActiveSessionId(scopeKey: string, sessionId: string): void {
  try {
    if (!sessionId) window.localStorage.removeItem(activeSessionStorageKey(scopeKey));
    else window.localStorage.setItem(activeSessionStorageKey(scopeKey), sessionId);
  } catch {
    // Ignore storage failures
  }
}

function loadLocalSessions(scopeKey: string): LocalSessionRecord[] {
  try {
    const raw = window.localStorage.getItem(localThreadsStorageKey(scopeKey));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((item): item is LocalSessionRecord => Boolean(item && typeof item.id === 'string'));
  } catch {
    return [];
  }
}

function saveLocalSessions(scopeKey: string, list: LocalSessionRecord[]): void {
  try {
    const trimmed = list.slice(0, 50).map((s) => ({
      ...s,
      messages: stripHeavyFields(s.messages),
      messageCount: s.messages.length,
    }));
    window.localStorage.setItem(localThreadsStorageKey(scopeKey), JSON.stringify(trimmed));
  } catch {
    // Ignore storage failures
  }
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

function elapsed(ms?: number) {
  if (ms == null) return '';
  if (ms < 100) return '< 0.1 秒';
  if (ms >= 60_000) {
    const totalSec = Math.floor(ms / 1000);
    return `${Math.floor(totalSec / 60)} 分 ${totalSec % 60} 秒`;
  }
  return (ms / 1000).toFixed(1) + ' 秒';
}

function ToolGroup({ steps, streaming }: { steps: ToolStep[]; streaming: boolean }) {
  const { token } = theme.useToken();
  const running = streaming && steps.find(step => step.status === 'running');
  const failed = steps.filter(step => step.status === 'done' && step.ok === false).length;
  const stopped = !streaming && steps.some(step => step.status === 'running');
  const [expanded, setExpanded] = useState<boolean>();
  const open = expanded ?? Boolean(running);
  const [limit, setLimit] = useState(12);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!running) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), 200);
    return () => window.clearInterval(timer);
  }, [Boolean(running)]);
  const hidden = Math.max(0, steps.length - limit);
  const stepDuration = (s: ToolStep) =>
    s.durationMs != null
      ? s.durationMs
      : s.status === 'running' && streaming && s.startedAt != null
        ? Math.max(0, now - s.startedAt)
        : undefined;
  const durations = steps.map(stepDuration);
  const total = durations.every(d => d != null)
    ? durations.reduce((sum, d) => sum + d!, 0) : undefined;
  const single = steps.length === 1 ? steps[0] : undefined;
  const renderStepDetail = (step: ToolStep, indented: boolean) => (
    <>
      {step.summary && (
        <div className={indented ? 'ai-chat-tool-summary ai-chat-tool-summary-indented' : 'ai-chat-tool-summary'}>
          {step.summary}
        </div>
      )}
      {step.imageBase64 && (
        <div className={indented ? 'ai-chat-tool-thumb ai-chat-tool-summary-indented' : 'ai-chat-tool-thumb'}>
          <Image loading="lazy" src={imageDataSrc(step.imageBase64)} width={84} alt="真机画面" />
        </div>
      )}
    </>
  );
  const toggleLabel = running ? running.label + '…' : toolSummary(steps);
  return (
    <div className="ai-tool-group">
      <button className="ai-tool-toggle" type="button" aria-expanded={open} onClick={() => setExpanded(!open)}>
        {open ? <DownOutlined /> : <RightOutlined />}
        {running ? <Spin size="small" /> : failed || stopped
          ? <CloseCircleOutlined style={{ color: token.colorError }} />
          : null}
        <span className="ai-tool-toggle-label" title={toggleLabel}>{toggleLabel}</span>
        {stopped && <span className="ai-tool-stopped">已停止</span>}
        {open && <span className="ai-tool-time">{elapsed(total)}</span>}
      </button>
      {open && (
        <div className="ai-chat-tools">
          {single ? (
            single.summary || single.imageBase64 ? (
              renderStepDetail(single, false)
            ) : (
              <div className="ai-chat-tool-summary">无附加输出</div>
            )
          ) : (
            <>
              {(hidden > 0 || limit > 12) && (
                <div className="ai-tool-pager">
                  {hidden > 0 && <Button type="link" size="small" onClick={() => setLimit(n => n + 12)}>查看较早调用（剩余 {hidden}）</Button>}
                  {limit > 12 && steps.length > 12 && <Button size="small" type="text" onClick={() => setLimit(12)}>只看最近 12 条</Button>}
                </div>
              )}
              {steps.slice(hidden).map(step => (
                <div key={step.id} className="ai-chat-tool-item">
                  <div className="ai-tool-title">
                    {step.status === 'running' && streaming ? <Spin size="small" /> : step.ok
                      ? <CheckCircleOutlined style={{ color: token.colorSuccess }} />
                      : <CloseCircleOutlined style={{ color: token.colorError }} />}
                    <span className="ai-tool-title-label">{step.label}</span>
                    <span className="ai-tool-time">{elapsed(stepDuration(step))}</span>
                  </div>
                  {renderStepDetail(step, true)}
                </div>
              ))}
            </>
          )}
        </div>
      )}
    </div>
  );
}

const TurnContent = memo(function TurnContent({ msg, streaming }: { msg: ChatMessage; streaming: boolean }) {
  const [expanded, setExpanded] = useState(false);
  const { process, reply, calls, failed } = presentTurn(msg, resolveRenderParts(msg), streaming);
  const duration = msg.turnMs != null ? '已工作 ' + elapsed(msg.turnMs) : '执行过程';
  const reasoningOnly = streaming && !process.length;
  return <div className="ai-chat-segments">
    {reply && <button type="button" className="ai-turn-toggle" aria-expanded={expanded}
      onClick={() => setExpanded(value => !value)}>
      {expanded ? <DownOutlined /> : <RightOutlined />}
      {duration}{calls > 0 && ` · ${calls} 次工具调用`}
      {failed > 0 && <Typography.Text type="danger"> · {failed} 次失败</Typography.Text>}
    </button>}
    {(!reply || expanded) && <>
      {msg.reasoning && <ReasoningBlock text={msg.reasoning} streaming={reasoningOnly} duration={msg.reasoningMs} />}
      {process.map((section, index) => section.type === 'tools'
        ? <ToolGroup key={section.steps[0].id} steps={section.steps} streaming={streaming} />
        : <div key={index} className="ai-reply"><MarkdownView content={section.text} /></div>)}
    </>}
    {reply && <div className="ai-reply"><MarkdownView content={reply} /></div>}
  </div>;
});

function ReasoningBlock({ text, streaming, duration }: { text: string; streaming: boolean; duration?: number }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <div className="ai-chat-reasoning">
      <button
        type="button"
        className="ai-chat-reasoning-toggle" aria-expanded={expanded}
        onClick={() => setExpanded((prev) => !prev)}
      >
        {expanded ? <DownOutlined style={{ fontSize: 10 }} /> : <RightOutlined style={{ fontSize: 10 }} />}
        {streaming && <Spin size="small" />}
        <span>{streaming ? '正在深度思考…（点击展开）' : `思考过程 · ${elapsed(duration) || text.length + " 字"}`}</span>
      </button>
      {expanded && <div className="ai-chat-reasoning-body">{text}</div>}
    </div>
  );
}

function QuestionCard({
  question,
  disabled,
  onSubmit,
}: {
  question: ChatQuestion;
  disabled: boolean;
  onSubmit: (answer: string) => void;
}) {
  const [selected, setSelected] = useState<string[]>([]);
  const [custom, setCustom] = useState('');

  if (question.answered) {
    return (
      <div className="ai-chat-question">
        <div className="ai-chat-question-title">
          <CheckCircleOutlined style={{ color: '#52c41a' }} />
          <span>{question.question}</span>
        </div>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          已回复：{question.answered}
        </Typography.Text>
      </div>
    );
  }

  const options = question.options ?? [];
  const allowCustom = question.allowCustom !== false || options.length === 0;

  const toggleOption = (label: string) => {
    if (disabled) return;
    if (!question.multiSelect) {
      onSubmit(label);
      return;
    }
    setSelected((prev) => (prev.includes(label) ? prev.filter((item) => item !== label) : [...prev, label]));
  };

  const submitCombined = () => {
    const parts = [...selected];
    if (custom.trim()) parts.push(custom.trim());
    const answer = parts.join('；');
    if (!answer) return;
    onSubmit(answer);
  };

  return (
    <div className="ai-chat-question">
      <div className="ai-chat-question-title">
        <QuestionCircleOutlined />
        <span>{question.question}</span>
      </div>
      {options.length > 0 && (
        <div className="ai-chat-question-options">
          {options.map((opt) => {
            const isSelected = selected.includes(opt.label);
            return (
              <button
                key={opt.label}
                type="button"
                disabled={disabled}
                className={`ai-chat-question-option ${isSelected ? 'ai-chat-question-option-selected' : ''}`}
                onClick={() => toggleOption(opt.label)}
              >
                <span>{opt.label}</span>
                {opt.description && <span className="ai-chat-question-desc">{opt.description}</span>}
              </button>
            );
          })}
        </div>
      )}
      {allowCustom && (
        <Flex gap={6}>
          <Input
            size="small"
            placeholder={options.length > 0 ? '或输入自定义回复…' : '输入回复内容…'}
            value={custom}
            disabled={disabled}
            onChange={(e) => setCustom(e.target.value)}
            onPressEnter={() => {
              if (!disabled) submitCombined();
            }}
          />
          <Button
            size="small"
            type="primary"
            disabled={disabled || (!custom.trim() && selected.length === 0)}
            onClick={submitCombined}
          >
            提交
          </Button>
        </Flex>
      )}
      {!allowCustom && question.multiSelect && (
        <Flex justify="flex-end">
          <Button
            size="small"
            type="primary"
            disabled={disabled || selected.length === 0}
            onClick={submitCombined}
          >
            确认所选（{selected.length}）
          </Button>
        </Flex>
      )}
    </div>
  );
}

type TaskSnapshot = {
  Completed?: number[];
  Status: string;
  Tokens: number; Window: number; Estimated: boolean; Retries: number;
  DeviceID: string; Summary: string; AttachmentID: string; Inbox?: string[];
  Goal: string; Stage: string; Tasks?: string[]; Reply: string; Error: string;
  EditTargets?:{id:string;scope:string}[];LockedReadOnly?:boolean;
  Sequence: number; Workflow?: WorkflowPayload; Revision: number; Valid: boolean;
  Question?: ChatQuestion;
  Steps?: { CallID?:string; CallSequence?:number; ResultSequence?:number; ContextVersion?:number; DraftRevision?:number; HasImage?:boolean; Label: string; Summary: string; OK: boolean; Pending: boolean; Unknown: boolean; Elapsed: number }[];
};

const taskLabels: Record<string, string> = {
  queued: '等待执行', running: '执行中', waiting_user: '等待输入', paused: '已暂停',
  pausing: '暂停中', canceling: '停止中', canceled: '已取消', interrupted: '异常中断',
  completed: '已完成', failed: '执行失败',
};
const taskActive = (status?: string) => ['running', 'queued', 'pausing', 'canceling'].includes(status ?? '');

async function originalPng(file: File) {
  if (file.type !== 'image/png') return '';
  if (file.size > 16 * 1024 * 1024) throw new Error('PNG 原图不能超过 16 MiB');
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onerror = () => reject(new Error('读取 PNG 失败'));
    reader.onload = () => resolve(String(reader.result).split(',')[1]);
    reader.readAsDataURL(file);
  });
}

type PanelDisplayMode = 'right' | 'left' | 'float';
const PANEL_MODE_KEY = 'autohub:ai-panel-mode';
const PANEL_WIDTH_KEY = 'autohub:ai-panel-width';
const FLOAT_RECT_KEY = 'autohub:ai-float-rect';
const ALLOW_SHELL_KEY = 'autohub:ai-allow-shell';
const ALLOW_SANDBOX_KEY = 'autohub:ai-allow-sandbox';

function loadPanelMode(): PanelDisplayMode {
  try {
    const v = window.localStorage.getItem(PANEL_MODE_KEY);
    if (v === 'left' || v === 'right' || v === 'float') return v;
  } catch { /* ignore */ }
  return 'right';
}

function loadPanelWidth(): number {
  try {
    const n = Number(window.localStorage.getItem(PANEL_WIDTH_KEY));
    if (Number.isFinite(n) && n >= 340 && n <= 1200) return n;
  } catch { /* ignore */ }
  return 500;
}

function loadFloatRect(): { x: number; y: number; width: number; height: number } {
  try {
    const raw = window.localStorage.getItem(FLOAT_RECT_KEY);
    if (raw) {
      const p = JSON.parse(raw);
      if (Number.isFinite(p?.x) && Number.isFinite(p?.y) && Number.isFinite(p?.width) && Number.isFinite(p?.height)) {
        return {
          x: Math.max(12, Math.min(p.x, Math.max(12, window.innerWidth - 360))),
          y: Math.max(12, Math.min(p.y, Math.max(12, window.innerHeight - 240))),
          width: Math.max(360, Math.min(p.width, Math.max(360, window.innerWidth - 24))),
          height: Math.max(380, Math.min(p.height, Math.max(380, window.innerHeight - 24))),
        };
      }
    }
  } catch { /* ignore */ }
  const w = Math.min(520, Math.max(360, (typeof window !== 'undefined' ? window.innerWidth : 1280) - 48));
  const h = Math.min(680, Math.max(420, (typeof window !== 'undefined' ? window.innerHeight : 800) - 80));
  const x = Math.max(16, (typeof window !== 'undefined' ? window.innerWidth : 1280) - w - 24);
  const y = Math.max(16, Math.round(((typeof window !== 'undefined' ? window.innerHeight : 800) - h) / 2));
  return { x, y, width: w, height: h };
}

function loadAllowShell(): boolean {
  try {
    return window.localStorage.getItem(ALLOW_SHELL_KEY) === '1';
  } catch {
    return false;
  }
}

function loadAllowSandbox(): boolean {
  try {
    return window.localStorage.getItem(ALLOW_SANDBOX_KEY) === '1';
  } catch {
    return false;
  }
}

export default function AIAssistModal({
  revision, onResources, onSynced,
  open, docked, onDock, onBackground,
  pluginId,
  plugins = [],
  saved = true,
  graph,
  selectedRefs=[],selectedNodeId,
  devices = [],
  locked = false,
  onClose,
  onApply,
  onDisplayLayoutChange,
  autoStartPrompt,
  onAutoStartConsumed,
}: {
  open: boolean;
  docked: boolean;
  onDock?: () => void;
  onBackground: (notice:string)=>void;
  pluginId: string;
  plugins?: Array<{ id: string; name: string }>;
  saved?: boolean;
  revision: number;
  onSynced?: (view: import('./WorkflowEditor').Draft) => void;
  onResources: (revision: number, images: { name: string; width: number; height: number }[]) => void;
  graph: WorkflowPayload;
  selectedRefs?:Array<{id:string;label:string;scope:string|null}>;
  selectedNodeId?: string;
  devices?: Device[];
  locked?: boolean;
  onClose: () => void;
  onApply: (workflow: WorkflowPayload, options?: { recordUndo?: boolean }) => void;
  onDisplayLayoutChange?: (layout: { mode: PanelDisplayMode; width: number }) => void;
  autoStartPrompt?: { key: string; text: string } | null;
  onAutoStartConsumed?: () => void;
}) {
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const [displayMode, setDisplayMode] = useState<PanelDisplayMode>(() => loadPanelMode());
  const [panelWidth, setPanelWidth] = useState<number>(() => loadPanelWidth());
  const [floatRect, setFloatRect] = useState(() => loadFloatRect());
  useEffect(() => {
    const clampOnResize = () => {
      const vw = window.innerWidth;
      const vh = window.innerHeight;
      setFloatRect((prev) => {
        const width = Math.max(360, Math.min(prev.width, Math.max(360, vw - 24)));
        const height = Math.max(380, Math.min(prev.height, Math.max(380, vh - 24)));
        const x = Math.max(12, Math.min(prev.x, Math.max(12, vw - width - 12)));
        const y = Math.max(12, Math.min(prev.y, Math.max(12, vh - height - 12)));
        return x === prev.x && y === prev.y && width === prev.width && height === prev.height
          ? prev
          : { x, y, width, height };
      });
      setPanelWidth((prev) => {
        const maxW = Math.max(340, Math.round(vw * 0.85));
        return prev > maxW ? maxW : prev;
      });
    };
    clampOnResize();
    window.addEventListener('resize', clampOnResize);
    return () => window.removeEventListener('resize', clampOnResize);
  }, []);
  useEffect(() => {
    onDisplayLayoutChange?.({ mode: displayMode, width: panelWidth });
  }, [displayMode, panelWidth, onDisplayLayoutChange]);
  const updateDisplayMode = (mode: PanelDisplayMode) => {
    setDisplayMode(mode);
    try { window.localStorage.setItem(PANEL_MODE_KEY, mode); } catch { /* ignore */ }
  };
  const [configs, setConfigs] = useState<AIConfigItem[]>([]);
  const [configId, setConfigId] = useState<string | undefined>(undefined);
  const [deviceIds, setDeviceIds] = useState<string[]>([]);
  const hasDevice = deviceIds.length > 0;
  const [allowControl, setAllowControl] = useState(true);
  const [allowShell, setAllowShell] = useState<boolean>(() => loadAllowShell());
  const [allowSandbox, setAllowSandbox] = useState<boolean>(() => loadAllowSandbox());
  const [selectedPlugins, setSelectedPlugins] = useState<string[]>(() => (saved && pluginId.trim() ? [pluginId.trim()] : []));
  useEffect(() => {
    setSelectedPlugins(saved && pluginId.trim() ? [pluginId.trim()] : []);
  }, [pluginId, saved]);
  const [editTargets,setEditTargets]=useState<typeof selectedRefs>([]);
  const graphNow=useRef(graph);
  graphNow.current=graph;
  function scopedProposal(next:WorkflowPayload):WorkflowPayload{
    if(!editTargets.length)return next;
    const current=graphNow.current;
    function merge(scope:string|null,existing:any[],updated:any[]=[]){
      const byId=new Map(updated.map(n=>[n.id,n]));
      return existing.map(n=>editTargets.some(t=>t.scope===scope&&t.id===n.id)?byId.get(n.id)??n:n);
    }
    return {...current,nodes:merge(null,current.nodes,next.nodes),subflows:current.subflows?.map(sf=>({
      ...sf,nodes:merge(sf.id,sf.nodes,next.subflows?.find(x=>x.id===sf.id)?.nodes)
    }))};
  }
  const [liveSync, setLiveSync] = useState(true);
  const liveSyncRef = useRef(liveSync);
  liveSyncRef.current = liveSync;
  const onSyncedRef = useRef(onSynced);
  onSyncedRef.current = onSynced;
  const onApplyRef = useRef(onApply);
  onApplyRef.current = onApply;
  const switchGenRef = useRef(0);
  const [permissionMode, setPermissionMode] = useState<PermissionMode>(() => loadPermissionMode());
  const [selectedAction, setSelectedAction] = useState<SlashActionKey | undefined>(undefined);
  const [commandsOpen, setCommandsOpen] = useState(false);
  const [slashActiveIdx, setSlashActiveIdx] = useState(0);
  const [mentionOpen, setMentionOpen] = useState(false);
  const [mentionActiveIdx, setMentionActiveIdx] = useState(0);
  const [messages, setMessages] = useState<ChatMessage[]>(() => loadMessages(pluginId, saved));
  const [input, setInput] = useState('');
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const attachmentVersion = useRef(0);
  const [readingImage,setReadingImage] = useState(false);
  const inputHistory = useRef<{draft:string; items:string[]; index:number} | null>(null);
  const isGlobalScope = !saved && !pluginId.trim();
  const serverScopeId = saved && pluginId.trim() ? pluginId.trim() : isGlobalScope ? '_global' : '';
  const scopeKey = serverScopeId || UNSAVED_SESSION_KEY;
  const [sessions, setSessions] = useState<ChatSessionMeta[]>([]);
  const [activeSessionId, setActiveSessionId] = useState<string>(() => readActiveSessionId(scopeKey));
  const activeSessionRef = useRef(activeSessionId);
  activeSessionRef.current = activeSessionId;
  const [sessionsOpen, setSessionsOpen] = useState(false);
  const [sessionsLoading, setSessionsLoading] = useState(false);
  const [renamingSessionId, setRenamingSessionId] = useState<string | null>(null);
  const [renamingTitle, setRenamingTitle] = useState('');
  useEffect(() => {
    inputHistory.current = null;
  }, [pluginId, open, messages]);
  useEffect(() => {
    if (!open) {
      setSessionsOpen(false);
      setRenamingSessionId(null);
    }
  }, [open]);
  const [attachedImage, setAttachedImage] = useState<string | undefined>(undefined);
  const [loading, setLoading] = useState(false);
  const [streamingSessionIds, setStreamingSessionIds] = useState<string[]>([]);
  const [globalSearch, setGlobalSearch] = useState(false);
  const original = useRef<{preview: string; png: string} | undefined>(undefined);
  const [completed,setCompleted] = useState<number[]>([]);
  const [tasks, setTasks] = useState<string[]>([]);
  const [snapshot, setSnapshot] = useState<TaskSnapshot>();
  const taskKey = storageKey(pluginId, saved) + ':active';
  const taskURL = '/plugins/' + encodeURIComponent(pluginId) + '/ai-tasks/';
  const activeTask = useRef('');
  const [progress, setProgress] = useState<Usage>();
  const [contextFocus, setContextFocus] = useState<string>();
  const [contextTab, setContextTab] = useState<'context'|'compact'>('context');
  const [compact, setCompact] = useState<Compact>();
  const memoryPlugin = saved ? pluginId.trim() : '';
  useEffect(() => {setCompact(undefined);setContextFocus(undefined);}, [memoryPlugin]);
  const [retries, setRetries] = useState(0);
  const [appending, setAppending] = useState(false);
  const [historySearch,setHistorySearch]=useState('');
  const [searchOpen,setSearchOpen]=useState(false);
  const [hitLimit,setHitLimit]=useState(20);
  const historyHits=useMemo(()=>{
    const query=historySearch.trim().toLowerCase();
    if(!searchOpen||!query)return [];
    return messages.flatMap((m,index)=>{
      const all=[m.content,m.proposal?.summary,...(m.toolSteps??[]).map(t=>t.label+' '+(t.summary??''))].join(' ');
      const pos=all.toLowerCase().indexOf(query);
      return pos===-1?[]:[{index,id:m.id,role:m.role,text:all.slice(Math.max(pos-30,0),pos+query.length+50)}];
    }).reverse();
  },[historySearch,searchOpen,messages]);
  const [visibleCount, setVisibleCount] = useState(30);
  const [taskNotice, setTaskNotice] = useState('');
  const busyTask = taskActive(snapshot?.Status);
  const [outcome,setOutcome] = useState('');
  const monitoring = open || busyTask;
  const wasBusy = useRef(false);
  useEffect(()=>{
    const active = loading || busyTask || streamingSessionIds.length > 0;
    if (!open && active) onBackground('执行中');
    if (!open && !active && wasBusy.current) {
      const label = snapshot?.Status ? taskLabels[snapshot.Status] : outcome;
      onBackground(label || '');
      if (label && label !== '已取消') void message.info('AI 助手 · '+label);
    }
    wasBusy.current=active;
  },[open,loading,busyTask,streamingSessionIds.length,snapshot?.Status,outcome,onBackground,message]);
  useEffect(() => {
    setSnapshot(undefined); setTasks([]); setCompleted([]);
    setGlobalSearch(false); setProgress(undefined); setRetries(0); setTaskNotice('');
    setVisibleCount(30);
    removeAttachment();
    activeTask.current = '';
  }, [taskKey]);

  // Only poll an actively running task (if any); completed/failed tasks are cleared immediately so they never block sending.
  useEffect(() => {
    if (!saved || !monitoring || loading) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    let failures = 0;
    const id = sessionStorage.getItem(taskKey) || '';
    if (!id) {
      setTaskNotice('');
      return;
    }
    const poll = async () => {
      try {
        const path = taskURL + encodeURIComponent(id);
        const state = await api<TaskSnapshot>(path);
        if (disposed) return;
        if (taskActive(state.Status)) {
          activeTask.current = id;
          setSnapshot(state);
          setTasks(state.Tasks ?? []); setCompleted(state.Completed ?? []);
          setProgress(state); setRetries(state.Retries);
          failures = 0;
          setTaskNotice('');
          timer = setTimeout(poll, 1800);
        } else {
          sessionStorage.removeItem(taskKey);
          activeTask.current = '';
          setSnapshot(undefined);
          setTasks([]); setCompleted([]);
          setTaskNotice('');
        }
      } catch (err) {
        if (disposed) return;
        if ((err as {status?: number}).status === 404) {
          sessionStorage.removeItem(taskKey);
          activeTask.current = '';
          setSnapshot(undefined);
          setTaskNotice('');
          return;
        }
        setTaskNotice('连接中断，正在重试…');
        timer = setTimeout(poll, Math.min(15000, 1000 * 2 ** failures++));
      }
    };
    void poll();
    return () => { disposed = true; clearTimeout(timer); };
  }, [saved, monitoring, loading, taskKey, taskURL]);
  const forgetTask = () => {
    setError('');
    sessionStorage.removeItem(taskKey);
    activeTask.current = '';
    setSnapshot(undefined);
  };
  const generating = loading || busyTask;
  const [streamingId, setStreamingId] = useState<string | null>(null);
  const sessionBase = serverScopeId && activeSessionId ? `/plugins/${encodeURIComponent(serverScopeId)}/ai-sessions/${encodeURIComponent(activeSessionId)}` : '';
  const jobs = useAgentJobs(sessionBase, open);
  const sessionInput = !!sessionBase && !!streamingId;
  const canAppend = generating && (sessionInput || saved && busyTask) &&
    !['pausing','canceling'].includes(snapshot?.Status ?? '');
  const controlTask = async (op: 'input' | 'pause') => {
    const id = activeTask.current;
    const text = input.trim();
    if ((!sessionInput && !id) || (op === 'input' && (!text || appending))) return;
    if (op === 'input' && text.length > 4000) return message.warning('追加指令最多 4000 字');
    if (op === 'input') setAppending(true);
    try {
      if (sessionInput) await api(sessionBase + '/input', json('POST', { text, assistantId: streamingId }));
      else await api(taskURL + encodeURIComponent(id) + '/' + op, json('POST', { text: op === 'input' ? text : '' }));
      if (op === 'input') {
        setInput(prev => prev === input ? '' : prev);
        inputHistory.current = null;
        if (!sessionInput) message.success('指令已排队，将在下一步处理');
      } else message.info('正在暂停，等待当前操作结束');
    } catch (err) { message.error((err as Error).message); }
    finally { if (op === 'input') setAppending(false); }
  };

  const [streamingStage, setStreamingStage] = useState('');
  const [error, setError] = useState('');
  const [editingMsgId, setEditingMsgId] = useState<string | null>(null);
  const [editingDraft, setEditingDraft] = useState('');
  const listRef = useRef<HTMLDivElement | null>(null);
  const autoScrollRef = useRef<boolean>(true);
  const lastScrollTopRef = useRef<number>(0);
  const programmaticScrollRef = useRef<boolean>(false);
  const touchStartYRef = useRef<number | null>(null);
  const [showScrollBottom, setShowScrollBottom] = useState(false);
  const sessionKeyRef = useRef<string>(scopeKey);
  const prevSavedRef = useRef<boolean>(saved);
  const serverHydratedKeyRef = useRef<string>('');
  const syncState = useRef({revision:0, written:'', queue:Promise.resolve(), blocked:false});
  const liveMessages = useRef(messages);
  liveMessages.current = messages;
  const writeSession = (scope: string, sessionId: string, rows: ChatMessage[]) => {
    if (!scope || !sessionId) return;
    const state = syncState.current;
    const payload = stripHeavyFields(rows);
    const summary = persistSummary(compact, scope, rows, payload);
    const serialized = JSON.stringify([sessionId, payload, summary]);
    const currentMeta = sessions.find((s) => s.id === sessionId);
    const titleHint = currentMeta?.title && currentMeta.title !== DEFAULT_SESSION_TITLE
      ? currentMeta.title
      : deriveSessionTitle(rows);
    state.queue = state.queue.then(async () => {
      if (state.blocked || state.written === serialized) return;
      const result = await api<{ id: string; title: string; revision: number; updatedAt: string }>(
        `/plugins/${encodeURIComponent(scope)}/ai-sessions/${encodeURIComponent(sessionId)}`,
        json('PUT', { revision: state.revision, title: titleHint, messages: payload, compact: summary }),
      );
      state.revision = result.revision;
      state.written = serialized;
      setSessions((prev) => {
        const nextItem: ChatSessionMeta = {
          id: sessionId,
          title: result.title || titleHint,
          messageCount: payload.length,
          revision: result.revision,
          createdAt: prev.find((x) => x.id === sessionId)?.createdAt || result.updatedAt,
          updatedAt: result.updatedAt,
        };
        const rest = prev.filter((x) => x.id !== sessionId);
        return [nextItem, ...rest];
      });
    }).catch(() => {
      // Transient sync failure (e.g. network drop or proxy block): do not permanently block future syncs
      // or show an intrusive top banner; the next edit or visibility resume will resync cleanly.
    });
  };
  type SyncStateObj = { revision: number; written: string; queue: Promise<void>; blocked: boolean };
  type ActiveSessionStream = {
    sessionId: string;
    scope: string;
    scopeKey: string;
    serverManaged?: boolean;
    controller: AbortController;
    assistantId: string;
    taskId: string;
    syncState: SyncStateObj;
    compact?: Compact;
    messages: ChatMessage[];
    tasks: string[];
    completed: number[];
    stage: string;
    progress?: Usage;
    retries: number;
    outcome: string;
    error: string;
  };
  const bgStreamsRef = useRef<Map<string, ActiveSessionStream>>(new Map());
  const pendingSavesRef = useRef<Map<string, Promise<void>>>(new Map());
  const syncStreamingIds = () => setStreamingSessionIds(Array.from(bgStreamsRef.current.keys()));
  const persistBackgroundSession = (stream: ActiveSessionStream): Promise<void> => {
    const { sessionId, scope, scopeKey: targetScopeKey, messages: rows, syncState: state, compact: streamCompact } = stream;
    if (!sessionId || rows.length === 0) return Promise.resolve();
    if (!scope) {
      const now = new Date().toISOString();
      const existing = loadLocalSessions(targetScopeKey);
      const prevRec = existing.find((s) => s.id === sessionId);
      const title = prevRec?.title && prevRec.title !== DEFAULT_SESSION_TITLE
        ? prevRec.title
        : deriveSessionTitle(rows);
      const nextRec: LocalSessionRecord = {
        id: sessionId,
        title,
        messageCount: rows.length,
        revision: (prevRec?.revision ?? 0) + 1,
        createdAt: prevRec?.createdAt || now,
        updatedAt: now,
        messages: stripHeavyFields(rows),
      };
      const nextList = [nextRec, ...existing.filter((s) => s.id !== sessionId)];
      saveLocalSessions(targetScopeKey, nextList);
      if (sessionKeyRef.current === targetScopeKey) {
        setSessions(nextList.map(({ messages: _m, ...meta }) => meta));
      }
      return Promise.resolve();
    }
    const payload = stripHeavyFields(rows);
    const summary = persistSummary(streamCompact, scope, rows, payload);
    const serialized = JSON.stringify([sessionId, payload, summary]);
    const currentMeta = sessions.find((s) => s.id === sessionId);
    const titleHint = currentMeta?.title && currentMeta.title !== DEFAULT_SESSION_TITLE
      ? currentMeta.title
      : deriveSessionTitle(rows);
    const savePromise = state.queue.then(async () => {
      if (state.blocked || state.written === serialized) return;
      const result = await api<{ id: string; title: string; revision: number; updatedAt: string }>(
        `/plugins/${encodeURIComponent(scope)}/ai-sessions/${encodeURIComponent(sessionId)}`,
        json('PUT', { revision: state.revision, title: titleHint, messages: payload, compact: summary }),
      );
      state.revision = result.revision;
      state.written = serialized;
      if (sessionKeyRef.current === targetScopeKey) {
        setSessions((prev) => {
          const nextItem: ChatSessionMeta = {
            id: sessionId,
            title: result.title || titleHint,
            messageCount: payload.length,
            revision: result.revision,
            createdAt: prev.find((x) => x.id === sessionId)?.createdAt || result.updatedAt,
            updatedAt: result.updatedAt,
          };
          return [nextItem, ...prev.filter((x) => x.id !== sessionId)];
        });
      }
    }).catch(() => {
      state.blocked = true;
    }).finally(() => {
      if (pendingSavesRef.current.get(sessionId) === savePromise) {
        pendingSavesRef.current.delete(sessionId);
      }
    });
    state.queue = savePromise;
    pendingSavesRef.current.set(sessionId, savePromise);
    return savePromise;
  };

  const effectiveReadOnly = locked || permissionMode === 'readonly';
  const readOnlyNow = useRef(effectiveReadOnly);
  readOnlyNow.current = effectiveReadOnly;

  const handlePermissionChange = (mode: PermissionMode) => {
    setPermissionMode(mode);
    savePermissionMode(mode);
  };

  const selectedNodeLabel = useMemo(() => {
    if (!selectedNodeId) return '';
    const found = (graph.nodes ?? []).find((n: any) => n?.id === selectedNodeId);
    return found?.label || selectedNodeId;
  }, [graph.nodes, selectedNodeId]);

  const onlineDevices = useMemo(() => devices.filter((d) => online(d)), [devices]);
  const deviceOptions = useMemo(() => {
    const list = onlineDevices.map((d) => ({ value: d.id, label: d.name }));
    for (const id of deviceIds) {
      if (id && !list.some((item) => item.value === id)) {
        const existing = devices.find((d) => d.id === id);
        if (existing) list.unshift({ value: existing.id, label: existing.name });
      }
    }
    return list;
  }, [onlineDevices, devices, deviceIds]);

  const slashQuery = useMemo(() => {
    const match = input.match(/^\/([a-zA-Z]*)$/);
    return match ? match[1].toLowerCase() : null;
  }, [input]);

  const [queueExpanded, setQueueExpanded] = useState(true);
  const slashMenuOpen = open && commandsOpen;
  const commandList = useRef<HTMLDivElement>(null);
  useEffect(() => {
    setCommandsOpen(false);
    setMentionOpen(false);
    setQueueExpanded(true);
  }, [open, pluginId, activeSessionId]);

  const allGraphNodes = useMemo(() => {
    const list: Array<{ id: string; label: string; scope: string | null }> = [];
    const seen = new Set<string>();
    const add = (n: { id: string; label: string; scope: string | null }) => {
      const key = `${n.scope ?? ''}:${n.id}`;
      if (seen.has(key)) return;
      seen.add(key);
      list.push(n);
    };
    for (const ref of selectedRefs) add(ref);
    for (const n of graph.nodes ?? []) {
      if (n?.id) add({ id: n.id, label: String(n.label || n.id), scope: null });
    }
    for (const sf of graph.subflows ?? []) {
      for (const n of sf?.nodes ?? []) {
        if (n?.id) add({ id: n.id, label: String(n.label || n.id), scope: sf.id });
      }
    }
    return list;
  }, [graph.nodes, graph.subflows, selectedRefs]);

  const mentionMatch = useMemo(() => /(?:^|\s)@([^\s@]*)$/.exec(input), [input]);
  const mentionQuery = mentionMatch ? mentionMatch[1].toLowerCase() : null;
  const filteredMentions = useMemo(() => {
    if (mentionQuery === null) return [];
    if (!mentionQuery) return allGraphNodes.slice(0, 12);
    return allGraphNodes
      .filter((n) => n.label.toLowerCase().includes(mentionQuery) || n.id.toLowerCase().includes(mentionQuery))
      .slice(0, 12);
  }, [allGraphNodes, mentionQuery]);
  const mentionMenuOpen = open && mentionOpen && filteredMentions.length > 0;

  useEffect(() => {
    setMentionActiveIdx(0);
  }, [mentionQuery, mentionMenuOpen]);

  const insertMention = (node: { id: string; label: string; scope: string | null }) => {
    setInput((prev) => prev.replace(/(^|\s)@([^\s@]*)$/, `$1@${node.label} `));
    setMentionOpen(false);
    textareaRef.current?.focus();
  };

  const resolveMentionedNodes = (text: string) => {
    if (!allGraphNodes.length || !text.includes('@')) return [];
    const matched: typeof allGraphNodes = [];
    const seen = new Set<string>();
    for (const node of allGraphNodes) {
      const tokenLabel = '@' + node.label;
      const tokenId = '@' + node.id;
      if (text.includes(tokenLabel) || text.includes(tokenId)) {
        const key = `${node.scope ?? ''}:${node.id}`;
        if (!seen.has(key)) {
          seen.add(key);
          matched.push(node);
        }
      }
    }
    return matched;
  };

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
    if (slashMenuOpen) commandList.current?.children[slashActiveIdx]?.scrollIntoView({block:'nearest'});
  }, [slashActiveIdx, slashMenuOpen]);

  const loadServerThread = async (scope: string, sessionId: string, opts?: { silentIfUnchanged?: boolean }) => {
    const prevRevision = activeSessionRef.current === sessionId ? syncState.current.revision : -1;
    const state = { revision: prevRevision > 0 ? prevRevision : 0, written: syncState.current.written, queue: Promise.resolve(), blocked: false };
    if (!opts?.silentIfUnchanged) {
      syncState.current = state;
    }
    const res = await api<{
      id: string;
      title?: string;
      messages?: ChatMessage[];
      revision?: number;
      compact?: StoredSummary;
      running?: boolean;
      activeAssistantId?: string;
      lastSeq?: number;
      tasks?: string[];
      completed?: number[];
      stage?: string;
      progress?: Usage;
      retries?: number;
    }>(
      `/plugins/${encodeURIComponent(scope)}/ai-sessions/${encodeURIComponent(sessionId)}`,
    );
    if (opts?.silentIfUnchanged) {
      if (activeSessionRef.current !== sessionId || bgStreamsRef.current.has(sessionId)) return;
      if (!res.running && (res.revision ?? 1) === prevRevision) return;
      syncState.current = state;
    } else if (syncState.current !== state) {
      return;
    }
    const remote = Array.isArray(res?.messages)
      ? res.messages.filter(
          (item): item is ChatMessage =>
            Boolean(item) &&
            typeof item === 'object' &&
            (item.role === 'user' || item.role === 'assistant') &&
            typeof item.content === 'string',
        )
      : [];
    state.revision = res.revision ?? 1;
    const restored = restoreSummary(res.compact, scope, remote);
    setCompact(restored);
    const stored = stripHeavyFields(remote);
    state.written = JSON.stringify([sessionId, stored, persistSummary(restored, scope, remote, stored)]);
    activeSessionRef.current = sessionId;
    setActiveSessionId(sessionId);
    writeActiveSessionId(scopeKey, sessionId);
    setMessages(remote);
    if (!opts?.silentIfUnchanged) setVisibleCount(30);
    setError('');
    if (res.running && res.activeAssistantId) {
      void subscribeServerSession(
        scope,
        sessionId,
        res.activeAssistantId,
        res.lastSeq ?? 0,
        remote,
        state.revision,
        '',
        {
          initialTasks: res.tasks ?? [],
          initialCompleted: res.completed ?? [],
          initialStage: res.stage ?? '',
          initialProgress: res.progress,
          initialRetries: res.retries ?? 0,
        },
      );
    }
  };

  // Handle plugin/scope switches & unsaved -> saved first-save migration.
  useEffect(() => {
    const nextKey = scopeKey;
    const wasUnsaved = !prevSavedRef.current;
    prevSavedRef.current = saved;

    if (sessionKeyRef.current !== nextKey) {
      syncState.current = { revision: 0, written: '', queue: Promise.resolve(), blocked: false };
    }
    if (wasUnsaved && saved && pluginId.trim()) {
      const targetScope = pluginId.trim();
      sessionKeyRef.current = nextKey;
      serverHydratedKeyRef.current = nextKey;
      const toMigrate = stripHeavyFields(messages);
      try {
        window.localStorage.removeItem(UNSAVED_SESSION_KEY);
        window.localStorage.removeItem(localThreadsStorageKey(UNSAVED_SESSION_KEY));
      } catch {
        // Ignore storage failures
      }
      if (toMigrate.length > 0) {
        const newId = activeSessionRef.current || makeMessageId();
        setActiveSessionId(newId);
        writeActiveSessionId(nextKey, newId);
        writeSession(targetScope, newId, toMigrate);
      }
      return;
    }

    if (sessionKeyRef.current !== nextKey) {
      for (const s of bgStreamsRef.current.values()) {
        s.controller.abort();
      }
      bgStreamsRef.current.clear();
      syncStreamingIds();
      sessionKeyRef.current = nextKey;
      serverHydratedKeyRef.current = '';
      setAttachedImage(undefined);
      setStreamingId(null);
      setStreamingStage('');
      setLoading(false);
      setError('');
      setCompact(undefined);
      setVisibleCount(30);
      if (!serverScopeId) {
        const locals = loadLocalSessions(nextKey);
        const preferred = readActiveSessionId(nextKey);
        const picked = locals.find((s) => s.id === preferred) || locals[0];
        setSessions(locals.map(({ messages: _m, ...meta }) => meta));
        if (picked) {
          setActiveSessionId(picked.id);
          setMessages(picked.messages);
        } else {
          const legacy = loadMessages(pluginId, false);
          setActiveSessionId('');
          setMessages(legacy);
        }
      } else {
        setSessions([]);
        setActiveSessionId(readActiveSessionId(nextKey));
        setMessages([]);
      }
    }
  }, [scopeKey, pluginId, saved, serverScopeId, messages]);

  // Hydrate multi-session list & active session from server when panel opens.
  useEffect(() => {
    if (!open || !serverScopeId) return;
    if (serverHydratedKeyRef.current === scopeKey) return;
    let canceled = false;
    setSessionsLoading(true);
    api<{ sessions?: ChatSessionMeta[] }>(`/plugins/${encodeURIComponent(serverScopeId)}/ai-sessions`)
      .then(async (res) => {
        if (canceled) return;
        const list = Array.isArray(res?.sessions) ? res.sessions : [];
        setSessions(list);
        const preferred = readActiveSessionId(scopeKey);
        const chosen = list.find((s) => s.id === preferred) || list[0];
        if (chosen) {
          await loadServerThread(serverScopeId, chosen.id);
        } else {
          syncState.current = { revision: 0, written: '', queue: Promise.resolve(), blocked: false };
          setActiveSessionId('');
          writeActiveSessionId(scopeKey, '');
          setCompact(undefined);
          setMessages([]);
        }
        if (!canceled) serverHydratedKeyRef.current = scopeKey;
      })
      .catch((e: Error) => {
        if (!canceled) message.error('会话列表加载失败：' + e.message);
      })
      .finally(() => {
        if (!canceled) setSessionsLoading(false);
      });
    return () => { canceled = true; };
  }, [open, serverScopeId, scopeKey]);

  // Re-sync active server session when mobile tab returns to foreground or network reconnects.
  useEffect(() => {
    if (!open || !serverScopeId) return;
    const handleResume = () => {
      if (document.visibilityState === 'hidden') return;
      const sid = activeSessionRef.current;
      if (!sid) return;
      if (bgStreamsRef.current.has(sid)) return;
      void loadServerThread(serverScopeId, sid, { silentIfUnchanged: true }).catch(() => {});
    };
    document.addEventListener('visibilitychange', handleResume);
    window.addEventListener('online', handleResume);
    return () => {
      document.removeEventListener('visibilitychange', handleResume);
      window.removeEventListener('online', handleResume);
    };
  }, [open, serverScopeId]);

  // Persist active session messages whenever a turn finishes or messages change.
  useEffect(() => {
    if (streamingId || loading) return;
    if (activeSessionRef.current && bgStreamsRef.current.has(activeSessionRef.current)) return;
    if (sessionKeyRef.current !== scopeKey) return;
    if (serverScopeId) {
      if (serverHydratedKeyRef.current !== scopeKey) return;
      let sid = activeSessionRef.current;
      if (!sid) {
        if (messages.length === 0) return;
        sid = makeMessageId();
        setActiveSessionId(sid);
        writeActiveSessionId(scopeKey, sid);
      }
      writeSession(serverScopeId, sid, messages);
      return;
    }
    // Unsaved draft plugin: store multi-session in localStorage.
    let sid = activeSessionRef.current;
    if (!sid && messages.length === 0) return;
    if (!sid) {
      sid = makeMessageId();
      setActiveSessionId(sid);
      writeActiveSessionId(scopeKey, sid);
    }
    const now = new Date().toISOString();
    const existing = loadLocalSessions(scopeKey);
    const prevRec = existing.find((s) => s.id === sid);
    const title = prevRec?.title && prevRec.title !== DEFAULT_SESSION_TITLE
      ? prevRec.title
      : deriveSessionTitle(messages);
    const nextRec: LocalSessionRecord = {
      id: sid,
      title,
      messageCount: messages.length,
      revision: (prevRec?.revision ?? 0) + 1,
      createdAt: prevRec?.createdAt || now,
      updatedAt: now,
      messages: stripHeavyFields(messages),
    };
    const nextList = [nextRec, ...existing.filter((s) => s.id !== sid)];
    saveLocalSessions(scopeKey, nextList);
    setSessions(nextList.map(({ messages: _m, ...meta }) => meta));
  }, [scopeKey, serverScopeId, messages, streamingId, compact]);

  const handleNewSession = () => {
    setSessionsOpen(false);
    setRenamingSessionId(null);
    if (!activeSessionId && messages.length === 0 && !generating) {
      textareaRef.current?.focus();
      return;
    }
    forgetTask();
    setLoading(false);
    setStreamingId(null);
    setStreamingStage('');
    setTasks([]);
    setCompleted([]);
    setProgress(undefined);
    setRetries(0);
    setOutcome('');
    removeAttachment();
    switchGenRef.current += 1;
    syncState.current = { revision: 0, written: '', queue: Promise.resolve(), blocked: false };
    activeSessionRef.current = '';
    setActiveSessionId('');
    writeActiveSessionId(scopeKey, '');
    setCompact(undefined);
    setMessages([]);
    setError('');
    setEditingMsgId(null);
    setEditingDraft('');
    setVisibleCount(30);
    window.requestAnimationFrame(() => textareaRef.current?.focus());
  };

  const handleSwitchSession = async (sessionId: string) => {
    if (sessionId === activeSessionRef.current) {
      setSessionsOpen(false);
      return;
    }
    const gen = ++switchGenRef.current;
    setSessionsOpen(false);
    setRenamingSessionId(null);
    removeAttachment();
    setEditingMsgId(null);
    setEditingDraft('');
    const activeBg = bgStreamsRef.current.get(sessionId);
    if (activeBg) {
      syncState.current = activeBg.syncState;
      activeSessionRef.current = sessionId;
      setActiveSessionId(sessionId);
      writeActiveSessionId(scopeKey, sessionId);
      activeTask.current = activeBg.taskId;
      setSnapshot(undefined);
      setMessages(activeBg.messages);
      setCompact(activeBg.compact);
      setLoading(true);
      setStreamingId(activeBg.assistantId);
      setStreamingStage(activeBg.stage);
      setTasks(activeBg.tasks);
      setCompleted(activeBg.completed);
      setProgress(activeBg.progress);
      setRetries(activeBg.retries);
      setOutcome(activeBg.outcome);
      setError(activeBg.error);
      setVisibleCount(30);
      return;
    }
    forgetTask();
    setLoading(false);
    setStreamingId(null);
    setStreamingStage('');
    setTasks([]);
    setCompleted([]);
    setProgress(undefined);
    setRetries(0);
    setOutcome('');
    const pendingSave = pendingSavesRef.current.get(sessionId);
    if (pendingSave) {
      await pendingSave;
      if (switchGenRef.current !== gen) return;
    }
    if (!serverScopeId) {
      const locals = loadLocalSessions(scopeKey);
      const found = locals.find((s) => s.id === sessionId);
      if (found) {
        activeSessionRef.current = found.id;
        setActiveSessionId(found.id);
        writeActiveSessionId(scopeKey, found.id);
        setMessages(found.messages);
        setCompact(undefined);
        setVisibleCount(30);
        setError('');
      }
      return;
    }
    setSessionsLoading(true);
    try {
      await loadServerThread(serverScopeId, sessionId);
    } catch (e) {
      if (switchGenRef.current === gen) {
        message.error('切换会话失败：' + (e as Error).message);
      }
    } finally {
      if (switchGenRef.current === gen) {
        setSessionsLoading(false);
      }
    }
  };

  const handleCommitRename = async (sessionId: string) => {
    const trimmed = renamingTitle.trim();
    setRenamingSessionId(null);
    if (!trimmed) return;
    if (!serverScopeId) {
      const locals = loadLocalSessions(scopeKey).map((s) =>
        s.id === sessionId ? { ...s, title: trimmed, updatedAt: new Date().toISOString() } : s,
      );
      saveLocalSessions(scopeKey, locals);
      setSessions(locals.map(({ messages: _m, ...meta }) => meta));
      return;
    }
    try {
      const res = await api<{ id: string; title: string; updatedAt: string }>(
        `/plugins/${encodeURIComponent(serverScopeId)}/ai-sessions/${encodeURIComponent(sessionId)}`,
        json('PATCH', { title: trimmed }),
      );
      setSessions((prev) =>
        prev.map((s) => (s.id === sessionId ? { ...s, title: res.title, updatedAt: res.updatedAt } : s)),
      );
    } catch (e) {
      message.error('重命名失败：' + (e as Error).message);
    }
  };

  const handleDeleteSession = async (sessionId: string) => {
    if (bgStreamsRef.current.has(sessionId)) return;
    if (!serverScopeId) {
      const remaining = loadLocalSessions(scopeKey).filter((s) => s.id !== sessionId);
      saveLocalSessions(scopeKey, remaining);
      setSessions(remaining.map(({ messages: _m, ...meta }) => meta));
      if (sessionId === activeSessionRef.current) {
        if (remaining[0]) {
          activeSessionRef.current = remaining[0].id;
          setActiveSessionId(remaining[0].id);
          writeActiveSessionId(scopeKey, remaining[0].id);
          setMessages(remaining[0].messages);
        } else {
          handleNewSession();
        }
      }
      return;
    }
    try {
      await api(
        `/plugins/${encodeURIComponent(serverScopeId)}/ai-sessions/${encodeURIComponent(sessionId)}`,
        { method: 'DELETE' },
      );
      let nextId = '';
      setSessions((prev) => {
        const remaining = prev.filter((s) => s.id !== sessionId);
        nextId = remaining[0]?.id ?? '';
        return remaining;
      });
      if (sessionId === activeSessionRef.current) {
        if (nextId) {
          await loadServerThread(serverScopeId, nextId);
        } else {
          handleNewSession();
        }
      }
    } catch (e) {
      message.error('删除会话失败：' + (e as Error).message);
    }
  };

  const activeSessionTitle = useMemo(() => {
    if (!activeSessionId) return DEFAULT_SESSION_TITLE;
    return sessions.find((s) => s.id === activeSessionId)?.title || deriveSessionTitle(messages);
  }, [activeSessionId, sessions, messages]);

  useEffect(() => {
    return () => {
      for (const s of bgStreamsRef.current.values()) {
        s.controller.abort();
      }
      bgStreamsRef.current.clear();
    };
  }, []);

  const contextVisible = contextFocus !== undefined;
  useEffect(() => {
    if (!open) return;
    let generation = 0;
    const refresh = async () => {
      const request = ++generation;
      try {
        const res = await api<{ configs: AIConfigItem[] }>('/ai/configs');
        if (request === generation) setConfigs(res.configs ?? []);
      } catch {
        // Keep the last known selection on a transient network failure.
      }
    };
    void refresh();
    window.addEventListener('focus', refresh);
    return () => {
      generation++;
      window.removeEventListener('focus', refresh);
    };
  }, [open, contextVisible]);

  const applyProgrammaticScroll = (el: HTMLDivElement, smooth = false) => {
    programmaticScrollRef.current = true;
    if (smooth) {
      el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' });
    } else {
      el.scrollTop = el.scrollHeight;
    }
    lastScrollTopRef.current = el.scrollTop;
    window.requestAnimationFrame(() => {
      if (listRef.current) {
        lastScrollTopRef.current = listRef.current.scrollTop;
      }
      programmaticScrollRef.current = false;
    });
  };

  useEffect(() => {
    if (!open) return;
    autoScrollRef.current = true;
    setShowScrollBottom(false);
    const el = listRef.current;
    if (el) {
      applyProgrammaticScroll(el, false);
    }
  }, [open]);

  useEffect(() => {
    if (!open || !autoScrollRef.current) return;
    const el = listRef.current;
    if (el) {
      applyProgrammaticScroll(el, false);
    }
  }, [open, messages, loading, streamingStage, tasks.length > 0, !!snapshot, !!error]);

  useEffect(() => {
    const el = listRef.current;
    if (!open || !el) return;
    if (el.scrollHeight - el.scrollTop - el.clientHeight <= 24) {
      setShowScrollBottom(false);
    }
  }, [open, messages, loading, streamingStage, tasks.length, panelWidth, displayMode]);

  const disengageAutoScroll = () => {
    const el = listRef.current;
    if (!el) return;
    const distanceToBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (distanceToBottom > 24) {
      autoScrollRef.current = false;
      setShowScrollBottom(true);
    } else {
      autoScrollRef.current = true;
      setShowScrollBottom(false);
    }
  };

  const handleMessagesWheel = (e: WheelEvent<HTMLDivElement>) => {
    if (e.deltaY < 0) {
      const el = listRef.current;
      if (el && el.scrollHeight > el.clientHeight + 24 && el.scrollTop > 0) {
        autoScrollRef.current = false;
      }
    }
  };

  const handleMessagesTouchStart = (e: TouchEvent<HTMLDivElement>) => {
    touchStartYRef.current = e.touches[0]?.clientY ?? null;
  };

  const handleMessagesTouchMove = (e: TouchEvent<HTMLDivElement>) => {
    const startY = touchStartYRef.current;
    const curY = e.touches[0]?.clientY;
    if (startY !== null && curY !== undefined && curY - startY > 4) {
      disengageAutoScroll();
    }
  };

  const handleMessagesScroll = () => {
    const el = listRef.current;
    if (!el) return;
    const curTop = el.scrollTop;
    const prevTop = lastScrollTopRef.current;
    lastScrollTopRef.current = curTop;

    if (programmaticScrollRef.current) {
      return;
    }

    const distanceToBottom = el.scrollHeight - curTop - el.clientHeight;
    if (distanceToBottom <= 24) {
      autoScrollRef.current = true;
      setShowScrollBottom(false);
    } else if (curTop < prevTop - 2) {
      autoScrollRef.current = false;
      setShowScrollBottom(true);
    } else if (!autoScrollRef.current) {
      setShowScrollBottom(true);
    }
  };

  const scrollToBottom = (smooth = true) => {
    autoScrollRef.current = true;
    setShowScrollBottom(false);
    const el = listRef.current;
    if (el) {
      applyProgrammaticScroll(el, smooth);
    }
  };

  const subscribeServerSession = async (
    scope: string,
    sid: string,
    assistantId: string,
    afterSeq: number,
    initialMessages: ChatMessage[],
    initialRevision: number,
    taskId: string,
    opts?: {
      initialTasks?: string[];
      initialCompleted?: number[];
      initialStage?: string;
      initialProgress?: Usage;
      initialRetries?: number;
      syncStateOverride?: ActiveSessionStream['syncState'];
      compactOverride?: ActiveSessionStream['compact'];
    },
  ) => {
    if (bgStreamsRef.current.has(sid)) return;
    const controller = new AbortController();
    const stream: ActiveSessionStream = {
      sessionId: sid,
      scope,
      scopeKey,
      serverManaged: true,
      controller,
      assistantId,
      taskId,
      syncState: opts?.syncStateOverride ?? syncState.current,
      compact: opts?.compactOverride !== undefined ? opts.compactOverride : compact,
      messages: initialMessages,
      tasks: opts?.initialTasks ?? [],
      completed: opts?.initialCompleted ?? [],
      stage: opts?.initialStage ?? '',
      progress: opts?.initialProgress,
      retries: opts?.initialRetries ?? 0,
      outcome: '',
      error: '',
    };
    stream.syncState.revision = Math.max(stream.syncState.revision, initialRevision);
    bgStreamsRef.current.set(sid, stream);
    syncStreamingIds();
    setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, running: true } : s)));

    const isActive = () => activeSessionRef.current === sid;
    const updateStreamMessages = (updater: (prev: ChatMessage[]) => ChatMessage[]) => {
      stream.messages = updater(stream.messages);
      if (isActive()) setMessages(stream.messages);
    };
    const markSynced = (rev?: number) => {
      if (typeof rev === 'number' && rev > 0) {
        stream.syncState.revision = rev;
      }
      const stored = stripHeavyFields(stream.messages);
      stream.syncState.written = JSON.stringify([sid, stored, persistSummary(stream.compact, scope, stream.messages, stored)]);
    };
    const appendErrorToAssistant = (errText: string) => {
      const note = errText.trim();
      if (!note) return;
      updateStreamMessages((prev) =>
        prev.map((m) => {
          if (m.id !== assistantId) return m;
          const nextContent = m.content ? `${m.content}\n\n${note}` : note;
          return {
            ...m,
            content: nextContent,
            parts: [...(m.parts ?? []), { type: 'text', text: note }],
          };
        }),
      );
    };
    const finalizeRunningSteps = (reason: string) => {
      updateStreamMessages((prev) =>
        prev.map((m) => {
          if (m.id !== assistantId) return m;
          const patchStep = (s: ToolStep): ToolStep =>
            s.status === 'running' ? { ...s, status: 'done', ok: false, summary: s.summary || reason } : s;
          return {
            ...m,
            toolSteps: m.toolSteps?.map(patchStep),
            parts: m.parts?.map((p) => (p.type === 'tool' ? { type: 'tool', step: patchStep(p.step) } : p)),
          };
        }),
      );
    };

    if (isActive()) {
      activeTask.current = taskId;
      setProgress(stream.progress);
      setRetries(stream.retries);
      setTaskNotice('');
      setSnapshot(undefined);
      setTasks(stream.tasks);
      setCompleted(stream.completed);
      setLoading(true);
      setOutcome('');
      setStreamingId(assistantId);
      setStreamingStage(stream.stage);
      setError('');
      setMessages(stream.messages);
    }

    const toolStarts = new Map<string, number>();
    let reasoningStart: number | undefined;
    let reasoningMs = 0;
    const finishReasoning = () => {
      if (reasoningStart == null) return;
      reasoningMs += performance.now() - reasoningStart;
      reasoningStart = undefined;
      const duration = Math.round(reasoningMs);
      updateStreamMessages((prev) => prev.map((m) => (m.id === assistantId ? { ...m, reasoningMs: duration } : m)));
    };

    let undoRecordedForTurn = false;
    let syncedLiveThisTurn = false;
    let needReloadOnSync = false;
    let lastSeq = afterSeq;
    let gotTerminal = false;
    let pendingText = '';
    let frame = 0;
    const flushText = () => {
      cancelAnimationFrame(frame);
      frame = 0;
      if (!pendingText) return;
      const chunk = pendingText;
      pendingText = '';
      updateStreamMessages((prev) =>
        prev.map((m) =>
          m.id === assistantId
            ? { ...m, content: m.content + chunk, parts: appendTextPart(m.parts, chunk) }
            : m,
        ),
      );
    };

    const handleEventBlock = (block: string) => {
      const lines = block.split('\n');
      let eventName = 'message';
      const dataLines: string[] = [];
      for (const rawLine of lines) {
        const line = rawLine.replace(/\r$/, '');
        if (line.startsWith('id:')) {
          const seqNum = Number(line.slice(3).trim());
          if (Number.isFinite(seqNum) && seqNum > lastSeq) lastSeq = seqNum;
        } else if (line.startsWith('event:')) {
          eventName = line.slice(6).trim();
        } else if (line.startsWith('data:')) {
          dataLines.push(line.slice(5).trimStart());
        }
      }
      if (dataLines.length === 0) return;
      let parsed: any;
      try {
        parsed = JSON.parse(dataLines.join('\n'));
      } catch {
        return;
      }
      if (eventName !== 'delta') flushText();
      if (eventName === 'jobs') { if (isActive()) jobs.refresh(); return; }
      if (eventName === 'steer') {
        updateStreamMessages(prev => prev.some(m => m.id === parsed.id) ? prev : prev.flatMap(m => m.id === assistantId ? [parsed, m] : [m]));
        return;
      }
      if (eventName === 'sync') {
        if (parsed?.running === false) needReloadOnSync = true;
        return;
      }
      if (eventName === 'context') { stream.progress = parsed; if (isActive()) setProgress(parsed); return; }
      if (eventName === 'retry') { stream.retries += 1; if (isActive()) setRetries(stream.retries); return; }
      if (eventName === 'review') return;
      if (eventName === 'tasks') {
        stream.tasks = parsed.tasks ?? [];
        stream.completed = parsed.completed ?? [];
        if (isActive()) { setTasks(stream.tasks); setCompleted(stream.completed); }
        return;
      }
      if (eventName === 'upstream_synced') { onSyncedRef.current?.(parsed); return; }
      if (eventName === 'resources') { onResources(parsed.revision, parsed.images); return; }
      if (eventName === 'reasoning') reasoningStart ??= performance.now();
      else if (eventName !== 'status') finishReasoning();

      if (eventName === 'delta' && typeof parsed.text === 'string' && parsed.text) {
        stream.stage = '';
        if (isActive()) setStreamingStage('');
        pendingText += parsed.text;
        if (!frame) frame = requestAnimationFrame(flushText);
      } else if (eventName === 'reasoning' && typeof parsed.text === 'string' && parsed.text) {
        updateStreamMessages((prev) =>
          prev.map((m) => (m.id === assistantId ? { ...m, reasoning: (m.reasoning ?? '') + parsed.text } : m)),
        );
      } else if (eventName === 'status' && typeof parsed.stage === 'string') {
        stream.stage = parsed.stage;
        if (isActive()) setStreamingStage(parsed.stage);
      } else if (eventName === 'tool_call' && parsed?.id) {
        stream.stage = '';
        if (isActive()) setStreamingStage('');
        toolStarts.set(parsed.id, performance.now());
        const startedAt = typeof parsed.startedAt === 'number' && parsed.startedAt > 0 ? parsed.startedAt : Date.now();
        const step: ToolStep = { id: parsed.id, tool: parsed.tool, label: parsed.label || parsed.tool, status: 'running', startedAt };
        updateStreamMessages((prev) =>
          prev.map((m) =>
            m.id === assistantId
              ? { ...m, toolSteps: [...(m.toolSteps ?? []), step], parts: [...(m.parts ?? []), { type: 'tool', step }] }
              : m,
          ),
        );
      } else if (eventName === 'tool_result' && parsed?.id) {
        const start = toolStarts.get(parsed.id);
        const durationMs = typeof parsed.durationMs === 'number' && parsed.durationMs > 0
          ? parsed.durationMs
          : start == null ? undefined : Math.round(performance.now() - start);
        toolStarts.delete(parsed.id);
        updateStreamMessages((prev) =>
          prev.map((m) => {
            if (m.id !== assistantId) return m;
            const patchStep = (s: ToolStep): ToolStep =>
              s.id === parsed.id
                ? { ...s, status: 'done', durationMs, ok: Boolean(parsed.ok), summary: parsed.summary, imageBase64: parsed.imageBase64 }
                : s;
            return {
              ...m,
              toolSteps: (m.toolSteps ?? []).map(patchStep),
              parts: (m.parts ?? []).map((p) => (p.type === 'tool' ? { type: 'tool', step: patchStep(p.step) } : p)),
            };
          }),
        );
      } else if (eventName === 'workflow_update' && parsed?.workflow) {
        const wf = parsed.workflow as WorkflowPayload;
        if (liveSyncRef.current && !effectiveReadOnly && !readOnlyNow.current) {
          onApplyRef.current(scopedProposal(wf), { recordUndo: !undoRecordedForTurn });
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
        updateStreamMessages((prev) => prev.map((m) => (m.id === assistantId ? { ...m, proposal: liveProposal } : m)));
      } else if (eventName === 'ask_user' && parsed?.question) {
        const q = parsed as ChatQuestion;
        updateStreamMessages((prev) => prev.map((m) => (m.id === assistantId ? { ...m, question: q } : m)));
      } else if (eventName === 'done') {
        const res = parsed as AssistResponse & { sessionRevision?: number };
        stream.outcome = res.question ? '等待输入' : res.workflow && !res.valid ? '待修正' : '已完成';
        if (isActive()) setOutcome(stream.outcome);
        const replyText = (res.reply || res.summary || '已收到你的消息。').trim();
        const proposal: ChatProposal | undefined = res.workflow
          ? {
              summary: res.summary || '已生成工作流修改方案',
              changes: nodeChanges(graphNow.current, res.workflow),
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
            { id: t.id, tool: t.tool, label: t.label, status: 'done' as const, ok: t.ok, summary: t.summary, imageBase64: t.imageBase64 },
          ]),
        );
        updateStreamMessages((prev) =>
          prev.map((m) => {
            if (m.id !== assistantId) return m;
            const nextParts: ChatPart[] = (m.parts ?? [])
              .map((p): ChatPart =>
                p.type === 'tool'
                  ? { type: 'tool', step: { ...p.step, status: 'done', ...finalToolMap.get(p.step.id) } }
                  : { type: 'text', text: p.text.trim() },
              )
              .filter((p) => p.type === 'tool' || p.text.length > 0);
            if (nextParts.length === 0) {
              for (const step of finalToolMap.values()) nextParts.push({ type: 'tool', step });
              if (replyText) nextParts.push({ type: 'text', text: replyText });
            } else if (nextParts[nextParts.length - 1].type === 'tool' && replyText) {
              const prefix = nextParts.flatMap((p) => (p.type === 'text' ? [p.text] : [])).join('\n\n');
              const tail = replyText.startsWith(prefix) ? replyText.slice(prefix.length).trim() : replyText;
              if (tail) nextParts.push({ type: 'text', text: tail });
            }
            return {
              ...m,
              content: replyText,
              parts: nextParts,
              reasoning: res.reasoning || m.reasoning,
              model: res.model,
              turnMs: res.turnMs ?? Math.max(0, Date.now() - m.createdAt),
              toolSteps: finalToolMap.size > 0 ? Array.from(finalToolMap.values()) : m.toolSteps,
              proposal,
              question: res.question ?? m.question,
            };
          }),
        );
        gotTerminal = true;
        markSynced(res.sessionRevision);
      } else if (eventName === 'stopped') {
        gotTerminal = true;
        stream.outcome = '已取消';
        if (isActive()) setOutcome('已取消');
        if (!parsed?.receivedAny) {
          updateStreamMessages((prev) => prev.filter((m) => m.id !== assistantId));
        } else {
          finalizeRunningSteps('已手动停止');
        }
        markSynced(parsed?.sessionRevision);
      } else if (eventName === 'error') {
        gotTerminal = true;
        stream.outcome = '执行失败';
        if (isActive()) setOutcome('执行失败');
        finalizeRunningSteps('执行中断');
        appendErrorToAssistant(parsed?.error || 'AI 生成失败');
        markSynced(parsed?.sessionRevision);
      }
    };

    const waitBeforeReconnect = (ms: number) =>
      new Promise<void>((resolve) => {
        if (controller.signal.aborted) { resolve(); return; }
        let timer = 0;
        const done = () => {
          window.clearTimeout(timer);
          controller.signal.removeEventListener('abort', done);
          document.removeEventListener('visibilitychange', onVis);
          window.removeEventListener('online', done);
          resolve();
        };
        const onVis = () => {
          if (document.visibilityState !== 'hidden') done();
        };
        controller.signal.addEventListener('abort', done, { once: true });
        document.addEventListener('visibilitychange', onVis);
        window.addEventListener('online', done, { once: true });
        timer = window.setTimeout(() => {
          if (document.visibilityState === 'hidden') return; // keep waiting until tab is visible
          done();
        }, ms);
      });

    try {
      const maxRetries = 8;
      for (let attempt = 0; !gotTerminal && !controller.signal.aborted; attempt++) {
        try {
          const response = await fetch(
            `/api/v1/plugins/${encodeURIComponent(scope)}/ai-sessions/${encodeURIComponent(sid)}/stream?after=${lastSeq}`,
            {
              method: 'GET',
              credentials: 'same-origin',
              headers: { Accept: 'text/event-stream' },
              signal: controller.signal,
            },
          );
          if (response.status === 401) {
            window.dispatchEvent(new Event('autohub:unauthorized'));
            return;
          }
          if (response.status === 404) {
            // Run already finished and was evicted from server hub; reload authoritative DB state.
            needReloadOnSync = true;
            break;
          }
          if (!response.ok || !response.body) {
            if (attempt >= maxRetries) {
              needReloadOnSync = true;
              break;
            }
            await waitBeforeReconnect(Math.min(5000, 1000 * (attempt + 1)));
            continue;
          }
          await readAssistantStream(response.body, handleEventBlock, controller.signal);
        } catch (err) {
          if ((err as Error).name === 'AbortError' || controller.signal.aborted) {
            return;
          }
          if (attempt >= maxRetries) {
            needReloadOnSync = true;
            break;
          }
          await waitBeforeReconnect(Math.min(5000, 1000 * (attempt + 1)));
          continue;
        }
        if (!gotTerminal && !controller.signal.aborted) {
          if (attempt >= maxRetries) {
            needReloadOnSync = true;
            break;
          }
          await waitBeforeReconnect(Math.min(5000, 1000 * (attempt + 1)));
        }
      }
    } finally {
      flushText();
      if (bgStreamsRef.current.get(sid) === stream) {
        bgStreamsRef.current.delete(sid);
        syncStreamingIds();
      }
      setSessions((prev) => prev.map((s) => (s.id === sid ? { ...s, running: false, updatedAt: new Date().toISOString() } : s)));
      if (isActive()) {
        if (activeTask.current === taskId) activeTask.current = '';
        setLoading(false);
        setStreamingId(null);
        setStreamingStage('');
        if (needReloadOnSync || (!gotTerminal && !controller.signal.aborted)) {
          void loadServerThread(scope, sid);
        }
      }
    }
  };

  const sendHistory = async (
    historyMessages: ChatMessage[],
    action?: SlashActionKey,
    imageBase64?: string,
  ) => {
    let sid = activeSessionRef.current;
    if (!sid) {
      sid = makeMessageId();
      activeSessionRef.current = sid;
      setActiveSessionId(sid);
      writeActiveSessionId(scopeKey, sid);
      const now = new Date().toISOString();
      const title = deriveSessionTitle(historyMessages);
      setSessions((prev) =>
        prev.some((s) => s.id === sid)
          ? prev
          : [
              {
                id: sid,
                title,
                messageCount: historyMessages.length,
                revision: 0,
                running: Boolean(serverScopeId),
                createdAt: now,
                updatedAt: now,
              },
              ...prev,
            ],
      );
    }
    if (busyTask || bgStreamsRef.current.has(sid)) return;
    autoScrollRef.current = true;
    setShowScrollBottom(false);

    const assistantId = makeMessageId();
    const taskId = saved && revision > 0 ? assistantId : '';
    const lastUser = [...historyMessages].reverse().find(m => m.role === 'user');
    const freshPNG = !lastUser?.attachmentId && imageBase64 && original.current?.preview === imageBase64 ? original.current.png : '';
    const initialAssistantMsg: ChatMessage = {
      id: assistantId,
      role: 'assistant',
      content: '',
      parts: [],
      createdAt: Date.now(),
    };

    if (serverScopeId) {
      const targetSyncState = syncState.current;
      const targetCompact = compact;
      setLoading(true);
      setStreamingId(assistantId);
      setStreamingStage('');
      setError('');
      setMessages([...historyMessages, initialAssistantMsg]);
      const outgoing = applies(targetCompact, memoryPlugin, historyMessages)
        ? [{ role: 'user' as const, content: '历史进度摘要（以最新要求为准）\n' + targetCompact.summary, proposal: undefined }, ...historyMessages.slice(targetCompact.prefix.length)]
        : historyMessages;
      const historyPayload = outgoing.slice(-60).map((m) => ({
        role: m.role,
        content: m.proposal?.summary ? `${m.content}\n[已提供修改方案：${m.proposal.summary}]` : m.content,
      }));
      const threadPayload = stripHeavyFields(historyMessages);
      const currentMeta = sessions.find((s) => s.id === sid);
      const titleHint = currentMeta?.title && currentMeta.title !== DEFAULT_SESSION_TITLE
        ? currentMeta.title
        : deriveSessionTitle(historyMessages);
      try {
        const started = await api<{ sessionId: string; assistantId: string; revision: number; running: boolean }>(
          `/plugins/${encodeURIComponent(serverScopeId)}/ai-sessions/${encodeURIComponent(sid)}/runs`,
          json('POST', {
            taskId,
            revision,
            globalSearch,
            pluginIds: selectedPlugins,
            originalPNG: freshPNG,
            attachmentID: lastUser?.attachmentId,
            configId: configId ?? '',
            messages: historyPayload,
            threadMessages: threadPayload,
            assistantId,
            title: titleHint,
            compact: persistSummary(targetCompact, serverScopeId, historyMessages, threadPayload),
            graph,
            imageBase64: imageBase64 ?? '',
            editTargets: editTargets.map(({ id, scope }) => ({ id, scope: scope || '' })),
            selectedNodeId: selectedNodeId ?? '',
            readOnly: effectiveReadOnly,
            deviceId: deviceIds[0] ?? '',
            deviceIds,
            allowDeviceControl: Boolean(hasDevice && allowControl && !effectiveReadOnly),
            allowShell: Boolean(hasDevice && allowShell && !effectiveReadOnly),
            allowUpstreamWrite: Boolean(onSynced && liveSyncRef.current && !effectiveReadOnly && !editTargets.length),
            allowSandbox: Boolean(allowSandbox && !effectiveReadOnly),
            action: action ?? '',
          }),
        );
        await subscribeServerSession(
          serverScopeId,
          sid,
          started.assistantId || assistantId,
          0,
          [...historyMessages, { ...initialAssistantMsg, id: started.assistantId || assistantId }],
          started.revision ?? 1,
          taskId,
          { syncStateOverride: targetSyncState, compactOverride: targetCompact },
        );
      } catch (err) {
        const errText = (err as Error).message || 'AI 会话启动失败';
        if (activeSessionRef.current === sid) {
          setLoading(false);
          setStreamingId(null);
          setMessages([
            ...historyMessages,
            { ...initialAssistantMsg, content: errText, parts: [{ type: 'text', text: errText }] },
          ]);
        }
      }
      return;
    }

    const controller = new AbortController();
    const stream: ActiveSessionStream = {
      sessionId: sid,
      scope: serverScopeId,
      scopeKey,
      controller,
      assistantId,
      taskId,
      syncState: syncState.current,
      compact,
      messages: [...historyMessages, initialAssistantMsg],
      tasks: [],
      completed: [],
      stage: '',
      progress: undefined,
      retries: 0,
      outcome: '',
      error: '',
    };
    bgStreamsRef.current.set(sid, stream);
    syncStreamingIds();

    const isActive = () => activeSessionRef.current === sid;
    const updateStreamMessages = (updater: (prev: ChatMessage[]) => ChatMessage[]) => {
      stream.messages = updater(stream.messages);
      if (isActive()) setMessages(stream.messages);
    };
    const appendErrorToAssistant = (errText: string) => {
      const note = errText.trim();
      if (!note) return;
      updateStreamMessages((prev) =>
        prev.map((m) => {
          if (m.id !== assistantId) return m;
          const nextContent = m.content ? `${m.content}\n\n${note}` : note;
          return {
            ...m,
            content: nextContent,
            parts: [...(m.parts ?? []), { type: 'text', text: note }],
          };
        }),
      );
    };

    setProgress(undefined); setRetries(0); setTaskNotice('');
    activeTask.current = taskId;
    if (taskId) sessionStorage.setItem(taskKey, taskId);
    setSnapshot(undefined);
    setTasks([]);
    setCompleted([]);
    setLoading(true);
    setOutcome('');
    setStreamingId(assistantId);
    setStreamingStage('');
    setError('');
    setMessages(stream.messages);

    // Timings reflect the events observed by this client, excluding gaps between reasoning phases.
    const toolStarts = new Map<string, number>();
    let reasoningStart: number | undefined;
    let reasoningMs = 0;
    const finishReasoning = () => {
      if (reasoningStart == null) return;
      reasoningMs += performance.now() - reasoningStart;
      reasoningStart = undefined;
      const duration = Math.round(reasoningMs);
      updateStreamMessages(prev => prev.map(m => m.id === assistantId ? {...m, reasoningMs: duration} : m));
    };
    let receivedAnyData = false;
    let finished = false;
    let undoRecordedForTurn = false;
    let syncedLiveThisTurn = false;

    let pendingText = '';
    let frame = 0;
    const flushText = () => {
      cancelAnimationFrame(frame);
      frame = 0;
      if (!pendingText) return;
      const chunk = pendingText;
      pendingText = '';
      updateStreamMessages(prev => prev.map(m => m.id === assistantId
        ? { ...m, content: m.content + chunk, parts: appendTextPart(m.parts, chunk) }
        : m));
    };
    const applyFinalResult = (res: AssistResponse) => {
      finished = true;
      stream.outcome = res.question ? '等待输入' : res.workflow && !res.valid ? '待修正' : '已完成';
      if (isActive()) setOutcome(stream.outcome);
      if (activeTask.current === taskId) forgetTask();
      const replyText = (res.reply || res.summary || '已收到你的消息。').trim();
      const proposal: ChatProposal | undefined = res.workflow
        ? {
            summary: res.summary || '已生成工作流修改方案',
            changes:nodeChanges(graphNow.current,res.workflow),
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

      updateStreamMessages((prev) =>
        prev.map((m) => {
          if (m.id !== assistantId) return m;
          let nextParts: ChatPart[] = (m.parts ?? [])
            .map((p): ChatPart => {
              if (p.type === 'tool') {
                return { type: 'tool', step: { ...p.step, status: 'done', ...finalToolMap.get(p.step.id) } };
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
          } else if (nextParts[nextParts.length - 1].type === 'tool' && replyText) {
            const prefix = nextParts.flatMap(p => p.type === 'text' ? [p.text] : []).join('\n\n');
            const tail = replyText.startsWith(prefix) ? replyText.slice(prefix.length).trim() : replyText;
            if (tail) nextParts.push({ type: 'text', text: tail });
          }

          return {
            ...m,
            content: replyText,
            parts: nextParts,
            reasoning: res.reasoning || m.reasoning,
            model: res.model,
            turnMs: res.turnMs ?? Math.max(0, Date.now() - m.createdAt),
            toolSteps: finalToolMap.size > 0 ? Array.from(finalToolMap.values()) : m.toolSteps,
            proposal,
            question: res.question ?? m.question,
          };
        }),
      );
    };

    try {
      const outgoing = applies(compact,memoryPlugin,historyMessages) ?
        [{role:'user' as const,content:'历史进度摘要（以最新要求为准）\n'+compact.summary,proposal:undefined},...historyMessages.slice(compact.prefix.length)] : historyMessages;
      const historyPayload = outgoing.slice(-60).map((m) => ({
        role: m.role,
        content: m.proposal?.summary
          ? `${m.content}\n[已提供修改方案：${m.proposal.summary}]`
          : m.content,
      }));
      const effectivePluginId = saved && pluginId.trim() ? pluginId.trim() : '_global';
      const response = await fetch(`/api/v1/plugins/${encodeURIComponent(effectivePluginId)}/ai-assist`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
          'Content-Type': 'application/json',
          Accept: 'text/event-stream',
        },
        body: JSON.stringify({
          taskId, revision, globalSearch,
          pluginIds: selectedPlugins,
          originalPNG: freshPNG, attachmentID: lastUser?.attachmentId, confirmed: false,
          configId: configId ?? '',
          messages: historyPayload,
          graph,
          imageBase64: imageBase64 ?? '',
          editTargets:editTargets.map(({id,scope})=>({id,scope:scope||''})),
          selectedNodeId: selectedNodeId ?? '',
          readOnly: effectiveReadOnly,
          stream: true,
          deviceId: deviceIds[0] ?? '',
          deviceIds,
          allowDeviceControl: Boolean(hasDevice && allowControl && !effectiveReadOnly),
          allowShell: Boolean(hasDevice && allowShell && !effectiveReadOnly),
          allowUpstreamWrite: Boolean(onSynced && liveSyncRef.current && !effectiveReadOnly && !editTargets.length),
          allowSandbox: Boolean(allowSandbox && !effectiveReadOnly),
          action: action ?? '',
        }),
        signal: controller.signal,
      });

      if (!response.ok) {
        if (activeTask.current === taskId) forgetTask();
        if (response.status === 401) {
          window.dispatchEvent(new Event('autohub:unauthorized'));
        }
        const body = await response.json().catch(() => undefined) as { error?: string } | undefined;
        throw new Error(body?.error ?? `请求失败（${response.status}）`);
      }

      if (freshPNG && taskId && lastUser) {
        updateStreamMessages(prev => prev.map(m => m.id === lastUser.id ? { ...m, attachmentId: taskId } : m));
      }
      const contentType = (response.headers.get('Content-Type') ?? '').toLowerCase();
      if (!contentType.includes('text/event-stream') || !response.body) {
        const res = (await response.json()) as AssistResponse;
        applyFinalResult(res);
        return;
      }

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
        if (eventName !== 'delta') flushText();
        if (eventName === 'context') { stream.progress = parsed; if (isActive()) setProgress(parsed); return; }
        if (eventName === 'retry') { stream.retries += 1; if (isActive()) setRetries(stream.retries); return; }
        if (eventName === 'review') return;
        if (eventName === 'tasks') {
          stream.tasks = parsed.tasks ?? [];
          stream.completed = parsed.completed ?? [];
          if (isActive()) { setTasks(stream.tasks); setCompleted(stream.completed); }
          return;
        }
        if (eventName === 'upstream_synced') { onSyncedRef.current?.(parsed); return; }
        if (eventName === 'resources') { onResources(parsed.revision, parsed.images); return; }
        if (eventName === 'reasoning') reasoningStart ??= performance.now();
        else if (eventName !== 'status') finishReasoning();
        if (eventName === 'delta' && typeof parsed.text === 'string' && parsed.text) {
          receivedAnyData = true;
          stream.stage = '';
          if (isActive()) setStreamingStage('');
          pendingText += parsed.text;
          if (!frame) frame = requestAnimationFrame(flushText);
        } else if (eventName === 'reasoning' && typeof parsed.text === 'string' && parsed.text) {
          receivedAnyData = true;
          updateStreamMessages((prev) =>
            prev.map((m) =>
              m.id === assistantId ? { ...m, reasoning: (m.reasoning ?? '') + parsed.text } : m,
            ),
          );
        } else if (eventName === 'status' && typeof parsed.stage === 'string') {
          stream.stage = parsed.stage;
          if (isActive()) setStreamingStage(parsed.stage);
        } else if (eventName === 'tool_call' && parsed?.id) {
          receivedAnyData = true;
          stream.stage = '';
          if (isActive()) setStreamingStage('');
          toolStarts.set(parsed.id, performance.now());
          const startedAt = typeof parsed.startedAt === 'number' && parsed.startedAt > 0 ? parsed.startedAt : Date.now();
          const step: ToolStep = {
            id: parsed.id,
            tool: parsed.tool,
            label: parsed.label || parsed.tool,
            status: 'running',
            startedAt,
          };
          updateStreamMessages((prev) =>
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
          const start = toolStarts.get(parsed.id);
          const durationMs = typeof parsed.durationMs === 'number' && parsed.durationMs > 0
            ? parsed.durationMs
            : start == null ? undefined : Math.round(performance.now() - start);
          toolStarts.delete(parsed.id);
          receivedAnyData = true;
          updateStreamMessages((prev) =>
            prev.map((m) => {
              if (m.id !== assistantId) return m;
              const patchStep = (s: ToolStep): ToolStep =>
                s.id === parsed.id
                  ? {
                      ...s,
                      status: 'done',
                      durationMs,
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
          if (liveSyncRef.current && !effectiveReadOnly && !readOnlyNow.current) {
            onApplyRef.current(scopedProposal(wf), { recordUndo: !undoRecordedForTurn });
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
          updateStreamMessages((prev) =>
            prev.map((m) => (m.id === assistantId ? { ...m, proposal: liveProposal } : m)),
          );
        } else if (eventName === 'ask_user' && parsed?.question) {
          receivedAnyData = true;
          const q = parsed as ChatQuestion;
          updateStreamMessages((prev) =>
            prev.map((m) => (m.id === assistantId ? { ...m, question: q } : m)),
          );
        } else if (eventName === 'done') {
          applyFinalResult(parsed as AssistResponse);
        } else if (eventName === 'error') {
          throw new Error(parsed.error || 'AI 生成失败');
        }
      };

      await readAssistantStream(response.body, handleEventBlock, controller.signal);
      const finalizeRunningSteps = (reason: string) => {
        updateStreamMessages((prev) =>
          prev.map((m) => {
            if (m.id !== assistantId) return m;
            const patchStep = (s: ToolStep): ToolStep =>
              s.status === 'running' ? { ...s, status: 'done', ok: false, summary: s.summary || reason } : s;
            return {
              ...m,
              toolSteps: m.toolSteps?.map(patchStep),
              parts: m.parts?.map((p) => (p.type === 'tool' ? { type: 'tool', step: patchStep(p.step) } : p)),
            };
          }),
        );
      };

      if (!finished) {
        stream.outcome = '连接中断';
        if (isActive()) setOutcome('连接中断');
        if (receivedAnyData) {
          finalizeRunningSteps('连接已中断');
        }
        appendErrorToAssistant('连接已中断，未收到最终结果。');
      }
    } catch (err) {
      const finalizeRunningSteps = (reason: string) => {
        updateStreamMessages((prev) =>
          prev.map((m) => {
            if (m.id !== assistantId) return m;
            const patchStep = (s: ToolStep): ToolStep =>
              s.status === 'running' ? { ...s, status: 'done', ok: false, summary: s.summary || reason } : s;
            return {
              ...m,
              toolSteps: m.toolSteps?.map(patchStep),
              parts: m.parts?.map((p) => (p.type === 'tool' ? { type: 'tool', step: patchStep(p.step) } : p)),
            };
          }),
        );
      };
      const isAbort = (err as Error).name === 'AbortError';
      stream.outcome = isAbort ? '已取消' : '执行失败';
      if (isActive()) setOutcome(stream.outcome);
      if (isAbort) {
        if (!receivedAnyData) {
          updateStreamMessages((prev) => prev.filter((m) => m.id !== assistantId));
        } else {
          finalizeRunningSteps('已手动停止');
        }
        return;
      }
      if (receivedAnyData) {
        finalizeRunningSteps('执行中断');
      }
      appendErrorToAssistant((err as Error).message || 'AI 生成失败');
    } finally {
      flushText();
      if (bgStreamsRef.current.get(sid) === stream) {
        bgStreamsRef.current.delete(sid);
        syncStreamingIds();
      }
      if (isActive()) {
        setLoading(false);
        setStreamingId(null);
        setStreamingStage('');
      } else {
        void persistBackgroundSession(stream);
      }
    }
  };

  const selectSlashAction = (actionKey: SlashActionKey) => {
    if (actionKey === 'compact' || actionKey === 'context') {
      setContextTab(actionKey);setContextFocus('');setInput('');setCommandsOpen(false);return;
    }
    setSelectedAction(actionKey);
    setCommandsOpen(false);
    if (slashQuery !== null) {
      setInput('');
    }
  };

  function removeAttachment() {
    attachmentVersion.current++;
    setReadingImage(false);
    setAttachedImage(undefined);
    original.current=undefined;
  }

  const handleAttachFile = async (file: File) => {
    if (!file.type.startsWith('image/')) {
      message.warning('仅支持上传图片文件');
      return;
    }
    const version = ++attachmentVersion.current;
    setReadingImage(true);
    try {
      const png = await originalPng(file);
      if (version !== attachmentVersion.current) return;
      const dataUrl = await compressImageFileToDataURL(file);
      if (version !== attachmentVersion.current) return;
      original.current = { preview: dataUrl, png };
      setAttachedImage(dataUrl);
    } catch (err) {
      if (version === attachmentVersion.current) message.error(err instanceof Error ? err.message : '读取图片失败');
    } finally {
      if (version === attachmentVersion.current) setReadingImage(false);
    }
  };

  const handlePaste = (e: ClipboardEvent<HTMLTextAreaElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    for (const item of Array.from(items)) {
      if (item.type.startsWith('image/')) {
        const file = item.getAsFile();
        if (file) {
          e.preventDefault();
          void handleAttachFile(file);
          return;
        }
      }
    }
  };

  const handleSend = async () => {
    if (generating) {
      if (canAppend) await controlTask('input');
      return;
    }
    if (readingImage) return;
    const rawText = input.trim();
    const local = /^\/(compact|context)(?:\s+(.*))?$/s.exec(rawText);
    if (local) {setContextTab(local[1]==='compact'?'compact':'context');setContextFocus(local[2] ?? '');setInput('');return;}
    const imgToSend = attachedImage;
    if (busyTask) return;
    if ((!rawText && !selectedAction && !imgToSend) || loading) return;

    const extracted = extractLeadingSlashAction(rawText);
    const effectiveAction = selectedAction ?? extracted.action;
    const effectiveText = extracted.action
      ? (extracted.rest || `/${extracted.action}`)
      : (rawText || '请结合这张截图帮我分析当前页面并给出流程建议。');
    const mentioned = resolveMentionedNodes(effectiveText);

    const userMsg: ChatMessage = {
      id: makeMessageId(),
      role: 'user',
      content: mentioned.length ? effectiveText + '\n\n引用节点（流程、编号、名称）：' + JSON.stringify(mentioned) : effectiveText,
      action: effectiveAction,
      imageBase64: imgToSend,
      createdAt: Date.now(),
    };
    const nextMessages = [...messages, userMsg];
    setMessages(nextMessages);
    setInput('');
    inputHistory.current = null;
    setAttachedImage(undefined);
    setSelectedAction(undefined);
    setCommandsOpen(false);
    setMentionOpen(false);
    await sendHistory(nextMessages, effectiveAction, imgToSend);
  };

  const autoStartConsumedRef = useRef<string>('');
  useEffect(() => {
    if (!open || !autoStartPrompt?.key || !autoStartPrompt.text.trim()) return;
    if (autoStartConsumedRef.current === autoStartPrompt.key) return;
    if (serverScopeId && (sessionsLoading || serverHydratedKeyRef.current !== scopeKey)) return;
    if (generating || busyTask) return;
    autoStartConsumedRef.current = autoStartPrompt.key;
    handleNewSession();
    const userMsg: ChatMessage = {
      id: makeMessageId(),
      role: 'user',
      content: autoStartPrompt.text.trim(),
      createdAt: Date.now(),
    };
    setMessages([userMsg]);
    onAutoStartConsumed?.();
    void sendHistory([userMsg]);
  }, [open, autoStartPrompt, serverScopeId, scopeKey, sessionsLoading, generating, busyTask]);

  const handleStop = async () => {
    const sid = activeSessionRef.current;
    const activeStream = sid ? bgStreamsRef.current.get(sid) : undefined;
    if (serverScopeId && sid && (activeStream?.serverManaged || loading)) {
      try {
        await api(`/plugins/${encodeURIComponent(serverScopeId)}/ai-sessions/${encodeURIComponent(sid)}/stop`, { method: 'POST' });
        return;
      } catch {
        message.warning('停止请求未确认，请检查会话状态');
        return;
      }
    }
    const id = activeTask.current;
    if (!id) { activeStream?.controller.abort(); return; }
    // A stop click can precede the response headers for a large attachment.
    for (let attempt = 0; attempt < 5 && activeTask.current === id; attempt++) {
      try {
        await api(taskURL + encodeURIComponent(id), { method: 'DELETE' });
        return;
      } catch {
        await new Promise(resolve => setTimeout(resolve, 250 * 2 ** attempt));
      }
    }
    if (activeTask.current === id) message.warning('停止请求未确认，请检查任务状态');
  };

  const handleClear = () => {
    if (loading || busyTask) return;
    forgetTask(); setTasks([]); removeAttachment();
    const activeStream = activeSessionRef.current ? bgStreamsRef.current.get(activeSessionRef.current) : undefined;
    activeStream?.controller.abort();
    setCompact(undefined);
    setMessages([]);
    setError('');
    setEditingMsgId(null);
    setEditingDraft('');
    if (serverScopeId && activeSessionRef.current && serverHydratedKeyRef.current === scopeKey) {
      writeSession(serverScopeId, activeSessionRef.current, []);
    }
  };

  const getMessagePlainText = (msg: ChatMessage): string => {
    if (msg.role === 'assistant' && msg.parts && msg.parts.length > 0) {
      const joined = msg.parts
        .filter((p): p is { type: 'text'; text: string } => p.type === 'text' && p.text.trim().length > 0)
        .map((p) => p.text)
        .join('\n\n')
        .trim();
      if (joined) return joined;
    }
    return msg.content;
  };

  const handleCopyMessage = async (msg: ChatMessage) => {
    const text = getMessagePlainText(msg).trim();
    if (!text) {
      message.info('该消息暂无可复制的文本');
      return;
    }
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
      } else {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        document.body.removeChild(ta);
      }
      message.success('已复制消息内容');
    } catch {
      message.error('复制失败，请手动选中复制');
    }
  };

  const handleStartEdit = (msg: ChatMessage) => {
    if (loading) return;
    setEditingMsgId(msg.id);
    setEditingDraft(getMessagePlainText(msg));
  };

  const handleCancelEdit = () => {
    setEditingMsgId(null);
    setEditingDraft('');
  };

  const handleSaveEdit = async (msgId: string, resend: boolean) => {
    if (loading) return;
    const trimmed = editingDraft.trim();
    if (!trimmed) {
      message.warning('消息内容不能为空');
      return;
    }
    const idx = messages.findIndex((m) => m.id === msgId);
    if (idx < 0) return;
    const target = messages[idx];
    setEditingMsgId(null);
    setEditingDraft('');
    setError('');

    if (target.role === 'user') {
      const updatedUser: ChatMessage = { ...target, content: trimmed };
      if (resend) {
        const nextMessages = [...messages.slice(0, idx), updatedUser];
        setMessages(nextMessages);
        await sendHistory(nextMessages, updatedUser.action, updatedUser.imageBase64);
      } else {
        setMessages((prev) => prev.map((m) => (m.id === msgId ? updatedUser : m)));
        message.success('已保存修改');
      }
      return;
    }

    // Keep tools anchored between the edited stages. When the user rewrites
    // the entire reply, retain the tool history without guessing new boundaries.
    const original = resolveRenderParts(target);
    const toolParts = original.filter(p => p.type === 'tool');
    const paragraphs = trimmed.split('\n\n');
    const sizes = original.flatMap(p => p.type === 'text' ? [p.text.split('\n\n').length] : []);
    const preserveStages = sizes.reduce((sum, n) => sum + n, 0) === paragraphs.length;
    let offset = 0;
    const editedParts: ChatPart[] = preserveStages ? original.map(p => {
      if (p.type === 'tool') return p;
      const start = offset;
      offset += p.text.split('\n\n').length;
      return { type: 'text', text: paragraphs.slice(start, offset).join('\n\n') };
    }) : [...toolParts, {type: 'text', text: trimmed}];
    const updatedAssistant: ChatMessage = {
      ...target,
      content: trimmed,
      parts: editedParts,
    };
    setMessages((prev) => prev.map((m) => (m.id === msgId ? updatedAssistant : m)));
    message.success('已保存修改');
  };

  const handleDeleteMessage = (msgId: string, cascade: boolean) => {
    if (loading) return;
    const idx = messages.findIndex((m) => m.id === msgId);
    if (idx < 0) return;
    const nextMessages = cascade ? messages.slice(0, idx) : messages.filter((m) => m.id !== msgId);
    setMessages(nextMessages);
    setError('');
    if (editingMsgId && !nextMessages.some((m) => m.id === editingMsgId)) {
      setEditingMsgId(null);
      setEditingDraft('');
    }
    message.success(cascade ? '已删除该条及之后的全部消息' : '已删除该条消息');
  };

  const handleRegenerate = async (msgId: string) => {
    if (loading) return;
    const idx = messages.findIndex((m) => m.id === msgId);
    if (idx < 0) return;
    const prefix = messages.slice(0, idx);
    const lastUser = [...prefix].reverse().find((m) => m.role === 'user');
    if (!lastUser) {
      message.warning('该消息前没有用户提问，无法重新生成');
      return;
    }
    setEditingMsgId(null);
    setEditingDraft('');
    setError('');
    setMessages(prefix);
    await sendHistory(prefix, lastUser.action, lastUser.imageBase64);
  };

  const handleApplyProposal = (msgId: string, proposal: ChatProposal) => {
    if (readOnlyNow.current) return;
    onApply(scopedProposal(proposal.workflow), { recordUndo: true });
    setMessages((prev) =>
      prev.map((m) =>
        m.id === msgId && m.proposal
          ? { ...m, proposal: { ...m.proposal, applied: true } }
          : m,
      ),
    );
    message.success('已应用到画布（可按 Ctrl+Z 撤销，也可继续对话微调）');
  };

  const handleAnswerQuestion = async (msgId: string, answer: string) => {
    const trimmed = answer.trim();
    if (!trimmed || loading) return;
    const lastUser = [...messages].reverse().find((m) => m.role === 'user');
    const updatedHistory = messages.map((m) =>
      m.id === msgId && m.question ? { ...m, question: { ...m.question, answered: trimmed } } : m,
    );
    const userMsg: ChatMessage = {
      id: makeMessageId(),
      role: 'user',
      content: trimmed,
      action: lastUser?.action,
      createdAt: Date.now(),
    };
    const nextMessages = [...updatedHistory, userMsg];
    setMessages(nextMessages);
    await sendHistory(nextMessages, lastUser?.action);
  };

  const handleKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (mentionMenuOpen) {
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setMentionActiveIdx((prev) => (prev + 1) % filteredMentions.length);
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        setMentionActiveIdx((prev) => (prev - 1 + filteredMentions.length) % filteredMentions.length);
        return;
      }
      if ((e.key === 'Enter' || e.key === 'Tab') && !e.nativeEvent.isComposing) {
        e.preventDefault();
        insertMention(filteredMentions[mentionActiveIdx] ?? filteredMentions[0]);
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setMentionOpen(false);
        return;
      }
    }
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
        selectSlashAction((filteredActions[slashActiveIdx] ?? filteredActions[0]).key);
        return;
      }
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setCommandsOpen(false);
        return;
      }
    }
    if ((e.key === 'ArrowUp' || e.key === 'ArrowDown') && !e.nativeEvent.isComposing &&
        !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey && !slashMenuOpen && !mentionMenuOpen) {
      const field = e.currentTarget;
      const up = e.key === 'ArrowUp';
      if (field.selectionStart !== field.selectionEnd) return;
      if (up ? input.slice(0,field.selectionStart).includes('\n') : input.slice(field.selectionEnd).includes('\n')) return;
      if (!inputHistory.current) {
        if (!up) return;
        const items = messages.filter(m=>m.role==='user' && m.content.trim()).map(m=>m.content);
        if (!items.length) return;
        inputHistory.current = {draft:input,items,index:items.length};
      }
      e.preventDefault();
      const history = inputHistory.current;
      history.index = Math.max(0,history.index + (up ? -1 : 1));
      const next = history.items[history.index] ?? history.draft;
      if (history.index === history.items.length) inputHistory.current = null;
      setInput(next);
      requestAnimationFrame(() => {
        if (field.value === next) field.setSelectionRange(next.length, next.length);
      });
      return;
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      void handleSend();
    }
  };

  const activeActionMeta = selectedAction
    ? SLASH_ACTIONS.find((a) => a.key === selectedAction)
    : undefined;

  // listAIConfigs is ordered by default, then updated_at, as in resolveAIConfig.
  const nextModel = configId ? configs.find(c => c.id === configId)
    : ((hasDevice || attachedImage) && configs.find(c => c.vision)) || configs[0];
  const nextWindow = nextModel ? nextModel.contextWindow || 65536 : undefined;
  const usageWindow = generating ? progress?.Window : nextWindow ?? progress?.Window;
  const usagePercent = progress?.Window && usageWindow ? Math.min(100, Math.round(100 * progress.Tokens / usageWindow)) : undefined;
  const responsiveDrawer = useResponsiveAIDrawer();
  const effectiveMode: PanelDisplayMode = responsiveDrawer.fullscreen ? 'right' : displayMode;
  const themeVars = {
    '--ai-chat-user-bg': token.colorPrimary,
    '--ai-chat-user-text': token.colorTextLightSolid,
    '--ai-chat-assistant-bg': token.colorFillAlter,
    '--ai-chat-card-bg': token.colorBgContainer,
    '--ai-chat-code-bg': token.colorFillTertiary,
    '--ai-chat-border': token.colorBorderSecondary,
    '--ai-chat-muted': token.colorTextSecondary,
    '--ai-kb-inset': `${responsiveDrawer.keyboardInset}px`,
  } as CSSProperties;

  const startDrawerResize = (edge: 'left' | 'right') => (e: ReactMouseEvent) => {
    e.preventDefault();
    const startX = e.clientX;
    const startW = panelWidth;
    let latest = startW;
    document.body.style.userSelect = 'none';
    document.body.style.cursor = 'col-resize';
    const onMove = (ev: MouseEvent) => {
      const delta = edge === 'left' ? startX - ev.clientX : ev.clientX - startX;
      const maxW = Math.max(360, Math.min(960, Math.round(window.innerWidth * 0.78)));
      latest = Math.max(340, Math.min(maxW, startW + delta));
      setPanelWidth(latest);
    };
    const onUp = () => {
      document.body.style.userSelect = '';
      document.body.style.cursor = '';
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      try { window.localStorage.setItem(PANEL_WIDTH_KEY, String(latest)); } catch { /* ignore */ }
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  const startFloatDrag = (e: ReactMouseEvent) => {
    if ((e.target as HTMLElement).closest('button, input, .ant-select, .ant-popover')) return;
    e.preventDefault();
    const startX = e.clientX;
    const startY = e.clientY;
    const orig = { ...floatRect };
    let latest = orig;
    document.body.style.userSelect = 'none';
    const onMove = (ev: MouseEvent) => {
      const nx = Math.max(8, Math.min(window.innerWidth - orig.width - 8, orig.x + ev.clientX - startX));
      const ny = Math.max(8, Math.min(window.innerHeight - 64, orig.y + ev.clientY - startY));
      latest = { ...orig, x: nx, y: ny };
      setFloatRect(latest);
    };
    const onUp = () => {
      document.body.style.userSelect = '';
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      try { window.localStorage.setItem(FLOAT_RECT_KEY, JSON.stringify(latest)); } catch { /* ignore */ }
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  const startFloatResize = (e: ReactMouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    const startX = e.clientX;
    const startY = e.clientY;
    const orig = { ...floatRect };
    let latest = orig;
    document.body.style.userSelect = 'none';
    document.body.style.cursor = 'nwse-resize';
    const onMove = (ev: MouseEvent) => {
      const maxW = Math.max(360, window.innerWidth - orig.x - 8);
      const maxH = Math.max(380, window.innerHeight - orig.y - 8);
      latest = {
        ...orig,
        width: Math.max(360, Math.min(maxW, orig.width + ev.clientX - startX)),
        height: Math.max(380, Math.min(maxH, orig.height + ev.clientY - startY)),
      };
      setFloatRect(latest);
    };
    const onUp = () => {
      document.body.style.userSelect = '';
      document.body.style.cursor = '';
      window.removeEventListener('mousemove', onMove);
      window.removeEventListener('mouseup', onUp);
      try { window.localStorage.setItem(FLOAT_RECT_KEY, JSON.stringify(latest)); } catch { /* ignore */ }
    };
    window.addEventListener('mousemove', onMove);
    window.addEventListener('mouseup', onUp);
  };

  // The plan supplies one-based completed indices, but no active index.
  const currentIndex = tasks.findIndex((_, i) => !completed.includes(i + 1));
  const showQueue = jobs.active.length > 0 || generating && tasks.length > 0;

  const displayModeMenu: MenuProps = {
    selectedKeys: [effectiveMode],
    items: [
      { key: 'right', icon: <BorderRightOutlined />, label: '右侧抽屉', onClick: () => updateDisplayMode('right') },
      { key: 'left', icon: <BorderLeftOutlined />, label: '左侧抽屉', onClick: () => updateDisplayMode('left') },
      { key: 'float', icon: <BlockOutlined />, label: '悬浮窗口', onClick: () => updateDisplayMode('float') },
    ],
  };

  const panelExtra = (
    <Space size={4}>
      <Space size={2}>
        {<Popover trigger="click" open={jobs.historyOpen} onOpenChange={jobs.setHistoryOpen} content={jobs.history}><Button size="small" type="text" icon={<HistoryOutlined />} aria-label="后台任务" title="后台任务" /></Popover>}
        <Tooltip title="新建对话">
          <Button
            size="small"
            type="text"
            aria-label="新建对话"
            icon={<PlusOutlined />}
            onClick={handleNewSession}
          />
        </Tooltip>
        <Popover
          trigger="click"
          placement="bottomRight"
          open={sessionsOpen}
          onOpenChange={(next) => {
            setSessionsOpen(next);
            if (!next) {
              setRenamingSessionId(null);
            } else if (serverScopeId) {
              api<{ sessions?: ChatSessionMeta[] }>(`/plugins/${encodeURIComponent(serverScopeId)}/ai-sessions`)
                .then((res) => {
                  if (Array.isArray(res?.sessions)) setSessions(res.sessions);
                })
                .catch(() => { /* ignore transient refresh failure */ });
            }
          }}
          title={
            <Flex align="center" justify="space-between" gap={8}>
              <span>会话列表（{sessions.length}）</span>
              <Button
                size="small"
                type="link"
                icon={<PlusOutlined />}
                onClick={handleNewSession}
                style={{ paddingInline: 4 }}
              >
                新对话
              </Button>
            </Flex>
          }
          content={
            <div className="ai-session-list" style={themeVars}>
              {sessionsLoading && sessions.length === 0 ? (
                <Flex justify="center" style={{ padding: '16px 0' }}>
                  <Spin size="small" />
                </Flex>
              ) : sessions.length === 0 ? (
                <div className="ai-session-empty">暂无历史会话，发送消息后自动保存</div>
              ) : (
                sessions.map((s) => {
                  const isActive = s.id === activeSessionId;
                  const isRenaming = renamingSessionId === s.id;
                  const isSessionStreaming = Boolean(s.running) || streamingSessionIds.includes(s.id);
                  return (
                    <div
                      key={s.id}
                      className={`ai-session-item ${isActive ? 'ai-session-item-active' : ''}`}
                      onClick={() => {
                        if (!isRenaming) void handleSwitchSession(s.id);
                      }}
                    >
                      {isRenaming ? (
                        <Flex align="center" gap={4} style={{ width: '100%' }} onClick={(e) => e.stopPropagation()}>
                          <Input
                            size="small"
                            autoFocus
                            value={renamingTitle}
                            maxLength={48}
                            onChange={(e) => setRenamingTitle(e.target.value)}
                            onPressEnter={() => void handleCommitRename(s.id)}
                            onKeyDown={(e) => {
                              if (e.key === 'Escape') {
                                e.stopPropagation();
                                setRenamingSessionId(null);
                              }
                            }}
                          />
                          <Button
                            size="small"
                            type="text"
                            aria-label="保存名称"
                            icon={<CheckOutlined />}
                            onClick={() => void handleCommitRename(s.id)}
                          />
                          <Button
                            size="small"
                            type="text"
                            aria-label="取消重命名"
                            icon={<CloseOutlined />}
                            onClick={() => setRenamingSessionId(null)}
                          />
                        </Flex>
                      ) : (
                        <>
                          <div className="ai-session-item-main">
                            <span className="ai-session-item-title" title={s.title}>
                              {isSessionStreaming && (
                                <LoadingOutlined style={{ color: token.colorPrimary, fontSize: 12, marginRight: 6 }} />
                              )}
                              {s.title}
                            </span>
                            <span className="ai-session-item-meta">{formatSessionTime(s.updatedAt)}</span>
                          </div>
                          <div className="ai-session-item-actions" onClick={(e) => e.stopPropagation()}>
                            <Tooltip title="重命名">
                              <Button
                                size="small"
                                type="text"
                                aria-label="重命名会话"
                                icon={<EditOutlined />}
                                onClick={() => {
                                  setRenamingSessionId(s.id);
                                  setRenamingTitle(s.title);
                                }}
                              />
                            </Tooltip>
                            <Popconfirm
                              title="删除该会话？"
                              okText="删除"
                              cancelText="取消"
                              okButtonProps={{ danger: true }}
                              onConfirm={() => void handleDeleteSession(s.id)}
                            >
                              <Tooltip title={isSessionStreaming ? '该会话正在生成中' : '删除会话'}>
                                <Button
                                  size="small"
                                  type="text"
                                  danger
                                  aria-label="删除会话"
                                  icon={<DeleteOutlined />}
                                  disabled={isSessionStreaming}
                                />
                              </Tooltip>
                            </Popconfirm>
                          </div>
                        </>
                      )}
                    </div>
                  );
                })
              )}
            </div>
          }
        >
          <Tooltip title="切换会话">
            <Button
              size="small"
              type={sessionsOpen ? 'primary' : 'text'}
              aria-label="切换会话"
              icon={<MessageOutlined />}
            />
          </Tooltip>
        </Popover>
        <Popover open={searchOpen} onOpenChange={setSearchOpen} trigger="click" title="查找当前对话" content={<Flex vertical gap={6} style={{width:'min(320px,80vw)',maxHeight:'50vh',overflowY:'auto'}}>
          <Input.Search allowClear value={historySearch} placeholder="消息、工具记录、修改摘要" onChange={e=>{setHistorySearch(e.target.value);setHitLimit(20)}}/>
          {historySearch.trim()&&<span>共 {historyHits.length} 条</span>}
          {historyHits.slice(0,hitLimit).map(hit=><Button key={hit.id} type="text" style={{height:'auto',whiteSpace:'normal',textAlign:'left',overflowWrap:'anywhere'}} onClick={()=>{
            setSearchOpen(false);autoScrollRef.current=false;
            setVisibleCount(n=>Math.max(n,messages.length-hit.index));
            requestAnimationFrame(()=>{
              const row=Array.from(listRef.current?.querySelectorAll<HTMLElement>('[data-chat-id]')??[]).find(el=>el.dataset.chatId===hit.id);
              row?.scrollIntoView({block:'center'});row?.animate?.([{background:'rgba(22,119,255,.22)'},{background:'transparent'}],1200);
            });
          }}>{hit.role==='user'?'我':'助手'} · {hit.text}</Button>)}
          {historyHits.length>hitLimit&&<Button onClick={()=>setHitLimit(n=>n+20)}>更多结果</Button>}
        </Flex>}><Button size="small" icon={<SearchOutlined />} type="text" aria-label="搜索对话" title="搜索对话" /></Popover>
      </Space>
      {!responsiveDrawer.fullscreen && (
        <Dropdown trigger={['click']} menu={displayModeMenu}>
          <Tooltip title="切换显示方式（左/右抽屉、悬浮窗）">
            <Button
              size="small"
              type="text"
              aria-label="切换显示方式"
              icon={effectiveMode === 'left' ? <BorderLeftOutlined /> : effectiveMode === 'float' ? <BlockOutlined /> : <BorderRightOutlined />}
            />
          </Tooltip>
        </Dropdown>
      )}
      {onDock && effectiveMode !== 'float' && <Tooltip title={docked ? '切换为浮层' : '停靠到画布旁'}>
        <Button size="small" type="text" aria-label="停靠助手" aria-pressed={docked}
          icon={docked ? <PushpinFilled /> : <PushpinOutlined />} onClick={onDock}/>
      </Tooltip>}
      {messages.length > 0 && (
        <Popconfirm title="清空当前对话记录？" okText="清空" cancelText="取消" onConfirm={handleClear}>
          <Tooltip title="清空对话">
            <Button size="small" type="text" icon={<DeleteOutlined />} disabled={loading} />
          </Tooltip>
        </Popconfirm>
      )}
      {effectiveMode === 'float' && (
        <Button size="small" type="text" aria-label="关闭助手" icon={<CloseOutlined />} onClick={onClose} />
      )}
    </Space>
  );

  const panelBody = (
      <div className="ai-chat-container" style={themeVars}>
        {jobs.panel}
        <div className="ai-task-strip" style={{ maxHeight: '28vh', overflow: 'auto', flexShrink: 0 }}>
          {contextFocus !== undefined && open && <AgentContext plugin={memoryPlugin} configId={configId} rows={messages}
            usage={progress} nextModel={nextModel?.name} nextWindow={nextWindow} retries={retries} busy={!!busyTask||loading} compact={compact} update={setCompact} close={()=>setContextFocus(undefined)} focus={contextFocus} initialTab={contextTab} />}
          {taskNotice && <div>{taskNotice}</div>}
        </div>
        <div className={showQueue ? 'ai-chat-messages-wrap has-queue' : 'ai-chat-messages-wrap'}>
        <div
          className="ai-chat-messages"
          ref={listRef}
          onScroll={handleMessagesScroll}
          onWheel={handleMessagesWheel}
          onTouchStart={handleMessagesTouchStart}
          onTouchMove={handleMessagesTouchMove}
        >
          {messages.length > visibleCount && <Button type="link" onClick={() => setVisibleCount(n => n+30)}>查看较早消息</Button>}
          {messages.length === 0 ? (
            <div className="ai-chat-empty">
              <Typography.Text type="secondary">
                选择示例填入输入框，编辑后发送。
              </Typography.Text>
              <div className="ai-chat-starter-list">
                {STARTER_PROMPTS.map((prompt) => (
                  <Button
                    key={prompt.label}
                    type="dashed"
                    className="ai-chat-starter-btn"
                    disabled={!!input.trim() || !!selectedAction || loading}
                    onClick={() => {
                      setInput(prompt.text);
                      textareaRef.current?.focus();
                    }}
                  >
                    {prompt.label}
                  </Button>
                ))}
              </div>
            </div>
          ) : (
            messages.slice(-visibleCount).map((msg, msgIdx, visible) => {
              const isStreaming = msg.id === streamingId;
              const isEditing = editingMsgId === msg.id;
              const hasFollowing = msgIdx < visible.length - 1;
              const hasParts = msg.role === 'assistant' && !!(msg.parts?.length || msg.content || msg.toolSteps?.length);
              const menu: MenuProps = {
                items: [
                  {key:'copy',label:'复制',icon:<CopyOutlined/>,onClick:()=>void handleCopyMessage(msg)},
                  {key:'edit',label:'编辑',icon:<EditOutlined/>,disabled:loading,onClick:()=>handleStartEdit(msg)},
                  msg.role==='assistant' ? {key:'quote',label:'引用回复',icon:<RollbackOutlined/>,disabled:loading,
                    onClick:()=>{inputHistory.current=null;setInput(prev=>[prev,msg.content].filter(Boolean).join('\n'));}} : null,
                  msg.role==='assistant' ? {key:'retry',label:'重新生成',icon:<ReloadOutlined/>,disabled:loading,onClick:()=>void handleRegenerate(msg.id)} : null,
                  {type:'divider'},
                  {key:'delete',label:'删除此条消息',danger:true,disabled:loading,icon:<DeleteOutlined/>,onClick:()=>handleDeleteMessage(msg.id,false)},
                  hasFollowing ? {key:'cascade',label:'删除此条及之后全部（回滚）',danger:true,disabled:loading,
                    icon:<RollbackOutlined/>,onClick:()=>handleDeleteMessage(msg.id,true)} : null,
                ],
              };
              return (
                <Dropdown key={msg.id} trigger={['contextMenu']} menu={menu} disabled={isStreaming || isEditing}>
                <div data-chat-id={msg.id}
                  className={`ai-chat-row ${msg.role === 'user' ? 'ai-chat-row-user' : 'ai-chat-row-assistant'}${isEditing ? ' ai-chat-row-editing' : ''}`}
                >
                  <div
                    className={`ai-chat-bubble ${
                      msg.role === 'user' ? 'ai-chat-bubble-user' : 'ai-chat-bubble-assistant'
                    }${isEditing ? ' ai-chat-bubble-editing' : ''}`}
                  >
                    {isEditing ? (
                      <div className="ai-chat-inline-edit">
                        <Input.TextArea
                          autoFocus
                          variant="borderless"
                          autoSize={{ minRows: 2, maxRows: 10 }}
                          value={editingDraft}
                          onChange={(e) => setEditingDraft(e.target.value)}
                          onKeyDown={(e) => {
                            if (e.key === 'Escape') {
                              e.preventDefault();
                              handleCancelEdit();
                            } else if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing) {
                              e.preventDefault();
                              void handleSaveEdit(msg.id, msg.role === 'user');
                            }
                          }}
                        />
                        <Flex justify="flex-end" gap={6} wrap>
                          <Button size="small" type="text" onClick={handleCancelEdit}>
                            取消
                          </Button>
                          {msg.role === 'user' ? (
                            <Button
                              size="small"
                              type="primary"
                              icon={<SendOutlined />}
                              onClick={() => void handleSaveEdit(msg.id, true)}
                            >
                              保存并重发
                            </Button>
                          ) : (
                            <Button
                              size="small"
                              type="primary"
                              onClick={() => void handleSaveEdit(msg.id, false)}
                            >
                              保存
                            </Button>
                          )}
                        </Flex>
                      </div>
                    ) : msg.role === 'user' ? (
                      <div>
                        {msg.action && (
                          <Tag color="geekblue" style={{ marginBottom: 4, marginInlineEnd: 6 }}>
                            /{msg.action}
                          </Tag>
                        )}
                        <span>{msg.content}</span>
                        {msg.imageBase64 && (
                          <div className="ai-chat-user-thumb">
                            <Image
                              src={imageDataSrc(msg.imageBase64)}
                              width={120}
                              alt="附带截图"
                            />
                          </div>
                        )}
                      </div>
                    ) : hasParts || msg.reasoning ? (
                      <TurnContent msg={msg} streaming={isStreaming} />
                    ) : isStreaming && !msg.reasoning && !streamingStage ? (
                      <Space size={8}>
                        <Spin size="small" />
                        <Typography.Text type="secondary">AI 正在思考…</Typography.Text>
                      </Space>
                    ) : null}

                    {isStreaming && streamingStage && (
                      <div className="ai-chat-stage">
                        <Spin size="small" />
                        <span>{STAGE_LABEL[streamingStage] ?? streamingStage}</span>
                      </div>
                    )}

                    {msg.proposal && (
                      msg.proposal.liveSynced ? (
                        !isStreaming && msg.proposal.validationError ? (
                          <div className="ai-chat-proposal-error">
                            <Typography.Text type="danger" style={{ fontSize: 12 }}>
                              校验提示：{msg.proposal.validationError}
                            </Typography.Text>
                          </div>
                        ) : null
                      ) : (
                        <div className="ai-chat-proposal">
                          <Flex align="center" justify="space-between" gap={8} wrap>
                            <Typography.Text style={{ fontSize: 12.5, flex: 1, minWidth: 0 }}>
                              {msg.proposal.summary || `草稿变更（${msg.proposal.workflow.nodes?.length ?? 0} 个节点）`}
                            </Typography.Text>
                            {msg.proposal.applied ? (
                              <Tag color="success" icon={<CheckCircleOutlined />} style={{ marginInlineEnd: 0 }}>
                                已应用
                              </Tag>
                            ) : (
                              <Tooltip title={effectiveReadOnly ? '当前为只读模式，无法应用修改' : undefined}>
                                <Button
                                  size="small"
                                  type="primary"
                                  icon={<ThunderboltOutlined />}
                                  disabled={effectiveReadOnly}
                                  onClick={() => handleApplyProposal(msg.id, msg.proposal!)}
                                >
                                  应用到画布
                                </Button>
                              </Tooltip>
                            )}
                          </Flex>
                          {msg.proposal.validationError && (
                            <Typography.Text type="danger" style={{ fontSize: 12 }}>
                              校验提示：{msg.proposal.validationError}
                            </Typography.Text>
                          )}
                        </div>
                      )
                    )}

                    {msg.role === 'assistant' && msg.question && (
                      <QuestionCard
                        question={msg.question}
                        disabled={loading}
                        onSubmit={(answer) => void handleAnswerQuestion(msg.id, answer)}
                      />
                    )}
                  </div>
                  {!isStreaming && !isEditing && (
                    <div className={`ai-chat-meta ${msg.role === 'user' ? 'ai-chat-meta-user' : ''}`}>
                      {msg.role === 'assistant' && msg.model && <span>{msg.model}</span>}
                      <div className="ai-chat-msg-actions">
                        <Tooltip title="复制内容">
                          <Button
                            size="small"
                            type="text"
                            icon={<CopyOutlined />}
                            aria-label="复制消息"
                            onClick={() => void handleCopyMessage(msg)}
                          />
                        </Tooltip>
                        <Tooltip title={msg.role === 'user' ? '编辑消息（支持保存并重发）' : '编辑回复内容'}>
                          <Button
                            size="small"
                            type="text"
                            icon={<EditOutlined />}
                            aria-label="编辑消息"
                            disabled={loading}
                            onClick={() => handleStartEdit(msg)}
                          />
                        </Tooltip>
                        <Dropdown trigger={['click']} menu={menu}>
                          <Button size="small" type="text" aria-label="更多消息操作" icon={<EllipsisOutlined />} />
                        </Dropdown>
                      </div>
                    </div>
                  )}
                </div>
                </Dropdown>
              );
            })
          )}
        </div>
          {showQueue &&
            <div
              className={queueExpanded ? 'ai-plan-bar' : 'ai-plan-bar is-collapsed'}
              style={themeVars}
              role="button"
              tabIndex={0}
              aria-label="任务队列"
              aria-expanded={queueExpanded}
              onClick={() => setQueueExpanded((v) => !v)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  setQueueExpanded((v) => !v);
                }
              }}
            >
              {queueExpanded ? (
                <ol>
                  {jobs.active.map(j => <li key={j.id} aria-current="step">
                    {j.paused ? <ClockCircleOutlined /> : <LoadingOutlined style={{color:token.colorPrimary}} />}
                    <button className="ai-job-link" title={jobLabel(j)} onKeyDown={e => e.stopPropagation()}
                      onClick={e => { e.stopPropagation(); jobs.select(j.id); }}>{jobLabel(j)}</button>
                  </li>)}
                  {generating && (() => {
                    const doneCount = tasks.filter((_, i) => completed.includes(i + 1)).length;
                    const fold = tasks.length > 4 && doneCount > 1;
                    let skipped = 0;
                    const rows = tasks.map((task, i) => {
                      const done = completed.includes(i + 1);
                      if (fold && done && skipped < doneCount - 1) { skipped++; return null; }
                      const current = i === currentIndex;
                      return <li key={i} aria-current={current ? 'step' : undefined}>
                        {done ? <CheckCircleFilled style={{color:token.colorSuccess}} />
                          : current && generating ? <LoadingOutlined style={{color:token.colorPrimary}} />
                          : <ClockCircleOutlined style={{color:token.colorTextQuaternary}} />}
                        <span title={task} className={done ? 'ai-plan-done' : undefined}>{task}</span>
                      </li>;
                    });
                    return [fold && <li key="folded" className="ai-plan-done"><CheckCircleFilled style={{color:token.colorSuccess}} /><span>已完成 {doneCount - 1} 项</span></li>, ...rows];
                  })()}
                </ol>
              ) : (
                <div className="ai-plan-summary">
                  {!jobs.active.length && currentIndex === -1 ? (
                    <CheckCircleFilled style={{color:token.colorSuccess}} />
                  ) : generating || jobs.active.length > 0 ? (
                    <LoadingOutlined style={{color:token.colorPrimary}} />
                  ) : (
                    <ClockCircleOutlined style={{color:token.colorTextQuaternary}} />
                  )}
                  <span className="ai-plan-summary-text">
                    {jobs.active.length ? jobLabel(jobs.active[0]) : tasks[currentIndex] ?? tasks[tasks.length - 1]}
                  </span>
                  {!jobs.active.length && tasks.length > 0 && <span className="ai-plan-count">{completed.length}/{tasks.length}</span>}
                </div>
              )}
            </div>}
        {showScrollBottom && (
          <Button
            className="ai-scroll-bottom-btn"
            aria-label="回到底部"
            title="回到底部"
            size="middle"
            shape="circle"
            icon={<ArrowDownOutlined />}
            onClick={() => scrollToBottom(true)}
          />
        )}
        </div>

        <div className="ai-chat-composer">
          {editTargets.length>0&&<Typography.Text type="secondary" title={editTargets.map(n=>n.label).join('、')}>编辑范围锁定 · {editTargets.length} 个节点 · {editTargets.slice(0,2).map(n=>n.label).join('、')}</Typography.Text>}
          {(activeActionMeta || attachedImage || readingImage) && (
            <Flex align="center" gap={8} wrap>
              {activeActionMeta && (
                <Tag
                  color="processing"
                  closable
                  onClose={() => setSelectedAction(undefined)}
                  icon={activeActionMeta.icon}
                  style={{ marginInlineEnd: 0 }}
                >
                  /{activeActionMeta.key} · {activeActionMeta.label}
                </Tag>
              )}
              {(attachedImage || readingImage) && (
                <div className="ai-chat-attach-preview">
                  {readingImage ? (
                    <div className="ai-chat-attach-loading">
                      <Spin size="small" />
                    </div>
                  ) : (
                    <Image width={48} height={48} src={attachedImage} alt="待发送截图" />
                  )}
                  <button
                    type="button"
                    className="ai-chat-attach-remove"
                    aria-label="移除截图"
                    onClick={removeAttachment}
                  >
                    <CloseOutlined />
                  </button>
                </div>
              )}
            </Flex>
          )}

          <div className="ai-input-box">
          <div className="ai-chat-device-bar">
            <Select
              mode="multiple"
              prefix={<MobileOutlined />}
              allowClear
              showSearch={false}
              menuItemSelectedIcon={null}
              maxTagCount={1}
              maxTagPlaceholder={(omitted) => `+${omitted.length}`}
              size="small"
              aria-label="助手设备"
              placeholder={deviceOptions.length > 0 ? '选择设备' : '暂无在线设备'}
              disabled={deviceOptions.length === 0}
              variant="filled"
              className="ai-chat-plugin-select"
              popupMatchSelectWidth={false}
              styles={{ popup: { root: { minWidth: 200, maxWidth: '85vw' } } }}
              value={deviceIds}
              onChange={setDeviceIds}
              options={deviceOptions}
            />
            {plugins.length > 0 && (
              <Select
                mode="multiple"
                allowClear
                showSearch={false}
                menuItemSelectedIcon={null}
                maxTagCount={1}
                maxTagPlaceholder={(omitted) => `+${omitted.length}`}
                size="small"
                variant="filled"
                aria-label="操作插件"
                placeholder="选择插件"
                className="ai-chat-plugin-select"
                popupMatchSelectWidth={false}
                styles={{ popup: { root: { minWidth: 200, maxWidth: '85vw' } } }}
                value={selectedPlugins}
                onChange={setSelectedPlugins}
                options={plugins.map((p) => ({ value: p.id, label: p.name || p.id }))}
              />
            )}
          {globalSearch && <Typography.Text type="secondary">搜索所有插件</Typography.Text>}
        </div>
          {mentionMenuOpen && (
            <div className="ai-mention-menu" role="listbox" aria-label="引用节点">
              {filteredMentions.map((node, idx) => (
                <button
                  key={`${node.scope ?? ''}:${node.id}`}
                  type="button"
                  role="option"
                  aria-selected={idx === mentionActiveIdx}
                  className={`ai-mention-item ${idx === mentionActiveIdx ? 'ai-mention-item-active' : ''}`}
                  onMouseEnter={() => setMentionActiveIdx(idx)}
                  onMouseDown={(e) => e.preventDefault()}
                  onClick={() => insertMention(node)}
                >
                  <span className="ai-mention-label">@{node.label}</span>
                  <span className="ai-mention-scope">{node.scope || '主流程'}</span>
                </button>
              ))}
            </div>
          )}
          <Input.TextArea variant="borderless"
            ref={(inst) => { textareaRef.current = inst?.resizableTextArea?.textArea ?? null; }}
            autoSize={{minRows:2,maxRows:5}}
            aria-label="助手消息" placeholder={canAppend ? '给当前任务追加指令' : allGraphNodes.length > 0 ? '输入问题、@ 引用节点或 / 选择指令' : '输入问题、粘贴截图或输入 / 选择指令'}
            value={input}
            onChange={(e) => {
              const nextVal = e.target.value;
              inputHistory.current = null;
              setInput(nextVal);
              setCommandsOpen(/^\/[a-z]*$/i.test(nextVal));
              setMentionOpen(allGraphNodes.length > 0 && /(?:^|\s)@[^\s@]*$/.test(nextVal));
            }}
            onPaste={handlePaste}
            onKeyDown={handleKeyDown}
          />
          <div className="ai-chat-composer-footer">
            <div className="ai-composer-controls">
              <Popover trigger="click" placement="topLeft" arrow={false} destroyOnHidden
                open={slashMenuOpen && filteredActions.length > 0}
                onOpenChange={shown=>{
                  setCommandsOpen(shown);
                  if (shown) textareaRef.current?.focus();
                }}
                styles={{container:{padding:5}}}
                content={
            <div ref={commandList} style={themeVars} className="ai-slash-menu" role="listbox" aria-label="快捷指令">
              {filteredActions.map((act, idx) => (
                <button
                  key={act.key}
                  type="button"
                  role="option"
                  aria-selected={idx === slashActiveIdx}
                  className={`ai-slash-item ${idx === slashActiveIdx ? 'ai-slash-item-active' : ''}`}
                  onMouseEnter={() => setSlashActiveIdx(idx)}
                  onMouseDown={e=>e.preventDefault()}
                  onClick={()=>selectSlashAction(act.key)}
                >
                  {act.icon}
                  <span className="ai-slash-name">/{act.key}</span>
                  <span className="ai-slash-desc">{act.desc}</span>
                </button>
              ))}
            </div>
                }>
                <Button size="small" icon={<AppstoreOutlined />}
                  type={slashMenuOpen && filteredActions.length ? 'primary' : 'text'}
                  aria-label="快捷指令" aria-haspopup="listbox"
                  aria-expanded={slashMenuOpen && filteredActions.length > 0}
                  title={`快捷指令（/） · 画布 ${graph.nodes?.length ?? 0} 节点${selectedNodeLabel ? " · 选中 "+selectedNodeLabel : ""}`} />
              </Popover>
          <Popover trigger="click" placement="topLeft" title="操作权限与搜索范围" content={
            <Flex vertical gap={12} style={{width:'min(290px, 74vw)'}}>
              <Flex align="center" justify="space-between">
                <span>只改选中的节点</span>
                <Switch size="small" aria-label="锁定编辑范围" checked={!!editTargets.length}
                  disabled={effectiveReadOnly||(!editTargets.length&&(!selectedRefs.length||selectedRefs.length>100))}
                  onChange={checked=>setEditTargets(checked?selectedRefs:[])}/>
              </Flex>
              <Segmented block aria-label="编辑权限" disabled={locked} value={effectiveReadOnly ? 'readonly':'edit'}
                options={[{value:'readonly',label:'只读'},{value:'edit',label:'允许编辑'}]}
                onChange={value=>handlePermissionChange(value==='readonly'?'readonly':'edit')} />
              {locked && <Typography.Text type="secondary">草稿已锁定，暂时只能查看。</Typography.Text>}
              <Flex justify="space-between" align="center">
                <span>允许操作设备</span>
                <Switch size="small" aria-label="允许操作设备" checked={Boolean(hasDevice && allowControl && !effectiveReadOnly)}
                  disabled={!hasDevice || effectiveReadOnly} onChange={setAllowControl}/>
              </Flex>
              <Flex justify="space-between" align="center">
                <span>允许执行 Shell</span>
                <Switch size="small" aria-label="允许执行 Shell" checked={Boolean(hasDevice && allowShell && !effectiveReadOnly)}
                  disabled={!hasDevice || effectiveReadOnly} onChange={(checked) => {
                    setAllowShell(checked);
                    try { window.localStorage.setItem(ALLOW_SHELL_KEY, checked ? '1' : '0'); } catch { /* ignore */ }
                  }}/>
              </Flex>
              <Flex justify="space-between" align="center">
                <span>允许沙箱执行</span>
                <Switch size="small" aria-label="允许沙箱执行" checked={Boolean(allowSandbox && !effectiveReadOnly)}
                  disabled={effectiveReadOnly} onChange={(checked) => {
                    setAllowSandbox(checked);
                    try { window.localStorage.setItem(ALLOW_SANDBOX_KEY, checked ? '1' : '0'); } catch { /* ignore */ }
                  }}/>
              </Flex>
              <Flex justify="space-between" align="center">
                <span>自动应用修改</span>
                <Switch size="small" aria-label="自动应用修改" checked={!effectiveReadOnly && liveSync}
                  disabled={effectiveReadOnly} onChange={setLiveSync}/>
              </Flex>
              <Flex justify="space-between" align="center">
                <span>搜索所有插件</span>
                <Switch size="small" aria-label="搜索所有插件" checked={globalSearch} onChange={setGlobalSearch}/>
              </Flex>
            </Flex>
          }>
            <Button type="text" size="small" aria-label="助手权限与范围" icon={effectiveReadOnly?<EyeOutlined/>:<EditOutlined/>}>
              {effectiveReadOnly?'只读':liveSync?'自动应用':'手动应用'} <DownOutlined/>
            </Button>
          </Popover>
            </div>
          {configs.length > 0 && (
            <Select
              allowClear variant="borderless"
              size="small"
              aria-label="本轮模型" placeholder={nextModel?.name || "默认模型"}
              className="ai-chat-model" popupMatchSelectWidth={false} optionLabelProp="name"
              styles={{popup:{root:{maxWidth:'85vw'}}}}
              value={configId}
              onChange={setConfigId}
              options={buildGroupedModelOptions(configs)}
            />
          )}
            <div className="ai-send-controls">
              <Tooltip title={usagePercent == null ? '上下文用量待统计' : `${generating ? '上下文已用' : '上次用量占当前窗口'} ${usagePercent}%`}>
                <Button size="small" type="text" aria-label="上下文与记忆" onClick={()=>{setContextTab('context');setContextFocus('');}}
                  icon={<Progress type="circle" size={19} strokeWidth={14} showInfo={false}
                    strokeColor={usagePercent != null && usagePercent >= 85 ? token.colorWarning : token.colorPrimary}
                    railColor={token.colorTextQuaternary} percent={usagePercent ?? 0} />} />
              </Tooltip>
            {generating ? (
              <Dropdown trigger={canAppend ? ['contextMenu'] : []}
                menu={{items:[...(sessionInput ? [] : [{key:'pause',label:'暂停任务'}]),{key:'stop',label:'停止生成',danger:true}],
                  onClick:({key})=>void (key==='pause'?controlTask('pause'):handleStop())}}>
                {canAppend && input.trim() ? (
                  <Button type="primary" shape="circle" aria-label="追加指令" title="追加指令"
                    loading={appending} icon={<ArrowUpOutlined />} onClick={()=>void handleSend()} />
                ) : (
                  <Button type="text" shape="circle" aria-label="停止生成" title="停止生成"
                    icon={<span style={{width:14,height:14,borderRadius:3,background:'currentColor',display:'block'}} />} onClick={handleStop} />
                )}
              </Dropdown>
            ) : (
              <Button
                type="primary"
                shape="circle" aria-label="发送" title="发送"
                icon={<ArrowUpOutlined />}
                disabled={readingImage || busyTask || (!input.trim() && !selectedAction && !attachedImage)}
                onClick={() => void handleSend()}
              />
            )}
            </div>
          </div>
          </div>
        </div>
      </div>
  );

  const headerTitle = (
    <div className="ai-header-title" style={themeVars}>
      <RobotOutlined />
      <span>AI 流程助手</span>
      {activeSessionTitle && activeSessionTitle !== DEFAULT_SESSION_TITLE && (
        <span className="ai-header-session-name" title={activeSessionTitle}>
          / {activeSessionTitle}
        </span>
      )}
    </div>
  );

  if (effectiveMode === 'float') {
    if (!open) return null;
    return (
      <div
        className="workflow-assistant ai-float-window"
        style={{
          ...themeVars,
          left: floatRect.x,
          top: floatRect.y,
          width: floatRect.width,
          height: floatRect.height,
        }}
      >
        <div className="ai-float-header" onMouseDown={startFloatDrag}>
          {headerTitle}
          {panelExtra}
        </div>
        <div className="ai-float-body">{panelBody}</div>
        <div
          className="ai-float-resize"
          role="separator"
          aria-label="拖拽调整窗口大小"
          onMouseDown={startFloatResize}
        />
      </div>
    );
  }

  return (
    <Drawer
      open={open}
      placement={effectiveMode}
      size={responsiveDrawer.fullscreen ? responsiveDrawer.width : Math.min(panelWidth, Math.max(340, Math.round((typeof window !== 'undefined' ? window.innerWidth : 1280) * 0.85)))}
      rootClassName={responsiveDrawer.fullscreen ? 'workflow-assistant ai-drawer-fullscreen' : 'workflow-assistant'}
      mask={responsiveDrawer.fullscreen}
      keyboard={!slashMenuOpen && !mentionMenuOpen}
      onClose={onClose}
      title={headerTitle}
      extra={panelExtra}
      styles={{ body: { padding: 0, display: 'flex', flexDirection: 'column', overflow: 'hidden', position: 'relative' } }}
    >
      {!responsiveDrawer.fullscreen && (
        <div
          className={effectiveMode === 'right' ? 'ai-drawer-resize ai-drawer-resize-left' : 'ai-drawer-resize ai-drawer-resize-right'}
          role="separator"
          aria-orientation="vertical"
          aria-label="拖拽调整助手面板宽度"
          onMouseDown={startDrawerResize(effectiveMode === 'right' ? 'left' : 'right')}
        />
      )}
      {panelBody}
    </Drawer>
  );
}
