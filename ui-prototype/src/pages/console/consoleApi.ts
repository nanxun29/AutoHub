// Read-only console API client reusing ../api (C12, O06, O10, R03, R04, R06, R13, R15).
import { active, api, online, type Device, type Run } from '../../api';
import type { DeviceStateKey } from './terminology';

export type SuccessRateBucket = {
  key: string;
  label: string;
  done: number;
  failed: number;
  stopped: number;
  active: number;
  unconfirmed: number;
  unknown: number;
  total: number;
  denominator: number;
  successRate: number | null;
};

export type SuccessRateResponse = {
  period: string;
  since?: string;
  collectedAt: string;
  formula: string;
  summary: SuccessRateBucket;
  byDevice: SuccessRateBucket[];
  byPlugin: SuccessRateBucket[];
};

export type DiagnosticDeviceItem = {
  deviceId: string;
  name: string;
  state: DeviceStateKey;
  online: boolean;
  clientVersion?: string;
  lastSeen: string;
  health?: Device['health'];
  healthStale: boolean;
  capabilities?: Record<string, boolean>;
  issues: string[];
  checkSteps: string[];
  activeRunId?: string;
  activeRunStatus?: string;
  recentFailCount: number;
  lastFailureRunId?: string;
};

export type DiagnosticFailureItem = {
  runId: string;
  deviceId: string;
  deviceName: string;
  status: string;
  taskName: string;
  hasFailureImage: boolean;
  lastMessage: string;
  createdAt: string;
  updatedAt: string;
};

export type DiagnosticsOverviewResponse = {
  collectedAt: string;
  deviceCount: number;
  issueCount: number;
  devices: DiagnosticDeviceItem[];
  recentFailures: DiagnosticFailureItem[];
};

export type MetricValue = {
  available: boolean;
  avgMs?: number;
  p50Ms?: number;
  p95Ms?: number;
  maxMs?: number;
  sampleCount: number;
  reason?: string;
};

export type PerformanceResponse = {
  period: string;
  collectedAt: string;
  cached: boolean;
  minIntervalSec: number;
  onlineDevices: number;
  totalDevices: number;
  activeRuns: number;
  queuedRuns: number;
  runDuration: MetricValue;
  firstEventLatency: MetricValue;
  deviceCpu: MetricValue;
  deviceMemory: MetricValue;
};

export type ScheduleSummary = {
  id: string;
  name: string;
  deviceIds: string[];
  deviceId?: string;
  enabled: boolean;
  nextRunAt?: string;
  timeOfDay?: string;
  lastStatus?: string;
  lastError?: string;
  pauseReason?: string;
  groupName?: string;
  failureLimit?: number;
};

export function fetchSuccessRate(
  params: { period?: string; device?: string; plugin?: string } = {},
  signal?: AbortSignal,
): Promise<SuccessRateResponse> {
  const q = new URLSearchParams();
  if (params.period) q.set('period', params.period);
  if (params.device) q.set('device', params.device);
  if (params.plugin) q.set('plugin', params.plugin);
  const qs = q.toString();
  return api<SuccessRateResponse>(`/dashboard/success-rate${qs ? `?${qs}` : ''}`, { signal });
}

export function fetchDiagnosticsOverview(
  deviceId?: string,
  signal?: AbortSignal,
): Promise<DiagnosticsOverviewResponse> {
  const qs = deviceId ? `?device=${encodeURIComponent(deviceId)}` : '';
  return api<DiagnosticsOverviewResponse>(`/diagnostics/overview${qs ? qs : ''}`, { signal });
}

export function fetchPerformanceMetrics(
  params: { period?: string; device?: string } = {},
  signal?: AbortSignal,
): Promise<PerformanceResponse> {
  const q = new URLSearchParams();
  if (params.period) q.set('period', params.period);
  if (params.device) q.set('device', params.device);
  const qs = q.toString();
  return api<PerformanceResponse>(`/diagnostics/performance${qs ? `?${qs}` : ''}`, { signal });
}

export async function fetchSchedulesSummary(signal?: AbortSignal): Promise<ScheduleSummary[]> {
  const res = await api<ScheduleSummary[] | { schedules?: ScheduleSummary[] }>('/schedules', { signal });
  if (Array.isArray(res)) return res;
  return res?.schedules ?? [];
}

// R06 & R13: Pure device state classifier distinguishing online, busy, offline, unconfirmed, permission_issue, unknown.
export function classifyDeviceState(device: Device, runs: Run[], now = Date.now()): DeviceStateKey {
  const deviceRuns = runs.filter((r) => r.deviceId === device.id);
  if (deviceRuns.some((r) => r.status === 'unconfirmed')) return 'unconfirmed';
  const isOnline = now - Date.parse(device.lastSeen) < 18000;
  if (!isOnline) return 'offline';
  const health = device.health;
  if (!health || now - Date.parse(health.reportedAt) > 90_000) {
    return deviceRuns.some(active) ? 'busy' : 'unknown';
  }
  if (health.authorization && health.authorization !== 'GRANTED') {
    return 'permission_issue';
  }
  if (deviceRuns.some(active)) return 'busy';
  return 'online';
}

// R13: Distinct offline / unconfirmed / permission guidance steps.
export function getDeviceIssueGuidance(device: Device, state: DeviceStateKey): {
  summary: string;
  steps: string[];
} | null {
  if (state === 'unconfirmed') {
    return {
      summary: '设备在执行期间断联，状态待核实；已暂停新任务与重试。',
      steps: [
        '先在手机端确认当前任务是否已停止',
        '恢复手机网络连接后，前往「执行记录」核实或强停对应任务',
      ],
    };
  }
  if (state === 'offline') {
    return {
      summary: '设备已离线，近期未收到手机端心跳。',
      steps: [
        '确认手机端 AutoHub 处于运行状态且未被系统省电策略清理',
        '检查手机网络及管理端服务地址是否可达',
      ],
    };
  }
  if (state === 'permission_issue') {
    const ctrl = device.health?.controller || 'Shizuku / Root';
    return {
      summary: `${ctrl} 执行权限未就绪（${device.health?.authorization || '未知'}）。`,
      steps: [
        `在手机端打开 AutoHub，检查并重新授予 ${ctrl} 权限`,
        '授权完成后等待 30 秒或刷新页面确认状态恢复',
      ],
    };
  }
  if (state === 'unknown') {
    return {
      summary: '设备在线但暂无近期健康报告（超过 90 秒未上报）。',
      steps: [
        '等待下次心跳（每 30 秒上报一次）或升级至新版手机端',
      ],
    };
  }
  return null;
}

// R15: Respect device capability declarations when exposing quick actions.
export function canUseDeviceLiveScreen(device: Device): { allowed: boolean; reason?: string } {
  if (!online(device)) return { allowed: false, reason: '设备当前离线，无法采集实机画面' };
  if (device.capabilities && device.capabilities.screen === false) {
    return { allowed: false, reason: '当前手机端版本不支持实机画面采集' };
  }
  if (device.health && device.health.authorization && device.health.authorization !== 'GRANTED') {
    return { allowed: false, reason: `${device.health.controller} 权限未授权，无法采集实机画面` };
  }
  return { allowed: true };
}
