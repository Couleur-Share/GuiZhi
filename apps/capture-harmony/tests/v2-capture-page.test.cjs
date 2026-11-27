const test = require('node:test');
const assert = require('node:assert/strict');
const { load, clock, settle } = require('./support.cjs');

const router = load('v2/ClientCaptureRouter.ts');
const protocol = load('v2/ServerProtocol.ts');
const syncModel = load('v2/SyncModel.ts');
const askModel = load('v2/AskModel.ts');

const {
  detectHighRiskRoute,
  splitMixedInput,
  parseArkWebExtractResult,
  buildClientPayloadRequest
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
    '../services/Haptics': { hapticSuccess: () => {} },
    '../core/EditorAutosave': load('core/EditorAutosave.ts'),
    '../core/CaptureParser': load('core/CaptureParser.ts', { './Protocol': load('core/Protocol.ts') }),
    '../core/PendingDelete': load('core/PendingDelete.ts'),
    '../core/Selection': load('core/Selection.ts'),
    '../core/SendingState': load('core/SendingState.ts'),
    '../v2/ServerProtocol': protocol,
    '../v2/SyncModel': syncModel,
    '../v2/ClientCaptureRouter': router,
    '../v2/AskModel': askModel,
    '@kit.ArkTS': { util: { generateRandomUUID: () => 'uuid-1' } }
  }, { ...time.globals, $r: n => n }, true);

  const ui = new Index();
  ui.runtime = fakeRuntime;
  ui.ready = true;
  ui.animate = fn => fn();
  ui.tabsController = { changeIndex: () => {} };

  // 1. 手动连接并自动同步
  await ui.connectManual('https://guizhi.couleurapp.com', 'gzt_validtoken123456', 'Mate80');
  assert.equal(ui.connected, true);
  assert.equal(ui.items.length, 1);
  assert.equal(ui.wikiPages.length, 1);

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
