import { common } from '@kit.AbilityKit';
import { pasteboard } from '@kit.BasicServicesKit';
import { AppPreferences } from '../services/AppPreferences';
import { hapticTap } from '../services/Haptics';
import { panelMaterial } from '../services/ImmersiveAppearance';
import { ThemePalette } from '../services/ThemePalette';
import { ItemUpdatePatch } from '../services/ServerClient';
import {
  SyncCollection,
  SyncItem,
  SyncTag
} from '../v2/SyncModel';
import { ThemedReadingResponse, hasThemedReadingContent } from '../v2/AskModel';
import { stripShareBoilerplateNote } from '../v2/ClientCaptureRouter';
import { ReaderThemeOptions, renderItemReaderHtml, renderThemedReadingDocument } from '../v2/ReaderHtml';
import { ArkWebReader } from './ArkWebReader';
import { SecondaryAction } from './Actions';

// 知识库条目详情页（M2-3 / M3 打磨）：
// 1. 单排原生顶部操作栏（返回 / 正文·AI 阅读切换 / 问 AI / 收藏 / 更多：复制 Markdown、置顶、合集、标签、归档、移入回收站、原文链接）
// 2. 个人批注与合集入口收进阅读文档顶部（批注卡 / 合集胶囊），点击经 ArkWebReader 回调到下方按需展开的原生编辑 / 合集 / 标签面板
// 3. 「原文 / AI 阅读页」切换，复用单个 ArkWebReader 实例避免重建 Web 内核，支持 [[Wiki 双链]] 直达
@Component
export struct ItemDetailView {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop @Watch('onItemChanged') item: SyncItem;
  @Prop collections: SyncCollection[] = [];
  @Prop tags: SyncTag[] = [];
  @Prop serverOrigin: string = '';
  @Prop authToken: string = '';
  @Prop connected: boolean = false;
  @Prop saving: boolean = false;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop safeBottomVp: number = 0;

  @State noteExpanded: boolean = false;
  @State editingNote: boolean = false;
  @State noteDraft: string = '';
  @State tagsExpanded: boolean = false;
  @State collectionsExpanded: boolean = false;
  @State tagDraftNames: string[] = [];
  @State newTagInput: string = '';
  @State confirmTrash: boolean = false;
  @State localNotice: string = '';
  @State viewMode: string = 'body'; // body | themed
  @State themedLoading: boolean = false;
  @State themedHtml: string = '';
  @State themedNotice: string = '';
  @State favPulse: number = 0;
  private lastItemId: string = '';

  onBack: () => void = () => {};
  onUpdate: (id: string, patch: ItemUpdatePatch) => Promise<void> = async () => {};
  onMoveToTrash: (id: string) => Promise<void> = async () => {};
  onAskArticle: () => void = () => {};
  onFetchThemed: (itemId: string) => Promise<ThemedReadingResponse> = async () => new ThemedReadingResponse();
  onOpenWikiLink: (target: string) => void = () => {};

  aboutToAppear(): void {
    this.resetForItem();
  }

  private onItemChanged(): void {
    if (this.item && this.item.id !== this.lastItemId) {
      this.resetForItem();
    }
  }

  private resetForItem(): void {
    this.lastItemId = this.item ? this.item.id : '';
    this.noteDraft = this.item ? (this.item.userNote || '') : '';
    this.editingNote = false;
    this.noteExpanded = false;
    this.tagsExpanded = false;
    this.collectionsExpanded = false;
    this.tagDraftNames = this.tagNames();
    this.newTagInput = '';
    this.confirmTrash = false;
    this.localNotice = '';
    this.viewMode = 'body';
    this.themedLoading = false;
    this.themedHtml = '';
    this.themedNotice = '';
  }

  private collectionName(): string {
    if (!this.item.collectionId) return '未归合集';
    for (let i = 0; i < this.collections.length; i++) {
      if (this.collections[i].id === this.item.collectionId) return this.collections[i].name;
    }
    return '未归合集';
  }

  private tagNames(): string[] {
    const out: string[] = [];
    for (let i = 0; i < this.item.tagIds.length; i++) {
      const id = this.item.tagIds[i];
      for (let j = 0; j < this.tags.length; j++) {
        if (this.tags[j].id === id) { out.push(this.tags[j].name); break; }
      }
    }
    return out;
  }

  private readerTheme(): ReaderThemeOptions {
    const opts = new ReaderThemeOptions();
    opts.themeMode = this.settings.theme || 'system';
    opts.dark = this.settings.theme === 'dark';
    opts.accentHex = this.palette.lightHex;
    opts.darkAccentHex = this.palette.darkHex;
    opts.serverOrigin = this.serverOrigin;
    opts.safeBottomVp = this.safeBottomVp;
    opts.interactiveActions = this.connected;
    opts.noteBoilerplateAction = this.noteBoilerplateAction();
    return opts;
  }

  // 个人批注里的平台分享口令：'' 无 | 'clear' 纯口令（清除后回退 T3 外部剪藏）| 'strip' 混合内容（仅剥离口令）
  private noteBoilerplateAction(): string {
    if (!this.item.userNote || !this.item.userNote.trim()) return '';
    const cleaned = stripShareBoilerplateNote(this.item.userNote);
    if (cleaned === this.item.userNote.trim()) return '';
    return cleaned === '' ? 'clear' : 'strip';
  }

  private closePanels(): void {
    this.noteExpanded = false;
    this.editingNote = false;
    this.collectionsExpanded = false;
    this.tagsExpanded = false;
    this.confirmTrash = false;
  }

  // 阅读文档里的动作链接（由 ArkWebReader 拦截）：编辑批注 / 清除分享口令 / 展开合集选择。
  private handleReaderAction(action: string): void {
    if (!this.connected) return;
    if (action === 'edit-note') {
      this.closePanels();
      this.noteDraft = this.item.userNote || '';
      this.noteExpanded = true;
      this.editingNote = true;
    } else if (action === 'clean-note') {
      this.cleanShareBoilerplate();
    } else if (action === 'collection') {
      const next = !this.collectionsExpanded;
      this.closePanels();
      this.collectionsExpanded = next;
    }
  }

  private async cleanShareBoilerplate(): Promise<void> {
    const cleaned = stripShareBoilerplateNote(this.item.userNote || '');
    try {
      const updatePromise: Promise<void> = this.onUpdate(this.item.id, { userNote: cleaned });
      await updatePromise;
      this.noteExpanded = false;
      this.editingNote = false;
      this.localNotice = cleaned ? '已剥离分享口令，保留个人批注' : '已清除分享口令';
    } catch (err) {
      this.localNotice = (err as Error).message || '清除分享口令失败';
    }
  }

  private readerHtml(): string {
    if (this.viewMode === 'themed' && this.themedHtml) {
      return this.themedHtml;
    }
    return renderItemReaderHtml(this.item, this.collectionName(), this.tagNames(), this.readerTheme());
  }

  private async switchToThemed(): Promise<void> {
    if (this.viewMode === 'themed') return;
    if (this.themedHtml) {
      this.viewMode = 'themed';
      this.themedNotice = '';
      return;
    }
    if (!this.connected) {
      this.themedNotice = '离线状态仅支持阅读已同步的正文';
      return;
    }
    this.themedLoading = true;
    this.themedNotice = '';
    try {
      const fetchPromise: Promise<ThemedReadingResponse> = this.onFetchThemed(this.item.id);
      const res = await fetchPromise;
      if (hasThemedReadingContent(res)) {
        this.themedHtml = renderThemedReadingDocument(res, this.readerTheme());
        this.viewMode = 'themed';
      } else if (res && res.error) {
        this.themedNotice = res.error;
      } else {
        this.themedNotice = '该条目尚未生成 AI 阅读页，可在 Web 端生成后同步阅读';
      }
    } catch (err) {
      this.themedNotice = (err as Error).message || '读取 AI 阅读页失败';
    } finally {
      this.themedLoading = false;
    }
  }

  private async saveNote(): Promise<void> {
    this.localNotice = '';
    try {
      const updatePromise: Promise<void> = this.onUpdate(this.item.id, { userNote: this.noteDraft.trim() });
      await updatePromise;
      this.editingNote = false;
      this.noteExpanded = false;
      this.localNotice = '个人批注已保存并同步';
    } catch (err) {
      this.localNotice = (err as Error).message || '保存批注失败';
    }
  }

  private async toggleFavorite(): Promise<void> {
    hapticTap(this.settings);
    this.favPulse += 1;
    try {
      const updatePromise: Promise<void> = this.onUpdate(this.item.id, { isFavorite: !this.item.isFavorite });
      await updatePromise;
    } catch (err) {
      this.localNotice = (err as Error).message || '更新收藏状态失败';
    }
  }

  private async togglePinned(): Promise<void> {
    hapticTap(this.settings);
    try {
      const next = !this.item.isPinned;
      const updatePromise: Promise<void> = this.onUpdate(this.item.id, { isPinned: next });
      await updatePromise;
      this.localNotice = next ? '已置顶该条目' : '已取消置顶';
    } catch (err) {
      this.localNotice = (err as Error).message || '更新置顶状态失败';
    }
  }

  private async toggleArchive(): Promise<void> {
    hapticTap(this.settings);
    try {
      const nextStatus = this.item.status === 'archived' ? 'active' : 'archived';
      const updatePromise: Promise<void> = this.onUpdate(this.item.id, { status: nextStatus });
      await updatePromise;
      this.localNotice = nextStatus === 'archived' ? '已归档（可在筛选栏「已归档」中查看）' : '已恢复到知识库';
    } catch (err) {
      this.localNotice = (err as Error).message || '更新归档状态失败';
    }
  }

  private async setCollection(collectionId: string | null): Promise<void> {
    try {
      const updatePromise: Promise<void> = this.onUpdate(this.item.id, { collectionId: collectionId });
      await updatePromise;
      this.localNotice = '合集归属已更新';
    } catch (err) {
      this.localNotice = (err as Error).message || '更新合集失败';
    }
  }

  private toggleDraftTag(name: string): void {
    const trimmed = name.trim();
    if (!trimmed) return;
    if (this.tagDraftNames.includes(trimmed)) {
      this.tagDraftNames = this.tagDraftNames.filter((x: string): boolean => x !== trimmed);
    } else {
      this.tagDraftNames = this.tagDraftNames.concat([trimmed]);
    }
  }

  private addDraftTagFromInput(): void {
    const parts = this.newTagInput.split(/[,，\s#]+/);
    let next = this.tagDraftNames.slice();
    for (let i = 0; i < parts.length; i++) {
      const clean = parts[i].trim();
      if (clean && !next.includes(clean)) {
        next.push(clean);
      }
    }
    this.tagDraftNames = next;
    this.newTagInput = '';
  }

  private async saveTags(): Promise<void> {
    if (this.newTagInput.trim()) {
      this.addDraftTagFromInput();
    }
    try {
      const updatePromise: Promise<void> = this.onUpdate(this.item.id, { tagNames: this.tagDraftNames });
      await updatePromise;
      this.tagsExpanded = false;
      this.localNotice = '标签已保存并同步';
    } catch (err) {
      this.localNotice = (err as Error).message || '保存标签失败';
    }
  }

  private async executeTrash(): Promise<void> {
    try {
      const trashPromise: Promise<void> = this.onMoveToTrash(this.item.id);
      await trashPromise;
      this.confirmTrash = false;
    } catch (err) {
      this.localNotice = (err as Error).message || '移入回收站失败';
    }
  }

  private async copyMarkdown(): Promise<void> {
    const blocks: string[] = [`# ${this.item.title || '无标题'}`];
    if (this.item.userNote && this.item.userNote.trim()) {
      blocks.push(`> 个人批注：${this.item.userNote.trim()}`);
    }
    if (this.item.summary && this.item.summary.trim()) {
      blocks.push(`## AI 摘要\n${this.item.summary.trim()}`);
    }
    if (this.item.content && this.item.content.trim()) {
      blocks.push(this.item.content.trim());
      if (this.item.transcript && this.item.transcript.trim() && this.item.transcript.trim() !== this.item.content.trim()) {
        blocks.push(`## 原始文字稿\n${this.item.transcript.trim()}`);
      }
    } else if (this.item.transcript && this.item.transcript.trim()) {
      blocks.push(this.item.transcript.trim());
    }
    if (this.item.sourceUri) blocks.push(`来源：${this.item.sourceUri}`);
    try {
      await pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, blocks.join('\n\n'))
      );
      this.localNotice = '全文 Markdown 已复制到剪贴板';
    } catch {
      this.localNotice = '复制失败，请稍后重试';
    }
  }

  private openSource(): void {
    if (!this.item.sourceUri || !/^https?:\/\//i.test(this.item.sourceUri)) return;
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      ctx.openLink(this.item.sourceUri, { appLinkingOnly: false }).catch(() => {});
    } catch {}
  }

  private moreMenuItems(): Array<MenuElement> {
    const items: Array<MenuElement> = [
      { value: '复制全文 Markdown', action: () => { this.copyMarkdown(); } }
    ];
    if (this.item.sourceUri && /^https?:\/\//i.test(this.item.sourceUri)) {
      items.push({ value: '在浏览器打开原文', action: () => { this.openSource(); } });
    }
    if (this.connected) {
      items.push({
        value: this.item.isPinned ? '取消置顶' : '置顶条目',
        action: () => { this.togglePinned(); }
      });
      items.push({
        value: '切换合集',
        action: () => {
          const next = !this.collectionsExpanded;
          this.closePanels();
          this.collectionsExpanded = next;
        }
      });
      items.push({
        value: '管理标签',
        action: () => {
          const next = !this.tagsExpanded;
          this.closePanels();
          this.tagDraftNames = this.tagNames();
          this.newTagInput = '';
          this.tagsExpanded = next;
        }
      });
      items.push({
        value: this.item.status === 'archived' ? '取消归档' : '归档条目',
        action: () => { this.toggleArchive(); }
      });
      items.push({
        value: '移入回收站',
        action: () => {
          this.closePanels();
          this.confirmTrash = true;
        }
      });
    }
    return items;
  }

  build() {
    Column({ space: 0 }) {
      // 单排原生顶部操作栏：返回 | 正文·AI 阅读 | 弹性空白 | 问 AI · 收藏 | 更多
      Row({ space: 8 }) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.chevron_left')).fontSize(20).fontColor([$r('app.color.text_primary')])
        }.width(40).height(40).backgroundColor($r('app.color.surface')).accessibilityText('返回列表')
          .onClick(this.onBack)

        if (this.connected) {
          Row({ space: 2 }) {
            Button('正文', { type: ButtonType.Normal })
              .height(32).padding({ left: 10, right: 10 }).fontSize(12).borderRadius(10)
              .backgroundColor(this.viewMode === 'body' ? this.palette.accent : Color.Transparent)
              .fontColor(this.viewMode === 'body' ? this.palette.onAccent : $r('app.color.text_secondary'))
              .onClick(() => { hapticTap(this.settings); this.viewMode = 'body'; this.themedNotice = ''; })
            Button(this.themedLoading ? '加载…' : 'AI 阅读', { type: ButtonType.Normal })
              .height(32).padding({ left: 10, right: 10 }).fontSize(12).borderRadius(10)
              .backgroundColor(this.viewMode === 'themed' ? this.palette.accent : Color.Transparent)
              .fontColor(this.viewMode === 'themed' ? this.palette.onAccent : $r('app.color.text_secondary'))
              .enabled(!this.themedLoading)
              .onClick(() => { hapticTap(this.settings); this.switchToThemed(); })
          }.padding(2).backgroundColor($r('app.color.surface')).borderRadius(12)
        }

        Blank().layoutWeight(1)

        if (this.connected) {
          Button({ type: ButtonType.Normal }) {
            Row({ space: 4 }) {
              SymbolGlyph($r('sys.symbol.message')).fontSize(16).fontColor([this.palette.accent])
              Text('问 AI').fontSize(13).fontWeight(FontWeight.Medium).fontColor(this.palette.accent).maxLines(1)
            }
          }.height(38).padding({ left: 12, right: 12 }).borderRadius(19).backgroundColor(this.palette.soft)
            .accessibilityText('围绕本文向 AI 提问')
            .onClick(this.onAskArticle)

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(this.item.isFavorite ? $r('sys.symbol.star_fill') : $r('sys.symbol.star'))
              .fontSize(20).fontColor([this.item.isFavorite ? this.palette.accent : $r('app.color.text_secondary')])
              .symbolEffect(new ReplaceSymbolEffect(EffectScope.WHOLE, ReplaceEffectType.CROSS_FADE), this.settings.reduceMotion ? 0 : this.favPulse)
          }.width(40).height(40).backgroundColor($r('app.color.surface')).enabled(!this.saving)
            .accessibilityText(this.item.isFavorite ? '取消收藏' : '收藏')
            .onClick(() => { this.toggleFavorite(); })
        }

        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.dot_grid_1x2')).fontSize(18).fontColor([$r('app.color.text_secondary')])
        }.width(40).height(40).backgroundColor($r('app.color.surface')).enabled(!this.saving)
          .accessibilityText('更多条目操作')
          .bindMenu(this.moreMenuItems(), { placement: Placement.BottomRight, systemMaterial: panelMaterial(this.settings) })
      }.width('100%').padding({ left: 12, right: 12, top: 8, bottom: 6 })

      // 个人批注编辑面板：由阅读文档里的「编辑 / + 记录个人批注」触发，展开即编辑态（折叠时完全不占阅读空间）
      if (this.noteExpanded && this.connected) {
        Column({ space: 8 }) {
          Row() {
            Text('个人批注 · 搜索与问答优先参考').fontSize(12).fontWeight(FontWeight.Medium).fontColor(this.palette.accent).layoutWeight(1)
            Button('取消').height(28).fontSize(12).backgroundColor(Color.Transparent)
              .fontColor($r('app.color.text_secondary'))
              .onClick(() => { this.noteExpanded = false; this.editingNote = false; })
          }.width('100%')

          TextArea({ placeholder: '记录你的结论、判断或复盘要点（检索与 AI 问答优先采用）', text: this.noteDraft })
            .height(92).fontSize(14).borderRadius(10)
            .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
            .defaultFocus(false).enableKeyboardOnFocus(false)
            .onChange((val: string) => { this.noteDraft = val; })
          Row({ space: 8 }) {
            if (this.noteBoilerplateAction() !== '') {
              Button(this.noteBoilerplateAction() === 'clear' ? '清除口令' : '剥离口令', { type: ButtonType.Normal })
                .height(38).padding({ left: 14, right: 14 }).fontSize(12).borderRadius(10)
                .backgroundColor($r('app.color.error_soft')).fontColor($r('app.color.error'))
                .enabled(!this.saving)
                .onClick(() => { this.cleanShareBoilerplate(); })
            }
            SecondaryAction({
              label: this.saving ? '正在保存…' : '保存批注',
              active: !this.saving,
              settings: this.settings,
              onAction: () => { this.saveNote(); }
            })
          }.width('100%')
        }.padding({ left: 14, right: 14, top: 10, bottom: 10 }).margin({ left: 12, right: 12, bottom: 6 })
          .backgroundColor($r('app.color.surface')).borderRadius(14)
      }

      // 合集选择卡片：由阅读文档里的合集胶囊或「更多」菜单触发，选中后自动收起
      if (this.collectionsExpanded && this.connected) {
        Column({ space: 8 }) {
          Row() {
            Text('切换合集').fontSize(12).fontWeight(FontWeight.Medium).fontColor(this.palette.accent).layoutWeight(1)
            Button('收起').height(28).fontSize(12).backgroundColor(Color.Transparent)
              .fontColor($r('app.color.text_secondary'))
              .onClick(() => { this.collectionsExpanded = false; })
          }.width('100%')

          Flex({ wrap: FlexWrap.Wrap }) {
            Button('未归合集', { type: ButtonType.Normal })
              .height(30).fontSize(12).padding({ left: 12, right: 12 })
              .margin({ right: 6, bottom: 6 }).borderRadius(15)
              .backgroundColor(!this.item.collectionId ? this.palette.accent : $r('app.color.surface_muted'))
              .fontColor(!this.item.collectionId ? this.palette.onAccent : $r('app.color.text_secondary'))
              .enabled(!this.saving)
              .onClick(() => { this.setCollection(null); this.collectionsExpanded = false; })
            ForEach(this.collections, (col: SyncCollection) => {
              Button(col.name, { type: ButtonType.Normal })
                .height(30).fontSize(12).padding({ left: 12, right: 12 })
                .margin({ right: 6, bottom: 6 }).borderRadius(15)
                .backgroundColor(this.item.collectionId === col.id ? this.palette.accent : $r('app.color.surface_muted'))
                .fontColor(this.item.collectionId === col.id ? this.palette.onAccent : $r('app.color.text_secondary'))
                .enabled(!this.saving)
                .onClick(() => { this.setCollection(col.id); this.collectionsExpanded = false; })
            }, (col: SyncCollection): string => `${col.id}_${this.item.collectionId === col.id ? 1 : 0}`)
          }.width('100%')
        }.padding({ left: 14, right: 14, top: 10, bottom: 10 }).margin({ left: 12, right: 12, bottom: 6 })
          .backgroundColor($r('app.color.surface')).borderRadius(14)
      }

      if (this.tagsExpanded && this.connected) {
        Column({ space: 8 }) {
          Row() {
            Text('条目标签').fontSize(12).fontWeight(FontWeight.Medium).fontColor(this.palette.accent).layoutWeight(1)
            Button('收起').height(28).fontSize(12).backgroundColor(Color.Transparent)
              .fontColor($r('app.color.text_secondary'))
              .onClick(() => { this.tagsExpanded = false; })
          }.width('100%')

          if (this.tags.length > 0 || this.tagDraftNames.length > 0) {
            Flex({ wrap: FlexWrap.Wrap }) {
              ForEach(this.tags, (tag: SyncTag) => {
                Button(`#${tag.name}`, { type: ButtonType.Normal })
                  .height(28).fontSize(12).padding({ left: 10, right: 10 })
                  .margin({ right: 6, bottom: 6 }).borderRadius(14)
                  .backgroundColor(this.tagDraftNames.includes(tag.name) ? this.palette.accent : $r('app.color.surface_muted'))
                  .fontColor(this.tagDraftNames.includes(tag.name) ? this.palette.onAccent : $r('app.color.text_secondary'))
                  .onClick(() => { this.toggleDraftTag(tag.name); })
              }, (tag: SyncTag): string => `${tag.id}_${this.tagDraftNames.includes(tag.name) ? 1 : 0}`)
              ForEach(this.tagDraftNames.filter((n: string): boolean => !this.tags.some((t: SyncTag): boolean => t.name === n)), (custom: string) => {
                Button(`#${custom} ×`, { type: ButtonType.Normal })
                  .height(28).fontSize(12).padding({ left: 10, right: 10 })
                  .margin({ right: 6, bottom: 6 }).borderRadius(14)
                  .backgroundColor(this.palette.accent).fontColor(this.palette.onAccent)
                  .onClick(() => { this.toggleDraftTag(custom); })
              }, (custom: string): string => `custom_${custom}`)
            }.width('100%')
          }

          Row({ space: 8 }) {
            TextInput({ placeholder: '新增标签（回车或点击添加）', text: this.newTagInput })
              .layoutWeight(1).height(38).fontSize(13).borderRadius(10)
              .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
              .defaultFocus(false).enableKeyboardOnFocus(false)
              .onChange((val: string) => { this.newTagInput = val; })
              .onSubmit(() => { this.addDraftTagFromInput(); })
            Button('添加', { type: ButtonType.Normal })
              .height(38).padding({ left: 12, right: 12 }).fontSize(12).borderRadius(10)
              .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
              .enabled(this.newTagInput.trim().length > 0)
              .onClick(() => { this.addDraftTagFromInput(); })
            Button(this.saving ? '保存中…' : '保存', { type: ButtonType.Normal })
              .height(38).padding({ left: 14, right: 14 }).fontSize(12).borderRadius(10)
              .backgroundColor(this.palette.accent).fontColor(this.palette.onAccent)
              .enabled(!this.saving)
              .onClick(() => { this.saveTags(); })
          }.width('100%')
        }.padding({ left: 14, right: 14, top: 10, bottom: 10 }).margin({ left: 12, right: 12, bottom: 6 })
          .backgroundColor($r('app.color.surface')).borderRadius(14)
      }

      if (this.confirmTrash && this.connected) {
        Row({ space: 8 }) {
          Text('确认将此条目移入回收站？').fontSize(13).fontColor($r('app.color.error')).layoutWeight(1)
          Button('取消', { type: ButtonType.Normal })
            .height(30).padding({ left: 12, right: 12 }).fontSize(12).borderRadius(10)
            .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_secondary'))
            .onClick(() => { this.confirmTrash = false; })
          Button(this.saving ? '处理中…' : '确认移入', { type: ButtonType.Normal })
            .height(30).padding({ left: 12, right: 12 }).fontSize(12).borderRadius(10)
            .backgroundColor($r('app.color.error_soft')).fontColor($r('app.color.error'))
            .enabled(!this.saving)
            .onClick(() => { this.executeTrash(); })
        }.padding({ left: 14, right: 12, top: 8, bottom: 8 }).margin({ left: 12, right: 12, bottom: 6 })
          .backgroundColor($r('app.color.surface')).borderRadius(12)
      }

      if (this.localNotice || this.themedNotice) {
        Text(this.themedNotice || this.localNotice).fontSize(12).fontColor(this.palette.accent)
          .padding({ left: 16, right: 16, bottom: 6 }).width('100%')
      }

      Divider().color($r('app.color.border_subtle'))

      // 复用单个 ArkWebReader 实例渲染正文或 AI 重构阅读页 v3（支持系统深色模式、双链直达与鉴权离线图片）
      ArkWebReader({
        html: this.readerHtml(),
        baseUrl: this.serverOrigin,
        authToken: this.authToken,
        themeMode: this.settings.theme,
        onOpenWikiLink: (target: string) => { this.onOpenWikiLink(target); },
        onReaderAction: (action: string) => { this.handleReaderAction(action); }
      })
    }.width('100%').height('100%').backgroundColor($r('app.color.page_background'))
  }
}
