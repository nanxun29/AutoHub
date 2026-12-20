type View = {x:number;y:number;zoom:number};
type Memory={panel?:"settings"|"tasks"|"resources";view?:View;selected?:string;scope?:string};
export function readMemory(key:string):Memory {
  try {
    const raw=JSON.parse(localStorage.getItem(key)??'{}');
    const v=raw?.view;
    return {
      view:v&&Number.isFinite(v.x)&&Number.isFinite(v.y)&&Number.isFinite(v.zoom)&&v.zoom>=0.1&&v.zoom<=2?{x:v.x,y:v.y,zoom:v.zoom}:undefined,
      selected:typeof raw?.selected==='string'?raw.selected:undefined,
      panel:['settings','tasks','resources'].includes(raw?.panel) ? raw.panel : undefined,
      scope:typeof raw?.scope==='string'?raw.scope:undefined,
    };
  } catch {return {};}
}
export function saveMemory(key:string, patch:Memory) {
  try {localStorage.setItem(key,JSON.stringify({...readMemory(key),...patch}));} catch {}
}
export function canvasKey(id:string,scope?:string|null){
  return 'autohub.canvas.'+JSON.stringify([id,scope??null]);
}
