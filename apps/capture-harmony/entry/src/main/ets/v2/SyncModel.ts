// 归知 2.0 增量同步与本地离线知识库模型（M2-2）：与 apps/desktop-go/server_sync.go 严格对齐。

export interface SyncItem {
  id: string;
  title: string;
  content: string;
  summary: string | null;
  transcript: string | null;
  itemType: string;
  status: string;
  collectionId: string | null;
  isFavorite: boolean;
  isPinned: boolean;
  reviewStatus: string | null;
  userNote: string;
  sourceOrigin: string;
  deletedAt: number | null;
  createdAt: number;
  updatedAt: number;
  sourceUri: string | null;
  platform: string | null;
  tagIds: string[];
}

export interface SyncCollection {
  id: string;
  name: string;
  icon: string | null;
  sortOrder: number;
  createdAt: number;
  updatedAt: number;
}

export interface SyncTag {
  id: string;
  name: string;
  colorKey: string | null;
  createdAt: number;
  updatedAt: number;
}

export interface SyncTombstone {
  entityType: string;
  entityId: string;
  deletedAt: number;
}

export interface SyncWikiPage {
  id: string;
  title: string;
  kind: string;
  summary: string | null;
  body: string;
  aliasesJson: string | null;
  generatedAt: number | null;
  manualEditedAt: number | null;
  createdAt: number;
  updatedAt: number;
}

export interface SyncItemsResponse {
  ok: boolean;
  type: string;
  since: number;
  serverTime: number;
  hasMore: boolean;
  nextSince: number;
  nextAfter: string;
  items: SyncItem[];
  collections?: SyncCollection[];
  tags?: SyncTag[];
  tombstones?: SyncTombstone[];
  catalogTruncated?: boolean;
}

export interface SyncWikiResponse {
  ok: boolean;
  type: string;
  since: number;
  serverTime: number;
  hasMore: boolean;
  nextSince: number;
  nextAfter: string;
  wikiPages: SyncWikiPage[];
}

export class SyncSnapshot {
  version: number = 2;
  itemsSince: number = 0;
  itemsAfter: string = '';
  wikiSince: number = 0;
  wikiAfter: string = '';
  lastSyncedAt: number = 0;
  items: SyncItem[] = [];
  collections: SyncCollection[] = [];
  tags: SyncTag[] = [];
  wikiPages: SyncWikiPage[] = [];
}

export type SourceTier = 'T1' | 'T3';

export class LibraryFilter {
  query: string = '';
  collectionId: string = '';
  tagId: string = '';
  favoritesOnly: boolean = false;
  staleOnly: boolean = false;
  tierFilter: string = '';
}

export const STALE_CAPTURE_DAYS = 14;
const DAY_MS = 24 * 60 * 60 * 1000;

export function sourceTierOf(item: SyncItem): SourceTier {
  if (item.sourceOrigin === 'manual' || item.sourceOrigin === 'agent') return 'T1';
  if (item.userNote && item.userNote.trim().length > 0) return 'T1';
  return 'T3';
}

export function sourceTierLabel(item: SyncItem): string {
  if (item.sourceOrigin === 'manual') return '个人原创';
  if (item.sourceOrigin === 'agent') return 'Agent 复盘';
  if (item.userNote && item.userNote.trim().length > 0) return '已批注';
  return '外部剪藏';
}

export function isStaleUnreviewed(item: SyncItem, nowMs: number, days: number = STALE_CAPTURE_DAYS): boolean {
  if (item.deletedAt !== null || item.status === 'archived') return false;
  if (item.sourceOrigin !== 'capture') return false;
  if (item.userNote && item.userNote.trim().length > 0) return false;
  if (item.collectionId && item.collectionId.trim().length > 0) return false;
  if (item.isFavorite) return false;
  return item.updatedAt > 0 && nowMs - item.updatedAt >= days * DAY_MS;
}

export function parseWikiAliases(aliasesJson: string | null): string[] {
  if (!aliasesJson) return [];
  try {
    const parsed = JSON.parse(aliasesJson) as string[];
    if (!Array.isArray(parsed)) return [];
    const out: string[] = [];
    for (let i = 0; i < parsed.length; i++) {
      const value = typeof parsed[i] === 'string' ? parsed[i].trim() : '';
      if (value) out.push(value);
    }
    return out;
  } catch {
    return [];
  }
}

export function applyItemsPage(snapshot: SyncSnapshot, page: SyncItemsResponse): SyncSnapshot {
  const itemMap = new Map<string, SyncItem>();
  for (let i = 0; i < snapshot.items.length; i++) {
    itemMap.set(snapshot.items[i].id, snapshot.items[i]);
  }
  const incomingItems = page.items || [];
  for (let i = 0; i < incomingItems.length; i++) {
    const item = incomingItems[i];
    if (item.deletedAt !== null && item.deletedAt !== undefined) {
      itemMap.delete(item.id);
    } else {
      itemMap.set(item.id, item);
    }
  }

  const colMap = new Map<string, SyncCollection>();
  for (let i = 0; i < snapshot.collections.length; i++) {
    colMap.set(snapshot.collections[i].id, snapshot.collections[i]);
  }
  const incomingCols = page.collections || [];
  for (let i = 0; i < incomingCols.length; i++) {
    colMap.set(incomingCols[i].id, incomingCols[i]);
  }

  const tagMap = new Map<string, SyncTag>();
  for (let i = 0; i < snapshot.tags.length; i++) {
    tagMap.set(snapshot.tags[i].id, snapshot.tags[i]);
  }
  const incomingTags = page.tags || [];
  for (let i = 0; i < incomingTags.length; i++) {
    tagMap.set(incomingTags[i].id, incomingTags[i]);
  }

  const wikiMap = new Map<string, SyncWikiPage>();
  for (let i = 0; i < snapshot.wikiPages.length; i++) {
    wikiMap.set(snapshot.wikiPages[i].id, snapshot.wikiPages[i]);
  }

  const tombstones = page.tombstones || [];
  for (let i = 0; i < tombstones.length; i++) {
    const tb = tombstones[i];
    if (tb.entityType === 'knowledge_item' || tb.entityType === 'item') {
      itemMap.delete(tb.entityId);
    } else if (tb.entityType === 'collection') {
      colMap.delete(tb.entityId);
    } else if (tb.entityType === 'tag') {
      tagMap.delete(tb.entityId);
    } else if (tb.entityType === 'wiki_page' || tb.entityType === 'wiki') {
      wikiMap.delete(tb.entityId);
    }
  }

  const next = new SyncSnapshot();
  next.version = 2;
  next.itemsSince = page.nextSince;
  next.itemsAfter = page.hasMore ? page.nextAfter : '';
  next.wikiSince = snapshot.wikiSince;
  next.wikiAfter = snapshot.wikiAfter;
  next.lastSyncedAt = page.serverTime || snapshot.lastSyncedAt;
  next.items = Array.from(itemMap.values()).sort((a: SyncItem, b: SyncItem): number => {
    if (a.isPinned !== b.isPinned) return a.isPinned ? -1 : 1;
    return b.updatedAt - a.updatedAt;
  });
  next.collections = Array.from(colMap.values()).sort((a: SyncCollection, b: SyncCollection): number => {
    if (a.sortOrder !== b.sortOrder) return a.sortOrder - b.sortOrder;
    return a.name.localeCompare(b.name);
  });
  next.tags = Array.from(tagMap.values()).sort((a: SyncTag, b: SyncTag): number => a.name.localeCompare(b.name));
  next.wikiPages = Array.from(wikiMap.values()).sort((a: SyncWikiPage, b: SyncWikiPage): number => b.updatedAt - a.updatedAt);
  return next;
}

export function applyWikiPage(snapshot: SyncSnapshot, page: SyncWikiResponse): SyncSnapshot {
  const wikiMap = new Map<string, SyncWikiPage>();
  for (let i = 0; i < snapshot.wikiPages.length; i++) {
    wikiMap.set(snapshot.wikiPages[i].id, snapshot.wikiPages[i]);
  }
  const incoming = page.wikiPages || [];
  for (let i = 0; i < incoming.length; i++) {
    wikiMap.set(incoming[i].id, incoming[i]);
  }
  const next = new SyncSnapshot();
  next.version = 2;
  next.itemsSince = snapshot.itemsSince;
  next.itemsAfter = snapshot.itemsAfter;
  next.wikiSince = page.nextSince;
  next.wikiAfter = page.hasMore ? page.nextAfter : '';
  next.lastSyncedAt = page.serverTime || snapshot.lastSyncedAt;
  next.items = snapshot.items.slice();
  next.collections = snapshot.collections.slice();
  next.tags = snapshot.tags.slice();
  next.wikiPages = Array.from(wikiMap.values()).sort((a: SyncWikiPage, b: SyncWikiPage): number => b.updatedAt - a.updatedAt);
  return next;
}

function splitTerms(query: string): string[] {
  const raw = query.trim().toLowerCase().split(/\s+/);
  const terms: string[] = [];
  for (let i = 0; i < raw.length; i++) {
    if (raw[i]) terms.push(raw[i]);
  }
  return terms;
}

export function searchItems(
  items: SyncItem[],
  tags: SyncTag[],
  filter: LibraryFilter,
  nowMs: number = Date.now()
): SyncItem[] {
  const tagNameMap = new Map<string, string>();
  for (let i = 0; i < tags.length; i++) {
    tagNameMap.set(tags[i].id, tags[i].name.toLowerCase());
  }
  const terms = splitTerms(filter.query);
  const scored: Array<[number, SyncItem]> = [];

  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    if (item.deletedAt !== null) continue;
    if (filter.collectionId === '__uncategorized__') {
      if (item.collectionId) continue;
    } else if (filter.collectionId && item.collectionId !== filter.collectionId) {
      continue;
    }
    if (filter.tagId && !item.tagIds.includes(filter.tagId)) continue;
    if (filter.favoritesOnly && !item.isFavorite) continue;
    if (filter.staleOnly && !isStaleUnreviewed(item, nowMs)) continue;
    if (filter.tierFilter && sourceTierOf(item) !== filter.tierFilter) continue;

    if (terms.length === 0) {
      scored.push([0, item]);
      continue;
    }

    const title = (item.title || '').toLowerCase();
    const note = (item.userNote || '').toLowerCase();
    const summary = (item.summary || '').toLowerCase();
    const body = (item.content || '').toLowerCase();
    const tagParts: string[] = [];
    for (let t = 0; t < item.tagIds.length; t++) {
      const name = tagNameMap.get(item.tagIds[t]);
      if (name) tagParts.push(name);
    }
    const tagText = tagParts.join(' ');

    let matchedAll = true;
    let score = 0;
    for (let k = 0; k < terms.length; k++) {
      const term = terms[k];
      let termScore = 0;
      if (title.includes(term)) termScore += 10;
      if (note.includes(term)) termScore += 10;
      if (tagText.includes(term)) termScore += 5;
      if (summary.includes(term)) termScore += 3;
      if (body.includes(term)) termScore += 1;
      if (termScore === 0) {
        matchedAll = false;
        break;
      }
      score += termScore;
    }
    if (!matchedAll) continue;
    // T1 个人真知检索加权，与服务端三级信源排序保持一致
    if (sourceTierOf(item) === 'T1') score += 4;
    scored.push([score, item]);
  }

  scored.sort((a: [number, SyncItem], b: [number, SyncItem]): number => {
    if (terms.length > 0 && a[0] !== b[0]) return b[0] - a[0];
    if (a[1].isPinned !== b[1].isPinned) return a[1].isPinned ? -1 : 1;
    return b[1].updatedAt - a[1].updatedAt;
  });

  const out: SyncItem[] = [];
  for (let i = 0; i < scored.length; i++) out.push(scored[i][1]);
  return out;
}

export function searchWikiPages(pages: SyncWikiPage[], query: string): SyncWikiPage[] {
  const terms = splitTerms(query);
  if (terms.length === 0) return pages.slice();
  const scored: Array<[number, SyncWikiPage]> = [];
  for (let i = 0; i < pages.length; i++) {
    const p = pages[i];
    const title = (p.title || '').toLowerCase();
    const aliases = parseWikiAliases(p.aliasesJson).join(' ').toLowerCase();
    const summary = (p.summary || '').toLowerCase();
    const body = (p.body || '').toLowerCase();
    let ok = true;
    let score = 0;
    for (let k = 0; k < terms.length; k++) {
      const term = terms[k];
      let ts = 0;
      if (title.includes(term)) ts += 10;
      if (aliases.includes(term)) ts += 8;
      if (summary.includes(term)) ts += 4;
      if (body.includes(term)) ts += 1;
      if (ts === 0) {
        ok = false;
        break;
      }
      score += ts;
    }
    if (ok) scored.push([score, p]);
  }
  scored.sort((a: [number, SyncWikiPage], b: [number, SyncWikiPage]): number => {
    if (a[0] !== b[0]) return b[0] - a[0];
    return b[1].updatedAt - a[1].updatedAt;
  });
  const out: SyncWikiPage[] = [];
  for (let i = 0; i < scored.length; i++) out.push(scored[i][1]);
  return out;
}
