const test = require('node:test');
const assert = require('node:assert/strict');
const { load } = require('./support.cjs');

const syncModel = load('v2/SyncModel.ts');
const askModel = load('v2/AskModel.ts');
const readerHtml = load('v2/ReaderHtml.ts', { './SyncModel': syncModel, './AskModel': askModel });

const {
  SyncSnapshot,
  LibraryFilter,
  applyItemsPage,
  applyWikiPage,
  sourceTierOf,
  isStaleUnreviewed,
  searchItems,
  searchWikiPages
} = syncModel;
const { ReaderThemeOptions, renderItemReaderHtml, renderWikiReaderHtml, markdownToSafeHtml } = readerHtml;

const makeItem = (overrides = {}) => ({
  id: 'item-1',
  title: '默认标题',
  content: '正文内容',
  summary: null,
  transcript: null,
  itemType: 'webpage',
  status: 'active',
  collectionId: null,
  isFavorite: false,
  isPinned: false,
  reviewStatus: null,
  userNote: '',
  sourceOrigin: 'capture',
  deletedAt: null,
  createdAt: 1000,
  updatedAt: 2000,
  sourceUri: 'https://example.com/a',
  platform: 'web',
  tagIds: [],
  ...overrides
});

test('M2-2: applyItemsPage 与 applyWikiPage 正确处理增量 upsert、软删与墓碑物理清理', () => {
  let snap = new SyncSnapshot();
  snap = applyItemsPage(snap, {
    ok: true, type: 'items', since: 0, serverTime: 5000, hasMore: true, nextSince: 2000, nextAfter: 'item-2',
    items: [
      makeItem({ id: 'item-1', title: '第一条', updatedAt: 1500 }),
      makeItem({ id: 'item-2', title: '第二条', updatedAt: 2000, isPinned: true })
    ],
    collections: [{ id: 'col-1', name: '架构笔记', icon: null, sortOrder: 1, createdAt: 100, updatedAt: 100 }],
    tags: [{ id: 'tag-1', name: 'HarmonyOS', colorKey: 'blue', createdAt: 100, updatedAt: 100 }],
    tombstones: []
  });
  assert.equal(snap.items.length, 2);
  assert.equal(snap.items[0].id, 'item-2'); // 置顶在前
  assert.equal(snap.itemsAfter, 'item-2');

  // 增量：item-1 被墓碑物理删除，item-2 被更新，新增 item-3（软删应不入库）
  snap = applyItemsPage(snap, {
    ok: true, type: 'items', since: 2000, serverTime: 9000, hasMore: false, nextSince: 3000, nextAfter: 'item-3',
    items: [
      makeItem({ id: 'item-2', title: '第二条·改', userNote: '我的关键结论', updatedAt: 2500 }),
      makeItem({ id: 'item-3', title: '回收站条目', deletedAt: 2800, updatedAt: 3000 })
    ],
    tombstones: [
      { entityType: 'knowledge_item', entityId: 'item-1', deletedAt: 2600 },
      { entityType: 'tag', entityId: 'tag-1', deletedAt: 2700 }
    ]
  });
  assert.equal(snap.items.length, 1);
  assert.equal(snap.items[0].title, '第二条·改');
  assert.equal(snap.tags.length, 0);
  assert.equal(snap.itemsAfter, '');

  // Wiki 增量同步
  snap = applyWikiPage(snap, {
    ok: true, type: 'wiki', since: 0, serverTime: 9500, hasMore: false, nextSince: 4000, nextAfter: 'w1',
    wikiPages: [{
      id: 'w1', title: '归知 2.0 架构', kind: 'concept', summary: '自托管架构总结', body: '# 核心闭环',
      aliasesJson: '["GuiZhi 2.0","Server Core"]', generatedAt: 3500, manualEditedAt: null, createdAt: 3500, updatedAt: 4000
    }]
  });
  assert.equal(snap.wikiPages.length, 1);
  assert.equal(searchWikiPages(snap.wikiPages, 'server core').length, 1);
});

test('M2-2: 三级信源分层(T1/T3)、待消化剪藏与个人批注高权重离线检索', () => {
  const day = 24 * 60 * 60 * 1000;
  const now = 100 * day;
  const t1Note = makeItem({ id: 'a', title: 'Go SQLite 排障', userNote: 'WAL 模式需要可写目录', sourceOrigin: 'capture', updatedAt: now - 1 * day });
  const t3Clip = makeItem({ id: 'b', title: '普通剪藏', content: '这里也提到了 WAL 模式', sourceOrigin: 'capture', updatedAt: now - 20 * day });
  const t1Manual = makeItem({ id: 'c', title: '原创复盘', sourceOrigin: 'manual', updatedAt: now - 30 * day });

  assert.equal(sourceTierOf(t1Note), 'T1');
  assert.equal(sourceTierOf(t3Clip), 'T3');
  assert.equal(sourceTierOf(t1Manual), 'T1');

  assert.equal(isStaleUnreviewed(t3Clip, now), true);
  assert.equal(isStaleUnreviewed(t1Note, now), false);
  assert.equal(isStaleUnreviewed(t1Manual, now), false);

  const f = new LibraryFilter();
  f.query = 'WAL 模式';
  const ranked = searchItems([t3Clip, t1Note, t1Manual], [], f, now);
  assert.deepEqual(Array.from(ranked.map(x => x.id)), ['a', 'b']); // 命中 userNote + T1 加权排第一

  const staleFilter = new LibraryFilter();
  staleFilter.staleOnly = true;
  assert.deepEqual(Array.from(searchItems([t3Clip, t1Note, t1Manual], [], staleFilter, now).map(x => x.id)), ['b']);
});

test('M2-3: ArkWeb ReaderHtml 防 XSS 转义、CSP 禁脚本并改写 local-image://', () => {
  const item = makeItem({
    title: '安全测试 <script>alert(1)</script>',
    userNote: '重点结论 **必读**',
    content: '正文 ![图1](local-image://abc123.png)\n\n[恶意链接](javascript:alert(1)) 与 [安全链接](https://example.com/ok)'
  });
  const opts = new ReaderThemeOptions();
  opts.dark = true;
  opts.serverOrigin = 'https://guizhi.couleurapp.com';

  const html = renderItemReaderHtml(item, '测试合集', ['安全'], opts);
  assert.match(html, /Content-Security-Policy" content="default-src 'none'/);
  assert.equal(html.includes('<script>alert(1)</script>'), false);
  assert.equal(html.includes('javascript:alert(1)'), false);
  assert.match(html, /https:\/\/guizhi\.couleurapp\.com\/api\/media\/images\/abc123\.png/);
  assert.match(html, /个人批注（高权重信源）/);
  assert.match(html, /<strong>必读<\/strong>/);

  const wikiHtml = renderWikiReaderHtml({
    id: 'w1', title: 'Wiki <img onerror=x>', kind: 'topic', summary: '摘要', body: '## 章节\n- 列表项',
    aliasesJson: '["别名A"]', generatedAt: null, manualEditedAt: null, createdAt: 1, updatedAt: 2
  }, opts);
  assert.equal(wikiHtml.includes('<img onerror=x>'), false);
  assert.match(wikiHtml, /T2 · 编译 Wiki/);
  assert.match(markdownToSafeHtml('```\n<b>raw</b>\n```'), /<pre><code>&lt;b&gt;raw&lt;\/b&gt;<\/code><\/pre>/);
});
