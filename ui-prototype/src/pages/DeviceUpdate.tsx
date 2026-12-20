import { Alert, Button, Card, Flex, Form, Input, Typography } from 'antd';
import React, { useEffect, useState } from 'react';
import { api, json, online, type Device } from '../api';

const states = {
  idle: '',
  queued: '命令已发送，等待设备下载并检查安装包',
  accepted: '设备已接收，等待客户端重连',
  failed: '设备报告升级失败',
  unconfirmed: '升级状态待核实，请检查设备上的安装结果和网络连接',
  reconnected: '设备已重连，请核对当前版本与目标版本',
};
type Update = { version: string; state: keyof typeof states; detail?: string };

export default function DeviceUpdate({ device }: { device: Device }) {
  const path = '/devices/' + encodeURIComponent(device.id) + '/self-update';
  const [result, setResult] = useState<Update>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [revision, refresh] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    async function load() {
      try {
        const status = await api<Update>(path, { signal: controller.signal });
        if (controller.signal.aborted) return;
        setResult(status);
        setError('');
        if (status.state === 'queued' || status.state === 'accepted') timer = window.setTimeout(load, 3000);
      } catch (e) { if (!controller.signal.aborted) setError((e as Error).message); }
    }
    void load();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [path, revision]);
  async function submit({url}: {url:string}) {
    setBusy(true);
    try {
      await api(path, json('POST', {url}));
      setResult(undefined);
      refresh(value => value + 1);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }
  return <Card size="small" title="升级 Android 客户端" extra={<Button size="small" onClick={() => refresh(value => value + 1)}>刷新状态</Button>}>
    <Flex vertical gap={12}>
      <Typography.Text>最近上报版本　{result?.version || '设备未上报'}</Typography.Text>
      {error && <Alert type="error" title={error} />}
      {result && result.state !== 'idle' && <Alert showIcon type={result.state === 'failed' ? 'error' : result.state === 'unconfirmed' ? 'warning' : 'info'}
        title={states[result.state]} description={result.detail || undefined} />}
      <Form layout="vertical" onFinish={submit}>
        <Form.Item name="url" label="APK 下载直链" rules={[{required:true, pattern:/^https?:\/\//i, message:'请输入 HTTP 或 HTTPS 下载地址'}]}>
          <Input placeholder="https://example.com/autohub.apk" />
        </Form.Item>
        <Button htmlType="submit" loading={busy} disabled={!online(device) || !result || result.state==='queued' || result.state==='accepted'}>使用 Root 静默升级</Button>
      </Form>
    </Flex>
  </Card>;
}
