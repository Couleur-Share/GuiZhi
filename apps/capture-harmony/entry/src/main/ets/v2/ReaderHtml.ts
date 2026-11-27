// 归知 2.0 内嵌 ArkWeb 阅读器安全 HTML 渲染器（M2-3）：离线可用、CSP 禁外部脚本、严格转义防 XSS。

import { SyncItem, SyncWikiPage, parseWikiAliases, sourceTierLabel, sourceTierOf } from './SyncModel';
import { ThemedReadingAsset, ThemedReadingResponse } from './AskModel';

export class ReaderThemeOptions {
  dark: boolean = false;
  themeMode: string = 'system'; // system | light | dark
  accentHex: string = '#2563EB';
  serverOrigin: string = '';
}

export function escapeHtml(raw: string): string {
  return raw
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');
}

function safeHref(url: string): string {
  const trimmed = url.trim();
  if (/^https?:\/\/[^\s"'<>]+$/i.test(trimmed)) return trimmed;
  return '';
}

function renderInline(raw: string, serverOrigin: string): string {
  let out = escapeHtml(raw);
  // 图片：支持 local-image://name 转为同源 /api/media/images/name，离线时优雅降级显示 alt
  out = out.replace(/!\[([^\]]*)\]\(([^)\s]+)\)/g, (_m: string, alt: string, src: string): string => {
    const cleanAlt = alt || '图片';
    if (src.startsWith('local-image://') && serverOrigin) {
      const name = src.slice('local-image://'.length).replace(/[^A-Za-z0-9._-]/g, '');
      if (name) {
        return `<figure class="gz-img"><img src="${escapeHtml(serverOrigin)}/api/media/images/${name}" alt="${cleanAlt}" loading="lazy" /><figcaption>${cleanAlt}</figcaption></figure>`;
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
  // Wiki 双链 [[词条名]] 渲染为简洁胶囊，避免阅读正文出现裸露方括号
  out = out.replace(/\[\[([^\]\n]+)\]\]/g, '<span class="gz-wikilink">$1</span>');
  // 粗体与斜体
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>');
  out = out.replace(/\*([^*]+)\*/g, '<em>$1</em>');
  return out;
}

export function markdownToSafeHtml(markdown: string, serverOrigin: string = ''): string {
  const lines = (markdown || '').replace(/\r\n/g, '\n').split('\n');
  const html: string[] = [];
  let inCode = false;
  let codeLines: string[] = [];
  let inList = false;
  let inQuote = false;

  const closeBlocks = (): void => {
    if (inList) { html.push('</ul>'); inList = false; }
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
    if (trimmed.startsWith('> ')) {
      if (inList) { html.push('</ul>'); inList = false; }
      if (!inQuote) { html.push('<blockquote>'); inQuote = true; }
      html.push(`<p>${renderInline(trimmed.slice(2), serverOrigin)}</p>`);
      continue;
    }
    const liMatch = /^(?:[-*+]|\d+\.)\s+(.+)$/.exec(trimmed);
    if (liMatch) {
      if (inQuote) { html.push('</blockquote>'); inQuote = false; }
      if (!inList) { html.push('<ul>'); inList = true; }
      html.push(`<li>${renderInline(liMatch[1], serverOrigin)}</li>`);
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
  const accent = /^#[0-9A-Fa-f]{6}$/.test(theme.accentHex) ? theme.accentHex : '#2563EB';
  const imgSrc = theme.serverOrigin ? `'self' data: ${escapeHtml(theme.serverOrigin)}` : "'self' data:";
  const colorScheme = autoDark ? 'light dark' : (forceDark ? 'dark' : 'light');
  const darkVars = `
  --gz-bg: #111417; --gz-card: #1B2026; --gz-fg: #E8ECEF;
  --gz-muted: #9AA5B1; --gz-border: #2B323B; --gz-code: #161B22;`;
  const lightVars = `
  --gz-bg: #FAFBFC; --gz-card: #FFFFFF; --gz-fg: #181C20;
  --gz-muted: #5F6B7A; --gz-border: #E3E8EE; --gz-code: #F2F5F8;`;
  const themeCss = autoDark
    ? `:root {${lightVars}\n}\n@media (prefers-color-scheme: dark) {\n  :root {${darkVars}\n  }\n}`
    : `:root {${forceDark ? darkVars : lightVars}\n}`;

  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8" />
<meta name="color-scheme" content="${colorScheme}" />
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=2" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src ${imgSrc};" />
<style>
${themeCss}
  * { box-sizing: border-box; }
  body { margin: 0; padding: 14px 16px 40px; background: var(--gz-bg); color: var(--gz-fg);
    font-family: -apple-system, BlinkMacSystemFont, "HarmonyOS Sans SC", sans-serif;
    font-size: 16px; line-height: 1.75; word-break: break-word; }
  h1 { font-size: 22px; line-height: 1.35; margin: 0 0 10px; }
  h2 { font-size: 19px; margin: 22px 0 8px; }
  h3, h4 { font-size: 17px; margin: 18px 0 6px; }
  .meta { font-size: 12px; color: var(--gz-muted); margin-bottom: 14px; display: flex; flex-wrap: wrap; gap: 6px; }
  .badge { display: inline-block; padding: 2px 8px; border-radius: 999px; background: var(--gz-card); border: 1px solid var(--gz-border); }
  .badge-t1 { color: ${accent}; border-color: ${accent}; }
  .box { background: var(--gz-card); border: 1px solid var(--gz-border); border-radius: 14px; padding: 12px 14px; margin: 12px 0 16px; }
  .box-title { font-size: 12px; font-weight: 600; color: ${accent}; margin-bottom: 6px; }
  p { margin: 0 0 12px; }
  ul { padding-left: 20px; margin: 0 0 12px; }
  li { margin: 4px 0; }
  blockquote { margin: 12px 0; padding: 8px 12px; border-left: 3px solid ${accent}; background: var(--gz-card); color: var(--gz-muted); border-radius: 0 10px 10px 0; }
  pre { background: var(--gz-code); border: 1px solid var(--gz-border); border-radius: 10px; padding: 12px; overflow-x: auto; font-size: 13px; line-height: 1.55; }
  code { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; background: var(--gz-code); padding: 1px 5px; border-radius: 5px; font-size: 13px; }
  pre code { background: transparent; padding: 0; }
  a { color: ${accent}; text-decoration: none; }
  .gz-wikilink { display: inline-block; padding: 0 7px; margin: 0 2px; border-radius: 6px; background: var(--gz-code); color: ${accent}; font-size: 14px; font-weight: 500; border: 1px solid var(--gz-border); }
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

// 适配服务端返回的 AI 重构阅读页文档：改写 local-image:// 为同源鉴权媒体路径。
export function prepareThemedReadingHtml(rawHtml: string, serverOrigin: string): string {
  const html = (rawHtml || '').trim();
  if (!html) return '';
  const cleanOrigin = (serverOrigin || '').replace(/\/+$/, '');
  if (!cleanOrigin) return html;
  return html.replace(/local-image:\/\/([A-Za-z0-9._-]+)/g, `${cleanOrigin}/api/media/images/$1`);
}

function resolveThemedAssets(assets: ThemedReadingAsset[], cleanOrigin: string): Map<string, string> {
  const map = new Map<string, string>();
  if (!cleanOrigin) return map;
  for (let i = 0; i < assets.length; i++) {
    const a = assets[i];
    if (a && a.id && a.status === 'ready' && a.fileName && /^[A-Za-z0-9._-]+$/.test(a.fileName)) {
      map.set(a.id, `${cleanOrigin}/api/media/images/${a.fileName}`);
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
  const cleanOrigin = (theme.serverOrigin || '').replace(/\/+$/, '');
  const allAssets: ThemedReadingAsset[] = [];
  if (res.page.assets) {
    for (let i = 0; i < res.page.assets.length; i++) allAssets.push(res.page.assets[i]);
  }
  if (res.page.design.assets) {
    for (let i = 0; i < res.page.design.assets.length; i++) allAssets.push(res.page.design.assets[i]);
  }
  const assetMap = resolveThemedAssets(allAssets, cleanOrigin);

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
  const imgSrc = cleanOrigin ? `'self' data: ${escapeHtml(cleanOrigin)}` : "'self' data:";
  const darkBase = autoDark
    ? '@media(prefers-color-scheme:dark){:root,html{color-scheme:dark;--theme-surface:#11151b;--theme-text:#e7eaf0}}'
    : (forceDark ? ':root,html{color-scheme:dark;--theme-surface:#11151b;--theme-text:#e7eaf0}' : '');

  return `<!DOCTYPE html>
<html lang="zh-CN"${forceDark ? ' data-theme="dark"' : ''}>
<head>
<meta charset="utf-8" />
<meta name="color-scheme" content="${colorScheme}" />
<meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=2" />
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src ${imgSrc};" />
<style>
*{box-sizing:border-box}
:root,html{color-scheme:${colorScheme};--theme-surface:#fafafa;--theme-text:#20242b}
${darkBase}
body{margin:0;background:var(--theme-surface);color:var(--theme-text);font:16px/1.75 -apple-system,BlinkMacSystemFont,"HarmonyOS Sans SC",sans-serif;overflow-wrap:anywhere}
main{max-width:980px;margin:auto;padding:16px 14px 44px}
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

export function renderItemReaderHtml(
  item: SyncItem,
  collectionName: string,
  tagNames: string[],
  theme: ReaderThemeOptions
): string {
  const tier = sourceTierOf(item);
  const badges: string[] = [
    `<span class="badge ${tier === 'T1' ? 'badge-t1' : ''}">${escapeHtml(tier)} · ${escapeHtml(sourceTierLabel(item))}</span>`
  ];
  if (collectionName) badges.push(`<span class="badge">${escapeHtml(collectionName)}</span>`);
  for (let i = 0; i < tagNames.length; i++) {
    badges.push(`<span class="badge">#${escapeHtml(tagNames[i])}</span>`);
  }
  const metaHtml = `<div class="meta">${badges.join('')}</div>`;
  const parts: string[] = [];
  if (item.userNote && item.userNote.trim()) {
    parts.push(`<div class="box"><div class="box-title">个人批注（高权重信源）</div>${markdownToSafeHtml(item.userNote, theme.serverOrigin)}</div>`);
  }
  if (item.summary && item.summary.trim()) {
    parts.push(`<div class="box"><div class="box-title">AI 摘要</div>${markdownToSafeHtml(item.summary, theme.serverOrigin)}</div>`);
  }
  const mainBody = item.content && item.content.trim()
    ? item.content
    : (item.transcript && item.transcript.trim() ? item.transcript : '暂无正文内容');
  parts.push(markdownToSafeHtml(mainBody, theme.serverOrigin));
  return wrapReaderDocument(item.title || '无标题', metaHtml, parts.join('\n'), theme);
}

export function renderWikiReaderHtml(page: SyncWikiPage, theme: ReaderThemeOptions): string {
  const aliases = parseWikiAliases(page.aliasesJson);
  const badges: string[] = [`<span class="badge badge-t1">T2 · 编译 Wiki</span>`];
  if (page.kind) badges.push(`<span class="badge">${escapeHtml(page.kind)}</span>`);
  if (aliases.length > 0) badges.push(`<span class="badge">别名：${escapeHtml(aliases.join(' / '))}</span>`);
  const metaHtml = `<div class="meta">${badges.join('')}</div>`;
  const parts: string[] = [];
  if (page.summary && page.summary.trim()) {
    parts.push(`<div class="box"><div class="box-title">词条摘要</div>${markdownToSafeHtml(page.summary, theme.serverOrigin)}</div>`);
  }
  parts.push(markdownToSafeHtml(page.body || '暂无词条正文', theme.serverOrigin));
  return wrapReaderDocument(page.title || 'Wiki 词条', metaHtml, parts.join('\n'), theme);
}
