import { Alert, Button, Flex, Input, InputNumber, Modal, Select, Space, Spin, Tag, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { api, online, type Device } from '../api';
import type { RecognitionSpec } from './WorkflowRecognition';

type OcrItem = { text: string; score: number; bounds: [number, number, number, number] };
type OcrSnapshot = { image: string; width: number; height: number; rotation: number; items?: OcrItem[] };
type OcrSnapshotReply = OcrSnapshot | { status: 'pending' } | { error: string };

function escapeRegex(value: string) {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function inRoi(bounds: [number, number, number, number], roi: number[] | undefined, width: number, height: number): boolean {
  if (!roi || roi.length !== 4) return true;
  const [rx, ry, rw, rh] = roi;
  if (rw <= 0 || rh <= 0) return true;
  const x0 = rx >= 0 ? rx : width + rx;
  const y0 = ry >= 0 ? ry : height + ry;
  const x1 = x0 + rw;
  const y1 = y0 + rh;
  const cx = (bounds[0] + bounds[2]) / 2;
  const cy = (bounds[1] + bounds[3]) / 2;
  return cx >= x0 && cx <= x1 && cy >= y0 && cy <= y1;
}

export default function OcrPreviewModal({
  devices,
  spec,
  loopCondition,
  apply,
  close,
}: {
  devices: Device[];
  spec: RecognitionSpec;
  loopCondition?: boolean;
  apply: (patch: Partial<RecognitionSpec>) => void;
  close: () => void;
}) {
  const [device, setDevice] = useState(() => devices.find(online)?.id);
  const [capture, setCapture] = useState<{ device: string; seq: number }>();
  const [snapshot, setSnapshot] = useState<OcrSnapshot>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [query, setQuery] = useState('');
  const [selected, setSelected] = useState<number>();

  const [expectedText, setExpectedText] = useState(() => (spec.expected ?? []).map(String).join('\n'));
  const [exact, setExact] = useState(!!spec.exact);
  const [regex, setRegex] = useState(!!spec.regex);
  const [threshold, setThreshold] = useState<number | undefined>(spec.threshold);

  const expectedList = useMemo(
    () => expectedText.split('\n').map((s) => s.trim()).filter(Boolean),
    [expectedText],
  );
  const effectiveThreshold = threshold ?? 0.3;

  const matcher = useMemo(() => {
    if (!expectedList.length) return { error: '', test: (_: string) => true };
    try {
      const patterns = expectedList.map((raw) => {
        const body = !regex || exact ? escapeRegex(raw) : raw;
        return new RegExp(exact ? `^${body}$` : body);
      });
      return { error: '', test: (text: string) => patterns.some((re) => re.test(text)) };
    } catch (e) {
      return { error: `正则表达式无效：${(e as Error).message}`, test: (_: string) => false };
    }
  }, [expectedList, exact, regex]);

  useEffect(() => {
    if (!capture) return;
    const controller = new AbortController();
    let path = `/devices/${encodeURIComponent(capture.device)}/ocr-snapshots`;
    let headers: Record<string, string> | undefined;
    const release = () => {
      if (headers) {
        void api(path, { method: 'DELETE', headers, keepalive: true }).catch(() => undefined);
        headers = undefined;
      }
    };
    const read = async () => {
      try {
        const session = await api<{ id: string; key: string }>(path, { method: 'POST', signal: controller.signal });
        path += `/${session.id}`;
        headers = { 'X-AutoHub-Snapshot-Key': session.key };
        const deadline = Date.now() + 45000;
        while (!controller.signal.aborted && Date.now() < deadline) {
          const reply = await api<OcrSnapshotReply>(path, { headers, signal: controller.signal, cache: 'no-store' });
          if (controller.signal.aborted) return;
          if ('error' in reply) throw new Error(reply.error);
          if ('image' in reply) {
            headers = undefined;
            setSnapshot(reply);
            setSelected(undefined);
            setBusy(false);
            return;
          }
          await new Promise((resolve) => window.setTimeout(resolve, 400));
        }
        throw new Error('等待设备 OCR 识别超时');
      } catch (e) {
        if (!controller.signal.aborted) {
          setError((e as Error).message);
          setBusy(false);
        }
      } finally {
        release();
      }
    };
    void read();
    return () => {
      controller.abort();
      release();
    };
  }, [capture]);

  const items = snapshot?.items ?? [];
  const evaluated = useMemo(() => {
    if (!snapshot) return [];
    return items.map((item, idx) => {
      const inside = inRoi(item.bounds, spec.roi, snapshot.width, snapshot.height);
      const scoreOk = item.score >= effectiveThreshold;
      const textOk = !matcher.error && matcher.test(item.text);
      return { item, idx, inside, scoreOk, textOk, matched: inside && scoreOk && textOk };
    });
  }, [snapshot, items, spec.roi, effectiveThreshold, matcher]);

  const matchedItems = evaluated.filter((e) => e.matched);
  const filteredList = evaluated.filter((e) => !query.trim() || e.item.text.toLowerCase().includes(query.trim().toLowerCase()));

  const roiOverlay = useMemo(() => {
    if (!snapshot || !spec.roi || spec.roi.length !== 4) return undefined;
    const [rx, ry, rw, rh] = spec.roi;
    if (rw <= 0 || rh <= 0) return undefined;
    const x0 = rx >= 0 ? rx : snapshot.width + rx;
    const y0 = ry >= 0 ? ry : snapshot.height + ry;
    return {
      left: `${(x0 / snapshot.width) * 100}%`,
      top: `${(y0 / snapshot.height) * 100}%`,
      width: `${(rw / snapshot.width) * 100}%`,
      height: `${(rh / snapshot.height) * 100}%`,
    };
  }, [snapshot, spec.roi]);

  return (
    <Modal
      open
      title="文字识别（OCR）实机测试匹配"
      width="min(1320px, 96vw)"
      style={{ top: 18 }}
      onCancel={close}
      okText="应用到节点"
      cancelText="关闭"
      okButtonProps={{ disabled: !!matcher.error }}
      onOk={() => {
        apply({
          expected: expectedList.length ? expectedList : undefined,
          exact,
          regex,
          threshold,
        });
        close();
      }}
    >
      <Flex vertical gap="middle">
        <Flex gap="small" align="center">
          <Select
            aria-label="测试设备"
            placeholder="选择空闲设备"
            value={device}
            disabled={busy}
            style={{ flex: 1 }}
            options={devices.map((item) => ({ value: item.id, label: item.name, disabled: !online(item) }))}
            onChange={(next) => { setDevice(next); setSnapshot(undefined); setError(''); }}
          />
          <Button
            type="primary"
            loading={busy}
            disabled={!device}
            onClick={() => {
              if (!device) return;
              setError('');
              setBusy(true);
              setCapture({ device, seq: Date.now() });
            }}
          >
            {snapshot ? '重新抓取并识别' : '抓取并识别'}
          </Button>
        </Flex>
        {error && <Alert showIcon type="error" title={error} />}
        {matcher.error && <Alert showIcon type="error" title={matcher.error} />}
        {busy && <Flex justify="center" gap="small"><Spin size="small" /><Typography.Text>正在设备端执行 MaaFramework OCR 识别…</Typography.Text></Flex>}
        {snapshot && (
          <Flex gap="middle" wrap align="start">
            <Flex justify="center" style={{ flex: '1 1 300px', minWidth: 0 }}>
              <div style={{ position: 'relative', display: 'inline-block', maxWidth: '100%' }}>
                <img
                  alt="OCR 实机预览画面"
                  src={`data:image/jpeg;base64,${snapshot.image}`}
                  draggable={false}
                  style={{ display: 'block', maxWidth: '100%', maxHeight: '58vh', userSelect: 'none' }}
                />
                {roiOverlay && (
                  <div
                    aria-hidden
                    style={{
                      position: 'absolute',
                      boxSizing: 'border-box',
                      pointerEvents: 'none',
                      border: '2px dashed #722ed1',
                      background: '#722ed112',
                      ...roiOverlay,
                    }}
                  />
                )}
                {evaluated.map(({ item, idx, matched }) => {
                  const isSel = selected === idx;
                  return (
                    <div
                      key={idx}
                      title={`${item.text}（置信度 ${item.score.toFixed(2)}）`}
                      onClick={() => setSelected(idx)}
                      style={{
                        position: 'absolute',
                        boxSizing: 'border-box',
                        cursor: 'pointer',
                        border: matched
                          ? (isSel ? '2px solid #0958d9' : '2px solid #52c41a')
                          : (isSel ? '2px solid #1677ff' : '1px dashed #fa8c16'),
                        background: matched ? '#52c41a2e' : isSel ? '#1677ff22' : 'transparent',
                        left: `${(item.bounds[0] / snapshot.width) * 100}%`,
                        top: `${(item.bounds[1] / snapshot.height) * 100}%`,
                        width: `${((item.bounds[2] - item.bounds[0]) / snapshot.width) * 100}%`,
                        height: `${((item.bounds[3] - item.bounds[1]) / snapshot.height) * 100}%`,
                      }}
                    />
                  );
                })}
              </div>
            </Flex>
            <Flex vertical gap="small" style={{ flex: '1 1 360px', minWidth: 0, maxHeight: '62vh', overflowY: 'auto' }}>
              {matchedItems.length > 0 ? (
                <Alert
                  showIcon
                  type="success"
                  title={`命中 ${matchedItems.length} 处（绿色框）`}
                  description={`最高置信度：「${matchedItems[0].item.text}」（${matchedItems[0].item.score.toFixed(2)}）`}
                />
              ) : (
                <Alert
                  showIcon
                  type="warning"
                  title="当前条件未命中任何文字"
                  description={`画面共识别到 ${items.length} 处文字。可查看下方真实识别结果，确认是否有额外字符（建议用「包含」匹配）、置信度过低或超出识别区域。`}
                />
              )}
              <Space wrap>
                <Select
                  aria-label="测试匹配方式"
                  style={{ width: 130 }}
                  value={exact ? 'equal' : regex ? 'regex' : 'contains'}
                  options={[
                    { value: 'contains', label: '包含' },
                    { value: 'equal', label: '等于（整行）' },
                    { value: 'regex', label: '匹配正则' },
                  ]}
                  onChange={(mode) => {
                    setExact(mode === 'equal');
                    setRegex(mode === 'regex');
                  }}
                />
                <InputNumber
                  aria-label="测试置信度"
                  min={0}
                  max={1}
                  step={0.05}
                  placeholder="置信度 0.3"
                  value={threshold ?? null}
                  onChange={(v) => setThreshold(v ?? undefined)}
                  style={{ width: 130 }}
                />
                {loopCondition && <Tag color="blue">循环退出条件</Tag>}
                {spec.roi && spec.roi.length === 4 && <Tag color="purple">紫色虚线为识别区域</Tag>}
              </Space>
              <Input.TextArea
                aria-label="测试预期文字"
                rows={2}
                placeholder="每行一条预期文字（留空表示匹配任意文字）"
                value={expectedText}
                onChange={(e) => setExpectedText(e.target.value)}
              />
              <Input
                allowClear
                placeholder={`筛选画面识别到的 ${items.length} 条文字`}
                value={query}
                onChange={(e) => setQuery(e.target.value)}
              />
              <Flex vertical gap={6}>
                {filteredList.map(({ item, idx, inside, scoreOk, matched }) => (
                  <Flex
                    key={idx}
                    align="center"
                    justify="space-between"
                    gap={8}
                    onClick={() => setSelected(idx)}
                    style={{
                      padding: '6px 10px',
                      borderRadius: 6,
                      cursor: 'pointer',
                      border: selected === idx ? '1px solid var(--ant-color-primary, #176953)' : '1px solid var(--ant-color-border-secondary, #f0f0f0)',
                      background: matched ? 'var(--ant-color-success-bg, rgba(21, 128, 61, 0.12))' : undefined,
                    }}
                  >
                    <Space wrap size={4} style={{ minWidth: 0, flex: 1 }}>
                      <Typography.Text strong={matched} style={{ overflowWrap: 'anywhere' }}>{item.text || '（空）'}</Typography.Text>
                      <Tag color={scoreOk ? 'default' : 'red'}>{item.score.toFixed(2)}</Tag>
                      {matched && <Tag color="green">命中</Tag>}
                      {!inside && <Tag color="orange">区域外</Tag>}
                    </Space>
                    <Button
                      size="small"
                      type="link"
                      onClick={(e) => {
                        e.stopPropagation();
                        setExpectedText(item.text);
                      }}
                    >
                      设为预期
                    </Button>
                  </Flex>
                ))}
                {!filteredList.length && <Typography.Text type="secondary">画面未识别到符合条件的文字</Typography.Text>}
              </Flex>
            </Flex>
          </Flex>
        )}
      </Flex>
    </Modal>
  );
}
