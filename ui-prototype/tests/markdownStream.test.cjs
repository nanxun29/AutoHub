const { test } = require('node:test');
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');

if (process.argv[2] === 'render') {
  const ts = require('typescript');
  const fs = require('node:fs');
  const path = require('node:path');
  const file = path.join(__dirname, '../src/pages/MarkdownView.tsx');
  const {outputText} = ts.transpileModule(fs.readFileSync(file, 'utf8'), {
    compilerOptions: {module: ts.ModuleKind.CommonJS, jsx: ts.JsxEmit.ReactJSX, target: ts.ScriptTarget.ES2022}
  });
  const result = {};
  new Function('exports', 'require', outputText)(result, require);
  const render = result.default;
  for (const text of ['## 标题', '```json title\n{}\n```', '- 示例\n1. 测试', '> 文字', '|列|\n|---|\n|行|']) {
    for (let i = 0; i <= text.length; i++) {
      assert.ok(render({content: text.slice(0, i)}));
    }
  }
} else {
  test('streaming Markdown prefixes always terminate', () => {
    const child = spawnSync(process.execPath, [__filename, 'render'], { timeout: 15000, encoding: 'utf8' });
    assert.equal(child.status, 0, child.error?.message || child.stderr);
  });
}
