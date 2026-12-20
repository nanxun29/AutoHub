import { Alert, Button, Flex, Input, Modal, Popconfirm, Progress, Space, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { api, json } from '../api';

type Note = { id: string; revision: number; source: string; content: string; updatedAt: string };
import { applies, type Text, type Compact, type Summary } from './chatSummary';
export type Usage = { Tokens: number; Window: number; Estimated: boolean; Breakdown?: Record<string,number> };
const signature = (list: Text[]) => JSON.stringify(list.map(m => [m.id,m.role,m.content]));
export default function AgentContext({plugin, configId, rows, usage, close, busy, compact, update, focus}: {
  plugin: string; configId?: string; rows: Text[]; usage?: Usage; close: () => void;
  busy: boolean; compact?: Compact; update: (c?: Compact) => void; focus: string;
}) {
  const base = '/plugins/' + encodeURIComponent(plugin) + '/memories';
  const [notes,setNotes] = useState<Note[]>([]);
  const [note,setNote] = useState<Note>();
  const [content,setContent] = useState('');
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
  const reset = () => {setNote(undefined);setContent('');setSuggested(false);};
  const save = (remove?:Note) => perform(async()=>{
    const target = remove ?? note;
    await api(base + (target ? '/' + target.id : ''),json(remove?'DELETE':target?'PUT':'POST',
      {revision:target?.revision,content,source:suggested?'AI 建议':'手动添加'}));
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
  return <Modal open title="上下文与项目记忆" onCancel={close} footer={null} width={560}>
    <Flex vertical gap={12}>
      {usage?.Window ? <>
        <Typography.Text>{usage.Estimated?'预计输入':'上次模型输入'} {usage.Tokens.toLocaleString()} / {usage.Window.toLocaleString()} tokens</Typography.Text>
        <Progress showInfo={false} percent={Math.min(100,100*usage.Tokens/usage.Window)} />
        {Object.entries(usage.Breakdown ?? {}).map(([key,n]) =>
          <Flex key={key} justify="space-between"><span>{key}</span><span>约 {n.toLocaleString()}</span></Flex>)}
        <Typography.Text type="secondary">分类按内容长度估算，与模型计费可能不同。输入预算达到 75% 时裁剪，85% 时尝试压缩。</Typography.Text>
      </> : <Typography.Text type="secondary">首次模型请求后会显示用量。</Typography.Text>}
      <details><summary>查看对话内容（{rows.length} 条）</summary>
        <div style={{maxHeight:200,overflow:'auto',overflowWrap:'anywhere'}}>{rows.map(m=><p key={m.id}>{m.role==='user'?'你':'助手'} · {m.content.slice(0,320)}</p>)}</div>
      </details>
      {applies(compact,plugin,rows) && <Alert type="success" title={'早期对话约 ' + compact.before + ' → ' + compact.after + ' tokens'}
        description={<details><summary>查看摘要</summary>{compact.summary}</details>}
        action={<Button disabled={busy || working} onClick={()=>{update();setPreview(undefined);}}>恢复原文</Button>} />}
      <Input value={hint} onChange={e=>setHint(e.target.value)} placeholder="压缩时重点保留的内容（可选）" />
      {preview && <Alert type="info" title={'摘要预览 · 约 '+preview.before+' → '+preview.after+' tokens'}
        description={<div style={{whiteSpace:'pre-wrap',overflowWrap:'anywhere'}}>{preview.summary}</div>}
        action={<Flex vertical gap={6}>
          <Button type="primary" disabled={working || busy || !applies(preview,plugin,rows)} onClick={()=>{update(preview);setPreview(undefined);}}>应用摘要</Button>
          <Button onClick={()=>setPreview(undefined)}>放弃</Button>
        </Flex>} />}
      <Button disabled={busy || working || rows.length<5} onClick={()=>void summarize(false)}>压缩早期对话，保留最近 4 条</Button>
      <Typography.Text type="secondary">应用后从下一轮生效，原文仍保留。已保存插件会同步摘要，压缩范围超出历史保留窗口时失效。</Typography.Text>
      {error && <Alert type="error" title={error} />}
      <Typography.Text strong>项目记忆</Typography.Text>
      {!plugin ? '保存插件后可使用项目记忆。' : <>
        <Typography.Text type="secondary">仅当前插件可见。优先加载最近更新的 20 条，受模型上下文预算限制。</Typography.Text>
        {notes.map(n=><div key={n.id} style={{overflowWrap:'anywhere'}}>
          {n.content}
          <Flex wrap align="center" gap={8}>
            <Typography.Text type="secondary">{n.source} · {new Date(n.updatedAt).toLocaleString()}</Typography.Text>
            <Button type="link" disabled={working} onClick={()=>{setNote(n);setContent(n.content);setSuggested(false);}}>编辑</Button>
            <Popconfirm title="删除这条项目记忆？" onConfirm={()=>save(n)}><Button type="link" danger disabled={working}>删除</Button></Popconfirm>
          </Flex>
        </div>)}
        <Input.TextArea value={content} maxLength={800} disabled={working} onChange={e=>setContent(e.target.value)} placeholder="输入项目规则，请勿包含凭据" />
        <Space wrap>
          <Button type="primary" disabled={!content.trim() || working} onClick={()=>void save()}>{suggested?'确认保存建议':note?'保存修改':'添加记忆'}</Button>
          {note || content ? <Button onClick={reset} disabled={working}>取消</Button> :
            <Button disabled={busy||working||!rows.length} onClick={()=>void summarize(true)}>从最近对话生成建议</Button>}
        </Space>
      </>}
    </Flex>
  </Modal>;
}
