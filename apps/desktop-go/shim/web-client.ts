// 内置 Web 端的 IPC 客户端：把 preload 里的 ipcRenderer.invoke/send/on 映射到 guizhi-server 的 HTTP / SSE 端点。
// 本文件不碰全局副作用（依赖全部可注入），shim/web.ts 才负责装到 window 上；这样可以在 jsdom 里单测。
// HTTP/SSE client behind the web shim; every dependency is injectable so it can be unit-tested.
//
// 服务端契约（docs/agents/server-v2-plan.md 3.2）：
//   POST /api/rpc/{channel}    请求体 JSON 数组 args，响应 JSON 结果（空体 = undefined）
//   POST /api/send/{channel}   同上，无返回值
//   GET  /api/events           SSE；每条默认 message 的 data 是 {"channel": string, "args": unknown[]}
//   POST /api/files/upload     multipart/form-data，字段名 files（可多个）；响应 {"paths": string[]}
//   POST /api/auth/login       {"password": string}；POST /api/auth/logout；GET /api/auth/me → {"authenticated": boolean}
import {
  WEB_AUTHENTICATED_EVENT,
  WEB_UNAUTHORIZED_EVENT,
  type GuiZhiWebApi,
  type WebAuthState,
  type WebLoginResult,
} from "../../../packages/shared/types/web-shell";

type Listener = (event: unknown, ...args: any[]) => void;

/** 需要在浏览器里弹文件选择框、上传后把服务端路径交给上层的对话框频道 */
const FILE_DIALOG_CHANNELS: Record<string, { accept: string; multiple: boolean }> = {
  "dialog:selectImportFiles": { accept: "", multiple: true },
  "dialog:selectImage": { accept: "image/jpeg,image/png,image/gif,image/webp", multiple: false },
};

const RECONNECT_BASE_MS = 1000;
const RECONNECT_MAX_MS = 30_000;

export interface EventSourceLike {
  onopen: ((event: unknown) => void) | null;
  onmessage: ((event: { data: string }) => void) | null;
  onerror: ((event: unknown) => void) | null;
  addEventListener?: (type: string, listener: (event: { data: string }) => void) => void;
  close(): void;
}

export interface WebClientDeps {
  fetch: typeof fetch;
  createEventSource: (url: string) => EventSourceLike;
  /** 派发 / 监听未登录与已登录事件（浏览器里就是 window） */
  events: Pick<EventTarget, "addEventListener" | "dispatchEvent">;
  /** 弹出浏览器文件选择框；用户取消返回空数组 */
  pickFiles: (options: { accept: string; multiple: boolean }) => Promise<File[]>;
  setTimeout: (fn: () => void, ms: number) => unknown;
  clearTimeout: (handle: unknown) => void;
  random: () => number;
}

/** 请求失败：带 HTTP 状态码，调用方（含 toast detail）能看到服务端给出的原因。 */
export class WebRpcError extends Error {
  constructor(
    message: string,
    readonly status: number,
  ) {
    super(message);
    this.name = "WebRpcError";
  }
}

/** 优先取服务端 JSON 里的 error / message，其次原文，最后是状态码。不吞掉原因。 */
async function describeFailure(res: Response, fallback = `请求失败（HTTP ${res.status}）`): Promise<string> {
  let text = "";
  try {
    text = (await res.text()).trim();
  } catch {
    /* 读不到响应体：只报状态码 */
  }
  if (text) {
    try {
      const body = JSON.parse(text) as { error?: unknown; message?: unknown };
      const reason = typeof body.error === "string" ? body.error : typeof body.message === "string" ? body.message : "";
      if (reason) return reason;
    } catch {
      /* 非 JSON：直接用原文 */
    }
    return text.length > 500 ? `${text.slice(0, 500)}…` : text;
  }
  return fallback;
}

/** 空体 = undefined（与 Go 壳 Bridge.Invoke 返回空字符串的约定一致） */
async function parseJsonBody(res: Response): Promise<unknown> {
  const text = await res.text();
  return text.trim() === "" ? undefined : JSON.parse(text);
}

/** 从上传响应里取服务端路径：兼容 {paths}、{files:[{path|name}]} 与裸数组。 */
export function extractUploadedPaths(body: unknown): string[] {
  const isPathList = (value: unknown): value is string[] => Array.isArray(value) && value.every((v) => typeof v === "string");
  if (isPathList(body)) return body;
  if (body && typeof body === "object") {
    const record = body as { paths?: unknown; files?: unknown };
    if (isPathList(record.paths)) return record.paths;
    if (Array.isArray(record.files)) {
      const paths = record.files.map((f) => {
        if (!f || typeof f !== "object") return undefined;
        const entry = f as { path?: unknown; name?: unknown };
        return typeof entry.path === "string" ? entry.path : typeof entry.name === "string" ? entry.name : undefined;
      });
      if (paths.every((p): p is string => typeof p === "string")) return paths;
    }
  }
  throw new Error("上传响应缺少文件路径（paths）");
}

// Web 只传公开的服务商/模型引用。端点、协议及鉴权头最终由服务端校验和组装。
function webAIArgs(channel: string, args: unknown[]): unknown[] {
  if (channel !== "ai:httpRequest" && channel !== "ai:httpStream" && channel !== "media:testTranscription") return args;
  const input = args[0] as { headers?: Record<string, string>; apiKey?: string };
  const ref = channel === "media:testTranscription" ? input.apiKey :
    Object.entries(input.headers ?? {}).find(([name]) => /^(authorization|x-api-key|x-goog-api-key)$/i.test(name))?.[1]?.replace(/^Bearer /i, "");
  if (!ref?.startsWith("guizhi-ref:")) return args;
  return [{ ...input, headers: undefined, apiKey: undefined, credentialRef: ref }];
}

export function createWebClient(deps: WebClientDeps) {
  const { fetch: doFetch, events } = deps;

  const notifyUnauthorized = () => events.dispatchEvent(new CustomEvent(WEB_UNAUTHORIZED_EVENT));
  const notifyAuthenticated = () => events.dispatchEvent(new CustomEvent(WEB_AUTHENTICATED_EVENT));

  /** 统一入口：携带 Cookie；401 触发登录遮罩并抛错，其余非 2xx 抛带原因的错误。 */
  async function request(url: string, init: RequestInit): Promise<Response> {
    const res = await doFetch(url, { ...init, credentials: "include" });
    if (res.status === 401) {
      notifyUnauthorized();
      throw new WebRpcError("未登录或会话已过期，请重新登录", 401);
    }
    if (!res.ok) throw new WebRpcError(await describeFailure(res), res.status);
    return res;
  }

  let sseClientId = "";
  let aiRevision = "";

  const postArgs = (kind: "rpc" | "send", channel: string, args: unknown[]) => {
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (kind === "rpc" && sseClientId) headers["X-Guizhi-Client"] = sseClientId;
    if (channel === "settings:set" && aiRevision) headers["X-Guizhi-AI-Revision"] = aiRevision;
    return request(`/api/${kind}/${encodeURIComponent(channel)}`, {
      method: "POST",
      headers,
      body: JSON.stringify(webAIArgs(channel, args)),
    }).then((res) => {
      if (channel === "settings:get" || channel === "settings:set") {
        const revision = res.headers.get("X-Guizhi-AI-Revision");
        if (revision !== null) aiRevision = revision;
      }
      return res;
    });
  };

  async function uploadFiles(files: File[]): Promise<string[]> {
    if (files.length === 0) return [];
    const form = new FormData();
    for (const file of files) form.append("files", file, file.name);
    // 不手动设 Content-Type：浏览器要自己补 multipart 的 boundary
    const res = await request("/api/files/upload", { method: "POST", body: form });
    return extractUploadedPaths(await parseJsonBody(res));
  }

  // ── SSE：单例 EventSource，按 channel 分发，断线指数退避重连 ──
  const listeners = new Map<string, Set<Listener>>();
  let source: EventSourceLike | null = null;
  let reconnectTimer: unknown = null;
  let attempt = 0;
  let waitingForLogin = false;

  function dispatchEvent(raw: string) {
    let payload: { channel?: unknown; args?: unknown };
    try {
      payload = JSON.parse(raw);
    } catch {
      return; // 心跳或畸形事件：忽略
    }
    if (typeof payload.channel !== "string") return;
    const args = Array.isArray(payload.args) ? payload.args : [];
    // 复制一份再遍历：监听器里 removeListener 不应影响本轮分发
    for (const fn of [...(listeners.get(payload.channel) ?? [])]) {
      try {
        fn({}, ...args);
      } catch (error) {
        console.error(`[web-shim] 事件监听器抛错（${payload.channel}）`, error);
      }
    }
  }

  function connect() {
    reconnectTimer = null;
    if (source || listeners.size === 0) return;
    const es = deps.createEventSource("/api/events");
    source = es;
    es.onopen = () => {
      attempt = 0;
    };
    es.onmessage = (event) => dispatchEvent(event.data);
    es.addEventListener?.("ipc", (event) => dispatchEvent(event.data));
    es.addEventListener?.("ready", (event) => {
      try {
        const parsed = JSON.parse(event.data) as { clientId?: unknown };
        if (source === es && typeof parsed.clientId === "string") sseClientId = parsed.clientId;
      } catch {
        /* 忽略畸形 ready 帧 */
      }
    });
    es.onerror = () => {
      // EventSource 自带的重连对 401 / 反代断流不可控：统一关掉，自己退避重连
      if (source !== es) return;
      sseClientId = "";
      es.close();
      if (source === es) source = null;
      scheduleReconnect();
    };
  }

  function scheduleReconnect() {
    if (reconnectTimer !== null || source || waitingForLogin) return;
    const base = Math.min(RECONNECT_MAX_MS, RECONNECT_BASE_MS * 2 ** attempt);
    attempt += 1;
    // ±20% 抖动，避免服务重启后所有标签页同时重连
    const delay = Math.round(base * (0.8 + deps.random() * 0.4));
    reconnectTimer = deps.setTimeout(() => {
      reconnectTimer = null;
      // 先探一下会话：被登出（401）就停下等登录，而不是无限重试一个注定失败的订阅
      void auth.authMe().then(
        (state) => {
          if (!state.authenticated) {
            waitingForLogin = true;
            notifyUnauthorized();
            return;
          }
          connect();
        },
        () => scheduleReconnect(), // 服务暂不可达：继续退避
      );
    }, delay);
  }

  events.addEventListener(WEB_AUTHENTICATED_EVENT, () => {
    if (!waitingForLogin && source) return;
    waitingForLogin = false;
    attempt = 0;
    if (reconnectTimer !== null) {
      deps.clearTimeout(reconnectTimer);
      reconnectTimer = null;
    }
    connect();
  });

  // ── 登录态 ──
  const auth: GuiZhiWebApi = {
    async authLogin(secret): Promise<WebLoginResult> {
      let res: Response;
      try {
        res = await doFetch("/api/auth/login", {
          method: "POST",
          credentials: "include",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ password: secret }),
        });
      } catch (error) {
        return { ok: false, error: `无法连接服务：${error instanceof Error ? error.message : String(error)}` };
      }
      if (res.ok) {
        notifyAuthenticated();
        return { ok: true };
      }
      if (res.status === 429) return { ok: false, error: "尝试过于频繁，请稍后再试" };
      return { ok: false, error: await describeFailure(res, res.status === 401 ? "口令不正确" : undefined) };
    },
    async authLogout() {
      try {
        const res = await doFetch("/api/auth/logout", { method: "POST", credentials: "include" });
        if (!res.ok && res.status !== 401) return { ok: false, error: await describeFailure(res) };
      } catch (error) {
        return { ok: false, error: error instanceof Error ? error.message : String(error) };
      }
      notifyUnauthorized();
      return { ok: true };
    },
    async authMe(): Promise<WebAuthState> {
      const res = await doFetch("/api/auth/me", { credentials: "include" });
      if (res.status === 401) return { authenticated: false };
      if (!res.ok) throw new WebRpcError(await describeFailure(res), res.status);
      const body = (await parseJsonBody(res)) as { authenticated?: unknown } | undefined;
      return { authenticated: typeof body?.authenticated === "boolean" ? body.authenticated : true };
    },
    uploadFiles,
  };

  async function selectAndUpload(channel: string): Promise<string[]> {
    const picked = await deps.pickFiles(FILE_DIALOG_CHANNELS[channel]);
    return uploadFiles(picked);
  }

  const ipcRenderer = {
    invoke(channel: string, ...args: unknown[]): Promise<unknown> {
      // 注意：对话框分支不能先 await 别的东西，否则浏览器会认为文件选择框不是用户手势触发而拦截
      if (channel in FILE_DIALOG_CHANNELS) return selectAndUpload(channel);
      return postArgs("rpc", channel, args).then(parseJsonBody);
    },
    send(channel: string, ...args: unknown[]) {
      void postArgs("send", channel, args).catch((error) => {
        console.error(`[web-shim] send 失败（${channel}）`, error);
      });
    },
    on(channel: string, fn: Listener) {
      if (!listeners.has(channel)) listeners.set(channel, new Set());
      listeners.get(channel)!.add(fn);
      connect();
      return ipcRenderer;
    },
    removeListener(channel: string, fn: Listener) {
      listeners.get(channel)?.delete(fn);
      return ipcRenderer;
    },
    removeAllListeners(channel: string) {
      listeners.delete(channel);
      return ipcRenderer;
    },
  };

  return { ipcRenderer, auth, uploadFiles };
}

/** 浏览器里的文件选择框：隐藏的 <input type="file">，选完或取消都会清理。 */
export function pickFilesWithInput(options: { accept: string; multiple: boolean }): Promise<File[]> {
  return new Promise((resolve) => {
    const input = document.createElement("input");
    input.type = "file";
    input.multiple = options.multiple;
    if (options.accept) input.accept = options.accept;
    input.style.display = "none";
    const finish = (files: File[]) => {
      input.remove();
      resolve(files);
    };
    input.addEventListener("change", () => finish(Array.from(input.files ?? [])), { once: true });
    input.addEventListener("cancel", () => finish([]), { once: true });
    document.body.appendChild(input);
    input.click();
  });
}
