import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { pressFeedback } from '../services/InterfaceMotion';
import { SyncWikiPage, parseWikiAliases, searchWikiPages } from '../v2/SyncModel';
import { ReaderThemeOptions, renderWikiReaderHtml } from '../v2/ReaderHtml';
import { ArkWebReader } from './ArkWebReader';
import { EmptyState } from './EmptyState';
import { PrimaryAction } from './Actions';

// 归知 2.0 Wiki 页签（M2-2 / M2-3 / M3 打磨）：
// 当前打开的 Wiki 页由 @Entry Index.ets 持有，确保系统侧滑返回先回列表而非直接退出应用。
@Component
export struct WikiTab {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop pages: SyncWikiPage[] = [];
  @Prop activePage: SyncWikiPage | null = null;
  @Prop connected: boolean = false;
  @Prop serverOrigin: string = '';
  @Prop authToken: string = '';
  @Prop endOffset: number = 112;
  @Prop settings: AppPreferences = new AppPreferences();

  @State query: string = '';
  @State shownLimit: number = 40;

  onSync: () => Promise<void> = async () => {};
  onOpenConnect: () => void = () => {};
  onSelectPage: (page: SyncWikiPage | null) => void = () => {};

  private filteredPages(): SyncWikiPage[] {
    return searchWikiPages(this.pages, this.query);
  }

  private wikiHtml(page: SyncWikiPage): string {
    const opts = new ReaderThemeOptions();
    opts.themeMode = this.settings.theme || 'system';
    opts.dark = this.settings.theme === 'dark';
    opts.accentHex = '#2563EB';
    opts.serverOrigin = this.serverOrigin;
    return renderWikiReaderHtml(page, opts);
  }

  build() {
    if (this.activePage !== null) {
      Column({ space: 0 }) {
        Row({ space: 8 }) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.chevron_left')).fontSize(20).fontColor([$r('app.color.text_primary')])
          }.width(40).height(40).backgroundColor($r('app.color.surface')).accessibilityText('返回 Wiki 列表')
            .onClick(() => { this.onSelectPage(null); })
          Column({ space: 2 }) {
            Text(this.activePage.title).fontSize(16).fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_primary')).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            Text('T2 · 编译 Wiki（离线可读）').fontSize(12).fontColor($r('app.color.text_secondary'))
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        }.width('100%').padding({ left: 16, right: 16, top: 8, bottom: 8 })

        ArkWebReader({
          html: this.wikiHtml(this.activePage),
          baseUrl: this.serverOrigin,
          authToken: this.authToken,
          themeMode: this.settings.theme
        })
      }.width('100%').height('100%').backgroundColor($r('app.color.page_background'))
    } else {
      List({ space: 10 }) {
        ListItem() {
          Row({ space: 8 }) {
            SymbolGlyph($r('sys.symbol.magnifyingglass')).fontSize(18).fontColor([$r('app.color.text_tertiary')])
            TextInput({ placeholder: `搜索 ${this.pages.length} 页 Wiki（标题、别名、摘要）`, text: this.query })
              .layoutWeight(1).height(40).fontSize(14).backgroundColor(Color.Transparent)
              .fontColor($r('app.color.text_primary'))
              .onChange((val: string) => { this.query = val; this.shownLimit = 40; })
            if (this.query.length > 0) {
              Button('清除').height(32).fontSize(12).backgroundColor(Color.Transparent)
                .fontColor($r('app.color.text_secondary')).onClick(() => { this.query = ''; })
            }
          }.padding({ left: 14, right: 8 }).height(46).width('100%')
            .backgroundColor($r('app.color.surface')).borderRadius(14)
        }

        if (!this.connected && this.pages.length === 0) {
          ListItem() {
            Column({ space: 14 }) {
              EmptyState({
                icon: $r('sys.symbol.doc_text'),
                title: '尚未同步 Wiki 词条',
                detail: '连接归知 2.0 服务端后可同步全部已编译 Wiki 并离线查阅。'
              })
              PrimaryAction({
                label: '连接服务端',
                icon: $r('sys.symbol.link'),
                settings: this.settings,
                onAction: this.onOpenConnect
              })
            }.width('100%')
          }
        } else if (this.filteredPages().length === 0) {
          ListItem() {
            EmptyState({
              icon: $r('sys.symbol.magnifyingglass'),
              title: '没有匹配的 Wiki 词条',
              detail: '可尝试其他关键词，或在顶栏点击刷新同步最新编译结果。'
            })
          }
        } else {
          ForEach(this.filteredPages().slice(0, this.shownLimit), (page: SyncWikiPage) => {
            ListItem() {
              Button({ type: ButtonType.Normal }) {
                Column({ space: 6 }) {
                  Row({ space: 8 }) {
                    Text(page.title).fontSize(16).fontWeight(FontWeight.Medium)
                      .fontColor($r('app.color.text_primary')).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
                      .layoutWeight(1)
                    if (page.kind) {
                      Text(page.kind).fontSize(11).fontColor(this.palette.accent)
                        .padding({ left: 7, right: 7, top: 2, bottom: 2 }).borderRadius(6)
                        .backgroundColor(this.palette.soft)
                    }
                  }.width('100%')
                  if (parseWikiAliases(page.aliasesJson).length > 0) {
                    Text(`别名：${parseWikiAliases(page.aliasesJson).slice(0, 4).join(' · ')}`)
                      .fontSize(12).fontColor($r('app.color.text_tertiary')).maxLines(1).width('100%')
                  }
                  if (page.summary && page.summary.trim()) {
                    Text(page.summary.trim()).fontSize(13).lineHeight(19).fontColor($r('app.color.text_secondary'))
                      .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
                  }
                }.alignItems(HorizontalAlign.Start).width('100%').padding(16)
              }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(16)
                .clickEffect(pressFeedback(this.settings))
                .onClick(() => { this.onSelectPage(page); })
            }
          }, (page: SyncWikiPage): string => `${page.id}_${page.updatedAt}`)

          if (this.filteredPages().length > this.shownLimit) {
            ListItem() {
              Button(`加载更多（剩余 ${this.filteredPages().length - this.shownLimit} 页）`, { type: ButtonType.Normal })
                .width('100%').height(46).borderRadius(14).fontSize(14)
                .backgroundColor($r('app.color.surface')).fontColor(this.palette.accent)
                .onClick(() => { this.shownLimit += 40; })
            }
          }
        }
      }.width('100%').height('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
        .padding({ left: 20, right: 20, bottom: this.endOffset })
        .scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
    }
  }
}
