/**
 * 内置 Web 端（guizhi-server 静态托管的渲染进程）与薄壳 shim（apps/desktop-go/shim/web.ts）之间的契约。
 * 桌面端不会用到：只有 `window.__GUIZHI_WEB_MODE__ === true` 时才存在。
 * Contract between the built-in web UI and the browser shim; desktop builds never touch it.
 */

/** 任意 /api/* 请求返回 401（会话缺失或过期）时，shim 在 window 上派发该事件，登录门禁据此弹出遮罩。 */
export const WEB_UNAUTHORIZED_EVENT = "guizhi:web-unauthorized";

/** 登录成功后派发：SSE 订阅据此恢复连接，登录门禁据此收起遮罩。 */
export const WEB_AUTHENTICATED_EVENT = "guizhi:web-authenticated";

/** GET /api/auth/me 的归一化结果。 */
export interface WebAuthState {
  authenticated: boolean;
}

/** POST /api/auth/login 的归一化结果；失败原因进 error，可直接展示。 */
export interface WebLoginResult {
  ok: boolean;
  error?: string;
}

/** shim 暴露在 `window.guizhiWeb` 的轻量 API。 */
export interface GuiZhiWebApi {
  /** 用管理员口令 / 主 Token 登录（POST /api/auth/login，请求体 { password }）。 */
  authLogin(secret: string): Promise<WebLoginResult>;
  /** 退出登录（POST /api/auth/logout），随后派发未登录事件。 */
  authLogout(): Promise<{ ok: boolean; error?: string }>;
  /** 查询当前会话（GET /api/auth/me）；网络故障时抛错，调用方应提示重试而不是当作未登录。 */
  authMe(): Promise<WebAuthState>;
  /** 把浏览器里的 File 上传到 /api/files/upload，返回服务端路径（可直接作为导入任务的 file 输入）。 */
  uploadFiles(files: File[]): Promise<string[]>;
}
