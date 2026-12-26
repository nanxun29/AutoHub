import {Alert,Button,Collapse,Flex,Input,InputNumber,Modal,Pagination,Select,Space,Tag,Typography} from 'antd';
import {useMemo,useState} from 'react';
import {inspectFlow,simulateFlow,type AnalysisNode,type SimulationFlow,type TracePoint} from './flowAnalysis';

export default function FlowAnalysisPanel({nodes,entries,close,locate,subflows,root,highlight}:{
  highlight:(trace:TracePoint[])=>void;nodes:AnalysisNode[];entries:string[];close:()=>void;locate:(id:string,scope:string)=>void;subflows:SimulationFlow[];root:string;
}){
 const [entry,setEntry]=useState(entries[0]??nodes[0]?.id);
 const [choices,setChoices]=useState<Record<string,string>>({});
 const [filter,setFilter]=useState('');
 const [budget,setBudget]=useState(500);
 const [page,setPage]=useState(1);
 const [result,setResult]=useState<ReturnType<typeof simulateFlow>>();
 const [severity,setSeverity]=useState('all');
 const [issuePage,setIssuePage]=useState(1);
 const findings=useMemo(()=>inspectFlow(nodes,entries,subflows),[nodes,entries,subflows]);
 const filtered=findings.filter(f=>severity==='all'||f.level===severity);
 const issueSize=12;
 const names=new Map(nodes.map(n=>[n.id,n.label||n.id]));
 const allNodes=[...nodes.map(n=>({n,scope:root,key:n.id})),...subflows.filter(f=>f.id!==root).flatMap(f=>f.nodes.map(n=>({n,scope:f.id,key:f.id+'/'+n.id})))];
 const label=(id:string,scope:string)=>{
   if(scope===root)return names.get(id)??id;
   const flow=subflows.find(f=>f.id===scope);
   return (flow?.name??scope)+' / '+(flow?.nodes.find(n=>n.id===id)?.label||id);
 };
 const link=(id:string,scope=root)=><Button type="link" size="small" disabled={scope===root&&!names.has(id)} onClick={()=>{close();locate(id,scope);}}>{label(id,scope)}</Button>;
 const variables=nodes.filter(n=>n.variable||n.saveAs||n.subflow?.inputs);
 return <Modal open title="检查与模拟当前画布" width={720} footer={null} onCancel={close}>
  <Flex vertical gap={12}>
   <Typography.Text type="secondary" style={{ fontSize: 12 }}>
     仅推演连线路径（默认识别成功、取首个分支、按子流程展开），不实际执行动作。
   </Typography.Text>
   <Collapse items={[
    {key:'issues',label:'静态检查 · '+findings.length+' 项',children:findings.length?<Flex vertical gap={6}>
      <Space wrap>{Object.entries({all:'全部',error:'错误',warning:'警告',info:'建议'}).map(([level,name])=>
        <Button key={level} size="small" type={severity===level?'primary':'default'} onClick={()=>{setSeverity(level);setIssuePage(1);}}>
          {name} {level==='all'?findings.length:findings.filter(f=>f.level===level).length}
        </Button>)}</Space>
      {filtered.slice((issuePage-1)*issueSize,issuePage*issueSize).map((f,i)=>
        <div key={i}><Tag color={f.level}>{f.level==='error'?'错误':f.level==='warning'?'警告':'建议'}</Tag>{f.id&&link(f.id)} {f.text}</div>)}
      {!filtered.length&&<Typography.Text type="secondary">当前级别没有问题</Typography.Text>}
      <Pagination size="small" hideOnSinglePage showSizeChanger={false} current={issuePage} onChange={setIssuePage} total={filtered.length} pageSize={issueSize}/>
    </Flex>:'没有发现连接问题'},
    {key:'vars',label:'变量写入与子流程入参 · '+variables.length,children:variables.length?variables.map(n=>
      <div key={n.id}>{link(n.id)}{n.variable?.name??n.saveAs} {Object.keys(n.subflow?.inputs??{}).join('、')}</div>):'未配置变量写入或子流程入参'},
    {key:'inputs',label:'设置模拟分支',children:<Flex vertical gap={8}>
      <Typography.Text type="secondary">填写 hit 命中、miss 未命中、error 异常、exit 退出条件循环，或从 1 开始的分支编号。用英文逗号设置多次经过时的结果。</Typography.Text>
      <Input allowClear placeholder="查找节点" value={filter} onChange={e=>setFilter(e.target.value)}/>
      <div style={{maxHeight:180,overflow:'auto'}}>{allNodes.filter(({n,scope})=>(label(n.id,scope)+n.id).includes(filter)).map(({n,scope,key})=>
       <Flex align="center" key={key} justify="space-between">{link(n.id,scope)}
        <Input style={{maxWidth:'48%'}} aria-label={key+' 模拟分支'} placeholder="hit" value={choices[key]??''} onChange={e=>{setChoices({...choices,[key]:e.target.value});setResult(undefined);}} />
       </Flex>)}</div>
    </Flex>}
   ]}/>
   <Space wrap>
    <Select showSearch optionFilterProp="label" value={entry} style={{width:240}} onChange={id=>{setEntry(id);setResult(undefined);}}
      options={nodes.map(n=>({value:n.id,label:(entries.includes(n.id)?'入口 · ':'')+names.get(n.id)}))}/>
    <InputNumber aria-label="模拟步数上限" min={1} max={5000} precision={0} value={budget} onChange={v=>{setBudget(v||500);setResult(undefined);}} suffix="步" />
    <Button type="primary" disabled={!entry} onClick={()=>{setPage(1);setResult(simulateFlow(nodes,entry,choices,budget,subflows,root));}}>模拟路径</Button>
   </Space>
   {result && <><Alert type={result.complete?'success':'warning'} title={'模拟 '+result.trace.length+' 步 · '+result.reason}/>
    <Button disabled={!result.trace.length} onClick={()=>{highlight(result.trace);close();}}>在画布高亮路径</Button>
    <div style={{maxHeight:'28vh',overflow:'auto'}}>{result.trace.slice((page-1)*50,page*50).map((step,i)=><div key={i}>{(page-1)*50+i+1}. {link(step.id,step.scope)} {step.result}</div>)}</div><Pagination hideOnSinglePage current={page} onChange={setPage} pageSize={50} showSizeChanger={false} total={result.trace.length} /></>}
  </Flex>
 </Modal>;
}
