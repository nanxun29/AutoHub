import {Alert,Button,Card,Flex,Input,Segmented,Select,Table,Tag,Typography} from 'antd';
import {useState,useEffect} from 'react';
import {api,displayTime,statusLabel,type Device} from '../../api';

type Item={id:string;scope:string;status:string;detail:string;at:string;hasImage:boolean};
const labels:Record<string,string>={...statusLabel,pending:'待回执',acknowledged:'已回执',completed:'已完成',paused:'已暂停',canceling:'取消中',canceled:'已取消',success:'成功',ok:'成功'};
const groups=[{value:'events',label:'执行事件'},{value:'commands',label:'设备命令'},{value:'agent',label:'AI 后台任务'},{value:'runs',label:'执行证据'}];
export default function ActivityCenter({devices,openRun,openEditor,openDevice}:{devices:Device[];openRun:(id:string)=>void;openEditor:(id:string)=>void;openDevice:(id:string)=>void}){
  const [kind,setKind]=useState('events'),[filter,setFilter]=useState(''),[status,setStatus]=useState<string>();
  const [items,setItems]=useState<Item[]>([]),[error,setError]=useState(''),[loading,setLoading]=useState(false);
  const [refresh,setRefresh]=useState(0);
  useEffect(()=>{
    const ctrl=new AbortController();
    setLoading(true);setError('');setItems([]);
    void api<Item[]>('/activity?kind='+kind,{signal:ctrl.signal}).then(data=>{
      if(!ctrl.signal.aborted)setItems(data)
    }).catch(err=>{if(!ctrl.signal.aborted)setError(err.message)}).finally(()=>{if(!ctrl.signal.aborted)setLoading(false)});
    return ()=>ctrl.abort();
  },[kind,refresh]);
  const name=(r:Item)=>kind==='agent'?r.scope:devices.find(d=>d.id===r.scope)?.name||r.scope;
  const rows=items.filter(r=>(!status||r.status===status)&&[name(r),r.scope,r.id,r.detail].join(' ').toLowerCase().includes(filter.trim().toLowerCase()));
  return <Card title="事件中心" extra={<Button loading={loading} onClick={()=>setRefresh(n=>n+1)}>刷新</Button>}>
    <Flex vertical gap="middle">
      <Flex wrap gap={8} align="center">
        <div style={{ overflowX: 'auto', maxWidth: '100%' }}>
          <Segmented options={groups} value={kind} onChange={v=>{setKind(String(v));setItems([]);setStatus(undefined);setFilter('')}}/>
        </div>
        <Select placeholder="全部状态" allowClear value={status} style={{minWidth:132}} onChange={setStatus} options={[...new Set(items.map(r=>r.status))].map(value=>({value,label:labels[value]||value}))}/>
        <Input.Search style={{maxWidth:240}} value={filter} allowClear onChange={e=>setFilter(e.target.value)} placeholder="在最近 150 条中查找"/>
      </Flex>
      {error?<Alert type="error" title={error}/>:<Table<Item> loading={loading} size="small" scroll={{x:660}} pagination={{pageSize:8,showSizeChanger:false,hideOnSinglePage:true}}
        rowKey="key" dataSource={rows.map((r,i)=>({...r,key:r.id+'-'+i}))} columns={[
          {title:'时间',width:165,render:(_,r)=>displayTime(r.at)},
          {title:kind==='agent'?'插件':'设备',width:130,ellipsis:true,render:(_,r)=>name(r)},
          {title:'状态',width:115,render:(_,r)=><Tag color={r.status==='failed'?'error':'default'}>{labels[r.status]||r.status}</Tag>},
          {title:'记录',render:(_,r)=><Typography.Text style={{overflowWrap:'anywhere'}} copyable={{text:r.id}}>{r.detail} {r.hasImage?'· 有失败截图':''}</Typography.Text>},
          {title:'操作',width:104,render:(_,r)=><Button type="link" size="small" onClick={()=>kind==='agent'?openEditor(r.scope):kind==='commands'?openDevice(r.scope):openRun(r.id)}>{kind==='agent'?'打开流程':kind==='commands'?'查看设备':'查看批次'}</Button>}
        ]}/>}
    </Flex>
  </Card>
}
