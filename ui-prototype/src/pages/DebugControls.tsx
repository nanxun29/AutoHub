import { App, Button, Card, Flex, AutoComplete, Space, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, json } from '../api';

type DebugState = { status?: string; run: string; token: string; stage: string; paused: boolean };

export default function DebugControls({ targets=[], id, onEnd, onStage }: { targets?:{label:string;value:string}[]; id: string; onEnd?: (status: string) => void; onStage?: (stage: string) => void }) {
  const { message } = App.useApp();
  const [state, setState] = useState<DebugState>();
  const [sent, setSent] = useState('');
  const [target, setTarget] = useState('');
  const path = '/runs/' + id + '/debug';
  useEffect(() => {
    let closed = false;
    let timer: number;
    async function poll() {
      const next = await api<DebugState>(path).catch(() => undefined);
      if (closed) return;
      if (next?.status && ['failed', 'done', 'stopped'].includes(next.status)) {
        setState(undefined);
        onEnd?.(next.status);
        return;
      }
      if (next?.stage) onStage?.(next.stage);
      setState(next?.run === id ? next : undefined);
      timer = window.setTimeout(poll, 700);
    }
    void poll();
    return () => { closed = true; window.clearTimeout(timer); };
  }, [id, path, onEnd, onStage]);
  if (!state) return null;
  const busy = sent === state.token;
  async function issue(action: string) {
    if (!state || busy) return;
    const token = state.token;
    setSent(token);
    try {
      await api(path, json('POST', { action, token, target: target.trim() }));
      window.setTimeout(() => setSent(old => old === token ? '' : old), 4500);
    } catch (e) {
      setSent('');
      void message.error(e instanceof Error ? e.message : '调试请求失败');
    }
  }
  return <Card size="small" title="节点调试" extra={<Tag color={state.paused ? 'gold' : 'processing'}>{state.paused ? '已暂停' : '运行中'}</Tag>}>
    <Flex vertical gap={10}>
      <Typography.Text copyable>{state.stage}</Typography.Text>
      <Space wrap>
        <Button type="primary" disabled={busy || !state.paused} onClick={() => void issue('step')}>单步</Button>
        <Button disabled={busy} onClick={() => void issue(state.paused ? 'resume' : 'pause')}>{state.stage.startsWith('重试识别') ? '重试' : state.paused ? '继续' : '暂停'}</Button>
        {state.stage.includes(' · 批量 ') && <Button disabled={busy || !state.paused} onClick={() => void issue('remaining')}>执行剩余目标</Button>}
      </Space>
      <Space.Compact><AutoComplete style={{flex:1,minWidth:110}} placeholder="节点名称或 ID" options={targets} filterOption={(query,opt)=>String(opt?.label).toLowerCase().includes(query.toLowerCase())} value={target} onChange={setTarget} />
        <Button disabled={busy || !state.paused || !target.trim()} onClick={() => void issue('until')}>运行到此处</Button>
      </Space.Compact>
    </Flex>
  </Card>;
}
