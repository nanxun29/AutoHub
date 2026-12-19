import {Alert,Button,Collapse,Flex,Input,Modal,Select,Space,Tag,Typography} from 'antd';
import {useMemo,useState} from 'react';
import {inspectFlow,simulateFlow,type AnalysisNode} from './flowAnalysis';

export default function FlowAnalysisPanel({nodes,entries,close,locate}:{
  nodes:AnalysisNode[];entries:string[];close:()=>void;locate:(id:string)=>void;
}){
 const [entry,setEntry]=useState(entries[0]??nodes[0]?.id);
 const [choices,setChoices]=useState<Record<string,string>>({});
 const [filter,setFilter]=useState('');
 const [result,setResult]=useState<ReturnType<typeof simulateFlow>>();
 const findings=useMemo(()=>inspectFlow(nodes,entries),[nodes,entries]);
 const names=new Map(nodes.map(n=>[n.id,n.label||n.id]));
 const link=(id:string)=><Button type="link" size="small" disabled={!names.has(id)} onClick={()=>{close();locate(id);}}>{names.get(id)??id}</Button>;
 const variables=nodes.filter(n=>n.variable||n.saveAs||n.subflow?.inputs);
 return <Modal open title="检查与模拟当前画布" width={720} footer={null} onCancel={close}>
  <Flex vertical gap={12}>
   <Alert type="info" title="仅推演连线路径。默认识别成功、选择第一个分支，子流程视为成功。不会执行动作或验证真实业务结果。" />
   <Collapse items={[
    {key:'issues',label:'静态检查 · '+findings.length+' 项',children:findings.length?findings.map((f,i)=>
      <div key={i}><Tag color={f.level}>{f.level==='error'?'错误':f.level==='warning'?'警告':'建议'}</Tag>{link(f.id)} {f.text}</div>):'没有发现连接问题'},
    {key:'vars',label:'变量写入与子流程入参 · '+variables.length,children:variables.length?variables.map(n=>
      <div key={n.id}>{link(n.id)}{n.variable?.name??n.saveAs} {Object.keys(n.subflow?.inputs??{}).join('、')}</div>):'未配置变量写入或子流程入参'},
    {key:'inputs',label:'设置模拟分支',children:<Flex vertical gap={8}>
      <Typography.Text type="secondary">填写 hit 命中、miss 未命中、error 异常、exit 退出条件循环，或从 1 开始的分支编号。用英文逗号设置多次经过时的结果。</Typography.Text>
      <Input allowClear placeholder="查找节点" value={filter} onChange={e=>setFilter(e.target.value)}/>
      <div style={{maxHeight:180,overflow:'auto'}}>{nodes.filter(n=>((n.label??'')+n.id).includes(filter)).map(n=>
       <Flex align="center" key={n.id} justify="space-between">{link(n.id)}
        <Input style={{maxWidth:'48%'}} aria-label={n.id+' 模拟分支'} placeholder="hit" value={choices[n.id]??''} onChange={e=>{setChoices({...choices,[n.id]:e.target.value});setResult(undefined);}} />
       </Flex>)}</div>
    </Flex>}
   ]}/>
   <Space wrap>
    <Select showSearch optionFilterProp="label" value={entry} style={{width:240}} onChange={id=>{setEntry(id);setResult(undefined);}}
      options={nodes.map(n=>({value:n.id,label:(entries.includes(n.id)?'入口 · ':'')+names.get(n.id)}))}/>
    <Button type="primary" disabled={!entry} onClick={()=>setResult(simulateFlow(nodes,entry,choices))}>模拟路径</Button>
   </Space>
   {result && <><Alert type={result.complete?'success':'warning'} title={'模拟 '+result.trace.length+' 步 · '+result.reason}/>
    <div style={{maxHeight:'28vh',overflow:'auto'}}>{result.trace.map((step,i)=><div key={i}>{i+1}. {link(step.id)} {step.result}</div>)}</div></>}
  </Flex>
 </Modal>;
}
