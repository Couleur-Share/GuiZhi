import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { pressFeedback } from '../services/InterfaceMotion';
import { relativeTime } from '../core/RelativeTime';
import {
  LibraryFilter,
  SyncCollection,
  SyncItem,
  SyncTag,
  isStaleUnreviewed,
  searchItems,
  sourceTierLabel,
  sourceTierOf
} from '../v2/SyncModel';
import { EmptyState } from './EmptyState';
import { PrimaryAction } from './Actions';

// 归知 2.0 知识库页签（M2-2）：离线优先列表、多维筛选（全部/待消化/收藏/个人真知/合集）、高权重全文检索与下拉增量同步。
@Component
export struct LibraryTab {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop items: SyncItem[] = [];
  @Prop collections: SyncCollection[] = [];
  @Prop tags: SyncTag[] = [];
  @Prop connected: boolean = false;
  @Prop syncing: boolean = false;
  @Prop syncStatus: string = '';
  @Prop endOffset: number = 112;
  @Prop settings: AppPreferences = new AppPreferences();

  @State query: string = '';
  @State activeFilter: string = 'all'; // all | stale | fav | t1 | col:<id>
  @State refreshing: boolean = false;
  @State shownLimit: number = 40;

  onSync: () => Promise<void> = async () => {};
  onOpenItem: (item: SyncItem) => void = () => {};
  onOpenConnect: () => void = () => {};
  onOpenAsk: () => void = () => {};

  private staleCount(): number {
    const now = Date.now();
    let n = 0;
    for (let i = 0; i < this.items.length; i++) {
      if (isStaleUnreviewed(this.items[i], now)) n++;
    }
    return n;
  }

  private filteredItems(): SyncItem[] {
    const f = new LibraryFilter();
    f.query = this.query;
    if (this.activeFilter === 'stale') f.staleOnly = true;
    else if (this.activeFilter === 'fav') f.favoritesOnly = true;
    else if (this.activeFilter === 't1') f.tierFilter = 'T1';
    else if (this.activeFilter.startsWith('col:')) f.collectionId = this.activeFilter.slice(4);
    return searchItems(this.items, this.tags, f, Date.now());
  }

  private collectionNameOf(id: string | null): string {
    if (!id) return '未归合集';
    for (let i = 0; i < this.collections.length; i++) {
      if (this.collections[i].id === id) return this.collections[i].name;
    }
    return '未归合集';
  }

  @Builder
  private FilterChip(key: string, label: string) {
    Button(label, { type: ButtonType.Normal })
      .height(34)
      .padding({ left: 14, right: 14 })
      .fontSize(13)
      .borderRadius(17)
      .backgroundColor(this.activeFilter === key ? this.palette.accent : $r('app.color.surface'))
      .fontColor(this.activeFilter === key ? Color.White : $r('app.color.text_secondary'))
      .onClick(() => {
        this.activeFilter = key;
        this.shownLimit = 40;
      })
  }

  @Builder
  private ItemRow(item: SyncItem) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: 6 }) {
        Row({ space: 6 }) {
          if (item.isPinned) {
            SymbolGlyph($r('sys.symbol.pin_fill')).fontSize(13).fontColor([this.palette.accent])
          }
          Text(item.title || '无标题').fontSize(16).fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_primary')).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          if (item.isFavorite) {
            SymbolGlyph($r('sys.symbol.star_fill')).fontSize(14).fontColor([this.palette.accent])
          }
        }.width('100%')

        if (item.userNote && item.userNote.trim()) {
          Text(`批注：${item.userNote.trim()}`).fontSize(13).lineHeight(19).fontColor(this.palette.accent)
            .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
        } else if (item.summary && item.summary.trim()) {
          Text(item.summary.trim()).fontSize(13).lineHeight(19).fontColor($r('app.color.text_secondary'))
            .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
        }

        Row({ space: 8 }) {
          Text(`${sourceTierOf(item)} · ${sourceTierLabel(item)}`)
            .fontSize(11).fontColor(sourceTierOf(item) === 'T1' ? this.palette.accent : $r('app.color.text_tertiary'))
            .padding({ left: 7, right: 7, top: 2, bottom: 2 }).borderRadius(6)
            .backgroundColor(sourceTierOf(item) === 'T1' ? this.palette.soft : $r('app.color.surface_muted'))
          Text(this.collectionNameOf(item.collectionId)).fontSize(11).fontColor($r('app.color.text_tertiary'))
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
          Text(relativeTime(item.updatedAt, Date.now())).fontSize(11).fontColor($r('app.color.text_tertiary'))
        }.width('100%')
      }.alignItems(HorizontalAlign.Start).width('100%').padding(16)
    }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(16)
      .clickEffect(pressFeedback(this.settings))
      .onClick(() => this.onOpenItem(item))
  }

  build() {
    Refresh({ refreshing: $$this.refreshing }) {
      List({ space: 10 }) {
        ListItem() {
          Column({ space: 10 }) {
            // 搜索框 + 全库 AI 问答入口
            Row({ space: 8 }) {
              Row({ space: 8 }) {
                SymbolGlyph($r('sys.symbol.magnifyingglass')).fontSize(18).fontColor([$r('app.color.text_tertiary')])
                TextInput({ placeholder: '搜索标题、批注、标签与正文（离线可用）', text: this.query })
                  .layoutWeight(1).height(40).fontSize(14).backgroundColor(Color.Transparent)
                  .fontColor($r('app.color.text_primary'))
                  .onChange((val: string) => { this.query = val; this.shownLimit = 40; })
                if (this.query.length > 0) {
                  Button('清除').height(32).fontSize(12).backgroundColor(Color.Transparent)
                    .fontColor($r('app.color.text_secondary')).onClick(() => { this.query = ''; })
                }
              }.padding({ left: 14, right: 8 }).height(46).layoutWeight(1)
                .backgroundColor($r('app.color.surface')).borderRadius(14)

              if (this.connected) {
                Button({ type: ButtonType.Normal }) {
                  Row({ space: 4 }) {
                    SymbolGlyph($r('sys.symbol.message')).fontSize(16).fontColor([this.palette.accent])
                    Text('问 AI').fontSize(13).fontWeight(FontWeight.Medium).fontColor(this.palette.accent)
                  }
                }.height(46).padding({ left: 12, right: 12 }).borderRadius(14)
                  .backgroundColor(this.palette.soft)
                  .accessibilityText('打开全库 AI 问答')
                  .onClick(this.onOpenAsk)
              }
            }.width('100%')

            // 筛选胶囊条
            Scroll() {
              Row({ space: 8 }) {
                this.FilterChip('all', `全部 ${this.items.length}`)
                this.FilterChip('t1', 'T1 个人真知')
                this.FilterChip('stale', `待消化 ${this.staleCount()}`)
                this.FilterChip('fav', '收藏')
                ForEach(this.collections, (col: SyncCollection) => {
                  this.FilterChip(`col:${col.id}`, col.name)
                }, (col: SyncCollection): string => col.id)
              }.padding({ right: 8 })
            }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).width('100%')

            if (this.syncing && this.syncStatus) {
              Text(this.syncStatus).fontSize(12).fontColor(this.palette.accent).width('100%')
            }
          }.width('100%').padding({ bottom: 4 })
        }

        if (!this.connected && this.items.length === 0) {
          ListItem() {
            Column({ space: 14 }) {
              EmptyState({
                icon: $r('sys.symbol.book'),
                title: '尚未连接归知 2.0 服务端',
                detail: '连接你的自托管 guizhi-server 后即可同步全部知识库与 Wiki，并支持离线阅读。'
              })
              PrimaryAction({
                label: '立即连接服务端',
                icon: $r('sys.symbol.link'),
                settings: this.settings,
                onAction: this.onOpenConnect
              })
            }.width('100%')
          }
        } else if (this.filteredItems().length === 0) {
          ListItem() {
            EmptyState({
              icon: $r('sys.symbol.magnifyingglass'),
              title: this.items.length === 0 ? '暂无知识条目' : '没有匹配的条目',
              detail: this.items.length === 0 ? '下拉刷新从服务端同步，或切换到“收集”页记下第一条想法。' : '尝试更换关键词或切换筛选条件。'
            })
          }
        } else {
          ForEach(this.filteredItems().slice(0, this.shownLimit), (item: SyncItem) => {
            ListItem() {
              this.ItemRow(item)
            }
          }, (item: SyncItem): string => `${item.id}_${item.updatedAt}_${item.isFavorite ? 1 : 0}`)

          if (this.filteredItems().length > this.shownLimit) {
            ListItem() {
              Button(`加载更多（剩余 ${this.filteredItems().length - this.shownLimit} 条）`, { type: ButtonType.Normal })
                .width('100%').height(46).borderRadius(14).fontSize(14)
                .backgroundColor($r('app.color.surface')).fontColor(this.palette.accent)
                .onClick(() => { this.shownLimit += 40; })
            }
          }
        }
      }.width('100%').height('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
        .padding({ left: 20, right: 20, bottom: this.endOffset })
        .scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
    }.onRefreshing(() => {
      this.onSync().finally(() => { this.refreshing = false; });
    }).width('100%').height('100%')
  }
}
