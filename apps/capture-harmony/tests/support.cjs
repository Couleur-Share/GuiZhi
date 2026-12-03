// 鸿蒙端 Node 测试的公共装载器：对真实 .ets / .ts 做语法擦除，替换系统边界。
// 只证明控制逻辑与纯函数；ArkUI 渲染由 Hvigor 编译与真机验证，不在此模拟。
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const ts = require('typescript');

const root = path.join(__dirname, '../entry/src/main/ets');
// 页面源码里的显式分界：其前是控制逻辑，其后是 ArkUI Builder。
const BOUNDARY = '// @test-boundary';
// 只擦除装饰器；最长名称在前并要求词边界，避免 @Local 误吃 @LocalStorageLink。
const DECORATORS = /@(LocalStorageLink|LocalStorageProp|StorageLink|StorageProp|ObjectLink|Component|Provide|Consume|Observed|Watch|Entry|State|Prop|Link|Local|Param|Event|Monitor|Trace|Computed)\b(\([^\n]*?\))?\s*/g;

function pageSource(source, name = 'Index') {
  const parts = source.split(BOUNDARY);
  if (parts.length !== 2) {
    throw new Error(`Index.ets 必须恰好包含一个 ${BOUNDARY} 标记（当前 ${parts.length - 1} 个）`);
  }
  if (!/^[A-Za-z][A-Za-z0-9]*$/.test(name)) throw new Error('测试页面名称无效');
  return parts[0].replace(`struct ${name}`, `export class ${name}`).replace(DECORATORS, '') + '\n}';
}

function load(file, imports = {}, globals = {}, page = false) {
  let source = fs.readFileSync(path.join(root, file), 'utf8');
  if (page) source = pageSource(source, typeof page === 'string' ? page : 'Index');
  const js = ts.transpileModule(source, { compilerOptions: { target: ts.ScriptTarget.ES2020, module: ts.ModuleKind.CommonJS } }).outputText;
  const scope = { exports: {}, require: name => imports[name] || {}, ...globals };
  vm.runInNewContext(js, scope);
  return scope.exports;
}

function deferred() {
  let resolve, reject;
  const promise = new Promise((yes, no) => { resolve = yes; reject = no; });
  return { promise, resolve, reject };
}

function clock() {
  let now = 0, id = 0; const timers = new Map();
  return { timers, now: () => now, advance: value => { now += value; }, globals: {
    Date: { now: () => now }, setInterval: (fn, delay) => { timers.set(++id, { fn, delay }); return id; },
    clearInterval: id => timers.delete(id), setTimeout: (fn, delay) => { timers.set(++id, { fn, delay }); return id; },
    clearTimeout: id => timers.delete(id), TabsController: class { changeIndex() {} },
  } };
}

const settle = async () => { for (let i = 0; i < 8; i++) await Promise.resolve(); };

const check = load('core/ConnectionCheck.ts');
const { ConnectionCheck, RelayRequestError } = check;
const editorAutosave = load('core/EditorAutosave.ts');
const captureParser = load('core/CaptureParser.ts', { './Protocol': load('core/Protocol.ts') });
const sendingState = load('core/SendingState.ts');
const textPreview = load('core/TextPreview.ts');
const batchSend = load('core/BatchSend.ts', {
  './ConnectionCheck': check, './SendOutcome': load('core/SendOutcome.ts', { './ConnectionCheck': check }),
  './TextPreview': textPreview,
});
const sentLog = load('core/SentLog.ts', { './CaptureParser': captureParser, './TextPreview': textPreview });
const historyView = load('core/HistoryView.ts', { './CaptureParser': captureParser, './SentLog': sentLog });
const desktopStatus = load('core/DesktopStatus.ts');
const dayGroups = load('core/DayGroups.ts');
const selection = load('core/Selection.ts');
const pendingDelete = load('core/PendingDelete.ts');
const listKeys = load('core/ListKeys.ts');
const shareProbe = load('sharediag/ShareProbe.ts', { '../core/ShareRecords': load('core/ShareRecords.ts'), '../core/CaptureParser': captureParser });
const serverProtocol = load('v2/ServerProtocol.ts');
const syncModel = load('v2/SyncModel.ts');
const clientCaptureRouter = load('v2/ClientCaptureRouter.ts');

function memorySentPort({ initial = [], damaged = false, failLoad = null, failSave = null } = {}) {
  const port = {
    saves: [],
    load: async () => { if (port.failLoad) throw port.failLoad; return { entries: initial.slice(), damaged }; },
    save: async entries => { if (port.failSave) throw port.failSave; port.saves.push(Array.from(entries)); },
    failLoad, failSave,
  };
  return port;
}

// 页面装载（归知 2.0）：extraImports 覆盖或补充默认桩，供测试使用。
function createPage(runtimeOverrides = {}, extraImports = {}) {
  const time = clock();
  const haptics = [];
  const { Index } = load('pages/Index.ets', {
    '../services/ThemePalette': load('services/ThemePalette.ets', {}, { '$r': name => name }),
    '../services/AppPreferences': { AppPreferences: class { constructor() { this.themeColor = 'blue'; this.theme = 'system'; this.defaultMode = 'auto'; this.autoSendShare = false; this.handedness = false; } }, applyColorMode: () => {} },
    '../services/HoldingHandObserver': { HoldingHandObserver: class { start() {} stop() {} } },
    '../core/EditorAutosave': editorAutosave, '../core/CaptureParser': captureParser, '../core/SendingState': sendingState,
    '../core/PendingDelete': pendingDelete, '../core/Selection': selection,
    '../services/Layout': load('services/Layout.ets'),
    '../services/Haptics': { hapticSuccess: settings => { haptics.push(settings); }, hapticTap: () => {} },
    '../v2/ServerProtocol': serverProtocol,
    '../v2/SyncModel': syncModel,
    '../v2/ClientCaptureRouter': clientCaptureRouter,
    '../v2/AskModel': load('v2/AskModel.ts'),
    '../core/EditorPaste': load('core/EditorPaste.ts'),
    '@kit.ArkTS': { util: { generateRandomUUID: () => 'uuid-test' } },
    ...extraImports,
  }, { ...time.globals, $r: name => name }, true);
  const ui = new Index();
  ui.runtime = {
    connection: { origin: 'https://guizhi.couleurapp.com', token: 'gzt_testtoken123456', deviceName: 'Test', deviceId: 'dev-1' },
    snapshot: new syncModel.SyncSnapshot(),
    cache: { clear: () => {}, load: () => new syncModel.SyncSnapshot() },
    cacheBytes: () => 0,
    queue: { snapshot: () => ({ editor: '', mode: 'auto', drafts: [] }), edit: async () => {}, enqueue: async () => {}, remove: async () => {}, restoreForEdit: async () => {} },
    submitDraft: async () => ({ kind: 'import', count: 1, summary: '已提交 1 个链接到服务端队列' }),
    ...runtimeOverrides,
  };
  ui.animate = fn => fn(); ui.ready = true; ui.connected = true; ui.foreground = true;
  return { ui, time, haptics };
}

function loadRelayClient(time, script) {
  const calls = [];
  const http = {
    RequestMethod: { GET: 'GET', POST: 'POST', DELETE: 'DELETE' }, HttpDataType: { STRING: 0 },
    createHttp: () => ({
      request: (url, options) => {
        calls.push({ url, options });
        const step = script.shift();
        if (step === 'hang') return new Promise(() => {});
        if (!step) return Promise.reject(new Error('测试脚本已耗尽'));
        return Promise.resolve({ responseCode: step.status, result: typeof step.body === 'string' ? step.body : JSON.stringify(step.body) });
      },
      destroy: () => {},
    }),
  };
  const outcome = load('core/SendOutcome.ts', { './ConnectionCheck': check });
  const { RelayClient } = load('services/RelayClient.ets', {
    '../core/ConnectionCheck': check, '../core/Protocol': load('core/Protocol.ts'), '../core/SendOutcome': outcome,
    '../core/DraftQueue': {}, '@kit.NetworkKit': { http },
  }, time.globals);
  return { RelayClient, calls };
}

module.exports = { root, BOUNDARY, load, deferred, clock, settle, createPage, pageSource, check, ConnectionCheck, RelayRequestError, loadRelayClient, sendingState, batchSend, captureParser, textPreview, sentLog, historyView, desktopStatus, dayGroups, selection, pendingDelete, listKeys, shareProbe, memorySentPort };
