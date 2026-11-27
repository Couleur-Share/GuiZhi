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
import { ReaderThemeOptions, renderItemReaderHtml } from '../v2/ReaderHtml';
import { ArkWebReader } from './ArkWebReader';
import { SecondaryAction } from './Actions';

// 知识库条目详情页（M2-3）：原生顶部栏 + 个人批注（user_note）编辑卡 + 内嵌 ArkWeb 正文渲染。
@Component
export struct ItemDetailView {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop item: SyncItem;
  @Prop collections: SyncCollection[] = [];
  @Prop tags: SyncTag[] = [];
  @Prop serverOrigin: string = '';
  @Prop authToken: string = '';
  @Prop connected: boolean = false;
  @Prop saving: boolean = false;
  @Prop settings: AppPreferences = new AppPreferences();

  @State editingNote: boolean = false;
  @State noteDraft: string = '';
  @State localNotice: string = '';

  onBack: () => void = () => {};
  onUpdate: (id: string, patch: ItemUpdatePatch) => Promise<void> = async () => {};
  onAskArticle: () => void = () => {};

  aboutToAppear(): void {
    this.noteDraft = this.item.userNote || '';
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
    const opts = new ReaderThemeOptions();
    opts.dark = this.settings.theme === 'dark';
    opts.accentHex = '#2563EB';
    opts.serverOrigin = this.serverOrigin;
    return renderItemReaderHtml(this.item, this.collectionName(), this.tagNames(), opts);
  }

  private async saveNote(): Promise<void> {
    this.localNotice = '';
    try {
      await this.onUpdate(this.item.id, { userNote: this.noteDraft.trim() });
      this.editingNote = false;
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
      }.width('100%').padding({ left: 16, right: 16, top: 8, bottom: 8 })

      // 个人批注（user_note）原生快捷编辑区
      Column({ space: 8 }) {
        Row() {
          Text('个人批注 · T1 高权重信源').fontSize(12).fontWeight(FontWeight.Medium).fontColor(this.palette.accent).layoutWeight(1)
          if (this.connected) {
            Button(this.editingNote ? '取消' : (this.item.userNote ? '编辑' : '添加批注'))
              .height(30).fontSize(12).backgroundColor(Color.Transparent).fontColor(this.palette.accent)
              .onClick(() => {
                if (this.editingNote) {
                  this.noteDraft = this.item.userNote || '';
                  this.editingNote = false;
                } else {
                  this.noteDraft = this.item.userNote || '';
                  this.editingNote = true;
                }
              })
          }
        }.width('100%')

        if (this.editingNote) {
          TextArea({ placeholder: '记录你的结论、判断或复盘要点（检索与 AI 问答优先采用）', text: this.noteDraft })
            .height(92).fontSize(14).borderRadius(10)
            .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
            .onChange((val: string) => { this.noteDraft = val; })
          Row({ space: 8 }) {
            SecondaryAction({
              label: this.saving ? '正在保存…' : '保存批注',
              active: !this.saving,
              settings: this.settings,
              onAction: () => { this.saveNote(); }
            })
          }.width('100%')
        } else if (this.item.userNote && this.item.userNote.trim()) {
          Text(this.item.userNote).fontSize(13).lineHeight(20).fontColor($r('app.color.text_primary'))
            .maxLines(4).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
        } else {
          Text('尚未填写个人批注。补充几句自己的结论可将条目升为 T1 个人真知。')
            .fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
        }

        if (this.localNotice) {
          Text(this.localNotice).fontSize(12).fontColor(this.palette.accent).width('100%')
        }
      }.padding({ left: 16, right: 16, top: 10, bottom: 10 }).margin({ left: 12, right: 12, bottom: 8 })
        .backgroundColor($r('app.color.surface')).borderRadius(14)

      // 内嵌 ArkWeb 阅读器（支持鉴权图片加载与离线本地缓存）
      ArkWebReader({ html: this.readerHtml(), baseUrl: this.serverOrigin, authToken: this.authToken })
    }.width('100%').height('100%').backgroundColor($r('app.color.page_background'))
  }
}
