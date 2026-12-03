import { AppPreferences } from '../services/AppPreferences';
import { hapticTap } from '../services/Haptics';
import { panelMaterial } from '../services/ImmersiveAppearance';
import { ThemePalette } from '../services/ThemePalette';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { pressFeedback } from '../services/InterfaceMotion';
import { relativeTime } from '../core/RelativeTime';
import {
  SyncCollection,
  SyncItem,
  SyncWikiPage,
  WikiSortMode,
  buildItemCollectionIndex,
  computeWikiLinkCounts,
  distinctWikiAliases,
  filterAndSortWikiPages,
  findWikiBacklinks,
  hasLegacyMissingWikiSources,
  scopeWikiPages,
  wikiCollectionCounts,
  wikiKindLabel,
  wikiSourceItemIds
} from '../v2/SyncModel';
import { ReaderThemeOptions, renderWikiReaderHtml } from '../v2/ReaderHtml';
import { ArkWebReader } from './ArkWebReader';
import { EmptyState } from './EmptyState';
import { PrimaryAction } from './Actions';

interface WikiKindChip {
  key: string;
  label: string;
}

interface WikiCollectionChip {
  id: string;
  label: string;
}

// 列表卡片的预计算元信息：别名行、双向关联数、来源合集名 / 来源篇数，避免列表渲染期逐行重复解析。
interface WikiCardMeta {
  aliasLine: string;
  linkCount: number;
  sourceLabel: string;
}

// 归知 2.0 Wiki 页签（M2-2 / M2-3 / M3 打磨）：
// 当前打开的 Wiki 页由 @Entry Index.ets 持有，支持词条双链跳转、反向链接、来源条目回溯与多级返回栈；
// 列表支持类型胶囊、来源合集筛选与排序（「排序·筛选」面板），搜索与「问 AI」入口对齐知识库页。
@Component
export struct WikiTab {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop @Watch('recomputeIndex') pages: SyncWikiPage[] = [];
  @Prop @Watch('recomputeIndex') items: SyncItem[] = [];
  @Prop @Watch('recomputeIndex') collections: SyncCollection[] = [];
  @Prop activePage: SyncWikiPage | null = null;
  @Prop backLabel: string = '';
  @Prop connected: boolean = false;
  @Prop serverOrigin: string = '';
  @Prop authToken: string = '';
  @Prop endOffset: number = 112;
  @Prop safeBottomVp: number = 0;
  @Prop settings: AppPreferences = new AppPreferences();

  @State @Watch('recomputeList') query: string = '';
  @State @Watch('recomputeList') activeKind: string = '';
  @State @Watch('recomputeList') activeCollection: string = '';
  @State @Watch('recomputeList') sortMode: WikiSortMode = 'recent';
  @State shownLimit: number = 40;
  @State refreshing: boolean = false;
  @State showFilterSheet: boolean = false;
  @State cachedPages: SyncWikiPage[] = [];
  @State kindChips: WikiKindChip[] = [];
  @State collectionChips: WikiCollectionChip[] = [];
  @State scopedBaseCount: number = 0;
  @State sourcesMissing: boolean = false;

  private linkCounts: Map<string, number> = new Map<string, number>();
  private metaMap: Map<string, WikiCardMeta> = new Map<string, WikiCardMeta>();
  private allKinds: Set<string> = new Set<string>();

  onSync: () => Promise<void> = async () => {};
  onOpenConnect: () => void = () => {};
  onOpenAsk: () => void = () => {};
  onOfflineRefresh: () => void = () => {};
  onSelectPage: (page: SyncWikiPage | null) => void = () => {};
  onBackFromPage: () => void = () => {};
  onOpenWikiLink: (target: string) => void = () => {};
  onOpenItemLink: (itemId: string) => void = () => {};

  aboutToAppear(): void {
    this.recomputeIndex();
  }

  // 词条 / 条目 / 合集变化时重建预计算索引（双链数、卡片元信息），再刷新列表。
  private recomputeIndex(): void {
    this.linkCounts = computeWikiLinkCounts(this.pages);
    const itemCollection = buildItemCollectionIndex(this.items);
    const collectionNames = new Map<string, string>();
    for (let i = 0; i < this.collections.length; i++) {
      collectionNames.set(this.collections[i].id, this.collections[i].name);
    }
    const nextMeta = new Map<string, WikiCardMeta>();
    const kinds = new Set<string>();
    for (let i = 0; i < this.pages.length; i++) {
      const p = this.pages[i];
      const aliases = distinctWikiAliases(p.title, p.aliasesJson);
      const sourceIds = wikiSourceItemIds(p);
      let sourceLabel = '';
      for (let j = 0; j < sourceIds.length && sourceLabel === ''; j++) {
        const cid = itemCollection.get(sourceIds[j]);
        const name = cid === undefined ? undefined : collectionNames.get(cid);
        if (name) sourceLabel = name;
      }
      if (sourceLabel === '' && sourceIds.length > 0) sourceLabel = `${sourceIds.length} 篇来源`;
      const meta: WikiCardMeta = {
        aliasLine: aliases.length > 0 ? `别名：${aliases.slice(0, 4).join(' · ')}` : '',
        linkCount: this.linkCounts.get(p.id) ?? 0,
        sourceLabel: sourceLabel
      };
      nextMeta.set(p.id, meta);
      const k = (p.kind || '').trim();
      if (k) kinds.add(k);
    }
    this.metaMap = nextMeta;
    this.allKinds = kinds;
    this.sourcesMissing = hasLegacyMissingWikiSources(this.pages);
    if (this.activeKind && !kinds.has(this.activeKind)) this.activeKind = '';
    if (this.activeCollection && !this.collections.some((c: SyncCollection): boolean => c.id === this.activeCollection)) {
      this.activeCollection = '';
    }
    this.recomputeList();
  }

  private recomputeList(): void {
    // 分类胶囊计数基于「已应用来源合集」的范围；当前选中的类型即使在该合集内为 0 也保留，避免胶囊凭空消失。
    const scoped = scopeWikiPages(this.pages, this.items, '', this.activeCollection);
    const kindCounts = new Map<string, number>();
    for (let i = 0; i < scoped.length; i++) {
      const k = (scoped[i].kind || '').trim();
      if (k) kindCounts.set(k, (kindCounts.get(k) ?? 0) + 1);
    }
    if (this.activeKind && !kindCounts.has(this.activeKind)) kindCounts.set(this.activeKind, 0);
    const chips: WikiKindChip[] = [{ key: '', label: `全部 ${scoped.length}` }];
    const entries = Array.from(kindCounts.entries()).sort((a: [string, number], b: [string, number]): number => b[1] - a[1]);
    for (let i = 0; i < entries.length; i++) {
      chips.push({ key: entries[i][0], label: `${wikiKindLabel(entries[i][0])} ${entries[i][1]}` });
    }
    this.kindChips = chips;
    this.scopedBaseCount = this.activeKind ? (kindCounts.get(this.activeKind) ?? 0) : scoped.length;

    // 来源合集胶囊：仅展示在当前类型下有词条的合集；已选中的合集始终保留。
    const colCounts = wikiCollectionCounts(this.pages, this.items, this.activeKind);
    const colChips: WikiCollectionChip[] = [];
    for (let i = 0; i < this.collections.length; i++) {
      const col = this.collections[i];
      const n = colCounts.get(col.id) ?? 0;
      if (n > 0 || col.id === this.activeCollection) colChips.push({ id: col.id, label: `${col.name} ${n}` });
    }
    this.collectionChips = colChips;

    this.cachedPages = filterAndSortWikiPages(this.pages, this.items, this.query, this.activeKind,
      this.activeCollection, this.sortMode, this.linkCounts);
  }

  private metaOf(page: SyncWikiPage): WikiCardMeta {
    const meta = this.metaMap.get(page.id);
    if (meta !== undefined) return meta;
    const empty: WikiCardMeta = { aliasLine: '', linkCount: 0, sourceLabel: '' };
    return empty;
  }

  private collectionName(id: string): string {
    const col = this.collections.find((c: SyncCollection): boolean => c.id === id);
    return col ? col.name : '';
  }

  // 搜索栏占位符：未限定范围时强调离线全库，限定类型 / 来源合集后提示当前范围页数。
  private searchPlaceholder(): string {
    if (!this.activeKind && !this.activeCollection) return `离线搜 ${this.pages.length} 页标题、别名与正文`;
    const parts: string[] = [];
    if (this.activeKind) parts.push(wikiKindLabel(this.activeKind));
    if (this.activeCollection) parts.push(this.collectionName(this.activeCollection) || '来源合集');
    const scopeLabel = parts.join(' · ');
    // 搜索框右侧并列「问 AI」，可用宽度约 14.5 个汉字：范围名短则带「含别名与正文」，较长则截断范围名。
    if (scopeLabel.length <= 4) return `搜 ${this.scopedBaseCount} 页${scopeLabel}（含别名与正文）`;
    const shortScope = scopeLabel.length > 6 ? `${scopeLabel.slice(0, 6)}` : scopeLabel;
    return `搜 ${this.scopedBaseCount} 页「${shortScope}」正文`;
  }

  private sortLabel(mode: WikiSortMode): string {
    return mode === 'links' ? '关联最多' : (mode === 'title' ? '标题排序' : '最近更新');
  }

  // 右侧固定胶囊文案：默认显示排序；选中来源合集时浓缩为合集名（非默认排序则前缀排序）。
  private pillLabel(): string {
    if (!this.activeCollection) return this.sortLabel(this.sortMode);
    const name = this.collectionName(this.activeCollection) || '来源合集';
    return this.sortMode === 'recent' ? name : `${this.sortLabel(this.sortMode)} · ${name}`;
  }

  private pillActive(): boolean {
    return this.sortMode !== 'recent' || this.activeCollection !== '';
  }

  private selectAndClose(change: () => void): void {
    hapticTap(this.settings);
    change();
    this.shownLimit = 40;
    this.showFilterSheet = false;
  }

  // 阅读页「来源条目」：按 sourceItemIds 顺序取本机未删除的条目，尚未同步到本机的忽略。
  private sourceItemsOf(page: SyncWikiPage): SyncItem[] {
    const ids = wikiSourceItemIds(page);
    const out: SyncItem[] = [];
    for (let i = 0; i < ids.length; i++) {
      const found = this.items.find((it: SyncItem): boolean => it.id === ids[i]);
      if (found !== undefined && found.deletedAt === null) out.push(found);
    }
    return out;
  }

  private wikiHtml(page: SyncWikiPage): string {
    const opts = new ReaderThemeOptions();
    opts.themeMode = this.settings.theme || 'system';
    opts.dark = this.settings.theme === 'dark';
    opts.accentHex = this.palette.lightHex;
    opts.darkAccentHex = this.palette.darkHex;
    opts.serverOrigin = this.serverOrigin;
    opts.safeBottomVp = this.safeBottomVp;
    const backlinks = findWikiBacklinks(this.pages, page);
    return renderWikiReaderHtml(page, opts, backlinks, this.sourceItemsOf(page));
  }

  @Builder
  private KindChip(chip: WikiKindChip) {
    Button(chip.label, { type: ButtonType.Normal })
      .height(34)
      .padding({ left: 14, right: 14 })
      .fontSize(13)
      .borderRadius(17)
      .backgroundColor(this.activeKind === chip.key ? this.palette.accent : $r('app.color.surface'))
      .fontColor(this.activeKind === chip.key ? this.palette.onAccent : $r('app.color.text_secondary'))
      .onClick(() => {
        if (this.activeKind !== chip.key) hapticTap(this.settings);
        this.activeKind = chip.key;
        this.shownLimit = 40;
      })
  }

  // 「排序·筛选」面板内的可点胶囊：点选后应用并关闭面板。
  @Builder
  private SheetChip(label: string, selected: boolean, onPick: () => void) {
    Button(label, { type: ButtonType.Normal })
      .height(36)
      .padding({ left: 14, right: 14 })
      .fontSize(14)
      .borderRadius(18)
      .margin({ right: 8, bottom: 8 })
      .backgroundColor(selected ? this.palette.accent : $r('app.color.surface_muted'))
      .fontColor(selected ? this.palette.onAccent : $r('app.color.text_primary'))
      .onClick(() => { this.selectAndClose(onPick); })
  }

  // bindSheet(FIT_CONTENT) 自带滚动容器，外层不再套无高度 Scroll；胶囊用 Flex 换行排布。
  @Builder
  private FilterSheet() {
    Column({ space: 6 }) {
      Text('排序 · 筛选').fontSize(20).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
        .width('100%').margin({ bottom: 8 })

      Text('排序方式').fontSize(13).fontColor($r('app.color.text_tertiary')).width('100%')
      Flex({ wrap: FlexWrap.Wrap }) {
        this.SheetChip('最近更新', this.sortMode === 'recent', () => { this.sortMode = 'recent'; })
        this.SheetChip('关联最多', this.sortMode === 'links', () => { this.sortMode = 'links'; })
        this.SheetChip('标题排序', this.sortMode === 'title', () => { this.sortMode = 'title'; })
      }.width('100%')

      Text('词条类型').fontSize(13).fontColor($r('app.color.text_tertiary')).width('100%').margin({ top: 8 })
      Flex({ wrap: FlexWrap.Wrap }) {
        ForEach(this.kindChips, (chip: WikiKindChip) => {
          this.SheetChip(chip.label, this.activeKind === chip.key, () => { this.activeKind = chip.key; })
        }, (chip: WikiKindChip): string => `${chip.key}_${chip.label}`)
      }.width('100%')

      if (this.collectionChips.length > 0) {
        Text('来源合集').fontSize(13).fontColor($r('app.color.text_tertiary')).width('100%').margin({ top: 8 })
        Flex({ wrap: FlexWrap.Wrap }) {
          this.SheetChip('全部合集', this.activeCollection === '', () => { this.activeCollection = ''; })
          ForEach(this.collectionChips, (chip: WikiCollectionChip) => {
            this.SheetChip(chip.label, this.activeCollection === chip.id, () => { this.activeCollection = chip.id; })
          }, (chip: WikiCollectionChip): string => `${chip.id}_${chip.label}`)
        }.width('100%')
      } else if (this.sourcesMissing) {
        Text('升级服务端并增量同步后，可按词条来源所属合集筛选。')
          .fontSize(12).lineHeight(18).fontColor($r('app.color.text_tertiary')).width('100%').margin({ top: 8 })
      }
    }.width('100%').padding({ left: 20, right: 20, top: 8, bottom: 24 + this.safeBottomVp }).alignItems(HorizontalAlign.Start)
  }

  @Builder
  private WikiCard(page: SyncWikiPage) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: 6 }) {
        Row({ space: 8 }) {
          Text(page.title).fontSize(16).fontWeight(FontWeight.Medium)
            .fontColor($r('app.color.text_primary')).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          if (page.kind) {
            Text(wikiKindLabel(page.kind)).fontSize(11).fontColor(this.palette.accent)
              .padding({ left: 7, right: 7, top: 2, bottom: 2 }).borderRadius(6)
              .backgroundColor(this.palette.soft)
          }
        }.width('100%').alignItems(VerticalAlign.Top)
        if (this.metaOf(page).aliasLine !== '') {
          Text(this.metaOf(page).aliasLine)
            .fontSize(12).fontColor($r('app.color.text_tertiary')).maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
        }
        if (page.summary && page.summary.trim()) {
          Text(page.summary.trim()).fontSize(13).lineHeight(19).fontColor($r('app.color.text_secondary'))
            .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
        }
        if (this.hasMeta(page)) {
          Row({ space: 6 }) {
            if (page.manualEditedAt !== null && page.manualEditedAt > 0) {
              Text('已修订').fontSize(11).fontColor(this.palette.accent)
                .padding({ left: 6, right: 6, top: 2, bottom: 2 }).borderRadius(6)
                .backgroundColor(this.palette.soft)
            }
            if (this.metaOf(page).linkCount > 0) {
              Text(`${this.metaOf(page).linkCount} 处关联`).fontSize(11).fontColor($r('app.color.text_tertiary'))
            }
            if (this.metaOf(page).sourceLabel !== '') {
              Text(this.metaOf(page).sourceLabel).fontSize(11).fontColor($r('app.color.text_tertiary'))
                .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).flexShrink(1)
            }
            Blank().layoutWeight(1)
            if (page.updatedAt > 0) {
              Text(relativeTime(page.updatedAt, Date.now())).fontSize(11).fontColor($r('app.color.text_tertiary'))
            }
          }.width('100%')
        }
      }.alignItems(HorizontalAlign.Start).width('100%').padding(16)
    }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(16)
      .clickEffect(pressFeedback(this.settings))
      .onClick(() => { this.onSelectPage(page); })
  }

  private hasMeta(page: SyncWikiPage): boolean {
    const meta = this.metaOf(page);
    return (page.manualEditedAt !== null && page.manualEditedAt > 0) || meta.linkCount > 0 ||
      meta.sourceLabel !== '' || page.updatedAt > 0;
  }

  build() {
    if (this.activePage !== null) {
      Column({ space: 0 }) {
        Row({ space: 8 }) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.chevron_left')).fontSize(20).fontColor([$r('app.color.text_primary')])
          }.width(40).height(40).backgroundColor($r('app.color.surface'))
            .accessibilityText(this.backLabel ? `返回 ${this.backLabel}` : '返回 Wiki 列表')
            .onClick(() => { this.onBackFromPage(); })
          Column({ space: 2 }) {
            Text(this.activePage.title).fontSize(16).fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_primary')).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(this.backLabel ? `知识 Wiki · 返回：${this.backLabel}` : '知识 Wiki（离线可读 · 支持双链跳转）')
              .fontSize(12).fontColor($r('app.color.text_secondary')).maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        }.width('100%').padding({ left: 16, right: 16, top: 8, bottom: 8 })

        Divider().color($r('app.color.border_subtle'))

        ArkWebReader({
          html: this.wikiHtml(this.activePage),
          baseUrl: this.serverOrigin,
          authToken: this.authToken,
          themeMode: this.settings.theme,
          onOpenWikiLink: (target: string) => { this.onOpenWikiLink(target); },
          onOpenItemLink: (itemId: string) => { this.onOpenItemLink(itemId); }
        })
      }.width('100%').height('100%').backgroundColor($r('app.color.page_background'))
    } else {
      Refresh({ refreshing: $$this.refreshing }) {
        List({ space: 10 }) {
        ListItem() {
          Column({ space: 10 }) {
            // 搜索框 + 全库 AI 问答入口（与知识库页对齐）
            Row({ space: 8 }) {
              Row({ space: 8 }) {
                SymbolGlyph($r('sys.symbol.magnifyingglass')).fontSize(18).fontColor([$r('app.color.text_tertiary')])
                TextInput({ placeholder: this.searchPlaceholder(), text: this.query })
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

            // 分类胶囊横向滚动（单点直达），右侧固定「排序·筛选」入口，类型再多也不会挤没入口
            if (this.pages.length > 0) {
              Row() {
                Scroll() {
                  Row({ space: 8 }) {
                    ForEach(this.kindChips, (chip: WikiKindChip) => {
                      this.KindChip(chip)
                    }, (chip: WikiKindChip): string => `${chip.key}_${chip.label}`)
                  }.padding({ left: 20, right: 8 })
                }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).fadingEdge(true)
                  .align(Alignment.Start).layoutWeight(1)

                Button({ type: ButtonType.Normal }) {
                  Row({ space: 4 }) {
                    SymbolGlyph($r('sys.symbol.slider_horizontal_2')).fontSize(15)
                      .fontColor([this.pillActive() ? this.palette.accent : $r('app.color.text_secondary')])
                    Text(this.pillLabel()).fontSize(13).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
                      .constraintSize({ maxWidth: 150 })
                      .fontColor(this.pillActive() ? this.palette.accent : $r('app.color.text_secondary'))
                  }
                }.height(34).padding({ left: 12, right: 12 }).borderRadius(17).margin({ right: 20 })
                  .backgroundColor(this.pillActive() ? this.palette.soft : $r('app.color.surface'))
                  .accessibilityText('打开排序与筛选面板')
                  .onClick(() => {
                    hapticTap(this.settings);
                    this.showFilterSheet = true;
                  })
              }.width('calc(100% + 40vp)').margin({ left: -20 }).alignItems(VerticalAlign.Center)
            }
          }.width('100%').alignItems(HorizontalAlign.Start).padding({ bottom: 2 })
        }

        if (!this.connected && this.pages.length === 0) {
          ListItem() {
            Column({ space: 14 }) {
              EmptyState({
                icon: $r('sys.symbol.doc_text'),
                title: '尚未同步 Wiki 词条',
                detail: '连接归知 2.0 服务端后可同步全部知识 Wiki 并离线查阅。'
              })
              PrimaryAction({
                label: '连接服务端',
                icon: $r('sys.symbol.link'),
                settings: this.settings,
                onAction: this.onOpenConnect
              })
            }.width('100%')
          }
        } else if (this.cachedPages.length === 0) {
          ListItem() {
            EmptyState({
              icon: $r('sys.symbol.magnifyingglass'),
              title: '没有匹配的 Wiki 词条',
              detail: '可尝试其他关键词或调整排序·筛选，或在顶栏点击刷新同步最新编译结果。'
            })
          }
        } else {
          ForEach(this.cachedPages.slice(0, this.shownLimit), (page: SyncWikiPage) => {
            ListItem() {
              this.WikiCard(page)
            }
          }, (page: SyncWikiPage): string => {
            const meta = this.metaOf(page);
            return `${page.id}_${page.updatedAt}_${page.manualEditedAt ?? 0}_${meta.linkCount}_${meta.sourceLabel}_${meta.aliasLine}`;
          })

          if (this.cachedPages.length > this.shownLimit) {
            ListItem() {
              Button(`加载更多（剩余 ${this.cachedPages.length - this.shownLimit} 页）`, { type: ButtonType.Normal })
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
        if (this.connected) {
          this.onSync().finally(() => { this.refreshing = false; });
        } else {
          // 离线下拉：立即收起刷新动画并给出提示，不再静默无反应。
          this.refreshing = false;
          this.onOfflineRefresh();
        }
      }).width('100%').height('100%')
        // ArkUI 单节点只有一个半模态槽位：列表根节点仅此一个 bindSheet
        .bindSheet($$this.showFilterSheet, this.FilterSheet(), {
          height: SheetSize.FIT_CONTENT, dragBar: true, showClose: false,
          systemMaterial: panelMaterial(this.settings),
          onWillDismiss: (action: DismissSheetAction) => { this.showFilterSheet = false; action.dismiss(); }
        })
    }
  }
}
