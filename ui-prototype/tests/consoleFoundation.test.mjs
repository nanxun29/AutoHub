import test from 'node:test';
import assert from 'node:assert/strict';
import {
  buildConfirmCopy,
  classifyErrorAdvice,
  formatBytes,
  formatCount,
  formatDuration,
  formatPercent,
  getDeviceStatusMeta,
  getRunStatusMeta,
  sanitizeSensitiveText,
  searchGlossary,
} from '../src/pages/console/terminology.ts';
import {
  clearErrorsBySource,
  clearTransientErrors,
  createUndoEntry,
  DEFAULT_NOTIFICATION_PREFS,
  isUndoExpired,
  loadNotificationPrefs,
  mergeAggregatedError,
  saveNotificationPrefs,
  shouldShowSuccessToast,
} from '../src/pages/console/feedbackStore.ts';

test('V01 glossary search matches terms, aliases, and categories', () => {
  assert.ok(searchGlossary('').length >= 10);
  assert.ok(searchGlossary('强停').some((item) => item.term === '强停'));
  assert.ok(searchGlossary('状态未知').some((item) => item.term === '设备状态待核实'));
  assert.equal(searchGlossary('not_existing_term_xyz').length, 0);
});

test('V04, P10, S11 status mapping handles known and unknown statuses safely', () => {
  assert.equal(getRunStatusMeta('done').tone, 'success');
  assert.equal(getRunStatusMeta('unconfirmed').symbol, 'question');
  const unknown = getRunStatusMeta('custom_future_state');
  assert.equal(unknown.tone, 'warning');
  assert.match(unknown.label, /状态未知/);

  assert.equal(getDeviceStatusMeta('online').tone, 'success');
  assert.equal(getDeviceStatusMeta('unconfirmed').symbol, 'question');
  assert.equal(getDeviceStatusMeta('weird').code, 'unknown');
});

test('V06 unit formatters distinguish zero from unknown/unavailable', () => {
  assert.equal(formatDuration(0), '0 ms');
  assert.equal(formatDuration(null), '未知');
  assert.equal(formatDuration(undefined), '未知');
  assert.equal(formatDuration(1500), '1.5 秒');
  assert.equal(formatDuration(90000), '1 分 30 秒');

  assert.equal(formatBytes(0), '0 B');
  assert.equal(formatBytes(null), '未知');
  assert.equal(formatBytes(1024 * 1024), '1.0 MB');

  assert.equal(formatPercent(0), '0%');
  assert.equal(formatPercent(1), '100%');
  assert.equal(formatPercent(null), '未知');
  assert.equal(formatCount(0, '次'), '0 次');
  assert.equal(formatCount(undefined, '次'), '未知');
});

test('F22 & V10 redact sensitive secrets and provide structured recovery advice', () => {
  const raw = 'Authorization: Bearer abcdef1234567890 sk-secret12345678 token=myToken 验证码=123456';
  const clean = sanitizeSensitiveText(raw);
  assert.ok(!clean.includes('abcdef1234567890'));
  assert.ok(!clean.includes('sk-secret12345678'));
  assert.ok(!clean.includes('myToken'));
  assert.ok(!clean.includes('123456'));

  const netErr = classifyErrorAdvice('Failed to fetch', 503);
  assert.equal(netErr.transient, true);
  assert.ok(netErr.steps.length >= 1);

  const authErr = classifyErrorAdvice('未登录', 401);
  assert.equal(authErr.transient, false);

  const confirm = buildConfirmCopy({ action: '删除', target: '测试任务', count: 3, consequences: ['记录会保留。'], irreversible: true });
  assert.match(confirm.title, /共 3 项/);
  assert.match(confirm.description, /此操作不可撤销/);
});

test('X01, X02, X07, X08, X10, X14, X15 feedback store deduplicates errors, persists prefs, and expires undo', () => {
  let list = mergeAggregatedError([], { source: 'workspace', message: '网络超时', transient: true, now: 1000 });
  list = mergeAggregatedError(list, { source: 'workspace', message: '网络超时', transient: true, now: 2000 });
  assert.equal(list.length, 1);
  assert.equal(list[0].count, 2);
  assert.equal(list[0].lastAt, 2000);

  list = mergeAggregatedError(list, { source: 'action', message: '参数无效', transient: false, now: 3000 });
  assert.equal(clearTransientErrors(list).length, 1);
  assert.equal(clearErrorsBySource(list, 'action').length, 1);

  const db = new Map();
  globalThis.localStorage = { getItem: (k) => db.get(k) ?? null, setItem: (k, v) => db.set(k, v) };
  saveNotificationPrefs({ suppressRoutineSuccess: true, maxConcurrentToasts: 3, desktopAlerts: false });
  const loaded = loadNotificationPrefs();
  assert.equal(loaded.maxConcurrentToasts, 3);
  assert.equal(shouldShowSuccessToast(loaded, { visibleOnPage: true }), false);
  assert.equal(shouldShowSuccessToast(loaded, { visibleOnPage: true, critical: true }), true);
  assert.equal(shouldShowSuccessToast({ ...DEFAULT_NOTIFICATION_PREFS, suppressRoutineSuccess: false }, { visibleOnPage: true }), true);

  const undo = createUndoEntry('隐藏区块', () => {}, 5000, 10000);
  assert.equal(isUndoExpired(undo, 14000), false);
  assert.equal(isUndoExpired(undo, 15001), true);
  delete globalThis.localStorage;
});
