import test from 'node:test';
import assert from 'node:assert/strict';
import {readMemory,saveMemory,canvasKey} from '../src/pages/canvasMemory.ts';
test('canvas memory separates scopes and survives corrupt or unavailable storage',()=>{
  const db=new Map();
  globalThis.localStorage={getItem:k=>db.get(k),setItem:(k,v)=>db.set(k,v)};
  const main=canvasKey('a'),child=canvasKey('a','b'),view={x:100,y:-10,zoom:0.5};
  saveMemory(main,{view});saveMemory(main,{scope:'b'});
  saveMemory(child,{selected:'Work'});
  assert.deepEqual(readMemory(main).view,view);
  assert.equal(readMemory(main).scope,'b');
  assert.equal(readMemory(child).selected,'Work');
  assert.equal(readMemory(canvasKey('b')).selected,undefined);
  db.set(child,'{');assert.deepEqual(readMemory(child),{});
  saveMemory(main,{view:{...view,zoom:0}});assert.equal(readMemory(main).view,undefined);
  delete globalThis.localStorage;
  saveMemory(main,{view});assert.deepEqual(readMemory(main),{});
});

test('panel preferences are isolated by workflow and reject unknown names',()=>{
  const db=new Map();
  globalThis.localStorage={getItem:k=>db.get(k),setItem:(k,v)=>db.set(k,v)};
  try {
    const key=canvasKey('example');
    saveMemory(key,{panel:'resources'});
    saveMemory(key,{selected:'A'});
    assert.equal(readMemory(key).panel,'resources');
    assert.equal(readMemory(canvasKey('other')).panel,undefined);
    saveMemory(key,{panel:undefined});
    assert.equal(readMemory(key).panel,undefined);
    db.set(key,JSON.stringify({panel:'unknown'}));
    assert.equal(readMemory(key).panel,undefined);
  } finally {delete globalThis.localStorage;}
});
