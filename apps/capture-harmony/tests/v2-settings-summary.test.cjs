const test = require('node:test');
const assert = require('node:assert/strict');
const { load } = require('./support.cjs');

const {
  formatCacheBytes, serverHostLabel, serverSummary, cacheSummary, hasLocalCache,
  captureSummary, themeModeLabel, appearanceSummary,
  customizedPreferenceCount, clientVersionDisplay,
} = load('v2/SettingsSummary.ts');

const DEFAULT_PREFS = Object.freeze({
  theme: 'system', themeColor: 'blue', material: 'system', tabStyle: 'floating',
  lightFeedback: true, handedness: true, reduceMotion: false, animationSpeed: 'normal',
  defaultMode: 'auto', previewLines: 3, showCount: true, autoSendShare: false,
});
const CHANGED_VALUES = {
  theme: 'dark', themeColor: 'green', material: 'glass', tabStyle: 'standard',
  lightFeedback: false, handedness: false, reduceMotion: true, animationSpeed: 'fast',
  defaultMode: 'urls', previewLines: 6, showCount: false, autoSendShare: true,
};

test('缓存字节格式化：边界、KB 与 MB 精度', () => {
  assert.equal(formatCacheBytes(0), '0 KB');
  assert.equal(formatCacheBytes(-5), '0 KB');
  assert.equal(formatCacheBytes(NaN), '0 KB');
  assert.equal(formatCacheBytes(Infinity), '0 KB');
  assert.equal(formatCacheBytes(1), '1 KB');
  assert.equal(formatCacheBytes(1023), '1 KB');
  assert.equal(formatCacheBytes(1536), '2 KB');
  assert.equal(formatCacheBytes(1024 * 1024 - 1), '1024 KB');
  assert.equal(formatCacheBytes(1024 * 1024), '1 MB');
  assert.equal(formatCacheBytes(1.8 * 1024 * 1024), '1.8 MB');
  assert.equal(formatCacheBytes(12 * 1024 * 1024), '12 MB');
  assert.equal(formatCacheBytes(99.96 * 1024 * 1024), '100 MB');
  assert.equal(formatCacheBytes(100.4 * 1024 * 1024), '100 MB');
  assert.equal(formatCacheBytes(256.6 * 1024 * 1024), '257 MB');
});

test('服务端摘要：未连接、已连接已同步与未同步', () => {
  assert.equal(serverHostLabel('https://guizhi.couleurapp.com/'), 'guizhi.couleurapp.com');
  assert.equal(serverSummary(false, '', ''), '配置服务地址与访问令牌');
  assert.equal(serverSummary(true, 'https://guizhi.couleurapp.com/', '3 分钟前'),
    'guizhi.couleurapp.com · 3 分钟前同步');
  assert.equal(serverSummary(true, 'https://guizhi.couleurapp.com', ''),
    'guizhi.couleurapp.com');
});

test('离线缓存摘要：首页仅显示精简缓存占用', () => {
  assert.equal(hasLocalCache(0, 0, 0), false);
  assert.equal(hasLocalCache(0, 0, 10), true);
  assert.equal(cacheSummary(0, 0, 0), '暂无本机缓存');
  assert.equal(cacheSummary(12, 0, 2048), '已缓存 2 KB');
  assert.equal(cacheSummary(12, 3, 1.8 * 1024 * 1024), '已缓存 1.8 MB');
  assert.equal(cacheSummary(5, 2, 0), '已缓存 7 项内容');
});

test('收集偏好与外观摘要随设置动态变化', () => {
  assert.equal(captureSummary('auto', false), '自动识别 · 分享后留存草稿');
  assert.equal(captureSummary('urls', true), '采集链接 · 分享后自动提交');
  assert.equal(captureSummary('text', false), '保存文字 · 分享后留存草稿');
  assert.equal(themeModeLabel('system'), '跟随系统');
  assert.equal(themeModeLabel('light'), '浅色');
  assert.equal(themeModeLabel('dark'), '深色');
  assert.equal(appearanceSummary('海蓝', 'dark', false, '标准'), '海蓝 · 深色 · 标准动效');
  assert.equal(appearanceSummary('海蓝', 'system', true, '标准'), '海蓝 · 跟随系统 · 减少动效');
});

test('已修改偏好计数：全默认、单项、多项与 12 个字段逐一偏离', () => {
  assert.equal(Object.keys(DEFAULT_PREFS).length, 12);
  assert.equal(customizedPreferenceCount({ ...DEFAULT_PREFS }), 0);
  assert.equal(customizedPreferenceCount({ ...DEFAULT_PREFS, theme: 'dark' }), 1);
  assert.equal(customizedPreferenceCount({
    ...DEFAULT_PREFS, themeColor: 'green', handedness: false, previewLines: 6, autoSendShare: true,
  }), 4);
  for (const key of Object.keys(DEFAULT_PREFS)) {
    assert.equal(customizedPreferenceCount({ ...DEFAULT_PREFS, [key]: CHANGED_VALUES[key] }), 1, `${key} 偏离默认值应被识别`);
  }
  assert.equal(customizedPreferenceCount({ ...CHANGED_VALUES }), 12);
});

test('客户端版本展示格式', () => {
  assert.equal(clientVersionDisplay('2.0.0'), '2.0.0 · HarmonyOS NEXT');
  assert.equal(clientVersionDisplay('2.0.0 · 开发包'), '2.0.0 · 开发包 · HarmonyOS NEXT');
});

test('关于归知与恢复默认接线源码护栏：仅保留使用偏好内单一重置入口，不重复也不展示修改项数胶囊', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const ets = path.join(__dirname, '../entry/src/main/ets');
  const read = file => fs.readFileSync(path.join(ets, file), 'utf8');
  const page = read('components/SettingsPage.ets');
  for (const token of ['customizedPreferenceCount', 'PreferenceResetRow', 'AGPL-3.0', 'copyVersionInfo']) {
    assert.ok(page.includes(token), `SettingsPage.ets 应包含 ${token}`);
  }
  assert.equal((page.match(/this\.PreferenceResetRow\(/g) || []).length, 1, '恢复默认偏好只能在设置页出现一次');
  assert.ok(!page.includes('已修改 '), '恢复默认偏好不显示已修改项数胶囊');
  assert.ok(!page.includes('warning_soft'), '设置页与关于页不混入琥珀色图标底框');
  assert.ok(!/clientVersionDisplay\(this\.version\)[\s\S]{0,160}copyOption/.test(page),
    'Button 内的版本号 Text 不得挂 copyOption，否则会拦截整行单击复制');
  assert.match(read('pages/Index.ets'), /onNotice: \(message: string\) => \{ this\.showNotice\(message\); \}/);
  assert.match(read('services/AppPreferences.ets'), /class AppPreferences implements PreferenceSnapshot/);
});

test('设置页接线源码护栏：缓存字节随运行时刷新并传入设置页，隐私子页不再重复连接入口', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const ets = path.join(__dirname, '../entry/src/main/ets');
  const read = file => fs.readFileSync(path.join(ets, file), 'utf8');
  const index = read('pages/Index.ets');
  assert.match(index, /@State cacheBytes: number = 0;/);
  assert.match(index, /this\.cacheBytes = this\.runtime\.cacheBytes\(\);/);
  assert.match(index, /index === 3 && this\.runtime\) this\.cacheBytes = this\.runtime\.cacheBytes\(\)/);
  assert.match(index, /lastSyncedAt: this\.lastSyncedAt, cacheBytes: this\.cacheBytes/);
  const page = read('components/SettingsPage.ets');
  assert.ok(!page.includes('管理归知服务端连接'), '隐私子页不得再放连接入口');
  assert.ok(!page.includes('同步与隐私'), '入口与子页统一改名为“离线缓存与安全”');
  assert.match(page, /pendingConfirm === key/);
  assert.match(read('services/V2Runtime.ets'), /cacheBytes\(\): number/);
  assert.match(read('services/MediaCacheStore.ets'), /byteSize\(\): number/);
  assert.match(read('services/SyncCacheStore.ets'), /byteSize\?\(\): number;/);
});
