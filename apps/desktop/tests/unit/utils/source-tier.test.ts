import { describe, expect, it } from "vitest";
import { resolveSourceBadge } from "@guizhi/shared/utils/source-tier";

describe("resolveSourceBadge", () => {
  it("用户原创与 Agent 写入都是个人记录，批注与否不改变", () => {
    expect(resolveSourceBadge({ sourceOrigin: "manual", userNote: "" })).toBe("personal");
    expect(resolveSourceBadge({ sourceOrigin: "manual", userNote: "我的看法" })).toBe("personal");
    expect(resolveSourceBadge({ sourceOrigin: "agent" })).toBe("personal");
  });

  it("外部采集：有批注是含批注资料，没有是外部剪藏", () => {
    expect(resolveSourceBadge({ sourceOrigin: "capture", userNote: "值得复盘" })).toBe("annotated");
    expect(resolveSourceBadge({ sourceOrigin: "capture", userNote: "" })).toBe("external");
    expect(resolveSourceBadge({ sourceOrigin: "capture" })).toBe("external");
  });

  it("只有空白的批注不算批注", () => {
    expect(resolveSourceBadge({ sourceOrigin: "capture", userNote: " \n\t " })).toBe("external");
  });

  it("来源未知时不下判断", () => {
    expect(resolveSourceBadge({})).toBeNull();
    expect(resolveSourceBadge({ userNote: "有批注但来源未知" })).toBeNull();
  });
});
