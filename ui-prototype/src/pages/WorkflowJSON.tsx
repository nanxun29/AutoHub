import { json as jsonLanguage, jsonParseLinter } from '@codemirror/lang-json';
import { linter } from '@codemirror/lint';
import CodeMirror, { type ReactCodeMirrorRef } from '@uiw/react-codemirror';
import { Alert, Button, Flex, Space, Spin, Tabs, theme } from 'antd';
import { applyEdits, format } from 'jsonc-parser';
import { useEffect, useRef, useState } from 'react';
import { APIError, api, json } from '../api';

type Document = 'pipeline' | 'manifest';
type Documents = Record<Document, string>;
const labels: Record<Document, string> = { pipeline: 'Pipeline JSON', manifest: 'plugin.json' };
const extensions = [jsonLanguage(), linter(jsonParseLinter())];

export function WorkflowJSON<Graph>({ graph, exportKey, visible, locked, dirty, disabled, onDirty, onApply }: {
  graph: Graph;
  exportKey: string;
  visible: boolean;
  locked: boolean;
  dirty: boolean;
  disabled: boolean;
  onDirty: (dirty: boolean) => void;
  onApply: (graph: Graph) => void;
}) {
  const { token } = theme.useToken();
  const [active, setActive] = useState<Document>('pipeline');
  const [baseline, setBaseline] = useState<Documents>();
  const [contents, setContents] = useState<Documents>();
  const [loading, setLoading] = useState(true);
  const [applying, setApplying] = useState(false);
  const [error, setError] = useState<{ message: string; document?: Document; line?: number; column?: number }>();
  const editors = useRef<Partial<Record<Document, ReactCodeMirrorRef>>>({});
  const exportedKey = useRef<string | undefined>(undefined);
  const currentGraph = useRef(graph);
  useEffect(() => { currentGraph.current = graph; }, [graph]);

  useEffect(() => {
    if (dirty || !visible || exportedKey.current === exportKey) return;
    const controller = new AbortController();
    setLoading(true);
    const timer = window.setTimeout(() => {
      void api<Documents>('/workflows/json/export', { ...json('POST', currentGraph.current), signal: controller.signal })
        .then((documents) => {
          if (controller.signal.aborted) return;
          setBaseline(documents);
          setContents(documents);
          exportedKey.current = exportKey;
          setError(undefined);
        })
        .catch((err: Error) => {
          if (!controller.signal.aborted) setError({ message: err.message });
        })
        .finally(() => {
          if (!controller.signal.aborted) setLoading(false);
        });
    }, 180);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [exportKey, dirty, visible]);

  function selectError(document: Document, line: number, column: number) {
    const view = editors.current[document]?.view;
    if (!view) return;
    const row = view.state.doc.line(Math.min(line, view.state.doc.lines));
    const offset = row.from + Array.from(row.text).slice(0, column - 1).join('').length;
    view.dispatch({ selection: { anchor: Math.min(row.to, offset) }, scrollIntoView: true });
    view.focus();
  }

  useEffect(() => {
    if (error?.document && error.line && error.column) selectError(error.document, error.line, error.column);
  }, [error]);

  function change(document: Document, value: string) {
    if (!contents || !baseline || disabled || applying || loading || contents[document] === value) return;
    const revised = { ...contents, [document]: value };
    setContents(revised);
    setError(undefined);
    onDirty(revised.pipeline !== baseline.pipeline || revised.manifest !== baseline.manifest);
  }

  async function apply() {
    if (!contents || disabled || applying || !dirty) return;
    setApplying(true);
    setError(undefined);
    try {
      const revised = await api<Graph>('/workflows/json/apply', json('POST', { ...contents, graph, locked }));
      exportedKey.current = undefined;
      setLoading(true);
      onApply(revised);
    } catch (failure) {
      const details = failure instanceof APIError ? failure.details : undefined;
      const document = details?.document === 'manifest' || details?.document === 'pipeline' ? details.document : undefined;
      if (document) setActive(document);
      setError({ message: (failure as Error).message, document, line: details?.line, column: details?.column });
    } finally {
      setApplying(false);
    }
  }

  return <Flex vertical gap="small" className="workflow-json" aria-busy={loading || applying}>
    {error && <Alert type="error" showIcon title={[
      error.document && labels[error.document],
      error.line && `第 ${error.line} 行，第 ${error.column} 列`,
      error.message,
    ].filter(Boolean).join(' · ')} />}
    {!contents ? loading && <Spin /> : <>
      <Tabs activeKey={active} onChange={(key) => setActive(key as Document)} items={(Object.keys(labels) as Document[]).map((document) => ({
        key: document,
        label: labels[document],
        children: <CodeMirror
          ref={(instance) => { editors.current[document] = instance ?? undefined; }}
          value={contents[document]} onChange={(value) => change(document, value)}
          theme={token.colorBgBase === '#000' ? 'dark' : 'light'} extensions={extensions}
          aria-label={labels[document]} height="var(--workflow-code-height)"
          editable={!loading && !applying && !disabled}
          readOnly={loading || applying || disabled}
          basicSetup={{ foldGutter: true, highlightActiveLine: true, lintKeymap: true }}
        />,
      }))} />
      <Space wrap>
        <Button size="small" disabled={loading || applying || disabled} onClick={() =>
          change(active, applyEdits(contents[active], format(contents[active], undefined, { tabSize: 2, insertSpaces: true })))
        }>格式化</Button>
        <Button size="small" disabled={!dirty || applying || disabled} onClick={() => {
          setContents(baseline);
          setError(undefined);
          onDirty(false);
        }}>放弃改动</Button>
        <Button size="small" type="primary" disabled={!dirty || loading || disabled} loading={applying} onClick={() => void apply()}>应用 JSON</Button>
      </Space>
    </>}
  </Flex>;
}
