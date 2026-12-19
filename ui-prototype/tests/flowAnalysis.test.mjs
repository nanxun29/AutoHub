import test from 'node:test';
import assert from 'node:assert/strict';
import {inspectFlow,simulateFlow} from '../src/pages/flowAnalysis.ts';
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
