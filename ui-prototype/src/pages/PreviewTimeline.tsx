import {Alert,Button,Flex,Slider,Space,Typography} from 'antd';
import {useEffect,useRef,useState} from 'react';
import type {RunEvent} from '../api';

export type RecordedGesture = {
  kind:'tap'|'swipe';x:number;y:number;endX?:number;endY?:number;duration?:number;
  at:number;orientation:'portrait'|'landscape';
};
type Moment = {at:number;label:string};
const seconds=(ms:number)=>(ms/1000).toFixed(1)+' 秒';

export default function PreviewTimeline({image,events,actions}:{
 image:HTMLImageElement|null;events:RunEvent[];actions:RecordedGesture[];
}) {
 const [active,setActive]=useState(false);
 const [media,setMedia]=useState('');
 const [error,setError]=useState('');
 const [duration,setDuration]=useState(0);
 const [time,setTime]=useState(0);
 const [moments,setMoments]=useState<Moment[]>([]);
 const start=useRef(0);
 const player=useRef<HTMLVideoElement>(null);
 const state=useRef<{recorder:MediaRecorder;stream:MediaStream;timer:number} | null>(null);
 const imageRef=useRef(image);
 imageRef.current=image;
 const marks=useRef(new Map<string,Moment>());
 const [saving,setSaving]=useState(false);
 function stop(dispose=false){
   const live=state.current;
   if(!live)return;
   if(dispose){live.recorder.onstop=null;live.recorder.ondataavailable=null;}
   else setSaving(true);
   clearInterval(live.timer);
   if(live.recorder.state!=='inactive')live.recorder.stop();
   live.stream.getTracks().forEach(track=>track.stop());
   if(!dispose)setActive(false);
 }
 useEffect(()=>()=>stop(true),[]);
 useEffect(()=>()=>{if(media)URL.revokeObjectURL(media);},[media]);
 useEffect(()=>{
   if(!active)return;
   for(const event of events){
     const at=Date.parse(event.createdAt)-start.current;
     if(at>=0 && Number.isFinite(at))marks.current.set('e'+event.sequence,{at,label:event.message});
   }
   for(const action of actions)if(action.at>=start.current){
     marks.current.set('g'+action.at,{at:action.at-start.current,label:action.kind==='tap'?'点击':'滑动'});
   }
 },[events,actions,active]);
 function record(){
   if(!image||!image.complete||!image.naturalWidth||state.current)return;
   setError('');
   let stream:MediaStream|undefined;
   try{
     const canvas=document.createElement('canvas');
     canvas.width=image.naturalWidth;canvas.height=image.naturalHeight;
     const ctx=canvas.getContext('2d');
     if(!ctx)throw Error('浏览器不支持画面采集');
     stream=canvas.captureStream(3);
     const recorder=new MediaRecorder(stream,{videoBitsPerSecond:900000});
     const chunks:Blob[]=[];
     let bytes=0;
     start.current=Date.now();marks.current.clear();
     setDuration(0);setTime(0);setMoments([]);
     const tick=()=>{
       const ms=Date.now()-start.current;
       setDuration(ms);
       if(ms>=300000){stop();return;}
       const next=imageRef.current;
       ctx.fillStyle='#111';ctx.fillRect(0,0,canvas.width,canvas.height);
       if(next?.complete&&next.naturalWidth){
         const scale=Math.min(canvas.width/next.naturalWidth,canvas.height/next.naturalHeight);
         const w=next.naturalWidth*scale,h=next.naturalHeight*scale;
         ctx.drawImage(next,(canvas.width-w)/2,(canvas.height-h)/2,w,h);
       }
     };
     recorder.ondataavailable=e=>{
       if(e.data.size){bytes+=e.data.size;chunks.push(e.data);}
       if(bytes>48*1024*1024&&recorder.state==='recording')stop();
     };
     recorder.onstop=()=>{
       state.current=null;setSaving(false);
       if(!bytes){setError('没有录到有效画面');return;}
       const ms=Date.now()-start.current;
       setDuration(ms);
       setMoments([...marks.current.values()].filter(m=>m.at<=ms).sort((a,b)=>a.at-b.at));
       setMedia(URL.createObjectURL(new Blob(chunks,{type:recorder.mimeType||'video/webm'})));
     };
     recorder.onerror=()=>{setError('录制中断，请检查浏览器支持');stop();};
     tick();recorder.start(1000);
     state.current={recorder,stream,timer:window.setInterval(tick,340)};
     setActive(true);
   }catch(e){
     stream?.getTracks().forEach(t=>t.stop());setError((e as Error).message);
   }
 }
 if(typeof MediaRecorder==='undefined'||!HTMLCanvasElement.prototype.captureStream)return null;
 return <Flex vertical gap={6}>
   <Space wrap>
    {!media&&<Button size="small" danger={active} loading={saving} disabled={!active&&!image}
      onClick={()=>active?stop():record()}>{active?'停止录制 · '+seconds(duration):'录制预览'}</Button>}
    {!media&&<Typography.Text type="secondary">仅录制当前预览，最长 5 分钟。关闭窗口后清除。</Typography.Text>}
    {media&&<>
      <Button size="small" href={media} download="AutoHub-preview">下载录像</Button>
      <Button size="small" onClick={()=>setMedia('')}>清除录像</Button>
    </>}
   </Space>
   {error&&<Alert type="warning" title={error}/>}
   {media&&<>
    <video ref={player} controls src={media} style={{maxWidth:'100%',maxHeight:'35vh'}} onTimeUpdate={e=>setTime(e.currentTarget.currentTime*1000)}/>
    <Slider min={0} max={duration} value={time} tooltip={{formatter:value=>seconds(value??0)}}
      onChange={v=>{if(player.current)player.current.currentTime=v/1000;setTime(v);}}/>
    <div style={{maxHeight:150,overflow:'auto'}}>{moments.map((m,i)=>
      <Button key={i} block type="text" style={{justifyContent:'start',overflow:'hidden'}} title={m.label}
        onClick={()=>{if(player.current)player.current.currentTime=m.at/1000;setTime(m.at);}}>
        {seconds(m.at)} · {m.label}
      </Button>)}</div>
   </>}
 </Flex>;
}
