import test from 'node:test';
import assert from 'node:assert/strict';
import {readAssistantStream} from '../src/pages/assistantStream.ts';

function chunks(source, size) {
  const bytes = new TextEncoder().encode(source);
  let offset = 0;
  return new ReadableStream({
    pull(controller) {
      if (offset >= bytes.length) return controller.close();
      controller.enqueue(bytes.subarray(offset, offset + size));
      offset += size;
    }
  });
}

test('assistant events survive split UTF-8, CRLF and an unterminated final event',async()=>{
  for(const newline of ['\n','\r\n','\r']) {
    const source = ['event: delta','data: 识别📱','','event: done','data: {}'].join(newline);
    for(const size of [1,2,7,128]) {
      const blocks=[];
      const stream=chunks(source,size);
      await readAssistantStream(stream,b=>blocks.push(b),new AbortController().signal);
      assert.deepEqual(blocks,['event: delta\ndata: 识别📱','event: done\ndata: {}']);
      assert.equal(stream.locked,false);
    }
  }
});

test('large single line remains intact and a dense stream yields before completion',async()=>{
  const huge='data: '+ 'x'.repeat(1024*1024);
  const blocks=[];
  let countAtTimer;
  const stream=chunks(huge+'\n\n'+'data: 1\n\n'.repeat(400),8192);
  setTimeout(()=>{countAtTimer=blocks.length},0);
  await readAssistantStream(stream,b=>blocks.push(b),new AbortController().signal);
  assert.equal(blocks[0],huge);
  assert.equal(blocks.length,401);
  assert.ok(countAtTimer < 401);
});

test('abort stops dispatch and releases a pending reader',async()=>{
  const controller=new AbortController();
  const stream=new ReadableStream({});
  const pending=readAssistantStream(stream,()=>assert.fail(),controller.signal);
  controller.abort();
  await assert.rejects(pending,{name:'AbortError'});
  assert.equal(stream.locked,false);
});

test('event errors cancel the underlying reader',async()=>{
  let canceled=false;
  const stream=new ReadableStream({
    start(c){c.enqueue(new TextEncoder().encode('event: error\ndata: {}\n\n'))},
    cancel(){canceled=true}
  });
  await assert.rejects(readAssistantStream(stream,()=>{throw Error('stop')},new AbortController().signal),/stop/);
  assert.equal(canceled,true);
  assert.equal(stream.locked,false);
});
