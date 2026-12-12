import { Alert, Button, Flex, Modal, Select, Spin, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { api, online, type Device } from '../api';

export const widgetFields = {
  resourceId: '资源 ID', text: '文本', description: '内容描述', packageName: '包名', className: '控件类名',
};
type WidgetField = keyof typeof widgetFields;
export type WidgetSelector = Partial<Record<WidgetField, string>>;
type Widget = WidgetSelector & { bounds: [number, number, number, number]; depth: number };
type Snapshot = { image: string; width: number; height: number; rotation: number; widgets?: Widget[] };
type SnapshotReply = Snapshot | { status: 'pending' } | { error: string };
type Capture = { device: string };

function selectorFor(widget: Widget, widgets: Widget[]) {
  const primary = (['resourceId', 'text', 'description'] as const).find((key) => widget[key]);
  const selector: WidgetSelector = { packageName: widget.packageName };
  if (primary) selector[primary] = widget[primary];
  const candidates = () => widgets.filter((candidate) => Object.entries(selector)
    .every(([key, value]) => value === undefined || candidate[key as WidgetField] === value));
  for (const key of ['description', 'text', 'className'] as const) {
    if (candidates().length === 1) break;
    if (widget[key]) selector[key] = widget[key];
  }
  return { selector, count: candidates().length };
}

const widgetTitle = (widget: Widget) => widget.text || widget.description || widget.resourceId || widget.className;
const area = ([x0, y0, x1, y1]: Widget['bounds']) => (x1 - x0) * (y1 - y0);

export default function WidgetPicker({ devices, apply, close }: {
  devices: Device[]; apply: (selector: WidgetSelector) => void; close: () => void;
}) {
  const [device, setDevice] = useState(devices.find(online)?.id);
  const [capture, setCapture] = useState<Capture>();
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [index, setIndex] = useState<number>();
  const [underPointer, setUnderPointer] = useState<number[]>([]);
  const widgets = snapshot?.widgets ?? [];
  const selected = index === undefined ? undefined : widgets[index];
  const generated = selected ? selectorFor(selected, widgets) : undefined;

  useEffect(() => {
    if (!capture) return;
    const controller = new AbortController();
    let path = `/devices/${encodeURIComponent(capture.device)}/widget-snapshots`;
    let headers: Record<string, string> | undefined;
    const release = () => {
      if (headers) {
        void api(path, { method: 'DELETE', headers, keepalive: true }).catch(() => undefined);
        headers = undefined;
      }
    };
    const read = async () => {
      try {
        const session = await api<{ id: string; key: string }>(path, { method: 'POST' });
        path += `/${session.id}`;
        headers = { 'X-AutoHub-Snapshot-Key': session.key };
        const deadline = Date.now() + 30000;
        while (!controller.signal.aborted && Date.now() < deadline) {
          const reply = await api<SnapshotReply>(path, { headers, signal: controller.signal, cache: 'no-store' });
          if (controller.signal.aborted) return;
          if ('error' in reply) throw new Error(reply.error);
          if ('image' in reply) {
            setSnapshot(reply);
            return;
          }
          await new Promise((resolve) => window.setTimeout(resolve, 400));
        }
        if (!controller.signal.aborted) throw new Error('取件请求超时，请重新抓取');
      } catch (failure) {
        if (!controller.signal.aborted) setError((failure as Error).message);
      } finally {
        release();
        if (!controller.signal.aborted) setBusy(false);
      }
    };
    void read();
    return () => { controller.abort(); release(); };
  }, [capture]);

  function reset() {
    setSnapshot(undefined);
    setIndex(undefined);
    setUnderPointer([]);
    setError('');
  }

  return <Modal open title="从实机预览取件" width={720} onCancel={close}
    okText="使用选择器" cancelText="取消" okButtonProps={{ disabled: !generated || busy }}
    onOk={() => { if (generated) apply(generated.selector); }}>
    <Flex vertical gap="middle">
      <Flex gap="small" align="center">
        <Select aria-label="取件设备" placeholder="选择空闲设备" value={device} disabled={busy} style={{ flex: 1 }}
          options={devices.map((item) => ({ value: item.id, label: item.name, disabled: !online(item) }))}
          onChange={(next) => { setDevice(next); setCapture(undefined); reset(); }} />
        <Button loading={busy} disabled={!device} onClick={() => {
          if (!device) return;
          reset(); setBusy(true); setCapture({ device });
        }}>{snapshot ? '重新抓取' : '抓取画面'}</Button>
      </Flex>
      {error && <Alert showIcon type="error" title={error} />}
      {busy && <Flex justify="center" gap="small"><Spin size="small" /><Typography.Text>正在抓取画面和控件</Typography.Text></Flex>}
      {snapshot && <>
        <Flex justify="center">
          <div style={{ position: 'relative', display: 'inline-block', maxWidth: '100%' }}>
            <img alt="用于点选控件的实机画面" src={`data:image/jpeg;base64,${snapshot.image}`} draggable={false}
              style={{ display: 'block', maxWidth: '100%', maxHeight: '55vh', cursor: widgets.length ? 'crosshair' : undefined }}
              onClick={(event) => {
                const rect = event.currentTarget.getBoundingClientRect();
                const x = ((event.clientX - rect.left) / rect.width) * snapshot.width;
                const y = ((event.clientY - rect.top) / rect.height) * snapshot.height;
                const nearby = widgets.map((widget, i) => ({ widget, i })).filter(({ widget: { bounds: [x0, y0, x1, y1] } }) =>
                  x >= x0 && x < x1 && y >= y0 && y < y1)
                  .sort((a, b) => area(a.widget.bounds) - area(b.widget.bounds) || b.widget.depth - a.widget.depth)
                  .map(({ i }) => i);
                setUnderPointer(nearby); setIndex(nearby[0]);
              }} />
            {selected && <div aria-hidden style={{ position: 'absolute', boxSizing: 'border-box', pointerEvents: 'none', border: '2px solid #1677ff',
              background: '#1677ff26', left: `${selected.bounds[0] / snapshot.width * 100}%`, top: `${selected.bounds[1] / snapshot.height * 100}%`,
              width: `${(selected.bounds[2] - selected.bounds[0]) / snapshot.width * 100}%`,
              height: `${(selected.bounds[3] - selected.bounds[1]) / snapshot.height * 100}%` }} />}
          </div>
        </Flex>
        {widgets.length ? <Flex vertical gap="small">
          <Select showSearch allowClear aria-label="预览中的控件" placeholder="点击画面或从列表选择控件" value={index}
            optionFilterProp="label" options={(underPointer.length ? underPointer : widgets.map((_, i) => i)).map((i) => ({
              value: i, label: widgetTitle(widgets[i]) ?? '',
            }))} onChange={(value) => { if (value === undefined) setUnderPointer([]); setIndex(value); }} />
          {generated && <>
            <Flex gap="small" wrap>{Object.entries(generated.selector).filter(([, value]) => value).map(([key, value]) =>
              <Typography.Text key={key} code>{widgetFields[key as WidgetField]} {value}</Typography.Text>)}</Flex>
            {generated.count > 1 && <Alert showIcon type="warning" title={`选择器匹配 ${generated.count} 个控件，可在编辑器中补充条件或限定识别区域`} />}
          </>}
        </Flex> : <Alert showIcon type="info" title="当前活动窗口没有可用于取件的原生控件" />}
      </>}
    </Flex>
  </Modal>;
}
