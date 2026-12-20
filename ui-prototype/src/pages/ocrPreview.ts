export type OCRRule = {op?:string; value?:string; target?:string};

function compare(text:string, value:string, op:string) {
  const match = text.match(/[+-]?(?:[0-9]{1,3}(?:,[0-9]{3})+|[0-9]+)(?:\.[0-9]+)?/);
  if (!/^[+-]?[0-9]+(\.[0-9]+)?$/.test(value)) throw Error('请输入有效的数值');
  if (!match) return false;
  const [a,x='']=match[0].replaceAll(',','').split('.');
  const [b,y='']=value.split('.');
  const scale=Math.max(x.length,y.length);
  const left=BigInt(a+x.padEnd(scale,'0')), right=BigInt(b+y.padEnd(scale,'0'));
  return op==='gt'?left>right:op==='ge'?left>=right:op==='lt'?left<right:left<=right;
}

// Invoke inside the disposable worker. User regexes can take unbounded time.
export function testOCR(text:string, rules:OCRRule[]) {
  return rules.findIndex(({op,value=''},i)=>{
    if (!value || value.includes('{{')) throw Error('请先为第 '+(i+1)+' 条填写固定测试值');
    switch(op){
      case 'eq':return text===value;
      case 'ne':return text!==value;
      case 'contains':return text.includes(value);
      case 'regex':return new RegExp(value,'u').test(text);
      case 'gt':case 'ge':case 'lt':case 'le':return compare(text,value,op);
      default:throw Error('请选择比较方式');
    }
  });
}
