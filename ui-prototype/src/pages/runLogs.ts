import type { RunEvent } from '../api';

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
const HIGHLIGHT_RE = /(失败|超时|异常|全局监听命中|人工|错误)/;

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
