import {Button,Flex,Input,Typography} from 'antd';
import {useEffect,useState} from 'react';
import type {OCRRule} from './ocrPreview';

export default function OCRPreviewPanel({rules,fallback}:{rules:OCRRule[];fallback?:string}){
  const [text,setText]=useState('');
  const [request,setRequest]=useState('');
  const [result,setResult]=useState<{error?:string;indices?:number[]}>({});
  const samples=text.split(/\r?\n/);
  const key=JSON.stringify({samples,rules,fallback});
  const active=request===key;
  useEffect(()=>{
    if(!active)return;
    let worker:Worker;
    try {
      worker=new Worker(new URL('./ocrPreview.worker.ts',import.meta.url));
    } catch {
      setResult({error:'无法启动条件测试线程'});
      return;
    }
    const timer=setTimeout(()=>{worker.terminate();setResult({error:'条件测试超时，请简化正则或减少样本'});},1500);
    const finish=(value:typeof result)=>{
      clearTimeout(timer);
      worker.terminate();
      setResult(value);
    };
    worker.onmessage=e=>finish(e.data);
    worker.onerror=()=>finish({error:'无法加载条件测试线程'});
    worker.postMessage(JSON.parse(request));
    return ()=>{clearTimeout(timer);worker.terminate();};
  },[active,request]);
  const busy=active&&!result.error&&!result.indices;
  return <details>
    <summary>测试 OCR 分支</summary>
    <Flex vertical gap={6}>
      <Typography.Text type="secondary">每行一条样本，最多 50 条。正则使用浏览器语法，与手机端可能有差异。</Typography.Text>
      <Input.TextArea aria-label="OCR 样本" maxLength={8192} rows={3} value={text}
        onChange={e=>{setText(e.target.value);setRequest('');}}/>
      <Button loading={busy} disabled={!text||samples.length>50} onClick={()=>{
        if(active){setRequest('');return;}
        setResult({});setRequest(key);
      }}>{active&&!busy?'清除结果':'测试匹配'}</Button>
      {active&&<div aria-live="polite">
        {result.error&&<Typography.Text type="danger">{result.error}</Typography.Text>}
        {result.indices?.map((i,row)=><div key={row}>第 {row+1} 行 · {i<0?'默认分支':'Case '+(i+1)} → {(i<0?fallback:rules[i]?.target)||'未连接'}</div>)}
      </div>}
    </Flex>
  </details>;
}
