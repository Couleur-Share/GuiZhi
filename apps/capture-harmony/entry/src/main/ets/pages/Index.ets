import { common } from '@kit.AbilityKit';
import { util } from '@kit.ArkTS';
import { pasteboard } from '@kit.BasicServicesKit';
import { scanBarcode, scanCore } from '@kit.ScanKit';
import { KeyboardAvoidMode, SymbolGlyphModifier } from '@kit.ArkUI';
import { PageHeader } from '../components/PageHeader';
import { SecondaryAction } from '../components/Actions';
import { AskSheet } from '../components/AskSheet';
import { CaptureEditor } from '../components/CaptureEditor';
import { CaptureV2Tab } from '../components/CaptureV2Tab';
import { ClientCaptureSheet } from '../components/ClientCaptureSheet';
import { ItemDetailView } from '../components/ItemDetailView';
import { LibraryTab } from '../components/LibraryTab';
import { NoticeToast } from '../components/NoticeToast';
import { SelectionBar } from '../components/SelectionBar';
import { ServerConnectSheet } from '../components/ServerConnectSheet';
import { SettingsPage } from '../components/SettingsPage';
import { UndoBar } from '../components/UndoBar';
import { WikiTab } from '../components/WikiTab';
import { AppPreferences, AppPreferencesStore, applyColorMode } from '../services/AppPreferences';
import { CaptureTabsAppearance, panelMaterial } from '../services/ImmersiveAppearance';
import { hapticSuccess, hapticTap } from '../services/Haptics';
import { animateInterface, revealTransition, motionDuration } from '../services/InterfaceMotion';
import { CONTENT_END_OFFSET, CONTENT_END_OFFSET_SELECTING, CONTENT_END_OFFSET_UNDO, CONTENT_MAX_WIDTH } from '../services/Layout';
import { HoldingHandObserver, HoldingHandState } from '../services/HoldingHandObserver';
import { ItemUpdatePatch } from '../services/ServerClient';
import { ThemePalette, themePalette } from '../services/ThemePalette';
import { SyncProgress, V2Runtime } from '../services/V2Runtime';
import { EditorAutosave } from '../core/EditorAutosave';
import { pasteInto } from '../core/EditorPaste';
import { MAX_ITEMS, parseCapture, splitUrlChunks } from '../core/CaptureParser';
import { DeleteFailure, DeleteHooks, PendingDeletes } from '../core/PendingDelete';
import { CaptureMode, Draft } from '../core/Protocol';
import { allSelected, keepExisting, toggleId } from '../core/Selection';
import { SendingEntry, sendingBegin, sendingEnd, sendingFind, sendingTick } from '../core/SendingState';
import { ServerConnection, normalizeServerOrigin, parseServerPairingCode, validateBearerToken } from '../v2/ServerProtocol';
import { SyncCollection, SyncItem, SyncTag, SyncWikiPage, formatSyncNotice, resolveWikiLink } from '../v2/SyncModel';
import { ClientPayloadRequest, HighRiskCaptureTarget, findMustClientCaptureTarget } from '../v2/ClientCaptureRouter';
import { AskCitation, AskMode, AskTurn, ServerImportTask, ThemedReadingResponse } from '../v2/AskModel';

@Entry
@Component
struct Index {
  @Provide('capturePalette') palette: ThemePalette = themePalette('blue');
  @State ready: boolean = false;
  @State busy: boolean = false;
  @State syncing: boolean = false;
  @State syncStatus: string = '';
  @State connected: boolean = false;
  @State origin: string = '';
  @State authToken: string = '';
  @State deviceName: string = '我的鸿蒙手机';
  @State deviceId: string = '';
  @State serverVersion: string = '';
  @State lastSyncedAt: number = 0;
  @State cacheBytes: number = 0;

  // 知识库与 Wiki 离线数据快照
  @State items: SyncItem[] = [];
  @State collections: SyncCollection[] = [];
  @State tags: SyncTag[] = [];
  @State wikiPages: SyncWikiPage[] = [];
  @State activeItem: SyncItem | null = null;
  @State activeWikiPage: SyncWikiPage | null = null;
  @State wikiBackStack: SyncWikiPage[] = [];
  @State wikiReturnItem: SyncItem | null = null;
  @State itemSaving: boolean = false;
  @State importTasks: ServerImportTask[] = [];
  @State importsLoading: boolean = false;
  @State importsError: string = '';

  // 收集与草稿状态
  @State input: string = '';
  @State mode: CaptureMode = 'auto';
  @State drafts: Draft[] = [];
  @State sendings: SendingEntry[] = [];
  @State batchDone: number = 0;
  @State batchTotal: number = 0;
  @State selecting: boolean = false;
  @State selectedIds: string[] = [];
  @State hiddenIds: string[] = [];
  @State undoMessage: string = '';

  // 导航与弹窗状态
  @State selectedTab: number = 0;
  @State showEditor: boolean = false;
  @State showConnect: boolean = false;
  @State showClientCapture: boolean = false;
  @State showAsk: boolean = false;
  @State askMode: AskMode = 'knowledge';
  @State askItemId: string = '';
  @State askArticleTitle: string = '';
  @State askTurns: AskTurn[] = [];
  @State askBusy: boolean = false;
  @State clientCaptureUrl: string = '';
  @State clientCaptureNote: string = '';
  @State clientCaptureDraftId: string = '';
  @State clientCaptureAutoSubmit: boolean = false;
  @State clientCaptureSubmitting: boolean = false;

  @State editorSaving: boolean = false;
  @State editorError: string = '';
  @State error: string = '';
  @State notice: string = '';
  @State connectMessage: string = '';
  @State connectError: string = '';

  @State settings: AppPreferences = new AppPreferences();
  @State settingsReady: boolean = false;
  @State holdingSide: string = 'right';
  @State holdingMessage: string = '等待握持识别';
  @State settingsDetail: boolean = false;

  @StorageLink('captureSafeTop') safeTop: number = 0;
  @StorageLink('captureSafeBottom') safeBottom: number = 0;
  @StorageLink('captureSafeLeft') safeLeft: number = 0;
  @StorageLink('captureSafeRight') safeRight: number = 0;
  @StorageLink('captureKeyboardVisible') keyboardVisible: boolean = false;
  @StorageLink('captureForeground') @Watch('foregroundChanged') foreground: boolean = false;
  @StorageLink('captureRevision') @Watch('reloadDrafts') revision: number = 0;
  @StorageLink('captureShared') @Watch('autoSendShared') sharedId: string = '';
  @StorageLink('captureError') incomingError: string = '';
  @StorageLink('captureNotice') @Watch('consumeIncomingNotice') incomingNotice: string = '';

  private runtime: V2Runtime | undefined;
  private settingsStore: AppPreferencesStore | undefined;
  private tabsController: TabsController = new TabsController();
  private sendTimer: number = -1;
  private noticeTimer: number = -1;
  private importPollTimer: number = -1;
  private importPollCount: number = 0;
  private hadActiveImports: boolean = false;
  private handledShareId: string = '';
  private visible: boolean = true;

  private holdingObserver: HoldingHandObserver = new HoldingHandObserver((state: HoldingHandState) => {
    this.animate(() => { this.holdingSide = state.side; this.holdingMessage = state.message; });
  });

  private autosave: EditorAutosave = new EditorAutosave(
    (text: string, mode: CaptureMode): Promise<void> => this.runtime ? this.runtime.queue.edit(text, mode) : Promise.resolve(),
    (action: () => void, delay: number): number => setTimeout(action, delay),
    (id: number): void => { clearTimeout(id); },
    (saving: boolean, error: string): void => { this.editorSaving = saving; this.editorError = error; }
  );

  private pendingDeletes: PendingDeletes = new PendingDeletes(
    (ids: string[]): Promise<DeleteFailure[]> => this.commitDeletes(ids),
    this.deleteHooks(),
    (action: () => void, delay: number): number => setTimeout(action, delay),
    (id: number): void => { clearTimeout(id); }
  );

  aboutToAppear(): void {
    const ui = this.getUIContext();
    ui.setKeyboardAvoidMode(KeyboardAvoidMode.RESIZE);
    try {
      ui.getFocusController().setAutoFocusTransfer(false);
    } catch {}
    this.consumeIncomingNotice();
    this.initialize();
  }

  aboutToDisappear(): void {
    this.visible = false;
    this.holdingObserver.stop();
    if (this.sendTimer !== -1) { clearInterval(this.sendTimer); this.sendTimer = -1; }
    if (this.noticeTimer !== -1) { clearTimeout(this.noticeTimer); this.noticeTimer = -1; }
    this.clearImportPoll();
    this.autosave.flush().catch(() => {});
    this.pendingDeletes.flush().catch(() => {});
  }

  onPageShow(): void { this.visible = true; this.syncHolding(); this.consumeIncomingNotice(); }

  onPageHide(): void {
    this.visible = false;
    this.holdingObserver.stop();
    this.clearImportPoll();
    this.autosave.flush().catch(() => {});
    this.pendingDeletes.flush().catch(() => {});
  }

  onBackPress(): boolean {
    if (this.activeItem !== null) { this.dismissFocus(); this.activeItem = null; return true; }
    if (this.activeWikiPage !== null) { this.navigateBackFromWiki(); return true; }
    if (this.selecting) { this.exitSelection(); return true; }
    return false;
  }

  private animate(change: () => void): void {
    animateInterface(this.getUIContext(), this.settings, change);
  }

  private syncHolding(): void {
    if (this.settingsReady && this.settings.handedness && this.visible && this.foreground) {
      this.holdingObserver.start();
    } else {
      this.holdingObserver.stop();
      this.animate(() => { this.holdingSide = 'right'; });
    }
  }

  private foregroundChanged(): void {
    this.syncHolding();
    if (this.foreground) {
      this.autoSendShared();
      return;
    }
    this.autosave.flush().catch(() => {});
    this.pendingDeletes.flush().catch(() => {});
  }

  private async initialize(): Promise<void> {
    this.error = '';
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      this.runtime = await V2Runtime.open(ctx);
      this.applyRuntimeState();
      this.ready = true;
      await this.loadSettings();
      if (this.connected) {
        this.syncLibrary(true).catch(() => {});
      }
      this.autoSendShared();
    } catch (err) {
      this.error = (err as Error).message || '初始化失败，请重试';
    }
  }

  private applyRuntimeState(): void {
    if (!this.runtime) return;
    const snap = this.runtime.queue.snapshot();
    this.input = snap.editor;
    this.mode = snap.mode;
    this.drafts = snap.drafts;
    this.selectedIds = keepExisting(this.selectedIds, this.visibleIds());
    if (this.selectedIds.length === 0) this.selecting = false;

    this.connected = this.runtime.connection !== undefined;
    this.origin = this.runtime.connection ? this.runtime.connection.origin : '';
    this.authToken = this.runtime.connection ? this.runtime.connection.token : '';
    this.deviceName = this.runtime.connection ? (this.runtime.connection.deviceName || '我的鸿蒙手机') : '我的鸿蒙手机';
    this.deviceId = this.runtime.connection ? this.runtime.connection.deviceId : '';

    const data = this.runtime.snapshot;
    this.items = data.items.slice();
    this.collections = data.collections.slice();
    this.tags = data.tags.slice();
    this.wikiPages = data.wikiPages.slice();
    this.lastSyncedAt = data.lastSyncedAt;
    this.cacheBytes = this.runtime.cacheBytes();
    if (this.activeItem !== null) {
      const id = this.activeItem.id;
      const found = this.items.find((x: SyncItem): boolean => x.id === id) || null;
      this.activeItem = found;
    }
    if (this.activeWikiPage !== null) {
      const wid = this.activeWikiPage.id;
      this.activeWikiPage = this.wikiPages.find((p: SyncWikiPage): boolean => p.id === wid) || null;
    }
    if (this.wikiReturnItem !== null) {
      const rid = this.wikiReturnItem.id;
      this.wikiReturnItem = this.items.find((x: SyncItem): boolean => x.id === rid) || null;
    }
  }

  private async loadSettings(): Promise<void> {
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      this.settingsStore = await AppPreferencesStore.open(ctx);
      this.settings = await this.settingsStore.load();
      this.palette = themePalette(this.settings.themeColor);
      applyColorMode(ctx, this.settings);
      this.settingsReady = true;
      this.syncHolding();
    } catch {
      this.settingsReady = true;
    }
  }

  private async updateSettings(next: AppPreferences): Promise<void> {
    if (!this.settingsStore) return;
    await this.settingsStore.save(next);
    const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
    this.settings = next;
    this.palette = themePalette(next.themeColor);
    applyColorMode(ctx, next);
    this.syncHolding();
  }

  private async resetSettings(): Promise<void> {
    const fresh = new AppPreferences();
    await this.updateSettings(fresh);
    this.showNotice('已恢复默认外观与偏好');
  }

  private async reloadDrafts(): Promise<void> {
    if (!this.runtime) return;
    const snap = this.runtime.queue.snapshot();
    this.drafts = snap.drafts;
    this.selectedIds = keepExisting(this.selectedIds, this.visibleIds());
  }

  // ---- M2-1: 服务端连接与鉴权 ----

  private async scanConnectQr(): Promise<void> {
    this.connectError = '';
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      const result = await scanBarcode.startScanForResult(ctx, {
        scanTypes: [scanCore.ScanType.QR_CODE],
        enableMultiMode: false,
        enableAlbum: true
      });
      await this.connectByCode(result.originalValue);
    } catch (err) {
      this.connectError = (err as Error).message || '扫码取消或失败';
    }
  }

  private async connectByCode(code: string): Promise<void> {
    this.connectError = '';
    this.connectMessage = '';
    this.busy = true;
    try {
      const parsed = parseServerPairingCode(code);
      await this.performConnect(parsed);
    } catch (err) {
      this.connectError = (err as Error).message || '连接失败';
    } finally {
      this.busy = false;
    }
  }

  private async connectManual(rawOrigin: string, rawToken: string, rawName: string): Promise<void> {
    this.connectError = '';
    this.connectMessage = '';
    this.busy = true;
    try {
      const conn = new ServerConnection();
      conn.origin = normalizeServerOrigin(rawOrigin);
      conn.token = validateBearerToken(rawToken);
      conn.deviceName = rawName.trim().slice(0, 60) || '我的鸿蒙手机';
      await this.performConnect(conn);
    } catch (err) {
      this.connectError = (err as Error).message || '连接失败';
    } finally {
      this.busy = false;
    }
  }

  private async performConnect(conn: ServerConnection): Promise<void> {
    if (!this.runtime) throw new Error('运行时未就绪');
    const me = await this.runtime.connect(conn);
    this.serverVersion = me.version || '';
    this.applyRuntimeState();
    this.connectMessage = `已连接到 ${conn.origin}，正在同步知识库…`;
    await this.syncLibrary(false);
    const summary = `已连接并同步 ${this.items.length} 条知识 · ${this.wikiPages.length} 页 Wiki`;
    this.connectMessage = summary;
    hapticSuccess(this.settings);
    // 首次连接并同步完成后自动收起面板，让用户直接进入同步好的知识库；若同步阶段出错则保留面板以便重试。
    if (!this.connectError) {
      this.showConnect = false;
      this.dismissFocus();
      if (this.selectedTab === 3 && this.items.length > 0) {
        this.selectedTab = 0;
        this.tabsController.changeIndex(0);
      }
      this.showNotice(summary);
    }
  }

  private async checkServerHealth(): Promise<void> {
    if (!this.runtime) return;
    this.connectError = '';
    this.connectMessage = '';
    this.busy = true;
    try {
      const me = await this.runtime.checkConnection();
      this.serverVersion = me.version || '';
      this.connectMessage = `连接正常 · 服务端 ${this.serverVersion || '已就绪'}`;
    } catch (err) {
      this.connectError = (err as Error).message || '连通性检查失败';
    } finally {
      this.busy = false;
    }
  }

  private async disconnectServer(clearCache: boolean): Promise<void> {
    if (!this.runtime) return;
    this.busy = true;
    this.connectError = '';
    this.clearImportPoll();
    this.hadActiveImports = false;
    try {
      await this.runtime.disconnect(clearCache);
      if (clearCache) {
        this.activeItem = null;
        this.activeWikiPage = null;
        this.clearWikiHistory();
      }
      this.importTasks = [];
      this.serverVersion = '';
      this.applyRuntimeState();
      this.connectMessage = clearCache ? '已断开连接并清空离线缓存' : '已清除凭证，离线缓存已保留';
    } catch (err) {
      this.connectError = (err as Error).message || '断开连接失败';
    } finally {
      this.busy = false;
    }
  }

  // ---- M2-2: 增量同步与条目整理 ----

  private async syncLibrary(silent: boolean = false): Promise<void> {
    if (!this.runtime || !this.connected || this.syncing) return;
    const prevItems = this.items.length;
    const prevWiki = this.wikiPages.length;
    const hadCache = this.lastSyncedAt > 0 || prevItems > 0 || prevWiki > 0;
    let itemsDelta = 0;
    let wikiDelta = 0;
    this.syncing = true;
    if (!silent && !this.showConnect) this.error = '';
    if (this.showConnect) this.connectError = '';
    this.syncStatus = '正在同步…';
    try {
      await this.runtime.syncAll((p: SyncProgress) => {
        itemsDelta = p.itemsSynced;
        wikiDelta = p.wikiSynced;
        this.syncStatus = `${p.stage}（条目 ${p.itemsSynced} · Wiki ${p.wikiSynced}）`;
      });
      this.applyRuntimeState();
      const summary = formatSyncNotice(
        hadCache,
        itemsDelta,
        wikiDelta,
        prevItems,
        prevWiki,
        this.items.length,
        this.wikiPages.length
      );
      if (this.showConnect) {
        this.connectMessage = summary;
      } else if (!silent) {
        this.showNotice(summary);
      }
    } catch (err) {
      const msg = (err as Error).message || '同步失败';
      if (!silent && !this.showConnect) this.error = msg;
      this.connectError = msg;
    } finally {
      this.syncing = false;
      this.syncStatus = '';
    }
  }

  private async updateItemFromDetail(id: string, patch: ItemUpdatePatch): Promise<void> {
    if (!this.runtime) throw new Error('运行时未就绪');
    this.itemSaving = true;
    try {
      const updated = await this.runtime.updateItem(id, patch);
      this.applyRuntimeState();
      this.activeItem = updated;
    } finally {
      this.itemSaving = false;
    }
  }

  private async moveItemToTrashFromDetail(id: string): Promise<void> {
    if (!this.runtime) throw new Error('运行时未就绪');
    this.itemSaving = true;
    try {
      await this.runtime.moveItemToTrash(id);
      this.activeItem = null;
      if (this.wikiReturnItem !== null && this.wikiReturnItem.id === id) {
        this.wikiReturnItem = null;
      }
      this.applyRuntimeState();
      this.showNotice('已移入服务端回收站');
    } finally {
      this.itemSaving = false;
    }
  }

  private clearWikiHistory(): void { this.wikiBackStack = []; this.wikiReturnItem = null; }

  private wikiBackLabel(): string {
    if (this.wikiBackStack.length > 0) return this.wikiBackStack[this.wikiBackStack.length - 1].title || '上一词条';
    if (this.wikiReturnItem !== null) return this.wikiReturnItem.title || '原条目';
    return '';
  }

  private switchTab(index: number): void {
    if (this.selectedTab !== index) {
      this.selectedTab = index;
      this.tabsController.changeIndex(index);
    }
  }

  private openWikiLinkTarget(target: string): void {
    const found = resolveWikiLink(this.wikiPages, target);
    if (!found) {
      this.showNotice(`暂未同步词条「${target.split('|')[0].split('#')[0].trim() || target}」`);
      return;
    }
    this.dismissFocus();
    if (this.activeItem !== null) {
      this.wikiReturnItem = this.activeItem;
      this.wikiBackStack = [];
      this.activeItem = null;
      this.switchTab(2);
      this.activeWikiPage = found;
      return;
    }
    if (this.activeWikiPage !== null && this.activeWikiPage.id !== found.id) {
      const nextStack = this.wikiBackStack.slice();
      if (nextStack.length >= 12) nextStack.shift();
      nextStack.push(this.activeWikiPage);
      this.wikiBackStack = nextStack;
    }
    this.switchTab(2);
    this.activeWikiPage = found;
  }

  // Wiki 阅读页点击「来源条目」：保留 activeWikiPage，条目详情返回后自然回到该词条。
  private openWikiSourceItem(itemId: string): void {
    const found = this.items.find((it: SyncItem): boolean => it.id === itemId);
    if (!found) { this.showNotice('该来源条目尚未同步到本机，请下拉刷新'); return; }
    this.dismissFocus();
    this.activeItem = found;
  }

  private navigateBackFromWiki(): void {
    this.dismissFocus();
    if (this.wikiBackStack.length > 0) {
      const nextStack = this.wikiBackStack.slice();
      this.activeWikiPage = nextStack.pop() || null;
      this.wikiBackStack = nextStack;
      return;
    }
    if (this.wikiReturnItem !== null) {
      const backItem = this.wikiReturnItem;
      this.wikiReturnItem = null;
      this.activeWikiPage = null;
      this.switchTab(0);
      this.activeItem = backItem;
      return;
    }
    this.activeWikiPage = null;
  }

  private async clearLocalCache(): Promise<void> {
    if (!this.runtime) return;
    this.runtime.cache.clear();
    this.runtime.mediaCache?.clear();
    this.runtime.snapshot = this.runtime.cache.load();
    this.activeItem = null;
    this.activeWikiPage = null;
    this.clearWikiHistory();
    this.applyRuntimeState();
    this.showNotice('本机离线缓存（含图片）已清空');
  }

  // ---- M2-4: 草稿编辑、直连发送、端侧抓取与批量管理 ----

  private closeAllSheets(): void {
    this.showEditor = false;
    this.showConnect = false;
    this.showClientCapture = false;
    this.showAsk = false;
  }

  private openEditor(): void {
    this.closeAllSheets();
    this.editorError = '';
    if (!this.input.trim()) this.mode = this.settings.defaultMode;
    this.showEditor = true;
  }

  private async closeEditor(): Promise<void> {
    try {
      await this.autosave.flush();
      this.showEditor = false;
    } catch (err) {
      this.editorError = (err as Error).message || '草稿保存失败，请重试';
    }
  }

  private persistEditor(): void {
    this.autosave.schedule(this.input, this.mode);
  }

  // 收集页「粘贴」安全控件：剪贴板文字接入草稿并直接打开编辑器；无法粘贴的原因显示在编辑器内。
  private quickPasteToEditor(clipText: string): void {
    const outcome = pasteInto(this.input, clipText);
    if (outcome.changed) { this.input = outcome.text; this.persistEditor(); }
    this.openEditor();
    this.editorError = outcome.message;
  }

  private async saveDraft(): Promise<Draft | undefined> {
    if (!this.runtime) return undefined;
    await this.autosave.flush();
    await this.runtime.queue.edit(this.input, this.mode);
    const id = util.generateRandomUUID(true);
    await this.runtime.queue.enqueue(id);
    this.input = '';
    this.mode = this.settings.defaultMode;
    this.showEditor = false;
    this.applyRuntimeState();
    this.showNotice('已保存到草稿箱');
    return this.drafts.find((d: Draft): boolean => d.requestId === id);
  }

  private async saveAndSend(): Promise<void> {
    const saved = await this.saveDraft();
    if (saved && this.connected) {
      this.sendDraft(saved).catch(() => {});
    }
  }

  private async captureFromEditor(url: string, note: string): Promise<void> {
    if (!this.connected) {
      await this.closeEditor();
      this.openConnectSheet();
      return;
    }
    const saved = await this.saveDraft();
    this.openClientCapture(url, note, saved ? saved.requestId : '', true);
  }

  private async saveSplit(): Promise<void> {
    if (!this.runtime) return;
    const parsed = parseCapture(this.input, this.mode);
    if (parsed.urls.length <= MAX_ITEMS) {
      this.editorError = '当前链接数量未超过单条上限，直接保存即可';
      return;
    }
    await this.autosave.flush();
    const chunks = splitUrlChunks(parsed.urls, MAX_ITEMS);
    const ids: string[] = [];
    const texts: string[] = [];
    for (let i = 0; i < chunks.length; i++) {
      ids.push(util.generateRandomUUID(true));
      texts.push(chunks[i].join('\n'));
    }
    await this.runtime.queue.enqueueMany(ids, texts, 'urls');
    this.input = '';
    this.mode = this.settings.defaultMode;
    this.showEditor = false;
    this.applyRuntimeState();
    this.showNotice(`已拆分为 ${chunks.length} 条草稿保存`);
  }

  private ensureSendTimer(): void {
    if (this.sendTimer !== -1) return;
    this.sendTimer = setInterval(() => {
      if (this.sendings.length === 0) {
        clearInterval(this.sendTimer);
        this.sendTimer = -1;
        return;
      }
      this.sendings = sendingTick(this.sendings, Date.now());
    }, 1000);
  }

  // allowClientSheet=false 用于批量发送：命中抖音 / 小红书的草稿不盲抓服务端，由调用方统一收口。
  private async sendDraft(draft: Draft, allowClientSheet: boolean = true): Promise<boolean> {
    if (!this.runtime || !this.connected) {
      this.openConnectSheet();
      return false;
    }
    // 抖音 / 小红书服务端无内置浏览器：直接切入应用内抓取，草稿在回传成功后才移除。
    const clientTarget: HighRiskCaptureTarget | null = findMustClientCaptureTarget(draft.input, draft.mode);
    if (clientTarget !== null) {
      if (!allowClientSheet) return false;
      if (this.showClientCapture || this.clientCaptureSubmitting) return false;
      this.openClientCapture(clientTarget.url, clientTarget.userNote, draft.requestId, true);
      return true;
    }
    if (sendingFind(this.sendings, draft.requestId) !== undefined) return false;
    this.sendings = sendingBegin(this.sendings, draft.requestId, Date.now());
    this.ensureSendTimer();
    this.error = '';
    try {
      const outcome = await this.runtime.submitDraft(draft);
      this.applyRuntimeState();
      this.showNotice(outcome.summary);
      hapticSuccess(this.settings);
      this.refreshImports().catch(() => {});
      return true;
    } catch (err) {
      const msg = (err as Error).message || '发送失败，草稿已保留';
      this.error = msg;
      this.applyRuntimeState();
      return false;
    } finally {
      this.sendings = sendingEnd(this.sendings, draft.requestId);
    }
  }

  private async sendAll(): Promise<void> {
    if (!this.connected || this.batchTotal > 0) return;
    const list = this.visibleDrafts().slice().reverse();
    if (list.length === 0) return;
    this.batchDone = 0;
    this.batchTotal = list.length;
    let okCount = 0;
    let failCount = 0;
    const deferred: Draft[] = [];
    try {
      for (let i = 0; i < list.length; i++) {
        if (findMustClientCaptureTarget(list[i].input, list[i].mode) !== null) {
          deferred.push(list[i]); // 抖音 / 小红书需应用内抓取，批量中跳过
          this.batchDone = i + 1;
          continue;
        }
        const ok = await this.sendDraft(list[i], false);
        this.batchDone = i + 1;
        if (ok) okCount++; else { failCount++; break; }
      }
      if (failCount === 0) {
        if (deferred.length === 0) this.showNotice(`已发送全部 ${okCount} 条草稿`);
      } else {
        this.error = `已发送 ${okCount} 条，遇到失败已停止，剩余草稿已保留`;
      }
      if (failCount === 0) this.openDeferredClientCapture(deferred, okCount);
    } finally {
      this.batchDone = 0;
      this.batchTotal = 0;
    }
  }

  private async editDraft(draft: Draft): Promise<void> {
    if (!this.runtime) return;
    await this.autosave.flush();
    await this.runtime.queue.restoreForEdit(draft.requestId);
    this.applyRuntimeState();
    this.showEditor = true;
  }

  private openConnectSheet(): void {
    this.dismissFocus();
    this.closeAllSheets();
    this.connectError = '';
    this.connectMessage = '';
    this.showConnect = true;
  }

  private openKnowledgeAsk(): void {
    this.dismissFocus();
    this.closeAllSheets();
    if (this.askMode !== 'knowledge') this.askTurns = [];
    this.askMode = 'knowledge';
    this.askItemId = '';
    this.askArticleTitle = '';
    this.showAsk = true;
  }

  private openArticleAsk(item: SyncItem): void {
    this.dismissFocus();
    this.closeAllSheets();
    if (this.askMode !== 'article' || this.askItemId !== item.id) this.askTurns = [];
    this.askMode = 'article';
    this.askItemId = item.id;
    this.askArticleTitle = item.title || '无标题';
    this.showAsk = true;
  }

  private async submitAsk(question: string): Promise<void> {
    if (!this.runtime || !this.connected || this.askBusy) return;
    const trimmed = question.trim();
    if (!trimmed) return;
    const prevTurns = this.askTurns.slice();
    const pending = new AskTurn();
    pending.id = util.generateRandomUUID(true);
    pending.question = trimmed;
    pending.pending = true;
    this.askTurns = prevTurns.concat([pending]);
    this.askBusy = true;
    try {
      const res = await this.runtime.ask(this.askMode, trimmed, this.askItemId, prevTurns);
      const done = new AskTurn();
      done.id = pending.id;
      done.question = trimmed;
      done.answer = res.answer || '';
      done.model = res.model || '';
      done.warnings = res.warnings ? res.warnings.slice() : [];
      done.citations = res.citations ? res.citations.slice() : [];
      done.pending = false;
      this.askTurns = prevTurns.concat([done]);
    } catch (err) {
      const failed = new AskTurn();
      failed.id = pending.id;
      failed.question = trimmed;
      failed.error = (err as Error).message || 'AI 问答失败，请稍后重试';
      failed.pending = false;
      this.askTurns = prevTurns.concat([failed]);
    } finally {
      this.askBusy = false;
    }
  }

  private openExternalUrl(url: string): void {
    if (!url || !/^https?:\/\//i.test(url)) return;
    try { (this.getUIContext().getHostContext() as common.UIAbilityContext).openLink(url, { appLinkingOnly: false }).catch(() => {}); } catch {}
  }

  private openCitation(cite: AskCitation): void {
    if (!cite || (!cite.id && !cite.title)) return;
    if (cite.kind === 'web' || /^https?:\/\//i.test(cite.id)) { this.openExternalUrl(cite.id); return; }
    const rawId = cite.id ? cite.id.split('#')[0] : '';
    const foundItem = rawId ? this.items.find((x: SyncItem): boolean => x.id === cite.id || x.id === rawId) : undefined;
    if (foundItem) {
      this.showAsk = false;
      this.clearWikiHistory();
      this.activeWikiPage = null;
      this.activeItem = foundItem;
      return;
    }
    const foundWiki = (rawId ? resolveWikiLink(this.wikiPages, rawId) : null) ||
      (cite.kind === 'wiki' && cite.title ? resolveWikiLink(this.wikiPages, cite.title) : null);
    if (foundWiki) {
      this.showAsk = false;
      this.clearWikiHistory();
      this.activeItem = null;
      this.switchTab(2);
      this.activeWikiPage = foundWiki;
      return;
    }
    this.showAsk = false;
    this.showNotice('该引用尚未同步到本机，请下拉刷新知识库');
  }

  private clearImportPoll(): void {
    if (this.importPollTimer !== -1) { clearTimeout(this.importPollTimer); this.importPollTimer = -1; }
  }

  private async refreshImports(): Promise<void> {
    if (!this.runtime || !this.connected || this.importsLoading) return;
    this.clearImportPoll();
    this.importsLoading = true;
    this.importsError = '';
    try {
      const page = await this.runtime.listImports(8);
      const entries = page && page.entries ? page.entries.slice() : [];
      this.importTasks = entries;
      const hasActive = entries.some((t: ServerImportTask): boolean => t.status === 'pending' || t.status === 'processing');
      if (hasActive) {
        this.hadActiveImports = true;
        if (this.visible && this.foreground && this.connected && this.importPollCount < 12) {
          this.importPollCount += 1;
          this.importPollTimer = setTimeout(() => { this.importPollTimer = -1; this.refreshImports().catch(() => {}); }, 3500);
        }
      } else {
        this.importPollCount = 0;
        if (this.hadActiveImports) { this.hadActiveImports = false; this.syncLibrary(true).catch(() => {}); }
      }
    } catch (err) {
      this.importsError = (err as Error).message || '读取服务端处理队列失败';
    } finally {
      this.importsLoading = false;
    }
  }

  private async openImportResultItem(itemId: string): Promise<void> {
    if (!itemId) return;
    let found = this.items.find((x: SyncItem): boolean => x.id === itemId) || null;
    if (!found && this.connected) {
      await this.syncLibrary(true);
      found = this.items.find((x: SyncItem): boolean => x.id === itemId) || null;
    }
    if (!found) { this.showNotice('条目正在入库同步，请稍候再试'); return; }
    this.dismissFocus();
    this.clearWikiHistory();
    this.activeWikiPage = null;
    this.activeItem = found;
  }

  private async retryImportTask(taskId: string): Promise<void> {
    if (!this.runtime || !this.connected || !taskId) return;
    // 抖音 / 小红书的失败任务服务端再试必然失败：改走应用内抓取补救。
    const failed: ServerImportTask | undefined = this.importTasks.find((t: ServerImportTask): boolean => t.id === taskId);
    if (failed !== undefined) {
      const target: HighRiskCaptureTarget | null = findMustClientCaptureTarget(failed.sourceInput, 'auto');
      if (target !== null) { this.openClientCapture(target.url, '', '', true); return; }
    }
    try {
      await this.runtime.retryImport(taskId);
      this.showNotice('已重新提交到服务端处理队列');
      await this.refreshImports();
    } catch (err) {
      this.error = (err as Error).message || '重试任务失败';
    }
  }

  private async fetchThemedReading(itemId: string): Promise<ThemedReadingResponse> {
    if (!this.runtime || !this.connected) throw new Error('请先连接归知服务端');
    return this.runtime.fetchThemedReadingHtml(itemId);
  }

  private openClientCapture(url: string, note: string, draftId: string, autoSubmit: boolean = false): void {
    this.dismissFocus();
    this.closeAllSheets();
    this.clientCaptureAutoSubmit = autoSubmit;
    this.clientCaptureUrl = url;
    this.clientCaptureNote = note;
    this.clientCaptureDraftId = draftId;
    this.showClientCapture = true;
  }

  private async handleClientPayloadSubmit(payload: ClientPayloadRequest): Promise<void> {
    if (!this.runtime) throw new Error('运行时未就绪');
    this.clientCaptureSubmitting = true;
    try {
      const res = await this.runtime.submitClientPayload(payload, this.clientCaptureDraftId);
      this.showClientCapture = false;
      this.clientCaptureUrl = '';
      this.clientCaptureNote = '';
      this.clientCaptureDraftId = '';
      this.clientCaptureAutoSubmit = false;
      this.applyRuntimeState();
      this.showNotice(res.duplicate
        ? '该链接已在知识库中，已记录本次访问'
        : '端侧页面载荷已提交，服务端正在后台加工入库');
      hapticSuccess(this.settings);
      // 刷新处理队列，并稍后静默同步，让入库后的新条目自动回到手机知识库列表
      this.refreshImports().catch(() => {});
      setTimeout(() => { this.syncLibrary(true).catch(() => {}); }, 2500);
    } finally {
      this.clientCaptureSubmitting = false;
    }
  }

  private autoSendShared(): void {
    if (!this.ready || !this.settingsReady || !this.foreground || !this.connected) return;
    if (!this.settings.autoSendShare || !this.sharedId || this.sharedId === this.handledShareId) return;
    const id = this.sharedId;
    this.handledShareId = id;
    const target = this.drafts.find((d: Draft): boolean => d.requestId === id);
    if (target) {
      this.sendDraft(target).catch(() => {});
    }
  }

  // ---- 多选与 8 秒撤销删除 ----

  private visibleDrafts(): Draft[] {
    if (this.hiddenIds.length === 0) return this.drafts;
    return this.drafts.filter((d: Draft): boolean => !this.hiddenIds.includes(d.requestId));
  }

  private visibleIds(): string[] {
    return this.visibleDrafts().map((d: Draft): string => d.requestId);
  }

  private enterSelection(id: string): void {
    this.selecting = true;
    this.selectedIds = [id];
  }

  private toggleSelection(id: string): void {
    this.selectedIds = toggleId(this.selectedIds, id);
    if (this.selectedIds.length === 0) this.selecting = false;
  }

  private toggleSelectAll(): void {
    const all = this.visibleIds();
    this.selectedIds = allSelected(this.selectedIds, all) ? [] : all;
  }

  private exitSelection(): void {
    this.selecting = false;
    this.selectedIds = [];
  }

  private deleteHooks(): DeleteHooks {
    const hooks = new DeleteHooks();
    hooks.changed = (hidden: string[], undoable: boolean): void => {
      this.hiddenIds = hidden;
      this.undoMessage = undoable ? `已删除 ${hidden.length} 条草稿` : '';
    };
    hooks.failed = (failures: DeleteFailure[]): void => {
      this.error = failures.map((f: DeleteFailure): string => f.message).join('；');
    };
    return hooks;
  }

  private async commitDeletes(ids: string[]): Promise<DeleteFailure[]> {
    const failures: DeleteFailure[] = [];
    if (!this.runtime) return failures;
    for (let i = 0; i < ids.length; i++) {
      try {
        await this.runtime.queue.remove(ids[i]);
      } catch (err) {
        const failure = new DeleteFailure();
        failure.requestId = ids[i];
        failure.message = (err as Error).message || '删除失败';
        failures.push(failure);
      }
    }
    this.applyRuntimeState();
    return failures;
  }

  private requestDelete(targets: Draft[]): void {
    const ids = targets.map((d: Draft): string => d.requestId);
    if (ids.length === 0) return;
    this.pendingDeletes.schedule(ids).catch(() => {});
    this.selectedIds = keepExisting(this.selectedIds, this.visibleIds());
    if (this.selectedIds.length === 0) this.selecting = false;
  }

  private undoDelete(): void {
    this.pendingDeletes.undo();
  }

  private async sendSelected(): Promise<void> {
    const chosen = this.visibleDrafts().filter((d: Draft): boolean => this.selectedIds.includes(d.requestId));
    this.exitSelection();
    const deferred: Draft[] = [];
    let okCount = 0;
    let stopped = false;
    for (let i = 0; i < chosen.length; i++) {
      if (findMustClientCaptureTarget(chosen[i].input, chosen[i].mode) !== null) {
        deferred.push(chosen[i]); // 抖音 / 小红书需应用内抓取，批量中跳过
        continue;
      }
      const ok = await this.sendDraft(chosen[i], false);
      if (!ok) {
        stopped = true;
        break;
      }
      okCount++;
    }
    if (!stopped) this.openDeferredClientCapture(deferred, okCount);
  }

  // 批量发送收尾：为第一条需应用内抓取的草稿打开抓取页，并说明其余仍留在草稿箱。
  private openDeferredClientCapture(deferred: Draft[], okCount: number): void {
    if (deferred.length === 0) return;
    const first = deferred[0];
    const target: HighRiskCaptureTarget | null = findMustClientCaptureTarget(first.input, first.mode);
    if (target === null) return;
    const rest = deferred.length - 1;
    this.showNotice(rest > 0
      ? `已发送 ${okCount} 条；另有 ${deferred.length} 条抖音/小红书草稿需应用内抓取，先处理第 1 条，其余保留在草稿箱`
      : `已发送 ${okCount} 条；1 条抖音/小红书草稿需应用内抓取，已为你打开抓取页`);
    this.openClientCapture(target.url, target.userNote, first.requestId, true);
  }

  private deleteSelected(): void {
    const chosen = this.visibleDrafts().filter((d: Draft): boolean => this.selectedIds.includes(d.requestId));
    this.exitSelection();
    this.requestDelete(chosen);
  }

  private barHidden(): boolean {
    return this.keyboardVisible || this.settingsDetail || this.selecting ||
      this.activeItem !== null || this.activeWikiPage !== null ||
      this.showConnect || this.showAsk || this.showEditor || this.showClientCapture;
  }

  private dismissFocus(): void {
    try {
      this.getUIContext().getFocusController().clearFocus();
    } catch {}
  }

  private safeBottomVp(): number {
    if (this.keyboardVisible || this.safeBottom <= 0) return 0;
    return Math.max(0, Math.round(this.getUIContext().px2vp(this.safeBottom)));
  }

  private contentEndOffset(): number {
    const base = this.selecting
      ? CONTENT_END_OFFSET_SELECTING
      : (this.undoMessage !== '' ? CONTENT_END_OFFSET_UNDO : CONTENT_END_OFFSET);
    return base + this.safeBottomVp();
  }

  private showNotice(message: string, durationMs: number = 2600): void {
    const text = message.trim();
    if (!text) return;
    if (this.noticeTimer !== -1) {
      clearTimeout(this.noticeTimer);
      this.noticeTimer = -1;
    }
    if (this.incomingNotice !== '') {
      this.incomingNotice = '';
    }
    this.animate(() => { this.notice = text; });
    this.noticeTimer = setTimeout(() => {
      this.noticeTimer = -1;
      this.animate(() => { this.notice = ''; });
    }, durationMs);
  }

  private clearNotice(): void {
    if (this.noticeTimer !== -1) {
      clearTimeout(this.noticeTimer);
      this.noticeTimer = -1;
    }
    if (this.notice !== '' || this.incomingNotice !== '') {
      this.animate(() => {
        this.notice = '';
        this.incomingNotice = '';
      });
    }
  }

  private consumeIncomingNotice(): void {
    if (!this.incomingNotice) return;
    const text = this.incomingNotice;
    this.incomingNotice = '';
    this.showNotice(text, 3200);
  }

  private handleTabChange(index: number): void {
    this.dismissFocus();
    this.exitSelection();
    if (index !== this.selectedTab) {
      this.clearNotice();
    }
    this.selectedTab = index;
    hapticTap(this.settings);
    if (index === 1 && this.connected) {
      this.refreshImports().catch(() => {});
    }
    if (index === 3 && this.runtime) this.cacheBytes = this.runtime.cacheBytes();
  }

  private noticeBottomMargin(): number {
    const safeBottom = this.safeBottomVp();
    if (this.activeItem !== null) {
      return 24 + safeBottom;
    }
    if (this.selecting) {
      return 132 + safeBottom;
    }
    if (this.undoMessage !== '') {
      return (this.barHidden() ? 76 : 156) + safeBottom;
    }
    if (this.barHidden()) {
      return 24 + safeBottom;
    }
    if (this.settings.tabStyle === 'standard') {
      return 74 + safeBottom;
    }
    return Math.max(12, safeBottom) + 78;
  }

  private async copyError(): Promise<void> {
    const detail = [this.error, this.incomingError].filter((v: string) => v.length > 0).join('\n');
    try {
      await pasteboard.getSystemPasteboard().setData(pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, detail));
      this.showNotice('错误信息已复制');
    } catch {
      this.showNotice('复制失败，请长按文字复制');
    }
  }

  // @test-boundary 此行之前是 2.0 页面控制逻辑，Node 测试真实执行；之后是 ArkUI Builder，由 Hvigor 编译验证。
  @Builder
  private EditorSheet() {
    CaptureEditor({
      input: $input,
      mode: $mode,
      busy: this.busy,
      saving: this.editorSaving,
      error: this.error || this.editorError,
      settings: this.settings,
      canSend: this.connected,
      safeBottomVp: this.safeBottomVp(),
      onEdit: () => this.persistEditor(),
      onSave: () => { this.saveDraft().catch((e: Error) => { this.editorError = e.message; }); },
      onSend: () => { this.saveAndSend().catch((e: Error) => { this.editorError = e.message; }); },
      onSplit: () => { this.saveSplit().catch((e: Error) => { this.editorError = e.message; }); },
      onClientCapture: (url: string, note: string) => { this.captureFromEditor(url, note).catch((e: Error) => { this.editorError = e.message; }); },
      onClose: () => { this.closeEditor(); }
    })
  }

  @Builder
  private ConnectSheet() {
    ServerConnectSheet({
      connected: this.connected,
      origin: this.origin,
      deviceName: this.deviceName,
      deviceId: this.deviceId,
      serverVersion: this.serverVersion,
      itemCount: this.items.length,
      wikiCount: this.wikiPages.length,
      lastSyncedAt: this.lastSyncedAt,
      busy: this.busy,
      syncing: this.syncing,
      syncStatus: this.syncStatus,
      statusMessage: this.connectMessage,
      error: this.connectError,
      settings: this.settings,
      safeBottomVp: this.safeBottomVp(),
      onScan: () => { this.scanConnectQr(); },
      onConnectCode: (code: string) => { this.connectByCode(code); },
      onConnectManual: (origin: string, token: string, name: string) => { this.connectManual(origin, token, name); },
      onSyncNow: () => { this.syncLibrary(false); },
      onCheckConnection: () => { this.checkServerHealth(); },
      onDisconnect: (clearCache: boolean) => { this.disconnectServer(clearCache); },
      onClose: () => { this.showConnect = false; }
    })
  }

  @Builder
  private CaptureWebSheet() {
    ClientCaptureSheet({
      targetUrl: this.clientCaptureUrl,
      initialNote: this.clientCaptureNote,
      autoSubmit: this.clientCaptureAutoSubmit,
      submitting: this.clientCaptureSubmitting,
      settings: this.settings,
      safeBottomVp: this.safeBottomVp(),
      onSubmitPayload: (payload: ClientPayloadRequest) => this.handleClientPayloadSubmit(payload),
      onClose: () => { this.showClientCapture = false; }
    })
  }

  @Builder
  private AskPanelSheet() {
    AskSheet({
      mode: this.askMode,
      articleTitle: this.askArticleTitle,
      connected: this.connected,
      turns: this.askTurns,
      busy: this.askBusy,
      settings: this.settings,
      safeBottomVp: this.safeBottomVp(),
      onAsk: (q: string) => this.submitAsk(q),
      onClear: () => { this.askTurns = []; },
      onOpenCitation: (cite: AskCitation) => { this.openCitation(cite); },
      onClose: () => { this.showAsk = false; }
    })
  }

  private tabStyle(icon: Resource, selectedIcon: Resource, label: string): BottomTabBarStyle {
    const normal = new SymbolGlyphModifier(icon);
    normal.fontColor([$r('app.color.text_secondary')]);
    const selected = new SymbolGlyphModifier(selectedIcon);
    selected.fontColor([this.palette.accent]);
    const symbol: TabBarSymbol = { normal: normal, selected: selected };
    return BottomTabBarStyle.of(symbol, label)
      .padding({ bottom: this.settings.tabStyle === 'standard' ? this.safeBottomVp() : 0 })
      .labelStyle({
        selectedColor: this.palette.accent,
        unselectedColor: $r('app.color.text_secondary'),
        font: { size: 12, weight: FontWeight.Medium }
      });
  }

  build() {
    // ArkUI 单节点仅支持绑定一个 bindSheet，链式调用会被后者覆盖；
    // 四个半模态面板分别挂在独立的容器节点上，避免互斥冲突与点击无响应。
    Column() {
      Column() {
        Column() {
          Stack({ alignContent: Alignment.Bottom }) {
            Column() {
              if (this.activeItem !== null) {
                ItemDetailView({
                  item: this.activeItem,
                  collections: this.collections,
                  tags: this.tags,
                  serverOrigin: this.origin,
                  authToken: this.authToken,
                  connected: this.connected,
                  saving: this.itemSaving,
                  settings: this.settings,
                  safeBottomVp: this.safeBottomVp(),
                  onBack: () => { this.dismissFocus(); this.activeItem = null; },
                  onUpdate: (id: string, patch: ItemUpdatePatch) => this.updateItemFromDetail(id, patch),
                  onMoveToTrash: (id: string) => this.moveItemToTrashFromDetail(id),
                  onAskArticle: () => { if (this.activeItem) this.openArticleAsk(this.activeItem); },
                  onFetchThemed: (id: string) => this.fetchThemedReading(id),
                  onOpenWikiLink: (target: string) => { this.openWikiLinkTarget(target); }
                })
              } else {
                if (this.selectedTab !== 3 && this.activeWikiPage === null) {
                  PageHeader({
                    tab: this.selectedTab,
                    settings: this.settings,
                    leftHand: this.holdingSide === 'left',
                    loading: this.busy || this.syncing,
                    connected: this.connected,
                    origin: this.origin,
                    lastSyncedAt: this.lastSyncedAt,
                    syncStatus: this.syncStatus,
                    interactive: this.ready && !this.busy && (this.selectedTab === 1 || !this.syncing),
                    onAction: () => {
                      if (this.selectedTab === 1) this.openConnectSheet();
                      else if (this.connected) this.syncLibrary(false);
                      else this.openConnectSheet();
                    }
                  })
                }

                if (this.error || this.incomingError) {
                  Column({ space: 8 }) {
                    Text([this.error, this.incomingError].filter((v: string) => v.length > 0).join('\n'))
                      .fontSize(13).lineHeight(20).fontColor($r('app.color.error')).copyOption(CopyOptions.LocalDevice)
                    Row({ space: 6 }) {
                      SecondaryAction({ label: '复制原因', active: !this.busy, settings: this.settings, onAction: () => { this.copyError(); } })
                      SecondaryAction({ label: '关闭', active: !this.busy, settings: this.settings, onAction: () => { this.error = ''; this.incomingError = ''; } })
                    }
                  }.padding(14).margin({ left: 20, right: 20, top: (this.selectedTab === 3 || this.activeWikiPage !== null) ? 12 : 0, bottom: 8 }).borderRadius(16)
                    .backgroundColor($r('app.color.surface')).constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
                    .transition(revealTransition(this.settings))
                }

                Stack({ alignContent: Alignment.Bottom }) {
          if (this.ready) {
            Tabs({ barPosition: BarPosition.End, index: this.selectedTab, controller: this.tabsController }) {
              TabContent() {
                LibraryTab({
                  items: this.items,
                  collections: this.collections,
                  tags: this.tags,
                  connected: this.connected,
                  syncing: this.syncing,
                  endOffset: this.contentEndOffset(),
                  safeBottomVp: this.safeBottomVp(),
                  settings: this.settings,
                  onSync: () => this.syncLibrary(false),
                  onOpenItem: (item: SyncItem) => { this.dismissFocus(); this.clearWikiHistory(); this.activeItem = item; },
                  onOpenConnect: () => { this.openConnectSheet(); },
                  onOpenAsk: () => { this.openKnowledgeAsk(); }
                })
              }.tabBar(this.tabStyle($r('sys.symbol.book'), $r('sys.symbol.book'), '知识库'))

              TabContent() {
                CaptureV2Tab({
                  input: this.input,
                  drafts: this.visibleDrafts(),
                  connected: this.connected,
                  origin: this.origin,
                  busy: this.busy,
                  batchDone: this.batchDone,
                  batchTotal: this.batchTotal,
                  sendings: this.sendings,
                  selecting: this.selecting,
                  selectedIds: this.selectedIds,
                  settings: this.settings,
                  endOffset: this.contentEndOffset(),
                  syncing: this.syncing,
                  onCompose: () => { this.openEditor(); },
                  onQuickPaste: (text: string) => { this.quickPasteToEditor(text); },
                  onPasteNotice: (message: string) => { this.showNotice(message); },
                  onSendAll: () => { this.sendAll(); },
                  onSend: (draft: Draft) => { this.sendDraft(draft); },
                  onClientCapture: (url: string, note: string, draftId: string) => { this.openClientCapture(url, note, draftId); },
                  onEdit: (draft: Draft) => { this.editDraft(draft); },
                  onDelete: (draft: Draft) => { this.requestDelete([draft]); },
                  onEnterSelect: (draft: Draft) => { this.enterSelection(draft.requestId); },
                  onToggleSelect: (draft: Draft) => { this.toggleSelection(draft.requestId); },
                  onConnect: () => { this.openConnectSheet(); },
                  importTasks: this.importTasks,
                  importsLoading: this.importsLoading,
                  importsError: this.importsError,
                  onRefreshImports: () => this.refreshImports(),
                  onRetryImport: (taskId: string) => { this.retryImportTask(taskId); },
                  onSyncAfterImport: () => { this.syncLibrary(false); },
                  onOpenImportItem: (itemId: string) => { this.openImportResultItem(itemId).catch(() => {}); }
                })
              }.tabBar(this.tabStyle($r('sys.symbol.inbox'), $r('sys.symbol.inbox_fill'), '收集'))

              TabContent() {
                WikiTab({
                  pages: this.wikiPages,
                  items: this.items,
                  collections: this.collections,
                  activePage: this.activeWikiPage,
                  backLabel: this.wikiBackLabel(),
                  connected: this.connected,
                  serverOrigin: this.origin,
                  authToken: this.authToken,
                  endOffset: this.contentEndOffset(),
                  safeBottomVp: this.safeBottomVp(),
                  settings: this.settings,
                  onSync: () => this.syncLibrary(false),
                  onOpenConnect: () => { this.openConnectSheet(); },
                  onSelectPage: (page: SyncWikiPage | null) => { this.dismissFocus(); this.clearWikiHistory(); this.activeWikiPage = page; },
                  onBackFromPage: () => { this.navigateBackFromWiki(); },
                  onOpenWikiLink: (target: string) => { this.openWikiLinkTarget(target); },
                  onOpenItemLink: (itemId: string) => { this.openWikiSourceItem(itemId); },
                  onOpenAsk: () => { this.openKnowledgeAsk(); },
                  onOfflineRefresh: () => { this.showNotice(this.wikiPages.length > 0 ? '当前未连接服务端，正在浏览离线缓存' : '请先连接归知服务端'); }
                })
              }.tabBar(this.tabStyle($r('sys.symbol.doc_text'), $r('sys.symbol.doc_text_fill'), 'Wiki'))

              TabContent() {
                SettingsPage({
                  settings: this.settings,
                  busy: this.busy || !this.settingsReady,
                  holdingMessage: this.holdingMessage,
                  connected: this.connected, serverOrigin: this.origin,
                  itemCount: this.items.length, wikiCount: this.wikiPages.length,
                  lastSyncedAt: this.lastSyncedAt, cacheBytes: this.cacheBytes,
                  endOffset: this.contentEndOffset(),
                  safeBottomVp: this.safeBottomVp(),
                  onRetryHolding: () => { this.holdingObserver.stop(); this.syncHolding(); },
                  onDetail: (visible: boolean) => { this.settingsDetail = visible; },
                  onChange: (value: AppPreferences) => { this.updateSettings(value); },
                  onReset: () => { this.resetSettings(); },
                  onOpenConnect: () => { this.openConnectSheet(); },
                  onClearCache: () => { this.clearLocalCache(); },
                  onNotice: (message: string) => { this.showNotice(message); }
                })
              }.tabBar(this.tabStyle($r('sys.symbol.gearshape'), $r('sys.symbol.gearshape_fill'), '设置'))
            }.width('100%').height('100%').vertical(false).barMode(BarMode.Fixed)
              .barOverlap(true)
              .barHeight(this.barHidden() ? 0 : (this.settings.tabStyle === 'standard' ? 60 + this.safeBottomVp() : 64), true)
              .scrollable(false).animationDuration(motionDuration(this.settings))
              .animationMode(AnimationMode.CONTENT_FIRST_WITH_JUMP)
              .attributeModifier(new CaptureTabsAppearance(this.barHidden(), this.settings, this.safeBottomVp()))
              .onChange((index: number) => { this.handleTabChange(index); })
          } else {
            Column() {
              LoadingProgress().width(28).height(28).color(this.palette.accent).margin({ top: 48 })
              Text('正在加载归知 2.0…').fontSize(14).fontColor($r('app.color.text_secondary')).padding(16)
            }.width('100%').height('100%')
          }

          if (this.selecting) {
            SelectionBar({
              count: this.selectedIds.length,
              allSelected: allSelected(this.selectedIds, this.visibleIds()),
              connected: this.connected,
              busy: this.busy || this.batchTotal > 0,
              settings: this.settings,
              onExit: () => { this.exitSelection(); },
              onToggleAll: () => { this.toggleSelectAll(); },
              onSend: () => { this.sendSelected(); },
              onDelete: () => { this.deleteSelected(); },
              onConnect: () => { this.exitSelection(); this.openConnectSheet(); }
            }).margin({ left: 16, right: 16, bottom: 12 + this.safeBottomVp() }).constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
          } else if (this.undoMessage !== '') {
            UndoBar({
              message: this.undoMessage,
              settings: this.settings,
              onUndo: () => { this.undoDelete(); }
            }).margin({ left: 16, right: 16, bottom: (this.barHidden() ? 12 : 88) + this.safeBottomVp() })
              .constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
          }
        }.layoutWeight(1).width('100%')
              }
            }.width('100%').height('100%')

            if (this.notice !== '') {
              NoticeToast({
                message: this.notice,
                settings: this.settings,
                onDismiss: () => { this.clearNotice(); }
              }).margin({ left: 20, right: 20, bottom: this.noticeBottomMargin() })
            }
          }.width('100%').height('100%')
            .bindSheet($$this.showAsk, this.AskPanelSheet(), {
              height: '92%', dragBar: true, showClose: false,
              systemMaterial: panelMaterial(this.settings),
              onWillDismiss: (action: DismissSheetAction) => { this.showAsk = false; action.dismiss(); }
            })
        }.width('100%').height('100%')
          .bindSheet($$this.showClientCapture, this.CaptureWebSheet(), {
            height: '95%', dragBar: true, showClose: false,
            systemMaterial: panelMaterial(this.settings),
            onWillDismiss: (action: DismissSheetAction) => { this.showClientCapture = false; action.dismiss(); }
          })
      }.width('100%').height('100%')
        .bindSheet($$this.showConnect, this.ConnectSheet(), {
          height: SheetSize.FIT_CONTENT, dragBar: true, showClose: false,
          systemMaterial: panelMaterial(this.settings),
          onWillDismiss: (action: DismissSheetAction) => { this.showConnect = false; action.dismiss(); }
        })
    }.width('100%').height('100%').backgroundColor($r('app.color.page_background'))
      .expandSafeArea([SafeAreaType.SYSTEM], [SafeAreaEdge.TOP, SafeAreaEdge.BOTTOM])
      .bindSheet($$this.showEditor, this.EditorSheet(), {
        height: '85%', dragBar: true, showClose: false,
        systemMaterial: panelMaterial(this.settings),
        onWillDismiss: (action: DismissSheetAction) => { this.closeEditor(); action.dismiss(); }
      })
      .padding({
        top: this.getUIContext().px2vp(this.safeTop),
        bottom: 0,
        left: this.getUIContext().px2vp(this.safeLeft),
        right: this.getUIContext().px2vp(this.safeRight)
      })
  }
}
