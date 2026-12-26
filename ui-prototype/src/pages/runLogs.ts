import type { Run, RunEvent } from '../api';

function sanitizeLogText(input: string): string {
  return input
    .replace(/Authorization\s*:\s*Bearer\s+[^\s,;]+/gi, 'Authorization: Bearer ***')
    .replace(/Bearer\s+[A-Za-z0-9._-]{12,}/g, 'Bearer ***')
    .replace(/\bsk-[A-Za-z0-9_-]{8,}\b/g, 'sk-***')
    .replace(/((?:api[_-]?key|token|secret|password|passwd|cookie|captcha|verify[_-]?code|验证码|密钥|口令)\s*[:=]\s*["']?)([^"'\s,;}\]]+)/gi, '$1***');
}

export type CompactLogEntry =
  | {
      kind: 'event';
      key: string;
      event: RunEvent;
      count: number;
      firstAt: string;
    }
  | {
      kind: 'loop';
      key: string;
      name: string;
      rounds: number;
      startAt: string;
      endAt: string;
      summary?: string;
      highlights: RunEvent[];
      events: RunEvent[];
    };

const LOOP_ROUND_RE = /^循环「(.+?)」· 第 (\d+) 轮$/;
const LOOP_EXIT_RE = /^循环「(.+?)」· (.+?)（(\d+) 轮）$/;
const ERROR_RE = /(失败|超时|异常|错误|拒绝|未找到|中断)/;
const HIGHLIGHT_RE = /(失败|超时|异常|全局监听命中|人工|错误|拒绝|未找到|中断)/;
const NODE_HINT_RE = /(?:节点|步骤)「([^」]+)」/;

function isTerminalStatus(status: string) {
  return status === 'done' || status === 'failed' || status === 'stopped';
}

export function compactRunEvents(events: RunEvent[]): CompactLogEntry[] {
  const out: CompactLogEntry[] = [];
  let activeLoop: Extract<CompactLogEntry, { kind: 'loop' }> | undefined;

  const pushEvent = (event: RunEvent) => {
    const prev = out.at(-1);
    if (prev && prev.kind === 'event' && prev.event.message === event.message && prev.event.status === event.status) {
      prev.count += 1;
      prev.event = event;
      return;
    }
    out.push({
      kind: 'event',
      key: `e-${event.sequence}`,
      event,
      count: 1,
      firstAt: event.createdAt,
    });
  };

  for (const event of events) {
    const roundMatch = LOOP_ROUND_RE.exec(event.message);
    if (roundMatch) {
      const [, name, num] = roundMatch;
      if (activeLoop && activeLoop.name === name) {
        activeLoop.rounds = Math.max(activeLoop.rounds + 1, Number(num));
        activeLoop.endAt = event.createdAt;
        activeLoop.events.push(event);
      } else {
        activeLoop = {
          kind: 'loop',
          key: `l-${event.sequence}`,
          name,
          rounds: Math.max(1, Number(num)),
          startAt: event.createdAt,
          endAt: event.createdAt,
          highlights: [],
          events: [event],
        };
        out.push(activeLoop);
      }
      continue;
    }

    const exitMatch = LOOP_EXIT_RE.exec(event.message);
    if (exitMatch && activeLoop && activeLoop.name === exitMatch[1]) {
      activeLoop.summary = exitMatch[2];
      activeLoop.rounds = Math.max(activeLoop.rounds, Number(exitMatch[3]));
      activeLoop.endAt = event.createdAt;
      activeLoop.events.push(event);
      activeLoop = undefined;
      continue;
    }

    if (activeLoop) {
      if (isTerminalStatus(event.status)) {
        activeLoop = undefined;
        pushEvent(event);
        continue;
      }
      activeLoop.endAt = event.createdAt;
      activeLoop.events.push(event);
      if (HIGHLIGHT_RE.test(event.message)) {
        activeLoop.highlights.push(event);
      }
      continue;
    }

    pushEvent(event);
  }

  return out;
}

// S15: Filter run events by error status or keyword text.
export function filterRunEvents(
  events: RunEvent[],
  opts: { onlyErrors?: boolean; query?: string },
): RunEvent[] {
  const q = (opts.query ?? '').trim().toLowerCase();
  return events.filter((ev) => {
    if (opts.onlyErrors) {
      const isErr = ev.status === 'failed' || ev.status === 'unconfirmed' || ERROR_RE.test(ev.message);
      if (!isErr) return false;
    }
    if (q) {
      const text = `${ev.message} ${ev.status}`.toLowerCase();
      if (!text.includes(q)) return false;
    }
    return true;
  });
}

// S10 & S18: Summarize run duration, failure location/node hint, key sanitized messages, and next action.
export type RunLogSummary = {
  durationMs: number | null;
  errorCount: number;
  failureNode?: string;
  keyMessage: string;
  nextStep: string;
};

export function summarizeRunLogs(run: Pick<Run, 'status' | 'createdAt' | 'hasFailureImage' | 'items' | 'currentItem'>, events: RunEvent[]): RunLogSummary {
  const firstAt = Date.parse(run.createdAt);
  const lastEvent = events.at(-1);
  const lastAt = lastEvent ? Date.parse(lastEvent.createdAt) : NaN;
  const durationMs = !Number.isNaN(firstAt) && !Number.isNaN(lastAt) && lastAt >= firstAt ? lastAt - firstAt : null;

  const errorEvents = events.filter((ev) => ev.status === 'failed' || ev.status === 'unconfirmed' || ERROR_RE.test(ev.message));
  const lastErr = errorEvents.at(-1);
  let failureNode: string | undefined;
  if (lastErr) {
    const match = NODE_HINT_RE.exec(lastErr.message);
    if (match) failureNode = splitStageAndNode(match[1]).node;
  }

  const rawKeyMsg = lastErr?.message || lastEvent?.message || '等待设备回报日志';
  const keyMessage = sanitizeLogText(rawKeyMsg);

  let nextStep = '可在下方查看完整时间线或导出日志。';
  if (run.status === 'unconfirmed') {
    nextStep = '设备断联待核实：请先在手机端确认执行已结束，再决定是否强停解除占用。';
  } else if (run.status === 'failed') {
    nextStep = run.hasFailureImage
      ? '建议先查看失败现场截图并运行 AI 诊断，定位节点后再按原参数确认重试。'
      : '建议检查最后失败消息与对应插件节点，确认无误后再按原参数重试。';
  } else if (run.status === 'stopping') {
    nextStep = '已发送停止请求，正在等待手机端确认；若长时间无响应再考虑强停。';
  } else if (run.status === 'running' || run.status === 'queued' || run.status === 'waiting') {
    nextStep = '任务进行中，可打开实机画面观察或等待自动更新。';
  } else if (run.status === 'done') {
    nextStep = '执行已完成，如需复跑可点击「一键重跑」（保留原版本与参数）。';
  }

  return {
    durationMs,
    errorCount: errorEvents.length,
    failureNode,
    keyMessage,
    nextStep,
  };
}

// S16: Pure follow-scroll state calculator so reading history never steals scroll position.
export function nextFollowScrollState(
  prevEventCount: number,
  nextEventCount: number,
  isViewingHistory: boolean,
  prevUnread: number,
): { unreadCount: number; shouldAutoScroll: boolean } {
  const added = Math.max(0, nextEventCount - prevEventCount);
  if (!isViewingHistory) {
    return { unreadCount: 0, shouldAutoScroll: added > 0 };
  }
  return { unreadCount: prevUnread + added, shouldAutoScroll: false };
}

export type StructuredLogEntry =
  | {
      kind: 'step';
      key: string;
      stage?: string;
      node: string;
      action: string;
      status: 'ok' | 'error' | 'running';
      durationMs?: number;
      firstAt: string;
      lastAt: string;
      events: RunEvent[];
    }
  | {
      kind: 'event';
      key: string;
      status: 'ok' | 'error' | 'info';
      message: string;
      count: number;
      firstAt: string;
      lastAt: string;
      event: RunEvent;
    }
  | {
      kind: 'loop';
      key: string;
      name: string;
      rounds: number;
      startAt: string;
      endAt: string;
      summary?: string;
      highlights: RunEvent[];
      events: RunEvent[];
    };

const TIMING_RE = /^节点耗时\s*·\s*(.+?)\s*·\s*(\d+)\s*ms\s*·\s*(成功|失败)$/;
const NODE_EVENT_RE = /^节点「(.+?)」\s*·\s*(.+)$/;
const WAIT_TARGET_RE = /^等待识别「(.+?)」$/;
const STEP_DONE_RE = /(成功|完成|跳过|命中|已|返回|结束)/;
const STEP_RUNNING_RE = /^(正在|等待|准备|开始|尝试|重试)/;

function splitStageAndNode(raw: string): { stage?: string; node: string } {
  const idx = raw.indexOf(' / ');
  if (idx > 0 && idx < raw.length - 3) {
    return { stage: raw.slice(0, idx).trim(), node: raw.slice(idx + 3).trim() };
  }
  return { node: raw.trim() };
}

export function formatLogClock(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

export function logDateKey(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}/${pad(d.getMonth() + 1)}/${pad(d.getDate())}`;
}

export function formatLogDuration(ms?: number): string {
  if (ms == null || ms < 0) return '';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  const totalSec = Math.floor(ms / 1000);
  return `${Math.floor(totalSec / 60)}m ${totalSec % 60}s`;
}

export function groupRunEvents(events: RunEvent[]): StructuredLogEntry[] {
  const out: StructuredLogEntry[] = [];
  let activeLoop: Extract<StructuredLogEntry, { kind: 'loop' }> | undefined;

  const pushPlain = (event: RunEvent) => {
    const clean = sanitizeLogText(event.message);
    const status: 'ok' | 'error' | 'info' =
      event.status === 'failed' || event.status === 'unconfirmed' || ERROR_RE.test(clean)
        ? 'error'
        : event.status === 'done'
          ? 'ok'
          : 'info';
    const prev = out.at(-1);
    if (prev && prev.kind === 'event' && prev.message === clean && prev.status === status) {
      prev.count += 1;
      prev.lastAt = event.createdAt;
      prev.event = event;
      return;
    }
    out.push({
      kind: 'event',
      key: `e-${event.sequence}`,
      status,
      message: clean,
      count: 1,
      firstAt: event.createdAt,
      lastAt: event.createdAt,
      event,
    });
  };

  const pushStep = (stage: string | undefined, node: string, action: string, event: RunEvent) => {
    const cleanAction = sanitizeLogText(action);
    const isErr = event.status === 'failed' || event.status === 'unconfirmed' || ERROR_RE.test(cleanAction);
    const isRunning = !isErr && STEP_RUNNING_RE.test(cleanAction);
    const status: 'ok' | 'error' | 'running' = isErr ? 'error' : isRunning ? 'running' : 'ok';

    const prev = out.at(-1);
    if (prev && prev.kind === 'step' && prev.node === node && prev.stage === stage) {
      prev.action = cleanAction;
      prev.lastAt = event.createdAt;
      prev.events.push(event);
      if (isErr) {
        prev.status = 'error';
      } else if (STEP_DONE_RE.test(cleanAction) || prev.durationMs != null) {
        if (prev.status !== 'error') prev.status = 'ok';
      } else if (prev.status === 'running') {
        prev.status = status;
      }
      return;
    }
    out.push({
      kind: 'step',
      key: `s-${event.sequence}`,
      stage,
      node,
      action: cleanAction,
      status,
      firstAt: event.createdAt,
      lastAt: event.createdAt,
      events: [event],
    });
  };

  for (const event of events) {
    const roundMatch = LOOP_ROUND_RE.exec(event.message);
    if (roundMatch) {
      const [, name, num] = roundMatch;
      if (activeLoop && activeLoop.name === name) {
        activeLoop.rounds = Math.max(activeLoop.rounds + 1, Number(num));
        activeLoop.endAt = event.createdAt;
        activeLoop.events.push(event);
      } else {
        activeLoop = {
          kind: 'loop',
          key: `l-${event.sequence}`,
          name,
          rounds: Math.max(1, Number(num)),
          startAt: event.createdAt,
          endAt: event.createdAt,
          highlights: [],
          events: [event],
        };
        out.push(activeLoop);
      }
      continue;
    }

    const exitMatch = LOOP_EXIT_RE.exec(event.message);
    if (exitMatch && activeLoop && activeLoop.name === exitMatch[1]) {
      activeLoop.summary = exitMatch[2];
      activeLoop.rounds = Math.max(activeLoop.rounds, Number(exitMatch[3]));
      activeLoop.endAt = event.createdAt;
      activeLoop.events.push(event);
      activeLoop = undefined;
      continue;
    }

    if (activeLoop) {
      if (isTerminalStatus(event.status)) {
        activeLoop = undefined;
      } else {
        activeLoop.endAt = event.createdAt;
        activeLoop.events.push(event);
        if (HIGHLIGHT_RE.test(event.message)) {
          activeLoop.highlights.push(event);
        }
        continue;
      }
    }

    const timingMatch = TIMING_RE.exec(event.message);
    if (timingMatch) {
      const ms = Number(timingMatch[2]);
      const ok = timingMatch[3] === '成功';
      const prev = out.at(-1);
      if (prev && prev.kind === 'step') {
        prev.durationMs = ms;
        prev.lastAt = event.createdAt;
        prev.events.push(event);
        if (!ok) {
          prev.status = 'error';
        } else if (prev.status === 'running') {
          prev.status = 'ok';
        }
        continue;
      }
      // If a timing event arrives without a preceding step, drop internal __sf_ noise unless it failed.
      if (ok && timingMatch[1].startsWith('__sf_')) {
        continue;
      }
      pushPlain(event);
      continue;
    }

    const nodeMatch = NODE_EVENT_RE.exec(event.message);
    if (nodeMatch) {
      const [, rawNode, rawAction] = nodeMatch;
      const waitMatch = WAIT_TARGET_RE.exec(rawAction.trim());
      if (waitMatch) {
        // Transition event: attribute "等待识别「目标节点」" directly to the target node so its upcoming click/timing merges into 1 row.
        const target = splitStageAndNode(waitMatch[1]);
        pushStep(target.stage, target.node, '等待识别', event);
        continue;
      }
      const parsed = splitStageAndNode(rawNode);
      pushStep(parsed.stage, parsed.node, rawAction, event);
      continue;
    }

    pushPlain(event);
  }

  return out;
}
