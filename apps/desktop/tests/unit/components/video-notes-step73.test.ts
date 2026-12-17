// @vitest-environment node
import { expect, it } from "vitest";
import { buildFrameNotes, buildVideoNotes } from "../../../src/renderer/components/library/video-notes-export";

it("第 73 步导出：无旁白、无画面文字、人工校正与跨小时时间均清楚标注且不补造命令", async () => {
  const img = new Blob(["fake-jpg"]);
  const archive = await buildVideoNotes(
    "部署复现教程",
    [
      {
        title: "首帧初始化",
        startMs: 0,
        text: "旁白提到 docker compose up。",
        image: img,
        scene: {
          startMs: 0,
          text: "podman compose up --build",
          originalText: "podman compose up",
        },
      },
      {
        title: "静默画面 2",
        subheading: true,
        startMs: 3661250,
        text: "",
        image: img,
        scene: { startMs: 3661250, text: "" },
      },
    ],
    "画面文字",
    {
      missingScreen: "这张画面未识别到文字。",
      missingNarration: "本段无旁白文字稿。",
      correctedBadge: "已校正",
    },
  );
  const text = await archive.text();
  expect(text).toContain("## 00:00:00.000 · 首帧初始化");
  expect(text).toContain("旁白提到 docker compose up。");
  expect(text).toContain("**画面文字（已校正） · 00:00:00.000**\n\npodman compose up --build");
  expect(text).toContain("### 01:01:01.250 · 静默画面 2");
  expect(text).toContain("_本段无旁白文字稿。_");
  expect(text).toContain("**画面文字 · 01:01:01.250**\n\n_这张画面未识别到文字。_");
});

it("第 73 步双帧笔记导出：首帧、跨小时与片尾时间顺序稳定且完整保留人工补充", async () => {
  const frame = (startMs: number) => ({ startMs, image: new TextEncoder().encode("jpg") });
  const archive = buildFrameNotes(
    "两小时演练",
    [
      {
        noteId: 2,
        question: "片尾校验？",
        answer: "画面显示 CHECKSUM OK。",
        correction: "无旁白，仅以画面输出为准",
        frames: [frame(3661250), frame(7199500)],
      },
      {
        noteId: 1,
        question: "首帧状态？",
        answer: "初始为空白终端。",
        frames: [frame(0)],
      },
    ],
    { question: "问题", answer: "回答", correction: "我的补充", earlier: "前帧", later: "后帧" },
  );
  const text = await archive.text();
  expect(text.indexOf("## 1 · 00:00:00.000")).toBeGreaterThan(-1);
  expect(text.indexOf("## 2 · 01:01:01.250 → 01:59:59.500")).toBeGreaterThan(
    text.indexOf("## 1 · 00:00:00.000"),
  );
  expect(text).toContain("无旁白，仅以画面输出为准");
});
