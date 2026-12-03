import { AppPreferences, previewLineCount } from '../services/AppPreferences';
import { panelMaterial } from '../services/ImmersiveAppearance';
import { ThemePalette } from '../services/ThemePalette';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { hapticTap } from '../services/Haptics';
import { pressFeedback } from '../services/InterfaceMotion';
import { relativeTime } from '../core/RelativeTime';
import {
  LibraryFilter,
  SyncCollection,
  SyncItem,
  SyncTag,
  isStaleUnreviewed,
  itemPreviewExcerpt,
  platformLabel,
  searchItems,
  sourceTierLabel,
  sourceTierOf
} from '../v2/SyncModel';
import { EmptyState } from './EmptyState';
import { PrimaryAction } from './Actions';

// 归知 2.0 知识库页签（M2-2）：离线优先列表、多维筛选（全部/待整理/收藏/笔记与批注/合集）、高权重全文检索与下拉增量同步。
@Component
export struct LibraryTab {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop @Watch('recomputeList') items: SyncItem[] = [];
  @Prop @Watch('recomputeList') collections: SyncCollection[] = [];
  @Prop @Watch('recomputeList') tags: SyncTag[] = [];
  @Prop connected: boolean = false;
  @Prop syncing: boolean = false;
  @Prop endOffset: number = 112;
  @Prop safeBottomVp: number = 0;
  @Prop settings: AppPreferences = new AppPreferences();

  @State @Watch('recomputeList') query: string = '';
  @State @Watch('recomputeList') activeFilter: string = 'all'; // all | stale | uncat | fav | t1 | archived | col:<id> | tag:<id>
  @State refreshing: boolean = false;
  @State shownLimit: number = 40;
  @State cachedFiltered: SyncItem[] = [];
  @State cachedActiveCount: number = 0;
  @State cachedStaleCount: number = 0;
  @State cachedUncategorizedCount: number = 0;
  @State cachedArchivedCount: number = 0;
  @State cachedT1Count: number = 0;
  @State cachedFavCount: number = 0;
  @State showFilterSheet: boolean = false;

  private collectionNameMap: Map<string, string> = new Map<string, string>();
  private tagNameMap: Map<string, string> = new Map<string, string>();
  private collectionCountMap: Map<string, number> = new Map<string, number>();
  private tagCountMap: Map<string, number> = new Map<string, number>();
  private previewCache: Map<string, string> = new Map<string, string>();
  private tierMap: Map<string, string> = new Map<string, string>();
  private tierTextMap: Map<string, string> = new Map<string, string>();

  onSync: () => Promise<void> = async () => {};
  onOpenItem: (item: SyncItem) => void = () => {};
  onOpenConnect: () => void = () => {};
  onOpenAsk: () => void = () => {};

  aboutToAppear(): void {
    this.recomputeList();
  }

  private recomputeList(): void {
    const now = Date.now();
    const colMap = new Map<string, string>();
    for (let i = 0; i < this.collections.length; i++) {
      colMap.set(this.collections[i].id, this.collections[i].name);
    }
    this.collectionNameMap = colMap;

    const tMap = new Map<string, string>();
    for (let i = 0; i < this.tags.length; i++) {
      tMap.set(this.tags[i].id, this.tags[i].name);
    }
    this.tagNameMap = tMap;

    const nextTier = new Map<string, string>();
    const nextTierText = new Map<string, string>();
    let activeTotal = 0;
    let stale = 0;
    let uncat = 0;
    let archived = 0;
    let t1 = 0;
    let fav = 0;
    const colCounts = new Map<string, number>();
    const tagCounts = new Map<string, number>();
    for (let i = 0; i < this.items.length; i++) {
      const it = this.items[i];
      if (it.deletedAt !== null) continue;
      const tier = sourceTierOf(it);
      if (it.status === 'archived') {
        archived++;
      } else {
        activeTotal++;
        if (!it.collectionId) uncat++;
        else colCounts.set(it.collectionId, (colCounts.get(it.collectionId) ?? 0) + 1);
        for (let j = 0; j < it.tagIds.length; j++) {
          tagCounts.set(it.tagIds[j], (tagCounts.get(it.tagIds[j]) ?? 0) + 1);
        }
        if (tier === 'T1') t1++;
        if (it.isFavorite) fav++;
      }
      if (isStaleUnreviewed(it, now)) stale++;
      nextTier.set(it.id, tier);
      nextTierText.set(it.id, sourceTierLabel(it));
    }
    this.tierMap = nextTier;
    this.tierTextMap = nextTierText;
    this.collectionCountMap = colCounts;
    this.tagCountMap = tagCounts;
    this.previewCache.clear();
    this.cachedActiveCount = activeTotal;
    this.cachedStaleCount = stale;
    this.cachedUncategorizedCount = uncat;
    this.cachedArchivedCount = archived;
    this.cachedT1Count = t1;
    this.cachedFavCount = fav;

    const f = new LibraryFilter();
    f.query = this.query;
    if (this.activeFilter === 'stale') f.staleOnly = true;
    else if (this.activeFilter === 'uncat') f.collectionId = '__uncategorized__';
    else if (this.activeFilter === 'fav') f.favoritesOnly = true;
    else if (this.activeFilter === 't1') f.tierFilter = 'T1';
    else if (this.activeFilter === 'archived') f.statusFilter = 'archived';
    else if (this.activeFilter.startsWith('col:')) f.collectionId = this.activeFilter.slice(4);
    else if (this.activeFilter.startsWith('tag:')) f.tagId = this.activeFilter.slice(4);
    this.cachedFiltered = searchItems(this.items, this.tags, f, now);
  }

  private collectionNameOf(id: string | null): string {
    if (!id) return '';
    return this.collectionNameMap.get(id) ?? '';
  }

  // 卡片底栏的合集 / 标签摘要：只显示真实合集名与 #标签；未归合集且无标签返回空串（不再逐行重复「未归合集」）。
  private collectionTagSummary(item: SyncItem): string {
    const col = this.collectionNameOf(item.collectionId);
    const tags = this.itemTagSummary(item);
    if (col !== '' && tags !== '') return `${col} · ${tags}`;
    return col !== '' ? col : tags;
  }

  // 兜底预览要清洗正文，只对渲染到的行计算并按「条目 + 更新时间」缓存，避免每次重建都重复扫描。
  private previewOf(item: SyncItem): string {
    const key = `${item.id}_${item.updatedAt}_${(item.summary || '').length}_${(item.content || '').length}_${(item.transcript || '').length}`;
    const cached = this.previewCache.get(key);
    if (cached !== undefined) return cached;
    const text = itemPreviewExcerpt(item);
    this.previewCache.set(key, text);
    return text;
  }

  private chipLabel(base: string, count: number): string {
    return `${base} ${count}`;
  }

  // 当前选中的是合集或标签：这两类只在「合集·筛选」面板里有完整入口，按钮用强调态提示。
  private filterSheetActive(): boolean {
    return this.activeFilter.startsWith('col:') || this.activeFilter.startsWith('tag:');
  }

  private selectFilter(key: string): void {
    if (this.activeFilter !== key) hapticTap(this.settings);
    this.activeFilter = key;
    this.shownLimit = 40;
  }

  private itemTagSummary(item: SyncItem): string {
    if (!item.tagIds || item.tagIds.length === 0) return '';
    const names: string[] = [];
    for (let i = 0; i < item.tagIds.length && names.length < 2; i++) {
      const name = this.tagNameMap.get(item.tagIds[i]);
      if (name) names.push(`#${name}`);
    }
    if (names.length === 0) return '';
    return item.tagIds.length > names.length ? `${names.join(' ')} +${item.tagIds.length - names.length}` : names.join(' ');
  }

  private platformOf(item: SyncItem): string {
    return platformLabel(item.platform || null, item.itemType || '');
  }

  private isTierT1(item: SyncItem): boolean {
    return (this.tierMap.get(item.id) ?? sourceTierOf(item)) === 'T1';
  }

  private tierBadgeText(item: SyncItem): string {
    return this.tierTextMap.get(item.id) ?? sourceTierLabel(item);
  }

  @Builder
  private FilterChip(key: string, label: string) {
    Button(label, { type: ButtonType.Normal })
      .height(34)
      .padding({ left: 12, right: 12 })
      .fontSize(13)
      .borderRadius(17)
      .backgroundColor(this.activeFilter === key ? this.palette.accent : $r('app.color.surface'))
      .fontColor(this.activeFilter === key ? this.palette.onAccent : $r('app.color.text_secondary'))
      .onClick(() => this.selectFilter(key))
  }

  // 「合集·筛选」面板内的可点胶囊：点选后切换筛选并关闭面板。
  @Builder
  private SheetChip(key: string, label: string) {
    Button(label, { type: ButtonType.Normal })
      .height(36)
      .padding({ left: 14, right: 14 })
      .fontSize(14)
      .borderRadius(18)
      .margin({ right: 8, bottom: 8 })
      .backgroundColor(this.activeFilter === key ? this.palette.accent : $r('app.color.surface_muted'))
      .fontColor(this.activeFilter === key ? this.palette.onAccent : $r('app.color.text_primary'))
      .onClick(() => {
        this.selectFilter(key);
        this.showFilterSheet = false;
      })
  }

  // bindSheet(FIT_CONTENT) 自带滚动容器，外层不再套无高度 Scroll（会塌陷为 1px）；胶囊用 Flex 换行排布。
  @Builder
  private FilterSheet() {
    Column({ space: 6 }) {
      Text('合集 · 筛选').fontSize(20).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
        .width('100%').margin({ bottom: 8 })

      Text('整理状态').fontSize(13).fontColor($r('app.color.text_tertiary')).width('100%')
      Flex({ wrap: FlexWrap.Wrap }) {
        this.SheetChip('all', this.chipLabel('全部', this.cachedActiveCount))
        this.SheetChip('t1', this.chipLabel('笔记与批注', this.cachedT1Count))
        this.SheetChip('stale', this.chipLabel('待整理', this.cachedStaleCount))
        this.SheetChip('uncat', this.chipLabel('未归合集', this.cachedUncategorizedCount))
        this.SheetChip('fav', this.chipLabel('收藏', this.cachedFavCount))
        this.SheetChip('archived', this.chipLabel('已归档', this.cachedArchivedCount))
      }.width('100%')

      if (this.collections.length > 0) {
        Text('合集').fontSize(13).fontColor($r('app.color.text_tertiary')).width('100%').margin({ top: 8 })
        Flex({ wrap: FlexWrap.Wrap }) {
          ForEach(this.collections, (col: SyncCollection) => {
            this.SheetChip(`col:${col.id}`, this.chipLabel(col.name, this.collectionCountMap.get(col.id) ?? 0))
          }, (col: SyncCollection): string => col.id)
        }.width('100%')
      }

      if (this.tags.length > 0) {
        Text('标签').fontSize(13).fontColor($r('app.color.text_tertiary')).width('100%').margin({ top: 8 })
        Flex({ wrap: FlexWrap.Wrap }) {
          ForEach(this.tags, (tag: SyncTag) => {
            this.SheetChip(`tag:${tag.id}`, this.chipLabel(`#${tag.name}`, this.tagCountMap.get(tag.id) ?? 0))
          }, (tag: SyncTag): string => tag.id)
        }.width('100%')
      }
    }.width('100%').padding({ left: 20, right: 20, top: 8, bottom: 24 + this.safeBottomVp }).alignItems(HorizontalAlign.Start)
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
        } else if (this.previewOf(item) !== '') {
          // 无批注：摘要 → 正文 → 文字稿 兜底预览，行数跟随设置页「内容预览」
          Text(this.previewOf(item)).fontSize(13).lineHeight(19).fontColor($r('app.color.text_secondary'))
            .maxLines(previewLineCount(this.settings)).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
        }

        Row({ space: 6 }) {
          // 信源徽章只给个人笔记 / 批注内容；外部剪藏是默认态，不逐条重复
          if (this.isTierT1(item)) {
            Text(this.tierBadgeText(item))
              .fontSize(11).fontColor(this.palette.accent)
              .padding({ left: 7, right: 7, top: 2, bottom: 2 }).borderRadius(6)
              .backgroundColor(this.palette.soft)
          }
          if (this.platformOf(item) !== '') {
            Text(this.platformOf(item))
              .fontSize(11).fontColor($r('app.color.text_secondary'))
              .padding({ left: 6, right: 6, top: 2, bottom: 2 }).borderRadius(6)
              .backgroundColor($r('app.color.surface_muted'))
          }
          if (item.transcript && item.transcript.trim().length > 0 && item.content && item.content.trim().length > 0) {
            Text('文字稿')
              .fontSize(11).fontColor(this.palette.accent)
              .padding({ left: 6, right: 6, top: 2, bottom: 2 }).borderRadius(6)
              .backgroundColor(this.palette.soft)
          }
          if (this.collectionTagSummary(item) !== '') {
            Text(this.collectionTagSummary(item))
              .fontSize(11).fontColor($r('app.color.text_tertiary'))
              .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
          } else {
            Blank().layoutWeight(1)
          }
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
                TextInput({ placeholder: '离线搜标题、批注与正文', text: this.query })
                  .layoutWeight(1).height(40).fontSize(14).backgroundColor(Color.Transparent)
                  .fontColor($r('app.color.text_primary'))
                  .defaultFocus(false).enableKeyboardOnFocus(false)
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

            // 筛选栏：左侧高频胶囊横向滚动（负外边距贴合屏幕左侧），右侧固定「合集·筛选」入口，合集 / 标签再多也不会挤没入口
            Row() {
              Scroll() {
                Row({ space: 8 }) {
                  this.FilterChip('all', this.chipLabel('全部', this.cachedActiveCount))
                  this.FilterChip('t1', this.chipLabel('笔记与批注', this.cachedT1Count))
                  this.FilterChip('stale', this.chipLabel('待整理', this.cachedStaleCount))
                  if (this.cachedUncategorizedCount > 0 || this.activeFilter === 'uncat') {
                    this.FilterChip('uncat', this.chipLabel('未归合集', this.cachedUncategorizedCount))
                  }
                  this.FilterChip('fav', this.chipLabel('收藏', this.cachedFavCount))
                  ForEach(this.collections, (col: SyncCollection) => {
                    this.FilterChip(`col:${col.id}`, col.name)
                  }, (col: SyncCollection): string => col.id)
                  ForEach(this.tags, (tag: SyncTag) => {
                    this.FilterChip(`tag:${tag.id}`, `#${tag.name}`)
                  }, (tag: SyncTag): string => tag.id)
                  if (this.cachedArchivedCount > 0 || this.activeFilter === 'archived') {
                    this.FilterChip('archived', `已归档 ${this.cachedArchivedCount}`)
                  }
                }.padding({ left: 20, right: 8 })
              }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).fadingEdge(true)
                .align(Alignment.Start).layoutWeight(1)

              Button({ type: ButtonType.Normal }) {
                Row({ space: 4 }) {
                  SymbolGlyph($r('sys.symbol.slider_horizontal_2')).fontSize(15)
                    .fontColor([this.filterSheetActive() ? this.palette.accent : $r('app.color.text_secondary')])
                  Text('合集·筛选').fontSize(13)
                    .fontColor(this.filterSheetActive() ? this.palette.accent : $r('app.color.text_secondary'))
                }
              }.height(34).padding({ left: 12, right: 12 }).borderRadius(17).margin({ right: 20 })
                .backgroundColor(this.filterSheetActive() ? this.palette.soft : $r('app.color.surface'))
                .accessibilityText('打开合集与标签筛选面板')
                .onClick(() => {
                  hapticTap(this.settings);
                  this.showFilterSheet = true;
                })
            }.width('calc(100% + 40vp)').margin({ left: -20 }).alignItems(VerticalAlign.Center)

            if (this.activeFilter === 'stale') {
              Text('待整理：尚未写批注、未归入合集，也未收藏的采集内容。')
                .fontSize(12).lineHeight(18).fontColor($r('app.color.text_secondary')).width('100%')
                .padding({ left: 12, right: 12, top: 8, bottom: 8 }).borderRadius(12)
                .backgroundColor($r('app.color.surface'))
            }
          }.width('100%').alignItems(HorizontalAlign.Start).padding({ bottom: 4 })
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
        } else if (this.cachedFiltered.length === 0) {
          ListItem() {
            EmptyState({
              icon: $r('sys.symbol.magnifyingglass'),
              title: this.items.length === 0 ? '暂无知识条目' : '没有匹配的条目',
              detail: this.items.length === 0 ? '下拉刷新从服务端同步，或切换到“收集”页记下第一条想法。' : '尝试更换关键词或切换筛选条件。'
            })
          }
        } else {
          ForEach(this.cachedFiltered.slice(0, this.shownLimit), (item: SyncItem) => {
            ListItem() {
              this.ItemRow(item)
            }
          }, (item: SyncItem): string => `${item.id}_${item.updatedAt}_${item.isFavorite ? 1 : 0}_${item.isPinned ? 1 : 0}_${item.status}_${item.tagIds.join(',')}`)

          if (this.cachedFiltered.length > this.shownLimit) {
            ListItem() {
              Button(`加载更多（剩余 ${this.cachedFiltered.length - this.shownLimit} 条）`, { type: ButtonType.Normal })
                .width('100%').height(46).borderRadius(14).fontSize(14)
                .backgroundColor($r('app.color.surface')).fontColor(this.palette.accent)
                .onClick(() => { this.shownLimit += 40; })
            }
          }
        }
      }.width('100%').height('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
        .padding({ left: 20, right: 20 })
        .contentEndOffset(this.endOffset)
        .clipContent(ContentClipMode.SAFE_AREA)
        .cachedCount(3)
        .scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
    }.pullUpToCancelRefresh(true).onRefreshing(() => {
      this.onSync().finally(() => { this.refreshing = false; });
    }).width('100%').height('100%')
      // ArkUI 单节点只有一个半模态槽位：本页仅此一个 bindSheet
      .bindSheet($$this.showFilterSheet, this.FilterSheet(), {
        height: SheetSize.FIT_CONTENT, dragBar: true, showClose: false,
        systemMaterial: panelMaterial(this.settings),
        onWillDismiss: (action: DismissSheetAction) => { this.showFilterSheet = false; action.dismiss(); }
      })
  }
}
