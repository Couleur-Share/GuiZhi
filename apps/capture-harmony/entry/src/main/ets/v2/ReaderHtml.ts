// 归知 2.0 内嵌 ArkWeb 阅读器安全 HTML 渲染器（M2-3）：离线可用、CSP 禁外部脚本、严格转义防 XSS。

import {
  SyncItem,
  SyncWikiPage,
  parseWikiAliases,
  platformLabel,
  sourceTierLabel,
  sourceTierOf,
  wikiKindLabel
} from './SyncModel';
import { ThemedReadingAsset, ThemedReadingResponse } from './AskModel';

export const LOCAL_READER_ORIGIN = 'https://guizhi.local';
export const WIKI_LINK_PREFIX = 'https://guizhi.local/__wiki__/';
export const ITEM_LINK_PREFIX = 'https://guizhi.local/__item__/';
// 条目详情页内的原生动作链接（编辑批注 / 清除口令 / 切换合集）：由 ArkWebReader 拦截后回调原生层。
export const ACTION_LINK_PREFIX = 'https://guizhi.local/__action__/';

export class ReaderThemeOptions {
  dark: boolean = false;
  themeMode: string = 'system'; // system | light | dark
  accentHex: string = '#245FCC';
  darkAccentHex: string = '#A8C7FF';
  serverOrigin: string = '';
  safeBottomVp: number = 0;
  // 连接服务端且可交互时为 true：合集胶囊与个人批注卡渲染为可点击的原生动作入口
  interactiveActions: boolean = false;
  // 个人批注里的平台分享口令：'' 无 | 'clear' 纯口令可一键清除 | 'strip' 混合内容可一键剥离口令
  noteBoilerplateAction: string = '';
}

export function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function unescapeHtml(escaped: string): string {
  return escaped
    .replace(/&#39;/g, "'")
    .replace(/&quot;/g, '"')
    .replace(/&gt;/g, '>')
    .replace(/&lt;/g, '<')
    .replace(/&amp;/g, '&');
}

export function extractWikiLinkTarget(url: string): string {
  if (!url || !url.startsWith(WIKI_LINK_PREFIX)) return '';
  const encoded = url.slice(WIKI_LINK_PREFIX.length).split(/[?#]/)[0];
  if (!encoded) return '';
  try {
    return decodeURIComponent(encoded).trim();
  } catch {
    return encoded.trim();
  }
}

// Wiki 阅读页「来源条目」链接：拦截后回到本地条目详情。
export function extractItemLinkTarget(url: string): string {
  if (!url || !url.startsWith(ITEM_LINK_PREFIX)) return '';
  const encoded = url.slice(ITEM_LINK_PREFIX.length).split(/[?#]/)[0];
  if (!encoded) return '';
  try {
    return decodeURIComponent(encoded).trim();
  } catch {
    return encoded.trim();
  }
}

// 详情页动作链接：解析出动作名（edit-note / clean-note / collection）。
export function extractActionLinkTarget(url: string): string {
  if (!url || !url.startsWith(ACTION_LINK_PREFIX)) return '';
  const encoded = url.slice(ACTION_LINK_PREFIX.length).split(/[?#]/)[0].replace(/\/+$/, '');
  if (!encoded) return '';
  try {
    return decodeURIComponent(encoded).trim();
  } catch {
    return encoded.trim();
  }
}

function safeHref(url: string): string {
  const trimmed = url.trim();
  if (/^https?:\/\/[^\s"'<>]+$/i.test(trimmed)) return trimmed;
  return '';
}

function mediaOriginOf(serverOrigin: string): string {
  const clean = (serverOrigin || '').trim().replace(/\/+$/, '');
  return clean && /^https:\/\//i.test(clean) ? clean : LOCAL_READER_ORIGIN;
}

function renderInline(raw: string, serverOrigin: string): string {
  let out = escapeHtml(raw);
  const mediaBase = mediaOriginOf(serverOrigin);
  // 图片：支持 local-image://name 转为同源（或离线本地源）/api/media/images/name，凭证清除后仍可读取本机图片缓存
  out = out.replace(/!\[([^\]]*)\]\(([^)\s]+)\)/g, (_m: string, alt: string, src: string): string => {
    const cleanAlt = alt || '图片';
    if (src.startsWith('local-image://')) {
      const name = src.slice('local-image://'.length).replace(/[^A-Za-z0-9._-]/g, '');
      if (name) {
        return `<figure class="gz-img"><img src="${escapeHtml(mediaBase)}/api/media/images/${name}" alt="${cleanAlt}" loading="lazy" /><figcaption>${cleanAlt}</figcaption></figure>`;
      }
    }
    return `<span class="gz-img-placeholder">[图片：${cleanAlt}]</span>`;
  });
  // 行内代码
  out = out.replace(/`([^`]+)`/g, '<code>$1</code>');
  // 链接（只允许 http/https）
  out = out.replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (_m: string, label: string, url: string): string => {
    const safe = safeHref(url.replace(/&amp;/g, '&'));
    if (!safe) return label;
    return `<a href="${escapeHtml(safe)}">${label}</a>`;
  });
  // Wiki 双链 [[词条名]] / [[目标词条|显示名]] 渲染为可点击内链胶囊，由 ArkWebReader 拦截直达对应词条
  out = out.replace(/\[\[([^\]\n]+)\]\]/g, (_m: string, inner: string): string => {
    const pipeIdx = inner.indexOf('|');
    const rawTarget = (pipeIdx >= 0 ? inner.slice(0, pipeIdx) : inner).trim();
    const label = (pipeIdx >= 0 ? inner.slice(pipeIdx + 1) : inner).trim() || rawTarget;
    const plainTarget = unescapeHtml(rawTarget).split('#')[0].trim();
    if (!plainTarget) return `<span class="gz-wikilink">${label}</span>`;
    return `<a class="gz-wikilink" href="${WIKI_LINK_PREFIX}${encodeURIComponent(plainTarget)}">${label}</a>`;
  });
  // 粗体与斜体
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  out = out.replace(/\*([^*]+)\*/g, '<em>$1</em>');
  return out;
}

function splitTableCells(row: string): string[] {
  let clean = row.trim();
  if (clean.startsWith('|')) clean = clean.slice(1);
  if (clean.endsWith('|')) clean = clean.slice(0, -1);
  const parts = clean.split('|');
  const out: string[] = [];
  for (let i = 0; i < parts.length; i++) {
    out.push(parts[i].trim());
  }
  return out;
}

function parseTableAlignments(sepLine: string, expectedCols: number): string[] | null {
  const trimmed = sepLine.trim();
  if (!trimmed.includes('|') || !trimmed.includes('-')) return null;
  const cells = splitTableCells(trimmed);
  if (cells.length === 0 || (expectedCols > 0 && cells.length !== expectedCols)) return null;
  const aligns: string[] = [];
  for (let i = 0; i < cells.length; i++) {
    const c = cells[i];
    if (!/^:?-{3,}:?$/.test(c)) return null;
    if (c.startsWith(':') && c.endsWith(':')) aligns.push('center');
    else if (c.endsWith(':')) aligns.push('right');
    else aligns.push('left');
  }
  return aligns;
}

export function markdownToSafeHtml(markdown: string, serverOrigin: string = ''): string {
  const lines = (markdown || '').replace(/\r\n/g, '\n').split('\n');
  const html: string[] = [];
  let inCode = false;
  let codeLines: string[] = [];
  let listTag: string = '';
  let inQuote = false;

  const closeList = (): void => {
    if (listTag) {
      html.push(`</${listTag}>`);
      listTag = '';
    }
  };
  const closeBlocks = (): void => {
    closeList();
    if (inQuote) { html.push('</blockquote>'); inQuote = false; }
  };

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (line.trim().startsWith('```')) {
      closeBlocks();
      if (!inCode) {
        inCode = true;
        codeLines = [];
      } else {
        html.push(`<pre><code>${escapeHtml(codeLines.join('\n'))}</code></pre>`);
        inCode = false;
        codeLines = [];
      }
      continue;
    }
    if (inCode) {
      codeLines.push(line);
      continue;
    }
    const trimmed = line.trim();
    if (!trimmed) {
      closeBlocks();
      continue;
    }
    if (/^[-*_]{3,}$/.test(trimmed)) {
      closeBlocks();
      html.push('<hr />');
      continue;
    }
    const hMatch = /^(#{1,6})\s+(.+)$/.exec(trimmed);
    if (hMatch) {
      closeBlocks();
      const level = Math.min(hMatch[1].length + 1, 6);
      html.push(`<h${level}>${renderInline(hMatch[2], serverOrigin)}</h${level}>`);
      continue;
    }
    if (trimmed.startsWith('>')) {
      const quoteBody = trimmed.startsWith('> ') ? trimmed.slice(2) : trimmed.slice(1).trim();
      closeList();
      if (!inQuote) { html.push('<blockquote>'); inQuote = true; }
      html.push(`<p>${renderInline(quoteBody, serverOrigin)}</p>`);
      continue;
    }
    // GFM 表格：当前行含管道符且下一行为分隔行 | --- | --- |
    if (trimmed.includes('|') && i + 1 < lines.length) {
      const headers = splitTableCells(trimmed);
      const aligns = headers.length > 0 ? parseTableAlignments(lines[i + 1], headers.length) : null;
      if (aligns !== null) {
        closeBlocks();
        const ths: string[] = [];
        for (let c = 0; c < headers.length; c++) {
          const align = aligns[c] || 'left';
          ths.push(`<th style="text-align:${align}">${renderInline(headers[c], serverOrigin)}</th>`);
        }
        const trs: string[] = [];
        i += 2;
        while (i < lines.length) {
          const rowLine = lines[i].trim();
          if (!rowLine || !rowLine.includes('|') || rowLine.startsWith('```')) {
            i--;
            break;
          }
          const cells = splitTableCells(rowLine);
          const tds: string[] = [];
          for (let c = 0; c < headers.length; c++) {
            const align = aligns[c] || 'left';
            const val = c < cells.length ? cells[c] : '';
            tds.push(`<td style="text-align:${align}">${renderInline(val, serverOrigin)}</td>`);
          }
          trs.push(`<tr>${tds.join('')}</tr>`);
          i++;
        }
        html.push(`<div class="gz-table-wrap"><table><thead><tr>${ths.join('')}</tr></thead><tbody>${trs.join('')}</tbody></table></div>`);
        continue;
      }
    }
    const ulMatch = /^[-*+]\s+(.+)$/.exec(trimmed);
    if (ulMatch) {
      if (inQuote) { html.push('</blockquote>'); inQuote = false; }
      if (listTag !== 'ul') {
        closeList();
        html.push('<ul>');
        listTag = 'ul';
      }
      html.push(`<li>${renderInline(ulMatch[1], serverOrigin)}</li>`);
      continue;
    }
    const olMatch = /^(\d+)\.\s+(.+)$/.exec(trimmed);
    if (olMatch) {
      if (inQuote) { html.push('</blockquote>'); inQuote = false; }
      if (listTag !== 'ol') {
        closeList();
        const startNum = parseInt(olMatch[1], 10);
        html.push(startNum > 1 ? `<ol start="${startNum}">` : '<ol>');
        listTag = 'ol';
      }
      html.push(`<li>${renderInline(olMatch[2], serverOrigin)}</li>`);
      continue;
    }
    closeBlocks();
    html.push(`<p>${renderInline(trimmed, serverOrigin)}</p>`);
  }
  if (inCode) {
    html.push(`<pre><code>${escapeHtml(codeLines.join('\n'))}</code></pre>`);
  }
  closeBlocks();
  return html.join('\n');
}

function wrapReaderDocument(title: string, metaHtml: string, bodyHtml: string, theme: ReaderThemeOptions): string {
  const mode = theme.themeMode || (theme.dark ? 'dark' : 'light');
  const forceDark = mode === 'dark' || (mode !== 'light' && theme.dark);
  const autoDark = mode === 'system';
  const lightAccent = /^#[0-9A-Fa-f]{6}$/.test(theme.accentHex) ? theme.accentHex : '#245FCC';
  const darkAccent = /^#[0-9A-Fa-f]{6}$/.test(theme.darkAccentHex) ? theme.darkAccentHex : lightAccent;
  const bottomPad = 44 + Math.max(0, Math.round(theme.safeBottomVp || 0));
  const cleanOrigin = (theme.serverOrigin || '').trim().replace(/\/+$/, '');
  const imgSrc = cleanOrigin ? `'self' data: ${escapeHtml(cleanOrigin)}` : `'self' data: ${LOCAL_READER_ORIGIN}`;
  const colorScheme = autoDark ? 'light dark' : (forceDark ? 'dark' : 'light');
  const darkVars = `
  --gz-bg: #111417; --gz-card: #1B2026; --gz-fg: #E8ECEF;
  --gz-muted: #9AA5B1; --gz-border: #2B323B; --gz-code: #161B22; --gz-accent: ${darkAccent};`;
  const lightVars = `
  --gz-bg: #FAFBFC; --gz-card: #FFFFFF; --gz-fg: #181C20;
  --gz-muted: #5F6B7A; --gz-border: #E3E8EE; --gz-code: #F2F5F8; --gz-accent: ${lightAccent};`;
  const themeCss = autoDark
    ? `:root {${lightVars}\n}\n@media (prefers-color-scheme: dark) {\n  :root {${darkVars}\n  }\n}`
    : `:root {${forceDark ? darkVars : lightVars}\n}`;

  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="color-scheme" content="${colorScheme}" />
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=2,viewport-fit=cover" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src ${imgSrc};" />
<style>
${themeCss}
  * { box-sizing: border-box; }
  html, body { background: var(--gz-bg); }
  body { margin: 0; padding: 14px 16px ${bottomPad}px; color: var(--gz-fg);
    font-family: -apple-system, BlinkMacSystemFont, "HarmonyOS Sans SC", sans-serif;
    font-size: 16px; line-height: 1.75; word-break: break-word; }
  h1 { font-size: 22px; line-height: 1.35; margin: 0 0 10px; }
  h2 { font-size: 19px; margin: 22px 0 8px; }
  h3, h4 { font-size: 17px; margin: 18px 0 6px; }
  .meta { font-size: 12px; color: var(--gz-muted); margin-bottom: 14px; display: flex; flex-wrap: wrap; gap: 6px; }
  .badge { display: inline-block; padding: 2px 8px; border-radius: 999px; background: var(--gz-card); border: 1px solid var(--gz-border); }
  .badge-t1 { color: var(--gz-accent); border-color: var(--gz-accent); }
  .badge-action { color: var(--gz-accent); border-color: var(--gz-accent); }
  .box.gz-note-card { margin-top: 0; }
  .gz-note-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin-bottom: 6px; }
  .gz-note-head .box-title { margin-bottom: 0; }
  .gz-note-actions { display: inline-flex; gap: 6px; flex-shrink: 0; }
  .gz-note-btn { display: inline-block; padding: 1px 10px; border-radius: 999px; border: 1px solid var(--gz-border); background: var(--gz-code); color: var(--gz-accent); font-size: 12px; line-height: 1.6; }
  .gz-note-warn { color: #C0392B; border-color: #C0392B; }
  .gz-note-empty { display: block; margin: 0 0 14px; padding: 6px 12px; border: 1px dashed var(--gz-border); border-radius: 10px; color: var(--gz-muted); font-size: 13px; line-height: 1.5; }
  details.gz-source-meta, div.gz-source-meta { margin: 0 0 14px; padding: 8px 12px; background: var(--gz-card); border: 1px solid var(--gz-border); border-radius: 10px; font-size: 13px; line-height: 1.6; color: var(--gz-muted); }
  details.gz-source-meta summary { display: flex; align-items: center; justify-content: space-between; gap: 8px; cursor: pointer; list-style: none; user-select: none; }
  details.gz-source-meta summary::-webkit-details-marker { display: none; }
  .gz-source-head { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .gz-source-more { flex-shrink: 0; color: var(--gz-accent); font-size: 12px; }
  .gz-source-body { margin-top: 8px; padding-top: 8px; border-top: 1px solid var(--gz-border); }
  .gz-source-row { margin: 0 0 6px; font-size: 13px; line-height: 1.6; }
  .gz-source-key { display: inline-block; margin-right: 8px; color: var(--gz-fg); font-weight: 600; }
  .box { background: var(--gz-card); border: 1px solid var(--gz-border); border-radius: 14px; padding: 12px 14px; margin: 12px 0 16px; }
  .box-title { font-size: 12px; font-weight: 600; color: var(--gz-accent); margin-bottom: 6px; }
  p { margin: 0 0 12px; }
  ul, ol { padding-left: 22px; margin: 0 0 12px; }
  li { margin: 4px 0; }
  blockquote { margin: 12px 0; padding: 8px 12px; border-left: 3px solid var(--gz-accent); background: var(--gz-card); color: var(--gz-muted); border-radius: 0 10px 10px 0; }
  pre { background: var(--gz-code); border: 1px solid var(--gz-border); border-radius: 10px; padding: 12px; overflow-x: auto; font-size: 13px; line-height: 1.55; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; background: var(--gz-code); padding: 1px 5px; border-radius: 5px; font-size: 13px; }
  pre code { background: transparent; padding: 0; }
  a { color: var(--gz-accent); text-decoration: none; }
  .gz-wikilink { display: inline-block; padding: 1px 8px; margin: 1px 2px; border-radius: 6px; background: var(--gz-code); color: var(--gz-accent); font-size: 14px; font-weight: 500; border: 1px solid var(--gz-border); }
  .gz-table-wrap { width: 100%; overflow-x: auto; margin: 12px 0 16px; border: 1px solid var(--gz-border); border-radius: 10px; }
  table { width: 100%; border-collapse: collapse; font-size: 14px; line-height: 1.55; }
  th, td { padding: 8px 10px; border-bottom: 1px solid var(--gz-border); vertical-align: top; }
  th { background: var(--gz-card); font-weight: 600; }
  tr:last-child td { border-bottom: none; }
  details.gz-transcript summary { cursor: pointer; margin-bottom: 0; user-select: none; }
  details.gz-transcript[open] summary { margin-bottom: 10px; padding-bottom: 8px; border-bottom: 1px solid var(--gz-border); }
  .gz-backlinks-list { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 6px; }
  hr { border: none; border-top: 1px solid var(--gz-border); margin: 18px 0; }
  .gz-img { margin: 12px 0; text-align: center; }
  .gz-img img { max-width: 100%; border-radius: 10px; }
  .gz-img figcaption, .gz-img-placeholder { font-size: 12px; color: var(--gz-muted); }
</style>
</head>
<body>
<h1>${escapeHtml(title || '无标题')}</h1>
${metaHtml}
${bodyHtml}
</body>
</html>`;
}

// 适配服务端返回的 AI 重构阅读页文档：改写 local-image:// 为同源（或离线回退源）鉴权媒体路径。
export function prepareThemedReadingHtml(rawHtml: string, serverOrigin: string): string {
  const html = (rawHtml || '').trim();
  if (!html) return '';
  const mediaBase = mediaOriginOf(serverOrigin);
  return html.replace(/local-image:\/\/([A-Za-z0-9._-]+)/g, `${mediaBase}/api/media/images/$1`);
}

function resolveThemedAssets(assets: ThemedReadingAsset[], mediaBase: string): Map<string, string> {
  const map = new Map<string, string>();
  if (!mediaBase) return map;
  for (let i = 0; i < assets.length; i++) {
    const a = assets[i];
    if (a && a.id && a.status === 'ready' && a.fileName && /^[A-Za-z0-9._-]+$/.test(a.fileName)) {
      map.set(a.id, `${mediaBase}/api/media/images/${a.fileName}`);
    }
  }
  return map;
}

// 将服务端 themedReading:get 响应拼装为移动端静态安全 HTML（兼容 v1/v2 整页 document 与 v3 page.design.html/css）。
export function renderThemedReadingDocument(res: ThemedReadingResponse, theme: ReaderThemeOptions): string {
  if (!res) return '';
  if (res.document && res.document.trim()) {
    return prepareThemedReadingHtml(res.document, theme.serverOrigin);
  }
  if (!res.page || !res.page.design || !res.page.design.html || !res.page.design.html.trim()) {
    return '';
  }
  const cleanOrigin = (theme.serverOrigin || '').trim().replace(/\/+$/, '');
  const mediaBase = mediaOriginOf(theme.serverOrigin);
  const allAssets: ThemedReadingAsset[] = [];
  if (res.page.assets) {
    for (let i = 0; i < res.page.assets.length; i++) allAssets.push(res.page.assets[i]);
  }
  if (res.page.design.assets) {
    for (let i = 0; i < res.page.design.assets.length; i++) allAssets.push(res.page.design.assets[i]);
  }
  const assetMap = resolveThemedAssets(allAssets, mediaBase);

  // 静态无脚本纵深防护：剔除任何 script 块与内联事件属性，展开 static 布局下的 hidden 与 details
  let body = res.page.design.html
    .replace(/<script[\s\S]*?<\/script>/gi, '')
    .replace(/\son[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
    .replace(/(<[a-z][^>]*?)\s+hidden(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+))?(?=[\s/>])/gi, '$1')
    .replace(/<details(?=\s|>)/gi, '<details open');

  // 将 <img ... data-theme-asset="id"> 绑定为同源鉴权媒体路径（由 ArkWebReader 拦截缓存）
  body = body.replace(/<img\b[^>]*>/gi, (tag: string): string => {
    const m = /data-theme-asset\s*=\s*(?:"([^"]+)"|'([^']+)')/i.exec(tag);
    if (!m) return tag;
    const id = m[1] || m[2] || '';
    const url = assetMap.get(id);
    if (!url) return tag;
    if (/\bsrc\s*=/i.test(tag)) {
      return tag.replace(/\bsrc\s*=\s*(?:"[^"]*"|'[^']*')/i, `src="${escapeHtml(url)}"`);
    }
    return tag.replace(/^<img\b/i, `<img src="${escapeHtml(url)}"`);
  });
  body = prepareThemedReadingHtml(body, cleanOrigin);

  const safeCss = (res.page.design.css || '').replace(/<\/style/gi, '<\\/style');
  const mode = theme.themeMode || (theme.dark ? 'dark' : 'light');
  const forceDark = mode === 'dark' || (mode !== 'light' && theme.dark);
  const autoDark = mode === 'system';
  const colorScheme = autoDark ? 'light dark' : (forceDark ? 'dark' : 'light');
  const imgSrc = cleanOrigin ? `'self' data: ${escapeHtml(cleanOrigin)}` : `'self' data: ${LOCAL_READER_ORIGIN}`;
  const bottomPad = 44 + Math.max(0, Math.round(theme.safeBottomVp || 0));
  const darkBase = autoDark
    ? '@media(prefers-color-scheme:dark){:root,html{color-scheme:dark;--theme-surface:#11151b;--theme-text:#e7eaf0}}'
    : (forceDark ? ':root,html{color-scheme:dark;--theme-surface:#11151b;--theme-text:#e7eaf0}' : '');

  return `<!DOCTYPE html>
<html lang="zh-CN"${forceDark ? ' data-theme="dark"' : ''}>
<head>
<meta charset="utf-8" />
<meta name="color-scheme" content="${colorScheme}" />
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=2,viewport-fit=cover" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src ${imgSrc};" />
<style>
*{box-sizing:border-box}
:root,html{color-scheme:${colorScheme};--theme-surface:#fafafa;--theme-text:#20242b}
${darkBase}
html,body{background:var(--theme-surface)}
body{margin:0;color:var(--theme-text);font:16px/1.75 -apple-system,BlinkMacSystemFont,"HarmonyOS Sans SC",sans-serif;overflow-wrap:anywhere}
main{max-width:980px;margin:auto;padding:16px 14px ${bottomPad}px}
img,svg,canvas{max-width:100%}
img{height:auto;border-radius:10px}
table{display:block;overflow-x:auto}
pre{overflow:auto}
a{color:inherit;text-underline-offset:4px}
${safeCss}
</style>
</head>
<body class="gz-reading-components">
${body}
</body>
</html>`;
}

class SourceMetaField {
  key: string;
  value: string;
  constructor(key: string, value: string) {
    this.key = key;
    this.value = value;
  }
}

// 正文开头元数据引用块的拆分结果：matched=false 时 rest 即原文，调用方按普通正文渲染。
class SourceMetaSplit {
  matched: boolean = false;
  html: string = '';
  rest: string = '';
}

const SOURCE_META_HEAD_KEYS: string[] = ['平台', '站点', '作者', '时长', '发布'];
const SOURCE_META_TRIGGER_KEYS: string[] = ['平台', '站点', '作者', '时长', '简介', '原标题', '文字稿来源', '发布'];
const SOURCE_META_LABEL_RE = /^(平台|站点|作者|时长|发布|简介|原标题|文字稿来源|相关链接)\s*[：:]\s*(.*)$/;

function parseSourceMetaLabel(text: string): SourceMetaField | null {
  const m = SOURCE_META_LABEL_RE.exec(text.trim());
  return m ? new SourceMetaField(m[1], m[2].trim()) : null;
}

function normalizeMetaText(raw: string): string {
  let out = raw.replace(/\s+/g, ' ').trim();
  while (/(…|\.{3})$/.test(out)) {
    out = out.replace(/(…|\.{3})$/, '').trim();
  }
  return out;
}

// 简介常是被截断的原标题（或相反）：忽略末尾省略号后完全相等，或长者以短者（≥10 字）为前缀即视为重复。
function isDuplicateMetaText(a: string, b: string): boolean {
  if (!a || !b) return false;
  if (a === b) return true;
  const longer = a.length >= b.length ? a : b;
  const shorter = a.length >= b.length ? b : a;
  return shorter.length >= 10 && longer.startsWith(shorter);
}

function metaFieldValue(fields: SourceMetaField[], key: string): string {
  for (let i = 0; i < fields.length; i++) {
    if (fields[i].key === key && fields[i].value) return fields[i].value;
  }
  return '';
}

function renderMetaLinks(value: string, serverOrigin: string): string {
  const tokens = value.split(/\s+/);
  const out: string[] = [];
  for (let i = 0; i < tokens.length; i++) {
    const tok = tokens[i];
    out.push(/^https?:\/\/[^\s\[\]()<>]+$/i.test(tok) ? `[${tok}](${tok})` : tok);
  }
  return renderInline(out.join(' '), serverOrigin);
}

// 视频/采集条目正文开头的 `> 平台：… · 作者：…` 元数据引用块：精简成一行来源条，简介等细节折进原生 <details>。
// 只有首段 `>` 块以元数据标签开头才触发；普通文章里的常规引用保持原样。
function splitLeadingSourceMeta(content: string, itemTitle: string, serverOrigin: string): SourceMetaSplit {
  const result = new SourceMetaSplit();
  result.rest = content;
  const lines = (content || '').replace(/\r\n/g, '\n').split('\n');
  let start = 0;
  while (start < lines.length && !lines[start].trim()) start++;
  let end = start;
  const quoteLines: string[] = [];
  while (end < lines.length && lines[end].trim().startsWith('>')) {
    const body = lines[end].trim().replace(/^>\s?/, '').trim();
    if (body) quoteLines.push(body);
    end++;
  }
  if (quoteLines.length === 0 || parseSourceMetaLabel(quoteLines[0]) === null) return result;

  const fields: SourceMetaField[] = [];
  const extras: string[] = [];
  for (let i = 0; i < quoteLines.length; i++) {
    const line = quoteLines[i];
    const first = parseSourceMetaLabel(line);
    if (first === null) {
      extras.push(line);
      continue;
    }
    if (SOURCE_META_HEAD_KEYS.includes(first.key) && line.includes(' · ')) {
      // 首行 `平台：抖音 · 作者：甲 · 时长：43:41`：按 " · " 拆回各字段，不带标签的片段并回前一字段
      const segs = line.split(' · ');
      let last: SourceMetaField | null = null;
      for (let s = 0; s < segs.length; s++) {
        const f = parseSourceMetaLabel(segs[s]);
        if (f !== null) {
          fields.push(f);
          last = f;
        } else if (last !== null) {
          last.value = `${last.value} · ${segs[s].trim()}`;
        }
      }
    } else {
      fields.push(first);
    }
  }
  let triggered = false;
  for (let i = 0; i < fields.length; i++) {
    if (SOURCE_META_TRIGGER_KEYS.includes(fields[i].key)) { triggered = true; break; }
  }
  if (!triggered) return result;

  const intro = metaFieldValue(fields, '简介');
  const origTitle = metaFieldValue(fields, '原标题');
  const normOrig = normalizeMetaText(origTitle);
  const hideOrigTitle = Boolean(normOrig) && (
    isDuplicateMetaText(normOrig, normalizeMetaText(intro)) ||
    normOrig === normalizeMetaText(itemTitle || '')
  );

  const headParts: string[] = [];
  for (let i = 0; i < SOURCE_META_HEAD_KEYS.length; i++) {
    const v = metaFieldValue(fields, SOURCE_META_HEAD_KEYS[i]);
    if (v) headParts.push(v);
  }
  const source = metaFieldValue(fields, '文字稿来源').replace(/\s*[（(][^）)]*[）)]\s*$/, '').trim();
  if (source) headParts.push(source);
  const summaryText = headParts.length > 0 ? headParts.join(' · ') : '来源信息';

  const rows: string[] = [];
  if (intro) {
    rows.push(`<p class="gz-source-row"><span class="gz-source-key">简介</span>${renderInline(intro, serverOrigin)}</p>`);
  }
  if (origTitle && !hideOrigTitle) {
    rows.push(`<p class="gz-source-row"><span class="gz-source-key">原标题</span>${renderInline(origTitle, serverOrigin)}</p>`);
  }
  const links = metaFieldValue(fields, '相关链接');
  if (links) {
    rows.push(`<p class="gz-source-row"><span class="gz-source-key">相关链接</span>${renderMetaLinks(links, serverOrigin)}</p>`);
  }
  for (let i = 0; i < extras.length; i++) {
    rows.push(`<p class="gz-source-row">${renderInline(extras[i], serverOrigin)}</p>`);
  }

  const head = `<span class="gz-source-head">${escapeHtml(summaryText)}</span>`;
  result.matched = true;
  result.html = rows.length > 0
    ? `<details class="gz-source-meta"><summary>${head}<span class="gz-source-more">原简介 ▾</span></summary><div class="gz-source-body">${rows.join('')}</div></details>`
    : `<div class="gz-source-meta gz-source-plain">${head}</div>`;
  result.rest = lines.slice(end).join('\n');
  return result;
}

export function renderItemReaderHtml(
  item: SyncItem,
  collectionName: string,
  tagNames: string[],
  theme: ReaderThemeOptions
): string {
  const tier = sourceTierOf(item);
  const badges: string[] = [
    `<span class="badge ${tier === 'T1' ? 'badge-t1' : ''}">${escapeHtml(sourceTierLabel(item))}</span>`
  ];
  const plat = platformLabel(item.platform || null, item.itemType || '');
  if (plat) badges.push(`<span class="badge">${escapeHtml(plat)}</span>`);
  if (item.isPinned) badges.push(`<span class="badge badge-t1">已置顶</span>`);
  if (item.status === 'archived') badges.push(`<span class="badge">已归档</span>`);
  if (collectionName) {
    badges.push(theme.interactiveActions
      ? `<a class="badge badge-action" href="${ACTION_LINK_PREFIX}collection">${escapeHtml(collectionName)} ▾</a>`
      : `<span class="badge">${escapeHtml(collectionName)}</span>`);
  }
  for (let i = 0; i < tagNames.length; i++) {
    badges.push(`<span class="badge">#${escapeHtml(tagNames[i])}</span>`);
  }
  const metaHtml = `<div class="meta">${badges.join('')}</div>`;
  const parts: string[] = [];
  // 个人批注是详情页唯一的批注展示位：有内容渲染为卡片（可编辑 / 清除口令），无内容在可交互时给紧凑单行入口
  if (item.userNote && item.userNote.trim()) {
    let actions = '';
    if (theme.interactiveActions) {
      const cleanBtn = theme.noteBoilerplateAction === 'clear'
        ? `<a class="gz-note-btn gz-note-warn" href="${ACTION_LINK_PREFIX}clean-note">清除口令</a>`
        : (theme.noteBoilerplateAction === 'strip'
          ? `<a class="gz-note-btn gz-note-warn" href="${ACTION_LINK_PREFIX}clean-note">剥离口令</a>`
          : '');
      actions = `<span class="gz-note-actions">${cleanBtn}<a class="gz-note-btn" href="${ACTION_LINK_PREFIX}edit-note">编辑</a></span>`;
    }
    parts.push(
      `<div class="box gz-note-card"><div class="gz-note-head"><span class="box-title">个人批注</span>${actions}</div>${markdownToSafeHtml(item.userNote, theme.serverOrigin)}</div>`
    );
  } else if (theme.interactiveActions) {
    parts.push(`<a class="gz-note-empty" href="${ACTION_LINK_PREFIX}edit-note">+ 写点个人批注</a>`);
  }
  if (item.summary && item.summary.trim()) {
    parts.push(`<div class="box"><div class="box-title">AI 摘要</div>${markdownToSafeHtml(item.summary, theme.serverOrigin)}</div>`);
  }
  const hasContent = Boolean(item.content && item.content.trim());
  const hasTranscript = Boolean(item.transcript && item.transcript.trim());
  const mainBody = hasContent
    ? item.content
    : (hasTranscript ? (item.transcript as string) : '暂无正文内容');
  if (hasContent) {
    const metaSplit = splitLeadingSourceMeta(mainBody, item.title || '', theme.serverOrigin);
    if (metaSplit.matched) {
      parts.push(metaSplit.html);
      if (metaSplit.rest.trim()) parts.push(markdownToSafeHtml(metaSplit.rest, theme.serverOrigin));
    } else {
      parts.push(markdownToSafeHtml(mainBody, theme.serverOrigin));
    }
  } else {
    parts.push(markdownToSafeHtml(mainBody, theme.serverOrigin));
  }

  // 视频/播客条目往往同时具备结构化正文与原始音视频转写稿：不隐藏原始文字稿，提供折叠块随时查阅原文
  if (hasContent && hasTranscript && (item.transcript as string).trim() !== item.content.trim()) {
    const rawTr = (item.transcript as string).trim();
    parts.push(
      `<details class="box gz-transcript"><summary class="box-title">原始文字稿 / 音视频转写（${rawTr.length} 字 · 点击展开）</summary>${markdownToSafeHtml(rawTr, theme.serverOrigin)}</details>`
    );
  }
  return wrapReaderDocument(item.title || '无标题', metaHtml, parts.join('\n'), theme);
}

export function renderWikiReaderHtml(
  page: SyncWikiPage,
  theme: ReaderThemeOptions,
  backlinks: SyncWikiPage[] = [],
  sourceItems: SyncItem[] = []
): string {
  const aliases = parseWikiAliases(page.aliasesJson);
  const badges: string[] = [`<span class="badge badge-t1">知识 Wiki</span>`];
  if (page.kind) badges.push(`<span class="badge">${escapeHtml(wikiKindLabel(page.kind))}</span>`);
  if (aliases.length > 0) badges.push(`<span class="badge">别名：${escapeHtml(aliases.join(' / '))}</span>`);
  const metaHtml = `<div class="meta">${badges.join('')}</div>`;
  const parts: string[] = [];
  if (page.summary && page.summary.trim()) {
    parts.push(`<div class="box"><div class="box-title">词条摘要</div>${markdownToSafeHtml(page.summary, theme.serverOrigin)}</div>`);
  }
  parts.push(markdownToSafeHtml(page.body || '暂无词条正文', theme.serverOrigin));
  if (sourceItems.length > 0) {
    const srcLinks: string[] = [];
    for (let i = 0; i < sourceItems.length; i++) {
      const si = sourceItems[i];
      srcLinks.push(`<a class="gz-wikilink" href="${ITEM_LINK_PREFIX}${encodeURIComponent(si.id)}">${escapeHtml(si.title || '无标题')}</a>`);
    }
    parts.push(
      `<div class="box"><div class="box-title">来源条目 · 编译自以下记录（${sourceItems.length}）</div><div class="gz-backlinks-list">${srcLinks.join('')}</div></div>`
    );
  }
  if (backlinks.length > 0) {
    const links: string[] = [];
    for (let i = 0; i < backlinks.length; i++) {
      const bp = backlinks[i];
      const title = bp.title || bp.id;
      links.push(`<a class="gz-wikilink" href="${WIKI_LINK_PREFIX}${encodeURIComponent(title)}">${escapeHtml(title)}</a>`);
    }
    parts.push(
      `<div class="box"><div class="box-title">双向链接 · 引用本词条的 Wiki（${backlinks.length}）</div><div class="gz-backlinks-list">${links.join('')}</div></div>`
    );
  }
  return wrapReaderDocument(page.title || 'Wiki 词条', metaHtml, parts.join('\n'), theme);
}
