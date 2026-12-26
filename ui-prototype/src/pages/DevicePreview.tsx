import { Alert, Button, Card, Flex, Input, Modal, Space, Tag, Typography } from 'antd';
import { useEffect, useRef, useState, type PointerEvent } from 'react';
import { api, json, type RunEvent } from '../api';
import PreviewTimeline,{type RecordedGesture} from './PreviewTimeline';

type Intervention = { id: string; runId: string; mode: 'code' | 'manual' | 'notify'; prompt: string; state: string; delivery?: string; expiresAt: string; busy: boolean; result?: string };
type Interventions = { current: Intervention | null; qr: Intervention | null; recent: Intervention | null };
type Frame = { id: string; src: string; rotation: string; geometry: string };
type Point = { x: number; y: number };
type Gesture = { request?:string; session:string; pointer:number; point: Point; frame: Frame; at: number; snapshot?: HTMLCanvasElement };
const root = (device: string) => `/devices/${device}/previews`;

function useInterventions(device: string) {
  const [data, setData] = useState<Interventions>();
  useEffect(() => {
    let cancelled = false;
    let timer = 0;
    const abort = new AbortController();
    const poll = async () => {
      try { const next = await api<Interventions>(`/devices/${device}/interventions`, { signal: abort.signal }); if (!cancelled) setData(next); }
      catch { if (!cancelled) setData(undefined); }
      finally { if (!cancelled) timer = window.setTimeout(poll, 850); }
    };
    void poll();
    return () => { cancelled = true; abort.abort(); window.clearTimeout(timer); };
  }, [device]);
  return data;
}

function remaining(value: Intervention) {
  const seconds=Math.ceil((Date.parse(value.expiresAt)-Date.now())/1000);
  if(value.state!=='pending'||!Number.isFinite(seconds))return status(value.state);
  return seconds>0?'等待人工处理，剩余 '+seconds+' 秒':'正在核实是否超时';
}

export function RunInterventionNotice({ device, runId, open }: { device: string; runId: string; open:()=>void }) {
  const data = useInterventions(device);
  const value = [data?.current, data?.qr, data?.recent].find((i) => i?.runId === runId);
  if (!value || value.state === 'applied' || value.state === 'cancelled') return null;
  const warn = value.delivery === 'failed' || value.state === 'failed' || value.state === 'expired';
  return (
    <Card size="small" styles={{ body: { padding: '8px 12px' } }}>
      <Flex align="center" justify="space-between" gap={8} wrap>
        <Flex vertical gap={2} style={{ minWidth: 0, flex: 1 }}>
          <Typography.Text strong style={{ fontSize: 13 }} type={warn ? 'warning' : undefined}>
            {value.prompt || status(value.state)}
          </Typography.Text>
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {(value.delivery === 'failed' ? '通知未送达 · ' : '') + remaining(value)}
          </Typography.Text>
        </Flex>
        {value.state === 'pending' && (
          <Button size="small" type="primary" onClick={open}>
            {value.mode === 'code' ? '填写验证码' : '接管设备'}
          </Button>
        )}
      </Flex>
    </Card>
  );
}

const status = (value: string) => ({ pending: '等待人工处理', submitted: '已提交，等待设备确认', applied: '设备已确认处理', failed: '处理失败', expired: '人工请求已超时', cancelled: '人工请求已取消', notified: '二维码可用' }[value] ?? value);

export default function DevicePreview({ device, name, close, onInsert, events=[] }: {
  device: string; name: string; close: () => void; events?:RunEvent[]; onInsert?:(actions:RecordedGesture[])=>void;
}) {
  const [recording,setRecording]=useState(false);
  const [actions,setActions]=useState<RecordedGesture[]>([]);
  const [discard,setDiscard]=useState(false);
  function dismiss(){
    if(busy)return;
    if(actions.length)setDiscard(true);else close();
  }
  const [session, setSession] = useState('');
  const [generation, retry] = useState(0);
  const [frame, setFrame] = useState<Frame>();
  const [notice, setNotice] = useState('正在连接设备…');
  const [error, setError] = useState('');
  const [ended, setEnded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [text, setText] = useState('');
  const [code, setCode] = useState('');
  const [selecting, setSelecting] = useState(false);
  const [crop, setCrop] = useState<{ from: Point; to: Point }>();
  const [qr, setQR] = useState('');
  const image = useRef<HTMLImageElement>(null);
  const gesture = useRef<Gesture>(null);
  const data = useInterventions(device);
  const current = data?.current;
  const previewID = useRef('');
  const renderFrame = useRef<Frame>(undefined);
  const lock = useRef(false);
  const currentID = current?.id;
  useEffect(() => { setCode(''); setText(''); setError(''); gesture.current=null; setCrop(undefined); }, [currentID,session]);

  useEffect(() => {
    let disposed = false;
    let timer = 0;
    let id = '';
    let after = '';
    const abort = new AbortController();
    const urls = new Set<string>();
    setEnded(false); setSession(''); setFrame(undefined); renderFrame.current = undefined;
    setNotice('正在连接设备…');
    const release = (session: string) => { if (session) void api(`${root(device)}/${session}`, { method: 'DELETE', keepalive: true }).catch(() => undefined); };
    const poll = async () => {
      try {
        const response = await fetch(`/api/v1${root(device)}/${id}?after=${after}`, { signal: abort.signal, cache: 'no-store' });
        if (disposed) return;
        if (response.status === 401) {
          window.dispatchEvent(new Event('autohub:unauthorized'));
        }
        if (!response.ok) throw new Error((await response.json().catch(() => null))?.error || '预览已断开');
        if (response.status === 202) {
          const body = await response.json();
          if (!disposed) { setNotice(body.message); setFrame(undefined); renderFrame.current = undefined; }
        } else if (response.status === 200) {
          const blob = await response.blob();
          if (disposed) return;
          const src = URL.createObjectURL(blob);
          urls.add(src);
          const next = { id: response.headers.get('X-AutoHub-Frame') ?? '', src, rotation: response.headers.get('X-AutoHub-Rotation') ?? '',
            geometry: `${response.headers.get('X-AutoHub-Width')}x${response.headers.get('X-AutoHub-Height')}` };
          after = next.id;
          const previous = renderFrame.current;
          renderFrame.current = next;
          setFrame(next); setNotice('');
          for (const url of urls) if (url !== previous?.src && url !== src) { URL.revokeObjectURL(url); urls.delete(url); }
        }
        if (!disposed) timer = window.setTimeout(poll, 450);
      } catch (e) {
        if (!disposed) { setNotice((e as Error).message); setEnded(true); setFrame(undefined); renderFrame.current = undefined; release(id); }
      }
    };
    void api<{ id: string }>(root(device), { method: 'POST' }).then((created) => {
      if (disposed) { release(created.id); return; }
      id = created.id; previewID.current = id; setSession(id); void poll();
    }).catch((e: Error) => { if (!disposed) { setNotice(e.message); setEnded(true); } });
    return () => {
      disposed = true; abort.abort(); window.clearTimeout(timer); release(id);
      if (previewID.current === id) previewID.current = '';
      urls.forEach((url) => URL.revokeObjectURL(url));
    };
  }, [device, generation]);

  async function perform(path: string, payload: unknown, done?: () => void) {
    if (lock.current) return;
    lock.current = true; setBusy(true); setError('');
    try { await api(path, json('POST', payload)); done?.(); }
    catch (e) { setError((e as Error).message); }
    finally { setBusy(false); lock.current = false; }
  }
  const recordingActive=!!onInsert&&recording&&!current&&actions.length<100;
  const controllable = !!session && current?.state === 'pending' && !current.busy && !busy && !!frame && !ended;
  function sendControl(value: {kind:'tap'|'swipe'|'text';x?:number;y?:number;endX?:number;endY?:number;duration?:number;text?:string}, source: Frame) {
    if ((!controllable && !recordingActive) || busy || ended) return;
    const latest = renderFrame.current;
    if (!latest || latest.geometry !== source.geometry || latest.rotation !== source.rotation) { setError('画面已旋转，请重新操作。'); return; }
    if(recordingActive&&value.kind!=='text'&&value.x!==undefined&&value.y!==undefined){
      const [width,height]=source.geometry.split('x').map(Number);
      const step:RecordedGesture={...value,kind:value.kind,x:value.x,y:value.y,orientation:width>height?'landscape':'portrait',at:Date.now()};
      void perform(root(device)+'/'+session+'/gesture',{...value,frameId:source.id},()=>{
        setActions(prev=>[...prev,step]);
      });
      return;
    }
    if(!current)return;
    void perform(`/interventions/${current.id}/control`, { ...value, previewId: session, frameId: source.id });
  }
  function locate(e: PointerEvent<HTMLDivElement>): Point {
    const box = e.currentTarget.getBoundingClientRect();
    if (!box.width || !box.height) return { x: 0, y: 0 };
    const bound = (n: number) => Math.min(1, Math.max(0, n));
    return { x: bound((e.clientX - box.left) / box.width), y: bound((e.clientY - box.top) / box.height) };
  }
  function imageCanvas() {
    const loaded = image.current;
    if (!loaded?.complete || !loaded.naturalWidth) throw new Error('画面还未加载');
    const canvas = document.createElement('canvas');
    canvas.width = loaded.naturalWidth; canvas.height = loaded.naturalHeight;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new Error('浏览器无法截取画面');
    ctx.drawImage(loaded, 0, 0);
    return { canvas, ctx };
  }
  function showCrop(source: HTMLCanvasElement, from: Point, to: Point) {
    const x = Math.floor(Math.min(from.x, to.x) * source.width);
    const y = Math.floor(Math.min(from.y, to.y) * source.height);
    const w = Math.min(source.width - x, Math.ceil(Math.abs(from.x - to.x) * source.width));
    const h = Math.min(source.height - y, Math.ceil(Math.abs(from.y - to.y) * source.height));
    if (w < 10 || h < 10) throw new Error('请框选完整二维码');
    const crop = document.createElement('canvas');
    const border = Math.ceil(Math.max(w, h) * 0.1);
    crop.width = w + 2 * border; crop.height = h + 2 * border;
    const ctx = crop.getContext('2d');
    if (!ctx) throw new Error('浏览器无法截取画面');
    ctx.fillStyle = 'white'; ctx.fillRect(0, 0, crop.width, crop.height);
    ctx.drawImage(source, x, y, w, h, border, border, w, h);
    setQR(crop.toDataURL('image/png'));
  }
  async function findQR() {
    setError('');
    try {
      const { canvas, ctx } = imageCanvas();
      const { default: locate } = await import('jsqr');
      const pixels = ctx.getImageData(0, 0, canvas.width, canvas.height);
      const match = locate(pixels.data, canvas.width, canvas.height);
      if (!match) throw new Error('未识别到二维码，请手动框选。');
      const { topLeftCorner, topRightCorner, bottomLeftCorner, bottomRightCorner } = match.location;
      const corners = [topLeftCorner, topRightCorner, bottomLeftCorner, bottomRightCorner];
      showCrop(canvas, { x: Math.max(0, Math.min(...corners.map((p) => p.x)) / canvas.width), y: Math.max(0, Math.min(...corners.map((p) => p.y)) / canvas.height) },
        { x: Math.min(1, Math.max(...corners.map((p) => p.x)) / canvas.width), y: Math.min(1, Math.max(...corners.map((p) => p.y)) / canvas.height) });
    } catch (e) { setError((e as Error).message); }
  }
  function pointerDown(e: PointerEvent<HTMLDivElement>) {
    if (!e.isPrimary || e.button !== 0 || !frame || (!selecting && !controllable && !recordingActive)) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    const point = locate(e);
    if (selecting) {
      try {
        gesture.current = { request:currentID,session,pointer:e.pointerId,point, frame, at: performance.now(), snapshot: imageCanvas().canvas };
        setCrop({ from: point, to: point });
      } catch (e) { setError((e as Error).message); }
    } else gesture.current = { request:currentID,session,pointer:e.pointerId,point, frame, at: performance.now() };
  }
  function pointerUp(e: PointerEvent<HTMLDivElement>) {
    const start = gesture.current;
    if (!start || start.pointer!==e.pointerId) return;
    gesture.current = null; setCrop(undefined);
    if(start.request!==currentID || start.session!==session || selecting!==!!start.snapshot)return;
    const end = locate(e);
    if (selecting) {
      setSelecting(false);
      try { if (start.snapshot) showCrop(start.snapshot, start.point, end); setError(''); }
      catch (e) { setError((e as Error).message); }
    } else if (Math.hypot(end.x - start.point.x, end.y - start.point.y) < 0.025) {
      sendControl({ kind: 'tap', ...start.point }, start.frame);
    } else {
      sendControl({ kind: 'swipe', ...start.point, endX: end.x, endY: end.y, duration: Math.round(Math.max(100, Math.min(1200, performance.now() - start.at))) }, start.frame);
    }
  }
  const last = data?.recent;
  return <Modal title={`${name} · 实机画面`} open onCancel={dismiss} footer={null} width={790}>
    <Flex vertical gap="middle">
      {notice && <Alert type={ended ? 'warning' : 'info'} title={notice} action={ended && <Button onClick={() => retry((n) => n + 1)}>重新连接</Button>} />}
      {error && <Alert type="error" title={error} closable onClose={() => setError('')} />}
      {current && <Flex vertical gap="small">
        <Alert type={current.result || current.delivery === 'failed' ? 'warning' : 'info'} title={current.prompt || status(current.state)}
          description={`${remaining(current)}${current.result ? ` · ${current.result}` : ''}${current.delivery === 'failed' ? ' · 通知未送达' : ''}`} />
        {current.state === 'pending' && <Space wrap>
          {current.mode === 'code' && <Space.Compact>
            <Input.Password aria-label="验证码" placeholder="验证码" autoComplete="off" value={code} maxLength={32} onChange={(e) => setCode(e.target.value)} />
            <Button type="primary" disabled={!/^[A-Za-z0-9]{1,32}$/.test(code) || busy || current.busy}
              onClick={() => { void perform(`/interventions/${current.id}/resolve`, { action: 'code', code }, () => setCode('')); }}>提交验证码</Button>
          </Space.Compact>}
          <Button disabled={busy || current.busy} onClick={() => { void perform(`/interventions/${current.id}/resolve`, { action: 'continue' }); }}>已在设备处理，继续</Button>
        </Space>}
      </Flex>}
      {!current && last && <Tag color={last.state === 'applied' ? 'green' : 'default'}>{status(last.state)}{last.result ? ` · ${last.result}` : ''}</Tag>}
      {data?.qr && <Space wrap><Button onClick={() => setQR(`/api/v1/interventions/${data.qr!.id}/image`)}>查看流程推送的二维码</Button>
        {data.qr.delivery === 'failed' && <Tag color="orange">通知未送达</Tag>}</Space>}
      {onInsert&&<Flex vertical gap={6}>
        <Space wrap>
          <Button danger={recording} disabled={busy||!!current||!frame||ended} onClick={()=>{gesture.current=null;setRecording(!recording);}}>
            {recording?'暂停操作录制':'录制点击和滑动'}
          </Button>
          <Button disabled={busy||!actions.length} onClick={()=>setActions(a=>a.slice(0,-1))}>移除末步</Button>
          <Button type="primary" disabled={busy||!actions.length} onClick={()=>onInsert(actions)}>插入画布（{actions.length}）</Button>
        </Space>
        {actions.length>0&&<details><summary>已记录 {actions.length} / 100 步</summary>
          <div style={{maxHeight:130,overflow:'auto'}}>{actions.map((a,i)=><div key={i}>
            {i+1} · {a.kind==='tap'?'点击':'滑动'} ({Math.round(a.x*100)}%, {Math.round(a.y*100)}%)
          </div>)}</div>
        </details>}
        {recording&&<Alert type="warning" title={actions.length>=100?'已达 100 步，请先插入画布':current?'人工接管期间暂停记录':'点击或滑动会直接操作真机，仅记录设备确认的动作。移除记录不会撤销设备操作。'}/>}
      </Flex>}
      <PreviewTimeline image={frame?image.current:null} actions={actions} events={events}/>
      {frame && <Flex vertical align="center" gap="small">
        <Typography.Text type="secondary">{selecting ? '拖动框选完整的二维码' : recordingActive ? '操作录制中' : controllable ? '可点击或拖动滑动；文字将输入设备当前焦点。' : '只读预览；流程等待人工处理时可接管。'}</Typography.Text>
        <div style={{ display: 'inline-block', maxWidth: '100%', position: 'relative', touchAction: 'none', lineHeight: 0, cursor: selecting ? 'crosshair' : controllable || recordingActive ? 'pointer' : 'default' }}
          onPointerDown={pointerDown} onPointerUp={pointerUp} onPointerCancel={() => { gesture.current = null; setCrop(undefined); }}
          onPointerMove={(e) => { if (selecting && gesture.current) setCrop({ from: gesture.current.point, to: locate(e) }); }}>
          <img ref={image} src={frame.src} alt="Android 实机画面" draggable={false} style={{ maxWidth: '100%', maxHeight: '54dvh', userSelect: 'none', display: 'block' }} />
          {crop && <span style={{ pointerEvents: 'none', position: 'absolute', border: '2px solid #1677ff', background: '#1677ff38',
            left: `${Math.min(crop.from.x, crop.to.x) * 100}%`, top: `${Math.min(crop.from.y, crop.to.y) * 100}%`,
            width: `${Math.abs(crop.from.x - crop.to.x) * 100}%`, height: `${Math.abs(crop.from.y - crop.to.y) * 100}%` }} />}
        </div>
        <Space wrap><Button onClick={() => { void findQR(); }}>识别二维码</Button><Button onClick={() => setSelecting(!selecting)}>{selecting ? '取消框选' : '框选二维码'}</Button></Space>
        {controllable && <Space.Compact>
          <Input value={text} maxLength={128} onChange={(e) => setText(e.target.value)} aria-label="设备输入文本" placeholder="输入到设备当前焦点" autoComplete="off" />
          <Button disabled={!text} onClick={() => { sendControl({ kind: 'text', text }, frame); setText(''); }}>发送</Button>
        </Space.Compact>}
      </Flex>}
    </Flex>
    <Modal open={discard} title="放弃尚未插入的操作记录？" okText="放弃并关闭" cancelText="继续编辑" onOk={close} onCancel={()=>setDiscard(false)} />
    <Modal title="扫码登录" open={!!qr} onCancel={() => setQR('')} footer={null} destroyOnHidden>
      {qr && <img src={qr} alt="登录二维码" onError={() => { setQR(''); setError('二维码已失效，请重新获取。'); }} style={{ display: 'block', margin: '0 auto', width: 'min(100%, 400px)', imageRendering: 'pixelated' }} />}
    </Modal>
  </Modal>;
}