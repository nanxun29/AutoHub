import { useSyncExternalStore } from 'react';

export const scenarios = { online: '在线运行', offline: '连接中断', reconnected: '恢复连接', unbound: '未绑定' };
export type Scenario = keyof typeof scenarios;
export const modes = ['独立模式', '混合模式', '远程托管模式'] as const;
export type Mode = (typeof modes)[number];
export type Plugin = { id: string; name: string; version: string; description: string; task: string };
type PublishedPlugin = Plugin & { archive: string };
export type CatalogEntry = { draft: Plugin; published?: PublishedPlugin };
const seedPlugins: Plugin[] = [
  { id: 'daily', name: 'Android 日常巡检', version: '1.4.2', description: '检查示例应用状态并记录结果', task: '应用巡检' },
  { id: 'notes', name: '示例便笺', version: '0.9.0', description: '运行本地便笺的基础检查', task: '便笺检查' },
  { id: 'screen', name: '屏幕校验', version: '2.1.0', description: '验证设备屏幕截图是否可读', task: '屏幕校验' },
];
export const devices = [
  { id: 'pixel', name: 'Pixel 8 · 主执行机', os: 'Android 15', mode: '混合模式', count: 2, sync: '10:42:08' },
  { id: 'test', name: 'Galaxy A54 · 测试机', os: 'Android 14', mode: '远程托管模式', count: 1, sync: '10:41:56' },
  { id: 'backup', name: 'Pixel 6a · 备用机', os: 'Android 14', mode: '混合模式', count: 1, sync: '10:21:04' },
];

export type Device = (typeof devices)[number];
export type TaskConfig = { target: string; count: number; detailLog: boolean };
export const defaultConfiguration: TaskConfig = { target: '示例应用', count: 1, detailLog: true };
export type ManagedTask = TaskConfig & { id: string; name: string; pluginId: string };
export type RunState = 'pending' | 'running' | 'done' | 'stopped' | 'failed';
export type RunPhase = 'queued' | 'preparing' | 'checking' | 'reporting' | 'finished';
export const phaseLabels: Record<RunPhase, string> = { queued: '等待设备确认', preparing: '准备环境', checking: '执行任务', reporting: '保存结果', finished: '完成' };
export type Run = {
  id: string;
  task: string;
  taskId?: string;
  plugin: string;
  version: string;
  origin: '远程' | '本地';
  time: string;
  updated: string;
  status: RunState;
  phase: RunPhase;
  progress: number;
  synced: boolean;
  logs: { time: string; content: string }[];
};
export type LocalPlan = { id: string; plugin: string; time: string; enabled: boolean };
export const runLabels: Record<RunState, string> = {
  pending: '等待设备确认', running: '执行中', done: '已完成', stopped: '已停止', failed: '等待超时',
};

function initialState() {
  const catalog: CatalogEntry[] = seedPlugins.map((plugin) => ({ draft: plugin, published: { ...plugin, archive: `${plugin.id}-${plugin.version}.zip` } }));
  const installed = seedPlugins.slice(0, 2);
  return {
    scenario: 'online' as Scenario,
    syncing: false,
    dark: false,
    mode: '混合模式' as Mode,
    catalog,
    installed,
    reportedInstalled: installed,
    runs: [] as Run[],
    snapshots: [] as Run[],
    configurations: {} as Record<string, TaskConfig | undefined>,
    managedTasks: installed.map((plugin, index): ManagedTask => ({
      ...defaultConfiguration, id: `task-${index + 1}`, name: plugin.task, pluginId: plugin.id,
    })),
    nextTask: installed.length + 1,
    plans: [{ id: 'plan-1', plugin: 'daily', time: '09:00', enabled: true }] as LocalPlan[],
    nextRun: 1,
    nextPlan: 2,
    lastSync: '10:42:08',
    tick: 0,
    notice: '',
  };
}

export type Demo = ReturnType<typeof initialState>;
let state = initialState();
let generation = 0;
let connection = 0;
let noticeTimer: ReturnType<typeof setTimeout>;
const listeners = new Set<() => void>();

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

function update(edit: (draft: Demo) => void) {
  const draft = structuredClone(state);
  edit(draft);
  state = draft;
  listeners.forEach((listener) => listener());
}

export function useDemo() {
  return useSyncExternalStore(subscribe, () => state);
}

export const disconnected = (demo: Demo) => demo.scenario === 'offline' || demo.scenario === 'unbound';
export const localMode = (demo: Demo) => demo.scenario === 'unbound' ? '独立模式' : demo.mode;
export const canRemote = (demo: Demo) => !disconnected(demo) && !demo.syncing && localMode(demo) !== '独立模式';
export const webRuns = (demo: Demo) => disconnected(demo) || demo.syncing ? demo.snapshots : demo.runs.filter((run) => run.synced);
export const localRuns = (demo: Demo) => demo.runs.filter((run) => run.status !== 'pending' && run.status !== 'failed');
export const isActive = (run: Run) => run.status === 'pending' || run.status === 'running';
export const canPublish = (entry: CatalogEntry) => !entry.published || JSON.stringify(entry.draft) !== JSON.stringify(pluginFields(entry.published));

function pluginFields({ id, name, version, description, task }: Plugin): Plugin {
  return { id, name, version, description, task };
}

export function draftError(draft: Plugin, editingId?: string) {
  if (!/^[a-z][a-z0-9._-]*$/.test(draft.id)) return '插件标识须以小写字母开头，可使用数字、点、下划线和连字符。';
  if (editingId ? draft.id !== editingId : state.catalog.some((entry) => entry.draft.id === draft.id)) return '插件标识已占用或无法修改。';
  if (!draft.name || !draft.task) return '请填写插件名称和任务名称。';
  if (!/^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(draft.version)) return '请输入数字版本号，例如 1.0.0。';
  return '';
}

export function savePlugin(values: Plugin, editingId?: string) {
  const draft = pluginFields({ id: values.id.trim(), name: values.name.trim(), version: values.version.trim(), description: values.description?.trim() || '', task: values.task.trim() });
  const error = draftError(draft, editingId);
  if (error) return error;
  update((next) => {
    const entry = next.catalog.find((item) => item.draft.id === editingId);
    if (entry) entry.draft = draft;
    else next.catalog.push({ draft });
  });
  notice('插件草稿已保存');
  return '';
}

function newerVersion(candidate: string, existing: string) {
  const current = existing.split('.').map(BigInt);
  const proposed = candidate.split('.').map(BigInt);
  const difference = proposed.findIndex((part, index) => part !== current[index]);
  return difference >= 0 && proposed[difference] > current[difference];
}

export function publishPlugin(id: string, file?: Pick<File, 'name' | 'size'>) {
  const entry = state.catalog.find((item) => item.draft.id === id);
  if (!entry) return '插件草稿不存在。';
  const error = draftError(entry.draft, id);
  if (error) return error;
  if (entry.published && !newerVersion(entry.draft.version, entry.published.version)) return `发布版本须高于 ${entry.published.version}。`;
  if (!file) return '请选择插件包。';
  if (!/\.zip$/i.test(file.name)) return '请选择 ZIP 格式的插件包。';
  if (file.size === 0) return '插件包为空，请重新选择。';
  update((next) => {
    const item = next.catalog.find((plugin) => plugin.draft.id === id)!;
    item.published = { ...item.draft, archive: file.name };
  });
  notice('插件已发布');
  return '';
}

export function deviceConnection(demo: Demo, device: Device) {
  if (device.id === 'backup') return '离线';
  if (device.id !== 'pixel') return '在线';
  if (demo.scenario === 'unbound') return '未绑定';
  if (demo.syncing) return '同步中';
  return disconnected(demo) ? '离线' : '在线';
}

export function clock(demo: Demo) {
  const time = 10 * 3600 + 42 * 60 + 8 + demo.tick;
  return [Math.floor(time / 3600) % 24, Math.floor(time / 60) % 60, time % 60]
    .map((part) => String(part).padStart(2, '0')).join(':');
}

function notice(message: string) {
  clearTimeout(noticeTimer);
  update((draft) => { draft.notice = message; });
  noticeTimer = setTimeout(() => update((draft) => { draft.notice = ''; }), 2800);
}

export function resetDemo() {
  generation++;
  connection++;
  clearTimeout(noticeTimer);
  const dark = state.dark;
  state = { ...initialState(), dark };
  notice('演示已重置');
}

export function toggleTheme() {
  update((draft) => { draft.dark = !draft.dark; });
}

export function setMode(mode: Mode) {
  update((draft) => { draft.mode = mode; });
  notice('管理模式已更新');
}

export function setScenario(scenario: Scenario) {
  if (scenario === state.scenario) return;
  const previous = state;
  const ticket = ++connection;
  const syncing = scenario === 'reconnected' || (scenario === 'online' && (disconnected(previous) || previous.syncing));
  update((draft) => {
    draft.snapshots = structuredClone(webRuns(previous));
    draft.scenario = scenario;
    draft.syncing = syncing;
  });
  if (!syncing) return;
  setTimeout(() => {
    if (ticket !== connection) return;
    update((draft) => {
      draft.syncing = false;
      draft.reportedInstalled = [...draft.installed];
      draft.runs.forEach((run) => { run.synced = true; });
      draft.tick += 4;
      draft.lastSync = clock(draft);
    });
    notice('同步完成，Web 已更新设备执行记录');
  }, 1000);
}

export function installPlugin(id: string, local: boolean) {
  const published = state.catalog.find((entry) => entry.draft.id === id)?.published;
  const previous = state.installed.find((plugin) => plugin.id === id);
  if (!published || (!local && !canRemote(state)) || previous?.version === published.version) return;
  update((draft) => {
    const installed = pluginFields(published);
    draft.installed = [...draft.installed.filter((plugin) => plugin.id !== id), installed];
    if (!disconnected(draft) && !draft.syncing) draft.reportedInstalled = [...draft.installed];
  });
  notice(previous ? '插件已更新' : '插件已安装');
}

export function saveConfiguration(id: string, config: TaskConfig) {
  update((draft) => { draft.configurations[id] = config; });
  notice('任务配置已保存');
}

export function saveManagedTask(values: Omit<ManagedTask, 'id'>, id?: string) {
  const name = values.name?.trim();
  if (!name) return '请填写任务名称。';
  if (id && !state.managedTasks.some((task) => task.id === id)) return '任务已不存在。';
  if (!state.reportedInstalled.some((plugin) => plugin.id === values.pluginId)) return '请选择已安装的插件任务。';
  if (!Number.isInteger(values.count) || values.count < 1 || values.count > 5) return '执行次数须为 1 至 5 的整数。';
  update((draft) => {
    const task = { ...values, name, id: id ?? `task-${draft.nextTask++}` };
    draft.managedTasks = id ? draft.managedTasks.map((entry) => entry.id === id ? task : entry) : [...draft.managedTasks, task];
  });
  notice(id ? '任务已更新' : '任务已新增');
  return '';
}

export function deleteManagedTask(id: string) {
  if (state.runs.some((run) => run.taskId === id && isActive(run))) return '任务还在执行，请先停止或等待完成。';
  if (!state.managedTasks.some((task) => task.id === id)) return '任务已不存在。';
  update((draft) => { draft.managedTasks = draft.managedTasks.filter((task) => task.id !== id); });
  notice('任务已删除');
  return '';
}

export function startManagedTask(id: string) {
  const task = state.managedTasks.find((entry) => entry.id === id);
  if (!task || state.runs.some((run) => run.taskId === id && isActive(run))) return;
  const plugin = state.installed.find(({ id: pluginId }) => pluginId === task.pluginId);
  if (!plugin) return;
  const { target, count, detailLog } = task;
  return startRun(plugin, { target, count, detailLog }, false, task);
}

function advance(id: string, status: RunState, phase: RunPhase, progress: number, content: string) {
  update((draft) => {
    const run = draft.runs.find((entry) => entry.id === id);
    if (!run || !isActive(run)) return;
    draft.tick += 2;
    run.status = status;
    run.phase = phase;
    run.progress = progress;
    run.updated = clock(draft);
    run.logs.push({ time: run.updated, content });
    if (!disconnected(draft) && !draft.syncing) {
      run.synced = true;
      draft.lastSync = run.updated;
    } else {
      run.synced = false;
    }
  });
}

export function startRun(plugin: Plugin, config: TaskConfig, local: boolean, managedTask?: ManagedTask) {
  const installed = state.installed.find(({ id }) => id === plugin.id);
  if (!installed || (!local && !canRemote(state))) return;
  const id = `RUN-${String(state.nextRun).padStart(3, '0')}`;
  update((draft) => {
    draft.nextRun++;
    draft.tick += 7;
    if (!managedTask) draft.configurations[plugin.id] = config;
    const time = clock(draft);
    draft.runs.unshift({ id, task: managedTask?.name ?? installed.task, taskId: managedTask?.id, plugin: installed.name, version: installed.version, origin: local ? '本地' : '远程',
      time, updated: time, status: local ? 'running' : 'pending', phase: local ? 'preparing' : 'queued', progress: local ? 8 : 0,
      synced: !disconnected(draft) && !draft.syncing,
      logs: [{ time, content: local ? '本地引擎已启动' : '远程指令已下发' }],
    });
    if (!disconnected(draft) && !draft.syncing) draft.lastSync = time;
  });
  const ticket = generation;
  const schedule = (delay: number, action: () => void) => setTimeout(() => {
    if (ticket === generation && state.runs.some((run) => run.id === id && isActive(run))) action();
  }, delay);
  if (!local) schedule(1400, () => {
    if (canRemote(state)) advance(id, 'running', 'preparing', 8, '设备已确认指令');
    else advance(id, 'failed', 'queued', 0, '设备未确认，指令已超时');
  });
  schedule(3000, () => advance(id, 'running', 'preparing', 20, `已加载插件 ${installed.version}`));
  schedule(4900, () => advance(id, 'running', 'checking', 40, config.detailLog ? `正在检查${config.target}，共 ${config.count} 次` : '开始执行'));
  schedule(6800, () => advance(id, 'running', 'checking', 66, '已通过应用状态检查'));
  schedule(8500, () => advance(id, 'running', 'reporting', 88, '正在写入执行记录'));
  schedule(10100, () => advance(id, 'done', 'finished', 100, `执行完成，成功 ${config.count} 次`));
  return id;
}

export function stopRun(run: Run) {
  advance(run.id, 'stopped', run.phase, run.progress, '任务已手动停止');
}

export function savePlan(plan: Omit<LocalPlan, 'id'> & { id?: string }) {
  update((draft) => {
    const existing = draft.plans.find((entry) => entry.id === plan.id);
    if (existing) Object.assign(existing, plan);
    else draft.plans.push({ ...plan, id: `plan-${draft.nextPlan++}` });
  });
  notice('本地计划已保存');
}

export function togglePlan(id: string) {
  update((draft) => {
    const plan = draft.plans.find((entry) => entry.id === id);
    if (plan) plan.enabled = !plan.enabled;
  });
}
