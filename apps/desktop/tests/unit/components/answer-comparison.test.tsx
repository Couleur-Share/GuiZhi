import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { AnswerComparison, compareAnswers, NewerAnswer, originalAnswers } from "../../../src/renderer/components/ask/AnswerComparison";
import type { AskMessage } from "../../../src/renderer/stores/ask.store";
import type { QaSourceRef } from "../../../src/renderer/services/knowledge-ai/qa";

beforeAll(async () => { await i18nReady; await changeLanguage("zh"); });
const scroll = vi.fn();
const previousScroll = HTMLElement.prototype.scrollIntoView;
beforeEach(() => { HTMLElement.prototype.scrollIntoView = scroll; scroll.mockClear(); });
afterEach(() => { HTMLElement.prototype.scrollIntoView = previousScroll; vi.unstubAllGlobals(); vi.restoreAllMocks(); });

const source = { kind: "item", ordinal: 3, refId: "a", title: "旧文", evidence: { text: "旧摘录" } } as QaSourceRef;
const original: AskMessage = { id: "m", question: "音量？", answer: "关闭增益 [3]。调到 65% [3]。", sources: [source], status: "done", steps: [] };
const current: AskMessage = { ...original, id: "r", recheckOf: "m", answer: "关闭增益【1】。调到 75% [1]。",
  sources: [{ ...source, ordinal: 1, title: "新文", evidence: { ...source.evidence!, text: "新摘录" } }, source] };

it("仅按显式关系匹配同一会话已完成的原回答，重复提问与旧会话不猜测配对", () => {
  expect(originalAnswers([original, current]).size).toBe(0);
  vi.stubGlobal("__GUIZHI_WEB__", true);
  const duplicate = { ...original, id: "later" };
  const pairs = originalAnswers([original, duplicate, current, { ...current, id: "error", status: "error" },
    { ...current, id: "busy", status: "running" }, { ...duplicate, id: "note", reviewOf: "later" }]);
  expect([...pairs.keys()]).toEqual(["r", "note"]);
  expect(pairs.get("r")).toBe(original);
  expect(pairs.get("note")).toBe(duplicate);
  expect(originalAnswers([current, original]).get("r")).toBeUndefined();
  expect(originalAnswers([duplicate, current]).get("r")).toBeUndefined();
});

it("忽略引用重排，区分小数、重复句和代码下标，未引用的来源不参与", () => {
  expect(compareAnswers(original, current)).toMatchObject({
    shared: ["关闭增益。"], removed: ["调到 65%。"], added: ["调到 75%。"],
    before: [source], after: [current.sources[0]],
  });
  const result = compareAnswers({ ...original, answer: "2.5 [3]。重复。重复。\n`arr[3]`" },
    { ...current, answer: "2.5 [1]。重复。\n`arr[1]`" });
  expect(result.shared).toEqual(["2.5。", "重复。"]);
  expect(result.removed).toEqual(["重复。", "`arr[3]`"]);
  expect(result.added).toEqual(["`arr[1]`"]);
});

it("跳转只聚焦当前会话的新版回答，既不展开对比也不调用模型", () => {
  const request = vi.fn();
  vi.stubGlobal("fetch", request);
  render(<><div data-answer-list><AnswerComparison original={original} current={current} /></div>
    <div data-answer-list><NewerAnswer id={current.id} /><AnswerComparison original={original} current={current} /></div></>);
  fireEvent.click(screen.getByText("已有新版回答 · 跳转查看"));
  const target = screen.getAllByText("对比原回答与复核结果")[1];
  expect(target).toHaveFocus();
  expect(target).toHaveAttribute("aria-expanded", "false");
  expect(scroll).toHaveBeenCalledWith({ block: "center" });
  expect(request).not.toHaveBeenCalled();
});

it("对比只读取已保存的引用，清除后即使面板已展开也不显示旧证据", () => {
  const request = vi.fn();
  vi.stubGlobal("fetch", request);
  const { rerender } = render(<AnswerComparison original={original} current={current} />);
  expect(screen.queryByText("旧摘录")).toBeNull();
  fireEvent.click(screen.getByText("对比原回答与复核结果"));
  expect(scroll).toHaveBeenCalledWith({ block: "start" });
  expect(screen.getByText("65%", { selector: "mark" })).toBeVisible();
  expect(screen.getByText("75%", { selector: "mark" })).toBeVisible();
  expect(screen.getByText("旧摘录")).toBeTruthy();
  expect(screen.getByText("新摘录")).toBeTruthy();
  expect(screen.getByText("两次都有的句子（1）")).toBeTruthy();
  rerender(<AnswerComparison original={{ ...original, sources: [{ ...source, cleared: true }] }} current={current} />);
  expect(screen.queryByText("旧摘录")).toBeNull();
  expect(screen.queryByText(/旧文/)).toBeNull();
  expect(screen.getByText("来源已清除")).toBeTruthy();
  rerender(<AnswerComparison current={current} />);
  expect(screen.getByText(/原回答已不在/)).toBeTruthy();
  expect(screen.queryByText("新摘录")).toBeNull();
  expect(request).not.toHaveBeenCalled();
});

it("文字相同但引用更换时仍能对照依据，缺失摘录不回填，截断时提示", () => {
  const old = { ...original, answer: "关闭增益 [3]。", sources: [{ ...source, evidence: undefined }], truncated: true };
  render(<AnswerComparison original={old} current={{ ...current, answer: "关闭增益 [1]。" }} />);
  fireEvent.click(screen.getByText("对比原回答与复核结果"));
  expect(screen.getAllByText("没有独有的句子")).toHaveLength(2);
  expect(screen.getByText("未保存历史片段")).toBeTruthy();
  expect(screen.getByText("新摘录")).toBeTruthy();
  expect(screen.getByText(/有回答被截断/)).toBeTruthy();
  expect(screen.getByText("关闭增益。")).toBeVisible();
});
