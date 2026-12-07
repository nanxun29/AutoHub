import { ApiOutlined, AppstoreOutlined, ArrowLeftOutlined, CalendarOutlined, CheckCircleOutlined, ClockCircleOutlined, CodeOutlined, DownOutlined, FileTextOutlined, HomeOutlined, LinkOutlined, PlayCircleOutlined, PlusOutlined, RightOutlined, SafetyOutlined, SearchOutlined, SettingOutlined, StopOutlined, UnorderedListOutlined, VideoCameraOutlined, WifiOutlined } from '@ant-design/icons';
import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react';
import { clock, defaultConfiguration, disconnected, installPlugin, isActive, localMode, localRuns, modes, phaseLabels, runLabels, saveConfiguration, savePlan, setMode, setScenario, startRun, stopRun, togglePlan, toggleTheme, type Demo, type LocalPlan, type Mode, type Plugin, type Run, type TaskConfig } from './demo';
import './android.css';

const tabs = { home: ['首页', <HomeOutlined />], tasks: ['任务', <UnorderedListOutlined />], schedule: ['计划', <CalendarOutlined />], settings: ['设置', <SettingOutlined />] } as const;
type Tab = keyof typeof tabs;
type Sheet = { kind: 'add' | 'plugins' } | { kind: 'options'; plugin: Plugin } | { kind: 'plan'; plan?: LocalPlan };
type Configuration = 'default' | 'custom';

function Panel({ title, extra, children }: { title: string; extra?: ReactNode; children: ReactNode }) {
  return <section className="maa-panel"><header><h3>{title}</h3>{extra}</header>{children}</section>;
}

function Row({ icon, label, description, children }: { icon?: ReactNode; label: string; description?: string; children?: ReactNode }) {
  return <div className="maa-row">{icon && <span className="maa-row-icon" aria-hidden="true">{icon}</span>}<div className="maa-row-content"><strong>{label}</strong>{description && <small>{description}</small>}</div>{children}</div>;
}

function IconButton({ label, icon, onClick }: { label: string; icon: ReactNode; onClick: () => void }) {
  return <button type="button" className="maa-icon-button" aria-label={label} onClick={onClick}>{icon}</button>;
}

function BottomSheet({ title, close, children }: { title: string; close: () => void; children: ReactNode }) {
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => { dialog.current?.showModal(); }, []);
  return <dialog className="maa-sheet" ref={dialog} aria-label={title} onCancel={(event) => { event.preventDefault(); close(); }}>
    <div className="maa-sheet-content"><header><h3>{title}</h3><button className="maa-text" type="button" onClick={close}>关闭</button></header>{children}</div>
  </dialog>;
}

function OptionsForm({ plugin, config, close }: { plugin: Plugin; config: TaskConfig; close: () => void }) {
  return <form className="maa-form" onSubmit={(event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    saveConfiguration(plugin.id, { target: String(fields.get('target')), count: Number(fields.get('count')), detailLog: fields.has('detailLog') });
    close();
  }}>
    <label>目标应用<select name="target" defaultValue={config.target}><option>示例应用</option><option>测试便笺</option></select></label>
    <label>执行次数<input name="count" type="number" min={1} max={5} required defaultValue={config.count} /></label>
    <label className="maa-check"><input name="detailLog" type="checkbox" defaultChecked={config.detailLog} />记录详细日志</label>
    <button className="maa-primary" type="submit">保存参数</button>
  </form>;
}

function PlanForm({ plan, plugins, done }: { plan?: LocalPlan; plugins: Plugin[]; done: () => void }) {
  return <form className="maa-form" onSubmit={(event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const values = new FormData(event.currentTarget);
    savePlan({ id: plan?.id, plugin: String(values.get('plugin')), time: String(values.get('time')), enabled: values.has('enabled') });
    done();
  }}>
    <label>任务<select name="plugin" defaultValue={plan?.plugin}>{plugins.map((plugin) => <option key={plugin.id} value={plugin.id}>{plugin.task}</option>)}</select></label>
    <label>每天执行时间<input type="time" name="time" required defaultValue={plan?.time ?? '09:00'} /></label>
    <label className="maa-check"><input type="checkbox" name="enabled" defaultChecked={plan?.enabled ?? true} />启用计划</label>
    <button className="maa-primary" type="submit">保存计划</button>
  </form>;
}

function RunLog({ run }: { run?: Run }) {
  const latestLine = useRef<HTMLLIElement>(null);
  useEffect(() => { latestLine.current?.scrollIntoView({ block: 'nearest' }); }, [run?.id, run?.logs.length]);
  if (!run) return <p className="maa-empty">暂无执行记录</p>;
  return <div className="maa-runtime">
    <div className="maa-run-header"><div><strong>{run.task}</strong><small>{run.id} · {run.origin} · {run.version}{!run.synced && ' · 待同步'}</small></div><span role="status">{isActive(run) ? phaseLabels[run.phase] : runLabels[run.status]}</span></div>
    <div className="maa-progress-row"><progress value={run.progress} max={100} aria-label="执行进度" /><strong>{run.progress}%</strong></div>
    <ol className="maa-log" role="log" aria-label="运行日志">{run.logs.map(({ time, content }, index) => <li key={index} ref={index === run.logs.length - 1 ? latestLine : undefined}><time>{time}</time><span>{content}</span></li>)}</ol>
  </div>;
}

export function Android({ demo }: { demo: Demo }) {
  const [tab, setTab] = useState<Tab>('home');
  const [sheet, setSheet] = useState<Sheet>();
  const [expandedPermissions, setExpandedPermissions] = useState(false);
  const [foreground, setForeground] = useState(true);
  const [resource, setResource] = useState(demo.installed[0]?.id);
  const [profile, setProfile] = useState<Configuration>('default');
  const [taskIds, setTaskIds] = useState<Record<Configuration, string[]>>({ default: ['daily', 'notes'], custom: [] });
  const [selection, setSelection] = useState<Partial<Record<Configuration, string>>>({ default: 'daily' });
  const [workspace, setWorkspace] = useState<'list' | 'log'>('list');
  const [logId, setLogId] = useState<string>();
  const [search, setSearch] = useState('');
  const [searchOpen, setSearchOpen] = useState(false);
  const [runControls, setRunControls] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);

  const runs = localRuns(demo);
  const active = runs.find(isActive);
  const activeId = active?.id;
  const shownRun = runs.find((run) => run.id === logId) ?? active ?? runs[0];
  const installed = demo.installed;
  const taskList = taskIds[profile].map((id) => installed.find((plugin) => plugin.id === id)).filter((plugin): plugin is Plugin => !!plugin);
  const current = taskList.find((plugin) => plugin.id === selection[profile]) ?? taskList[0];
  const connectivity = demo.scenario === 'unbound' ? '未绑定' : disconnected(demo) ? '云端离线' : demo.syncing ? '同步中' : '已连接';

  useEffect(() => { heading.current?.focus({ preventScroll: true }); }, [tab]);
  useEffect(() => {
    if (activeId) { setLogId(activeId); setWorkspace('log'); }
  }, [activeId]);

  function runTask() {
    if (!current) return;
    const id = startRun(current, demo.configurations[current.id] ?? defaultConfiguration, true);
    if (id) { setTab('tasks'); setLogId(id); setWorkspace('log'); }
  }

  function openLogs(run?: Run) {
    setLogId(run?.id);
    setWorkspace('log');
    setTab('tasks');
  }

  function switchProfile(next: Configuration) {
    setProfile(next);
    setWorkspace('list');
  }

  function addTask(plugin: Plugin) {
    setTaskIds((profiles) => ({ ...profiles, [profile]: [...profiles[profile], plugin.id] }));
    setSelection((profiles) => ({ ...profiles, [profile]: plugin.id }));
    setWorkspace('list');
    setSheet(undefined);
  }

  function runMode() {
    return <div className="maa-segment" role="group" aria-label="运行方式"><button type="button" aria-pressed={foreground} onClick={() => setForeground(true)}>前台运行</button><button type="button" aria-pressed={!foreground} onClick={() => setForeground(false)}>后台运行</button></div>;
  }

  function home() {
    return <div className="maa-stack">
      <section className="maa-overview">
        <div className="maa-app-mark"><AppstoreOutlined /></div><div><strong>AutoHub</strong><small>Pixel 8 · Android 15</small></div>
        <span className="maa-service"><i />{active ? '运行中' : '服务就绪'}</span>
      </section>
      <Panel title="资源" extra={<button className="maa-text" type="button" onClick={() => setSheet({ kind: 'plugins' })}>管理插件</button>}>
        <select aria-label="当前资源" className="maa-select" value={resource} onChange={(event) => setResource(event.target.value)}>{installed.map((plugin) => <option key={plugin.id} value={plugin.id}>{plugin.name} · {plugin.version}</option>)}</select>
      </Panel>
      <Panel title="控制器"><Row icon={<ApiOutlined />} label="Android 本机" description="Shizuku" ><span className="maa-ok">可用</span></Row></Panel>
      <Panel title="运行模式">{runMode()}</Panel>
      <Panel title="权限检查" extra={<IconButton label={expandedPermissions ? '收起权限' : '展开权限'} icon={<DownOutlined />} onClick={() => setExpandedPermissions(!expandedPermissions)} />}>
        <Row icon={<SafetyOutlined />} label="屏幕采集"><span className="maa-ok">已授权</span></Row>
        {expandedPermissions && ['输入控制', '通知', '后台运行'].map((label) => <Row key={label} label={label}><span className="maa-ok">已授权</span></Row>)}
      </Panel>
      <Row icon={<WifiOutlined />} label={connectivity}>{disconnected(demo) && <span className="maa-muted">可在本地运行</span>}</Row>
      <button className={active ? 'maa-stop' : 'maa-primary'} type="button" onClick={() => active ? stopRun(active) : setTab('tasks')}>{active ? '停止任务' : '进入任务'}</button>
    </div>;
  }

  function tasks() {
    return <div className="maa-workspace">
      <section className="maa-preview" aria-label="模拟设备画面">
        <div className="maa-preview-status"><VideoCameraOutlined /><span>模拟预览</span></div>
        {active ? <div className="maa-preview-screen"><div className="maa-preview-title"><AppstoreOutlined />示例应用</div><span>{active.task}</span><i style={{ '--preview-fill': `${active.progress}%` } as React.CSSProperties} /></div>
          : <div className="maa-preview-idle"><VideoCameraOutlined /><span>预览未启动</span></div>}
      </section>
      <div className="maa-task-toolbar">
        <select className="maa-select" aria-label="任务配置" value={profile} disabled={!!active} onChange={(event) => switchProfile(event.target.value as Configuration)}><option value="default">默认配置</option><option value="custom">自定义配置</option></select>
        <IconButton label="管理插件" icon={<AppstoreOutlined />} onClick={() => setSheet({ kind: 'plugins' })} />
      </div>
      <div className="maa-workspace-tabs" role="group" aria-label="工作区视图">
        <button type="button" aria-pressed={workspace === 'list'} onClick={() => setWorkspace('list')}><UnorderedListOutlined />任务列表</button>
        <button type="button" aria-pressed={workspace === 'log'} onClick={() => setWorkspace('log')}><CodeOutlined />运行日志</button>
        {workspace === 'list' && <IconButton label="添加任务" icon={<PlusOutlined />} onClick={() => setSheet({ kind: 'add' })} />}
      </div>
      <div className="maa-workspace-scroll">
        {workspace === 'list' ? <div role="group" aria-label="选择要执行的任务">
          {taskList.length === 0 && <p className="maa-empty">暂无任务</p>}
          {taskList.map((plugin) => <div className="maa-task-line" key={plugin.id}>
            <label><input type="radio" name="android-task" checked={current?.id === plugin.id} disabled={!!active} onChange={() => setSelection({ ...selection, [profile]: plugin.id })} /><span>{plugin.task}<small>{plugin.name}</small></span></label>
            <IconButton label={`配置 ${plugin.task}`} icon={<SettingOutlined />} onClick={() => setSheet({ kind: 'options', plugin })} />
          </div>)}
        </div> : <>
          {runs.length > 1 && <select aria-label="选择执行记录" className="maa-select maa-run-select" value={shownRun?.id} onChange={(event) => setLogId(event.target.value)}>{runs.map((run) => <option key={run.id} value={run.id}>{run.id} · {run.task}</option>)}</select>}
          <RunLog run={shownRun} />
        </>}
      </div>
      <div className="maa-run-controls">
        {runControls && runMode()}
        <div className="maa-run-buttons"><button type="button" className={active ? 'maa-stop' : 'maa-primary'} disabled={!active && !current} onClick={() => active ? stopRun(active) : runTask()}>
          {active ? <StopOutlined /> : <PlayCircleOutlined />}{active ? '停止任务' : '开始执行'}
        </button><IconButton label="运行选项" icon={<DownOutlined />} onClick={() => setRunControls(!runControls)} /></div>
      </div>
    </div>;
  }

  function schedule() {
    const enabled = demo.plans.filter((plan) => plan.enabled).length;
    return <div className="maa-stack">
      <Panel title="计划状态"><Row icon={<CheckCircleOutlined />} label={enabled ? `${enabled} 项计划已启用` : '无启用计划'} /></Panel>
      {demo.plans.map((plan) => {
        const name = installed.find((plugin) => plugin.id === plan.plugin)?.task ?? '本地任务';
        return <section className="maa-plan" key={plan.id}>
          <button type="button" className="maa-plan-content" aria-label={`编辑 ${name} 计划`} onClick={() => setSheet({ kind: 'plan', plan })}>
            <strong>{plan.time}</strong><span>{name}</span><small>每天 · {plan.enabled ? '已启用' : '已暂停'}</small>
          </button>
          <button className="maa-switch" type="button" role="switch" aria-checked={plan.enabled} aria-label={`启用 ${name} 计划`} onClick={() => togglePlan(plan.id)} />
        </section>;
      })}
      <div className="maa-plan-actions"><button className="maa-primary" type="button" onClick={() => setSheet({ kind: 'plan' })}><PlusOutlined />新增计划</button></div>
    </div>;
  }

  function settings() {
    const matches = (words: string) => words.includes(search.trim());
    return <div className="maa-stack">
      {searchOpen && <input className="maa-select" type="search" value={search} aria-label="搜索设置" placeholder="搜索设置" onChange={(event) => setSearch(event.target.value)} autoFocus />}
      {matches('日志 执行记录') && <Panel title="日志"><Row icon={<FileTextOutlined />} label="执行记录"><IconButton label="查看执行记录" icon={<RightOutlined />} onClick={() => openLogs()} /></Row></Panel>}
      {matches('显示 主题') && <Panel title="显示"><Row icon={<SettingOutlined />} label="深色主题"><button className="maa-switch" type="button" role="switch" aria-checked={demo.dark} aria-label="深色主题" onClick={toggleTheme} /></Row></Panel>}
      {matches('连接 托管 Web 管理模式 绑定') && <Panel title="连接与托管">
        <Row icon={<LinkOutlined />} label="Web 绑定" description={connectivity}><button className="maa-text" type="button" onClick={() => setScenario(demo.scenario === 'unbound' ? 'reconnected' : 'unbound')}>{demo.scenario === 'unbound' ? '绑定' : '解绑'}</button></Row>
        <Row icon={<ApiOutlined />} label="管理模式"><select className="maa-select" aria-label="管理模式" value={localMode(demo)} disabled={demo.scenario === 'unbound'} onChange={(event) => setMode(event.target.value as Mode)}>{modes.map((mode) => <option key={mode}>{mode}</option>)}</select></Row>
      </Panel>}
      {matches('资源 插件') && <Panel title="资源"><Row icon={<AppstoreOutlined />} label="插件管理"><IconButton label="打开插件管理" icon={<RightOutlined />} onClick={() => setSheet({ kind: 'plugins' })} /></Row></Panel>}
      {!matches('日志 执行记录 显示 主题 连接 托管 Web 管理模式 绑定 资源 插件') && <p className="maa-empty">未找到设置</p>}
    </div>;
  }

  const close = () => setSheet(undefined);
  function sheetContent() {
    if (!sheet) return null;
    if (sheet.kind === 'options') return <BottomSheet title={sheet.plugin.task} close={close}><OptionsForm plugin={sheet.plugin} config={demo.configurations[sheet.plugin.id] ?? defaultConfiguration} close={close} /></BottomSheet>;
    if (sheet.kind === 'plan') return <BottomSheet title={sheet.plan ? '编辑计划' : '新增计划'} close={close}><PlanForm plan={sheet.plan} plugins={installed} done={close} /></BottomSheet>;
    if (sheet.kind === 'add') {
      const choices = installed.filter((plugin) => !taskIds[profile].includes(plugin.id));
      return <BottomSheet title="添加任务" close={close}>
        {choices.length === 0 && <p className="maa-empty">当前配置已包含全部已安装任务</p>}
        {choices.map((plugin) => <Row key={plugin.id} label={plugin.task}><button type="button" className="maa-text" onClick={() => addTask(plugin)}>添加</button></Row>)}
      </BottomSheet>;
    }
    return <BottomSheet title="插件管理" close={close}>
      {demo.catalog.flatMap(({ published }) => published ? [published] : []).map((plugin) => {
        const previous = installed.find(({ id }) => id === plugin.id);
        return <Row key={plugin.id} icon={<AppstoreOutlined />} label={plugin.name} description={previous ? `设备 ${previous.version} · 仓库 ${plugin.version}` : plugin.version}>
          {previous?.version === plugin.version ? <span className="maa-ok">已安装</span>
            : <button className="maa-text" type="button" onClick={() => installPlugin(plugin.id, true)}>{previous ? '更新' : '安装'}</button>}
        </Row>;
      })}
    </BottomSheet>;
  }

  return <section className="maa-stage" aria-label="Android 客户端预览">
    <div className="maa-phone" data-dark={demo.dark}>
      <div className="maa-status" aria-hidden="true"><span>{clock(demo).slice(0, 5)}</span><span><WifiOutlined /> 100%</span></div>
      <header className="maa-header"><h1 tabIndex={-1} ref={heading}>{tab === 'home' ? 'AutoHub' : tabs[tab][0]}</h1>
        {tab === 'settings' && <IconButton label={searchOpen ? '关闭搜索' : '搜索设置'} icon={searchOpen ? <ArrowLeftOutlined /> : <SearchOutlined />} onClick={() => { setSearchOpen(!searchOpen); setSearch(''); }} />}
        {tab === 'tasks' && runs.length > 0 && <IconButton label="最近执行" icon={<ClockCircleOutlined />} onClick={() => openLogs(runs[0])} />}
      </header>
      <div className={tab === 'tasks' ? 'maa-body tasks' : 'maa-body'}>{({ home, tasks, schedule, settings })[tab]()}</div>
      <nav className="maa-dock" aria-label="Android 主标签">{Object.entries(tabs).map(([key, [label, icon]]) => <button type="button" key={key} aria-label={label}
        aria-current={tab === key ? 'page' : undefined} onClick={() => setTab(key as Tab)}><span aria-hidden="true">{icon}</span>{label}</button>)}</nav>
      <div className="maa-system-bar" aria-hidden="true"><i /></div>
      {sheetContent()}
    </div>
  </section>;
}
