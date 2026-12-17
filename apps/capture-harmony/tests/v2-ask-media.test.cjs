const test = require('node:test');
const assert = require('node:assert/strict');
const { load } = require('./support.cjs');

const askModel = load('v2/AskModel.ts');
const protocol = load('v2/ServerProtocol.ts');

test('M3: extractMediaPath 精确匹配同源媒体路径并拒绝跨站与路径穿越', () => {
  const ok = askModel.extractMediaPath(
    'https://guizhi.couleurapp.com/api/media/images/abc-123.png?v=1',
    'https://guizhi.couleurapp.com'
  );
  assert.equal(ok.kind, 'images');
  assert.equal(ok.name, 'abc-123.png');

  const okVideo = askModel.extractMediaPath(
    'https://guizhi.couleurapp.com/api/media/videos/clip_01.mp4',
    'https://guizhi.couleurapp.com/'
  );
  assert.equal(okVideo.kind, 'videos');
  assert.equal(okVideo.name, 'clip_01.mp4');

  // 跨站与路径穿越一律拒绝
  assert.equal(askModel.extractMediaPath('https://evil.example/api/media/images/a.png', 'https://guizhi.couleurapp.com'), null);
  assert.equal(askModel.extractMediaPath('https://guizhi.couleurapp.com/api/media/images/../secret.db', 'https://guizhi.couleurapp.com'), null);
  assert.equal(askModel.extractMediaPath('https://guizhi.couleurapp.com/api/media/other/a.png', 'https://guizhi.couleurapp.com'), null);
  assert.equal(askModel.extractMediaPath('https://guizhi.couleurapp.com/api/media/images/.hidden', 'https://guizhi.couleurapp.com'), null);
});

test('M3: guessMimeType 识别常见图片与视频后缀', () => {
  assert.equal(askModel.guessMimeType('photo.JPG'), 'image/jpeg');
  assert.equal(askModel.guessMimeType('shot.png'), 'image/png');
  assert.equal(askModel.guessMimeType('a.webp'), 'image/webp');
  assert.equal(askModel.guessMimeType('clip.mp4'), 'video/mp4');
  assert.equal(askModel.guessMimeType('unknown.bin'), 'application/octet-stream');
});

test('M3: buildAskRequestBody 校验入参并截断历史对话仅保留已完成轮次', () => {
  assert.throws(() => askModel.buildAskRequestBody('knowledge', '   ', '', []), /请输入提问内容/);
  assert.throws(() => askModel.buildAskRequestBody('article', '总结', '', []), /缺少条目编号/);

  const turns = [];
  for (let i = 1; i <= 10; i++) {
    turns.push({ id: `t${i}`, question: `问题${i}`, answer: `回答${i}`, citations: [], pending: false, error: '' });
  }
  turns.push({ id: 'err', question: '失败问题', answer: '', pending: false, error: '网络异常' });
  turns.push({ id: 'pend', question: '进行中', answer: '', pending: true, error: '' });

  const body = askModel.buildAskRequestBody('article', ' 新问题 ', 'item-42', turns);
  assert.equal(body.mode, 'article');
  assert.equal(body.itemId, 'item-42');
  assert.equal(body.question, '新问题');
  assert.equal(body.history.length, 3);
  assert.equal(body.history[0].question, '问题8');
  assert.equal(body.history[2].question, '问题10');
});

test('全库追问只回传最近三轮有效回答的正文、转写和 Wiki 标识与版本，保留原始引用', () => {
  const turns = [1, 2, 3, 4].map(i => Object.assign(new askModel.AskTurn(), {
    question: '问题' + i, answer: '回答' + i
  }));
  turns[3].citations = [
    { kind: 'article', id: 'item', sourceVersion: 'article:42', title: '文章', snippet: '不回传的摘录' },
    { kind: 'wiki', id: 'w1', sourceVersion: '42', title: '标题', snippet: '摘录' },
    { kind: 'wiki', id: 'w2' },
    { kind: 'item', id: 'a', sourceVersion: 'body:123', snippet: '正文' },
    { kind: 'item', id: 'video', startMs: 0, sourceVersion: 'transcript:abc', snippet: '不能回传' },
    { kind: 'item', id: 'old', startMs: 4250, sourceVersion: '42', noteId: 7, snippet: '不能回传' }
  ];
  turns.push({ ...turns[3], error: '失败' }, { ...turns[3], pending: true }, { ...turns[3], answer: ' ' });
  const body = askModel.buildAskRequestBody('knowledge', '继续', '', turns);
  assert.deepEqual(JSON.parse(JSON.stringify(body.history)), [
    { question: '问题2', answer: '回答2' },
    { question: '问题3', answer: '回答3' },
    { question: '问题4', answer: '回答4', citations: [
      { kind: 'wiki', id: 'w1', sourceVersion: '42' }, { kind: 'wiki', id: 'w2' },
      { kind: 'item', id: 'a', sourceVersion: 'body:123' },
      { kind: 'item', id: 'video', sourceVersion: 'transcript:abc' },
      { kind: 'item', id: 'old' }
    ] }
  ]);
  assert.equal(turns[3].citations[1].snippet, '摘录');
  const article = askModel.buildAskRequestBody('article', '继续', 'item', turns);
  assert.equal(article.history.length, 3);
  assert.deepEqual(JSON.parse(JSON.stringify(article.history[2].citations)),
    [{ kind: 'article', id: 'item', sourceVersion: 'article:42' }]);
});

test('M3: ServerClient.ask 调用 POST /api/ask 并透传 Bearer 鉴权', async () => {
  const seen = [];
  const fakeHttp = {
    RequestMethod: { GET: 'GET', POST: 'POST' },
    HttpDataType: { STRING: 0 },
    createHttp: () => ({
      request: async (url, opts) => {
        seen.push({ url, opts });
        return {
          responseCode: 200,
          result: JSON.stringify({
            ok: true,
            answer: '来自知识库的回答 [1]',
            model: 'gpt-4o-mini',
            usedFallback: false,
            truncated: false,
            warnings: seen.length === 2 ? ['已排除过期问答'] : [],
            citations: [{ ordinal: 1, kind: 'item', id: 'k1', sourceVersion: 'body:123', title: '架构笔记', snippet: '核心结论' },
              { ordinal: 2, kind: 'wiki', id: 'w1', title: '知识页', snippet: '旧内容', sourceVersion: '42' }]
          })
        };
      },
      destroy: () => {}
    })
  };
  const { ServerClient } = load('services/ServerClient.ets', {
    '@kit.NetworkKit': { http: fakeHttp },
    '../v2/ServerProtocol': protocol,
    '../v2/SyncModel': {},
    '../v2/ClientCaptureRouter': {},
    '../v2/AskModel': askModel
  }, { setTimeout, clearTimeout });
  const conn = new protocol.ServerConnection();
  conn.origin = 'https://guizhi.couleurapp.com';
  conn.token = 'gzt_testtoken12345678';
  const client = new ServerClient(conn);
  const body = askModel.buildAskRequestBody('knowledge', '测试提问', '', []);
  const res = await client.ask(body);
  assert.equal(res.ok, true);
  assert.equal(res.answer, '来自知识库的回答 [1]');
  assert.equal(res.citations.length, 2);
  const turn = Object.assign(new askModel.AskTurn(), { question: body.question, answer: res.answer, citations: res.citations });
  const next = await client.ask(askModel.buildAskRequestBody('knowledge', '继续', '', [turn]));
  assert.deepEqual(JSON.parse(seen[1].opts.extraData).history[0].citations,
    [{ kind: 'item', id: 'k1', sourceVersion: 'body:123' }, { kind: 'wiki', id: 'w1', sourceVersion: '42' }]);
  assert.equal(next.warnings[0], '已排除过期问答');
  assert.equal(seen[0].url, 'https://guizhi.couleurapp.com/api/ask');
  assert.equal(seen[0].opts.header['Authorization'], 'Bearer gzt_testtoken12345678');
  assert.equal(seen[0].opts.maxRedirects, 0);
});

test('M3 打磨: parseInlineRuns 与 parseRichBlocks 消除原始 Markdown 符号并高亮加粗/代码/引用', () => {
  const blocks = askModel.parseRichBlocks(
    '## 核心结论\n1. **需求**：为 `Hermes` 增加长期记忆 [1]\n- 普通要点\n> 引用一段原话 [3]\n```ts\nconst x = 1;\n```\n\n纯段落说明 [2]'
  );
  assert.equal(blocks.length, 6);
  assert.equal(blocks[0].kind, 'heading');
  assert.equal(blocks[0].runs[0].text, '核心结论');
  assert.equal(blocks[1].kind, 'bullet');
  assert.equal(blocks[1].prefix, '1. ');
  const kinds = Array.from(blocks[1].runs).map((r) => r.kind);
  assert.deepEqual(kinds, ['bold', 'text', 'code', 'text', 'cite']);
  assert.equal(blocks[1].runs[0].text, '需求');
  assert.equal(blocks[1].runs[2].text, 'Hermes');
  assert.equal(blocks[1].runs[4].text, '[1]');
  assert.equal(blocks[2].prefix, '• ');
  assert.equal(blocks[3].kind, 'quote');
  assert.equal(blocks[3].runs[0].text, '引用一段原话 ');
  assert.equal(blocks[3].runs[1].kind, 'cite');
  assert.equal(blocks[4].kind, 'codeblock');
  assert.equal(blocks[4].prefix, 'ts');
  assert.equal(blocks[4].text, 'const x = 1;');
  assert.equal(blocks[5].kind, 'paragraph');
  assert.equal(askModel.importStatusLabel('processing', 'extract'), '处理中 · extract');
  assert.equal(askModel.importStatusLabel('failed'), '采集失败');
});

test('M3 打磨: ReaderHtml 支持 system 自动深色模式、Wiki 词条胶囊与 AI 阅读页 v3 拼装', () => {
  const reader = load('v2/ReaderHtml.ts', {
    './SyncModel': load('v2/SyncModel.ts'),
    './AskModel': askModel
  });
  const opts = new reader.ReaderThemeOptions();
  opts.themeMode = 'system';
  opts.accentHex = '#7043B5';
  opts.darkAccentHex = '#D0B5FA';
  opts.safeBottomVp = 32;
  opts.serverOrigin = 'https://guizhi.couleurapp.com';
  const html = reader.renderItemReaderHtml(
    { id: '1', title: '测试', content: '正文参见 [[精酿啤酒]]', summary: '', transcript: '', userNote: '', sourceOrigin: 'manual', tagIds: [] },
    '默认',
    [],
    opts
  );
  assert.match(html, /name="color-scheme" content="light dark"/);
  assert.match(html, /viewport-fit=cover/);
  assert.match(html, /padding: 14px 16px 76px;/);
  assert.match(html, /--gz-accent: #7043B5;/);
  assert.match(html, /--gz-accent: #D0B5FA;/);
  assert.match(html, /@media \(prefers-color-scheme: dark\)/);
  assert.match(html, /class="gz-wikilink" href="https:\/\/guizhi\.local\/__wiki__\/%E7%B2%BE%E9%85%BF%E5%95%A4%E9%85%92">精酿啤酒<\/a>/);
  assert.equal(reader.extractWikiLinkTarget('https://guizhi.local/__wiki__/%E7%B2%BE%E9%85%BF%E5%95%A4%E9%85%92'), '精酿啤酒');
  assert.equal(reader.extractWikiLinkTarget('https://example.com/other'), '');
  const themed = reader.prepareThemedReadingHtml(
    '<img src="local-image://diagram_1.png">',
    'https://guizhi.couleurapp.com/'
  );
  assert.equal(themed, '<img src="https://guizhi.couleurapp.com/api/media/images/diagram_1.png">');
  // 清除凭证后 serverOrigin 为空时，回退到 https://guizhi.local 以命中本机 MediaCacheStore
  assert.equal(
    reader.prepareThemedReadingHtml('<img src="local-image://diagram_1.png">', ''),
    '<img src="https://guizhi.local/api/media/images/diagram_1.png">'
  );

  // v3 AI 阅读页：从 page.design.html / css / assets 组装静态无脚本安全 HTML
  const v3Res = new askModel.ThemedReadingResponse();
  v3Res.success = true;
  v3Res.page = new askModel.ThemedReadingPage();
  v3Res.page.id = 'v3-1';
  v3Res.page.formatVersion = 3;
  v3Res.page.design = new askModel.ThemedReadingDesign();
  v3Res.page.design.css = '.hero{color:navy;}';
  v3Res.page.design.html = '<main><h1 class="hero">标题</h1><img data-theme-asset="img-1" alt="结构图"><div hidden>折叠内容</div><script>alert(1)</script></main>';
  const asset = new askModel.ThemedReadingAsset();
  asset.id = 'img-1';
  asset.status = 'ready';
  asset.fileName = 'abc_01.png';
  asset.alt = '结构图';
  v3Res.page.assets = [asset];

  assert.equal(askModel.hasThemedReadingContent(v3Res), true);
  const v3Html = reader.renderThemedReadingDocument(v3Res, opts);
  assert.match(v3Html, /Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data: https:\/\/guizhi\.couleurapp\.com;"/);
  assert.match(v3Html, /src="https:\/\/guizhi\.couleurapp\.com\/api\/media\/images\/abc_01\.png"/);
  assert.doesNotMatch(v3Html, /<script/i);
  assert.doesNotMatch(v3Html, /\shidden[\s>]/i);
  assert.match(v3Html, /\.hero\{color:navy;\}/);
});
