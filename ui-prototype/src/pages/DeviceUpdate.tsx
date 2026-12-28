import { UploadOutlined } from '@ant-design/icons';
import { Badge, Button, Flex, Form, Input, Progress, Segmented, Typography, Upload } from 'antd';
import type { UploadFile } from 'antd';
import React, { useEffect, useState } from 'react';
import { api, json, online, type Device } from '../api';
import { uploadFileChunked } from '../chunkedUpload';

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
  const [mode, setMode] = useState<'upload' | 'url'>('upload');
  const [result, setResult] = useState<Update>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [uploadPercent, setUploadPercent] = useState<number | null>(null);
  const [revision, refresh] = useState(0);
  const [fileList, setFileList] = useState<UploadFile[]>([]);

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    let lastState: Update['state'] | undefined;
    async function load() {
      try {
        const status = await api<Update>(path, { signal: controller.signal });
        if (controller.signal.aborted) return;
        lastState = status.state;
        setResult(status);
        setError('');
        if (status.state === 'queued' || status.state === 'accepted') timer = window.setTimeout(load, 3000);
      } catch (e) {
        if (!controller.signal.aborted) {
          setError((e as Error).message);
          if (!lastState || lastState === 'queued' || lastState === 'accepted') {
            timer = window.setTimeout(load, 5000);
          }
        }
      }
    }
    void load();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [path, revision]);

  const upgrading = !online(device) || !result || result.state === 'queued' || result.state === 'accepted';

  async function submitUrl({ url }: { url: string }) {
    setBusy(true);
    try {
      await api(path, json('POST', { url }));
      setResult(undefined);
      refresh(value => value + 1);
    } catch (e) { setError((e as Error).message); }
    finally { setBusy(false); }
  }

  async function submitUpload() {
    const raw = fileList[0]?.originFileObj;
    if (!raw) {
      setError('请先选择 .apk 安装包');
      return;
    }
    setBusy(true);
    setUploadPercent(0);
    setError('');
    try {
      const { uploadId } = await uploadFileChunked(raw, {
        onProgress: (pct) => setUploadPercent(pct),
      });
      await api(path + '/upload', json('POST', { uploadId }));
      setFileList([]);
      setResult(undefined);
      refresh(value => value + 1);
    } catch (e) { setError((e as Error).message); }
    finally {
      setBusy(false);
      setUploadPercent(null);
    }
  }

  const badgeStatus =
    result?.state === 'failed'
      ? 'error'
      : result?.state === 'unconfirmed'
        ? 'warning'
        : result?.state === 'reconnected'
          ? 'success'
          : 'processing';

  return (
    <Flex vertical gap={16}>
      <Flex justify="space-between" align="center" wrap gap={8}>
        <Flex vertical gap={2}>
          <Typography.Text strong>{device.name}</Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            当前上报版本：{result?.version || device.clientVersion || '设备未上报'}
          </Typography.Text>
        </Flex>
        <Button size="small" onClick={() => refresh(value => value + 1)}>刷新状态</Button>
      </Flex>

      {error && (
        <Typography.Text type="danger" style={{ fontSize: 13 }}>{error}</Typography.Text>
      )}
      {result && result.state !== 'idle' && (
        <Flex vertical gap={2}>
          <Badge status={badgeStatus} text={states[result.state]} />
          {result.detail && (
            <Typography.Text type="secondary" style={{ fontSize: 12, paddingLeft: 14 }}>
              {result.detail}
            </Typography.Text>
          )}
        </Flex>
      )}

      <Segmented
        block
        value={mode}
        onChange={(v) => setMode(v as 'upload' | 'url')}
        options={[
          { value: 'upload', label: '上传安装包' },
          { value: 'url', label: '下载直链' },
        ]}
      />

      {mode === 'upload' ? (
        <Flex vertical gap={12}>
          <Upload
            accept=".apk"
            maxCount={1}
            fileList={fileList}
            beforeUpload={(file) => {
              setFileList([{ uid: file.uid, name: file.name, status: 'done', originFileObj: file }]);
              setError('');
              return false;
            }}
            onRemove={() => { setFileList([]); }}
          >
            <Button icon={<UploadOutlined />} disabled={busy || upgrading}>选择 .apk 安装包</Button>
          </Upload>
          {uploadPercent !== null && (
            <Progress percent={uploadPercent} size="small" status="active" />
          )}
          <Button type="primary" loading={busy} disabled={upgrading || fileList.length === 0} onClick={() => void submitUpload()}>
            上传并使用 Root 静默升级
          </Button>
        </Flex>
      ) : (
        <Form layout="vertical" onFinish={submitUrl}>
          <Form.Item name="url" label="APK 下载直链" rules={[{ required: true, pattern: /^https?:\/\//i, message: '请输入 HTTP 或 HTTPS 下载地址' }]}>
            <Input placeholder="https://example.com/autohub.apk" />
          </Form.Item>
          <Button type="primary" htmlType="submit" loading={busy} disabled={upgrading}>使用 Root 静默升级</Button>
        </Form>
      )}
    </Flex>
  );
}
