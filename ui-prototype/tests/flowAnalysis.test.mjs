import test from 'node:test';
import assert from 'node:assert/strict';
import {inspectFlow,simulateFlow,traceForCanvas} from '../src/pages/flowAnalysis.ts';
test('breaking a child loop resumes the parent and resets child counts',()=>{
 const nodes=[
  {id:'outer',loop:{mode:'count',body:'inner',limit:2},next:'end'},
  {id:'inner',loop:{mode:'count',body:'work',limit:3},next:'tail'},
  {id:'work',returnTo:'inner',onError:'break'},
  {id:'break',returnTo:'inner',breakLoop:true},
  {id:'tail',returnTo:'outer'},
  {id:'end',action:'StopTask'}
 ];
 const result=simulateFlow(nodes,'outer',{work:'hit,error,hit'});
 assert.equal(result.complete,true);
 assert.equal(result.trace.filter(x=>x.id==='work').length,5);
 assert.equal(result.trace.filter(x=>x.id==='tail').length,2);
});
test('unhandled inner failure reaches outer handler',()=>{
 const result=simulateFlow([
  {id:'outer',loop:{mode:'count',body:'inner',limit:1},onError:'recover'},
  {id:'inner',loop:{mode:'count',body:'work',limit:3}},
  {id:'work',returnTo:'inner'},
  {id:'recover',action:'StopTask'}
 ],'outer',{work:'error'});
 assert.equal(result.complete,true);
 assert.equal(result.trace.at(-1).id,'recover');
});
test('path highlights are scoped and include subflow continuations',()=>{
 const trace=[{id:'start',scope:''},{id:'start',scope:'nested'},{id:'inner',scope:'nested'},{id:'done',scope:''}];
 const root=traceForCanvas(trace,'');
 assert.equal(root.visits.get('start'),1);
 assert.equal(root.visits.has('inner'),false);
 assert.equal(root.links.get('start').has('done'),true);
 assert.equal(traceForCanvas(trace,'nested').links.get('start').has('inner'),true);
});
const flow=[
 {id:'loop',action:'DoNothing',loop:{mode:'count',body:'do',limit:2},next:'end'},
 {id:'do',action:'Click',returnTo:'loop',onError:'recover'},
 {id:'recover',action:'DoNothing',returnTo:'loop'},
 {id:'end',action:'StopTask'}
];
test('trace loops, recovery and bounded simulation',()=>{
 const result=simulateFlow(flow,'loop',{do:'error,hit'});
 assert.equal(result.complete,true);
 assert.deepEqual(result.trace.map(x=>x.id),['loop','do','recover','loop','do','loop','end']);
 assert.equal(simulateFlow(flow,'loop',{},3).complete,false);
 assert.deepEqual(inspectFlow(flow,['loop']),[]);
});
test('diagnostics report unreachable and dangling edges',()=>{
 const findings=inspectFlow([...flow,{id:'orphan',action:'Click',next:'missing'}],['loop']);
 assert.deepEqual(findings.map(x=>x.level),['warning','error']);
});

test('nested calls return naturally and inherit the nearest exception target',()=>{
 const call=(id,subflowId,next,onError)=>({id,action:'CallSubflow',subflow:{subflowId},next,onError});
 const main=[call('start','a','ok','failed'),{id:'ok',action:'StopTask'},{id:'failed',action:'StopTask'}];
 const children=[{id:'a',name:'A',entry:'start',nodes:[call('start','b')]},{id:'b',name:'B',entry:'start',nodes:[{id:'start',action:'Click'}]}];
 const run=decisions=>simulateFlow(main,'start',decisions,20,children);
 assert.deepEqual(run({}).trace.map(t=>t.scope+'/'+t.id),['/start','a/start','b/start','/ok']);
 assert.equal(run({'b/start':'error'}).trace.at(-1).id,'failed');
 children[1].nodes=[call('start','a')];
 assert.match(run({}).reason,/循环调用/);
});

test('quality checks distinguish listener roots and invalid incoming links',()=>{
 const nodes=[
  {id:'main',action:'StopTask'},
  {id:'listen',action:'Click',policy:{mode:'listener'},next:'branch'},
  {id:'branch',action:'DoNothing'}
 ];
 assert.deepEqual(inspectFlow(nodes,['main']),[]);
 nodes[2].next='listen';
 const issues=inspectFlow(nodes,['main']);
 assert.ok(issues.some(f=>f.text.includes('闭环')));
 assert.ok(issues.some(f=>f.text.includes('不能连入')));
});
test('quality checks flag invalid subflow references, returns and missing branches',()=>{
 const nodes=[
  {id:'first',action:'CallSubflow',subflow:{subflowId:'gone'},next:'second'},
  {id:'second',action:'CallSubflow',subflow:{subflowId:'empty'},next:'third'},
  {id:'third',action:'DoNothing',policy:{mode:'conditions',cases:[{}]},returnTo:'first'}
 ];
 assert.equal(inspectFlow(nodes,['first'],[{id:'empty',entry:'missing',nodes:[]}]).filter(f=>f.level==='error').length,4);
});
test('deep imported graph reports a back edge without recursive traversal',()=>{
 const nodes=Array.from({length:12000},(_,i)=>({id:String(i),action:'DoNothing',next:String((i+1)%12000)}));
 const issues=inspectFlow(nodes,['0']);
 assert.equal(issues.length,1);
 assert.equal(issues[0].id,'11999');
});

test('JumpBack handler returns to the ordered candidates, then login can match',()=>{
 const nodes=[
  {id:'scan',action:'DoNothing',next:'close',nextBranches:['login'],jumpBack:['close']},
  {id:'close',action:'Click',recognition:'Or'},
  {id:'login',action:'Click',recognition:'And'}
 ];
 const result=simulateFlow(nodes,'scan',{scan:'1,2'});
 assert.equal(result.complete,true);
 assert.deepEqual(result.trace.map(t=>t.id),['scan','close','scan','login']);
 assert.equal(simulateFlow(nodes,'scan',{},6).complete,false);
});
