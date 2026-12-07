import { App, Button, Alert, Badge, Card, Col, Descriptions, Drawer, Empty, Flex, Form, Input, Popconfirm, Progress, Row, Space, Statistic, Steps, Tag, Timeline, Typography } from 'antd';
import { PageContainer, ProCard, ProDescriptions, ProForm, ProFormDigit, ProFormSelect, ProFormSwitch, ProFormText, ProFormTextArea, ProTable } from '@ant-design/pro-components';
import type { ProColumns } from '@ant-design/pro-components';
import { Column } from '@ant-design/plots';
import { history } from '@umijs/max';
import { useState } from 'react';
import { canPublish, canRemote, defaultConfiguration, deleteManagedTask, deviceConnection, devices, disconnected, installPlugin, isActive, localMode, phaseLabels, publishPlugin, runLabels, saveConfiguration, saveManagedTask, savePlugin, startManagedTask, startRun, stopRun, webRuns, type CatalogEntry, type Demo, type Device, type ManagedTask, type Plugin, type Run, type RunPhase, type TaskConfig } from './demo';

export type WebPage = 'overview' | 'devices' | 'plugins' | 'tasks' | 'logs';
type Detail = { kind: 'device'; device: Device } | { kind: 'config'; plugin: Plugin }
  | { kind: 'plugin' | 'publish'; id: string } | { kind: 'edit'; id?: string } | { kind: 'managedTask'; task?: ManagedTask } | { kind: 'run'; id: string };
const titles: Record<WebPage, string> = { overview: '运行总览', devices: '设备管理', plugins: '插件中心', tasks: '任务管理', logs: '执行记录' };
export const runColors = { done: 'success', pending: 'warning', running: 'processing', stopped: 'error', failed: 'error' } as const;

function ConnectionIssue({ demo }: { demo: Demo }) {
  if (!disconnected(demo) && !demo.syncing && canRemote(demo)) return null;
  const title = demo.syncing ? '设备记录同步中' : demo.scenario === 'unbound' ? '设备未绑定'
    : disconnected(demo) ? `设备离线 · 最后同步 ${demo.lastSync}` : '独立模式下无法远程操作';
  return <Alert showIcon type={demo.syncing ? 'info' : 'warning'} title={title}
    action={!demo.syncing && <Button size="small" onClick={() => history.push('/android')}>查看 Android</Button>} />;
}

function ConnectionBadge({ demo, device }: { demo: Demo; device: Device }) {
  const label = deviceConnection(demo, device);
  return <Badge status={label === '在线' ? 'success' : label === '离线' ? 'warning' : label === '同步中' ? 'processing' : 'default'} text={label} />;
}

function DeviceTable({ demo, open, compact }: { demo: Demo; open: (device: Device) => void; compact?: boolean }) {
  const columns: ProColumns<Device>[] = [
    { title: '设备', dataIndex: 'name', render: (_, device) => <Space size={2} orientation="vertical"><Typography.Text strong>{device.name}</Typography.Text><Typography.Text type="secondary">{device.os}</Typography.Text></Space> },
    { title: '连接状态', render: (_, device) => <ConnectionBadge demo={demo} device={device} />, search: false },
    { title: '管理模式', render: (_, device) => device.id === 'pixel' ? localMode(demo) : device.mode, search: false },
    { title: '插件', render: (_, device) => `${device.id === 'pixel' ? demo.reportedInstalled.length : device.count} 个`, search: false },
    { title: '最近同步', render: (_, device) => device.id === 'pixel' ? demo.lastSync : device.sync, search: false },
    { title: '操作', valueType: 'option', render: (_, device) => <Button type="link" onClick={() => open(device)} aria-label={`查看 ${device.name} 详情`}>详情</Button> },
  ];
  return <ProTable<Device> headerTitle="设备状态" rowKey="id" columns={columns} dataSource={devices} search={false} options={false} pagination={false}
    scroll={{ x: 690 }} toolBarRender={compact ? () => [<Button key="devices" onClick={() => history.push('/devices')}>全部设备</Button>] : false} />;
}

function Overview({ demo, inspect }: { demo: Demo; inspect: (device: Device) => void }) {
  const runs = webRuns(demo);
  const completed = runs.filter((run) => run.status === 'done').length;
  const running = runs.filter((run) => run.status === 'running').length;
  const trend = ['11/30', '12/01', '12/02', '12/03', '12/04', '12/05', '今天'].map((day, index) => ({ day, total: [24, 31, 27, 41, 34, 48, 38 + completed][index] }));
  const metrics = [
    { title: '设备总数', value: devices.length, note: `${devices.filter((device) => deviceConnection(demo, device) === '在线').length} 台在线` },
    { title: '运行中任务', value: running, note: `${runs.filter((run) => run.status === 'pending').length} 条指令等待确认` },
    { title: '设备插件安装量', value: demo.reportedInstalled.length + 2, note: `${demo.catalog.filter((entry) => entry.published).length} 个已发布插件` },
    { title: '今日执行次数', value: 38 + completed, note: `成功率 ${((37 + completed) / (38 + completed) * 100).toFixed(1)}%` },
  ];
  return <>
    <Row gutter={[16, 16]}>{metrics.map((metric) => <Col xs={12} lg={6} key={metric.title}><Card><Statistic title={metric.title} value={metric.value} /><Typography.Text type="secondary">{metric.note}</Typography.Text></Card></Col>)}</Row>
    <Row gutter={[16, 16]}>
      <Col xs={24} xl={15}><ProCard title="任务执行趋势" subTitle="最近 7 天"><div role="img" aria-label={trend.map(({ day, total }) => `${day} ${total} 次`).join('，')}>
        <Column data={trend} xField="day" yField="total" height={215} theme={demo.dark ? 'classicDark' : 'classic'} axis={{ x: { title: false }, y: { title: false } }} tooltip={{ items: [{ field: 'total', name: '执行次数' }] }} />
      </div></ProCard></Col>
      <Col xs={24} xl={9}><ProCard title="最近动态" extra={<Button type="link" onClick={() => history.push('/logs')}>执行记录</Button>} style={{ height: '100%' }}>
        <Timeline items={[
          ...runs.slice(0, 2).map((run) => ({ content: `${run.task} · ${runLabels[run.status]} · ${run.time}` })),
          { color: 'orange', content: '10:21 · Pixel 6a 备用机离线' },
          { content: '10:12 · 日常巡检 1.4.2 已发布' },
          { color: 'green', content: '09:56 · Galaxy A54 应用巡检完成' },
        ].slice(0, 3)} />
      </ProCard></Col>
    </Row>
    <DeviceTable demo={demo} open={inspect} compact />
  </>;
}

function PluginTable({ demo, select }: { demo: Demo; select: (detail: Detail) => void }) {
  return <ProTable<CatalogEntry> rowKey={(entry) => entry.draft.id} search={false} options={false} pagination={false}
    scroll={{ x: 680 }} dataSource={demo.catalog}
    columns={[
      { title: '插件', dataIndex: ['draft', 'name'] },
      { title: '已发布版本', render: (_, entry) => entry.published?.version ?? '—' },
      { title: '发布状态', render: (_, entry) => <Tag color={!entry.published ? undefined : canPublish(entry) ? 'warning' : 'success'}>{!entry.published ? '草稿' : canPublish(entry) ? '有未发布变更' : '已发布'}</Tag> },
      { title: '设备版本', render: (_, entry) => demo.reportedInstalled.find(({ id }) => id === entry.draft.id)?.version ?? '未安装' },
      { title: '操作', valueType: 'option', render: (_, { draft, published }) => [
        <Button key="view" type="link" aria-label={`查看 ${draft.name}`} onClick={() => select({ kind: 'plugin', id: draft.id })}>{published ? '详情与安装' : '详情'}</Button>,
        <Button key="edit" type="link" aria-label={`编辑 ${draft.name}`} onClick={() => select({ kind: 'edit', id: draft.id })}>编辑</Button>,
        <Button key="publish" type="link" aria-label={`发布 ${draft.name}`} onClick={() => select({ kind: 'publish', id: draft.id })}>发布</Button>,
      ] },
    ]} />;
}

function PluginForm({ entry, done }: { entry?: CatalogEntry; done: (id: string) => void }) {
  const [error, setError] = useState('');
  return <ProForm<Plugin> initialValues={entry?.draft} submitter={{ resetButtonProps: false, searchConfig: { submitText: '保存草稿' } }} onFinish={async (values) => {
    const id = entry?.draft.id ?? values.id.trim();
    const failure = savePlugin({ ...values, id }, entry?.draft.id);
    setError(failure);
    if (!failure) done(id);
  }}>
    {error && <Form.Item><Alert showIcon type="error" title={error} /></Form.Item>}
    <ProFormText name="id" label="插件标识" readonly={!!entry} rules={[{ required: true, whitespace: true }]} />
    <ProFormText name="name" label="插件名称" rules={[{ required: true, whitespace: true }]} />
    <ProFormText name="version" label="版本" placeholder="1.0.0" rules={[{ required: true, whitespace: true }]} />
    <ProFormText name="task" label="任务名称" rules={[{ required: true, whitespace: true }]} />
    <ProFormTextArea name="description" label="简介" placeholder="" />
  </ProForm>;
}

function PublishForm({ entry, done }: { entry: CatalogEntry; done: () => void }) {
  const [file, setFile] = useState<File>();
  const [error, setError] = useState('');
  return <Form layout="vertical" onFinish={() => {
    const failure = publishPlugin(entry.draft.id, file);
    setError(failure);
    if (!failure) done();
  }}>
    <Descriptions size="small" column={1} items={[
      { label: '待发布版本', children: entry.draft.version },
      { label: '已发布版本', children: entry.published?.version ?? '—' },
    ]} />
    <Form.Item label="插件包（ZIP）" htmlFor="plugin-archive" required>
      <Input id="plugin-archive" type="file" accept=".zip" onChange={(event) => { setFile(event.currentTarget.files?.[0]); setError(''); }} />
    </Form.Item>
    {error && <Form.Item><Alert showIcon type="error" title={error} /></Form.Item>}
    <Button htmlType="submit" type="primary">发布插件</Button>
  </Form>;
}

function RunTable({ rows, open }: { rows: Run[]; open: (id: string) => void }) {
  return <ProTable<Run> rowKey="id" search={false} options={false} scroll={{ x: 680 }} pagination={{ pageSize: 8, hideOnSinglePage: true }}
    dataSource={rows} columns={[
      { title: '执行编号', dataIndex: 'id' }, { title: '任务', dataIndex: 'task' },
      { title: '来源', dataIndex: 'origin', filters: [{ text: '本地执行', value: '本地' }, { text: '远程执行', value: '远程' }], onFilter: (value, run) => run.origin === value },
      { title: '执行状态', render: (_, run) => <Tag color={runColors[run.status]}>{isActive(run) ? phaseLabels[run.phase] : runLabels[run.status]}</Tag> },
      { title: '进度', width: 130, render: (_, run) => <Progress size="small" percent={run.progress} status={run.status === 'stopped' || run.status === 'failed' ? 'exception' : undefined} /> },
      { title: '启动时间', dataIndex: 'time' },
      { title: '操作', valueType: 'option', render: (_, run) => <Button type="link" aria-label={`查看 ${run.id} 日志`} onClick={() => open(run.id)}>日志</Button> },
    ]} />;
}

function TaskConfigFields() {
  return <>
    <ProFormSelect name="target" label="目标应用" options={['示例应用', '测试便笺']} rules={[{ required: true }]} />
    <ProFormDigit name="count" label="执行次数" min={1} max={5} fieldProps={{ precision: 0 }} rules={[{ required: true, type: 'integer', min: 1, max: 5 }]} />
    <ProFormSwitch name="detailLog" label="记录详细日志" />
  </>;
}

function ManagedTaskForm({ demo, task, done }: { demo: Demo; task?: ManagedTask; done: () => void }) {
  const [error, setError] = useState('');
  return <ProForm<Omit<ManagedTask, 'id'>> initialValues={task ?? defaultConfiguration}
    submitter={{ resetButtonProps: false, searchConfig: { submitText: '保存任务' } }}
    onFinish={async (values) => {
      const failure = saveManagedTask(values, task?.id);
      setError(failure);
      if (!failure) done();
    }}>
    {error && <Form.Item><Alert showIcon type="error" title={error} /></Form.Item>}
    <ProFormText name="name" label="任务名称" rules={[{ required: true, whitespace: true }]} />
    <ProFormSelect name="pluginId" label="插件任务" rules={[{ required: true }]} options={demo.reportedInstalled.map((plugin) => ({ value: plugin.id, label: `${plugin.name} · ${plugin.task}` }))} />
    <TaskConfigFields />
  </ProForm>;
}

function ManagedTaskTable({ demo, edit, openRun }: { demo: Demo; edit: (task: ManagedTask) => void; openRun: (id: string) => void }) {
  const { message } = App.useApp();
  const active = new Set(webRuns(demo).filter(isActive).map((run) => run.taskId));
  return <ProTable<ManagedTask> headerTitle="主执行机任务" rowKey="id" search={false} options={false} pagination={false} scroll={{ x: 640 }} dataSource={demo.managedTasks} columns={[
    { title: '任务', dataIndex: 'name' },
    { title: '插件任务', render: (_, task) => demo.reportedInstalled.find((plugin) => plugin.id === task.pluginId)?.task ?? '插件未安装' },
    { title: '目标应用', dataIndex: 'target' },
    { title: '执行次数', dataIndex: 'count' },
    { title: '操作', valueType: 'option', render: (_, task) => [
      <Button key="run" type="link" aria-label={`运行 ${task.name}`} disabled={!canRemote(demo) || active.has(task.id)} onClick={() => {
        const id = startManagedTask(task.id);
        if (id) openRun(id);
        else void message.error('暂时无法启动此任务');
      }}>运行</Button>,
      <Button key="edit" type="link" aria-label={`编辑 ${task.name}`} onClick={() => edit(task)}>编辑</Button>,
      <Popconfirm key="delete" title={`删除「${task.name}」？`} description="既有执行记录会保留。" okText="删除" okButtonProps={{ danger: true }} onConfirm={() => {
        const failure = deleteManagedTask(task.id);
        if (failure) void message.error(failure);
      }}><Button danger type="link" aria-label={`删除 ${task.name}`} disabled={active.has(task.id)}>删除</Button></Popconfirm>,
    ] },
  ]} />;
}

function TaskForm({ demo, plugin, started }: { demo: Demo; plugin: Plugin; started: (id: string) => void }) {
  const allowed = canRemote(demo) && demo.reportedInstalled.some(({ id }) => id === plugin.id);
  return <ProForm<TaskConfig> key={plugin.id} initialValues={demo.configurations[plugin.id] ?? defaultConfiguration} onFinish={async (values) => { saveConfiguration(plugin.id, values); }}
    submitter={{ searchConfig: { submitText: '保存配置' }, render: ({ form }, buttons) => [buttons[1],
      <Button key="run" disabled={!allowed} onClick={async () => {
        const values = await form?.validateFields().catch(() => undefined) as TaskConfig | undefined;
        const id = values && startRun(plugin, values, false);
        if (id) started(id);
      }}>运行</Button>,
    ] }}>
    {!allowed && <Form.Item><ConnectionIssue demo={demo} /></Form.Item>}
    <TaskConfigFields />
  </ProForm>;
}

function RunDetails({ demo, run }: { demo: Demo; run: Run }) {
  const phases: RunPhase[] = run.origin === '远程' ? ['queued', 'preparing', 'checking', 'reporting', 'finished'] : ['preparing', 'checking', 'reporting', 'finished'];
  return <Flex vertical gap="middle">
    <ConnectionIssue demo={demo} />
    <Descriptions size="small" column={2} items={[{ label: '插件', children: `${run.plugin} ${run.version}` }, { label: '来源', children: run.origin }, { label: '最近更新', children: run.updated }, { label: '状态', children: <span role="status"><Tag color={runColors[run.status]}>{isActive(run) ? phaseLabels[run.phase] : runLabels[run.status]}</Tag></span> }]} />
    <Steps size="small" orientation="vertical" current={phases.indexOf(run.phase)} status={run.status === 'failed' || run.status === 'stopped' ? 'error' : run.status === 'done' ? 'finish' : 'process'} items={phases.map((phase) => ({ title: phaseLabels[phase] }))} />
    <Progress percent={run.progress} status={run.status === 'failed' || run.status === 'stopped' ? 'exception' : undefined} />
    {isActive(run) && canRemote(demo) && <div><Button danger onClick={() => stopRun(run)}>停止任务</Button></div>}
    <Typography.Title level={5}>运行日志</Typography.Title>
    <div role="log"><Timeline items={run.logs.map(({ content, time }) => ({ content: <Space><Typography.Text type="secondary">{time}</Typography.Text>{content}</Space> }))} /></div>
  </Flex>;
}

export function Web({ page, demo }: { page: WebPage; demo: Demo }) {
  const [detail, setDetail] = useState<Detail>();
  const runs = webRuns(demo);
  const run = detail?.kind === 'run' ? runs.find((entry) => entry.id === detail.id) : undefined;
  const entry = detail && 'id' in detail ? demo.catalog.find(({ draft }) => draft.id === detail.id) : undefined;
  const openRun = (id: string) => setDetail({ kind: 'run', id });
  function drawer() {
    if (!detail) return null;
    if (detail.kind === 'device') {
      const { device } = detail;
      const primary = device.id === 'pixel';
      return <Flex vertical gap="middle"><ProDescriptions<Device> column={1} dataSource={device} columns={[
        { title: '系统', dataIndex: 'os' }, { title: '连接', render: () => <ConnectionBadge demo={demo} device={device} /> },
        { title: '管理模式', render: () => primary ? localMode(demo) : device.mode },
        { title: '最近同步', render: () => primary ? demo.lastSync : device.sync },
        { title: '已安装插件', render: () => primary ? demo.reportedInstalled.map((plugin) => `${plugin.name} ${plugin.version}`).join('、') : `${device.count} 个` },
      ]} />{primary && <><ConnectionIssue demo={demo} /><Button type="primary" disabled={!canRemote(demo)} onClick={() => history.push('/tasks')}>配置并启动任务</Button></>}</Flex>;
    }
    if (detail.kind === 'run') return run ? <RunDetails demo={demo} run={run} /> : <Empty description="暂无可用执行记录" />;
    if (detail.kind === 'managedTask') return <ManagedTaskForm key={detail.task?.id ?? 'new-task'} demo={demo} task={detail.task} done={() => setDetail(undefined)} />;
    if (detail.kind === 'config') return <TaskForm demo={demo} plugin={detail.plugin} started={openRun} />;
    if (detail.kind === 'edit') return <PluginForm key={detail.id ?? 'new'} entry={entry} done={(id) => setDetail({ kind: 'plugin', id })} />;
    if (!entry) return <Empty description="插件不存在" />;
    const { draft, published } = entry;
    if (detail.kind === 'publish') return <PublishForm key={draft.id} entry={entry} done={() => setDetail({ kind: 'plugin', id: draft.id })} />;
    const installed = demo.reportedInstalled.find(({ id }) => id === draft.id);
    const canInstall = !!published && installed?.version !== published.version;
    return <Flex vertical gap="middle"><ProDescriptions<Plugin> dataSource={draft} column={1} columns={[
      { title: '插件标识', dataIndex: 'id' }, { title: '简介', dataIndex: 'description' }, { title: '任务', dataIndex: 'task' },
      { title: '草稿版本', dataIndex: 'version' }, { title: '已发布版本', render: () => published?.version ?? '—' },
      { title: '已发布插件包', render: () => published?.archive ?? '—' }, { title: '设备版本', render: () => installed?.version ?? '未安装' },
    ]} />
      {canInstall && <ConnectionIssue demo={demo} />}
      <Space wrap>
        <Button onClick={() => setDetail({ kind: 'edit', id: draft.id })}>编辑草稿</Button>
        {canPublish(entry) && <Button onClick={() => setDetail({ kind: 'publish', id: draft.id })}>发布</Button>}
        {canInstall && <Button type="primary" disabled={!canRemote(demo)} onClick={() => installPlugin(draft.id, false)}>{installed ? '更新主执行机插件' : '安装到主执行机'}</Button>}
        {installed && <Button onClick={() => setDetail({ kind: 'config', plugin: installed })}>配置任务</Button>}
      </Space>
    </Flex>;
  }
  const drawerTitle = detail?.kind === 'device' ? detail.device.name : detail?.kind === 'plugin' ? entry?.draft.name
    : detail?.kind === 'edit' ? detail.id ? '编辑插件' : '新增插件' : detail?.kind === 'publish' ? '发布插件'
    : detail?.kind === 'managedTask' ? detail.task ? '编辑任务' : '新增任务'
    : detail?.kind === 'config' ? `配置任务 · ${detail.plugin.task}` : run ? `${run.id} · ${run.task}` : '执行详情';
  const extra = page === 'overview' ? <Button key="start" type="primary" onClick={() => history.push('/tasks')}>启动任务</Button>
    : page === 'plugins' ? <Button key="create" type="primary" onClick={() => setDetail({ kind: 'edit' })}>新增插件</Button>
    : page === 'tasks' ? <Button key="create-task" type="primary" onClick={() => setDetail({ kind: 'managedTask' })}>新增任务</Button> : undefined;
  return <PageContainer title={titles[page]} breadcrumbRender={false} extra={extra ? [extra] : undefined}>
    <Flex vertical gap="middle">
      {page === 'overview' && <Overview demo={demo} inspect={(device) => setDetail({ kind: 'device', device })} />}
      {page === 'devices' && <DeviceTable demo={demo} open={(device) => setDetail({ kind: 'device', device })} />}
      {page === 'plugins' && <PluginTable demo={demo} select={setDetail} />}
      {page === 'tasks' && <>
        <ConnectionIssue demo={demo} />
        <ManagedTaskTable demo={demo} edit={(task) => setDetail({ kind: 'managedTask', task })} openRun={openRun} />
        {runs.length > 0 && <RunTable rows={runs} open={openRun} />}
      </>}
      {page === 'logs' && <><ConnectionIssue demo={demo} /><RunTable rows={runs} open={openRun} /></>}
    </Flex>
    <Drawer open={!!detail} title={drawerTitle} size={520} destroyOnHidden onClose={() => setDetail(undefined)}>{drawer()}</Drawer>
  </PageContainer>;
}
