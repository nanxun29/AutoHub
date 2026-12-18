import { Alert, Button, Empty, Flex, Input, Modal, Segmented, Select, Space, Spin, Tag, Typography } from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { api, json, online, type Device } from '../api';

export type WebViewDomElement = {
  tag: string;
  text?: string;
  selector: string;
  id?: string;
  type?: string;
  placeholder?: string;
  value?: string;
  clickable?: boolean;
  disabled?: boolean;
  rect?: [number, number, number, number];
};

type WebViewDomSnapshot = {
  socket?: string;
  packageName?: string;
  url?: string;
  title?: string;
  viewport?: { width: number; height: number; dpr?: number };
  total?: number;
  elements?: WebViewDomElement[];
};

export function WebViewPickerModal({
  open,
  devices,
  preferredDevice,
  op,
  onPick,
  onClose,
}: {
  open: boolean;
  devices: Device[];
  preferredDevice?: string;
  op: 'click' | 'input' | 'exists' | 'eval';
  onPick: (patch: { selector?: string; text?: string }) => void;
  onClose: () => void;
}) {
  const onlineDevices = useMemo(() => devices.filter(online), [devices]);
  const [deviceId, setDeviceId] = useState<string | undefined>(() =>
    preferredDevice && onlineDevices.some((d) => d.id === preferredDevice)
      ? preferredDevice
      : onlineDevices[0]?.id,
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [snapshot, setSnapshot] = useState<WebViewDomSnapshot | null>(null);
  const [query, setQuery] = useState('');
  const [kindFilter, setKindFilter] = useState<'all' | 'clickable' | 'input'>(op === 'input' ? 'input' : 'all');
  const [selectedIdx, setSelectedIdx] = useState<number | null>(null);

  useEffect(() => {
    if (!open) return;
    setKindFilter(op === 'input' ? 'input' : 'all');
    if (!deviceId || !onlineDevices.some((d) => d.id === deviceId)) {
      const next = preferredDevice && onlineDevices.some((d) => d.id === preferredDevice)
        ? preferredDevice
        : onlineDevices[0]?.id;
      setDeviceId(next);
    }
  }, [open, op, preferredDevice, onlineDevices, deviceId]);

  const capture = async (targetDevice = deviceId) => {
    if (!targetDevice) {
      setError('请先选择一台在线真机');
      return;
    }
    setBusy(true);
    setError('');
    setSelectedIdx(null);
    try {
      const res = await api<WebViewDomSnapshot>(
        `/devices/${encodeURIComponent(targetDevice)}/webview-dom`,
        json('POST', {}),
      );
      setSnapshot(res ?? { elements: [] });
    } catch (err) {
      setError(err instanceof Error ? err.message : '抓取 WebView DOM 失败');
    } finally {
      setBusy(false);
    }
  };

  useEffect(() => {
    if (open && deviceId && !snapshot && !busy) {
      void capture(deviceId);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, deviceId]);

  const elements = snapshot?.elements ?? [];
  const filtered = useMemo(() => {
    const kw = query.trim().toLowerCase();
    return elements
      .map((el, idx) => ({ el, idx }))
      .filter(({ el }) => {
        if (kindFilter === 'clickable' && !el.clickable) return false;
        if (kindFilter === 'input' && !['input', 'textarea', 'select'].includes(el.tag)) return false;
        if (!kw) return true;
        return [el.text, el.placeholder, el.value, el.selector, el.id, el.tag, el.type]
          .filter(Boolean)
          .some((v) => String(v).toLowerCase().includes(kw));
      });
  }, [elements, query, kindFilter]);

  const selectedEl = selectedIdx !== null ? elements[selectedIdx] : undefined;

  return (
    <Modal
      open={open}
      onCancel={onClose}
      footer={null}
      width={780}
      title="从真机抓取 WebView DOM 元素"
      destroyOnHidden={false}
    >
      <Flex vertical gap={12}>
        <Flex gap={8} wrap align="center">
          <Select
            style={{ minWidth: 200 }}
            placeholder={onlineDevices.length ? '选择在线真机' : '暂无在线真机'}
            value={deviceId}
            onChange={setDeviceId}
            disabled={busy || onlineDevices.length === 0}
            options={onlineDevices.map((d) => ({ value: d.id, label: d.name }))}
          />
          <Button type="primary" loading={busy} disabled={!deviceId} onClick={() => void capture()}>
            {snapshot ? '重新抓取 DOM' : '抓取 WebView DOM'}
          </Button>
          <Segmented<'all' | 'clickable' | 'input'>
            value={kindFilter}
            onChange={setKindFilter}
            options={[
              { value: 'all', label: `全部 (${elements.length})` },
              { value: 'clickable', label: '可点击' },
              { value: 'input', label: '输入框' },
            ]}
          />
        </Flex>

        {error && <Alert type="error" showIcon title={error} />}

        {snapshot && (
          <Flex vertical gap={4} style={{ padding: '6px 10px', borderRadius: 6, background: 'rgba(128,128,128,0.08)', fontSize: 12 }}>
            <Flex gap={8} wrap align="center">
              {snapshot.title && <Typography.Text strong>{snapshot.title}</Typography.Text>}
              {snapshot.packageName && <Tag style={{ margin: 0 }}>{snapshot.packageName}</Tag>}
              {snapshot.viewport && (
                <Typography.Text type="secondary">
                  视口 {snapshot.viewport.width}×{snapshot.viewport.height} (dpr {snapshot.viewport.dpr ?? 1})
                </Typography.Text>
              )}
            </Flex>
            {snapshot.url && (
              <Typography.Text type="secondary" ellipsis={{ tooltip: snapshot.url }}>
                {snapshot.url}
              </Typography.Text>
            )}
          </Flex>
        )}

        <Input.Search
          allowClear
          placeholder="搜索文本、placeholder、#id、CSS 选择器或标签…"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />

        {busy ? (
          <Flex justify="center" align="center" style={{ padding: 36 }} gap={8}>
            <Spin />
            <Typography.Text type="secondary">正在通过 WebView CDP 抓取当前 H5 DOM 树…</Typography.Text>
          </Flex>
        ) : filtered.length === 0 ? (
          <Empty
            image={Empty.PRESENTED_IMAGE_SIMPLE}
            description={snapshot ? '没有符合筛选条件的 DOM 元素' : '点击上方按钮抓取当前真机 WebView 页面 DOM'}
          />
        ) : (
          <div style={{ maxHeight: 340, overflowY: 'auto', border: '1px solid rgba(128,128,128,0.2)', borderRadius: 8 }}>
            {filtered.map(({ el, idx }) => {
              const isSelected = selectedIdx === idx;
              const headline = el.text || el.placeholder || el.value || '(无文本)';
              return (
                <div
                  key={`${idx}-${el.selector}`}
                  onClick={() => setSelectedIdx(idx)}
                  onDoubleClick={() => {
                    onPick({ selector: el.selector });
                    onClose();
                  }}
                  style={{
                    padding: '8px 12px',
                    cursor: 'pointer',
                    borderBottom: '1px solid rgba(128,128,128,0.12)',
                    background: isSelected ? 'rgba(22, 119, 255, 0.10)' : undefined,
                  }}
                >
                  <Flex align="center" justify="space-between" gap={8}>
                    <Flex align="center" gap={6} style={{ minWidth: 0, flex: 1 }}>
                      <Tag color={el.clickable ? 'blue' : 'default'} style={{ margin: 0, fontFamily: 'monospace' }}>
                        &lt;{el.tag}{el.type ? `[${el.type}]` : ''}&gt;
                      </Tag>
                      <Typography.Text strong ellipsis style={{ maxWidth: 340 }} title={headline}>
                        {headline}
                      </Typography.Text>
                      {el.disabled && <Tag color="warning" style={{ margin: 0 }}>disabled</Tag>}
                    </Flex>
                    {el.rect && (
                      <Typography.Text type="secondary" style={{ fontSize: 11, fontFamily: 'monospace', whiteSpace: 'nowrap' }}>
                        [{el.rect.join(', ')}]
                      </Typography.Text>
                    )}
                  </Flex>
                  <Typography.Text
                    type="secondary"
                    ellipsis={{ tooltip: el.selector }}
                    style={{ display: 'block', fontSize: 11.5, fontFamily: 'monospace', marginTop: 3 }}
                  >
                    {el.selector}
                  </Typography.Text>
                </div>
              );
            })}
          </div>
        )}

        {selectedEl && (
          <Flex
            justify="space-between"
            align="center"
            wrap
            gap={8}
            style={{ padding: '8px 12px', borderRadius: 8, background: 'rgba(22, 119, 255, 0.06)', border: '1px solid rgba(22, 119, 255, 0.25)' }}
          >
            <div style={{ minWidth: 0, flex: 1 }}>
              <Typography.Text strong style={{ fontSize: 12.5 }}>已选元素：</Typography.Text>
              <Typography.Text code style={{ fontSize: 11.5 }}>{selectedEl.selector}</Typography.Text>
            </div>
            <Space size={6}>
              {op !== 'input' && selectedEl.text && (
                <Button
                  size="small"
                  onClick={() => {
                    onPick({ selector: undefined, text: selectedEl.text });
                    onClose();
                  }}
                >
                  按文本匹配回填
                </Button>
              )}
              <Button
                size="small"
                type="primary"
                onClick={() => {
                  onPick({ selector: selectedEl.selector });
                  onClose();
                }}
              >
                使用 CSS 选择器
              </Button>
            </Space>
          </Flex>
        )}
      </Flex>
    </Modal>
  );
}
