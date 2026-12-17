import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  WEB_AUTHENTICATED_EVENT,
  WEB_UNAUTHORIZED_EVENT,
} from "@guizhi/shared/types/web-shell";
import {
  createWebClient,
  extractUploadedPaths,
  WebRpcError,
  type EventSourceLike,
} from "../../../../desktop-go/shim/web-client";

class FakeEventSource implements EventSourceLike {
  static instances: FakeEventSource[] = [];
  onopen: ((event: unknown) => void) | null = null;
  onmessage: ((event: { data: string }) => void) | null = null;
  onerror: ((event: unknown) => void) | null = null;
  closed = false;
  constructor(readonly url: string) {
    FakeEventSource.instances.push(this);
  }
  close() {
    this.closed = true;
  }
  emit(payload: unknown) {
    this.onmessage?.({ data: typeof payload === "string" ? payload : JSON.stringify(payload) });
  }
}

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

interface Harness {
  fetchMock: ReturnType<typeof vi.fn>;
  events: EventTarget;
  timers: { fn: () => void; ms: number }[];
  pickFiles: ReturnType<typeof vi.fn>;
  client: ReturnType<typeof createWebClient>;
}

function setup(): Harness {
  const fetchMock = vi.fn();
  const events = new EventTarget();
  const timers: { fn: () => void; ms: number }[] = [];
  const pickFiles = vi.fn().mockResolvedValue([]);
  const client = createWebClient({
    fetch: fetchMock as unknown as typeof fetch,
    createEventSource: (url) => new FakeEventSource(url),
    events,
    pickFiles,
    setTimeout: (fn, ms) => {
      timers.push({ fn, ms });
      return timers.length;
    },
    clearTimeout: () => {},
    random: () => 0.5, // 抖动系数恰为 1，延迟等于基数
  });
  return { fetchMock, events, timers, pickFiles, client };
}

/** 等 .then 链上的微任务跑完 */
const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

beforeEach(() => {
  FakeEventSource.instances = [];
  vi.spyOn(console, "error").mockImplementation(() => {});
});

describe("Web 模型传输", () => {
  it.each(["Authorization", "x-api-key", "x-goog-api-key"])("将 %s 变为公开引用", async (name) => {
    const h = setup();
    h.fetchMock.mockResolvedValue(json({ ok: true }));
    const credentialRef = "guizhi-ref:m:m1";
    await h.client.ipcRenderer.invoke("ai:httpRequest", {
      url: "/v1/models", headers: { [name]: (name === "Authorization" ? "Bearer " : "") + credentialRef },
    });
    expect(JSON.parse(h.fetchMock.mock.calls[0][1].body)).toEqual([{ url: "/v1/models", credentialRef }]);
  });

  it("保存时携带最近成功读取或写入的配置版本", async () => {
    const h = setup();
    for (const version of ["0", "1", "2"]) {
      h.fetchMock.mockResolvedValueOnce(new Response("true", {
        headers: { "X-Guizhi-AI-Revision": version },
      }));
    }
    await h.client.ipcRenderer.invoke("settings:get");
    await h.client.ipcRenderer.invoke("settings:set", { aiProviders: [] });
    await h.client.ipcRenderer.invoke("settings:set", { aiProviders: [] });
    expect(h.fetchMock.mock.calls[1][1].headers["X-Guizhi-AI-Revision"]).toBe("0");
    expect(h.fetchMock.mock.calls[2][1].headers["X-Guizhi-AI-Revision"]).toBe("1");
  });

  it("转写测试只传端点引用", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(json({ success: true }));
    await h.client.ipcRenderer.invoke("media:testTranscription", { apiKey: "guizhi-ref:m:m1", model: "audio" });
    expect(JSON.parse(h.fetchMock.mock.calls[0][1].body)).toEqual([{ model: "audio", credentialRef: "guizhi-ref:m:m1" }]);
  });
});

describe("ipcRenderer.invoke → POST /api/rpc/{channel}", () => {
  it("频道名编码进路径，args 作为 JSON 数组，携带 Cookie，返回解析后的结果", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(json({ id: "k1" }));

    const result = await h.client.ipcRenderer.invoke("knowledge:get", "id/with space", { a: 1 });

    expect(result).toEqual({ id: "k1" });
    const [url, init] = h.fetchMock.mock.calls[0];
    expect(url).toBe("/api/rpc/knowledge%3Aget");
    expect(init).toMatchObject({ method: "POST", credentials: "include" });
    expect(JSON.parse(init.body)).toEqual(["id/with space", { a: 1 }]);
  });

  it("空响应体解析为 undefined（与桌面 Bridge.Invoke 的空串约定一致）", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(new Response("", { status: 200 }));
    await expect(h.client.ipcRenderer.invoke("settings:set", "k", "v")).resolves.toBeUndefined();
  });

  it("401 派发未登录事件并抛错", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(json({ error: "unauthorized" }, 401));
    const onUnauthorized = vi.fn();
    h.events.addEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);

    const failure = h.client.ipcRenderer.invoke("knowledge:list", {});
    await expect(failure).rejects.toBeInstanceOf(WebRpcError);
    await expect(failure).rejects.toMatchObject({ status: 401 });
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("其他失败把服务端给出的原因带进错误，不吞成泛泛的「失败」", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(json({ error: "SQLITE_BUSY: database is locked" }, 500));
    await expect(h.client.ipcRenderer.invoke("knowledge:update", "id", {})).rejects.toMatchObject({
      message: "SQLITE_BUSY: database is locked",
      status: 500,
    });
  });

  it("非 JSON 的错误响应用原文，空响应体只报状态码", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValueOnce(new Response("bad gateway", { status: 502 }));
    await expect(h.client.ipcRenderer.invoke("x")).rejects.toMatchObject({ message: "bad gateway" });
    h.fetchMock.mockResolvedValueOnce(new Response("", { status: 503 }));
    await expect(h.client.ipcRenderer.invoke("x")).rejects.toMatchObject({ message: "请求失败（HTTP 503）" });
  });
});

describe("ipcRenderer.send → POST /api/send/{channel}", () => {
  it("发出请求且不返回 Promise；失败只记日志", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(new Response("", { status: 200 }));
    expect(h.client.ipcRenderer.send("ai:httpStreamAbort", "req-1")).toBeUndefined();
    const [url, init] = h.fetchMock.mock.calls[0];
    expect(url).toBe("/api/send/ai%3AhttpStreamAbort");
    expect(JSON.parse(init.body)).toEqual(["req-1"]);

    h.fetchMock.mockRejectedValue(new Error("offline"));
    h.client.ipcRenderer.send("ai:httpStreamAbort", "req-2");
    await flush();
    expect(console.error).toHaveBeenCalled();
  });
});

describe("ipcRenderer.on → /api/events（单例 SSE）", () => {
  it("多个频道共用一个 EventSource，按 channel 分发，首个参数是空事件对象", () => {
    const h = setup();
    const onChunk = vi.fn();
    const onProgress = vi.fn();
    h.client.ipcRenderer.on("ai:httpStream:chunk", onChunk).on("import:progress", onProgress);

    expect(FakeEventSource.instances).toHaveLength(1);
    expect(FakeEventSource.instances[0].url).toBe("/api/events");

    FakeEventSource.instances[0].emit({ channel: "ai:httpStream:chunk", args: ["r1", "你好"] });
    expect(onChunk).toHaveBeenCalledWith({}, "r1", "你好");
    expect(onProgress).not.toHaveBeenCalled();
  });

  it("removeListener / removeAllListeners 之后不再收到；畸形事件被忽略", () => {
    const h = setup();
    const a = vi.fn();
    const b = vi.fn();
    h.client.ipcRenderer.on("c", a).on("c", b);
    const source = FakeEventSource.instances[0];

    h.client.ipcRenderer.removeListener("c", a);
    source.emit({ channel: "c", args: [] });
    source.emit("not json");
    source.emit({ args: [1] });
    expect(a).not.toHaveBeenCalled();
    expect(b).toHaveBeenCalledTimes(1);

    h.client.ipcRenderer.removeAllListeners("c");
    source.emit({ channel: "c", args: [] });
    expect(b).toHaveBeenCalledTimes(1);
  });

  it("一个监听器抛错不影响同频道的其他监听器", () => {
    const h = setup();
    const bad = vi.fn(() => {
      throw new Error("boom");
    });
    const good = vi.fn();
    h.client.ipcRenderer.on("c", bad).on("c", good);
    FakeEventSource.instances[0].emit({ channel: "c", args: [] });
    expect(good).toHaveBeenCalled();
  });

  it("断线后指数退避重连：延迟 1s、2s、4s…，成功连上后复位", async () => {
    const h = setup();
    h.fetchMock.mockImplementation(async () => json({ authenticated: true }));
    h.client.ipcRenderer.on("c", vi.fn());

    const fail = async (index: number) => {
      FakeEventSource.instances[index].onerror?.({});
      expect(FakeEventSource.instances[index].closed).toBe(true);
    };

    await fail(0);
    expect(h.timers.map((t) => t.ms)).toEqual([1000]);
    h.timers[0].fn();
    await flush();
    expect(FakeEventSource.instances).toHaveLength(2);

    await fail(1);
    expect(h.timers.map((t) => t.ms)).toEqual([1000, 2000]);
    h.timers[1].fn();
    await flush();
    expect(FakeEventSource.instances).toHaveLength(3);

    // 连上后退避复位
    FakeEventSource.instances[2].onopen?.({});
    await fail(2);
    expect(h.timers.map((t) => t.ms)).toEqual([1000, 2000, 1000]);
  });

  it("重连前先探会话：被登出就停下并提示登录，登录后才恢复订阅", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(json({ error: "unauthorized" }, 401));
    const onUnauthorized = vi.fn();
    h.events.addEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);
    h.client.ipcRenderer.on("c", vi.fn());

    FakeEventSource.instances[0].onerror?.({});
    h.timers[0].fn();
    await flush();
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
    expect(FakeEventSource.instances).toHaveLength(1); // 没有盲目重连

    h.events.dispatchEvent(new CustomEvent(WEB_AUTHENTICATED_EVENT));
    expect(FakeEventSource.instances).toHaveLength(2);
  });

  it("服务暂不可达时继续退避，而不是当作未登录", async () => {
    const h = setup();
    h.fetchMock.mockRejectedValue(new TypeError("Failed to fetch"));
    const onUnauthorized = vi.fn();
    h.events.addEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);
    h.client.ipcRenderer.on("c", vi.fn());

    FakeEventSource.instances[0].onerror?.({});
    h.timers[0].fn();
    await flush();
    expect(onUnauthorized).not.toHaveBeenCalled();
    expect(h.timers.map((t) => t.ms)).toEqual([1000, 2000]);
  });
});

describe("文件选择对话框 → 浏览器 <input type=file> + /api/files/upload", () => {
  it("dialog:selectImportFiles：选文件、上传，返回服务端路径数组", async () => {
    const h = setup();
    const files = [new File(["a"], "a.md"), new File(["b"], "b.pdf")];
    h.pickFiles.mockResolvedValue(files);
    h.fetchMock.mockResolvedValue(json({ paths: ["/data/uploads/a.md", "/data/uploads/b.pdf"] }));

    const paths = await h.client.ipcRenderer.invoke("dialog:selectImportFiles");

    expect(h.pickFiles).toHaveBeenCalledWith({ accept: "", multiple: true });
    expect(paths).toEqual(["/data/uploads/a.md", "/data/uploads/b.pdf"]);
    const [url, init] = h.fetchMock.mock.calls[0];
    expect(url).toBe("/api/files/upload");
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("include");
    expect(init.body).toBeInstanceOf(FormData);
    expect((init.body as FormData).getAll("files")).toHaveLength(2);
    // 不手设 Content-Type，交给浏览器补 multipart boundary
    expect(init.headers).toBeUndefined();
    // 不走 /api/rpc
    expect(h.fetchMock).toHaveBeenCalledTimes(1);
  });

  it("dialog:selectImage：只收图片、单选", async () => {
    const h = setup();
    h.pickFiles.mockResolvedValue([new File(["x"], "bg.png")]);
    h.fetchMock.mockResolvedValue(json({ paths: ["/data/uploads/bg.png"] }));
    await expect(h.client.ipcRenderer.invoke("dialog:selectImage")).resolves.toEqual(["/data/uploads/bg.png"]);
    expect(h.pickFiles).toHaveBeenCalledWith(
      expect.objectContaining({ multiple: false, accept: expect.stringContaining("image/png") }),
    );
  });

  it("用户取消选择：返回空数组，不发上传请求", async () => {
    const h = setup();
    h.pickFiles.mockResolvedValue([]);
    await expect(h.client.ipcRenderer.invoke("dialog:selectImportFiles")).resolves.toEqual([]);
    expect(h.fetchMock).not.toHaveBeenCalled();
  });

  it("上传失败把服务端原因抛给调用方", async () => {
    const h = setup();
    h.pickFiles.mockResolvedValue([new File(["a"], "a.md")]);
    h.fetchMock.mockResolvedValue(json({ error: "文件过大" }, 413));
    await expect(h.client.ipcRenderer.invoke("dialog:selectImportFiles")).rejects.toMatchObject({
      message: "文件过大",
      status: 413,
    });
  });
});

describe("extractUploadedPaths", () => {
  it("兼容 {paths}、{files:[{path}]} 与裸数组，其余报错", () => {
    expect(extractUploadedPaths({ paths: ["/a"] })).toEqual(["/a"]);
    expect(extractUploadedPaths({ files: [{ path: "/a" }, { path: "/b" }] })).toEqual(["/a", "/b"]);
    expect(extractUploadedPaths(["/a"])).toEqual(["/a"]);
    expect(() => extractUploadedPaths({ ok: true })).toThrow("paths");
  });
});

describe("轻量登录 API", () => {
  it("authLogin 成功：POST /api/auth/login 并派发已登录事件", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(json({ ok: true }));
    const onAuthenticated = vi.fn();
    h.events.addEventListener(WEB_AUTHENTICATED_EVENT, onAuthenticated);

    await expect(h.client.auth.authLogin("s3cret")).resolves.toEqual({ ok: true });

    const [url, init] = h.fetchMock.mock.calls[0];
    expect(url).toBe("/api/auth/login");
    expect(init).toMatchObject({ method: "POST", credentials: "include" });
    expect(JSON.parse(init.body)).toEqual({ password: "s3cret" });
    expect(onAuthenticated).toHaveBeenCalledTimes(1);
  });

  it("authLogin 失败：401 提示口令不正确，429 提示限流，服务端有原因时用原因；失败不当作会话过期", async () => {
    const h = setup();
    const onUnauthorized = vi.fn();
    h.events.addEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);

    h.fetchMock.mockResolvedValueOnce(new Response("", { status: 401 }));
    await expect(h.client.auth.authLogin("x")).resolves.toEqual({ ok: false, error: "口令不正确" });
    h.fetchMock.mockResolvedValueOnce(new Response("", { status: 429 }));
    await expect(h.client.auth.authLogin("x")).resolves.toMatchObject({ ok: false, error: expect.stringContaining("频繁") });
    h.fetchMock.mockResolvedValueOnce(json({ error: "账号已锁定 10 分钟" }, 403));
    await expect(h.client.auth.authLogin("x")).resolves.toEqual({ ok: false, error: "账号已锁定 10 分钟" });
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("authLogin 网络故障返回可读原因而不是抛出", async () => {
    const h = setup();
    h.fetchMock.mockRejectedValue(new TypeError("Failed to fetch"));
    await expect(h.client.auth.authLogin("x")).resolves.toMatchObject({
      ok: false,
      error: expect.stringContaining("Failed to fetch"),
    });
  });

  it("authMe：200 取 authenticated，401 为未登录，网络故障抛错（调用方应提示重试）", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValueOnce(json({ authenticated: true }));
    await expect(h.client.auth.authMe()).resolves.toEqual({ authenticated: true });
    expect(h.fetchMock.mock.calls[0][0]).toBe("/api/auth/me");

    h.fetchMock.mockResolvedValueOnce(json({}, 401));
    await expect(h.client.auth.authMe()).resolves.toEqual({ authenticated: false });

    h.fetchMock.mockResolvedValueOnce(json({ user: "admin" }));
    await expect(h.client.auth.authMe()).resolves.toEqual({ authenticated: true });

    h.fetchMock.mockRejectedValueOnce(new TypeError("Failed to fetch"));
    await expect(h.client.auth.authMe()).rejects.toThrow("Failed to fetch");
  });

  it("authLogout：POST /api/auth/logout 后派发未登录事件", async () => {
    const h = setup();
    h.fetchMock.mockResolvedValue(new Response("", { status: 200 }));
    const onUnauthorized = vi.fn();
    h.events.addEventListener(WEB_UNAUTHORIZED_EVENT, onUnauthorized);

    await expect(h.client.auth.authLogout()).resolves.toEqual({ ok: true });
    expect(h.fetchMock.mock.calls[0][0]).toBe("/api/auth/logout");
    expect(onUnauthorized).toHaveBeenCalledTimes(1);

    h.fetchMock.mockResolvedValue(json({ error: "存储不可用" }, 500));
    await expect(h.client.auth.authLogout()).resolves.toEqual({ ok: false, error: "存储不可用" });
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
  });
});
