const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');
const { load, clock, settle, createPage } = require('./support.cjs');

const router = load('v2/ClientCaptureRouter.ts');
const scripts = load('v2/ClientCaptureScripts.ts');
const protocol = load('v2/ServerProtocol.ts');
const syncModel = load('v2/SyncModel.ts');
const askModel = load('v2/AskModel.ts');

const {
  detectHighRiskRoute,
  splitMixedInput,
  stripShareBoilerplateNote,
  parseArkWebExtractResult,
  buildClientPayloadRequest,
  findMustClientCaptureTarget,
  hasMustClientCaptureUrl,
  isShareRedirectHost
} = router;

test('M2-4: detectHighRiskRoute 准确识别高风控平台域名', () => {
  assert.equal(detectHighRiskRoute('https://www.xiaohongshu.com/explore/123').platform, 'xiaohongshu');
  assert.equal(detectHighRiskRoute('https://xhslink.com/a/xyz').highRisk, true);
  assert.equal(detectHighRiskRoute('https://mp.weixin.qq.com/s/abc').platform, 'wechat');
  assert.equal(detectHighRiskRoute('https://www.douyin.com/video/1').platform, 'douyin');
  assert.equal(detectHighRiskRoute('https://b23.tv/abc').platform, 'bilibili');
  assert.equal(detectHighRiskRoute('https://linux.do/t/topic/1').platform, 'linuxdo');
  assert.equal(detectHighRiskRoute('https://www.v2ex.com/t/123').platform, 'v2ex');
  assert.equal(detectHighRiskRoute('https://docs.python.org/3/').highRisk, false);
});

test('M2-4: splitMixedInput 保留混合输入中的随手附言为 userNote', () => {
  const mixed = splitMixedInput('这篇架构复盘很关键 https://example.com/post?a=1 值得参考', 'auto');
  assert.deepEqual(Array.from(mixed.urls), ['https://example.com/post?a=1']);
  assert.equal(mixed.userNote, '这篇架构复盘很关键 值得参考');

  const textMode = splitMixedInput('按纯文字保存 https://example.com/a', 'text');
  assert.equal(textMode.urls.length, 0);
  assert.equal(textMode.textOnly, '按纯文字保存 https://example.com/a');
});

test('M2-4: parseArkWebExtractResult 与 buildClientPayloadRequest 兼容双层 JSON 引号并校验边界', () => {
  const inner = JSON.stringify({
    url: 'https://mp.weixin.qq.com/s/test123',
    title: '  公众号深度文章  ',
    html: '<html><body><div id="js_content">正文</div></body></html>',
    ssrJson: '{"author":"tester"}'
  });
  // 模拟 ArkWeb runJavaScript 返回的双层编码字符串
  const parsed = parseArkWebExtractResult(JSON.stringify(inner));
  const payload = buildClientPayloadRequest('https://fallback.invalid', parsed, ' 我的批注 ', 'col-1', ['AI', 'AI', '鸿蒙']);
  assert.equal(payload.url, 'https://mp.weixin.qq.com/s/test123');
  assert.equal(payload.platform, 'wechat');
  assert.equal(payload.title, '公众号深度文章');
  assert.equal(payload.userNote, '我的批注');
  assert.deepEqual(Array.from(payload.tagNames), ['AI', '鸿蒙']);

  // 非法 SSR JSON 会被安全丢弃但保留 HTML
  const badSsr = buildClientPayloadRequest('https://example.com/a', { url: 'https://example.com/a', title: 'T', html: '<p>ok</p>', ssrJson: '{broken' });
  assert.equal(badSsr.ssrJson, '');
  assert.equal(badSsr.html, '<p>ok</p>');

  assert.throws(() => buildClientPayloadRequest('https://example.com/a', { url: 'https://example.com/a', title: 'T', html: '  ', ssrJson: '' }), /为空/);
});

test('M2 端到端控制逻辑: Index.ets 直连服务端、同步、编辑批注与端侧抓取提交流程', async () => {
  const time = clock();
  const calls = [];
  const sampleItem = {
    id: 'k1', title: '已同步条目', content: '正文', summary: null, transcript: null,
    itemType: 'webpage', status: 'active', collectionId: null, isFavorite: false, isPinned: false,
    reviewStatus: null, userNote: '', sourceOrigin: 'capture', deletedAt: null,
    createdAt: 100, updatedAt: 200, sourceUri: 'https://example.com/1', platform: 'web', tagIds: []
  };
  const fakeRuntime = {
    connection: undefined,
    snapshot: new syncModel.SyncSnapshot(),
    cache: { clear: () => {}, load: () => new syncModel.SyncSnapshot() },
    cacheBytes: () => 0,
    queue: {
      editor: '',
      mode: 'auto',
      drafts: [],
      snapshot: function () { return { editor: this.editor, mode: this.mode, drafts: this.drafts.slice() }; },
      edit: async function (input, mode) { this.editor = input; this.mode = mode; },
      enqueue: async function (id) {
        const d = { requestId: id, input: this.editor, mode: this.mode, attempted: false, binding: '', createdAt: 10, lastError: '', lastErrorAt: 0 };
        this.drafts.unshift(d);
        this.editor = '';
      },
      remove: async function (id) { this.drafts = this.drafts.filter(x => x.requestId !== id); },
      restoreForEdit: async function () {}
    },
    connect: async function (conn) {
      calls.push(['connect', conn.origin]);
      this.connection = conn;
      return { ok: true, authenticated: true, kind: 'device', version: '2.0.0-e98fe31b', deviceId: 'dev-1' };
    },
    syncAll: async function () {
      calls.push(['syncAll']);
      this.snapshot.items = [sampleItem];
      this.snapshot.wikiPages = [{ id: 'w1', title: 'Wiki1', kind: 'topic', summary: '', body: 'b', aliasesJson: null, generatedAt: null, manualEditedAt: null, createdAt: 1, updatedAt: 2 }];
      this.snapshot.lastSyncedAt = 5000;
      return this.snapshot;
    },
    updateItem: async function (id, patch) {
      calls.push(['updateItem', id, patch]);
      const updated = { ...sampleItem, ...patch };
      this.snapshot.items = [updated];
      return updated;
    },
    submitDraft: async function (draft) {
      calls.push(['submitDraft', draft.requestId]);
      await this.queue.remove(draft.requestId);
      return { kind: 'import', count: 1, summary: '已提交 1 个链接（保留个人批注）' };
    },
    submitClientPayload: async function (payload, draftId) {
      calls.push(['submitClientPayload', payload.url, draftId]);
      if (draftId) await this.queue.remove(draftId);
      return { ok: true, duplicate: false, taskId: 'task-9', itemId: null };
    },
    ask: async function (mode, question, itemId) {
      calls.push(['ask', mode, question, itemId]);
      return {
        ok: true,
        answer: '服务端问答回复 [1]',
        model: 'gpt-test',
        usedFallback: false,
        truncated: false,
        warnings: [],
        citations: [{ ordinal: 1, kind: 'item', id: 'k1', title: '已同步条目', snippet: '摘录' }]
      };
    },
    listImports: async function () {
      calls.push(['listImports']);
      return {
        entries: [{ id: 'imp-1', displayName: '测试采集', status: 'failed', error: '超时', createdAt: 10, updatedAt: 20 }],
        active: [],
        total: 1
      };
    },
    retryImport: async function (id) {
      calls.push(['retryImport', id]);
    },
    fetchThemedReadingHtml: async function (id) {
      calls.push(['fetchThemedReadingHtml', id]);
      return { success: true, document: '<h1>AI阅读页</h1>', stale: false };
    }
  };

  const { Index } = load('pages/Index.ets', {
    '../services/ThemePalette': load('services/ThemePalette.ets', {}, { '$r': n => n }),
    '../services/AppPreferences': { AppPreferences: class { constructor() { this.themeColor = 'blue'; this.theme = 'system'; this.defaultMode = 'auto'; this.autoSendShare = false; this.handedness = false; } }, applyColorMode: () => {} },
    '../services/HoldingHandObserver': { HoldingHandObserver: class { start() {} stop() {} } },
    '../services/Layout': load('services/Layout.ets'),
    '../services/Haptics': { hapticSuccess: () => {}, hapticTap: () => {} },
    '../core/EditorAutosave': load('core/EditorAutosave.ts'),
    '../core/CaptureParser': load('core/CaptureParser.ts', { './Protocol': load('core/Protocol.ts') }),
    '../core/PendingDelete': load('core/PendingDelete.ts'),
    '../core/Selection': load('core/Selection.ts'),
    '../core/SendingState': load('core/SendingState.ts'),
    '../v2/ServerProtocol': protocol,
    '../v2/SyncModel': syncModel,
    '../v2/ClientCaptureRouter': router,
    '../v2/AskModel': askModel,
    '../core/EditorPaste': load('core/EditorPaste.ts'),
    '@kit.ArkTS': { util: { generateRandomUUID: () => 'uuid-1' } }
  }, { ...time.globals, $r: n => n }, true);

  const ui = new Index();
  ui.runtime = fakeRuntime;
  ui.ready = true;
  ui.animate = fn => fn();
  ui.tabsController = { changeIndex: () => {} };

  // 1. 手动连接并自动同步：首次连接同步成功后自动收起连接面板，若从设置页发起则自动切回知识库
  ui.selectedTab = 3;
  ui.showConnect = true;
  await ui.connectManual('https://guizhi.couleurapp.com', 'gzt_validtoken123456', 'Mate80');
  assert.equal(ui.connected, true);
  assert.equal(ui.items.length, 1);
  assert.equal(ui.wikiPages.length, 1);
  assert.equal(ui.showConnect, false, '连接并同步成功后应自动收起连接面板');
  assert.equal(ui.selectedTab, 0, '从设置页首次连接同步到数据后应切回知识库页');

  // 2. 详情页编辑个人批注 userNote
  await ui.updateItemFromDetail('k1', { userNote: '真机实测批注' });
  assert.equal(ui.activeItem.userNote, '真机实测批注');

  // 3. 收集草稿并直连发送
  ui.input = '我的想法 https://example.com/article';
  ui.mode = 'auto';
  const saved = await ui.saveDraft();
  assert.equal(ui.drafts.length, 1);
  const ok = await ui.sendDraft(saved);
  assert.equal(ok, true);
  assert.equal(ui.drafts.length, 0);

  // 4. 高风控平台端侧抓取回传 /api/capture/client-payload（与连接/编辑面板互斥）
  ui.openConnectSheet();
  assert.equal(ui.showConnect, true);
  assert.equal(ui.showEditor, false);
  assert.equal(ui.showClientCapture, false);
  ui.openEditor();
  assert.equal(ui.showEditor, true);
  assert.equal(ui.showConnect, false);
  ui.openClientCapture('https://mp.weixin.qq.com/s/demo', '批注', '');
  assert.equal(ui.showClientCapture, true);
  assert.equal(ui.showEditor, false);
  assert.equal(ui.showConnect, false);
  assert.equal(ui.showAsk, false);

  // 4b. 全库与围绕本文 AI 问答及引用跳转
  ui.openKnowledgeAsk();
  assert.equal(ui.showAsk, true);
  assert.equal(ui.showClientCapture, false);
  await ui.submitAsk('测试全库提问');
  assert.equal(ui.askTurns.length, 1);
  assert.equal(ui.askTurns[0].answer, '服务端问答回复 [1]');
  ui.openCitation(ui.askTurns[0].citations[0]);
  assert.equal(ui.showAsk, false);
  assert.equal(ui.activeItem.id, 'k1');

  // 4c. Wiki 引用直达详情与系统返回键先退回列表
  ui.activeItem = null;
  ui.openCitation({ ordinal: 2, kind: 'wiki', id: 'w1', title: 'Wiki1', snippet: '' });
  assert.equal(ui.activeWikiPage.id, 'w1');
  assert.equal(ui.barHidden(), true);
  assert.equal(ui.onBackPress(), true);
  assert.equal(ui.activeWikiPage, null);

  // 4d. 服务端处理队列读取与失败重试
  await ui.refreshImports();
  assert.equal(ui.importTasks.length, 1);
  await ui.retryImportTask('imp-1');
  assert.equal(calls.some(c => c[0] === 'retryImport' && c[1] === 'imp-1'), true);
  const themed = await ui.fetchThemedReading('k1');
  assert.equal(themed.success, true);

  ui.openClientCapture('https://mp.weixin.qq.com/s/demo', '批注', '');
  await ui.handleClientPayloadSubmit({
    url: 'https://mp.weixin.qq.com/s/demo', platform: 'wechat', html: '<p>hi</p>', ssrJson: '',
    title: '演示', userNote: '批注', collectionId: '', tagNames: []
  });
  assert.equal(ui.showClientCapture, false);
  assert.match(ui.notice, /端侧页面载荷已提交/);
  await settle();
  assert.equal(calls.some(c => c[0] === 'submitClientPayload'), true);

  // 5. 多选与 8 秒撤销删除
  const d1 = { requestId: 'del-1', input: 'A', mode: 'text', attempted: false, binding: '', createdAt: 1, lastError: '', lastErrorAt: 0 };
  const d2 = { requestId: 'del-2', input: 'B', mode: 'text', attempted: false, binding: '', createdAt: 2, lastError: '', lastErrorAt: 0 };
  fakeRuntime.queue.drafts = [d1, d2];
  ui.drafts = [d1, d2];
  ui.enterSelection('del-1');
  assert.equal(ui.selecting, true);
  ui.toggleSelection('del-2');
  assert.equal(ui.selectedIds.length, 2);
  ui.deleteSelected();
  assert.equal(ui.visibleDrafts().length, 0);
  assert.match(ui.undoMessage, /已删除 2 条/);
  ui.undoDelete();
  assert.equal(ui.visibleDrafts().length, 2);
  assert.equal(ui.undoMessage, '');
});

test('Index.ets 不得在同一节点链式绑定多个 bindSheet', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const src = fs.readFileSync(path.join(__dirname, '..', 'entry', 'src', 'main', 'ets', 'pages', 'Index.ets'), 'utf8');
  assert.equal(/\)\.bindSheet\([\s\S]*?\)\s*\.bindSheet\(/.test(src), false, '同一组件节点链式 .bindSheet 会导致前序半模态面板失效');
});

test('同步完成提示：按增量/无变更语义化文案、自动消失、切换页签清理且不从连接面板泄漏', async () => {
  const { formatSyncNotice } = syncModel;
  assert.equal(formatSyncNotice(false, 71, 136, 0, 0, 71, 136), '已同步 71 条知识 · 136 页 Wiki');
  assert.equal(formatSyncNotice(true, 0, 0, 71, 136, 71, 136), '已是最新');
  assert.equal(formatSyncNotice(true, 3, 0, 71, 136, 74, 136), '已更新 3 条知识');
  assert.equal(formatSyncNotice(true, 0, 2, 71, 136, 71, 138), '已更新 2 页 Wiki');
  assert.equal(formatSyncNotice(true, 2, 1, 71, 136, 73, 137), '已更新 2 条知识 · 1 页 Wiki');
  assert.equal(formatSyncNotice(true, 0, 0, 71, 136, 70, 136), '知识库已同步最新变化');

  const { ui, time } = require('./support.cjs').createPage({
    syncAll: async function (onProgress) {
      onProgress({ stage: '正在同步知识库…', itemsSynced: 0, wikiSynced: 0 });
      onProgress({ stage: '正在同步 Wiki…', itemsSynced: 0, wikiSynced: 0 });
      return this.snapshot;
    }
  });
  ui.items = [{ id: 'k1' }];
  ui.wikiPages = [{ id: 'w1' }];
  ui.lastSyncedAt = 1000;
  ui.runtime.snapshot.items = ui.items;
  ui.runtime.snapshot.wikiPages = ui.wikiPages;
  ui.runtime.snapshot.lastSyncedAt = 1000;

  // 1. 增量同步无变更：显示「已是最新」，定时自动消失
  await ui.syncLibrary(false);
  assert.equal(ui.notice, '已是最新');
  const timers = Array.from(time.timers.values());
  assert.ok(timers.length >= 1, '应启动自动消失定时器');
  timers[timers.length - 1].fn();
  assert.equal(ui.notice, '', '定时器到期后提示应自动收起');

  // 2. 切换页签时立即清空瞬态提示，避免残留到设置页
  await ui.syncLibrary(false);
  assert.equal(ui.notice, '已是最新');
  ui.selectedTab = 0;
  ui.handleTabChange(3);
  assert.equal(ui.selectedTab, 3);
  assert.equal(ui.notice, '', '切换页签后应立即清空瞬态提示');

  // 3. 在连接设置弹窗内点立即同步：只更新弹窗内 connectMessage，不泄漏到背后页面
  ui.showConnect = true;
  ui.connectMessage = '';
  await ui.syncLibrary(false);
  assert.equal(ui.connectMessage, '已是最新');
  assert.equal(ui.notice, '', '在连接弹窗内同步不应在主页面残留提示');

  // 4. 系统分享写入的 incomingNotice 被消费为自动消失的轻提示
  ui.showConnect = false;
  ui.incomingNotice = '分享已保存到本机草稿，确认后发送';
  ui.consumeIncomingNotice();
  assert.equal(ui.incomingNotice, '');
  assert.equal(ui.notice, '分享已保存到本机草稿，确认后发送');
});

test('端云协同: detectHighRiskRoute 标注必须端侧抓取与桌面 UA，其余高风控平台不强制', () => {
  for (const url of [
    'https://www.douyin.com/video/7512345678901234567', 'https://v.douyin.com/pt1ima7QFso/', 'https://www.iesdouyin.com/share/video/1/',
    'https://www.xiaohongshu.com/explore/65f1a2b3c4d5e6f7a8b9c0d1', 'https://xhslink.com/a/xyz', 'https://xhslink.cn/a/xyz'
  ]) {
    const route = detectHighRiskRoute(url);
    assert.equal(route.highRisk, true, url);
    assert.equal(route.mustClientCapture, true, url);
    assert.equal(route.desktopUa, true, url);
  }
  for (const url of [
    'https://mp.weixin.qq.com/s/abc', 'https://www.bilibili.com/video/BV1', 'https://b23.tv/x', 'https://www.v2ex.com/t/1',
    'https://linux.do/t/topic/1', 'https://www.zhihu.com/question/1'
  ]) {
    const route = detectHighRiskRoute(url);
    assert.equal(route.highRisk, true, url);
    assert.equal(route.mustClientCapture, false, url);
    assert.equal(route.desktopUa, false, url);
  }
  const plain = detectHighRiskRoute('https://example.com/a');
  assert.equal(plain.highRisk, false);
  assert.equal(plain.mustClientCapture, false);
  assert.equal(isShareRedirectHost('https://v.douyin.com/abc/'), true);
  assert.equal(isShareRedirectHost('https://xhslink.cn/a/b'), true);
  assert.equal(isShareRedirectHost('https://www.douyin.com/video/1'), false);
});

test('端云协同: findMustClientCaptureTarget 只命中单条抖音/小红书链接并保留附言', () => {
  const hit = findMustClientCaptureTarget('这条很有用 https://v.douyin.com/pt1ima7QFso/ 复制此链接', 'auto');
  assert.equal(hit.url, 'https://v.douyin.com/pt1ima7QFso/');
  assert.equal(hit.platform, 'douyin');
  assert.equal(hit.label, '抖音');
  assert.equal(hit.userNote, '这条很有用', '口令尾段「复制此链接」是平台样板，只保留用户前缀');
  assert.equal(hasMustClientCaptureUrl('http://xhslink.com/a/xyz', 'urls'), true);
  assert.equal(findMustClientCaptureTarget('https://example.com/a'), null);
  assert.equal(findMustClientCaptureTarget('https://v.douyin.com/a/ https://v.douyin.com/b/'), null, '多链接不自动切入');
  assert.equal(findMustClientCaptureTarget('纯文字没有链接'), null);
  assert.equal(findMustClientCaptureTarget('https://v.douyin.com/a/', 'text'), null, 'text 模式按纯笔记保存');
  const payload = buildClientPayloadRequest('https://v.douyin.com/pt1ima7QFso/', {
    url: 'https://www.douyin.com/video/7512345678901234567', title: 't', html: '', ssrJson: '{"a":1}'
  });
  assert.equal(payload.originUrl, 'https://v.douyin.com/pt1ima7QFso/');
  assert.equal(payload.platform, 'douyin');
  assert.equal(buildClientPayloadRequest('', { url: 'https://example.com/a', title: '', html: '<p>x</p>', ssrJson: '' }).originUrl, '');
});

// ---- 页面内脚本：在真实 JS VM 里用假 window / document 执行 ----

function makeSandbox(options = {}) {
  const timers = [];
  const sandbox = {
    location: { href: options.href || 'https://www.douyin.com/video/7512345678901234567' },
    document: {
      body: {}, title: options.title || '标题', cookie: options.cookie || '',
      documentElement: { outerHTML: '<html><body>page</body></html>' },
      querySelectorAll: () => options.widgets || [],
    },
    innerHeight: 800, innerWidth: 400,
    getComputedStyle: () => ({ display: 'block', visibility: 'visible', opacity: '1' }),
    setTimeout: (fn, ms) => { timers.push({ fn, ms }); return timers.length; },
    clearTimeout: () => {},
    fetch: options.fetch || (() => new Promise(() => {})),
    URLSearchParams, AbortController,
    _ROUTER_DATA: options.routerData, __INITIAL_STATE__: options.initialState,
    __guizhiCapturedJson: options.captured,
  };
  sandbox.window = sandbox;
  sandbox.timers = timers;
  return vm.createContext(sandbox);
}

function runScript(context, script) {
  const out = vm.runInContext(script, context);
  return JSON.parse(out);
}

const AWEME_ID = '7512345678901234567';
const settleIo = () => new Promise(resolve => setImmediate(resolve));

test('端云协同: CLIENT_CAPTURE_NET_HOOK 被动记录详情响应原文、限长并环形缓冲', async () => {
  const raw = `{"status_code":0,"aweme_detail":{"aweme_id":"${AWEME_ID}","video":{}}}`;
  const responses = new Map();
  const context = vm.createContext({});
  context.window = context;
  context.fetch = url => Promise.resolve({ clone: () => ({ text: () => Promise.resolve(responses.get(url) ?? '') }) });
  const listeners = {};
  class FakeXhr {
    addEventListener(name, fn) { listeners[name] = fn; }
    open() {}
    send() {}
  }
  context.XMLHttpRequest = FakeXhr;
  vm.runInContext(scripts.CLIENT_CAPTURE_NET_HOOK, context);
  vm.runInContext(scripts.CLIENT_CAPTURE_NET_HOOK, context); // 重复注入幂等
  const pool = context.window.__guizhiCapturedJson;

  responses.set('https://www.douyin.com/aweme/v1/web/aweme/detail/?x=1', raw);
  await context.window.fetch('https://www.douyin.com/aweme/v1/web/aweme/detail/?x=1');
  await settleIo();
  assert.equal(pool.length, 1);
  assert.equal(pool[0], raw, '原文不经 parse 回写，19 位 ID 零精度损失');
  assert.ok(pool[0].includes(AWEME_ID));

  responses.set('https://example.com/other', '{"hello":"world"}');
  responses.set('https://example.com/html', '<html>"aweme_detail"</html>');
  responses.set('https://www.douyin.com/aweme/v1/web/aweme/detail/?big', `{"aweme_detail":{"a":"${'x'.repeat(2097152)}"}}`);
  for (const url of ['https://example.com/other', 'https://example.com/html', 'https://www.douyin.com/aweme/v1/web/aweme/detail/?big']) {
    await context.window.fetch(url);
  }
  await settleIo();
  assert.equal(pool.length, 1, '无关 / 非 JSON / 超 2MB 的响应都不记录');

  responses.set('https://edith.xiaohongshu.com/api/other', '{"note":{"noteDetailMap":{"a":{"note":{}}}}}');
  await context.window.fetch('https://edith.xiaohongshu.com/api/other');
  await settleIo();
  assert.equal(pool.length, 2, '正文含 noteDetailMap 也会记录');

  for (let i = 0; i < 15; i++) {
    const url = `https://www.douyin.com/aweme/v1/web/aweme/detail/?n=${i}`;
    responses.set(url, `{"aweme_detail":{"n":${i}}}`);
    await context.window.fetch(url);
  }
  await settleIo();
  assert.equal(pool.length, 12, '环形缓冲最多 12 条');
  assert.ok(pool[11].includes('"n":14'));

  const xhr = new FakeXhr();
  FakeXhr.prototype.open.call(xhr, 'GET', 'https://www.douyin.com/web/api/v2/aweme/iteminfo/?item_ids=1');
  assert.equal(typeof FakeXhr.prototype.send, 'function');
  xhr.send();
  xhr.responseType = '';
  xhr.responseText = '{"item_list":[{"aweme_id":"1"}]}';
  listeners.load();
  assert.equal(pool.length, 12);
  assert.ok(pool[11].includes('item_list'), 'XHR 响应同样被记录');
});

test('端云协同: buildExtractKickoffScript 空壳 _ROUTER_DATA 不算命中，发起详情请求并返回 pending', async () => {
  const calls = [];
  const context = makeSandbox({
    cookie: 'a=1; msToken=tok%2B1',
    routerData: { loaderData: { [`video_(${AWEME_ID})/page`]: { videoInfoRes: {} } } },
    fetch: (url, init) => { calls.push({ url, init }); return new Promise(() => {}); },
  });
  const step = runScript(context, scripts.buildExtractKickoffScript('https://v.douyin.com/abc/'));
  assert.equal(step.status, 'pending');
  assert.ok(step.probeId.length > 0);
  assert.equal(step.ssrJson, '');
  assert.equal(step.html, '', 'pending 不携带整页 HTML');
  assert.equal(calls.length, 1);
  const url = new URL(calls[0].url);
  assert.equal(url.origin + url.pathname, 'https://www.douyin.com/aweme/v1/web/aweme/detail/');
  assert.equal(url.searchParams.get('aweme_id'), AWEME_ID);
  assert.equal(url.searchParams.get('aid'), '6383');
  assert.equal(url.searchParams.get('msToken'), 'tok+1');
  assert.equal(calls[0].init.credentials, 'include');
  assert.equal(calls[0].init.cache, 'no-store');

  // 短链跳板页没有作品 ID：不发请求，提示等待
  const jump = makeSandbox({ href: 'https://v.douyin.com/abc/', fetch: () => { throw new Error('不应请求'); } });
  const jumpStep = runScript(jump, scripts.buildExtractKickoffScript('https://v.douyin.com/abc/'));
  assert.equal(jumpStep.status, 'error');
  assert.match(jumpStep.reason, /跳转/);

  // 非平台普通网页直接 ready 并带 HTML
  const plain = runScript(makeSandbox({ href: 'https://example.com/a' }), scripts.buildExtractKickoffScript('https://example.com/a'));
  assert.equal(plain.status, 'ready');
  assert.match(plain.html, /<body>/);
});

test('端云协同: kickoff 识别有效 _ROUTER_DATA / 捕获池 / 小红书状态，并只读检测验证码', () => {
  const router = { loaderData: { 'video_(1)/page': { videoInfoRes: { item_list: [{ aweme_id: AWEME_ID, video: {} }] } } } };
  const hit = runScript(makeSandbox({ routerData: router }), scripts.buildExtractKickoffScript(''));
  assert.equal(hit.status, 'ready');
  assert.ok(JSON.parse(hit.ssrJson).loaderData);

  const filtered = { loaderData: { 'video_(1)/page': { videoInfoRes: { item_list: [], filter_list: [{ detail_msg: '作品已被删除' }] } } } };
  const gone = runScript(makeSandbox({ routerData: filtered }), scripts.buildExtractKickoffScript(''));
  assert.equal(gone.status, 'unavailable');
  assert.equal(gone.reason, '作品已被删除');

  const raw = `{"aweme_detail":{"aweme_id":"${AWEME_ID}","video":{}}}`;
  const pooled = runScript(makeSandbox({ captured: [raw, '{"unrelated":1}'] }), scripts.buildExtractKickoffScript(''));
  assert.equal(pooled.status, 'ready');
  assert.equal(pooled.ssrJson, `[${raw}]`, '捕获池原文拼接，精度不丢');

  const xhsHref = 'https://www.xiaohongshu.com/explore/65f1a2b3c4d5e6f7a8b9c0d1';
  const note = { note: { noteDetailMap: { '65f1a2b3c4d5e6f7a8b9c0d1': { note: { title: 't' } } }, firstNoteId: '65f1a2b3c4d5e6f7a8b9c0d1' } };
  const xhs = runScript(makeSandbox({ href: xhsHref, initialState: note }), scripts.buildExtractKickoffScript(''));
  assert.equal(xhs.status, 'ready');
  assert.ok(JSON.parse(xhs.ssrJson).note.noteDetailMap['65f1a2b3c4d5e6f7a8b9c0d1']);
  const placeholder = { note: { noteDetailMap: { undefined: {} } } };
  const notReady = runScript(makeSandbox({ href: xhsHref, initialState: placeholder }), scripts.buildExtractKickoffScript(''));
  assert.equal(notReady.status, 'error', '小红书占位 noteDetailMap 不算命中');

  const widget = {
    id: 'captcha_container', className: '', textContent: '拖动滑块完成验证',
    getBoundingClientRect: () => ({ width: 300, height: 200, top: 50, left: 10, bottom: 250, right: 310 }),
    matches: () => false, closest: () => null, querySelector: () => null,
  };
  let fetched = 0;
  const captcha = runScript(
    makeSandbox({ widgets: [widget], fetch: () => { fetched++; return new Promise(() => {}); } }),
    scripts.buildExtractKickoffScript('')
  );
  assert.equal(captcha.status, 'captcha');
  assert.match(captcha.reason, /安全验证/);
  assert.equal(fetched, 0, '检测到验证码只提示，不发请求也不做任何自动操作');
  const input = { ...widget, textContent: '', matches: sel => sel.startsWith('input') };
  const sms = runScript(makeSandbox({ widgets: [input], fetch: () => new Promise(() => {}) }), scripts.buildExtractKickoffScript(''));
  assert.equal(sms.status, 'pending', '短信登录的 input / button 不算验证码');
});

async function probe(response) {
  const context = makeSandbox({
    fetch: () => response === 'network-error'
      ? Promise.reject(new Error('boom'))
      : Promise.resolve({ status: response.status, text: () => Promise.resolve(response.body) }),
  });
  const kick = runScript(context, scripts.buildExtractKickoffScript(`https://www.douyin.com/video/${AWEME_ID}`));
  assert.equal(kick.status, 'pending');
  await settleIo();
  return runScript(context, scripts.buildExtractPollScript(kick.probeId, `https://www.douyin.com/video/${AWEME_ID}`));
}

test('端云协同: buildExtractPollScript 按 MyLike 响应策略分类并保留 19 位 ID 原文', async () => {
  const stringId = `{"status_code":0,"aweme_detail":{"aweme_id":"${AWEME_ID}","desc":"d","video":{}}}`;
  const ready = await probe({ status: 200, body: stringId });
  assert.equal(ready.status, 'ready');
  assert.equal(ready.ssrJson, stringId);

  const numericId = `{"status_code":0,"aweme_detail":{"aweme_id":${AWEME_ID},"video":{}}}`;
  const numeric = await probe({ status: 200, body: numericId });
  assert.equal(numeric.status, 'ready', '数字型 aweme_id 经 parse 会丢精度，仍以原文校验目标');
  assert.equal(numeric.ssrJson, numericId);
  assert.ok(numeric.ssrJson.includes(AWEME_ID));

  const mismatch = await probe({ status: 200, body: '{"status_code":0,"aweme_detail":{"aweme_id":"123456789","video":{}}}' });
  assert.equal(mismatch.status, 'error');

  const gone = await probe({ status: 200, body: '{"status_code":2053,"status_msg":"x"}' });
  assert.equal(gone.status, 'unavailable');
  const filtered = await probe({ status: 200, body: `{"status_code":0,"aweme_detail":null,"filter_detail":{"aweme_id":"${AWEME_ID}","filter_reason":"status_self_see"}}` });
  assert.equal(filtered.status, 'unavailable');
  assert.match(filtered.reason, /仅作者可见/);

  for (const body of ['{"status_code":0,"log_pb":{"impr_id":"1"}}', '', '<html>verify</html>', '{"status_code":0,"verify_page":{"a":1}}',
    '{"status_code":2154}', '{"status_code":10000}', '{"status_code":5,"status_msg":"请完成滑块验证"}', 'not-json']) {
    const out = await probe({ status: 200, body });
    assert.equal(out.status, 'captcha', `body=${body}`);
    assert.match(out.reason, /验证或登录/);
  }
  assert.equal((await probe({ status: 403, body: '{}' })).status, 'captcha');
  assert.equal((await probe({ status: 401, body: '' })).status, 'captcha');
  assert.equal((await probe({ status: 200, body: '{"status_code":7}' })).status, 'error');
  assert.equal((await probe('network-error')).status, 'error');

  // 未完成的请求保持 pending；请求被页面刷新丢失则报错
  const pendingCtx = makeSandbox({ fetch: () => new Promise(() => {}) });
  const kick = runScript(pendingCtx, scripts.buildExtractKickoffScript(''));
  assert.equal(runScript(pendingCtx, scripts.buildExtractPollScript(kick.probeId, '')).status, 'pending');
  assert.equal(runScript(pendingCtx, scripts.buildExtractPollScript('nope', '')).status, 'error');
  // 5.5s 超时到期后判定超时
  pendingCtx.timers[0].fn();
  const timeout = runScript(pendingCtx, scripts.buildExtractPollScript(kick.probeId, ''));
  assert.equal(timeout.status, 'error');
  assert.match(timeout.reason, /超时/);
});

test('端云协同: parseArkWebExtractStep 解析双层引号 JSON 且不抛错', () => {
  const inner = JSON.stringify({ status: 'ready', probeId: 'p1', url: 'https://www.douyin.com/video/1', title: 'T', html: '', ssrJson: '{"a":1}', reason: '' });
  const step = scripts.parseArkWebExtractStep(JSON.stringify(inner));
  assert.equal(step.status, 'ready');
  assert.equal(step.probeId, 'p1');
  assert.equal(step.ssrJson, '{"a":1}');
  assert.equal(scripts.parseArkWebExtractStep(inner).url, 'https://www.douyin.com/video/1');
  const bad = scripts.parseArkWebExtractStep('not json');
  assert.equal(bad.status, 'error');
  assert.ok(bad.reason.length > 0);
  assert.equal(scripts.parseArkWebExtractStep(JSON.stringify({ status: 'weird' })).status, 'error');
  assert.match(scripts.CLIENT_DESKTOP_USER_AGENT, /Windows NT 10\.0.*Chrome\/\d+/);
  // 兼容旧提取脚本与解析函数
  assert.equal(typeof router.CLIENT_EXTRACT_SCRIPT, 'string');
});

test('端云协同: 抓取工作台与脚本源码护栏（零 @kit 依赖、桌面 UA、不抢键盘、无自动点击）', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const ets = path.join(__dirname, '..', 'entry', 'src', 'main', 'ets');
  const scriptsSrc = fs.readFileSync(path.join(ets, 'v2', 'ClientCaptureScripts.ts'), 'utf8');
  const sheet = fs.readFileSync(path.join(ets, 'components', 'ClientCaptureSheet.ets'), 'utf8');
  assert.equal(/(?:from|require\()\s*['"]@kit\./.test(scriptsSrc), false, 'v2/*.ts 必须零 @kit.* 依赖');
  assert.equal(/\.click\(|dispatchEvent|\.submit\(/.test(scriptsSrc), false, '端侧脚本不得自动点击或绕过验证码');
  assert.match(sheet, /runJavaScriptOnDocumentStart\(this\.docStartScripts\)/);
  assert.match(sheet, /setCustomUserAgent\(CLIENT_DESKTOP_USER_AGENT\)/);
  assert.match(sheet, /\.defaultFocus\(false\)\.enableKeyboardOnFocus\(false\)/);
  assert.match(sheet, /\.onEditChange\(\(editing: boolean\)/);
  assert.match(sheet, /aboutToDisappear\(\)[\s\S]*clearTimers\(\)/);
  assert.equal(/:\s*any\b|\bas any\b|unknown/.test(sheet + scriptsSrc), false, '禁止 any / unknown');
});

test('端云协同: Index 直发抖音链接自动打开端侧抓取并保留附言，批量发送不盲抓', async () => {
  const calls = [];
  const { ui } = createPage({
    submitDraft: async draft => { calls.push(['submitDraft', draft.requestId]); return { kind: 'import', count: 1, summary: '已提交' }; },
    listImports: async () => ({ entries: [], active: [], total: 0 }),
  });
  const mk = (id, input) => ({ requestId: id, input, mode: 'auto', attempted: false, binding: '', createdAt: 1, lastError: '', lastErrorAt: 0 });
  const douyin = mk('dy-1', '好看 https://v.douyin.com/pt1ima7QFso/ 推荐');
  assert.equal(await ui.sendDraft(douyin), true);
  assert.equal(ui.showClientCapture, true);
  assert.equal(ui.clientCaptureAutoSubmit, true);
  assert.equal(ui.clientCaptureUrl, 'https://v.douyin.com/pt1ima7QFso/');
  assert.equal(ui.clientCaptureNote, '好看 推荐');
  assert.equal(ui.clientCaptureDraftId, 'dy-1');
  assert.equal(calls.length, 0, '不再盲抓服务端');

  // 普通链接照旧直发，且不打开抓取页
  ui.showClientCapture = false;
  assert.equal(await ui.sendDraft(mk('web-1', 'https://example.com/a')), true);
  assert.deepEqual(calls, [['submitDraft', 'web-1']]);
  assert.equal(ui.showClientCapture, false);

  // 批量发送：allowClientSheet=false 时跳过，收尾为第一条打开抓取页
  calls.length = 0;
  assert.equal(await ui.sendDraft(douyin, false), false);
  assert.equal(ui.showClientCapture, false);
  const xhs = mk('xhs-1', 'https://xhslink.com/a/xyz');
  ui.drafts = [mk('web-2', 'https://example.com/b'), xhs, douyin];
  await ui.sendAll();
  assert.deepEqual(calls, [['submitDraft', 'web-2']]);
  assert.equal(ui.showClientCapture, true);
  assert.equal(ui.clientCaptureAutoSubmit, true);
  assert.equal(ui.clientCaptureDraftId, 'dy-1', '倒序发送，第一条被跳过的是列表里更早入队的抖音草稿');
  assert.match(ui.notice, /需应用内抓取/);
  assert.equal(ui.batchTotal, 0);

  calls.length = 0;
  ui.showClientCapture = false;
  ui.drafts = [mk('web-3', 'https://example.com/c'), xhs];
  ui.selectedIds = ['web-3', 'xhs-1'];
  await ui.sendSelected();
  assert.deepEqual(calls, [['submitDraft', 'web-3']]);
  assert.equal(ui.showClientCapture, true);
  assert.equal(ui.clientCaptureDraftId, 'xhs-1');
});

test('端云协同: retryImportTask 对抖音失败任务改走应用内抓取，提交成功后刷新队列并延迟同步', async () => {
  const calls = [];
  const { ui, time } = createPage({
    retryImport: async id => { calls.push(['retryImport', id]); },
    listImports: async () => { calls.push(['listImports']); return { entries: [], active: [], total: 0 }; },
    submitClientPayload: async (payload, draftId) => { calls.push(['submitClientPayload', payload.url, draftId]); return { ok: true, duplicate: false, taskId: 't1', itemId: null }; },
    syncAll: async function () { calls.push(['syncAll']); return this.snapshot; },
  });
  ui.importTasks = [
    { id: 'imp-dy', sourceKind: 'url', sourceInput: 'https://v.douyin.com/pt1ima7QFso/', displayName: '', status: 'failed', error: '[structure_missing]', createdAt: 1, updatedAt: 2 },
    { id: 'imp-web', sourceKind: 'url', sourceInput: 'https://example.com/a', displayName: '', status: 'failed', error: 'x', createdAt: 1, updatedAt: 2 },
  ];
  await ui.retryImportTask('imp-dy');
  assert.equal(ui.showClientCapture, true);
  assert.equal(ui.clientCaptureAutoSubmit, true);
  assert.equal(ui.clientCaptureUrl, 'https://v.douyin.com/pt1ima7QFso/');
  assert.equal(ui.clientCaptureDraftId, '');
  assert.equal(calls.some(c => c[0] === 'retryImport'), false, '不再触发必败的服务端重试');

  await ui.retryImportTask('imp-web');
  assert.deepEqual(calls.filter(c => c[0] === 'retryImport'), [['retryImport', 'imp-web']]);

  calls.length = 0;
  await ui.handleClientPayloadSubmit({
    url: 'https://www.douyin.com/video/7512345678901234567', originUrl: 'https://v.douyin.com/pt1ima7QFso/', platform: 'douyin',
    html: '', ssrJson: '{"a":1}', title: '', userNote: '', collectionId: '', tagNames: []
  });
  assert.equal(ui.showClientCapture, false);
  assert.equal(ui.clientCaptureAutoSubmit, false);
  await settle();
  assert.equal(calls.some(c => c[0] === 'listImports'), true, '提交成功后刷新处理队列');
  const delayed = Array.from(time.timers.values()).filter(t => t.delay === 2500);
  assert.equal(delayed.length, 1, '2.5 秒后静默同步');
  delayed[0].fn();
  await settle();
  assert.equal(calls.some(c => c[0] === 'syncAll'), true);
});

test('沉浸体验优化: Wiki 多级双链返回栈、移入回收站、编辑器端侧抓取与队列自动轮询入库', async () => {
  const calls = [];
  let importQueue = [
    { id: 'imp-run', sourceKind: 'url', sourceInput: 'https://example.com/new', displayName: '新文章', status: 'processing', stage: 'extract', resultItemId: '', error: '', createdAt: 1, updatedAt: 2 }
  ];
  const itemA = { id: 'item-a', title: '啤酒入门笔记', status: 'active', tagIds: [] };
  const itemNew = { id: 'item-new', title: '刚入库的新文章', status: 'active', tagIds: [] };
  const wikiA = { id: 'w-a', title: '精酿啤酒', kind: 'topic', summary: '', body: '[[巴氏杀菌]]', aliasesJson: '["Craft Beer"]', createdAt: 1, updatedAt: 2 };
  const wikiB = { id: 'w-b', title: '巴氏杀菌', kind: 'concept', summary: '', body: '', aliasesJson: '[]', createdAt: 1, updatedAt: 2 };

  const { ui, time } = createPage({
    moveItemToTrash: async function (id) {
      calls.push(['moveItemToTrash', id]);
      this.snapshot.items = this.snapshot.items.filter(x => x.id !== id);
    },
    listImports: async () => {
      calls.push(['listImports']);
      return { entries: importQueue.slice(), active: [], total: importQueue.length };
    },
    syncAll: async function () {
      calls.push(['syncAll']);
      if (!this.snapshot.items.some(x => x.id === 'item-new')) {
        this.snapshot.items = this.snapshot.items.concat([itemNew]);
      }
      return this.snapshot;
    },
    queue: {
      editor: '',
      mode: 'auto',
      drafts: [],
      snapshot: function () { return { editor: this.editor, mode: this.mode, drafts: this.drafts.slice() }; },
      edit: async function (input, mode) { this.editor = input; this.mode = mode; },
      enqueue: async function (id) {
        this.drafts.unshift({ requestId: id, input: this.editor, mode: this.mode, attempted: false, binding: '', createdAt: 10, lastError: '', lastErrorAt: 0 });
        this.editor = '';
      },
      remove: async function (id) { this.drafts = this.drafts.filter(x => x.requestId !== id); },
      restoreForEdit: async function () {}
    }
  });
  ui.runtime.snapshot.items = [itemA];
  ui.runtime.snapshot.wikiPages = [wikiA, wikiB];
  ui.applyRuntimeState();

  // 1. 从条目详情点击 [[Craft Beer]] -> 跳到 Wiki「精酿啤酒」 -> 再点 [[巴氏杀菌]] -> 逐级按返回键回到原条目
  ui.activeItem = itemA;
  ui.openWikiLinkTarget('Craft Beer');
  assert.equal(ui.activeItem, null);
  assert.equal(ui.selectedTab, 2);
  assert.equal(ui.activeWikiPage.id, 'w-a');
  assert.equal(ui.wikiBackLabel(), '啤酒入门笔记');

  ui.openWikiLinkTarget('巴氏杀菌#原理');
  assert.equal(ui.activeWikiPage.id, 'w-b');
  assert.equal(ui.wikiBackLabel(), '精酿啤酒');

  ui.openWikiLinkTarget('不存在的词条');
  assert.equal(ui.activeWikiPage.id, 'w-b', '未命中词条时保持当前页面不丢失');
  assert.match(ui.notice, /暂未同步词条「不存在的词条」/);

  assert.equal(ui.onBackPress(), true);
  assert.equal(ui.activeWikiPage.id, 'w-a');
  assert.equal(ui.onBackPress(), true);
  assert.equal(ui.activeWikiPage, null);
  assert.equal(ui.selectedTab, 0);
  assert.equal(ui.activeItem.id, 'item-a');

  // 2. AI 问答引用未同步条目时给出友好轻提示，而不是静默白屏
  ui.showAsk = true;
  ui.openCitation({ ordinal: 1, kind: 'wiki', id: 'missing-wiki', title: '未同步词条', snippet: '' });
  assert.equal(ui.showAsk, false);
  assert.match(ui.notice, /尚未同步到本机/);

  // 3. 编辑器内一键转入应用内抓取：先落盘防丢草稿再拉起抓取工作台
  ui.showEditor = true;
  ui.input = '必看 https://linux.do/t/topic/99';
  ui.mode = 'auto';
  await ui.captureFromEditor('https://linux.do/t/topic/99', '必看');
  assert.equal(ui.showEditor, false);
  assert.equal(ui.showClientCapture, true);
  assert.equal(ui.clientCaptureDraftId, 'uuid-test');
  assert.equal(ui.drafts.length, 1, '取消抓取前草稿安全保留在队列中');

  // 4. 服务端队列含处理中任务时自动 3.5s 轮询，任务完成后自动触发静默同步，并可一键打开结果条目
  await ui.refreshImports();
  const pollTimers = Array.from(time.timers.values()).filter(t => t.delay === 3500);
  assert.equal(pollTimers.length, 1, '存在 processing 任务时应安排轮询');
  importQueue = [
    { id: 'imp-run', sourceKind: 'url', sourceInput: 'https://example.com/new', displayName: '新文章', status: 'completed', stage: '', resultItemId: 'item-new', error: '', createdAt: 1, updatedAt: 5 }
  ];
  pollTimers[0].fn();
  await settle();
  assert.equal(calls.some(c => c[0] === 'syncAll'), true, '队列全部完成后自动触发静默增量同步');
  await ui.openImportResultItem('item-new');
  assert.equal(ui.activeItem.id, 'item-new');

  // 5. 条目详情移入服务端回收站
  await ui.moveItemToTrashFromDetail('item-a');
  assert.equal(calls.some(c => c[0] === 'moveItemToTrash' && c[1] === 'item-a'), true);
  assert.equal(ui.items.some(x => x.id === 'item-a'), false);
  assert.match(ui.notice, /已移入服务端回收站/);
});

const DOUYIN_SHARE = '2.05 复制打开抖音，看看【马上淋雨的作品】DSH... 08/21 q@e.Ox :3pm https://v.douyin.com/pt1ima7QFso/';
const XHS_SHARE = '63 发布了一篇小红书笔记，快来看吧！ 😆 aBcDeFgH 😆 http://xhslink.com/a/xyz，复制本条信息，打开【小红书】App查看精彩内容！';
const BILI_SHARE = '【某视频标题-哔哩哔哩】 https://b23.tv/abc123';

test('分享口令剥离: 纯抖音 / 小红书 / B 站分享串得到空 userNote', () => {
  for (const share of [DOUYIN_SHARE, XHS_SHARE, BILI_SHARE]) {
    assert.equal(splitMixedInput(share, 'auto').userNote, '', share);
    assert.equal(stripShareBoilerplateNote(share), '', share);
  }
  // 口令行后遗留的短码行一并剔除
  assert.equal(stripShareBoilerplateNote('2.05 复制打开抖音，看看【某作品】DSH...\n08/21 q@e.Ox\n:3pm'), '');
  assert.equal(stripShareBoilerplateNote('复制此链接，打开Dou音搜索，直接观看视频！'), '');
});

test('分享口令剥离: 用户额外批注 + 分享串只保留用户批注', () => {
  const split = splitMixedInput('这条转写思路值得借鉴\n' + DOUYIN_SHARE, 'auto');
  assert.deepEqual(Array.from(split.urls), ['https://v.douyin.com/pt1ima7QFso/']);
  assert.equal(split.userNote, '这条转写思路值得借鉴');
  assert.equal(stripShareBoilerplateNote('第一行\n第二行\n2.05 复制打开抖音，看看【作品】\n08/21 q@e.Ox'), '第一行\n第二行');
  assert.equal(stripShareBoilerplateNote('这条很有用 复制此链接，打开Dou音搜索'), '这条很有用');
});

test('分享口令剥离: 提到抖音 / 小红书的正常观点与英文技术词完整保留', () => {
  const split = splitMixedInput('参考抖音的转写流程 https://example.com', 'auto');
  assert.equal(split.userNote, '参考抖音的转写流程');
  assert.equal(stripShareBoilerplateNote('小红书的封面排版值得学'), '小红书的封面排版值得学');
  assert.equal(stripShareBoilerplateNote('今天打开小红书看到一个架构图'), '今天打开小红书看到一个架构图');
  assert.equal(stripShareBoilerplateNote('打开抖音看看这个设计'), '打开抖音看看这个设计');
  assert.equal(stripShareBoilerplateNote('TODO\n:3pm'), 'TODO\n:3pm');
  assert.equal(stripShareBoilerplateNote(''), '');
  // 兜底：buildClientPayloadRequest 对传入的附言同样剥离
  const payload = buildClientPayloadRequest('https://v.douyin.com/a/', {
    url: 'https://www.douyin.com/video/1', title: 't', html: '', ssrJson: '{"a":1}'
  }, '我的看法\n' + DOUYIN_SHARE);
  assert.equal(payload.userNote, '我的看法');
});
test('收集页 r2: importRecordsSummary 与 compactServerOrigin 纯函数', () => {
  const { importRecordsSummary, compactServerOrigin } = askModel;
  const task = status => ({ id: status, status });
  assert.equal(importRecordsSummary([]), '暂无近期记录');
  assert.equal(importRecordsSummary(undefined), '暂无近期记录');
  assert.equal(importRecordsSummary([task('completed'), task('duplicate')]), '最近 2 条 · 当前无排队任务，全部已入库');
  assert.equal(importRecordsSummary([task('completed'), task('failed'), task('canceled')]), '最近 3 条 · 1 条采集失败');
  assert.equal(importRecordsSummary([task('pending'), task('processing'), task('failed')]), '最近 3 条 · 2 条处理中', '处理中优先于失败');
  assert.equal(compactServerOrigin(' https://guizhi.couleurapp.com/ '), 'guizhi.couleurapp.com');
  assert.equal(compactServerOrigin('HTTP://10.0.0.2:8787'), '10.0.0.2:8787');
  assert.equal(compactServerOrigin(''), '');
});

test('收集页 r2: quickPasteToEditor 把剪贴板接入草稿并打开编辑器，失败原因显示在编辑器内', () => {
  const { ui } = createPage();
  ui.input = '已有想法';
  ui.quickPasteToEditor('https://example.com/a\n\n');
  assert.equal(ui.input, '已有想法\nhttps://example.com/a');
  assert.equal(ui.showEditor, true);
  assert.equal(ui.editorError, '');

  ui.showEditor = false;
  ui.input = '';
  ui.quickPasteToEditor('   ');
  assert.equal(ui.input, '');
  assert.equal(ui.showEditor, true, '空剪贴板仍打开编辑器，便于手动输入');
  assert.equal(ui.editorError, '剪贴板里没有文字');
});

test('收集页 r2: 顶栏连接胶囊替代重复 + 按钮，收集页组件源码护栏', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const ets = path.join(__dirname, '..', 'entry', 'src', 'main', 'ets');
  const header = fs.readFileSync(path.join(ets, 'components', 'PageHeader.ets'), 'utf8');
  const tab = fs.readFileSync(path.join(ets, 'components', 'CaptureV2Tab.ets'), 'utf8');
  const index = fs.readFileSync(path.join(ets, 'pages', 'Index.ets'), 'utf8');
  assert.equal(/sys\.symbol\.plus/.test(header), false, '收集页顶栏不再有与主输入卡重复的 + 按钮');
  assert.match(header, /ConnectionPill/);
  assert.match(index, /if \(this\.selectedTab === 1\) this\.openConnectSheet\(\);/);
  assert.match(tab, /PasteButton\(\{ text: PasteDescription\.PASTE/);
  assert.equal(/Button\(\{ type: ButtonType\.Normal \}\) \{\s*Row\(\{ space: 8 \}\) \{\s*Row\(\{ space: 8 \}\)/.test(tab), false, '粘贴安全控件不得嵌在外层 Button 内');
  assert.equal(/查看条目/.test(tab), false, '已入库记录整卡可点，不再有“查看条目”按钮');
  assert.equal(/@ComponentV2|@Local\b|@Param\b|@ObservedV2|@Trace\b/.test(header + tab), false, '锁定状态管理 V1');
  assert.ok(index.split('\n').length <= 1500, 'Index.ets 不得超过 1500 行');
});