const test = require('node:test');
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');

const ENTRY_ROOT = path.join(__dirname, '..', 'entry', 'src', 'main');
const ETS_ROOT = path.join(ENTRY_ROOT, 'ets');

// 冻结遗留目录 core/*.ts（仍由 apps/capture-relay/tests 引用；新增 2.0 纯逻辑一律进 v2/*.ts）
const FROZEN_CORE_HASHES = {
  'BatchSend.ts': '4b4df51174077b0efa3b2bce3ab7db9b6dcf02ad3ccabd341cf8f307655c24ac',
  'CaptureHint.ts': '6bf1bd9826038f0c50c920a399093dbfdafce4930ee9fc53e0d3a0187febb04e',
  'CaptureParser.ts': '4161c98196f1a086c5b35b8381719ac5d919c75a758aff06ade31a65cc3fdb18',
  'ConnectionCheck.ts': '3c5991ed5e2c778085798f1c4ffd0b1ed88a2566bf7624289fbb0f5df8e19108',
  'DayGroups.ts': '6dd15a468677e629dd60d587b50ac3fe9eb9b343c178a587acc7ff68d8daafd8',
  'DesktopStatus.ts': '3d9489b38b4e9f5d26458f197b40b76ab00c14a68600c7016ad2d8eae3e21714',
  'DraftQueue.ts': 'fb2206ac7b160a3da33b522e6c5c48f421b6d43abc75fc99e979a968fdc48a63',
  'EditorAutosave.ts': '535d1572b9fa258e7acc928e14b5f4ba87354dfe593d91e4162a5b7d44e6a061',
  'EditorPaste.ts': 'd2daba11106b265e8694a326f46751c2e8ba7e1ea9e736f6ac9d9266e7081bdb',
  'HistoryView.ts': '5244e0caac15e603bc704ca2bd9d36b3ee97ad1106e19b01b071f5bf9a850f4e',
  'ListKeys.ts': '068c592442267641a66a5420975a2e954614af1acfad3e650df438e967f84fa4',
  'PendingDelete.ts': '02ed11c68250d3f93e2b590d6969305007a96bea1c116bb81c8e461aadc5e0d4',
  'Protocol.ts': 'c1f0d170bc39c44c2784a0b56dbf27e9c12d955e572f45c5b7f62470163836cf',
  'ReadingLibrary.ts': 'eaeba8f432a7e47a22037c396a8984b2f4d58cb0c5089e062f5b252d43cd9ed2',
  'ReadingModel.ts': 'f7937dd995cb573489851ce7157db8327ebaf5e63c7216e3e1acf0fe07bb848b',
  'ReadingPairing.ts': '8e6002c729a5b62718fe6d0fe0cf35355407c84a98a487bb9dbbca115571c3b0',
  'ReadingReader.ts': '3112128fc2c3d1de4d7b44bc0a03aa79df8f1bcb7be0493eb699dfb7db29afa2',
  'ReadingSyncFormat.ts': '7bf37cf81d78b78da34feb14b53b0d18635e47cd9f0327d42fc43d8fee76e526',
  'RelativeTime.ts': 'e560ae2c5b7ef9483fecae0aba7e6b0024d53ca6ef7dca731521002dd126571d',
  'Selection.ts': '7a65789cb86971b8a4b782b7977f9e17f230b95bc1e343e495f6244465251ad9',
  'SendOutcome.ts': '33c6ba20ec9f46c9c07348fc4cfec1696269b9302229da41609a3ad2e62f5ecd',
  'SendingState.ts': '793c7665cf1632275b34b345213043c6d7627e1d9d4c5bca433c6ea51ed38d88',
  'SentLog.ts': '4c0502709f81a67c2f5db29bea1a2cda0f2f37ec97defe35ca5e8d6646c990eb',
  'ShareRecords.ts': '956f637667f21414e561f0f23438d0a3c72e94895c69f396f2f8c26ffa7d4027',
  'TextPreview.ts': '5128f21419c0e5a7a8ae10150f2cdac3ee011b110c80715243c889abb8d23407'
};

function collectFiles(dir, exts, out = []) {
  const extList = Array.isArray(exts) ? exts : [exts];
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) collectFiles(full, extList, out);
    else if (ent.isFile() && extList.some((ext) => full.endsWith(ext))) out.push(full);
  }
  return out;
}

function stripCommentsAndStrings(src) {
  return src
    .replace(/\/\*[\s\S]*?\*\//g, ' ')
    .replace(/\/\/[^\n]*/g, ' ')
    .replace(/'(?:\\.|[^'\\])*'|"(?:\\.|[^"\\])*"|`(?:\\.|[^`\\])*`/g, '""');
}

function findSdkSysResource() {
  const candidates = [];
  if (process.env.HARMONY_SDK_ROOT) {
    candidates.push(path.join(process.env.HARMONY_SDK_ROOT, 'ets', 'build-tools', 'ets-loader', 'sysResource.js'));
  }
  const defaultBase = 'D:\\Tools\\HarmonyOS';
  if (fs.existsSync(defaultBase)) {
    for (const ver of fs.readdirSync(defaultBase)) {
      candidates.push(path.join(defaultBase, ver, 'command-line-tools', 'sdk', 'default', 'openharmony', 'ets', 'build-tools', 'ets-loader', 'sysResource.js'));
    }
  }
  return candidates.find((p) => fs.existsSync(p)) || null;
}

test('ArkTS 静态护栏：锁定 V1 状态管理、强类型（无 any/eval/with）、子组件不写 onBackPress、单节点不链式多 bindSheet', () => {
  const etsFiles = collectFiles(ETS_ROOT, '.ets');
  const allCodeFiles = collectFiles(ETS_ROOT, ['.ets', '.ts']);
  assert.ok(etsFiles.length > 0);

  const v2DecoratorRe = /@(ComponentV2|ObservedV2|Local|Param|Trace|Provider|Consumer|Computed|Monitor|Once|Event)\b/;
  for (const file of etsFiles) {
    const rel = path.relative(ETS_ROOT, file);
    const src = fs.readFileSync(file, 'utf8');
    // 1. 严禁混用状态管理 V2 全部装饰器
    assert.equal(v2DecoratorRe.test(src), false, `${rel} 混用了状态管理 V2 装饰器`);
    // 2. 禁止单节点链式绑定多个 bindSheet
    assert.equal(/\)\.bindSheet\([\s\S]*?\)\s*\.bindSheet\(/.test(src), false, `${rel} 在同一节点链式调用了多个 .bindSheet`);
    // 3. onBackPress 只能写在 @Entry 页面组件中
    if (!/@Entry\b/.test(src)) {
      assert.equal(/\bonBackPress\s*\(/.test(src), false, `${rel} 不是 @Entry 页面，写入 onBackPress() 不会生效`);
    }
    // 4. NavPathStack 是控制器，禁止加 @State 装饰器
    assert.equal(/@State\s+\w+\s*:\s*NavPathStack\b/.test(src), false, `${rel} 不得对 NavPathStack 使用 @State`);
  }

  for (const file of allCodeFiles) {
    const rel = path.relative(ETS_ROOT, file);
    const stripped = stripCommentsAndStrings(fs.readFileSync(file, 'utf8'));
    assert.equal(/(?::\s*any\b|\bas\s+any\b|<\s*any\s*>|\bany\s*\[\s*\])/.test(stripped), false, `${rel} 使用了 ArkTS 禁止的 any 类型`);
    assert.equal(/\beval\s*\(/.test(stripped), false, `${rel} 使用了禁止的 eval()`);
    assert.equal(/\bwith\s*\(/.test(stripped), false, `${rel} 使用了禁止的 with 语句`);
  }

  // 5. 根页面不得在最外层容器上给 bottom 垫 safeBottom
  const indexSrc = fs.readFileSync(path.join(ETS_ROOT, 'pages', 'Index.ets'), 'utf8');
  assert.equal(/bottom:\s*this\.keyboardVisible\s*\?\s*0\s*:\s*this\.getUIContext\(\)\.px2vp\(this\.safeBottom\)/.test(indexSrc), false,
    'Index.ets 根容器不得直接垫 safeBottom，应让内容穿透至底部小白条后方并在内部避让');

  // 6. 禁止页面/页签切换时自动转移焦点并意外弹出输入法
  assert.equal(/setAutoFocusTransfer\s*\(\s*false\s*\)/.test(indexSrc), true,
    'Index.ets 必须关闭 setAutoFocusTransfer(false)，防止切换页签/页面时输入框自动获焦弹键盘');
  const compFiles = collectFiles(path.join(ETS_ROOT, 'components'), '.ets');
  for (const file of compFiles) {
    const rel = path.relative(ETS_ROOT, file);
    const src = fs.readFileSync(file, 'utf8');
    const inputCount = (src.match(/\bTextInput\s*\(/g) || []).length;
    if (inputCount > 0) {
      const guardCount = (src.match(/\.enableKeyboardOnFocus\s*\(\s*false\s*\)/g) || []).length;
      assert.ok(guardCount >= inputCount, `${rel} 含 ${inputCount} 个 TextInput，但仅有 ${guardCount} 处 enableKeyboardOnFocus(false)，易在切页时自动弹出输入法`);
    }
  }

  // 7. 设置项整行下拉菜单必须锚定在右侧值区下方
  const settingsRowsSrc = fs.readFileSync(path.join(ETS_ROOT, 'components', 'SettingsRows.ets'), 'utf8');
  assert.equal(/\.bindMenu\([\s\S]*?placement\s*:\s*Placement\.BottomRight/.test(settingsRowsSrc), true,
    'SettingsRows.ets 的 SettingChoiceRow.bindMenu 必须指定 placement: Placement.BottomRight');
});

test('ArkTS 架构与安全护栏：v2/*.ts 零系统依赖、core/*.ts 冻结、最小权限与单路由、Asset Store 凭证及 ArkWeb 深色/鉴权拦截', () => {
  // 1. v2/*.ts 必须保持零 @kit.* / @ohos.* 依赖，供 Node 单测与 Hvigor ArkTS 编译共用
  const v2Files = collectFiles(path.join(ETS_ROOT, 'v2'), '.ts');
  assert.ok(v2Files.length > 0);
  for (const file of v2Files) {
    const rel = path.relative(ETS_ROOT, file);
    const stripped = stripCommentsAndStrings(fs.readFileSync(file, 'utf8'));
    assert.equal(/@kit\.|@ohos\./.test(stripped), false, `${rel} 不得依赖 @kit.* 或 @ohos.* 模块`);
  }

  // 2. 遗留 core/*.ts 冻结（防止破坏 apps/capture-relay 单测或意外触发 check:linux）
  const coreDir = path.join(ETS_ROOT, 'core');
  const actualCoreFiles = fs.readdirSync(coreDir).filter((n) => n.endsWith('.ts')).sort();
  assert.deepEqual(actualCoreFiles, Object.keys(FROZEN_CORE_HASHES).sort(), '遗留目录 entry/src/main/ets/core/*.ts 不得增删文件，2.0 逻辑请放入 v2/*.ts');
  for (const name of actualCoreFiles) {
    const norm = fs.readFileSync(path.join(coreDir, name), 'utf8').replace(/\r\n/g, '\n');
    const sha = crypto.createHash('sha256').update(norm).digest('hex');
    assert.equal(sha, FROZEN_CORE_HASHES[name], `遗留文件 core/${name} 已被冻结，请勿修改`);
  }

  // 3. 正式包 module.json5 权限最小化与单页面路由
  const modJson = JSON.parse(fs.readFileSync(path.join(ENTRY_ROOT, 'module.json5'), 'utf8'));
  const perms = (modJson.module.requestPermissions || []).map((p) => p.name).sort();
  assert.deepEqual(perms, [
    'ohos.permission.DETECT_GESTURE',
    'ohos.permission.INTERNET',
    'ohos.permission.VIBRATE'
  ], '正式包 module.json5 只允许 INTERNET / DETECT_GESTURE / VIBRATE 三项权限');
  const mainPages = JSON.parse(fs.readFileSync(path.join(ENTRY_ROOT, 'resources', 'base', 'profile', 'main_pages.json'), 'utf8'));
  assert.deepEqual(mainPages.src, ['pages/Index'], 'main_pages.json 必须保持单页面路由 pages/Index');

  // 4. 设备 Bearer Token 仅存于 Asset Store（DEVICE_UNLOCKED + SyncType.NEVER），HTTP 强制 maxRedirects: 0
  const credSrc = fs.readFileSync(path.join(ETS_ROOT, 'services', 'ServerCredentialStore.ets'), 'utf8');
  assert.match(credSrc, /@kit\.AssetStoreKit/, 'ServerCredentialStore 必须使用系统 AssetStoreKit');
  assert.match(credSrc, /Accessibility\.DEVICE_UNLOCKED/, 'ServerCredentialStore 必须限制 DEVICE_UNLOCKED');
  assert.match(credSrc, /SyncType\.NEVER/, 'ServerCredentialStore 必须设置 SyncType.NEVER');
  assert.equal(/preferences|@kit\.ArkData/i.test(credSrc), false, 'ServerCredentialStore 严禁将 Bearer Token 写入普通 Preferences');

  const clientSrc = fs.readFileSync(path.join(ETS_ROOT, 'services', 'ServerClient.ets'), 'utf8');
  assert.match(clientSrc, /maxRedirects\s*:\s*0\b/, 'ServerClient HTTP 请求必须设置 maxRedirects: 0 防止凭证随重定向外发');

  // 5. ArkWeb 深色模式与受鉴权媒体拦截
  const readerHtmlSrc = fs.readFileSync(path.join(ETS_ROOT, 'v2', 'ReaderHtml.ts'), 'utf8');
  assert.match(readerHtmlSrc, /<meta\s+name="color-scheme"/, 'ReaderHtml 必须声明 <meta name="color-scheme">');
  assert.match(readerHtmlSrc, /prefers-color-scheme\s*:\s*dark/, 'ReaderHtml 必须提供 @media (prefers-color-scheme: dark) 深色样式');

  const arkWebSrc = fs.readFileSync(path.join(ETS_ROOT, 'components', 'ArkWebReader.ets'), 'utf8');
  assert.match(arkWebSrc, /\.onInterceptRequest\s*\(/, 'ArkWebReader 必须通过 onInterceptRequest 拦截受鉴权的 /api/media/* 请求');
});

test('消融实验复现缺陷护栏：禁止 @Watch 字段赋值后同方法重复调用回调、禁止 ForEach 渲染期重复调过滤函数、禁止单测绕过 support.cjs 自建 TS 加载器', () => {
  const etsFiles = collectFiles(ETS_ROOT, '.ets');
  for (const file of etsFiles) {
    const rel = path.relative(ETS_ROOT, file);
    const src = fs.readFileSync(file, 'utf8');

    // 1. 提取所有 @Watch('handler') field 声明，检查普通交互方法内是否既对 this.field 无条件赋值又显式调用 this.handler()
    const watchPairs = [];
    const allWatchHandlers = new Set();
    for (const m of src.matchAll(/@Watch\(\s*['"]([A-Za-z0-9_]+)['"]\s*\)\s+([A-Za-z0-9_]+)\s*:/g)) {
      watchPairs.push({ handler: m[1], field: m[2] });
      allWatchHandlers.add(m[1]);
    }
    if (watchPairs.length > 0) {
      // 仅匹配组件顶层两空格缩进的带返回类型方法（避免误匹配方法体内的 if/for/while/switch 块）
      const methodHeaderRe = /^  (?:private\s+|public\s+)?(?:async\s+)?([A-Za-z0-9_]+)\s*\([^)]*\)\s*:\s*[^{]+\{/gm;
      const headers = [...src.matchAll(methodHeaderRe)];
      for (let i = 0; i < headers.length; i++) {
        const methodName = headers[i][1];
        const start = headers[i].index + headers[i][0].length;
        const end = i + 1 < headers.length ? headers[i + 1].index : src.length;
        const body = src.slice(start, end);
        // 排除生命周期初始化与上游 @Watch 级联回调（如 onSourceChanged 在分类未失效时仍须兜底重算）
        if (methodName === 'aboutToAppear' || methodName === 'build' || allWatchHandlers.has(methodName)) continue;
        for (const { handler, field } of watchPairs) {
          const assignsField = new RegExp(`\\bthis\\.${field}\\s*=[^=]`).test(body);
          const callsHandler = new RegExp(`\\bthis\\.${handler}\\s*\\(`).test(body);
          assert.equal(
            assignsField && callsHandler,
            false,
            `${rel}#${methodName}() 已修改 @Watch('${handler}') 字段 this.${field}，禁止在同方法内再显式调用 this.${handler}()（会导致生产环境双重重算）`
          );
        }
      }
    }

    // 2. 禁止在 @Builder / build() 渲染区对同一无参方法既用于 ForEach(this.fn(), ...) 又重复调用（导致每帧多次全量过滤）
    const builderStart = src.search(/@Builder\b|\bbuild\s*\(\s*\)\s*\{/);
    if (builderStart >= 0) {
      const renderZone = src.slice(builderStart);
      for (const m of renderZone.matchAll(/\bForEach\s*\(\s*this\.([A-Za-z0-9_]+)\s*\(\s*\)/g)) {
        const fnName = m[1];
        const occurrences = (renderZone.match(new RegExp(`\\bthis\\.${fnName}\\s*\\(\\s*\\)`, 'g')) || []).length;
        assert.ok(
          occurrences <= 1,
          `${rel} 渲染区对 this.${fnName}() 重复调用了 ${occurrences} 次（含 ForEach 数据源），请将过滤结果缓存在 @State 中避免渲染期重复遍历`
        );
      }
    }
  }

  // 3. 禁止 tests/*.test.cjs 绕过 support.cjs / @test-boundary 自建 typescript 转译或按 '@Builder' 脆弱截断源码
  const testDir = __dirname;
  for (const name of fs.readdirSync(testDir)) {
    if (!name.endsWith('.test.cjs') || name === 'harness.test.cjs' || name === 'arkts-guardrails.test.cjs') continue;
    const testSrc = stripCommentsAndStrings(fs.readFileSync(path.join(testDir, name), 'utf8'));
    assert.equal(
      /\brequire\s*\(\s*['"]typescript['"]\s*\)/.test(testSrc),
      false,
      `tests/${name} 禁止直接 require('typescript') 自建加载器，请统一复用 tests/support.cjs 的 load() 与 // @test-boundary 机制`
    );
    const rawTestSrc = fs.readFileSync(path.join(testDir, name), 'utf8');
    assert.equal(
      /(?:indexOf|split)\s*\(\s*['"]@Builder['"]\s*\)/.test(rawTestSrc),
      false,
      `tests/${name} 禁止按 '@Builder' 字符串截断 .ets 源码，请使用 // @test-boundary 标记与 tests/support.cjs`
    );
  }
});

test('ArkTS 资源护栏：所有 app.color 引用与（本机 SDK 存在时的）sys.symbol 引用全部合法', () => {
  const colorJson = JSON.parse(fs.readFileSync(path.join(ENTRY_ROOT, 'resources', 'base', 'element', 'color.json'), 'utf8'));
  const validColors = new Set((colorJson.color || []).map((c) => c.name));

  const sdkPath = findSdkSysResource();
  let validSymbols = null;
  if (sdkPath) {
    const raw = fs.readFileSync(sdkPath, 'utf8');
    const symIdx = raw.indexOf('symbol:');
    assert.ok(symIdx >= 0, '无法在 sysResource.js 中定位 symbol 段');
    const blockStart = raw.indexOf('{', symIdx);
    const blockEnd = raw.indexOf('}', blockStart);
    const body = raw.slice(blockStart + 1, blockEnd);
    validSymbols = new Set();
    for (const m of body.matchAll(/\b([A-Za-z0-9_]+)\s*:/g)) {
      validSymbols.add(m[1]);
    }
    assert.ok(validSymbols.size > 100, 'SDK sys.symbol 列表解析异常');
  }

  const files = collectFiles(ETS_ROOT, '.ets');
  for (const file of files) {
    const rel = path.relative(ETS_ROOT, file);
    const src = fs.readFileSync(file, 'utf8');
    for (const m of src.matchAll(/\$r\(\s*['"]app\.color\.([A-Za-z0-9_]+)['"]\s*\)/g)) {
      assert.ok(validColors.has(m[1]), `${rel} 引用了不存在的颜色资源 app.color.${m[1]}`);
    }
    if (validSymbols) {
      for (const m of src.matchAll(/\$r\(\s*['"]sys\.symbol\.([A-Za-z0-9_]+)['"]\s*\)/g)) {
        assert.ok(validSymbols.has(m[1]), `${rel} 引用了当前鸿蒙 SDK 不存在的符号 sys.symbol.${m[1]}`);
      }
    }
  }
});
