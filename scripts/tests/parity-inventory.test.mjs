/**
 * Viva 对等工程场景注册表与文案/测试盘点不变量守卫（直接校验源码，不再依赖 298 KB 的 Markdown 分母表）：
 *   - React 侧已注册场景 ID 唯一、格式合法、模块在允许集合内且均实现 enter()；
 *   - 文案：zh/en 键集合逐项一致，渲染层引用的静态键要么在 zh.json 中存在、要么提供内联兜底文案；
 *   - 渲染层单测索引器能正常扫描出测试套件与用例。
 */
import assert from "node:assert/strict";
import test from "node:test";
import { MODULES } from "../../apps/desktop-go/scripts/parity/inventory-stats.mjs";
import { scan } from "../../apps/desktop-go/scripts/parity/inventory-i18n.mjs";
import { indexTests } from "../../apps/desktop-go/scripts/parity/inventory-tests.mjs";
import { readBlock, replaceBlock } from "../../apps/desktop-go/scripts/parity/lib/doc-block.mjs";
import { getScene, sceneIds } from "../../apps/desktop-go/scripts/parity/scenes/react-scenes.mjs";

const ID_RE = /^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+$/;

test("对拍场景注册表：ID 唯一、命名合法、模块受控且具备 enter 入口", () => {
  const ids = sceneIds();
  assert.ok(ids.length >= 100, `已注册场景数量异常：${ids.length}`);
  assert.equal(new Set(ids).size, ids.length, "存在重复的场景 ID");
  for (const id of ids) {
    assert.match(id, ID_RE, `场景 ID 格式非法：${id}`);
    const prefix = id.split(".")[0];
    assert.ok(MODULES.has(prefix), `场景 ${id} 的模块前缀 ${prefix} 不在允许集合内`);
    const scene = getScene(id);
    if (scene.module) {
      assert.ok(MODULES.has(scene.module), `场景 ${id} 的 module 字段 ${scene.module} 非法`);
    }
    assert.equal(typeof scene.enter, "function", `场景 ${id} 缺少 enter 函数`);
  }
});

test("渲染层文案不变量：zh/en 键集合一致且无裸键泄漏", () => {
  const r = scan();
  assert.deepEqual([...r.zhNotEn], [], "zh 有而 en 无的键");
  assert.deepEqual([...r.enNotZh], [], "en 有而 zh 无的键");
  assert.deepEqual([...r.rawKeyLeaks], [], "源码引用了既不在 zh.json 又没有默认文案的键");
});

test("单测盘点索引器：可正常解析渲染层测试文件与用例", () => {
  const idx = indexTests();
  assert.ok(idx.files.length >= 100, `扫描到的单测文件过少：${idx.files.length}`);
});

test("文档区块工具：CRLF 输入可往返，缺少标记会报错", () => {
  const text = "头\r\n<!-- parity:x:begin -->\r\n旧\r\n<!-- parity:x:end -->\r\n尾\r\n";
  assert.equal(readBlock(text, "x"), "旧");
  const next = replaceBlock(text, "x", "新\n行");
  assert.equal(readBlock(next, "x"), "新\n行");
  assert.ok(!next.includes("\r"), "替换结果应统一为 LF");
  assert.throws(() => readBlock("没有标记", "x"), /缺少区块标记/);
});
