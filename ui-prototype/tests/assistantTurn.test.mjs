import test from 'node:test';
import assert from 'node:assert/strict';
import {presentTurn, toolSummary} from '../src/pages/assistantTurn.ts';

const text = text => ({type:'text',text});
const tool = (id, status='done') => ({type:'tool',step:{id, status, tool:'search_project',label:'搜索项目',ok:true}});
const parts = [text('排查中'),tool('a'),tool('b'),text('已完成\n\n第二段')];

test('completed turn preserves the complete final Markdown and ordered history',()=>{
  const snapshot = structuredClone(parts);
  const turn = presentTurn({turnMs:10200},parts,false);
  assert.equal(turn.reply,parts[3].text);
  assert.equal(turn.calls,2);
  assert.equal(toolSummary(turn.process[1].steps),'搜索项目 × 2');
  assert.deepEqual(parts,snapshot);
  assert.equal(presentTurn({model:'legacy'},parts,false).reply,turn.reply);
});

test('incomplete, interrupted, invalid and waiting turns remain visible',()=>{
  for(const msg of [{},{turnMs:1,question:{}},{turnMs:1,proposal:{valid:false}}]){
    assert.equal(presentTurn(msg,parts,false).reply,'');
  }
  assert.equal(presentTurn({turnMs:1},parts,true).reply,'');
  assert.equal(presentTurn({turnMs:1},[tool('a','running'),text('partial')],false).reply,'');
  assert.equal(presentTurn({turnMs:1},[text('progress'),tool('a')],false).reply,'');
});

test('only show the disclosure if reasoning or prior activity exists',()=>{
  assert.equal(presentTurn({turnMs:1},[text('hello')],false).reply,'');
  assert.equal(presentTurn({turnMs:1,reasoning:'thinking'},[text('hello')],false).reply,'hello');
});
