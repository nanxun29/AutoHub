import { Alert, Button, Flex, Input, InputNumber, Modal, Select, Spin, Tree, Typography } from 'antd';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { TreeDataNode } from 'antd';
import { api, online, type Device } from '../api';

export const widgetFields = {
  resourceId: '资源 ID', text: '文本', description: '内容描述', packageName: '包名', className: '控件类名',
};
type WidgetField = keyof typeof widgetFields;
export type WidgetSelector = Partial<Record<WidgetField, string>> & { textMode?: string; xpath?: string; strategy?: string; index?: number; batch?: string; limit?: number; interval?: number; timeout?: number };
type Widget = WidgetSelector & { clickable?: string; enabled?: string; treePath?: string; bounds: [number, number, number, number]; depth: number };
type Snapshot = { image: string; width: number; height: number; rotation: number; widgets?: Widget[]; unstable?: boolean };
type SnapshotReply = Snapshot | { status: 'pending' } | { error: string };
type Capture = { device: string };

function makeEvaluator(widgets: Widget[]) {
  const doc = document.implementation.createDocument(null, 'hierarchy');
  const stack: Element[] = [doc.documentElement];
  const parents = new Map<string, Element>();
  widgets.forEach((widget, index) => {
    while (stack.length > widget.depth + 1) stack.pop();
    const element = doc.createElement('node');
    for (const [key, value] of Object.entries(widget)) {
      if (key !== 'treePath' && typeof value === 'string' && value) element.setAttribute(key, value);
    }
    element.setAttribute('nodeId', String(index));
    if (widget.treePath) {
      const parts = widget.treePath.split('/');
      element.setAttribute('index', parts.pop()!);
      let parent: Element = doc.documentElement;
      let key = '';
      for (const part of parts) {
        key = key ? key + '/' + part : part;
        if (!parents.has(key)) parents.set(key, parent.appendChild(doc.createElement('group')));
        parent = parents.get(key)!;
      }
      parent.appendChild(element);
      parents.set(widget.treePath, element);
    } else {
      stack[stack.length - 1].appendChild(element);
      stack.push(element);
    }
  });
  return (xpath?: string) => {
    if (!xpath) return widgets;
    try {
      const result = doc.evaluate(xpath, doc, null, XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null);
      const output: Widget[] = [];
      for (let i = 0; i < result.snapshotLength; i++) {
        const element = result.snapshotItem(i) as Element;
        if (element.nodeName !== 'node') return null;
        output.push(widgets[Number(element.getAttribute('nodeId'))]);
      }
      return output;
    } catch { return null; }
  };
}

function literal(value: string) {
  return value.includes("'") ? "concat(" + value.split("'").map(s => "'" + s + "'").join(`, "'", `) + ")" : "'" + value + "'";
}

function pathFor(selector: WidgetSelector) {
  const conditions = fields.flatMap(key => {
    const value = selector[key];
    if (!value) return [];
    const text = literal(value);
    if (key === 'text') {
      if (selector.textMode === 'contains') return ['contains(@text,' + text + ')'];
      if (selector.textMode === 'prefix') return ['starts-with(@text,' + text + ')'];
      if (selector.textMode === 'suffix') return ['substring(@text,string-length(@text)-string-length(' + text + ')+1)=' + text];
      if (selector.textMode === 'regex') return [];
    }
    return ['@' + key + '=' + text];
  });
  const base = selector.xpath || '//node';
  return conditions.length ? (selector.xpath ? '(' + base + ')' : base) + '[' + conditions.join(' and ') + ']' : base;
}

// Bind only plain attribute predicates. Leave the original expression untouched
// until the user edits a value. Complex expressions are retained verbatim.
function editablePredicates(path = '') {
  if (!/^\/\/(?:node|\*)\[/.test(path)) return [];
  const result: { key: string; value: string; from: number; to: number }[] = [];
  const predicate = /@([a-zA-Z]+)\s*=\s*('[^']*'|"[^"]*")/gy;
  let offset = path.indexOf('[') + 1;
  while (offset < path.length) {
    predicate.lastIndex = offset;
    const match = predicate.exec(path);
    if (!match) return [];
    const [, key, quoted] = match;
    offset = predicate.lastIndex;
    result.push({ key, value: quoted.slice(1, -1), from: offset - quoted.length, to: offset });
    if (path.slice(offset) === ']') return result;
    const join = /^(\s+and\s+|\]\[)/.exec(path.slice(offset));
    if (!join) return [];
    offset += join[0].length;
  }
  return [];
}

function selectorFor(widget: Widget, widgets: Widget[], evaluate: ReturnType<typeof makeEvaluator>) {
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
  if (candidates().length > 1) {
    const exactCandidates = new Set(candidates());
    const offset = widgets.indexOf(widget);
    let depth = widget.depth;
    for (let n = offset - 1; n >= 0 && depth > 0; n--) {
      const parent = widgets[n];
      if (parent.depth >= depth) continue;
      depth = parent.depth;
      // In bottom navigation bars the sibling label commonly follows the icon.
      const related = [parent];
      for (let j = n + 1; j < widgets.length && widgets[j].depth > depth && related.length <= 12; j++) {
        const child = widgets[j];
        if (child !== widget && child.depth === depth + 1 && (child.text || child.description)) related.push(child);
      }
      for (const anchor of related) {
        for (const key of ['text', 'description', 'resourceId'] as const) {
          if (!anchor[key]) continue;
          const axis = anchor === parent ? 'ancestor::node' : 'ancestor::node/child::node';
          const xpath = '//node[' + axis + '[@' + key + '=' + literal(anchor[key]) + ']]';
          const result = evaluate(xpath)?.filter(w => exactCandidates.has(w));
          if (result?.length === 1 && result[0] === widget && xpath.length <= 1024) return { ...selector, xpath };
        }
      }
    }
    const position = [...exactCandidates].indexOf(widget) + 1;
    if (position > 0 && position <= 1000) return { ...selector, strategy: 'index', index: position };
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
  const evaluate = useMemo(() => makeEvaluator(widgets), [widgets]);
  const candidates = useMemo(() => evaluate(selector.xpath), [evaluate, selector.xpath]);
  const valid = candidates !== null && !!(selector.xpath?.trim() || selector.resourceId?.trim() || selector.text?.trim() || selector.description?.trim() ||
    (selector.packageName?.trim() && selector.className?.trim()));
  const predicates = editablePredicates(selector.xpath);
  const rawMatches = valid ? (evaluate(pathFor(selector)) ?? []).filter(w => {
    if (selector.textMode !== 'regex' || !selector.text) return true;
    try { return !!w.text && new RegExp(selector.text).test(w.text); } catch { return false; }
  }) : [];
  const matches = selector.strategy === 'index' ? rawMatches.slice((selector.index ?? 1) - 1, selector.index ?? 1)
    : selector.strategy === 'first' ? rawMatches.slice(0, 1) : selector.strategy === 'last' ? rawMatches.slice(-1) : rawMatches;
  const selected = index === undefined ? matches[0] : widgets[index];
  const ordinal = selected ? rawMatches.indexOf(selected) + 1 : 0;
  const [reverse, setReverse] = useState(1);
  const basePath = '(' + pathFor(selector) + ')';
  const reversePath = basePath + '[last()-' + (reverse - 1) + ']';
  const anchorPath = rawMatches.length > 1 ? basePath + '[' + ordinal + ']' : basePath;
  const parentPath = anchorPath + "/ancestor::node[@clickable='true' and not(@enabled='false')][1]";
  const parent = selected?.clickable === 'false' && matches.length === 1 && selector.textMode !== 'regex' &&
    parentPath.length <= 1024 ? evaluate(parentPath)?.[0] : undefined;
  function usePath(xpath: string) {
    setIndex(undefined);
    setSelector({ xpath });
  }

  useEffect(() => {
    if (index !== undefined) treePanel.current?.querySelector('.ant-tree-node-selected')?.scrollIntoView({ block: 'nearest' });
  }, [index, query, expanded]);

  function pick(i?: number) {
    setIndex(i);
    if (i !== undefined) {
      const { strategy, batch, index, limit, interval, timeout } = selector;
      const generated = selectorFor(widgets[i], widgets, evaluate);
      if (strategy === 'all' || strategy === 'exists') {
        setSelector({ ...generated, strategy, batch, index, limit, interval, timeout });
      } else setSelector(generated);
    }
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

  return <Modal open title="从实机预览取件" width="min(1440px, 96vw)" style={{ top: 18 }} onCancel={close}
    okText="使用选择器" cancelText="取消" okButtonProps={{ disabled: !valid || busy }}
    onOk={() => { if (valid) apply(selector); }}>
    <Flex vertical gap="middle">
      <Flex gap="small" align="center">
        <Select aria-label="取件设备" placeholder="选择空闲设备" value={device} disabled={busy} style={{ flex: 1 }}
          options={devices.map((item) => ({ value: item.id, label: item.name, disabled: !online(item) }))}
          onChange={(next) => { setDevice(next); setCapture(undefined); reset(); }} />
        <Button loading={busy} disabled={!device} onClick={() => {
          if (!device) return;
          setIndex(undefined); setError(''); setBusy(true); setCapture({ device });
        }}>{snapshot ? '重新抓取' : '抓取画面'}</Button>
      </Flex>
      {error && <Alert showIcon type="error" title={error} />}
      {snapshot?.unstable && <Alert showIcon type="warning" title="检测到页面含动态内容（如轮播图、倒计时或动画），已返回当前快照，个别动态控件框可能略有偏移。" />}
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
              {rawMatches.map((selected, i) => <div key={i} aria-hidden style={{ position: 'absolute', boxSizing: 'border-box', pointerEvents: 'none', border: matches.includes(selected) ? '2px solid #1677ff' : '1px dashed #fa8c16',
                background: matches.includes(selected) ? '#1677ff26' : 'transparent', left: `${selected.bounds[0] / snapshot.width * 100}%`, top: `${selected.bounds[1] / snapshot.height * 100}%`,
                width: `${(selected.bounds[2] - selected.bounds[0]) / snapshot.width * 100}%`,
                height: `${(selected.bounds[3] - selected.bounds[1]) / snapshot.height * 100}%` }} />)}
            </div>
          </Flex>
          <Flex vertical gap="small" style={{ flex: '1 1 300px', minWidth: 0 }}>
            <Typography.Text strong>控件树 · {widgets.length}</Typography.Text>
            <Input allowClear aria-label="搜索控件树" placeholder="搜索文本、描述、ID、包名或类名" value={query} onChange={e => { setQuery(e.target.value); setExpanded(undefined); }} />
            {tree.length ? <div ref={treePanel} style={{ maxHeight: '46vh', overflow: 'auto' }}>
              <Tree showLine blockNode expandedKeys={expanded ?? widgets.map((_, i) => i)} onExpand={setExpanded} treeData={tree} selectedKeys={index === undefined ? matches.map(w => widgets.indexOf(w)) : [index]}
                onSelect={keys => { if (keys.length) pick(Number(keys[0])); }} />
            </div> : <Typography.Text type="secondary">{widgets.length ? '没有符合搜索的控件' : '窗口未提供可读取的控件，可改用图片或 OCR'}</Typography.Text>}
          </Flex>
          <Flex vertical gap="small" style={{ flex: '1 1 300px', minWidth: 0, maxHeight: '64vh', overflowY: 'auto', paddingRight: 5 }}>
            <Typography.Text strong>选择器 · {valid ? '匹配 ' + rawMatches.length + ' 个' : '待填写'}</Typography.Text>
            {valid && rawMatches.length === 1 && matches.length === 1 && <Alert type="success" showIcon title="当前快照唯一命中" />}
            {valid && rawMatches.length > 1 && matches.length === 1 && <Alert type="warning" showIcon
              title={`已选第 ${ordinal} 个，共 ${rawMatches.length} 个`} description="属性不唯一，顺序变化可能选错。蓝色为当前目标，橙色虚线为其他候选。" />}
            {valid && !matches.length && <Alert type="warning" title="当前快照没有匹配项，请检查条件或序号" />}
            {rawMatches.length > 1 && <Flex gap={4} wrap align="center">
              <Button size="small" onClick={() => { setIndex(undefined); setSelector({ ...selector, strategy: undefined, index: undefined }); }}>要求唯一</Button>
              <Typography.Text>第</Typography.Text>
              <InputNumber aria-label="正向序号" size="small" style={{ width: 65 }} min={1} max={Math.min(rawMatches.length,1000)} precision={0}
                value={selector.strategy === 'index' ? selector.index : null}
                onChange={value => { if (value) { setIndex(undefined); setSelector({ ...selector, strategy: 'index', index: value }); } }} />
              <Typography.Text>倒数</Typography.Text>
              <InputNumber aria-label="倒数序号" size="small" style={{ width: 65 }} min={1} max={rawMatches.length} precision={0}
                value={reverse} onChange={value => setReverse(value ?? 1)} />
              <Button size="small" disabled={reverse > rawMatches.length || selector.textMode === 'regex' || reversePath.length > 1024}
                onClick={() => usePath(reversePath)}>应用倒序 XPath</Button>
            </Flex>}
            {parent && <Button size="small" title={widgetTitle(parent)} onClick={() => usePath(parentPath)}>使用最近可点击父控件</Button>}
            <Typography.Text type="secondary">点选画面或控件树自动填写。XPath 和下方属性同时生效，序号按控件树顺序计算。</Typography.Text>
            <Input.TextArea aria-label="XPath" placeholder="//node[@clickable='true']" value={selector.xpath ?? ''}
              autoSize={{ minRows: 2, maxRows: 5 }} maxLength={1024}
              onChange={e => { setIndex(undefined); setSelector({ ...selector, xpath: e.target.value || undefined }); }} />
            {predicates.map(part => <Input key={part.from} prefix={'@' + part.key} value={part.value}
              aria-label={'XPath 属性 ' + part.key} onChange={e => {
                const path = selector.xpath!;
                const xpath = path.slice(0, part.from) + literal(e.target.value) + path.slice(part.to);
                setIndex(undefined);
                setSelector({ ...selector, xpath });
              }} />)}
            {selector.xpath && !predicates.length && candidates !== null && <Typography.Text type="secondary">保留 XPath 原文，可在下方追加筛选条件。</Typography.Text>}
            {candidates === null && <Alert type="error" title="XPath 无效或没有返回控件节点" />}
            <Flex wrap gap={4}>
              {['生成 XPath', '第一个', '最后一个'].map((label, i) => {
                const path = i === 0 ? pathFor(selector) : '(' + pathFor(selector) + ')[' + (i === 1 ? '1' : 'last()') + ']';
                return <Button key={label} size="small" disabled={!valid || path.length > 1024 || selector.textMode === 'regex'}
                  onClick={() => {
                    if (i) { usePath(path); return; }
                    const { strategy, index, batch, limit, interval, timeout } = selector;
                    setIndex(undefined);
                    setSelector({ xpath: path, strategy, index, batch, limit, interval, timeout });
                  }}>{label}</Button>;
              })}
            </Flex>
            <Select aria-label="控件状态" placeholder="添加控件状态条件" value={undefined}
              options={Object.entries({ clickable: '可点击', enabled: '启用', selected: '选中', checked: '已勾选' }).flatMap(([key, label]) =>
                ['true', 'false'].map(flag => ({ label: label + (flag === 'true' ? ' · 是' : ' · 否'), value: '@' + key + "='" + flag + "'" })))}
              onChange={(value: string) => {
                const xpath = '(' + (selector.xpath || '//node') + ')[' + value + ']';
                if (xpath.length <= 1024) { setIndex(undefined); setSelector({ ...selector, xpath }); }
              }} />
            {fields.map(key => <Input key={key} allowClear prefix={widgetFields[key]} aria-label={'选择器' + widgetFields[key]}
              value={selector[key] ?? ''} maxLength={1024} onChange={e => {
                setIndex(undefined);
                setSelector({ ...selector, [key]: e.target.value || undefined });
              }} />)}
            {!valid && <Typography.Text type="secondary">填写 ID、文本、描述之一，或同时填写包名和类名。</Typography.Text>}
            {valid && !selector.xpath && !selector.resourceId && !selector.text && !selector.description &&
              <Typography.Text type="secondary">仅按包名和类名定位需要新版 Android 客户端。</Typography.Text>}
            {valid && (!selector.strategy || selector.strategy === "unique") && matches.length > 1 && <Alert type="warning" showIcon title={matches.length ? '请补充条件或限定识别区域，执行时只能命中一个控件' : '当前快照没有匹配项'} />}
            {selected && <details open><summary>控件属性</summary>
              {Object.entries(selected).filter(([k]) => k !== 'bounds').map(([key, val]) =>
                <div key={key}><Typography.Text type="secondary">{key} </Typography.Text>
                  <Typography.Text copyable>{String(val)}</Typography.Text></div>)}
            </details>}
            {selected && <Typography.Text type="secondary">边界 [{selected.bounds.join(', ')}]</Typography.Text>}
            <Button size="small" onClick={() => { setIndex(undefined); setSelector({}); }}>清空选择器</Button>
          </Flex>
        </Flex>
      </>}
    </Flex>
  </Modal>;
}
