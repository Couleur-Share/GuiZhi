// 归知 2.0 端侧抓取的页面内脚本集合（抖音 / 小红书端云协同采集）。
// 本文件零 @kit.* 依赖、零内部 import：同一份源码供 Node 单测与 Hvigor ArkTS 编译共用。
// 这里的脚本只是字符串，在 ArkWeb 的网页主世界里执行，不在 ArkTS 运行时 eval。
//
// 设计与合规：
// - 只被动记录页面自己发出的详情响应，并只读检测验证码 / 登录提示；遇到验证码只返回 captcha 状态，
//   由用户在页面内手动完成，绝不做任何自动点击、破解或绕过。
// - 抖音详情请求沿用页面自带的 secsdk 补签名；不伪造 msToken、不复制他人指纹。
// - 抓到的响应一律保留原始 JSON 文本回传：19 位 aweme_id 经 JSON.parse 会丢精度，服务端自行解析。
//
// 参考实现：Hannah2227/douyin-favorite-MyLike（MIT License, Copyright (c) 2026 MyLike）
//   apps/desktop/src/main/douyin/{page-state,page-request,response-policy}.ts
//   的页面状态检测、详情请求参数与响应语义；此处以 ES5 风格重写为可注入脚本。
// Mechanisms adapted from MyLike (MIT): visible-captcha inspection, detail request params, response policy.

export type ExtractStatus = 'ready' | 'pending' | 'captcha' | 'unavailable' | 'error';

// 桌面 Chrome UA：保证 v.douyin.com 直接 302 到 www.douyin.com/video/<id>，xhslink 拿到完整 SSR 页而不是移动空壳。
export const CLIENT_DESKTOP_USER_AGENT: string =
  'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36';

// 供 Web.runJavaScriptOnDocumentStart 注入：包装 fetch / XHR，被动记录命中的详情 JSON 响应原文。
// 单条 ≤ 2MB，环形缓冲最多 12 条；只记录合法 JSON，原文不经 parse 回写，保住 19 位 ID 精度。
export const CLIENT_CAPTURE_NET_HOOK: string = `(function () {
  try {
    if (window.__guizhiNetHookInstalled) return;
    window.__guizhiNetHookInstalled = true;
    var MAX_ENTRY = 2097152;
    var MAX_ENTRIES = 12;
    var pool = [];
    window.__guizhiCapturedJson = pool;
    function interesting(url, text) {
      var u = String(url || '');
      if (u.indexOf('/aweme/v1/web/aweme/detail') >= 0) return true;
      if (u.indexOf('/web/api/v2/aweme/iteminfo') >= 0) return true;
      if (u.indexOf('/api/sns/web/v1/feed') >= 0) return true;
      return text.indexOf('"aweme_detail"') >= 0 || text.indexOf('"noteDetailMap"') >= 0;
    }
    function record(url, text) {
      try {
        if (typeof text !== 'string' || text.length < 2 || text.length > MAX_ENTRY) return;
        var head = text.charAt(0);
        if (head !== '{' && head !== '[') return;
        if (!interesting(url, text)) return;
        JSON.parse(text);
        pool.push(text);
        while (pool.length > MAX_ENTRIES) pool.shift();
      } catch (e) {}
    }
    var rawFetch = window.fetch;
    if (typeof rawFetch === 'function') {
      window.fetch = function () {
        var args = arguments;
        var url = '';
        try {
          var first = args[0];
          url = typeof first === 'string' ? first : (first && first.url) || '';
        } catch (e) {}
        var promise = rawFetch.apply(this, args);
        try {
          promise.then(function (resp) {
            try {
              resp.clone().text().then(function (text) { record(url, text); }, function () {});
            } catch (e) {}
          }, function () {});
        } catch (e) {}
        return promise;
      };
    }
    var proto = window.XMLHttpRequest && window.XMLHttpRequest.prototype;
    if (proto) {
      var rawOpen = proto.open;
      var rawSend = proto.send;
      proto.open = function (method, url) {
        try { this.__guizhiUrl = String(url || ''); } catch (e) {}
        return rawOpen.apply(this, arguments);
      };
      proto.send = function () {
        var xhr = this;
        try {
          xhr.addEventListener('load', function () {
            try {
              if (xhr.responseType === '' || xhr.responseType === 'text') record(xhr.__guizhiUrl, xhr.responseText);
            } catch (e) {}
          });
        } catch (e) {}
        return rawSend.apply(this, arguments);
      };
    }
  } catch (err) {}
})();`;

// 两段脚本共用的页面内工具：可见验证码检测、平台详情识别、结果封装。
// 注意：本串里不要出现反斜杠与反引号（模板字符串转义会改变正则语义），正则一律用字符类写法。
const PAGE_HELPERS: string = `
  function str(v) { return v === null || v === undefined ? '' : String(v); }
  function isObj(v) { return v !== null && typeof v === 'object'; }
  function visible(el) {
    try {
      var rect = el.getBoundingClientRect();
      if (!(rect.width >= 30 && rect.height >= 15 && rect.bottom > 0 && rect.right > 0 &&
        rect.top < window.innerHeight && rect.left < window.innerWidth)) return false;
      if (el.closest && el.closest('[hidden], [inert], [aria-hidden="true"]')) return false;
      var style = window.getComputedStyle(el);
      return style.display !== 'none' && style.visibility !== 'hidden' && Number(style.opacity) !== 0;
    } catch (e) { return false; }
  }
  var CHALLENGE_TEXT = /拖动滑块|滑动.{0,12}(验证|拼图)|完成安全验证|请完成验证|安全验证|旋转.{0,12}(图片|验证)|slider captcha|security verification/i;
  function challengeWidget(el) {
    if (!visible(el) || el.matches('input, button, label, select, textarea')) return false;
    if (el.matches('iframe[src*="/captcha"], iframe[src*="/verify"]')) return true;
    if (/secsdk[-_]captcha|captcha[-_]verify|verify[-_]captcha/i.test(str(el.id) + ' ' + str(el.className))) return true;
    if (CHALLENGE_TEXT.test(str(el.textContent))) return true;
    return !!el.querySelector('[class*="captcha-slider"], [class*="captcha_slider"], [role="slider"]');
  }
  function captchaVisible() {
    try {
      if (!document.body) return false;
      var widgets = document.querySelectorAll('[id*="captcha" i], [class*="captcha" i], iframe[src*="/captcha"], iframe[src*="/verify"], [data-testid*="captcha"]');
      for (var i = 0; i < widgets.length; i++) { if (challengeWidget(widgets[i])) return true; }
      var dialogs = document.querySelectorAll('[role="dialog"], [id*="verify"], [class*="verify"]');
      for (var j = 0; j < dialogs.length; j++) {
        if (visible(dialogs[j]) && CHALLENGE_TEXT.test(str(dialogs[j].textContent))) return true;
      }
    } catch (e) {}
    return false;
  }
  function hostOf(url) {
    var m = /^https?:[/][/]([^/?#]+)/i.exec(str(url));
    return m ? m[1].toLowerCase().replace(/:[0-9]+$/, '') : '';
  }
  function isDouyinHost(host) { return /(^|[.])(douyin|iesdouyin)[.]com$/.test(host); }
  function awemeIdOf(url) {
    var u = str(url);
    var m = /[/](video|note|slides)[/]([0-9]{6,30})/.exec(u);
    if (m) return m[2];
    m = /[?&]modal_id=([0-9]{6,30})/.exec(u);
    return m ? m[1] : '';
  }
  function routerAwemeId() {
    try {
      var rd = window._ROUTER_DATA;
      if (!isObj(rd)) return '';
      var cands = [rd.itemId, rd.lastPath];
      var ld = rd.loaderData;
      if (isObj(ld)) {
        for (var k in ld) {
          cands.push(k);
          var page = ld[k];
          if (isObj(page)) { cands.push(page.itemId, page.lastPath); }
        }
      }
      for (var i = 0; i < cands.length; i++) {
        var m = /[0-9]{6,30}/.exec(str(cands[i]));
        if (m) return m[0];
      }
    } catch (e) {}
    return '';
  }
  function findKey(v, key, depth) {
    if (depth > 8 || !isObj(v)) return null;
    if (Array.isArray(v)) {
      for (var i = 0; i < v.length; i++) { var hit = findKey(v[i], key, depth + 1); if (hit) return hit; }
      return null;
    }
    if (isObj(v[key]) && Object.keys(v[key]).length > 0) return v[key];
    for (var k in v) { var sub = findKey(v[k], key, depth + 1); if (sub) return sub; }
    return null;
  }
  function douyinDetailOf(data) {
    var d = findKey(data, 'aweme_detail', 0);
    if (d && str(d.aweme_id) && (d.video || d.images)) return d;
    var list = findKey(data, 'item_list', 0);
    if (Array.isArray(list) && list.length > 0 && isObj(list[0]) && str(list[0].aweme_id) && (list[0].video || list[0].images)) {
      return list[0];
    }
    return null;
  }
  function xhsDetailOf(data) {
    var map = findKey(data, 'noteDetailMap', 0);
    if (!map) return null;
    for (var k in map) { if (isObj(map[k]) && isObj(map[k].note)) return map; }
    return null;
  }
  function capturedHit() {
    var pool = window.__guizhiCapturedJson;
    if (!pool || !pool.length) return '';
    var good = [];
    for (var i = 0; i < pool.length; i++) {
      try {
        var data = JSON.parse(pool[i]);
        if (douyinDetailOf(data) || xhsDetailOf(data)) good.push(pool[i]);
      } catch (e) {}
    }
    return good.length ? '[' + good.join(',') + ']' : '';
  }
  function emit(status, probeId, reason, ssrJson, fallbackUrl) {
    var html = '';
    if (status === 'ready' && !ssrJson) {
      try { html = document.documentElement ? document.documentElement.outerHTML : ''; } catch (e) {}
    }
    return JSON.stringify({
      status: status, probeId: probeId || '', url: str(location.href) || str(fallbackUrl),
      title: str(document.title), html: html, ssrJson: ssrJson || '', reason: reason || ''
    });
  }
`;

// 第一段：同步检测页面状态与已有数据；抖音缺数据时在页面主世界发起详情请求并立即返回 pending。
export function buildExtractKickoffScript(fallbackUrl: string): string {
  return `(function () {
  var fallbackUrl = ${JSON.stringify(fallbackUrl)};
  ${PAGE_HELPERS}
  try {
    var href = str(location.href);
    var host = hostOf(href);
    var captured = capturedHit();
    if (captured) return emit('ready', '', '', captured, fallbackUrl);

    var xhsMap = null;
    try {
      var st = window.__INITIAL_STATE__;
      var map = isObj(st) && isObj(st.note) ? st.note.noteDetailMap : null;
      if (isObj(map) && xhsDetailOf({ noteDetailMap: map })) xhsMap = { note: { noteDetailMap: map, firstNoteId: st.note.firstNoteId } };
    } catch (e) {}
    if (xhsMap) {
      try { return emit('ready', '', '', JSON.stringify(xhsMap), fallbackUrl); } catch (e) {}
      return emit('ready', '', '', '', fallbackUrl);
    }

    var routerData = null;
    try {
      var rd = window._ROUTER_DATA;
      var ld = isObj(rd) ? rd.loaderData : null;
      if (isObj(ld)) {
        for (var key in ld) {
          var info = isObj(ld[key]) ? ld[key].videoInfoRes : null;
          if (!isObj(info)) continue;
          if (Array.isArray(info.item_list) && info.item_list.length > 0) { routerData = rd; break; }
          var filtered = Array.isArray(info.filter_list) && info.filter_list.length > 0 ? info.filter_list[0] : null;
          var why = filtered ? str(filtered.detail_msg) || str(filtered.notice) : '';
          if (why) return emit('unavailable', '', why, '', fallbackUrl);
        }
      }
    } catch (e) {}
    if (routerData) {
      try { return emit('ready', '', '', JSON.stringify(routerData), fallbackUrl); } catch (e) {}
    }

    if (isDouyinHost(host) && host !== 'v.douyin.com') {
      var awemeId = awemeIdOf(href) || awemeIdOf(fallbackUrl) || routerAwemeId();
      if (!/^[0-9]{6,30}$/.test(awemeId)) {
        return emit('error', '', '页面仍在跳转或未识别到作品，请稍候再点提取', '', fallbackUrl);
      }
      if (captchaVisible()) {
        return emit('captcha', '', '抖音要求完成安全验证，请在下方页面完成后再点提取', '', fallbackUrl);
      }
      var probeId = 'p' + Date.now().toString(36) + Math.floor(Math.random() * 1000000).toString(36);
      var probes = window.__guizhiProbeMap = window.__guizhiProbeMap || {};
      var rec = { done: false, httpStatus: 0, body: '', error: '', awemeId: awemeId };
      probes[probeId] = rec;
      var ctl = typeof AbortController === 'function' ? new AbortController() : null;
      var timer = setTimeout(function () {
        if (rec.done) return;
        rec.done = true;
        rec.error = 'TIMEOUT';
        try { if (ctl) ctl.abort(); } catch (e) {}
      }, 5500);
      var params = new URLSearchParams({
        device_platform: 'webapp', aid: '6383', channel: 'channel_pc_web', version_code: '290100',
        version_name: '29.1.0', update_version_code: '170400', cookie_enabled: 'true', platform: 'PC',
        aweme_id: awemeId
      });
      try {
        var tokenMatch = /(?:^|;[ ]*)msToken=([^;]+)/.exec(document.cookie || '');
        if (tokenMatch) {
          try { params.set('msToken', decodeURIComponent(tokenMatch[1])); } catch (e) { params.set('msToken', tokenMatch[1]); }
        }
      } catch (e) {}
      var init = { credentials: 'include', cache: 'no-store', headers: { accept: 'application/json, text/plain, */*' } };
      if (ctl) init.signal = ctl.signal;
      fetch('https://www.douyin.com/aweme/v1/web/aweme/detail/?' + params.toString(), init).then(function (resp) {
        rec.httpStatus = resp.status;
        return resp.text();
      }).then(function (text) {
        if (rec.done) return;
        rec.body = text;
        rec.done = true;
        clearTimeout(timer);
      }).catch(function () {
        if (!rec.done) { rec.done = true; rec.error = 'NETWORK_ERROR'; }
        clearTimeout(timer);
      });
      return emit('pending', probeId, '', '', fallbackUrl);
    }

    if (captchaVisible()) {
      return emit('captcha', '', '页面要求完成安全验证，请在下方页面完成后再点提取', '', fallbackUrl);
    }
    var xhsHost = /(^|[.])(xiaohongshu[.]com|xhslink[.]com|xhslink[.]cn)$/.test(host);
    if (xhsHost) {
      return emit('error', '', '页面尚未返回笔记详情（可能需要登录或仍在加载），请在页面内完成登录或验证、等内容显示后再点提取', '', fallbackUrl);
    }
    if (host === 'v.douyin.com') {
      return emit('error', '', '页面仍在跳转，请稍候再点提取', '', fallbackUrl);
    }
    return emit('ready', '', '', '', fallbackUrl);
  } catch (err) {
    return JSON.stringify({ status: 'error', probeId: '', url: '', title: '', html: '', ssrJson: '',
      reason: '页面提取失败：' + String(err && err.message ? err.message : err) });
  }
})();`;
}

// 第二段：复查被动捕获池，再读取详情请求结果，按 MyLike response-policy 的语义分类。
export function buildExtractPollScript(probeId: string, fallbackUrl: string): string {
  return `(function () {
  var probeId = ${JSON.stringify(probeId)};
  var fallbackUrl = ${JSON.stringify(fallbackUrl)};
  ${PAGE_HELPERS}
  try {
    var CAPTCHA_REASON = '平台暂未返回作品详情（需完成验证或登录），请在下方页面处理后重试';
    var captured = capturedHit();
    if (captured) return emit('ready', probeId, '', captured, fallbackUrl);
    var probes = window.__guizhiProbeMap;
    var rec = probes && probes[probeId];
    if (!rec) return emit('error', probeId, '提取任务已失效（页面可能已刷新），请重试', '', fallbackUrl);
    if (!rec.done) return emit('pending', probeId, '', '', fallbackUrl);
    if (rec.error) {
      return emit('error', probeId, rec.error === 'TIMEOUT' ? '等待平台返回详情超时，请重试' : '请求作品详情失败，请检查网络后重试', '', fallbackUrl);
    }
    if (rec.httpStatus === 401 || rec.httpStatus === 403) return emit('captcha', probeId, CAPTCHA_REASON, '', fallbackUrl);
    var body = str(rec.body).trim();
    if (!body || body.charAt(0) === '<') return emit('captcha', probeId, CAPTCHA_REASON, '', fallbackUrl);
    var data = null;
    try { data = JSON.parse(body); } catch (e) {}
    if (!isObj(data)) return emit('captcha', probeId, CAPTCHA_REASON, '', fallbackUrl);

    var code = data.status_code === null || data.status_code === undefined ? null : String(data.status_code);
    var verifyKeys = ['captcha', 'verify_page', 'verify_center_decision_conf'];
    for (var i = 0; i < verifyKeys.length; i++) {
      var flag = data[verifyKeys[i]];
      if (flag && (!isObj(flag) || Object.keys(flag).length > 0)) return emit('captcha', probeId, CAPTCHA_REASON, '', fallbackUrl);
    }
    var message = str(data.status_msg) + ' ' + str(data.message);
    if (code !== null && code !== '0' && /滑块|安全验证|验证码|captcha|verification required/i.test(message)) {
      return emit('captcha', probeId, CAPTCHA_REASON, '', fallbackUrl);
    }
    if (code === '2053') return emit('unavailable', probeId, '平台明确返回此作品当前不可访问', '', fallbackUrl);
    if (code === '8' || code === '2154' || code === '2156' || code === '10000' || code === '10001') {
      return emit('captcha', probeId, CAPTCHA_REASON, '', fallbackUrl);
    }
    if (code !== null && code !== '0') {
      return emit('error', probeId, '平台拒绝了这次请求（状态码 ' + code + '），请检查登录或稍后重试', '', fallbackUrl);
    }

    var detail = isObj(data.aweme_detail) && Object.keys(data.aweme_detail).length > 0 ? data.aweme_detail : null;
    if (detail) {
      if (str(detail.aweme_id) !== rec.awemeId && body.indexOf(rec.awemeId) < 0) {
        return emit('error', probeId, '作品详情与目标作品不一致，请重试', '', fallbackUrl);
      }
      return emit('ready', probeId, '', body, fallbackUrl);
    }
    var filter = isObj(data.filter_detail) ? data.filter_detail : null;
    if (filter && (str(filter.filter_reason) || str(filter.detail_msg))) {
      var why = str(filter.filter_reason) === 'status_self_see' ? '平台明确返回此作品仅作者可见' : (str(filter.detail_msg) || '平台说明此作品当前不可访问');
      return emit('unavailable', probeId, why, '', fallbackUrl);
    }
    return emit('captcha', probeId, CAPTCHA_REASON, '', fallbackUrl);
  } catch (err) {
    return JSON.stringify({ status: 'error', probeId: probeId, url: '', title: '', html: '', ssrJson: '',
      reason: '页面提取失败：' + String(err && err.message ? err.message : err) });
  }
})();`;
}

export class ArkWebExtractStep {
  status: ExtractStatus = 'error';
  probeId: string = '';
  url: string = '';
  title: string = '';
  html: string = '';
  ssrJson: string = '';
  reason: string = '';
}

function readStatus(value: string): ExtractStatus {
  if (value === 'ready') return 'ready';
  if (value === 'pending') return 'pending';
  if (value === 'captcha') return 'captcha';
  if (value === 'unavailable') return 'unavailable';
  return 'error';
}

// 解析 runJavaScript 的返回值（字符串结果会被 ArkWeb 再 JSON 编码一层）；解析失败不抛错，返回 error 步骤。
export function parseArkWebExtractStep(jsReturnValue: string): ArkWebExtractStep {
  const step = new ArkWebExtractStep();
  let raw = (jsReturnValue || '').trim();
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
    step.reason = '未能解析页面提取结果，请等待页面加载完成后重试';
    return step;
  }
  step.status = readStatus(typeof obj['status'] === 'string' ? obj['status'] : '');
  step.probeId = typeof obj['probeId'] === 'string' ? obj['probeId'] : '';
  step.url = typeof obj['url'] === 'string' ? obj['url'] : '';
  step.title = typeof obj['title'] === 'string' ? obj['title'] : '';
  step.html = typeof obj['html'] === 'string' ? obj['html'] : '';
  step.ssrJson = typeof obj['ssrJson'] === 'string' ? obj['ssrJson'] : '';
  step.reason = typeof obj['reason'] === 'string' ? obj['reason'] : '';
  return step;
}
