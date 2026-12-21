import {Alert, Button, Flex, Segmented, Slider, Space, Typography} from 'antd';
import {useEffect, useRef, useState} from 'react';

type Frame = {url:string;width:number;height:number};
type Pixel = {x:number;y:number;hex:string;rgb:string};
type View = '当前'|'分屏'|'差异';

function paint(source:CanvasImageSource,width:number,height:number) {
  const canvas=document.createElement('canvas');
  canvas.width=width;canvas.height=height;
  const ctx=canvas.getContext('2d',{willReadFrequently:true});
  if(!ctx)throw new Error('当前浏览器不支持像素读取');
  ctx.drawImage(source,0,0,width,height);
  return canvas;
}

export default function CaptureInspector({frame,image,layer}:{
  frame:Frame;image:HTMLImageElement|null;layer:HTMLCanvasElement|null;
}) {
  const [reference,setReference]=useState<HTMLCanvasElement>();
  const [view,setView]=useState<View>('当前');
  const [split,setSplit]=useState(50);
  const [gain,setGain]=useState(6);
  const [pixel,setPixel]=useState<Pixel>();
  const [error,setError]=useState('');
  const [difference,setDifference]=useState('');
  const [pip,setPip]=useState(false);
  const lens=useRef<HTMLCanvasElement>(null);
  const preview=useRef<HTMLVideoElement|null>(null);
  const feed=useRef<HTMLCanvasElement|null>(null);
  const [ready,setReady]=useState('');
  useEffect(()=>{
    setPixel(undefined);setError('');setReady('');
    if(!image)return;
    const loaded=()=>{if(image.naturalWidth && image.src===frame.url)setReady(frame.url);};
    image.addEventListener('load',loaded);
    if(image.complete)loaded();
    return ()=>image.removeEventListener('load',loaded);
  },[image,frame]);
  useEffect(()=>{
    if(!image||ready!==frame.url||!layer)return;
    const context=layer.getContext('2d');
    if(!context)return;
    setDifference('');
    const scale=Math.min(1,1600/Math.max(frame.width,frame.height));
    const w=layer.width=Math.max(1,Math.round(frame.width*scale));
    const h=layer.height=Math.max(1,Math.round(frame.height*scale));
    if(reference&&view==='分屏'){
      context.drawImage(reference,0,0,w,h);
      context.clearRect(w*split/100,0,w,h);
      context.fillStyle='#1677ff';
      context.fillRect(w*split/100,0,2,h);
    }else if(reference&&view==='差异'){
      context.drawImage(reference,0,0,w,h);
      const baseline=context.getImageData(0,0,w,h).data;
      context.drawImage(image,0,0,w,h);
      const delta=context.getImageData(0,0,w,h);
      let changed=0;
      for(let i=0;i<baseline.length;i+=4){
        const d=Math.max(Math.abs(delta.data[i]-baseline[i]),Math.abs(delta.data[i+1]-baseline[i+1]),Math.abs(delta.data[i+2]-baseline[i+2]));
        if(d>24)changed++;
        delta.data[i]=255;delta.data[i+1]=45;delta.data[i+2]=70;delta.data[i+3]=d>24?190:0;
      }
      context.putImageData(delta,0,0);
      setDifference('差异像素约 '+(100*changed/(w*h)).toFixed(2)+'%（按比例对齐，色差阈值 24）');
    }
    if(feed.current){
      const ctx=feed.current.getContext('2d');
      if(ctx){
        ctx.drawImage(image,0,0,feed.current.width,feed.current.height);
        ctx.drawImage(layer,0,0,feed.current.width,feed.current.height);
      }
    }
  },[image,ready,layer,frame,view,reference,split,pip]);
  useEffect(()=>{
    if(!image || !lens.current || ready!==frame.url)return;
    const canvas=lens.current;
    const ctx=canvas.getContext('2d',{willReadFrequently:true});
    const area=image.parentElement;
    if(!area||!ctx)return;
    let request=0;
    let point={x:0,y:0};
    const sample=(event:PointerEvent)=>{
      const box=image.getBoundingClientRect();
      point={x:Math.max(0,Math.min(frame.width-1,Math.floor((event.clientX-box.left)*frame.width/box.width))),
        y:Math.max(0,Math.min(frame.height-1,Math.floor((event.clientY-box.top)*frame.height/box.height)))};
      if(request)return;
      request=requestAnimationFrame(()=>{
        request=0;
        const {x,y}=point;
        ctx.imageSmoothingEnabled=false;
        ctx.clearRect(0,0,96,96);
        ctx.drawImage(image,48-(x+.5)*gain,48-(y+.5)*gain,frame.width*gain,frame.height*gain);
        const rgb=Array.from(ctx.getImageData(48,48,1,1).data.slice(0,3));
        ctx.strokeStyle='white';ctx.lineWidth=2;ctx.strokeRect(48-gain/2,48-gain/2,gain,gain);
        ctx.strokeStyle='black';ctx.lineWidth=1;ctx.strokeRect(47-gain/2,47-gain/2,gain+2,gain+2);
        setPixel({x,y,hex:'#'+rgb.map(v=>v.toString(16).padStart(2,'0')).join('').toUpperCase(),rgb:rgb.join(', ')});
      });
    };
    area.addEventListener('pointermove',sample);area.addEventListener('pointerdown',sample);
    return ()=>{cancelAnimationFrame(request);area.removeEventListener('pointermove',sample);area.removeEventListener('pointerdown',sample);};
  },[image,frame,ready,gain]);
  function stopPreview(){
    const video=preview.current;
    if(!video)return;
    preview.current=null;
    if(video.srcObject instanceof MediaStream)video.srcObject.getTracks().forEach(track=>track.stop());
    video.pause();video.srcObject=null;feed.current=null;
  }
  useEffect(()=>()=>stopPreview(),[]);
  async function togglePreview(){
    try{
      if(preview.current){
        if(document.pictureInPictureElement===preview.current)await document.exitPictureInPicture();
        stopPreview();setPip(false);return;
      }
      if(!image||!layer)return;
      const canvas=paint(image,layer.width,layer.height);
      canvas.getContext('2d')?.drawImage(layer,0,0);
      const video=document.createElement('video');
      video.muted=true;video.playsInline=true;
      feed.current=canvas;preview.current=video;
      video.srcObject=canvas.captureStream(2);
      video.addEventListener('leavepictureinpicture',()=>{if(preview.current===video){stopPreview();setPip(false);}});
      await video.play();
      if(preview.current!==video)return;
      await video.requestPictureInPicture();
      setPip(true);
    }catch{stopPreview();setPip(false);setError('画中画不可用，请检查浏览器支持或权限');}
  }
  return <Flex vertical gap={6}>
    <Space wrap>
      <Button size="small" disabled={ready!==frame.url} onClick={()=>{
        if(image&&layer){setReference(paint(image,layer.width,layer.height));setView('当前');}
      }}>{reference?'替换基准图':'设为基准图'}</Button>
      {reference&&<>
        <Segmented<View> size="small" value={view} options={['当前','分屏','差异']} onChange={setView}/>
        <Button size="small" type="text" onClick={()=>{setReference(undefined);setView('当前');}}>清除基准</Button>
      </>}
      {document.pictureInPictureEnabled&&<Button size="small" disabled={ready!==frame.url} onClick={togglePreview}>{pip?'关闭画中画':'截图画中画'}</Button>}
    </Space>
    {reference&&view==='当前'&&<Typography.Text type="secondary">基准图已保留，可重新截图或上传另一张图片。</Typography.Text>}
    {view==='分屏'&&<Slider min={0} max={100} value={split} onChange={setSplit} aria-label="左侧基准占比"/>}
    {difference&&<Typography.Text>{difference}</Typography.Text>}
    {error&&<Alert type="warning" title={error} closable/>}
    <Flex align="center" gap={10}>
      <canvas ref={lens} width={96} height={96} aria-label="当前截图像素放大镜" style={{width:80,height:80,border:'1px solid #8885'}}/>
      <Flex vertical gap={4}>
        <Segmented<number> size="small" value={gain} onChange={setGain} options={[4,6,10].map(value=>({value,label:value+'×'}))}/>
        {pixel?<Space wrap>
          <Typography.Text copyable={{text:pixel.x+', '+pixel.y}}>({pixel.x}, {pixel.y})</Typography.Text>
          <span style={{width:16,height:16,display:'inline-block',background:pixel.hex,border:'1px solid #888'}}/>
          <Typography.Text copyable>{pixel.hex}</Typography.Text>
          <Typography.Text copyable>{'rgb('+pixel.rgb+')'}</Typography.Text>
        </Space>:<Typography.Text type="secondary">在当前截图上移动或触摸即可取色</Typography.Text>}
      </Flex>
    </Flex>
  </Flex>;
}
