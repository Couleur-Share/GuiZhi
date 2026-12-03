import { pasteboard } from '@kit.BasicServicesKit';
import { ThemePalette } from '../services/ThemePalette';
import { AppPreferences } from '../services/AppPreferences';
import { pressFeedback } from '../services/InterfaceMotion';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { DayGroup, groupByDay } from '../core/DayGroups';
import { Draft } from '../core/Protocol';
import { relativeTime } from '../core/RelativeTime';
import { SendingEntry, sendingFind } from '../core/SendingState';
import { ServerImportTask, importRecordsSummary, importStatusLabel } from '../v2/AskModel';
import { detectHighRiskRoute, splitMixedInput } from '../v2/ClientCaptureRouter';
import { DraftRow } from './DraftRow';
import { EmptyState } from './EmptyState';
import { GroupHeader } from './GroupHeader';

interface HighRiskDraftMeta {
  url: string;
  label: string;
  userNote: string;
}

// 归知 2.0 收集页签（M2-4）：保留离线防丢草稿队列与 Share Kit 接收，支持直连服务端入队与高风控平台端侧 ArkWeb 抓取。
@Component
export struct CaptureV2Tab {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop input: string = '';
  @Prop @Watch('recomputeDrafts') drafts: Draft[] = [];
  @Prop connected: boolean = false;
  @Prop origin: string = '';
  @Prop busy: boolean = false;
  @Prop batchDone: number = 0;
  @Prop batchTotal: number = 0;
  @Prop sendings: SendingEntry[] = [];
  @Prop selecting: boolean = false;
  @Prop selectedIds: string[] = [];
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop endOffset: number = 112;
  @Prop importTasks: ServerImportTask[] = [];
  @Prop importsLoading: boolean = false;
  @Prop importsError: string = '';
  @Prop syncing: boolean = false;

  @State refreshing: boolean = false;
  @State cachedGroups: DayGroup<Draft>[] = [];
  private highRiskMap: Map<string, HighRiskDraftMeta> = new Map<string, HighRiskDraftMeta>();
  private scroller: ListScroller = new ListScroller();

  onCompose: () => void = () => {};
  onQuickPaste: (text: string) => void = () => {};
  onPasteNotice: (message: string) => void = () => {};
  onSendAll: () => void = () => {};
  onSend: (draft: Draft) => void = () => {};
  onClientCapture: (url: string, userNote: string, draftId: string) => void = () => {};
  onEdit: (draft: Draft) => void = () => {};
  onDelete: (draft: Draft) => void = () => {};
  onEnterSelect: (draft: Draft) => void = () => {};
  onToggleSelect: (draft: Draft) => void = () => {};
  onConnect: () => void = () => {};
  onRefreshImports: () => Promise<void> = async () => {};
  onRetryImport: (taskId: string) => void = () => {};
  onSyncAfterImport: () => void = () => {};
  onOpenImportItem: (itemId: string) => void = () => {};

  aboutToAppear(): void {
    this.recomputeDrafts();
  }

  private recomputeDrafts(): void {
    this.cachedGroups = groupByDay<Draft>(this.drafts, (d: Draft): number => d.createdAt, Date.now());
    const riskMap = new Map<string, HighRiskDraftMeta>();
    for (let i = 0; i < this.drafts.length; i++) {
      const draft = this.drafts[i];
      const split = splitMixedInput(draft.input, draft.mode);
      for (let j = 0; j < split.urls.length; j++) {
        const route = detectHighRiskRoute(split.urls[j]);
        if (route.highRisk) {
          riskMap.set(draft.requestId, { url: split.urls[j], label: route.label, userNote: split.userNote });
          break;
        }
      }
    }
    this.highRiskMap = riskMap;
  }

  private isSending(draft: Draft): boolean {
    return sendingFind(this.sendings, draft.requestId) !== undefined;
  }

  private secondsOf(draft: Draft): number {
    const entry = sendingFind(this.sendings, draft.requestId);
    return entry === undefined ? 0 : entry.seconds;
  }

  private highRiskMetaOf(draft: Draft): HighRiskDraftMeta | undefined {
    return this.highRiskMap.get(draft.requestId);
  }

  private highRiskLabelOf(draft: Draft): string {
    const meta = this.highRiskMetaOf(draft);
    return meta ? meta.label : '';
  }

  @Builder
  private SendSwipe(draft: Draft) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: 4 }) {
        SymbolGlyph(this.connected ? $r('sys.symbol.paperplane') : $r('sys.symbol.link'))
          .fontSize(20).fontColor([this.palette.accent]).accessibilityLevel('no')
        Text(this.connected ? '发送' : '连接').fontSize(12).fontColor(this.palette.accent)
      }
    }.width(76).height('100%').borderRadius(0).backgroundColor(this.palette.soft)
      .enabled(!this.busy && !this.isSending(draft))
      .onClick(() => {
        this.scroller.closeAllSwipeActions();
        if (this.connected) this.onSend(draft); else this.onConnect();
      })
  }

  @Builder
  private DeleteSwipe(draft: Draft) {
    Button({ type: ButtonType.Normal }) {
      Column({ space: 4 }) {
        SymbolGlyph($r('sys.symbol.trash')).fontSize(20).fontColor([$r('app.color.error')]).accessibilityLevel('no')
        Text('删除').fontSize(12).fontColor($r('app.color.error'))
      }
    }.width(76).height('100%').borderRadius(0).backgroundColor($r('app.color.error_soft'))
      .enabled(!this.busy && !this.isSending(draft))
      .onClick(() => {
        this.scroller.closeAllSwipeActions();
        this.onDelete(draft);
      })
  }

  @Builder
  private GroupHead(group: DayGroup<Draft>) {
    GroupHeader({ label: group.label, count: group.items.length })
  }

  // 系统安全控件“粘贴”：点击即获得一次性读取授权，随后把剪贴板文字交给页面并打开编辑器。
  private async handleQuickPaste(result: PasteButtonOnClickResult): Promise<void> {
    if (this.busy) return;
    if (result !== PasteButtonOnClickResult.SUCCESS) {
      this.onPasteNotice('没有获得读取剪贴板的授权，请打开编辑器长按粘贴');
      return;
    }
    try {
      const data = await pasteboard.getSystemPasteboard().getData();
      this.onQuickPaste(data.getPrimaryText() ?? '');
    } catch (error) {
      this.onPasteNotice(`读取剪贴板失败：${(error as Error).message || '未知原因'}。请打开编辑器长按粘贴`);
    }
  }

  private isOpenableImport(task: ServerImportTask): boolean {
    return (task.status === 'completed' || task.status === 'duplicate') && task.resultItemId.length > 0;
  }

  @Builder
  private ComposeCard() {
    Column({ space: 10 }) {
      Row({ space: 8 }) {
        Row({ space: 8 }) {
          SymbolGlyph($r('sys.symbol.square_and_pencil')).fontSize(18).fontColor([this.palette.accent]).accessibilityLevel('no')
          Text(this.input.trim() ? this.input.trim() : '记下一个想法或粘贴链接…')
            .fontSize(15).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
        }.layoutWeight(1).constraintSize({ minHeight: 38 }).alignItems(VerticalAlign.Center)
          .enabled(!this.busy).clickEffect(pressFeedback(this.settings))
          .accessibilityRole(AccessibilityRoleType.BUTTON).accessibilityText('打开记录编辑器')
          .onClick(this.onCompose)

        PasteButton({ text: PasteDescription.PASTE, buttonType: ButtonType.Normal })
          .height(38).padding({ left: 16, right: 16 }).borderRadius(10)
          .fontSize(13).fontWeight(FontWeight.Medium)
          .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
          .enabled(!this.busy)
          .onClick((_event: ClickEvent, result: PasteButtonOnClickResult) => { this.handleQuickPaste(result); })
      }.width('100%').constraintSize({ minHeight: 48 }).padding({ left: 12, right: 5, top: 5, bottom: 5 })
        .backgroundColor($r('app.color.page_background'))
        .border({ width: 1, color: $r('app.color.border_subtle'), radius: 14 }).borderRadius(14)

      Text('支持系统分享与登录态抓取 · 附言自动存为个人批注')
        .fontSize(12).fontColor($r('app.color.text_tertiary')).maxLines(2)
        .textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
        .padding({ left: 4, right: 4, bottom: 2 })
        .onClick(() => { if (!this.busy) this.onCompose(); })
    }.width('100%').padding(13).borderRadius(20).backgroundColor($r('app.color.surface'))
  }

  @Builder
  private DraftsHeader() {
    Row({ space: 8 }) {
      Text('待发送草稿').fontSize(15).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
      Text(`${this.drafts.length}`).fontSize(12).fontColor($r('app.color.text_tertiary'))
      Blank()
      if (this.connected && this.drafts.length >= 2 && !this.selecting) {
        Button(this.batchTotal > 0 ? `发送中 ${this.batchDone}/${this.batchTotal}` : '全部发送', { type: ButtonType.Normal })
          .height(34).padding({ left: 14, right: 14 }).fontSize(13).borderRadius(17)
          .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
          .enabled(!this.busy && this.batchTotal === 0)
          .onClick(this.onSendAll)
      }
    }.width('100%').padding({ top: 4 })
  }

  // 已连接且无草稿时的常态折叠单行，避免大号空态占掉首屏。
  @Builder
  private EmptyDraftsBar() {
    Row({ space: 8 }) {
      Row() {
        SymbolGlyph($r('sys.symbol.inbox')).fontSize(14).fontColor([this.palette.accent]).accessibilityLevel('no')
      }.width(26).height(26).borderRadius(8).justifyContent(FlexAlign.Center).backgroundColor(this.palette.soft)
      Text('待发送草稿').fontSize(14).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
      Text('0').fontSize(13).fontColor($r('app.color.text_tertiary'))
      Blank()
      Text('离线或暂存内容会留在这里').fontSize(12).fontColor($r('app.color.text_tertiary'))
        .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
    }.width('100%').padding({ left: 12, right: 14, top: 10, bottom: 10 })
      .backgroundColor($r('app.color.surface')).border({ width: 1, color: $r('app.color.border_subtle'), radius: 14 }).borderRadius(14)
  }

  @Builder
  private ImportStatusPill(task: ServerImportTask) {
    Text(importStatusLabel(task.status, task.stage))
      .fontSize(11)
      .fontColor(task.status === 'failed'
        ? $r('app.color.error')
        : (task.status === 'completed' || task.status === 'duplicate'
          ? $r('app.color.text_secondary')
          : this.palette.accent))
      .padding({ left: 8, right: 8, top: 2, bottom: 2 }).borderRadius(8)
      .backgroundColor(task.status === 'failed'
        ? $r('app.color.error_soft')
        : (task.status === 'completed' || task.status === 'duplicate'
          ? $r('app.color.surface_muted')
          : this.palette.soft))
  }

  build() {
    Refresh({ refreshing: $$this.refreshing }) {
      List({ scroller: this.scroller, space: 0 }) {
      ListItem() {
        this.ComposeCard()
      }.padding({ bottom: 14 })

      if (this.drafts.length === 0) {
        if (this.connected) {
          ListItem() {
            this.EmptyDraftsBar()
          }
        } else {
          ListItem() {
            this.DraftsHeader()
          }.padding({ bottom: 10 })
          ListItem() {
            EmptyState({
              icon: $r('sys.symbol.inbox'),
              title: '草稿箱空空如也',
              detail: '在微信、小红书或浏览器点“分享”选归知，或点上方卡片随时记下灵感。'
            })
          }
        }
      } else {
        ListItem() {
          this.DraftsHeader()
        }.padding({ bottom: 10 })
        ForEach(this.cachedGroups, (group: DayGroup<Draft>) => {
          ListItemGroup({ header: this.GroupHead(group) }) {
            ForEach(group.items, (draft: Draft) => {
              ListItem() {
                Column({ space: 6 }) {
                  DraftRow({
                    draft: draft,
                    connected: this.connected,
                    busy: this.busy,
                    sending: this.isSending(draft),
                    sendingSeconds: this.secondsOf(draft),
                    selecting: this.selecting,
                    selected: this.selectedIds.includes(draft.requestId),
                    settings: this.settings,
                    onSend: () => this.onSend(draft),
                    onEdit: () => this.onEdit(draft),
                    onRemove: () => this.onDelete(draft),
                    onEnterSelect: () => this.onEnterSelect(draft),
                    onToggle: () => this.onToggleSelect(draft),
                    onConnect: () => this.onConnect()
                  })
                  if (this.connected && !this.selecting && this.highRiskMetaOf(draft) !== undefined) {
                    Row({ space: 8 }) {
                      Text(`检测到${this.highRiskLabelOf(draft)}链接，建议住宅网登录态抓取`)
                        .fontSize(12).fontColor($r('app.color.text_secondary')).layoutWeight(1)
                      Button('应用内抓取', { type: ButtonType.Normal })
                        .height(30).padding({ left: 12, right: 12 }).fontSize(12).borderRadius(15)
                        .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
                        .enabled(!this.busy && !this.isSending(draft))
                        .onClick(() => {
                          const meta = this.highRiskMetaOf(draft);
                          if (meta) this.onClientCapture(meta.url, meta.userNote, draft.requestId);
                        })
                    }.width('100%').padding({ left: 14, right: 14, bottom: 10 })
                  }
                }.backgroundColor($r('app.color.surface')).borderRadius(16).margin({ bottom: 8 })
              }.swipeAction(this.selecting ? {} : {
                start: { builder: () => { this.SendSwipe(draft); } },
                end: { builder: () => { this.DeleteSwipe(draft); } }
              })
            }, (draft: Draft): string => `${draft.requestId}_${draft.attempted ? 1 : 0}_${this.isSending(draft) ? 1 : 0}_${this.secondsOf(draft)}_${this.selectedIds.includes(draft.requestId) ? 1 : 0}`)
          }
        }, (group: DayGroup<Draft>): string => `${group.label}_${group.items.length}`)
      }
      if (this.connected) {
        ListItem() {
          Column({ space: 10 }) {
            Row({ space: 8 }) {
              Column({ space: 2 }) {
                Text('近期采集记录').fontSize(15).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
                if (this.importTasks.length > 0) {
                  Text(importRecordsSummary(this.importTasks)).fontSize(12).fontColor($r('app.color.text_tertiary'))
                    .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
                }
              }.layoutWeight(1).alignItems(HorizontalAlign.Start)
              Button(this.importsLoading ? '刷新中…' : '刷新', { type: ButtonType.Normal })
                .height(36).padding({ left: 12, right: 12 }).fontSize(12)
                .backgroundColor($r('app.color.surface')).fontColor($r('app.color.text_secondary'))
                .border({ width: 1, color: $r('app.color.border_subtle'), radius: 10 }).borderRadius(10)
                .enabled(!this.importsLoading).onClick(() => { this.onRefreshImports().catch(() => {}); })
              Button(this.syncing ? '同步中…' : '同步到本机', { type: ButtonType.Normal })
                .height(36).padding({ left: 12, right: 12 }).fontSize(12).fontWeight(FontWeight.Medium)
                .backgroundColor($r('app.color.surface')).fontColor(this.palette.accent)
                .border({ width: 1, color: $r('app.color.border_subtle'), radius: 10 }).borderRadius(10)
                .enabled(!this.syncing && !this.busy)
                .onClick(this.onSyncAfterImport)
            }.width('100%').padding({ top: 14 })

            if (this.importsError) {
              Text(this.importsError).fontSize(12).fontColor($r('app.color.error')).width('100%')
            } else if (this.importsLoading && this.importTasks.length === 0) {
              Text('正在读取近期采集记录…')
                .fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
                .padding(14).backgroundColor($r('app.color.surface')).borderRadius(14)
            } else if (this.importTasks.length === 0) {
              Text('暂无近期采集记录；点击「刷新」可读取最新状态。')
                .fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
                .padding(14).backgroundColor($r('app.color.surface')).borderRadius(14)
            } else {
              Column({ space: 8 }) {
                ForEach(this.importTasks, (task: ServerImportTask) => {
                  if (this.isOpenableImport(task)) {
                    Row({ space: 10 }) {
                      Column({ space: 5 }) {
                        Text(task.displayName || task.sourceInput || '未命名任务')
                          .fontSize(14).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
                          .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
                        if (task.warning) {
                          Text(task.warning).fontSize(12).lineHeight(18).fontColor($r('app.color.text_secondary'))
                            .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
                        }
                        Text(relativeTime(task.updatedAt || task.createdAt, Date.now()))
                          .fontSize(11).fontColor($r('app.color.text_tertiary'))
                      }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                      Row({ space: 6 }) {
                        this.ImportStatusPill(task)
                        SymbolGlyph($r('sys.symbol.chevron_right')).fontSize(14).fontColor([$r('app.color.text_tertiary')]).accessibilityLevel('no')
                      }.alignItems(VerticalAlign.Center)
                    }.padding(14).width('100%').backgroundColor($r('app.color.surface')).borderRadius(14)
                      .alignItems(VerticalAlign.Center).clickEffect(pressFeedback(this.settings))
                      .accessibilityRole(AccessibilityRoleType.BUTTON)
                      .onClick(() => { this.onOpenImportItem(task.resultItemId); })
                  } else {
                    Column({ space: 6 }) {
                      Row({ space: 8 }) {
                        Text(task.displayName || task.sourceInput || '未命名任务')
                          .fontSize(14).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
                          .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
                        this.ImportStatusPill(task)
                      }.width('100%')

                      if (task.error) {
                        Text(task.error).fontSize(12).lineHeight(18).fontColor($r('app.color.error'))
                          .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
                      } else if (task.warning) {
                        Text(task.warning).fontSize(12).lineHeight(18).fontColor($r('app.color.text_secondary'))
                          .maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
                      }

                      Row({ space: 8 }) {
                        Text(relativeTime(task.updatedAt || task.createdAt, Date.now()))
                          .fontSize(11).fontColor($r('app.color.text_tertiary')).layoutWeight(1)
                        if (task.status === 'failed' || task.status === 'canceled') {
                          Button('重试', { type: ButtonType.Normal })
                            .height(32).padding({ left: 12, right: 12 }).fontSize(12).borderRadius(10)
                            .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
                            .onClick(() => { this.onRetryImport(task.id); })
                        }
                      }.width('100%')
                    }.padding(14).width('100%').backgroundColor($r('app.color.surface')).borderRadius(14)
                  }
                }, (task: ServerImportTask): string => `${task.id}_${task.status}_${task.updatedAt}_${task.resultItemId}`)
              }.width('100%')
            }
          }.width('100%')
        }
      }
    }.width('100%').height('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
      .padding({ left: 20, right: 20 })
      .contentEndOffset(this.endOffset)
      .clipContent(ContentClipMode.SAFE_AREA)
      .cachedCount(3)
      .scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
      .backPressBehavior({ closeSwipeAction: true })
    }.pullUpToCancelRefresh(true).onRefreshing(() => {
      if (this.connected) {
        this.onRefreshImports().finally(() => { this.refreshing = false; });
      } else {
        this.refreshing = false;
      }
    }).width('100%').height('100%')
  }
}
