import { Alert, Button, Flex, Input, Modal, Select, Spin, Tree, Typography } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { TreeDataNode } from 'antd';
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
  else selector.className = widget.className;
  const candidates = () => widgets.filter((candidate) => Object.entries(selector)
    .every(([key, value]) => value === undefined || candidate[key as WidgetField] === value));
  for (const key of ['description', 'text', 'className'] as const) {
    if (candidates().length === 1) break;
    if (widget[key]) selector[key] = widget[key];
  }
  return selector;
}

const widgetTitle = (widget: Widget) => widget.text || widget.description || widget.resourceId || widget.className;
const area = ([x0, y0, x1, y1]: Widget['bounds']) => (x1 - x0) * (y1 - y0);

const fields = Object.keys(widgetFields) as WidgetField[];
const empty: Widget[] = [];

// Android sends a preorder traversal. Retain ancestors when filtering the tree.
function widgetTree(widgets: Widget[], query: string) {
  const roots: TreeDataNode[] = [];
  const stack: { node: TreeDataNode; depth: number }[] = [];
  widgets.forEach((widget, key) => {
    while (stack.length && stack[stack.length - 1].depth >= widget.depth) stack.pop();
    const title = widgetTitle(widget) || '未命名控件';
    const node: TreeDataNode = { key, title: title + (widget.className && title !== widget.className ? ' · ' + widget.className.split('.').pop() : '') };
    const parent = stack.at(-1)?.node;
    if (parent) (parent.children ??= []).push(node);
    else roots.push(node);
    stack.push({ node, depth: widget.depth });
  });
  const keep = (node: TreeDataNode): boolean => {
    if (node.children) node.children = node.children.filter(keep);
    return !!node.children?.length || fields.some(k => widgets[Number(node.key)][k]?.toLowerCase().includes(query));
  };
  return query ? roots.filter(keep) : roots;
}

export default function WidgetPicker({ devices, apply, close, initial }: {
  initial?: WidgetSelector; devices: Device[]; apply: (selector: WidgetSelector) => void; close: () => void;
}) {
  const [device, setDevice] = useState(devices.find(online)?.id);
  const [capture, setCapture] = useState<Capture>();
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [index, setIndex] = useState<number>();
  const treePanel = useRef<HTMLDivElement>(null);
  const [expanded, setExpanded] = useState<React.Key[]>();
  const [query, setQuery] = useState('');
  const [selector, setSelector] = useState<WidgetSelector>(initial ?? {});
  const widgets = snapshot?.widgets ?? empty;
  const tree = useMemo(() => widgetTree(widgets, query.trim().toLowerCase()), [widgets, query]);
  const valid = !!(selector.resourceId?.trim() || selector.text?.trim() || selector.description?.trim() ||
    (selector.packageName?.trim() && selector.className?.trim()));
  const matches = valid ? widgets.filter(w => fields.every(k => !selector[k] || selector[k] === w[k])) : [];
  const selected = index === undefined ? matches[0] : widgets[index];

  useEffect(() => {
    if (index !== undefined) treePanel.current?.querySelector('.ant-tree-node-selected')?.scrollIntoView({ block: 'nearest' });
  }, [index, query, expanded]);

  function pick(i?: number) {
    setIndex(i);
    if (i !== undefined) setSelector(selectorFor(widgets[i], widgets));
  }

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
    setQuery('');
    setExpanded(undefined);
    setSelector(initial ?? {});
    setError('');
  }

  return <Modal open title="从实机预览取件" width={1060} style={{ top: 18 }} onCancel={close}
    okText="使用选择器" cancelText="取消" okButtonProps={{ disabled: !valid || busy }}
    onOk={() => { if (valid) apply(selector); }}>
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
        <Flex gap="middle" wrap align="start">
          <Flex justify="center" style={{ flex: '1 1 250px', minWidth: 0 }}>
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
                  setQuery(''); setExpanded(undefined); pick(nearby[0]);
                }} />
              {(index === undefined ? matches : selected ? [selected] : []).map((selected, i) => <div key={i} aria-hidden style={{ position: 'absolute', boxSizing: 'border-box', pointerEvents: 'none', border: '2px solid #1677ff',
                background: '#1677ff26', left: `${selected.bounds[0] / snapshot.width * 100}%`, top: `${selected.bounds[1] / snapshot.height * 100}%`,
                width: `${(selected.bounds[2] - selected.bounds[0]) / snapshot.width * 100}%`,
                height: `${(selected.bounds[3] - selected.bounds[1]) / snapshot.height * 100}%` }} />)}
            </div>
          </Flex>
          <Flex vertical gap="small" style={{ flex: '1 1 300px', minWidth: 0 }}>
            <Typography.Text strong>控件树 · {widgets.length}</Typography.Text>
            <Input allowClear aria-label="搜索控件树" placeholder="搜索文本、描述、ID、包名或类名" value={query} onChange={e => { setQuery(e.target.value); setExpanded(undefined); }} />
            {tree.length ? <div ref={treePanel} style={{ maxHeight: '46vh', overflow: 'auto' }}>
              <Tree showLine blockNode expandedKeys={expanded ?? widgets.map((_, i) => i)} onExpand={setExpanded} treeData={tree} selectedKeys={index === undefined ? [] : [index]}
                onSelect={keys => { if (keys.length) pick(Number(keys[0])); }} />
            </div> : <Typography.Text type="secondary">{widgets.length ? '没有符合搜索的控件' : '窗口未提供可读取的控件，可改用图片或 OCR'}</Typography.Text>}
          </Flex>
          <Flex vertical gap="small" style={{ flex: '1 1 260px', minWidth: 0 }}>
            <Typography.Text strong>选择器 · {valid ? '匹配 ' + matches.length + ' 个' : '待填写'}</Typography.Text>
            <Typography.Text type="secondary">点选画面或控件树自动填写。非空条件同时精确匹配，清空字段可移除条件。</Typography.Text>
            {fields.map(key => <Input key={key} allowClear prefix={widgetFields[key]} aria-label={'选择器' + widgetFields[key]}
              value={selector[key] ?? ''} maxLength={1024} onChange={e => {
                setIndex(undefined);
                setSelector({ ...selector, [key]: e.target.value || undefined });
              }} />)}
            {!valid && <Typography.Text type="secondary">填写 ID、文本、描述之一，或同时填写包名和类名。</Typography.Text>}
            {valid && !selector.resourceId && !selector.text && !selector.description &&
              <Typography.Text type="secondary">仅按包名和类名定位需要新版 Android 客户端。</Typography.Text>}
            {valid && matches.length !== 1 && <Alert type="warning" showIcon title={matches.length ? '请补充条件或限定识别区域，执行时只能命中一个控件' : '当前快照没有匹配项'} />}
            {selected && <Typography.Text type="secondary">边界 [{selected.bounds.join(', ')}]</Typography.Text>}
            <Button size="small" onClick={() => { setIndex(undefined); setSelector({}); }}>清空选择器</Button>
          </Flex>
        </Flex>
      </>}
    </Flex>
  </Modal>;
}
