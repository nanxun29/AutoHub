import test from 'node:test';
import assert from 'node:assert/strict';
import {parseTaskRows} from '../src/pages/taskRows.ts';
test('parameter rows preserve order, leading zeroes and strings',()=>{
  assert.equal(parseTaskRows(' '),undefined);
  assert.deepEqual(parseTaskRows('{"v":"01"}\r\n\n{"v":"02"}'),[{v:'01'},{v:'02'}]);
  for(const row of ['null','{}','[]','{"v":1}','{"a-b":"v"}','{"v":"x"}\n'.repeat(51)])assert.throws(()=>parseTaskRows(row));
});
