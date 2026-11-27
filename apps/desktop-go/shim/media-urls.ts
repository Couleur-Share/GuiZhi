// 把页面里的 local-image:// / local-video:// 改写成当前运行环境能加载的地址。
// 渲染进程代码不改（Electron 版直接用 local-image://），所以在 preload 里统一拦截：
//   1) 元素的 src / poster 属性与 IDL 属性；2) setAttribute；3) innerHTML 等方式带入的节点（MutationObserver）。
// 两种改写目标（由 installMediaUrlRewrite 的 mode 决定，默认 desktop，桌面行为保持不变）：
//   - desktop：WebView2 不认自定义协议，MyGo 的 Protocol.Handle 在 Windows 上实际服务于 http://<scheme>.localhost/<名称>；
//   - web：内置 Web 端（guizhi-server 静态托管）走同源 /api/media/images/<名称> 与 /api/media/videos/<名称>。
// 本文件无依赖，改写规则由 rewriteMediaUrl 单独导出，便于单元测试。
// Rewrites local media URLs to the form the current runtime can load, so the renderer stays unchanged.

const SCHEMES = ["local-image", "local-video"] as const;

export type MediaUrlMode = "desktop" | "web";

/** Web 模式下各媒体协议对应的同源路径前缀（与 guizhi-server 的 /api/media/{kind}/{name} 一致） */
const WEB_MEDIA_PATH: Record<(typeof SCHEMES)[number], string> = {
  "local-image": "/api/media/images/",
  "local-video": "/api/media/videos/",
};

let currentMode: MediaUrlMode = "desktop";

/** 当前改写模式；默认 desktop。 */
export function getMediaUrlMode(): MediaUrlMode {
  return currentMode;
}

export function setMediaUrlMode(mode: MediaUrlMode): void {
  currentMode = mode;
}

/**
 * 名称按「解码再编码」规整，兼容已编码与未编码两种写法。
 * dropDotSegments：Web 模式下丢掉空段与 . / .. 段——同源 URL 会被浏览器规范化，带 .. 的名称能越出 /api/media/ 目录（服务端也会校验，这里先挡一层）。
 */
function encodeMediaName(rest: string, dropDotSegments: boolean): string {
  let name = rest;
  try {
    name = decodeURIComponent(rest);
  } catch {
    /* 非法百分号序列：按原文编码 */
  }
  const segments = name.split(/[\\/]+/);
  return (dropDotSegments ? segments.filter((s) => s !== "" && s !== "." && s !== "..") : segments)
    .map(encodeURIComponent)
    .join("/");
}

/** 不是本地媒体地址时原样返回。mode 缺省取当前模式。 */
export function rewriteMediaUrl(value: string, mode: MediaUrlMode = currentMode): string {
  for (const scheme of SCHEMES) {
    const prefix = scheme + "://";
    if (!value.startsWith(prefix)) continue;
    const name = encodeMediaName(value.slice(prefix.length), mode === "web");
    return mode === "web"
      ? WEB_MEDIA_PATH[scheme] + name
      : `http://${scheme}.localhost/` + name;
  }
  return value;
}

const MEDIA_URL_IN_TEXT = /local-(?:image|video):\/\/[^\s"'<>)]+/g;
// CSP 源表达式里的 `local-image:`（后面不跟 //）
const CSP_SOURCE = /\blocal-(image|video):(?!\/\/)/g;

/**
 * Web 模式下 CSP 源表达式的替换值。
 * 快照 srcdoc 的 iframe 是 sandbox="allow-scripts"（不透明来源），'self' 在其中匹配不上，
 * 所以优先写页面的同源地址（https://host），取不到 location 才退回 'self'。
 */
function webCspSource(): string {
  const origin = typeof location !== "undefined" && location.origin && location.origin !== "null" ? location.origin : "";
  return origin || "'self'";
}

/**
 * 网页快照与旧版主题阅读用沙箱 srcdoc iframe 承载文档，文档里的图片地址与 CSP（img-src local-image:）
 * 都写自定义协议；iframe 内部不在主文档的改写范围内，所以在设置 srcdoc 时对整份 HTML 做同样的改写。
 * Sandboxed srcdoc documents (web snapshots, legacy reading pages) carry their own local-* URLs and CSP.
 */
export function rewriteMediaDocument(html: string, mode: MediaUrlMode = currentMode): string {
  if (!html.includes("local-image") && !html.includes("local-video")) return html;
  return html
    .replace(MEDIA_URL_IN_TEXT, (m) => rewriteMediaUrl(m, mode))
    .replace(CSP_SOURCE, (_m, kind: string) => (mode === "web" ? webCspSource() : `http://local-${kind}.localhost`));
}

const ATTRS = ["src", "poster"];
const SELECTOR = ATTRS.map((a) => `[${a}^="local-"]`).join(",");

function fixElement(el: Element) {
  for (const attr of ATTRS) {
    const v = el.getAttribute(attr);
    if (v && v.startsWith("local-")) {
      const next = rewriteMediaUrl(v);
      if (next !== v) nativeSetAttribute.call(el, attr, next);
    }
  }
}

// 安装时才取原生方法：模块顶层不碰 DOM，rewriteMediaUrl 可以在 Node 里单测
let nativeSetAttribute: Element["setAttribute"];

function patchSetAttribute() {
  nativeSetAttribute = Element.prototype.setAttribute;
  Element.prototype.setAttribute = function (name: string, value: string) {
    const key = String(name).toLowerCase();
    if (ATTRS.includes(key) && typeof value === "string") value = rewriteMediaUrl(value);
    else if (key === "srcdoc" && typeof value === "string") value = rewriteMediaDocument(value);
    return nativeSetAttribute.call(this, name, value);
  };
}

function patchProperty(proto: object, prop: string, rewrite: (v: string) => string = rewriteMediaUrl) {
  const desc = Object.getOwnPropertyDescriptor(proto, prop);
  if (!desc || !desc.set || !desc.get) return;
  Object.defineProperty(proto, prop, {
    ...desc,
    set(v: string) {
      desc.set!.call(this, typeof v === "string" ? rewrite(v) : v);
    },
  });
}

function scan(root: ParentNode) {
  if (root instanceof Element) fixElement(root);
  root.querySelectorAll?.(SELECTOR).forEach(fixElement);
}

export interface InstallMediaUrlRewriteOptions {
  /** 改写目标，默认 desktop（WebView2 的 http://<scheme>.localhost/）；Web 端传 web */
  mode?: MediaUrlMode;
}

export function installMediaUrlRewrite(options: InstallMediaUrlRewriteOptions = {}) {
  if (options.mode) setMediaUrlMode(options.mode);
  patchSetAttribute();
  patchProperty(HTMLImageElement.prototype, "src");
  patchProperty(HTMLMediaElement.prototype, "src");
  patchProperty(HTMLSourceElement.prototype, "src");
  patchProperty(HTMLVideoElement.prototype, "poster");
  patchProperty(HTMLIFrameElement.prototype, "srcdoc", rewriteMediaDocument);
  const observe = () => {
    scan(document);
    new MutationObserver((records) => {
      for (const r of records) {
        if (r.type === "attributes" && r.target instanceof Element) fixElement(r.target);
        for (const n of Array.from(r.addedNodes)) if (n instanceof Element) scan(n);
      }
    }).observe(document, { subtree: true, childList: true, attributes: true, attributeFilter: ATTRS });
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", observe, { once: true });
  else observe();
}
