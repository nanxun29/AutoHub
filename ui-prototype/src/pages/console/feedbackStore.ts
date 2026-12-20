// Pure feedback state helpers: error aggregation (X02), transient/persistent tracking (X07),
// auto-clear on success/context switch (X10), undo records (X08), notification preferences (X14),
// and toast deduplication/rate-limiting (X01, X15).

export type AggregatedError = {
  source: string;
  message: string;
  count: number;
  firstAt: number;
  lastAt: number;
  transient: boolean;
  details?: string;
};

export function mergeAggregatedError(
  list: AggregatedError[],
  incoming: { source: string; message: string; transient?: boolean; details?: string; now?: number },
): AggregatedError[] {
  const now = incoming.now ?? Date.now();
  const idx = list.findIndex((item) => item.source === incoming.source && item.message === incoming.message);
  if (idx >= 0) {
    const next = list.slice();
    const existing = next[idx];
    next[idx] = {
      ...existing,
      count: existing.count + 1,
      lastAt: now,
      transient: incoming.transient ?? existing.transient,
      details: incoming.details ?? existing.details,
    };
    return next;
  }
  return [
    {
      source: incoming.source,
      message: incoming.message,
      count: 1,
      firstAt: now,
      lastAt: now,
      transient: incoming.transient ?? false,
      details: incoming.details,
    },
    ...list,
  ].slice(0, 20);
}

export function clearErrorsBySource(list: AggregatedError[], source: string): AggregatedError[] {
  return list.filter((item) => item.source !== source);
}

export function clearTransientErrors(list: AggregatedError[]): AggregatedError[] {
  return list.filter((item) => !item.transient);
}

// X14: Notification preferences persisted to localStorage.
export type NotificationPrefs = {
  suppressRoutineSuccess: boolean;
  maxConcurrentToasts: number;
  desktopAlerts: boolean;
};

export const DEFAULT_NOTIFICATION_PREFS: NotificationPrefs = {
  suppressRoutineSuccess: true,
  maxConcurrentToasts: 2,
  desktopAlerts: false,
};

const PREFS_KEY = 'autohub-notification-prefs-v1';

export function loadNotificationPrefs(): NotificationPrefs {
  try {
    const raw = globalThis.localStorage?.getItem(PREFS_KEY);
    if (!raw) return { ...DEFAULT_NOTIFICATION_PREFS };
    const parsed = JSON.parse(raw) as Partial<NotificationPrefs>;
    return {
      suppressRoutineSuccess:
        typeof parsed.suppressRoutineSuccess === 'boolean'
          ? parsed.suppressRoutineSuccess
          : DEFAULT_NOTIFICATION_PREFS.suppressRoutineSuccess,
      maxConcurrentToasts:
        typeof parsed.maxConcurrentToasts === 'number' && parsed.maxConcurrentToasts >= 1 && parsed.maxConcurrentToasts <= 5
          ? Math.round(parsed.maxConcurrentToasts)
          : DEFAULT_NOTIFICATION_PREFS.maxConcurrentToasts,
      desktopAlerts:
        typeof parsed.desktopAlerts === 'boolean'
          ? parsed.desktopAlerts
          : DEFAULT_NOTIFICATION_PREFS.desktopAlerts,
    };
  } catch {
    return { ...DEFAULT_NOTIFICATION_PREFS };
  }
}

export function saveNotificationPrefs(prefs: NotificationPrefs): void {
  try {
    globalThis.localStorage?.setItem(PREFS_KEY, JSON.stringify(prefs));
  } catch {
    // Ignore storage quota or private-mode errors.
  }
}

// X01 & X15: Determine whether a routine success toast should be suppressed or deduplicated.
export function shouldShowSuccessToast(
  prefs: NotificationPrefs,
  opts: { visibleOnPage?: boolean; critical?: boolean } = {},
): boolean {
  if (opts.critical) return true;
  if (opts.visibleOnPage && prefs.suppressRoutineSuccess) return false;
  return true;
}

// X08: Undo record helper with expiry check.
export type UndoEntry = {
  id: string;
  label: string;
  createdAt: number;
  expiresAt: number;
  undo: () => void | Promise<void>;
};

export function createUndoEntry(
  label: string,
  undo: () => void | Promise<void>,
  ttlMs = 8000,
  now = Date.now(),
): UndoEntry {
  return {
    id: `undo-${now}-${Math.random().toString(36).slice(2, 7)}`,
    label,
    createdAt: now,
    expiresAt: now + ttlMs,
    undo,
  };
}

export function isUndoExpired(entry: UndoEntry, now = Date.now()): boolean {
  return now > entry.expiresAt;
}
