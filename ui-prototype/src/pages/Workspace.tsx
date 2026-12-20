import {parseTaskRows} from './taskRows';
import './Workspace.css';
import { PluginDelivery, latestVersions, deliver } from './PluginDelivery';
import DebugControls from './DebugControls';
import { Alert, App, Badge, Button, Card, Checkbox, Col, ConfigProvider, Descriptions, Drawer, Dropdown, Empty, Flex, Form, Image, Input, Modal, Pagination, Popconfirm, Progress, Row, Select, Space, Statistic, Tag, Timeline, Tooltip, Typography, theme } from 'antd';
import zhCN from 'antd/locale/zh_CN';
import { BellOutlined, SearchOutlined, MobileOutlined, SettingOutlined, AppstoreOutlined, ClockCircleOutlined, DashboardOutlined, FileTextOutlined, MoonOutlined, RobotOutlined, SunOutlined, UnorderedListOutlined } from '@ant-design/icons';
import { PageContainer, ProForm, ProFormDependency, ProFormDigit, ProFormList, ProFormSelect, ProFormText, ProFormTextArea, ProLayout, ProTable } from '@ant-design/pro-components';
import { history, Link, useLocation } from '@umijs/max';
import { useCallback, useEffect, useRef, useState } from 'react';
import defaultSettings from '../../config/defaultSettings';
import { APIError, active, api, displayTime, downloadFile, json, online, statusLabel, type Device, type Manifest, type Run, type RunEvent, type Task, type Workspace as WorkspaceData } from '../api';
import DeviceHealth from './DeviceHealth';
import DeviceUpdate from './DeviceUpdate';
import RetentionSettings from './RetentionSettings';
import ProjectBackup from './ProjectBackup';
import BackupSettings from './BackupSettings';
import AISettings from './AISettings';
import DevicePreview, { RunInterventionNotice } from './DevicePreview';
import NotificationSettings from './NotificationSettings';
import ScheduleSettings from './ScheduleSettings';
import WorkflowEditor, { editorPath, workflowPath } from './WorkflowEditor';
import { compactRunEvents } from './runLogs';

const routes = [
  { path: '/', name: '运行总览', icon: <DashboardOutlined /> },
  { path: '/devices', name: '设备管理', icon: <MobileOutlined /> },
  { path: '/plugins', name: '插件中心', icon: <AppstoreOutlined /> },
  { path: '/tasks', name: '任务管理', icon: <UnorderedListOutlined /> },
  { path: '/schedules', name: '定时计划', icon: <ClockCircleOutlined /> },
  { path: '/logs', name: '执行记录', icon: <FileTextOutlined /> },
  { path: '/notifications', name: '通知接收端', icon: <BellOutlined /> },
  { path: '/settings', name: '系统设置', icon: <SettingOutlined /> },
  { path: '/ai', name: 'AI 模型', icon: <RobotOutlined /> },
];
type Detail = { kind: 'distribute' | 'inventory'; id: string } | { kind: 'device'; id: string } | { kind: 'pair' } | { kind: 'plugin'; id: string } | { kind: 'publish'; id?: string }
  | { kind: 'task'; task?: Task } | { kind: 'run'; id: string } | { kind: 'convert'; id: string };

function ConvertPlugin({ id, versions }: { id: string; versions: string[] }) {
  const [version, setVersion] = useState(versions[0]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  return <Form layout="vertical" onFinish={async () => {
    setLoading(true);
    setError('');
    try {
      await api(`${workflowPath(id)}/convert`, json('POST', { version }));
      history.push(editorPath(id));
    } catch (failure) {
      setError((failure as Error).message);
    } finally {
      setLoading(false);
    }
  }}>
    <Form.Item label="已发布版本"><Select aria-label="已发布版本" value={version} onChange={setVersion} disabled={loading}
      options={versions.map((value) => ({ value, label: value }))} /></Form.Item>
    {error && <Form.Item><Alert type="error" showIcon title={<span style={{ whiteSpace: 'pre-line' }}>{error}</span>} /></Form.Item>}
    <Button type="primary" htmlType="submit" loading={loading} disabled={!version}>转换并打开</Button>
  </Form>;
}

function Login({ success, expired = false }: { success: () => void; expired?: boolean }) {
  const [failure, setFailure] = useState('');
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = dialog.current;
    el?.showModal();
    return () => el?.close();
  }, []);
  const form = <Card title={expired ? '登录已过期' : '登录 AutoHub'} style={{ width: 'min(360px, 100vw - 32px)' }}>
    {expired && <Typography.Paragraph>当前页面已保留。重新登录后可继续操作，未完成的保存或发布需要重试。请勿刷新页面。</Typography.Paragraph>}
    {failure && <Alert type="error" showIcon title={failure} style={{ marginBottom: 16 }} />}
    <ProForm<{ token: string }> submitter={{ resetButtonProps: false, searchConfig: { submitText: '登录' } }} onFinish={async ({ token }) => {
      setFailure('');
      try { await api('/session', json('POST', { token })); success(); }
      catch (error) { setFailure((error as Error).message); }
    }}><Form.Item name="token" label="管理员令牌" rules={[{ required: true }]}><Input.Password autoComplete="current-password" /></Form.Item></ProForm>
  </Card>;
  // The native modal also blocks existing drawers and popovers without unmounting the page.
  return expired ? <dialog ref={dialog} className="hub-reauth" aria-label="重新登录"
    onCancel={event => event.preventDefault()} onKeyDown={event => event.stopPropagation()}>{form}</dialog>
    : <Flex justify="center" align="center" style={{ minHeight: '100vh' }}>{form}</Flex>;
}

function useActiveSession(enabled: boolean, check: () => Promise<void>) {
  const pending = useRef<AbortController | undefined>(undefined);
  useEffect(() => {
    if (!enabled) return;
    let next = 0;
    const renew = (event: Event) => {
      if (!event.isTrusted || document.visibilityState !== 'visible' || Date.now() < next || pending.current) return;
      const request = new AbortController();
      pending.current = request;
      next = Date.now() + 5 * 60_000;
      void api('/session/refresh', { method: 'POST', signal: request.signal }).catch(error => {
        if (request.signal.aborted) return;
        next = Date.now() + 30_000;
        if (error instanceof APIError && error.status === 401) void check();
      }).finally(() => {
        if (pending.current === request) pending.current = undefined;
      });
    };
    const events = ['pointerdown', 'keydown', 'wheel', 'touchstart', 'input'];
    for (const name of events) window.addEventListener(name, renew, { capture: true, passive: true });
    const verify = () => { void check(); };
    window.addEventListener('autohub:unauthorized', verify);
    return () => {
      for (const name of events) window.removeEventListener(name, renew, true);
      window.removeEventListener('autohub:unauthorized', verify);
      pending.current?.abort();
      pending.current = undefined;
    };
  }, [enabled, check]);
  return pending;
}

function PluginEditor({ draft, save }: { draft: Manifest; save: (value: Manifest) => Promise<void> }) {
  return <ProForm<Manifest> initialValues={draft} onFinish={save} submitter={{ resetButtonProps: false, searchConfig: { submitText: '保存草稿' } }}>
    <ProFormText name="id" label="插件标识" readonly />
    <ProFormText name="name" label="插件名称" placeholder="例如 测试应用巡检" rules={[{ required: true }]} />
    <ProFormText name="version" label="版本" placeholder="例如 1.0.0" rules={[{ required: true }]} />
    <ProFormTextArea name="description" label="简介" placeholder="例如 识别并点击红色巡检按钮" />
    <ProFormList name="tasks" label="插件任务" min={1} alwaysShowItemLabel creatorButtonProps={{ creatorButtonText: '新增插件任务' }}
      itemRender={({ listDom, action }, { index }) => <Card size="small" title={`任务 ${index + 1}`} extra={action} style={{ marginBottom: 12 }}>{listDom}</Card>}>
      <ProFormText name="id" label="任务标识" placeholder="例如 audit" extra="同一插件内须唯一。" rules={[{ required: true }]} />
      <ProFormText name="name" label="任务名称" placeholder="例如 巡检" rules={[{ required: true }]} />
      <ProFormText name="entry" label="Pipeline 入口" placeholder="例如 Audit" extra="填写插件包 pipeline JSON 的起始节点名，区分大小写。" rules={[{ required: true }]} />
    </ProFormList>
  </ProForm>;
}

function Publish({ id, published }: { id?: string; published: () => Promise<void> }) {
  const [preview, setPreview] = useState<{ file: File; manifest: Manifest }>();
  const [busy, setBusy] = useState<'inspect' | 'publish'>();
  const [error, setError] = useState('');
  const query = id ? `?pluginId=${encodeURIComponent(id)}` : '';

  async function inspect(file?: File) {
    setPreview(undefined);
    setError('');
    if (!file) return;
    setBusy('inspect');
    try {
      const manifest = await api<Manifest>(`/plugins/inspect${query}`, { method: 'POST', body: file });
      setPreview({ file, manifest });
    } catch (failure) { setError((failure as Error).message); }
    finally { setBusy(undefined); }
  }

  return <Form layout="vertical" onFinish={async () => {
    if (!preview || busy) return;
    setBusy('publish');
    setError('');
    try {
      await api(`/plugins/import${query}`, { method: 'POST', body: preview.file });
      await published();
    } catch (failure) { setError((failure as Error).message); }
    finally { setBusy(undefined); }
  }}><Form.Item label="插件包（ZIP）" htmlFor="workspace-archive">
    <Input id="workspace-archive" type="file" accept=".zip" disabled={!!busy} onChange={(event) => void inspect(event.currentTarget.files?.[0])} />
  </Form.Item>
    {busy === 'inspect' && <Typography.Paragraph role="status">正在读取插件清单…</Typography.Paragraph>}
    {error && <Form.Item><Alert showIcon type="error" title={error} /></Form.Item>}
    {preview && <>
      <Descriptions size="small" column={1} items={[
        { label: '插件名称', children: preview.manifest.name }, { label: '插件标识', children: preview.manifest.id },
        { label: '版本', children: preview.manifest.version },
        ...(preview.manifest.description ? [{ label: '简介', children: preview.manifest.description }] : []),
      ]} />
      <Typography.Title level={5}>插件任务</Typography.Title>
      <ul>{preview.manifest.tasks.map((task) => <li key={task.id}>{task.name} · <Typography.Text code>{task.entry}</Typography.Text></li>)}</ul>
    </>}
    <Button htmlType="submit" type="primary" loading={busy === 'publish'} disabled={!preview || busy === 'inspect'}>确认发布</Button>
  </Form>;
}

function TaskEditor({ data, device, task, save }: { data: WorkspaceData; device: Device; task?: Task; save: (value: Task) => Promise<void> }) {
  const versions = latestVersions(data);
  const installed = task && data.versions.find(v => v.pluginId === task.pluginId && device.installed[v.pluginId] === v.version);
  if (installed && !versions.some(v => v.pluginId === installed.pluginId && v.manifest.tasks.some(a => a.id === task?.actionId))) {
    versions.push(installed);
  }
  const options = versions.flatMap((version) => version.manifest.tasks.map((action) => ({
    value: `${version.pluginId}:${action.id}`, label: `${version.manifest.name} · ${action.name} · ${version.version}${device.installed[version.pluginId] === version.version ? "" : "（自动安装）"}`,
  })));
  const formatVars = (vars?: Record<string, string>) => vars ? Object.entries(vars).map(([k, v]) => `${k}=${v}`).join('\n') : '';
  const parseVars = (raw?: string) => {
    const out: Record<string, string> = {};
    for (const line of (raw ?? '').split(/\r?\n/)) {
      const idx = line.indexOf('=');
      if (idx <= 0) continue;
      const k = line.slice(0, idx).trim();
      const v = line.slice(idx + 1).trim();
      if (k) out[k] = v;
    }
    return Object.keys(out).length ? out : undefined;
  };
  return <ProForm<{ name: string; action: string; count: number; rowsText?:string; varsText?: string }> initialValues={{ name: task?.name, action: task ? `${task.pluginId}:${task.actionId}` : undefined, count: task?.configuration.count ?? 1, rowsText:task?.configuration.rows?.map(row=>JSON.stringify(row)).join("\n"), varsText: formatVars(task?.configuration.vars) }}
    onFinish={async ({ name, action, count, varsText, rowsText }) => { const [pluginId, actionId] = action.split(':'); await save({ id: task?.id ?? '', position: task?.position ?? 0, deviceId: device.id, name, pluginId, actionId, configuration: { count, rows:parseTaskRows(rowsText), vars: parseVars(varsText) } }); }}
    submitter={{ resetButtonProps: false, searchConfig: { submitText: '保存任务' } }}>
    <ProFormText name="name" label="任务名称" rules={[{ required: true, whitespace: true }]} />
    <ProFormSelect name="action" label="已发布的插件任务" extra="保存时自动安装所需版本，设备确认后才会创建任务。" options={options} rules={[{ required: true }]} />
    <ProFormDigit name="count" label="每组参数执行次数" min={1} max={5} rules={[{ required: true, type: 'integer', min: 1, max: 5 }]} />
    <ProFormTextArea name="rowsText" label="分行执行（可选）"
      placeholder={'{"city":"杭州"}\n{"city":"上海"}'}
      extra="每行填写一个 JSON 对象，值用双引号包裹。按行依次执行，覆盖同名初始变量。最多 50 行，调试限一行。"
      rules={[{validator:async(_:unknown,text?:string)=>{parseTaskRows(text);}}]}/>
    <ProFormTextArea name="varsText" label="初始流程变量（可选，每行 key=value）" placeholder={'account=13800001111\nkeyword=每日签到'} />
    <ProFormDependency name={['rowsText','varsText','count']}>
      {({rowsText,varsText,count})=>{
        let rows;
        try{rows=parseTaskRows(rowsText)??[{}];}catch{return null;}
        const base=parseVars(varsText);
        const total=rows.length*(count??1);
        return <details>
          <summary>参数预览 · {rows.length} 组，共执行 {total} 次</summary>
          <div style={{maxHeight:240,overflow:'auto'}}>
            {rows.map((row,i)=><div key={i} style={{marginBlock:8}}>
              <Typography.Text strong>第 {i+1} 组</Typography.Text>
              {Object.keys({...base,...row}).length===0&&<Typography.Text type="secondary"> 无变量</Typography.Text>}
              {Object.entries({...base,...row}).map(([name,value])=><Flex key={name} align="center" gap={8}>
                <Typography.Text style={{overflowWrap:'anywhere'}}>{name}{Object.hasOwn(row,name)&&base&&Object.hasOwn(base,name)?'（覆盖）':''}</Typography.Text>
                <Input.Password aria-label={'第 '+(i+1)+' 组 '+name} readOnly value={value} style={{maxWidth:220}}/>
              </Flex>)}
            </div>)}
          </div>
        </details>;
      }}
    </ProFormDependency>
  </ProForm>;
}

function RunPanel({ run, events, device, stop, showPreview, onRerun }: { run: Run; events: RunEvent[]; device?: Device; stop: (force?: boolean) => void; showPreview: () => void; onRerun: () => void }) {
  const { message } = App.useApp();
  const [now, setNow] = useState(Date.now);
  const [rawLogs, setRawLogs] = useState(false);
  const [logPage,setLogPage]=useState<number>();
  const pageSize=150;
  const pages=Math.max(1,Math.ceil(events.length/pageSize));
  const currentPage=Math.min(logPage??pages,pages);
  const visibleEvents=events.slice((currentPage-1)*pageSize,currentPage*pageSize);
  const pending = active(run);
  useEffect(() => {
    if (!pending) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [pending]);
  const [diagnosing, setDiagnosing] = useState(false);
  const [diagnosis, setDiagnosis] = useState<{ summary: string; rootCause: string; nodeHint?: string; suggestions?: string[]; model: string; usedImage: boolean; latencyMs: number } | null>(null);
  const [diagnosisError, setDiagnosisError] = useState('');
  const runDiagnose = async () => {
    setDiagnosing(true);
    setDiagnosisError('');
    try {
      const res = await api<NonNullable<typeof diagnosis>>(`/runs/${run.id}/ai-diagnose`, json('POST', {}));
      setDiagnosis(res);
    } catch (err) {
      setDiagnosisError((err as Error).message);
    } finally {
      setDiagnosing(false);
    }
  };
  useEffect(() => { setDiagnosis(null); setDiagnosisError(''); }, [run.id]);
  const latest = events.at(-1);
  const lastReport = Date.parse(latest?.createdAt ?? run.createdAt);
  const disconnected = !device || now - Date.parse(device.lastSeen) >= 18000;
  const elapsed = Math.max(0, Math.floor((now - lastReport) / 1000));
  const warning = pending && (disconnected ? '设备离线，等待回报' :
    elapsed >= 30 ? `已等待 ${elapsed} 秒，暂无新的执行阶段` : undefined);
  const completed = Math.ceil(run.progress * run.items.length / 100);
  return <Flex vertical gap="middle">
    <Descriptions size="small" column={1} items={[
      { label: '状态', children: <span role="status">{statusLabel[run.status]}</span> },
      { label: '当前任务', children: run.currentItem ? `${run.currentItem}/${run.items.length} · ${run.items[run.currentItem-1]?.name ?? ''}` : '—' },
      { label: '最后记录', children: latest?.message ? <Typography.Text copyable>{latest.message}</Typography.Text> : '等待设备回报' },
      { label: '更新时间', children: displayTime(latest?.createdAt ?? run.createdAt) },
      { label: '已完成任务', children: `${completed}/${run.items.length}` },
    ]} />
    {warning && <Alert showIcon type="warning" title={warning} />}
    {run.hasFailureImage && (
      <Card size="small" title="失败现场截图">
        <Image src={`/api/v1/runs/${run.id}/failure-image`} alt="失败现场截图" style={{ maxHeight: 260, objectFit: 'contain' }} />
      </Card>
    )}
    <Progress percent={run.progress} status={run.status === 'failed' ? 'exception' : undefined} />
    {pending && <DebugControls id={run.id} />}
    {pending && <RunInterventionNotice device={run.deviceId} runId={run.id} open={showPreview} />}
    <Space wrap>
      {device && <Button onClick={showPreview}>实机画面</Button>}
      {!active(run) && <Button type="primary" onClick={onRerun}>一键重跑</Button>}
      {!active(run) && (run.status === 'failed' || run.hasFailureImage) && (
        <Button icon={<RobotOutlined />} loading={diagnosing} onClick={runDiagnose}>AI 诊断失败原因</Button>
      )}
      {events.length > 0 && <Button onClick={() => {
        const text = events.map((ev) => `${displayTime(ev.createdAt)} · ${ev.message}`).join('\n');
        const fallback = () => Modal.info({ title: '无法访问剪贴板，请手动复制', content: <Input.TextArea autoSize={{maxRows: 10}} readOnly value={text} onFocus={e => e.target.select()} /> });
        if (!navigator.clipboard) fallback();
        else void navigator.clipboard.writeText(text).then(() => message.success('已复制日志'), fallback);
      }}>复制日志</Button>}
      {events.length > 0 && <Button onClick={() => {
        const text = events.map((ev) => `${displayTime(ev.createdAt)} · ${ev.message}`).join('\n');
        const blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
        const a = document.createElement('a');
        a.href = URL.createObjectURL(blob);
        a.download = `autohub-run-${run.id.slice(0, 8)}.txt`;
        a.click();
        URL.revokeObjectURL(a.href);
      }}>导出日志</Button>}
      {active(run) && (run.status === 'stopping' || run.status === 'unconfirmed'
        ? <Popconfirm title="解除设备占用？手机可能仍在执行，继续派发可能造成重复操作。" okText="强制结束" okButtonProps={{ danger: true }} onConfirm={() => stop(true)}>
          <Button danger>强制结束</Button>
        </Popconfirm>
        : <Button danger onClick={() => stop(false)}>停止执行</Button>)}
    </Space>
    {diagnosisError && <Alert showIcon type="error" title={<Typography.Text copyable>{diagnosisError}</Typography.Text>} />}
    {diagnosis && (
      <Card size="small" title={<Space size={6}><RobotOutlined /><span>AI 诊断结论</span><Tag>{diagnosis.model}</Tag>{diagnosis.usedImage && <Tag color="green">已结合截图</Tag>}</Space>}>
        <Flex vertical gap={8}>
          <Typography.Text strong>{diagnosis.summary}</Typography.Text>
          {diagnosis.nodeHint && <div><Tag color="orange">重点检查节点：{diagnosis.nodeHint}</Tag></div>}
          {diagnosis.rootCause && <Typography.Paragraph style={{ margin: 0, whiteSpace: 'pre-wrap', fontSize: 13 }}>{diagnosis.rootCause}</Typography.Paragraph>}
          {diagnosis.suggestions && diagnosis.suggestions.length > 0 && (
            <ul style={{ margin: 0, paddingLeft: 18, fontSize: 13 }}>
              {diagnosis.suggestions.map((s, idx) => <li key={idx}>{s}</li>)}
            </ul>
          )}
        </Flex>
      </Card>
    )}
    <Typography.Title level={5}>执行顺序</Typography.Title>
    <ol>{run.items.map((item, i) => <li key={i}>{item.name} · {item.pluginId} {item.version}</li>)}</ol>
    <Flex align="center" justify="space-between">
      <Typography.Title level={5} style={{ margin: 0 }}>运行日志</Typography.Title>
      <Button size="small" type="link" onClick={() => setRawLogs((v) => !v)}>{rawLogs ? '切换精简折叠' : '查看原始日志'}</Button>
    </Flex>
    {pages>1 && <Flex wrap gap={8} align="center">
      <Pagination size="small" current={currentPage} pageSize={pageSize} total={events.length} showSizeChanger={false}
        onChange={page=>setLogPage(page===pages?undefined:page)}/>
      <Button size="small" disabled={logPage===undefined} onClick={()=>setLogPage(undefined)}>跟随最新</Button>
      <Typography.Text type="secondary">共 {events.length} 条，按页折叠</Typography.Text>
    </Flex>}
    <div role="log"><Timeline items={rawLogs
      ? visibleEvents.map((event) => ({ content: `${displayTime(event.createdAt)} · ${event.message}` }))
      : compactRunEvents(visibleEvents).map((entry) => entry.kind === 'loop'
        ? {
          content: (
            <details>
              <summary style={{ cursor: 'pointer' }}>
                <Space size={6} wrap>
                  <span>{displayTime(entry.endAt)} · 循环「{entry.name}」· {entry.summary ? `${entry.summary}（${entry.rounds} 轮）` : `已执行 ${entry.rounds} 轮`}</span>
                  <Tag>{entry.events.length} 条</Tag>
                  {entry.highlights.length > 0 && <Tag color="orange">关键 {entry.highlights.length}</Tag>}
                </Space>
              </summary>
              <div style={{ paddingLeft: 12, marginTop: 6, fontSize: 12, lineHeight: 1.7 }}>
                {entry.events.map((ev) => <div key={ev.sequence}>{displayTime(ev.createdAt)} · {ev.message}</div>)}
              </div>
            </details>
          ),
        }
        : {
          content: (
            <Space size={6} wrap>
              <span>{displayTime(entry.event.createdAt)} · {entry.event.message}</span>
              {entry.count > 1 && <Tag>×{entry.count}</Tag>}
            </Space>
          ),
        })} /></div>
  </Flex>;
}

function Manager({ dark, changeTheme, compact, setCompact }: { dark: boolean; changeTheme: () => void; compact:boolean; setCompact:(value:boolean)=>void }) {
  const { message, modal } = App.useApp();
  const { pathname, search } = useLocation();
  const [commands, setCommands] = useState(false);
  const [query,setQuery] = useState('');
  const [index,setIndex] = useState(0);
  const [onlineOnly,setOnlineOnly] = useState(false);
  const [activeOnly,setActiveOnly] = useState(false);
  useEffect(()=>{
    const open = (e:KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase()==='k' && !e.isComposing) {
        e.preventDefault();
        setCommands(true);
      }
    };
    window.addEventListener('keydown',open);
    return ()=>window.removeEventListener('keydown',open);
  },[]);
  useEffect(()=>{ const params=new URLSearchParams(search);setOnlineOnly(params.has('online'));setActiveOnly(params.has('active')); },[pathname,search]);
  const editingWorkflow = pathname === '/plugin-editor';
  const workflowId = new URLSearchParams(search).get('id') ?? '';
  const page = routes.find((route) => route.path === (editingWorkflow ? '/plugins' : pathname)) ?? routes[0];
  const [data, setData] = useState<WorkspaceData>();
  const [login, setLogin] = useState(false);
  const [error, setError] = useState('');
  const [filter, setFilter] = useState('');
  useEffect(() => setFilter(''), [pathname]);
  const [selectedDevice, selectDevice] = useState('');
  const [selected, select] = useState<string[]>([]);
  const [detail, setDetail] = useState<Detail>();
  const [preview, setPreview] = useState<Device>();
  const [logDevice, setLogDevice] = useState<string>();
  const [logPage,setLogPage] = useState(1);
  const [logSize,setLogSize] = useState(25);
  const [logResult,setLogResult] = useState<{key:string;total:number;rows:Run[]}>();
  const [logFailure,setLogFailure] = useState('');
  const [viewedRun,setViewedRun] = useState<Run>();
  const refreshHistory = useRef(()=>{});
  const [logStatus, setLogStatus] = useState<string>();
  const [copyingTask, setCopyingTask] = useState<Task>();
  const [copyTargets, setCopyTargets] = useState<string[]>([]);
  const [pair, setPair] = useState<{ code: string; expiresAt: string }>();
  const [events, setEvents] = useState<RunEvent[]>([]);
  const [debug, setDebug] = useState(false);
  const [starting, setStarting] = useState(false);
  const revision = useRef(0);
  const runID = detail?.kind === 'run' ? detail.id : undefined;
  const pendingRefresh = useRef<Promise<void> | null>(null);
  const reloadEvents = useRef<(id: string) => void>(() => {});
  const [eventError, setEventError] = useState('');
  const refresh = useCallback(async () => {
    const ticket = ++revision.current;
    try { const next = await api<WorkspaceData>('/workspace'); if (ticket === revision.current) { setData(next); setError(''); setLogin(false); } }
    catch (failure) {
      if (ticket !== revision.current) return;
      if (failure instanceof APIError && failure.status === 401) { setLogin(true); setError(''); }
      else setError((failure as Error).message);
    }
  }, []);

  const backgroundRefresh = useCallback(() => {
    if (!pendingRefresh.current) {
      pendingRefresh.current = refresh().finally(() => { pendingRefresh.current = null; });
    }
  }, [refresh]);
  const renewal = useActiveSession(!!data && !login, refresh);
  const logout = async () => {
    renewal.current?.abort();
    try {
      await api('/session', { method: 'DELETE' });
      ++revision.current;
      setData(undefined);
      setDetail(undefined);
      setPreview(undefined);
      setLogin(true);
    } catch (failure) { void message.error((failure as Error).message); }
  };
  useEffect(() => { void refresh(); }, [refresh]);
  useEffect(() => { setDetail(undefined); setPreview(undefined); }, [pathname]);
  useEffect(() => { if (pathname === '/plugins' && !login) void refresh(); }, [pathname, refresh, login]);
  useEffect(() => {
    if (!data || login) return;
    const stream = new EventSource('/api/v1/events');
    const timer = window.setInterval(backgroundRefresh, 5000);
    let batch: number | undefined;
    const changed = new Set<string>();
    stream.onmessage = (event) => {
      changed.add((JSON.parse(event.data) as RunEvent).runId);
      batch ??= window.setTimeout(() => {
        batch = undefined;
        backgroundRefresh();
        refreshHistory.current();
        changed.forEach(id => reloadEvents.current(id));
        changed.clear();
      }, 350);
    };
    return () => { stream.close(); clearInterval(timer); clearTimeout(batch); };
  }, [!!data, backgroundRefresh, login]);
  useEffect(() => {
    setEvents([]);
    setEventError('');
    if (!runID || login) return;
    const controller = new AbortController();
    let after = 0;
    let loading = false;
    let again = false;
    const reload = async () => {
      if (controller.signal.aborted) return;
      if (loading) {again=true;return;}
      loading = true;
      try {
        while (!controller.signal.aborted) {
          const list = await api<RunEvent[]>('/runs/' + runID + '/events?after=' + after, { signal: controller.signal });
          if (controller.signal.aborted) return;
          setEventError('');
          if (!list.length || list[list.length - 1].sequence <= after) break;
          after = list[list.length - 1].sequence;
          setEvents(prev => prev.concat(list));
          if (list.length < 500) break;
        }
      } catch (e) {
        if (!controller.signal.aborted) setEventError('日志刷新失败，将自动重试。' + (e as Error).message);
      } finally { loading = false; if(again&&!controller.signal.aborted){again=false;void reload();} }
    };
    reloadEvents.current = id => { if (runID === id) void reload(); };
    void reload();
    const timer = window.setInterval(reload, 3500);
    return () => { reloadEvents.current = () => {}; controller.abort(); clearInterval(timer); };
  }, [runID, login]);

  const criteria = new URLSearchParams({device:logDevice??'',q:filter,status:activeOnly?'active':logStatus??''}).toString();
  const logKey = criteria+'&page='+logPage+'&size='+logSize;
  useEffect(()=>setLogPage(1),[criteria,logSize]);
  useEffect(()=>{
    if (login || pathname!=='/logs') return;
    const abort = new AbortController();
    let fetching=false;
    let again=false;
    const load = async () => {
      if (fetching) {again=true;return;}
      fetching=true;
      try {
        const result = await api<{rows:Run[];total:number}>('/runs?'+logKey,{signal:abort.signal});
        if (!abort.signal.aborted) {
          setLogFailure('');
          setLogResult({...result,key:logKey});
          if (logPage>1 && !result.rows.length) setLogPage(Math.max(1,Math.ceil(result.total/logSize)));
        }
      } catch(e){if(!abort.signal.aborted)setLogFailure((e as Error).message);}
      finally {
        fetching=false;
        if (again && !abort.signal.aborted) {again=false;void load();}
      }
    };
    refreshHistory.current=()=>void load();
    const timer=window.setTimeout(()=>void load(),200);
    const poll=window.setInterval(()=>void load(),5000);
    return ()=>{abort.abort();clearTimeout(timer);clearInterval(poll);refreshHistory.current=()=>{};};
  },[logKey,logPage,logSize,pathname,login]);
  const action = async (work: () => Promise<void>) => {
    try { await work(); refreshHistory.current(); await refresh(); }
    catch (failure) { void message.error((failure as Error).message); }
  };

  const signIn = login && <Login expired={!!data} success={() => { setLogin(false); void refresh(); }} />;
  if (login && !data) return signIn;
  if (!data) return <Flex vertical align="center" gap="middle" style={{ padding: 32 }}>
    <Typography.Text>{error || '正在连接 AutoHub…'}</Typography.Text>{error && <Button onClick={() => void refresh()}>重试</Button>}
  </Flex>;

  const device = data.devices.find(({ id }) => id === selectedDevice) ?? data.devices[0];
  const settingsGroups=[
    '界面偏好 主题 配色 浅色 深色 紧凑布局 命令面板 快捷键',
    '自动清理 保留时间 日志 截图 运行记录 天数 存储',
    '项目备份与恢复 插件 草稿 版本 资源 图片 ZIP 历史 下载 导入 导出',
    '配置备份与恢复 通知渠道 定时计划 AI 模型 敏感数据 下载 导入 导出',
  ].map(group=>filter.trim().toLowerCase().split(/\s+/).every(word=>group.toLowerCase().includes(word)));
  const matches = (...values: string[]) => values.join(' ').toLowerCase().includes(filter.trim().toLowerCase());
  const visibleRuns = logResult?.key===logKey ? logResult.rows : [];
  const finishedIDs = visibleRuns.filter(r => ['done','failed','stopped'].includes(r.status)).map(r => r.id);
  const deviceTasks = data.tasks.filter((task) => task.deviceId === device?.id);
  const runnable = deviceTasks.filter(({ id }) => selected.includes(id));
  const run = data.runs.find(({ id }) => id === runID) ?? visibleRuns.find(row=>row.id===runID) ?? (viewedRun?.id===runID?viewedRun:undefined);
  const held = data.runs.some(item => item.deviceId === device?.id && item.status === 'unconfirmed');
  const inProgress = data.runs.some((item) => item.deviceId === device?.id && active(item));
  const palette = [
    ...routes.map(route=>({label:route.name,group:'页面',run:()=>history.push(route.path)})),
    {label:'新建插件',group:'操作',run:()=>history.push(editorPath())},
    {label:'键盘快捷键',group:'帮助',run:()=>modal.info({title:'键盘快捷键',content:<div>Ctrl / ⌘ + K　搜索页面、插件与设备<br />在画布上使用 Shift + F 切换专注模式，F 适应画布，N 新建节点，Esc 取消选择。<br />Ctrl / ⌘ + S 保存，Z 撤销，Shift + Z 重做。</div>})},
    {label:'切换深浅主题',group:'操作',run:changeTheme},
    {label:'切换界面密度',group:'操作',run:()=>setCompact(!compact)},
    ...(editingWorkflow ? [] : data.devices).map(d=>({label:d.name,group:'查看设备画面',run:()=>setPreview(d)})),
    ...data.plugins.filter(p=>data.workflowIds.includes(p.id)).map(p=>({label:p.draft.name+' · '+p.id,group:'插件',run:()=>history.push(editorPath(p.id))})),
  ].filter(x=>(x.group+x.label).toLowerCase().includes(query.trim().toLowerCase()));
  const choose = (i:number)=>{
    const item=palette[i];
    if (!item) return;
    if (editingWorkflow && ['页面','插件','操作'].includes(item.group) && !item.label.startsWith('切换')) {
      modal.confirm({title:'离开编辑器？',content:'未保存的修改将丢失。',okText:'离开',onOk:()=>{setCommands(false);item.run();}});
    } else {setCommands(false);item.run();}
  };
  const heading = detail?.kind === 'distribute' ? '分发插件' : detail?.kind === 'inventory' ? '设备插件' : detail?.kind === 'device' ? '编辑设备' : detail?.kind === 'pair' ? '设备配对' : detail?.kind === 'plugin' ? '编辑插件草稿' : detail?.kind === 'publish' ? '上传插件 ZIP' : detail?.kind === 'convert' ? '转为节点草稿' : detail?.kind === 'task' ? (detail.task ? '编辑任务' : '新增任务') : '执行详情';
  const devicePicker = <Select aria-label="执行设备" placeholder="选择设备" value={device?.id} onChange={(id) => { selectDevice(id); select([]); }} options={data.devices.map((target) => ({ value: target.id, label: `${target.name}${online(target) ? '' : '（离线）'}` }))} />;
  const reason = !device ? '请先配对设备' : !data.versions.length ? '请先发布插件' :
    !online(device) ? '设备离线，重新连接后可执行' : held ? '设备状态待核实，请查看执行记录' : debug && inProgress ? '请等待当前任务结束后再调试' :
    !deviceTasks.length ? '请先新建任务' : !runnable.length ? '请勾选要执行的任务' : '';
  const taskButtons = <Space wrap>{devicePicker}<Button disabled={!device || !data.versions.length} onClick={() => setDetail({ kind: 'task' })}>新增任务</Button>
    <Checkbox checked={debug} disabled={starting || !deviceTasks.length} onChange={e => setDebug(e.target.checked)}>单步调试</Checkbox>
    <Button type="primary" loading={starting} disabled={!!reason} onClick={async () => {
      setStarting(true);
      try { await action(async () => { const started = await api<Run>('/runs', json('POST', { deviceId: device.id, debug, enqueue: inProgress && !debug, taskIds: runnable.map(({ id }) => id) })); setDetail({ kind: 'run', id: started.id }); }); }
      finally { setStarting(false); }
    }}>{debug ? '开始调试' : inProgress && !held ? '加入队列' : '开始执行'}{runnable.length ? `（${runnable.length}）` : ''}</Button></Space>;

  function devices() {
    return <ProTable<Device> rowKey="id" search={false} options={false} dataSource={data!.devices.filter(d => (!onlineOnly || online(d)) && matches(d.name, d.id))} pagination={false} scroll={{ x: 1100 }} columns={[
      { title: '设备', render: (_, target) => <Button type="link" onClick={()=>setDetail({kind:'device',id:target.id})}>{target.name}</Button> },
      { title: '客户端', render: (_, target) => target.clientVersion || '未上报' },
      { title: '设备状态', render: (_, target) => <DeviceHealth compact device={target} /> },
      { title: '连接状态', render: (_, target) => <Badge status={online(target) ? 'success' : 'default'} text={online(target) ? '在线' : '离线'} /> },
      { title: '设备画面', render: (_, target) => <Button type="link" onClick={() => setPreview(target)}>查看画面</Button> },
      { title: '最近同步', render: (_, target) => displayTime(target.lastSeen) }, { title: '插件', render: (_, target) => Object.entries(target.installed).map(([key, version]) => <Tag key={key}>{key} {version}</Tag>) },
      { title: '操作', valueType: 'option', fixed: 'right', width: 198, render: (_, target) => [
        <Button key="plugins" type="link" onClick={() => setDetail({ kind: 'inventory', id: target.id })}>插件</Button>,
        <Button key="edit" type="link" onClick={() => setDetail({ kind: 'device', id: target.id })}>编辑</Button>,
        <Dropdown key="more" trigger={['click']} menu={{items:[
          {key:'tasks',label:'管理任务',onClick:()=>{selectDevice(target.id);select([]);history.push('/tasks');}},
          {key:'logs',label:'执行记录',onClick:()=>{setLogDevice(target.id);setLogStatus(undefined);history.push('/logs');}},
          {type:'divider'},
          {key:'remove',label:'解除配对',danger:true,onClick:()=>modal.confirm({
            title:'解除设备「'+target.name+'」的配对？',
            content:'旧凭据将失效，关联任务从管理端隐藏。历史记录和手机本地数据会保留，重新配对后需要重新配置任务。'+(!online(target)?'设备离线，无法停止手机本地任务。':''),
            okText:'解除配对',okButtonProps:{danger:true},
            onOk:()=>action(async()=>{
              await api('/devices/'+encodeURIComponent(target.id),{method:'DELETE'});
              if(device?.id===target.id){selectDevice('');select([]);setDebug(false);}
              if(preview?.id===target.id)setPreview(undefined);
              void message.success('已解除配对');
            }),
          })},
        ]}}><Button type="link">更多</Button></Dropdown>,
      ] },
    ]} />;
  }

  function drawer() {
    if (!detail) return null;
    if (detail.kind === 'distribute') return <PluginDelivery key={detail.id} plugin={detail.id} data={data!} refresh={refresh} />;
    if (detail.kind === 'inventory') {
      const target = data!.devices.find(d => d.id === detail.id);
      return target ? <PluginDelivery key={target.id} device={target} data={data!} refresh={refresh} /> : <Empty description="设备已删除" />;
    }
    if (detail.kind === 'device') {
      const target = data!.devices.find(item => item.id === detail.id);
      if (!target) return <Empty description="设备已删除" />;
      return <Flex vertical gap="large">
        <DeviceHealth device={target} />
        <Form key={target.id} layout="vertical" initialValues={{ name: target.name }}
          onFinish={({ name }) => action(async () => {
            await api('/devices/' + encodeURIComponent(target.id), json('PATCH', { name: name.trim() }));
            setDetail(undefined);
            void message.success('设备名称已更新');
          })}>
          <Form.Item label="设备 ID"><Typography.Text copyable>{target.id}</Typography.Text></Form.Item>
          <Form.Item name="name" label="设备名称" rules={[{ required: true, whitespace: true, message: '请输入设备名称' },
            { validator: (_, value) => new TextEncoder().encode(value?.trim()).length <= 240 ? Promise.resolve() : Promise.reject(new Error('设备名称不能超过 240 字节')) }]}>
            <Input maxLength={240} autoFocus />
          </Form.Item>
          <Space><Button type="primary" htmlType="submit">保存名称</Button><Button onClick={() => setDetail(undefined)}>取消</Button></Space>
        </Form>
        <DeviceUpdate key={target.id} device={target} />
      </Flex>;
    }
    if (detail.kind === 'pair') return pair ? <Descriptions column={1} items={[{ label: '配对码', children: <Typography.Text copyable code>{pair.code}</Typography.Text> }, { label: '过期时间', children: displayTime(pair.expiresAt) }]} /> : null;
    if (detail.kind === 'plugin') {
      const existing = data!.plugins.find((plugin) => plugin.id === detail.id);
      if (!existing) return <Empty description="插件不存在" />;
      return <PluginEditor key={detail.id} draft={existing.draft} save={(value) => action(async () => {
        const manifest = { ...value, id: existing.id, description: value.description ?? '' };
        await api(`/plugins/${encodeURIComponent(manifest.id)}`, json('PUT', manifest)); setDetail(undefined);
      })} />;
    }
    if (detail.kind === 'publish') return <Publish key={detail.id ?? 'upload'} id={detail.id} published={async () => {
      setDetail(undefined);
      void message.success('插件已发布');
      await refresh();
    }} />;
    if (detail.kind === 'convert') return <ConvertPlugin key={detail.id} id={detail.id}
      versions={data!.versions.filter((version) => version.pluginId === detail.id).map(({ version }) => version)} />;
    if (detail.kind === 'task' && device) return <TaskEditor key={detail.task?.id ?? 'new'} data={data!} device={device} task={detail.task} save={(task) => action(async () => {
      const release = data!.versions.find(v => v.pluginId === task.pluginId && v.manifest.tasks.some(a => a.id === task.actionId));
      if (release && device.installed[task.pluginId] !== release.version) {
        const hide = message.loading('正在等待设备安装 ' + release.manifest.name + ' ' + release.version, 0);
        try { await deliver(device, task.pluginId, release.version); } finally { hide(); }
      }
      await api(task.id ? `/tasks/${task.id}` : '/tasks', json(task.id ? 'PUT' : 'POST', task)); setDetail(undefined);
    })} />;
    if (run) return <>{eventError && <Alert type="warning" title={eventError} />}<RunPanel key={run.id} run={run} events={events.filter((event) => event.runId === run.id)} device={data?.devices.find((device) => device.id === run.deviceId)}
      showPreview={() => setPreview(data?.devices.find(({ id }) => id === run.deviceId))}
      onRerun={() => {
        const installed = data?.devices.find(row => row.id === run.deviceId)?.installed ?? {};
        const changed = run.items.filter(item => item.version !== installed[item.pluginId]);
        const submit = () => action(async () => {
          const confirmedVersions = changed.length ? Object.fromEntries(run.items.map(item => [item.pluginId, installed[item.pluginId]])) : undefined;
          const started = await api<Run>(`/runs/${run.id}/rerun`, json('POST', { confirmedVersions }));
          setDetail({ kind: 'run', id: started.id });
          void message.success('已提交重跑任务');
        });
        if (!changed.length) { void submit(); return; }
        if (changed.some(item => !installed[item.pluginId])) {
          void message.warning('设备未安装所需插件，请先恢复原版本。');
          return;
        }
        modal.confirm({
          title: '插件版本已变化，使用设备当前版本重跑？',
          content: <><p>保留原执行次数和参数，按当前版本重新匹配任务入口。</p>
            {changed.map((item,index)=><p key={index}>{item.name}　{item.version} → {installed[item.pluginId]}</p>)}</>,
          okText:'使用当前版本', cancelText:'取消', onOk:submit,
        });
      }}
      stop={(force) => void action(() => api(`/runs/${run.id}/stop${force ? '?force=1' : ''}`, { method: 'POST' }))} /></>;
    return <Empty />;
  }

  const commandDialog = <Modal open={commands} title="命令面板" footer={null} onCancel={()=>setCommands(false)} destroyOnHidden
      afterClose={()=>{setIndex(0);setQuery('');}}>
      <Input autoFocus value={query} placeholder="搜索页面、插件、设备和操作" onChange={e=>{setQuery(e.target.value);setIndex(0);}}
        onKeyDown={e=>{
          if (e.nativeEvent.isComposing || !palette.length) return;
          if (e.key==='Enter') choose(index);
          if (e.key==='ArrowDown'||e.key==='ArrowUp'){
            e.preventDefault();
            const next=(index+(e.key==='ArrowDown'?1:-1)+palette.length)%palette.length;
            setIndex(next);
            document.getElementById('hub-command-'+next)?.scrollIntoView({block:'nearest'});
          }
        }} />
      <div style={{overflowY:'auto',maxHeight:'50vh',marginTop:10}}>
        {!palette.length && <Empty description="没有匹配的命令" />}
        {palette.map((c,i)=><Button block id={'hub-command-'+i} key={i} type={index===i?'default':'text'} onClick={()=>choose(i)}
          style={{justifyContent:'space-between'}}><Typography.Text ellipsis>{c.label}</Typography.Text><Typography.Text type="secondary">{c.group}</Typography.Text></Button>)}
      </div>
    </Modal>;
  if (editingWorkflow) return <>{signIn}{commandDialog}<WorkflowEditor key={workflowId} id={workflowId} devices={data.devices} tasks={data.tasks} /></>;

  return <>{signIn}<ProLayout {...defaultSettings} className="hub-workspace" layout="side" fixedHeader siderWidth={208} title="AutoHub" logo={<AppstoreOutlined />} locale="zh-CN" navTheme={dark ? 'realDark' : 'light'} location={{ pathname: page.path }} route={{ path: '/', routes }}
    menuItemRender={(item, children) => item.path ? <Link aria-label={item.name} to={item.path}>{children}</Link> : children}
    actionsRender={() => [
      <Button type="text" key="commands" aria-label="命令面板" title="命令面板 (Ctrl / ⌘ + K)" icon={<SearchOutlined />} onClick={()=>setCommands(true)} />,
      <span key="online" style={{whiteSpace:'nowrap'}}><Badge status={data.devices.some(online) ? 'success' : 'default'} text={data.devices.filter(online).length+' 台在线'} /></span>,
      <Dropdown key="account" trigger={['click']} menu={{items:[
        {key:'theme',label:dark?'切换浅色主题':'切换深色主题',icon:dark?<SunOutlined />:<MoonOutlined />,onClick:changeTheme},
        {key:'logout',label:'退出登录',onClick:()=>void logout()},
      ]}}><Button type="text" aria-label="主题和账户">•••</Button></Dropdown>
    ]}>
    {commandDialog}
    <PageContainer title={page.name} breadcrumbRender={false} extra={page.path === '/devices' ? [<Button key="pair" type="primary" onClick={() => void action(async () => {
      setPair(await api('/pairing-codes', { method: 'POST' })); setDetail({ kind: 'pair' });
    })}>配对设备</Button>] : page.path === '/plugins' ? [
      <Button key="upload" onClick={() => setDetail({ kind: 'publish' })}>上传插件 ZIP</Button>,
      <Button key="create" type="primary" onClick={() => history.push(editorPath())}>新建插件</Button>,
    ] : undefined}>
      <Flex vertical gap="middle">
        {page.path !== '/' && page.path !== '/notifications' && page.path !== '/schedules' && page.path !== '/ai' && <Flex wrap align="center" justify="space-between" gap={10}>
          <Input.Search allowClear placeholder={'搜索' + page.name} aria-label={'搜索' + page.name} style={{ width: 245, maxWidth: '100%' }}
            value={filter} onChange={e => setFilter(e.target.value)} />
          {page.path === '/tasks' && taskButtons}
        </Flex>}
        {page.path === '/' && !data.devices.length && <Alert type="info" showIcon title="配对第一台设备" description="打开 Android AutoHub，输入管理端生成的配对码。" action={<Link to="/devices">前往设备管理</Link>} />}
        {page.path === '/' && data.runs.some(r=>r.status==='unconfirmed') && <Alert type="warning" showIcon title="有设备状态待核实，已暂停派发新任务" action={<Link to="/logs" onClick={()=>{setLogDevice(undefined);setLogStatus('unconfirmed');}}>查看记录</Link>} />}
        {page.path === '/' && <><Row gutter={[16, 16]}>{[
          ['设备', data.devices.length], ['在线', data.devices.filter(online).length], ['运行中', data.runs.filter(active).length], ['已发布插件', new Set(data.versions.map((version) => version.pluginId)).size],
        ].map(([title, value],i) => <Col xs={12} lg={6} key={title}><Card hoverable><Link to={['/devices','/devices?online=1','/logs?active=1','/plugins'][i]}
          onClick={()=>{setLogDevice(undefined);setLogStatus(undefined);}}><Statistic title={title} value={value} /></Link></Card></Col>)}</Row>
          <Row gutter={[16,16]}>
            <Col xs={24} xl={15}><Card title="设备状态" extra={<Link to="/devices">设备管理</Link>} styles={{ body: { padding: 0 } }}>{devices()}</Card></Col>
            <Col xs={24} xl={9}><Card title="最近执行" extra={<Link to="/logs">全部记录</Link>}>
              {!data.runs.length && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无运行记录" />}
              {data.runs.slice(0,6).map(item => <button key={item.id} className="hub-run" onClick={() => setDetail({ kind: 'run', id: item.id })}>
                <span><strong>{item.items[0]?.name}</strong><small>{displayTime(item.createdAt)}</small></span>
                <Tag color={item.status === 'failed' ? 'error' : active(item) ? 'processing' : 'default'}>{statusLabel[item.status]}</Tag>
              </button>)}
            </Card></Col>
          </Row></>}
        {page.path === '/devices' && <><Checkbox checked={onlineOnly} onChange={e=>setOnlineOnly(e.target.checked)}>仅在线设备</Checkbox>{devices()}</>}
        {page.path === '/notifications' && <NotificationSettings />}
        {page.path === '/schedules' && <ScheduleSettings devices={data.devices} versions={data.versions} />}
        {page.path === '/settings' && <>
          {!settingsGroups.some(Boolean)&&<Empty description="没有匹配的设置"><Button onClick={()=>setFilter('')}>清除搜索</Button></Empty>}
          <div hidden={!settingsGroups[0]}><Card title="界面偏好"><Space wrap><Checkbox checked={compact} onChange={e=>setCompact(e.target.checked)}>紧凑布局</Checkbox><Button onClick={changeTheme}>{dark?'切换到浅色':'切换到深色'}</Button><Button onClick={()=>setCommands(true)}>命令面板</Button></Space></Card></div>
          <div hidden={!settingsGroups[1]}><RetentionSettings /></div>
          <div hidden={!settingsGroups[2]}><ProjectBackup /></div>
          <div hidden={!settingsGroups[3]}><BackupSettings /></div>
        </>}
        {page.path === '/ai' && <AISettings />}
        {page.path === '/plugins' && <><ProTable<WorkspaceData['plugins'][number]> rowKey="id" search={false} options={false} pagination={false} dataSource={data.plugins.filter(p => matches(p.id, p.draft.name))} scroll={{ x: 620 }} columns={[
          { title: '插件', dataIndex: ['draft', 'name'] }, { title: '草稿', dataIndex: ['draft', 'version'] },
          { title: '已发布版本', render: (_, item) => data.versions.find((version) => version.pluginId === item.id)?.version ?? '—' },
          { title: '已安装设备', render: (_, item) => {
            const installed = data.devices.filter(d => d.installed[item.id]);
            return <Tooltip title={installed.map(d => d.name + ' · ' + d.installed[item.id]).join('，')}>{installed.length} 台</Tooltip>;
          } },
          { title: '操作', valueType: 'option', render: (_, item) => {
            const published = data.versions.find((version) => version.pluginId === item.id);
            const hasWorkflow = data.workflowIds?.includes(item.id);
            const exportPublished = () => published && void action(async () => {
              await downloadFile(`/plugins/${encodeURIComponent(item.id)}/versions/${encodeURIComponent(published.version)}/download`, `${item.id}-${published.version}.zip`);
              void message.success(`已导出 ${item.draft.name} v${published.version}`);
            });
            const exportDraft = () => void action(async () => {
              await downloadFile(`${workflowPath(item.id)}/export`, `${item.id}-${item.draft.version || 'draft'}-draft.zip`);
              void message.success(`已导出「${item.draft.name}」在线草稿 ZIP`);
            });
            const exportAction = published && hasWorkflow ? (
              <Dropdown key="export" trigger={['click']} menu={{
                items: [
                  { key: 'published', label: `导出已发布版本 (v${published.version})`, onClick: exportPublished },
                  { key: 'draft', label: '导出在线草稿 ZIP', onClick: exportDraft },
                ],
              }}>
                <Button type="link">导出</Button>
              </Dropdown>
            ) : published ? (
              <Button key="export" type="link" onClick={exportPublished}>导出</Button>
            ) : hasWorkflow ? (
              <Button key="export" type="link" onClick={exportDraft}>导出</Button>
            ) : (
              <Tooltip key="export" title="暂无已发布版本或在线草稿可导出"><span tabIndex={0}><Button type="link" disabled>导出</Button></span></Tooltip>
            );
            return [
              hasWorkflow ? <Button key="edit" type="link" onClick={() => history.push(editorPath(item.id))}>节点编辑</Button>
                : <Button key="edit" type="link" onClick={() => setDetail({ kind: 'plugin', id: item.id })}>编辑草稿</Button>,
              published && (hasWorkflow
                ? <Tooltip key="convert" title="已有在线草稿，请打开节点编辑"><span tabIndex={0}><Button type="link" disabled>转为节点草稿</Button></span></Tooltip>
                : <Button key="convert" type="link" onClick={() => setDetail({ kind: 'convert', id: item.id })}>转为节点草稿</Button>),
              <Button key="publish" type="link" onClick={() => setDetail({ kind: 'publish', id: item.id })}>{published ? '上传新版本' : '上传插件包'}</Button>,
              exportAction,
              <Button key="distribute" type="link" disabled={!published} onClick={() => setDetail({ kind: 'distribute', id: item.id })}>分发</Button>,
              <Popconfirm key="delete" title={`删除全局插件「${item.draft.name}」？`}
                description="将永久删除草稿、资源和全部发布版本。执行记录保留。" okText="确认删除" okButtonProps={{ danger: true }}
                onConfirm={() => action(async () => {
                  await api('/plugins/' + encodeURIComponent(item.id), { method: 'DELETE' });
                  void message.success('插件已删除');
                })}><Button type="link" danger>删除</Button></Popconfirm>];
          } },
        ]} /></>}
        {page.path === '/tasks' && reason && <Alert showIcon type="info" title={reason} action={
          !device ? <Link to="/devices">配对设备</Link> : !data.versions.length ? <Link to="/plugins">管理插件</Link> : inProgress ? <Link to="/logs">查看记录</Link> : undefined
        } />}
        {page.path === '/tasks' && <ProTable<Task> rowKey="id" search={false} options={false} pagination={false} dataSource={deviceTasks.filter(t => matches(t.name, t.pluginId))} scroll={{ x: 560 }}
          rowSelection={{ selectedRowKeys: runnable.map(({ id }) => id), onChange: (keys) => select(keys.map(String)) }} columns={[
            { title: '任务', dataIndex: 'name' }, { title: '插件', dataIndex: 'pluginId' }, { title: '执行次数', dataIndex: ['configuration', 'count'] },
            { title: '操作', valueType: 'option', render: (_, task) => [
              <Button key="run" type="link" disabled={!device || !online(device) || inProgress} onClick={() => void action(async () => {
                const started = await api<Run>('/runs', json('POST', { deviceId: task.deviceId, taskIds: [task.id] }));
                setDetail({ kind: 'run', id: started.id });
                void message.success(`已启动「${task.name}」`);
              })}>立即执行</Button>,
              <Button key="copy" type="link" disabled={data.devices.length <= 1} onClick={() => { setCopyingTask(task); setCopyTargets([]); }}>复制到其他设备</Button>,
              <Button key="edit" type="link" onClick={() => setDetail({ kind: 'task', task })}>编辑</Button>,
              <Popconfirm key="delete" title={`删除「${task.name}」？`} description="执行记录会保留。" onConfirm={() => action(() => api(`/tasks/${task.id}`, { method: 'DELETE' }))}><Button danger type="link">删除</Button></Popconfirm>,
            ] },
          ]} />}
        {page.path === '/logs' && <>
          <Flex wrap gap="small" align="center" style={{ marginBottom: 12 }}>
            <Checkbox checked={activeOnly} onChange={e=>{setActiveOnly(e.target.checked);setLogStatus(undefined);}}>仅未结束</Checkbox>
            <Select allowClear placeholder="按设备筛选" style={{ width: 200 }} value={logDevice} onChange={setLogDevice}
              options={data.devices.map(d => ({ value: d.id, label: d.name }))} />
            <Select allowClear placeholder="按状态筛选" style={{ width: 150 }} value={logStatus} onChange={value=>{setActiveOnly(false);setLogStatus(value);}}
              options={[
                { value: 'waiting', label: '排队中' }, { value: 'unconfirmed', label: '设备状态待核实' }, { value: 'stopping', label: '停止中' }, { value: 'running', label: '执行中' }, { value: 'queued', label: '等待设备确认' },
                { value: 'done', label: '已完成' }, { value: 'failed', label: '失败' }, { value: 'stopped', label: '已停止' },
              ]} />
            <Popconfirm
              title="停止所有设备上的任务？" description="包括筛选范围以外和正在等待设备确认的任务。"
              okText="全部停止"
              okButtonProps={{ danger: true }}
              onConfirm={() => action(async () => {
                const res = await api<{ stopped: number; total: number }>('/runs/stop-all', { method: 'POST' });
                if (res.total !== res.stopped) void message.warning('已请求停止 ' + res.stopped + ' 个任务，另有 ' + (res.total - res.stopped) + ' 个未处理，请刷新核实');
                else void message.success('已发送停止请求，等待设备确认');
              })}
            >
              <Button danger disabled={!data.runs.some(active)}>全部停止</Button>
            </Popconfirm>
            <Button disabled={!activeOnly && !filter && !logStatus && !logDevice} onClick={() => {setActiveOnly(false);setFilter('');setLogDevice(undefined);setLogStatus(undefined);}}>重置筛选</Button>
            <Dropdown menu={{ items: [{
              key: 'clear', danger: true, disabled: !!logFailure || !finishedIDs.length,
              label: '清理已结束记录',
              onClick: () => modal.confirm({
                title: '清理当前页中的 ' + finishedIDs.length + ' 条已结束记录？',
                content: '仅删除当前页中已确认的记录及其日志和失败截图。此操作无法撤销。',
                okText: '确认清理', okButtonProps: {danger: true}, cancelText: '取消',
                onOk: () => action(async () => {
                  const result = await api<{deleted:number}>('/runs',json('DELETE',{ids:finishedIDs}));
                  void message.success('已清理 ' + result.deleted + ' 条执行记录');
                }),
              }),
            }] }}><Button>更多操作</Button></Dropdown>
          </Flex>
          {logFailure && <Alert type="error" title={'执行记录加载失败。'+logFailure} action={<Button onClick={()=>refreshHistory.current()}>重试</Button>} />}
          <ProTable<Run> loading={!logFailure && logResult?.key!==logKey}
            pagination={{current:logPage,pageSize:logSize,total:logResult?.total??0,showSizeChanger:true,pageSizeOptions:[10,25,50,100],onChange:(p,size)=>{setLogPage(p);setLogSize(size);}}}
            rowKey="id" search={false} options={false} dataSource={visibleRuns} scroll={{ x: 660 }} columns={[
            { title: '设备', render: (_, item) => data.devices.find(d => d.id === item.deviceId)?.name ?? item.deviceId.slice(0, 8) },
            { title: '任务批次', render: (_, item) => item.items.length > 1 ? `${item.items[0]?.name}等 ${item.items.length} 项` : item.items[0]?.name },
            { title: '状态', render: (_, item) => <Tag color={item.status === 'done' ? 'green' : item.status === 'failed' ? 'red' : item.status === 'running' ? 'processing' : undefined}>{statusLabel[item.status]}</Tag> },
            { title: '进度', render: (_, item) => <Progress percent={item.progress} size="small" /> },
            { title: '启动时间', render: (_, item) => displayTime(item.createdAt) },
            { title: '操作', valueType: 'option', render: (_, item) => [
              <Button key="log" type="link" onClick={() => {setViewedRun(item);setDetail({ kind: 'run', id: item.id });}}>日志</Button>,
              !active(item) && <Popconfirm key="del" title="删除此条执行记录？" okText="删除" okButtonProps={{ danger: true }}
                onConfirm={() => action(() => api(`/runs/${item.id}`, { method: 'DELETE' }))}><Button type="link" danger>删除</Button></Popconfirm>,
            ] },
          ]} />
        </>}
      </Flex>
      {preview && <DevicePreview key={preview.id} device={preview.id} name={preview.name} close={() => setPreview(undefined)} />}
      <Drawer open={!!detail} title={heading} size={520} destroyOnHidden onClose={() => setDetail(undefined)}>{drawer()}</Drawer>
      <Modal
        open={!!copyingTask}
        title={`复制任务「${copyingTask?.name ?? ''}」到其他设备`}
        okText="确认复制"
        okButtonProps={{ disabled: copyTargets.length === 0 }}
        onCancel={() => setCopyingTask(undefined)}
        onOk={() => copyingTask && void action(async () => {
          const res = await api<{ copied: number; skipped?: string[] }>(`/tasks/${copyingTask.id}/copy`, json('POST', { deviceIds: copyTargets }));
          setCopyingTask(undefined);
          if (res.skipped?.length) void message.warning(`已复制到 ${res.copied} 台设备，跳过：${res.skipped.join('；')}`);
          else void message.success(`已复制到 ${res.copied} 台设备`);
        })}
      >
        <Flex vertical gap="small">
          <Typography.Text type="secondary">将完整复制任务名称、执行次数与初始流程变量（目标设备需已安装对应插件）。</Typography.Text>
          <Select
            mode="multiple"
            placeholder="选择一台或多台目标设备"
            value={copyTargets}
            onChange={setCopyTargets}
            options={data.devices.filter((d) => d.id !== copyingTask?.deviceId).map((d) => ({ value: d.id, label: d.name }))}
          />
        </Flex>
      </Modal>
    </PageContainer>
  </ProLayout></>;
}

export default function Workspace() {
  const [compact,setCompact] = useState(()=>localStorage.getItem('autohub-density')==='compact');
  useEffect(()=>localStorage.setItem('autohub-density',compact?'compact':'standard'),[compact]);
  const [dark, setDark] = useState(() => localStorage.getItem('autohub-theme') === 'dark');
  useEffect(() => localStorage.setItem('autohub-theme', dark ? 'dark' : 'light'), [dark]);
  return <ConfigProvider locale={zhCN} componentSize={compact?"small":"middle"} theme={{ token: { colorPrimary: dark ? "#69c9aa" : "#176953", borderRadius: 8 }, algorithm: dark ? theme.darkAlgorithm : theme.defaultAlgorithm }}><App><Manager compact={compact} setCompact={setCompact} dark={dark} changeTheme={() => setDark((value) => !value)} /></App></ConfigProvider>;
}
