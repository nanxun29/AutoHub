// Navigation metadata, recent visits, favorites, view-state restoration, and overview customization (Q01, Q02, Q08, Q09, Q10, Q12, R05).

export type NavGroupKey = 'monitor' | 'automation' | 'system';

export type RouteMeta = {
  path: string;
  name: string;
  group: NavGroupKey;
  groupLabel: string;
  subtitle: string;
};

// Q01 & Q02: Unified page naming and scenario grouping while preserving all direct routes.
export const ROUTE_CATALOG: RouteMeta[] = [
  { path: '/', name: '运行总览', group: 'monitor', groupLabel: '监控与诊断', subtitle: '异常优先处理、成功率统计与设备实时状态' },
  { path: '/diagnostics', name: '诊断与性能', group: 'monitor', groupLabel: '监控与诊断', subtitle: '设备健康汇总、失败定位、成功率分析与实时性能指标' },
  { path: '/devices', name: '设备管理', group: 'automation', groupLabel: '自动化管理', subtitle: '配对设备、在线状态、健康权限与实机画面' },
  { path: '/plugins', name: '插件中心', group: 'automation', groupLabel: '自动化管理', subtitle: '流程草稿、版本发布与设备分发' },
  { path: '/tasks', name: '任务管理', group: 'automation', groupLabel: '自动化管理', subtitle: '按设备配置任务参数、分行执行与批量派发' },
  { path: '/orchestrations', name: '联动编排', group: 'automation', groupLabel: '自动化管理', subtitle: '多设备、多插件分阶段编排与跨设备共享变量' },
  { path: '/schedules', name: '定时计划', group: 'automation', groupLabel: '自动化管理', subtitle: '定时触发、调度策略、维护时段与依赖计划' },
  { path: '/logs', name: '执行记录', group: 'automation', groupLabel: '自动化管理', subtitle: '执行历史、实时日志、批量停止与失败排查' },
  { path: '/notifications', name: '通知接收端', group: 'system', groupLabel: '系统与集成', subtitle: '管理执行通知通道与告警推送' },
  { path: '/ai', name: 'AI 模型', group: 'system', groupLabel: '系统与集成', subtitle: '配置服务商连接、默认模型与连接测试' },
  { path: '/settings', name: '系统设置', group: 'system', groupLabel: '系统与集成', subtitle: '界面偏好、通知偏好、自动清理与项目备份' },
];

export function findRouteMeta(pathname: string): RouteMeta {
  const normalized = pathname === '/plugin-editor' ? '/plugins' : pathname;
  return ROUTE_CATALOG.find((item) => item.path === normalized) ?? ROUTE_CATALOG[0];
}

// Q10 & Q12: Recent visits and favorites persisted in localStorage with stale-entry pruning.
export type QuickEntry = {
  id: string;
  kind: 'page' | 'device' | 'plugin' | 'run';
  label: string;
  path: string;
  entityId?: string;
  visitedAt: number;
};

const RECENT_KEY = 'autohub-recent-visits-v1';
const FAVORITES_KEY = 'autohub-favorites-v1';
const MAX_RECENT = 8;

function readList<T>(key: string): T[] {
  try {
    const raw = globalThis.localStorage?.getItem(key);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? (parsed as T[]) : [];
  } catch {
    return [];
  }
}

function writeList<T>(key: string, value: T[]): void {
  try {
    globalThis.localStorage?.setItem(key, JSON.stringify(value));
  } catch {
    // Ignore storage errors.
  }
}

export function loadRecentVisits(): QuickEntry[] {
  return readList<QuickEntry>(RECENT_KEY).slice(0, MAX_RECENT);
}

export function recordRecentVisit(
  list: QuickEntry[],
  entry: Omit<QuickEntry, 'visitedAt'>,
  now = Date.now(),
): QuickEntry[] {
  const next = [
    { ...entry, visitedAt: now },
    ...list.filter((item) => item.id !== entry.id),
  ].slice(0, MAX_RECENT);
  writeList(RECENT_KEY, next);
  return next;
}

export function clearRecentVisits(): QuickEntry[] {
  writeList(RECENT_KEY, []);
  return [];
}

export function loadFavorites(): QuickEntry[] {
  return readList<QuickEntry>(FAVORITES_KEY);
}

export function toggleFavorite(
  list: QuickEntry[],
  entry: Omit<QuickEntry, 'visitedAt'>,
  now = Date.now(),
): QuickEntry[] {
  const exists = list.some((item) => item.id === entry.id);
  const next = exists
    ? list.filter((item) => item.id !== entry.id)
    : [{ ...entry, visitedAt: now }, ...list];
  writeList(FAVORITES_KEY, next);
  return next;
}

export function pruneQuickEntries(
  list: QuickEntry[],
  valid: { deviceIds: Set<string>; pluginIds: Set<string>; runIds?: Set<string> },
): QuickEntry[] {
  return list.filter((item) => {
    if (item.kind === 'page') return ROUTE_CATALOG.some((r) => r.path === item.path);
    if (item.kind === 'device') return !!item.entityId && valid.deviceIds.has(item.entityId);
    if (item.kind === 'plugin') return !!item.entityId && valid.pluginIds.has(item.entityId);
    if (item.kind === 'run' && valid.runIds) return !!item.entityId && valid.runIds.has(item.entityId);
    return true;
  });
}

// Q09: Save and restore list filters, pagination, and scroll position when returning from details.
export type ViewSnapshot = {
  filter?: string;
  page?: number;
  pageSize?: number;
  deviceId?: string;
  status?: string;
  onlineOnly?: boolean;
  activeOnly?: boolean;
  scrollY?: number;
};

const VIEW_STATE_KEY = 'autohub-view-snapshots-v1';

export function saveViewSnapshot(path: string, snapshot: ViewSnapshot): void {
  try {
    const raw = globalThis.sessionStorage?.getItem(VIEW_STATE_KEY);
    const map = raw ? (JSON.parse(raw) as Record<string, ViewSnapshot>) : {};
    map[path] = snapshot;
    globalThis.sessionStorage?.setItem(VIEW_STATE_KEY, JSON.stringify(map));
  } catch {
    // Ignore storage errors.
  }
}

export function loadViewSnapshot(path: string): ViewSnapshot | undefined {
  try {
    const raw = globalThis.sessionStorage?.getItem(VIEW_STATE_KEY);
    if (!raw) return undefined;
    const map = JSON.parse(raw) as Record<string, ViewSnapshot>;
    return map[path];
  } catch {
    return undefined;
  }
}

// R05: Customizable overview dashboard sections (show/hide, reorder, reset).
export type OverviewSectionId =
  | 'alerts'
  | 'metrics'
  | 'successRate'
  | 'upcoming'
  | 'devices'
  | 'recentRuns';

export type OverviewSectionConfig = {
  id: OverviewSectionId;
  label: string;
  visible: boolean;
};

export const DEFAULT_OVERVIEW_SECTIONS: OverviewSectionConfig[] = [
  { id: 'alerts', label: '异常与待处理', visible: true },
  { id: 'metrics', label: '核心指标卡片', visible: true },
  { id: 'successRate', label: '成功率分析', visible: true },
  { id: 'upcoming', label: '即将执行的计划', visible: true },
  { id: 'devices', label: '设备概况', visible: true },
  { id: 'recentRuns', label: '最近执行与进度', visible: true },
];

const OVERVIEW_KEY = 'autohub-overview-layout-v1';

export function loadOverviewSections(): OverviewSectionConfig[] {
  try {
    const raw = globalThis.localStorage?.getItem(OVERVIEW_KEY);
    if (!raw) return DEFAULT_OVERVIEW_SECTIONS.map((s) => ({ ...s }));
    const parsed = JSON.parse(raw) as OverviewSectionConfig[];
    if (!Array.isArray(parsed)) return DEFAULT_OVERVIEW_SECTIONS.map((s) => ({ ...s }));
    const validIds = new Set(DEFAULT_OVERVIEW_SECTIONS.map((s) => s.id));
    const seen = new Set<OverviewSectionId>();
    const out: OverviewSectionConfig[] = [];
    for (const item of parsed) {
      if (item && validIds.has(item.id) && !seen.has(item.id)) {
        seen.add(item.id);
        const def = DEFAULT_OVERVIEW_SECTIONS.find((d) => d.id === item.id)!;
        out.push({ id: item.id, label: def.label, visible: Boolean(item.visible) });
      }
    }
    for (const def of DEFAULT_OVERVIEW_SECTIONS) {
      if (!seen.has(def.id)) out.push({ ...def });
    }
    return out;
  } catch {
    return DEFAULT_OVERVIEW_SECTIONS.map((s) => ({ ...s }));
  }
}

export function saveOverviewSections(sections: OverviewSectionConfig[]): void {
  try {
    globalThis.localStorage?.setItem(OVERVIEW_KEY, JSON.stringify(sections));
  } catch {
    // Ignore storage errors.
  }
}

export function moveOverviewSection(
  sections: OverviewSectionConfig[],
  id: OverviewSectionId,
  direction: -1 | 1,
): OverviewSectionConfig[] {
  const idx = sections.findIndex((s) => s.id === id);
  const target = idx + direction;
  if (idx < 0 || target < 0 || target >= sections.length) return sections;
  const next = sections.slice();
  const [item] = next.splice(idx, 1);
  next.splice(target, 0, item);
  saveOverviewSections(next);
  return next;
}

export function toggleOverviewSection(
  sections: OverviewSectionConfig[],
  id: OverviewSectionId,
): OverviewSectionConfig[] {
  const next = sections.map((s) => (s.id === id ? { ...s, visible: !s.visible } : s));
  saveOverviewSections(next);
  return next;
}

export function resetOverviewSections(): OverviewSectionConfig[] {
  const defaults = DEFAULT_OVERVIEW_SECTIONS.map((s) => ({ ...s }));
  saveOverviewSections(defaults);
  return defaults;
}
