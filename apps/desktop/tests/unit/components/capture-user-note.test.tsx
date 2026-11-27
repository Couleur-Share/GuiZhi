import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import { installWindowMocks } from "../../helpers/window";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { ToastProvider } from "../../../src/renderer/components/ui/Toast";
import { CaptureDialog } from "../../../src/renderer/components/capture/CaptureDialog";

const DOUYIN_SHARE_TEXT =
  "0.02 复制打开抖音，看看【六叔ultra的作品】4 个提示词 https://v.douyin.com/0lZNY93J6Ck/ :3pm t@E.Ul FhB:/ 12/15";

let enqueue: ReturnType<typeof vi.fn>;

async function open(text?: string) {
  const user = userEvent.setup();
  render(
    <ToastProvider>
      <CaptureDialog isOpen onClose={() => {}} />
    </ToastProvider>,
  );
  if (text !== undefined) {
    await user.click(screen.getByTestId("capture-draft"));
    await user.paste(text);
  }
  return user;
}

describe("快速采集：个人批注 / 收藏理由", () => {
  beforeAll(async () => {
    await i18nReady;
    await changeLanguage("zh");
  });

  beforeEach(() => {
    sessionStorage.clear();
    enqueue = vi.fn().mockResolvedValue([]);
    installWindowMocks({
      api: {
        collection: { list: vi.fn().mockResolvedValue([]) },
        import: { enqueue, list: vi.fn().mockResolvedValue([]), selectFiles: vi.fn().mockResolvedValue([]) },
      },
    });
  });

  it("只有链接时显示空的批注框，填写后随每个链接任务一起提交", async () => {
    const user = await open("https://example.com/a\nhttps://example.com/b");
    const note = screen.getByTestId("capture-user-note");
    expect(note).toHaveValue("");

    await user.type(note, "两篇对比着看");
    await user.click(screen.getByTestId("capture-submit"));

    expect(enqueue).toHaveBeenCalledWith([
      { kind: "url", input: "https://example.com/a", collectionId: null, tagNames: undefined, userNote: "两篇对比着看" },
      { kind: "url", input: "https://example.com/b", collectionId: null, tagNames: undefined, userNote: "两篇对比着看" },
    ]);
  });

  it("不填批注就不带 userNote 字段", async () => {
    const user = await open("https://example.com/a");
    await user.click(screen.getByTestId("capture-submit"));
    const [inputs] = enqueue.mock.calls[0];
    expect(inputs[0]).not.toHaveProperty("userNote");
  });

  it("混合输入改为按链接采集时，链接外的附言自动预填，不再被丢弃", async () => {
    const user = await open("这篇讲 RAG 评测，回头对照第三节 https://example.com/a");
    // 普通网页默认存文本：此时没有批注框
    expect(screen.queryByTestId("capture-user-note")).not.toBeInTheDocument();

    await user.click(screen.getByTestId("capture-switch-kind"));
    expect(screen.getByTestId("capture-user-note")).toHaveValue("这篇讲 RAG 评测，回头对照第三节");

    await user.click(screen.getByTestId("capture-submit"));
    expect(enqueue).toHaveBeenCalledWith([
      {
        kind: "url",
        input: "https://example.com/a",
        collectionId: null,
        tagNames: undefined,
        userNote: "这篇讲 RAG 评测，回头对照第三节",
      },
    ]);
  });

  it("预填后用户可以修改甚至清空，之后不会被粘贴内容覆盖", async () => {
    const user = await open("留着以后看 https://example.com/a");
    await user.click(screen.getByTestId("capture-switch-kind"));
    const note = screen.getByTestId("capture-user-note");
    expect(note).toHaveValue("留着以后看");

    await user.clear(note);
    expect(note).toHaveValue("");
    await user.click(screen.getByTestId("capture-submit"));
    expect(enqueue.mock.calls[0][0][0]).not.toHaveProperty("userNote");
  });

  it("平台分享口令的样板文字不会被当成批注预填", async () => {
    await open(DOUYIN_SHARE_TEXT);
    expect(screen.getByTestId("capture-user-note")).toHaveValue("");
  });

  it("纯文本笔记不显示批注框", async () => {
    await open("今天的会议纪要");
    expect(screen.queryByTestId("capture-user-note")).not.toBeInTheDocument();
  });
});
