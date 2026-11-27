import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
import {
  WEB_AUTHENTICATED_EVENT,
  WEB_UNAUTHORIZED_EVENT,
  type GuiZhiWebApi,
} from "@guizhi/shared/types/web-shell";
import { changeLanguage, i18nReady } from "../../../src/renderer/i18n";
import { ToastProvider } from "../../../src/renderer/components/ui/Toast";
import { WebAuthGate, WebLogoutButton } from "../../../src/renderer/components/app/WebAuthGate";
import { isWebRuntime } from "../../../src/renderer/runtime";

let web: { [K in keyof GuiZhiWebApi]: ReturnType<typeof vi.fn> };

function renderGate() {
  return render(
    <ToastProvider>
      <WebAuthGate>
        <div data-testid="app">主界面</div>
        <WebLogoutButton />
      </WebAuthGate>
    </ToastProvider>,
  );
}

describe("Web 登录门禁", () => {
  beforeAll(async () => {
    await i18nReady;
    await changeLanguage("zh");
  });

  beforeEach(() => {
    web = {
      authLogin: vi.fn().mockResolvedValue({ ok: true }),
      authLogout: vi.fn().mockResolvedValue({ ok: true }),
      authMe: vi.fn().mockResolvedValue({ authenticated: true }),
      uploadFiles: vi.fn().mockResolvedValue([]),
    };
    window.__GUIZHI_WEB_MODE__ = true;
    window.guizhiWeb = web as unknown as GuiZhiWebApi;
  });

  afterEach(() => {
    delete window.__GUIZHI_WEB_MODE__;
    delete window.guizhiWeb;
  });

  it("桌面端（无 Web 标记）原样透传，不查会话、不渲染退出按钮", () => {
    delete window.__GUIZHI_WEB_MODE__;
    expect(isWebRuntime()).toBe(false);
    renderGate();
    expect(screen.getByTestId("app")).toBeInTheDocument();
    expect(screen.queryByTestId("web-logout")).not.toBeInTheDocument();
    expect(web.authMe).not.toHaveBeenCalled();
  });

  it("Web 标记同时让 isWebRuntime 为真（兼容旧标记）", () => {
    expect(isWebRuntime()).toBe(true);
    delete window.__GUIZHI_WEB_MODE__;
    window.__GUIZHI_WEB__ = true;
    expect(isWebRuntime()).toBe(true);
    delete window.__GUIZHI_WEB__;
  });

  it("已登录：查询会话后显示主界面", async () => {
    renderGate();
    expect(screen.queryByTestId("app")).not.toBeInTheDocument();
    expect(await screen.findByTestId("app")).toBeInTheDocument();
    expect(screen.queryByTestId("web-login")).not.toBeInTheDocument();
  });

  it("未登录：只显示登录页，不挂载主界面；登录成功后进入", async () => {
    web.authMe.mockResolvedValue({ authenticated: false });
    const user = userEvent.setup();
    renderGate();

    expect(await screen.findByTestId("web-login")).toBeInTheDocument();
    expect(screen.queryByTestId("app")).not.toBeInTheDocument();
    const password = screen.getByLabelText("管理员口令 / Token");
    expect(password).toHaveAttribute("type", "password");
    expect(screen.getByRole("button", { name: "登录" })).toBeDisabled();

    await user.type(password, " s3cret ");
    await user.click(screen.getByRole("button", { name: "登录" }));
    expect(web.authLogin).toHaveBeenCalledWith("s3cret");

    act(() => {
      window.dispatchEvent(new CustomEvent(WEB_AUTHENTICATED_EVENT));
    });
    expect(await screen.findByTestId("app")).toBeInTheDocument();
    expect(screen.queryByTestId("web-login")).not.toBeInTheDocument();
  });

  it("登录失败：显示服务端给出的原因，口令框保留，可以重试", async () => {
    web.authMe.mockResolvedValue({ authenticated: false });
    web.authLogin.mockResolvedValue({ ok: false, error: "口令不正确" });
    const user = userEvent.setup();
    renderGate();

    await user.type(await screen.findByLabelText("管理员口令 / Token"), "bad");
    await user.click(screen.getByRole("button", { name: "登录" }));

    expect(await screen.findByText("口令不正确")).toBeInTheDocument();
    expect(screen.getByLabelText("管理员口令 / Token")).toHaveValue("bad");
    expect(screen.queryByTestId("app")).not.toBeInTheDocument();
  });

  it("会话过期（401 事件）：主界面保持挂载，上方盖出登录遮罩，重新登录后收起", async () => {
    renderGate();
    await screen.findByTestId("app");

    act(() => {
      window.dispatchEvent(new CustomEvent(WEB_UNAUTHORIZED_EVENT));
    });
    expect(await screen.findByTestId("web-login")).toHaveTextContent("登录已过期");
    expect(screen.getByTestId("app")).toBeInTheDocument();

    act(() => {
      window.dispatchEvent(new CustomEvent(WEB_AUTHENTICATED_EVENT));
    });
    await waitFor(() => expect(screen.queryByTestId("web-login")).not.toBeInTheDocument());
    expect(screen.getByTestId("app")).toBeInTheDocument();
  });

  it("查询会话时服务不可达：给出原因与重试，而不是误判为未登录", async () => {
    web.authMe.mockRejectedValueOnce(new Error("Failed to fetch"));
    const user = userEvent.setup();
    renderGate();

    expect(await screen.findByRole("alert")).toHaveTextContent("Failed to fetch");
    expect(screen.queryByTestId("web-login")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByTestId("app")).toBeInTheDocument();
  });

  it("退出登录按钮调用 authLogout；失败时 toast 带可展开的详细原因", async () => {
    const user = userEvent.setup();
    renderGate();
    await screen.findByTestId("app");

    await user.click(screen.getByTestId("web-logout"));
    expect(web.authLogout).toHaveBeenCalledTimes(1);

    web.authLogout.mockResolvedValueOnce({ ok: false, error: "存储不可用" });
    await user.click(screen.getByTestId("web-logout"));
    expect(await screen.findByText("退出登录失败")).toBeInTheDocument();
  });
});
