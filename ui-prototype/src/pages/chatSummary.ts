export type Text = { id:string; role:string; content:string };
export type Summary = { summary:string; before:number; after:number };
export type StoredSummary = Summary & { through:string };
export type Compact = Summary & { plugin:string; prefix:Text[] };

export function applies(c: Compact | undefined, plugin:string, rows:Text[]): c is Compact {
  return !!c && c.plugin === plugin && c.prefix.length > 0 && rows.length >= c.prefix.length &&
    c.prefix.every(({id,role,content},i) => rows[i].id === id && rows[i].role === role && rows[i].content === content);
}

export function persistSummary(c:Compact | undefined, plugin:string, rows:Text[], stored:Text[]):StoredSummary | undefined {
  if (!applies(c,plugin,rows)) return;
  const through = c.prefix[c.prefix.length-1].id;
  const index = stored.findIndex(row=>row.id===through);
  if (!through || index<0 || index>=stored.length-4) return;
  return {summary:c.summary, before:c.before, after:c.after, through};
}

export function restoreSummary(c:StoredSummary | null | undefined, plugin:string, rows:Text[]):Compact | undefined {
  if (!c?.through) return;
  const index = rows.findIndex(row=>row.id===c.through);
  if (index<0 || index>=rows.length-4) return;
  return { ...c, plugin, prefix:rows.slice(0,index+1).map(({id,role,content})=>({id,role,content})) };
}
