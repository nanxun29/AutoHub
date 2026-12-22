import { theme, Tabs, Collapse, Alert, Button, Flex, Input, Modal, Popconfirm, Progress, Select, Space, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { api, json } from '../api';

type Note = { id: string; revision: number; source: string; content: string; updatedAt: string; expiresAt?:string; expired?:boolean };
import { applies, type Text, type Compact, type Summary } from './chatSummary';
export type Usage = { TrimmedMessages?:number; SavedTokens?:number; ReportedInput?:number; Tokens: number; Window: number; ContextVersion?:number; DraftRevision?:number; Estimated: boolean; Breakdown?: Record<string,number>; MemoryReferences?: {id:string;revision:number;source:string;updatedAt:string}[] };
const signature = (list: Text[]) => JSON.stringify(list.map(m => [m.id,m.role,m.content]));
export default function AgentContext({plugin, configId, rows, usage, nextModel, nextWindow, retries, close, busy, compact, update, focus, initialTab}: {
  plugin: string; configId?: string; rows: Text[]; usage?: Usage; nextModel?: string; nextWindow?: number; retries?: number; close: () => void;
  busy: boolean; compact?: Compact; update: (c?: Compact) => void; focus: string; initialTab: 'context'|'compact';
}) {
  const { token } = theme.useToken();
  const capacity = (!busy && nextWindow) || usage?.Window;

  const base = '/plugins/' + encodeURIComponent(plugin) + '/memories';
  const [notes,setNotes] = useState<Note[]>([]);
  const [note,setNote] = useState<Note>();
  const [content,setContent] = useState('');
  const [expiry,setExpiry]=useState('keep');
  const [suggested,setSuggested] = useState(false);
  const [hint,setHint] = useState(focus);
  const [preview,setPreview] = useState<Compact>();
  const [working,setWorking] = useState(false);
  const [error,setError] = useState('');
  const current = useRef(rows);
  current.current = rows;
  const controller = useRef<AbortController | null>(null);
  useEffect(() => {
    const abort = new AbortController();
    controller.current = abort;
    if (plugin) api<Note[]>(base,{signal:abort.signal}).then(setNotes).catch(e=>{if(!abort.signal.aborted)setError(e.message);});
    return () => abort.abort();
  },[base,plugin]);
  const perform = async (fn:()=>Promise<void>) => {
    setWorking(true);setError('');
    try { await fn(); } catch(e) {setError((e as Error).message);} finally {setWorking(false);}
  };
  const reset = () => {setNote(undefined);setContent('');setSuggested(false);setExpiry('keep');};
  const save = (remove?:Note) => perform(async()=>{
    const target = remove ?? note;
    await api(base + (target ? '/' + target.id : ''),json(remove?'DELETE':target?'PUT':'POST',
      {revision:target?.revision,content,source:suggested?'AI 建议':'手动添加',
       ...(remove ? {} : expiry==='never' ? {clearExpiry:true} : expiry==='keep' ? {} : {expiresAt:new Date(Date.now()+Number(expiry)*86400000).toISOString()})}));
    reset();
    setNotes(await api<Note[]>(base));
  });
  const summarize = (memory:boolean) => perform(async()=>{
    const prefix = memory ? rows.slice(-20) : rows.slice(0,-4);
    if (!prefix.length) throw new Error('至少需要 5 条消息，最近 4 条会保留原文。');
    const signal = controller.current?.signal;
    const response = await api<Summary>('/ai/summarize',{...json('POST',{
      mode:memory?'memory':'compact', focus:hint, configId,
      messages:prefix.map(({role,content})=>({role,content})),
    }),signal});
    if (signal?.aborted) return;
    if (signature(current.current)!==signature(rows)) throw new Error('对话已变化，请重新生成。');
    if (memory) { setContent(response.summary); setSuggested(true); }
    else setPreview({...response,plugin,prefix:prefix.map(({id,role,content})=>({id,role,content}))});
  });
  return <Modal open title="上下文与项目记忆" onCancel={close} footer={null} width={640} centered styles={{body:{maxHeight:'72dvh',overflowY:'auto',overflowWrap:'anywhere'}}}>
    {error && <Alert type="error" title={error} />}
    <Tabs defaultActiveKey={initialTab} items={[
      {key:'context',label:'上下文用量',children:(
        <Flex vertical gap={16}>
          {nextWindow && <Typography.Text type="secondary">
            {busy ? '下轮' : '当前'}模型 · {nextModel} · {nextWindow.toLocaleString()} tokens
          </Typography.Text>}
          {usage?.Window && capacity ? <>
            <Flex align="center" gap={16} wrap>
              <Progress type="circle" size={80} strokeColor={usage.Tokens/capacity >= 0.85 ? token.colorWarning : token.colorPrimary} percent={Math.min(100, Math.round(100*usage.Tokens/capacity))}/>
              <Flex vertical gap={4}>
                <Typography.Text strong>{!busy && '上次'}{usage.Estimated?'预计已用':'已用'} {usage.Tokens.toLocaleString()} / {capacity.toLocaleString()} tokens</Typography.Text>
                <Typography.Text type="secondary">{!busy && '按上次用量估算'}{usage.Tokens > capacity ? '超出' : '剩余'} {Math.abs(capacity-usage.Tokens).toLocaleString()} tokens</Typography.Text>
              </Flex>
            </Flex>
            {Object.entries(usage.Breakdown ?? {}).map(([key,n]) =>
              <Flex key={key} justify="space-between"><span>{key}</span><span>约 {n.toLocaleString()} tokens</span></Flex>)}
            {!!usage.TrimmedMessages && <Typography.Text type="secondary">已裁剪 {usage.TrimmedMessages} 条，约节省 {(usage.SavedTokens??0).toLocaleString()} tokens</Typography.Text>}
            {!!usage.ReportedInput && <Typography.Text type="secondary">累计输入 {usage.ReportedInput.toLocaleString()} tokens</Typography.Text>}
            {!!retries && <Typography.Text type="secondary">重试 {retries} 次</Typography.Text>}
            <Typography.Text type="secondary">分类用量为估算值。达到预算的 75% 时裁剪，85% 时尝试压缩。</Typography.Text>
          </> : <Typography.Text type="secondary">首次模型请求后显示用量。</Typography.Text>}
        </Flex>
      )},
      {key:'compact',label:'压缩对话',children:(
    <Flex vertical gap={12}>
      {applies(compact,plugin,rows) && <Alert type="success" title={'早期对话约 ' + compact.before + ' → ' + compact.after + ' tokens'}
        description={<Collapse ghost size="small" items={[{key:'summary',label:'查看摘要',children:compact.summary}]} />}
        action={<Button disabled={busy || working} onClick={()=>{update();setPreview(undefined);}}>恢复原文</Button>} />}
      <Input value={hint} onChange={e=>setHint(e.target.value)} placeholder="压缩时重点保留的内容（可选）" />
      {preview && <Alert type="info" title={'摘要预览 · 约 '+preview.before+' → '+preview.after+' tokens'}
        description={<div style={{whiteSpace:'pre-wrap',overflowWrap:'anywhere'}}>{preview.summary}</div>}
        action={<Flex vertical gap={6}>
          <Button type="primary" disabled={working || busy || !applies(preview,plugin,rows)} onClick={()=>{update(preview);setPreview(undefined);}}>应用摘要</Button>
          <Button onClick={()=>setPreview(undefined)}>放弃</Button>
        </Flex>} />}
      <Button disabled={busy || working || rows.length<5} onClick={()=>void summarize(false)}>压缩早期对话，保留最近 4 条</Button>
      <Typography.Text type="secondary">摘要从下一轮生效，原文保留。</Typography.Text>
    </Flex>
      )},
      {key:'memory',label:'项目记忆',children:(
    <Flex vertical gap={12}>
      {!plugin ? '保存插件后可使用项目记忆。' : <>
        <Typography.Text type="secondary">仅当前插件可见，最多加载最近更新的 20 条有效记忆。</Typography.Text>
        {usage?.MemoryReferences?.length ? <Typography.Text type="secondary">本轮引用 {usage.MemoryReferences.length} 条记忆。列表标出送入模型的版本。</Typography.Text> : null}
        {notes.map(n=><div key={n.id} style={{overflowWrap:'anywhere'}}>
          {n.content}
          {usage?.MemoryReferences?.filter(ref=>ref.id===n.id).map(ref=><div key={ref.id}>
            <Typography.Text type="secondary">本轮引用版本 {ref.revision}{ref.revision!==n.revision?' · 当前版本 '+n.revision:''}</Typography.Text>
          </div>)}
          <Flex wrap align="center" gap={8}>
            <Typography.Text type="secondary">{n.source} · 更新于 {new Date(n.updatedAt).toLocaleString()}{n.expired ? ' · 已到期' : n.expiresAt ? ' · 到期于 '+new Date(n.expiresAt).toLocaleString() : ''}</Typography.Text>
            <Button type="link" disabled={working} onClick={()=>{setNote(n);setContent(n.content);setSuggested(false);setExpiry('keep');}}>编辑</Button>
            <Popconfirm title="删除这条项目记忆？" onConfirm={()=>save(n)}><Button type="link" danger disabled={working}>删除</Button></Popconfirm>
          </Flex>
        </div>)}
        {usage?.MemoryReferences?.filter(ref=>!notes.some(note=>note.id===ref.id)).map(ref=><Typography.Text key={ref.id} type="secondary">
          本轮引用的记忆已从列表移除 · 版本 {ref.revision} · {ref.id}
        </Typography.Text>)}
        <Input.TextArea value={content} maxLength={800} disabled={working} onChange={e=>setContent(e.target.value)} placeholder="输入项目规则，请勿包含凭据" />
        <Select aria-label="项目记忆有效期" value={expiry} disabled={working} onChange={setExpiry}
          options={[
            {value:'keep',label:note?'保留当前有效期':'长期有效'},
            ...(note?[{value:'never',label:'改为长期有效'}]:[]),
            {value:'7',label:'7 天后到期'},
            {value:'30',label:'30 天后到期'},
            {value:'90',label:'90 天后到期'},
          ]}/>
        <Space wrap>
          <Button type="primary" disabled={!content.trim() || working} onClick={()=>void save()}>{suggested?'确认保存建议':note?'保存修改':'添加记忆'}</Button>
          {note || content ? <Button onClick={reset} disabled={working}>取消</Button> :
            <Button disabled={busy||working||!rows.length} onClick={()=>void summarize(true)}>从最近对话生成建议</Button>}
        </Space>
      </>}
    </Flex>
      )},
    ]} />
  </Modal>;
}
