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
    turns.push({ id: `t${i}`, question: `问题${i}`, answer: `回答${i}`, pending: false, error: '' });
  }
  turns.push({ id: 'err', question: '失败问题', answer: '', pending: false, error: '网络异常' });
  turns.push({ id: 'pend', question: '进行中', answer: '', pending: true, error: '' });

  const body = askModel.buildAskRequestBody('article', ' 新问题 ', 'item-42', turns);
  assert.equal(body.mode, 'article');
  assert.equal(body.itemId, 'item-42');
  assert.equal(body.question, '新问题');
  assert.equal(body.history.length, 8);
  assert.equal(body.history[0].question, '问题3');
  assert.equal(body.history[7].question, '问题10');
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
            warnings: [],
            citations: [{ ordinal: 1, kind: 'item', id: 'k1', title: '架构笔记', snippet: '核心结论' }]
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
  assert.equal(res.citations.length, 1);
  assert.equal(seen[0].url, 'https://guizhi.couleurapp.com/api/ask');
  assert.equal(seen[0].opts.header['Authorization'], 'Bearer gzt_testtoken12345678');
  assert.equal(seen[0].opts.maxRedirects, 0);
});
