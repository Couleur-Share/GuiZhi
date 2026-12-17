import { beforeEach, describe, expect, it, vi } from "vitest";
import { describeLoadError } from "../../../src/renderer/stores/load-error";
import {
  reportOperationError,
  runGuardedMutation,
  useOperationErrorStore,
} from "../../../src/renderer/stores/operation-error.store";

describe("错误体验与异步变更守卫契约", () => {
  beforeEach(() => {
    useOperationErrorStore.getState().clear();
  });

  it("describeLoadError 对 Error、字符串与空白异常均返回非空可读描述", () => {
    expect(describeLoadError(new Error("SQLITE_CORRUPT"))).toBe("SQLITE_CORRUPT");
    expect(describeLoadError("网络超时")).toBe("网络超时");
    expect(describeLoadError(new Error("   "))).toBeTruthy();
    expect(describeLoadError(null)).toBeTruthy();
  });

  it("runGuardedMutation 捕获异常后投递错误通道、写入 appError 日志并返回 false，不向外抛出未处理拒绝", async () => {
    const appError = vi.fn();
    (window as unknown as { api: unknown }).api = { log: { appError } };

    const ok = await runGuardedMutation("library.bulkTag", "批量创建标签", async () => {
      throw new Error("成功 2 项，失败 1 项\n- DupTag：标签已存在");
    });

    expect(ok).toBe(false);
    const latest = useOperationErrorStore.getState().latest;
    expect(latest).not.toBeNull();
    expect(latest?.actionKey).toBe("library.bulkTag");
    expect(latest?.message).toContain("成功 2 项，失败 1 项");
    expect(appError).toHaveBeenCalledWith({
      scope: "renderer",
      action: "批量创建标签",
      message: "成功 2 项，失败 1 项\n- DupTag：标签已存在",
    });
  });

  it("连续两次相同错误仍分配单调递增序号，确保 Toast 不会漏弹", () => {
    (window as unknown as { api: unknown }).api = { log: { appError: vi.fn() } };
    reportOperationError("tag.create", "创建标签", new Error("重复名称"));
    const firstId = useOperationErrorStore.getState().latest?.id ?? 0;
    reportOperationError("tag.create", "创建标签", new Error("重复名称"));
    const secondId = useOperationErrorStore.getState().latest?.id ?? 0;
    expect(secondId).toBeGreaterThan(firstId);
  });
});
