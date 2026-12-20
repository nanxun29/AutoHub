export function parseTaskRows(raw?:string):Record<string,string>[]|undefined {
  if(!raw?.trim())return;
  if(new TextEncoder().encode(raw).length>65536)throw Error('参数文件不能超过 64 KiB');
  const rows:Record<string,string>[]=[];
  for(const [index,line] of raw.split(/\r?\n/).entries()){
    if(!line.trim())continue;
    if(rows.length>=50)throw Error('最多支持 50 行参数');
    let value;
    try{value=JSON.parse(line);}catch{throw Error('第 '+(index+1)+' 行 JSON 格式错误');}
    if(!value||typeof value!=='object'||Array.isArray(value)||!Object.keys(value).length||Object.keys(value).length>64)
      throw Error('第 '+(index+1)+' 行须为包含 1 至 64 个变量的对象');
    for(const [name,v] of Object.entries(value)){
      if(!/^[A-Za-z_][A-Za-z0-9_]{0,47}$/.test(name)||typeof v!=='string'||new TextEncoder().encode(v).length>4096)
        throw Error('第 '+(index+1)+' 行变量名无效或值不是 4096 字节以内的字符串');
    }
    rows.push(value);
  }
  return rows;
}
