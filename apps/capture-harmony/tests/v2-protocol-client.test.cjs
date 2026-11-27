const test = require('node:test');
const assert = require('node:assert/strict');
const { load, clock } = require('./support.cjs');

const protocol = load('v2/ServerProtocol.ts');
const {
  ServerConnection,
  ServerRequestError,
  normalizeServerOrigin,
  validateBearerToken,
  parseServerPairingCode,
  classifyServerHttpError
} = protocol;

test('M2-1: normalizeServerOrigin 强制 HTTPS、规范化大小写并拒绝非法端口与明文 HTTP', () => {
  assert.equal(normalizeServerOrigin('https://GuiZhi.CouleurApp.com/'), 'https://guizhi.couleurapp.com');
  assert.equal(normalizeServerOrigin('https://kb.example.com:8443///'), 'https://kb.example.com:8443');
  assert.throws(() => normalizeServerOrigin('http://guizhi.couleurapp.com'), /HTTPS/);
  assert.throws(() => normalizeServerOrigin('https://guizhi.couleurapp.com/path'), /HTTPS/);
  assert.throws(() => normalizeServerOrigin('https://guizhi.couleurapp.com:99999'), /端口号无效/);
  assert.throws(() => normalizeServerOrigin('https://bad..host.com'), /主机名格式无效/);
});

test('M2-1: validateBearerToken 校验长度与空白字符', () => {
  assert.equal(validateBearerToken('  gzt_1234567890abcdef  '), 'gzt_1234567890abcdef');
  assert.throws(() => validateBearerToken('short'), /长度无效/);
  assert.throws(() => validateBearerToken('gzt_123456 7890abcdef'), /空格或换行/);
});

test('M2-1: parseServerPairingCode 支持 guizhi://、HTTPS 片段与 JSON 三种格式', () => {
  const c1 = parseServerPairingCode('guizhi://connect?url=https%3A%2F%2Fguizhi.couleurapp.com&token=gzt_abcdef1234567890&name=Mate80');
  assert.equal(c1.origin, 'https://guizhi.couleurapp.com');
  assert.equal(c1.token, 'gzt_abcdef1234567890');
  assert.equal(c1.deviceName, 'Mate80');

  const c2 = parseServerPairingCode('https://guizhi.couleurapp.com/#connect&token=gzt_abcdef1234567890&name=Phone');
  assert.equal(c2.origin, 'https://guizhi.couleurapp.com');
  assert.equal(c2.token, 'gzt_abcdef1234567890');
  assert.equal(c2.deviceName, 'Phone');

  const c3 = parseServerPairingCode(JSON.stringify({ origin: 'https://guizhi.couleurapp.com/', token: 'gzt_abcdef1234567890', deviceName: 'Harmony' }));
  assert.equal(c3.origin, 'https://guizhi.couleurapp.com');
  assert.equal(c3.deviceName, 'Harmony');

  assert.throws(() => parseServerPairingCode('not-a-valid-code'), /无法识别的连接码/);
});

test('M2-1: classifyServerHttpError 按状态码准确分级', () => {
  assert.equal(classifyServerHttpError(401, '').kind, 'auth');
  assert.equal(classifyServerHttpError(403, '禁止').kind, 'auth');
  assert.equal(classifyServerHttpError(429, '').kind, 'rate_limit');
  assert.equal(classifyServerHttpError(413, '').kind, 'client');
  assert.equal(classifyServerHttpError(502, '').kind, 'server');
});

test('M2-1: ServerClient 携带 Bearer Token、禁用重定向(maxRedirects=0)并解析响应与错误', async () => {
  const time = clock();
  const calls = [];
  const script = [
    { status: 200, body: { ok: true, authenticated: true, kind: 'device', version: '2.0.0', deviceId: 'dev-1' } },
    { status: 200, body: { ok: true, type: 'items', since: 0, serverTime: 1000, hasMore: false, nextSince: 1000, nextAfter: '', items: [] } },
    { status: 401, body: { ok: false, error: '令牌已吊销' } }
  ];
  const http = {
    RequestMethod: { GET: 'GET', POST: 'POST', DELETE: 'DELETE' },
    HttpDataType: { STRING: 0 },
    createHttp: () => ({
      request: (url, options) => {
        calls.push({ url, options });
        const step = script.shift();
        return Promise.resolve({ responseCode: step.status, result: JSON.stringify(step.body) });
      },
      destroy: () => {}
    })
  };
  const { ServerClient } = load('services/ServerClient.ets', {
    '@kit.NetworkKit': { http },
    '../v2/ServerProtocol': protocol,
    '../v2/SyncModel': {},
    '../v2/ClientCaptureRouter': {}
  }, time.globals);

  const conn = new ServerConnection();
  conn.origin = 'https://guizhi.couleurapp.com';
  conn.token = 'gzt_testtoken123456';
  const client = new ServerClient(conn);

  const me = await client.checkAuth();
  assert.equal(me.authenticated, true);
  assert.equal(me.deviceId, 'dev-1');
  assert.equal(calls[0].url, 'https://guizhi.couleurapp.com/api/auth/me');
  assert.equal(calls[0].options.maxRedirects, 0);
  assert.equal(calls[0].options.header.Authorization, 'Bearer gzt_testtoken123456');

  const sync = await client.syncItemsPage(0, '', 50);
  assert.equal(sync.ok, true);
  assert.equal(calls[1].url, 'https://guizhi.couleurapp.com/api/sync/changes?type=items&since=0&limit=50');

  await assert.rejects(() => client.checkAuth(), err => err instanceof ServerRequestError && err.kind === 'auth' && /令牌已吊销/.test(err.message));
});
