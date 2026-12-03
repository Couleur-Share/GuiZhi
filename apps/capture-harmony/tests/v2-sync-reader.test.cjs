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
  sourceTierLabel,
  STALE_CAPTURE_DAYS,
  isStaleUnreviewed,
  itemPreviewExcerpt,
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

  const { countItemsPageChanges, countWikiPageChanges, countWikiTombstoneRemovals } = syncModel;
  // 服务端 since >= 游标回传相同条目与 Wiki 时，实际变更计数应为 0
  const unchangedItemsPage = {
    ok: true, type: 'items', since: 3000, serverTime: 9600, hasMore: false, nextSince: 3000, nextAfter: 'item-2',
    items: [makeItem({ id: 'item-2', title: '第二条·改', userNote: '我的关键结论', updatedAt: 2500 })],
    tombstones: []
  };
  assert.equal(countItemsPageChanges(snap, unchangedItemsPage), 0);
  const unchangedWikiPage = {
    ok: true, type: 'wiki', since: 4000, serverTime: 9600, hasMore: false, nextSince: 4000, nextAfter: 'w1',
    wikiPages: [{
      id: 'w1', title: '归知 2.0 架构', kind: 'concept', summary: '自托管架构总结', body: '# 核心闭环',
      aliasesJson: '["GuiZhi 2.0","Server Core"]', generatedAt: 3500, manualEditedAt: null, createdAt: 3500, updatedAt: 4000
    }]
  };
  assert.equal(countWikiPageChanges(snap, unchangedWikiPage), 0);

  // 真实内容变更或墓碑物理删除时，准确计入变更条数
  assert.equal(countItemsPageChanges(snap, {
    ...unchangedItemsPage,
    items: [makeItem({ id: 'item-2', title: '第二条·再改', userNote: '我的关键结论', updatedAt: 4100 })]
  }), 1);
  assert.equal(countWikiTombstoneRemovals(snap, {
    ...unchangedItemsPage,
    items: [],
    tombstones: [{ entityType: 'wiki_page', entityId: 'w1', deletedAt: 4200 }]
  }), 1);
});

test('M2-2: 三级信源分层(T1/T3)、待整理剪藏与个人批注高权重离线检索', () => {
  const day = 24 * 60 * 60 * 1000;
  const now = 100 * day;
  const t1Note = makeItem({ id: 'a', title: 'Go SQLite 排障', userNote: 'WAL 模式需要可写目录', sourceOrigin: 'capture', updatedAt: now - 1 * day });
  const t3Clip = makeItem({ id: 'b', title: '普通剪藏', content: '这里也提到了 WAL 模式', sourceOrigin: 'capture', updatedAt: now - 20 * day });
  const t1Manual = makeItem({ id: 'c', title: '原创复盘', sourceOrigin: 'manual', updatedAt: now - 30 * day });

  assert.equal(sourceTierOf(t1Note), 'T1');
  assert.equal(sourceTierOf(t3Clip), 'T3');
  assert.equal(sourceTierOf(t1Manual), 'T1');

  assert.equal(sourceTierLabel(t1Note), '已批注');
  assert.equal(sourceTierLabel(t3Clip), '剪藏');
  assert.equal(sourceTierLabel(t1Manual), '个人笔记');
  assert.equal(sourceTierLabel(makeItem({ sourceOrigin: 'agent' })), 'AI 笔记');

  assert.equal(isStaleUnreviewed(t3Clip, now), true);
  assert.equal(isStaleUnreviewed(t1Note, now), false);
  assert.equal(isStaleUnreviewed(t1Manual, now), false);

  // 「待整理」无隐藏天数门槛：刚采集、未批注/未归合集/未收藏的条目立即计入
  const freshClip = makeItem({ id: 'd', title: '刚采集', sourceOrigin: 'capture', updatedAt: now - 1000 });
  assert.equal(STALE_CAPTURE_DAYS, 0);
  assert.equal(isStaleUnreviewed(freshClip, now), true);
  assert.equal(isStaleUnreviewed({ ...freshClip, userNote: '有批注' }, now), false);
  assert.equal(isStaleUnreviewed({ ...freshClip, collectionId: 'col-1' }, now), false);
  assert.equal(isStaleUnreviewed({ ...freshClip, isFavorite: true }, now), false);
  assert.equal(isStaleUnreviewed({ ...freshClip, status: 'archived' }, now), false);
  assert.equal(isStaleUnreviewed({ ...freshClip, deletedAt: now }, now), false);
  // 显式传正数天数时仍按天数过滤
  assert.equal(isStaleUnreviewed(freshClip, now, 14), false);
  assert.equal(isStaleUnreviewed(t3Clip, now, 14), true);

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
  assert.match(html, /<span class="box-title">个人批注<\/span>/);
  assert.equal(html.includes('高权重'), false);
  assert.match(html, /<strong>必读<\/strong>/);

  const wikiHtml = renderWikiReaderHtml({
    id: 'w1', title: 'Wiki <img onerror=x>', kind: 'topic', summary: '摘要', body: '## 章节\n- 列表项',
    aliasesJson: '["别名A"]', generatedAt: null, manualEditedAt: null, createdAt: 1, updatedAt: 2
  }, opts);
  assert.equal(wikiHtml.includes('<img onerror=x>'), false);
  assert.match(wikiHtml, /知识 Wiki/);
  assert.equal(wikiHtml.includes('T2'), false);
  assert.equal(wikiHtml.includes('编译 Wiki'), false);
  assert.match(markdownToSafeHtml('```\n<b>raw</b>\n```'), /<pre><code>&lt;b&gt;raw&lt;\/b&gt;<\/code><\/pre>/);
});

test('阅读与检索打磨: 归档隔离、文字稿全文检索与折叠区、GFM 表格/有序列表、Wiki 双链与反向链接、离线图片回退', () => {
  const { platformLabel, wikiKindLabel, resolveWikiLink, findWikiBacklinks } = syncModel;
  assert.equal(platformLabel('douyin', 'video'), '抖音');
  assert.equal(platformLabel('linuxdo', 'webpage'), 'Linux.do');
  assert.equal(wikiKindLabel('concept'), '概念');
  assert.equal(wikiKindLabel('entity'), '实体');

  // 1. 归档条目默认从主列表隐藏，切到 statusFilter='archived' 时单独呈现；transcript 纳入离线全文检索
  const activeVideo = makeItem({
    id: 'vid-1',
    title: '视频复盘',
    content: 'AI 结构化提炼正文',
    transcript: '逐字稿里提到了巴氏杀菌与冷链风味',
    platform: 'bilibili',
    itemType: 'video'
  });
  const archivedItem = makeItem({
    id: 'arch-1',
    title: '旧资料',
    content: '巴氏杀菌历史记录',
    status: 'archived'
  });
  const defaultFilter = new LibraryFilter();
  assert.deepEqual(Array.from(searchItems([activeVideo, archivedItem], [], defaultFilter, 5000).map(x => x.id)), ['vid-1']);

  const transcriptQuery = new LibraryFilter();
  transcriptQuery.query = '冷链风味';
  assert.deepEqual(Array.from(searchItems([activeVideo, archivedItem], [], transcriptQuery, 5000).map(x => x.id)), ['vid-1']);

  const archivedFilter = new LibraryFilter();
  archivedFilter.statusFilter = 'archived';
  assert.deepEqual(Array.from(searchItems([activeVideo, archivedItem], [], archivedFilter, 5000).map(x => x.id)), ['arch-1']);

  // 2. 同时存在 content 与 transcript 时，阅读器保留正文并在底部附带折叠「原始文字稿」；清除凭证后图片回退 guizhi.local
  const offlineOpts = new ReaderThemeOptions();
  offlineOpts.serverOrigin = '';
  const videoHtml = renderItemReaderHtml(
    makeItem({ ...activeVideo, content: '正文 ![封面](local-image://cover_01.jpg)\n\n3. 第三步\n4. 第四步\n\n| 工艺 | 保质期 |\n| :--- | ---: |\n| 巴氏 | 180天 |' }),
    '未归合集',
    [],
    offlineOpts
  );
  assert.match(videoHtml, /https:\/\/guizhi\.local\/api\/media\/images\/cover_01\.jpg/);
  assert.match(videoHtml, /Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data: https:\/\/guizhi\.local;"/);
  assert.match(videoHtml, /<details class="box gz-transcript"><summary class="box-title">原始文字稿 \/ 音视频转写/);
  assert.match(videoHtml, /逐字稿里提到了巴氏杀菌与冷链风味/);
  assert.match(videoHtml, /<ol start="3">\s*<li>第三步<\/li>\s*<li>第四步<\/li>\s*<\/ol>/);
  assert.match(videoHtml, /<div class="gz-table-wrap"><table><thead><tr><th style="text-align:left">工艺<\/th><th style="text-align:right">保质期<\/th><\/tr><\/thead><tbody><tr><td style="text-align:left">巴氏<\/td><td style="text-align:right">180天<\/td><\/tr><\/tbody><\/table><\/div>/);

  // 3. Wiki 类型筛选、标题/别名/#锚点双链解析与反向链接渲染
  const w1 = {
    id: 'w-craft', title: '精酿啤酒', kind: 'topic', summary: '精酿概述',
    body: '详见 [[生啤与熟啤#区别|生熟啤对比]] 与 [[Craft Beer]]。',
    aliasesJson: '["Craft Beer","手工啤酒"]', generatedAt: null, manualEditedAt: null, createdAt: 1, updatedAt: 20
  };
  const w2 = {
    id: 'w-raw', title: '生啤与熟啤', kind: 'concept', summary: '杀菌差异',
    body: '作为 [[手工啤酒]] 的常见分类之一。',
    aliasesJson: '[]', generatedAt: null, manualEditedAt: null, createdAt: 1, updatedAt: 10
  };
  assert.equal(searchWikiPages([w1, w2], '', 'concept').length, 1);
  assert.equal(resolveWikiLink([w1, w2], '生啤与熟啤#区别|生熟啤对比').id, 'w-raw');
  assert.equal(resolveWikiLink([w1, w2], '手工啤酒').id, 'w-craft');
  const backlinksForCraft = findWikiBacklinks([w1, w2], w1);
  assert.equal(backlinksForCraft.length, 1);
  assert.equal(backlinksForCraft[0].id, 'w-raw');

  const craftHtml = renderWikiReaderHtml(w1, offlineOpts, backlinksForCraft);
  assert.match(craftHtml, /<span class="badge">主题<\/span>/);
  assert.match(craftHtml, />生熟啤对比<\/a>/);
  assert.match(craftHtml, /双向链接 · 引用本词条的 Wiki（1）/);
  assert.match(craftHtml, />生啤与熟啤<\/a>/);
});

test('卡片兜底预览：无批注时按 summary → content → transcript 取首个非空，并清洗 Markdown / 图片 / 链接 / URL', () => {
  assert.equal(itemPreviewExcerpt(makeItem({ summary: '  这是摘要  ', content: '正文' })), '这是摘要');
  assert.equal(itemPreviewExcerpt(makeItem({ summary: '   ', content: '# 标题\n> 引用 **加粗** `code`' })), '标题 引用 加粗 code');
  assert.equal(itemPreviewExcerpt(makeItem({ summary: null, content: '', transcript: '文字稿开头' })), '文字稿开头');
  assert.equal(
    itemPreviewExcerpt(makeItem({ content: '![封面](https://x.com/a.png) 见 [官方文档](https://docs.example.com/a) 与 https://example.com/b 结尾' })),
    '见 官方文档 与 结尾'
  );
  assert.equal(itemPreviewExcerpt(makeItem({ content: '```js\nconst a = 1;\n```\n代码块之后的说明' })), '代码块之后的说明');
  // 候选只剩图片 / 链接时落到下一个来源
  assert.equal(itemPreviewExcerpt(makeItem({ summary: '![图](https://x.com/a.png)', content: '正文兜底' })), '正文兜底');
  assert.equal(itemPreviewExcerpt(makeItem({ summary: null, content: '', transcript: null })), '');
  // 有批注时卡片展示批注，不需要兜底预览
  assert.equal(itemPreviewExcerpt(makeItem({ userNote: '我的批注', summary: '摘要' })), '');
  // 跳过归知入库顶栏元数据行（平台：/站点：），直达真实简介或回退文字稿
  assert.equal(
    itemPreviewExcerpt(makeItem({ content: '平台：V2EX · 作者：alice · 节点：程序员\n\n---\n\n真正的帖子正文第一句', transcript: '文字稿' })),
    '真正的帖子正文第一句'
  );
  assert.equal(
    itemPreviewExcerpt(makeItem({ content: '平台：哔哩哔哩 · 作者：up主 · 时长：11:16\n简介：把复杂任务拆成小模块', transcript: '口播内容' })),
    '把复杂任务拆成小模块'
  );
  // 截断
  const long = itemPreviewExcerpt(makeItem({ content: '字'.repeat(300) }), 50);
  assert.equal(long, '字'.repeat(50) + '…');
});

// ---- harmony-wiki-r1：来源条目、别名去重、双向关联数、排序与来源合集筛选 ----
// 被测模块在 vm 上下文里创建数组，跨 realm 的 deepStrictEqual 会因原型不同失败，故按 JSON 比较。
const deepEq = (actual, expected, message) => assert.equal(JSON.stringify(actual), JSON.stringify(expected), message);
const makeWiki = (overrides = {}) => ({
  id: 'w', title: '词条', kind: 'topic', summary: null, body: '', aliasesJson: null,
  generatedAt: null, manualEditedAt: null, createdAt: 1, updatedAt: 1, ...overrides
});

test('wikiSourceItemIds 归一化缺省 / 空串 / 重复 / 非字符串，sourceItemIds 变化计入增量变更', () => {
  const { wikiSourceItemIds, countWikiPageChanges } = syncModel;
  deepEq(wikiSourceItemIds(makeWiki()), []);
  deepEq(wikiSourceItemIds(makeWiki({ sourceItemIds: null })), []);
  deepEq(wikiSourceItemIds(makeWiki({ sourceItemIds: [' a ', '', 'b', 'a', 3, null] })), ['a', 'b']);

  const before = new SyncSnapshot();
  before.wikiPages = [makeWiki({ id: 'w1', updatedAt: 5 })];
  const resp = (pageOverrides) => ({
    ok: true, type: 'wiki', since: 0, serverTime: 9, hasMore: false, nextSince: 5, nextAfter: 'w1',
    wikiPages: [makeWiki({ id: 'w1', updatedAt: 5, ...pageOverrides })]
  });
  assert.equal(countWikiPageChanges(before, resp({})), 0);
  assert.equal(countWikiPageChanges(before, resp({ sourceItemIds: [] })), 1, '旧缓存缺字段升级为服务端空数组，应计入字段回补');
  assert.equal(countWikiPageChanges(before, resp({ sourceItemIds: ['i1'] })), 1, '服务端升级后补齐来源应计入变更');
});

test('distinctWikiAliases 去重并隐去被标题包含的短别名；检索仍用完整别名', () => {
  const { distinctWikiAliases, searchWikiPages } = syncModel;
  deepEq(distinctWikiAliases('精酿啤酒', '["精酿","Craft Beer","craft beer","手工啤酒"]'), ['Craft Beer', '手工啤酒']);
  deepEq(
    distinctWikiAliases('多轮验光交叉验证与主观判断偏差', '["多次验光交叉验证","验光主观偏差"]'),
    ['多次验光交叉验证', '验光主观偏差']
  );
  deepEq(distinctWikiAliases('X', null), []);
  const page = makeWiki({ id: 'w-craft', title: '精酿啤酒', aliasesJson: '["精酿","Craft Beer"]' });
  assert.equal(searchWikiPages([page], 'craft').length, 1, '别名检索不受列表去重影响');
});

test('computeWikiLinkCounts 一次预处理得出去重后的双向关联数（标题 / ID / 别名解析，排除自身与悬空链接）', () => {
  const { computeWikiLinkCounts } = syncModel;
  const a = makeWiki({ id: 'a', title: '甲', aliasesJson: '["Alpha"]', body: '见 [[乙]] 与 [[丙|别名显示]]，再次 [[乙#节]]' });
  const b = makeWiki({ id: 'b', title: '乙', body: '回指 [[甲]]' });
  const c = makeWiki({ id: 'c', title: '丙', body: '没有链接' });
  const d = makeWiki({ id: 'd', title: '丁', body: '[[alpha]] [[丁]] [[不存在]]' });
  const counts = computeWikiLinkCounts([a, b, c, d]);
  assert.equal(counts.get('a'), 3, '甲 → 乙/丙，丁 → 甲（别名，大小写不敏感）');
  assert.equal(counts.get('b'), 1, '乙与甲互链只计 1');
  assert.equal(counts.get('c'), 1);
  assert.equal(counts.get('d'), 1, '自链与悬空链接不计');
  assert.equal(computeWikiLinkCounts([]).size, 0);
});

test('filterAndSortWikiPages：类型 / 来源合集筛选、三种排序、搜索分数优先同分按排序；wikiCollectionCounts 每页只计一次', () => {
  const { filterAndSortWikiPages, wikiCollectionCounts, computeWikiLinkCounts } = syncModel;
  const items = [
    makeItem({ id: 'i1', collectionId: 'c1' }),
    makeItem({ id: 'i2', collectionId: 'c1' }),
    makeItem({ id: 'i3', collectionId: 'c2' }),
    makeItem({ id: 'i4', collectionId: 'c2', deletedAt: 9 }),
    makeItem({ id: 'i5', collectionId: 'c3', status: 'archived' }),
    makeItem({ id: 'i6', collectionId: null })
  ];
  const w1 = makeWiki({ id: 'w1', title: '苹果', kind: 'concept', updatedAt: 10, body: '[[梨]] [[香蕉]]', sourceItemIds: ['i1', 'i2'] });
  const w2 = makeWiki({ id: 'w2', title: '梨', kind: 'concept', updatedAt: 30, body: '水果 苹果', sourceItemIds: ['i3'] });
  const w3 = makeWiki({ id: 'w3', title: '香蕉', kind: 'entity', updatedAt: 20, body: '', sourceItemIds: ['i4', 'i5', 'i6'] });
  const w4 = makeWiki({ id: 'w4', title: '西瓜', kind: 'entity', updatedAt: 40, summary: '苹果之外' });
  const pages = [w1, w2, w3, w4];
  const links = computeWikiLinkCounts(pages);
  const ids = (list) => list.map(p => p.id);
  const run = (query, kind, col, mode) => ids(filterAndSortWikiPages(pages, items, query, kind, col, mode, links));

  deepEq(run('', '', '', 'recent'), ['w4', 'w2', 'w3', 'w1']);
  deepEq(run('', '', '', 'links'), ['w1', 'w2', 'w3', 'w4'], '关联数 2/1/1/0，同数按更新时间');
  deepEq(run('', '', '', 'title'), pages.map(p => p.title).sort((x, y) => x.localeCompare(y, 'zh-CN'))
    .map(t => pages.find(p => p.title === t).id));
  deepEq(run('', 'entity', '', 'recent'), ['w4', 'w3']);
  deepEq(run('', '', 'c1', 'recent'), ['w1']);
  deepEq(run('', 'entity', 'c1', 'recent'), []);
  deepEq(run('', '', 'c2', 'recent'), ['w2'], '已删除的来源条目不计入合集');
  deepEq(run('', '', 'c3', 'recent'), [], '已归档的来源条目不计入合集');
  // 搜索「苹果」：标题命中 w1(10) > 摘要 w4(4) > 正文 w2(1)，不受 recent 排序影响
  deepEq(run('苹果', '', '', 'recent'), ['w1', 'w4', 'w2']);
  deepEq(filterAndSortWikiPages(pages, items, '', '', '', 'recent', new Map()).length, 4, '缺少关联表时回退为 0');

  const counts = wikiCollectionCounts(pages, items);
  assert.equal(counts.get('c1'), 1, 'w1 的两篇来源同属 c1 只计 1 页');
  assert.equal(counts.get('c2'), 1);
  assert.equal(counts.has('c3'), false);
  assert.equal(wikiCollectionCounts(pages, items, 'entity').size, 0);
  assert.equal(wikiCollectionCounts(pages, items, 'concept').get('c1'), 1);
});

test('Wiki 阅读页渲染来源条目卡片，来源链接可被 extractItemLinkTarget 解析且标题已转义', () => {
  const { ITEM_LINK_PREFIX, extractItemLinkTarget, extractWikiLinkTarget } = readerHtml;
  const page = makeWiki({ id: 'w1', title: '词条', body: '正文' });
  const opts = new ReaderThemeOptions();
  assert.doesNotMatch(renderWikiReaderHtml(page, opts, [], []), /来源条目/);
  const html = renderWikiReaderHtml(page, opts, [], [
    makeItem({ id: 'item/1', title: '<b>来源</b>' }), makeItem({ id: 'item-2', title: '' })
  ]);
  assert.match(html, /来源条目 · 编译自以下记录（2）/);
  assert.ok(html.includes(`href="${ITEM_LINK_PREFIX}${encodeURIComponent('item/1')}"`));
  assert.ok(html.includes('&lt;b&gt;来源&lt;/b&gt;'));
  assert.ok(html.includes('>无标题</a>'));
  assert.equal(html.includes('<b>来源</b>'), false);
  assert.equal(extractItemLinkTarget(ITEM_LINK_PREFIX + encodeURIComponent('item/1') + '#x'), 'item/1');
  assert.equal(extractItemLinkTarget('https://guizhi.local/__wiki__/abc'), '');
  assert.equal(extractWikiLinkTarget(ITEM_LINK_PREFIX + 'abc'), '', '两种内部链接互不串扰');
});
test('hasLegacyMissingWikiSources / serverSupportsWikiSources 区分缺字段(undefined)与真实无来源([])', () => {
  const { hasLegacyMissingWikiSources, serverSupportsWikiSources, applyWikiPage } = syncModel;
  assert.equal(hasLegacyMissingWikiSources([]), false, '空缓存不算旧协议');
  assert.equal(hasLegacyMissingWikiSources([makeWiki({ id: 'a' })]), true, '缺字段 = 旧协议');
  assert.equal(hasLegacyMissingWikiSources([makeWiki({ id: 'a', sourceItemIds: null })]), true);
  assert.equal(hasLegacyMissingWikiSources([makeWiki({ id: 'a', sourceItemIds: [] }), makeWiki({ id: 'b', sourceItemIds: [] })]), false, '全是 [] 已升级');
  assert.equal(hasLegacyMissingWikiSources([makeWiki({ id: 'a', sourceItemIds: ['i'] }), makeWiki({ id: 'b' })]), true, '混合缓存仍需回补');
  const resp = wikiPages => ({ ok: true, type: 'wiki', since: 0, serverTime: 9, hasMore: false, nextSince: 5, nextAfter: '', wikiPages });
  assert.equal(serverSupportsWikiSources(resp([])), false);
  assert.equal(serverSupportsWikiSources(resp([makeWiki()])), false);
  assert.equal(serverSupportsWikiSources(resp([makeWiki({ sourceItemIds: [] })])), true);
  assert.equal(serverSupportsWikiSources(resp([makeWiki({ sourceItemIds: ['i'] })])), true);
  const before = new SyncSnapshot();
  before.wikiPages = [makeWiki({ id: 'w1' })];
  const after = applyWikiPage(before, resp([makeWiki({ id: 'w1', sourceItemIds: [] })]));
  assert.equal(hasLegacyMissingWikiSources(after.wikiPages), false, '落盘后保留数组类型');
});

test('V2Runtime.syncAll：服务端升级后一次性归零回补历史词条来源，旧服务端不重复回拉', async () => {
  const { V2Runtime } = load('services/V2Runtime.ets', { '../v2/SyncModel': syncModel });
  const itemsPage = { ok: true, type: 'items', since: 0, serverTime: 9, hasMore: false, nextSince: 0, nextAfter: '', items: [] };
  const wikiResp = (wikiPages, nextSince = 9) => ({ ok: true, type: 'wiki', since: 0, serverTime: 9, hasMore: false, nextSince, nextAfter: '', wikiPages });
  const make = (legacy, { upgraded, emptyBoundary = false }) => {
    const calls = [];
    const initial = new SyncSnapshot();
    initial.wikiSince = 5;
    initial.wikiPages = [makeWiki({ id: 'w1', updatedAt: 5, ...(legacy ? {} : { sourceItemIds: [] }) })];
    let saved = null;
    const rt = new V2Runtime({}, { load: () => initial, save: s => { saved = s; }, clear: () => {} }, {});
    rt.client = {
      syncItemsPage: async () => itemsPage,
      syncWikiPage: async (since, after, limit) => {
        calls.push([since, after, limit]);
        const extra = upgraded ? { sourceItemIds: [] } : {};
        if (since === 0) {
          return wikiResp([makeWiki({ id: 'w1', updatedAt: 5, ...extra }),
            makeWiki({ id: 'w2', updatedAt: 9, ...(upgraded ? { sourceItemIds: ['i1'] } : {}) })], 9);
        }
        return wikiResp(emptyBoundary ? [] : [makeWiki({ id: 'w1', updatedAt: 5, ...extra })], 5);
      },
    };
    return { rt, calls, saved: () => saved };
  };

  // 1) 旧缓存 + 已升级服务端（含 [] 与非空数组）：先增量探测，再从 0 全量回补；之后再次同步不再重置
  const a = make(true, { upgraded: true });
  const snap1 = await a.rt.syncAll();
  deepEq(a.calls, [[5, '', 200], [0, '', 200]]);
  assert.equal(snap1.wikiPages.length, 2);
  assert.equal(syncModel.hasLegacyMissingWikiSources(snap1.wikiPages), false);
  deepEq(snap1.wikiPages.find(p => p.id === 'w1').sourceItemIds, []);
  deepEq(snap1.wikiPages.find(p => p.id === 'w2').sourceItemIds, ['i1']);
  assert.equal(snap1.wikiSince, 9);
  a.calls.length = 0;
  a.rt.client.syncWikiPage = async (since, after, limit) => { a.calls.push([since, after, limit]); return wikiResp([], since); };
  await a.rt.syncAll();
  deepEq(a.calls, [[9, '', 200]], '回补后不再归零游标');

  // 2) 旧缓存 + 旧服务端：只拉一次增量，不重复回拉
  const b = make(true, { upgraded: false });
  await b.rt.syncAll();
  deepEq(b.calls, [[5, '', 200]]);

  // 3) 增量页为空（边界词条被删）：1 条探测，旧服务端不回拉，已升级则归零回补
  const c = make(true, { upgraded: false, emptyBoundary: true });
  await c.rt.syncAll();
  deepEq(c.calls, [[5, '', 200], [0, '', 1]]);
  const d = make(true, { upgraded: true, emptyBoundary: true });
  const snapD = await d.rt.syncAll();
  deepEq(d.calls, [[5, '', 200], [0, '', 1], [0, '', 200]]);
  assert.equal(syncModel.hasLegacyMissingWikiSources(snapD.wikiPages), false);

  // 4) 缓存已是新协议（空数组）：正常增量，不探测不回拉
  const e = make(false, { upgraded: true });
  await e.rt.syncAll();
  deepEq(e.calls, [[5, '', 200]]);
});

test('WikiTab 提示与搜索占位符：仅旧协议缓存显示缺字段提示，限定范围时占位符精简', () => {
  const fs = require('node:fs');
  const path = require('node:path');
  const src = fs.readFileSync(path.join(__dirname, '../entry/src/main/ets/components/WikiTab.ets'), 'utf8');
  assert.match(src, /this\.sourcesMissing = hasLegacyMissingWikiSources\(this\.pages\)/);
  assert.doesNotMatch(src, /anySource/);
  assert.match(src, /manualEditedAt \?\? 0\}_\$\{meta\.linkCount\}_\$\{meta\.sourceLabel\}_\$\{meta\.aliasLine\}/, 'ForEach key 含派生元信息');
  assert.match(src, /搜 \$\{this\.scopedBaseCount\} 页\$\{scopeLabel\}（含别名与正文）/);
  assert.match(src, /scopeLabel\.slice\(0, 6\)/);
});

test('structure-02: 视频采集顶栏元数据引用块去重并折叠，普通引用与单行元数据不受影响', () => {
  const opts = new ReaderThemeOptions();
  const intro = '本期聊聊如何用 Token 套利，附带一整套自动化脚本的搭建过程与踩坑记录';
  const video = makeItem({
    title: '赚Token养DSH 全流程',
    platform: 'douyin',
    itemType: 'video',
    content: [
      '> 平台：抖音 · 作者：马上淋雨（赚Token养DSH） · 时长：43:41',
      `> 简介：${intro}`,
      `> 原标题：${intro.slice(0, 20)}…`,
      '> 相关链接：https://example.com/a https://example.com/b',
      '> 文字稿来源：音频识别（sensevoice）',
      '',
      '## 视频总结',
      '',
      '正文第一段'
    ].join('\n')
  });
  const html = renderItemReaderHtml(video, '未归合集', [], opts);
  assert.match(html, /<details class="gz-source-meta"><summary><span class="gz-source-head">抖音 · 马上淋雨（赚Token养DSH） · 43:41 · 音频识别<\/span><span class="gz-source-more">原简介 ▾<\/span><\/summary>/);
  assert.ok(html.includes(intro), '简介保留在折叠区');
  assert.equal(html.includes('原标题'), false, '截断同文的原标题自动去重');
  assert.match(html, /<a href="https:\/\/example\.com\/a">https:\/\/example\.com\/a<\/a>/);
  assert.equal(html.includes('<blockquote>'), false, '元数据块不再渲染为引用');
  assert.ok(html.indexOf('gz-source-meta"><summary') < html.indexOf('<h3>视频总结</h3>'), '视频总结紧随来源条之后');

  // 原标题与简介不同且不等于条目标题：保留；原标题等于条目标题：隐去
  const keep = renderItemReaderHtml(makeItem({ title: '新标题', content: '> 平台：B站 · 作者：甲\n> 简介：简介甲\n> 原标题：旧标题乙\n\n正文' }), '', [], opts);
  assert.match(keep, /<span class="gz-source-key">原标题<\/span>旧标题乙/);
  const sameTitle = renderItemReaderHtml(makeItem({ title: '同名标题', content: '> 平台：B站 · 作者：甲\n> 简介：简介甲\n> 原标题：同名标题\n\n正文' }), '', [], opts);
  assert.equal(sameTitle.includes('原标题'), false);

  // 单行短元数据：不生成假的展开入口
  const plain = renderItemReaderHtml(makeItem({ content: '> 平台：V2EX · 作者：x · 3 条回复\n\n正文段落' }), '', [], opts);
  assert.match(plain, /<div class="gz-source-meta gz-source-plain"><span class="gz-source-head">V2EX · x · 3 条回复<\/span><\/div>/);
  assert.equal(plain.includes('<details class="gz-source-meta"'), false);
  assert.equal(plain.includes('原简介 ▾'), false);

  // 普通文章里的常规引用保持 blockquote；正文中后出现的元数据样式引用也不折叠
  const article = renderItemReaderHtml(makeItem({ content: '> 一句名言：知行合一\n\n正文\n\n> 作者：王阳明' }), '', [], opts);
  assert.match(article, /<blockquote>\s*<p>一句名言：知行合一<\/p>\s*<\/blockquote>/);
  assert.match(article, /<blockquote>\s*<p>作者：王阳明<\/p>\s*<\/blockquote>/);
  assert.equal(article.includes('gz-source-meta"'), false);
});

test('structure-01/layout-03/data-04: 可交互批注卡、合集胶囊与动作链接解析', () => {
  const { ACTION_LINK_PREFIX, ITEM_LINK_PREFIX, WIKI_LINK_PREFIX, extractActionLinkTarget, extractItemLinkTarget, extractWikiLinkTarget } = readerHtml;
  const offline = new ReaderThemeOptions();
  const live = new ReaderThemeOptions();
  live.interactiveActions = true;

  // 离线：合集仍是普通胶囊，批注卡无操作入口，空批注无入口
  const offHtml = renderItemReaderHtml(makeItem({ userNote: '我的看法' }), '读书', [], offline);
  assert.match(offHtml, /<span class="badge">读书<\/span>/);
  assert.equal(offHtml.includes('__action__'), false);
  assert.match(offHtml, /<span class="box-title">个人批注<\/span>/);
  assert.equal(renderItemReaderHtml(makeItem(), '读书', [], offline).includes('写点个人批注'), false);

  // 在线：合集胶囊可点、批注卡带「编辑」
  const liveHtml = renderItemReaderHtml(makeItem({ userNote: '我的看法' }), '读书 <b>', [], live);
  assert.ok(liveHtml.includes(`<a class="badge badge-action" href="${ACTION_LINK_PREFIX}collection">读书 &lt;b&gt; ▾</a>`));
  assert.ok(liveHtml.includes(`<a class="gz-note-btn" href="${ACTION_LINK_PREFIX}edit-note">编辑</a>`));
  assert.equal(liveHtml.includes('清除口令'), false);
  assert.equal(liveHtml.includes('剥离口令'), false);
  assert.equal((liveHtml.match(/gz-note-card/g) || []).length, 2, '样式与卡片各一次，批注只展示一处');

  // 口令清理入口
  live.noteBoilerplateAction = 'clear';
  assert.ok(renderItemReaderHtml(makeItem({ userNote: '2.05 复制打开抖音' }), '读书', [], live)
    .includes(`<a class="gz-note-btn gz-note-warn" href="${ACTION_LINK_PREFIX}clean-note">清除口令</a>`));
  live.noteBoilerplateAction = 'strip';
  const stripHtml = renderItemReaderHtml(makeItem({ userNote: '很有启发\n2.05 复制打开抖音' }), '读书', [], live);
  assert.ok(stripHtml.includes('>剥离口令</a>'));
  assert.ok(stripHtml.includes('>编辑</a>'));

  // 空批注：紧凑轻入口
  live.noteBoilerplateAction = '';
  const emptyHtml = renderItemReaderHtml(makeItem({ userNote: '  ' }), '读书', [], live);
  assert.ok(emptyHtml.includes(`<a class="gz-note-empty" href="${ACTION_LINK_PREFIX}edit-note">+ 写点个人批注</a>`));
  assert.equal(emptyHtml.includes('gz-note-card"'), false);

  // 三类内部链接互不串扰
  assert.equal(extractActionLinkTarget(ACTION_LINK_PREFIX + 'edit-note'), 'edit-note');
  assert.equal(extractActionLinkTarget(ACTION_LINK_PREFIX + 'collection?x=1#y'), 'collection');
  assert.equal(extractActionLinkTarget(ACTION_LINK_PREFIX), '');
  assert.equal(extractActionLinkTarget(WIKI_LINK_PREFIX + 'abc'), '');
  assert.equal(extractActionLinkTarget(ITEM_LINK_PREFIX + 'abc'), '');
  assert.equal(extractActionLinkTarget('https://example.com/__action__/edit-note'), '');
  assert.equal(extractWikiLinkTarget(ACTION_LINK_PREFIX + 'edit-note'), '');
  assert.equal(extractItemLinkTarget(ACTION_LINK_PREFIX + 'edit-note'), '');
});