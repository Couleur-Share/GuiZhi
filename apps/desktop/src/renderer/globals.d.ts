import type { API } from "../preload";
import type { GuiZhiWebApi } from "@guizhi/shared/types/web-shell";

declare global {
  interface Window {
    api: API;
    __GUIZHI_WEB__?: boolean;
    /** 内置 Web 端标记，由 shim/web.ts 在 preload 阶段设置；桌面端不存在 */
    __GUIZHI_WEB_MODE__?: boolean;
    /** 内置 Web 端的登录与上传 API，仅 Web 模式存在 */
    guizhiWeb?: GuiZhiWebApi;
  }
}

export {};
