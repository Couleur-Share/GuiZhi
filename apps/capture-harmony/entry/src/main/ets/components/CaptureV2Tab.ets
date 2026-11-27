import { ThemePalette } from '../services/ThemePalette';
import { AppPreferences } from '../services/AppPreferences';
import { pressFeedback } from '../services/InterfaceMotion';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { DayGroup, groupByDay } from '../core/DayGroups';
import { Draft } from '../core/Protocol';
import { relativeTime } from '../core/RelativeTime';
import { SendingEntry, sendingFind } from '../core/SendingState';
import { ServerImportTask, importStatusLabel } from '../v2/AskModel';
import { detectHighRiskRoute, splitMixedInput } from '../v2/ClientCaptureRouter';
import { DraftRow } from './DraftRow';
import { EmptyState } from './EmptyState';
import { GroupHeader } from './GroupHeader';

// 归知 2.0 收集页签（M2-4）：保留离线防丢草稿队列与 Share Kit 接收，支持直连服务端入队与高风控平台端侧 ArkWeb 抓取。
@Component
export struct CaptureV2Tab {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop input: string = '';
  @Prop drafts: Draft[] = [];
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

  private scroller: ListScroller = new ListScroller();

  onCompose: () => void = () => {};
  onSendAll: () => void = () => {};
  onSend: (draft: Draft) => void = () => {};
  onClientCapture: (url: string, userNote: string, draftId: string) => void = () => {};
  onEdit: (draft: Draft) => void = () => {};
  onDelete: (draft: Draft) => void = () => {};
  onEnterSelect: (draft: Draft) => void = () => {};
  onToggleSelect: (draft: Draft) => void = () => {};
  onConnect: () => void = () => {};
  onRefreshImports: () => void = () => {};
  onRetryImport: (taskId: string) => void = () => {};
  onSyncAfterImport: () => void = () => {};

  private isSending(draft: Draft): boolean {
    return sendingFind(this.sendings, draft.requestId) !== undefined;
  }

  private secondsOf(draft: Draft): number {
    const entry = sendingFind(this.sendings, draft.requestId);
    return entry === undefined ? 0 : entry.seconds;
  }

  private highRiskUrlOf(draft: Draft): string {
    const split = splitMixedInput(draft.input, draft.mode);
    for (let i = 0; i < split.urls.length; i++) {
      if (detectHighRiskRoute(split.urls[i]).highRisk) return split.urls[i];
    }
    return '';
  }

  private highRiskLabelOf(draft: Draft): string {
    const url = this.highRiskUrlOf(draft);
    if (!url) return '';
    return detectHighRiskRoute(url).label;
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

  @Builder
  private Intro() {
    Column({ space: 14 }) {
      Text(this.connected
        ? `直连 ${this.origin} · 混合输入的附言自动保留为 T1 个人批注`
        : '离线记录不丢稿，连接归知服务端后即可直连入库。')
        .fontSize(13).fontColor($r('app.color.text_secondary')).width('100%')

      Button({ type: ButtonType.Normal }) {
        Row({ space: 16 }) {
          Column({ space: 8 }) {
            Text(this.input.trim() ? '继续未完成的记录' : '记下一个想法或粘贴链接…')
              .fontSize(19).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
            Text(this.input.trim() ? this.input : '支持系统分享；高风控平台支持应用内登录态抓取')
              .fontSize(13).fontColor($r('app.color.text_secondary')).maxLines(2).textOverflow({ overflow: TextOverflow.Ellipsis })
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
          SymbolGlyph($r('sys.symbol.square_and_pencil')).fontSize(26).fontColor([this.palette.accent]).accessibilityLevel('no')
        }.width('100%').padding(22)
      }.width('100%').constraintSize({ minHeight: 110 }).borderRadius(20)
        .backgroundColor($r('app.color.surface')).enabled(!this.busy)
        .clickEffect(pressFeedback(this.settings)).onClick(this.onCompose)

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
    }.width('100%')
  }

  build() {
    List({ scroller: this.scroller, space: 0 }) {
      ListItem() {
        this.Intro()
      }.padding({ bottom: 10 })

      if (this.drafts.length === 0) {
        ListItem() {
          EmptyState({
            icon: $r('sys.symbol.inbox'),
            title: '草稿箱空空如也',
            detail: '在微信、小红书或浏览器点“分享”选归知，或点上方卡片随时记下灵感。'
          })
        }
      } else {
        ForEach(groupByDay<Draft>(this.drafts, (d: Draft): number => d.createdAt, Date.now()), (group: DayGroup<Draft>) => {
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
                  if (this.connected && !this.selecting && this.highRiskUrlOf(draft) !== '') {
                    Row({ space: 8 }) {
                      Text(`检测到${this.highRiskLabelOf(draft)}链接，建议住宅网登录态抓取`)
                        .fontSize(12).fontColor($r('app.color.text_secondary')).layoutWeight(1)
                      Button('应用内抓取', { type: ButtonType.Normal })
                        .height(30).padding({ left: 12, right: 12 }).fontSize(12).borderRadius(15)
                        .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
                        .enabled(!this.busy && !this.isSending(draft))
                        .onClick(() => {
                          const split = splitMixedInput(draft.input, draft.mode);
                          this.onClientCapture(this.highRiskUrlOf(draft), split.userNote, draft.requestId);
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
              Text('服务端处理队列').fontSize(15).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
              Text(`${this.importTasks.length}`).fontSize(12).fontColor($r('app.color.text_tertiary'))
              Blank()
              Button(this.importsLoading ? '刷新中…' : '刷新', { type: ButtonType.Normal })
                .height(30).padding({ left: 10, right: 10 }).fontSize(12).borderRadius(12)
                .backgroundColor($r('app.color.surface')).fontColor($r('app.color.text_secondary'))
                .enabled(!this.importsLoading).onClick(this.onRefreshImports)
              Button('同步入库', { type: ButtonType.Normal })
                .height(30).padding({ left: 10, right: 10 }).fontSize(12).borderRadius(12)
                .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
                .onClick(this.onSyncAfterImport)
            }.width('100%').padding({ top: 14 })

            if (this.importsError) {
              Text(this.importsError).fontSize(12).fontColor($r('app.color.error')).width('100%')
            } else if (this.importTasks.length === 0) {
              Text('暂无近期服务端采集记录；点击「刷新」可读取最新状态。')
                .fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
                .padding(14).backgroundColor($r('app.color.surface')).borderRadius(14)
            } else {
              Column({ space: 8 }) {
                ForEach(this.importTasks, (task: ServerImportTask) => {
                  Column({ space: 6 }) {
                    Row({ space: 8 }) {
                      Text(task.displayName || task.sourceInput || '未命名任务')
                        .fontSize(14).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
                        .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).layoutWeight(1)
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
                          .height(28).padding({ left: 12, right: 12 }).fontSize(12).borderRadius(10)
                          .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
                          .onClick(() => { this.onRetryImport(task.id); })
                      }
                    }.width('100%')
                  }.padding(14).width('100%').backgroundColor($r('app.color.surface')).borderRadius(14)
                }, (task: ServerImportTask): string => `${task.id}_${task.status}_${task.updatedAt}`)
              }.width('100%')
            }
          }.width('100%')
        }
      }
    }.width('100%').height('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
      .padding({ left: 20, right: 20, bottom: this.endOffset })
      .scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
  }
}
