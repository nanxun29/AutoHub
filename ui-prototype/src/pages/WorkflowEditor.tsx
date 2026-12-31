import { CloudDownloadOutlined as UpstreamIcon } from '@ant-design/icons';
import { RightOutlined, EllipsisOutlined, BugOutlined, SaveOutlined, HistoryOutlined, PlayCircleOutlined, RollbackOutlined, AppstoreOutlined, ApartmentOutlined, ArrowDownOutlined, ArrowUpOutlined, DeleteOutlined, EyeOutlined, ArrowLeftOutlined, ArrowRightOutlined, CloseOutlined, SettingOutlined, UnorderedListOutlined, PictureOutlined, UndoOutlined, RedoOutlined, FullscreenOutlined, FullscreenExitOutlined, QuestionCircleOutlined, MinusOutlined, AimOutlined, PlusOutlined, ReloadOutlined, StopOutlined, ThunderboltOutlined, UploadOutlined } from '@ant-design/icons';
import {
  ApiOutlined, BulbOutlined, DownloadOutlined, ClearOutlined, SafetyCertificateOutlined, AndroidOutlined, BlockOutlined, BranchesOutlined, CheckCircleOutlined,
  CodeOutlined, DeploymentUnitOutlined, DragOutlined, FieldTimeOutlined,
  FontSizeOutlined, HighlightOutlined, InteractionOutlined, KeyOutlined, NodeIndexOutlined,
  PauseCircleOutlined, PoweroffOutlined, QrcodeOutlined, RobotOutlined, ScanOutlined, SelectOutlined,
  SearchOutlined, SwapOutlined, ZoomInOutlined,
} from '@ant-design/icons';
import { arrange, box, vacant, type Point } from './workflowLayout';
import LauncherPicker from './LauncherPicker';
import { history } from '@umijs/max';
import {
  Background, ViewportPortal, MarkerType, MiniMap, Panel, SelectionMode, useReactFlow, useViewport, Handle, Position, ReactFlow, useUpdateNodeInternals,
  type Connection, type Edge, type Node, type NodeProps, type OnNodesChange, type ReactFlowInstance, type Viewport,
} from '@xyflow/react';
import '@xyflow/react/dist/style.css';
import {canvasKey,readMemory,saveMemory} from './canvasMemory';
import OCRPreviewPanel from "./OCRPreviewPanel";
import { Alert, App, Grid, Button, Card, Dropdown, Empty, Modal, Flex, Form, Image, Input, InputNumber, Pagination, Popconfirm, Progress, Segmented, Select, Space, Spin, Switch, Tooltip, Popover, Tag, Typography, Upload, theme } from 'antd';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import DebugControls from './DebugControls';
import TemplateRegression from './TemplateRegression';
import DevicePreview from './DevicePreview';
import type {RecordedGesture} from './PreviewTimeline';
import { compactRunEvents } from './runLogs';
import { APIError, api, online, downloadFile, gzipJson, json, type RunEvent, displayTime, statusLabel, type Action, type Device, type Manifest, type Run, type Task } from '../api';
import { uploadFileChunked } from '../chunkedUpload';
import { WorkflowCapture, describeCoordinates, type CaptureKind, type CoordinateSelection, type RelativePosition } from './WorkflowCapture';
import { WorkflowJSON } from './WorkflowJSON';
import {traceForCanvas,type TracePoint} from './flowAnalysis';
import FlowAnalysisPanel from './FlowAnalysisPanel';
import { workflowEdgeTypes, type CanvasLink } from './WorkflowLink';
import { Field, RecognitionFields, VectorInputs, modelKind, recognitionLabels, templatesFor, usesRecognition,
  type ModelKind, type RecognitionSpec, type WorkflowModel } from './WorkflowRecognition';
import './WorkflowEditor.css';
import type { Receiver } from './NotificationSettings';
import AIAssistModal from './AIAssistModal';
import { AIActFields, DefaultsFields, HttpRequestFields, SetVariableFields, SharedVarFields, SubflowCallFields, WebViewFields, type AIActSpec, type HttpRequestSpec, type SharedVarSpec, type SubflowCallSpec, type SubflowSummary, type VariableSpec, type WebViewSpec, type WorkflowDefaults } from './WorkflowAuxPanels';

type ActionType = 'VerifyChange' | 'DoNothing' | 'Sleep' | 'Click' | 'LongPress' | 'Swipe' | 'MultiSwipe' | 'ClickKey' | 'InputText' | 'TypeKeys' | 'StartApp' | 'RestoreApp' | 'StopApp' | 'InstallApp' | 'UninstallApp' | 'ClearAppData' | 'CheckAppInstalled' | 'StopTask' | 'WaitForOperator' | 'NotifyQR' | 'AIAct' | 'SetVariable' | 'WakeUp' | 'ScreenOff' | 'ClearInput' | 'HttpRequest' | 'WebView' | 'SharedVar' | 'CallSubflow';
type InterventionSpec = { mode: 'manual' | 'code' | 'qr'; prompt?: string; receiverId?: string; seconds: number; wait?: boolean; region?: number[]; saveAs?: string; autoInput?: boolean };
const operators = { eq:'等于', ne:'不等于', contains:'包含', regex:'正则匹配', gt:'>', ge:'≥', lt:'<', le:'≤' };
type SwitchCase = { target?: string; op?: keyof typeof operators; value?: string; spec?: RecognitionSpec };
const newCase = (result: boolean): SwitchCase => result ? {op:'eq',value:''} : {spec:{recognition:'OCR'}};
const caseLabel = (c: SwitchCase, i: number) => `Case ${i+1} · ${c.spec ? recognitionLabels[c.spec.recognition] : operators[c.op!] + ' ' + (c.value ?? '')}`;
type LinkType = `case-${number}` | 'next' | 'onMiss' | 'onError' | 'body';
type Policy = { verify?:boolean; mode: 'listener' | 'condition' | 'step' | 'conditions' | 'result'; cases?: SwitchCase[]; miss: 'skip' | 'branch' | 'stop'; onMiss?: string;
  attempts: number; backoffMaxMs?: number; intervalMs: number; timeoutMs: number; maxHits: number; cooldownMs: number };
const policyDefaults = (mode: Policy['mode']): Policy => ({
  mode, miss: mode === 'condition' ? 'branch' : 'skip', attempts: mode === 'listener' ? 0 : 1,
  intervalMs: mode === 'listener' ? 0 : 300, timeoutMs: 0, maxHits: 0, cooldownMs: 0,
});
const listener = (step: Partial<Step>) => step.policy?.mode === 'listener';
function nextLabel(step: Step) {
  if (step.loop) return '完成';
  if (step.policy && (listener(step) || step.policy.miss !== 'skip')) return '命中';
  return '下一步';
}
type SwipeTrack = { begin?: number[]; end?: number[]; starting?: number; duration?: number };
type LoopSpec = {
  mode: 'count' | 'recognition' | 'screen';
  limit?: number;
  body?: string;
  condition?: RecognitionSpec;
  compare?: 'match' | 'miss';
  swipe?: string;
  region?: RelativePosition;
};

type InstallSource = {
  source: 'url' | 'asset'; url?: string; asset?: string; sha256?: string;
  headers?: Record<string,string>; retries?: number; timeoutSeconds?: number;
};
const launchDefaults = { foregroundMs: 15000, intervalMs: 300, retries: 2, skipForeground: true };
type Step = RecognitionSpec & {
  launch?: typeof launchDefaults;
  verifyMs?: number;
  install?: InstallSource;
  id: string;
  label: string;
  x: number;
  y: number;
  action: ActionType;
  next?: string;
  nextBranches?: string[];
  jumpBack?: string[];
  errorJumpBack?: boolean;
  postDelay?: number;
  onError?: string;
  returnTo?: string;
  breakLoop?: boolean;
  loop?: LoopSpec;
  policy?: Policy;
  intervention?: InterventionSpec;
  ai?: AIActSpec;
  variable?: VariableSpec;
  http?: HttpRequestSpec;
  webview?: WebViewSpec;
  sharedVar?: SharedVarSpec;
  subflow?: SubflowCallSpec;
  saveAs?: string;
  saveRegex?: string;
  note?: string;
  group?: string;
  target?: number[];
  begin?: number[];
  end?: number[];
  duration?: number;
  durationMax?: number;
  disabled?: boolean;
  hooks?:{before?:string;after?:string;failure?:string;checkpoint?:boolean};
  stableMs?:number;
  timeout?: number;
  package?: string;
  keyCodes?: number[];
  inputText?: string;
  swipes?: SwipeTrack[];
  coordinates?: Record<string, RelativePosition>;
};

type SubflowDef = {
  id: string;
  name: string;
  description?: string;
  entry: string;
  nodes: Step[];
  viewport?: Viewport;
};

type Resource = { name: string; width: number; height: number };
export type Draft = { manifest: Manifest; nodes: Step[]; subflows?: SubflowDef[]; agentFiles?: Record<string, string>; revision: number; images: Resource[]; models: WorkflowModel[]; viewport?: Viewport; defaults?: WorkflowDefaults; taskDefaults?: Record<string, WorkflowDefaults> };
type WorkflowGraph = Pick<Draft, 'manifest' | 'nodes' | 'subflows' | 'defaults' | 'taskDefaults'>;
type HistoryEntry = WorkflowGraph & { viewport?: Viewport };
type CanvasNode = Node<{ step: Step; entry: boolean; elapsed?:number; breaks: string[]; current: boolean; subflowInfo?: { name: string; count: number }; subflowExit?: boolean }, 'workflowStep'>;

const actionLabels: Record<ActionType, string> = {
  InstallApp: '安装应用', UninstallApp: '卸载应用', ClearAppData: '清除应用数据', CheckAppInstalled: '检查应用已安装',
  VerifyChange:'验证画面或前台', DoNothing: '空操作', Sleep: '等待', StartApp: '打开应用', RestoreApp:'恢复应用到前台', StopApp: '关闭应用', Click: '点击', LongPress: '长按', Swipe: '滑动',
  MultiSwipe: '多段滑动', ClickKey: '按键', InputText: '输入文本', TypeKeys: '逐键输入', WebView: 'WebView DOM', SharedVar: '跨设备共享变量', CallSubflow: '调用子流程', StopTask: '停止当前任务', WaitForOperator: '等待人工处理', NotifyQR: '推送登录二维码', AIAct: 'AI 视觉操作', SetVariable: '设置变量', WakeUp: '亮屏解锁', ScreenOff: '息屏锁屏', ClearInput: '清空输入框', HttpRequest: 'HTTP 请求',
};
const keyPresets = [
  { value: 4, label: '返回 (4)' }, { value: 3, label: '主页 (3)' }, { value: 187, label: '多任务 (187)' },
  { value: 66, label: '回车 (66)' }, { value: 67, label: '退格删除 (67)' }, { value: 26, label: '电源 (26)' },
  { value: 24, label: '音量+ (24)' }, { value: 25, label: '音量- (25)' },
];
const optionsFor = <T extends string>(labels: Record<T, string>) =>
  (Object.keys(labels) as T[]).map((value) => ({ value, label: labels[value] }));
const actionIcons: Record<ActionType, typeof AimOutlined> = {
  InstallApp: DownloadOutlined, UninstallApp: DeleteOutlined, ClearAppData: ClearOutlined, CheckAppInstalled: SafetyCertificateOutlined,
  VerifyChange:CheckCircleOutlined, DoNothing: MinusOutlined, Sleep: FieldTimeOutlined, StartApp: AndroidOutlined, RestoreApp: AndroidOutlined, StopApp: PoweroffOutlined, Click: AimOutlined,
  LongPress: FieldTimeOutlined, Swipe: DragOutlined, MultiSwipe: SwapOutlined, ClickKey: KeyOutlined,
  InputText: FontSizeOutlined, TypeKeys: KeyOutlined, WebView: CodeOutlined, SharedVar: ApiOutlined, CallSubflow: ApartmentOutlined, StopTask: StopOutlined, WaitForOperator: PauseCircleOutlined, NotifyQR: QrcodeOutlined, AIAct: RobotOutlined, SetVariable: CodeOutlined, WakeUp: BulbOutlined, ScreenOff: PoweroffOutlined, ClearInput: ClearOutlined, HttpRequest: ApiOutlined,
};
const recognitionIcons: Record<RecognitionSpec['recognition'], typeof AimOutlined> = {
  DirectHit: CheckCircleOutlined, ColorMatch: HighlightOutlined, TemplateMatch: PictureOutlined, OCR: ScanOutlined,
  FeatureMatch: ZoomInOutlined, NeuralNetworkClassify: DeploymentUnitOutlined, NeuralNetworkDetect: SelectOutlined,
  AndroidWidget: BlockOutlined, And: NodeIndexOutlined, Or: BranchesOutlined, Custom: CodeOutlined,
};

const appTestHints: Partial<Record<ActionType, string>> = {
  InstallApp: '在设备的 AutoHub 设置 → 测试应用中导入单个 APK。已安装时尝试保留数据覆盖安装。',
  UninstallApp: '卸载当前用户的测试应用并删除数据，无法恢复。应用不存在时跳过。',
  ClearAppData: '清除当前用户的应用数据，包括登录状态、设置和本地文件，无法恢复。',
  CheckAppInstalled: '检查当前用户是否已安装此测试应用。未安装时动作失败。',
};
const usesPackage = (action: ActionType) => action === 'StartApp' || action === 'RestoreApp' || action === 'StopApp' || !!appTestHints[action];

function actionDefaults(action: ActionType): Partial<Step> {
  return { action, launch:action==='StartApp'?{...launchDefaults}:undefined, verifyMs:undefined,
    ...(action==='VerifyChange'?{package:undefined}:{}), install: undefined, inputText: undefined, duration: action === 'Sleep' ? 1000 : undefined, durationMax: undefined,
    ai: action === 'AIAct' ? { prompt: '', maxSteps: 3 } : undefined,
    variable: action === 'SetVariable' ? { name: '', value: '', op: 'set' } : undefined,
    http: action === 'HttpRequest' ? { method: 'GET', url: '', timeoutSeconds: 15 } : undefined,
    webview: action === 'WebView' ? { op: 'click' } : undefined,
    sharedVar: action === 'SharedVar' ? { op: 'get', key: '' } : undefined,
    subflow: action === 'CallSubflow' ? { subflowId: '' } : undefined,
    intervention: action === 'WaitForOperator' || action === 'NotifyQR'
      ? { mode: action === 'NotifyQR' ? 'qr' : 'manual', seconds: 180 } : undefined };
}

type Preset = Partial<Step> & { label: string };
const actions = optionsFor(actionLabels).map(({ value, label }): Preset => ({ ...actionDefaults(value), label }));
const recognition = optionsFor(recognitionLabels).map(({ value, label }): Preset => ({
  recognition: value, label, ...(value === 'Custom' ? { customRecognition: 'CheckIsAndroid' } : {}),
}));
const palette: { group: string; items: Preset[] }[] = [
  { group: '动作', items: actions.filter(item => !appTestHints[item.action!] && item.action !== 'CallSubflow') },
  { group: '应用测试', items: actions.filter(item => appTestHints[item.action!]) },
  { group: '识别', items: recognition },
  { group: '组合', items: [
    { label: '识字并点击', recognition: 'OCR', action: 'Click' },
    { label: '查找控件并点击', recognition: 'AndroidWidget', action: 'Click' },
  ] },
  { group: '流程', items: [
    { label: '调用子流程', recognition: 'DirectHit', action: 'CallSubflow', subflow: { subflowId: '' } },
    { label: '多路分支 Switch', policy: {...policyDefaults('condition'),mode:'conditions',cases:[newCase(false),newCase(false)]}, recognition:'DirectHit', action:'DoNothing' },
    { label: '全局监听', policy: policyDefaults('listener'), recognition: 'AndroidWidget', action: 'DoNothing' },
    { label: '条件判断', policy: policyDefaults('condition'), recognition: 'AndroidWidget', action: 'DoNothing' },
    { label: '循环', loop: { mode: 'count', limit: 3 } }] },
];

function NodeLibrary({locked, choose, drag}: {
  locked: boolean;
  choose: (item: Preset) => void;
  drag?: (item?: Preset) => void;
}) {
  const [category,setCategory] = useState('全部');
  const [query,setQuery] = useState('');
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
  const groups = palette.filter(({group}) => category === '全部' || category === group)
    .map(({group,items}) => ({group, items: items.filter(item => {
      if (!drag && listener(item)) return false;
      const keywords = [group, item.label, item.recognition, item.action,
        item.recognition && recognitionLabels[item.recognition],
        item.action && actionLabels[item.action],
        item.recognition === 'AndroidWidget' && '控件识别',
        item.recognition === 'TemplateMatch' && '图片匹配 模板 PNG',
        item.recognition === 'OCR' && '文字识别 识字',
        item.policy && '流程控制', item.action === 'StopTask' && '结束']
        .filter(Boolean).join(' ').toLowerCase();
      return terms.every(term => keywords.includes(term));
    })})).filter(({items}) => items.length);
  const only = groups.length === 1 && groups[0].items.length === 1 ? groups[0].items[0] : undefined;
  return <Flex vertical gap="small">
    <Input prefix={<SearchOutlined />} allowClear aria-label="搜索节点库" placeholder="搜索节点或类型"
      value={query} onChange={e => setQuery(e.target.value)}
      onPressEnter={e => {
        if (only && !locked && !e.nativeEvent.isComposing) { e.preventDefault(); choose(only); }
      }} />
    <Flex wrap gap={4} role="group" aria-label="节点分类">
      {['全部', ...palette.map(({group}) => group)].map(name =>
        <Button key={name} size="small" aria-label={name} aria-pressed={category === name}
          type={category === name ? 'primary' : 'text'} onClick={() => setCategory(name)}>{name}</Button>)}
    </Flex>
    <div className="workflow-palette" key={category + ':' + query}>
      {!groups.length && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="没有匹配的节点">
        <Button type="link" onClick={()=>{setQuery('');setCategory('全部');}}>清除筛选</Button>
      </Empty>}
      {groups.map(({group, items}) => <section key={group}>
        <Typography.Text type="secondary">{group}</Typography.Text>
        <div>{items.map(item => {
          const Icon = presetIcon(item);
          return <Button type="text" key={item.label} disabled={locked} icon={<Icon />} title={item.label}
            draggable={!!drag && !locked} onDragStart={e => { drag?.(item); e.dataTransfer.setData('text/plain', item.label); }}
            onDragEnd={() => drag?.()} onClick={() => choose(item)}>{item.label}</Button>;
        })}</div>
      </section>)}
    </div>
  </Flex>;
}

function presetIcon(item: Partial<Step>) {
  if (item.policy) return listener(item) ? EyeOutlined : BranchesOutlined;
  if (item.loop) return ReloadOutlined;
  if (item.recognition && item.recognition !== 'DirectHit') {
    if (item.action === 'Click') return InteractionOutlined;
    return recognitionIcons[item.recognition];
  }
  return item.action ? actionIcons[item.action] : recognitionIcons.DirectHit;
}

const nodeName = (step: Step) => step.label.trim() || step.id;
const isLinkType = (value?: string | null): value is LinkType => /^case-\d+$/.test(value ?? '') || value === 'next' || value === 'onMiss' || value === 'onError' || value === 'body';
const nextNodes = (step: Step) => step.next ? [step.next, ...(step.nextBranches ?? [])] : [];
const assignNext = ([next, ...rest]: string[]): Partial<Step> => ({ next, nextBranches: rest.length ? rest : undefined });
const linkId = (source: string, port: string, target: string, input?: string | null) => JSON.stringify([source, port, target, input ?? null]);

function loopOwners(nodes: Step[]) {
  const owners = new Map<string, string>();
  const byId = new Map(nodes.map(n => [n.id, n]));
  for (const n of nodes) {
    if (!n.loop?.body) continue;
    for (const id of downstream(byId, n.loop.body, false)) owners.set(id, n.id);
  }
  return owners;
}

// A removed body connection also detaches returns that depended on that connection.
function detachReturns(previous: Step[], nodes: Step[]) {
  if (!nodes.some(n => n.returnTo)) return nodes;
  const before = loopOwners(previous);
  const after = loopOwners(nodes);
  return nodes.map(n => n.returnTo && before.get(n.id) === n.returnTo && !after.has(n.id)
    ? { ...n, returnTo: undefined, breakLoop: undefined } : n);
}

// Incomplete loops are allowed in drafts. Reject connections that contradict known ownership.
function loopConflict(nodes: Step[]) {
  const owners = new Map<string, string>();
  const byId = new Map(nodes.map(n => [n.id, n]));
  for (const n of nodes) {
    if (!n.loop?.body) continue;
    for (const id of downstream(byId, n.loop.body, false)) {
      const member = byId.get(id);
      if (owners.has(id)) return '两个循环不能共用同一个节点';
      if (member?.action === 'StopTask') return '循环体内不能停止任务，请连接本轮结束';
      owners.set(id, n.id);
    }
  }
  for (const n of nodes) {
    let owner = owners.get(n.id);
    for (let depth = 1; owner; depth++, owner = owners.get(owner)) {
      if (depth > 5) return '循环最多嵌套五层';
    }
    if (n.returnTo && owners.get(n.id) !== n.returnTo) return '请先连接循环体，再返回所属循环';
    for (const target of [...nextNodes(n), n.onError, n.policy?.onMiss, ...(n.policy?.cases ?? []).map(c=>c.target)]) {
      if (target && owners.has(target) && owners.get(target) !== owners.get(n.id)) return '外部节点必须通过循环入口进入循环体';
    }
  }
}

function optionFor(node: Step, index: number) {
  const Icon = presetIcon(node);
  const kind = node.loop ? '循环' : node.action !== 'DoNothing' ? actionLabels[node.action] : recognitionLabels[node.recognition];
  return { value: node.id, label: <Space size={5}><Icon />{nodeName(node)}<Typography.Text type="secondary">{kind} #{index+1}</Typography.Text></Space> };
}

function canLink(nodes: Step[], source: string, target: string) {
  const from = nodes.find(({ id }) => id === source);
  return !!from && nodes.some(n => n.id === target && !listener(n)) && !reaches(nodes, target, source);
}

function reaches(nodes: Step[], source: string, target: string) {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  return downstream(byId, source).has(target);
}

function downstream(byId: Map<string, Step>, source: string, includeChildren = true) {
  const visited = new Set<string>();
  const pending = [source];
  while (pending.length) {
    const id = pending.pop()!;
    if (visited.has(id)) continue;
    visited.add(id);
    const node = byId.get(id);
    if (node) pending.push(...nextNodes(node));
    for (const c of node?.policy?.cases ?? []) if (c.target) pending.push(c.target);
    if (node?.policy?.onMiss) pending.push(node.policy.onMiss);
    if (node?.onError) pending.push(node.onError);
    if (includeChildren && node?.loop?.body) pending.push(node.loop.body);
  }
  return visited;
}

export const workflowPath = (id: string) => `/plugins/${encodeURIComponent(id)}/workflow`;
export const editorPath = (id?: string) => id ? `/plugin-editor?id=${encodeURIComponent(id)}` : '/plugin-editor';
const imagePath = (id: string, name: string) => `${workflowPath(id)}/images?name=${encodeURIComponent(name)}`;

function initialDraft(): Draft {
  return {
    manifest: { id: '', name: '', version: '1.0.0', description: '', tasks: [{ id: 'main', name: '主任务', entry: 'Start' }] },
    nodes: [{ id: 'Start', label: '开始', recognition: 'DirectHit', action: 'DoNothing', x: 30, y: 60 }],
    revision: 0,
    images: [],
    models: [],
  };
}

const StepNode = memo(function StepNode({ id, data: { step, entry, elapsed, breaks, current, subflowInfo, subflowExit }, selected, isConnectable }: NodeProps<CanvasNode>) {
  const terminal = step.action === 'StopTask';
  const isSubflowCall = step.action === 'CallSubflow';
  const app = usesPackage(step.action);
  const vision = step.recognition !== 'DirectHit';
  const kind = isSubflowCall ? 'vision' : app ? 'app' : terminal || step.action === 'DoNothing' && !vision ? 'flow' : step.action === 'DoNothing' ? 'vision' : 'input';
  const Icon = presetIcon(step);
  const showNext = !terminal || !!step.next;
  const showError = !terminal || !!step.onError;
  const updateInternals = useUpdateNodeInternals();
  useEffect(() => updateInternals(id), [id, showNext, showError, step.policy?.cases?.length, step.policy?.miss, entry, step.loop?.mode, updateInternals]);
  return <div className={`workflow-step workflow-step-${kind}${isSubflowCall ? ' workflow-step-subflow' : ''}${current ? " workflow-step-current" : ""}${selected ? ' workflow-step-selected' : ''}`}>
    {!listener(step) && <Handle type="target" position={Position.Left} aria-label={`${nodeName(step)} · 接入连线`} isConnectable={isConnectable} />}
    <Flex gap={6} align="center" className="workflow-step-heading">
      <span className="workflow-step-icon"><Icon /></span>
      <Typography.Text strong ellipsis className="workflow-step-title" title={nodeName(step)}>{nodeName(step)}</Typography.Text>
      {breaks.length > 0 && <Tooltip title={breaks.join('、')}><span aria-label="已设置断点" className="node-breakpoint" /></Tooltip>}
      {listener(step) && <Tag color="purple">全局</Tag>}
      {entry && <Tag color="blue">入口</Tag>}
      {isSubflowCall && <Tag color="purple">子流程</Tag>}
      {subflowExit && <Tag color="cyan">返回调用处</Tag>}
      {elapsed!==undefined&&<Tag color="cyan">{elapsed} ms</Tag>}
      {step.disabled&&<Tag>停用</Tag>}
      {!step.disabled&&!step.loop&&!step.policy&&!isSubflowCall&&step.action==='DoNothing'&&step.recognition==='DirectHit'&&!entry&&<Tag color="orange">空节点</Tag>}
      {terminal && <Tag>结束</Tag>}
    </Flex>
    {step.policy?.cases ? <>
      <Typography.Text className="workflow-step-summary">{step.policy.mode === 'result' ? 'OCR 结果' : '多条件匹配'}</Typography.Text>
      {step.policy.cases.map((c,i) => <div key={i} className="workflow-step-port">
        <Typography.Text ellipsis style={{maxWidth:'100%'}} title={caseLabel(c,i)}>{caseLabel(c,i)}</Typography.Text>
        <Handle type="source" id={`case-${i}`} position={Position.Right} aria-label={`Case ${i+1}`} isConnectable={isConnectable}/>
      </div>)}
      <div className="workflow-step-port">Default · 默认
        <Handle type="source" id="onMiss" position={Position.Right} aria-label="默认分支" isConnectable={isConnectable}/>
      </div>
    </> : <>
    {step.loop ? <>
      <Typography.Text className="workflow-step-summary"><strong>{{ count: '固定次数', recognition: '识别退出', screen: '画面无变化' }[step.loop.mode]}</strong></Typography.Text>
      <div className="workflow-step-port workflow-step-return">本轮结束
        <Handle id="return" type="target" position={Position.Left} aria-label="本轮结束" isConnectable={isConnectable} />
      </div>
      <div className="workflow-step-port">循环体
        <Handle id="body" type="source" position={Position.Right} aria-label="循环体" isConnectable={isConnectable} />
      </div>
    </> : <>
      {step.disabled && <Tag style={{ alignSelf: 'flex-start', marginBottom: 4 }}>已禁用（跳过）</Tag>}
      {(step.group || step.note) && <Flex gap={4} wrap style={{ marginBottom: 4 }}>
        {step.group && <Tag color="geekblue" style={{ margin: 0 }}>{step.group}</Tag>}
        {step.note && <Tooltip title={step.note}><Tag style={{ margin: 0 }}>备注</Tag></Tooltip>}
      </Flex>}
      <Typography.Text className="workflow-step-summary" style={step.disabled ? { opacity: 0.55, textDecoration: 'line-through' } : undefined}>
        动作 <strong>{actionLabels[step.action]}</strong>
        {isSubflowCall && (subflowInfo ? ` · ${subflowInfo.name} (${subflowInfo.count})` : ' · 未绑定')}
        {step.action === 'Sleep' && ` ${((step.duration ?? 1000) / 1000).toFixed(step.duration && step.duration % 1000 ? 1 : 0)}${step.durationMax && step.durationMax > (step.duration ?? 1000) ? `–${(step.durationMax / 1000).toFixed(step.durationMax % 1000 ? 1 : 0)}` : ''} 秒`}
        {step.action === 'AIAct' && step.ai?.prompt && ` · ${step.ai.prompt.slice(0, 14)}${step.ai.prompt.length > 14 ? '…' : ''}`}
        {step.action === 'SetVariable' && step.variable?.name && ` · ${step.variable.name}${step.variable.op === 'inc' ? ' +=' : ' ='} ${step.variable.value ?? (step.variable.op === 'inc' ? '1' : '')}`}
        {step.action === 'HttpRequest' && step.http?.url && ` · ${step.http.method ?? 'GET'}`}
        {appTestHints[step.action] && step.package && <span title={step.package}> · {step.package}</span>}
      </Typography.Text>
      {isSubflowCall && subflowInfo && (
        <Typography.Text type="secondary" style={{ fontSize: 11 }}>双击进入子画布</Typography.Text>
      )}
      {!step.disabled && !isSubflowCall && <Typography.Text className="workflow-step-summary">识别 <strong>{recognitionLabels[step.recognition]}</strong></Typography.Text>}
    </>}
    {step.policy?.miss === 'branch' && <div className="workflow-step-port">未命中
      <Handle type="source" id="onMiss" position={Position.Right} aria-label="未命中" isConnectable={isConnectable} />
    </div>}
    <div className="workflow-step-port" hidden={!showNext}>{nextLabel(step)}
      <Handle type="source" id="next" position={Position.Right} aria-label={nextLabel(step)} isConnectable={isConnectable && !terminal} />
    </div>
    <div className="workflow-step-port workflow-step-error" hidden={!showError}>异常
      <Handle type="source" id="onError" position={Position.Right} aria-label="异常" isConnectable={isConnectable && !terminal} />
    </div>
    </>}
  </div>;
});

const nodeTypes = { workflowStep: StepNode };

function TimeInput({ label, placeholder, value, onChange }: {
  label: string; placeholder: string; value?: number; onChange: (value?: number) => void;
}) {
  return <Field label={`${label}（毫秒）`}><InputNumber aria-label={label} placeholder={placeholder} min={0} max={60000} precision={0}
    value={value ?? null} onChange={(next) => onChange(next ?? undefined)} /></Field>;
}

function InterventionFields({ action, value, update }: { action: ActionType; value?: InterventionSpec; update: (value: InterventionSpec) => void }) {
  const qr = action === 'NotifyQR';
  const config = value ?? { mode: qr ? 'qr' : 'manual', seconds: 180 };
  const [receivers, setReceivers] = useState<Receiver[]>([]);
  const [loadError, setLoadError] = useState(false);
  useEffect(() => {
    const abort = new AbortController();
    void api<Receiver[]>('/notifications', { signal: abort.signal }).then(setReceivers).catch(() => { if (!abort.signal.aborted) setLoadError(true); });
    return () => abort.abort();
  }, []);
  const options = receivers.map((r) => ({ value: r.id, label: `${r.name}（${r.transport === 'webhook' ? 'Webhook' : r.transport === 'clawbot' ? '微信 ClawBot' : 'WebSocket'}）` }));
  if (config.receiverId && !options.some((r) => r.value === config.receiverId)) options.push({ value: config.receiverId, label: '现有接收端（未找到）' });
  return <>
    <Field label={qr ? '推送后' : '处理方式'}>
      {qr ? <Select value={config.wait ? 'wait' : 'next'} onChange={(v) => update({ ...config, wait: v === 'wait' })}
        options={[{ value: 'next', label: 'AutoHub 接受通知后继续' }, { value: 'wait', label: '等待用户确认继续' }]} />
        : <Select value={config.mode} onChange={(mode) => update({ ...config, mode })}
          options={[{ value: 'manual', label: '手动操作后确认' }, { value: 'code', label: '人工提交验证码' }]} />}
    </Field>
    <Field label="人工处理提示（支持 {{变量}}）"><Input value={config.prompt ?? ''} maxLength={350} onChange={(e) => update({ ...config, prompt: e.target.value })} /></Field>
    {!qr && config.mode === 'code' && <>
      <Field label="验证码存入变量名（可选，同时自动写入 last_code）">
        <Input placeholder="例如 sms_code（后续可用 {{sms_code}} 或 {{sms_code[0]}}）" value={config.saveAs ?? ''}
          onChange={(e) => update({ ...config, saveAs: e.target.value.trim() || undefined })} />
      </Field>
      <Field label="收到验证码后立即输入到当前焦点框">
        <Switch checked={config.autoInput !== false} checkedChildren="自动输入" unCheckedChildren="仅存变量"
          onChange={(checked) => update({ ...config, autoInput: checked ? undefined : false })} />
      </Field>
    </>}
    <Field label={qr ? '通知接收端（必选）' : '通知接收端（可选）'}><Select allowClear={!qr} value={config.receiverId} options={options}
      placeholder={loadError ? '无法加载接收端' : '在「通知接收端」配置'} onChange={(receiverId) => update({ ...config, receiverId })} /></Field>
    <Field label="有效期（秒）"><InputNumber min={30} max={600} precision={0} value={config.seconds} onChange={(seconds) => update({ ...config, seconds: seconds ?? 180 })} /></Field>
    {qr && <Field label="识别范围（可选，0–100%）">
      <div style={{ display: 'grid', gridTemplateColumns: 'repeat(2, 1fr)', gap: 6 }}>
        {['左', '上', '宽', '高'].map((label, i) => <InputNumber key={label} aria-label={`二维码区域${label}`} min={0} max={100}
          precision={1} addonBefore={label} value={config.region ? config.region[i] * 100 : undefined} onChange={(v) => {
            const region = [...(config.region ?? [0, 0, 1, 1])]; region[i] = (v ?? 0) / 100; update({ ...config, region });
          }} />)}
      </div>
      {config.region && <Button size="small" onClick={() => update({ ...config, region: undefined })}>恢复全屏识别</Button>}
    </Field>}
  </>;
}

function InstallFields({value, models, onChange}: {
  value?: InstallSource; models: WorkflowModel[]; onChange: (value?: InstallSource)=>void;
}) {
  const patch = (change: Partial<InstallSource>) => value && onChange({...value,...change});
  const headers = Object.entries(value?.headers ?? {});
  const replaceHeaders = (rows: string[][]) => patch({headers:Object.fromEntries(rows)});
  return <>
    <Field label="安装来源"><Select aria-label="安装来源" value={value?.source ?? 'local'}
      options={[{value:'local',label:'设备本地 APK'},{value:'url',label:'远程 URL'},{value:'asset',label:'插件资源'}]}
      onChange={source=>onChange(source==='local' ? undefined : source==='url' ? {source,timeoutSeconds:120,retries:2} : {source:'asset'})}/></Field>
    {value?.source==='url' && <>
      <Field label="APK 下载直链"><Input aria-label="APK 下载直链" placeholder="https://example.com/app.apk" value={value.url}
        onChange={e=>patch({url:e.target.value.trim()})}/></Field>
      <Typography.Paragraph type="secondary">不跟随重定向。HTTP 需 SHA256 且不支持请求头。地址和请求头将写入草稿及插件包，请勿填写长期密钥。</Typography.Paragraph>
      <Flex gap={8}>
        <Field label="超时（秒）"><InputNumber aria-label="超时秒数" min={1} max={600} precision={0} value={value.timeoutSeconds ?? 120}
          onChange={n=>patch({timeoutSeconds:n ?? 120})}/></Field>
        <Field label="重试次数"><InputNumber aria-label="重试次数" min={0} max={5} precision={0} value={value.retries ?? 0}
          onChange={n=>patch({retries:n ?? 0})}/></Field>
      </Flex>
      <Field label="自定义请求头">
        {headers.map(([name,v],i)=><Space.Compact key={i} block style={{marginBottom:6}}>
          <Input aria-label="请求头名称" placeholder="名称" value={name} onChange={e=>{
            const key=e.target.value;
            if (!headers.some(([k],j)=>i!==j && k.toLowerCase()===key.toLowerCase())) {
              headers[i]=[key,v]; replaceHeaders(headers);
            }
          }}/>
          <Input aria-label="请求头值" placeholder="值" value={v} onChange={e=>{headers[i]=[name,e.target.value];replaceHeaders(headers)}}/>
          <Button icon={<DeleteOutlined/>} aria-label="移除请求头" onClick={()=>replaceHeaders(headers.filter((_,j)=>i!==j))}/>
        </Space.Compact>)}
        <Button size="small" disabled={headers.length>=16 || headers.some(([key])=>!key)} onClick={()=>replaceHeaders([...headers,['','']])}>添加请求头</Button>
      </Field>
    </>}
    {value?.source==='asset' && <Field label="插件 APK"><Select aria-label="插件 APK" placeholder="在资源面板上传 APK（≤48 MiB）"
      value={value.asset} options={models.filter(m=>m.kind==='apk').map(m=>({value:m.name,label:m.name}))}
      onChange={asset=>patch({asset})}/></Field>}
    {value && <Field label="SHA256"><Input aria-label="SHA256" placeholder={value.url?.startsWith('http:')?'必填，64 位十六进制':'可选，64 位十六进制'}
      value={value.sha256} onChange={e=>patch({sha256:e.target.value.trim()})}/></Field>}
  </>;
}

function NodeForm({ verify, step, nodes, images, models, devices, appDevice, rememberDevice, disabled, inheritedDefaults, subflows, currentSubflowId, isSubflowEntry, onSetSubflowEntry, onEnterSubflow, onCreateSubflow, uploadTemplate, update, remove }: {
  verify:(kind:string)=>void; step: Step; nodes: Step[]; images: Resource[]; models: WorkflowModel[]; disabled: boolean;
  devices: Device[]; appDevice?: string; rememberDevice: (id: string) => void;
  inheritedDefaults?: WorkflowDefaults;
  subflows: SubflowSummary[];
  currentSubflowId: string | null;
  isSubflowEntry: boolean;
  onSetSubflowEntry: (nodeId: string) => void;
  onEnterSubflow: (subflowId: string) => void;
  onCreateSubflow: () => string | undefined;
  uploadTemplate: (file: File) => Promise<void>;
  update: (delta: Partial<Step>) => void; remove: () => void;
}) {
  const { modal } = App.useApp();
  const terminal = step.action === 'StopTask';
  const related = nodes.map(optionFor).filter((option,i) => !listener(nodes[i]) && option.value !== step.id);
  const references = nodes.flatMap((n,i) => n.id === step.id || listener(n) ? [] : [{ value: n.id, label: nodeName(n) + ' #' + (i+1) }]);
  const owner = loopOwners(nodes).get(step.id);
  const destinations = related.map((option) => ({ ...option, disabled: !canLink(nodes, step.id, option.value) }));
  const tracks = step.swipes ?? [];
  const interactiveAction = step.action === 'WaitForOperator' || step.action === 'NotifyQR';
  const [capture, setCapture] = useState<{ kind: CaptureKind; track?: number }>();
  const [loopCapture, setLoopCapture] = useState<'screen' | 'recognition'>();
  const coordinates = step.coordinates ?? {};
  const anchors = nodes.filter((node) => node.recognition !== 'DirectHit' && !node.inverse && reaches(nodes, node.id, step.id))
    .map((node) => ({ value: node.id, label: node.id === step.id ? `${nodeName(node)}（当前节点）` : nodeName(node) }));
  function clearPosition(key: string) {
    const next = { ...coordinates };
    delete next[key];
    update({ coordinates: next });
  }
  function describe(key: string, editor: React.ReactNode) {
    return coordinates[key] ? <Space wrap><Typography.Text>{describeCoordinates(coordinates[key], anchors)}</Typography.Text>
      <Button size="small" type="link" onClick={() => clearPosition(key)}>改用像素</Button></Space> : editor;
  }
  function applyCapture(values: CoordinateSelection[]) {
    if (!capture) return;
    const { kind, track } = capture;
    const keys = kind === 'roi' ? ['roi'] : kind === 'point' ? ['target'] : ['begin', 'end'];
    const next = { ...coordinates };
    const coordinatesPatch = Object.fromEntries(keys.map((key, index) => {
      const fullKey = track === undefined ? key : `swipes.${track}.${key}`;
      const value = values[index];
      if (Array.isArray(value)) delete next[fullKey];
      else next[fullKey] = value;
      return [key, Array.isArray(value) ? value : undefined];
    }));
    if (track === undefined) {
      update({ ...coordinatesPatch, ...(kind === 'roi' ? { roiReference: undefined } : {}), coordinates: next });
    } else {
      update({ swipes: tracks.map((value, index) => index === track ? { ...value, ...coordinatesPatch } : value), coordinates: next });
    }
    setCapture(undefined);
  }
  function removeTrack(index: number) {
    const next = Object.fromEntries(Object.entries(coordinates).flatMap(([key, value]) => {
      const match = /^swipes\.(\d+)\.(begin|end)$/.exec(key);
      if (!match) return [[key, value]];
      const track = Number(match[1]);
      return track === index ? [] : [[`swipes.${track > index ? track - 1 : track}.${match[2]}`, value]];
    }));
    update({ swipes: tracks.filter((_, i) => i !== index), coordinates: next });
  }
  function updateTrack(index: number, patch: Partial<SwipeTrack>) {
    update({ swipes: tracks.map((track, i) => i === index ? { ...track, ...patch } : track) });
  }
  function moveBranch(index: number, direction: number) {
    const order = nextNodes(step);
    const target = index + direction;
    [order[index], order[target]] = [order[target], order[index]];
    update(assignNext(order));
  }

  const imageOptions = useMemo(() => images.map(({ name }) => ({ value: name, label: name })), [images]);
  const cases = step.policy?.cases;
  const resultMode = step.policy?.mode === 'result';
  const setCases = (items: SwitchCase[]) => update({policy:{...step.policy!,cases:items}});
  function editCase(i: number, patch: SwitchCase) {
    setCases(cases!.map((c,j)=>i===j ? {...c,...patch} : c));
  }
  function moveCase(i: number, delta: number) {
    const items = [...cases!];
    [items[i],items[i+delta]] = [items[i+delta],items[i]];
    setCases(items);
  }
  if (step.loop) {
    const loop = step.loop;
    const body = downstream(new Map(nodes.map((node) => [node.id, node])), loop.body ?? '', false);
    const updateLoop = (value: Partial<LoopSpec>) => update({ loop: { ...loop, ...value } });
    const condition = loop.condition ?? { recognition: 'OCR' as const };
    const captureMode = loopCapture;
    return <Form layout="vertical" component="div" disabled={disabled}>
      <Field label="节点名称"><Input value={step.label} onChange={(event) => update({ label: event.target.value })} /></Field>
      <details open><summary><RightOutlined />循环配置</summary>
      <Field label="循环方式"><Select<LoopSpec['mode']> value={loop.mode} options={[
        { value: 'count', label: '固定次数' }, { value: 'recognition', label: '满足识别条件时完成' }, { value: 'screen', label: '滑动后画面无变化时完成' },
      ]} onChange={(mode) => update({ loop: { body: loop.body, mode, ...(mode === 'count' ? { limit: 3 } :
        mode === 'recognition' ? { compare: 'match', condition: { recognition: 'OCR' } } : {}) } })} /></Field>
      <Field label={loop.mode === 'count' ? '执行次数' : '次数上限'}><InputNumber min={1} max={100000} precision={0}
        placeholder={loop.mode === 'count' ? '填写次数' : '留空不限'} value={loop.limit ?? null} onChange={(limit) => updateLoop({ limit: limit ?? undefined })} /></Field>
      {loop.mode === 'recognition' && <>
        <Field label="退出条件"><Select value={loop.compare ?? 'match'} options={[
          { value: 'match', label: '匹配' },
          { value: 'miss', label: '不匹配', disabled: condition.recognition === 'AndroidWidget' },
        ]} onChange={(compare) => updateLoop({ compare })} /></Field>
        <RecognitionFields uploadTemplate={uploadTemplate} spec={condition} update={(change) => updateLoop({ condition: { ...condition, ...change },
          ...(change.recognition === 'AndroidWidget' ? { compare: 'match' } : {}) })}
          nodes={references} models={models} images={imageOptions}
          loopCondition devices={devices} captureRegion={<Button onClick={() => setLoopCapture('recognition')}>截图框选</Button>} />
      </>}
      {loop.mode === 'screen' && <>
        <Field label="要比较的滑动节点"><Select placeholder="先连接循环体" options={nodes.filter((node) =>
          body.has(node.id) && (node.action === 'Swipe' || node.action === 'MultiSwipe')).map((node) => ({ value: node.id, label: nodeName(node) }))}
          value={loop.swipe} allowClear onChange={(swipe) => updateLoop({ swipe })} /></Field>
        <Field label="列表比较区域">
          {loop.region && <Typography.Text>{describeCoordinates(loop.region, [])}</Typography.Text>}
          <Button onClick={() => setLoopCapture('screen')}>截图框选</Button>
        </Field>
        <Typography.Paragraph type="secondary">连续两轮画面无明显变化后完成。框选列表内容，避开状态栏和动态图标。</Typography.Paragraph>
      </>}
      </details>
      <details open><summary><RightOutlined />连线配置</summary>
      <Field label="循环体"><Select aria-label="循环体" options={destinations} allowClear value={loop.body} onChange={(value) => updateLoop({ body: value })} /></Field>
      <Field label="完成"><Select aria-label="完成" options={destinations} allowClear value={step.next} onChange={(next) => update({ next })} /></Field>
      <Field label="异常"><Select aria-label="异常" options={destinations} allowClear value={step.onError} onChange={(onError) => update({ onError })} /></Field>
      </details>
      {captureMode && <WorkflowCapture kind="roi" devices={devices} anchors={[]} fixedMode={captureMode === 'screen' ? 'screen' : 'pixel'}
        close={() => setLoopCapture(undefined)} apply={([region]) => {
          if (captureMode === 'screen' && region && !Array.isArray(region)) updateLoop({ region });
          if (captureMode === 'recognition' && Array.isArray(region)) updateLoop({ condition: { ...condition, roi: region, roiReference: undefined } });
          setLoopCapture(undefined);
        }} />}
      <Popconfirm title="删除此循环？" onConfirm={remove}><Button danger icon={<DeleteOutlined />}>删除节点</Button></Popconfirm>
    </Form>;
  }

  return <Form layout="vertical" component="div" disabled={disabled}>
    <div className="node-identity">
    <Field label="节点名称"><Input aria-label="节点名称" maxLength={80} value={step.label} onChange={(event) => update({ label: event.target.value })} /></Field>
    {!cases && !step.policy && !step.loop && <Field label="临时禁用">
      <Switch aria-label="临时禁用" checked={!!step.disabled} onChange={(v) => update({disabled:v || undefined})} />
    </Field>}
    </div>
    {currentSubflowId && !listener(step) && (
      <div style={{ marginBottom: 8 }}>
        {isSubflowEntry
          ? <Tag color="blue">当前为子流程入口节点</Tag>
          : <Button size="small" onClick={() => onSetSubflowEntry(step.id)}>设为子流程入口</Button>}
      </div>
    )}
    {cases && <>
      <Field label="分支模式"><Select aria-label="分支模式" value={step.policy!.mode}
        options={[{value:'conditions',label:'多条件匹配'},{value:'result',label:'OCR 结果匹配'}]}
        onChange={mode => {
          const change = () => update({recognition:mode==='result'?'OCR':'DirectHit', coordinates:undefined,
            expected:undefined, threshold:undefined, roi:undefined, roiReference:undefined,
            policy:{...step.policy!,mode,cases:cases.map(c=>({...newCase(mode==='result'),target:c.target}))}});
          modal.confirm({okText:"确认切换",cancelText:"取消",title:'切换模式将重置识别条件，保留分支连线',onOk:change});
        }}/></Field>
      <Typography.Paragraph type="secondary">{resultMode ? '每轮只识别一次，读取最佳 OCR 文本。数值比较使用第一个数字。' : '从上到下检查，首个命中即停止。'}重试耗尽后进入默认分支。</Typography.Paragraph>
      {resultMode && <OCRPreviewPanel key={step.id} rules={cases} fallback={step.policy?.onMiss}/>}
      {resultMode && <RecognitionFields switchMode="result" spec={step} update={update} devices={devices}
        images={[]} nodes={[]} models={models} captureRegion={<Button size="small" onClick={()=>setCapture({kind:'roi'})}>截图框选</Button>}
        relativeRegion={coordinates.roi && describeCoordinates(coordinates.roi, anchors)} clearRelativeRegion={()=>clearPosition('roi')}/>}
      {cases.map((c,i)=><Card key={i} size="small" style={{marginBottom:8}} title={`Case ${i+1}`} extra={<Space size={0}>
        <Button type="text" aria-label="上移 Case" disabled={i===0} icon={<ArrowUpOutlined/>} onClick={()=>moveCase(i,-1)}/>
        <Button type="text" aria-label="下移 Case" disabled={i===cases.length-1} icon={<ArrowDownOutlined/>} onClick={()=>moveCase(i,1)}/>
        <Button type="text" aria-label="删除 Case" disabled={cases.length===1} icon={<DeleteOutlined/>} onClick={()=>setCases(cases.filter((_,j)=>i!==j))}/>
      </Space>}>
        {resultMode ? <Field label="比较条件"><Space.Compact block>
          <Select aria-label="比较方式" style={{width:120}} options={optionsFor(operators)} value={c.op} onChange={op=>editCase(i,{op})}/>
          <Input aria-label="比较值" placeholder="比较值" value={c.value} onChange={e=>editCase(i,{value:e.target.value})}/>
        </Space.Compact></Field> : <RecognitionFields switchMode="conditions" controlled spec={c.spec!}
          update={patch=>editCase(i,{spec:{...c.spec!,...patch}})} devices={devices} uploadTemplate={uploadTemplate}
          images={imageOptions} nodes={[]} models={models}/>}
        <Select style={{width:'100%'}} allowClear aria-label={`Case ${i+1} 出口`} placeholder="选择出口" options={destinations} value={c.target} onChange={target=>editCase(i,{target})}/>
      </Card>)}
      <Button block disabled={cases.length>=32} icon={<PlusOutlined/>} onClick={()=>setCases([...cases,newCase(resultMode)])}>添加 Case</Button>
      <Field label="Default · 默认分支"><Select aria-label="默认分支" allowClear placeholder="选择出口" options={destinations} value={step.policy?.onMiss}
        onChange={onMiss=>update({policy:{...step.policy!,onMiss}})}/></Field>
    </>}
    {listener(step) && (
      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
        全局监听（无需连线接入）：每轮识别前自动检查，命中后执行分支并返回，可配置冷却与次数上限。
      </Typography.Text>
    )}
    {step.policy?.mode === 'condition' && <Typography.Text type="secondary">命中时执行动作，未命中时走指定分支。</Typography.Text>}
    {step.policy && <details open={!cases}><summary><RightOutlined />识别策略</summary>
      {step.policy.mode === 'step' && <Button size="small" onClick={() => update({policy:undefined})}>恢复默认识别</Button>}
      <Typography.Text type="secondary">
        {listener(step) ? '尝试次数按任务累计，填 0 表示不限。' :
          '每次进入重新计数。尝试次数和识别间隔填 0 时优先继承默认值。未配置默认次数时，0 表示不限次数。'}
        识别超时和命中上限填 0 表示不限。
      </Typography.Text>
      {(['attempts','intervalMs','backoffMaxMs','timeoutMs','maxHits','cooldownMs'] as const).map(key => {
        const label = {attempts:'尝试次数',intervalMs:'识别间隔 (ms)',backoffMaxMs:'指数退避上限 (ms，0 关闭)',timeoutMs:'识别超时 (ms)',maxHits:'每任务命中上限',cooldownMs:'命中冷却 (ms)'}[key];
        const value = step.policy![key] ?? 0;
        const configurable = !listener(step) && (key === 'attempts' || key === 'intervalMs');
        const inherited = key === 'attempts' ? inheritedDefaults?.attempts : inheritedDefaults?.intervalMs;
        const hint = currentSubflowId ? '调用任务的默认值' : inherited == null ? undefined :
          inherited + (key === 'attempts' ? ' 次' : ' 毫秒');
        const change = (v:number|null) => update({policy:{...step.policy!,[key]:v ?? 0}});
        return <Field key={key} label={label}>
          <Flex wrap align="center" gap={4}>
            <InputNumber aria-label={label} min={0} max={86400000} precision={0} value={value} onChange={change}/>
            {configurable && hint && <>
              <Typography.Text type="secondary">{value ? '默认 ' : '继承 '}{hint}</Typography.Text>
              {value !== 0 && <Button type="link" size="small" aria-label={'恢复继承'+label} onClick={()=>change(0)}>恢复继承</Button>}
            </>}
          </Flex>
        </Field>;
      })}
      {!cases && !listener(step) && <Field label="未命中处理"><Select aria-label="未命中处理" value={step.policy.miss}
        options={[{value:'skip',label:'跳过动作，继续下一步'},{value:'branch',label:'走未命中分支'},{value:'stop',label:'停止任务'}]}
        onChange={miss => update({policy:{...step.policy!,miss,onMiss:undefined}})}/></Field>}
      {!cases && step.policy.miss === 'branch' && <Field label="未命中分支"><Select aria-label="未命中分支" allowClear placeholder="选择节点"
        options={destinations} value={step.policy.onMiss} onChange={onMiss=>update({policy:{...step.policy!,onMiss}})}/></Field>}
    </details>}

    {!cases && <>
    <details open={step.recognition !== 'DirectHit'}><summary><RightOutlined />识别配置<span className="node-summary-hint">{recognitionLabels[step.recognition]}</span></summary>
    {!step.policy && <Button size="small" onClick={() => update({policy:policyDefaults('step')})}>自定义识别策略</Button>}
    <RecognitionFields uploadTemplate={uploadTemplate} spec={step} listener={listener(step)} controlled={!!step.policy} update={update} devices={devices} images={imageOptions}
      models={models} nodes={references} captureRegion={<Button size="small" onClick={() => setCapture({ kind: 'roi' })}>截图框选</Button>}
      relativeRegion={coordinates.roi && describeCoordinates(coordinates.roi, anchors)}
      clearRelativeRegion={() => clearPosition('roi')} />
    {step.recognition !== 'DirectHit' && <>
      <Field label="提取识别文字存入变量（可选）">
        <Input placeholder="例如 title（后续用 {{title}} 引用）" value={step.saveAs ?? ''}
          onChange={(e) => update({ saveAs: e.target.value.trim() || undefined })} />
      </Field>
      {step.saveAs && <Field label="提取正则（可选，优先取括号捕获组 1）">
        <Input placeholder="例如 (\\d{6})" value={step.saveRegex ?? ''}
          onChange={(e) => update({ saveRegex: e.target.value || undefined })} />
      </Field>}
    </>}
    </details>

    <details open><summary><RightOutlined />动作配置</summary>
    <Form.Item><Select aria-label="动作" options={optionsFor(actionLabels)} value={step.action}
      onChange={(action) => update({ ...actionDefaults(action),
        ...(appTestHints[action] ? { package: undefined } : {}), coordinates: coordinates.roi ? { roi: coordinates.roi } : undefined,
        ...(action === 'StopTask' ? { next: undefined, nextBranches: undefined, jumpBack: undefined, errorJumpBack: undefined, onError: undefined, returnTo: undefined, breakLoop: undefined } : {}) })} /></Form.Item>
    {step.action === 'Sleep' && <>
      <Field label="等待时长（毫秒）">
        <InputNumber aria-label="等待时长" min={100} max={300000} step={500} precision={0} style={{ width: '100%' }}
          value={step.duration ?? 1000} onChange={(duration) => update({ duration: duration ?? 1000 })} />
        <Space wrap size={4} style={{ marginTop: 6 }}>
          {[500, 1000, 2000, 3000, 5000].map((ms) => <Button key={ms} size="small" onClick={() => update({ duration: ms })}>{ms >= 1000 ? `${ms / 1000}s` : `${ms}ms`}</Button>)}
        </Space>
      </Field>
      <Field label="随机等待上限（毫秒，可选防风控）">
        <InputNumber aria-label="随机等待上限" placeholder="留空表示固定时长" min={step.duration ?? 100} max={300000} step={500} precision={0} style={{ width: '100%' }}
          value={step.durationMax ?? null} onChange={(durationMax) => update({ durationMax: durationMax ?? undefined })} />
      </Field>
    </>}
    {step.action === 'AIAct' && <AIActFields value={step.ai} update={(ai) => update({ ai })} />}
    {step.action === 'SetVariable' && <SetVariableFields value={step.variable} update={(variable) => update({ variable })} />}
    {step.action === 'HttpRequest' && <HttpRequestFields value={step.http} update={(http) => update({ http })} />}
    {step.action === 'SharedVar' && <SharedVarFields value={step.sharedVar} update={(sharedVar) => update({ sharedVar })} />}
    {step.action === 'WebView' && <WebViewFields value={step.webview} devices={devices} preferredDevice={appDevice} update={(webview) => update({ webview })} />}
    {step.action === 'CallSubflow' && (
      <SubflowCallFields key={step.id}
        value={step.subflow}
        subflows={subflows}
        currentSubflowId={currentSubflowId}
        update={(subflow) => update({ subflow })}
        onEnterSubflow={onEnterSubflow}
        onCreateSubflow={onCreateSubflow}
      />
    )}
    {interactiveAction && <InterventionFields key={step.action} action={step.action} value={step.intervention} update={(intervention) => update({ intervention })} />}
    {step.action === 'InstallApp' && <InstallFields value={step.install} models={models} onChange={install=>update({install})}/>}
    {step.action==='StartApp' && <>
      <Flex justify="space-between" align="center">等待应用进入前台
        <Switch size="small" aria-label="等待应用进入前台" checked={!!step.launch}
          onChange={v=>update({launch:v?{...launchDefaults}:undefined})}/>
      </Flex>
      {step.launch && <details><summary><RightOutlined/>启动参数</summary>
        {(['foregroundMs','intervalMs','retries'] as const).map((key,i)=>
          <Field key={key} label={['每次启动后等待（毫秒）','检查间隔（毫秒）','额外重试次数'][i]}>
            <InputNumber min={[300,100,0][i]} max={[60000,2000,3][i]} precision={0} value={step.launch![key]}
              onChange={v=>update({launch:{...step.launch!,[key]:v??launchDefaults[key]}})}/>
          </Field>)}
        <Flex justify="space-between">已在前台时跳过启动<Switch size="small" checked={step.launch.skipForeground}
          onChange={skipForeground=>update({launch:{...step.launch!,skipForeground}})}/></Flex>
      </details>}
    </>}
    {step.action==='VerifyChange' && <>
      <Field label="目标前台包名（留空验证触摸后画面变化）">
        <Input value={step.package} onChange={e=>update({package:e.target.value.trim()})}/>
      </Field>
      <Field label="验证超时（毫秒）">
        <InputNumber min={300} max={60000} precision={0} value={step.verifyMs??5000} onChange={v=>update({verifyMs:v??5000})}/>
      </Field>
    </>}
    {step.action==='RestoreApp' && <Typography.Paragraph type="secondary">已在前台时直接继续，否则打开应用并检查前台包名。恢复失败时走异常出口。</Typography.Paragraph>}
    {usesPackage(step.action) && <Field label="Android 应用包名">
      <Input aria-label="Android 应用包名" placeholder="com.example.app" value={step.package ?? ''}
        onChange={(event) => update({ package: event.target.value.trim() })} />
      <LauncherPicker mode={step.action === 'InstallApp' && !step.install ? 'apk' : appTestHints[step.action] ? 'test' : 'launcher'} devices={devices} preferred={appDevice} value={step.package}
        choose={(pkg, device) => { rememberDevice(device); update({ package: pkg }); }} />
    </Field>}
      {!cases && !listener(step) && !step.loop && !step.returnTo && !step.breakLoop &&
        ['StartApp','RestoreApp','Click','LongPress','Swipe','MultiSwipe','InputText','ClickKey'].includes(step.action) &&
        <Dropdown trigger={['click']} menu={{items:[
          {key:'TemplateMatch',label:'图片模板'}, {key:'OCR',label:'识别文字'}, {key:'AndroidWidget',label:'Android 控件'},
          {key:'foreground',label:'前台应用'}, {key:'screen',label:'画面变化',disabled:!['Click','LongPress','Swipe','MultiSwipe'].includes(step.action)}
        ],onClick:({key})=>verify(key)}}>
          <Button size="small" disabled={disabled} icon={<CheckCircleOutlined/>}>添加操作后验证</Button>
        </Dropdown>}
    {appTestHints[step.action] && (
      <Typography.Text type="secondary" style={{ display: 'block', fontSize: 12, marginBottom: 8 }}>
        {step.install ? '在设备端「设置 → 测试应用」授权并勾选同签名安装，仅限已授权第三方测试应用。' : `${appTestHints[step.action]}（仅限设备端已授权的测试应用）`}
      </Typography.Text>
    )}
    {(step.action === 'Click' || step.action === 'LongPress') && <Field label="动作坐标（留空则使用识别位置）">
      {anchors.some(a => a.value !== step.id) && <Select
        aria-label="引用上游识别框中心" placeholder="引用上游识别框中心" style={{ width: '100%' }}
        value={coordinates.target?.mode === 'anchor' && coordinates.target.anchor !== step.id ? coordinates.target.anchor : undefined}
        options={anchors.filter(a => a.value !== step.id)}
        onChange={anchor => update({ target: undefined, coordinates: { ...coordinates,
          target: { mode: 'anchor', anchor, orientation: coordinates.target?.orientation ?? 'portrait', values: [0.5, 0.5] } } })} />}
      {coordinates.target?.mode === 'anchor' && <Segmented value={coordinates.target.orientation}
        options={[{ label: '竖屏', value: 'portrait' }, { label: '横屏', value: 'landscape' }]}
        onChange={orientation => update({ coordinates: { ...coordinates, target: { ...coordinates.target, orientation: orientation as RelativePosition['orientation'] } } })} />}
      {describe('target', <VectorInputs value={step.target} labels={['目标 X', '目标 Y']} onChange={(target) => update({ target })} />)}
      <Button size="small" onClick={() => setCapture({ kind: 'point' })}>截图取点</Button>
    </Field>}
    {step.action === 'LongPress' && <TimeInput label="长按时长" placeholder="默认 1000" value={step.duration} onChange={(duration) => update({ duration })} />}
    {step.action === 'Swipe' && <>
      <Field label="滑动起点">{describe('begin', <VectorInputs value={step.begin} labels={['起点 X', '起点 Y']} onChange={(begin) => update({ begin })} />)}</Field>
      <Field label="滑动终点">{describe('end', <VectorInputs value={step.end} labels={['终点 X', '终点 Y']} onChange={(end) => update({ end })} />)}</Field>
      <Field label="滑动轨迹"><Button size="small" onClick={() => setCapture({ kind: 'swipe' })}>截图画轨迹</Button></Field>
      <TimeInput label="滑动时长" placeholder="默认 200" value={step.duration} onChange={(duration) => update({ duration })} />
    </>}
    {step.action === 'MultiSwipe' && <Field label="滑动轨迹">
      <Flex vertical gap="small">
        {tracks.map((track, index) => <Card size="small" title={`轨迹 ${index + 1}`} key={index}
          extra={<Button type="text" size="small" aria-label={`删除轨迹 ${index + 1}`} icon={<DeleteOutlined />}
            onClick={() => removeTrack(index)} />}>
          <Field label="滑动起点">{describe(`swipes.${index}.begin`, <VectorInputs value={track.begin} labels={[`起点 X ${index + 1}`, `起点 Y ${index + 1}`]} onChange={(begin) => updateTrack(index, { begin })} />)}</Field>
          <Field label="滑动终点">{describe(`swipes.${index}.end`, <VectorInputs value={track.end} labels={[`终点 X ${index + 1}`, `终点 Y ${index + 1}`]} onChange={(end) => updateTrack(index, { end })} />)}</Field>
          <Button size="small" onClick={() => setCapture({ kind: 'swipe', track: index })}>截图画轨迹</Button>
          <TimeInput label="起始延迟" placeholder="默认 0" value={track.starting} onChange={(starting) => updateTrack(index, { starting })} />
          <TimeInput label="滑动时长" placeholder="默认 200" value={track.duration} onChange={(duration) => updateTrack(index, { duration })} />
        </Card>)}
        <Button icon={<PlusOutlined />} disabled={tracks.length >= 16} onClick={() => update({ swipes: [...tracks, {}] })}>添加轨迹</Button>
      </Flex>
    </Field>}
    {step.action === 'ClickKey' && <Field label="Android 键码">
      <Flex vertical gap="small">
        {(step.keyCodes ?? []).map((code, index) => <Space.Compact block key={index}>
          <InputNumber aria-label={`键码 ${index + 1}`} min={1} max={2147483647} precision={0} value={code > 0 ? code : null}
            onChange={(next) => update({ keyCodes: step.keyCodes?.map((key, i) => i === index ? next ?? 0 : key) })} />
          <Button aria-label={`删除键码 ${index + 1}`} icon={<DeleteOutlined />}
            onClick={() => update({ keyCodes: step.keyCodes?.filter((_, i) => i !== index) })} />
        </Space.Compact>)}
        <Select<number> aria-label="常用按键" placeholder="添加常用按键" options={keyPresets} value={null}
          onChange={(code) => update({ keyCodes: [...(step.keyCodes ?? []), code] })} />
        <Button icon={<PlusOutlined />} onClick={() => update({ keyCodes: [...(step.keyCodes ?? []), 0] })}>添加键码</Button>
      </Flex>
    </Field>}
    {step.action === 'InputText' && <Field label="要输入的文本（支持 {{var[1]}} / {{var[0:4]}} / {{var | regex('\\d+')}} / 拼接）">
      <Input.TextArea aria-label="要输入的文本" rows={3} placeholder="支持中文与流程变量，例如 {{sms_code}}、{{sms_code[0:4]}}、{{raw | regex('\\d{6}')}}" value={step.inputText ?? ''} onChange={(event) => update({ inputText: event.target.value })} />
    </Field>}
    {step.action === 'TypeKeys' && <Field label="要逐键发送的文本（仅 ASCII，支持变量/索引/正则/拼接）">
      <Input.TextArea aria-label="要逐键发送的文本" rows={2} placeholder="模拟键盘逐字符按键，适合自定义验证码框/屏蔽粘贴的输入框，例如 {{sms_code}} 或 {{raw | regex('\\d{4}')}}" value={step.inputText ?? ''} onChange={(event) => update({ inputText: event.target.value })} />
    </Field>}
    {step.action === 'WakeUp' && <Field label="锁屏密码 / PIN（可选，支持 {{secret.xxx}}）">
      <Input aria-label="锁屏密码或 PIN" placeholder="留空仅亮屏滑动解锁，或填写 {{secret.unlock_pin}}" value={step.inputText ?? ''} onChange={(event) => update({ inputText: event.target.value || undefined })} />
    </Field>}
    </details>
    <details><summary><RightOutlined />分组与备注</summary>
      <Field label="所属分组">
        <Input placeholder="例如：签到流程" maxLength={32} value={step.group ?? ''} onChange={(e) => update({ group: e.target.value.trim() || undefined })} />
      </Field>
      <Field label="节点备注（可选）">
        <Input.TextArea rows={2} maxLength={300} placeholder="说明该节点用途或注意事项" value={step.note ?? ''} onChange={(e) => update({ note: e.target.value || undefined })} />
      </Field>
    </details>
    <details><summary><RightOutlined />连线配置</summary>
    {terminal ? (step.next || step.onError) && <Field label="终止节点">
      <Button onClick={() => update({ next: undefined, onError: undefined })}>清除出口连线</Button>
    </Field> : <>
      <Field label={nextLabel(step) + "（按顺序识别）"}>
        <Flex vertical gap={6}>
          {nextNodes(step).map((id, index, order) => <Space.Compact key={id} block>
            <Select<string> aria-label={`下一步 ${index + 1}`} value={id} options={destinations.map((option) =>
              ({ ...option, disabled: option.disabled || option.value !== id && order.includes(option.value) }))}
              onChange={(value) => update(assignNext(order.map((current, i) => i === index ? value : current)))} />
            <Tooltip title="执行后返回当前分支列表（JumpBack）">
              <Button aria-label={`分支 ${index+1} 执行后返回`} aria-pressed={!!step.jumpBack?.includes(id)}
                type={step.jumpBack?.includes(id) ? 'primary' : 'default'} icon={<RollbackOutlined />}
                onClick={() => update({jumpBack: step.jumpBack?.includes(id) ? step.jumpBack.filter(v=>v!==id) : [...step.jumpBack??[],id]})}/>
            </Tooltip>
            <Button aria-label="上移分支" icon={<ArrowUpOutlined />} disabled={index === 0} onClick={() => moveBranch(index, -1)} />
            <Button aria-label="下移分支" icon={<ArrowDownOutlined />} disabled={index === order.length - 1} onClick={() => moveBranch(index, 1)} />
            <Button aria-label="删除分支" icon={<DeleteOutlined />} onClick={() => update(assignNext(order.filter((target) => target !== id)))} />
          </Space.Compact>)}
          <Select<string | null> aria-label="添加下一步" placeholder="添加下一步" value={null}
            options={destinations.filter((option) => !nextNodes(step).includes(option.value))}
            onChange={(value) => { if (value) update(assignNext([...nextNodes(step), value])); }} />
        </Flex>
      </Field>
      {nodes.some((node) => node.loop) && <Field label="本轮结束">
        <Select aria-label="本轮结束" placeholder={owner ? '选择所属循环' : '请先连接循环体'} allowClear value={step.returnTo}
          disabled={!owner && !step.returnTo} options={related.filter(option => option.value === owner)}
          notFoundContent="请先连接循环体"
          onChange={(returnTo) => update({ returnTo })} />
        {step.returnTo && <Select aria-label="循环控制" value={step.breakLoop ? 'break' : 'continue'}
          options={[{value:'continue', label:'继续下一轮'}, {value:'break', label:'跳出当前循环'}]}
          onChange={value => update({breakLoop: value === 'break' || undefined})} />}
      </Field>}
      <Field label="异常"><Select aria-label="异常" placeholder="选择节点" allowClear options={destinations} value={step.onError} onChange={(onError) => update({ onError })} /></Field>
      {step.onError && <Flex align="center" justify="space-between">异常分支执行后返回<Switch size="small" checked={!!step.errorJumpBack} onChange={errorJumpBack=>update({errorJumpBack})}/></Flex>}
    </>}
    </details>

    </>}
    <details><summary><RightOutlined />高级设置</summary>
      <Field label="Pipeline 节点标识"><Typography.Text code copyable>{step.id}</Typography.Text></Field>
      {!cases&&!step.disabled&&<details><summary><RightOutlined />执行钩子与检查点{Object.values(step.hooks ?? {}).some(Boolean) ? ' · 已配置' : ''}</summary>
        <Typography.Text type="secondary">动作到达指定阶段时，把当前节点编号写入对应变量。留空关闭。</Typography.Text>
        {(['before','after','failure'] as const).map(key=><Field key={key} label={{before:'动作前',after:'成功后',failure:'失败后'}[key]}>
          <Input value={step.hooks?.[key]??''} maxLength={48} placeholder="变量名" onChange={e=>update({hooks:{...step.hooks,[key]:e.target.value||undefined}})}/>
        </Field>)}
        <Field label="成功后记录执行检查点"><Switch checked={!!step.hooks?.checkpoint} onChange={checkpoint=>update({hooks:{...step.hooks,checkpoint}})}/></Field>
      </details>}
      {!cases && !terminal && !listener(step) && <details>
        <summary><RightOutlined />等待与超时{step.postDelay != null || step.stableMs != null || step.timeout != null ? ' · 已自定义' : ''}</summary>
        {step.action !== 'Sleep' && <Field label="动作后延迟（毫秒）"><InputNumber min={0} max={300000} precision={0} placeholder="沿用框架默认值" value={step.postDelay ?? null} onChange={v=>update({postDelay:v??undefined})}/></Field>}
        <Field label="动作后等待画面稳定（毫秒）"><InputNumber min={100} max={5000} precision={0} placeholder="留空关闭" value={step.stableMs??null} onChange={v=>update({stableMs:v??undefined})}/></Field>
        <Field label="后继识别超时（毫秒）">
          <Flex vertical gap={4}>
            <InputNumber aria-label="后继识别超时" placeholder="继承默认值" min={0} max={120000} precision={0}
              value={step.timeout ?? null} onChange={timeout => update({timeout: timeout ?? undefined})} />
            <Flex align="center" wrap gap={4}>
              <Typography.Text type="secondary">
                {step.timeout == null ? '继承' : '已单独设置，可恢复为'}{currentSubflowId ? '调用任务的默认值' :
                  inheritedDefaults?.timeout != null ? ' ' + inheritedDefaults.timeout + ' 毫秒' : '引擎默认值'}
              </Typography.Text>
              {step.timeout != null && <Button size="small" type="link" onClick={()=>update({timeout:undefined})}>恢复继承</Button>}
            </Flex>
          </Flex>
        </Field>
      </details>}
    </details>
    <Popconfirm title="删除此节点？" description="相关连线和任务入口也会清除。" onConfirm={remove}>
      <Button danger icon={<DeleteOutlined />}>删除节点</Button>
    </Popconfirm>
    {capture && <WorkflowCapture kind={capture.kind} devices={devices}
      anchors={anchors.filter(({ value }) => capture.kind !== 'roi' || value !== step.id)}
      close={() => setCapture(undefined)} apply={applyCapture} />}
  </Form>;
}

function ParameterNavigator() {
  const [searching, setSearching] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const [items, setItems] = useState<{label:string; value:number; target:HTMLElement}[]>([]);
  const fields = () => root.current?.closest('.ant-card-body')?.querySelector('.workflow-fields');
  function collect() {
    const labels = fields()?.querySelectorAll<HTMLElement>('.ant-form-item-label > label, details > summary');
    setItems(Array.from(labels ?? []).map((target,value) => {
      const group = target.closest('details')?.querySelector(':scope > summary');
      const prefix = group && target !== group ? group.textContent + ' · ' : '';
      return {value, label:prefix + target.textContent?.trim(), target};
    }));
  }
  function jump(value:number) {
    const target=items[value]?.target;
    if (!target || !fields()?.contains(target)) return;
    for (let parent:HTMLElement|null=target.parentElement;parent;parent=parent.parentElement) {
      if (parent instanceof HTMLDetailsElement) parent.open=true;
      if (parent.classList.contains('workflow-fields')) break;
    }
    const item=target.closest<HTMLElement>('.ant-form-item') ?? target;
    requestAnimationFrame(()=>{
      if (!item.isConnected) return;
      item.scrollIntoView({block:'center',inline:'nearest'});
      item.animate([{backgroundColor:'var(--workflow-border)'},{backgroundColor:'transparent'}],{duration:1200});
    });
  }
  return <div ref={root} className="workflow-parameter-nav">
    {searching ? <Select<number> autoFocus defaultOpen showSearch size="small" aria-label="搜索节点参数" placeholder="搜索参数或分组"
      optionFilterProp="label" value={null} notFoundContent="当前节点无匹配参数"
      onOpenChange={open=>{if(open) collect();}}
      options={items.map(({label,value})=>({label,value}))} onChange={value=>{jump(value);setSearching(false);}} onBlur={()=>setSearching(false)} />
      : <Button size="small" type="text" icon={<SearchOutlined />} title="搜索节点参数" aria-label="搜索节点参数" onClick={()=>{collect();setSearching(true);}} />}
    <Dropdown trigger={['click']} menu={{items:[{key:'expand',label:'展开全部参数'},{key:'collapse',label:'折叠全部参数'}],
      onClick:({key})=>fields()?.querySelectorAll<HTMLDetailsElement>('details').forEach(section=>{section.open=key==='expand';})}}>
      <Button size="small" type="text" title="展开或折叠分组" aria-label="分组" icon={<EllipsisOutlined />} />
    </Dropdown>
  </div>;
}

function ZoomBar({mapVisible, toggleMap, boxSelect, toggleMode}: {boxSelect:boolean; toggleMode:()=>void; mapVisible:boolean; toggleMap:()=>void}) {
  const { zoom } = useViewport();
  const { zoomIn, zoomOut, zoomTo, fitView } = useReactFlow();
  return <Panel position="bottom-left" className="workflow-floating workflow-zoom">
    <Button type={boxSelect?'primary':'text'} aria-label="切换框选和平移" aria-pressed={boxSelect}
      title={boxSelect?'切换到平移':'切换到框选'} icon={boxSelect?<SelectOutlined/>:<DragOutlined/>} onClick={toggleMode} />
    <Button type="text" aria-label="缩小" icon={<MinusOutlined />} onClick={() => void zoomOut()} />
    <Button type="text" title="恢复原始比例" onClick={() => void zoomTo(1)}>{Math.round(zoom * 100)}%</Button>
    <Button type="text" aria-label="放大" icon={<PlusOutlined />} onClick={() => void zoomIn()} />
    <Button type="text" aria-label="适应画布" title="适应画布 (F)" icon={<AimOutlined />}
      onClick={() => void fitView({ maxZoom: 1, padding: 0.18 })} />
    <Button type="text" className="workflow-map-toggle" aria-label="小地图" title="显示或隐藏小地图" aria-pressed={mapVisible} icon={<AppstoreOutlined />} onClick={toggleMap} />
  </Panel>;
}

const sideTools = [
  { key: 'settings', name: '插件信息', icon: <SettingOutlined /> },
  { key: 'tasks', name: '任务', icon: <UnorderedListOutlined /> },
  { key: 'resources', name: '资源', icon: <PictureOutlined /> },
] as const;

function PanelHandle({side,width,change}:{side:'left'|'right';width:number;change:(next:number)=>void}){
  const start=useRef({x:0,width});
  const left=side==='left';
  const reset=()=>change(left?300:360);
  return <div role="separator" aria-label={left?'调整工具面板宽度':'调整属性面板宽度'} aria-orientation="vertical"
    aria-valuemin={280} aria-valuemax={540} aria-valuenow={width} tabIndex={0}
    title="拖动或按左右键调整宽度，双击恢复默认" className="workflow-resizer"
    onDoubleClick={reset}
    onPointerDown={e=>{start.current={x:e.clientX,width};e.currentTarget.setPointerCapture(e.pointerId);}}
    onPointerMove={e=>{
      if(e.currentTarget.hasPointerCapture(e.pointerId))change(clampWidth(start.current.width+(left?1:-1)*(e.clientX-start.current.x)));
    }}
    onKeyDown={e=>{
      if(!['ArrowLeft','ArrowRight','Home','End','Enter'].includes(e.key))return;
      e.preventDefault();e.stopPropagation();
      if(e.key==='Enter')reset();
      else if(e.key==='Home'||e.key==='End')change(e.key==='Home'?280:540);
      else change(clampWidth(width+(e.key==='ArrowRight'?1:-1)*(left?16:-16)));
    }}/>;
}

function clampWidth(width: number) {
  return Math.max(280, Math.min(540, width));
}

type NodeRef = { node: Step; scope: string | null };
const RESOURCE_PAGE_SIZE = 24;

function buildResourceRefMaps(nodes: Step[], subflows?: Draft['subflows']) {
  const imageRefs = new Map<string, NodeRef[]>();
  const modelRefs = new Map<string, NodeRef[]>();

  const indexScope = (scopeNodes: Step[], scope: string | null) => {
    const byId = new Map<string, Step>(scopeNodes.map((n) => [n.id, n]));
    const collectSpec = (spec: RecognitionSpec, imgs: Set<string>, mods: Set<string>, visited: Set<string>) => {
      for (const tpl of templatesFor(spec)) imgs.add(tpl);
      const mk = modelKind(spec.recognition);
      if (mk && spec.model) mods.add(`${mk}/${spec.model}`);
      if (spec.recognition === 'And' || spec.recognition === 'Or') {
        for (const cond of spec.conditions ?? []) {
          if (cond.inline) {
            collectSpec(cond.inline, imgs, mods, visited);
          } else if (cond.node && !visited.has(cond.node)) {
            visited.add(cond.node);
            const target = byId.get(cond.node);
            if (target) collectSpec(target, imgs, mods, visited);
          }
        }
      }
    };
    for (const node of scopeNodes) {
      const imgs = new Set<string>();
      const mods = new Set<string>();
      collectSpec(node, imgs, mods, new Set<string>());
      for (const c of node.policy?.cases ?? []) {
        if (c.spec) {
          for (const tpl of templatesFor(c.spec)) imgs.add(tpl);
        }
      }
      if (node.install?.asset) mods.add(`apk/${node.install.asset}`);
      const ref: NodeRef = { node, scope };
      for (const img of imgs) {
        let list = imageRefs.get(img);
        if (!list) { list = []; imageRefs.set(img, list); }
        list.push(ref);
      }
      for (const mod of mods) {
        let list = modelRefs.get(mod);
        if (!list) { list = []; modelRefs.set(mod, list); }
        list.push(ref);
      }
    }
  };

  indexScope(nodes, null);
  for (const sf of subflows ?? []) {
    indexScope(sf.nodes, sf.id);
  }
  return { imageRefs, modelRefs };
}

const WorkflowResourcesPanel = memo(function WorkflowResourcesPanel({
  manifestId,
  images,
  models,
  nodes,
  subflows,
  locked,
  uploadPercent,
  onMutateResource,
  onFocusNode,
}: {
  manifestId: string;
  images: Draft['images'];
  models: WorkflowModel[];
  nodes: Step[];
  subflows?: Draft['subflows'];
  locked: boolean;
  uploadPercent: number | null;
  onMutateResource: (name: string, file?: File, kind?: ModelKind) => void;
  onFocusNode: (nodeId: string, scope: string | null) => void;
}) {
  const [search, setSearch] = useState('');
  const [page, setPage] = useState(1);
  const [expandedRefs, setExpandedRefs] = useState<Set<string>>(() => new Set());

  const { imageRefs, modelRefs } = useMemo(
    () => buildResourceRefMaps(nodes, subflows),
    [nodes, subflows],
  );

  const filteredImages = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return images;
    return images.filter((img) => img.name.toLowerCase().includes(q));
  }, [images, search]);

  const totalPages = Math.max(1, Math.ceil(filteredImages.length / RESOURCE_PAGE_SIZE));
  const safePage = Math.min(page, totalPages);
  const pageImages = useMemo(
    () => filteredImages.slice((safePage - 1) * RESOURCE_PAGE_SIZE, safePage * RESOURCE_PAGE_SIZE),
    [filteredImages, safePage],
  );

  const renderActions = (key: string, name: string, references: NodeRef[], kind?: ModelKind) => {
    if (references.length === 0) {
      return (
        <Popconfirm title={`删除 ${name}？`} onConfirm={() => onMutateResource(name, undefined, kind)}>
          <Button size="small" danger type="link" disabled={locked}>删除</Button>
        </Popconfirm>
      );
    }
    const expanded = expandedRefs.has(key);
    const visible = expanded ? references : references.slice(0, 3);
    const hiddenCount = references.length - visible.length;
    return (
      <Typography.Paragraph type="secondary" className="workflow-resource-refs">
        引用节点{' '}
        {visible.map(({ node, scope }) => (
          <Button
            key={`${scope ?? 'main'}:${node.id}`}
            size="small"
            type="link"
            onClick={() => onFocusNode(node.id, scope)}
          >
            {nodeName(node)}
          </Button>
        ))}
        {hiddenCount > 0 && (
          <Button
            size="small"
            type="link"
            onClick={() => setExpandedRefs((prev) => new Set(prev).add(key))}
          >
            +{hiddenCount} 个
          </Button>
        )}
      </Typography.Paragraph>
    );
  };

  return (
    <Flex vertical gap="small">
      <Flex align="center" justify="space-between" gap="small">
        <Upload
          accept=".png,image/png"
          showUploadList={false}
          disabled={locked}
          beforeUpload={(file) => {
            onMutateResource(file.name, file);
            return Upload.LIST_IGNORE;
          }}
        >
          <Button icon={<UploadOutlined />} disabled={locked}>上传 PNG</Button>
        </Upload>
        {images.length > 0 && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            共 {images.length} 张{search.trim() ? ` · 匹配 ${filteredImages.length}` : ''}
          </Typography.Text>
        )}
      </Flex>
      {images.length > 0 && (
        <Input.Search
          allowClear
          size="small"
          placeholder="搜索图片名称…"
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setPage(1);
          }}
        />
      )}
      {filteredImages.length === 0 && (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description={images.length === 0 ? '暂无 PNG' : '未找到匹配图片'} />
      )}
      {pageImages.map((image) => {
        const references = imageRefs.get(image.name) ?? [];
        return (
          <Card key={image.name} size="small">
            <Flex gap="small" align="center">
              <Image
                src={'/api/v1' + imagePath(manifestId, image.name)}
                alt={image.name}
                width={56}
                loading="lazy"
              />
              <div className="workflow-resource-name">
                <Typography.Text>{image.name}</Typography.Text>
                <br />
                <Typography.Text type="secondary">{image.width} × {image.height}</Typography.Text>
              </div>
            </Flex>
            {renderActions(`img:${image.name}`, image.name, references)}
          </Card>
        );
      })}
      {filteredImages.length > RESOURCE_PAGE_SIZE && (
        <Flex justify="center">
          <Pagination
            simple
            size="small"
            current={safePage}
            pageSize={RESOURCE_PAGE_SIZE}
            total={filteredImages.length}
            onChange={(next) => setPage(next)}
          />
        </Flex>
      )}
      <Typography.Text strong>应用与模型</Typography.Text>
      <Upload
        accept=".apk"
        showUploadList={false}
        disabled={locked}
        beforeUpload={(file) => {
          onMutateResource(file.name, file, 'apk');
          return Upload.LIST_IGNORE;
        }}
      >
        <Button icon={<UploadOutlined />} disabled={locked}>上传 APK</Button>
      </Upload>
      {(['classify', 'detect'] as const).map((kind) => (
        <Upload
          key={kind}
          accept=".onnx"
          showUploadList={false}
          disabled={locked}
          beforeUpload={(file) => {
            onMutateResource(file.name, file, kind);
            return Upload.LIST_IGNORE;
          }}
        >
          <Button icon={<UploadOutlined />} disabled={locked}>上传{kind === 'classify' ? '分类' : '检测'}模型</Button>
        </Upload>
      ))}
      {uploadPercent !== null && (
        <Progress percent={uploadPercent} size="small" status="active" />
      )}
      {models.map(({ name, kind, size }) => {
        const references = modelRefs.get(`${kind}/${name}`) ?? [];
        return (
          <Card key={`${kind}/${name}`} size="small">
            <Typography.Text className="workflow-resource-name">{name}</Typography.Text>
            <br />
            <Typography.Text type="secondary">
              {kind === 'apk' ? 'APK' : kind === 'classify' ? '分类' : '检测'} ·{' '}
              {size >= 1048576 ? `${(size / 1048576).toFixed(1)} MiB` : `${Math.max(1, Math.round(size / 1024))} KiB`}
            </Typography.Text>
            {renderActions(`mod:${kind}/${name}`, name, references, kind)}
          </Card>
        );
      })}
    </Flex>
  );
});

export default function WorkflowEditor({ onUpstream, updateAvailable, workflows=[], plugins=[], id, devices, tasks: installedTasks = [] }: { onUpstream?:()=>void; updateAvailable?:boolean; workflows?:string[]; plugins?: Array<{ id: string; name: string }>; id: string; devices: Device[]; tasks?: Task[] }) {
  const [appDevice, setAppDevice] = useState<string>();
  const [resourceUploadPercent, setResourceUploadPercent] = useState<number | null>(null);
  const [taskSearch, setTaskSearch] = useState('');
  const [paletteOpen, setPaletteOpen] = useState(false);
  const nodeDrag = useRef<Partial<Step> | undefined>(undefined);
  const [recorderDevice,setRecorderDevice]=useState<Device>();
  const [library,setLibrary]=useState(false);
  const [recordTarget,setRecordTarget]=useState<string>();
  const [templateText,setTemplateText]=useState('');
  const [packageName,setPackageName]=useState('');
  const [recordWait,setRecordWait]=useState(true);
  const [viewDevice, setViewDevice] = useState<Device>();
  const [debugStage, setDebugStage] = useState('');
  const [ended, setEnded] = useState('');
  const [logs, setLogs] = useState<RunEvent[]>([]);
  const [debugTask, setDebugTask] = useState<string>();
  const [debugEntry,setDebugEntry] = useState<string>();
  const [draftDebugDevice, setDraftDebugDevice] = useState<string>();
  const [debugRun, setDebugRun] = useState<Run>();
  const [rawDebugLogs, setRawDebugLogs] = useState(false);
  useEffect(() => {
    if (!debugRun) return;
    let closed = false;
    let timer: number;
    const read = async () => {
      const events = await api<RunEvent[]>('/runs/' + debugRun.id + '/events').catch(() => undefined);
      if (closed) return;
      if (events) setLogs(events.slice(-60));
      if (!ended) timer = window.setTimeout(read, 1800);
    };
    void read();
    return () => { closed = true; window.clearTimeout(timer); };
  }, [debugRun, ended]);
  const [breakpoints, setBreakpoints] = useState<Record<string, string[]>>({});
  const debugTasks = installedTasks.filter(t => t.pluginId === id && devices.some(d => d.id === t.deviceId && d.installed[id]));
  const chosen = debugTasks.find(t => t.id === debugTask);
  const { message, modal } = App.useApp();
  const { token } = theme.useToken();
  const [draft, setDraft] = useState<Draft | undefined>(() => id ? undefined : initialDraft());
  const [activeSubflowId, setActiveSubflowId] = useState<string | null>(null);
  const [selected, setSelected] = useState<string>();
  const [error, setError] = useState('');
  const [errorNodeId, setErrorNodeId] = useState<string>();
  const [validationIssues, setValidationIssues] = useState<{ nodeId?: string; message: string }[]>([]);
  const [trace,setTrace]=useState<TracePoint[]>([]);
  const path=useMemo(()=>traceForCanvas(trace,activeSubflowId??''),[trace,activeSubflowId]);
  const [analysisOpen,setAnalysisOpen] = useState(false);
  const [archive,setArchive] = useState<{revision:number;archivedAt:string;version:string;nodes:number;assets:number}[]>();
  const [saveError, setSaveError] = useState('');
  const flowBar = useRef<HTMLDivElement>(null);
  const [nodePage, setNodePage] = useState<'fields'|'debug'>('fields');
  const [debugSource, setDebugSource] = useState<'draft'|'installed'>('draft');
  const editSeqRef = useRef(0);
  const saveInFlightRef = useRef<Promise<unknown> | null>(null);
  const latestRevisionRef = useRef(0);
  const [tab, setTab] = useState<typeof sideTools[number]['key']>();
  const [nodeFullscreen, setNodeFullscreen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [jsonDirty, setJSONDirty] = useState(false);
  const [mode, setMode] = useState<'canvas' | 'json'>('canvas');
  const [jsonOpened, setJSONOpened] = useState(false);
  const [aiAssistOpen, setAiAssistOpen] = useState(false);
  const [assistantNotice,setAssistantNotice] = useState('');
  const [pinned,setPinned] = useState(()=>{
    try { return localStorage.getItem('autohub.workflow.assistantPinned') === 'yes'; } catch { return false; }
  });
  const [aiLayout, setAiLayout] = useState<{ mode: 'right' | 'left' | 'float'; width: number }>({ mode: 'right', width: 500 });
  const wide = !!Grid.useBreakpoint().xl;
  const docked = wide && pinned && aiAssistOpen && aiLayout.mode !== 'float';
  useEffect(()=>{setAssistantNotice('');},[id]);
  useEffect(()=>{if (aiAssistOpen) setAssistantNotice('');},[aiAssistOpen]);
  const [autoStartPrompt, setAutoStartPrompt] = useState<{ key: string; text: string } | null>(null);
  useEffect(() => {
    if (!draft || !draft.manifest.id || draft.revision <= 0) return;
    const hash = window.location.hash || '';
    const hashQueryIdx = hash.indexOf('?');
    const fromHash = hashQueryIdx >= 0;
    const params = new URLSearchParams(fromHash ? hash.slice(hashQueryIdx + 1) : window.location.search);
    const token = params.get('mfwImport')?.trim();
    if (!token) return;
    const goal = params.get('mfwGoal')?.trim() || '导入全部可用任务，按分组生成子流程与主画布节点';
    const displayMode = params.get('mfwDisplay')?.trim() || 'force_16_9';
    const projectName = params.get('mfwName')?.trim() || draft.manifest.name || draft.manifest.id;
    params.delete('mfwImport');
    params.delete('mfwGoal');
    params.delete('mfwDisplay');
    params.delete('mfwName');
    const cleanQuery = params.toString();
    if (fromHash) {
      const hashPath = hash.slice(0, hashQueryIdx);
      const cleanHash = `${hashPath}${cleanQuery ? `?${cleanQuery}` : ''}`;
      window.history.replaceState(null, '', `${window.location.pathname}${window.location.search}${cleanHash}`);
    } else {
      window.history.replaceState(null, '', `${window.location.pathname}${cleanQuery ? `?${cleanQuery}` : ''}${hash}`);
    }
    if (wide) setPinned(true);
    setAiAssistOpen(true);
    setAutoStartPrompt({
      key: `mfw:${token}`,
      text: [
        `请帮我将第三方 MaaFramework 项目「${projectName}」实时转换并导入当前插件画布（importToken: ${token}）。`,
        `转换要求：${goal}`,
        `分辨率适配模式：${displayMode}（如包含 agent/ Python 自定义脚本请一并挂载）。`,
        `请先调用 inspect_mfw_project 解析项目结构并简要汇报，再按分组调用 import_mfw_to_draft 实时生成子流程、节点与模板图，完成后汇总导入结果。`,
      ].join('\n'),
    });
  }, [draft?.manifest.id, draft?.revision, wide]);
  const [selectedEdge, setSelectedEdge] = useState<string>();
  const [group, setGroup] = useState<string[]>([]);
  const [boxSelect,setBoxSelect]=useState(false);
  const [openTabs,setOpenTabs]=useState<string[]>(()=>{
    try {const list:unknown=JSON.parse(sessionStorage.getItem('workflow.tabs')||'[]');
      return Array.isArray(list)?list.filter(x=>workflows.includes(x)):[];}catch{return []}
  });
  useEffect(()=>{
    if(!id)return;
    setOpenTabs(prev=>prev.includes(id)?prev:[...prev,id]);
  },[id]);
  useEffect(()=>{try{sessionStorage.setItem('workflow.tabs',JSON.stringify(openTabs))}catch{}},[openTabs]);
  const [snap, setSnap] = useState(false);
  const [mapVisible, setMapVisible] = useState(() => {
    try { return localStorage.getItem('autohub.workflow.minimap') !== 'off'; } catch { return true; }
  });
  function toggleMap() {
    setMapVisible(!mapVisible);
    try { localStorage.setItem('autohub.workflow.minimap', mapVisible ? 'off' : 'on'); } catch {}
  }
  const [focus, setFocus] = useState(false);
  const [toolWidth,setToolWidth]=useState(()=>{
    try{return clampWidth(Number(localStorage.getItem('autohub.workflow.tools'))||300);}catch{return 300;}
  });
  const [panelWidth, setPanelWidth] = useState(() => {
    try { return clampWidth(Number(localStorage.getItem('autohub.workflow.width')) || 360); }
    catch { return 360; }
  });
  useEffect(() => {
    const timer=window.setTimeout(()=>{
      try { localStorage.setItem('autohub.workflow.width', String(panelWidth)); localStorage.setItem('autohub.workflow.tools',String(toolWidth)); } catch {}
    },150);
    return ()=>window.clearTimeout(timer);
  }, [panelWidth,toolWidth]);
  const [sizes, setSizes] = useState(() => new Map<string, CanvasNode['measured']>());
  const undo = useRef<HistoryEntry[]>([]);
  const redo = useRef<HistoryEntry[]>([]);
  const [clipboard, setClipboard] = useState<Step>();
  const [menuPoint, setMenuPoint] = useState<CanvasNode['position']>();
  const [dragPositions, setDragPositions] = useState<Map<string, CanvasNode['position']>>(() => new Map());
  const locked = busy || jsonDirty;
  const unsaved = dirty || jsonDirty;
  const canvas = useRef<HTMLDivElement>(null);
  const flow = useRef<ReactFlowInstance<CanvasNode, CanvasLink> | null>(null);
  const fitInitially = useRef(true);
  const dragging = useRef(false);
  const [dropLink, setDropLink] = useState<{
    source:string; port:LinkType; position:CanvasNode['position']; scope:string|null;
  }>();
  const dragSubflow = useRef('');
  function moveSubflow(from:string,to:string){
    if(locked || !from || from===to)return;
    edit(current=>{
      const list=[...(current.subflows??[])];
      const source=list.findIndex(sf=>sf.id===from);
      const target=list.findIndex(sf=>sf.id===to);
      if(source<0||target<0)return current;
      list.splice(target,0,list.splice(source,1)[0]);
      return {...current,subflows:list};
    });
  }
  const reconnect = useRef(updateLink);
  reconnect.current = updateLink;

  const subflows = useMemo(() => draft?.subflows ?? [], [draft?.subflows]);
  const activeSubflow = useMemo(
    () => (activeSubflowId ? subflows.find((sf) => sf.id === activeSubflowId) : undefined),
    [subflows, activeSubflowId],
  );
  const storedView=useMemo(()=>id && draft ? readMemory(canvasKey(id,activeSubflowId)).view : undefined,[id,activeSubflowId,!!draft]);
  const initialView=storedView??(activeSubflow?activeSubflow.viewport:draft?.viewport);
  useEffect(()=>{
    if(!id||!draft||draft.manifest.id!==id)return;
    saveMemory(canvasKey(id),{scope:activeSubflowId??undefined,panel:tab});
    saveMemory(canvasKey(id,activeSubflowId),{selected});
  },[id,activeSubflowId,selected,tab,draft?.manifest.id]);
  useEffect(()=>{
    if (!tab || !selected) return;
    const reconcile = () => {
      if ((canvas.current?.clientWidth ?? window.innerWidth) < Math.max(900,toolWidth+panelWidth+150)) setTab(undefined);
    };
    reconcile();
    window.addEventListener('resize',reconcile);
    return () => window.removeEventListener('resize',reconcile);
  },[tab,selected,toolWidth,panelWidth,docked]);
  const activeNodes = useMemo(
    () => (activeSubflow ? activeSubflow.nodes : (draft?.nodes ?? [])),
    [activeSubflow, draft?.nodes],
  );
  const subflowSummaries = useMemo<SubflowSummary[]>(
    () => subflows.map((sf) => ({ id: sf.id, name: sf.name, nodeCount: sf.nodes.length })),
    [subflows],
  );
  const subflowInfoMap = useMemo(
    () => new Map(subflows.map((sf) => [sf.id, { name: sf.name, count: sf.nodes.length }])),
    [subflows],
  );

  useEffect(() => {
    if (activeSubflowId && !subflows.some((sf) => sf.id === activeSubflowId)) {
      setActiveSubflowId(null);
    }
  }, [activeSubflowId, subflows]);

  function patchActiveNodes(current: Draft, updater: (nodes: Step[]) => Step[], subflowMeta?: Partial<SubflowDef>): Draft {
    if (!activeSubflowId) {
      return { ...current, nodes: updater(current.nodes) };
    }
    return {
      ...current,
      subflows: (current.subflows ?? []).map((sf) =>
        sf.id === activeSubflowId ? { ...sf, ...subflowMeta, nodes: updater(sf.nodes) } : sf,
      ),
    };
  }

  function switchCanvas(nextSubflowId: string | null) {
    if (nextSubflowId === activeSubflowId) return;
    if (flow.current && draft) {
      const currentVp = flow.current.getViewport();
      setDraft((cur) => {
        if (!cur) return cur;
        if (!activeSubflowId) return { ...cur, viewport: currentVp };
        return {
          ...cur,
          subflows: (cur.subflows ?? []).map((sf) => (sf.id === activeSubflowId ? { ...sf, viewport: currentVp } : sf)),
        };
      });
    }
    setGroup([]);
    setSelected(undefined);
    setSelectedEdge(undefined);
    setDragPositions(new Map());
    setActiveSubflowId(nextSubflowId);
    const memory=id?readMemory(canvasKey(id,nextSubflowId)):{};
    const targetNodes=nextSubflowId?subflows.find(sf=>sf.id===nextSubflowId)?.nodes:draft?.nodes;
    if(targetNodes?.some(n=>n.id===memory.selected))setSelected(memory.selected);
    const targetVp = memory.view??(nextSubflowId
      ? (draft?.subflows ?? []).find((sf) => sf.id === nextSubflowId)?.viewport
      : draft?.viewport);
    requestAnimationFrame(() => {
      if (targetVp) void flow.current?.setViewport(targetVp);
      else void flow.current?.fitView({ maxZoom: 1, padding: 0.2 });
    });
  }

  function createSubflow(initialName?: string): string | undefined {
    if (!draft || locked) return undefined;
    const existingNames = new Set((draft.subflows ?? []).map((sf) => sf.name));
    const base = initialName?.trim() || '子流程';
    let name = base;
    for (let i = 2; existingNames.has(name); i++) name = `${base} ${i}`;
    const sfId = `sf_${Math.random().toString(36).slice(2, 10)}`;
    const entryId = `sf_step_${Math.random().toString(36).slice(2, 8)}`;
    const newSf: SubflowDef = {
      id: sfId,
      name,
      entry: entryId,
      nodes: [{ id: entryId, label: '子流程开始', recognition: 'DirectHit', action: 'DoNothing', x: 80, y: 120 }],
    };
    edit((current) => ({ ...current, subflows: [...(current.subflows ?? []), newSf] }));
    void message.success(`已创建子流程「${name}」`);
    return sfId;
  }

  function renameSubflow(sfId: string) {
    if (!draft || locked) return;
    const target = (draft.subflows ?? []).find((sf) => sf.id === sfId);
    if (!target) return;
    let nextName = target.name;
    modal.confirm({
      title: '重命名子流程',
      okText: '确认',
      cancelText: '取消',
      content: <Input defaultValue={target.name} maxLength={60} autoFocus onChange={(e) => { nextName = e.target.value; }} />,
      onOk: () => {
        const trimmed = nextName.trim();
        if (!trimmed) {
          void message.warning('子流程名称不能为空');
          return Promise.reject();
        }
        edit((current) => ({
          ...current,
          subflows: (current.subflows ?? []).map((sf) => (sf.id === sfId ? { ...sf, name: trimmed } : sf)),
        }));
        return Promise.resolve();
      },
    });
  }

  function deleteSubflow(sfId: string) {
    if (!draft || locked) return;
    const target = (draft.subflows ?? []).find((sf) => sf.id === sfId);
    if (!target) return;
    const refs: string[] = [];
    for (const n of draft.nodes) {
      if (n.action === 'CallSubflow' && n.subflow?.subflowId === sfId) refs.push(`主流程 · ${nodeName(n)}`);
    }
    for (const sf of draft.subflows ?? []) {
      if (sf.id === sfId) continue;
      for (const n of sf.nodes) {
        if (n.action === 'CallSubflow' && n.subflow?.subflowId === sfId) refs.push(`${sf.name} · ${nodeName(n)}`);
      }
    }
    if (refs.length > 0) {
      void message.warning(`子流程「${target.name}」仍被以下节点调用，请先解除引用：${refs.slice(0, 3).join('、')}`);
      return;
    }
    modal.confirm({
      title: `删除子流程「${target.name}」？`,
      content: '删除后可按 Ctrl+Z 撤销。',
      okText: '删除',
      okButtonProps: { danger: true },
      cancelText: '取消',
      onOk: () => {
        edit((current) => ({
          ...current,
          subflows: (current.subflows ?? []).filter((sf) => sf.id !== sfId),
        }));
        if (activeSubflowId === sfId) switchCanvas(null);
      },
    });
  }

  function extractSelectionToSubflow() {
    if (!draft || locked || group.length < 2) return;
    const selectedSet = new Set(group);
    const selectedNodes = activeNodes.filter((n) => selectedSet.has(n.id));
    if (selectedNodes.length < 2) return;

    const owners = loopOwners(activeNodes);
    for (const n of selectedNodes) {
      const owner = owners.get(n.id);
      if (owner && !selectedSet.has(owner)) {
        void message.warning(`节点「${nodeName(n)}」属于未选中的循环体，请连同循环节点一起框选`);
        return;
      }
      if (n.loop?.body && !selectedSet.has(n.loop.body)) {
        void message.warning(`循环「${nodeName(n)}」的循环体未完全选中，请一并框选`);
        return;
      }
    }

    const outsideNodes = activeNodes.filter((n) => !selectedSet.has(n.id));
    const entrySet = new Set<string>();
    const outgoingOf = (n: Step) => [
      ...nextNodes(n),
      ...(n.onError ? [n.onError] : []),
      ...(n.loop?.body ? [n.loop.body] : []),
      ...(n.policy?.onMiss ? [n.policy.onMiss] : []),
      ...(n.policy?.cases?.map((c) => c.target).filter((t): t is string => !!t) ?? []),
    ];
    for (const outNode of outsideNodes) {
      for (const t of outgoingOf(outNode)) {
        if (selectedSet.has(t)) entrySet.add(t);
      }
    }
    if (!activeSubflowId) {
      for (const t of draft.manifest.tasks) {
        if (selectedSet.has(t.entry)) entrySet.add(t.entry);
      }
    } else if (activeSubflow && selectedSet.has(activeSubflow.entry)) {
      entrySet.add(activeSubflow.entry);
    }
    if (entrySet.size > 1) {
      void message.warning(`选区存在 ${entrySet.size} 个外部入口，请调整框选范围使选区仅有一个入口节点`);
      return;
    }

    let entryId = [...entrySet][0];
    if (!entryId) {
      const hasInternalIn = new Set<string>();
      for (const n of selectedNodes) {
        for (const t of outgoingOf(n)) {
          if (selectedSet.has(t)) hasInternalIn.add(t);
        }
      }
      const roots = selectedNodes.filter((n) => !hasInternalIn.has(n.id) && !listener(n));
      entryId = (roots[0] ?? selectedNodes[0]).id;
    }

    const externalNexts: string[] = [];
    let externalOnError: string | undefined;
    for (const n of selectedNodes) {
      for (const t of nextNodes(n)) {
        if (!selectedSet.has(t) && !externalNexts.includes(t)) externalNexts.push(t);
      }
      if (n.onError && !selectedSet.has(n.onError) && !externalOnError) {
        externalOnError = n.onError;
      }
    }

    let sfName = selectedNodes.find((n) => n.group)?.group || `子流程 ${(draft.subflows?.length ?? 0) + 1}`;
    modal.confirm({
      title: `将已选的 ${selectedNodes.length} 个节点抽离为子流程`,
      okText: '确认抽离',
      cancelText: '取消',
      content: (
        <Flex vertical gap={8} style={{ marginTop: 8 }}>
          <Input
            defaultValue={sfName}
            maxLength={60}
            autoFocus
            placeholder="输入子流程名称，例如：短信验证码登录"
            onChange={(e) => { sfName = e.target.value; }}
          />
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            将自动在原位置生成「调用子流程」节点并接好前后连线，可按 Ctrl+Z 撤销。
          </Typography.Text>
        </Flex>
      ),
      onOk: () => {
        const trimmedName = sfName.trim() || `子流程 ${(draft.subflows?.length ?? 0) + 1}`;
        const sfId = `sf_${Math.random().toString(36).slice(2, 10)}`;
        const callNodeId = `call_${sfId}`;

        const minX = Math.min(...selectedNodes.map((n) => n.x));
        const minY = Math.min(...selectedNodes.map((n) => n.y));
        const avgX = selectedNodes.reduce((s, n) => s + n.x, 0) / selectedNodes.length;
        const avgY = selectedNodes.reduce((s, n) => s + n.y, 0) / selectedNodes.length;

        const innerNodes: Step[] = selectedNodes.map((n) => {
          const clone = structuredClone(n);
          clone.x = Math.round(clone.x - minX + 80);
          clone.y = Math.round(clone.y - minY + 120);
          const keptNext = nextNodes(clone).filter((t) => selectedSet.has(t));
          Object.assign(clone, assignNext(keptNext));
          if (clone.onError && !selectedSet.has(clone.onError)) clone.onError = undefined;
          if (clone.policy?.onMiss && !selectedSet.has(clone.policy.onMiss)) clone.policy.onMiss = undefined;
          if (clone.policy?.cases) {
            clone.policy.cases = clone.policy.cases.map((c) => (c.target && !selectedSet.has(c.target) ? { ...c, target: undefined } : c));
          }
          return clone;
        });

        const callNode: Step = {
          id: callNodeId,
          label: trimmedName,
          x: Math.round(avgX),
          y: Math.round(avgY),
          recognition: 'DirectHit',
          action: 'CallSubflow',
          subflow: { subflowId: sfId },
          ...assignNext(externalNexts),
          ...(externalOnError ? { onError: externalOnError } : {}),
        };

        const remapOutside = (t?: string) => (t && selectedSet.has(t) ? callNodeId : t);
        const newSf: SubflowDef = { id: sfId, name: trimmedName, entry: entryId, nodes: innerNodes };

        edit((current) => {
          const updatedCurrent = patchActiveNodes(
            current,
            (nodes) => [
              ...nodes
                .filter((n) => !selectedSet.has(n.id))
                .map((n) => ({
                  ...n,
                  ...assignNext(nextNodes(n).map((t) => (selectedSet.has(t) ? callNodeId : t)).filter((t, i, arr) => arr.indexOf(t) === i)),
                  onError: remapOutside(n.onError),
                  policy: n.policy && {
                    ...n.policy,
                    onMiss: remapOutside(n.policy.onMiss),
                    cases: n.policy.cases?.map((c) => ({ ...c, target: remapOutside(c.target) })),
                  },
                  loop: n.loop && {
                    ...n.loop,
                    body: remapOutside(n.loop.body),
                    swipe: remapOutside(n.loop.swipe),
                  },
                })),
              callNode,
            ],
            activeSubflow && selectedSet.has(activeSubflow.entry) ? { entry: callNodeId } : undefined,
          );
          return {
            ...updatedCurrent,
            manifest: !activeSubflowId
              ? {
                  ...updatedCurrent.manifest,
                  tasks: updatedCurrent.manifest.tasks.map((t) => (selectedSet.has(t.entry) ? { ...t, entry: callNodeId } : t)),
                }
              : updatedCurrent.manifest,
            subflows: [...(updatedCurrent.subflows ?? []), newSf],
          };
        });
        setGroup([]);
        setSelected(callNodeId);
        void message.success(`已抽离为子流程「${trimmedName}」，双击节点可进入子画布`);
      },
    });
  }

  function openPanel(next: typeof tab) {
    setMode('canvas');
    setFocus(false);
    setTab(next);
    if (next && (canvas.current?.clientWidth??window.innerWidth) < Math.max(900,toolWidth+panelWidth+150)) setSelected(undefined);
  }

  function selectNode(nodeId: string) {
    setGroup([]);
    setSelected(nodeId);
    setSelectedEdge(undefined);
    if ((canvas.current?.clientWidth??window.innerWidth) < Math.max(900,toolWidth+panelWidth+150)) setTab(undefined);
  }

  useEffect(() => {
    if (!id) return;
    let active = true;
    api<Draft>(workflowPath(id)).then((value) => {
      if (active) {
        const remembered=readMemory(canvasKey(id));
        setTab(remembered.panel);
        const scope=value.subflows?.find(sf=>sf.id===remembered.scope);
        const node=readMemory(canvasKey(id,scope?.id)).selected;
        setActiveSubflowId(scope?.id??null);
        setSelected((scope?.nodes??value.nodes).some(n=>n.id===node)?node:undefined);
        setDraft(value);
      }
    }).catch((err: Error) => { if (active) setError(err.message); });
    return () => { active = false; };
  }, [id]);

  useEffect(() => {
    if (!unsaved) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [unsaved]);

  function edit(update: (current: Draft) => Draft, includeView = false) {
    if (locked || !draft) return;
    if (trace.length) setTrace([]);
    undo.current.push({ manifest: draft.manifest, nodes: draft.nodes, subflows: draft.subflows, defaults:draft.defaults,taskDefaults:draft.taskDefaults, ...(includeView && { viewport: flow.current?.getViewport() }) });
    if (undo.current.length > 60) undo.current.shift();
    redo.current = [];
    setDraft((current) => current ? update(current) : current);
    setDirty(true);
  }
  const updateManifest = (delta: Partial<Manifest>) => edit((current) => ({ ...current, manifest: { ...current.manifest, ...delta } }));
  const updateStep = (stepId: string, delta: Partial<Step>) => {
    if ("returnTo" in delta && !delta.returnTo) delta = { ...delta, breakLoop: undefined };
    if (!draft || locked) return false;
    const linksChanged = ['next','nextBranches','onError','policy','loop','returnTo','action'].some(key => key in delta);
    const change = (nodes: Step[]) => nodes.map(n => {
      if (n.id !== stepId) return n;
      const updated = {...n, ...delta};
      if (linksChanged && updated.jumpBack) updated.jumpBack = updated.jumpBack.filter(id => nextNodes(updated).includes(id));
      if (!updated.onError) updated.errorJumpBack = undefined;
      return updated;
    });
    if (linksChanged) {
      const nodes = detachReturns(activeNodes, change(activeNodes));
      const conflict = loopConflict(nodes);
      if (conflict) { void message.warning(conflict); return false; }
      edit(current => patchActiveNodes(current, () => nodes));
    } else {
      edit(current => patchActiveNodes(current, change));
    }
    return true;
  };

  const debugNodeId = !ended ? debugStage.split(' · ')[1] ?? '' : '';
  const timings=useMemo(()=>{
    const items=new Map<string,{id:string;last:number;count:number;total:number;max:number}>();
    for(const event of logs){
      const match=/节点耗时 · (.+?) · (\d+) ms · (成功|失败)/.exec(event.message);
      if(!match)continue;
      const [,id,raw]=match,ms=Number(raw);
      const item=items.get(id)??{id,count:0,total:0,last:0,max:0};
      item.count++;item.last=ms;item.total+=ms;item.max=Math.max(item.max,ms);items.set(id,item);
    }
    return items;
  },[logs]);
  const baseCanvasNodes = useMemo<CanvasNode[]>(() => activeNodes.map((step) => {
    const isEntry = activeSubflow
      ? activeSubflow.entry === step.id
      : !!draft?.manifest.tasks.some((task) => task.entry === step.id);
    const isSubflowExit = !!activeSubflow && !listener(step) && !step.loop && step.action !== 'StopTask' && !step.returnTo && nextNodes(step).length === 0;
    const isCurrent = debugNodeId === step.id || (!!activeSubflow && debugNodeId.startsWith('__sf_') && debugNodeId.endsWith(`_${step.id}`));
    return {
      id: step.id,
      type: 'workflowStep',
      data: {
        step,
        breaks: breakpoints[step.id] ?? [],
        current: isCurrent,elapsed:timings.get(step.id)?.last,
        entry: isEntry,
        subflowInfo: step.action === 'CallSubflow' && step.subflow?.subflowId ? subflowInfoMap.get(step.subflow.subflowId) : undefined,
        subflowExit: isSubflowExit,
      },
      position: { x: step.x, y: step.y },
      selected: group.length ? group.includes(step.id) : selected === step.id,
      measured: sizes.get(step.id),
      ariaLabel: nodeName(step),
    };
  }), [activeNodes, activeSubflow, draft?.manifest.tasks, subflowInfoMap, selected, group, sizes, breakpoints, debugNodeId,timings]);
  const canvasNodes = useMemo(() => dragPositions.size ? baseCanvasNodes.map((node) => {
    const position = dragPositions.get(node.id);
    return position ? { ...node, position, dragging: true } : node;
  }) : baseCanvasNodes, [baseCanvasNodes, dragPositions]);
  const jsonGraph = useMemo<WorkflowGraph | undefined>(() => draft && ({
    manifest: draft.manifest, nodes: draft.nodes, subflows: draft.subflows,
  }), [draft?.manifest, draft?.nodes, draft?.subflows]);
  const jsonExportKey = useMemo(() => mode === 'json' && jsonGraph ? JSON.stringify({
    manifest: jsonGraph.manifest,
    nodes: jsonGraph.nodes.map(({ x, y, label, ...node }) => node),
    subflows: (jsonGraph.subflows ?? []).map((sf) => ({ ...sf, viewport: undefined, nodes: sf.nodes.map(({ x, y, label, ...n }) => n) })),
  }) : undefined, [mode, jsonGraph]);
  const boxes = useMemo(() => canvasNodes.map(n => box({ ...n.data.step, ...n.position }, sizes)), [canvasNodes, sizes]);
  // Keep obstacle references stable throughout a drag. React Flow updates
  // endpoints on its own. Rebuild obstacle routes once positions commit.
  const routeBoxes = useMemo(() => activeNodes.map(n=>box(n,sizes)),[activeNodes,sizes]);
  const displayNodes=useMemo(()=>!trace.length?canvasNodes:canvasNodes.map(node=>({
    ...node,className:path.visits.has(node.id)?'trace-visited':'trace-dim'
  })),[canvasNodes,path,trace]);
  const edges = useMemo<CanvasLink[]>(() => activeNodes.flatMap((step, index) => {
    const branches = nextNodes(step);
    const make = (port: LinkType, target: string, label: string, targetHandle?: string, order?: number): CanvasLink => {
      const id = linkId(step.id, port, target, targetHandle);
      return { id, type: 'workflowLink', source: step.id, sourceHandle: port, target, targetHandle,
        selected: selectedEdge === id, markerEnd: { type: MarkerType.ArrowClosed, color: port === 'onError' ? token.colorError : token.colorPrimary, width: 15, height: 15, markerUnits: 'userSpaceOnUse' },
        data: { editable: !locked, boxes: routeBoxes, lane: ((order ?? 1)-1 + index + (port === 'onError' ? 1 : 0)) % 4, order, reconnect: (connection) => reconnect.current(connection, target, targetHandle) },
        interactionWidth: 24, ariaLabel: `${nodeName(step)} · ${label}`,
        className: port === 'onError' ? 'workflow-edge-error' : 'workflow-edge-next' };
    };
    return [
      ...branches.map((target, index) => make('next', target, nextLabel(step), undefined, branches.length > 1 ? index + 1 : undefined)),
      ...(step.loop?.body ? [make('body', step.loop.body, '循环体')] : []),
      ...(step.returnTo ? [make('next', step.returnTo, step.breakLoop ? '跳出循环' : '本轮结束', 'return')] : []),
      ...(step.policy?.cases ?? []).flatMap((c,i)=>c.target ? [make(`case-${i}`,c.target,`Case ${i+1}`)] : []),
      ...(step.policy?.onMiss ? [make('onMiss', step.policy.onMiss, step.policy.cases ? 'Default' : '未命中')] : []),
      ...(step.onError ? [make('onError', step.onError, '异常')] : []),
    ];
  }), [activeNodes, locked, selectedEdge, routeBoxes, token.colorError, token.colorPrimary]);
  const displayEdges=useMemo(()=>!trace.length?edges:edges.map(edge=>({
    ...edge,className:edge.className+(path.links.get(edge.source)?.has(edge.target)?' trace-link':' trace-dim')
  })),[edges,path,trace]);
  const moveNodes: OnNodesChange<CanvasNode> = (changes) => {
    // React Flow hides controlled nodes until they have measured dimensions.
    const dimensions = changes.flatMap(c => c.type === 'dimensions' && c.dimensions ? [[c.id, c.dimensions] as const] : []);
    if (dimensions.length) setSizes(previous => {
      const next = new Map(previous);
      for (const [id, size] of dimensions) {
        const last = previous.get(id);
        if (last?.width !== size.width || last?.height !== size.height) next.set(id, size);
      }
      if (dimensions.every(([id]) => next.get(id) === previous.get(id))) return previous;
      return next;
    });
    if (locked) return;
    const selection = changes.filter(c => c.type === 'select');
    if (selection.length) setGroup(previous => {
      const ids = new Set(previous);
      for (const c of selection) {
        if (c.selected) ids.add(c.id);
        else ids.delete(c.id);
      }
      return [...ids];
    });
    const positions = changes.flatMap((change) => change.type === 'position' && change.position
      ? [{ id: change.id, position: change.position, dragging: change.dragging }] : []);
    if (!positions.length) return;
    const committed = new Map(positions.filter((change) => !change.dragging).map((change) => [change.id, change.position]));
    if (committed.size) edit((current) => patchActiveNodes(current, (nodes) =>
      nodes.map((step) => committed.has(step.id) ? { ...step, ...committed.get(step.id)! } : step),
    ));
    setDragPositions((current) => {
      const next = new Map(current);
      for (const change of positions) {
        if (change.dragging) next.set(change.id, change.position);
        else next.delete(change.id);
      }
      return next;
    });
  };

  function validConnection({ source, target, sourceHandle, targetHandle }: Connection | Edge) {
    const nodes = activeNodes;
    const from = nodes.find((step) => step.id === source);
    if (locked || !from || !isLinkType(sourceHandle)) return false;
    if (targetHandle === 'return') {
      return sourceHandle === 'next' && !from.loop && from.action !== 'StopTask' && loopOwners(nodes).get(source) === target;
    }
    if (from.action === 'StopTask' && sourceHandle !== 'onMiss') return false;
    return (sourceHandle !== 'body' || !!from.loop) && canLink(nodes, source, target);
  }

  function linkPatch(step:Step, sourceHandle:LinkType, target:string, targetHandle?:string|null, previousTarget?:string, previousInput?:string) {
    let patch: Partial<Step>;
    if (sourceHandle.startsWith('case-') && step.policy?.cases) patch = {policy:{...step.policy,cases:step.policy.cases.map((c,i)=>sourceHandle===`case-${i}` ? {...c,target} : c)}};
    else if (sourceHandle === 'body' && step.loop) patch = { loop: { ...step.loop, body: target } };
    else if (sourceHandle === 'onMiss' && step.policy) patch = {policy:{...step.policy,onMiss:target}};
    else if (sourceHandle === 'onError') patch = { onError: target };
    else if (step.loop) patch = { next: target };
    else {
      const order = nextNodes(step);
      const index = previousInput !== 'return' && previousTarget ? order.indexOf(previousTarget) : -1;
      if (targetHandle !== 'return' && order.includes(target) && order[index] !== target) {
        void message.info('下一步已包含这个节点');
        return;
      }
      if (index >= 0) {
        if (targetHandle === 'return') order.splice(index, 1);
        else order[index] = target;
      } else if (targetHandle !== 'return') order.push(target);
      patch = { ...assignNext(order), ...(previousInput === 'return' && targetHandle !== 'return' ? {breakLoop:undefined} : {}), returnTo: targetHandle === 'return' ? target : previousInput === 'return' ? undefined : step.returnTo };
    }
    return patch;
  }

  function updateLink(connection: Connection, previousTarget?: string, previousInput?: string) {
    const { source, target, sourceHandle, targetHandle } = connection;
    if (!isLinkType(sourceHandle) || !validConnection(connection)) return;
    const step = activeNodes.find((item) => item.id === source);
    if (!step) return;
    const patch = linkPatch(step, sourceHandle, target, targetHandle, previousTarget, previousInput);
    if (!patch) return;
    if (!updateStep(source, patch)) return;
    setSelectedEdge(linkId(source, sourceHandle, target, targetHandle));
  }

  function disconnect(edge: Edge) {
    if (locked || !isLinkType(edge.sourceHandle)) return;
    const step = activeNodes.find((item) => item.id === edge.source);
    if (!step) return;
    if (edge.targetHandle === 'return') updateStep(edge.source, { returnTo: undefined, breakLoop: undefined });
    else if (edge.sourceHandle === 'next') updateStep(edge.source, assignNext(nextNodes(step).filter((target) => target !== edge.target)));
    else if (edge.sourceHandle === 'body' && step.loop) updateStep(edge.source, { loop: { ...step.loop, body: undefined } });
    else if (edge.sourceHandle.startsWith('case-') && step.policy?.cases) updateStep(edge.source,{policy:{...step.policy,cases:step.policy.cases.map((c,i)=>edge.sourceHandle===`case-${i}` ? {...c,target:undefined} : c)}});
    else if (edge.sourceHandle === 'onMiss' && step.policy) updateStep(edge.source,{policy:{...step.policy,onMiss:undefined}});
    else updateStep(edge.source, { onError: undefined });
    setSelectedEdge(undefined);
  }

  function removeStep(stepId: string) {
    edit((current) => {
      const next = patchActiveNodes(
        current,
        (nodes) => detachReturns(nodes, nodes.filter(({ id }) => id !== stepId).map((step) => ({
          ...step, ...assignNext(nextNodes(step).filter((id) => id !== stepId)),
          onError: step.onError === stepId ? undefined : step.onError,
          policy: step.policy && {...step.policy,onMiss:step.policy.onMiss===stepId ? undefined : step.policy.onMiss,cases:step.policy.cases?.map(c=>c.target===stepId ? {...c,target:undefined} : c)},
          breakLoop: step.returnTo === stepId ? undefined : step.breakLoop,
          returnTo: step.returnTo === stepId ? undefined : step.returnTo,
          loop: step.loop && { ...step.loop, body: step.loop.body === stepId ? undefined : step.loop.body,
            swipe: step.loop.swipe === stepId ? undefined : step.loop.swipe },
        }))),
        activeSubflow?.entry === stepId ? { entry: activeNodes.find((n) => n.id !== stepId && !listener(n))?.id ?? '' } : undefined,
      );
      if (activeSubflowId) return next;
      return {
        ...next,
        manifest: { ...next.manifest, tasks: next.manifest.tasks.map((task) => task.entry === stepId ? { ...task, entry: '' } : task) },
      };
    });
    setSelected(undefined);
    setSelectedEdge(undefined);
  }

  function addStep(loop = false, at?: CanvasNode['position'], copy?: Step, preset?: Partial<Step>, link?: typeof dropLink, after?: Step) {
    if (!draft || locked) return;
    setPaletteOpen(false);
    const stepId = `step_${globalThis.crypto?.randomUUID?.() ?? Math.random().toString(36).slice(2)}`;
    const viewport = flow.current?.getViewport() ?? { x: 0, y: 0, zoom: 1 };
    const inset = focus ? 24 : tab && window.innerWidth >= 900 ? 390 : 84;
    const left = (inset - viewport.x) / viewport.zoom;
    const top = (24 - viewport.y) / viewport.zoom;
    const right = ((canvas.current?.clientWidth ?? 420) - (focus ? 24 : panelWidth + 24) - viewport.x) / viewport.zoom;
    const height = loop || copy?.loop || preset?.loop ? 177 :
      (copy ?? preset)?.policy?.miss === 'branch' ? 168 : 141;
    const position = at ?? vacant(boxes, { x: left, y: top }, 242, height, right);
    const base = copy ? nodeName(copy) + ' 副本' : loop ? '循环' : preset?.label ?? '新节点';
    const names = new Set(activeNodes.map(nodeName));
    let label = base;
    for (let i = 2; names.has(label); i++) label = base + ' ' + i;
    const belowCanvas = !at && position.y * viewport.zoom + viewport.y + height * viewport.zoom > (canvas.current?.clientHeight ?? 440);
    const nextViewport = belowCanvas ? { ...viewport, y: 72 - position.y * viewport.zoom } : (activeSubflow?.viewport ?? draft.viewport);
    const created: Step = copy ? { ...structuredClone(copy), id: stepId, label, ...position,
      next: undefined, nextBranches: undefined, jumpBack: undefined, errorJumpBack: undefined, onError: undefined, returnTo: undefined, breakLoop: undefined,
      policy: copy.policy && {...copy.policy, onMiss: undefined,cases:copy.policy.cases?.map(c=>({...structuredClone(c),target:undefined}))},
      loop: copy.loop && { ...copy.loop, body: undefined, swipe: undefined } } :
    { id: stepId, recognition: 'DirectHit', action: 'DoNothing', ...preset, label,
      ...(loop ? { loop: { mode: 'count' as const, limit: 3 } } : {}), ...position };
    let linkedNodes: Step[] | undefined;
    if (after) {
      Object.assign(created,assignNext(nextNodes(after)),{jumpBack:after.jumpBack});
      linkedNodes = activeNodes.map(n=>n.id===after.id ? {...n,...assignNext([created.id]),jumpBack:undefined} : n).concat(created);
      const conflict = loopConflict(linkedNodes);
      if (conflict) { void message.warning(conflict); return; }
    }
    if (link) {
      setDropLink(undefined);
      const source = activeNodes.find(n => n.id === link.source);
      if (!source || activeSubflowId !== link.scope || mode !== 'canvas') return;
      if (edges.some(edge => edge.source === source.id && edge.sourceHandle === link.port)) {
        void message.warning('此出口已有连线，原连线已保留');
        return;
      }
      const patch = linkPatch(source, link.port, created.id);
      if (!patch) return;
      linkedNodes = activeNodes.map(node => node.id === source.id ? {...node,...patch} : node).concat(created);
      const conflict = loopConflict(linkedNodes);
      if (conflict) { void message.warning(conflict); return; }
    }
    edit((current) => {
      const patched = patchActiveNodes(
        current,
        (nodes) => linkedNodes ?? [...nodes, created],
        activeSubflow ? { viewport: nextViewport, ...(activeSubflow.entry ? {} : { entry: stepId }) } : undefined,
      );
      return activeSubflowId ? patched : { ...patched, viewport: nextViewport };
    });
    if (belowCanvas && nextViewport) void flow.current?.setViewport(nextViewport);
    selectNode(stepId);
  }

  const [snippet,setSnippet]=useState<string>();
  const [parsedSnippet,setParsedSnippet]=useState<Step[]>();
  const stashKey='autohub:stash:'+id;
  function stashDraft(restore:boolean){
    if(!id||!draft||locked)return;
    try{
      if(!restore){
        if(sessionStorage.getItem(stashKey)&&!window.confirm('覆盖本标签页中该流程的暂存版本？'))return;
        const {manifest,nodes,subflows,defaults,taskDefaults,revision}=draft;
        sessionStorage.setItem(stashKey,JSON.stringify({manifest,nodes,subflows,defaults,taskDefaults,revision,time:new Date().toLocaleString()}));
        void message.success('已暂存到当前浏览器标签页，关闭标签页后清除');return;
      }
      const raw=sessionStorage.getItem(stashKey);
      if(!raw){void message.info('当前标签页还没有暂存版本');return;}
      const {manifest,nodes,subflows,defaults,taskDefaults,revision,time}=JSON.parse(raw);
      if(manifest.id!==draft.manifest.id||!Array.isArray(nodes))throw Error();
      if(!window.confirm('恢复 '+time+' 的暂存内容？暂存版本 '+revision+'，当前版本 '+draft.revision+'。保留当前图片和模型，恢复后会自动保存，可撤销。'))return;
      edit(cur=>({...cur,manifest,nodes,subflows,defaults,taskDefaults}));
      setGroup([]);setSelected(undefined);setSelectedEdge(undefined);setActiveSubflowId(null);
    }catch{void message.error('暂存不可用，请检查浏览器存储空间或暂存内容');}
  }
  function shareNodes(){
    const ids=new Set(group.length?group:selected?[selected]:[]);
    const nodes=activeNodes.filter(n=>ids.has(n.id));
    if(!nodes.length||nodes.length>100){void message.warning('请选择 1 至 100 个节点');return;}
    if(!window.confirm('文件将包含节点参数、脚本和请求内容，请检查敏感信息后再分享。图片、模型和子流程定义需另行提供。'))return;
    const url=URL.createObjectURL(new Blob([JSON.stringify({format:'autohub.nodes.v1',nodes},null,2)],{type:'application/json'}));
    const link=document.createElement('a');link.href=url;link.download='workflow-nodes.json';link.click();
    setTimeout(()=>URL.revokeObjectURL(url),1000);
  }
  function importNodes(nodes:Step[]){
    const prefix='step_'+(globalThis.crypto?.randomUUID?.()??Math.random().toString(36).slice(2))+'_';
    const ids=new Map(nodes.map((n,i)=>[n.id,prefix+i]));
    const ref=(key?:string)=>key?ids.get(key):undefined;
    const left=Math.min(...nodes.map(n=>n.x)),top=Math.min(...nodes.map(n=>n.y));
    const base=Math.max(0,...activeNodes.map(n=>n.y+300));
    const missing=new Set<string>();
    function required(key?:string){
      if(key&&!ids.has(key))missing.add(key);
      return ref(key);
    }
    function recognitionRefs(spec:RecognitionSpec):RecognitionSpec{
      return {...spec,roiReference:required(spec.roiReference),conditions:spec.conditions?.map(c=>({
        ...c,node:required(c.node),inline:c.inline&&recognitionRefs(c.inline)
      }))};
    }
    const anchor=(p:RelativePosition)=>p.mode==='anchor'?{...p,anchor:required(p.anchor)}:p;
    const placed=nodes.map((n):Step=>({...n,...recognitionRefs(n),id:ids.get(n.id)!,x:40+n.x-left,y:base+n.y-top,
      coordinates:n.coordinates&&Object.fromEntries(Object.entries(n.coordinates).map(([key,p])=>[key,anchor(p)])),
      ...assignNext(nextNodes(n).flatMap(k=>ids.has(k)?[ids.get(k)!]:[])),
      jumpBack:n.jumpBack?.flatMap(k=>ids.has(k)?[ids.get(k)!]:[]),
      onError:ref(n.onError),returnTo:ref(n.returnTo),breakLoop:ref(n.returnTo)?n.breakLoop:undefined,
      policy:n.policy&&{...n.policy,onMiss:ref(n.policy.onMiss),cases:n.policy.cases?.map(c=>({...c,target:ref(c.target),spec:c.spec&&recognitionRefs(c.spec)}))},
      loop:n.loop&&{...n.loop,body:required(n.loop.body),swipe:required(n.loop.swipe),condition:n.loop.condition&&recognitionRefs(n.loop.condition),region:n.loop.region&&anchor(n.loop.region)}
    }));
    if(missing.size){
      void message.error('缺少依赖节点，请将以下节点一起导出：'+[...missing].slice(0,6).join('、'));return;
    }
    edit(cur=>patchActiveNodes(cur,prev=>[...prev,...placed]));
    setParsedSnippet(undefined);setSnippet(undefined);focusNode(placed[0].id,activeSubflowId);
    void message.success('已导入，请核对入口、跨片段连线和资源引用');
  }
  function insertSteps(specs:Preset[],title:string,chain=true){
    if(!draft||locked||!specs.length)return;
    const lastY=activeNodes.reduce((max,n)=>Math.max(max,n.y),-240);
    const prefix='step_'+(globalThis.crypto?.randomUUID?.()??Math.random().toString(36).slice(2))+'_';
    const placed:Step[]=specs.map((spec,i)=>({
      recognition:'DirectHit',action:'DoNothing',group:title,...spec,
      id:prefix+i,x:40+(i%4)*305,y:lastY+320+Math.floor(i/4)*245,
      ...(chain && i+1<specs.length?{next:prefix+(i+1)}:{})
    }));
    const first=placed[0];
    const placeholder=activeNodes.length===1&&activeNodes[0].id==='Start'&&activeNodes[0].action==='DoNothing'
      &&activeNodes[0].recognition==='DirectHit'&&!activeNodes[0].next&&!activeNodes[0].policy&&!activeNodes[0].loop;
    const attach=placeholder&&!listener(first);
    edit(current=>patchActiveNodes(current,nodes=>[
      ...nodes.map(n=>attach&&n.id==='Start'?{...n,next:first.id}:n), ...placed
    ],activeSubflow&&!activeSubflow.entry&&!listener(first)?{entry:first.id}:undefined));
    setLibrary(false);setRecorderDevice(undefined);
    focusNode(first.id,activeSubflowId);
    void message.success(attach?'已接入开始节点，可撤销':listener(first)?'已添加全局监听':'已插入 '+placed.length+' 个节点，请连接入口');
  }

  function insertRecording(actions:RecordedGesture[]){
    const specs:Preset[]=[];
    actions.forEach((item,i)=>{
      const previous=actions[i-1];
      if(previous&&recordWait){
        const gap=Math.min(30000,item.at-previous.at-(previous.duration??0));
        if(gap>=300)specs.push({label:'等待 '+gap+' 毫秒',action:'Sleep',duration:gap});
      }
      const position=(x:number,y:number):RelativePosition=>({mode:'screen',orientation:item.orientation,values:[x,y]});
      const from=position(item.x,item.y);
      if(item.kind==='tap')specs.push({label:'点击 '+(i+1),action:'Click',coordinates:{target:from}});
      else specs.push({label:'滑动 '+(i+1),action:'Swipe',duration:item.duration,coordinates:{begin:from,end:position(item.endX!,item.endY!)}});
    });
    insertSteps(specs,'真机录制');
  }

  function insertRecipe(kind:string) {
    const text=templateText.trim();
    const pkg=packageName.trim();
    const wait:Preset={label:'等待出现 · '+text,recognition:'OCR',expected:[text],action:'DoNothing',
      policy:{...policyDefaults('step'),attempts:30,intervalMs:500,timeoutMs:15000,miss:'stop'}};
    const recover:Preset={label:'恢复应用',action:'RestoreApp',package:pkg};
    switch(kind){
      case 'stable':insertSteps([{label:'等待页面稳定',stableMs:500}],'页面稳定');break;
      case 'scroll':{
        const point=(y:number):RelativePosition=>({mode:'screen',orientation:'portrait',values:[0.5,y]});
        importNodes([
          {id:'search',x:0,y:0,label:'滚动查找 · '+text,action:'DoNothing',recognition:'DirectHit',loop:{mode:'recognition',condition:{recognition:'OCR',expected:[text]},limit:10,compare:'match',body:'swipe'},next:'verify'},
          {id:'swipe',x:320,y:0,label:'向上滑动',recognition:'DirectHit',action:'Swipe',duration:450,stableMs:350,coordinates:{begin:point(0.78),end:point(0.28)},returnTo:'search'},
          {id:'verify',x:0,y:280,recognition:'OCR',action:'DoNothing',...wait,label:'确认已找到 · '+text}
        ]);setLibrary(false);break;
      }
      case 'hooks':insertSteps([{...wait,label:'执行前 · 检查页面'},{label:'业务动作（请配置）',stableMs:350},{...wait,label:'执行后 · 检查结果'}],'动作前后检查');break;
      case 'state':insertSteps([{...wait,label:'页面状态 · '+text,recognition:'Or',expected:undefined,conditions:text.split('，').map(v=>v.trim()).filter(Boolean).map(v=>({inline:{recognition:'OCR',expected:[v]}}))}],'页面状态');break;
      case 'combined':insertSteps([{...wait,label:'组合定位 · '+text,recognition:'And',expected:undefined,conditions:text.split('，').map(v=>v.trim()).filter(Boolean).map(v=>({inline:{recognition:'OCR',expected:[v]}})),boxIndex:0}],'组合定位');break;
      case 'wait':insertSteps([wait],'动态等待');break;
      case 'assert':insertSteps([{...wait,label:'断言 · '+text,policy:{...wait.policy!,attempts:1}}],'结果断言');break;
      case 'popup':insertSteps([{label:'关闭弹窗 · '+text,action:'Click',recognition:'OCR',expected:[text],
        policy:{...policyDefaults('listener'),maxHits:5,cooldownMs:2000}}],'全局弹窗');break;
      case 'recovery':insertSteps([{...recover,label:'异常恢复 · '+text,recognition:'OCR',expected:[text],
        policy:{...policyDefaults('listener'),maxHits:3,cooldownMs:5000}}],'全局恢复');break;
      case 'navigate':insertSteps([{label:'打开应用',action:'StartApp',launch:{...launchDefaults},package:pkg},wait,
        {label:'点击目标',recognition:'OCR',expected:[text],action:'Click'}],'页面导航');break;
      case 'lookup':insertSteps([{...wait,action:'Click',label:'等待并点击 · '+text}],'查找点击');break;
      case 'confirm':insertSteps([{label:'等待人工核对',action:'WaitForOperator',intervention:{mode:'manual',seconds:180,prompt:text}}],'人工检查点');break;
    }
  }

  function updateTask(index: number, delta: Partial<Action>) {
    edit((current) => ({ ...current, manifest: { ...current.manifest, tasks: current.manifest.tasks.map((task, i) => i === index ? { ...task, ...delta } : task) } }));
  }

  async function save(): Promise<Draft> {
    if (!draft) throw new Error('草稿尚未加载');
    if (saveInFlightRef.current) {
      const seqBefore = editSeqRef.current;
      try {
        const inFlightSaved = await (saveInFlightRef.current as Promise<Draft>);
        if (inFlightSaved && editSeqRef.current === seqBefore) return inFlightSaved;
      } catch {}
    }
    if (draft.revision && !dirty) return draft;
    const { manifest, nodes, subflows: draftSubflows, revision } = draft;
    const currentVp = flow.current?.getViewport();
    const viewport = !activeSubflowId ? (currentVp ?? draft.viewport) : draft.viewport;
    const syncedSubflows = activeSubflowId && currentVp
      ? (draftSubflows ?? []).map((sf) => (sf.id === activeSubflowId ? { ...sf, viewport: currentVp } : sf))
      : draftSubflows;
    const pluginId = manifest.id.trim();
    if (!pluginId || !manifest.name.trim()) {
      openPanel('settings');
      throw new Error('请填写插件标识和名称');
    }
    const buildPayload = (rev: number) => ({
      manifest: { ...manifest, id: pluginId, name: manifest.name.trim(), version: manifest.version.trim() },
      nodes,
      subflows: syncedSubflows,
      agentFiles: draft.agentFiles,
      revision: rev,
      viewport,
      defaults: draft.defaults,
      taskDefaults: draft.taskDefaults,
    });
    const effectiveRev = revision > 0 ? Math.max(revision, latestRevisionRef.current) : revision;
    const req = (async () => {
      try {
        return await api<Draft>(workflowPath(pluginId), await gzipJson('PUT', buildPayload(effectiveRev)));
      } catch (err) {
        if (effectiveRev > 0 && err instanceof APIError && err.status === 409) {
          const latest = await api<Draft>(workflowPath(pluginId));
          latestRevisionRef.current = Math.max(latestRevisionRef.current, latest.revision);
          return await api<Draft>(workflowPath(pluginId), await gzipJson('PUT', buildPayload(latest.revision)));
        }
        throw err;
      }
    })();
    saveInFlightRef.current = req;
    try {
      const saved = await req;
      latestRevisionRef.current = Math.max(latestRevisionRef.current, saved.revision);
      if (!draft.revision) { undo.current = []; redo.current = []; }
      setDraft(saved);
      setSaveError('');
      setDirty(false);
      // Keep the current canvas on the first save while making browser refresh reopen this draft.
      if (!id) window.history.replaceState(window.history.state, '', `${window.location.pathname}${window.location.search}#${editorPath(saved.manifest.id)}`);
      return saved;
    } finally {
      if (saveInFlightRef.current === req) saveInFlightRef.current = null;
    }
  }

  function focusNode(nodeId: string, subflowId?: string | null) {
    setMode('canvas');
    let targetSf = subflowId;
    if (targetSf === undefined && draft) {
      if (draft.nodes.some((n) => n.id === nodeId)) targetSf = null;
      else {
        const owner = (draft.subflows ?? []).find((sf) => sf.nodes.some((n) => n.id === nodeId));
        if (owner) targetSf = owner.id;
      }
    }
    if (targetSf !== undefined && targetSf !== activeSubflowId) {
      setActiveSubflowId(targetSf);
    }
    setSelected(nodeId);
    setSelectedEdge(undefined);
    setGroup([]);
    requestAnimationFrame(() => requestAnimationFrame(() => {
      void flow.current?.fitView({ nodes: [{ id: nodeId }], duration: 300, maxZoom: 1.1, padding: 0.4 });
    }));
  }

  async function run(work: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setError('');
    setErrorNodeId(undefined);
    setValidationIssues([]);
    try { await work(); }
    catch (failure) {
      setError((failure as Error).message);
      const nodeId = failure instanceof APIError ? failure.details?.nodeId : undefined;
      const issues = failure instanceof APIError ? failure.details?.errors : undefined;
      if (issues && issues.length > 0) setValidationIssues(issues);
      if (nodeId) {
        setErrorNodeId(nodeId);
        focusNode(nodeId);
      }
    }
    finally { setBusy(false); }
  }

  async function changeResource(name: string, file?: File, kind?: ModelKind) {
    const current = await save();
    const endpoint = kind
      ? `${workflowPath(current.manifest.id)}/models?kind=${kind}&name=${encodeURIComponent(name)}`
      : imagePath(current.manifest.id, name);
    let revised: Draft;
    if (file && kind) {
      setResourceUploadPercent(0);
      try {
        const { uploadId } = await uploadFileChunked(file, {
          onProgress: (percent) => setResourceUploadPercent(percent),
        });
        revised = await api<Draft>(`${endpoint}&revision=${current.revision}`, {
          method: 'POST',
          headers: { 'X-Upload-Id': uploadId },
        });
      } finally {
        setResourceUploadPercent(null);
      }
    } else {
      revised = await api<Draft>(`${endpoint}&revision=${current.revision}`, {
        method: file ? 'POST' : 'DELETE', body: file,
      });
    }
    undo.current = [];
    redo.current = [];
    setDraft(revised);
    void message.success(file ? '资源已上传' : '资源已删除');
  }

  function mutateResource(name: string, file?: File, kind?: ModelKind) {
    if (!locked) return run(() => changeResource(name, file, kind));
  }

  async function uploadTemplate(file: File) {
    if (locked) throw new Error('请等待当前操作完成');
    setBusy(true);
    try { await changeResource(file.name, file); }
    finally { setBusy(false); }
  }

  useEffect(() => { setNodePage('fields'); }, [selected, activeSubflowId]);
  useEffect(() => {
    const bar = flowBar.current;
    if (!bar) return;
    const scroll = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey || Math.abs(e.deltaX) >= Math.abs(e.deltaY) || bar.scrollWidth <= bar.clientWidth) return;
      e.preventDefault();
      bar.scrollLeft += e.deltaY * (e.deltaMode === 1 ? 16 : e.deltaMode === 2 ? bar.clientWidth : 1);
    };
    bar.addEventListener('wheel', scroll, {passive:false});
    return () => bar.removeEventListener('wheel', scroll);
  }, [mode, !!draft]);
  useEffect(() => {
    flowBar.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({block:'nearest', inline:'nearest'});
  }, [activeSubflowId, mode, !!draft]);
  const step = activeNodes.find(({ id }) => id === selected);
  const edge = edges.find(item => item.id === selectedEdge);
  const edgeChoices = useMemo(() => {
    if (!edge) return [];
    // Exclude all ancestors in a single traversal, including branch and loop-body edges.
    const parents = new Map<string,string[]>();
    const excluded = new Set<string>();
    for (const link of edges) {
      if (link.targetHandle === 'return') continue;
      if (link.source === edge.source && link.sourceHandle === edge.sourceHandle) excluded.add(link.target);
      const list = parents.get(link.target) ?? [];
      list.push(link.source);
      parents.set(link.target,list);
    }
    const stack = [edge.source];
    while (stack.length) {
      const id = stack.pop()!;
      if (excluded.has(id)) continue;
      excluded.add(id);
      stack.push(...(parents.get(id) ?? []));
    }
    return activeNodes.filter(node => !listener(node) && !excluded.has(node.id))
      .map(node => ({value:node.id,label:nodeName(node)+' · '+node.id}));
  },[activeNodes,edge,edges]);
  type Visit = { scope: string | null; node: string };
  const [visits, setVisits] = useState({ entries: [] as Visit[], index: -1 });
  const currentNode = step?.id;
  const nodeDefaults = useMemo(() => {
    if (!draft || !currentNode || activeSubflowId || !draft.taskDefaults) return draft?.defaults;
    const byId = new Map(activeNodes.map(node => [node.id, node]));
    let owner: string | undefined;
    for (const task of draft.manifest.tasks) {
      if (!task.entry || !downstream(byId,task.entry).has(currentNode)) continue;
      if (owner !== undefined) return draft.defaults;
      owner = task.id;
    }
    return owner === undefined ? draft.defaults : {...draft.defaults, ...draft.taskDefaults[owner]};
  }, [currentNode, activeSubflowId, activeNodes, draft?.manifest.tasks, draft?.defaults, draft?.taskDefaults]);
  useEffect(() => {
    setVisits({ entries: [], index: -1 });
  }, [id]);
  useEffect(() => {
    if (!currentNode) return;
    setVisits(previous => {
      const current = previous.entries[previous.index];
      if (current?.scope === activeSubflowId && current.node === currentNode) return previous;
      const entries = previous.entries.slice(0, previous.index + 1).slice(-49);
      entries.push({ scope: activeSubflowId, node: currentNode });
      return { entries, index: entries.length - 1 };
    });
  }, [id, currentNode, activeSubflowId]);
  function visitIndex(direction: number) {
    for (let i = visits.index + direction; i >= 0 && i < visits.entries.length; i += direction) {
      const {scope, node} = visits.entries[i];
      const nodes = scope === null ? draft?.nodes : draft?.subflows?.find(sf => sf.id === scope)?.nodes;
      if (nodes?.some(n => n.id === node)) return i;
    }
    return -1;
  }
  function navigateTo(index: number) {
    const target = visits.entries[index];
    if (!target) return;
    setVisits({...visits, index});
    focusNode(target.node, target.scope);
  }
  const previousVisit = visitIndex(-1);
  const nextVisit = visitIndex(1);

  // Keep the selected node clear of floating panels without moving the viewport during a drag.
  useEffect(() => {
    if (!selected || focus || mode !== 'canvas' || dragPositions.size || dragging.current) return;
    const instance = flow.current;
    if (!instance || !canvas.current) return;
    const node = canvasNodes.find(item => item.id === selected);
    if (!node) return;
    const viewport = instance.getViewport();
    const left = tab ? toolWidth+88 : 76;
    const right = canvas.current.clientWidth - panelWidth - 32;
    const width = (node.measured?.width ?? 242) * viewport.zoom;
    if (right - left < width) return;
    const x = node.position.x * viewport.zoom + viewport.x;
    const offset = Math.max(left, Math.min(right - width, x)) - x;
    if (Math.abs(offset) > 1) void instance.setViewport({ ...viewport, x: viewport.x + offset });
  }, [selected, tab, mode, focus, panelWidth, toolWidth, dragPositions.size]);

  function positionNodes(positions: Map<string, Point>, includeView = false) {
    edit(current => patchActiveNodes(current, (nodes) => nodes.map(n => positions.has(n.id) ? { ...n, ...positions.get(n.id) } : n)), includeView);
  }

  function tidy() {
    if (!draft || locked) return;
    const entries = activeSubflow ? (activeSubflow.entry ? [activeSubflow.entry] : []) : draft.manifest.tasks.map(t => t.entry);
    positionNodes(arrange(boxes, entries, edges), true);
    setTab(undefined);
    setSelected(undefined);
    setSelectedEdge(undefined);
    setGroup([]);
    requestAnimationFrame(() => void flow.current?.fitView({ maxZoom: 1, padding: 0.2 }));
  }

  function updateSelection(patch:Partial<Step>){
    const ids=new Set(group);
    if(patch.disabled && activeNodes.some(node=>ids.has(node.id)&&(node.loop||node.policy))){
      void message.warning('所选节点包含循环或识别策略，取消选中这些节点后再禁用');
      return;
    }
    edit(current=>patchActiveNodes(current,nodes=>nodes.map(node=>ids.has(node.id)?{...node,...patch}:node)));
  }

  function assignTimeout() {
    const eligible=activeNodes.filter(n=>group.includes(n.id)&&!n.loop&&!n.policy?.cases&&!listener(n)&&n.action!=='StopTask'&&n.action!=='CallSubflow');
    if (!eligible.length) { void message.warning('所选节点均不支持设置后继识别超时'); return; }
    let timeout:number|null=null;
    const ids=new Set(eligible.map(n=>n.id));
    modal.confirm({
      title:'设置后继识别超时',
      content:<Flex vertical gap={8}>
        <span>将更新 {ids.size} 个节点，跳过 {group.length-ids.size} 个不适用节点。</span>
        <InputNumber autoFocus min={0} max={120000} precision={0} style={{width:'100%'}} aria-label="批量超时毫秒" placeholder="0–120000 毫秒" onChange={value=>{timeout=value;}}/>
      </Flex>,
      okText:'应用超时',cancelText:'取消',
      onOk:()=>{
        if(timeout==null){void message.warning('请输入超时时间');return Promise.reject();}
        const value=timeout;
        edit(current=>patchActiveNodes(current,nodes=>nodes.map(node=>ids.has(node.id)?{...node,timeout:value}:node)));
      },
    });
  }

  function assignGroup(){
    const labels=new Set(activeNodes.filter(node=>group.includes(node.id)).map(node=>node.group));
    let label=labels.size===1?[...labels][0]??'':'';
    modal.confirm({
      title:'为 '+group.length+' 个节点设置分组',
      content:<Input autoFocus maxLength={32} defaultValue={label} aria-label="分组名" placeholder="填写分组名" onChange={event=>{label=event.target.value.trim();}}/>,
      okText:'应用分组',cancelText:'取消',
      onOk:()=>{
        if(!label){void message.warning('请填写分组名');return Promise.reject();}
        updateSelection({group:label});
      },
    });
  }

  function align(axis: 'x' | 'y', distribute: boolean) {
    const items = boxes.filter(b => group.includes(b.id)).sort((a,b) => a[axis] - b[axis]);
    if (items.length < 2) return;
    const dimension = axis === 'x' ? 'width' : 'height';
    const last = items[items.length-1];
    let cursor = items[0][axis];
    const gap = Math.max(axis === 'x' ? 116 : 70, (last[axis]+last[dimension]-cursor-items.reduce((sum,b) => sum+b[dimension],0))/(items.length-1));
    const positions = new Map<string, Point>();
    for (const b of items) {
      positions.set(b.id, { x:b.x, y:b.y, [axis]:cursor });
      if (distribute) cursor += gap+b[dimension];
    }
    if (!distribute) {
      const cross = axis === 'x' ? 'y' : 'x';
      const size = cross === 'x' ? 'width' : 'height';
      let min = -Infinity;
      for (const b of items.sort((a,b) => a[cross] - b[cross])) {
        const pos = positions.get(b.id)!;
        pos[cross] = Math.max(pos[cross], min);
        min = pos[cross] + b[size] + (cross === 'x' ? 116 : 70);
      }
    }
    positionNodes(positions);
  }

  function restore(back: boolean) {
    const graph = (back ? undo : redo).current.pop();
    if (!draft || !graph) return;
    (back ? redo : undo).current.push({ manifest: draft.manifest, nodes: draft.nodes, subflows: draft.subflows, defaults:draft.defaults,taskDefaults:draft.taskDefaults,
      ...(graph.viewport && { viewport: flow.current?.getViewport() }) });
    if (graph.viewport) void flow.current?.setViewport(graph.viewport);
    setGroup([]);
    setDraft({ ...draft, ...graph });
    setSelectedEdge(undefined);
    const restoredNodes = activeSubflowId
      ? (graph.subflows ?? []).find((sf) => sf.id === activeSubflowId)?.nodes ?? []
      : graph.nodes;
    if (!restoredNodes.some(n => n.id === selected)) setSelected(undefined);
    setDirty(true);
  }

  function command(key: string, at?: CanvasNode['position']) {
    if (locked || !draft || mode !== 'canvas' || dragPositions.size) return;
    switch (key) {
      case 'toggleDisabled':
        if (step && !step.loop && !step.policy) updateStep(step.id,{disabled:step.disabled ? undefined : true});
        break;
      case 'locate':
        if(step) focusNode(step.id,activeSubflowId);
        break;
      case 'save': void run(async () => { await save(); void message.success('草稿已保存'); }); break;
      case 'undo': restore(true); break;
      case 'redo': restore(false); break;
      case 'node': addStep(false, at); break;
      case 'loop': addStep(true, at); break;
      case 'copy': if (step) setClipboard(step); break;
      case 'paste': if (clipboard) addStep(false, at, clipboard); break;
      case 'duplicate': if (step) addStep(false, undefined, step); break;
      case 'delete':
        if (group.length > 1) {
          const targets = new Set(group);
          edit((current) => {
            const next = patchActiveNodes(
              current,
              (nodes) => detachReturns(nodes, nodes.filter((n) => !targets.has(n.id)).map((n) => ({
                ...n, ...assignNext(nextNodes(n).filter((id) => !targets.has(id))),
                onError: n.onError && targets.has(n.onError) ? undefined : n.onError,
                policy: n.policy && { ...n.policy, onMiss: n.policy.onMiss && targets.has(n.policy.onMiss) ? undefined : n.policy.onMiss, cases: n.policy.cases?.map((c) => c.target && targets.has(c.target) ? { ...c, target: undefined } : c) },
                breakLoop: n.returnTo && targets.has(n.returnTo) ? undefined : n.breakLoop,
                returnTo: n.returnTo && targets.has(n.returnTo) ? undefined : n.returnTo,
                loop: n.loop && { ...n.loop, body: n.loop.body && targets.has(n.loop.body) ? undefined : n.loop.body, swipe: n.loop.swipe && targets.has(n.loop.swipe) ? undefined : n.loop.swipe },
              }))),
              activeSubflow && targets.has(activeSubflow.entry) ? { entry: activeNodes.find((n) => !targets.has(n.id) && !listener(n))?.id ?? '' } : undefined,
            );
            if (activeSubflowId) return next;
            return {
              ...next,
              manifest: { ...next.manifest, tasks: next.manifest.tasks.map((t) => targets.has(t.entry) ? { ...t, entry: '' } : t) },
            };
          });
          setGroup([]); setSelected(undefined); setSelectedEdge(undefined);
          break;
        }
        if (edge) disconnect(edge); else if (step) removeStep(step.id); break;
      case 'fit': void flow.current?.fitView({ maxZoom: 1, padding: 0.18 }); break;
      case 'clear': setGroup([]); setTab(undefined); setSelected(undefined); setSelectedEdge(undefined); break;
    }
  }

  useEffect(() => {
    function keydown(event: KeyboardEvent) {
      if (mode !== 'canvas' || locked || event.defaultPrevented || event.isComposing || event.altKey ||
          document.querySelector('.ant-modal-wrap:not([style*="display: none"]), .ant-popover:not(.ant-popover-hidden), .ant-dropdown:not(.ant-dropdown-hidden), .ant-select-dropdown:not(.ant-select-dropdown-hidden), .ant-drawer-open.ant-drawer:has(.ant-drawer-mask)')) return;
      const mod = event.ctrlKey || event.metaKey;
      const key = event.key.toLowerCase();
      const editing = event.target instanceof Element && event.target.closest('input,textarea,select,[contenteditable],.ant-select,.cm-editor');
      if (editing && !(mod && key === 's')) return;
      if (event.target instanceof Element && event.target.closest('.ant-drawer, .ant-dropdown, .ant-modal, [role="dialog"]')) return;
      if(key==='escape'&&focus&&!mod){event.preventDefault();setFocus(false);return;}
      if (!mod && event.target instanceof Element && event.target !== document.body && !event.target.closest('.workflow-canvas')) return;
      if (key === 'f' && event.shiftKey && !mod && event.target instanceof Element &&
          (event.target === document.body || event.target.closest('.workflow-canvas'))) {
        event.preventDefault();
        if (!event.repeat) setFocus(value => !value);
        return;
      }
      const keys: Record<string, string> = mod
        ? { s: 'save', z: event.shiftKey ? 'redo' : 'undo', y: 'redo', d: 'duplicate', c: 'copy', v: 'paste' }
        : { delete: 'delete', backspace: 'delete', escape: 'clear', f: 'fit', n: 'node' };
      if ((key === 'c' && !step) || (key === 'v' && !clipboard)) return;
      if (!keys[key] || (mod && key === 'c' && window.getSelection()?.toString())) return;
      event.preventDefault();
      if (!event.repeat) command(keys[key]);
    }
    window.addEventListener('keydown', keydown);
    return () => window.removeEventListener('keydown', keydown);
  });

  useEffect(() => {
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      if (dirty || jsonDirty) {
        e.preventDefault();
        e.returnValue = '';
      }
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => window.removeEventListener('beforeunload', onBeforeUnload);
  }, [dirty, jsonDirty]);

  useEffect(() => {
    if (draft?.revision) {
      latestRevisionRef.current = Math.max(latestRevisionRef.current, draft.revision);
    }
    if (dirty) editSeqRef.current += 1;
  }, [draft, dirty]);

  useEffect(() => {
    if (!draft || draft.revision <= 0 || !dirty || jsonDirty || busy) return;
    const snapSeq = editSeqRef.current;
    const snapDraft = draft;
    const timer = window.setTimeout(() => {
      if (saveInFlightRef.current) return;
      const pluginId = snapDraft.manifest.id.trim();
      if (!pluginId || !snapDraft.manifest.name.trim()) return;
      const buildPayload = (rev: number) => ({
        manifest: { ...snapDraft.manifest, id: pluginId, name: snapDraft.manifest.name.trim(), version: snapDraft.manifest.version.trim() },
        nodes: snapDraft.nodes,
        subflows: snapDraft.subflows,
        agentFiles: snapDraft.agentFiles,
        revision: rev,
        viewport: snapDraft.viewport,
        defaults: snapDraft.defaults,
        taskDefaults: snapDraft.taskDefaults,
      });
      const effectiveRev = Math.max(snapDraft.revision, latestRevisionRef.current);
      const req = (async () => {
        try {
          return await api<Draft>(workflowPath(pluginId), await gzipJson('PUT', buildPayload(effectiveRev)));
        } catch (err) {
          if (err instanceof APIError && err.status === 409) {
            const latest = await api<Draft>(workflowPath(pluginId));
            latestRevisionRef.current = Math.max(latestRevisionRef.current, latest.revision);
            return await api<Draft>(workflowPath(pluginId), await gzipJson('PUT', buildPayload(latest.revision)));
          }
          throw err;
        }
      })();
      saveInFlightRef.current = req;
      void req.then((saved) => {
        latestRevisionRef.current = Math.max(latestRevisionRef.current, saved.revision);
        setSaveError('');
        if (editSeqRef.current === snapSeq) {
          setDraft(saved);
          setDirty(false);
        } else {
          setDraft((cur) => cur && ({ ...cur, revision: saved.revision, images: saved.images }));
        }
      }).catch((error) => {
        setSaveError(error instanceof Error ? error.message : '请检查网络连接');
      }).finally(() => {
        if (saveInFlightRef.current === req) saveInFlightRef.current = null;
      });
    }, 3000);
    return () => window.clearTimeout(timer);
  }, [draft, dirty, jsonDirty, busy]);

  if (!draft) return <Flex vertical align="center" gap="middle" style={{ padding: 32 }}>
    {error ? <Alert type="error" showIcon title={error} /> : <Spin />}
    <Button onClick={() => history.push('/plugins')}>返回插件中心</Button>
  </Flex>;
  const { manifest, images } = draft;
  const models = draft.models ?? [];
  const menu = [
    { key: 'node', label: '添加节点　N' }, { key: 'loop', label: '添加循环' },
    ...(step ? [
      {key:'locate',label:'居中显示节点'},
      {key:'toggleDisabled',label:step.disabled?'启用节点':'禁用节点',disabled:!!(step.loop||step.policy)},
      { key: 'copy', label: '复制　Ctrl+C' }, { key: 'duplicate', label: '创建副本　Ctrl+D' }] : []),
    { key: 'paste', label: '粘贴　Ctrl+V', disabled: !clipboard },
    ...(edge || step ? [{ key: 'delete', label: (edge ? '断开连线' : '删除节点') + '　Del', danger: true }] : []),
    { key: 'undo', label: '撤销　Ctrl+Z', disabled: !undo.current.length },
    { key: 'redo', label: '重做　Ctrl+Shift+Z', disabled: !redo.current.length },
    { key: 'fit', label: '适应画布　F' }, { key: 'save', label: '保存草稿　Ctrl+S' },
  ];
  const lookupNode = (id: string) => draft.nodes.find((node) => node.id === id);
  const nodeOptions = draft.nodes.filter(n => !listener(n)).map((node) => ({ value: node.id, label: nodeName(node) }));
  const settings = <Form layout="vertical" component="div" disabled={locked}>
    <Field label="插件标识"><Input aria-label="插件标识" placeholder="例如 app-audit" value={manifest.id} disabled={draft.revision > 0} onChange={(event) => updateManifest({ id: event.target.value })} /></Field>
    <Field label="插件名称"><Input aria-label="插件名称" value={manifest.name} maxLength={80} onChange={(event) => updateManifest({ name: event.target.value })} /></Field>
    <Field label="版本"><Input aria-label="版本" placeholder="1.0.0" value={manifest.version} onChange={(event) => updateManifest({ version: event.target.value })} /></Field>
    <Field label="说明"><Input.TextArea aria-label="说明" rows={2} maxLength={1000} value={manifest.description} onChange={(event) => updateManifest({ description: event.target.value })} /></Field>
    <Field label="分辨率与方向适配">
      <Select
        aria-label="分辨率与方向适配"
        value={manifest.display?.mode ?? 'none'}
        onChange={(mode: 'none' | 'force_16_9' | 'widescreen_roi') => {
          if (mode === 'none') {
            updateManifest({ display: undefined });
          } else if (mode === 'force_16_9') {
            updateManifest({ display: { mode: 'force_16_9', width: 720, height: 1280, orientation: 'landscape', preserveNative: true } });
          } else {
            updateManifest({ display: { mode: 'widescreen_roi', orientation: 'landscape' } });
          }
        }}
        options={[
          { value: 'none', label: '不调整（默认）' },
          { value: 'force_16_9', label: '16:9 适配' },
          { value: 'widescreen_roi', label: '宽屏放宽 ROI（不改分辨率）' },
        ]}
      />
    </Field>
    {manifest.display?.mode === 'force_16_9' && <>
      <Field label="应用方向">
        <Select value={manifest.display.orientation === 'portrait' ? 'portrait' : 'landscape'} options={[
          { value: 'landscape', label: '横屏' }, { value: 'portrait', label: '竖屏' },
        ]} onChange={(orientation: 'landscape' | 'portrait') =>
          updateManifest({ display: { ...manifest.display!, orientation } })} />
      </Field>
      <Field label="分辨率策略">
        <Select value={manifest.display.preserveNative ? 'native' : 'fixed'}
          options={[
            { value: 'native', label: '已是 16:9 时保留原尺寸' },
            { value: 'fixed', label: `固定 ${manifest.display.width ?? 720} × ${manifest.display.height ?? 1280}` },
          ]} onChange={v => updateManifest({ display: { ...manifest.display!, preserveNative: v === 'native' } })} />
      </Field>
      <details>
        <summary><RightOutlined/>高级显示设置</summary>
        <Field label="屏幕密度（DPI）">
          <InputNumber aria-label="屏幕密度" min={120} max={640} precision={0} style={{width:'100%'}}
            placeholder="沿用设备 DPI" value={manifest.display.density}
            onChange={v => updateManifest({ display: { ...manifest.display!, density: v ?? undefined } })} />
        </Field>
        <Flex justify="space-between" align="center">
          <Tooltip title="仅在设备支持且应用锁定方向时开启，任务结束后恢复">忽略应用方向请求</Tooltip>
          <Switch size="small" aria-label="忽略应用方向请求" checked={!!manifest.display.ignoreAppOrientation}
            onChange={v => updateManifest({ display: { ...manifest.display!, ignoreAppOrientation: v } })} />
        </Flex>
      </details>
    </>}
    {draft.agentFiles && Object.keys(draft.agentFiles).length > 0 && (
      <Field label="Python Agent">
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          已挂载 {Object.keys(draft.agentFiles).length} 个脚本 · 入口 {manifest.agent?.entry || 'agent/main.py'}
        </Typography.Text>
      </Field>
    )}
    <details style={{ marginTop: 8 }}>
      <summary style={{ cursor: 'pointer', fontWeight: 500, marginBottom: 8 }}>插件级默认配置（超时 / 尝试次数）</summary>
      <DefaultsFields value={draft.defaults} onChange={(defaults) => edit((cur) => ({ ...cur, defaults }))} />
    </details>
  </Form>;
  const renderTasks = () => {
    const q = taskSearch.trim().toLowerCase();
    const visibleTasks = manifest.tasks
      .map((task, index) => ({ task, index }))
      .filter(({ task }) => !q || task.name.toLowerCase().includes(q) || task.id.toLowerCase().includes(q) || (task.group ?? '').toLowerCase().includes(q));
    return <Flex vertical gap="small">
      <Form layout="vertical" component="div" disabled={locked}>
        <Field label="单次任务总时限（秒，0 不限）">
          <InputNumber style={{ width: '100%' }} aria-label="单次任务总时限" min={0} max={86400} precision={0}
            value={manifest.budgetSeconds??0} onChange={value=>updateManifest({budgetSeconds:value||undefined})}/>
          <Typography.Text type="secondary" style={{ display: 'block', marginTop: 4, fontSize: 12 }}>
            适用于所有入口，从开始执行算起，包含循环、重试和等待人工操作的时间。
          </Typography.Text>
        </Field>
      </Form>
      {manifest.tasks.length > 6 && (
        <Input.Search
          allowClear
          size="small"
          placeholder={`搜索任务（共 ${manifest.tasks.length} 项）…`}
          value={taskSearch}
          onChange={(e) => setTaskSearch(e.target.value)}
        />
      )}
      {visibleTasks.map(({ task, index }) => <Card size="small" key={index} title={task.name || '未命名任务'} extra={
        <Button type="text" size="small" aria-label={`删除任务 ${index + 1}`} icon={<DeleteOutlined />} disabled={locked}
          onClick={() => updateManifest({ tasks: manifest.tasks.filter((_, i) => i !== index) })} />
      }><Form layout="vertical" component="div" disabled={locked}>
        <Field label="任务标识"><Input aria-label={`任务标识 ${index + 1}`} value={task.id} onChange={(event) => updateTask(index, { id: event.target.value })} /></Field>
        <Field label="任务名称"><Input aria-label={`任务名称 ${index + 1}`} value={task.name} onChange={(event) => updateTask(index, { name: event.target.value })} /></Field>
        <Field label="入口节点"><Select aria-label={`入口节点 ${index + 1}`} allowClear placeholder="选择入口节点" options={nodeOptions} value={task.entry || undefined} onChange={(entry) => updateTask(index, { entry: entry ?? '' })} /></Field>
        {task.id && <details style={{ marginTop: 6 }}>
          <summary style={{ cursor: 'pointer', fontSize: 12, marginBottom: 6 }}>任务级默认配置（覆盖插件默认）</summary>
          <DefaultsFields
            value={draft.taskDefaults?.[task.id]}
            inherited={draft.defaults}
            onChange={(next) => edit((cur) => {
              const copy = { ...(cur.taskDefaults ?? {}) };
              if (next) copy[task.id] = next; else delete copy[task.id];
              return { ...cur, taskDefaults: Object.keys(copy).length ? copy : undefined };
            })}
          />
        </details>}
      </Form></Card>)}
      <Button icon={<PlusOutlined />} disabled={locked} onClick={() => updateManifest({ tasks: [...manifest.tasks, { id: '', name: '', entry: '' }] })}>添加任务</Button>
    </Flex>;
  };
  const showNode = mode === 'canvas' && !focus && !!step;
  const moving = boxes.find(b => dragPositions.has(b.id));
  const fixed = boxes.filter(b => !dragPositions.has(b.id));
  const guideX = moving && fixed.some(b => Math.abs(b.x-moving.x)<2);
  const guideY = moving && fixed.some(b => Math.abs(b.y-moving.y)<2);
  const showTools = mode === 'canvas' && !focus;
  return <Flex vertical className="workflow-editor" data-docked={docked} data-dock-side={aiLayout.mode}
    data-theme={token.colorBgBase === '#000' ? 'dark' : 'light'}
    style={{
      '--ai-dock-width': `${aiLayout.width}px`,
      '--workflow-tool-width': `${toolWidth}px`, '--workflow-width': `${panelWidth}px`, '--workflow-text': token.colorText,
      '--workflow-base': token.colorBgLayout,
      '--workflow-border': token.colorBorder, '--workflow-surface': token.colorBgContainer,
      '--workflow-primary': token.colorPrimary, '--workflow-error': token.colorError,
      '--workflow-muted': token.colorTextSecondary,
    } as React.CSSProperties}>
    {saveError && unsaved && <Alert type="error" showIcon title={<Typography.Text copyable>{'自动保存失败，最新修改尚未保存。' + saveError}</Typography.Text>}
      action={<Button size="small" disabled={locked} onClick={() => void run(async () => { await save(); })}>重新保存</Button>} />}
    <header className="workflow-header">
      <Button type="text" title="返回插件中心" aria-label="返回插件中心" icon={<ArrowLeftOutlined />} onClick={() => {
        if (!unsaved || window.confirm('离开编辑器？尚有未保存的更改。')) history.push('/plugins');
      }} />
      <Popover trigger="click" placement="bottomLeft" title="流程标签" content={<Flex vertical gap={6} style={{maxHeight:'55vh',overflow:'auto'}}>
        {openTabs.map(key=><Flex key={key} gap={6}>
          <Button block type={key===id?'primary':'default'} disabled={locked||key===id||unsaved} onClick={()=>history.push(editorPath(key))}>{key}</Button>
          {key!==id&&<Button aria-label={'关闭标签 '+key} onClick={()=>setOpenTabs(prev=>prev.filter(x=>x!==key))}>×</Button>}
        </Flex>)}
        {unsaved&&<Typography.Text type="secondary">保存后可切换流程</Typography.Text>}
        <Select showSearch placeholder="打开流程" value={undefined} disabled={locked||unsaved} options={workflows.filter(key=>key!==id).map(value=>({value,label:value}))} onChange={key=>history.push(editorPath(key))}/>
      </Flex>}><Button size="small">标签 {openTabs.length}</Button></Popover>
      <button className="workflow-name" title="编辑插件信息" onClick={() => {
        openPanel('settings');
      }}>{manifest.name || '未命名插件'}</button>
      {onUpstream ? <Button type={updateAvailable?'link':'text'} size="small" className="workflow-version"
        title={unsaved?'保存后可检查上游更新':'上游同步'} disabled={locked||unsaved} onClick={onUpstream}>
        {manifest.version}{updateAvailable&&<UpstreamIcon/>}
      </Button> : <Typography.Text type="secondary" className="workflow-version">{manifest.version}</Typography.Text>}
      {unsaved && <span className="workflow-unsaved" role="img" aria-label="未保存" title="未保存" />}
      <span style={{ flex: 1 }} />
      {mode === 'canvas' && <>
        <Space.Compact>
          <Button size="small" aria-label="后退到上一节点" title={visits.entries[previousVisit]?.node ?? '暂无上一节点'}
            disabled={previousVisit < 0} onClick={() => navigateTo(previousVisit)} icon={<ArrowLeftOutlined />} />
          <Button size="small" aria-label="前进到下一节点" title={visits.entries[nextVisit]?.node ?? '暂无下一节点'}
            disabled={nextVisit < 0} onClick={() => navigateTo(nextVisit)} icon={<ArrowRightOutlined />} />
        </Space.Compact>
        <Select<string>
          showSearch
          allowClear
          size="small"
          aria-label="搜索定位节点"
          placeholder="搜索节点、类型或分组"
          style={{ width: 190 }}
          value={null}
          optionFilterProp="label"
          options={[
            {
              label: '主流程',
              options: (draft?.nodes ?? []).map((n) => ({
                value: `__main__::${n.id}`,
                label: `${nodeName(n)} · ${n.id}${n.group ? " · "+n.group : ""} · ${actionLabels[n.action]} · ${recognitionLabels[n.recognition]}${n.expected?.length ? ` · ${n.expected.join('/')}` : ''}`,
              })),
            },
            ...subflows.map((sf) => ({
              label: `子流程 · ${sf.name}`,
              options: sf.nodes.map((n) => ({
                value: `${sf.id}::${n.id}`,
                label: `${nodeName(n)} · ${n.id}${n.group ? " · "+n.group : ""} · ${actionLabels[n.action]} · ${recognitionLabels[n.recognition]}${n.expected?.length ? ` · ${n.expected.join('/')}` : ''}`,
              })),
            })),
          ]}
          onChange={(val) => {
            if (!val) return;
            const sep = val.indexOf('::');
            const sf = val.slice(0, sep);
            const nodeId = val.slice(sep + 2);
            focusNode(nodeId, sf === '__main__' ? null : sf);
          }}
        />
        <Button type="text" aria-label="一键整理布局" title="一键整理画布布局" icon={<ApartmentOutlined />} disabled={locked}
          onClick={() => positionNodes(arrange(boxes, activeSubflow ? (activeSubflow.entry ? [activeSubflow.entry] : []) : draft.manifest.tasks.map(t => t.entry), edges), true)} />
        <Button type="text" aria-label="撤销" title="撤销 (Ctrl+Z)" icon={<UndoOutlined />} disabled={locked || !undo.current.length} onClick={() => command('undo')} />
        <Button type="text" aria-label="重做" title="重做 (Ctrl+Shift+Z)" icon={<RedoOutlined />} disabled={locked || !redo.current.length} onClick={() => command('redo')} />
        <Button type="text" aria-label={focus ? '退出专注模式' : '专注模式'} title="专注模式 (Shift+F)"
          icon={focus ? <FullscreenExitOutlined /> : <FullscreenOutlined />} onClick={() => {
            setFocus(!focus); canvas.current?.focus();
          }} />
      </>}
      {focus&&<Button onClick={()=>setFocus(false)}>退出专注 · Esc</Button>}
      <Segmented<'canvas' | 'json'> value={mode} options={[{ value: 'canvas', label: '画布' }, { value: 'json', label: 'JSON' }]}
        onChange={(value) => {
          setMode(value);
          if (value === 'json') setJSONOpened(true);
        }} />
      <Space size="small">
        {analysisOpen && <FlowAnalysisPanel nodes={activeNodes} highlight={points=>{
          setTrace(points);
          if(points.length)focusNode(points[0].id,points[0].scope||null);
        }}
          entries={activeSubflow?[activeSubflow.entry]:manifest.tasks.map(t=>t.entry)}
          subflows={subflows} root={activeSubflowId??''} close={()=>setAnalysisOpen(false)} locate={(id,scope)=>focusNode(id,scope||null)} />}
        <Modal title="草稿历史" open={!!archive} footer={null} onCancel={()=>setArchive(undefined)}>
          <Flex vertical gap={12} style={{maxHeight:'65vh',overflow:'auto'}}>
            {unsaved && <Alert type="warning" title="请先保存当前修改，再恢复历史草稿。" />}
            {archive?.length===0 && <Empty description="下次保存时会保留当前版本" />}
            {archive?.map(entry=><Flex key={entry.revision} align="center" justify="space-between">
              <div><strong>修订 {entry.revision} · {entry.version}</strong>　{entry.nodes} 个主流程节点 · {entry.assets} 个资源<br />
                <Typography.Text type="secondary">{new Date(entry.archivedAt).toLocaleString()}</Typography.Text></div>
              <Popconfirm title={'恢复修订 '+entry.revision+' 的流程和资源？'} description="当前内容将归档。不会修改已发布的插件或撤销设备操作。" okText="恢复"
                onConfirm={()=>run(async()=>{
                  const restored=await api<Draft>(workflowPath(manifest.id)+'/restore',json('POST',{revision:draft.revision,target:entry.revision}));
                  undo.current=[];redo.current=[];setGroup([]);setSelected(undefined);setSelectedEdge(undefined);setActiveSubflowId(null);
                  setDraft(restored);setDirty(false);setSaveError('');setArchive(undefined);
                  void message.success('已创建修订 '+restored.revision);
                })}>
                <Button disabled={unsaved||locked}>恢复</Button>
              </Popconfirm>
            </Flex>)}
            {!!archive?.length && archive.length%50===0 && <Button onClick={()=>void run(async()=>{
              const more=await api<typeof archive>(workflowPath(manifest.id)+'/history?before='+archive[archive.length-1].revision);
              if (!more?.length) {void message.info('已到最早的版本');return;}
              setArchive([...archive,...more]);
            })}>加载更早版本</Button>}
          </Flex>
        </Modal>
        <Button icon={<RobotOutlined />} aria-label="AI 助手" aria-expanded={aiAssistOpen}
          onClick={() => setAiAssistOpen(!aiAssistOpen)}>AI 助手{!aiAssistOpen && assistantNotice && <span role="status"> · {assistantNotice}</span>}</Button>
        <Button disabled={locked} onClick={() => void run(async () => { await save(); void message.success('草稿已保存'); })}>保存草稿</Button>
        <Dropdown trigger={['click']} menu={{ items: [
          {key:'stash',icon: <SaveOutlined />, label: '暂存当前流程',disabled:!id||locked,onClick:()=>stashDraft(false)},
          {key:'restoreStash',icon: <RollbackOutlined />, label: '恢复暂存',disabled:!id||locked,onClick:()=>stashDraft(true)},
          {key:'shareNodes',icon: <DownloadOutlined />, label: '导出所选片段',disabled:!group.length&&!selected,onClick:shareNodes},
          {key:'importNodes',icon: <UploadOutlined />, label: '导入节点片段',disabled:locked,onClick:()=>{setParsedSnippet(undefined);setSnippet('')}},
          { key: 'library', icon: <PictureOutlined />, label: '起始模板与真机录制', onClick: () => setLibrary(true) },
          { key: 'simulate', icon: <PlayCircleOutlined />, label: '模拟执行', onClick: () => setAnalysisOpen(true) },
          { key: 'history', icon: <HistoryOutlined />, label: '草稿历史', disabled: !draft.revision, onClick: ()=>void run(async()=>{
          setArchive(await api(workflowPath(manifest.id)+'/history'));
        }) },
          { key: 'validate', icon: <CheckCircleOutlined />, label: '保存并校验', onClick: () => void run(async () => {
          const current = await save();
          await api(`${workflowPath(current.manifest.id)}/validate`, json('POST', { revision: current.revision }));
          const risks:string[]=[];
          const display=current.manifest.display;
          for(const nodes of [current.nodes,...(current.subflows??[]).map(f=>f.nodes)]){
            const index=new Map(nodes.map(n=>[n.id,n]));
            for(const n of nodes){
              if(n.disabled) continue;
              const next=index.get(n.next??'');
              const warn=(text:string)=>risks.push(nodeName(n)+' · '+text);
              if(n.action==='StartApp'&&next?.recognition==='DirectHit'&&next.action==='Click') warn('启动后直接点击，建议先识别目标页面');
              if(n.recognition==='DirectHit' && next?.recognition==='TemplateMatch' && !n.onError && !next.policy) warn('直接命中不校验页面，建议为后继模板配置超时分支');
              if(['Click','Swipe','LongPress'].includes(n.action)&&next?.recognition==='DirectHit'&&next.action!=='VerifyChange') warn('连续操作缺少结果验证');
              if(n.recognition!=='DirectHit'&&!n.policy&&!n.onError&&!n.disabled&&n.next&&n.action!=='DoNothing') warn('识别节点未配置异常处理');
              if(display?.mode==='force_16_9'){
                const [w,h]=display.orientation==='portrait'?[720,1280]:[1280,720];
                for(const [label,box] of [['点击位置',n.target],['识别区域',n.roi]] as const){
                  if(!box?.length || (label==='识别区域' && n.roiReference)) continue;
                  if(box[0]>=w||box[1]>=h||box[0]+(box[2]??0)>w||box[1]+(box[3]??0)>h) warn(label+'超出标准画面');
                }
              }
            }
          }
          if(risks.length) modal.info({title:`校验通过 · ${risks.length} 条建议`,content:<div style={{maxHeight:'45vh',overflow:'auto'}}>{risks.map((r,i)=><p key={i}>{r}</p>)}</div>});
          else void message.success('校验通过');
        }) },
          { key: 'export', label: '保存并导出 ZIP', icon: <DownloadOutlined />, onClick: () => void run(async () => {
            const current = await save();
            await downloadFile(`${workflowPath(current.manifest.id)}/export`, `${current.manifest.id}-${current.manifest.version || 'draft'}-draft.zip`);
            void message.success('已导出插件 ZIP');
          }) },
        ] }}>
          <Button disabled={locked} aria-label="更多草稿操作">更多</Button>
        </Dropdown>
        <Popconfirm title={`保存并发布「${manifest.name}」版本 ${manifest.version}？`} okText="确认发布" onConfirm={() => run(async () => {
          const current = await save();
          await api(`${workflowPath(current.manifest.id)}/publish`, json('POST', { revision: current.revision }));
          void message.success(`版本 ${current.manifest.version} 已发布`);
        })}><Button type="primary" disabled={locked}>发布</Button></Popconfirm>
      </Space>
    </header>
    {mode === 'canvas' && (
      <div ref={flowBar} className="workflow-subflow-bar" role="tablist" aria-label="画布切换">
        <button
          type="button"
          role="tab"
          aria-selected={activeSubflowId === null}
          className={`workflow-subflow-tab${activeSubflowId === null ? ' workflow-subflow-tab-active' : ''}`}
          onClick={() => switchCanvas(null)}
        >
          <span>主流程</span>
          <span className="workflow-subflow-count">({draft.nodes.length})</span>
        </button>
        {subflows.map((sf,i) => {
          const menu = {items:[
            {key:'rename',label:'重命名',onClick:()=>renameSubflow(sf.id)},
            {key:'left',label:'向左移动',disabled:i===0,onClick:()=>moveSubflow(sf.id,subflows[i-1].id)},
            {key:'right',label:'向右移动',disabled:i===subflows.length-1,onClick:()=>moveSubflow(sf.id,subflows[i+1].id)},
            {key:'delete',label:'删除子流程',danger:true,onClick:()=>deleteSubflow(sf.id)},
          ]};
          return <Dropdown key={sf.id} menu={menu} trigger={['contextMenu']} disabled={locked}>
            <span className="workflow-stage-chip" draggable={!locked}
              onDragStart={e=>{dragSubflow.current=sf.id;e.dataTransfer.setData('text/plain',sf.id);}}
              onDragEnd={()=>{dragSubflow.current='';}}
              onDragOver={e=>{if(dragSubflow.current)e.preventDefault();}}
              onDrop={e=>{if(dragSubflow.current){e.preventDefault();moveSubflow(dragSubflow.current,sf.id);}}}>
              <button type="button" role="tab" aria-selected={activeSubflowId===sf.id}
                className={'workflow-subflow-tab'+(activeSubflowId===sf.id?' workflow-subflow-tab-active':'')}
                onClick={()=>switchCanvas(sf.id)} onDoubleClick={()=>{if(!locked)renameSubflow(sf.id);}}>
                <ApartmentOutlined style={{fontSize:12}} /> {sf.name} <span className="workflow-subflow-count">({sf.nodes.length})</span>
              </button>
              <Dropdown menu={menu} trigger={['click']} disabled={locked}><Button type="text" size="small" disabled={locked} aria-label={sf.name+'更多操作'} icon={<EllipsisOutlined />} /></Dropdown>
            </span>
          </Dropdown>;
        })}
        <Button
          size="small"
          type="dashed"
          icon={<PlusOutlined />}
          disabled={locked}
          onClick={() => {
            const newId = createSubflow();
            if (newId) switchCanvas(newId);
          }}
        >
          新建子流程
        </Button>
        {activeSubflow && (
          <>
            <span style={{ flex: 1 }} />
            <Space size={4}>
              <Button size="small" type="text" disabled={locked} onClick={() => renameSubflow(activeSubflow.id)}>重命名</Button>
              <Button size="small" type="text" danger disabled={locked} onClick={() => deleteSubflow(activeSubflow.id)}>删除子流程</Button>
              <Button size="small" onClick={() => switchCanvas(null)}>返回主流程</Button>
            </Space>
          </>
        )}
      </div>
    )}
    {error && <Alert type="error" showIcon title={validationIssues.length > 1 ? `发现 ${validationIssues.length} 处校验问题` : error} closable
      onClose={() => { setError(''); setErrorNodeId(undefined); setValidationIssues([]); }}
      description={validationIssues.length > 1 ? (
        <Flex vertical gap={4} style={{ marginTop: 4 }}>
          {validationIssues.map((it, idx) => (
            <Flex key={idx} align="center" justify="space-between" gap={8}>
              <span>{idx + 1}. {it.message}</span>
              {it.nodeId && <Button size="small" type="link" onClick={() => focusNode(it.nodeId!)}>定位节点</Button>}
            </Flex>
          ))}
        </Flex>
      ) : undefined}
      action={<Space wrap>
        <Typography.Text copyable={{text:validationIssues.length>1?validationIssues.map(issue=>(issue.nodeId?'['+issue.nodeId+'] ':'')+issue.message).join('\n'):error}}>复制错误</Typography.Text>
        {validationIssues.length <= 1 && errorNodeId && <Button size="small" onClick={() => focusNode(errorNodeId)}>定位节点</Button>}
      </Space>} />}
    {jsonDirty && <Alert type="info" showIcon title="应用或放弃 JSON 改动后，可继续编辑画布、保存和发布。" />}
    <div className="workflow-stage" aria-busy={busy}>
      {showTools && <div className="workflow-narrow-bar" role="tablist" aria-label="窄屏编辑切换">
        <Button size="small" type={!tab && !nodeFullscreen ? 'primary' : 'default'}
          onClick={() => { setTab(undefined); setNodeFullscreen(false); }}>画布</Button>
        <Button size="small" type={tab ? 'primary' : 'default'}
          onClick={() => { setNodeFullscreen(false); openPanel(tab ? undefined : 'settings'); }}>工具</Button>
        <Button size="small" type={nodeFullscreen ? 'primary' : 'default'} disabled={!step}
          onClick={() => { setTab(undefined); setNodeFullscreen((v) => !v); }}>属性</Button>
      </div>}
      {showTools && <nav className="workflow-floating workflow-rail" aria-label="画布工具">
        {sideTools.map(tool => <Tooltip key={tool.key} title={tab === tool.key ? null : tool.name} placement="right">
          <Button type={tab === tool.key ? 'primary' : 'text'} aria-label={tool.name} aria-expanded={tab === tool.key}
            icon={tool.icon} onClick={() => {
              openPanel(tab === tool.key ? undefined : tool.key);
            }} />
        </Tooltip>)}
        <hr />
        <Popover trigger="click" placement="right" title="节点库" open={paletteOpen}
          destroyOnHidden onOpenChange={setPaletteOpen}
          content={<div style={{width:'min(325px, 72vw)'}}>
            <NodeLibrary locked={locked} drag={item => {nodeDrag.current = item;}}
              choose={item => addStep(false, undefined, undefined, item)} />
          </div>}><Button type="text" aria-label="节点库" icon={<AppstoreOutlined />} disabled={locked} /></Popover>
        <Tooltip title="添加节点 (N)" placement="right"><Button type="text" icon={<PlusOutlined />} aria-label="添加节点" disabled={locked} onClick={() => addStep()} /></Tooltip>
        <Tooltip title="添加循环" placement="right"><Button type="text" icon={<ReloadOutlined />} aria-label="添加循环" disabled={locked} onClick={() => addStep(true)} /></Tooltip>
        <hr />
        <Tooltip title="自动整理（可撤销）" placement="right"><Button type="text" aria-label="自动整理" disabled={locked} icon={<DeploymentUnitOutlined />} onClick={tidy} /></Tooltip>
        <Tooltip title="网格吸附" placement="right"><Button type={snap ? 'primary' : 'text'} aria-label="网格吸附" aria-pressed={snap} icon={<BlockOutlined />} onClick={() => setSnap(!snap)} /></Tooltip>
        <Popover trigger="click" placement="right" title="画布操作" content={<Flex vertical gap={6}>
          <span>双击空白添加节点，拖动圆点连线</span>
          <span>Shift + 拖动空白框选，拖动选区批量移动</span>
          <span>右键打开菜单，空格 + 拖动平移</span>
          <span>Shift+F 专注模式 · F 适应画布 · Esc 取消选择</span>
          <span>Ctrl + C / V 复制粘贴 · Ctrl + D 创建副本</span>
          <span>Ctrl + Z 撤销 · Ctrl + Shift + Z 重做</span>
          <span>Delete 删除 · Ctrl + S 保存</span>
        </Flex>}><Button type="text" icon={<QuestionCircleOutlined />} aria-label="快捷键帮助" /></Popover>
      </nav>}
      {showTools && tab && <Card size="small" id="workflow-plugin-panel" className="workflow-sidebar"
        title={sideTools.find(tool => tool.key === tab)?.name}
        extra={<Button size="small" type="text" icon={<CloseOutlined />} aria-label="收起插件信息" onClick={() => setTab(undefined)} />}>
        <PanelHandle side="left" width={toolWidth} change={setToolWidth}/>
        {tab === 'settings' && settings}
        {tab === 'tasks' && renderTasks()}
        {tab === 'resources' && (
          <WorkflowResourcesPanel
            manifestId={manifest.id}
            images={images}
            models={models}
            nodes={draft.nodes}
            subflows={draft.subflows}
            locked={locked}
            uploadPercent={resourceUploadPercent}
            onMutateResource={(name, file, kind) => { void mutateResource(name, file, kind); }}
            onFocusNode={focusNode}
          />
        )}
      </Card>}
      {showTools && group.length===0 && step?.group && activeNodes.some(node=>node.id!==step.id&&node.group===step.group) && <Button className="workflow-floating workflow-edge-actions" onClick={()=>{
        setGroup(activeNodes.filter(node=>node.group===step.group).map(node=>node.id));
        setSelected(undefined);
      }}>选中同组节点 · {step.group}</Button>}
      {showTools && group.length > 1 && <Space wrap className="workflow-floating workflow-edge-actions" size={2}>
        <Tag>已选 {group.length}</Tag>
        <Dropdown disabled={locked} trigger={['click']} menu={{items:[
          {key:'timeout',label:'设置后继识别超时',onClick:assignTimeout},
          {key:'group',label:'设置分组',onClick:assignGroup},
          {key:'ungroup',label:'移除分组',onClick:()=>updateSelection({group:undefined})},
          {key:'disable',label:'批量禁用',onClick:()=>updateSelection({disabled:true})},
          {key:'enable',label:'批量启用',onClick:()=>updateSelection({disabled:undefined})},
        ]}}><Button size="small">批量操作</Button></Dropdown>
        <Button size="small" type="text" disabled={locked} onClick={() => align('x',false)}>左对齐</Button>
        <Button size="small" type="text" disabled={locked} onClick={() => align('y',false)}>顶对齐</Button>
        <Button size="small" type="text" disabled={locked || group.length<3} onClick={() => align('x',true)}>水平分布</Button>
        <Button size="small" type="text" disabled={locked || group.length<3} onClick={() => align('y',true)}>垂直分布</Button>
        <Button size="small" type="primary" ghost icon={<ApartmentOutlined />} disabled={locked} onClick={extractSelectionToSubflow}>抽离为子流程</Button>
      </Space>}
      {showTools && group.length < 2 && edge && <div className="workflow-floating workflow-edge-actions workflow-link-tools">
        <Select size="small" aria-label="改接到节点" placeholder="改接到节点" value={null} disabled={locked}
          showSearch optionFilterProp="label" options={edgeChoices} notFoundContent="没有可连接的节点"
          popupMatchSelectWidth={false} styles={{popup:{root:{maxWidth:'80vw'}}}}
          onChange={(target:string) => updateLink({source:edge.source,sourceHandle:edge.sourceHandle ?? null,
            target,targetHandle:null},edge.target,edge.targetHandle ?? undefined)} />
        <Button danger type="text" size="small" disabled={locked} onClick={() => disconnect(edge)}>断开连线</Button>
      </div>}
        <Dropdown trigger={['contextMenu']} disabled={locked} menu={{ items: menu, onClick: ({ key }) => command(key, menuPoint) }}>
        <div className="workflow-canvas" ref={canvas}
          onDragOver={e => { if (nodeDrag.current && !locked) e.preventDefault(); }}
          onDrop={e => {
            if (!nodeDrag.current || locked) return;
            e.preventDefault();
            addStep(false, flow.current?.screenToFlowPosition({ x: e.clientX, y: e.clientY }), undefined, nodeDrag.current);
            nodeDrag.current = undefined;
          }} tabIndex={-1} hidden={mode !== 'canvas'}
          onDoubleClick={event => {
            if (!locked && event.target instanceof Element && event.target.classList.contains('react-flow__pane')) {
              addStep(false, flow.current?.screenToFlowPosition({ x: event.clientX, y: event.clientY }));
            }
          }} onContextMenuCapture={event => {
          setMenuPoint(flow.current?.screenToFlowPosition({ x: event.clientX, y: event.clientY }));
        }}>
          <ReactFlow<CanvasNode, CanvasLink>
            nodes={displayNodes} edges={displayEdges} nodeTypes={nodeTypes} edgeTypes={workflowEdgeTypes}
            onNodesChange={moveNodes} onInit={(instance) => { flow.current = instance; fitInitially.current = false; }}
            onNodeContextMenu={(_, node) => { selectNode(node.id); }}
            onEdgeContextMenu={(_, link) => { setSelected(undefined); setSelectedEdge(link.id); }}
            onPaneContextMenu={() => { setSelected(undefined); setSelectedEdge(undefined); }}
            snapToGrid={snap} snapGrid={[20,20]} selectionKeyCode="Shift" selectionOnDrag={boxSelect} panOnDrag={boxSelect?[1,2]:true}
            onSelectionStart={() => { setSelected(undefined); setSelectedEdge(undefined); setGroup([]); }}
            onNodeDragStart={(_, node) => { dragging.current = true; if (!group.includes(node.id) || group.length < 2) selectNode(node.id); }}
            onNodeDragStop={() => { dragging.current = false; }}
            onNodeClick={(_, node) => selectNode(node.id)}
            onNodeDoubleClick={(_, node) => {
              if (node.data.step.action === 'CallSubflow' && node.data.step.subflow?.subflowId) {
                switchCanvas(node.data.step.subflow.subflowId);
              }
            }}
            onPaneClick={() => { setGroup([]); setSelected(undefined); setSelectedEdge(undefined); setTab(undefined); canvas.current?.focus(); }}
            onEdgeClick={(_, link) => { setGroup([]); setSelected(undefined); setSelectedEdge(link.id); }}
            onEdgesChange={(changes) => {
              const selection = changes.find((change) => change.type === 'select' && change.selected);
              if (selection?.type === 'select') setSelectedEdge(selection.id);
            }}
            onConnectEnd={(event, state) => {
              const from = state.fromHandle;
              if (locked || !from) return;
              if (state.isValid === false && state.toHandle) {
                const to=state.toHandle;
                const reason = from.type === to.type ? '请将出口连接到节点左侧的入口' :
                  from.nodeId === to.nodeId ? '节点不能连接到自身' :
                  from.id === 'return' || to.id === 'return' ? '只能从循环体内的下一步连接到所属循环的本轮结束' :
                  '这条连线会形成闭环，请使用循环节点';
                void message.warning(reason);
                return;
              }
              if (state.toHandle || from.type !== 'source' || !isLinkType(from.id)) return;
              const point = 'changedTouches' in event ? event.changedTouches[0] : event;
              if (!point) return;
              const target = document.elementFromPoint(point.clientX,point.clientY);
              if (!target?.classList.contains('react-flow__pane') || !canvas.current?.contains(target)) return;
              if (edges.some(edge => edge.source === from.nodeId && edge.sourceHandle === from.id)) {
                void message.info('此出口已有连线，拖到目标节点入口可直接连接');
                return;
              }
              const position=flow.current?.screenToFlowPosition({x:point.clientX,y:point.clientY});
              if (position) setDropLink({source:from.nodeId,port:from.id,position,scope:activeSubflowId});
            }}
            onConnect={(connection) => updateLink(connection)} isValidConnection={validConnection} connectionRadius={26}
            onMoveEnd={(event, viewport) => {
              if (event && id) saveMemory(canvasKey(id,activeSubflowId),{view:viewport});
            }}
            fitView={fitInitially.current && !initialView} defaultViewport={initialView} minZoom={0.1} maxZoom={2}
            fitViewOptions={{ maxZoom: 1, padding: 0.18 }} nodesDraggable={!locked} nodesConnectable={!locked}
            selectionMode={SelectionMode.Partial} multiSelectionKeyCode="Shift"
            zoomOnDoubleClick={false} panActivationKeyCode="Space" deleteKeyCode={null} edgesReconnectable={false} proOptions={{ hideAttribution: true }}>
            {moving && (guideX || guideY) && <ViewportPortal>
              {guideX && <div className="workflow-guide" style={{ left: moving.x, top: moving.y - 10000, height: 20000, borderLeftWidth: 1 }} />}
              {guideY && <div className="workflow-guide" style={{ top: moving.y, left: moving.x - 10000, width: 20000, borderTopWidth: 1 }} />}
            </ViewportPortal>}
            <Background gap={20} size={1.2} color={token.colorBorder} />
            {showTools && <ZoomBar boxSelect={boxSelect} toggleMode={()=>setBoxSelect(!boxSelect)} mapVisible={mapVisible} toggleMap={toggleMap} />}
            {trace.length>0&&<Panel position="bottom-center">
              <Button onClick={()=>setTrace([])}>清除模拟高亮 · 本画布 {path.visits.size} 个节点</Button>
            </Panel>}
            {showTools && mapVisible && !showNode && activeNodes.length > 1 && <MiniMap<CanvasNode> pannable zoomable
              ariaLabel="流程小地图" onNodeClick={(_,node)=>focusNode(node.id,activeSubflowId)}
              nodeColor={node=>node.selected ? token.colorWarning : node.data.step.disabled ? token.colorTextDisabled : token.colorPrimary}
              maskColor={token.colorFillSecondary} style={{ width: 152, height: 96, background: token.colorBgContainer }} />}
          </ReactFlow>
        </div>
        </Dropdown>
      <Modal destroyOnHidden className="workflow-drop-modal" title="在连线末端创建节点" open={!!dropLink} footer={null} onCancel={()=>setDropLink(undefined)}>
        <Space wrap>
          <Button type="primary" disabled={locked} onClick={()=>dropLink && addStep(false,dropLink.position,undefined,undefined,dropLink)}>创建普通节点</Button>
          <Button disabled={locked} onClick={()=>dropLink && addStep(true,dropLink.position,undefined,undefined,dropLink)}>创建循环节点</Button>
          <Button onClick={()=>setDropLink(undefined)}>取消</Button>
        </Space>
        <div style={{marginTop:12}}>
          <NodeLibrary locked={locked} choose={item => dropLink && addStep(false,dropLink.position,undefined,item,dropLink)} />
        </div>
      </Modal>
      {showNode && step && <Card key={step.id} size="small" id="workflow-node-panel" title={step.loop ? '循环属性' : '节点属性'}
        extra={<Space size={2}>
          <Tooltip title={nodeFullscreen ? '退出全屏属性（返回原节点与视口）' : '全屏编辑属性'}>
            <Button size="small" type="text" icon={nodeFullscreen ? <FullscreenExitOutlined /> : <FullscreenOutlined />}
              aria-label={nodeFullscreen ? '退出全屏属性' : '全屏编辑属性'}
              onClick={() => setNodeFullscreen((v) => !v)} />
          </Tooltip>
          <Button size="small" type="text" icon={<CloseOutlined />} aria-label="收起节点属性" onClick={() => { setNodeFullscreen(false); setSelected(undefined); }} />
        </Space>}
        className={`workflow-sidebar workflow-node-sidebar${nodeFullscreen ? ' workflow-node-fullscreen' : ''}`}>
        <PanelHandle side="right" width={panelWidth} change={setPanelWidth}/>
        <div className="node-panel-toolbar">
        <Segmented<'fields'|'debug'> block value={nodePage} onChange={setNodePage}
          options={[
            {value:'fields',icon:<SettingOutlined/>,label:'参数'},
            {value:'debug',icon:<BugOutlined/>,label:breakpoints[step.id]?.length ? '调试 · '+breakpoints[step.id].length+' 个断点' : '调试'},
          ]} />
        {nodePage === 'fields' && <ParameterNavigator />}
        </div>
        <fieldset disabled={locked} className="workflow-fields">
          {nodePage === 'debug' && <div className="node-debug">
            <Flex vertical gap={8}>
              <Typography.Text type="secondary" copyable>{step.id}</Typography.Text>
              <Select mode="multiple" placeholder="选择断点阶段" aria-label="断点阶段" value={breakpoints[step.id] ?? []}
                options={['识别前', '动作前', '动作后'].map(value => ({ value, label: value }))}
                onChange={values => setBreakpoints(prev => ({ ...prev, [step.id]: values }))} />
              <Segmented<'draft'|'installed'> block size="small" value={debugSource} onChange={setDebugSource}
                options={[{value:'draft',label:'当前草稿'},{value:'installed',label:'已安装版本'}]} />
              {debugSource === 'draft' ? <>
              <Select aria-label="草稿调试入口" placeholder="选择草稿任务入口"
                value={debugEntry ?? manifest.tasks[0]?.id}
                options={manifest.tasks.map(task=>({value:task.id,label:task.name+' · '+task.entry}))}
                onChange={setDebugEntry}/>
              <Select placeholder="选择在线设备" aria-label="草稿热调试设备" value={draftDebugDevice}
                onChange={setDraftDebugDevice} options={devices.filter(online).map(d => ({ value: d.id, label: d.name }))} />
              <Space wrap>
                {['热调试此节点', '热调试草稿'].map((text, index) => <Button key={text} type={index === 0 ? 'primary' : 'default'}
                  disabled={!!(debugRun && !ended) || !draftDebugDevice || (index === 0 && !!step.loop)}
                  onClick={() => draftDebugDevice && void run(async () => {
                    const task=debugEntry===undefined?manifest.tasks[0]:manifest.tasks.find(t=>t.id===debugEntry);
                    if (!task?.entry || !draft.nodes.some(n=>n.id===task.entry)) {
                      openPanel('tasks');
                      void message.warning('请先选择有效的任务入口');
                      return;
                    }
                    if(!devices.some(device=>device.id===draftDebugDevice && online(device))) {
                      setDraftDebugDevice(undefined);
                      void message.warning('调试设备已离线，请重新选择');
                      return;
                    }
                    const current = dirty || !draft.revision ? await save() : draft;
                    const started = await api<Run>(`/plugins/${encodeURIComponent(current.manifest.id)}/debug-run`, json('POST', {
                      deviceId: draftDebugDevice, revision:current.revision, entry:task.entry,
                      node: index === 0 ? step.id : undefined,
                      breakpoints: Object.fromEntries(Object.entries(breakpoints).filter(([, phases]) => phases.length)),
                    }));
                    setDebugStage(''); setEnded(''); setLogs([]); setDebugRun(started);
                  })}>{text}</Button>)}
              </Space>
              <Typography.Text type="secondary">自动保存后下发临时包，不发布版本。</Typography.Text>
              </> : <>
              <Select placeholder="选择已安装任务" aria-label="调试任务" value={chosen?.id}
                onChange={id => { setDebugTask(id); setAppDevice(undefined); }} options={debugTasks.map(t => {
                  const device = devices.find(d => d.id === t.deviceId)!;
                  return { value: t.id, label: device.name + ' · ' + t.name + ' · ' + device.installed[id] };
                })} />
              <Typography.Text type="secondary">使用设备已安装版本。未发布的草稿改动不会生效，断点在启动时加载。</Typography.Text>
              <Space wrap>
                {['单独执行', '调试流程'].map((text, index) => <Button key={text} disabled={!!(debugRun && !ended) || !chosen || (index === 0 && !!step.loop)}
                  onClick={() => chosen && void run(async () => {
                    const started = await api<Run>('/runs', json('POST', { deviceId: chosen.deviceId,
                      taskIds: [chosen.id], debug: true, node: index === 0 ? step.id : undefined,
                      breakpoints: Object.fromEntries(Object.entries(breakpoints).filter(([, phases]) => phases.length)) }));
                    setDebugStage(''); setEnded(''); setLogs([]); setDebugRun(started);
                  })}>{text}</Button>)}
              </Space>
              </>}
            </Flex>
          </div>}
          <div hidden={nodePage !== 'fields'}>
          {step.recognition==='TemplateMatch'&&<TemplateRegression threshold={step.threshold??0.7} roi={step.roi}
            templates={templatesFor(step).map(name=>({name,url:'/api/v1'+imagePath(manifest.id,name)}))}/>}
          <NodeForm verify={kind=>{
            const check = kind==='screen'||kind==='foreground';
            if(kind==='foreground'&&!step.package){
              let pkg='';
              modal.confirm({title:'验证前台应用',content:<Input aria-label="验证目标包名" placeholder="com.example.app" onChange={e=>{pkg=e.target.value.trim()}}/>,
                onOk:()=>{if(!pkg){void message.warning('请填写目标包名');return Promise.reject();}
                  addStep(false,undefined,undefined,{label:'验证前台应用',action:'VerifyChange',package:pkg,verifyMs:5000},undefined,step);}});
              return;
            }
            const preset:Preset = check
              ? {label:kind==='screen'?'验证画面变化':'验证前台应用',action:'VerifyChange',package:kind==='foreground'?step.package||'':undefined,verifyMs:5000}
              : {label:'验证 · '+recognitionLabels[kind as Step['recognition']], recognition:kind as Step['recognition'],action:'DoNothing',
                 policy:{...policyDefaults('step'),verify:true,attempts:20,intervalMs:500,timeoutMs:10000,miss:'stop'}};
            const pos=vacant(boxes,{x:step.x+300,y:step.y},242,168,step.x+960);
            addStep(false,pos,undefined,preset,undefined,step);
          }} appDevice={appDevice ?? chosen?.deviceId} rememberDevice={setAppDevice} uploadTemplate={uploadTemplate} key={step.id} step={step} images={images} models={models} nodes={activeNodes} devices={devices} disabled={locked}
            subflows={subflowSummaries}
            currentSubflowId={activeSubflowId}
            isSubflowEntry={!!activeSubflow && activeSubflow.entry === step.id}
            onSetSubflowEntry={(nodeId) => edit((current) => patchActiveNodes(current, (nodes) => nodes, { entry: nodeId }))}
            onEnterSubflow={(sfId) => switchCanvas(sfId)}
            onCreateSubflow={() => createSubflow()}
            inheritedDefaults={nodeDefaults}
            update={(delta) => updateStep(step.id, delta)} remove={() => removeStep(step.id)} />
          </div>
        </fieldset>
      </Card>}
      {jsonOpened && jsonGraph && jsonExportKey && <Card size="small" className="workflow-json-card" hidden={mode !== 'json'}>
        <WorkflowJSON graph={jsonGraph} exportKey={jsonExportKey} visible={mode === 'json'} locked={draft.revision > 0} dirty={jsonDirty} disabled={busy}
          onDirty={setJSONDirty} onApply={(updated) => {
            undo.current = []; redo.current = [];
            setDraft((current) => current && ({ ...current, ...updated }));
            const nextSubflows = updated.subflows ?? draft.subflows ?? [];
            const nextSubflow = activeSubflowId ? nextSubflows.find((sf) => sf.id === activeSubflowId) : undefined;
            if (activeSubflowId && !nextSubflow) setActiveSubflowId(null);
            const pool = nextSubflow ? nextSubflow.nodes : updated.nodes;
            setSelected((current) => pool.some((node) => node.id === current) ? current : pool[0]?.id);
            setSelectedEdge(undefined);
            setJSONDirty(false);
            setDirty(true);
          }} />
      </Card>}
    </div>
    <Modal title="导入节点片段" open={snippet!==undefined} onCancel={()=>{setSnippet(undefined);setParsedSnippet(undefined)}} footer={null}>
      <Flex vertical gap={10}>
        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
          请仅导入可信文件并核对脚本、网络请求与全局监听，导入后将自动保存。
        </Typography.Text>
        <input type="file" accept=".json" disabled={locked} onChange={e=>{
          const file=e.currentTarget.files?.[0];e.currentTarget.value='';if(!file)return;
          setParsedSnippet(undefined);setSnippet('');
          if(file.size>1024*1024){void message.error('片段不能超过 1 MB');return;}
          void run(async()=>{
            const raw=await file.text();
            const parsed=await api<{nodes:Step[]}>('/workflows/json/snippet',{method:'POST',headers:{'Content-Type':'application/json'},body:raw});
            setSnippet(prev=>prev===undefined?undefined:raw);setParsedSnippet(parsed.nodes);
          });
        }}/>
        {snippet&&parsedSnippet&&<>
          <Input.TextArea readOnly rows={10} value={snippet}/>
          <Button type="primary" disabled={locked} onClick={()=>importNodes(parsedSnippet)}>插入 {parsedSnippet.length} 个节点</Button>
        </>}
      </Flex>
    </Modal>
    <Modal title="起始模板与真机录制" open={library} onCancel={()=>setLibrary(false)} footer={null}>
      <Flex vertical gap={12}>
        <Typography.Text strong>从真机生成流程</Typography.Text>
        <Select aria-label="录制设备" placeholder="选择在线设备" value={recordTarget} onChange={setRecordTarget}
          options={devices.filter(online).map(d=>({value:d.id,label:d.name}))}/>
        <Space wrap>
          <Switch size="small" checked={recordWait} onChange={setRecordWait} aria-label="保留操作间隔"/>
          保留操作间隔（最长 30 秒）
          <Button disabled={locked||!devices.some(d=>d.id===recordTarget&&online(d))}
            onClick={()=>{const d=devices.find(d=>d.id===recordTarget&&online(d));if(d){setRecorderDevice(d);setLibrary(false);}}}>打开录制窗口</Button>
        </Space>
        <Typography.Text strong>插入常用步骤</Typography.Text>
        <Input aria-label="模板目标文字" value={templateText} onChange={e=>setTemplateText(e.target.value)} placeholder="目标文字或人工核对提示"/>
        <Typography.Text type="secondary">组合定位和页面状态请用中文逗号分隔多个关键词。滚动查找最多滑动 10 次。</Typography.Text>
        <Input aria-label="模板应用包名" value={packageName} onChange={e=>setPackageName(e.target.value)} placeholder="应用包名（导航、恢复时填写）"/>
        <Space wrap>
          {Object.entries({stable:'等待页面稳定',scroll:'滚动查找（竖屏）',hooks:'执行前后检查',state:'任一文字出现',combined:'多文字同时出现',wait:'等待文字出现',lookup:'等待并点击',assert:'断言文字存在',popup:'全局关闭弹窗',recovery:'全局异常恢复',navigate:'启动并导航',confirm:'人工检查点'}).map(([kind,title])=>
            <Button key={kind} disabled={locked||(kind!=='stable'&&!templateText.trim())||(['state','combined'].includes(kind)&&templateText.split('，').filter(v=>v.trim()).length<2)||(['navigate','recovery'].includes(kind)&&!packageName.trim())}
              onClick={()=>insertRecipe(kind)}>{title}</Button>)}
        </Space>
        <Typography.Text type="secondary">模板只写入草稿，不会立即执行。全局监听在整个任务中生效，请使用明确的匹配文字。</Typography.Text>
      </Flex>
    </Modal>
    {recorderDevice&&<DevicePreview device={recorderDevice.id} name={recorderDevice.name} close={()=>setRecorderDevice(undefined)} onInsert={insertRecording}/>}
    {viewDevice && <DevicePreview events={logs} device={viewDevice.id} name={viewDevice.name} close={() => setViewDevice(undefined)} />}
    {showTools && <footer className="workflow-status" aria-label="画布状态">
      <nav aria-label="当前位置">
        <button type="button" disabled={!activeSubflow} onClick={()=>switchCanvas(null)}>主流程</button>
        {activeSubflow && <><span>/</span><span title={activeSubflow.name}>{activeSubflow.name}</span></>}
        {step && <><span>/</span><button type="button" title={nodeName(step)} onClick={()=>focusNode(step.id,activeSubflowId)}>{nodeName(step)}</button></>}
      </nav>
      <span>{activeNodes.length} 节点 · {edges.length} 连线</span>
      {group.length>1 && <span>选中 {group.length}</span>}
      <Dropdown trigger={['click']} menu={{items:[
        {key:'panels',label:'收起所有面板',onClick:()=>{setTab(undefined);setSelected(undefined);}},
        {key:'reset',label:'恢复默认布局',onClick:()=>{
          setTab(undefined);setSelected(undefined);setPanelWidth(360);setToolWidth(300);
          if(!mapVisible)toggleMap();
          void flow.current?.fitView({maxZoom:1,padding:0.18});
        }},
      ]}}><Button size="small" type="text" aria-label="面板布局" icon={<SettingOutlined />}/></Dropdown>
    </footer>}
    <AIAssistModal
      open={aiAssistOpen}
      docked={docked}
      onDisplayLayoutChange={setAiLayout}
      onDock={wide ? () => {
        setPinned(!pinned);
        try { localStorage.setItem('autohub.workflow.assistantPinned', pinned?'no':'yes'); } catch {}
      } : undefined}
      onBackground={setAssistantNotice}
      pluginId={manifest.id}
      plugins={plugins}
      saved={draft.revision > 0}
      revision={draft.revision}
      onSynced={unsaved || locked ? undefined : (view) => {
        if (view.manifest.id !== manifest.id || view.revision <= latestRevisionRef.current) return;
        latestRevisionRef.current = view.revision;
        undo.current = [];
        redo.current = [];
        setActiveSubflowId(null);
        setSelectedEdge(undefined);
        setSelected(view.nodes[0]?.id);
        setDraft(view);
      }}
      onResources={(revision, images) => {
        latestRevisionRef.current = Math.max(latestRevisionRef.current, revision);
        setDraft(current =>
          current && current.manifest.id === manifest.id && revision > current.revision
            ? { ...current, images, revision } : current);
      }}
      graph={{ manifest, nodes: draft.nodes, subflows: draft.subflows, agentFiles: draft.agentFiles, defaults: draft.defaults, taskDefaults: draft.taskDefaults }}
      selectedNodeId={selected}
      selectedRefs={activeNodes.filter(n=>group.length?group.includes(n.id):n.id===selected).map(n=>({id:n.id,label:n.label||n.id,scope:activeSubflowId}))}
      devices={devices}
      locked={locked}
      autoStartPrompt={autoStartPrompt}
      onAutoStartConsumed={() => setAutoStartPrompt(null)}
      onClose={() => setAiAssistOpen(false)}
      onApply={(updated, options) => {
        setDraft((current) => {
          if (!current) return current;
          if (options?.recordUndo !== false) {
            undo.current.push({ manifest: current.manifest, nodes: current.nodes, subflows: current.subflows, defaults: current.defaults, taskDefaults: current.taskDefaults, viewport: current.viewport });
            if (undo.current.length > 60) undo.current.shift();
            redo.current = [];
          }
          return {
            ...current,
            manifest: updated.manifest,
            nodes: updated.nodes,
            ...(updated.subflows !== undefined ? { subflows: updated.subflows } : {}),
            ...(updated.agentFiles !== undefined ? { agentFiles: updated.agentFiles } : {}),
          };
        });
        const nextSubflows = updated.subflows ?? draft.subflows ?? [];
        const nextSubflow = activeSubflowId ? nextSubflows.find((sf: SubflowDef) => sf.id === activeSubflowId) : undefined;
        if (activeSubflowId && !nextSubflow) setActiveSubflowId(null);
        const pool = nextSubflow ? nextSubflow.nodes : updated.nodes;
        setSelected((current) => pool.some((node: Step) => node.id === current) ? current : pool[0]?.id);
        setSelectedEdge(undefined);
        setDirty(true);
      }}
    />
    {debugRun && <section className="debug-dock">
      <div className="debug-actions">
        {ended ? <Typography.Text strong>调试{statusLabel[ended] ?? ended}</Typography.Text> :
          <DebugControls targets={draft.nodes.map(n=>({label:nodeName(n)+" · "+n.id,value:n.id}))} id={debugRun.id} onEnd={setEnded} onStage={setDebugStage} />}
        <Button size="small" danger={!ended} onClick={() => void run(async () => {
          if (!ended) await api('/runs/' + debugRun.id + '/stop', { method: 'POST' });
          else { setDebugRun(undefined); setDebugStage(''); }
        })}>{ended ? '关闭控制台' : '停止调试'}</Button>
      </div>
      <div role="log" className="debug-log">
        <Flex justify="space-between" align="center"><strong>执行记录</strong>
          <Space size={4}>
            <Button size="small" type="link" onClick={() => setRawDebugLogs((v) => !v)}>{rawDebugLogs ? '精简' : '原始'}</Button>
            <Button size="small" disabled={!devices.some(d => d.id === debugRun.deviceId)}
              onClick={() => setViewDevice(devices.find(d => d.id === debugRun.deviceId))}>实机画面</Button>
          </Space>
        </Flex>
        {timings.size>0&&<details><summary>最近 {logs.length} 条记录中的节点耗时</summary>
          {[...timings.values()].sort((a,b)=>b.total-a.total).map(t=><div key={t.id}>
            <Button size="small" type="link" onClick={()=>focusNode(t.id,null)}>{draft.nodes.find(n=>n.id===t.id)?.label||t.id}</Button>
            {t.count} 次 · 合计 {t.total} ms · 平均 {Math.round(t.total/t.count)} ms · 最慢 {t.max} ms
          </div>)}
        </details>}
        {!logs.length && <p>等待设备上报调试状态…</p>}
        {rawDebugLogs
          ? [...logs].reverse().map(event => <div key={event.sequence}><time>{displayTime(event.createdAt)}</time> {event.message}</div>)
          : [...compactRunEvents(logs)].reverse().map(entry => entry.kind === 'loop'
            ? <details key={entry.key}>
                <summary style={{ cursor: 'pointer' }}>
                  <time>{displayTime(entry.endAt)}</time> 循环「{entry.name}」· {entry.summary ? `${entry.summary}（${entry.rounds} 轮）` : `已执行 ${entry.rounds} 轮`}（{entry.events.length} 条{entry.highlights.length ? `，关键 ${entry.highlights.length}` : ''}）
                </summary>
                <div style={{ paddingLeft: 14 }}>
                  {[...entry.events].reverse().map(ev => <div key={ev.sequence}><time>{displayTime(ev.createdAt)}</time> {ev.message}</div>)}
                </div>
              </details>
            : <div key={entry.key}><time>{displayTime(entry.event.createdAt)}</time> {entry.event.message}{entry.count > 1 ? ` ×${entry.count}` : ''}</div>)}
      </div>
    </section>}
  </Flex>;
}
