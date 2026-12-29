export type Action = { id: string; name: string; entry: string; group?: string; defaultCheck?: boolean };
export type DisplayConfig = { ignoreAppOrientation?: boolean; preserveNative?: boolean; density?: number; mode: 'force_16_9' | 'widescreen_roi' | 'none'; width?: number; height?: number; orientation?: 'landscape' | 'portrait' | 'keep' };
export type AgentConfig = { entry?: string };
export type Manifest = { budgetSeconds?: number; id: string; name: string; version: string; description: string; tasks: Action[]; display?: DisplayConfig; agent?: AgentConfig };
export type Device = {
  clientVersion?: string; connectedAt?: string; capabilities?: Record<string,boolean>;
  autoUpdatePlugins?: boolean;
  health?: { clockOffsetSeconds?:number;deviceMillis?:number;battery:number; charging:boolean; freeBytes:number; controller:string; authorization:string; pythonRuntime?:string; reportedAt:string };
  id: string; name: string; lastSeen: string; installed: Record<string, string> };
export type Task = { id: string; deviceId: string; pluginId: string; actionId: string; name: string; configuration: { count: number; rows?: Record<string,string>[]; vars?: Record<string, string> }; position: number; enabled?: boolean };
export type Run = { id: string; deviceId: string; source: 'web' | 'android' | 'schedule' | 'webhook' | 'ai' | string; status: string; currentItem: number; progress: number; hasFailureImage?: boolean; createdAt: string; items: { name: string; pluginId: string; version: string }[] };
export type RunEvent = { runId: string; sequence: number; status: string; progress: number; currentItem: number; message: string; createdAt: string };
export type Workspace = {
  upstreamUpdates?: string[];
  devices: Device[]; tasks: Task[]; runs: Run[];
  workflowIds: string[];
  plugins: { id: string; draft: Manifest }[];
  versions: { shared?:boolean; createdAt:string; pluginId: string; version: string; manifest: Manifest }[];
};

export class APIError extends Error {
  constructor(public readonly status: number, message: string, public readonly details?: {
    document?: string; line?: number; column?: number; nodeId?: string;
    errors?: { nodeId?: string; message: string }[];
  }) { super(message); }
}

export async function api<T = void>(path: string, options: RequestInit = {}): Promise<T> {
  const response = await fetch(`/api/v1${path}`, { ...options, credentials: 'same-origin' });
  if (!response.ok) {
    // Verify session loss promptly on failed edits without replaying any writes.
    if (response.status === 401 && path !== '/workspace' && !path.startsWith('/session')) {
      window.dispatchEvent(new Event('autohub:unauthorized'));
    }
    const body = await response.json().catch(() => undefined) as ({ error?: string } & APIError['details']);
    throw new APIError(response.status, body?.error ?? `请求失败（${response.status}）`, body);
  }
  return response.status === 204 || response.status === 202 && response.headers.get('Content-Length') === '0'
    ? undefined as T : response.text().then((body) => body ? JSON.parse(body) as T : undefined as T);
}

export function json(method: string, body: unknown): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) };
}

export async function gzipJson(method: string, body: unknown): Promise<RequestInit> {
  const raw = JSON.stringify(body);
  if (raw.length < 32 * 1024 || typeof CompressionStream === 'undefined') {
    return { method, headers: { 'Content-Type': 'application/json' }, body: raw };
  }
  try {
    const stream = new Blob([raw]).stream().pipeThrough(new CompressionStream('gzip'));
    const compressed = await new Response(stream).arrayBuffer();
    return {
      method,
      headers: {
        'Content-Type': 'application/json',
        'Content-Encoding': 'gzip',
      },
      body: compressed,
    };
  } catch {
    return { method, headers: { 'Content-Type': 'application/json' }, body: raw };
  }
}

export async function downloadFile(path: string, fallbackName: string): Promise<void> {
  const response = await fetch(`/api/v1${path}`, { credentials: 'same-origin' });
  if (!response.ok) {
    if (response.status === 401) {
      window.dispatchEvent(new Event('autohub:unauthorized'));
    }
    const body = await response.json().catch(() => undefined) as ({ error?: string } & APIError['details']);
    throw new APIError(response.status, body?.error ?? `导出失败（${response.status}）`, body);
  }
  const blob = await response.blob();
  const disposition = response.headers.get('Content-Disposition') ?? '';
  const match = /filename\*?=(?:UTF-8''|")?([^";\n]+)/i.exec(disposition);
  const filename = match ? decodeURIComponent(match[1].replace(/"/g, '').trim()) : fallbackName;
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  a.click();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}

export const online = (device: Device) => Date.now() - Date.parse(device.lastSeen) < 18000;
export const active = (run: Run) => ['waiting', 'queued', 'running', 'stopping', 'unconfirmed'].includes(run.status);
export const statusLabel: Record<string, string> = { waiting: '排队中', unconfirmed: '设备状态待核实', queued: '等待设备确认', running: '执行中', stopping: '停止中', stopped: '已停止', failed: '失败', done: '已完成' };
export const displayTime = (time: string) => new Date(time).toLocaleString('zh-CN', { hour12: false });
