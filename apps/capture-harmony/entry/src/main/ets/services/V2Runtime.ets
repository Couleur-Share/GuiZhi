import { common } from '@kit.AbilityKit';
import { DraftQueue } from '../core/DraftQueue';
import { CaptureMode, Draft } from '../core/Protocol';
import { LocalStore } from './LocalStore';
import { ServerCredentialStore } from './ServerCredentialStore';
import {
  ClientPayloadResponse,
  ImportEnqueueInput,
  ItemUpdatePatch,
  ServerClient
} from './ServerClient';
import { SyncCachePort, SyncCacheStore } from './SyncCacheStore';
import { MediaCacheStore } from './MediaCacheStore';
import { AuthMeResult, ServerConnection } from '../v2/ServerProtocol';
import {
  SyncItem,
  SyncSnapshot,
  applyItemsPage,
  applyWikiPage,
  countItemsPageChanges,
  countWikiPageChanges,
  countWikiTombstoneRemovals,
  hasLegacyMissingWikiSources,
  serverSupportsWikiSources
} from '../v2/SyncModel';
import { ClientPayloadRequest, splitMixedInput } from '../v2/ClientCaptureRouter';
import {
  AskMode,
  AskResponse,
  AskTurn,
  ServerImportPage,
  ThemedReadingResponse,
  buildAskRequestBody,
  hasThemedReadingContent
} from '../v2/AskModel';

export class SyncProgress {
  itemsSynced: number = 0;
  wikiSynced: number = 0;
  stage: string = '';
}

export class SubmitDraftOutcome {
  kind: string = ''; // 'note' | 'import'
  count: number = 0;
  summary: string = '';
}

export class V2Runtime {
  private static opening: Promise<V2Runtime> | undefined;
  connection: ServerConnection | undefined;
  client: ServerClient | undefined;
  snapshot: SyncSnapshot;
  readonly vault: ServerCredentialStore;
  readonly cache: SyncCachePort;
  readonly queue: DraftQueue;
  mediaCache: MediaCacheStore | undefined;

  constructor(queue: DraftQueue, cache: SyncCachePort, vault: ServerCredentialStore, mediaCache?: MediaCacheStore) {
    this.queue = queue;
    this.cache = cache;
    this.vault = vault;
    this.mediaCache = mediaCache;
    this.snapshot = cache.load();
  }

  static open(context: common.Context): Promise<V2Runtime> {
    if (!V2Runtime.opening) {
      V2Runtime.opening = V2Runtime.create(context).catch((error: Error) => {
        V2Runtime.opening = undefined;
        throw error;
      });
    }
    return V2Runtime.opening;
  }

  private static async create(context: common.Context): Promise<V2Runtime> {
    const store = await LocalStore.open(context);
    const queue = new DraftQueue(store, await store.load());
    const cache = new SyncCacheStore(context);
    const mediaCache = new MediaCacheStore(context);
    const vault = new ServerCredentialStore();
    const runtime = new V2Runtime(queue, cache, vault, mediaCache);
    runtime.connection = await vault.load();
    if (runtime.connection) {
      runtime.client = new ServerClient(runtime.connection);
    }
    return runtime;
  }

  async connect(candidate: ServerConnection): Promise<AuthMeResult> {
    const probe = new ServerClient(candidate);
    const me = await probe.checkAuth();
    if (!me.authenticated) {
      throw new Error('服务端未通过身份验证，请检查访问令牌');
    }
    const saved = new ServerConnection();
    saved.origin = candidate.origin;
    saved.token = candidate.token;
    saved.deviceName = candidate.deviceName || '我的鸿蒙手机';
    saved.deviceId = me.deviceId || candidate.deviceId || '';
    await this.vault.save(saved);
    if (this.connection && this.connection.origin !== saved.origin) {
      this.cache.clear();
      this.snapshot = new SyncSnapshot();
    }
    this.connection = saved;
    this.client = probe;
    return me;
  }

  // 本机离线缓存总字节数：同步快照 + 媒体缓存。
  cacheBytes(): number {
    return (this.cache.byteSize ? this.cache.byteSize() : 0) + (this.mediaCache ? this.mediaCache.byteSize() : 0);
  }

  async checkConnection(): Promise<AuthMeResult> {
    if (!this.client) throw new Error('尚未连接归知服务端');
    return this.client.checkAuth();
  }

  async disconnect(clearCache: boolean = true): Promise<void> {
    this.client?.cancelAll();
    await this.vault.clear();
    this.connection = undefined;
    this.client = undefined;
    if (clearCache) {
      this.cache.clear();
      this.mediaCache?.clear();
      this.snapshot = new SyncSnapshot();
    }
  }

  async syncAll(onProgress: (p: SyncProgress) => void = () => {}): Promise<SyncSnapshot> {
    if (!this.client) throw new Error('请先连接归知服务端');
    const prog = new SyncProgress();
    let current = this.snapshot;
    let guard = 0;

    prog.stage = '正在同步知识库…';
    onProgress(prog);
    while (guard < 50) {
      guard++;
      const page = await this.client.syncItemsPage(current.itemsSince, current.itemsAfter, 200);
      const itemChanges = countItemsPageChanges(current, page);
      const wikiTombstones = countWikiTombstoneRemovals(current, page);
      current = applyItemsPage(current, page);
      prog.itemsSynced += itemChanges;
      prog.wikiSynced += wikiTombstones;
      onProgress(prog);
      if (!page.hasMore) break;
    }

    guard = 0;
    prog.stage = '正在同步 Wiki…';
    onProgress(prog);
    // 服务端升级后一次性回补历史词条的 sourceItemIds：本地缓存仍有缺字段的旧协议词条，
    // 而服务端已返回来源字段时，把游标归零全量重拉；旧服务端不会重复回拉。
    let backfilledWikiSources = false;
    while (guard < 50) {
      guard++;
      const wpage = await this.client.syncWikiPage(current.wikiSince, current.wikiAfter, 200);
      if (!backfilledWikiSources && current.wikiSince > 0 && hasLegacyMissingWikiSources(current.wikiPages)) {
        let upgraded = serverSupportsWikiSources(wpage);
        if (!upgraded && (wpage.wikiPages || []).length === 0) {
          // 边界词条已被删除导致增量页为空：用 1 条探测判断服务端是否已升级。
          const probe = await this.client.syncWikiPage(0, '', 1);
          upgraded = serverSupportsWikiSources(probe);
        }
        backfilledWikiSources = true;
        if (upgraded) {
          current.wikiSince = 0;
          current.wikiAfter = '';
          continue;
        }
      }
      const wikiChanges = countWikiPageChanges(current, wpage);
      current = applyWikiPage(current, wpage);
      prog.wikiSynced += wikiChanges;
      onProgress(prog);
      if (!wpage.hasMore) break;
    }

    this.snapshot = current;
    this.cache.save(current);
    return current;
  }

  async submitDraft(draft: Draft): Promise<SubmitDraftOutcome> {
    if (!this.client) throw new Error('请先连接归知服务端');
    const split = splitMixedInput(draft.input, draft.mode as CaptureMode);
    const outcome = new SubmitDraftOutcome();

    if (split.urls.length === 0) {
      const text = split.textOnly || draft.input.trim();
      const firstLine = text.split('\n')[0].trim().slice(0, 60) || '手机随手记';
      const created = await this.client.createManualNote({
        title: firstLine,
        content: text,
        sourceOrigin: 'manual'
      });
      this.upsertLocalItem(created);
      outcome.kind = 'note';
      outcome.count = 1;
      outcome.summary = '已保存为个人笔记';
    } else {
      const inputs: ImportEnqueueInput[] = [];
      for (let i = 0; i < split.urls.length; i++) {
        const entry: ImportEnqueueInput = {
          kind: 'url',
          input: split.urls[i]
        };
        if (split.userNote) entry.userNote = split.userNote;
        inputs.push(entry);
      }
      await this.client.enqueueImport(inputs);
      outcome.kind = 'import';
      outcome.count = inputs.length;
      outcome.summary = split.userNote
        ? `已提交 ${inputs.length} 个链接（保留个人批注）`
        : `已提交 ${inputs.length} 个链接到服务端队列`;
    }

    await this.queue.remove(draft.requestId);
    return outcome;
  }

  async submitClientPayload(payload: ClientPayloadRequest, draftId: string = ''): Promise<ClientPayloadResponse> {
    if (!this.client) throw new Error('请先连接归知服务端');
    const res = await this.client.submitClientPayload(payload);
    if (draftId) {
      try { await this.queue.remove(draftId); } catch {}
    }
    return res;
  }

  async updateItem(id: string, patch: ItemUpdatePatch): Promise<SyncItem> {
    if (!this.client) throw new Error('请先连接归知服务端');
    const updated = await this.client.updateItem(id, patch);
    this.upsertLocalItem(updated);
    return updated;
  }

  async moveItemToTrash(id: string): Promise<void> {
    if (!this.client) throw new Error('请先连接归知服务端');
    await this.client.moveToTrash(id);
    this.removeLocalItem(id);
  }

  async ask(mode: AskMode, question: string, itemId: string, turns: AskTurn[]): Promise<AskResponse> {
    if (!this.client) throw new Error('请先连接归知服务端');
    const body = buildAskRequestBody(mode, question, itemId, turns);
    return this.client.ask(body);
  }

  async listImports(pageSize: number = 8): Promise<ServerImportPage> {
    if (!this.client) throw new Error('请先连接归知服务端');
    return this.client.listImports(pageSize);
  }

  async retryImport(taskId: string): Promise<void> {
    if (!this.client) throw new Error('请先连接归知服务端');
    await this.client.retryImport(taskId);
  }

  // 按需读取已生成的 AI 重构阅读页（兼容 v1/v2 document 与 v3 page.design；优先正文，其次讨论总结；不触发新生成或计费）
  async fetchThemedReadingHtml(itemId: string): Promise<ThemedReadingResponse> {
    if (!this.client) throw new Error('请先连接归知服务端');
    const bodyRes = await this.client.getThemedReading(itemId, 'body');
    if (hasThemedReadingContent(bodyRes)) return bodyRes;
    try {
      const sumRes = await this.client.getThemedReading(itemId, 'summary');
      if (hasThemedReadingContent(sumRes)) return sumRes;
    } catch {
      // 非论坛条目没有 summary 来源时忽略，回退 bodyRes
    }
    return bodyRes;
  }

  private upsertLocalItem(item: SyncItem): void {
    const items = this.snapshot.items.filter((x: SyncItem): boolean => x.id !== item.id);
    items.unshift(item);
    items.sort((a: SyncItem, b: SyncItem): number => {
      if (a.isPinned !== b.isPinned) return a.isPinned ? -1 : 1;
      return b.updatedAt - a.updatedAt;
    });
    const next = new SyncSnapshot();
    next.version = 2;
    next.itemsSince = this.snapshot.itemsSince;
    next.itemsAfter = this.snapshot.itemsAfter;
    next.wikiSince = this.snapshot.wikiSince;
    next.wikiAfter = this.snapshot.wikiAfter;
    next.lastSyncedAt = this.snapshot.lastSyncedAt;
    next.items = items;
    next.collections = this.snapshot.collections.slice();
    next.tags = this.snapshot.tags.slice();
    next.wikiPages = this.snapshot.wikiPages.slice();
    this.snapshot = next;
    try { this.cache.save(next); } catch {}
  }

  private removeLocalItem(id: string): void {
    const next = new SyncSnapshot();
    next.version = 2;
    next.itemsSince = this.snapshot.itemsSince;
    next.itemsAfter = this.snapshot.itemsAfter;
    next.wikiSince = this.snapshot.wikiSince;
    next.wikiAfter = this.snapshot.wikiAfter;
    next.lastSyncedAt = this.snapshot.lastSyncedAt;
    next.items = this.snapshot.items.filter((x: SyncItem): boolean => x.id !== id);
    next.collections = this.snapshot.collections.slice();
    next.tags = this.snapshot.tags.slice();
    next.wikiPages = this.snapshot.wikiPages.slice();
    this.snapshot = next;
    try { this.cache.save(next); } catch {}
  }
}
