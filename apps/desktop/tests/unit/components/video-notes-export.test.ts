// @vitest-environment node
import { crc32 } from "node:zlib";
import { unified } from "unified";
import remarkParse from "remark-parse";
import { expect, it } from "vitest";
import { buildFrameNotes, buildVideoNotes } from "../../../src/renderer/components/library/video-notes-export";

it("ZIP 中央目录、校验和、毫秒时间及相对图片路径一致，纯文本不嵌入外链或常见密钥", async () => {
  const first = new Blob(["one"]);
  const second = new Blob(["two"]);
  const archive = await buildVideoNotes("🎧 校准", [
    { title: "画面", startMs: 250, text: "![图](https://example.org/a)\n<img src=x>\n![[文档]]", image: first },
    { title: "画面", startMs: 3601250, text: "Bearer only-test-value\napi_key=only-test-value", image: second },
  ]);
  const files = await unzip(archive, 3);
  expect(files.get("images/001.jpg")).toBe("one");
  expect(files.get("images/002.jpg")).toBe("two");
  const text = files.get("notes.md")!;
  expect(text).toContain("# 🎧 校准");
  expect(text).toContain("![00:00:00.250](images/001.jpg)");
  expect(text).toContain("![01:00:01.250](images/002.jpg)");
  expect(text).not.toMatch(/!\[图|!\[\[|^<img|only-test-value/m);
});

async function unzip(archive: Blob, count: number) {
  const bytes = Buffer.from(await archive.arrayBuffer());
  const end = bytes.length - 22;
  expect(bytes.readUInt32LE(end)).toBe(0x06054b50);
  expect(bytes.readUInt16LE(end + 10)).toBe(count);
  let index = bytes.readUInt32LE(end + 16);
  const files = new Map<string, string>();
  for (let i = 0; i < count; i++) {
    expect(bytes.readUInt32LE(index)).toBe(0x02014b50);
    const size = bytes.readUInt32LE(index + 24);
    const nameLength = bytes.readUInt16LE(index + 28);
    const name = bytes.toString("utf8", index + 46, index + 46 + nameLength);
    const offset = bytes.readUInt32LE(index + 42);
    expect(bytes.readUInt32LE(offset)).toBe(0x04034b50);
    const start = offset + 30 + nameLength;
    expect(bytes.toString("utf8", offset + 30, start)).toBe(name);
    const data = bytes.subarray(start, start + size);
    expect(crc32(data)).toBe(bytes.readUInt32LE(index + 16));
    files.set(name, data.toString());
    index += 46 + nameLength;
  }
  expect(index).toBe(end);
  return files;
}

it("单帧和双帧按时间排序，同一时刻不覆盖，问题和回答均转义并遮盖凭据", async () => {
  const frame = (startMs: number, value: string) => ({ startMs, image: new TextEncoder().encode(value) });
  const archive = buildFrameNotes("示例 api_key=hide-this-key", [
    { noteId: 3, correction: "个人纠错\n![远程](https://example.invalid/) Bearer hide-this-token", question: "变化？", answer: "Bearer hide-this-token\n![[外部文件]]",
      frames: [frame(1250, "first"), frame(3604050, "second")] },
    { noteId: 2, question: "![外部](https://invalid/)", answer: "proxy_password=hide-this-password", frames: [frame(1250, "same")] },
    { noteId: 5, question: "开始？", answer: "<img src=x> https://user:hide-this-proxy@invalid/", frames: [frame(0, "zero")] },
  ], { question: "问题", answer: "回答", correction: "我的补充", earlier: "前帧", later: "后帧" });
  const files = await unzip(archive, 5);
  expect([...files.values()].slice(0, 4)).toEqual(["zero", "same", "first", "second"]);
  const text = files.get("notes.md")!;
  expect(text).toContain("## 3 · 00:00:01.250 → 01:00:04.050");
  expect(text).toContain("**前帧 · 00:00:01.250**");
  expect(text).toContain("**后帧 · 01:00:04.050**");
  expect(text).toContain("![01:00:04.050](images/004.jpg)");
  expect(text.match(/\*\*问题\*\*/g)).toHaveLength(3);
  expect(text.match(/\*\*回答\*\*/g)).toHaveLength(3);
  expect(text).toContain("**我的补充**\n\n个人纠错");
  expect(text.match(/我的补充/g)).toHaveLength(1);
  expect(text).not.toMatch(/hide-this|!\[外部|!\[\[/);
  const parsed = JSON.stringify(unified().use(remarkParse).parse(text));
  expect(parsed).not.toContain('"type":"html"');
  expect(parsed.match(/"type":"image"/g)).toHaveLength(4);
  expect(parsed).not.toContain('"url":"https:');
});

it("章节起点与实际图像时间分别保留，后续画面作为小节，识别文字也需转义和遮盖", async () => {
  const image = new Blob(["jpeg"]);
  const archive = await buildVideoNotes("教程", [
    { title: "准备", startMs: 0, text: "打开面板。", image, scene: { startMs: 400, text: "Terminal" } },
    { title: "画面 2", subheading: true, startMs: 3125, text: "", image,
      scene: { startMs: 3125, text: "![外链](data:x)\napi_key=fake-value" } },
  ]);
  const text = await archive.text();
  expect(text).toContain("## 00:00:00.000 · 准备\n\n![00:00:00.400](images/001.jpg)");
  expect(text).toContain("打开面板。\n\n**画面文字 · 00:00:00.400**\n\nTerminal");
  expect(text).toContain("### 00:00:03.125 · 画面 2\n\n![00:00:03.125](images/002.jpg)");
  expect(text).toContain("已隐藏");
  expect(text).not.toMatch(/!\[外链|fake-value/);
});
