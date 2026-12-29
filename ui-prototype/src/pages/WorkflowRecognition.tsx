import { ArrowDownOutlined, ArrowUpOutlined, DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { Button, Card, Flex, Form, Input, InputNumber, Select, Space, Switch, Typography } from 'antd';
import { useState, type ReactNode } from 'react';
import type { Device } from '../api';
import { WorkflowCapture } from './WorkflowCapture';
import WidgetPicker, { widgetFields, type WidgetSelector } from './WidgetPicker';
import OcrPreviewModal from './OcrPreviewModal';

export const recognitionLabels = {
  DirectHit: '直接命中', ColorMatch: '颜色识别', TemplateMatch: '图片模板匹配', OCR: '文字识别',
  FeatureMatch: '特征匹配', NeuralNetworkClassify: '神经网络分类', NeuralNetworkDetect: '神经网络检测',
  AndroidWidget: 'Android 控件', And: '全部满足', Or: '任一满足', Custom: '自定义识别',
};

export type Recognition = keyof typeof recognitionLabels;
export type ModelKind = 'classify' | 'detect' | 'apk';
export type WorkflowModel = { kind: ModelKind; name: string; size: number };
export type RecognitionSpec = {
  recognition: Recognition;
  lower?: number[];
  upper?: number[];
  count?: number;
  connected?: boolean;
  template?: string;
  templates?: string[];
  threshold?: number;
  greenMask?: boolean;
  roi?: number[];
  roiReference?: string;
  inverse?: boolean;
  detector?: string;
  ratio?: number;
  expected?: (string | number)[];
  regex?: boolean;
  exact?: boolean;
  model?: string;
  labels?: string[];
  conditions?: Condition[];
  boxIndex?: number;
  customRecognition?: string;
  widgetSelector?: WidgetSelector;
  reuseScreen?: boolean;
};
type Condition = { node?: string; alias?: string; inline?: RecognitionSpec };
type Option = { value: string; label: string };

export function modelKind(type: Recognition): ModelKind | undefined {
  if (type === 'NeuralNetworkClassify') return 'classify';
  if (type === 'NeuralNetworkDetect') return 'detect';
  return undefined;
}

export function templatesFor(spec: RecognitionSpec): string[] {
  if (spec.recognition !== 'TemplateMatch' && spec.recognition !== 'FeatureMatch') return [];
  return spec.templates?.length ? spec.templates : spec.template ? [spec.template] : [];
}

export function usesRecognition(spec: RecognitionSpec, match: (value: RecognitionSpec) => boolean,
  lookup: (id: string) => RecognitionSpec | undefined, visited = new Set<string>()): boolean {
  if (match(spec)) return true;
  if (spec.recognition !== 'And' && spec.recognition !== 'Or') return false;
  return (spec.conditions ?? []).some(({ inline, node }) => {
    if (inline) return usesRecognition(inline, match, lookup, visited);
    if (!node || visited.has(node)) return false;
    visited.add(node);
    const reference = lookup(node);
    return !!reference && usesRecognition(reference, match, lookup, visited);
  });
}

const fieldHelp = new Map<string, string>([
  ['Pipeline 节点标识', '流程连线和任务入口使用这个标识。只想修改画布上的显示文字时，请修改节点名称。'],
  ['入口节点', '启动这项任务时，设备从这里开始执行。多个任务可以使用不同的入口。'],
  ['临时禁用（跳过此节点）', '运行时直接进入后继节点，跳过识别和动作。循环和带识别策略的节点无法禁用。'],
  ['后继识别超时（毫秒）', '当前动作完成后，等待后继节点识别成功的时间。1000 毫秒为 1 秒。留空使用继承值或默认值。'],
  ['单次任务总时限（秒，0 不限）', '限制整次任务的运行时间，包含循环和重试。单个节点的超时仍然生效。'],
  ['识别范围（可选，0–100%）', '按屏幕宽高的百分比框定区域。缩小范围可减少其他位置相似内容造成的误匹配。'],
  ['提取正则（可选，优先取括号捕获组 1）', '例如用 余额：([0-9]+) 匹配“余额：120”，变量中会保存 120。'],
  ['循环体', '每轮从这里开始执行。将本轮最后一个节点连接到循环的返回位置。'],
  ['本轮结束', '选择本轮执行的最后一个节点。到达这里后，循环会判断是否需要继续。'],
  ['SHA256', '填写可信来源提供的 APK 文件摘要，使用 64 位十六进制字符。下载内容与摘要不一致时会停止安装。'],
  ['Android 应用包名', '填写应用的包名，例如 com.example.app。可从设备的应用列表中核对。'],
  ['Android 键码', '填写 Android KeyEvent 的数字键码，例如返回键为 4，回车键为 66。'],
]);

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return <Form.Item label={label} tooltip={fieldHelp.get(label)}>{children}</Form.Item>;
}

export function VectorInputs({ value, labels, max = 32767, onChange }: {
  value?: number[]; labels: string[]; max?: number; onChange: (values?: number[]) => void;
}) {
  return <Space.Compact block>{labels.map((label, index) => {
    const part = value?.[index] ?? -1;
    return <InputNumber key={label} aria-label={label} placeholder={label} min={0} max={max} precision={0}
      style={{ width: `${100 / labels.length}%` }} value={part >= 0 ? part : null}
      onChange={(raw) => {
        const values = labels.map((_, i) => i === index ? raw ?? -1 : value?.[i] ?? -1);
        onChange(values.every((coordinate) => coordinate === -1) ? undefined : values);
      }} />;
  })}</Space.Compact>;
}

type Choice = string | number;

function Values({ label, values, numeric, update }: {
  label: string; values: Choice[]; numeric?: boolean; update: (values: Choice[]) => void;
}) {
  function replace(index: number, value: Choice) {
    update(values.map((current, i) => i === index ? value : current));
  }
  return <Field label={label}>
    <Flex vertical gap="small">
      {values.map((value, index) => <Space.Compact block key={index}>
        {typeof value === 'number'
          ? <InputNumber aria-label={`${label} ${index + 1}（编号）`} min={0} max={2147483647} precision={0}
            value={value < 0 ? null : value} onChange={(next) => replace(index, next ?? -1)} style={{ width: '100%' }} />
          : <Input aria-label={`${label} ${index + 1}`} value={value} onChange={(event) => replace(index, event.target.value)} />}
        <Button aria-label={`删除${label} ${index + 1}`} icon={<DeleteOutlined />} onClick={() => update(values.filter((_, i) => i !== index))} />
      </Space.Compact>)}
      <Space wrap>
        <Button size="small" icon={<PlusOutlined />} onClick={() => update([...values, ''])}>{numeric ? '添加名称' : `添加${label}`}</Button>
        {numeric && <Button size="small" onClick={() => update([...values, 0])}>添加编号</Button>}
      </Space>
    </Flex>
  </Field>;
}

const regionLabels = ['区域 X', '区域 Y', '区域宽', '区域高'];
const algorithmOptions = (Object.keys(recognitionLabels) as Recognition[]).map((value) => ({ value, label: recognitionLabels[value] }));
const confidence = (label: string, placeholder: string, value: number | undefined, change: (value?: number) => void) =>
  <Field label={label}><InputNumber aria-label={label} min={0} max={1} step={0.05} placeholder={placeholder}
    value={value ?? null} onChange={(next) => change(next ?? undefined)} /></Field>;

type Props = {
  spec: RecognitionSpec;
  update: (patch: Partial<RecognitionSpec>) => void;
  images: Option[];
  models: WorkflowModel[];
  nodes: Option[];
  depth?: number;
  captureRegion?: React.ReactNode;
  relativeRegion?: string;
  clearRelativeRegion?: () => void;
  loopCondition?: boolean;
  switchMode?: 'conditions' | 'result';
  listener?: boolean; controlled?: boolean;
  devices?: Device[];
  uploadTemplate?: (file: File) => Promise<void>;
};

export function RecognitionFields({ spec, update, images, models, nodes, depth = 0, captureRegion, relativeRegion, clearRelativeRegion, loopCondition, switchMode, listener, controlled, devices, uploadTemplate }: Props) {
  const [cropping, setCropping] = useState(false);
  const [pickingWidget, setPickingWidget] = useState(false);
  const [testingOcr, setTestingOcr] = useState(false);
  const type = spec.recognition;
  const kind = modelKind(type);
  const conditions = spec.conditions ?? [];
  const regionMode = relativeRegion ? 'relative' : spec.roiReference !== undefined ? 'reference' : spec.roi ? 'rectangle' : 'all';

  function updateCondition(index: number, condition: Condition) {
    update({ conditions: conditions.map((current, i) => index === i ? condition : current) });
  }

  function dropCondition(index: number) {
    const box = spec.boxIndex;
    update({
      conditions: conditions.filter((_, i) => i !== index),
      boxIndex: box === undefined || box === index ? undefined : box > index ? box - 1 : box,
    });
  }

  function moveCondition(index: number, delta: number) {
    const target = index + delta;
    const reordered = [...conditions];
    [reordered[index], reordered[target]] = [reordered[target], reordered[index]];
    const box = spec.boxIndex;
    update({ conditions: reordered, boxIndex: box === index ? target : box === target ? index : box });
  }

  return <>
    {switchMode !== 'result' && <Field label="识别方式"><Select aria-label="识别方式" value={type}
      options={algorithmOptions.filter(({ value }) => (!switchMode || ['OCR','AndroidWidget','TemplateMatch'].includes(value)) && (!listener || !['DirectHit','Custom'].includes(value)) && (!loopCondition || value !== 'DirectHit') &&
        (depth < 16 || (value !== 'And' && value !== 'Or')))}
      onChange={(recognition) => update(recognition === 'Custom' ? { recognition, customRecognition: 'CheckIsAndroid' } :
        recognition === 'AndroidWidget' ? { recognition, inverse: undefined } : { recognition })} /></Field>}
    {(type !== 'DirectHit' || regionMode !== 'all') && <>
      <Field label="识别区域"><Select aria-label="识别区域" value={regionMode} options={[
        { value: 'all', label: '全屏' }, { value: 'rectangle', label: '固定区域' },
        ...(!switchMode && !loopCondition && !listener ? [{ value: 'reference', label: '引用识别位置' }] : []),
        ...(relativeRegion ? [{ value: 'relative', label: '百分比区域', disabled: true }] : []),
      ]} onChange={(mode) => {
        clearRelativeRegion?.();
        update({ roi: mode === 'rectangle' ? [0, 0, 0, 0] : undefined, roiReference: mode === 'reference' ? '' : undefined });
      }} /></Field>
      {relativeRegion && <Typography.Text>{relativeRegion}</Typography.Text>}
      {captureRegion && <Field label="在截图上选识别区域">{captureRegion}</Field>}
      {regionMode === 'rectangle' && <Field label="固定区域坐标">
        <Flex gap="small" wrap>{regionLabels.map((label, index) => <InputNumber key={label} aria-label={label} placeholder={label} precision={0}
          value={spec.roi?.[index] ?? 0} style={{ width: '46%' }}
          onChange={(value) => update({ roi: regionLabels.map((_, i) => i === index ? value ?? 0 : spec.roi?.[i] ?? 0) })} />)}</Flex>
      </Field>}
      {regionMode === 'reference' && <Field label="节点标识或前置条件别名"><Input aria-label="引用识别位置" value={spec.roiReference ?? ''}
        onChange={(event) => update({ roiReference: event.target.value })} /></Field>}
    </>}
    {type === 'AndroidWidget' && <>
      {devices && <Field label="实机取件"><Button onClick={() => setPickingWidget(true)}>从实机预览取件</Button></Field>}
      <Field label="控件文本条件"><Select value={spec.widgetSelector?.textMode ?? 'exact'}
        options={Object.entries({ exact: '等于', contains: '包含', prefix: '开头是', suffix: '结尾是', regex: '正则表达式' }).map(([value, label]) => ({ value, label }))}
        onChange={value => update({ widgetSelector: { ...spec.widgetSelector, textMode: value === 'exact' ? undefined : value } })} /></Field>
      <Field label="匹配策略"><Select aria-label="匹配策略" value={spec.widgetSelector?.strategy ?? 'unique'}
        options={Object.entries({ unique: '唯一匹配', first: '第一个', last: '最后一个', index: '指定序号', all: '全部匹配', exists: '仅判断存在' }).filter(([v]) => !controlled || v !== 'all').map(([value, label]) => ({ value, label }))}
        onChange={strategy => update({ widgetSelector: { ...spec.widgetSelector, strategy: strategy === 'unique' ? undefined : strategy,
          index: strategy === 'index' ? 1 : undefined, batch: strategy === 'all' ? 'static' : undefined } })} /></Field>
      {spec.widgetSelector?.strategy === 'index' && <Field label="序号（从 1 开始）"><InputNumber min={1} max={1000} precision={0}
        value={spec.widgetSelector.index} onChange={value => update({ widgetSelector: { ...spec.widgetSelector, index: value ?? 1 } })} /></Field>}
      {spec.widgetSelector?.strategy === 'all' && <>
        <Field label="批量模式"><Select value={spec.widgetSelector.batch ?? 'static'}
          options={[{ value: 'static', label: '静态快照' }, { value: 'dynamic', label: '动态匹配' }, { value: 'locked', label: '锁定目标' }]}
          onChange={batch => update({ widgetSelector: { ...spec.widgetSelector, batch } })} /></Field>
        {([['limit', '最大次数', 50, 1000], ['interval', '间隔（毫秒）', 500, 60000], ['timeout', '超时（毫秒）', 60000, 600000]] as const).map(([key, label, fallback, max]) =>
          <Field key={key} label={label}><InputNumber min={1} max={max} precision={0} value={spec.widgetSelector?.[key] || fallback}
            onChange={value => update({ widgetSelector: { ...spec.widgetSelector, [key]: value ?? fallback } })} /></Field>)}
        <Typography.Text type="secondary">使用识别位置点击或长按。静态快照不会跟随列表移动。</Typography.Text>
      </>}
      <Field label="XPath · Android V2"><Input.TextArea maxLength={1024} value={spec.widgetSelector?.xpath ?? ''}
        placeholder="//node[@text='领取']" onChange={e => update({ widgetSelector: { ...spec.widgetSelector, xpath: e.target.value || undefined } })} /></Field>
      {Object.entries(widgetFields).map(([key, label]) => <Field label={label} key={key}>
        <Input aria-label={label} value={spec.widgetSelector?.[key as keyof WidgetSelector] ?? ''} maxLength={1024}
          onChange={(event) => update({ widgetSelector: { ...spec.widgetSelector, [key]: event.target.value || undefined } })} />
      </Field>)}
      {pickingWidget && devices && <WidgetPicker initial={spec.widgetSelector} devices={devices} close={() => setPickingWidget(false)}
        apply={(widgetSelector) => { update({ widgetSelector }); setPickingWidget(false); }} />}
    </>}
    {type !== 'AndroidWidget' && type !== 'DirectHit' && type !== 'OCR' && !loopCondition && !listener && <Field label="反向匹配"><Switch aria-label="反向匹配" checked={!!spec.inverse} onChange={(inverse) => update({ inverse })} /></Field>}
    {type === 'ColorMatch' && <>
      <Field label="RGB 下限"><VectorInputs value={spec.lower} labels={['下限 R', '下限 G', '下限 B']} max={255} onChange={(lower) => update({ lower })} /></Field>
      <Field label="RGB 上限"><VectorInputs value={spec.upper} labels={['上限 R', '上限 G', '上限 B']} max={255} onChange={(upper) => update({ upper })} /></Field>
      <Field label="最少像素数"><InputNumber aria-label="最少像素数" placeholder="默认 1" min={0} precision={0} value={spec.count ?? null} onChange={(count) => update({ count: count ?? undefined })} /></Field>
      <Field label="仅计算连通像素"><Switch aria-label="仅计算连通像素" checked={!!spec.connected} onChange={(connected) => update({ connected })} /></Field>
    </>}
    {(type === 'TemplateMatch' || type === 'FeatureMatch') && <Field label="模板 PNG"><Select aria-label="模板 PNG" mode="multiple" placeholder="选择已上传的 PNG"
      options={images} value={templatesFor(spec)} onChange={(templates) => update({ templates, template: undefined })} /></Field>}
    {(type === 'TemplateMatch' || type === 'FeatureMatch') && devices && uploadTemplate && <>
      <Button onClick={() => setCropping(true)}>从实机截取模板</Button>
      {cropping && <WorkflowCapture kind="roi" fixedMode="pixel" devices={devices} anchors={[]} close={() => setCropping(false)}
        uploadTemplate={async file => {
          await uploadTemplate(file);
          update({ templates: [...templatesFor(spec), file.name], template: undefined });
          setCropping(false);
        }} />}
    </>}
    {(type === 'TemplateMatch' || type === 'FeatureMatch') && <Flex align="center" justify="space-between">
      绿色遮罩<Switch aria-label="绿色遮罩" size="small" checked={!!spec.greenMask} onChange={greenMask => update({greenMask})} />
    </Flex>}
    {type === 'TemplateMatch' && confidence('匹配阈值', '默认 0.7', spec.threshold, (threshold) => update({ threshold }))}
    {type === 'FeatureMatch' && <>
      <Field label="特征检测器"><Select aria-label="特征检测器" placeholder="默认 SIFT" allowClear value={spec.detector}
        options={['SIFT', 'KAZE', 'AKAZE', 'BRISK', 'ORB'].map((value) => ({ value, label: value }))} onChange={(detector) => update({ detector })} /></Field>
      <Field label="最少匹配点数"><InputNumber aria-label="最少匹配点数" placeholder="默认 4" min={0} precision={0}
        value={spec.count ?? null} onChange={(count) => update({ count: count ?? undefined })} /></Field>
      {confidence('匹配比例', '默认 0.6', spec.ratio, (ratio) => update({ ratio }))}
    </>}
    {type === 'OCR' && <>
      {switchMode !== 'result' && <Field label="文字匹配">
        <Select aria-label="文字匹配" value={spec.exact ? spec.inverse ? 'not-equal' : 'equal' :
          spec.regex ? spec.inverse ? 'not-regex' : 'regex' : spec.inverse ? 'not-contains' : 'contains'}
          options={[
            { value: 'contains', label: '包含' }, { value: 'not-contains', label: '不包含' },
            { value: 'equal', label: '等于' }, { value: 'not-equal', label: '不等于' },
            { value: 'regex', label: '匹配正则' }, { value: 'not-regex', label: '不匹配正则' },
          ].filter(option => (!listener && !loopCondition) || !option.value.startsWith('not-'))} onChange={(mode) => update({
            exact: mode === 'equal' || mode === 'not-equal',
            regex: mode === 'regex' || mode === 'not-regex',
            inverse: mode.startsWith('not-'),
          })} />
      </Field>}
      <Values label="预期文字" values={spec.expected ?? []} update={(expected) => update({ expected })} />
      {confidence('文字置信度', '默认 0.3', spec.threshold, (threshold) => update({ threshold }))}
      {devices && <Button size="small" disabled={!devices.length} onClick={() => setTestingOcr(true)}>在预览画面测试匹配</Button>}
      {testingOcr && devices && (
        <OcrPreviewModal
          devices={devices}
          spec={spec}
          loopCondition={loopCondition}
          apply={(patch) => update(patch)}
          close={() => setTestingOcr(false)}
        />
      )}
    </>}
    {(type === 'OCR' || type === 'AndroidWidget' || type === 'TemplateMatch' || type === 'ColorMatch') && !loopCondition && !listener && (
      <Field label="复用上一步画面与识别">
        <Switch aria-label="复用上一步画面与识别" checked={!!spec.reuseScreen} onChange={(v) => update({ reuseScreen: v || undefined })} />
        <Typography.Text type="secondary" style={{ display: 'block', marginTop: 4, fontSize: 12 }}>
          同页连续点击多个按钮时开启，跳过重复截屏与控件树抓取（上一步会切换页面时请勿开启）。
        </Typography.Text>
      </Field>
    )}
    {kind && <>
      <Field label="ONNX 模型"><Select aria-label="ONNX 模型" placeholder="在资源面板上传模型" value={spec.model}
        options={models.filter((model) => model.kind === kind).map(({ name }) => ({ value: name, label: name }))}
        onChange={(model) => update({ model })} /></Field>
      <Values label="预期类别" numeric values={spec.expected ?? []} update={(expected) => update({ expected })} />
      <Values label="标签" values={spec.labels ?? []} update={(labels) => update({ labels: labels.map(String) })} />
      {kind === 'detect' && confidence('检测置信度', '默认 0.3', spec.threshold, (threshold) => update({ threshold }))}
    </>}
    {type === 'Custom' && <Field label="内置识别"><Select aria-label="内置识别"
      options={[{ value: 'CheckIsAndroid', label: '当前是 Android' }]} value={spec.customRecognition}
      onChange={(customRecognition) => update({ customRecognition })} /></Field>}
    {(type === 'And' || type === 'Or') && <Flex vertical gap="small">
      {conditions.map((condition, index) => <Card key={index} size="small" title={`条件 ${index + 1}`} extra={
        <Space size={0}>
          <Button type="text" size="small" aria-label={`上移条件 ${index + 1}`} icon={<ArrowUpOutlined />} disabled={index === 0} onClick={() => moveCondition(index, -1)} />
          <Button type="text" size="small" aria-label={`下移条件 ${index + 1}`} icon={<ArrowDownOutlined />} disabled={index + 1 === conditions.length} onClick={() => moveCondition(index, 1)} />
          <Button type="text" size="small" aria-label={`删除条件 ${index + 1}`} icon={<DeleteOutlined />} onClick={() => dropCondition(index)} />
        </Space>}>
        {condition.inline ? <>
          <Field label="条件别名"><Input aria-label={`条件 ${index + 1} 别名`} value={condition.alias ?? ''}
            onChange={(event) => updateCondition(index, { ...condition, alias: event.target.value || undefined })} /></Field>
          <RecognitionFields spec={condition.inline} update={(patch) => updateCondition(index, { ...condition, inline: { ...condition.inline!, ...patch } })}
            images={images} models={models} nodes={nodes} depth={depth + 1} devices={devices} uploadTemplate={uploadTemplate} />
        </> : <Field label="引用节点"><Select aria-label={`条件 ${index + 1} 引用节点`} placeholder="选择节点"
          value={condition.node || undefined} options={nodes} onChange={(node) => updateCondition(index, { node })} /></Field>}
      </Card>)}
      <Space wrap>
        <Button size="small" icon={<PlusOutlined />} onClick={() => update({ conditions: [...conditions, { inline: { recognition: 'OCR' } }] })}>添加识别条件</Button>
        <Button size="small" onClick={() => update({ conditions: [...conditions, { node: '' }] })}>引用节点</Button>
      </Space>
      {type === 'And' && conditions.length > 0 && <Field label="动作位置来源"><Select aria-label="动作位置来源"
        value={spec.boxIndex ?? 0} options={conditions.map((condition, i) => ({ value: i, label: condition.alias || `条件 ${i + 1}` }))}
        onChange={(boxIndex) => update({ boxIndex })} /></Field>}
    </Flex>}
  </>;
}
