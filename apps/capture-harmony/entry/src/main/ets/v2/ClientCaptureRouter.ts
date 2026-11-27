// 归知 2.0 混合采集路由与端侧住宅网/登录态载荷抽取契约（M2-4）：与 server_capture.go 对齐。

export class MixedInputSplit {
  urls: string[] = [];
  userNote: string = '';
  textOnly: string = '';
}

export class HighRiskRoute {
  highRisk: boolean = false;
  platform: string = '';
  label: string = '';
}

export interface ClientPayloadRequest {
  url: string;
  platform: string;
  html: string;
  ssrJson: string;
  title: string;
  userNote: string;
  collectionId: string;
  tagNames: string[];
}

export interface RawArkWebExtract {
  url: string;
  title: string;
  html: string;
  ssrJson: string;
}

export const MAX_CLIENT_HTML_CHARS = 4 * 1024 * 1024;
export const MAX_CLIENT_SSR_CHARS = 2 * 1024 * 1024;
export const MAX_CLIENT_TITLE_CHARS = 500;
export const MAX_CLIENT_NOTE_CHARS = 20000;

interface HighRiskRule {
  suffix: string;
  platform: string;
  label: string;
}

const HIGH_RISK_RULES: HighRiskRule[] = [
  { suffix: 'xiaohongshu.com', platform: 'xiaohongshu', label: '小红书' },
  { suffix: 'xhslink.com', platform: 'xiaohongshu', label: '小红书' },
  { suffix: 'douyin.com', platform: 'douyin', label: '抖音' },
  { suffix: 'iesdouyin.com', platform: 'douyin', label: '抖音' },
  { suffix: 'mp.weixin.qq.com', platform: 'wechat', label: '微信公众号' },
  { suffix: 'bilibili.com', platform: 'bilibili', label: 'B 站' },
  { suffix: 'b23.tv', platform: 'bilibili', label: 'B 站' },
  { suffix: 'v2ex.com', platform: 'v2ex', label: 'V2EX' },
  { suffix: 'linux.do', platform: 'linuxdo', label: 'LINUX DO' },
  { suffix: 'zhihu.com', platform: 'zhihu', label: '知乎' }
];

function extractHost(rawUrl: string): string {
  const match = /^https?:\/\/([^/?#]+)/i.exec(rawUrl.trim());
  if (!match) return '';
  let host = match[1].toLowerCase();
  const at = host.lastIndexOf('@');
  if (at >= 0) host = host.slice(at + 1);
  const colon = host.lastIndexOf(':');
  if (colon >= 0) host = host.slice(0, colon);
  return host;
}

export function detectHighRiskRoute(rawUrl: string): HighRiskRoute {
  const host = extractHost(rawUrl);
  const route = new HighRiskRoute();
  if (!host) return route;
  for (let i = 0; i < HIGH_RISK_RULES.length; i++) {
    const rule = HIGH_RISK_RULES[i];
    if (host === rule.suffix || host.endsWith('.' + rule.suffix)) {
      route.highRisk = true;
      route.platform = rule.platform;
      route.label = rule.label;
      return route;
    }
  }
  return route;
}

// 拆分「文字 + 链接」混合输入：mode='text' 按纯笔记保存；其余模式抽取去重链接，并将链接外文字保留为 userNote。
export function splitMixedInput(raw: string, mode: string = 'auto'): MixedInputSplit {
  const result = new MixedInputSplit();
  const text = raw.trim();
  if (!text) return result;
  if (mode === 'text') {
    result.textOnly = text;
    return result;
  }
  const urlRe = /https?:\/\/[^\s<>"'`\u3000-\u303F\uFF00-\uFFEF]+/gi;
  const seen = new Set<string>();
  const matches = text.match(urlRe) || [];
  for (let i = 0; i < matches.length; i++) {
    const clean = matches[i].replace(/[.,;:!?)\]}]+$/, '');
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      result.urls.push(clean);
    }
  }
  if (result.urls.length === 0) {
    result.textOnly = text;
    return result;
  }
  let remainder = text;
  for (let i = 0; i < result.urls.length; i++) {
    remainder = remainder.split(result.urls[i]).join(' ');
  }
  result.userNote = remainder.replace(/\s+/g, ' ').trim();
  return result;
}

// 注入应用内 ArkWeb 执行的只读载荷抽取脚本：读取 DOM HTML、标题与主流平台 SSR 数据，返回 JSON 字符串。
export const CLIENT_EXTRACT_SCRIPT: string = `(function(){
  try {
    var ssr = '';
    var candidates = [
      window.__INITIAL_STATE__,
      window._ROUTER_DATA,
      window.__NEXT_DATA__,
      window.__INITIAL_SSR_STATE__
    ];
    for (var i = 0; i < candidates.length; i++) {
      if (candidates[i] && typeof candidates[i] === 'object') {
        try {
          var serialized = JSON.stringify(candidates[i]);
          if (serialized && serialized.length > 2) { ssr = serialized; break; }
        } catch (e) {}
      }
    }
    var html = document.documentElement ? document.documentElement.outerHTML : '';
    return JSON.stringify({
      url: String(location.href || ''),
      title: String(document.title || ''),
      html: html,
      ssrJson: ssr
    });
  } catch (err) {
    return JSON.stringify({ error: String(err && err.message ? err.message : err) });
  }
})();`;

export function parseArkWebExtractResult(jsReturnValue: string): RawArkWebExtract {
  let raw = jsReturnValue.trim();
  // ArkWeb runJavaScript 对字符串返回值会额外 JSON 编码一层引号
  if (raw.startsWith('"') && raw.endsWith('"')) {
    try {
      const unwrapped = JSON.parse(raw) as string;
      if (typeof unwrapped === 'string') raw = unwrapped;
    } catch {
      // 保留原始文本继续解析
    }
  }
  let obj: Record<string, string>;
  try {
    obj = JSON.parse(raw) as Record<string, string>;
  } catch {
    throw new Error('未能解析页面提取结果，请等待页面加载完成后重试');
  }
  if (typeof obj['error'] === 'string' && obj['error']) {
    throw new Error(`页面提取失败：${obj['error']}`);
  }
  return {
    url: typeof obj['url'] === 'string' ? obj['url'] : '',
    title: typeof obj['title'] === 'string' ? obj['title'] : '',
    html: typeof obj['html'] === 'string' ? obj['html'] : '',
    ssrJson: typeof obj['ssrJson'] === 'string' ? obj['ssrJson'] : ''
  };
}

export function buildClientPayloadRequest(
  fallbackUrl: string,
  extract: RawArkWebExtract,
  userNote: string = '',
  collectionId: string = '',
  tagNames: string[] = []
): ClientPayloadRequest {
  const finalUrl = (extract.url || fallbackUrl || '').trim();
  if (!/^https?:\/\//i.test(finalUrl)) {
    throw new Error('提取的页面地址无效，请确认已打开目标网页');
  }
  const html = (extract.html || '').slice(0, MAX_CLIENT_HTML_CHARS);
  let ssrJson = (extract.ssrJson || '').trim();
  if (ssrJson.length > MAX_CLIENT_SSR_CHARS) {
    ssrJson = '';
  } else if (ssrJson) {
    try {
      JSON.parse(ssrJson);
    } catch {
      ssrJson = '';
    }
  }
  if (!html.trim() && !ssrJson) {
    throw new Error('页面正文与数据均为空，请确认页面已加载完成');
  }
  const route = detectHighRiskRoute(finalUrl);
  const cleanTags: string[] = [];
  for (let i = 0; i < tagNames.length && cleanTags.length < 20; i++) {
    const t = tagNames[i].trim().slice(0, 64);
    if (t && !cleanTags.includes(t)) cleanTags.push(t);
  }
  return {
    url: finalUrl,
    platform: route.platform,
    html: html,
    ssrJson: ssrJson,
    title: (extract.title || '').trim().slice(0, MAX_CLIENT_TITLE_CHARS),
    userNote: (userNote || '').trim().slice(0, MAX_CLIENT_NOTE_CHARS),
    collectionId: (collectionId || '').trim(),
    tagNames: cleanTags
  };
}
