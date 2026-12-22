// Shared terminology, formatting, status taxonomy, confirmation copy, and error advice (V01-V14, P10, S11, F21, F22).

export type GlossaryEntry = {
  term: string;
  category: '设备' | '任务' | '插件' | 'AI' | '状态' | '诊断';
  definition: string;
  aliases?: string[];
  example?: string;
};

// V01: Searchable glossary used across pages and the glossary modal.
export const GLOSSARY: GlossaryEntry[] = [
  { term: '设备', category: '设备', definition: '已与管理端完成配对的 Android 终端，独立维护执行队列与权限状态。', aliases: ['手机端'] },
  { term: '手机端', category: '设备', definition: '运行在 Android 设备上的 AutoHub 客户端应用，负责接收指令、执行流程并回报日志。' },
  { term: '实机画面', category: '设备', definition: '实时采集的设备屏幕预览画面，可用于人工接管和画面核对。' },
  { term: '配对', category: '设备', definition: '通过一次性配对码将手机端绑定到当前管理端的过程，配对码具有时效性。' },
  { term: '设备状态待核实', category: '状态', definition: '设备在执行期间失联或超时，无法确认手机端是否仍在运行；核实或强停前会暂停新任务与重试。', aliases: ['状态未知'] },
  { term: '等待设备确认', category: '状态', definition: '指令已发送给设备，但尚未收到手机端开始执行的回执。', aliases: ['已发送'] },
  { term: '排队中', category: '状态', definition: '任务已进入该设备的独立队列，将在当前任务结束后按优先级与提交顺序派发。' },
  { term: '停止请求中', category: '状态', definition: '管理端已发送普通停止指令，正在等待手机端安全结束当前步骤并回报结果。', aliases: ['停止中'] },
  { term: '强停', category: '任务', definition: '强制解除管理端对设备的占用锁定；仅在设备失联或普通停止长时间无响应时使用，不会撤回手机端已发生的动作。' },
  { term: 'AI 流程助手', category: 'AI', definition: '在流程编辑器中辅助分析、生成或修改节点流程的智能助手。' },
  { term: '服务商', category: 'AI', definition: '提供 OpenAI 兼容接口的大模型服务平台（如通义千问、智谱、OpenAI、DeepSeek、本地 Ollama）。' },
  { term: 'AI 模型', category: 'AI', definition: '已配置的大模型连接与参数组合，供 AI 流程助手与失败诊断调用。' },
  { term: 'Pipeline 入口', category: '插件', definition: '插件包 pipeline JSON 中作为执行起点的节点名称，区分大小写。', example: 'Audit' },
  { term: '分行执行', category: '任务', definition: '按每行一个 JSON 对象依次运行任务，每行变量覆盖同名初始变量。', example: '{"city":"杭州"}' },
  { term: '失败现场', category: '诊断', definition: '任务失败时默认采集的截图与诊断日志，用于快速排查原因；录像需用户手动开启。' },
];

export function searchGlossary(keyword: string): GlossaryEntry[] {
  const q = keyword.trim().toLowerCase();
  if (!q) return GLOSSARY;
  return GLOSSARY.filter((entry) =>
    [entry.term, entry.category, entry.definition, ...(entry.aliases ?? []), entry.example ?? '']
      .join(' ')
      .toLowerCase()
      .includes(q),
  );
}

// V02: Unified action verbs.
export const VERBS = {
  save: '保存',
  publish: '发布',
  install: '安装',
  run: '执行',
  stop: '停止',
  forceStop: '强停',
  cancel: '取消',
  retry: '重试',
  delete: '删除',
  clear: '清理',
  export: '导出',
  import: '导入',
  pair: '配对',
  unpair: '解除配对',
  refresh: '刷新',
  reset: '重置',
  copy: '复制',
  diagnose: '诊断',
  preview: '预览',
} as const;

// V03 & V05: Unified domain names.
export const DOMAIN_NAMES = {
  product: 'AutoHub',
  device: '设备',
  mobileClient: '手机端',
  liveScreen: '实机画面',
  pairing: '配对',
  aiAssistant: 'AI 流程助手',
  aiModel: 'AI 模型',
  aiProvider: '服务商',
} as const;

export type SemanticTone = 'success' | 'processing' | 'warning' | 'error' | 'default';

export type StatusMeta = {
  code: string;
  label: string;
  shortLabel: string;
  tone: SemanticTone;
  symbol: 'check' | 'sync' | 'clock' | 'warning' | 'error' | 'stop' | 'question';
  description: string;
  terminal: boolean;
};

// V04, V12, P10, W07, S11: Unified run status taxonomy with unknown fallback.
export const RUN_STATUS_MAP: Record<string, StatusMeta> = {
  not_sent: {
    code: 'not_sent',
    label: '未发送',
    shortLabel: '未发送',
    tone: 'default',
    symbol: 'clock',
    description: '任务尚未派发到设备。',
    terminal: false,
  },
  waiting: {
    code: 'waiting',
    label: '排队中',
    shortLabel: '排队中',
    tone: 'default',
    symbol: 'clock',
    description: '已进入设备队列，等待前序任务结束。',
    terminal: false,
  },
  queued: {
    code: 'queued',
    label: '已发送 · 等待设备确认',
    shortLabel: '等待确认',
    tone: 'processing',
    symbol: 'clock',
    description: '指令已发送，尚未收到手机端开始执行回执。',
    terminal: false,
  },
  running: {
    code: 'running',
    label: '已确认 · 执行中',
    shortLabel: '执行中',
    tone: 'processing',
    symbol: 'sync',
    description: '手机端已确认并正在执行任务。',
    terminal: false,
  },
  stopping: {
    code: 'stopping',
    label: '停止请求中',
    shortLabel: '停止中',
    tone: 'warning',
    symbol: 'warning',
    description: '已发送停止指令，等待手机端结束并回报。',
    terminal: false,
  },
  timeout: {
    code: 'timeout',
    label: '执行超时',
    shortLabel: '超时',
    tone: 'error',
    symbol: 'warning',
    description: '超过预期时限未收到完成回报。',
    terminal: true,
  },
  unconfirmed: {
    code: 'unconfirmed',
    label: '状态未知 · 待核实',
    shortLabel: '待核实',
    tone: 'warning',
    symbol: 'question',
    description: '设备失联或回报中断，已暂停该设备的新任务与重试。',
    terminal: false,
  },
  done: {
    code: 'done',
    label: '已完成',
    shortLabel: '已完成',
    tone: 'success',
    symbol: 'check',
    description: '手机端已回报任务执行完成。',
    terminal: true,
  },
  failed: {
    code: 'failed',
    label: '执行失败',
    shortLabel: '失败',
    tone: 'error',
    symbol: 'error',
    description: '任务在执行过程中出错并终止。',
    terminal: true,
  },
  stopped: {
    code: 'stopped',
    label: '已停止',
    shortLabel: '已停止',
    tone: 'default',
    symbol: 'stop',
    description: '任务已按停止请求终止。',
    terminal: true,
  },
};

export function getRunStatusMeta(status?: string): StatusMeta {
  if (status && RUN_STATUS_MAP[status]) return RUN_STATUS_MAP[status];
  return {
    code: status || 'unknown',
    label: status ? `状态未知（${status}）` : '状态未知',
    shortLabel: '状态未知',
    tone: 'warning',
    symbol: 'question',
    description: '收到未识别的状态值，请刷新或核实设备状态。',
    terminal: false,
  };
}

export type DeviceStateKey = 'online' | 'busy' | 'offline' | 'unconfirmed' | 'permission_issue' | 'unknown';

export const DEVICE_STATUS_MAP: Record<DeviceStateKey, StatusMeta> = {
  online: {
    code: 'online',
    label: '在线空闲',
    shortLabel: '在线',
    tone: 'success',
    symbol: 'check',
    description: '手机端连接正常，可接收新任务。',
    terminal: false,
  },
  busy: {
    code: 'busy',
    label: '执行中',
    shortLabel: '忙碌',
    tone: 'processing',
    symbol: 'sync',
    description: '设备正在执行任务，新任务可加入队列。',
    terminal: false,
  },
  offline: {
    code: 'offline',
    label: '已离线',
    shortLabel: '离线',
    tone: 'default',
    symbol: 'stop',
    description: '未收到近期心跳，请检查手机端网络与后台保活。',
    terminal: false,
  },
  unconfirmed: {
    code: 'unconfirmed',
    label: '断联待核实',
    shortLabel: '待核实',
    tone: 'warning',
    symbol: 'question',
    description: '执行期间失联，核实或强停前禁止派发新任务与重试。',
    terminal: false,
  },
  permission_issue: {
    code: 'permission_issue',
    label: '权限异常',
    shortLabel: '权限异常',
    tone: 'warning',
    symbol: 'warning',
    description: 'Shizuku 或 Root 授权未就绪，可能影响执行或画面采集。',
    terminal: false,
  },
  unknown: {
    code: 'unknown',
    label: '状态未知',
    shortLabel: '未知',
    tone: 'warning',
    symbol: 'question',
    description: '尚未上报健康状态或数据已过期。',
    terminal: false,
  },
};

export function getDeviceStatusMeta(state?: string): StatusMeta {
  if (state && state in DEVICE_STATUS_MAP) {
    return DEVICE_STATUS_MAP[state as DeviceStateKey];
  }
  return DEVICE_STATUS_MAP.unknown;
}

// V06: Unified unit formatters separating 0 from unknown/unavailable.
export function formatDuration(ms?: number | null): string {
  if (ms === null || ms === undefined || Number.isNaN(ms) || ms < 0) return '未知';
  if (ms === 0) return '0 ms';
  if (ms < 1000) return `${Math.round(ms)} ms`;
  const seconds = ms / 1000;
  if (seconds < 60) return `${seconds.toFixed(seconds >= 10 ? 0 : 1)} 秒`;
  const minutes = Math.floor(seconds / 60);
  const remSec = Math.round(seconds % 60);
  if (minutes < 60) return remSec > 0 ? `${minutes} 分 ${remSec} 秒` : `${minutes} 分`;
  const hours = Math.floor(minutes / 60);
  const remMin = minutes % 60;
  return remMin > 0 ? `${hours} 小时 ${remMin} 分` : `${hours} 小时`;
}

export function formatBytes(bytes?: number | null): string {
  if (bytes === null || bytes === undefined || Number.isNaN(bytes) || bytes < 0) return '未知';
  if (bytes === 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = bytes;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  return `${value >= 100 || idx === 0 ? Math.round(value) : value.toFixed(1)} ${units[idx]}`;
}

export function formatPercent(ratio?: number | null, digits = 1): string {
  if (ratio === null || ratio === undefined || Number.isNaN(ratio)) return '未知';
  const pct = ratio * 100;
  if (pct === 0) return '0%';
  if (pct === 100) return '100%';
  return `${pct.toFixed(digits)}%`;
}

export function formatCount(value?: number | null, unit = '次'): string {
  if (value === null || value === undefined || Number.isNaN(value)) return '未知';
  return `${value} ${unit}`;
}

// Security redaction helper used by F22, V10, and diagnostics/logs.
const SENSITIVE_PATTERNS: [RegExp, string][] = [
  [/Authorization\s*:\s*Bearer\s+[^\s,;]+/gi, 'Authorization: Bearer ***'],
  [/Bearer\s+[A-Za-z0-9._-]{12,}/g, 'Bearer ***'],
  [/\bsk-[A-Za-z0-9_-]{8,}\b/g, 'sk-***'],
  [/((?:api[_-]?key|token|secret|password|passwd|cookie|captcha|verify[_-]?code|验证码|密钥|口令)\s*[:=]\s*["']?)([^"'\s,;}\]]+)/gi, '$1***'],
];

export function sanitizeSensitiveText(input: string): string {
  let out = input;
  for (const [pattern, replacement] of SENSITIVE_PATTERNS) {
    out = out.replace(pattern, replacement);
  }
  return out;
}

// V10 & F22: Structured error advice with cause, impact, and actionable recovery steps.
export type ErrorAdvice = {
  title: string;
  cause: string;
  impact: string;
  steps: string[];
  raw: string;
  transient: boolean;
};

export function classifyErrorAdvice(rawMessage: string, status?: number): ErrorAdvice {
  const safeRaw = sanitizeSensitiveText(rawMessage || '未知错误');
  const lower = safeRaw.toLowerCase();

  if (status === 401 || /未登录|登录已过期|unauthorized/.test(lower)) {
    return {
      title: '登录状态已失效',
      cause: '当前管理员会话已过期或被注销。',
      impact: '新的写入与查询操作会被拦截，当前页面草稿不会自动丢失。',
      steps: ['在弹出的登录框中重新输入管理员令牌', '登录成功后重试刚才的操作'],
      raw: safeRaw,
      transient: false,
    };
  }
  if (status === 403 || /无权限|forbidden|permission/.test(lower)) {
    return {
      title: '权限不足',
      cause: '当前会话或设备未获得执行该操作所需的权限。',
      impact: '本次操作未生效。',
      steps: ['检查设备端 Shizuku 或 Root 授权状态', '确认当前账号与设备绑定关系是否有效'],
      raw: safeRaw,
      transient: false,
    };
  }
  if (/network|failed to fetch|load failed|网络不可用|timeout|超时|连接|aborted|502|503|504/.test(lower) || (status !== undefined && status >= 500)) {
    return {
      title: '网络或服务暂时不可用',
      cause: '与服务端通信超时、网络波动或服务正在重启。',
      impact: '当前请求未收到确认结果，页面已保留已有数据。',
      steps: ['等待数秒后点击「重试」', '若持续失败，请检查服务端运行状态与网络连接'],
      raw: safeRaw,
      transient: true,
    };
  }
  if (/待核实|unconfirmed|离线|offline/.test(lower)) {
    return {
      title: '设备当前不可派发',
      cause: '目标设备已离线或处于「状态未知 · 待核实」锁定状态。',
      impact: '为防止重复操作，新任务与重试已被暂停。',
      steps: ['在手机端确认任务是否已结束并恢复网络', '前往「执行记录」核实对应记录，确认安全后再继续派发'],
      raw: safeRaw,
      transient: false,
    };
  }
  return {
    title: '操作未能完成',
    cause: safeRaw,
    impact: '本次请求未生效，已有配置不会被静默覆盖。',
    steps: ['核对输入参数与目标对象状态', '点击「重试」，或复制错误详情排查'],
    raw: safeRaw,
    transient: false,
  };
}

// V11 & X09: Standardized confirmation dialog copy.
export function buildConfirmCopy(opts: {
  action: string;
  target: string;
  count?: number;
  consequences: string[];
  irreversible?: boolean;
}): { title: string; description: string; okText: string } {
  const countText = opts.count && opts.count > 1 ? `（共 ${opts.count} 项）` : '';
  const suffix = opts.irreversible ? '此操作不可撤销。' : '';
  return {
    title: `确认${opts.action}「${opts.target}」${countText}？`,
    description: [...opts.consequences, suffix].filter(Boolean).join(' '),
    okText: `确认${opts.action}`,
  };
}

// V14 & F21: Standardized empty-state taxonomy.
export type EmptyStateKind = 'first_use' | 'no_records' | 'no_match' | 'no_permission' | 'offline' | 'error';

export const EMPTY_STATE_DEFAULTS: Record<EmptyStateKind, { title: string; description: string }> = {
  first_use: {
    title: '尚未配置',
    description: '完成首次配置后即可开始使用该功能。',
  },
  no_records: {
    title: '暂无记录',
    description: '目前还没有可展示的数据。',
  },
  no_match: {
    title: '没有匹配的结果',
    description: '当前筛选或搜索条件下无数据，可清除条件后查看全部内容。',
  },
  no_permission: {
    title: '暂无访问或执行权限',
    description: '请先在手机端或系统配置中授予所需权限。',
  },
  offline: {
    title: '设备当前离线',
    description: '设备重新连接管理端后将自动恢复可用状态。',
  },
  error: {
    title: '数据加载失败',
    description: '请检查服务连接后点击重试。',
  },
};
