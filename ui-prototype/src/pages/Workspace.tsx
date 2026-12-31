import { Tabs } from 'antd';
import { parseTaskRows } from './taskRows';
import './Workspace.css';
import { PluginDelivery, latestVersions, deliver } from './PluginDelivery';
import DebugControls from './DebugControls';
import { uploadFileChunked } from '../chunkedUpload';
import {
  Alert,
  App,
  Badge,
  Breadcrumb,
  Button,
  Card,
  Checkbox,
  Collapse,
  ConfigProvider,
  Descriptions,
  Drawer,
  Dropdown,
  Empty,
  Flex,
  Form,
  Image,
  Input,
  InputNumber,
  Modal,
  Pagination,
  Popconfirm,
  Progress,
  Select,
  Space,
  Switch,
  Tag,
  Tooltip,
  Typography,
  message as antdMessage,
  theme,
} from 'antd';
import zhCN from 'antd/locale/zh_CN';
import {
  PageContainer,
  ProForm,
  ProFormDependency,
  ProFormDigit,
  ProFormList,
  ProFormSelect,
  ProFormText,
  ProFormTextArea,
  ProLayout,
  ProTable,
} from '@ant-design/pro-components';
import { history, Link, useLocation } from '@umijs/max';
import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import defaultSettings from '../../config/defaultSettings';
import {
  APIError,
  active,
  api,
  displayTime,
  downloadFile,
  json,
  online,
  type Device,
  type Manifest,
  type Run,
  type RunEvent,
  type Task,
  type Workspace as WorkspaceData,
} from '../api';
import DeviceHealth from './DeviceHealth';
import DeviceUpdate from './DeviceUpdate';
import RetentionSettings from './RetentionSettings';
import ProjectBackup from './ProjectBackup';
import BackupSettings from './BackupSettings';
import AISettings from './AISettings';
import DevicePreview, { RunInterventionNotice } from './DevicePreview';
import NotificationSettings from './NotificationSettings';
import SecretSettings from './SecretSettings';
import ApiKeySettings from './ApiKeySettings';
import ScheduleSettings from './ScheduleSettings';
import OrchestrationSettings from './OrchestrationSettings';
import ActivityCenter from './console/ActivityCenter';
import VersionLibrary from './VersionLibrary';
import { ColumnHeightOutlined, HistoryOutlined, LogoutOutlined, RobotOutlined } from '@ant-design/icons';
import AIAssistModal from './AIAssistModal';
import MfwImportDrawer from './MfwImportDrawer';
import PluginRunDrawer from './PluginRunDrawer';
import PluginDetails from './PluginDetails';
import { CloudDownloadOutlined as UpstreamIcon } from '@ant-design/icons';
import WorkflowEditor, { editorPath, workflowPath } from './WorkflowEditor';
import { filterRunEvents, formatLogClock, formatLogDuration, groupRunEvents, logDateKey, nextFollowScrollState, summarizeRunLogs } from './runLogs';
import { ACTION_ICONS, BrandLogo, IconActionButton, NAV_ICONS, StatusTag } from './console/icons';
import {
  ErrorAggregatorBanner,
  GlossaryModal,
  HubEmptyState,
  InlineHelp,
  MetaText,
  UnifiedErrorPanel,
  WorkspaceSkeleton,
  useSubmitGuard,
} from './console/feedback';
import {
  clearErrorsBySource,
  loadNotificationPrefs,
  mergeAggregatedError,
  saveNotificationPrefs,
  shouldShowSuccessToast,
  type AggregatedError,
  type NotificationPrefs,
} from './console/feedbackStore';
import {
  ROUTE_CATALOG,
  clearRecentVisits,
  findRouteMeta,
  loadFavorites,
  loadRecentVisits,
  loadViewSnapshot,
  pruneQuickEntries,
  recordRecentVisit,
  saveViewSnapshot,
  toggleFavorite,
  type QuickEntry,
} from './console/navigationStore';
import {
  canUseDeviceLiveScreen,
  classifyDeviceState,
  getDeviceIssueGuidance,
} from './console/consoleApi';
import DiagnosticsCenter from './console/DiagnosticsCenter';
import OverviewDashboard from './console/OverviewDashboard';
import {
  BatchStopModal,
  MobileFilterDrawer,
  PairingGuidePanel,
  RunPreviewModal,
} from './console/TaskRunHelpers';
import { buildConfirmCopy, classifyErrorAdvice, formatDuration, sanitizeSensitiveText } from './console/terminology';

// Q01 & W08: Grouped navigation routes preserving all existing direct paths.
const NAV_ICON_BY_PATH: Record<string, React.ReactNode> = {
  '/': NAV_ICONS.overview,
  '/diagnostics': NAV_ICONS.diagnostics,
  '/devices': NAV_ICONS.devices,
  '/plugins': NAV_ICONS.plugins,
  '/tasks': NAV_ICONS.tasks,
  '/orchestrations': NAV_ICONS.plugins,
  '/schedules': NAV_ICONS.schedules,
  '/logs': NAV_ICONS.logs,
  '/notifications': NAV_ICONS.notifications,
  '/ai': NAV_ICONS.ai,
  '/settings': NAV_ICONS.settings,
};

const groupedRoutes = [
  {
    path: '/group-monitor',
    name: '监控与诊断',
    icon: NAV_ICONS.overview,
    routes: ROUTE_CATALOG.filter((r) => r.group === 'monitor').map((r) => ({
      path: r.path,
      name: r.name,
      icon: NAV_ICON_BY_PATH[r.path],
    })),
  },
  {
    path: '/group-automation',
    name: '自动化管理',
    icon: NAV_ICONS.plugins,
    routes: ROUTE_CATALOG.filter((r) => r.group === 'automation').map((r) => ({
      path: r.path,
      name: r.name,
      icon: NAV_ICON_BY_PATH[r.path],
    })),
  },
  {
    path: '/group-system',
    name: '系统与集成',
    icon: NAV_ICONS.settings,
    routes: ROUTE_CATALOG.filter((r) => r.group === 'system').map((r) => ({
      path: r.path,
      name: r.name,
      icon: NAV_ICON_BY_PATH[r.path],
    })),
  },
];

type Detail =
  | { kind: 'distribute' | 'inventory'; id: string }
  | { kind: 'device' | 'deviceUpdate'; id: string }
  | { kind: 'pair' }
  | { kind: 'plugin'; id: string }
  | { kind: 'publish'; id?: string }
  | { kind: 'task'; task?: Task }
  | { kind: 'run'; id: string }
  | { kind: 'convert'; id: string };

function useIsNarrow() {
  const [narrow, setNarrow] = useState(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(max-width: 767px)').matches
      : false,
  );
  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia('(max-width: 767px)');
    const onChange = (e: MediaQueryListEvent) => setNarrow(e.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);
  return narrow;
}

function ConvertPlugin({ id, versions }: { id: string; versions: string[] }) {
  const [version, setVersion] = useState(versions[0]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  return (
    <Form
      layout="vertical"
      onFinish={async () => {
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
      }}
    >
      <Form.Item label="已发布版本">
        <Select
          aria-label="已发布版本"
          value={version}
          onChange={setVersion}
          disabled={loading}
          options={versions.map((value) => ({ value, label: value }))}
        />
      </Form.Item>
      {error && (
        <Form.Item>
          <UnifiedErrorPanel error={error} />
        </Form.Item>
      )}
      <Button type="primary" htmlType="submit" loading={loading} disabled={!version}>
        转换并打开
      </Button>
    </Form>
  );
}

function Login({ success, expired = false }: { success: () => void; expired?: boolean }) {
  const [failure, setFailure] = useState('');
  const dialog = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = dialog.current;
    el?.showModal();
    return () => el?.close();
  }, []);
  const form = (
    <Card
      title={
        <Space size={8}>
          <BrandLogo size={22} />
          <span>{expired ? '登录已过期' : '登录 AutoHub'}</span>
        </Space>
      }
      style={{ width: 'min(360px, 100vw - 32px)' }}
    >
      {expired && (
        <Typography.Paragraph>
          当前页面已保留。重新登录后可继续操作，未完成的保存或发布需要重试。请勿刷新页面。
        </Typography.Paragraph>
      )}
      {failure && <Alert type="error" showIcon title={failure} style={{ marginBottom: 16 }} />}
      <ProForm<{ token: string }>
        submitter={{ resetButtonProps: false, searchConfig: { submitText: '登录' } }}
        onFinish={async ({ token }) => {
          setFailure('');
          try {
            await api('/session', json('POST', { token }));
            success();
          } catch (error) {
            setFailure((error as Error).message);
          }
        }}
      >
        <Form.Item name="token" label="管理员令牌" rules={[{ required: true, message: '请输入管理员令牌' }]}>
          <Input.Password autoComplete="current-password" placeholder="输入服务端配置的管理员令牌" />
        </Form.Item>
      </ProForm>
    </Card>
  );
  // The native modal also blocks existing drawers and popovers without unmounting the page.
  return expired ? (
    <dialog
      ref={dialog}
      className="hub-reauth"
      aria-label="重新登录"
      onCancel={(event) => event.preventDefault()}
      onKeyDown={(event) => event.stopPropagation()}
    >
      {form}
    </dialog>
  ) : (
    <Flex justify="center" align="center" style={{ minHeight: '100vh' }}>
      {form}
    </Flex>
  );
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
      void api('/session/refresh', { method: 'POST', signal: request.signal })
        .catch((error) => {
          if (request.signal.aborted) return;
          next = Date.now() + 30_000;
          if (error instanceof APIError && error.status === 401) void check();
        })
        .finally(() => {
          if (pending.current === request) pending.current = undefined;
        });
    };
    const events = ['pointerdown', 'keydown', 'wheel', 'touchstart', 'input'];
    for (const name of events) window.addEventListener(name, renew, { capture: true, passive: true });
    const verify = () => {
      void check();
    };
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
  return (
    <ProForm<Manifest>
      initialValues={draft}
      onFinish={save}
      submitter={{ resetButtonProps: false, searchConfig: { submitText: '保存草稿' } }}
    >
      <ProFormText name="id" label="插件标识" readonly />
      <ProFormText name="name" label="插件名称" placeholder="例如：测试应用巡检" rules={[{ required: true }]} />
      <ProFormText name="version" label="版本" placeholder="例如：1.0.0" rules={[{ required: true }]} />
      <ProFormTextArea name="description" label="简介" placeholder="例如：识别并点击红色巡检按钮" />
      <ProFormList
        name="tasks"
        label="插件任务"
        min={1}
        alwaysShowItemLabel
        creatorButtonProps={{ creatorButtonText: '新增插件任务' }}
        itemRender={({ listDom, action }, { index }) => (
          <Card size="small" title={`任务 ${index + 1}`} extra={action} style={{ marginBottom: 12 }}>
            {listDom}
          </Card>
        )}
      >
        <ProFormText name="id" label="任务标识" placeholder="例如：audit" extra="同一插件内须唯一。" rules={[{ required: true }]} />
        <ProFormText name="name" label="任务名称" placeholder="例如：巡检" rules={[{ required: true }]} />
        <ProFormText
          name="entry"
          label={<InlineHelp term="Pipeline 入口" explanation="插件包 pipeline JSON 的起始节点名，区分大小写。" />}
          placeholder="例如：Audit"
          rules={[{ required: true }]}
        />
      </ProFormList>
    </ProForm>
  );
}

function Publish({ id, published }: { id?: string; published: () => Promise<void> }) {
  const [preview, setPreview] = useState<{ file: File; uploadId: string; manifest: Manifest }>();
  const [busy, setBusy] = useState<'inspect' | 'publish'>();
  const [uploadPercent, setUploadPercent] = useState<number | null>(null);
  const [error, setError] = useState('');
  const query = id ? `?pluginId=${encodeURIComponent(id)}` : '';

  async function inspect(file?: File) {
    setPreview(undefined);
    setError('');
    setUploadPercent(null);
    if (!file) return;
    setBusy('inspect');
    try {
      setUploadPercent(0);
      const { uploadId } = await uploadFileChunked(file, {
        onProgress: (percent) => setUploadPercent(percent),
      });
      const manifest = await api<Manifest>(`/plugins/inspect${query}`, {
        method: 'POST',
        headers: { 'X-Upload-Id': uploadId },
      });
      setPreview({ file, uploadId, manifest });
    } catch (failure) {
      setError((failure as Error).message);
    } finally {
      setBusy(undefined);
      setUploadPercent(null);
    }
  }

  return (
    <Form
      layout="vertical"
      onFinish={async () => {
        if (!preview || busy) return;
        setBusy('publish');
        setError('');
        try {
          await api(`/plugins/import${query}`, {
            method: 'POST',
            headers: { 'X-Upload-Id': preview.uploadId },
          });
          await published();
        } catch (failure) {
          setError((failure as Error).message);
        } finally {
          setBusy(undefined);
        }
      }}
    >
      <Form.Item label="插件包（ZIP）" htmlFor="workspace-archive">
        <Input
          id="workspace-archive"
          type="file"
          accept=".zip"
          disabled={!!busy}
          onChange={(event) => void inspect(event.currentTarget.files?.[0])}
        />
      </Form.Item>
      {busy === 'inspect' && (
        <div style={{ marginBottom: 12 }}>
          {uploadPercent !== null && uploadPercent < 100 ? (
            <Progress percent={uploadPercent} size="small" status="active" />
          ) : (
            <Typography.Paragraph role="status" style={{ marginBottom: 0 }}>正在读取插件清单…</Typography.Paragraph>
          )}
        </div>
      )}
      {error && (
        <Form.Item>
          <UnifiedErrorPanel error={error} />
        </Form.Item>
      )}
      {preview && (
        <>
          <Descriptions
            size="small"
            column={1}
            items={[
              { label: '插件名称', children: preview.manifest.name },
              { label: '插件标识', children: <Typography.Text code copyable>{preview.manifest.id}</Typography.Text> },
              { label: '版本', children: preview.manifest.version },
              ...(preview.manifest.description ? [{ label: '简介', children: preview.manifest.description }] : []),
            ]}
          />
          <Typography.Title level={5}>插件任务</Typography.Title>
          <ul>
            {preview.manifest.tasks.map((task) => (
              <li key={task.id}>
                {task.name} · <Typography.Text code>{task.entry}</Typography.Text>
              </li>
            ))}
          </ul>
        </>
      )}
      <Button htmlType="submit" type="primary" loading={busy === 'publish'} disabled={!preview || busy === 'inspect'}>
        确认发布
      </Button>
    </Form>
  );
}

function TaskEditor({
  data,
  device,
  task,
  save,
}: {
  data: WorkspaceData;
  device: Device;
  task?: Task;
  save: (value: Task) => Promise<void>;
}) {
  const versions = latestVersions(data);
  const installed = task && data.versions.find((v) => v.pluginId === task.pluginId && device.installed[v.pluginId] === v.version);
  if (installed && !versions.some((v) => v.pluginId === installed.pluginId && v.manifest.tasks.some((a) => a.id === task?.actionId))) {
    versions.push(installed);
  }
  const options = versions.flatMap((version) =>
    version.manifest.tasks.map((action) => ({
      value: `${version.pluginId}:${action.id}`,
      label: `${version.manifest.name} · ${action.name} · ${version.version}${device.installed[version.pluginId] === version.version ? '' : '（自动安装）'}`,
    })),
  );
  const formatVars = (vars?: Record<string, string>) =>
    vars ? Object.entries(vars).map(([k, v]) => `${k}=${v}`).join('\n') : '';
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
  return (
    <ProForm<{ name: string; action: string; count: number; rowsText?: string; varsText?: string }>
      initialValues={{
        name: task?.name,
        action: task ? `${task.pluginId}:${task.actionId}` : undefined,
        count: task?.configuration.count ?? 1,
        rowsText: task?.configuration.rows?.map((row) => JSON.stringify(row)).join('\n'),
        varsText: formatVars(task?.configuration.vars),
      }}
      onFinish={async ({ name, action, count, varsText, rowsText }) => {
        const [pluginId, actionId] = action.split(':');
        await save({
          id: task?.id ?? '',
          position: task?.position ?? 0,
          deviceId: device.id,
          name,
          pluginId,
          actionId,
          configuration: { count, rows: parseTaskRows(rowsText), vars: parseVars(varsText) },
        });
      }}
      submitter={{ resetButtonProps: false, searchConfig: { submitText: '保存任务' } }}
    >
      <ProFormText name="name" label="任务名称" placeholder="例如：每日签到" rules={[{ required: true, whitespace: true }]} />
      <ProFormSelect
        name="action"
        label="插件任务"
        options={options}
        rules={[{ required: true }]}
      />
      <ProFormDigit
        name="count"
        label="执行次数"
        min={1}
        max={5}
        rules={[{ required: true, type: 'integer', min: 1, max: 5 }]}
      />
      <Collapse
        size="small"
        style={{ marginBottom: 16 }}
        defaultActiveKey={task?.configuration.rows?.length || (task?.configuration.vars && Object.keys(task.configuration.vars).length) ? ['advanced'] : []}
        items={[
          {
            key: 'advanced',
            label: '高级参数（分行执行与变量）',
            forceRender: true,
            children: (
              <>
                <ProFormTextArea
                  name="rowsText"
                  label={<InlineHelp term="分行执行" explanation="每行一个 JSON 对象，值用双引号包裹，最多 50 行，调试限一行。" />}
                  placeholder={'{"city":"杭州"}\n{"city":"上海"}'}
                  rules={[
                    {
                      validator: async (_: unknown, text?: string) => {
                        parseTaskRows(text);
                      },
                    },
                  ]}
                />
                <ProFormTextArea
                  name="varsText"
                  label="初始流程变量（每行 key=value）"
                  placeholder={'account=13800001111\nkeyword=每日签到'}
                />
                <ProFormDependency name={['rowsText', 'varsText', 'count']}>
                  {({ rowsText, varsText, count }) => {
                    let rows;
                    try {
                      rows = parseTaskRows(rowsText) ?? [{}];
                    } catch {
                      return null;
                    }
                    const base = parseVars(varsText);
                    const total = rows.length * (count ?? 1);
                    return (
                      <details>
                        <summary>参数预览 · {rows.length} 组，共执行 {total} 次</summary>
                        <div style={{ maxHeight: 240, overflow: 'auto' }}>
                          {rows.map((row, i) => (
                            <div key={i} style={{ marginBlock: 8 }}>
                              <Typography.Text strong>第 {i + 1} 组</Typography.Text>
                              {Object.keys({ ...base, ...row }).length === 0 && <Typography.Text type="secondary"> 无变量</Typography.Text>}
                              {Object.entries({ ...base, ...row }).map(([name, value]) => (
                                <Flex key={name} align="center" gap={8}>
                                  <Typography.Text style={{ overflowWrap: 'anywhere' }}>
                                    {name}
                                    {Object.hasOwn(row, name) && base && Object.hasOwn(base, name) ? '（覆盖）' : ''}
                                  </Typography.Text>
                                  <Input.Password aria-label={`第 ${i + 1} 组 ${name}`} readOnly value={value} style={{ maxWidth: 220 }} />
                                </Flex>
                              ))}
                            </div>
                          ))}
                        </div>
                      </details>
                    );
                  }}
                </ProFormDependency>
              </>
            ),
          },
        ]}
      />
    </ProForm>
  );
}

function RunPanel({
  run,
  events,
  device,
  workflowIds,
  stop,
  showPreview,
  onRerun,
}: {
  run: Run;
  events: RunEvent[];
  device?: Device;
  workflowIds: string[];
  stop: (force?: boolean) => void;
  showPreview: () => void;
  onRerun: () => void;
}) {
  const { message } = App.useApp();
  const [now, setNow] = useState(Date.now);
  const [rawLogs, setRawLogs] = useState(false);
  const [onlyErrors, setOnlyErrors] = useState(false);
  const [logQuery, setLogQuery] = useState('');
  const [logPage, setLogPage] = useState<number>();
  const [unreadCount, setUnreadCount] = useState(0);
  const prevCountRef = useRef(events.length);
  const logBottomRef = useRef<HTMLDivElement>(null);
  const screenshotCardRef = useRef<HTMLDivElement>(null);

  const pageSize = 150;
  const filteredEvents = useMemo(
    () => filterRunEvents(events, { onlyErrors, query: logQuery }),
    [events, onlyErrors, logQuery],
  );
  const pages = Math.max(1, Math.ceil(filteredEvents.length / pageSize));
  const currentPage = Math.min(logPage ?? pages, pages);
  const visibleEvents = filteredEvents.slice((currentPage - 1) * pageSize, currentPage * pageSize);
  const isViewingHistory = logPage !== undefined && logPage < pages;
  const pending = active(run);

  // S16: Track unseen log arrivals when viewing history without stealing scroll.
  useEffect(() => {
    const next = nextFollowScrollState(prevCountRef.current, events.length, isViewingHistory, unreadCount);
    prevCountRef.current = events.length;
    setUnreadCount(next.unreadCount);
  }, [events.length, isViewingHistory]);

  // Reset pagination cleanly when error filter changes (S15).
  useEffect(() => {
    setLogPage(undefined);
    setUnreadCount(0);
  }, [onlyErrors, logQuery, run.id]);

  useEffect(() => {
    if (!pending) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [pending]);

  const [checkingIdle, setCheckingIdle] = useState(false);
  const checkIdle = async () => {
    setCheckingIdle(true);
    try {
      const result = await api<{ released: boolean; message: string }>(`/runs/${run.id}/verify-idle`, json('POST', {}));
      if (result.released) message.success(result.message);
      else message.warning(result.message);
    } catch (err) {
      message.error((err as Error).message);
    } finally {
      setCheckingIdle(false);
    }
  };
  const [diagnosing, setDiagnosing] = useState(false);
  const [diagnosis, setDiagnosis] = useState<{
    summary: string;
    rootCause: string;
    nodeHint?: string;
    suggestions?: string[];
    model: string;
    usedImage: boolean;
    latencyMs: number;
  } | null>(null);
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
  useEffect(() => {
    setDiagnosis(null);
    setDiagnosisError('');
  }, [run.id]);

  const latest = events.at(-1);
  const lastReport = Date.parse(latest?.createdAt ?? run.createdAt);
  const disconnected = !device || now - Date.parse(device.lastSeen) >= 18000;
  const elapsed = Math.max(0, Math.floor((now - lastReport) / 1000));
  const warning =
    pending &&
    (disconnected
      ? '设备离线，等待回报'
      : elapsed >= 30
        ? `已等待 ${elapsed} 秒，暂无新的执行阶段`
        : undefined);
  const completed = Math.ceil((run.progress * run.items.length) / 100);
  const summary = useMemo(() => summarizeRunLogs(run, events), [run, events]);
  const primaryPluginId = run.items[0]?.pluginId;
  const canOpenEditor = Boolean(primaryPluginId && workflowIds.includes(primaryPluginId));
  const isStopping = run.status === 'stopping';
  const isUnconfirmed = run.status === 'unconfirmed';

  const activeItem = run.currentItem ? run.items[run.currentItem - 1] : run.items[0];
  const taskLabel = activeItem
    ? run.items.length > 1
      ? `${run.currentItem || completed}/${run.items.length} · ${activeItem.name}`
      : `${activeItem.name}${activeItem.version ? ` v${activeItem.version}` : ''}`
    : `${completed}/${run.items.length}`;

  return (
    <Flex vertical gap={12}>
      <Flex vertical gap={6}>
        <Flex align="center" justify="space-between" gap={8} wrap>
          <Space size={8} wrap>
            <span role="status"><StatusTag kind="run" status={run.status} /></span>
            <Typography.Text strong>{taskLabel}</Typography.Text>
            {summary.errorCount > 0 && <Tag color="red" style={{ margin: 0 }}>异常 {summary.errorCount}</Tag>}
          </Space>
          <Space size={8} wrap>
            {summary.durationMs != null && <MetaText label="耗时" value={formatDuration(summary.durationMs)} />}
            <MetaText value={formatLogClock(latest?.createdAt ?? run.createdAt)} />
            <Typography.Text type="secondary" style={{ fontSize: 12 }} copyable={{ text: run.id }}>
              #{run.id.slice(0, 8)}
            </Typography.Text>
          </Space>
        </Flex>
        {(run.status === 'failed' || run.status === 'unconfirmed') && (
          <Flex align="center" gap={6} wrap>
            {summary.failureNode && <Tag color="orange" style={{ margin: 0 }}>{summary.failureNode}</Tag>}
            <Typography.Text type="danger" style={{ fontSize: 12 }} className="hub-long-text" copyable>
              {summary.keyMessage}
            </Typography.Text>
          </Flex>
        )}
        {warning && (
          <Typography.Text type="warning" style={{ fontSize: 12 }}>
            {warning}
          </Typography.Text>
        )}
        {(run.items.length > 1 || (run.progress > 0 && run.progress < 100)) && (
          <Progress
            size="small"
            percent={run.progress}
            status={run.status === 'failed' ? 'exception' : pending ? 'active' : undefined}
          />
        )}
      </Flex>

      {pending && <RunInterventionNotice device={run.deviceId} runId={run.id} open={showPreview} />}
      {pending && <DebugControls id={run.id} />}

      <Space wrap size={6}>
        {device && <Button size="small" icon={ACTION_ICONS.preview} onClick={showPreview}>实机画面</Button>}
        {!pending && <Button size="small" type="primary" icon={ACTION_ICONS.retry} onClick={onRerun}>一键重跑</Button>}
        {!pending && (run.status === 'failed' || run.hasFailureImage) && (
          <Button size="small" icon={ACTION_ICONS.ai} loading={diagnosing} onClick={() => void runDiagnose()}>
            AI 诊断
          </Button>
        )}
        {!pending && (run.status === 'failed' || run.hasFailureImage) && canOpenEditor && primaryPluginId && (
          <Button size="small" onClick={() => history.push(editorPath(primaryPluginId))}>
            编辑节点
          </Button>
        )}
        {events.length > 0 && (
          <Button
            size="small"
            icon={ACTION_ICONS.copy}
            onClick={() => {
              const text = events.map((ev) => `${displayTime(ev.createdAt)} · ${sanitizeSensitiveText(ev.message)}`).join('\n');
              const fallback = () =>
                Modal.info({
                  title: '无法访问剪贴板，请手动复制',
                  content: <Input.TextArea autoSize={{ maxRows: 10 }} readOnly value={text} onFocus={(e) => e.target.select()} />,
                });
              if (!navigator.clipboard) fallback();
              else void navigator.clipboard.writeText(text).then(() => message.success('已复制日志'), fallback);
            }}
          >
            复制日志
          </Button>
        )}
        {events.length > 0 && (
          <Button
            size="small"
            icon={ACTION_ICONS.export}
            onClick={() => {
              const text = events.map((ev) => `${displayTime(ev.createdAt)} · ${sanitizeSensitiveText(ev.message)}`).join('\n');
              const blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
              const a = document.createElement('a');
              a.href = URL.createObjectURL(blob);
              a.download = `autohub-run-${run.id.slice(0, 8)}.txt`;
              a.click();
              URL.revokeObjectURL(a.href);
            }}
          >
            导出日志
          </Button>
        )}
        {isUnconfirmed && <Button size="small" loading={checkingIdle} disabled={disconnected} onClick={checkIdle}>
          核实设备空闲
        </Button>}
        {pending &&
          (isStopping || isUnconfirmed ? (
            <Popconfirm
              title="强制解除设备占用？"
              description="手机端可能仍在执行，强制结束后继续派发可能造成重复操作。此操作不可撤销。"
              okText="确认强停"
              okButtonProps={{ danger: true }}
              cancelText="取消"
              onConfirm={() => stop(true)}
            >
              <Button size="small" danger icon={ACTION_ICONS.stop}>强制结束</Button>
            </Popconfirm>
          ) : (
            <Button size="small" danger icon={ACTION_ICONS.stop} onClick={() => stop(false)}>
              停止执行
            </Button>
          ))}
      </Space>

      {run.hasFailureImage && (
        <div ref={screenshotCardRef}>
          <Card size="small" title="失败现场截图">
            <Image src={`/api/v1/runs/${run.id}/failure-image`} alt="失败现场截图" style={{ maxHeight: 260, objectFit: 'contain' }} />
          </Card>
        </div>
      )}

      {diagnosisError && <UnifiedErrorPanel error={diagnosisError} onRetry={() => void runDiagnose()} />}
      {diagnosis && (
        <Card
          size="small"
          title={
            <Space size={6} wrap>
              {ACTION_ICONS.ai}
              <span>AI 诊断结论</span>
              <Tag>{diagnosis.model}</Tag>
              {diagnosis.usedImage && <Tag color="green">已结合截图</Tag>}
            </Space>
          }
        >
          <Flex vertical gap={8}>
            <Typography.Text strong>{diagnosis.summary}</Typography.Text>
            {diagnosis.nodeHint && (
              <div>
                <Tag color="orange">重点检查节点：{diagnosis.nodeHint}</Tag>
              </div>
            )}
            {diagnosis.rootCause && (
              <Typography.Paragraph style={{ margin: 0, whiteSpace: 'pre-wrap', fontSize: 13 }}>
                {sanitizeSensitiveText(diagnosis.rootCause)}
              </Typography.Paragraph>
            )}
            {diagnosis.suggestions && diagnosis.suggestions.length > 0 && (
              <ul style={{ margin: 0, paddingLeft: 18, fontSize: 13 }}>
                {diagnosis.suggestions.map((s, idx) => (
                  <li key={idx}>{s}</li>
                ))}
              </ul>
            )}
          </Flex>
        </Card>
      )}

      {run.items.length > 1 && (
        <details>
          <summary style={{ cursor: 'pointer', fontSize: 12, color: 'var(--hub-text-secondary)' }}>
            执行顺序（共 {run.items.length} 项）
          </summary>
          <ol style={{ margin: '6px 0 0', paddingLeft: 20, fontSize: 12 }}>
            {run.items.map((item, i) => (
              <li key={i} className="hub-long-text">
                {item.name} · {item.pluginId} {item.version}
              </li>
            ))}
          </ol>
        </details>
      )}

      <Flex align="center" justify="space-between" wrap gap={8}>
        <Typography.Title level={5} style={{ margin: 0 }}>运行日志</Typography.Title>
        <Space wrap size={6}>
          <Checkbox checked={onlyErrors} onChange={(e) => setOnlyErrors(e.target.checked)}>
            仅看失败/异常
          </Checkbox>
          <Input.Search
            size="small"
            allowClear
            placeholder="过滤日志文本"
            aria-label="过滤日志文本"
            style={{ width: 160 }}
            value={logQuery}
            onChange={(e) => setLogQuery(e.target.value)}
          />
          <Button size="small" type="link" onClick={() => setRawLogs((v) => !v)}>
            {rawLogs ? '切换精简折叠' : '查看原始日志'}
          </Button>
        </Space>
      </Flex>

      {(pages > 1 || unreadCount > 0 || onlyErrors || !!logQuery) && (
        <Flex wrap gap={8} align="center">
          {pages > 1 && (
            <Pagination
              size="small"
              current={currentPage}
              pageSize={pageSize}
              total={filteredEvents.length}
              showSizeChanger={false}
              onChange={(page) => setLogPage(page === pages ? undefined : page)}
            />
          )}
          {(pages > 1 || unreadCount > 0) && (
            <Button
              size="small"
              type={unreadCount > 0 ? 'primary' : 'default'}
              disabled={!isViewingHistory && unreadCount === 0}
              onClick={() => {
                setLogPage(undefined);
                setUnreadCount(0);
                logBottomRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
              }}
            >
              {unreadCount > 0 ? `返回最新（新增 ${unreadCount} 条）` : '跟随最新'}
            </Button>
          )}
          {(onlyErrors || !!logQuery) && (
            <Button
              size="small"
              onClick={() => {
                setOnlyErrors(false);
                setLogQuery('');
                setLogPage(undefined);
              }}
            >
              重置过滤
            </Button>
          )}
          <MetaText value={`匹配 ${filteredEvents.length}/${events.length} 条`} />
        </Flex>
      )}

      {filteredEvents.length === 0 ? (
        <HubEmptyState
          kind={onlyErrors || logQuery ? 'no_match' : 'no_records'}
          title={onlyErrors || logQuery ? '当前过滤条件下无日志' : '暂无日志记录'}
          onResetFilters={onlyErrors || logQuery ? () => { setOnlyErrors(false); setLogQuery(''); } : undefined}
        />
      ) : (
        <div role="log" className="run-log-list">
          {rawLogs ? (
            visibleEvents.map((event) => (
              <div key={event.sequence} className="run-log-row">
                <span className={`run-log-dot ${event.status === 'failed' || event.status === 'unconfirmed' ? 'is-error' : event.status === 'done' ? 'is-ok' : ''}`} />
                <span className="run-log-main">{sanitizeSensitiveText(event.message)}</span>
                <span className="run-log-meta">
                  <span className="run-log-time">{formatLogClock(event.createdAt)}</span>
                </span>
              </div>
            ))
          ) : (
            (() => {
              const grouped = groupRunEvents(visibleEvents);
              let lastDate = '';
              let lastStage = '';
              return grouped.map((entry) => {
                const ts = entry.kind === 'loop' ? entry.endAt : entry.lastAt;
                const dateKey = logDateKey(ts);
                const showDate = dateKey !== '' && lastDate !== '' && dateKey !== lastDate;
                if (dateKey) lastDate = dateKey;

                const stage = entry.kind === 'step' ? (entry.stage ?? '') : '';
                const showStage = Boolean(stage && stage !== lastStage);
                if (entry.kind === 'step') {
                  lastStage = stage;
                } else {
                  lastStage = '';
                }

                return (
                  <Fragment key={entry.key}>
                    {showDate && <div className="run-log-date">{dateKey}</div>}
                    {showStage && <div className="run-log-stage">{stage}</div>}
                    {entry.kind === 'step' ? (
                      entry.events.length > 1 ? (
                        <details className="run-log-step">
                          <summary>
                            <div className="run-log-row">
                              <span className={`run-log-dot is-${entry.status}`} />
                              <span className="run-log-main">
                                <span className="run-log-node">{entry.node}</span>
                                {entry.action && (
                                  <span className={`run-log-action${entry.status === 'error' ? ' is-error' : ''}`}>
                                    {entry.action}
                                  </span>
                                )}
                              </span>
                              <span className="run-log-meta">
                                {entry.durationMs != null && (
                                  <span className="run-log-dur">{formatLogDuration(entry.durationMs)}</span>
                                )}
                                <span className="run-log-time">{formatLogClock(entry.lastAt)}</span>
                              </span>
                            </div>
                          </summary>
                          <div className="run-log-sub">
                            {entry.events.map((ev) => (
                              <div key={ev.sequence} className="run-log-sub-row">
                                <span className="run-log-time">{formatLogClock(ev.createdAt)}</span>
                                <span className="run-log-sub-msg">{sanitizeSensitiveText(ev.message)}</span>
                              </div>
                            ))}
                          </div>
                        </details>
                      ) : (
                        <div className="run-log-step">
                          <div className="run-log-row">
                            <span className={`run-log-dot is-${entry.status}`} />
                            <span className="run-log-main">
                              <span className="run-log-node">{entry.node}</span>
                              {entry.action && (
                                <span className={`run-log-action${entry.status === 'error' ? ' is-error' : ''}`}>
                                  {entry.action}
                                </span>
                              )}
                            </span>
                            <span className="run-log-meta">
                              {entry.durationMs != null && (
                                <span className="run-log-dur">{formatLogDuration(entry.durationMs)}</span>
                              )}
                              <span className="run-log-time">{formatLogClock(entry.lastAt)}</span>
                            </span>
                          </div>
                        </div>
                      )
                    ) : entry.kind === 'loop' ? (
                      <details className="run-log-step">
                        <summary>
                          <div className="run-log-row">
                            <span className={`run-log-dot ${entry.highlights.length > 0 ? 'is-error' : 'is-ok'}`} />
                            <span className="run-log-main">
                              <span className="run-log-node">循环「{entry.name}」</span>
                              <span className="run-log-action">
                                {entry.summary ? `${entry.summary}（${entry.rounds} 轮）` : `已执行 ${entry.rounds} 轮`}
                              </span>
                            </span>
                            <span className="run-log-meta">
                              <span className="run-log-dur">{entry.events.length} 条</span>
                              {entry.highlights.length > 0 && <Tag color="orange" style={{ margin: 0 }}>异常 {entry.highlights.length}</Tag>}
                              <span className="run-log-time">{formatLogClock(entry.endAt)}</span>
                            </span>
                          </div>
                        </summary>
                        <div className="run-log-sub">
                          {entry.events.map((ev) => (
                            <div key={ev.sequence} className="run-log-sub-row">
                              <span className="run-log-time">{formatLogClock(ev.createdAt)}</span>
                              <span className="run-log-sub-msg">{sanitizeSensitiveText(ev.message)}</span>
                            </div>
                          ))}
                        </div>
                      </details>
                    ) : (
                      <div className="run-log-step">
                        <div className="run-log-row">
                          <span className={`run-log-dot ${entry.status === 'error' ? 'is-error' : entry.status === 'ok' ? 'is-ok' : ''}`} />
                          <span className="run-log-main">
                            <span>{entry.message}</span>
                            {entry.count > 1 && <span className="run-log-dur" style={{ marginLeft: 6 }}>×{entry.count}</span>}
                          </span>
                          <span className="run-log-meta">
                            <span className="run-log-time">{formatLogClock(entry.lastAt)}</span>
                          </span>
                        </div>
                      </div>
                    )}
                  </Fragment>
                );
              });
            })()
          )}
          <div ref={logBottomRef} />
        </div>
      )}
    </Flex>
  );
}

function Manager({
  dark,
  changeTheme,
  compact,
  setCompact,
}: {
  dark: boolean;
  changeTheme: () => void;
  compact: boolean;
  setCompact: (value: boolean) => void;
}) {
  const { message, modal } = App.useApp();
  const { pathname, search } = useLocation();
  const isNarrow = useIsNarrow();
  const [siderCollapsed, setSiderCollapsed] = useState(false);
  const [commands, setCommands] = useState(false);
  const [glossaryOpen, setGlossaryOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [index, setIndex] = useState(0);
  const [onlineOnly, setOnlineOnly] = useState(false);
  const [deviceStateFilter, setDeviceStateFilter] = useState<string>('all');
  const [activeOnly, setActiveOnly] = useState(false);
  const [mobileFilterOpen, setMobileFilterOpen] = useState(false);
  const [notifPrefs, setNotifPrefs] = useState<NotificationPrefs>(loadNotificationPrefs);
  const [aggregatedErrors, setAggregatedErrors] = useState<AggregatedError[]>([]);
  const [recentVisits, setRecentVisits] = useState<QuickEntry[]>(loadRecentVisits);
  const [favorites, setFavorites] = useState<QuickEntry[]>(loadFavorites);
  const [undoBanner, setUndoBanner] = useState<{ label: string; undo: () => void; expiresAt: number } | null>(null);
  const [runPreviewOpen, setRunPreviewOpen] = useState(false);
  const [batchStopOpen, setBatchStopOpen] = useState(false);
  const [batchCopyOpen, setBatchCopyOpen] = useState(false);
  const [batchCopyTargets, setBatchCopyTargets] = useState<string[]>([]);
  const [regeneratingPair, setRegeneratingPair] = useState(false);

  const runGuard = useSubmitGuard();

  // X15: Apply max concurrent toasts from notification preferences.
  useEffect(() => {
    antdMessage.config({ maxCount: notifPrefs.maxConcurrentToasts });
  }, [notifPrefs.maxConcurrentToasts]);

  // X08: Auto-expire undo banner.
  useEffect(() => {
    if (!undoBanner) return;
    const ms = Math.max(0, undoBanner.expiresAt - Date.now());
    const timer = window.setTimeout(() => setUndoBanner(null), ms);
    return () => window.clearTimeout(timer);
  }, [undoBanner]);

  const showUndo = useCallback((label: string, undo: () => void) => {
    setUndoBanner({ label, undo, expiresAt: Date.now() + 8000 });
  }, []);

  const notifySuccess = useCallback(
    (text: string, opts: { visibleOnPage?: boolean; critical?: boolean } = {}) => {
      if (shouldShowSuccessToast(notifPrefs, opts)) {
        void message.success({ content: text, key: `ok:${text}` });
      }
    },
    [message, notifPrefs],
  );

  const pushError = useCallback((source: string, errMsg: string, transient = false) => {
    setAggregatedErrors((prev) => mergeAggregatedError(prev, { source, message: sanitizeSensitiveText(errMsg), transient }));
  }, []);

  useEffect(() => {
    const open = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === 'k' && !e.isComposing) {
        e.preventDefault();
        setCommands(true);
      }
    };
    window.addEventListener('keydown', open);
    return () => window.removeEventListener('keydown', open);
  }, []);

  useEffect(() => {
    const params = new URLSearchParams(search);
    setOnlineOnly(params.has('online'));
    setActiveOnly(params.has('active'));
  }, [pathname, search]);

  const [globalAiOpen, setGlobalAiOpen] = useState(false);
  const [mfwImportOpen, setMfwImportOpen] = useState(false);
  const [details, setDetails] = useState<{id: string; sync: boolean}>();
  const [pluginRunDrawer, setPluginRunDrawer] = useState<{ open: boolean; pluginId?: string; deviceId?: string }>({ open: false });
  const [globalAiNotice, setGlobalAiNotice] = useState('');
  const [aiFabPos, setAiFabPos] = useState<{ x: number; y: number }>(() => {
    try {
      const raw = localStorage.getItem('autohub:ai-fab-pos');
      if (raw) {
        const p = JSON.parse(raw);
        if (Number.isFinite(p?.x) && Number.isFinite(p?.y)) {
          return {
            x: Math.max(12, Math.min(p.x, Math.max(12, window.innerWidth - 56))),
            y: Math.max(12, Math.min(p.y, Math.max(12, window.innerHeight - 56))),
          };
        }
      }
    } catch { /* ignore */ }
    return {
      x: Math.max(16, (typeof window !== 'undefined' ? window.innerWidth : 1280) - 68),
      y: Math.max(16, (typeof window !== 'undefined' ? window.innerHeight : 800) - 84),
    };
  });
  const aiFabDragRef = useRef<{ startX: number; startY: number; origX: number; origY: number; moved: boolean } | null>(null);
  const aiFabSuppressClickRef = useRef(false);
  useEffect(() => {
    const clampFab = () => {
      const bottomPad = window.innerWidth <= 767 ? 128 : 56;
      setAiFabPos((prev) => {
        const nextX = Math.max(12, Math.min(prev.x, Math.max(12, window.innerWidth - 56)));
        const nextY = Math.max(12, Math.min(prev.y, Math.max(12, window.innerHeight - bottomPad)));
        return nextX === prev.x && nextY === prev.y ? prev : { x: nextX, y: nextY };
      });
    };
    window.addEventListener('resize', clampFab);
    return () => window.removeEventListener('resize', clampFab);
  }, []);
  const editingWorkflow = pathname === '/plugin-editor';
  const workflowId = new URLSearchParams(search).get('id') ?? '';
  const page = findRouteMeta(pathname);

  // P15: Unified document title.
  useEffect(() => {
    document.title = `${page.name} - AutoHub`;
  }, [page.name]);

  // Q10: Record page visits in recent history.
  useEffect(() => {
    if (editingWorkflow) return;
    setRecentVisits((prev) =>
      recordRecentVisit(prev, { id: `page:${page.path}`, kind: 'page', label: page.name, path: page.path }),
    );
  }, [page.path, page.name, editingWorkflow]);

  // X10: Auto-clear stale page-level errors on route change.
  useEffect(() => {
    setAggregatedErrors((prev) => clearErrorsBySource(prev, 'action'));
  }, [pathname]);

  const [data, setData] = useState<WorkspaceData>();
  const currentWorkspace = useRef(data);
  currentWorkspace.current = data;
  const [login, setLogin] = useState(false);
  const [error, setError] = useState('');
  const [settingsTab, setSettingsTab] = useState('0');
  const [filter, setFilter] = useState('');
  const [selectedDevice, selectDevice] = useState('');
  const [selected, select] = useState<string[]>([]);
  const [detail, setDetail] = useState<Detail>();
  const [preview, setPreview] = useState<Device>();
  const [logDevice, setLogDevice] = useState<string>();
  const [logPage, setLogPage] = useState(1);
  const [logSize, setLogSize] = useState(25);
  const [logResult, setLogResult] = useState<{ key: string; total: number; rows: Run[] }>();
  const [logFailure, setLogFailure] = useState('');
  const [viewedRun, setViewedRun] = useState<Run>();
  const refreshHistory = useRef(() => {});
  const [logStatus, setLogStatus] = useState<string>();
  const [copyingTask, setCopyingTask] = useState<Task>();
  const [copyTargets, setCopyTargets] = useState<string[]>([]);
  const [pair, setPair] = useState<{ code: string; expiresAt: string; deviceId?: string; deviceName?: string }>();
  const [events, setEvents] = useState<RunEvent[]>([]);
  const [debug, setDebug] = useState(false);
  const revision = useRef(0);
  const runID = detail?.kind === 'run' ? detail.id : undefined;
  const pendingRefresh = useRef<Promise<void> | null>(null);
  const reloadEvents = useRef<(id: string) => void>(() => {});
  const [eventError, setEventError] = useState('');

  // Q09: Restore list filter/pagination/scroll snapshot when returning to a list route.
  useEffect(() => {
    const snap = loadViewSnapshot(pathname);
    if (snap) {
      setFilter(snap.filter ?? '');
      if (pathname === '/logs') {
        if (snap.page) setLogPage(snap.page);
        if (snap.pageSize) setLogSize(snap.pageSize);
        if (snap.deviceId !== undefined) setLogDevice(snap.deviceId);
        if (snap.status !== undefined) setLogStatus(snap.status);
      }
      if (snap.scrollY) {
        window.requestAnimationFrame(() => window.scrollTo(0, snap.scrollY!));
      }
    } else {
      setFilter('');
    }
  }, [pathname]);

  const openDetailWithSnapshot = useCallback(
    (next: Detail) => {
      saveViewSnapshot(pathname, {
        filter,
        page: logPage,
        pageSize: logSize,
        deviceId: logDevice,
        status: logStatus,
        onlineOnly,
        activeOnly,
        scrollY: window.scrollY,
      });
      setDetail(next);
    },
    [pathname, filter, logPage, logSize, logDevice, logStatus, onlineOnly, activeOnly],
  );

  const closeDetailAndRestore = useCallback(() => {
    setDetail(undefined);
    const snap = loadViewSnapshot(pathname);
    if (snap?.scrollY) {
      window.requestAnimationFrame(() => window.scrollTo(0, snap.scrollY!));
    }
  }, [pathname]);

  const refresh = useCallback(async () => {
    const ticket = ++revision.current;
    try {
      const next = await api<WorkspaceData>('/workspace');
      if (ticket === revision.current) {
        setData(next);
        setError('');
        setLogin(false);
        setAggregatedErrors((prev) => clearErrorsBySource(prev, 'workspace'));
        // Q10 & Q12: Prune deleted devices/plugins from recent visits and favorites.
        const valid = {
          deviceIds: new Set(next.devices.map((d) => d.id)),
          pluginIds: new Set(next.plugins.map((p) => p.id)),
        };
        setRecentVisits((prev) => pruneQuickEntries(prev, valid));
        setFavorites((prev) => pruneQuickEntries(prev, valid));
      }
    } catch (failure) {
      if (ticket !== revision.current) return;
      if (failure instanceof APIError && failure.status === 401) {
        setLogin(true);
        setError('');
      } else {
        const reason = (failure as Error).message;
        const status = failure instanceof APIError ? failure.status : undefined;
        if (classifyErrorAdvice(reason, status).transient) {
          // Keep the loaded workspace in place during a connection outage.
          if (!currentWorkspace.current) setError('网络连接暂时不可用');
          return;
        }
        setError(reason);
        pushError('workspace', reason);
      }
    }
  }, [pushError]);

  const backgroundRefresh = useCallback(() => {
    if (!pendingRefresh.current) {
      pendingRefresh.current = refresh().finally(() => {
        pendingRefresh.current = null;
      });
    }
  }, [refresh]);

  useEffect(() => {
    if (login) return;
    window.addEventListener('online', backgroundRefresh);
    return () => window.removeEventListener('online', backgroundRefresh);
  }, [backgroundRefresh, login]);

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
    } catch (failure) {
      pushError('session', (failure as Error).message);
    }
  };

  useEffect(() => {
    void refresh();
  }, [refresh]);
  useEffect(() => {
    setDetail(undefined);
    setPreview(undefined);
  }, [pathname]);
  const previousPage = useRef(pathname);
  useEffect(() => {
    if (previousPage.current !== pathname && pathname === '/plugins' && !login) backgroundRefresh();
    previousPage.current = pathname;
  }, [pathname, backgroundRefresh, login]);

  const [streamEpoch, setStreamEpoch] = useState(0);

  useEffect(() => {
    if (!data || login) return;
    const stream = new EventSource('/api/v1/events?presence=1');
    let lastRefresh = Date.now();
    let hasPresence = false;
    let onlineIds = new Set(currentWorkspace.current?.devices.filter(online).map(d => d.id));
    const sync = () => {
      if (document.hidden) return;
      if (stream.readyState === EventSource.CLOSED) {
        setStreamEpoch((n) => n + 1);
      }
      lastRefresh = Date.now();
      backgroundRefresh();
    };
    stream.addEventListener('presence', (event) => {
      hasPresence = true;
      if (document.hidden) return;
      const rows: Pick<Device, 'id' | 'lastSeen'>[] = JSON.parse((event as MessageEvent).data);
      const seen = new Map(rows.map(row => [row.id, row.lastSeen]));
      const devices = currentWorkspace.current?.devices ?? [];
      if (devices.length !== seen.size || devices.some(d => !seen.has(d.id))) {
        sync();
        return;
      }
      setData(prev => {
        if (!prev) return prev;
        let changed = false;
        const next = prev.devices.map(device => {
          const lastSeen = seen.get(device.id);
          if (!lastSeen || Date.parse(lastSeen) <= Date.parse(device.lastSeen)) return device;
          changed = true;
          return {...device, lastSeen};
        });
        return changed ? {...prev, devices:next} : prev;
      });
    });
    stream.onerror = () => { hasPresence = false; };
    const timer = window.setInterval(() => {
      const live = hasPresence && stream.readyState === EventSource.OPEN;
      const workspace = currentWorkspace.current;
      // No new heartbeat arrives when a device goes offline. Invalidate cached
      // device lists once when the local online threshold is crossed.
      if (workspace && !document.hidden) {
        const nextIds = new Set(workspace.devices.filter(online).map(d => d.id));
        if (live && [...onlineIds].some(id => !nextIds.has(id))) {
          setData(prev => prev && {...prev, devices: [...prev.devices]});
        }
        onlineIds = nextIds;
      }
      const running = workspace?.runs.some(run => active(run) && run.status !== 'unconfirmed');
      const interval = !live || running ? 5000 : 60000;
      if (Date.now() - lastRefresh >= interval) sync();
    }, 5000);
    document.addEventListener('visibilitychange', sync);
    window.addEventListener('online', sync);
    let batch: number | undefined;
    const changed = new Set<string>();
    stream.onmessage = (event) => {
      changed.add((JSON.parse(event.data) as RunEvent).runId);
      batch ??= window.setTimeout(() => {
        batch = undefined;
        sync();
        refreshHistory.current();
        changed.forEach((id) => reloadEvents.current(id));
        changed.clear();
      }, 350);
    };
    return () => {
      stream.close();
      document.removeEventListener('visibilitychange', sync);
      window.removeEventListener('online', sync);
      clearInterval(timer);
      clearTimeout(batch);
    };
  }, [!!data, backgroundRefresh, login, streamEpoch]);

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
      if (loading) {
        again = true;
        return;
      }
      loading = true;
      try {
        while (!controller.signal.aborted) {
          const list = await api<RunEvent[]>('/runs/' + runID + '/events?after=' + after, { signal: controller.signal });
          if (controller.signal.aborted) return;
          setEventError('');
          if (!list.length || list[list.length - 1].sequence <= after) break;
          after = list[list.length - 1].sequence;
          setEvents((prev) => prev.concat(list));
          if (list.length < 500) break;
        }
      } catch (e) {
        if (!controller.signal.aborted) setEventError('日志刷新失败，将自动重试。' + (e as Error).message);
      } finally {
        loading = false;
        if (again && !controller.signal.aborted) {
          again = false;
          void reload();
        }
      }
    };
    reloadEvents.current = (id) => {
      if (runID === id) void reload();
    };
    void reload();
    const timer = window.setInterval(reload, 3500);
    return () => {
      reloadEvents.current = () => {};
      controller.abort();
      clearInterval(timer);
    };
  }, [runID, login]);

  const criteria = new URLSearchParams({
    device: logDevice ?? '',
    q: filter,
    status: activeOnly ? 'active' : logStatus ?? '',
  }).toString();
  const logKey = criteria + '&page=' + logPage + '&size=' + logSize;
  useEffect(() => setLogPage(1), [criteria, logSize]);
  useEffect(() => {
    if (login || pathname !== '/logs') return;
    const abort = new AbortController();
    let fetching = false;
    let again = false;
    const load = async () => {
      if (fetching) {
        again = true;
        return;
      }
      fetching = true;
      try {
        const result = await api<{ rows: Run[]; total: number }>('/runs?' + logKey, { signal: abort.signal });
        if (!abort.signal.aborted) {
          setLogFailure('');
          setLogResult({ ...result, key: logKey });
          if (logPage > 1 && !result.rows.length) setLogPage(Math.max(1, Math.ceil(result.total / logSize)));
        }
      } catch (e) {
        if (!abort.signal.aborted) setLogFailure((e as Error).message);
      } finally {
        fetching = false;
        if (again && !abort.signal.aborted) {
          again = false;
          void load();
        }
      }
    };
    refreshHistory.current = () => void load();
    const timer = window.setTimeout(() => void load(), 200);
    const poll = window.setInterval(() => void load(), 5000);
    return () => {
      abort.abort();
      clearTimeout(timer);
      clearInterval(poll);
      refreshHistory.current = () => {};
    };
  }, [logKey, logPage, logSize, pathname, login]);

  const action = async (work: () => Promise<void>) => {
    try {
      await work();
      setAggregatedErrors((prev) => clearErrorsBySource(prev, 'action'));
      refreshHistory.current();
      await refresh();
    } catch (failure) {
      const msg = (failure as Error).message;
      pushError('action', msg);
      void message.error({ content: sanitizeSensitiveText(msg), key: `err:${msg}` });
    }
  };

  const generatePairingCode = async (targetDeviceId?: string) => {
    setRegeneratingPair(true);
    try {
      const next = await api<{ code: string; expiresAt: string; deviceId?: string; deviceName?: string }>(
        '/pairing-codes',
        targetDeviceId ? json('POST', { deviceId: targetDeviceId }) : { method: 'POST' },
      );
      setPair(next);
      openDetailWithSnapshot({ kind: 'pair' });
    } catch (failure) {
      pushError('action', (failure as Error).message);
    } finally {
      setRegeneratingPair(false);
    }
  };

  const signIn = login && <Login expired={!!data} success={() => { setLogin(false); void refresh(); }} />;
  if (login && !data) return signIn;
  // P14: Structured skeleton on initial load; refreshes never clear existing data.
  if (!data) {
    if (error) {
      return (
        <Flex vertical align="center" gap="middle" style={{ padding: 32, maxWidth: 560, margin: '0 auto' }}>
          <UnifiedErrorPanel error={error} onRetry={() => void refresh()} />
        </Flex>
      );
    }
    return <WorkspaceSkeleton />;
  }

  const device = data.devices.find(({ id }) => id === selectedDevice) ?? data.devices[0];
  const settingsGroups = [
    '界面偏好 主题 配色 浅色 深色 紧凑布局 命令面板 快捷键 术语表',
    '通知偏好 提示 成功 堆叠 并发 浮层',
    '自动清理 保留时间 日志 截图 运行记录 天数 存储',
    '项目备份与恢复 插件 草稿 版本 资源 图片 ZIP 历史 下载 导入 导出',
    '配置备份与恢复 通知渠道 定时计划 AI 模型 敏感数据 下载 导入 导出',
    '凭据与变量 密钥 密码 PIN secret 变量 脱敏',
    '外部 API MCP 密钥 Token 接口 外部 AI 接入 OpenAPI',
  ].map((group) =>
    filter
      .trim()
      .toLowerCase()
      .split(/\s+/)
      .every((word) => group.toLowerCase().includes(word)),
  );
  const matches = (...values: string[]) => values.join(' ').toLowerCase().includes(filter.trim().toLowerCase());
  const visibleRuns = logResult?.key === logKey ? logResult.rows : [];
  const finishedIDs = visibleRuns.filter((r) => ['done', 'failed', 'stopped'].includes(r.status)).map((r) => r.id);
  const deviceTasks = data.tasks.filter((task) => task.deviceId === device?.id);
  const runnable = deviceTasks.filter(({ id }) => selected.includes(id));
  const enabledDeviceTasks = deviceTasks.filter((task) => task.enabled !== false);
  const runTargets = runnable.length > 0 ? runnable : enabledDeviceTasks;
  const run =
    data.runs.find(({ id }) => id === runID) ??
    visibleRuns.find((row) => row.id === runID) ??
    (viewedRun?.id === runID ? viewedRun : undefined);
  const held = data.runs.some((item) => item.deviceId === device?.id && item.status === 'unconfirmed');
  const inProgress = data.runs.some((item) => item.deviceId === device?.id && active(item));
  const activeRunsList = data.runs.filter(active);

  const isCurrentFavorite = favorites.some((f) => f.id === `page:${page.path}`);
  const toggleCurrentFavorite = () => {
    setFavorites((prev) =>
      toggleFavorite(prev, { id: `page:${page.path}`, kind: 'page', label: page.name, path: page.path }),
    );
  };

  const palette = [
    ...favorites.map((f) => ({ label: `★ ${f.label}`, group: '收藏', run: () => history.push(f.path) })),
    ...recentVisits.map((r) => ({ label: r.label, group: '最近访问', run: () => history.push(r.path) })),
    ...ROUTE_CATALOG.map((route) => ({ label: route.name, group: '页面', run: () => history.push(route.path) })),
    { label: '新建插件', group: '操作', run: () => history.push(editorPath()) },
    { label: '打开术语表', group: '帮助', run: () => setGlossaryOpen(true) },
    {
      label: '键盘快捷键',
      group: '帮助',
      run: () =>
        modal.info({
          title: '键盘快捷键',
          content: (
            <div>
              Ctrl / ⌘ + K　搜索页面、收藏、插件与设备
              <br />
              在画布上使用 Shift + F 切换专注模式，F 适应画布，N 新建节点，Esc 取消选择。
              <br />
              Ctrl / ⌘ + S 保存，Z 撤销，Shift + Z 重做。
            </div>
          ),
        }),
    },
    { label: '切换深浅主题', group: '操作', run: changeTheme },
    { label: '切换界面密度', group: '操作', run: () => setCompact(!compact) },
    ...(editingWorkflow ? [] : data.devices).map((d) => ({
      label: d.name,
      group: '查看实机画面',
      run: () => setPreview(d),
    })),
    ...data.plugins
      .filter((p) => data.workflowIds.includes(p.id))
      .map((p) => ({
        label: `${p.draft.name} · ${p.id}`,
        group: '插件',
        run: () => history.push(editorPath(p.id)),
      })),
  ].filter((x) => (x.group + x.label).toLowerCase().includes(query.trim().toLowerCase()));

  const choose = (i: number) => {
    const item = palette[i];
    if (!item) return;
    if (editingWorkflow && ['页面', '插件', '操作', '收藏', '最近访问'].includes(item.group) && !item.label.startsWith('切换')) {
      modal.confirm({
        title: '离开编辑器？',
        content: '未保存的修改将丢失。',
        okText: '离开',
        onOk: () => {
          setCommands(false);
          item.run();
        },
      });
    } else {
      setCommands(false);
      item.run();
    }
  };

  const heading =
    detail?.kind === 'distribute'
      ? '分发插件'
      : detail?.kind === 'inventory'
        ? '设备插件'
        : detail?.kind === 'device'
          ? '设备详情与编辑'
          : detail?.kind === 'deviceUpdate'
            ? '升级 Android 客户端'
            : detail?.kind === 'pair'
            ? '配对设备'
            : detail?.kind === 'plugin'
              ? '编辑插件草稿'
              : detail?.kind === 'publish'
                ? '上传插件 ZIP'
                : detail?.kind === 'convert'
                  ? '转为节点草稿'
                  : detail?.kind === 'task'
                    ? detail.task
                      ? '编辑任务'
                      : '新增任务'
                    : '执行详情';

  const handleSelectDevice = (id: string) => {
    selectDevice(id);
    select([]);
    setDebug(false);
  };

  const devicePicker = (
    <Select
      aria-label="执行设备"
      placeholder="选择设备"
      style={{ width: '100%', minWidth: 0 }}
      value={device?.id}
      onChange={handleSelectDevice}
      options={data.devices.map((target) => ({
        value: target.id,
        label: `${target.name}${online(target) ? '' : '（离线）'}`,
      }))}
    />
  );

  const reason = !device
    ? '请先配对设备'
    : !data.versions.length
      ? '请先发布插件'
      : !online(device)
        ? '设备离线，重新连接后可执行'
        : held
          ? '设备状态待核实，已暂停新任务与重试，请前往「执行记录」核实'
          : debug && inProgress
            ? '请等待当前任务结束后再调试'
            : !deviceTasks.length
              ? '请先新建任务'
              : !runTargets.length
                ? '请勾选或启用要执行的任务'
                : '';

  const toggleTaskEnabled = async (task: Task, enabled: boolean) => {
    try {
      await api(`/tasks/${task.id}/enabled`, json('PATCH', { enabled }));
      await refresh();
    } catch (err) {
      message.error((err as Error).message || '更新任务状态失败');
    }
  };

  const submitSelectedRuns = () =>
    runGuard.run(async () => {
      if (!device || !runTargets.length) return;
      await action(async () => {
        const started = await api<Run>(
          '/runs',
          json('POST', { deviceId: device.id, debug, enqueue: inProgress && !debug, taskIds: runTargets.map(({ id }) => id) }),
        );
        setRunPreviewOpen(false);
        openDetailWithSnapshot({ kind: 'run', id: started.id });
        // V12: Clearly distinguish submission from execution completion.
        notifySuccess(inProgress && !debug ? '已加入设备队列，等待前序任务完成' : '已发送执行请求，等待设备确认');
      });
    });

  // S08: Batch delete tasks with per-item failure feedback.
  const handleBatchDeleteTasks = () => {
    const targets = runnable.slice();
    const copy = buildConfirmCopy({
      action: '删除',
      target: `${targets[0]?.name ?? '所选任务'}等`,
      count: targets.length,
      consequences: ['将从当前设备移除这些任务配置，历史执行记录会保留。'],
      irreversible: true,
    });
    modal.confirm({
      title: copy.title,
      content: copy.description,
      okText: copy.okText,
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: async () => {
        const failed: string[] = [];
        let okCount = 0;
        for (const t of targets) {
          try {
            await api(`/tasks/${t.id}`, { method: 'DELETE' });
            okCount += 1;
          } catch (err) {
            failed.push(`${t.name}：${(err as Error).message}`);
          }
        }
        select([]);
        await refresh();
        if (failed.length) {
          modal.warning({
            title: `已删除 ${okCount} 项，${failed.length} 项失败`,
            content: <ul style={{ margin: 0, paddingLeft: 18 }}>{failed.map((f, i) => <li key={i}>{f}</li>)}</ul>,
          });
        } else {
          notifySuccess(`已删除 ${okCount} 项任务`, { visibleOnPage: true });
        }
      },
    });
  };

  // S08: Batch copy tasks to other devices with per-item feedback.
  const handleBatchCopyTasks = async () => {
    const targets = runnable.slice();
    const failed: string[] = [];
    let totalCopied = 0;
    for (const t of targets) {
      try {
        const res = await api<{ copied: number; skipped?: string[] }>(`/tasks/${t.id}/copy`, json('POST', { deviceIds: batchCopyTargets }));
        totalCopied += res.copied;
        if (res.skipped?.length) failed.push(`${t.name} 跳过：${res.skipped.join('、')}`);
      } catch (err) {
        failed.push(`${t.name}：${(err as Error).message}`);
      }
    }
    setBatchCopyOpen(false);
    setBatchCopyTargets([]);
    await refresh();
    if (failed.length) {
      modal.warning({
        title: `批量复制完成（成功 ${totalCopied} 次，部分跳过或失败）`,
        content: <ul style={{ margin: 0, paddingLeft: 18 }}>{failed.map((f, i) => <li key={i}>{f}</li>)}</ul>,
      });
    } else {
      notifySuccess(`已批量复制 ${targets.length} 项任务（共 ${totalCopied} 次）`);
    }
  };

  const taskButtons = (
    <div className="task-actions">
      {devicePicker}
      {device && data.versions.length > 0 && (
        <Button icon={ACTION_ICONS.add} onClick={() => openDetailWithSnapshot({ kind: 'task' })}>
          新增任务
        </Button>
      )}
      {device && data.versions.length > 0 && (
        <Button onClick={() => setPluginRunDrawer({ open: true, deviceId: device.id })}>
          批量选做
        </Button>
      )}
      {deviceTasks.length > 0 && <>
      <Checkbox checked={debug} disabled={runGuard.busy || !deviceTasks.length} onChange={(e) => setDebug(e.target.checked)}>
        单步调试
      </Checkbox>
      <Tooltip title={reason || undefined}>
        <span>
          <Button
            type="primary"
            icon={ACTION_ICONS.run}
            loading={runGuard.busy}
            disabled={!!reason}
            onClick={() => void submitSelectedRuns()}
          >
            {debug ? '调试' : inProgress && !held ? '入队' : '执行'}
            {runTargets.length ? `（${runTargets.length}）` : ''}
          </Button>
        </span>
      </Tooltip>
      </>}
    </div>
  );

  const filteredDevices = data.devices.filter((d) => {
    if (onlineOnly && !online(d)) return false;
    if (deviceStateFilter !== 'all' && classifyDeviceState(d, data.runs) !== deviceStateFilter) return false;
    return matches(d.name, d.id);
  });

  function renderDevicesView() {
    const ws = data!;
    if (filteredDevices.length === 0) {
      return (
        <HubEmptyState
          kind={ws.devices.length === 0 ? 'first_use' : 'no_match'}
          title={ws.devices.length === 0 ? '尚未配对设备' : '没有匹配的设备'}
          description={ws.devices.length === 0 ? '点击「配对设备」生成一次性配对码，在手机端输入即可连接。' : undefined}
          onResetFilters={
            ws.devices.length > 0
              ? () => {
                  setOnlineOnly(false);
                  setDeviceStateFilter('all');
                  setFilter('');
                }
              : undefined
          }
          primaryAction={
            ws.devices.length === 0 ? (
              <Button type="primary" loading={regeneratingPair} onClick={() => void generatePairingCode()}>
                配对设备
              </Button>
            ) : undefined
          }
        />
      );
    }

    // Z02: Narrow-screen readable card list preserving all details & actions.
    if (isNarrow) {
      return (
        <div className="hub-card-list">
          {filteredDevices.map((target) => {
            const state = classifyDeviceState(target, ws.runs);
            const screenCap = canUseDeviceLiveScreen(target);
            const guidance = getDeviceIssueGuidance(target, state);
            return (
              <div key={target.id} className="hub-mobile-card">
                <div className="hub-mobile-card-head">
                  <Button type="link" style={{ padding: 0, height: 'auto', textAlign: 'left' }} onClick={() => openDetailWithSnapshot({ kind: 'device', id: target.id })}>
                    <strong className="hub-long-text">{target.name}</strong>
                  </Button>
                  <StatusTag kind="device" status={state} short />
                </div>
                <div className="hub-mobile-card-meta">
                  <span>版本：{target.clientVersion || '未上报'}</span>
                  <span>同步：{displayTime(target.lastSeen)}</span>
                </div>
                {guidance && <Typography.Text type="warning" style={{ fontSize: 12 }}>{guidance.summary}</Typography.Text>}
                <div className="hub-mobile-card-actions">
                  <Button size="small" onClick={() => openDetailWithSnapshot({ kind: 'device', id: target.id })}>详情</Button>
                  <Button size="small" onClick={() => openDetailWithSnapshot({ kind: 'deviceUpdate', id: target.id })}>升级</Button>
                  <Button size="small" onClick={() => { handleSelectDevice(target.id); history.push('/tasks'); }}>任务</Button>
                  <Button size="small" disabled={!screenCap.allowed} onClick={() => setPreview(target)}>实机画面</Button>
                  <Button size="small" onClick={() => { setLogDevice(target.id); setLogStatus(undefined); history.push('/logs'); }}>日志</Button>
                </div>
              </div>
            );
          })}
        </div>
      );
    }

    return (
      <ProTable<Device>
        rowKey="id"
        search={false}
        options={false}
        dataSource={filteredDevices}
        pagination={false}
        scroll={{ x: 1120 }}
        columns={[
          {
            title: '设备',
            render: (_, target) => (
              <Button type="link" onClick={() => openDetailWithSnapshot({ kind: 'device', id: target.id })}>
                <span className="hub-long-text">{target.name}</span>
              </Button>
            ),
          },
          { title: '手机端版本', render: (_, target) => target.clientVersion || '未上报' },
          {
            title: '状态',
            render: (_, target) => <StatusTag kind="device" status={classifyDeviceState(target, ws.runs)} short />,
          },
          {
            title: '健康状况',
            render: (_, target) => (
              <DeviceHealth
                compact
                device={target}
                unconfirmed={ws.runs.some((r) => r.deviceId === target.id && r.status === 'unconfirmed')}
              />
            ),
          },
          {
            title: '实机画面',
            render: (_, target) => {
              const cap = canUseDeviceLiveScreen(target);
              return (
                <Tooltip title={cap.reason || '打开实机画面'}>
                  <span>
                    <Button type="link" disabled={!cap.allowed} onClick={() => setPreview(target)}>
                      查看画面
                    </Button>
                  </span>
                </Tooltip>
              );
            },
          },
          { title: '最近同步', render: (_, target) => displayTime(target.lastSeen) },
          {
            title: '已装插件',
            render: (_, target) =>
              Object.entries(target.installed).length
                ? Object.entries(target.installed).map(([key, version]) => <Tag key={key}>{key} {version}</Tag>)
                : <MetaText value="暂无" />,
          },
          {
            title: '操作',
            valueType: 'option',
            fixed: 'right',
            width: 240,
            render: (_, target) => [
              <Button key="plugins" type="link" onClick={() => openDetailWithSnapshot({ kind: 'inventory', id: target.id })}>插件</Button>,
              <Button key="upgrade" type="link" onClick={() => openDetailWithSnapshot({ kind: 'deviceUpdate', id: target.id })}>升级</Button>,
              <Button key="edit" type="link" onClick={() => openDetailWithSnapshot({ kind: 'device', id: target.id })}>详情</Button>,
              <Dropdown
                key="more"
                trigger={['click']}
                menu={{
                  items: [
                    { key: 'tasks', label: '管理任务', onClick: () => { handleSelectDevice(target.id); history.push('/tasks'); } },
                    { key: 'logs', label: '执行记录', onClick: () => { setLogDevice(target.id); setLogStatus(undefined); history.push('/logs'); } },
                    { key: 'diag', label: '诊断中心', onClick: () => history.push('/diagnostics') },
                    { key: 'repair', label: '重新配对', onClick: () => void generatePairingCode(target.id) },
                    { type: 'divider' },
                    {
                      key: 'remove',
                      label: '解除配对',
                      danger: true,
                      onClick: () => {
                        const copy = buildConfirmCopy({
                          action: '解除配对',
                          target: target.name,
                          consequences: [
                            '旧凭据将失效，关联任务从管理端隐藏；历史记录与手机本地数据会保留，重新配对后需要重新配置任务。',
                            !online(target) ? '设备当前离线，无法停止手机本地任务。' : '',
                          ],
                          irreversible: true,
                        });
                        modal.confirm({
                          title: copy.title,
                          content: copy.description,
                          okText: copy.okText,
                          okButtonProps: { danger: true },
                          cancelText: '取消',
                          onOk: () =>
                            action(async () => {
                              await api('/devices/' + encodeURIComponent(target.id), { method: 'DELETE' });
                              if (device?.id === target.id) {
                                selectDevice('');
                                select([]);
                                setDebug(false);
                              }
                              if (preview?.id === target.id) setPreview(undefined);
                              notifySuccess('已解除配对', { visibleOnPage: true });
                            }),
                        });
                      },
                    },
                  ],
                }}
              >
                <Button type="link">更多</Button>
              </Dropdown>,
            ],
          },
        ]}
      />
    );
  }

  function drawer() {
    if (!detail) return null;
    if (detail.kind === 'distribute') return <PluginDelivery key={detail.id} plugin={detail.id} data={data!} refresh={refresh} />;
    if (detail.kind === 'inventory') {
      const target = data!.devices.find((d) => d.id === detail.id);
      return target ? <PluginDelivery key={target.id} device={target} data={data!} refresh={refresh} /> : <Empty description="设备已删除" />;
    }
    if (detail.kind === 'device') {
      const target = data!.devices.find((item) => item.id === detail.id);
      if (!target) return <Empty description="设备已删除" />;
      return (
        <Flex vertical gap="large">
          <Form
            key={target.id}
            layout="vertical"
            initialValues={{ name: target.name }}
            onFinish={({ name }) =>
              action(async () => {
                await api('/devices/' + encodeURIComponent(target.id), json('PATCH', { name: name.trim() }));
                closeDetailAndRestore();
                notifySuccess('设备名称已更新', { visibleOnPage: true });
              })
            }
          >
            <Form.Item label="设备 ID">
              <Typography.Text copyable className="hub-long-text">{target.id}</Typography.Text>
            </Form.Item>
            <Form.Item
              name="name"
              label="设备名称"
              rules={[
                { required: true, whitespace: true, message: '请输入设备名称' },
                {
                  validator: (_, value) =>
                    new TextEncoder().encode(value?.trim()).length <= 240
                      ? Promise.resolve()
                      : Promise.reject(new Error('设备名称不能超过 240 字节')),
                },
              ]}
            >
              <Input maxLength={240} autoFocus />
            </Form.Item>
            <Space>
              <Button type="primary" htmlType="submit">保存名称</Button>
              <Button onClick={() => void generatePairingCode(target.id)}>重新配对</Button>
              <Button onClick={closeDetailAndRestore}>取消</Button>
            </Space>
          </Form>
          <Card size="small">
            <Flex align="center" justify="space-between" gap={12}>
              <Flex vertical gap={2}>
                <Typography.Text strong>自动更新已安装插件</Typography.Text>
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  开启后，插件发布新版本或设备上线同步清单时，自动为该设备推送最新正式版插件。
                </Typography.Text>
              </Flex>
              <Switch
                checked={target.autoUpdatePlugins !== false}
                onChange={(checked) =>
                  void action(async () => {
                    await api(`/devices/${encodeURIComponent(target.id)}/auto-update`, json('PUT', { autoUpdatePlugins: checked }));
                    notifySuccess(checked ? '已开启插件自动更新' : '已关闭插件自动更新');
                  })
                }
              />
            </Flex>
          </Card>
          <DeviceHealth
            device={target}
            unconfirmed={data!.runs.some((r) => r.deviceId === target.id && r.status === 'unconfirmed')}
          />
        </Flex>
      );
    }
    if (detail.kind === 'deviceUpdate') {
      const target = data!.devices.find((item) => item.id === detail.id);
      if (!target) return null;
      return <DeviceUpdate key={target.id} device={target} />;
    }
    if (detail.kind === 'pair') {
      return (
        <PairingGuidePanel
          pair={pair}
          devices={data!.devices}
          regenerating={regeneratingPair}
          onRegenerate={(deviceId) => void generatePairingCode(deviceId)}
        />
      );
    }
    if (detail.kind === 'plugin') {
      const existing = data!.plugins.find((plugin) => plugin.id === detail.id);
      if (!existing) return <Empty description="插件不存在" />;
      return (
        <PluginEditor
          key={detail.id}
          draft={existing.draft}
          save={(value) =>
            action(async () => {
              const manifest = { ...value, id: existing.id, description: value.description ?? '' };
              await api(`/plugins/${encodeURIComponent(manifest.id)}`, json('PUT', manifest));
              closeDetailAndRestore();
              notifySuccess('插件草稿已保存', { visibleOnPage: true });
            })
          }
        />
      );
    }
    if (detail.kind === 'publish') {
      return (
        <Publish
          key={detail.id ?? 'upload'}
          id={detail.id}
          published={async () => {
            closeDetailAndRestore();
            notifySuccess('插件已发布');
            await refresh();
          }}
        />
      );
    }
    if (detail.kind === 'convert') {
      return (
        <ConvertPlugin
          key={detail.id}
          id={detail.id}
          versions={data!.versions.filter((version) => version.pluginId === detail.id).map(({ version }) => version)}
        />
      );
    }
    if (detail.kind === 'task' && device) {
      return (
        <TaskEditor
          key={detail.task?.id ?? 'new'}
          data={data!}
          device={device}
          task={detail.task}
          save={(task) =>
            action(async () => {
              const release = data!.versions.find((v) => v.pluginId === task.pluginId && v.manifest.tasks.some((a) => a.id === task.actionId));
              if (release && device.installed[task.pluginId] !== release.version) {
                const hide = message.loading(`正在等待设备安装 ${release.manifest.name} ${release.version}`, 0);
                try {
                  await deliver(device, task.pluginId, release.version);
                } finally {
                  hide();
                }
              }
              await api(task.id ? `/tasks/${task.id}` : '/tasks', json(task.id ? 'PUT' : 'POST', task));
              closeDetailAndRestore();
              notifySuccess('任务已保存', { visibleOnPage: true });
            })
          }
        />
      );
    }
    if (run) {
      return (
        <>
          {eventError && <UnifiedErrorPanel error={eventError} />}
          <RunPanel
            key={run.id}
            run={run}
            events={events.filter((event) => event.runId === run.id)}
            device={data?.devices.find((d) => d.id === run.deviceId)}
            workflowIds={data?.workflowIds ?? []}
            showPreview={() => setPreview(data?.devices.find(({ id }) => id === run.deviceId))}
            onRerun={() => {
              const targetDev = data?.devices.find((row) => row.id === run.deviceId);
              if (data?.runs.some((r) => r.deviceId === run.deviceId && r.status === 'unconfirmed')) {
                void message.warning('该设备处于状态未知 · 待核实，核实前禁止重试。');
                return;
              }
              const installed = targetDev?.installed ?? {};
              const changed = run.items.filter((item) => item.version !== installed[item.pluginId]);
              const submit = () =>
                action(async () => {
                  const confirmedVersions = changed.length
                    ? Object.fromEntries(run.items.map((item) => [item.pluginId, installed[item.pluginId]]))
                    : undefined;
                  const started = await api<Run>(`/runs/${run.id}/rerun`, json('POST', { confirmedVersions }));
                  openDetailWithSnapshot({ kind: 'run', id: started.id });
                  notifySuccess('已提交重跑请求，等待设备确认');
                });
              if (!changed.length) {
                void submit();
                return;
              }
              if (changed.some((item) => !installed[item.pluginId])) {
                void message.warning('设备未安装所需插件，请先恢复原版本。');
                return;
              }
              modal.confirm({
                title: '插件版本已变化，使用设备当前版本重跑？',
                content: (
                  <>
                    <p>保留原执行次数和参数，按当前版本重新匹配任务入口。</p>
                    {changed.map((item, idx) => (
                      <p key={idx}>
                        {item.name}　{item.version} → {installed[item.pluginId]}
                      </p>
                    ))}
                  </>
                ),
                okText: '使用当前版本',
                cancelText: '取消',
                onOk: submit,
              });
            }}
            stop={(force) =>
              void action(async () => {
                await api(`/runs/${run.id}/stop${force ? '?force=1' : ''}`, { method: 'POST' });
                notifySuccess(force ? '已执行强制结束' : '已发送停止请求，等待设备确认');
              })
            }
          />
        </>
      );
    }
    return <Empty />;
  }

  const commandDialog = (
    <Modal
      open={commands}
      title="命令面板"
      footer={null}
      onCancel={() => setCommands(false)}
      destroyOnHidden
      className="hub-modal-scroll"
      afterClose={() => {
        setIndex(0);
        setQuery('');
      }}
    >
      <Input
        autoFocus
        value={query}
        placeholder="搜索页面、收藏、最近访问、插件与设备"
        onChange={(e) => {
          setQuery(e.target.value);
          setIndex(0);
        }}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing || !palette.length) return;
          if (e.key === 'Enter') choose(index);
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            const next = (index + (e.key === 'ArrowDown' ? 1 : -1) + palette.length) % palette.length;
            setIndex(next);
            document.getElementById('hub-command-' + next)?.scrollIntoView({ block: 'nearest' });
          }
        }}
      />
      <div style={{ overflowY: 'auto', maxHeight: '50vh', marginTop: 10 }}>
        {!palette.length && <HubEmptyState kind="no_match" title="没有匹配的命令" onResetFilters={() => setQuery('')} />}
        {palette.map((c, i) => (
          <Button
            block
            id={'hub-command-' + i}
            key={i}
            type={index === i ? 'default' : 'text'}
            onClick={() => choose(i)}
            style={{ justifyContent: 'space-between' }}
          >
            <Typography.Text ellipsis>{c.label}</Typography.Text>
            <Typography.Text type="secondary">{c.group}</Typography.Text>
          </Button>
        ))}
      </div>
    </Modal>
  );

  const pluginOptions = data.plugins.map((p) => ({ id: p.id, name: p.draft?.name || p.id }));

  const pluginDetails = details && <PluginDetails key={`details-${details.id}`} data={data} {...details} editor={!!editingWorkflow}
    close={() => setDetails(undefined)} refresh={refresh}
    upload={() => { setDetails(undefined); openDetailWithSnapshot({kind:'publish', id:details.id}); }} />;

  if (editingWorkflow) {
    return (
      <>
        {signIn}
        {commandDialog}
        <GlossaryModal open={glossaryOpen} onClose={() => setGlossaryOpen(false)} />
        {pluginDetails}
        <WorkflowEditor onUpstream={data.workflowIds.includes(workflowId) ? () => setDetails({id:workflowId,sync:true}) : undefined}
          updateAvailable={data.upstreamUpdates?.includes(workflowId)} workflows={data.workflowIds} plugins={pluginOptions} key={workflowId} id={workflowId} devices={data.devices} tasks={data.tasks} />
      </>
    );
  }

  const activeLogFilterCount = (activeOnly ? 1 : 0) + (logDevice ? 1 : 0) + (logStatus ? 1 : 0) + (filter ? 1 : 0);
  const filteredDeviceTasks = deviceTasks.filter((t) => matches(t.name, t.pluginId));

  return (
    <>
      {signIn}
      <div className="hub-workspace" data-theme={dark ? 'dark' : 'light'} data-density={compact ? 'compact' : 'standard'}>
        <ProLayout
          {...defaultSettings}
          colorPrimary={dark ? '#69c9aa' : '#176953'}
          layout="side"
          fixedHeader
          siderWidth={216}
          collapsed={siderCollapsed}
          onCollapse={setSiderCollapsed}
          title="AutoHub"
          logo={<BrandLogo size={24} />}
          locale="zh-CN"
          navTheme={dark ? 'realDark' : 'light'}
          location={{ pathname: page.path }}
          route={{ path: '/', routes: groupedRoutes }}
          menu={{ defaultOpenAll: true }}
          // Q11: Only show hover/focus tooltip when sidebar is collapsed, with pointerEvents none so it never blocks clicks.
          menuItemRender={(item, children) => {
            if (!item.path) return children;
            const link = (
              <Link aria-label={item.name} to={item.path}>
                <Space size={10}>{NAV_ICON_BY_PATH[item.path]}{children}</Space>
              </Link>
            );
            if (!siderCollapsed) return link;
            return (
              <Tooltip
                title={item.name}
                placement="right"
                trigger={['hover', 'focus']}
                styles={{ root: { pointerEvents: 'none' } }}
              >
                {link}
              </Tooltip>
            );
          }}
          actionsRender={() => [
            <IconActionButton
              key="commands"
              type="text"
              label="命令面板"
              tooltip="命令面板 (Ctrl / ⌘ + K)"
              icon={ACTION_ICONS.search}
              onClick={() => setCommands(true)}
            />,
            <IconActionButton
              key="glossary"
              type="text"
              label="术语表"
              tooltip="术语表"
              icon={ACTION_ICONS.help}
              onClick={() => setGlossaryOpen(true)}
            />,
            <Dropdown
              key="account"
              trigger={['click']}
              menu={{
                items: [
                  ...(favorites.length > 0
                    ? [
                        {
                          key: 'favorites',
                          label: `收藏（${favorites.length}）`,
                          icon: ACTION_ICONS.starFilled,
                          children: favorites.map((f) => ({
                            key: f.id,
                            label: f.label,
                            onClick: () => history.push(f.path),
                          })),
                        },
                      ]
                    : []),
                  ...(recentVisits.length > 1
                    ? [
                        {
                          key: 'recent',
                          label: '最近访问',
                          icon: <HistoryOutlined />,
                          children: [
                            ...recentVisits.map((r) => ({
                              key: r.id,
                              label: r.label,
                              onClick: () => history.push(r.path),
                            })),
                            { type: 'divider' as const },
                            {
                              key: 'clear-recent',
                              label: '清空最近访问',
                              onClick: () => {
                                const snapshot = recentVisits;
                                setRecentVisits(clearRecentVisits());
                                showUndo('已清空最近访问记录', () => {
                                  setRecentVisits(snapshot);
                                  try {
                                    localStorage.setItem('autohub-recent-visits-v1', JSON.stringify(snapshot));
                                  } catch {}
                                });
                              },
                            },
                          ],
                        },
                      ]
                    : []),
                  ...(favorites.length > 0 || recentVisits.length > 1 ? [{ type: 'divider' as const }] : []),
                  {
                    key: 'theme',
                    label: dark ? '切换浅色主题' : '切换深色主题',
                    icon: dark ? ACTION_ICONS.themeLight : ACTION_ICONS.themeDark,
                    onClick: changeTheme,
                  },
                  {
                    key: 'density',
                    label: compact ? '切换标准间距' : '切换紧凑间距',
                    icon: <ColumnHeightOutlined />,
                    onClick: () => setCompact(!compact),
                  },
                  { key: 'glossary', label: '术语表', icon: ACTION_ICONS.help, onClick: () => setGlossaryOpen(true) },
                  { type: 'divider' },
                  { key: 'logout', label: '退出登录', icon: <LogoutOutlined />, onClick: () => void logout() },
                ],
              }}
            >
              <Button type="text" aria-label="主题与账户菜单">•••</Button>
            </Dropdown>,
          ]}
        >
          {commandDialog}
          <GlossaryModal open={glossaryOpen} onClose={() => setGlossaryOpen(false)} />

          <PageContainer
            title={page.name}
            breadcrumbRender={false}
            extra={[
              <IconActionButton
                key="fav"
                type="text"
                label={isCurrentFavorite ? '取消收藏当前页面' : '收藏当前页面'}
                icon={isCurrentFavorite ? ACTION_ICONS.starFilled : ACTION_ICONS.star}
                onClick={toggleCurrentFavorite}
              />,
              ...(page.path === '/devices'
                ? [
                    <Button key="pair" type="primary" loading={regeneratingPair} onClick={() => void generatePairingCode()}>
                      配对设备
                    </Button>,
                  ]
                : page.path === '/plugins'
                  ? [
                      <VersionLibrary key="versions" versions={data.versions} refresh={refresh} openDraft={id=>history.push(editorPath(id))}/>,
                      <Button key="mfw-import" icon={ACTION_ICONS.import} onClick={() => setMfwImportOpen(true)}>
                        导入 MFW
                      </Button>,
                      <Button key="upload" icon={ACTION_ICONS.import} onClick={() => openDetailWithSnapshot({ kind: 'publish' })}>
                        上传 ZIP
                      </Button>,
                      <Button key="create" type="primary" icon={ACTION_ICONS.add} onClick={() => history.push(editorPath())}>
                        新建插件
                      </Button>,
                    ]
                  : []),
            ]}
          >
            <Flex vertical gap="middle">
              {/* Q08: Breadcrumb shown only when drilling into a detail view */}
              {detail && (
                <Breadcrumb
                  items={[
                    { title: <Link to="/">AutoHub</Link> },
                    { title: <a onClick={closeDetailAndRestore}>{page.name}</a> },
                    { title: heading },
                  ]}
                />
              )}

              {/* X08: Undo banner with expiry notice */}
              {undoBanner && (
                <Alert
                  type="info"
                  showIcon
                  title={undoBanner.label}
                  description="8 秒内可点击撤销恢复，超时后将无法自动撤回。"
                  action={
                    <Button
                      size="small"
                      type="primary"
                      icon={ACTION_ICONS.undo}
                      onClick={() => {
                        const fn = undoBanner.undo;
                        setUndoBanner(null);
                        fn();
                      }}
                    >
                      撤销
                    </Button>
                  }
                  closable
                  onClose={() => setUndoBanner(null)}
                />
              )}

              {/* X02 & F22: Aggregated error banner */}
              <ErrorAggregatorBanner
                errors={aggregatedErrors}
                onClearSource={(src) => setAggregatedErrors((prev) => clearErrorsBySource(prev, src))}
                onRetrySource={() => void refresh()}
              />

              {/* Search & page toolbar */}
              {page.path !== '/' &&
                page.path !== '/diagnostics' &&
                page.path !== '/notifications' &&
                page.path !== '/schedules' &&
                page.path !== '/orchestrations' &&
                page.path !== '/ai' &&
                (page.path !== '/plugins' || data.plugins.length > 0) && (
                  <Flex wrap align="center" justify="space-between" gap={10}>
                    {(page.path !== '/tasks' || deviceTasks.length > 0) && <Input.Search
                      allowClear
                      placeholder={`搜索${page.name}`}
                      aria-label={`搜索${page.name}`}
                      style={{ width: isNarrow ? '100%' : 245, maxWidth: '100%' }}
                      value={filter}
                      onChange={(e) => setFilter(e.target.value)}
                    />}
                    {page.path === '/tasks' && taskButtons}
                  </Flex>
                )}

              {/* / Overview Dashboard (R01-R15) */}
              {page.path === '/' && (
                <OverviewDashboard
                  data={data}
                  onOpenRun={(id) => openDetailWithSnapshot({ kind: 'run', id })}
                  onOpenDevice={(id) => openDetailWithSnapshot({ kind: 'device', id })}
                  onOpenPair={() => void generatePairingCode()}
                  onOpenPreview={(dev) => setPreview(dev)}
                  onManageTasks={(id) => {
                    handleSelectDevice(id);
                    history.push('/tasks');
                  }}
                  onOpenDeviceLogs={(id, st) => {
                    setLogDevice(id);
                    setLogStatus(st);
                    history.push('/logs');
                  }}
                  onStopRun={(r, force) =>
                    void action(async () => {
                      await api(`/runs/${r.id}/stop${force ? '?force=1' : ''}`, { method: 'POST' });
                      notifySuccess('已发送停止请求，等待设备确认');
                    })
                  }
                  onResetLogFilters={() => {
                    setLogDevice(undefined);
                    setLogStatus(undefined);
                  }}
                  onNotifyUndo={showUndo}
                />
              )}

              {/* /diagnostics Diagnostics & Performance & C12 Success Rate */}
              {page.path === '/diagnostics' && (
                <><ActivityCenter devices={data.devices} openRun={id=>openDetailWithSnapshot({kind:'run',id})} openDevice={id=>openDetailWithSnapshot({kind:'device',id})} openEditor={id=>history.push(editorPath(id))}/>
                <DiagnosticsCenter
                  data={data}
                  onOpenRun={(id) => openDetailWithSnapshot({ kind: 'run', id })}
                  onOpenDevice={(id) => openDetailWithSnapshot({ kind: 'device', id })}
                  onOpenPreview={(dev) => setPreview(dev)}
                /></>
              )}

              {/* /devices */}
              {page.path === '/devices' && (
                <>
                  <Flex wrap gap={10} align="center">
                    <Checkbox checked={onlineOnly} onChange={(e) => setOnlineOnly(e.target.checked)}>
                      仅在线设备
                    </Checkbox>
                    <Select
                      aria-label="按设备状态筛选"
                      style={{ width: 160 }}
                      value={deviceStateFilter}
                      onChange={setDeviceStateFilter}
                      options={[
                        { value: 'all', label: '全部状态' },
                        { value: 'online', label: '在线空闲' },
                        { value: 'busy', label: '执行中' },
                        { value: 'offline', label: '已离线' },
                        { value: 'unconfirmed', label: '断联待核实' },
                        { value: 'permission_issue', label: '权限异常' },
                        { value: 'unknown', label: '状态未知' },
                      ]}
                    />
                  </Flex>
                  {renderDevicesView()}
                </>
              )}

              {page.path === '/notifications' && <NotificationSettings />}
              {page.path === '/orchestrations' && <OrchestrationSettings devices={data.devices} versions={data.versions} />}
              {page.path === '/schedules' && <ScheduleSettings devices={data.devices} versions={data.versions} />}

              {/* /settings with X14 Notification Preferences + V01 Glossary + existing groups */}
              {page.path === '/settings' && (
                <>
                  {!settingsGroups.some(Boolean) && (
                    <HubEmptyState kind="no_match" title="没有匹配的设置项" onResetFilters={() => setFilter('')} />
                  )}
                  {settingsGroups.some(Boolean) && <Tabs
                    activeKey={settingsGroups[Number(settingsTab)] ? settingsTab : String(settingsGroups.indexOf(true))}
                    onChange={setSettingsTab}
                    items={[
                      { key: '0', label: '界面偏好', icon: NAV_ICONS.settings, children: (
                        <Card title="界面偏好与术语">
                      <Space wrap>
                        <Checkbox checked={compact} onChange={(e) => setCompact(e.target.checked)}>
                          紧凑布局
                        </Checkbox>
                        <Button icon={dark ? ACTION_ICONS.themeLight : ACTION_ICONS.themeDark} onClick={changeTheme}>{dark ? '切换到浅色主题' : '切换到深色主题'}</Button>
                        <Button icon={ACTION_ICONS.search} onClick={() => setCommands(true)}>命令面板</Button>
                        <Button icon={ACTION_ICONS.help} onClick={() => setGlossaryOpen(true)}>查看术语表</Button>
                      </Space>
                    </Card>
                      ) },
                      { key: '1', label: '消息提示', icon: NAV_ICONS.notifications, children: (
                        <Card title="通知与提示偏好">
                      <Flex vertical gap={12}>
                        <Flex align="center" justify="space-between" wrap gap={12}>
                          <span>精简成功提示</span>
                          <Switch
                            checked={notifPrefs.suppressRoutineSuccess}
                            onChange={(checked) => {
                              const next = { ...notifPrefs, suppressRoutineSuccess: checked };
                              setNotifPrefs(next);
                              saveNotificationPrefs(next);
                            }}
                          />
                        </Flex>
                        <Flex align="center" justify="space-between" wrap gap={12}>
                          <span>同时显示的提示数量（1–5）</span>
                          <InputNumber
                            min={1}
                            max={5}
                            value={notifPrefs.maxConcurrentToasts}
                            onChange={(val) => {
                              const next = { ...notifPrefs, maxConcurrentToasts: Number(val) || 2 };
                              setNotifPrefs(next);
                              saveNotificationPrefs(next);
                            }}
                          />
                        </Flex>
                      </Flex>
                    </Card>
                      ) },
                      { key: '2', label: '自动清理', icon: NAV_ICONS.logs, children: (
                        <RetentionSettings />
                      ) },
                      { key: '3', label: '项目备份', icon: NAV_ICONS.plugins, children: (
                        <ProjectBackup />
                      ) },
                      { key: '4', label: '配置备份', icon: NAV_ICONS.schedules, children: (
                        <BackupSettings />
                      ) },
                      { key: '5', label: '凭据与变量', icon: NAV_ICONS.settings, children: (
                        <SecretSettings />
                      ) },
                      { key: '6', label: '外部 API / MCP', icon: NAV_ICONS.ai, children: (
                        <ApiKeySettings />
                      ) }
                    ].filter((_, index) => settingsGroups[index])}
                  />}
                </>
              )}

              {page.path === '/ai' && <AISettings />}

              {/* /plugins with S02 guided empty state */}
              {page.path === '/plugins' &&
                (data.plugins.length === 0 ? (
                  <HubEmptyState
                    kind="first_use"
                    title="尚未创建或导入插件"
                    description="从右上角新建插件或上传 ZIP 文件。"
                  />
                ) : (
                  <ProTable<WorkspaceData['plugins'][number]>
                    rowKey="id"
                    search={false}
                    options={false}
                    pagination={false}
                    dataSource={data.plugins.filter((p) => matches(p.id, p.draft.name))}
                    locale={{
                      emptyText: <HubEmptyState kind="no_match" onResetFilters={() => setFilter('')} />,
                    }}
                    scroll={{ x: 660 }}
                    columns={[
                      { title: '插件', dataIndex: ['draft', 'name'], render: (_, item) => <Flex align="center" gap={4}>
                        <Typography.Link className="hub-long-text" onClick={() => setDetails({id:item.id,sync:false})}>{item.draft.name}</Typography.Link>
                        {data.upstreamUpdates?.includes(item.id) && <Button size="small" type="text" title="有上游更新" icon={<UpstreamIcon />} onClick={() => setDetails({id:item.id,sync:true})}/>}
                      </Flex> },
                      { title: '草稿版本', dataIndex: ['draft', 'version'] },
                      {
                        title: '已发布版本',
                        render: (_, item) => data.versions.find((version) => version.pluginId === item.id)?.version ?? '—',
                      },
                      {
                        title: '已安装设备',
                        render: (_, item) => {
                          const installed = data.devices.filter((d) => d.installed[item.id]);
                          return (
                            <Tooltip title={installed.map((d) => `${d.name} · ${d.installed[item.id]}`).join('，')}>
                              {installed.length} 台
                            </Tooltip>
                          );
                        },
                      },
                      {
                        title: '操作',
                        valueType: 'option',
                        width: 190,
                        render: (_, item) => {
                          const published = data.versions.find((version) => version.pluginId === item.id);
                          const hasWorkflow = data.workflowIds?.includes(item.id);
                          const exportPublished = () =>
                            published &&
                            void action(async () => {
                              await downloadFile(
                                `/plugins/${encodeURIComponent(item.id)}/versions/${encodeURIComponent(published.version)}/download`,
                                `${item.id}-${published.version}.zip`,
                              );
                              notifySuccess(`已导出 ${item.draft.name} v${published.version}`);
                            });
                          const exportDraft = () =>
                            void action(async () => {
                              await downloadFile(`${workflowPath(item.id)}/export`, `${item.id}-${item.draft.version || 'draft'}-draft.zip`);
                              notifySuccess(`已导出「${item.draft.name}」草稿 ZIP`);
                            });
                          const moreItems = [
                            ...(published && !hasWorkflow
                              ? [
                                  {
                                    key: 'convert',
                                    label: '转为节点草稿',
                                    onClick: () => openDetailWithSnapshot({ kind: 'convert', id: item.id }),
                                  },
                                ]
                              : []),
                            ...(published
                              ? [{ key: 'export-pub', label: `导出已发布版本 (v${published.version})`, onClick: exportPublished }]
                              : []),
                            ...(hasWorkflow
                              ? [{ key: 'export-draft', label: '导出草稿 ZIP', onClick: exportDraft }]
                              : []),
                            { type: 'divider' as const },
                            {
                              key: 'delete',
                              label: '删除',
                              danger: true,
                              onClick: () =>
                                modal.confirm({
                                  title: `删除全局插件「${item.draft.name}」？`,
                                  content: '将永久删除草稿、资源和全部发布版本，执行记录保留。此操作不可撤销。',
                                  okText: '确认删除',
                                  okButtonProps: { danger: true },
                                  cancelText: '取消',
                                  onOk: () =>
                                    action(async () => {
                                      await api('/plugins/' + encodeURIComponent(item.id), { method: 'DELETE' });
                                      notifySuccess('插件已删除', { visibleOnPage: true });
                                    }),
                                }),
                            },
                          ];
                          return [
                            ...(published
                              ? [
                                  <Button
                                    key="run"
                                    type="link"
                                    onClick={() => setPluginRunDrawer({ open: true, pluginId: item.id, deviceId: device?.id })}
                                  >
                                    运行
                                  </Button>,
                                ]
                              : []),
                            hasWorkflow ? (
                              <Button key="edit" type="link" onClick={() => history.push(editorPath(item.id))}>节点编辑</Button>
                            ) : (
                              <Button key="edit" type="link" onClick={() => openDetailWithSnapshot({ kind: 'plugin', id: item.id })}>编辑草稿</Button>
                            ),
                            <Button key="distribute" type="link" disabled={!published} onClick={() => openDetailWithSnapshot({ kind: 'distribute', id: item.id })}>
                              分发
                            </Button>,
                            <Dropdown key="more" trigger={['click']} menu={{ items: moreItems }}>
                              <Button type="link">更多</Button>
                            </Dropdown>,
                          ];
                        },
                      },
                    ]}
                  />
                ))}

              {/* /tasks with S02, S03, S05, S06, S08, Z02, Z05 */}
              {page.path === '/tasks' && (
                <>
                  {/* Only surface safety-critical unconfirmed block as an Alert banner; routine disabled reasons live on the button Tooltip */}
                  {held && (
                    <Alert
                      showIcon
                      type="warning"
                      title="设备状态待核实，已暂停新任务与重试"
                      action={<Link to="/logs">查看执行记录</Link>}
                    />
                  )}

                  {/* S08: Batch toolbar when >= 1 task selected */}
                  {runnable.length > 0 && (
                    <Card size="small">
                      <Flex wrap align="center" justify="space-between" gap={8}>
                        <Typography.Text strong>已选 {runnable.length} 项任务</Typography.Text>
                        <Space wrap size={8}>
                          <Button
                            size="small"
                            disabled={data.devices.length <= 1}
                            onClick={() => {
                              setBatchCopyTargets([]);
                              setBatchCopyOpen(true);
                            }}
                          >
                            批量复制
                          </Button>
                          <Button size="small" danger icon={ACTION_ICONS.delete} onClick={handleBatchDeleteTasks}>
                            批量删除
                          </Button>
                          <Button size="small" onClick={() => select([])}>取消选择</Button>
                        </Space>
                      </Flex>
                    </Card>
                  )}

                  {/* S02 & S03: Crisp empty states without verbose copy */}
                  {!device ? (
                    <HubEmptyState
                      kind="first_use"
                      title="请先配对设备"
                      description=" "
                      primaryAction={<Link to="/devices"><Button type="primary">前往设备管理</Button></Link>}
                    />
                  ) : !data.versions.length ? (
                    <HubEmptyState
                      kind="first_use"
                      title="暂无可用插件"
                      description=" "
                      primaryAction={<Link to="/plugins"><Button type="primary">前往插件中心</Button></Link>}
                    />
                  ) : deviceTasks.length === 0 ? (
                    <HubEmptyState
                      kind="first_use"
                      title="暂无任务"
                      description=" "
                    />
                  ) : filteredDeviceTasks.length === 0 ? (
                    <HubEmptyState kind="no_match" onResetFilters={() => setFilter('')} />
                  ) : isNarrow ? (
                    <>
                      <div className="hub-card-list">
                        {filteredDeviceTasks.map((task) => {
                          const checked = selected.includes(task.id);
                          const isEnabled = task.enabled !== false;
                          return (
                            <div key={task.id} className="hub-mobile-card" style={{ opacity: isEnabled ? 1 : 0.6 }}>
                              <div className="hub-mobile-card-head">
                                <Checkbox
                                  checked={checked}
                                  onChange={(e) =>
                                    select((prev) =>
                                      e.target.checked ? [...prev, task.id] : prev.filter((id) => id !== task.id),
                                    )
                                  }
                                >
                                  <strong className="hub-long-text">{task.name}</strong>
                                </Checkbox>
                                <Space size={6}>
                                  <Switch size="small" checked={isEnabled} onChange={(v) => void toggleTaskEnabled(task, v)} />
                                  <Tag>{task.configuration.count} 次</Tag>
                                </Space>
                              </div>
                              <MetaText value={`插件：${task.pluginId}${task.configuration.rows?.length ? ` · ${task.configuration.rows.length} 组参数` : ''}`} />
                              <div className="hub-mobile-card-actions">
                                <Button
                                  size="small"
                                  type="primary"
                                  disabled={!device || !online(device) || inProgress || held}
                                  onClick={() =>
                                    void action(async () => {
                                      const started = await api<Run>('/runs', json('POST', { deviceId: task.deviceId, taskIds: [task.id] }));
                                      openDetailWithSnapshot({ kind: 'run', id: started.id });
                                      notifySuccess(`已发送「${task.name}」执行请求`);
                                    })
                                  }
                                >
                                  执行
                                </Button>
                                <Button size="small" onClick={() => openDetailWithSnapshot({ kind: 'task', task })}>编辑</Button>
                                <Popconfirm
                                  title={`删除「${task.name}」？`}
                                  description="执行记录会保留。"
                                  onConfirm={() => action(() => api(`/tasks/${task.id}`, { method: 'DELETE' }))}
                                >
                                  <Button size="small" danger>删除</Button>
                                </Popconfirm>
                              </div>
                            </div>
                          );
                        })}
                      </div>
                      {/* Z05: Sticky bottom action bar avoiding safe-area & not covering last row */}
                      {runnable.length > 0 && (
                        <>
                          <div className="hub-bottom-spacer" />
                          <div className="hub-sticky-bar">
                            <Typography.Text strong>已选 {runnable.length} 项</Typography.Text>
                            <Space size={8}>
                              <Button size="small" onClick={() => select([])}>清空</Button>
                              <Button size="small" type="primary" disabled={!!reason} onClick={() => void submitSelectedRuns()}>
                                {debug ? '调试' : '执行'}
                              </Button>
                            </Space>
                          </div>
                        </>
                      )}
                    </>
                  ) : (
                    <ProTable<Task>
                      rowKey="id"
                      search={false}
                      options={false}
                      pagination={false}
                      tableAlertRender={false}
                      dataSource={filteredDeviceTasks}
                      scroll={{ x: 640 }}
                      rowSelection={{
                        selectedRowKeys: runnable.map(({ id }) => id),
                        onChange: (keys) => select(keys.map(String)),
                      }}
                      columns={[
                        {
                          title: '启用',
                          width: 68,
                          render: (_, task) => (
                            <Switch
                              size="small"
                              checked={task.enabled !== false}
                              onChange={(v) => void toggleTaskEnabled(task, v)}
                            />
                          ),
                        },
                        {
                          title: '任务',
                          dataIndex: 'name',
                          render: (_, task) => (
                            <span className="hub-long-text" style={{ opacity: task.enabled === false ? 0.5 : 1 }}>
                              {task.name}
                            </span>
                          ),
                        },
                        { title: '插件', dataIndex: 'pluginId' },
                        {
                          title: '执行规模',
                          render: (_, task) => {
                            const rows = task.configuration.rows?.length || 1;
                            return `${rows > 1 ? `${rows} 组 × ` : ''}${task.configuration.count} 次`;
                          },
                        },
                        {
                          title: '操作',
                          valueType: 'option',
                          width: 190,
                          render: (_, task) => [
                            <Button
                              key="run"
                              type="link"
                              disabled={!device || !online(device) || inProgress || held}
                              onClick={() =>
                                void action(async () => {
                                  const started = await api<Run>('/runs', json('POST', { deviceId: task.deviceId, taskIds: [task.id] }));
                                  openDetailWithSnapshot({ kind: 'run', id: started.id });
                                  notifySuccess(`已发送「${task.name}」执行请求，等待设备确认`);
                                })
                              }
                            >
                              执行
                            </Button>,
                            <Button key="edit" type="link" onClick={() => openDetailWithSnapshot({ kind: 'task', task })}>编辑</Button>,
                            <Dropdown
                              key="more"
                              trigger={['click']}
                              menu={{
                                items: [
                                  {
                                    key: 'copy',
                                    label: '复制到其他设备',
                                    disabled: data.devices.length <= 1,
                                    onClick: () => {
                                      setCopyingTask(task);
                                      setCopyTargets([]);
                                    },
                                  },
                                  { type: 'divider' },
                                  {
                                    key: 'delete',
                                    label: '删除',
                                    danger: true,
                                    onClick: () =>
                                      modal.confirm({
                                        title: `删除「${task.name}」？`,
                                        content: '执行记录会保留。',
                                        okText: '删除',
                                        okButtonProps: { danger: true },
                                        cancelText: '取消',
                                        onOk: () => action(() => api(`/tasks/${task.id}`, { method: 'DELETE' })),
                                      }),
                                  },
                                ],
                              }}
                            >
                              <Button type="link">更多</Button>
                            </Dropdown>,
                          ],
                        },
                      ]}
                    />
                  )}
                </>
              )}

              {/* /logs with S11, S13, S15, Z02, Z03 */}
              {page.path === '/logs' && (
                <>
                  {isNarrow ? (
                    <Flex justify="space-between" align="center" gap={8} wrap>
                      <Button icon={ACTION_ICONS.filter} onClick={() => setMobileFilterOpen(true)}>
                        筛选{activeLogFilterCount > 0 ? `（${activeLogFilterCount}）` : ''}
                      </Button>
                      <Space size={8}>
                        <Button danger size="small" disabled={!activeRunsList.length} onClick={() => setBatchStopOpen(true)}>
                          批量停止
                        </Button>
                        {activeLogFilterCount > 0 && (
                          <Button
                            size="small"
                            onClick={() => {
                              setActiveOnly(false);
                              setFilter('');
                              setLogDevice(undefined);
                              setLogStatus(undefined);
                            }}
                          >
                            重置
                          </Button>
                        )}
                      </Space>
                    </Flex>
                  ) : (
                    <Flex wrap gap="small" align="center" style={{ marginBottom: 4 }}>
                      <Checkbox
                        checked={activeOnly}
                        onChange={(e) => {
                          setActiveOnly(e.target.checked);
                          setLogStatus(undefined);
                        }}
                      >
                        仅未结束
                      </Checkbox>
                      <Select
                        allowClear
                        placeholder="按设备筛选"
                        style={{ width: 200 }}
                        value={logDevice}
                        onChange={setLogDevice}
                        options={data.devices.map((d) => ({ value: d.id, label: d.name }))}
                      />
                      <Select
                        allowClear
                        placeholder="按状态筛选"
                        style={{ width: 170 }}
                        value={logStatus}
                        onChange={(value) => {
                          setActiveOnly(false);
                          setLogStatus(value);
                        }}
                        options={[
                          { value: 'waiting', label: '排队中' },
                          { value: 'unconfirmed', label: '状态未知 · 待核实' },
                          { value: 'stopping', label: '停止请求中' },
                          { value: 'running', label: '执行中' },
                          { value: 'queued', label: '等待设备确认' },
                          { value: 'done', label: '已完成' },
                          { value: 'failed', label: '执行失败' },
                          { value: 'stopped', label: '已停止' },
                        ]}
                      />
                      {/* S13: Scoped batch stop modal with per-device feedback and no auto force-stop */}
                      <Button danger icon={ACTION_ICONS.stop} disabled={!activeRunsList.length} onClick={() => setBatchStopOpen(true)}>
                        批量停止（{activeRunsList.length}）
                      </Button>
                      <Button
                        disabled={!activeLogFilterCount}
                        onClick={() => {
                          setActiveOnly(false);
                          setFilter('');
                          setLogDevice(undefined);
                          setLogStatus(undefined);
                        }}
                      >
                        重置筛选
                      </Button>
                      <Dropdown
                        menu={{
                          items: [
                            {
                              key: 'clear',
                              danger: true,
                              disabled: !!logFailure || !finishedIDs.length,
                              label: '清理当前页已结束记录',
                              onClick: () =>
                                modal.confirm({
                                  title: `清理当前页中的 ${finishedIDs.length} 条已结束记录？`,
                                  content: '仅删除当前页中已确认的终态记录及其日志和失败截图。此操作无法撤销。',
                                  okText: '确认清理',
                                  okButtonProps: { danger: true },
                                  cancelText: '取消',
                                  onOk: () =>
                                    action(async () => {
                                      const result = await api<{ deleted: number }>('/runs', json('DELETE', { ids: finishedIDs }));
                                      notifySuccess(`已清理 ${result.deleted} 条执行记录`);
                                    }),
                                }),
                            },
                          ],
                        }}
                      >
                        <Button>更多操作</Button>
                      </Dropdown>
                    </Flex>
                  )}

                  {logFailure && <UnifiedErrorPanel error={logFailure} onRetry={() => refreshHistory.current()} />}

                  {isNarrow ? (
                    visibleRuns.length === 0 && !logFailure && logResult?.key === logKey ? (
                      <HubEmptyState
                        kind={activeLogFilterCount > 0 ? 'no_match' : 'no_records'}
                        onResetFilters={
                          activeLogFilterCount > 0
                            ? () => {
                                setActiveOnly(false);
                                setFilter('');
                                setLogDevice(undefined);
                                setLogStatus(undefined);
                              }
                            : undefined
                        }
                      />
                    ) : (
                      <Flex vertical gap={10}>
                        <div className="hub-card-list">
                          {visibleRuns.map((item) => (
                            <div key={item.id} className="hub-mobile-card">
                              <div className="hub-mobile-card-head">
                                <strong className="hub-long-text">
                                  {item.items.length > 1 ? `${item.items[0]?.name}等 ${item.items.length} 项` : item.items[0]?.name}
                                </strong>
                                <StatusTag kind="run" status={item.status} short />
                              </div>
                              <MetaText value={`${data.devices.find((d) => d.id === item.deviceId)?.name ?? item.deviceId.slice(0, 8)} · ${displayTime(item.createdAt)}`} />
                              <Progress
                                percent={item.progress}
                                size="small"
                                status={item.status === 'failed' ? 'exception' : item.status === 'running' || item.status === 'stopping' ? 'active' : undefined}
                                format={(p) => ((item.status === 'running' || item.status === 'stopping') && !p ? '进行中' : `${p}%`)}
                              />
                              <div className="hub-mobile-card-actions">
                                <Button size="small" type="primary" onClick={() => { setViewedRun(item); openDetailWithSnapshot({ kind: 'run', id: item.id }); }}>
                                  查看日志
                                </Button>
                                {!active(item) && (
                                  <Popconfirm
                                    title="删除此条执行记录？"
                                    okText="删除"
                                    okButtonProps={{ danger: true }}
                                    onConfirm={() => action(() => api(`/runs/${item.id}`, { method: 'DELETE' }))}
                                  >
                                    <Button size="small" danger>删除</Button>
                                  </Popconfirm>
                                )}
                              </div>
                            </div>
                          ))}
                        </div>
                        <Pagination
                          size="small"
                          current={logPage}
                          pageSize={logSize}
                          total={logResult?.total ?? 0}
                          onChange={(p, size) => {
                            setLogPage(p);
                            setLogSize(size);
                          }}
                        />
                      </Flex>
                    )
                  ) : (
                    <ProTable<Run>
                      loading={!logFailure && logResult?.key !== logKey}
                      pagination={{
                        current: logPage,
                        pageSize: logSize,
                        total: logResult?.total ?? 0,
                        showSizeChanger: true,
                        pageSizeOptions: [10, 25, 50, 100],
                        onChange: (p, size) => {
                          setLogPage(p);
                          setLogSize(size);
                        },
                      }}
                      rowKey="id"
                      search={false}
                      options={false}
                      dataSource={visibleRuns}
                      locale={{
                        emptyText: (
                          <HubEmptyState
                            kind={activeLogFilterCount > 0 ? 'no_match' : 'no_records'}
                            onResetFilters={
                              activeLogFilterCount > 0
                                ? () => {
                                    setActiveOnly(false);
                                    setFilter('');
                                    setLogDevice(undefined);
                                    setLogStatus(undefined);
                                  }
                                : undefined
                            }
                          />
                        ),
                      }}
                      scroll={{ x: 700 }}
                      columns={[
                        {
                          title: '设备',
                          render: (_, item) => data.devices.find((d) => d.id === item.deviceId)?.name ?? item.deviceId.slice(0, 8),
                        },
                        {
                          title: '任务批次',
                          render: (_, item) => (
                            <span className="hub-long-text">
                              {item.items.length > 1 ? `${item.items[0]?.name}等 ${item.items.length} 项` : item.items[0]?.name}
                            </span>
                          ),
                        },
                        { title: '状态', render: (_, item) => <StatusTag kind="run" status={item.status} short /> },
                        {
                          title: '进度',
                          render: (_, item) => (
                            <Progress
                              percent={item.progress}
                              size="small"
                              status={item.status === 'failed' ? 'exception' : item.status === 'running' || item.status === 'stopping' ? 'active' : undefined}
                              format={(p) => ((item.status === 'running' || item.status === 'stopping') && !p ? '进行中' : `${p}%`)}
                            />
                          ),
                        },
                        { title: '启动时间', render: (_, item) => displayTime(item.createdAt) },
                        {
                          title: '操作',
                          valueType: 'option',
                          render: (_, item) => [
                            <Button
                              key="log"
                              type="link"
                              onClick={() => {
                                setViewedRun(item);
                                openDetailWithSnapshot({ kind: 'run', id: item.id });
                              }}
                            >
                              日志
                            </Button>,
                            !active(item) && (
                              <Popconfirm
                                key="del"
                                title="删除此条执行记录？"
                                okText="删除"
                                okButtonProps={{ danger: true }}
                                onConfirm={() => action(() => api(`/runs/${item.id}`, { method: 'DELETE' }))}
                              >
                                <Button type="link" danger>删除</Button>
                              </Popconfirm>
                            ),
                          ],
                        },
                      ]}
                    />
                  )}

                  {/* Z03: Mobile Filter Drawer */}
                  <MobileFilterDrawer
                    open={mobileFilterOpen}
                    activeCount={activeLogFilterCount}
                    onApply={() => setMobileFilterOpen(false)}
                    onCancel={() => setMobileFilterOpen(false)}
                    onReset={() => {
                      setActiveOnly(false);
                      setLogDevice(undefined);
                      setLogStatus(undefined);
                      setFilter('');
                      setMobileFilterOpen(false);
                    }}
                  >
                    <Checkbox
                      checked={activeOnly}
                      onChange={(e) => {
                        setActiveOnly(e.target.checked);
                        setLogStatus(undefined);
                      }}
                    >
                      仅未结束任务
                    </Checkbox>
                    <Select
                      allowClear
                      placeholder="按设备筛选"
                      style={{ width: '100%' }}
                      value={logDevice}
                      onChange={setLogDevice}
                      options={data.devices.map((d) => ({ value: d.id, label: d.name }))}
                    />
                    <Select
                      allowClear
                      placeholder="按状态筛选"
                      style={{ width: '100%' }}
                      value={logStatus}
                      onChange={(value) => {
                        setActiveOnly(false);
                        setLogStatus(value);
                      }}
                      options={[
                        { value: 'waiting', label: '排队中' },
                        { value: 'unconfirmed', label: '状态未知 · 待核实' },
                        { value: 'stopping', label: '停止请求中' },
                        { value: 'running', label: '执行中' },
                        { value: 'queued', label: '等待设备确认' },
                        { value: 'done', label: '已完成' },
                        { value: 'failed', label: '执行失败' },
                        { value: 'stopped', label: '已停止' },
                      ]}
                    />
                  </MobileFilterDrawer>
                </>
              )}
            </Flex>

            {preview && <DevicePreview key={preview.id} device={preview.id} name={preview.name} close={() => setPreview(undefined)} />}
            <Drawer open={!!detail} title={heading} size={540} destroyOnHidden onClose={closeDetailAndRestore}>
              {drawer()}
            </Drawer>

            {/* S06: Pre-execution preview modal */}
            <RunPreviewModal
              open={runPreviewOpen}
              device={device}
              tasks={runTargets}
              data={data}
              debug={debug}
              enqueue={inProgress && !debug}
              loading={runGuard.busy}
              onConfirm={() => void submitSelectedRuns()}
              onCancel={() => setRunPreviewOpen(false)}
            />

            {/* S13: Scoped Batch Stop modal */}
            <BatchStopModal
              open={batchStopOpen}
              runs={activeRunsList}
              devices={data.devices}
              onStopOne={async (id) => {
                await api(`/runs/${id}/stop`, { method: 'POST' });
              }}
              onClose={() => {
                setBatchStopOpen(false);
                refreshHistory.current();
                void refresh();
              }}
            />

            {/* Single task copy modal */}
            <Modal
              open={!!copyingTask}
              title={`复制任务「${copyingTask?.name ?? ''}」到其他设备`}
              okText="确认复制"
              okButtonProps={{ disabled: copyTargets.length === 0 }}
              onCancel={() => setCopyingTask(undefined)}
              onOk={() =>
                copyingTask &&
                void action(async () => {
                  const res = await api<{ copied: number; skipped?: string[] }>(
                    `/tasks/${copyingTask.id}/copy`,
                    json('POST', { deviceIds: copyTargets }),
                  );
                  setCopyingTask(undefined);
                  if (res.skipped?.length) void message.warning(`已复制到 ${res.copied} 台设备，跳过：${res.skipped.join('；')}`);
                  else notifySuccess(`已复制到 ${res.copied} 台设备`);
                })
              }
            >
              <Flex vertical gap="small">
                <Typography.Text type="secondary">
                  将完整复制任务名称、执行次数与初始流程变量（目标设备需已安装对应插件）。
                </Typography.Text>
                <Select
                  mode="multiple"
                  placeholder="选择一台或多台目标设备"
                  value={copyTargets}
                  onChange={setCopyTargets}
                  options={data.devices.filter((d) => d.id !== copyingTask?.deviceId).map((d) => ({ value: d.id, label: d.name }))}
                />
              </Flex>
            </Modal>

            {/* S08: Batch copy tasks modal */}
            <Modal
              open={batchCopyOpen}
              title={`批量复制 ${runnable.length} 项任务到其他设备`}
              okText="确认批量复制"
              okButtonProps={{ disabled: batchCopyTargets.length === 0 }}
              onCancel={() => setBatchCopyOpen(false)}
              onOk={() => void handleBatchCopyTasks()}
            >
              <Flex vertical gap="small">
                <Typography.Text type="secondary">
                  将逐项复制所选任务的参数与配置，部分设备未安装对应插件时会自动跳过并逐项反馈。
                </Typography.Text>
                <Select
                  mode="multiple"
                  placeholder="选择目标设备"
                  value={batchCopyTargets}
                  onChange={setBatchCopyTargets}
                  options={data.devices.filter((d) => d.id !== device?.id).map((d) => ({ value: d.id, label: d.name }))}
                />
              </Flex>
            </Modal>
          </PageContainer>
        </ProLayout>
        {!globalAiOpen && (
          <button
            type="button"
            className="ai-global-fab"
            aria-label="AI 流程助手"
            title="AI 流程助手（可拖动位置）"
            style={{ left: aiFabPos.x, top: aiFabPos.y }}
            onPointerDown={(e) => {
              aiFabSuppressClickRef.current = false;
              aiFabDragRef.current = {
                startX: e.clientX,
                startY: e.clientY,
                origX: aiFabPos.x,
                origY: aiFabPos.y,
                moved: false,
              };
            }}
            onPointerMove={(e) => {
              const drag = aiFabDragRef.current;
              if (!drag) return;
              const dx = e.clientX - drag.startX;
              const dy = e.clientY - drag.startY;
              const threshold = e.pointerType === 'touch' ? 12 : 5;
              if (!drag.moved && Math.hypot(dx, dy) < threshold) return;
              if (!drag.moved) {
                drag.moved = true;
                aiFabSuppressClickRef.current = true;
                try { e.currentTarget.setPointerCapture(e.pointerId); } catch { /* ignore */ }
              }
              const bottomPad = window.innerWidth <= 767 ? 128 : 56;
              const nx = Math.max(12, Math.min(window.innerWidth - 56, drag.origX + dx));
              const ny = Math.max(12, Math.min(window.innerHeight - bottomPad, drag.origY + dy));
              setAiFabPos({ x: nx, y: ny });
            }}
            onPointerUp={(e) => {
              const drag = aiFabDragRef.current;
              aiFabDragRef.current = null;
              if (e.currentTarget.hasPointerCapture(e.pointerId)) {
                try { e.currentTarget.releasePointerCapture(e.pointerId); } catch { /* ignore */ }
              }
              if (drag?.moved) {
                const bottomPad = window.innerWidth <= 767 ? 128 : 56;
                const nx = Math.max(12, Math.min(window.innerWidth - 56, drag.origX + (e.clientX - drag.startX)));
                const ny = Math.max(12, Math.min(window.innerHeight - bottomPad, drag.origY + (e.clientY - drag.startY)));
                try { localStorage.setItem('autohub:ai-fab-pos', JSON.stringify({ x: nx, y: ny })); } catch { /* ignore */ }
              }
            }}
            onPointerCancel={(e) => {
              aiFabDragRef.current = null;
              if (e.currentTarget.hasPointerCapture(e.pointerId)) {
                try { e.currentTarget.releasePointerCapture(e.pointerId); } catch { /* ignore */ }
              }
            }}
            onClick={() => {
              if (aiFabSuppressClickRef.current) {
                aiFabSuppressClickRef.current = false;
                return;
              }
              setGlobalAiOpen(true);
              setGlobalAiNotice('');
            }}
          >
            <Badge dot={Boolean(globalAiNotice)} size="small">
              <RobotOutlined style={{ fontSize: 20, color: '#fff' }} />
            </Badge>
          </button>
        )}
        <AIAssistModal
          open={globalAiOpen}
          docked={false}
          onBackground={setGlobalAiNotice}
          pluginId=""
          plugins={pluginOptions}
          saved={false}
          revision={0}
          onResources={() => {}}
          graph={{ manifest: { id: '', name: '', version: '0.1.0', description: '', tasks: [] }, nodes: [] }}
          devices={data.devices}
          onClose={() => setGlobalAiOpen(false)}
          onApply={() => {}}
        />
        <MfwImportDrawer
          open={mfwImportOpen}
          onClose={() => setMfwImportOpen(false)}
          onReady={(res, goal, displayMode) => {
            setMfwImportOpen(false);
            void refresh();
            const qs = new URLSearchParams({
              mfwImport: res.importToken,
              mfwGoal: goal,
              mfwDisplay: displayMode,
              mfwName: res.name || res.pluginId,
            });
            const base = editorPath(res.pluginId);
            history.push(`${base}${base.includes('?') ? '&' : '?'}${qs.toString()}`);
          }}
        />
        {pluginDetails}
        <PluginRunDrawer
          open={pluginRunDrawer.open}
          onClose={() => setPluginRunDrawer({ open: false })}
          versions={latestVersions(data)}
          devices={data.devices}
          existingTasks={data.tasks}
          initialPluginId={pluginRunDrawer.pluginId}
          initialDeviceId={pluginRunDrawer.deviceId}
          onRunStarted={(started) => {
            void refresh();
            openDetailWithSnapshot({ kind: 'run', id: started.id });
          }}
          onTasksSaved={async () => {
            await refresh();
          }}
        />
      </div>
    </>
  );
}

export default function Workspace() {
  const [compact, setCompact] = useState(() => localStorage.getItem('autohub-density') === 'compact');
  useEffect(() => {
    const density = compact ? 'compact' : 'standard';
    localStorage.setItem('autohub-density', density);
    document.documentElement.dataset.density = density;
  }, [compact]);
  const [dark, setDark] = useState(() => localStorage.getItem('autohub-theme') === 'dark');
  useEffect(() => {
    const mode = dark ? 'dark' : 'light';
    localStorage.setItem('autohub-theme', mode);
    document.documentElement.dataset.theme = mode;
    document.documentElement.style.colorScheme = mode;
    document.body.style.backgroundColor = dark ? '#111514' : '#f5f7f6';
  }, [dark]);
  return (
    <ConfigProvider
      locale={zhCN}
      componentSize={compact ? 'small' : 'middle'}
      theme={{
        token: {
          colorPrimary: dark ? '#69c9aa' : '#176953',
          borderRadius: 8,
        },
        algorithm: dark ? theme.darkAlgorithm : theme.defaultAlgorithm,
      }}
    >
      <App>
        <Manager
          compact={compact}
          setCompact={setCompact}
          dark={dark}
          changeTheme={() => setDark((value) => !value)}
        />
      </App>
    </ConfigProvider>
  );
}
