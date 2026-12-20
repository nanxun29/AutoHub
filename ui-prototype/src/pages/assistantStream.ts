// Keep partial lines in chunks so large screenshots aren't scanned on every read.
export async function readAssistantStream(
  stream: ReadableStream<Uint8Array>,
  receive: (block: string) => void,
  signal: AbortSignal,
) {
  const reader = stream.getReader();
  const decoder = new TextDecoder();
  let pieces: string[] = [];
  let lines: string[] = [];
  let skipLF = false;
  let events = 0;
  let lastYield = performance.now();
  const dispatch = () => {
    if (!lines.length) return;
    signal.throwIfAborted();
    const block = lines.join('\n');
    lines = [];
    receive(block);
    events++;
  };
  const cancel = () => { void reader.cancel().catch(() => {}); };
  signal.addEventListener('abort', cancel, {once:true});
  try {
    for (;;) {
      signal.throwIfAborted();
      const {value,done} = await reader.read();
      signal.throwIfAborted();
      const text = decoder.decode(value, {stream:!done});
      let start = 0;
      for (const match of text.matchAll(/[\r\n]/g)) {
        const index = match.index!;
        const paired = skipLF && index === start && match[0] === '\n';
        skipLF = match[0] === '\r';
        if (!paired) {
          if (index > start) pieces.push(text.slice(start,index));
          if (pieces.length) {
            lines.push(pieces.join(''));
            pieces = [];
          } else {
            dispatch();
            // Let input and paint run between bursts, including in background tabs.
            if (events >= 32 || performance.now() - lastYield >= 12) {
              await new Promise<void>(resolve => setTimeout(resolve,0));
              signal.throwIfAborted();
              events = 0;
              lastYield = performance.now();
            }
          }
        }
        start = index + 1;
      }
      if (start < text.length) {
        pieces.push(text.slice(start));
        skipLF = false;
      }
      if (done) break;
    }
    if (pieces.length) lines.push(pieces.join(''));
    dispatch();
  } catch (error) {
    cancel();
    throw error;
  } finally {
    signal.removeEventListener('abort',cancel);
    reader.releaseLock();
  }
}
