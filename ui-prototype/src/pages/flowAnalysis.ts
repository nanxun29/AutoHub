// Simulation is deliberately side-effect free. Device observations are supplied
// by the operator. It never evaluates JavaScript or calls network/device tools.
export type AnalysisNode = {
 id:string; label?:string; action:string; disabled?:boolean; recognition?:string;
 next?:string; nextBranches?:string[]; jumpBack?:string[]; errorJumpBack?:boolean; onError?:string; returnTo?:string; breakLoop?:boolean;
 loop?:{mode:string;limit?:number;body?:string};
 policy?:{mode:string;onMiss?:string;miss?:string;cases?:{target?:string}[]};
 saveAs?:string; variable?:{name:string;value?:string;op?:string};
 subflow?:{subflowId:string;inputs?:Record<string,string>};
};
type Finding = {id:string;level:'error'|'warning'|'info';text:string};
// Explicit stack keeps malformed imported graphs from exhausting the JS call stack.
function backEdges(adjacency:Map<string,string[]>) {
 const active=new Set<string>(), finished=new Set<string>();
 const result:{from:string;to:string}[]=[];
 for(const root of adjacency.keys()){
  if(finished.has(root)) continue;
  const stack=[{id:root,index:0}];
  active.add(root);
  while(stack.length){
   const frame=stack[stack.length-1];
   const next=adjacency.get(frame.id)?.[frame.index++];
   if(next===undefined){
    active.delete(frame.id);
    finished.add(frame.id);
    stack.pop();
   }else if(active.has(next)) result.push({from:frame.id,to:next});
   else if(!finished.has(next)&&adjacency.has(next)){
    active.add(next);
    stack.push({id:next,index:0});
   }
  }
 }
 return result;
}

export function inspectFlow(nodes: AnalysisNode[], entries: string[], flows?:SimulationFlow[]) {
 const byId = new Map(nodes.map(n=>[n.id,n]));
 const seen = new Set<string>();
 const findings:Finding[]=[];
 const byFlow=new Map(flows?.map(f=>[f.id,f]));
 const links=new Map(nodes.map(n=>[n.id,[n.next,...n.nextBranches??[],n.onError,n.loop?.body,n.policy?.onMiss,...(n.policy?.cases??[]).map(c=>c.target)].filter((x):x is string=>!!x)]));
 const stack=[...entries,...nodes.filter(n=>n.policy?.mode==='listener').map(n=>n.id)];
 while(stack.length){
   const id=stack.pop()!;
   if(seen.has(id))continue;
   seen.add(id);
   for(const target of links.get(id)??[])stack.push(target);
 }
 if(!entries.length)findings.push({id:'',level:'error',text:'没有任务入口'});
 for(const id of entries)if(!id||!byId.has(id))findings.push({id,level:'error',text:id?'找不到入口节点':'未设置入口节点'});
 for(const {from,to} of backEdges(links))findings.push({id:from,level:'error',text:'连线形成闭环，请使用循环节点 · '+to});
 const ids=new Set<string>();
 for(const n of nodes){
   const add=(level:Finding['level'],text:string)=>findings.push({id:n.id,level,text});
   if(!seen.has(n.id))add('warning','从当前画布的任务入口无法到达');
   if(!n.id.trim())add('error','节点标识为空');
   if(ids.has(n.id))add('error','节点标识重复');
   ids.add(n.id);
   for(const id of links.get(n.id)??[]){
     if(!byId.has(id))add('error','目标节点不存在 · '+id);
     else if(byId.get(id)?.policy?.mode==='listener')add('error','不能连入全局监听节点 · '+id);
   }
   if(n.returnTo&&!byId.get(n.returnTo)?.loop)add('error','本轮结束必须返回循环节点');
   if(n.disabled&&(n.loop||n.policy))add('error','循环与策略节点不支持临时禁用');
   if(n.disabled){add('info','此节点已禁用');continue;}
   if(n.action==='CallSubflow'&&flows&&n.subflow?.subflowId){
     const target=byFlow.get(n.subflow.subflowId);
     if(!target)add('error','找不到子流程 · '+n.subflow.subflowId);
     else if(!target.entry||!target.nodes.some(node=>node.id===target.entry))add('error','子流程缺少有效入口 · '+(target.name||target.id));
   }
   if(n.policy?.cases?.some(c=>!c.target))add('error','存在未连接的条件分支');
   if(n.loop && !n.loop.body)add('error','循环缺少循环体');
   if(n.loop && !n.loop.limit)add('warning','未限制循环次数，建议配置退出上限');
   if(n.action==='CallSubflow'&&!n.subflow?.subflowId)add('error','未选择要调用的子流程');
   if(n.recognition && n.recognition!=='DirectHit' && !n.onError && !n.policy)add('info','识别失败时没有专用处理分支');
 }
 return findings;
}

export type TracePoint = {scope:string;id:string};
export function traceForCanvas(trace:TracePoint[],scope:string) {
 const visits=new Map<string,number>();
 const links=new Map<string,Set<string>>();
 let previous:string|undefined;
 for(const point of trace){
   if(point.scope!==scope)continue;
   visits.set(point.id,(visits.get(point.id)??0)+1);
   if(previous!==undefined){
     const targets=links.get(previous)??new Set<string>();
     targets.add(point.id);
     links.set(previous,targets);
   }
   previous=point.id;
 }
 return {visits,links};
}

export type SimulationFlow = {id:string; name:string; entry:string; nodes:AnalysisNode[]};
export function simulateFlow(nodes:AnalysisNode[], entry:string, decisions:Record<string,string>, budget=500, subflows:SimulationFlow[]=[], root='') {
 const flows = new Map(subflows.map(f=>[f.id,f]));
 const index = (list:AnalysisNode[])=>new Map(list.map(n=>[n.id,n]));
 const maps = new Map(subflows.map(f=>[f.id,index(f.nodes)]));
 let byId=index(nodes);
 let scope=root;
 const returns:{depth:number;owner:string}[]=[];
 const stack:{scope:string;byId:typeof byId;next:string;error?:string;rounds:Map<string,number>}[]=[];
 budget=Math.min(5000,Math.max(1,Math.floor(budget)||500));
 const visits=new Map<string,number>();
 let rounds=new Map<string,number>();
 const trace:{scope:string;id:string;visit:number;result:string}[]=[];
 let id=entry;
 const stop=(reason:string,complete=false)=>({trace,reason,complete});
 if(!entry)return stop('请选择入口');
 const loopHandler=()=>{
   for(const loop of [...rounds.keys()].reverse()){
     const target=byId.get(loop)?.onError;
     if(target)return target;
     rounds.delete(loop);
   }
   return '';
 };
 const resume=(failure=false)=>{
   while(stack.length){
     const frame=stack.pop()!;
     scope=frame.scope;byId=frame.byId;rounds=frame.rounds;
     const target=failure?(frame.error||loopHandler()):frame.next;
     if(target)return target;
   }
   return '';
 };
 while(id || stack.length || returns.length){
  const returning=!id && returns.at(-1)?.depth===stack.length;
  if(returning)id=returns.pop()!.owner;
  if(!id){
    if(!stack.length)break;
    id=resume();continue;
  }
  if(trace.length>=budget)return stop('达到 '+budget+' 步安全上限');
  const node=byId.get(id);
  if(!node)return stop('找不到节点 '+id);
  const key=scope && scope!==root ? scope+'/'+id : id;
  const visit=(visits.get(key)??0)+1;
  visits.set(key,visit);
  const options=(decisions[key]??'').split(',').map(x=>x.trim());
  const choice=options[Math.min(visit-1,options.length-1)]||'hit';
  const mark=(result:string)=>trace.push({scope,id,visit,result});
  const finishRound=()=>{
    if(!node.returnTo || !node.breakLoop)return node.returnTo??'';
    rounds.delete(node.returnTo);
    return byId.get(node.returnTo)?.next??'';
  };
  if(node.disabled){mark('已跳过');id=node.next??finishRound();continue;}
  if(choice==='error'){
    mark('模拟异常');
    if(node.onError && node.errorJumpBack) returns.push({depth:stack.length,owner:id});
    id=node.onError||loopHandler()||resume(true);
    if(!id)return stop('异常未处理');
    continue;
  }
  if(node.loop){
    const round=rounds.get(id)??0;
    if((node.loop.limit!=null && round>=node.loop.limit) || (node.loop.mode!=='count'&&choice==='exit')){
      rounds.delete(id);mark('退出循环');id=node.next??'';continue;
    }
    if(!node.loop.body)return stop('循环缺少入口');
    rounds.set(id,round+1);mark('第 '+(round+1)+' 轮');id=node.loop.body;continue;
  }
  if(choice==='miss'){
    mark('模拟未命中');
    if(node.policy?.miss==='skip'){id=node.next??finishRound();continue;}
    const target=node.policy?.onMiss||node.onError||loopHandler()||resume(true);
    if(!target)return stop('未命中且没有后续分支');
    id=target;continue;
  }
  if(node.action==='StopTask'){mark('停止');return stop('到达停止节点',true);}
  const branches=node.policy?.cases?.length?node.policy.cases.map(x=>x.target):[node.next,...node.nextBranches??[]];
  const index=choice==='hit'?0:Number(choice)-1;
  if(!Number.isInteger(index)||index<0||index>=branches.length)return stop('无效分支编号 · '+node.id);
  if(branches[index] && node.jumpBack?.includes(branches[index]!)) returns.push({depth:stack.length,owner:id});
  if(!returning && node.action==='CallSubflow'){
    const child=flows.get(node.subflow?.subflowId??'');
    if(!child?.entry)return stop('子流程不存在或未设置入口 · '+node.id);
    if(scope===child.id||stack.some(f=>f.scope===child.id))return stop('子流程循环调用 · '+child.name);
    if(stack.length>=5)return stop('子流程超过 5 层');
    mark('进入 '+child.name);
    stack.push({scope,byId,next:branches[index]||finishRound(),error:node.onError,rounds});
    rounds=new Map();scope=child.id;byId=maps.get(scope)!;id=child.entry;
    continue;
  }
  mark(returning?'返回分支列表':node.policy?.cases?.length||branches.length>1?'分支 '+(index+1):'模拟成功');
  id=branches[index]??finishRound();
 }
 return id?stop('达到 '+budget+' 步安全上限'):stop('路径结束',true);
}
