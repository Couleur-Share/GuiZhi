const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const ENTRY_ROOT = path.join(__dirname, '..', 'entry', 'src', 'main');
const ETS_ROOT = path.join(ENTRY_ROOT, 'ets');

function collectFiles(dir, ext, out = []) {
  for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, ent.name);
    if (ent.isDirectory()) collectFiles(full, ext, out);
    else if (ent.isFile() && full.endsWith(ext)) out.push(full);
  }
  return out;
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

test('ArkTS 静态护栏：无 V1/V2 混用、子组件不写 onBackPress、单节点不链式多 bindSheet', () => {
  const files = collectFiles(ETS_ROOT, '.ets');
  assert.ok(files.length > 0);
  for (const file of files) {
    const rel = path.relative(ETS_ROOT, file);
    const src = fs.readFileSync(file, 'utf8');
    // 1. 禁止混用状态管理 V2 装饰器
    assert.equal(/@ComponentV2\b|@ObservedV2\b/.test(src), false, `${rel} 混用了状态管理 V2 装饰器`);
    // 2. 禁止单节点链式绑定多个 bindSheet
    assert.equal(/\)\.bindSheet\([\s\S]*?\)\s*\.bindSheet\(/.test(src), false, `${rel} 在同一节点链式调用了多个 .bindSheet`);
    // 3. onBackPress 只能写在 @Entry 页面组件中
    if (!/@Entry\b/.test(src)) {
      assert.equal(/\bonBackPress\s*\(/.test(src), false, `${rel} 不是 @Entry 页面，写入 onBackPress() 不会生效`);
    }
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
