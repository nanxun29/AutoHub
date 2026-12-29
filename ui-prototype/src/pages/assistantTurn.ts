export type ToolStep = {
  startedAt?: number;
  durationMs?: number;
  id: string;
  tool: string;
  label: string;
  status: 'running' | 'done';
  ok?: boolean;
  summary?: string;
  imageBase64?: string;
};

export type ChatPart = { type: 'text'; text: string } | { type: 'tool'; step: ToolStep };
type Section = { type: 'text'; text: string } | { type: 'tools'; steps: ToolStep[] };

type Turn = {
  turnMs?: number;
  model?: string;
  question?: unknown;
  reasoning?: string;
  proposal?: { valid: boolean };
};

export function presentTurn(msg: Turn, parts: ChatPart[], streaming: boolean) {
  const sections: Section[] = [];
  let calls = 0, failed = 0, pending = false;
  for (const part of parts) {
    const last = sections[sections.length - 1];
    if (part.type === 'text') {
      if (part.text.trim()) sections.push(part);
      continue;
    }
    calls++;
    if (part.step.ok === false) failed++;
    if (part.step.status === 'running') pending = true;
    if (last?.type === 'tools') last.steps.push(part.step);
    else sections.push({ type: 'tools', steps: [part.step] });
  }

  // Older sessions set model only in the successful done handler.
  const completed = msg.turnMs != null || Boolean(msg.model);
  const last = sections[sections.length - 1];
  const fold = completed && !streaming && !pending && !msg.question && msg.proposal?.valid !== false
    && last?.type === 'text' && (sections.length > 1 || Boolean(msg.reasoning));
  return { process: fold ? sections.slice(0, -1) : sections, reply: fold ? last.text : '', calls, failed };
}

const toolNames: Record<string, string> = {
  upsert_node: '写入节点', delete_node: '删除节点', connect_nodes: '连接节点',
  search_project: '搜索项目', search_templates: '搜索模板', validate_workflow: '校验流程',
  capture_widgets: '读取控件', capture_ocr: '识别文字', device_shell: '执行命令',
  run_draft_debug: '试跑草稿', todo_write: '更新任务进度',
};

export function toolSummary(steps: ToolStep[]) {
  if (steps.length === 1) return steps[0].label;
  const counts = new Map<string, number>();
  for (const step of steps) {
    const name = toolNames[step.tool] || step.label;
    counts.set(name, (counts.get(name) ?? 0) + 1);
  }
  const labels = [...counts].slice(0, 2).map(([name, n]) => n > 1 ? name + ' × ' + n : name);
  return labels.join('、') + (counts.size > 2 ? ' 等 ' + steps.length + ' 次调用' : '');
}
