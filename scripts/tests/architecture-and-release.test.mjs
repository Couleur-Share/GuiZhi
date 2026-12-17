/**
 * 架构边界与发版不变量守卫（由 AGENTS.md / desktop-development.md / guizhi-release SKILL.md 转化）：
 *   1. 版本同步：根 package.json 与 apps/desktop/package.json 版本一致，内部包 packages/* 固定为 0.1.0；
 *   2. 更新说明：CHANGELOG.md 顶部最新版本小节必须与当前 package.json 版本一致（## v<version>）；
 *   3. 升级身份锁定：electron-builder.mygo.cjs 的 appId、productName、nsis.guid 与 x64 目标不可改动（防破坏老用户覆盖升级）；
 *   4. 无遗留联网探针：apps/desktop/tests/ 下不得残留 live/ 联网测试目录（防全量 vitest 误烧 API 额度）；
 *   5. Preload ↔ Go IPC 清单实时一致：apps/desktop-go/ipc_channels_gen.go 必须与当前 preload + ipc-channels.ts 扫描结果逐字节一致；
 *   6. 已移除桌面手机收集凭证：apps/desktop/src/ 不得回潮保存手机收集中转配对凭证。
 */
import assert from "node:assert/strict";
import fs from "node:fs";
import { createRequire } from "node:module";
import path from "node:path";
import test from "node:test";

const ROOT = path.resolve(import.meta.dirname, "../..");
const require = createRequire(import.meta.url);

function readJson(rel) {
  return JSON.parse(fs.readFileSync(path.join(ROOT, rel), "utf8"));
}

test("版本不变量：根与 desktop 版本一致，packages/* 内部包恒为 0.1.0，CHANGELOG 首节对齐当前版本", () => {
  const rootPkg = readJson("package.json");
  const desktopPkg = readJson("apps/desktop/package.json");
  assert.equal(rootPkg.version, desktopPkg.version, "根 package.json 与 apps/desktop/package.json 版本号必须一致");

  for (const internal of ["packages/core/package.json", "packages/db/package.json", "packages/shared/package.json"]) {
    const pkg = readJson(internal);
    assert.equal(pkg.version, "0.1.0", `${internal} 是内部工作区包，版本号应保持 0.1.0 不变`);
  }

  const changelog = fs.readFileSync(path.join(ROOT, "CHANGELOG.md"), "utf8");
  const firstHeading = changelog.match(/^##\s+([^\r\n]+)/m);
  assert.ok(firstHeading, "CHANGELOG.md 缺少 ## 版本小节标题");
  assert.ok(
    firstHeading[1].startsWith(`v${rootPkg.version}`),
    `CHANGELOG.md 顶部小节（${firstHeading[1]}）必须以 v${rootPkg.version} 开头`,
  );
});

test("安装包升级身份不变量：appId、productName、nsis.guid 与 Windows x64 发布目标锁定", () => {
  const builderSrc = fs.readFileSync(path.join(ROOT, "apps/desktop-go/electron-builder.mygo.cjs"), "utf8");
  assert.match(builderSrc, /appId:\s*"com\.couleurshare\.guizhi"/, "appId 不可修改（会导致老用户无法原地升级）");
  assert.match(builderSrc, /productName:\s*"GuiZhi"/, "productName 不可修改");
  assert.match(
    builderSrc,
    /guid:\s*"fa5aa350-68bd-43b9-b440-a7ecb8fcc78a"/,
    "nsis.guid 不可修改（会导致覆盖安装无法识别旧版本）",
  );
  assert.match(builderSrc, /arch:\s*\[\s*"x64"\s*\]/, "桌面安装包官方仅构建 Windows x64");
  assert.equal(/\b(mac|linux)\s*:/.test(builderSrc), false, "桌面安装包配置不得加入 mac/linux 构建目标");
});

test("测试目录卫生：apps/desktop/tests 下不得残留 live 联网测试目录", () => {
  const liveDir = path.join(ROOT, "apps/desktop/tests/live");
  assert.equal(fs.existsSync(liveDir), false, "临时联网测试跑完须删除，不得留在 apps/desktop/tests/live 下");
});

test("IPC 频道清单同步：apps/desktop-go/ipc_channels_gen.go 与 preload 源码实时一致", () => {
  const ts = fs.readFileSync(path.join(ROOT, "packages/shared/constants/ipc-channels.ts"), "utf8");
  const consts = new Map();
  for (const m of ts.matchAll(/^\s*([A-Z0-9_]+):\s*["']([^"']+)["']/gm)) {
    consts.set(m[1], m[2]);
  }

  const preloadDir = path.join(ROOT, "apps/desktop/src/preload");
  const files = [];
  (function walk(dir) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isDirectory()) walk(full);
      else if (full.endsWith(".ts") && !full.includes(".test.")) files.push(full);
    }
  })(preloadDir);

  const invoke = new Set();
  const send = new Set();
  for (const f of files) {
    const src = fs.readFileSync(f, "utf8");
    const wrapper = /ipcRenderer\.invoke\(\s*channel\b/.test(src);
    const re = /ipcRenderer\.(invoke|sendSync|send|on|once|off|removeListener)\(\s*(?:IPC_CHANNELS\.([A-Z0-9_]+)|["']([^"']+)["'])/g;
    for (const m of src.matchAll(re)) {
      const name = m[2] ? consts.get(m[2]) : m[3];
      assert.ok(name, `${path.basename(f)}: 未知频道常量 ${m[2]}`);
      if (m[1] === "invoke") invoke.add(name);
      else if (m[1] === "send" || m[1] === "sendSync") send.add(name);
    }
    if (wrapper) {
      for (const m of src.matchAll(/IPC_CHANNELS\.([A-Z0-9_]+)/g)) {
        const name = consts.get(m[1]);
        if (name) invoke.add(name);
      }
    }
  }

  const sorted = (s) => [...s].sort();
  const expected = [
    "// 由 apps/desktop-go/jsgen/gen-channels.mts 生成，请勿手改。",
    "// 渲染进程（preload）能调用的频道清单，用于启动时自检「有多少频道还没有处理器」。",
    "package main",
    "",
    "var rendererInvokeChannels = []string{",
    ...sorted(invoke).map((c) => `\t${JSON.stringify(c)},`),
    "}",
    "",
    "var rendererSendChannels = []string{",
    ...sorted(send).map((c) => `\t${JSON.stringify(c)},`),
    "}",
    "",
  ].join("\n");

  const actual = fs
    .readFileSync(path.join(ROOT, "apps/desktop-go/ipc_channels_gen.go"), "utf8")
    .replace(/\r\n/g, "\n");
  assert.equal(
    actual,
    expected,
    "ipc_channels_gen.go 与 preload 不一致：改了 preload 频道后请运行 pnpm dlx tsx apps/desktop-go/jsgen/gen-channels.mts 并补齐 Go 处理器",
  );
});

test("产品边界守卫：桌面渲染层与 preload 不得回潮保存旧手机收集配对凭证", () => {
  const desktopSrc = path.join(ROOT, "apps/desktop/src");
  const files = [];
  (function walk(dir) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, ent.name);
      if (ent.isDirectory()) walk(full);
      else if (/\.(ts|tsx)$/.test(full)) files.push(full);
    }
  })(desktopSrc);

  for (const f of files) {
    const src = fs.readFileSync(f, "utf8");
    assert.equal(
      /mobileCapture(?:Token|Secret|Credential|Pairing)/i.test(src),
      false,
      `${path.relative(ROOT, f)} 出现了已移除的桌面端手机收集凭证字段`,
    );
  }
  assert.ok(typeof require === "function");
});

test("Android 独立工程边界（存在 apps/android 时）：与 pnpm 工作区解耦且无上游贴吧符号残留", () => {
  const androidRoot = path.join(ROOT, "apps/android");
  if (!fs.existsSync(androidRoot)) return;

  const pkgFiles = [];
  const leaks = [];
  const skipDirs = new Set([".gradle", "build", ".idea", "captures"]);
  (function walk(dir) {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      if (ent.isDirectory()) {
        if (!skipDirs.has(ent.name)) walk(path.join(dir, ent.name));
        continue;
      }
      const full = path.join(dir, ent.name);
      const rel = path.relative(ROOT, full);
      if (ent.name === "package.json") pkgFiles.push(rel);
      if (/\.(kt|kts|java|xml|pro|properties)$/.test(ent.name)) {
        const src = fs.readFileSync(full, "utf8");
        if (/\b(?:oolong\.client|tbclient|com\.baidu\.tieba)\b/i.test(src)) {
          leaks.push(rel);
        }
      }
    }
  })(androidRoot);

  assert.deepEqual(pkgFiles, [], "apps/android 为独立 Gradle 工程，不得新增 package.json 混入根 pnpm workspace");
  assert.deepEqual(leaks, [], `apps/android 存在未清理的上游符号残留：${leaks.join(", ")}`);
});
