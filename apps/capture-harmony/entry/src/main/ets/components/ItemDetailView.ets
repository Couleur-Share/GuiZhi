import { common } from '@kit.AbilityKit';
import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { ItemUpdatePatch } from '../services/ServerClient';
import {
  SyncCollection,
  SyncItem,
  SyncTag,
  sourceTierLabel,
  sourceTierOf
} from '../v2/SyncModel';
import { ThemedReadingResponse, hasThemedReadingContent } from '../v2/AskModel';
import { ReaderThemeOptions, renderItemReaderHtml, renderThemedReadingDocument } from '../v2/ReaderHtml';
import { ArkWebReader } from './ArkWebReader';
import { SecondaryAction } from './Actions';

// 知识库条目详情页（M2-3 / M3 打磨）：
// 1. 原生顶部操作栏（围绕本文 AI 提问 / 收藏 / 合集 / 原文链接）
// 2. 紧凑可折叠「个人批注」条（未展开仅占单行，释放正文阅读空间）
// 3. 「原文 / AI 阅读页」切换，复用单个 ArkWebReader 实例避免重建 Web 内核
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

  @State noteExpanded: boolean = false;
  @State editingNote: boolean = false;
  @State noteDraft: string = '';
  @State localNotice: string = '';
  @State viewMode: string = 'body'; // body | themed
  @State themedLoading: boolean = false;
  @State themedHtml: string = '';
  @State themedNotice: string = '';
  private lastItemId: string = '';

  onBack: () => void = () => {};
  onUpdate: (id: string, patch: ItemUpdatePatch) => Promise<void> = async () => {};
  onAskArticle: () => void = () => {};
  onFetchThemed: (itemId: string) => Promise<ThemedReadingResponse> = async () => new ThemedReadingResponse();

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

  private readerHtml(): string {
    if (this.viewMode === 'themed' && this.themedHtml) {
      return this.themedHtml;
    }
    const opts = new ReaderThemeOptions();
    opts.themeMode = this.settings.theme || 'system';
    opts.dark = this.settings.theme === 'dark';
    opts.accentHex = '#2563EB';
    opts.serverOrigin = this.serverOrigin;
    return renderItemReaderHtml(this.item, this.collectionName(), this.tagNames(), opts);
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
      const res = await this.onFetchThemed(this.item.id);
      if (hasThemedReadingContent(res)) {
        const opts = new ReaderThemeOptions();
        opts.themeMode = this.settings.theme || 'system';
        opts.dark = this.settings.theme === 'dark';
        opts.accentHex = '#2563EB';
        opts.serverOrigin = this.serverOrigin;
        this.themedHtml = renderThemedReadingDocument(res, opts);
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
      await this.onUpdate(this.item.id, { userNote: this.noteDraft.trim() });
      this.editingNote = false;
      this.noteExpanded = false;
      this.localNotice = '个人批注已保存并同步';
    } catch (err) {
      this.localNotice = (err as Error).message || '保存批注失败';
    }
  }

  private async toggleFavorite(): Promise<void> {
    try {
      await this.onUpdate(this.item.id, { isFavorite: !this.item.isFavorite });
    } catch (err) {
      this.localNotice = (err as Error).message || '更新收藏状态失败';
    }
  }

  private async setCollection(collectionId: string | null): Promise<void> {
    try {
      await this.onUpdate(this.item.id, { collectionId: collectionId });
      this.localNotice = '合集归属已更新';
    } catch (err) {
      this.localNotice = (err as Error).message || '更新合集失败';
    }
  }

  private openSource(): void {
    if (!this.item.sourceUri || !/^https?:\/\//i.test(this.item.sourceUri)) return;
    try {
      const ctx = this.getUIContext().getHostContext() as common.UIAbilityContext;
      ctx.openLink(this.item.sourceUri, { appLinkingOnly: false }).catch(() => {});
    } catch {}
  }

  private collectionMenuItems(): Array<MenuElement> {
    const list: Array<MenuElement> = [
      { value: '未归合集', action: () => { this.setCollection(null); } }
    ];
    for (let i = 0; i < this.collections.length; i++) {
      const col = this.collections[i];
      list.push({ value: col.name, action: () => { this.setCollection(col.id); } });
    }
    return list;
  }

  build() {
    Column({ space: 0 }) {
      // 顶部原生操作栏
      Row({ space: 8 }) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.chevron_left')).fontSize(20).fontColor([$r('app.color.text_primary')])
        }.width(40).height(40).backgroundColor($r('app.color.surface')).accessibilityText('返回列表')
          .onClick(this.onBack)

        Column({ space: 2 }) {
          Text(this.item.title || '无标题').fontSize(16).fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_primary')).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(`${sourceTierOf(this.item)} · ${sourceTierLabel(this.item)} · ${this.collectionName()}`)
            .fontSize(12).fontColor($r('app.color.text_secondary')).maxLines(1)
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)

        if (this.connected) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.message')).fontSize(18).fontColor([this.palette.accent])
          }.width(40).height(40).backgroundColor(this.palette.soft)
            .accessibilityText('围绕本文向 AI 提问')
            .onClick(this.onAskArticle)

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(this.item.isFavorite ? $r('sys.symbol.star_fill') : $r('sys.symbol.star'))
              .fontSize(20).fontColor([this.item.isFavorite ? this.palette.accent : $r('app.color.text_secondary')])
          }.width(40).height(40).backgroundColor($r('app.color.surface')).enabled(!this.saving)
            .accessibilityText(this.item.isFavorite ? '取消收藏' : '收藏')
            .onClick(() => { this.toggleFavorite(); })

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.folder')).fontSize(18).fontColor([$r('app.color.text_secondary')])
          }.width(40).height(40).backgroundColor($r('app.color.surface')).enabled(!this.saving)
            .accessibilityText('切换合集')
            .bindMenu(this.collectionMenuItems())
        }

        if (this.item.sourceUri) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.link')).fontSize(18).fontColor([$r('app.color.text_secondary')])
          }.width(40).height(40).backgroundColor($r('app.color.surface')).accessibilityText('打开原文链接')
            .onClick(() => { this.openSource(); })
        }
      }.width('100%').padding({ left: 16, right: 16, top: 8, bottom: 6 })

      // 紧凑阅读工具条：左侧个人批注胶囊 + 右侧「正文 / AI 阅读」切换
      Row({ space: 8 }) {
        Button({ type: ButtonType.Normal }) {
          Row({ space: 6 }) {
            SymbolGlyph($r('sys.symbol.square_and_pencil')).fontSize(14).fontColor([this.palette.accent])
            Text(this.item.userNote && this.item.userNote.trim()
              ? `批注：${this.item.userNote.trim()}`
              : '记录个人批注（升为 T1）')
              .fontSize(12)
              .fontColor(this.item.userNote && this.item.userNote.trim()
                ? $r('app.color.text_primary')
                : $r('app.color.text_secondary'))
              .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
          }.width('100%')
        }.layoutWeight(1).height(34).padding({ left: 12, right: 10 }).borderRadius(12)
          .backgroundColor($r('app.color.surface'))
          .onClick(() => {
            if (this.noteExpanded) {
              this.noteExpanded = false;
              this.editingNote = false;
            } else {
              this.noteDraft = this.item.userNote || '';
              this.noteExpanded = true;
              if (this.connected && !(this.item.userNote && this.item.userNote.trim())) {
                this.editingNote = true;
              }
            }
          })

        if (this.connected) {
          Row({ space: 2 }) {
            Button('正文', { type: ButtonType.Normal })
              .height(30).padding({ left: 10, right: 10 }).fontSize(12).borderRadius(10)
              .backgroundColor(this.viewMode === 'body' ? this.palette.accent : Color.Transparent)
              .fontColor(this.viewMode === 'body' ? Color.White : $r('app.color.text_secondary'))
              .onClick(() => { this.viewMode = 'body'; this.themedNotice = ''; })
            Button(this.themedLoading ? '加载…' : 'AI 阅读', { type: ButtonType.Normal })
              .height(30).padding({ left: 10, right: 10 }).fontSize(12).borderRadius(10)
              .backgroundColor(this.viewMode === 'themed' ? this.palette.accent : Color.Transparent)
              .fontColor(this.viewMode === 'themed' ? Color.White : $r('app.color.text_secondary'))
              .enabled(!this.themedLoading)
              .onClick(() => { this.switchToThemed(); })
          }.padding(2).backgroundColor($r('app.color.surface')).borderRadius(12)
        }
      }.width('100%').padding({ left: 12, right: 12, bottom: 6 })

      // 展开后的个人批注编辑器（折叠时完全不占阅读空间）
      if (this.noteExpanded) {
        Column({ space: 8 }) {
          Row() {
            Text('个人批注 · T1 高权重信源').fontSize(12).fontWeight(FontWeight.Medium).fontColor(this.palette.accent).layoutWeight(1)
            if (this.connected) {
              Button(this.editingNote ? '取消' : '编辑')
                .height(28).fontSize(12).backgroundColor(Color.Transparent).fontColor(this.palette.accent)
                .onClick(() => {
                  this.noteDraft = this.item.userNote || '';
                  this.editingNote = !this.editingNote;
                })
            }
            Button('收起').height(28).fontSize(12).backgroundColor(Color.Transparent)
              .fontColor($r('app.color.text_secondary'))
              .onClick(() => { this.noteExpanded = false; this.editingNote = false; })
          }.width('100%')

          if (this.editingNote) {
            TextArea({ placeholder: '记录你的结论、判断或复盘要点（检索与 AI 问答优先采用）', text: this.noteDraft })
              .height(92).fontSize(14).borderRadius(10)
              .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
              .onChange((val: string) => { this.noteDraft = val; })
            SecondaryAction({
              label: this.saving ? '正在保存…' : '保存批注',
              active: !this.saving,
              settings: this.settings,
              onAction: () => { this.saveNote(); }
            })
          } else if (this.item.userNote && this.item.userNote.trim()) {
            Text(this.item.userNote).fontSize(13).lineHeight(20).fontColor($r('app.color.text_primary'))
              .copyOption(CopyOptions.LocalDevice).width('100%')
          } else {
            Text('尚未填写个人批注。连接服务端后可补充自己的结论并升为 T1 个人真知。')
              .fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
          }
        }.padding({ left: 14, right: 14, top: 10, bottom: 10 }).margin({ left: 12, right: 12, bottom: 6 })
          .backgroundColor($r('app.color.surface')).borderRadius(14)
      }

      if (this.localNotice || this.themedNotice) {
        Text(this.themedNotice || this.localNotice).fontSize(12).fontColor(this.palette.accent)
          .padding({ left: 16, right: 16, bottom: 6 }).width('100%')
      }

      // 复用单个 ArkWebReader 实例渲染正文或 AI 重构阅读页 v3（支持系统深色模式与鉴权离线图片）
      ArkWebReader({
        html: this.readerHtml(),
        baseUrl: this.serverOrigin,
        authToken: this.authToken,
        themeMode: this.settings.theme
      })
    }.width('100%').height('100%').backgroundColor($r('app.color.page_background'))
  }
}
