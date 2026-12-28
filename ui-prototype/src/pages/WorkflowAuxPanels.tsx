import { ArrowRightOutlined, PlusOutlined, RightOutlined } from '@ant-design/icons';
import { Button, Flex, Input, InputNumber, Select } from 'antd';
import { useEffect, useState } from 'react';
import { api, type Device } from '../api';
import type { AIConfigItem } from './AISettings';
import { WebViewPickerModal } from './WebViewPicker';
import { Field } from './WorkflowRecognition';

export type AIActSpec = { prompt: string; maxSteps?: number; configId?: string };
export type VariableSpec = { name: string; value?: string; op?: 'set' | 'inc'; regex?: string };
export type SubflowCallSpec = { subflowId: string; inputs?: Record<string, string>; localInputs?: boolean; outputs?: Record<string,string> };
export type SubflowSummary = { id: string; name: string; nodeCount: number };
export type WebViewSpec = {
  op?: 'click' | 'input' | 'exists' | 'eval';
  selector?: string;
  text?: string;
  js?: string;
  index?: number;
  packageName?: string;
  saveAs?: string;
  saveRegex?: string;
};
export type WorkflowDefaults = { timeout?: number; attempts?: number; intervalMs?: number };
export type HttpRequestSpec = {
  method?: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';
  url: string;
  headers?: Record<string, string>;
  body?: string;
  saveAs?: string;
  saveRegex?: string;
  timeoutSeconds?: number;
};
export type SharedVarSpec = {
  op?: 'set' | 'get' | 'wait' | 'delete';
  namespace?: string;
  key: string;
  value?: string;
  expected?: string;
  ttlSeconds?: number;
  timeoutSeconds?: number;
  saveAs?: string;
  saveRegex?: string;
};

export function DefaultsFields({ value, inherited, onChange }: {
  value?: WorkflowDefaults;
  inherited?: WorkflowDefaults;
  onChange: (next?: WorkflowDefaults) => void;
}) {
  const cur = value ?? {};
  const patch = (delta: Partial<WorkflowDefaults>) => {
    const merged: WorkflowDefaults = { ...cur, ...delta };
    if (merged.timeout == null && merged.attempts == null && merged.intervalMs == null) onChange(undefined);
    else onChange(merged);
  };
  return <>
    <Field label="默认后继识别超时（毫秒）">
      <InputNumber min={0} max={120000} step={1000} precision={0} style={{ width: '100%' }}
        placeholder={inherited?.timeout != null ? `继承插件默认 ${inherited.timeout}ms` : '系统默认（20000）'}
        value={cur.timeout ?? null} onChange={(v) => patch({ timeout: v ?? undefined })} />
    </Field>
    <Field label="默认识别尝试次数（1–50）">
      <InputNumber min={1} max={50} precision={0} style={{ width: '100%' }}
        placeholder={inherited?.attempts != null ? `继承插件默认 ${inherited.attempts} 次` : '留空不限制'}
        value={cur.attempts ?? null} onChange={(v) => patch({ attempts: v ?? undefined })} />
    </Field>
    <Field label="默认重试间隔（毫秒）">
      <InputNumber min={0} max={60000} step={100} precision={0} style={{ width: '100%' }}
        placeholder={inherited?.intervalMs != null ? `继承插件默认 ${inherited.intervalMs}ms` : '默认 300ms'}
        value={cur.intervalMs ?? null} onChange={(v) => patch({ intervalMs: v ?? undefined })} />
    </Field>
  </>;
}

export function SetVariableFields({ value, update }: { value?: VariableSpec; update: (value: VariableSpec) => void }) {
  const cur: VariableSpec = value ?? { name: '', value: '', op: 'set' };
  return <>
    <Field label="变量名（字母/下划线开头）">
      <Input aria-label="变量名" placeholder="例如 sms_code / retry_cnt" value={cur.name}
        onChange={(e) => update({ ...cur, name: e.target.value.trim() })} />
    </Field>
    <Field label="操作方式">
      <Select aria-label="变量操作" value={cur.op ?? 'set'} onChange={(op) => update({ ...cur, op })}
        options={[{ value: 'set', label: '赋值（支持索引/切片/正则/拼接）' }, { value: 'inc', label: '数值递增（如 +1）' }]} />
    </Field>
    <Field label={cur.op === 'inc' ? '递增步长（默认 1）' : '变量值（支持 {{var[1]}} / {{var[0:4]}} / {{var | regex(\'\\d+\')}} / 拼接）'}>
      <Input aria-label="变量值" placeholder={cur.op === 'inc' ? '1' : '例如：{{raw_sms | regex(\'\\d{6}\')}} 或 {{a}}-{{b[0:4]}}'} value={cur.value ?? ''}
        onChange={(e) => update({ ...cur, value: e.target.value })} />
    </Field>
    {(cur.op ?? 'set') === 'set' && (
      <Field label="正则提取（可选，对上方结果再做正则提取，优先取第 1 捕获组）">
        <Input aria-label="变量提取正则" placeholder="例如：(\d{6}) 或 验证码[:：](\d+)" value={cur.regex ?? ''}
          onChange={(e) => update({ ...cur, regex: e.target.value || undefined })} />
      </Field>
    )}
  </>;
}

export function AIActFields({ value, update }: { value?: AIActSpec; update: (value: AIActSpec) => void }) {
  const [configs, setConfigs] = useState<AIConfigItem[]>([]);
  useEffect(() => {
    api<{ configs: AIConfigItem[] }>('/ai/configs')
      .then((res) => setConfigs((res.configs ?? []).filter((c) => c.vision)))
      .catch(() => setConfigs([]));
  }, []);
  const current: AIActSpec = value ?? { prompt: '', maxSteps: 3 };
  return <>
    <Field label="AI 操作目标（自然语言描述，支持 {{变量}}）">
      <Input.TextArea
        aria-label="AI 操作目标"
        rows={3}
        maxLength={1000}
        placeholder="例如：关闭当前屏幕上的广告或更新提示弹窗；若没有弹窗则直接结束"
        value={current.prompt ?? ''}
        onChange={(e) => update({ ...current, prompt: e.target.value })}
      />
    </Field>
    <Field label="最大操作步数（1–8 步，超出自动走异常分支）">
      <InputNumber
        aria-label="最大操作步数"
        min={1}
        max={8}
        precision={0}
        style={{ width: '100%' }}
        value={current.maxSteps ?? 3}
        onChange={(maxSteps) => update({ ...current, maxSteps: maxSteps ?? 3 })}
      />
    </Field>
    <Field label="视觉模型（可选，留空使用全局默认）">
      <Select
        allowClear
        aria-label="视觉模型"
        placeholder="使用全局默认视觉模型"
        value={current.configId || undefined}
        onChange={(configId) => update({ ...current, configId: configId ?? '' })}
        options={configs.map((c) => ({ value: c.id, label: `${c.name} (${c.model})` }))}
      />
    </Field>
  </>;
}

export function HttpRequestFields({ value, update }: { value?: HttpRequestSpec; update: (value: HttpRequestSpec) => void }) {
  const cur: HttpRequestSpec = value ?? { method: 'GET', url: '', timeoutSeconds: 15 };
  const headersText = Object.entries(cur.headers ?? {}).map(([k, v]) => `${k}: ${v}`).join('\n');
  const parseHeaders = (raw: string) => {
    const out: Record<string, string> = {};
    for (const line of raw.split(/\r?\n/)) {
      const idx = line.indexOf(':');
      if (idx <= 0) continue;
      const k = line.slice(0, idx).trim();
      const v = line.slice(idx + 1).trim();
      if (k) out[k] = v;
    }
    return Object.keys(out).length ? out : undefined;
  };
  return <>
    <Field label="请求方法">
      <Select value={cur.method ?? 'GET'} onChange={(method) => update({ ...cur, method })}
        options={['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((m) => ({ value: m, label: m }))} />
    </Field>
    <Field label="请求 URL（支持 {{变量}}）">
      <Input placeholder="https://example.com/webhook?code={{last_code}}" value={cur.url ?? ''}
        onChange={(e) => update({ ...cur, url: e.target.value })} />
    </Field>
    <Field label="请求头（可选，每行 Key: Value，支持 {{变量}}）">
      <Input.TextArea rows={2} placeholder={'Content-Type: application/json\nAuthorization: Bearer xxx'}
        value={headersText} onChange={(e) => update({ ...cur, headers: parseHeaders(e.target.value) })} />
    </Field>
    {cur.method !== 'GET' && <Field label="请求体 Body（支持 {{变量}}）">
      <Input.TextArea rows={3} placeholder='{"title":"{{last_text}}"}' value={cur.body ?? ''}
        onChange={(e) => update({ ...cur, body: e.target.value })} />
    </Field>}
    <Field label="响应体存入变量（可选）">
      <Input placeholder="例如 api_result" value={cur.saveAs ?? ''}
        onChange={(e) => update({ ...cur, saveAs: e.target.value.trim() || undefined })} />
    </Field>
    {cur.saveAs && <Field label="响应提取正则（可选）">
      <Input placeholder='例如 "token":"([^"]+)"' value={cur.saveRegex ?? ''}
        onChange={(e) => update({ ...cur, saveRegex: e.target.value || undefined })} />
    </Field>}
    <Field label="超时时间（秒，1–30）">
      <InputNumber min={1} max={30} precision={0} style={{ width: '100%' }}
        value={cur.timeoutSeconds ?? 15} onChange={(timeoutSeconds) => update({ ...cur, timeoutSeconds: timeoutSeconds ?? 15 })} />
    </Field>
  </>;
}

export function SubflowCallFields({
  value,
  subflows,
  currentSubflowId,
  update,
  onEnterSubflow,
  onCreateSubflow,
}: {
  value?: SubflowCallSpec;
  subflows: SubflowSummary[];
  currentSubflowId: string | null;
  update: (value: SubflowCallSpec) => void;
  onEnterSubflow: (subflowId: string) => void;
  onCreateSubflow: () => string | undefined;
}) {
  const cur: SubflowCallSpec = value ?? { subflowId: '' };
  const selectable = subflows.filter((sf) => sf.id !== currentSubflowId);
  const serialized = Object.entries(cur.inputs ?? {}).map(([k,v]) => k+'='+v).join('\n');
  const [draft,setDraft] = useState({text:serialized, canonical:serialized, error:''});
  const current = draft.canonical === serialized ? draft : {text:serialized,error:''};
  const changeInputs = (text:string) => {
    const inputs: Record<string,string> = Object.create(null);
    for (const line of text.split(/\r?\n/)) {
      if (!line.trim()) continue;
      const pos=line.indexOf('=');
      const key=line.slice(0,pos).trim();
      if(pos<1 || !/^[a-zA-Z_][a-zA-Z0-9_]{0,47}$/.test(key) || key in inputs || Object.keys(inputs).length>=32) {
        setDraft({text, canonical:serialized, error:'未保存本次输入。最多 32 行，每行填写不重复的变量名=值，名称以字母或下划线开头，最多 48 个字符。'});
        return;
      }
      inputs[key]=line.slice(pos+1);
    }
    const canonical = Object.entries(inputs).map(([k,v]) => k+'='+v).join('\n');
    setDraft({text,canonical,error:''});
    const outputs = Object.fromEntries(Object.entries(cur.outputs??{}).filter(([key])=>key in inputs));
    if(canonical!==serialized) update({...cur,inputs:Object.keys(inputs).length?inputs:undefined,outputs:Object.keys(outputs).length?outputs:undefined});
  };
  return <>
    <Field label="目标子流程">
      <Flex vertical gap={6}>
        <Select
          aria-label="目标子流程"
          placeholder="选择要调用的子流程"
          value={cur.subflowId || undefined}
          onChange={(subflowId) => update({ ...cur, subflowId })}
          options={selectable.map((sf) => ({ value: sf.id, label: `${sf.name}（${sf.nodeCount} 节点）` }))}
        />
        <Flex gap={8} wrap>
          {cur.subflowId && selectable.some((sf) => sf.id === cur.subflowId) && (
            <Button size="small" icon={<ArrowRightOutlined />} type="link" onClick={() => onEnterSubflow(cur.subflowId)}>
              进入子流程
            </Button>
          )}
          <Button
            size="small" type="text" icon={<PlusOutlined />}
            onClick={() => {
              const createdId = onCreateSubflow();
              if (createdId) update({ ...cur, subflowId: createdId });
            }}
          >
            新建子流程
          </Button>
        </Flex>
      </Flex>
    </Field>
    <details className="subflow-arguments">
      <summary><RightOutlined />参数与返回值
        <span className="node-summary-hint">{current.error ? '输入有误' : cur.localInputs ? '局部作用域' : Object.keys(cur.inputs ?? {}).length ? Object.keys(cur.inputs ?? {}).length+' 个变量' : '可选'}</span>
      </summary>
    <Field label="传入变量（每行一个变量名=值）">
      <Input.TextArea
        aria-label="子流程入参变量"
        rows={2}
        placeholder={'target_tab=我的\nphone={{user_phone}}'}
        value={current.text}
        status={current.error?'error':undefined}
        onChange={(e) => changeInputs(e.target.value)}
      />
      {current.error && <div role="alert">{current.error}</div>}
    </Field>
    <Field label="参数作用域">
      <Select aria-label="参数作用域" value={cur.localInputs?'local':'shared'}
        options={[{value:'shared',label:'共享，直接写入调用方变量'},{value:'local',label:'局部，仅隔离上面声明的变量'}]}
        onChange={scope=>update({...cur,localInputs:scope==='local'||undefined,outputs:undefined})} />
    </Field>
    {cur.localInputs && Object.keys(cur.inputs??{}).map(key=>{
      const value=cur.outputs?.[key]??'';
      const invalid=value && (!/^[a-zA-Z_][a-zA-Z0-9_]{0,47}$/.test(value) || Object.values(cur.outputs??{}).filter(v=>v===value).length>1);
      return <Field key={key} label={'返回 '+key+' 到'}>
        <Input aria-label={'返回 '+key+' 到'} value={value} placeholder="调用方变量名，留空不返回" status={invalid?'error':undefined}
          onChange={e=>{
            const outputs={...cur.outputs,[key]:e.target.value};
            if(!e.target.value)delete outputs[key];
            update({...cur,outputs:Object.keys(outputs).length?outputs:undefined});
          }}/>
        {invalid && <div role="alert">请填写有效且不重复的目标变量名</div>}
      </Field>;
    })}
    </details>
  </>;
}

export function WebViewFields({
  value,
  devices = [],
  preferredDevice,
  update,
}: {
  value?: WebViewSpec;
  devices?: Device[];
  preferredDevice?: string;
  update: (value: WebViewSpec) => void;
}) {
  const [pickerOpen, setPickerOpen] = useState(false);
  const cur: WebViewSpec = value ?? { op: 'click' };
  const op = cur.op ?? 'click';
  return <>
    <Field label="WebView 操作类型（需开启 WebView 调试，如 KernelSU）">
      <Flex vertical gap={6}>
        <Select
          aria-label="WebView 操作类型"
          value={op}
          onChange={(nextOp) => update({ ...cur, op: nextOp })}
          options={[
            { value: 'click', label: '点击 DOM 元素 (click)' },
            { value: 'input', label: '填入 H5 输入框 (input · 适配 Vue/React)' },
            { value: 'exists', label: '检查元素可见 (exists)' },
            { value: 'eval', label: '执行 JS 表达式 (eval)' },
          ]}
        />
        {op !== 'eval' && (
          <Button size="small" onClick={() => setPickerOpen(true)}>
            从真机抓取并拾取 DOM 元素
          </Button>
        )}
      </Flex>
    </Field>
    <WebViewPickerModal
      open={pickerOpen}
      devices={devices}
      preferredDevice={preferredDevice}
      op={op}
      onClose={() => setPickerOpen(false)}
      onPick={(patch) => update({ ...cur, ...patch })}
    />
    {op !== 'eval' && (
      <Field label="CSS 选择器（支持 {{变量}}，留空则按下方文本匹配）">
        <Input
          aria-label="CSS 选择器"
          placeholder={op === 'input' ? '例如：input[type="tel"]（留空则写入当前焦点输入框）' : '例如：#submit-btn 或 .login-btn'}
          value={cur.selector ?? ''}
          onChange={(e) => update({ ...cur, selector: e.target.value || undefined })}
        />
      </Field>
    )}
    {(op === 'click' || op === 'exists' || op === 'input') && (
      <Field label={op === 'input' ? '要填入的文本（支持 {{sms_code}} / 正则 / 切片）' : '按文本匹配（可选，CSS 选择器为空时生效）'}>
        <Input
          aria-label="WebView 文本"
          placeholder={op === 'input' ? '例如：{{sms_code}}' : '例如：获取验证码 / 立即领取'}
          value={cur.text ?? ''}
          onChange={(e) => update({ ...cur, text: e.target.value || undefined })}
        />
      </Field>
    )}
    {op === 'eval' && (
      <Field label="JS 脚本（支持 return 返回值与 {{变量}}）">
        <Input.TextArea
          aria-label="WebView JS 脚本"
          rows={3}
          placeholder="例如：return document.querySelector('.balance')?.innerText?.trim() || ''"
          value={cur.js ?? ''}
          onChange={(e) => update({ ...cur, js: e.target.value || undefined })}
        />
      </Field>
    )}
    {op !== 'eval' && (
      <Field label="匹配序号（命中多个元素时，0 为第 1 个）">
        <InputNumber
          aria-label="匹配序号"
          min={0}
          max={100}
          precision={0}
          style={{ width: '100%' }}
          value={cur.index ?? 0}
          onChange={(v) => update({ ...cur, index: v ?? 0 })}
        />
      </Field>
    )}
    <Field label="返回值存入变量（可选）">
      <Input
        aria-label="WebView 存入变量"
        placeholder="例如 h5_status"
        value={cur.saveAs ?? ''}
        onChange={(e) => update({ ...cur, saveAs: e.target.value.trim() || undefined })}
      />
    </Field>
    {cur.saveAs && (
      <Field label="返回值提取正则（可选）">
        <Input
          aria-label="WebView 提取正则"
          placeholder="例如 (\d+)"
          value={cur.saveRegex ?? ''}
          onChange={(e) => update({ ...cur, saveRegex: e.target.value || undefined })}
        />
      </Field>
    )}
  </>;
}

export function SharedVarFields({ value, update }: { value?: SharedVarSpec; update: (value: SharedVarSpec) => void }) {
  const cur: SharedVarSpec = value ?? { op: 'get', key: '' };
  const op = cur.op ?? 'get';
  return <>
    <Field label="操作类型">
      <Select
        aria-label="共享变量操作类型"
        value={op}
        onChange={(nextOp: 'set' | 'get' | 'wait' | 'delete') => update({ ...cur, op: nextOp })}
        options={[
          { value: 'set', label: '写入共享变量 (set)' },
          { value: 'get', label: '读取共享变量 (get)' },
          { value: 'wait', label: '阻塞等待信号 (wait)' },
          { value: 'delete', label: '删除共享变量 (delete)' },
        ]}
      />
    </Field>
    <Field label="命名空间（可选，留空自动按当前联动隔离）">
      <Input
        aria-label="共享变量命名空间"
        placeholder="留空默认 default 或当前联动 ID"
        value={cur.namespace ?? ''}
        onChange={(e) => update({ ...cur, namespace: e.target.value.trim() || undefined })}
      />
    </Field>
    <Field label="键名">
      <Input
        aria-label="共享变量键名"
        placeholder="例如 sms_code / room_id / ready"
        value={cur.key ?? ''}
        onChange={(e) => update({ ...cur, key: e.target.value })}
      />
    </Field>
    {op === 'set' && (
      <>
        <Field label="写入值（支持 {{变量}}）">
          <Input.TextArea
            aria-label="共享变量写入值"
            rows={2}
            placeholder="例如 {{code}} 或 ready"
            value={cur.value ?? ''}
            onChange={(e) => update({ ...cur, value: e.target.value })}
          />
        </Field>
        <Field label="有效期（秒，默认 3600）">
          <InputNumber
            aria-label="共享变量 TTL"
            min={1}
            max={604800}
            style={{ width: '100%' }}
            value={cur.ttlSeconds ?? 3600}
            onChange={(v) => update({ ...cur, ttlSeconds: v ?? 3600 })}
          />
        </Field>
      </>
    )}
    {op === 'wait' && (
      <>
        <Field label="期望值（可选，留空表示任意非空值即唤醒）">
          <Input
            aria-label="共享变量期望值"
            placeholder="例如 ready"
            value={cur.expected ?? ''}
            onChange={(e) => update({ ...cur, expected: e.target.value || undefined })}
          />
        </Field>
        <Field label="等待超时（秒，1–600，超时走异常分支）">
          <InputNumber
            aria-label="共享变量等待超时"
            min={1}
            max={600}
            style={{ width: '100%' }}
            value={cur.timeoutSeconds ?? 60}
            onChange={(v) => update({ ...cur, timeoutSeconds: v ?? 60 })}
          />
        </Field>
      </>
    )}
    {(op === 'get' || op === 'wait') && (
      <>
        <Field label="存入本地变量（可选）">
          <Input
            aria-label="共享变量存入本地变量"
            placeholder="例如 sms_code"
            value={cur.saveAs ?? ''}
            onChange={(e) => update({ ...cur, saveAs: e.target.value.trim() || undefined })}
          />
        </Field>
        {cur.saveAs && (
          <Field label="正则提取（可选）">
            <Input
              aria-label="共享变量正则提取"
              placeholder="例如 (\d{6})"
              value={cur.saveRegex ?? ''}
              onChange={(e) => update({ ...cur, saveRegex: e.target.value || undefined })}
            />
          </Field>
        )}
      </>
    )}
  </>;
}



