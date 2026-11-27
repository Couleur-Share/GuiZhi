// 内置 Web 端构建里 `electron` 模块的替身（vite.web-preload.config.ts 把 electron 别名到本文件）。
// 与 electron.ts（MyGo 桌面壳）对应：preload 的 invoke/send/on 原样运行，只是传输层换成 HTTP + SSE，
// 由 guizhi-server 的 /api/rpc、/api/send、/api/events 承接，见 web-client.ts 顶部的契约说明。
// Replacement for the `electron` module in the built-in web build.
import type { GuiZhiWebApi } from "../../../packages/shared/types/web-shell";
import { installMediaUrlRewrite } from "./media-urls";
import { createWebClient, pickFilesWithInput } from "./web-client";

declare global {
  interface Window {
    /** 内置 Web 端标记：渲染进程据此启用登录门禁等 Web 专属行为；桌面端不存在 */
    __GUIZHI_WEB_MODE__?: boolean;
    guizhiWeb?: GuiZhiWebApi;
  }
}

window.__GUIZHI_WEB_MODE__ = true;
// local-image:// / local-video:// 改写为同源 /api/media/images|videos/（含 srcdoc 与 CSP）
installMediaUrlRewrite({ mode: "web" });

const client = createWebClient({
  fetch: (input, init) => window.fetch(input, init),
  createEventSource: (url) => new EventSource(url, { withCredentials: true }),
  events: window,
  pickFiles: pickFilesWithInput,
  setTimeout: (fn, ms) => window.setTimeout(fn, ms),
  clearTimeout: (handle) => window.clearTimeout(handle as number),
  random: Math.random,
});

window.guizhiWeb = client.auth;

// preload 回调的首个参数类型。服务端不传递真实事件对象（始终是 {}），保留该名字让 preload 源码的类型标注不变。
export interface IpcRendererEvent {}

export const ipcRenderer = client.ipcRenderer;

// contextBridge 的作用是把对象放进页面主世界；浏览器里没有隔离世界，直接挂到 window。
export const contextBridge = {
  exposeInMainWorld(name: string, value: unknown) {
    (window as any)[name] = value;
  },
};

// 浏览器拿不到本地文件路径；拖放的文件由渲染进程经 window.guizhiWeb.uploadFiles 上传。
export const webUtils = {
  getPathForFile(_file: File): string {
    return "";
  },
};
