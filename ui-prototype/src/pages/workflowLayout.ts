export type Point = { x: number; y: number };
export type Box = Point & { id: string; width: number; height: number };
type Card = Point & { id: string; loop?: unknown };
type Sizes = Map<string, { width?: number; height?: number } | undefined>;

export function box(card: Card, sizes: Sizes): Box {
  const measured = sizes.get(card.id);
  return {
    id: card.id,
    x: card.x,
    y: card.y,
    width: measured?.width ?? 242,
    height: measured?.height ?? (card.loop ? 177 : 141),
  };
}

export function vacant(cards: Box[], start: Point, width: number, height: number, right: number): Point {
  let { x, y } = start;
  // Jump past occupied rectangles instead of estimating a fixed number of grid slots.
  for (;;) {
    const row = cards.filter((b) => b.y < y + height + 70 && b.y + b.height + 70 > y);
    for (const b of row.sort((a, b) => a.x - b.x)) {
      if (b.x < x + width + 116 && b.x + b.width + 116 > x) x = b.x + b.width + 116;
    }
    if (x === start.x || x + width <= right) return { x, y };
    x = start.x;
    y = Math.min(...row.map((b) => b.y + b.height + 70));
  }
}

// Rank by longest incoming path so joins stay to the right of every predecessor.
export function arrange(
  cards: Box[],
  entries: string[],
  links: { source: string; target: string; targetHandle?: string | null }[],
) {
  const children = new Map(cards.map((b) => [b.id, [] as string[]]));
  const incoming = new Map(cards.map((b) => [b.id, 0]));
  for (const e of links) {
    if (e.targetHandle === 'return' || !children.has(e.source) || !children.has(e.target)) continue;
    children.get(e.source)!.push(e.target);
    incoming.set(e.target, incoming.get(e.target)! + 1);
  }
  const queue = [...new Set([...entries, ...children.keys()])].filter((id) => incoming.get(id) === 0);
  const ranks = new Map<string, number>();
  for (const id of queue) {
    for (const child of children.get(id)!) {
      ranks.set(child, Math.max(ranks.get(child) ?? 0, (ranks.get(id) ?? 0) + 1));
      incoming.set(child, incoming.get(child)! - 1);
      if (!incoming.get(child)) queue.push(child);
    }
  }
  const order = new Map(queue.map((id, i) => [id, i]));
  const columns = new Map<number, Box[]>();
  for (const card of [...cards].sort((a, b) => (order.get(a.id) ?? Infinity) - (order.get(b.id) ?? Infinity))) {
    const rank = ranks.get(card.id) ?? 0;
    if (!columns.has(rank)) columns.set(rank, []);
    columns.get(rank)!.push(card);
  }
  const result = new Map<string, Point>();
  let x = 40;
  for (const rank of [...columns.keys()].sort((a, b) => a - b)) {
    const column = columns.get(rank)!;
    let y = 40;
    for (const b of column) {
      result.set(b.id, { x, y });
      y += b.height + 70;
    }
    x += Math.max(...column.map((b) => b.width)) + 120;
  }
  return result;
}

function rounded(points: Point[]) {
  const first = points[0];
  let path = 'M' + first.x + ',' + first.y;
  let longest = 0,
    label = first;
  const distance = (a: Point, b: Point) => Math.hypot(a.x - b.x, a.y - b.y);
  for (let i = 1; i < points.length; i++) {
    const a = points[i - 1],
      b = points[i],
      c = points[i + 1];
    const length = distance(a, b);
    if (length > longest) {
      longest = length;
      label = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
    }
    if (!c) {
      path += ' L' + b.x + ',' + b.y;
      break;
    }
    const r = Math.min(12, length / 2, distance(b, c) / 2);
    const near = (p: Point) => [b.x + Math.sign(p.x - b.x) * r, b.y + Math.sign(p.y - b.y) * r].join(',');
    path += ' L' + near(a) + ' Q' + b.x + ',' + b.y + ' ' + near(c);
  }
  return [path, label.x, label.y] as const;
}

export function route(start: Point, end: Point, boxes: Box[], lane: number) {
  const left = Math.min(start.x, end.x),
    right = Math.max(start.x, end.x);
  const nearby = boxes.filter((b) => b.x < right + 80 && b.x + b.width > left - 80);
  const gap = end.x - start.x;
  // A forward Bézier lies inside its endpoint rectangle.
  if (
    gap > 0 &&
    !nearby.some(
      (b) =>
        b.x < right &&
        b.x + b.width > left &&
        b.y < Math.max(start.y, end.y) + 10 &&
        b.y + b.height > Math.min(start.y, end.y) - 10,
    )
  )
    return;
  const offset = 32 + lane * 8;
  const x1 = start.x + (gap > 0 ? Math.min(offset, gap / 3) : offset);
  const x2 = end.x - (gap > 0 ? Math.min(offset, gap / 3) : offset);
  const mid = (start.y + end.y) / 2;
  const padding = 26 + lane * 10;
  const rows = new Set([mid + lane * 10, ...nearby.flatMap((b) => [b.y - padding, b.y + b.height + padding])]);
  const obstructed = (x: number, y: number, row: number) =>
    nearby.some(
      (b) =>
        b.x - 10 < x &&
        b.x + b.width + 10 > x &&
        b.y - 10 < Math.max(row, y) &&
        b.y + b.height + 10 > Math.min(row, y),
    );
  const sorted = [...rows].sort((a, b) => Math.abs(a - mid) - Math.abs(b - mid));
  // The horizontal part of a route must avoid every overlapping box.
  // Merge vertical intervals once instead of rescanning all boxes per row.
  const intervals: [number,number][] = [];
  for (const b of nearby.filter(b => b.x - 10 < Math.max(x1,x2) && b.x + b.width + 10 > Math.min(x1,x2)).sort((a,b)=>a.y-b.y)) {
    const top = b.y-12, bottom = b.y+b.height+12;
    const prev = intervals[intervals.length-1];
    if (prev && top < prev[1]) prev[1] = Math.max(prev[1],bottom);
    else intervals.push([top,bottom]);
  }
  function clear(row:number) {
    let lo = 0, hi = intervals.length;
    while(lo<hi){
      const i = (lo+hi)>>>1;
      if (intervals[i][0] < row) lo=i+1;
      else hi=i;
    }
    return lo===0 || intervals[lo-1][1]<=row;
  }
  let fallback: number | undefined;
  const y = sorted.find(row => {
    if (!clear(row)) return false;
    fallback ??= row;
    return !obstructed(x1,start.y,row) && !obstructed(x2,end.y,row);
  }) ?? fallback ?? mid;
  return rounded([start, { x: x1, y: start.y }, { x: x1, y }, { x: x2, y }, { x: x2, y: end.y }, end]);
}
