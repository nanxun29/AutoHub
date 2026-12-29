import { App, Button, Flex, Image, Input, Modal, Popconfirm, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, json, type RunEvent } from '../api';

type Job = {
  scope?: string; session?: string; title?: string; recovered?: boolean; started?: number;
  id: string; label: string; stage?: string; status: string; summary?: string;
  ended?: number; paused?: boolean; debug?: boolean; frameAt?: number; verification?: string;
};
type Details = { job: Job; output: string; events?: RunEvent[]; frames?: { at: number; stage: string }[] };
const labels: Record<string, string> = {
  interrupted: '已中断', committing: '提交中', unconfirmed: '设备状态待核实', preparing: '等待提交', running: '运行中', completed: '已完成', stopping: '正在停止', canceled: '已取消', timeout: '超时', failed: '失败',
};
const pending = (j: Job) => !j.ended || j.status === 'preparing';
export const jobLabel = (j: Job) => [j.label, j.paused && !j.ended ? '已暂停' : j.status === 'running' && j.stage || labels[j.status]].filter(Boolean).join(' · ');

export function useAgentJobs(base: string, open: boolean) {
  const { message } = App.useApp();
  const [rows, setRows] = useState<Job[]>([]);
  const [selected, choose] = useState('');
  const [origin, setOrigin] = useState('');
  const [historyOpen, setHistoryOpen] = useState(false);
  const [all, setAll] = useState<Job[]>([]);
  const [filter, setFilter] = useState('');
  const select = (id: string, source = base) => {
    setHistoryOpen(false);
    setOrigin(source);
    choose(id);
  };
  const [detail, setDetail] = useState<Details>();
  const [version, bump] = useState(0);
  const refresh = () => bump(n => n + 1);
  useEffect(() => { setRows([]); select(''); setDetail(undefined); }, [base, open]);
  useEffect(() => {
    if (!base || !open) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    let busy = false, retries = 0;
    const read = async () => {
      try {
        const jobs = await api<Job[]>(base + '/jobs');
        if (disposed || !Array.isArray(jobs)) return;
        setRows(jobs);
        busy = jobs.some(pending);
        if (busy) timer = setTimeout(read, 1800);
      } catch {
        if (!disposed && (busy || retries++ < 2)) timer = setTimeout(read, 6000);
      }
    };
    void read();
    return () => { disposed = true; clearTimeout(timer); };
  }, [base, version, open]);
  useEffect(() => {
    if (!historyOpen || !open) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const read = async () => {
      try {
        const data = await api<Job[]>('/ai-jobs');
        if (disposed) return;
        setAll(data);
        if (data.some(pending)) timer = setTimeout(read, 2500);
      } catch (err) {
        if (!disposed) message.error((err as Error).message);
      }
    };
    void read();
    return () => { disposed = true; clearTimeout(timer); };
  }, [historyOpen, open, version]);
  const path = origin + '/jobs/' + encodeURIComponent(selected);
  useEffect(() => {
    setDetail(undefined);
    if (!open || !selected) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const read = async () => {
      try {
        const data = await api<Details>(path);
        if (disposed) return;
        setDetail(data);
        if (pending(data.job)) timer = setTimeout(read, 1500);
      } catch (err) {
        if (!disposed) { select(''); message.error((err as Error).message); }
      }
    };
    void read();
    return () => { disposed = true; clearTimeout(timer); };
  }, [path, open]);
  const control = async (op: string, id = selected) => {
    try { await api((id === 'all' ? base : origin) + '/jobs/' + encodeURIComponent(id), json('POST', { op })); refresh(); }
    catch (err) { message.error((err as Error).message); }
  };
  const active = rows.filter(pending);
  const j = detail?.job;
  const frame = '/api/v1' + path + '/frame';
  const panel = <Modal title={j?.label || '后台任务'} open={!!selected && open}
    onCancel={() => select('')} footer={null} width={540} styles={{body:{maxHeight:'66vh',overflow:'auto'}}}>
    {j && <Flex vertical gap={12}>
      <Flex gap={8} align="center" wrap>
        <Typography.Text style={{flex:1}}>{j.paused && !j.ended ? '已暂停' : labels[j.status]} {j.stage}</Typography.Text>
        {j.status === 'running' && j.debug && <Button size="small" onClick={() => void control(j.paused ? 'resume' : 'pause')}>{j.paused ? '继续' : '暂停'}</Button>}
        {(j.status === 'running' || j.status === 'preparing') && <Button size="small" danger onClick={() => void control('cancel')}>停止任务</Button>}
      </Flex>
      {j.recovered && <Typography.Text type="secondary">已从服务端记录恢复</Typography.Text>}
      {j.verification && <Typography.Text>{j.verification}</Typography.Text>}
      {j.frameAt && <Flex vertical align="center">
        <Image height={190} style={{maxWidth:'100%',objectFit:'contain'}} src={frame + '?v=' + j.frameAt} alt="最近采样画面" />
        <Typography.Text type="secondary">{new Date(j.frameAt).toLocaleTimeString()}</Typography.Text>
      </Flex>}
      <Flex gap={6} wrap>{detail.frames?.map(f => <Image key={f.at} width={64} height={48} style={{objectFit:'contain'}}
        src={frame + '?at=' + f.at} alt={f.stage} title={f.stage || new Date(f.at).toLocaleTimeString()} />)}</Flex>
      {!!detail.events?.length && <div style={{maxHeight:180,overflow:'auto',overflowWrap:'anywhere'}}>
        {detail.events.slice().reverse().map(e => <div key={e.sequence}><Typography.Text type="secondary">{new Date(e.createdAt).toLocaleTimeString()} </Typography.Text>{e.message}</div>)}
      </div>}
      <div style={{whiteSpace:'pre-wrap',overflowWrap:'anywhere'}}>{detail.output || j.summary}</div>
    </Flex>}
  </Modal>;
  const sourceOf = (row: Job) => row.scope && row.session
    ? `/plugins/${encodeURIComponent(row.scope)}/ai-sessions/${encodeURIComponent(row.session)}` : base;
  const matches = all.filter(row => [row.label, row.scope, row.session, row.title, row.stage].join(' ').toLowerCase().includes(filter.trim().toLowerCase()));
  const history = <Flex vertical gap={6} style={{width:'min(336px,75vw)'}}>
    <Input.Search size="small" placeholder="搜索任务、插件或会话" allowClear value={filter} onChange={e => setFilter(e.target.value)} />
    <Flex vertical style={{maxHeight:'min(360px,50vh)',overflow:'auto'}}>
      {!matches.length && <Typography.Text type="secondary">{filter ? '没有匹配的任务' : '暂无后台任务'}</Typography.Text>}
      {matches.map(row => <Button type="text" key={row.id} style={{height:'auto',padding:'6px 4px'}} onClick={() => select(row.id,sourceOf(row))}>
        <Flex vertical style={{width:'100%',textAlign:'left'}} gap={2}>
          <Flex align="center" gap={6}>
            <Typography.Text ellipsis style={{flex:1}}>{row.label}</Typography.Text>
            <Typography.Text type={pending(row) ? 'success' : 'secondary'}>{row.paused && !row.ended ? '已暂停' : labels[row.status]}</Typography.Text>
          </Flex>
          <Typography.Text type="secondary" ellipsis style={{fontSize:12}}>
            {sourceOf(row) === base ? '当前会话' : [row.scope === '_global' ? '全局' : row.scope, row.title || row.session].join(' · ')}
            {row.started ? ' · ' + new Date(row.started).toLocaleTimeString() : ''}
          </Typography.Text>
        </Flex>
      </Button>)}
    </Flex>
    {!!active.length && <Popconfirm title="停止生成和本会话全部后台任务？" onConfirm={() => control('cancel','all')}>
      <Button type="text" danger>停止当前会话全部任务</Button>
    </Popconfirm>}
  </Flex>;
  return { active, panel, history, refresh, select, historyOpen, setHistoryOpen };
}
