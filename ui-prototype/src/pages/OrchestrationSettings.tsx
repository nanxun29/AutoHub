import {
  ArrowDownOutlined,
  ArrowUpOutlined,
  DeleteOutlined,
  EyeOutlined,
  PlayCircleOutlined,
  PlusOutlined,
  ReloadOutlined,
  StopOutlined,
} from '@ant-design/icons';
import {
  App,
  Button,
  Card,
  Drawer,
  Flex,
  Form,
  Input,
  InputNumber,
  Popconfirm,
  Select,
  Space,
  Table,
  Tabs,
  Tag,
  Typography,
} from 'antd';
import React, { useEffect, useMemo, useState } from 'react';
import { api, displayTime, json, online, type Device, type Workspace as WorkspaceData } from '../api';

export type OrchestrationStep = {
  id: string;
  name: string;
  deviceId: string;
  pluginId: string;
  actionId: string;
  count?: number;
  vars?: Record<string, string>;
  condition?: string;
  onFailure?: 'stop' | 'continue' | 'skip_stage';
  timeoutSeconds?: number;
};

export type OrchestrationStage = {
  id: string;
  name: string;
  steps: OrchestrationStep[];
};

export type OrchestrationItem = {
  id: string;
  name: string;
  description: string;
  stages: OrchestrationStage[];
  notifyReceiverId?: string;
  notifyOn?: string;
  updatedAt: string;
};

type OrchestrationStepState = {
  stepId: string;
  stepName: string;
  stageIndex: number;
  deviceId: string;
  pluginId: string;
  actionId: string;
  runId?: string;
  status: string;
  outputs?: Record<string, string>;
  error?: string;
  startedAt?: string;
  finishedAt?: string;
};

type OrchestrationRunItem = {
  id: string;
  orchestrationId: string;
  orchestrationName: string;
  source: string;
  status: string;
  currentStage: number;
  totalStages: number;
  stages: OrchestrationStage[];
  stepStates: Record<string, OrchestrationStepState>;
  error?: string;
  createdAt: string;
  updatedAt: string;
};

type SharedVarItem = {
  namespace: string;
  key: string;
  value: string;
  updatedBy?: string;
  expiresAt: string;
  updatedAt: string;
};

const statusColor: Record<string, string> = {
  pending: 'default',
  running: 'processing',
  done: 'success',
  failed: 'error',
  stopped: 'warning',
  skipped: 'default',
};

const statusText: Record<string, string> = {
  pending: '待执行',
  running: '执行中',
  done: '已完成',
  failed: '失败',
  stopped: '已停止',
  skipped: '已跳过',
};

function parseVarsText(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const idx = line.indexOf('=');
    if (idx <= 0) continue;
    const k = line.slice(0, idx).trim();
    const v = line.slice(idx + 1).trim();
    if (k) out[k] = v;
  }
  return out;
}

function formatVarsText(vars?: Record<string, string>): string {
  if (!vars) return '';
  return Object.entries(vars)
    .map(([k, v]) => `${k}=${v}`)
    .join('\n');
}

function makeStep(stageIdx: number, stepIdx: number, defaultDeviceId = ''): OrchestrationStep {
  return {
    id: `s${stageIdx}_${stepIdx}`,
    name: `步骤 ${stageIdx}.${stepIdx}`,
    deviceId: defaultDeviceId,
    pluginId: '',
    actionId: '',
    count: 1,
    onFailure: 'stop',
    timeoutSeconds: 0,
  };
}

export default function OrchestrationSettings({
  devices,
  versions,
}: {
  devices: Device[];
  versions: WorkspaceData['versions'];
}) {
  const { message } = App.useApp();
  const [orchs, setOrchs] = useState<OrchestrationItem[]>([]);
  const [runs, setRuns] = useState<OrchestrationRunItem[]>([]);
  const [sharedVars, setSharedVars] = useState<SharedVarItem[]>([]);
  const [loading, setLoading] = useState(false);

  // Editor drawer state
  const [editorOpen, setEditorOpen] = useState(false);
  const [editingId, setEditingId] = useState<string>('');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [stages, setStages] = useState<OrchestrationStage[]>([]);
  const [varsDraft, setVarsDraft] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);

  // Run detail drawer state
  const [activeRunId, setActiveRunId] = useState<string>('');
  const [activeRun, setActiveRun] = useState<OrchestrationRunItem | null>(null);
  const [stopping, setStopping] = useState(false);

  // Shared var create drawer state
  const [svOpen, setSvOpen] = useState(false);
  const [svNs, setSvNs] = useState('default');
  const [svKey, setSvKey] = useState('');
  const [svVal, setSvVal] = useState('');
  const [svTtl, setSvTtl] = useState(3600);
  const [svSaving, setSvSaving] = useState(false);

  const deviceMap = useMemo(() => new Map(devices.map((d) => [d.id, d])), [devices]);

  const latestByPlugin = useMemo(() => {
    const map = new Map<string, WorkspaceData['versions'][number]>();
    for (const v of versions) {
      if (!map.has(v.pluginId)) map.set(v.pluginId, v);
    }
    return map;
  }, [versions]);

  const pluginTaskOptions = useMemo(
    () =>
      Array.from(latestByPlugin.values()).flatMap((v) =>
        v.manifest.tasks.map((t) => ({
          value: `${v.pluginId}:${t.id}`,
          label: `${v.manifest.name} · ${t.name}`,
          pluginId: v.pluginId,
          actionId: t.id,
        })),
      ),
    [latestByPlugin],
  );

  const refresh = async () => {
    setLoading(true);
    try {
      const [oRes, rRes, svRes] = await Promise.all([
        api<{ orchestrations: OrchestrationItem[] }>('/orchestrations'),
        api<{ runs: OrchestrationRunItem[] }>('/orchestration-runs'),
        api<{ vars: SharedVarItem[] }>('/shared-vars'),
      ]);
      setOrchs(oRes.orchestrations ?? []);
      setRuns(rRes.runs ?? []);
      setSharedVars(svRes.vars ?? []);
    } catch (e) {
      message.error(e instanceof Error ? e.message : '加载联动编排失败');
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    void refresh();
  }, []);

  // Poll active orchestration run while running
  useEffect(() => {
    if (!activeRunId) return;
    let cancelled = false;
    const poll = async () => {
      try {
        const res = await api<OrchestrationRunItem>(`/orchestration-runs/${encodeURIComponent(activeRunId)}`);
        if (!cancelled) setActiveRun(res);
        if (!cancelled && res.status === 'running') {
          timer = window.setTimeout(poll, 2000);
        }
      } catch {
        // ignore transient poll error
      }
    };
    let timer = 0;
    void poll();
    return () => {
      cancelled = true;
      if (timer) window.clearTimeout(timer);
    };
  }, [activeRunId]);

  const openEditor = (item?: OrchestrationItem) => {
    if (!item) {
      const firstDev = devices[0]?.id ?? '';
      const initialStage: OrchestrationStage = {
        id: 'stage_1',
        name: '阶段 1',
        steps: [makeStep(1, 1, firstDev)],
      };
      setEditingId('');
      setName('');
      setDescription('');
      setStages([initialStage]);
      setVarsDraft({});
    } else {
      const clonedStages = (item.stages ?? []).map((st) => ({
        ...st,
        steps: (st.steps ?? []).map((s) => ({ ...s })),
      }));
      const draftMap: Record<string, string> = {};
      for (const st of clonedStages) {
        for (const s of st.steps) {
          draftMap[s.id] = formatVarsText(s.vars);
        }
      }
      setEditingId(item.id);
      setName(item.name);
      setDescription(item.description || '');
      setStages(clonedStages);
      setVarsDraft(draftMap);
    }
    setEditorOpen(true);
  };

  const handleSave = async () => {
    if (!name.trim()) {
      message.warning('请填写联动编排名称');
      return;
    }
    const payloadStages = stages.map((st) => ({
      ...st,
      steps: st.steps.map((s) => ({
        ...s,
        vars: parseVarsText(varsDraft[s.id] ?? ''),
      })),
    }));
    setSaving(true);
    try {
      await api(
        editingId ? `/orchestrations/${encodeURIComponent(editingId)}` : '/orchestrations',
        json(editingId ? 'PUT' : 'POST', {
          name: name.trim(),
          description: description.trim(),
          stages: payloadStages,
        }),
      );
      message.success(editingId ? '已更新联动编排' : '已创建联动编排');
      setEditorOpen(false);
      await refresh();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '保存失败');
    } finally {
      setSaving(false);
    }
  };

  const handleRun = async (id: string) => {
    try {
      const res = await api<OrchestrationRunItem>(`/orchestrations/${encodeURIComponent(id)}/run`, json('POST', {}));
      message.success(`已启动联动「${res.orchestrationName}」`);
      setActiveRun(res);
      setActiveRunId(res.id);
      await refresh();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '启动联动失败');
    }
  };

  const handleStopRun = async (runId: string) => {
    setStopping(true);
    try {
      await api(`/orchestration-runs/${encodeURIComponent(runId)}/stop`, json('POST', {}));
      message.success('已下发停止指令至全部关联设备');
      const updated = await api<OrchestrationRunItem>(`/orchestration-runs/${encodeURIComponent(runId)}`);
      setActiveRun(updated);
      await refresh();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '停止失败');
    } finally {
      setStopping(false);
    }
  };

  const handleDeleteOrch = async (id: string) => {
    try {
      await api(`/orchestrations/${encodeURIComponent(id)}`, { method: 'DELETE' });
      message.success('已删除联动编排');
      await refresh();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '删除失败');
    }
  };

  const handleSaveSharedVar = async () => {
    if (!svKey.trim()) {
      message.warning('请填写变量键名');
      return;
    }
    setSvSaving(true);
    try {
      await api('/shared-vars', json('PUT', { namespace: svNs.trim() || 'default', key: svKey.trim(), value: svVal, ttlSeconds: svTtl }));
      message.success('已写入共享变量');
      setSvOpen(false);
      setSvKey('');
      setSvVal('');
      await refresh();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '写入失败');
    } finally {
      setSvSaving(false);
    }
  };

  const handleDeleteSharedVar = async (ns: string, key: string) => {
    try {
      await api(`/shared-vars?namespace=${encodeURIComponent(ns)}&key=${encodeURIComponent(key)}`, { method: 'DELETE' });
      message.success('已删除共享变量');
      await refresh();
    } catch (e) {
      message.error(e instanceof Error ? e.message : '删除失败');
    }
  };

  const updateStage = (idx: number, updater: (s: OrchestrationStage) => OrchestrationStage) => {
    setStages((prev) => prev.map((st, i) => (i === idx ? updater(st) : st)));
  };

  const moveStage = (idx: number, dir: -1 | 1) => {
    setStages((prev) => {
      const next = idx + dir;
      if (next < 0 || next >= prev.length) return prev;
      const copy = [...prev];
      [copy[idx], copy[next]] = [copy[next], copy[idx]];
      return copy;
    });
  };

  const addStage = () => {
    const idx = stages.length + 1;
    setStages((prev) => [
      ...prev,
      { id: `stage_${idx}`, name: `阶段 ${idx}`, steps: [makeStep(idx, 1, devices[0]?.id ?? '')] },
    ]);
  };

  const addStep = (stageIdx: number) => {
    updateStage(stageIdx, (st) => {
      const nextIdx = st.steps.length + 1;
      const id = `s${stageIdx + 1}_${nextIdx}_${Math.floor(Math.random() * 90 + 10)}`;
      return { ...st, steps: [...st.steps, { ...makeStep(stageIdx + 1, nextIdx, devices[0]?.id ?? ''), id }] };
    });
  };

  return (
    <Flex vertical gap="middle">
      <Tabs
        items={[
          {
            key: 'list',
            label: `联动编排 (${orchs.length})`,
            children: (
              <Flex vertical gap="middle">
                <Flex gap={8} wrap>
                  <Button type="primary" icon={<PlusOutlined />} onClick={() => openEditor()}>
                    新建联动编排
                  </Button>
                  <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void refresh()}>
                    刷新
                  </Button>
                </Flex>
                <Table<OrchestrationItem>
                  rowKey="id"
                  loading={loading}
                  pagination={false}
                  dataSource={orchs}
                  scroll={{ x: 760 }}
                  locale={{ emptyText: '暂无多设备联动编排，点击上方新建或让 AI 助手生成' }}
                  columns={[
                    {
                      title: '联动名称',
                      dataIndex: 'name',
                      render: (val, item) => (
                        <Flex vertical gap={2}>
                          <Typography.Text strong>{val}</Typography.Text>
                          {item.description && (
                            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                              {item.description}
                            </Typography.Text>
                          )}
                        </Flex>
                      ),
                    },
                    {
                      title: '阶段与并行步骤',
                      render: (_, item) => {
                        const stageCount = item.stages?.length ?? 0;
                        const stepCount = (item.stages ?? []).reduce((sum, st) => sum + (st.steps?.length ?? 0), 0);
                        const devNames = Array.from(
                          new Set(
                            (item.stages ?? []).flatMap((st) =>
                              (st.steps ?? []).map((s) => deviceMap.get(s.deviceId)?.name ?? s.deviceId),
                            ),
                          ),
                        );
                        return (
                          <Flex vertical gap={4}>
                            <span>
                              {stageCount} 个阶段 · {stepCount} 个步骤
                            </span>
                            <Flex wrap gap={4}>
                              {devNames.slice(0, 4).map((d) => (
                                <Tag key={d}>{d}</Tag>
                              ))}
                              {devNames.length > 4 && <Tag>+{devNames.length - 4}</Tag>}
                            </Flex>
                          </Flex>
                        );
                      },
                    },
                    {
                      title: '更新时间',
                      dataIndex: 'updatedAt',
                      width: 170,
                      render: (v) => displayTime(v),
                    },
                    {
                      title: '操作',
                      width: 220,
                      render: (_, item) => (
                        <Space size={4}>
                          <Button type="primary" size="small" icon={<PlayCircleOutlined />} onClick={() => void handleRun(item.id)}>
                            运行
                          </Button>
                          <Button size="small" onClick={() => openEditor(item)}>
                            编辑
                          </Button>
                          <Popconfirm title={`确认删除联动「${item.name}」？`} onConfirm={() => void handleDeleteOrch(item.id)}>
                            <Button size="small" danger type="text" icon={<DeleteOutlined />} />
                          </Popconfirm>
                        </Space>
                      ),
                    },
                  ]}
                />
              </Flex>
            ),
          },
          {
            key: 'runs',
            label: `联动执行记录 (${runs.length})`,
            children: (
              <Flex vertical gap="middle">
                <Flex gap={8}>
                  <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void refresh()}>
                    刷新
                  </Button>
                </Flex>
                <Table<OrchestrationRunItem>
                  rowKey="id"
                  loading={loading}
                  pagination={false}
                  dataSource={runs}
                  scroll={{ x: 720 }}
                  locale={{ emptyText: '暂无联动执行记录' }}
                  columns={[
                    { title: '联动名称', dataIndex: 'orchestrationName' },
                    {
                      title: '状态',
                      dataIndex: 'status',
                      width: 110,
                      render: (st: string) => <Tag color={statusColor[st] ?? 'default'}>{statusText[st] ?? st}</Tag>,
                    },
                    {
                      title: '阶段进度',
                      width: 110,
                      render: (_, r) => `${r.currentStage} / ${r.totalStages}`,
                    },
                    { title: '触发来源', dataIndex: 'source', width: 100 },
                    { title: '开始时间', dataIndex: 'createdAt', width: 170, render: (v) => displayTime(v) },
                    {
                      title: '操作',
                      width: 150,
                      render: (_, r) => (
                        <Space size={4}>
                          <Button
                            size="small"
                            icon={<EyeOutlined />}
                            onClick={() => {
                              setActiveRun(r);
                              setActiveRunId(r.id);
                            }}
                          >
                            详情
                          </Button>
                          {r.status === 'running' && (
                            <Button size="small" danger icon={<StopOutlined />} onClick={() => void handleStopRun(r.id)}>
                              停止
                            </Button>
                          )}
                        </Space>
                      ),
                    },
                  ]}
                />
              </Flex>
            ),
          },
          {
            key: 'shared-vars',
            label: `共享变量 (${sharedVars.length})`,
            children: (
              <Flex vertical gap="middle">
                <Flex gap={8} wrap align="center">
                  <Button type="primary" icon={<PlusOutlined />} onClick={() => setSvOpen(true)}>
                    写入共享变量
                  </Button>
                  <Button icon={<ReloadOutlined />} loading={loading} onClick={() => void refresh()}>
                    刷新
                  </Button>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    插件内可通过 SharedVar 节点在多台设备间实时写入、读取或阻塞等待信号。
                  </Typography.Text>
                </Flex>
                <Table<SharedVarItem>
                  rowKey={(r) => `${r.namespace}:${r.key}`}
                  loading={loading}
                  pagination={false}
                  dataSource={sharedVars}
                  scroll={{ x: 680 }}
                  locale={{ emptyText: '当前没有活跃的跨设备共享变量' }}
                  columns={[
                    { title: '命名空间', dataIndex: 'namespace', width: 160, render: (v) => <Tag>{v}</Tag> },
                    { title: '键名', dataIndex: 'key', width: 180 },
                    {
                      title: '值',
                      dataIndex: 'value',
                      ellipsis: true,
                    },
                    { title: '来源', dataIndex: 'updatedBy', width: 130 },
                    { title: '过期时间', dataIndex: 'expiresAt', width: 170, render: (v) => displayTime(v) },
                    {
                      title: '操作',
                      width: 80,
                      render: (_, r) => (
                        <Popconfirm title={`删除 ${r.namespace}/${r.key}？`} onConfirm={() => void handleDeleteSharedVar(r.namespace, r.key)}>
                          <Button size="small" danger type="text" icon={<DeleteOutlined />} />
                        </Popconfirm>
                      ),
                    },
                  ]}
                />
              </Flex>
            ),
          },
        ]}
      />

      {/* Stage Pipeline Editor Drawer */}
      <Drawer
        title={editingId ? '编辑多设备联动编排' : '新建多设备联动编排'}
        open={editorOpen}
        width={680}
        destroyOnClose
        onClose={() => !saving && setEditorOpen(false)}
        footer={
          <Flex justify="end" gap={8}>
            <Button disabled={saving} onClick={() => setEditorOpen(false)}>
              取消
            </Button>
            <Button type="primary" loading={saving} onClick={() => void handleSave()}>
              保存联动编排
            </Button>
          </Flex>
        }
      >
        <Flex vertical gap={16}>
          <Form layout="vertical" component="div">
            <Form.Item label="联动名称" required style={{ marginBottom: 12 }}>
              <Input placeholder="例如：主号建房 + 小号自动组队" value={name} onChange={(e) => setName(e.target.value)} />
            </Form.Item>
            <Form.Item label="说明（可选）" style={{ marginBottom: 0 }}>
              <Input.TextArea rows={2} placeholder="简要描述多设备协作流程" value={description} onChange={(e) => setDescription(e.target.value)} />
            </Form.Item>
          </Form>

          <Flex justify="space-between" align="center">
            <Typography.Text strong>执行阶段（阶段间串行，阶段内多设备并行）</Typography.Text>
            <Button size="small" icon={<PlusOutlined />} onClick={addStage}>
              添加阶段
            </Button>
          </Flex>

          {stages.map((stage, stageIdx) => (
            <Card
              key={stage.id}
              size="small"
              title={
                <Flex gap={8} align="center">
                  <Tag color="blue">阶段 {stageIdx + 1}</Tag>
                  <Input
                    size="small"
                    style={{ width: 200 }}
                    value={stage.name}
                    onChange={(e) => updateStage(stageIdx, (s) => ({ ...s, name: e.target.value }))}
                  />
                </Flex>
              }
              extra={
                <Space size={2}>
                  <Button size="small" type="text" icon={<ArrowUpOutlined />} disabled={stageIdx === 0} onClick={() => moveStage(stageIdx, -1)} />
                  <Button
                    size="small"
                    type="text"
                    icon={<ArrowDownOutlined />}
                    disabled={stageIdx === stages.length - 1}
                    onClick={() => moveStage(stageIdx, 1)}
                  />
                  <Button
                    size="small"
                    type="text"
                    danger
                    icon={<DeleteOutlined />}
                    disabled={stages.length <= 1}
                    onClick={() => setStages((prev) => prev.filter((_, i) => i !== stageIdx))}
                  />
                </Space>
              }
            >
              <Flex vertical gap={12}>
                {stage.steps.map((step, stepIdx) => (
                  <Card
                    key={step.id}
                    size="small"
                    type="inner"
                    title={
                      <Flex gap={8} align="center" wrap>
                        <Input
                          size="small"
                          style={{ width: 110 }}
                          addonBefore="ID"
                          value={step.id}
                          onChange={(e) => {
                            const oldId = step.id;
                            const nextId = e.target.value;
                            setVarsDraft((prev) => {
                              const copy = { ...prev };
                              copy[nextId] = copy[oldId] ?? '';
                              if (oldId !== nextId) delete copy[oldId];
                              return copy;
                            });
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.map((s, j) => (j === stepIdx ? { ...s, id: nextId } : s)),
                            }));
                          }}
                        />
                        <Input
                          size="small"
                          style={{ width: 160 }}
                          placeholder="步骤名称"
                          value={step.name}
                          onChange={(e) =>
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.map((s, j) => (j === stepIdx ? { ...s, name: e.target.value } : s)),
                            }))
                          }
                        />
                      </Flex>
                    }
                    extra={
                      stage.steps.length > 1 ? (
                        <Button
                          size="small"
                          type="text"
                          danger
                          icon={<DeleteOutlined />}
                          onClick={() =>
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.filter((_, j) => j !== stepIdx),
                            }))
                          }
                        />
                      ) : undefined
                    }
                  >
                    <Flex vertical gap={8}>
                      <Flex gap={8} wrap>
                        <Select
                          style={{ flex: 1, minWidth: 160 }}
                          placeholder="选择目标设备"
                          value={step.deviceId || undefined}
                          onChange={(v) =>
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.map((s, j) => (j === stepIdx ? { ...s, deviceId: v } : s)),
                            }))
                          }
                          options={devices.map((d) => ({
                            value: d.id,
                            label: `${d.name}${online(d) ? '' : '（离线）'}`,
                          }))}
                        />
                        <Select
                          style={{ flex: 1.4, minWidth: 200 }}
                          placeholder="选择插件与任务入口"
                          showSearch
                          optionFilterProp="label"
                          value={step.pluginId && step.actionId ? `${step.pluginId}:${step.actionId}` : undefined}
                          onChange={(val: string) => {
                            const [pluginId, actionId] = val.split(':');
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.map((s, j) => (j === stepIdx ? { ...s, pluginId, actionId } : s)),
                            }));
                          }}
                          options={pluginTaskOptions}
                        />
                      </Flex>
                      <Flex gap={8} wrap>
                        <Select
                          style={{ width: 150 }}
                          value={step.onFailure ?? 'stop'}
                          onChange={(v: 'stop' | 'continue' | 'skip_stage') =>
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.map((s, j) => (j === stepIdx ? { ...s, onFailure: v } : s)),
                            }))
                          }
                          options={[
                            { value: 'stop', label: '失败时中止联动' },
                            { value: 'continue', label: '失败时继续后续' },
                            { value: 'skip_stage', label: '失败时跳过后续阶段' },
                          ]}
                        />
                        <InputNumber
                          min={0}
                          max={86400}
                          addonBefore="超时(秒)"
                          style={{ width: 155 }}
                          value={step.timeoutSeconds ?? 0}
                          onChange={(v) =>
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.map((s, j) => (j === stepIdx ? { ...s, timeoutSeconds: v ?? 0 } : s)),
                            }))
                          }
                        />
                        <Input
                          style={{ flex: 1, minWidth: 160 }}
                          placeholder="条件（可选，如 {{steps.s1_1.status}} == done）"
                          value={step.condition ?? ''}
                          onChange={(e) =>
                            updateStage(stageIdx, (st) => ({
                              ...st,
                              steps: st.steps.map((s, j) => (j === stepIdx ? { ...s, condition: e.target.value } : s)),
                            }))
                          }
                        />
                      </Flex>
                      <Input.TextArea
                        rows={2}
                        placeholder="入参变量（每行 key=value，支持 {{steps.s1_1.outputs.code}} 或 {{shared.default.room}}）"
                        value={varsDraft[step.id] ?? ''}
                        onChange={(e) => setVarsDraft((prev) => ({ ...prev, [step.id]: e.target.value }))}
                      />
                    </Flex>
                  </Card>
                ))}
                <Button size="small" type="dashed" icon={<PlusOutlined />} onClick={() => addStep(stageIdx)}>
                  添加并行设备步骤
                </Button>
              </Flex>
            </Card>
          ))}
        </Flex>
      </Drawer>

      {/* Real-time Orchestration Run Detail Drawer */}
      <Drawer
        title={activeRun ? `联动执行 · ${activeRun.orchestrationName}` : '联动执行详情'}
        open={Boolean(activeRunId)}
        width={560}
        onClose={() => {
          setActiveRunId('');
          setActiveRun(null);
        }}
        extra={
          activeRun?.status === 'running' ? (
            <Button size="small" danger loading={stopping} icon={<StopOutlined />} onClick={() => void handleStopRun(activeRun.id)}>
              一键停止全部设备
            </Button>
          ) : undefined
        }
      >
        {activeRun && (
          <Flex vertical gap={14}>
            <Flex gap={8} align="center" wrap>
              <Tag color={statusColor[activeRun.status] ?? 'default'}>{statusText[activeRun.status] ?? activeRun.status}</Tag>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                阶段 {activeRun.currentStage}/{activeRun.totalStages} · 来源 {activeRun.source} · {displayTime(activeRun.createdAt)}
              </Typography.Text>
            </Flex>
            {activeRun.error && <Typography.Text type="danger">{activeRun.error}</Typography.Text>}
            {(activeRun.stages ?? []).map((stage, idx) => (
              <Card key={stage.id} size="small" title={`阶段 ${idx + 1} · ${stage.name}`}>
                <Flex vertical gap={8}>
                  {(stage.steps ?? []).map((step) => {
                    const st = activeRun.stepStates?.[step.id];
                    const devName = deviceMap.get(step.deviceId)?.name ?? step.deviceId;
                    return (
                      <Flex
                        key={step.id}
                        vertical
                        gap={4}
                        style={{ padding: '8px 10px', borderRadius: 6, border: '1px solid var(--ant-color-border-secondary, #f0f0f0)' }}
                      >
                        <Flex justify="space-between" align="center" gap={8}>
                          <Typography.Text strong>
                            {step.name}（{devName}）
                          </Typography.Text>
                          <Tag color={statusColor[st?.status ?? 'pending'] ?? 'default'}>
                            {statusText[st?.status ?? 'pending'] ?? st?.status ?? '待执行'}
                          </Tag>
                        </Flex>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          {step.pluginId} / {step.actionId}
                          {st?.runId ? ` · Run ${st.runId.slice(0, 8)}` : ''}
                        </Typography.Text>
                        {st?.error && (
                          <Typography.Text type="danger" style={{ fontSize: 12 }}>
                            {st.error}
                          </Typography.Text>
                        )}
                        {st?.outputs && Object.keys(st.outputs).length > 0 && (
                          <Flex wrap gap={4}>
                            {Object.entries(st.outputs).map(([k, v]) => (
                              <Tag key={k} color="cyan">
                                {k}={v}
                              </Tag>
                            ))}
                          </Flex>
                        )}
                      </Flex>
                    );
                  })}
                </Flex>
              </Card>
            ))}
          </Flex>
        )}
      </Drawer>

      {/* Create/Set SharedVar Drawer */}
      <Drawer
        title="写入跨设备共享变量"
        open={svOpen}
        width={420}
        destroyOnClose
        onClose={() => !svSaving && setSvOpen(false)}
        footer={
          <Flex justify="end" gap={8}>
            <Button disabled={svSaving} onClick={() => setSvOpen(false)}>
              取消
            </Button>
            <Button type="primary" loading={svSaving} onClick={() => void handleSaveSharedVar()}>
              写入
            </Button>
          </Flex>
        }
      >
        <Form layout="vertical" component="div">
          <Form.Item label="命名空间">
            <Input value={svNs} onChange={(e) => setSvNs(e.target.value)} placeholder="default" />
          </Form.Item>
          <Form.Item label="键名" required>
            <Input value={svKey} onChange={(e) => setSvKey(e.target.value)} placeholder="例如 sms_code / room_id" />
          </Form.Item>
          <Form.Item label="值">
            <Input.TextArea rows={3} value={svVal} onChange={(e) => setSvVal(e.target.value)} />
          </Form.Item>
          <Form.Item label="有效期（秒）">
            <InputNumber min={1} max={604800} style={{ width: '100%' }} value={svTtl} onChange={(v) => setSvTtl(v ?? 3600)} />
          </Form.Item>
        </Form>
      </Drawer>
    </Flex>
  );
}
