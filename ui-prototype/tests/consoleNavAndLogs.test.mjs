import test from 'node:test';
import assert from 'node:assert/strict';
import {
  clearRecentVisits,
  DEFAULT_OVERVIEW_SECTIONS,
  findRouteMeta,
  loadOverviewSections,
  loadViewSnapshot,
  moveOverviewSection,
  pruneQuickEntries,
  recordRecentVisit,
  resetOverviewSections,
  saveViewSnapshot,
  toggleFavorite,
  toggleOverviewSection,
} from '../src/pages/console/navigationStore.ts';
import {
  compactRunEvents,
  filterRunEvents,
  formatLogDuration,
  groupRunEvents,
  nextFollowScrollState,
  summarizeRunLogs,
} from '../src/pages/runLogs.ts';
import {
  classifyViewportBand,
  computeKeyboardInset,
  resolveAIDrawerLayout,
  resolveNarrowEditorPanels,
} from '../src/pages/console/responsiveShell.ts';

test('Q01-Q12 & R05 navigation store, recent visits, favorites, view snapshot, and overview customization', () => {
  const ls = new Map();
  const ss = new Map();
  globalThis.localStorage = { getItem: (k) => ls.get(k) ?? null, setItem: (k, v) => ls.set(k, v) };
  globalThis.sessionStorage = { getItem: (k) => ss.get(k) ?? null, setItem: (k, v) => ss.set(k, v) };

  assert.equal(findRouteMeta('/diagnostics').name, '诊断与性能');
  assert.equal(findRouteMeta('/plugin-editor').path, '/plugins');

  let recent = [];
  for (let i = 0; i < 10; i++) {
    recent = recordRecentVisit(recent, { id: `dev:${i}`, kind: 'device', label: `设备 ${i}`, path: '/devices', entityId: `d${i}` }, 100 + i);
  }
  assert.equal(recent.length, 8);
  const pruned = pruneQuickEntries(recent, { deviceIds: new Set(['d9', 'd8']), pluginIds: new Set() });
  assert.equal(pruned.length, 2);
  assert.equal(clearRecentVisits().length, 0);

  let favs = toggleFavorite([], { id: 'page:/logs', kind: 'page', label: '执行记录', path: '/logs' });
  assert.equal(favs.length, 1);
  favs = toggleFavorite(favs, { id: 'page:/logs', kind: 'page', label: '执行记录', path: '/logs' });
  assert.equal(favs.length, 0);

  saveViewSnapshot('/logs', { filter: 'timeout', page: 3, scrollY: 420 });
  assert.deepEqual(loadViewSnapshot('/logs'), { filter: 'timeout', page: 3, scrollY: 420 });

  let sections = loadOverviewSections();
  assert.equal(sections.length, DEFAULT_OVERVIEW_SECTIONS.length);
  sections = toggleOverviewSection(sections, 'upcoming');
  assert.equal(sections.find((s) => s.id === 'upcoming')?.visible, false);
  const firstId = sections[0].id;
  sections = moveOverviewSection(sections, firstId, 1);
  assert.equal(sections[1].id, firstId);
  sections = resetOverviewSections();
  assert.equal(sections[0].id, DEFAULT_OVERVIEW_SECTIONS[0].id);
  assert.equal(sections.find((s) => s.id === 'upcoming')?.visible, true);

  delete globalThis.localStorage;
  delete globalThis.sessionStorage;
});

test('S10, S15, S16 runLogs summary, error filtering, and follow-scroll state', () => {
  const events = [
    { runId: 'r1', sequence: 1, status: 'running', progress: 10, currentItem: 1, message: '开始执行任务', createdAt: '2026-12-20T10:00:00Z' },
    { runId: 'r1', sequence: 2, status: 'running', progress: 40, currentItem: 1, message: '节点「登录按钮」识别超时 Authorization: Bearer secretToken12345', createdAt: '2026-12-20T10:00:12Z' },
    { runId: 'r1', sequence: 3, status: 'failed', progress: 40, currentItem: 1, message: '执行失败', createdAt: '2026-12-20T10:00:15Z' },
  ];

  assert.equal(compactRunEvents(events).length, 3);
  const onlyErr = filterRunEvents(events, { onlyErrors: true });
  assert.equal(onlyErr.length, 2);
  const byQuery = filterRunEvents(events, { query: '登录按钮' });
  assert.equal(byQuery.length, 1);

  const summary = summarizeRunLogs(
    { status: 'failed', createdAt: '2026-12-20T10:00:00Z', hasFailureImage: true, items: [{ name: '签到', pluginId: 'p1', version: '1.0' }], currentItem: 1 },
    events,
  );
  assert.equal(summary.durationMs, 15000);
  assert.equal(summary.errorCount, 2);
  assert.ok(!summary.keyMessage.includes('secretToken12345'));

  const readingHistory = nextFollowScrollState(10, 14, true, 2);
  assert.deepEqual(readingHistory, { unreadCount: 6, shouldAutoScroll: false });
  const atLatest = nextFollowScrollState(14, 16, false, 6);
  assert.deepEqual(atLatest, { unreadCount: 0, shouldAutoScroll: true });
});

test('Z07-Z12 responsive shell helpers handle narrow editor steps, AI drawer, keyboard inset, and viewport bands', () => {
  assert.deepEqual(resolveNarrowEditorPanels('properties', false), {
    showTools: false,
    showProperties: false,
    effectiveStep: 'canvas',
  });
  assert.deepEqual(resolveNarrowEditorPanels('properties', true), {
    showTools: false,
    showProperties: true,
    effectiveStep: 'properties',
  });

  assert.equal(computeKeyboardInset(844, 820), 0);
  assert.equal(computeKeyboardInset(844, 520), 324);

  assert.equal(resolveAIDrawerLayout(390).fullscreen, true);
  assert.equal(resolveAIDrawerLayout(1024).fullscreen, false);
  assert.equal(classifyViewportBand(390), 'narrow');
  assert.equal(classifyViewportBand(1024), 'tablet');
  assert.equal(classifyViewportBand(1440), 'desktop');
});

test('groupRunEvents merges node micro-events, attaches __sf_ timings, and splits subflow stage prefixes', () => {
  const events = [
    { runId: 'r1', sequence: 1, status: 'running', progress: 10, currentItem: 1, message: '节点「阶段3：分享到朋友圈并取消 / 等详情页加载」· 等待完成', createdAt: '2026-12-26T04:37:58Z' },
    { runId: 'r1', sequence: 2, status: 'running', progress: 15, currentItem: 1, message: '节点耗时 · __sf_69dbed03818e_WaitDetail · 202 ms · 成功', createdAt: '2026-12-26T04:37:58Z' },
    { runId: 'r1', sequence: 3, status: 'running', progress: 20, currentItem: 1, message: '节点「阶段3：分享到朋友圈并取消 / 等详情页加载」· 等待识别「阶段3：分享到朋友圈并取消 / 详情页点右下角分享图标」', createdAt: '2026-12-26T04:38:01Z' },
    { runId: 'r1', sequence: 4, status: 'running', progress: 30, currentItem: 1, message: '节点「阶段3：分享到朋友圈并取消 / 详情页点右下角分享图标」· 正在点击', createdAt: '2026-12-26T04:38:07Z' },
    { runId: 'r1', sequence: 5, status: 'running', progress: 35, currentItem: 1, message: '节点耗时 · __sf_69dbed03818e_ClickDetailShare · 4080 ms · 成功', createdAt: '2026-12-26T04:38:07Z' },
    { runId: 'r1', sequence: 6, status: 'running', progress: 40, currentItem: 1, message: '节点「阶段3：分享到朋友圈并取消 / 详情页点右下角分享图标」· 点击成功', createdAt: '2026-12-26T04:38:07Z' },
    { runId: 'r1', sequence: 7, status: 'running', progress: 45, currentItem: 1, message: '节点「阶段3：分享到朋友圈并取消 / 详情页点右下角分享图标」· 等待识别「阶段3：分享到朋友圈并取消 / 分享面板点「朋友圈」（OCR）」', createdAt: '2026-12-26T04:38:07Z' },
  ];

  const grouped = groupRunEvents(events);
  assert.equal(grouped.length, 3);
  assert.equal(grouped[0].kind, 'step');
  assert.equal(grouped[0].stage, '阶段3：分享到朋友圈并取消');
  assert.equal(grouped[0].node, '等详情页加载');
  assert.equal(grouped[0].durationMs, 202);
  assert.equal(grouped[0].status, 'ok');

  assert.equal(grouped[1].kind, 'step');
  assert.equal(grouped[1].stage, '阶段3：分享到朋友圈并取消');
  assert.equal(grouped[1].node, '详情页点右下角分享图标');
  assert.equal(grouped[1].action, '点击成功');
  assert.equal(grouped[1].durationMs, 4080);
  assert.equal(grouped[1].events.length, 4);

  assert.equal(grouped[2].kind, 'step');
  assert.equal(grouped[2].node, '分享面板点「朋友圈」（OCR）');
  assert.equal(grouped[2].action, '等待识别');
  assert.equal(grouped[2].status, 'running');

  assert.equal(formatLogDuration(202), '202ms');
  assert.equal(formatLogDuration(4080), '4.1s');
  assert.equal(formatLogDuration(65000), '1m 5s');
});

