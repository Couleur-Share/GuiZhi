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
  // 服务端无内置浏览器、无法直抓：必须由手机端在应用内抓取后回传（抖音 / 小红书）
  mustClientCapture: boolean = false;
  // 需要桌面 UA 才能拿到完整页面（首跳短链就要带上）
  desktopUa: boolean = false;
}

// 必须端侧抓取的发送目标：直发时自动切入应用内抓取，附言随之带入。
export class HighRiskCaptureTarget {
  url: string = '';
  platform: string = '';
  label: string = '';
  userNote: string = '';
}

export interface ClientPayloadRequest {
  url: string;
  // 跳转前的初始分享入口（短链）；与 url 无关的非 http 值会被置空
  originUrl: string;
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
  mustClientCapture: boolean;
  desktopUa: boolean;
}

const HIGH_RISK_RULES: HighRiskRule[] = [
  { suffix: 'xiaohongshu.com', platform: 'xiaohongshu', label: '小红书', mustClientCapture: true, desktopUa: true },
  { suffix: 'xhslink.com', platform: 'xiaohongshu', label: '小红书', mustClientCapture: true, desktopUa: true },
  { suffix: 'xhslink.cn', platform: 'xiaohongshu', label: '小红书', mustClientCapture: true, desktopUa: true },
  { suffix: 'douyin.com', platform: 'douyin', label: '抖音', mustClientCapture: true, desktopUa: true },
  { suffix: 'iesdouyin.com', platform: 'douyin', label: '抖音', mustClientCapture: true, desktopUa: true },
  { suffix: 'mp.weixin.qq.com', platform: 'wechat', label: '微信公众号', mustClientCapture: false, desktopUa: false },
  { suffix: 'bilibili.com', platform: 'bilibili', label: 'B 站', mustClientCapture: false, desktopUa: false },
  { suffix: 'b23.tv', platform: 'bilibili', label: 'B 站', mustClientCapture: false, desktopUa: false },
  { suffix: 'v2ex.com', platform: 'v2ex', label: 'V2EX', mustClientCapture: false, desktopUa: false },
  { suffix: 'linux.do', platform: 'linuxdo', label: 'LINUX DO', mustClientCapture: false, desktopUa: false },
  { suffix: 'zhihu.com', platform: 'zhihu', label: '知乎', mustClientCapture: false, desktopUa: false }
];

// 分享短链跳板：页面还停在这些主机上说明重定向没走完，不能提取。
const SHARE_REDIRECT_HOSTS: string[] = ['v.douyin.com', 'xhslink.com', 'xhslink.cn'];

export function isShareRedirectHost(rawUrl: string): boolean {
  return SHARE_REDIRECT_HOSTS.includes(extractHost(rawUrl));
}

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
      route.mustClientCapture = rule.mustClientCapture;
      route.desktopUa = rule.desktopUa;
      return route;
    }
  }
  return route;
}

// 单链接输入且命中「必须端侧抓取」平台（抖音 / 小红书）时返回目标；多链接、纯文字或其他平台返回 null。
export function findMustClientCaptureTarget(raw: string, mode: string = 'auto'): HighRiskCaptureTarget | null {
  const split = splitMixedInput(raw, mode);
  if (split.urls.length !== 1) return null;
  const url = split.urls[0];
  const route = detectHighRiskRoute(url);
  if (!route.mustClientCapture) return null;
  const target = new HighRiskCaptureTarget();
  target.url = url;
  target.platform = route.platform;
  target.label = route.label;
  target.userNote = split.userNote;
  return target;
}

export function hasMustClientCaptureUrl(raw: string, mode: string = 'auto'): boolean {
  return findMustClientCaptureTarget(raw, mode) !== null;
}

// 平台自动生成的分享口令模板（抖音「复制打开抖音」、快手/淘宝「复制此链接」、小红书「😆 口令 😆」、B 站「【标题-哔哩哔哩】」）：
// 与 packages/shared/utils/capture-input.ts 同口径，是软件替用户写的，不是用户的批注。
const SHARE_BOILERPLATE_PATTERNS: RegExp[] = [
  /复制(打开|此链接|此消息|本条信息|这段内容|整段)/,
  /打开\s*【?(抖音|小红书|Dou音|快手|微博|哔哩哔哩|B站|bilibili)】?\s*(App\s*查看|搜索\s*[，,]?\s*直接观看|[，,]\s*看看\s*【)/i,
  /😆\s*[A-Za-z0-9]{6,}\s*😆/u,
  /【[^】]*[-|｜丨—]\s*(哔哩哔哩|小红书|bilibili)[^】]*】/i
];
// 口令尾段：可带前导口令编号（如 2.05），其后整段都是模板，截断时保留此前用户自己写的前缀。
const SHARE_BOILERPLATE_TAIL: RegExp = /(?:\d+\.\d+\s+)?复制(?:打开|此链接|此消息|本条信息|这段内容|整段)/;
const SHARE_CJK: RegExp = /[\u4e00-\u9fff]/;
const SHARE_RESIDUE_TOKEN: RegExp = /^[A-Za-z0-9:@./_-]+$/;

function matchesShareBoilerplate(line: string): boolean {
  for (let i = 0; i < SHARE_BOILERPLATE_PATTERNS.length; i++) {
    if (SHARE_BOILERPLATE_PATTERNS[i].test(line)) return true;
  }
  return false;
}

// 口令行后遗留的短碎片（如 `08/21 q@e.Ox`、`:3pm`）：无中文、很短、全是口令字符且带 @ : / 或数字；单独的英文词（TODO）不算。
function isShareResidue(line: string): boolean {
  if (!line || line.length > 40 || SHARE_CJK.test(line)) return false;
  if (!/[@:\/0-9]/.test(line)) return false;
  const tokens = line.split(' ');
  for (let i = 0; i < tokens.length; i++) {
    if (tokens[i] && !SHARE_RESIDUE_TOKEN.test(tokens[i])) return false;
  }
  return true;
}

// 逐行剥离平台分享口令模板，只保留用户自己写的文字；与 apps/desktop-go/server_capture.go 同名函数口径一致。
// 整行是口令则剔除；用户前缀后接口令则截去口令尾段；口令行之后紧跟的短码残片一并剔除。未命中模板的行原样保留（含链接）。
export function stripShareBoilerplateNote(rawNote: string): string {
  const lines = (rawNote || '').split(/\r?\n/);
  const kept: string[] = [];
  let afterTemplate = false;
  for (let i = 0; i < lines.length; i++) {
    let line = lines[i].replace(/[ \t\u3000]+/g, ' ').trim();
    if (!line) {
      kept.push('');
      afterTemplate = false;
      continue;
    }
    let hit = false;
    const tail = SHARE_BOILERPLATE_TAIL.exec(line);
    if (tail) {
      line = line.slice(0, line.indexOf(tail[0])).trim();
      hit = true;
    } else if (matchesShareBoilerplate(line)) {
      line = '';
      hit = true;
    }
    if (hit) {
      // 截断后的前缀仍含其他口令特征，或只剩口令残片，则不是用户的话
      if (line && (matchesShareBoilerplate(line) || isShareResidue(line))) line = '';
      afterTemplate = true;
    } else if (afterTemplate && isShareResidue(line)) {
      line = '';
    } else {
      afterTemplate = false;
    }
    if (line) kept.push(line);
  }
  return kept.join('\n').replace(/\n{3,}/g, '\n\n').trim();
}

// 拆分「文字 + 链接」混合输入：mode='text' 按纯笔记保存；其余模式抽取去重链接，并将链接外文字（剔除平台分享口令后）保留为 userNote。
export function splitMixedInput(raw: string, mode: string = 'auto'): MixedInputSplit {
  const result = new MixedInputSplit();
  const text = (raw || '').trim();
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
  // 保留换行逐行判定口令模板；只合并行内连续空白
  result.userNote = stripShareBoilerplateNote(remainder);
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
  const origin = (fallbackUrl || '').trim();
  return {
    url: finalUrl,
    originUrl: /^https?:\/\//i.test(origin) ? origin : '',
    platform: route.platform,
    html: html,
    ssrJson: ssrJson,
    title: (extract.title || '').trim().slice(0, MAX_CLIENT_TITLE_CHARS),
    userNote: stripShareBoilerplateNote(userNote || '').slice(0, MAX_CLIENT_NOTE_CHARS),
    collectionId: (collectionId || '').trim(),
    tagNames: cleanTags
  };
}
