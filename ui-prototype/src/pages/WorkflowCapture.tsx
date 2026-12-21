import { Alert, Button, Flex, Modal, Segmented, Select, Space, Typography, Upload } from 'antd';
import { useEffect, useRef, useState, type PointerEvent } from 'react';
import { api, online, type Device } from '../api';
import './WorkflowCapture.css';
import CaptureInspector from './CaptureInspector';

export type RelativePosition = {
  mode: 'screen' | 'anchor';
  orientation: 'portrait' | 'landscape';
  anchor?: string;
  values: number[];
};
export type CaptureKind = 'point' | 'swipe' | 'roi';
type Mode = 'pixel' | RelativePosition['mode'];
type Point = { x: number; y: number };
type Mark = { from: Point; to: Point };
type Frame = { url: string; width: number; height: number };
type Choice = { value: string; label: string };
export type CoordinateSelection = number[] | RelativePosition;

const fraction = (value: number) => Math.max(0, Math.min(1, value));
const rectangle = ({ from, to }: Mark) => ({
  left: Math.min(from.x, to.x), top: Math.min(from.y, to.y),
  width: Math.abs(from.x - to.x), height: Math.abs(from.y - to.y),
});
const position = ({ x, y }: Point) => ({ left: `${x * 100}%`, top: `${y * 100}%` });
const overlay = (mark: Mark) => {
  const { left, top, width, height } = rectangle(mark);
  return { left: `${left * 100}%`, top: `${top * 100}%`, width: `${width * 100}%`, height: `${height * 100}%` };
};

export function describeCoordinates(point: RelativePosition, anchors: Choice[]) {
  const base = point.mode === 'screen' ? '屏幕百分比' : anchors.find(({ value }) => value === point.anchor)?.label ?? point.anchor;
  return `${base} · ${point.values.map((value) => `${Number((value * 100).toFixed(1))}%`).join(' / ')}`;
}

export function WorkflowCapture({ kind, devices, anchors, close, apply, fixedMode, uploadTemplate }: {
  kind: CaptureKind; devices: Device[]; anchors: Choice[]; close: () => void; apply?: (selections: CoordinateSelection[]) => void;
  uploadTemplate?: (file: File) => Promise<void>;
  fixedMode?: 'pixel' | 'screen';
}) {
  const [mode, setMode] = useState<Mode>(fixedMode ?? 'pixel');
  const [device, setDevice] = useState(() => devices.find(online)?.id);
  const [anchor, setAnchor] = useState<string>();
  const [picture,setPicture]=useState<HTMLImageElement|null>(null);
  const [overlayCanvas,setOverlayCanvas]=useState<HTMLCanvasElement|null>(null);
  const [frame, setFrame] = useState<Frame>();
  const [anchorBox, setAnchorBox] = useState<Mark>();
  const [drawingAnchor, setDrawingAnchor] = useState(true);
  const [mark, setMark] = useState<Mark>();
  const [gesture, setGesture] = useState<Mark>();
  const [busy, setBusy] = useState(false);
  const [zoomed, setZoomed] = useState(false);
  const [error, setError] = useState('');
  const operation = useRef<AbortController | undefined>(undefined);
  const dragging = useRef<Point | undefined>(undefined);
  const imageURL = useRef<string | undefined>(undefined);

  useEffect(() => () => {
    operation.current?.abort();
    if (imageURL.current) URL.revokeObjectURL(imageURL.current);
  }, []);

  async function show(blob: Blob, signal: AbortSignal) {
    const url = URL.createObjectURL(blob);
    try {
      const image = new Image();
      image.src = url;
      await image.decode();
      if (signal.aborted) return;
      const previous = imageURL.current;
      imageURL.current = url;
      setFrame({ url, width: image.naturalWidth, height: image.naturalHeight });
      if (previous) URL.revokeObjectURL(previous);
      setAnchorBox(undefined);
      setMark(undefined);
      setDrawingAnchor(true);
      setZoomed(false);
    } finally {
      if (imageURL.current !== url) URL.revokeObjectURL(url);
    }
  }

  async function load(getImage: (signal: AbortSignal) => Promise<Blob>) {
    operation.current?.abort();
    const controller = new AbortController();
    operation.current = controller;
    setError('');
    setBusy(true);
    try {
      await show(await getImage(controller.signal), controller.signal);
    } catch (error) {
      if (!controller.signal.aborted) setError((error as Error).message);
    } finally {
      if (operation.current === controller && !controller.signal.aborted) setBusy(false);
    }
  }

  function capture() {
    if (!device) return;
    void load(async (signal) => {
      const { id } = await api<{ id: string }>(`/devices/${encodeURIComponent(device)}/screenshots`, { method: 'POST', signal });
      for (let attempt = 0; attempt < 32; attempt++) {
        if (signal.aborted) throw new DOMException('Aborted', 'AbortError');
        const result = await api<{ status: string; message?: string }>(`/screenshots/${id}`, { signal });
        if (result.status === 'failed') throw new Error(result.message ?? '截图失败，可上传图片');
        if (result.status === 'ready') {
          const response = await fetch(`/api/v1/screenshots/${id}/image`, { signal });
          if (!response.ok) throw new Error('截图已过期，请重新截图');
          return response.blob();
        }
        await new Promise((resolve) => window.setTimeout(resolve, 850));
      }
      throw new Error('设备截图超时，可上传图片');
    });
  }

  function point(event: PointerEvent<HTMLDivElement>): Point {
    const bounds = event.currentTarget.getBoundingClientRect();
    return { x: fraction((event.clientX - bounds.left) / bounds.width), y: fraction((event.clientY - bounds.top) / bounds.height) };
  }

  function selection(): CoordinateSelection[] | undefined {
    if (!frame || !mark || mode === 'anchor' && (!anchor || !anchorBox || drawingAnchor)) return;
    const base = mode === 'anchor' && anchorBox ? rectangle(anchorBox) : { left: 0, top: 0, width: 1, height: 1 };
    const project = ({ x, y }: Point) => [(x - base.left) / base.width, (y - base.top) / base.height];
    if ([...project(mark.from), ...project(mark.to)].some((n) => n < -1e-7 || n > 1 + 1e-7)) return;
    if (kind === 'swipe' && Math.hypot(mark.to.x - mark.from.x, mark.to.y - mark.from.y) < 0.003) return;
    if (kind === 'roi' && (rectangle(mark).width < 0.003 || rectangle(mark).height < 0.003)) return;
    const orientation = frame.width > frame.height ? 'landscape' : 'portrait';
    const encode = (values: number[]): CoordinateSelection => ({ mode: mode as RelativePosition['mode'],
      anchor: mode === 'anchor' ? anchor : undefined, orientation, values: values.map(fraction) });
    const width = Math.round(frame.width * 720 / Math.min(frame.width, frame.height));
    const height = Math.round(frame.height * 720 / Math.min(frame.width, frame.height));
    const pixel = ({ x, y }: Point) => [Math.min(width - 1, Math.round(x * width)), Math.min(height - 1, Math.round(y * height))];
    if (kind === 'point') return [mode === 'pixel' ? pixel(mark.to) : encode(project(mark.to))];
    if (kind === 'swipe') return [mark.from, mark.to].map((p) => mode === 'pixel' ? pixel(p) : encode(project(p)));
    const area = rectangle(mark);
    const from = { x: area.left, y: area.top };
    if (mode !== 'pixel') return [encode([...project(from), area.width / base.width, area.height / base.height])];
    const [left, top] = pixel(from);
    return [[left, top, Math.max(1, Math.round((area.left + area.width) * width) - left),
      Math.max(1, Math.round((area.top + area.height) * height) - top)]];
  }

  const chosen = selection();
  const drawingReference = mode === 'anchor' && drawingAnchor;
  const clue = drawingReference ? '在截图上框出参照节点预期命中的范围' :
    kind === 'point' ? '单击截图取点' : kind === 'swipe' ? '从起点拖到终点' : '拖出识别区域';
  const preview = gesture ?? mark;
  async function confirm() {
    if (!chosen || !frame || busy) return;
    if (!uploadTemplate) return apply?.(chosen);
    if (!Array.isArray(chosen[0])) return;
    setBusy(true);
    setError('');
    try {
      const [x, y, width, height] = chosen[0];
      const image = new Image();
      image.src = frame.url;
      await image.decode();
      // Use the same short-side 720 coordinate frame as the recognition pipeline.
      const scale = Math.min(frame.width, frame.height) / 720;
      const canvas = document.createElement('canvas');
      canvas.width = width;
      canvas.height = height;
      const ctx = canvas.getContext('2d');
      if (!ctx) throw new Error('浏览器无法裁剪图片');
      ctx.drawImage(image, x * scale, y * scale, width * scale, height * scale, 0, 0, width, height);
      const blob = await new Promise<Blob | null>(resolve => canvas.toBlob(resolve, 'image/png'));
      if (!blob) throw new Error('生成 PNG 失败');
      await uploadTemplate(new File([blob], `capture-${Date.now()}.png`, { type: 'image/png' }));
    } catch (e) {
      setError((e as Error).message);
    } finally { setBusy(false); }
  }
  return <Modal title={uploadTemplate ? '截取模板图片' : '截图取点'} open width={850} style={{ top: 24 }}
    onCancel={() => { if (!busy || !uploadTemplate) close(); }} okText={uploadTemplate ? '保存并使用模板' : '回填坐标'} cancelText="取消"
    okButtonProps={{ disabled: !chosen || busy }} cancelButtonProps={{ disabled: !!uploadTemplate && busy }} onOk={confirm}>
    <Flex vertical gap="middle">
      <Space wrap>
        <Select aria-label="截图设备" placeholder="选择设备" value={device} style={{ minWidth: 160 }} disabled={busy} onChange={id => {
          setDevice(id); setFrame(undefined); setMark(undefined); setAnchorBox(undefined); setDrawingAnchor(true);
        }}
          options={devices.map((item) => ({ value: item.id, disabled: !online(item), label: online(item) ? item.name : `${item.name}（离线）` }))} />
        <Button onClick={capture} loading={busy} disabled={!device}>获取设备截图</Button>
        <Upload disabled={busy} accept="image/png,image/jpeg,image/webp" showUploadList={false} beforeUpload={(file) => {
          void load(async () => {
            if (file.size > 16 * 1024 * 1024) throw new Error('上传截图须小于 16 MiB');
            return file;
          });
          return Upload.LIST_IGNORE;
        }}><Button>上传截图</Button></Upload>
      </Space>
      {error && <Alert type="error" showIcon title={error} />}
      {!fixedMode && <Segmented<Mode> aria-label="坐标模式" value={mode} options={[
        { value: 'pixel', label: '固定像素' }, { value: 'screen', label: '屏幕百分比' },
        { value: 'anchor', label: '识别框百分比', disabled: anchors.length === 0 },
      ]} onChange={(mode) => { setMode(mode); setMark(undefined); }} />}
      {mode === 'anchor' && <Space wrap>
        <Select aria-label="参照节点" placeholder="选择参照节点" style={{ minWidth: 190 }} value={anchor}
          options={anchors} onChange={(id) => { setAnchor(id); setAnchorBox(undefined); setMark(undefined); setDrawingAnchor(true); }} />
        {anchorBox && <Button onClick={() => { setDrawingAnchor(true); setMark(undefined); }}>重画参照框</Button>}
      </Space>}
      {frame ? <>
        <Flex justify="space-between" align="center" gap="small" wrap>
          <Typography.Text type="secondary">{uploadTemplate ? '拖动框选模板，按短边 720 像素保存 PNG' : clue} · {frame.width} × {frame.height}</Typography.Text>
          <Button size="small" onClick={() => setZoomed(!zoomed)}>{zoomed ? '适应窗口' : '放大截图'}</Button>
        </Flex>
        <div className={`workflow-capture-scroll${zoomed ? ' workflow-capture-zoomed' : ''}`}>
          <div className="workflow-capture-image" onPointerDown={(event) => {
            if (busy || event.button !== 0 || mode === 'anchor' && !anchor) return;
            event.currentTarget.setPointerCapture(event.pointerId);
            const value = point(event);
            dragging.current = value;
            setGesture({ from: value, to: value });
          }} onPointerMove={(event) => {
            if (dragging.current) setGesture({ from: dragging.current, to: point(event) });
          }} onPointerUp={(event) => {
            if (!dragging.current) return;
            const next = { from: dragging.current, to: point(event) };
            dragging.current = undefined;
            setGesture(undefined);
            if (drawingReference) {
              const area = rectangle(next);
              if (area.width < 0.003 || area.height < 0.003) return;
              setAnchorBox(next);
              setDrawingAnchor(false);
            } else setMark(next);
          }} onPointerCancel={() => { dragging.current = undefined; setGesture(undefined); }}>
            <img ref={setPicture} src={frame.url} alt="用于取点的手机截图" draggable={false} />
            <canvas ref={setOverlayCanvas} style={{position:'absolute',inset:0,width:'100%',height:'100%',pointerEvents:'none'}} aria-hidden />
            {mode === 'anchor' && (drawingReference ? gesture ?? anchorBox : anchorBox) && <div
              className="workflow-capture-box workflow-capture-anchor" style={overlay((drawingReference ? gesture ?? anchorBox : anchorBox)!)} />}
            {!drawingReference && preview && (kind === 'roi' ? <div className="workflow-capture-box" style={overlay(preview)} /> :
              kind === 'point' ? <i className="workflow-capture-point" style={position(preview.to)} /> : <>
                <svg className="workflow-capture-line" viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden>
                  <line x1={preview.from.x * 100} y1={preview.from.y * 100} x2={preview.to.x * 100} y2={preview.to.y * 100} />
                </svg>
                <i className="workflow-capture-point" style={position(preview.from)} />
                <i className="workflow-capture-point workflow-capture-end" style={position(preview.to)} />
              </>)}
          </div>
        </div>
        <CaptureInspector frame={frame} image={picture} layer={overlayCanvas}/>
        {chosen && <Typography.Text>{chosen.map((value) => Array.isArray(value) ? value.join(', ') : describeCoordinates(value, anchors)).join(' → ')}</Typography.Text>}
        {!chosen && mark && mode === 'anchor' && !drawingReference && <Typography.Text type="danger">请在参照框内取点</Typography.Text>}
      </> : <Typography.Text type="secondary">获取设备截图或上传手机原始截图</Typography.Text>}
    </Flex>
  </Modal>;
}
