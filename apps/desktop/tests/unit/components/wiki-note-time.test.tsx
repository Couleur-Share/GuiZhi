import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { WikiMarkdown } from "../../../src/renderer/components/wiki/WikiMarkdown";

it("笔记时间只接受本页服务端提供的定位信息，普通 Wiki 链接仍可跳页", () => {
  const target = { itemId: "video", updatedAt: 10, startMs: 4050 };
  const onSeek = vi.fn(), onNavigate = vi.fn();
  render(<WikiMarkdown body={"[[录音]]\n\n> 来源 · [0:04.050](#frame-note=notes:1.4050) [伪造时间](#frame-note=notes:1.9000)"}
    frameTargets={{ "notes:1.4050": target }} onSeek={onSeek} onNavigate={onNavigate} />);
  expect(screen.queryByRole("button", { name: "伪造时间" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "0:04.050" }));
  expect(onSeek).toHaveBeenCalledWith(target);
  fireEvent.click(screen.getByRole("button", { name: "录音" }));
  expect(onNavigate).toHaveBeenCalledWith("录音");
});

it("旧版累计分钟和新版时分秒使用相同的双帧定位，保留手写说明", () => {
  const key = "notes:7:3600140:3601980:x";
  const first = { itemId: "video", updatedAt: 10, startMs: 3600140 };
  const last = { ...first, startMs: 3601980 };
  const frameTargets = { [`${key}.3600140`]: first, [`${key}.3601980`]: last };
  const onSeek = vi.fn();
  const props = { frameTargets, onSeek, onNavigate: vi.fn() };
  const legacy = `[60:00.140](#frame-note=${key}.3600140) → [60:01.980](#frame-note=${key}.3601980)`;
  const { rerender } = render(<WikiMarkdown {...props} body={legacy} />);
  fireEvent.click(screen.getByRole("button", { name: "1:00:00.140" }));
  fireEvent.click(screen.getByRole("button", { name: "1:00:01.980" }));
  rerender(<WikiMarkdown {...props} body={`[开场](#frame-note=${key}.3600140) → [1:00:01.980](#frame-note=${key}.3601980)`} />);
  fireEvent.click(screen.getByRole("button", { name: "开场" }));
  fireEvent.click(screen.getByRole("button", { name: "1:00:01.980" }));
  expect(onSeek.mock.calls).toEqual([[first], [last], [first], [last]]);

  rerender(<WikiMarkdown {...props} body={legacy} frameTargets={{}} />);
  expect(screen.queryByRole("button")).toBeNull();
  expect(screen.getByText("60:01.980")).toBeTruthy();
});
