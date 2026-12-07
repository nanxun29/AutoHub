import { AppstoreOutlined, ApartmentOutlined, DeleteOutlined, EyeOutlined, MenuFoldOutlined, MenuUnfoldOutlined, PlusOutlined, StopOutlined, ThunderboltOutlined, UploadOutlined } from '@ant-design/icons';
import { history } from '@umijs/max';
import {
  Background, Controls, Handle, Position, ReactFlow, useUpdateNodeInternals,
  type Connection, type Edge, type Node, type NodeProps, type OnNodesChange, type ReactFlowInstance, type Viewport,
} from '@xyflow/react';
import '@xyflow/react/dist/style.css';
import { Alert, App, Button, Card, Empty, Flex, Form, Image, Input, InputNumber, Popconfirm, Segmented, Select, Space, Spin, Tabs, Tag, Typography, Upload, theme } from 'antd';
import { memo, useEffect, useMemo, useRef, useState } from 'react';
import { api, json, type Action, type Manifest } from '../api';
import { WorkflowJSON } from './WorkflowJSON';
import { workflowEdgeTypes, type CanvasLink } from './WorkflowLink';
import { Field, RecognitionFields, VectorInputs, modelKind, recognitionLabels, templatesFor, usesRecognition,
  type ModelKind, type RecognitionSpec, type WorkflowModel } from './WorkflowRecognition';
import './WorkflowEditor.css';

type ActionType = 'DoNothing' | 'Click' | 'LongPress' | 'Swipe' | 'MultiSwipe' | 'ClickKey' | 'InputText' | 'StartApp' | 'StopApp' | 'StopTask';
type LinkType = 'next' | 'onError';
type SwipeTrack = { begin?: number[]; end?: number[]; starting?: number; duration?: number };

type Step = RecognitionSpec & {
  id: string;
  label: string;
  x: number;
  y: number;
  action: ActionType;
  next?: string;
  onError?: string;
  target?: number[];
  begin?: number[];
  end?: number[];
  duration?: number;
  timeout?: number;
  package?: string;
  keyCodes?: number[];
  inputText?: string;
  swipes?: SwipeTrack[];
};

type Resource = { name: string; width: number; height: number };
type Draft = { manifest: Manifest; nodes: Step[]; revision: number; images: Resource[]; models: WorkflowModel[]; viewport?: Viewport };
type WorkflowGraph = Pick<Draft, 'manifest' | 'nodes'>;
type CanvasNode = Node<{ step: Step; entry: boolean }, 'workflowStep'>;

const actionLabels: Record<ActionType, string> = {
  DoNothing: '空操作', StartApp: '打开应用', StopApp: '关闭应用', Click: '点击', LongPress: '长按', Swipe: '滑动',
  MultiSwipe: '多段滑动', ClickKey: '按键', InputText: '输入文本', StopTask: '停止当前任务',
};
const keyPresets = [{ value: 4, label: '返回' }, { value: 3, label: '主页' }, { value: 66, label: '回车' }];
const optionsFor = <T extends string>(labels: Record<T, string>) =>
  (Object.keys(labels) as T[]).map((value) => ({ value, label: labels[value] }));
const nodeName = (step: Step) => step.label.trim() || step.id;
const isLinkType = (value?: string | null): value is LinkType => value === 'next' || value === 'onError';

function canLink(nodes: Step[], source: string, target: string) {
  const byId = new Map(nodes.map((node) => [node.id, node]));
  const from = byId.get(source);
  if (!from || from.action === 'StopTask' || !byId.has(target)) return false;
  const visited = new Set<string>();
  const pending = [target];
  while (pending.length) {
    const id = pending.pop()!;
    if (id === source) return false;
    if (visited.has(id)) continue;
    visited.add(id);
    const node = byId.get(id);
    if (node?.next) pending.push(node.next);
    if (node?.onError) pending.push(node.onError);
  }
  return true;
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

const StepNode = memo(function StepNode({ id, data: { step, entry }, selected, isConnectable }: NodeProps<CanvasNode>) {
  const terminal = step.action === 'StopTask';
  const app = step.action === 'StartApp' || step.action === 'StopApp';
  const vision = step.recognition !== 'DirectHit';
  const kind = app ? 'app' : terminal || step.action === 'DoNothing' && !vision ? 'flow' : step.action === 'DoNothing' ? 'vision' : 'input';
  const Icon = terminal ? StopOutlined : { app: AppstoreOutlined, input: ThunderboltOutlined, vision: EyeOutlined, flow: ApartmentOutlined }[kind];
  const showNext = !terminal || !!step.next;
  const showError = !terminal || !!step.onError;
  const updateInternals = useUpdateNodeInternals();
  useEffect(() => updateInternals(id), [id, showNext, showError, entry, updateInternals]);
  return <div className={`workflow-step workflow-step-${kind}${selected ? ' workflow-step-selected' : ''}`}>
    <Handle type="target" position={Position.Left} aria-label={`${nodeName(step)} · 接入连线`} isConnectable={isConnectable} />
    <Flex gap={6} align="center" className="workflow-step-heading">
      <span className="workflow-step-icon"><Icon /></span>
      <Typography.Text strong ellipsis className="workflow-step-title" title={nodeName(step)}>{nodeName(step)}</Typography.Text>
      {entry && <Tag color="blue">入口</Tag>}
      {terminal && <Tag>结束</Tag>}
    </Flex>
    <Typography.Text className="workflow-step-summary">动作 <strong>{actionLabels[step.action]}</strong></Typography.Text>
    <Typography.Text className="workflow-step-summary">识别 <strong>{recognitionLabels[step.recognition]}</strong></Typography.Text>
    <div className="workflow-step-port" hidden={!showNext}>下一步
      <Handle type="source" id="next" position={Position.Right} aria-label="下一步" isConnectable={isConnectable && !terminal} />
    </div>
    <div className="workflow-step-port workflow-step-error" hidden={!showError}>异常
      <Handle type="source" id="onError" position={Position.Right} aria-label="异常" isConnectable={isConnectable && !terminal} />
    </div>
  </div>;
});

const nodeTypes = { workflowStep: StepNode };

function TimeInput({ label, placeholder, value, onChange }: {
  label: string; placeholder: string; value?: number; onChange: (value?: number) => void;
}) {
  return <Field label={`${label}（毫秒）`}><InputNumber aria-label={label} placeholder={placeholder} min={0} max={60000} precision={0}
    value={value ?? null} onChange={(next) => onChange(next ?? undefined)} /></Field>;
}

function NodeForm({ step, nodes, images, models, disabled, update, remove }: {
  step: Step; nodes: Step[]; images: Resource[]; models: WorkflowModel[]; disabled: boolean;
  update: (delta: Partial<Step>) => void; remove: () => void;
}) {
  const terminal = step.action === 'StopTask';
  const related = nodes.filter(({ id }) => id !== step.id).map((node) => ({ value: node.id, label: nodeName(node) }));
  const destinations = related.map((option) => ({ ...option, disabled: !canLink(nodes, step.id, option.value) }));
  const tracks = step.swipes ?? [];
  function updateTrack(index: number, patch: Partial<SwipeTrack>) {
    update({ swipes: tracks.map((track, i) => i === index ? { ...track, ...patch } : track) });
  }

  return <Form layout="vertical" component="div" disabled={disabled}>
    <Field label="节点名称"><Input aria-label="节点名称" maxLength={80} value={step.label} onChange={(event) => update({ label: event.target.value })} /></Field>
    <Field label="Pipeline 节点标识"><Typography.Text code copyable>{step.id}</Typography.Text></Field>
    <RecognitionFields spec={step} update={update} images={images.map(({ name }) => ({ value: name, label: name }))}
      models={models} nodes={related} />
        <Field label="动作"><Select aria-label="动作" options={optionsFor(actionLabels)} value={step.action} onChange={(action) => update({ action })} /></Field>
    {(step.action === 'StartApp' || step.action === 'StopApp') && <Field label="Android 应用包名">
      <Input aria-label="Android 应用包名" placeholder="com.example.app" value={step.package ?? ''}
        onChange={(event) => update({ package: event.target.value.trim() })} />
    </Field>}
    {(step.action === 'Click' || step.action === 'LongPress') && <Field label="动作坐标（留空则使用识别位置）">
      <VectorInputs value={step.target} labels={['目标 X', '目标 Y']} onChange={(target) => update({ target })} />
    </Field>}
    {step.action === 'LongPress' && <TimeInput label="长按时长" placeholder="默认 1000" value={step.duration} onChange={(duration) => update({ duration })} />}
    {step.action === 'Swipe' && <>
      <Field label="滑动起点"><VectorInputs value={step.begin} labels={['起点 X', '起点 Y']} onChange={(begin) => update({ begin })} /></Field>
      <Field label="滑动终点"><VectorInputs value={step.end} labels={['终点 X', '终点 Y']} onChange={(end) => update({ end })} /></Field>
      <TimeInput label="滑动时长" placeholder="默认 200" value={step.duration} onChange={(duration) => update({ duration })} />
    </>}
    {step.action === 'MultiSwipe' && <Field label="滑动轨迹">
      <Flex vertical gap="small">
        {tracks.map((track, index) => <Card size="small" title={`轨迹 ${index + 1}`} key={index}
          extra={<Button type="text" size="small" aria-label={`删除轨迹 ${index + 1}`} icon={<DeleteOutlined />}
            onClick={() => update({ swipes: tracks.filter((_, i) => i !== index) })} />}>
          <Field label="滑动起点"><VectorInputs value={track.begin} labels={[`起点 X ${index + 1}`, `起点 Y ${index + 1}`]} onChange={(begin) => updateTrack(index, { begin })} /></Field>
          <Field label="滑动终点"><VectorInputs value={track.end} labels={[`终点 X ${index + 1}`, `终点 Y ${index + 1}`]} onChange={(end) => updateTrack(index, { end })} /></Field>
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
    {step.action === 'InputText' && <Field label="要输入的文本">
      <Input.TextArea aria-label="要输入的文本" rows={3} value={step.inputText ?? ''} onChange={(event) => update({ inputText: event.target.value })} />
    </Field>}
    {terminal ? (step.next || step.onError) && <Field label="终止节点">
      <Button onClick={() => update({ next: undefined, onError: undefined })}>清除出口连线</Button>
    </Field> : <>
      <Field label="下一步"><Select aria-label="下一步" placeholder="选择节点" allowClear options={destinations} value={step.next} onChange={(next) => update({ next })} /></Field>
      <Field label="异常"><Select aria-label="异常" placeholder="选择节点" allowClear options={destinations} value={step.onError} onChange={(onError) => update({ onError })} /></Field>
      <Field label="后继识别超时（毫秒）"><InputNumber aria-label="后继识别超时" placeholder="默认 20000" min={0} max={120000} precision={0} value={step.timeout ?? null} onChange={(timeout) => update({ timeout: timeout ?? undefined })} /></Field>
    </>}
    <Popconfirm title="删除此节点？" description="相关连线和任务入口也会清除。" onConfirm={remove}>
      <Button danger icon={<DeleteOutlined />}>删除节点</Button>
    </Popconfirm>
  </Form>;
}

export default function WorkflowEditor({ id }: { id: string }) {
  const { message } = App.useApp();
  const { token } = theme.useToken();
  const [draft, setDraft] = useState<Draft | undefined>(() => id ? undefined : initialDraft());
  const [selected, setSelected] = useState<string | undefined>(id ? undefined : 'Start');
  const [error, setError] = useState('');
  const [tab, setTab] = useState('settings');
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [jsonDirty, setJSONDirty] = useState(false);
  const [mode, setMode] = useState<'canvas' | 'json'>('canvas');
  const [jsonOpened, setJSONOpened] = useState(false);
  const [selectedEdge, setSelectedEdge] = useState<string>();
  const [collapsed, setCollapsed] = useState(() => {
    try {
      const value = JSON.parse(localStorage.getItem('autohub.workflow.panels') ?? '{}');
      return { plugin: value?.plugin === true, node: value?.node === true };
    } catch {
      return { plugin: false, node: false };
    }
  });
  const [dragPositions, setDragPositions] = useState<Map<string, CanvasNode['position']>>(() => new Map());
  const locked = busy || jsonDirty;
  const unsaved = dirty || jsonDirty;
  const canvas = useRef<HTMLDivElement>(null);
  const flow = useRef<ReactFlowInstance<CanvasNode, CanvasLink> | null>(null);
  const fitInitially = useRef(true);

  function togglePanel(panel: keyof typeof collapsed) {
    const next = { ...collapsed, [panel]: !collapsed[panel] };
    setCollapsed(next);
    try { localStorage.setItem('autohub.workflow.panels', JSON.stringify(next)); } catch {}
  }

  useEffect(() => {
    if (!id) return;
    let active = true;
    api<Draft>(workflowPath(id)).then((value) => {
      if (active) { setDraft(value); setSelected(value.nodes[0]?.id); }
    }).catch((err: Error) => { if (active) setError(err.message); });
    return () => { active = false; };
  }, [id]);

  useEffect(() => {
    if (!unsaved) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [unsaved]);

  function edit(update: (current: Draft) => Draft) {
    if (locked) return;
    setDraft((current) => current ? update(current) : current);
    setDirty(true);
  }
  const updateManifest = (delta: Partial<Manifest>) => edit((current) => ({ ...current, manifest: { ...current.manifest, ...delta } }));
  const updateStep = (stepId: string, delta: Partial<Step>) =>
    edit((current) => ({ ...current, nodes: current.nodes.map((step) => step.id === stepId ? { ...step, ...delta } : step) }));

  const baseCanvasNodes = useMemo<CanvasNode[]>(() => (draft?.nodes ?? []).map((step) => ({
    id: step.id, type: 'workflowStep', data: { step, entry: !!draft?.manifest.tasks.some((task) => task.entry === step.id) },
    position: { x: step.x, y: step.y }, selected: selected === step.id,
    ariaLabel: nodeName(step),
  })), [draft?.nodes, draft?.manifest.tasks, selected]);
  const canvasNodes = useMemo(() => dragPositions.size ? baseCanvasNodes.map((node) => {
    const position = dragPositions.get(node.id);
    return position ? { ...node, position, dragging: true } : node;
  }) : baseCanvasNodes, [baseCanvasNodes, dragPositions]);
  const jsonGraph = useMemo<WorkflowGraph | undefined>(() => draft && ({
    manifest: draft.manifest, nodes: draft.nodes,
  }), [draft?.manifest, draft?.nodes]);
  const jsonExportKey = useMemo(() => jsonGraph && JSON.stringify({
    manifest: jsonGraph.manifest,
    nodes: jsonGraph.nodes.map(({ x, y, label, ...node }) => node),
  }), [jsonGraph]);
  const edges = useMemo<CanvasLink[]>(() => (draft?.nodes ?? []).flatMap((step) =>
    (['next', 'onError'] as const).flatMap((type) => {
      const target = step[type];
      if (!target) return [];
      const edgeId = `${step.id}-${type}`;
      return [{ id: edgeId, type: 'workflowLink' as const, source: step.id, sourceHandle: type, target,
        selected: selectedEdge === edgeId, data: { editable: !locked }, interactionWidth: 24,
        ariaLabel: `${nodeName(step)} · ${type === 'onError' ? '异常' : '下一步'}`,
        className: type === 'onError' ? 'workflow-edge-error' : 'workflow-edge-next' }];
    }),
  ), [draft?.nodes, locked, selectedEdge]);
  const moveNodes: OnNodesChange<CanvasNode> = (changes) => {
    if (locked) return;
    const positions = changes.flatMap((change) => change.type === 'position' && change.position
      ? [{ id: change.id, position: change.position, dragging: change.dragging }] : []);
    if (!positions.length) return;
    const committed = new Map(positions.filter((change) => !change.dragging).map((change) => [change.id, change.position]));
    if (committed.size) edit((current) => ({
      ...current, nodes: current.nodes.map((step) => committed.has(step.id) ? { ...step, ...committed.get(step.id)! } : step),
    }));
    setDragPositions((current) => {
      const next = new Map(current);
      for (const change of positions) {
        if (change.dragging) next.set(change.id, change.position);
        else next.delete(change.id);
      }
      return next;
    });
  };

  function validConnection({ source, target, sourceHandle }: Connection | Edge) {
    return !locked && isLinkType(sourceHandle) && canLink(draft?.nodes ?? [], source, target);
  }

  function connect(connection: Connection) {
    const { source, target, sourceHandle } = connection;
    if (isLinkType(sourceHandle) && validConnection(connection)) {
      updateStep(source, { [sourceHandle]: target });
      setSelectedEdge(`${source}-${sourceHandle}`);
    }
  }

  function disconnect(edge: Edge) {
    if (locked || !isLinkType(edge.sourceHandle)) return;
    updateStep(edge.source, { [edge.sourceHandle]: undefined });
    setSelectedEdge(undefined);
  }

  function removeStep(stepId: string) {
    edit((current) => ({
      ...current,
      nodes: current.nodes.filter(({ id }) => id !== stepId).map((step) => ({
        ...step, next: step.next === stepId ? undefined : step.next, onError: step.onError === stepId ? undefined : step.onError,
      })),
      manifest: { ...current.manifest, tasks: current.manifest.tasks.map((task) => task.entry === stepId ? { ...task, entry: '' } : task) },
    }));
    setSelected(undefined);
  }

  function addStep() {
    if (!draft) return;
    const stepId = `step_${globalThis.crypto?.randomUUID?.() ?? Math.random().toString(36).slice(2)}`;
    const viewport = flow.current?.getViewport() ?? { x: 0, y: 0, zoom: 1 };
    const left = (24 - viewport.x) / viewport.zoom;
    const top = (24 - viewport.y) / viewport.zoom;
    const width = (canvas.current?.clientWidth ?? 420) / viewport.zoom;
    const columns = Math.max(1, Math.floor((width - 48) / 246));
    let position = { x: left, y: top };
    for (let slot = 0; ; slot += 1) {
      position = { x: left + (slot % columns) * 246, y: top + Math.floor(slot / columns) * 166 };
      if (!draft.nodes.some((node) => Math.abs(node.x - position.x) < 235 && Math.abs(node.y - position.y) < 154)) break;
    }
    const belowCanvas = position.y * viewport.zoom + viewport.y + 148 * viewport.zoom > (canvas.current?.clientHeight ?? 440);
    const nextViewport = belowCanvas ? { ...viewport, y: 72 - position.y * viewport.zoom } : draft.viewport;
    edit((current) => ({ ...current, viewport: nextViewport, nodes: [...current.nodes,
      { id: stepId, label: '新节点', recognition: 'DirectHit', action: 'DoNothing', ...position }],
    }));
    if (belowCanvas && nextViewport) void flow.current?.setViewport(nextViewport);
    setSelected(stepId);
  }

  function updateTask(index: number, delta: Partial<Action>) {
    edit((current) => ({ ...current, manifest: { ...current.manifest, tasks: current.manifest.tasks.map((task, i) => i === index ? { ...task, ...delta } : task) } }));
  }

  async function save(): Promise<Draft> {
    if (!draft) throw new Error('草稿尚未加载');
    if (draft.revision && !dirty) return draft;
    const { manifest, nodes, revision } = draft;
    const viewport = flow.current?.getViewport() ?? draft.viewport;
    const pluginId = manifest.id.trim();
    if (!pluginId) throw new Error('请填写插件标识');
    const saved = await api<Draft>(workflowPath(pluginId), json('PUT', {
      manifest: { ...manifest, id: pluginId, name: manifest.name.trim(), version: manifest.version.trim() }, nodes, revision, viewport,
    }));
    setDraft(saved);
    setDirty(false);
    // Keep the current canvas on the first save while making browser refresh reopen this draft.
    if (!id) window.history.replaceState(window.history.state, '', `${window.location.pathname}${window.location.search}#${editorPath(saved.manifest.id)}`);
    return saved;
  }

  async function run(work: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    setError('');
    try { await work(); }
    catch (failure) { setError((failure as Error).message); }
    finally { setBusy(false); }
  }

  async function mutateResource(name: string, file?: File, kind?: ModelKind) {
    if (locked) return;
    await run(async () => {
      const current = await save();
      const endpoint = kind
        ? `${workflowPath(current.manifest.id)}/models?kind=${kind}&name=${encodeURIComponent(name)}`
        : imagePath(current.manifest.id, name);
      const revised = await api<Draft>(`${endpoint}&revision=${current.revision}`, {
        method: file ? 'POST' : 'DELETE', body: file,
      });
      setDraft(revised);
      void message.success(file ? '资源已上传' : '资源已删除');
    });
  }

  if (!draft) return error ? <Alert type="error" showIcon title={error} /> : <Spin />;
  const { manifest, images } = draft;
  const models = draft.models ?? [];
  const step = draft.nodes.find(({ id: stepId }) => stepId === selected);
  const edge = edges.find((item) => item.id === selectedEdge);
  const lookupNode = (id: string) => draft.nodes.find((node) => node.id === id);
  const nodeOptions = draft.nodes.map((node) => ({ value: node.id, label: nodeName(node) }));
  const settings = <Form layout="vertical" component="div" disabled={locked}>
    <Field label="插件标识"><Input aria-label="插件标识" placeholder="例如 app-audit" value={manifest.id} disabled={draft.revision > 0} onChange={(event) => updateManifest({ id: event.target.value })} /></Field>
    <Field label="插件名称"><Input aria-label="插件名称" value={manifest.name} maxLength={80} onChange={(event) => updateManifest({ name: event.target.value })} /></Field>
    <Field label="版本"><Input aria-label="版本" placeholder="1.0.0" value={manifest.version} onChange={(event) => updateManifest({ version: event.target.value })} /></Field>
    <Field label="说明"><Input.TextArea aria-label="说明" rows={2} maxLength={1000} value={manifest.description} onChange={(event) => updateManifest({ description: event.target.value })} /></Field>
  </Form>;
  const tasks = <Flex vertical gap="small">
    {manifest.tasks.map((task, index) => <Card size="small" key={index} title={task.name || '未命名任务'} extra={
      <Button type="text" size="small" aria-label={`删除任务 ${index + 1}`} icon={<DeleteOutlined />} disabled={locked}
        onClick={() => updateManifest({ tasks: manifest.tasks.filter((_, i) => i !== index) })} />
    }><Form layout="vertical" component="div" disabled={locked}>
      <Field label="任务标识"><Input aria-label={`任务标识 ${index + 1}`} value={task.id} onChange={(event) => updateTask(index, { id: event.target.value })} /></Field>
      <Field label="任务名称"><Input aria-label={`任务名称 ${index + 1}`} value={task.name} onChange={(event) => updateTask(index, { name: event.target.value })} /></Field>
      <Field label="入口节点"><Select aria-label={`入口节点 ${index + 1}`} allowClear placeholder="选择入口节点" options={nodeOptions} value={task.entry || undefined} onChange={(entry) => updateTask(index, { entry: entry ?? '' })} /></Field>
    </Form></Card>)}
    <Button icon={<PlusOutlined />} disabled={locked} onClick={() => updateManifest({ tasks: [...manifest.tasks, { id: '', name: '', entry: '' }] })}>添加任务</Button>
  </Flex>;
  const resourceActions = (name: string, references: Step[], kind?: ModelKind) => references.length > 0
    ? <Typography.Paragraph type="secondary" className="workflow-resource-refs">
      引用节点 {references.map((node) => <Button key={node.id} size="small" type="link" onClick={() => setSelected(node.id)}>{nodeName(node)}</Button>)}
    </Typography.Paragraph> : <Popconfirm title={`删除 ${name}？`} onConfirm={() => mutateResource(name, undefined, kind)}>
      <Button size="small" danger type="link" disabled={locked}>删除</Button>
    </Popconfirm>;
  const resources = <Flex vertical gap="small">
    <Upload accept=".png,image/png" showUploadList={false} disabled={locked} beforeUpload={(file) => {
      void mutateResource(file.name, file);
      return Upload.LIST_IGNORE;
    }}><Button icon={<UploadOutlined />} disabled={locked}>上传 PNG</Button></Upload>
    {images.length === 0 && <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无 PNG" />}
    {images.map((image) => {
      const references = draft.nodes.filter((node) => usesRecognition(node, (value) => templatesFor(value).includes(image.name), lookupNode));
      return <Card key={image.name} size="small">
        <Flex gap="small" align="center"><Image src={imagePath(manifest.id, image.name)} alt={image.name} width={56} />
          <div className="workflow-resource-name"><Typography.Text>{image.name}</Typography.Text><br />
            <Typography.Text type="secondary">{image.width} × {image.height}</Typography.Text></div></Flex>
        {resourceActions(image.name, references)}
      </Card>;
    })}
    <Typography.Text strong>ONNX 模型</Typography.Text>
    {(['classify', 'detect'] as const).map((kind) => <Upload key={kind} accept=".onnx" showUploadList={false} disabled={locked}
      beforeUpload={(file) => { void mutateResource(file.name, file, kind); return Upload.LIST_IGNORE; }}>
      <Button icon={<UploadOutlined />} disabled={locked}>上传{kind === 'classify' ? '分类' : '检测'}模型</Button>
    </Upload>)}
    {models.map(({ name, kind, size }) => {
      const references = draft.nodes.filter((node) => usesRecognition(node, (value) => modelKind(value.recognition) === kind && value.model === name, lookupNode));
      return <Card key={`${kind}/${name}`} size="small">
        <Typography.Text className="workflow-resource-name">{name}</Typography.Text><br />
        <Typography.Text type="secondary">{kind === 'classify' ? '分类' : '检测'} · {size >= 1048576 ? `${(size / 1048576).toFixed(1)} MiB` : `${Math.max(1, Math.round(size / 1024))} KiB`}</Typography.Text>
        {resourceActions(name, references, kind)}
      </Card>;
    })}
  </Flex>;

  return <Flex vertical gap="middle" className="workflow-editor"
    data-theme={token.colorBgBase === '#000' ? 'dark' : 'light'}
    style={{
      '--workflow-border': token.colorBorder, '--workflow-surface': token.colorBgContainer,
      '--workflow-primary': token.colorPrimary, '--workflow-error': token.colorError,
      '--workflow-muted': token.colorTextSecondary,
    } as React.CSSProperties}>
    <Flex justify="space-between" align="center" gap="small" wrap>
      <Space wrap><Button onClick={() => {
        if (!unsaved || window.confirm('离开编辑器？尚有未保存的更改。')) history.push('/plugins');
      }}>返回插件中心</Button><Typography.Text strong>{manifest.name}</Typography.Text>{dirty && <Typography.Text type="secondary">未保存</Typography.Text>}</Space>
      <Space wrap>
        <Segmented<'canvas' | 'json'> value={mode} options={[
          { value: 'canvas', label: <><span className="workflow-mode-wide">节点属性</span><span className="workflow-mode-narrow">画布</span></> },
          { value: 'json', label: 'JSON' },
        ]} onChange={(value) => {
          setMode(value);
          if (value === 'json') setJSONOpened(true);
        }} />
        <Button disabled={locked} onClick={() => void run(async () => { await save(); void message.success('草稿已保存'); })}>保存草稿</Button>
        <Button disabled={locked} onClick={() => void run(async () => {
          const current = await save();
          await api(`${workflowPath(current.manifest.id)}/validate`, json('POST', { revision: current.revision }));
          void message.success('校验通过');
        })}>校验</Button>
        <Popconfirm title={`发布版本 ${manifest.version}？`} okText="确认发布" onConfirm={() => run(async () => {
          const current = await save();
          await api(`${workflowPath(current.manifest.id)}/publish`, json('POST', { revision: current.revision }));
          void message.success(`版本 ${current.manifest.version} 已发布`);
        })}><Button type="primary" disabled={locked}>发布</Button></Popconfirm>
      </Space>
    </Flex>
    {error && <Alert type="error" showIcon title={error} />}
    {jsonDirty && <Alert type="info" showIcon title="应用或放弃 JSON 改动后，可继续编辑画布、保存和发布。" />}
    <Flex gap="small" wrap>
      <Button size="small" icon={collapsed.plugin ? <MenuUnfoldOutlined /> : <MenuFoldOutlined />}
        aria-expanded={!collapsed.plugin} aria-controls="workflow-plugin-panel" onClick={() => togglePanel('plugin')}>
        {collapsed.plugin ? '展开插件信息' : '收起插件信息'}
      </Button>
      {mode === 'canvas' && <Button size="small" icon={collapsed.node ? <MenuFoldOutlined /> : <MenuUnfoldOutlined />}
        aria-expanded={!collapsed.node} aria-controls="workflow-node-panel" onClick={() => togglePanel('node')}>
        {collapsed.node ? '展开节点属性' : '收起节点属性'}
      </Button>}
    </Flex>
    <div className={`workflow-grid${mode === 'json' ? ' workflow-grid-json' : ''}${collapsed.plugin ? ' workflow-plugin-collapsed' : ''}${collapsed.node && mode === 'canvas' ? ' workflow-node-collapsed' : ''}`} aria-busy={busy}>
      <Card size="small" id="workflow-plugin-panel" className="workflow-sidebar" hidden={collapsed.plugin}>
        <Tabs activeKey={tab} onChange={setTab} items={[
          { key: 'settings', label: '插件信息', children: settings },
          { key: 'tasks', label: '任务', children: tasks },
          { key: 'resources', label: '资源', children: resources },
        ]} />
      </Card>
      <Card size="small" title="流程画布" className="workflow-canvas-card"
        extra={<Button size="small" icon={<PlusOutlined />} disabled={locked} onClick={addStep}>添加节点</Button>}>
        <Flex gap="small" align="center" wrap className="workflow-canvas-tools">
          {edge ? <>
            <Typography.Text type="secondary">拖动连线末端可改接</Typography.Text>
            <Button size="small" disabled={locked} onClick={() => disconnect(edge)}>断开连线</Button>
          </> : <Typography.Text type="secondary">从节点右侧圆点拖到目标节点左侧</Typography.Text>}
        </Flex>
        <div className="workflow-canvas" ref={canvas}>
          <ReactFlow<CanvasNode, CanvasLink>
            nodes={canvasNodes} edges={edges} nodeTypes={nodeTypes} edgeTypes={workflowEdgeTypes}
            onNodesChange={moveNodes} onInit={(instance) => { flow.current = instance; fitInitially.current = false; }}
            onNodeClick={(_, node) => { setSelected(node.id); setSelectedEdge(undefined); }}
            onPaneClick={() => { setSelected(undefined); setSelectedEdge(undefined); }}
            onEdgeClick={(_, selectedLink) => setSelectedEdge(selectedLink.id)}
            onEdgesChange={(changes) => {
              const selection = changes.find((change) => change.type === 'select' && change.selected);
              if (selection?.type === 'select') setSelectedEdge(selection.id);
            }}
            onConnect={connect} isValidConnection={validConnection} connectionRadius={26}
            onMoveEnd={(event, viewport) => {
              if (!event || busy) return;
              setDraft((current) => current && ({ ...current, viewport }));
              setDirty(true);
            }}
            fitView={fitInitially.current && !draft.viewport} defaultViewport={draft.viewport} minZoom={0.1} maxZoom={2}
            fitViewOptions={{ maxZoom: 1, padding: 0.18 }} nodesDraggable={!locked} nodesConnectable={!locked}
            deleteKeyCode={null} edgesReconnectable={false} proOptions={{ hideAttribution: true }}>
            <Background />
            <Controls showInteractive={false} />
          </ReactFlow>
        </div>
      </Card>
      <Card size="small" id="workflow-node-panel" title="节点属性" className="workflow-sidebar workflow-node-sidebar" hidden={mode !== 'canvas' || collapsed.node}>
        {step ? <fieldset disabled={locked} className="workflow-fields">
          <NodeForm step={step} images={images} models={models} nodes={draft.nodes} disabled={locked}
            update={(delta) => updateStep(step.id, delta)} remove={() => removeStep(step.id)} />
        </fieldset> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="选择画布节点" />}
      </Card>
      {jsonOpened && jsonGraph && jsonExportKey && <Card size="small" title="JSON" className="workflow-json-card" hidden={mode !== 'json'}>
        <WorkflowJSON graph={jsonGraph} exportKey={jsonExportKey} visible={mode === 'json'} locked={draft.revision > 0} dirty={jsonDirty} disabled={busy}
          onDirty={setJSONDirty} onApply={(updated) => {
            setDraft((current) => current && ({ ...current, ...updated }));
            setSelected((current) => updated.nodes.some((node) => node.id === current) ? current : updated.nodes[0]?.id);
            setSelectedEdge(undefined);
            setJSONDirty(false);
            setDirty(true);
          }} />
      </Card>}
    </div>
  </Flex>;
}
