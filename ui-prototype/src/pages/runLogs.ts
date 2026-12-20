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
const HIGHLIGHT_RE = /(失败|超时|异常|全局监听命中|人工|错误|拒绝|未找到|中断)/;
const NODE_HINT_RE = /(?:节点|步骤)[「「"'\s:：]*([A-Za-z0-9_\-\u4e00-\u9fa5]{1,48})[」」"']?/;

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
      const isErr = ev.status === 'failed' || ev.status === 'unconfirmed' || HIGHLIGHT_RE.test(ev.message);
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

  const errorEvents = events.filter((ev) => ev.status === 'failed' || HIGHLIGHT_RE.test(ev.message));
  const lastErr = errorEvents.at(-1);
  let failureNode: string | undefined;
  if (lastErr) {
    const match = NODE_HINT_RE.exec(lastErr.message);
    if (match) failureNode = match[1];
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
