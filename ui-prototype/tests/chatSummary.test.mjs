import test from 'node:test';
import assert from 'node:assert/strict';
import {applies, persistSummary, restoreSummary} from '../src/pages/chatSummary.ts';

const rows = Array.from({length:8},(_,i)=>({id:String(i), role:i%2?'assistant':'user', content:String(i)}));
const compact = {plugin:'a',prefix:rows.slice(0,4),summary:'brief',before:55,after:4};
test('summary survives reload and message appends without storing a second history',()=>{
  const stored = persistSummary(compact,'a',rows,rows);
  assert.equal(stored.through,'3');
  assert.equal(stored.prefix,undefined);
  const restored = restoreSummary(stored,'a',rows);
  assert.ok(applies(restored,'a',[...rows,rows[0]]));
  assert.ok(!applies(restored,'b',rows));
  assert.ok(!applies(restored,'a',[{...rows[0],content:'changed'},...rows.slice(1)]));
});
test('trimmed boundary and fewer than four untouched messages cannot restore',()=>{
  assert.equal(persistSummary(compact,'a',rows,rows.slice(4)),undefined);
  assert.equal(restoreSummary({...compact,through:'4'},'a',rows),undefined);
  assert.equal(restoreSummary(null,'a',rows),undefined);
});
