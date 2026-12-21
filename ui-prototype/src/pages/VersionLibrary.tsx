import {Collapse,Card,App,Button,Drawer,Flex,Input,Modal,Popconfirm,Segmented,Tag,Typography} from 'antd';
import {useState} from 'react';
import {api,downloadFile,json,type Workspace} from '../api';

type Release=Workspace['versions'][number];
const path=(v:Release)=>'/plugins/'+encodeURIComponent(v.pluginId)+'/versions/'+encodeURIComponent(v.version);
export default function VersionLibrary({versions,refresh,openDraft}:{versions:Release[];refresh:()=>Promise<unknown>;openDraft:(id:string)=>void}){
  const {message}=App.useApp();
  const [open,setOpen]=useState(false),[shared,setShared]=useState('公共流程');
  const [query,setQuery]=useState(''),[target,setTarget]=useState<Release>(),[id,setId]=useState('');
  const [busy,setBusy]=useState(false);
  const rows=versions.filter(v=>(shared!=='公共流程'||v.shared)&&
    [v.pluginId,v.version,v.manifest.name,v.manifest.description].join(' ').toLowerCase().includes(query.trim().toLowerCase()));
  async function run(fn:()=>Promise<void>){
    if(busy)return;setBusy(true);
    try{await fn()}catch(e){void message.error(e instanceof Error?e.message:'操作失败')}finally{setBusy(false)}
  }
  return <>
    <Button onClick={()=>setOpen(true)}>版本与公共流程</Button>
    <Drawer title="版本与公共流程" open={open} onClose={()=>setOpen(false)} size={560}>
      <Flex vertical gap={14}>
        <Segmented options={['公共流程','全部版本']} value={shared} onChange={v=>setShared(String(v))}/>
        <Typography.Text type="secondary">仅本管理端可见。引用将复制指定版本及其资源，新版本不会自动同步。</Typography.Text>
        <Input.Search allowClear placeholder="名称、插件标识、版本或描述" value={query} onChange={e=>setQuery(e.target.value)}/>
        {!rows.length&&<Typography.Text>{query?'没有匹配的版本':shared==='公共流程'?'从「全部版本」选择版本并发布到公共流程。':'尚未发布插件版本。'}</Typography.Text>}
        {rows.map(v=>{
          const earlier=versions.find(other=>other.pluginId===v.pluginId&&Date.parse(other.createdAt)>0&&Date.parse(other.createdAt)<Date.parse(v.createdAt));
          const diff=earlier&&[...new Set([...earlier.manifest.tasks,...v.manifest.tasks].map(t=>t.id))].flatMap(key=>{
            const old=earlier.manifest.tasks.find(t=>t.id===key),now=v.manifest.tasks.find(t=>t.id===key);
            return !old?['新增 '+now?.name]:!now?['移除 '+old.name]:JSON.stringify(old)!==JSON.stringify(now)?['调整 '+now.name]:[];
          });
          return <Card key={path(v)} size="small" styles={{body:{display:'flex',flexDirection:'column',gap:10,overflowWrap:'anywhere'}}}>
            <Flex align="center" gap={8} wrap>
            <Typography.Text strong>{v.manifest.name} · v{v.version} </Typography.Text>
            <Tag color={v.shared?'blue':'default'}>{v.shared?'已公开':'私有'}</Tag></Flex>
            <div><Typography.Text type="secondary" copyable>{v.pluginId}</Typography.Text> · {new Date(v.createdAt).toLocaleString()}</div>
            <Typography.Paragraph style={{margin:0}} ellipsis={{rows:2,expandable:true}}>{v.manifest.description}</Typography.Paragraph>
            {earlier&&<Collapse size="small" items={[{key:'diff',label:'与 v'+earlier.version+' 的任务差异',
              children:diff?.length ? diff.map((line,i)=><div key={i}>{line}</div>) : '任务清单未变'}]} />}
            <Flex wrap gap={8}>
              {v.shared&&<Button disabled={busy} onClick={()=>{setTarget(v);setId('')}}>引用此版本</Button>}
              <Button disabled={busy} onClick={()=>void run(()=>downloadFile(path(v)+'/download',v.pluginId+'-'+v.version+'.zip'))}>下载 ZIP</Button>
              <Popconfirm title={v.shared?'撤回公开？已引用的副本不受影响。':'公开此版本及全部资源？请先确认没有敏感信息。'} onConfirm={()=>run(async()=>{
                await api(path(v)+'/sharing',json('PUT',{shared:!v.shared}));await refresh();
              })}><Button disabled={busy}>{v.shared?'撤回公开':'发布到公共流程'}</Button></Popconfirm>
            </Flex>
          </Card>
        })}
      </Flex>
    </Drawer>
    <Modal title={'引用 '+target?.pluginId+' @ '+target?.version} open={!!target} confirmLoading={busy} okText="创建独立草稿" okButtonProps={{disabled:!id.trim()}}
      onCancel={()=>setTarget(undefined)} onOk={()=>target&&run(async()=>{
        await api(path(target)+'/fork',json('POST',{id:id.trim()}));await refresh();setTarget(undefined);setOpen(false);openDraft(id.trim());
      })}>
      <Input placeholder="填写新的插件标识" value={id} onChange={e=>setId(e.target.value)}/>
    </Modal>
  </>;
}
