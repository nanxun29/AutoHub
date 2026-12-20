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
