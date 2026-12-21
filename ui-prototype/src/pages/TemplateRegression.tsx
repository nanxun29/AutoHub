import { Alert, Button, Flex, Modal, Tag, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';

// Keep bitmap decoding, candidate scans and ranking off the editor thread.
const source = `
async function pixels(file){
  const image=await createImageBitmap(file);
  try{
    const {width:w,height:h}=image;
    if(w*h>12000000)throw Error('截图或模板超过 1200 万像素');
    const ctx=new OffscreenCanvas(w,h).getContext('2d',{willReadFrequently:true});
    ctx.drawImage(image,0,0);
    return {w,h,data:ctx.getImageData(0,0,w,h).data};
  }finally{image.close()}
}
function match(a,b,roi){
  const [left,top,width,height]=roi?.length===4?roi:[0,0,a.w,a.h];
  const x0=Math.max(0,left),y0=Math.max(0,top);
  const x1=Math.min(a.w,left+width)-b.w,y1=Math.min(a.h,top+height)-b.h;
  if(x1<x0||y1<y0)return;
  const samples=[];
  const stride=Math.max(1,Math.floor(Math.sqrt(b.w*b.h/192)));
  for(let y=0;y<b.h;y+=stride)for(let x=0;x<b.w;x+=stride){
    const j=4*(b.w*y+x);
    if(b.data[j+3]>127)samples.push([4*(a.w*y+x),b.data[j],b.data[j+1],b.data[j+2]]);
  }
  if(!samples.length)return;
  samples.sort((p,q)=>Math.abs(q[1]-q[3])-Math.abs(p[1]-p[3]));
  const data=a.data;
  let best=Infinity,bx=0,by=0;
  function score(x,y){
    const base=(y*a.w+x)*4;
    let error=0;
    for(let i=0;i<samples.length;i++){
      const s=samples[i],k=base+s[0];
      error+=Math.abs(data[k]-s[1])+Math.abs(data[k+1]-s[2])+Math.abs(data[k+2]-s[3]);
      if(error>=best)return;
    }
    best=error;bx=x;by=y;
  }
  const step=Math.max(1,Math.ceil(Math.sqrt((x1-x0)*(y1-y0)/250000)));
  for(let y=y0;y<=y1;y+=step)for(let x=x0;x<=x1;x+=step)score(x,y);
  const cx=bx,cy=by;
  for(let y=Math.max(y0,cy-step);y<=Math.min(y1,cy+step);y++)
    for(let x=Math.max(x0,cx-step);x<=Math.min(x1,cx+step);x++)score(x,y);
  return {score:1-best/(765*samples.length),x:bx/a.w,y:by/a.h,w:b.w/a.w,h:b.h/a.h};
}
onmessage=async({data:{files,templates,roi}})=>{
  try{
    const list=[];
    let count=0;
    for(const t of templates){
      const img=await pixels(t.blob);
      count+=img.w*img.h;
      if(count>16000000)throw Error('模板总像素过多，请分批比较');
      list.push({name:t.name,img});
    }
    for(let i=0;i<files.length;i++){
      const screen=await pixels(files[i]);
      let best;
      for(const t of list){
        const hit=match(screen,t.img,roi);
        if(hit&&(!best||hit.score>best.score))best={...hit,name:t.name};
      }
      postMessage({index:i,hit:best});
    }
    postMessage({done:true});
  }catch(e){postMessage({error:e.message||'无法解析图片'})}
};`;

type Hit={name:string;score:number;x:number;y:number;w:number;h:number};
type Result={url:string;file:string;hit?:Hit;expected:boolean};
export default function TemplateRegression({templates,threshold,roi}:{templates:{name:string;url:string}[];threshold:number;roi?:number[]}){
  const [open,setOpen]=useState(false);
  const [busy,setBusy]=useState(false);
  const [error,setError]=useState('');
  const [results,setResults]=useState<Result[]>([]);
  const worker=useRef<Worker|null>(null);
  const urls=useRef<string[]>([]);
  const fetcher=useRef<AbortController|null>(null);
  function dispose(){
    fetcher.current?.abort();worker.current?.terminate();worker.current=null;
    urls.current.forEach(url=>URL.revokeObjectURL(url));urls.current=[];
  }
  useEffect(()=>dispose,[]);
  async function run(files:File[]){
    dispose();setResults([]);setError('');
    if(!files.length)return;
    if(files.length>16||files.some(f=>f.size>12*1024*1024)){setError('每批最多 16 张截图，每张不超过 12 MB');return;}
    const ctrl=new AbortController();fetcher.current=ctrl;setBusy(true);
    const stop=(reason='')=>{if(!ctrl.signal.aborted){setBusy(false);setError(reason);worker.current?.terminate();worker.current=null;}};
    try{
      const list=[];
      for(const t of templates){
        const res=await fetch(t.url,{signal:ctrl.signal});
        if(!res.ok)throw Error('无法读取模板 '+t.name);
        list.push({name:t.name,blob:await res.blob()});
      }
      if(ctrl.signal.aborted)return;
      const url=URL.createObjectURL(new Blob([source],{type:'text/javascript'}));urls.current.push(url);
      const w=new Worker(url);worker.current=w;
      w.onerror=()=>stop('后台图片分析失败，请检查浏览器支持');
      w.onmessage=({data})=>{
        if(ctrl.signal.aborted)return;
        if(data.done||data.error){stop(data.error);return;}
        const file=files[data.index],url=URL.createObjectURL(file);urls.current.push(url);
        setResults(prev=>[...prev,{url,file:file.name,hit:data.hit,expected:true}]);
      };
      w.postMessage({files,templates:list,roi});
    }catch(err){stop(err instanceof Error?err.message:'读取图片失败')}
  }
  const ok=(r:Result)=>!!r.hit&&r.hit.score>=threshold;
  return <>
    <Button disabled={!templates.length} onClick={()=>setOpen(true)}>模板回归与命中预览</Button>
    <Modal open={open} title="模板回归" footer={null} onCancel={()=>{dispose();setOpen(false);setResults([]);setBusy(false);setError('')}}>
      <Flex vertical gap={12}>
        <Alert type="info" showIcon title="本地 RGB 采样估算，真机结果以设备识别引擎为准" description="请选择原分辨率截图。支持固定像素区域，不解析动态锚点。截图仅在当前窗口处理。"/>
        <input aria-label="选择回归截图" type="file" multiple accept="image/png,image/jpeg" disabled={busy} onChange={e=>{void run(Array.from(e.target.files??[]));e.target.value=''}}/>
        {busy&&<Button onClick={()=>{dispose();setResults([]);setBusy(false)}}>停止分析</Button>}
        {error&&<Alert type="error" title={error}/>}
        <Typography.Text>阈值 {threshold} · 符合预期 {results.filter(r=>ok(r)===r.expected).length} / {results.length}</Typography.Text>
        {results.map((r,i)=><div key={r.url}>
          <Tag color={ok(r)===r.expected?'green':'red'}>{ok(r)?'命中':'未命中'}</Tag>
          {r.file} · {r.hit?r.hit.name+' '+(r.hit.score*100).toFixed(1)+'%':'无可比较区域'}
          <label><input type="checkbox" checked={r.expected} onChange={()=>setResults(prev=>prev.map((v,j)=>j===i?{...v,expected:!v.expected}:v))}/>预期命中</label>
          <div style={{position:'relative'}}><img src={r.url} style={{display:'block',width:'100%'}} alt={r.file}/>
          {r.hit&&<div style={{position:'absolute',outline:'2px solid '+(ok(r)?'#00ce73':'#ff4d4f'),left:r.hit.x*100+'%',top:r.hit.y*100+'%',width:r.hit.w*100+'%',height:r.hit.h*100+'%'}}/>}</div>
        </div>)}
      </Flex>
    </Modal>
  </>;
}
