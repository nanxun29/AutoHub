import assert from 'node:assert/strict';
import test from 'node:test';
import { arrange, box, route, vacant } from '../src/pages/workflowLayout.ts';

const card = (id, x, y = 0) => ({ id, x, y, width: 242, height: 141 });
const cards = [card('a', 0), card('b', 358), card('c', 716)];

test('automatic placement respects measured and unmeasured loop heights', () => {
  const loop = { ...cards[0], loop: {} };
  for (const height of [177, 205]) {
    const sizes = height === 177 ? new Map() : new Map([['a', { height }]]);
    const previous = box(loop, sizes);
    assert.deepEqual(vacant([previous], { x: 0, y: 0 }, 242, 141, 500), { x: 0, y: height + 70 });
    assert.deepEqual(vacant([previous], { x: 0, y: 0 }, 242, 141, 800), { x: 358, y: 0 });
  }
});

test('joins follow the longest branch and loop returns do not affect ranks', () => {
  const pos = arrange([...cards, card('d',0)], ['a'], [
    {source:'a', target:'b'}, {source:'b', target:'c'}, {source:'a', target:'c'},
    {source:'b', target:'a', targetHandle:'return'},
  ]);
  assert.ok(pos.get('a').x < pos.get('b').x && pos.get('b').x < pos.get('c').x);
  assert.ok(pos.get('d').y > pos.get('a').y + 141);
});

test('direct links stay curved, long links and their labels bypass the middle card', () => {
  const start = { x:248, y:90 };
  assert.equal(route(start, { x:352, y:70 }, cards, 0), undefined);
  const [, x, y] = route(start, { x:710, y:70 }, cards, 0);
  assert.ok(x > 358 && x < 600);
  assert.ok(y < 0 || y > 141);
});

test('same-row returns use separate lanes outside the cards', () => {
  const rows = [0,1,2,3].map(i => route({ x:964, y:91 }, { x:-6, y:70 }, cards, i)[2]);
  assert.equal(new Set(rows).size, 4);
  assert.ok(rows.every(y => y < 0 || y > 141));
});
