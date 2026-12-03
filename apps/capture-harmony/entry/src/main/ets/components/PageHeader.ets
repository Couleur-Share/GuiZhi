import { AppPreferences } from '../services/AppPreferences';
import { hapticTap } from '../services/Haptics';
import { ThemePalette } from '../services/ThemePalette';
import { pressFeedback } from '../services/InterfaceMotion';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { relativeTime } from '../core/RelativeTime';
import { compactServerOrigin } from '../v2/AskModel';

// 归知 2.0 顶栏（知识库 / 收集 / Wiki）；tab=0/2 右侧主操作为增量同步或连接，tab=1（收集）改为标题下的可点连接状态胶囊。
@Component
export struct PageHeader {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop tab: number = 0;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop leftHand: boolean = false;
  @Prop loading: boolean = false;
  @Prop connected: boolean = true;
  @Prop origin: string = '';
  @Prop interactive: boolean = true;
  @Prop lastSyncedAt: number = 0;
  @Prop syncStatus: string = '';
  @State actionPulse: number = 0;
  onAction: () => void = () => {};

  // 知识库 / Wiki 顶栏标题下的同步副状态：同步中显示进度，未连接提示，否则显示上次同步时间；收集页不显示。
  private subStatus(): string {
    if (this.tab !== 0 && this.tab !== 2) return '';
    if (this.loading && this.syncStatus) return this.syncStatus;
    if (!this.connected) return '未连接服务端';
    if (this.lastSyncedAt > 0) return `上次同步 · ${relativeTime(this.lastSyncedAt, Date.now())}`;
    return '';
  }

  @Builder
  private Action() {
    Button({ type: ButtonType.Circle }) {
      if (this.loading) {
        LoadingProgress().width(20).height(20).color(this.palette.accent)
      } else if (!this.connected) {
        SymbolGlyph($r('sys.symbol.link')).fontSize(20).fontColor([this.palette.accent])
      } else {
        SymbolGlyph($r('sys.symbol.arrow_clockwise')).fontSize(22).fontColor([this.palette.accent])
          .symbolEffect(new BounceSymbolEffect(EffectScope.WHOLE, EffectDirection.UP), this.settings.reduceMotion ? 0 : this.actionPulse)
      }
    }.width(44).height(44).backgroundColor($r('app.color.surface')).enabled(this.interactive)
      .clickEffect(pressFeedback(this.settings))
      .accessibilityText(this.connected ? (this.tab === 2 ? '同步知识库与 Wiki' : '增量同步知识库') : '连接归知服务端')
      .onClick(() => {
        this.actionPulse += 1;
        hapticTap(this.settings);
        this.onAction();
      })
  }

  // 收集页标题下的连接状态胶囊：已直连显示精简来源，未连接提示去连接；点击打开连接面板。
  @Builder
  private ConnectionPill() {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 6 }) {
        Row().width(6).height(6).borderRadius(3)
          .backgroundColor(this.connected ? $r('app.color.success') : $r('app.color.warning'))
        Text(this.connected ? `已直连 ${compactServerOrigin(this.origin) || '服务端'}` : '未连接服务端 · 去连接')
          .fontSize(12).fontColor($r('app.color.text_secondary')).maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis }).constraintSize({ maxWidth: 250 })
        SymbolGlyph($r('sys.symbol.chevron_right')).fontSize(12).fontColor([$r('app.color.text_tertiary')]).accessibilityLevel('no')
      }
    }.height(28).padding({ left: 10, right: 8 })
      .backgroundColor($r('app.color.surface')).border({ width: 1, color: $r('app.color.border_subtle'), radius: 14 })
      .borderRadius(14)
      .enabled(this.interactive).clickEffect(pressFeedback(this.settings))
      .onClick(() => {
        hapticTap(this.settings);
        this.onAction();
      })
  }

  build() {
    Row({ space: 12 }) {
      Column({ space: this.tab === 1 ? 6 : 2 }) {
        Text(['知识库', '收集', 'Wiki'][this.tab] || '归知').fontSize(30).fontWeight(FontWeight.Bold)
          .fontColor($r('app.color.text_primary')).maxLines(1).width('100%')
          .minFontSize(22).maxFontSize(30).heightAdaptivePolicy(TextHeightAdaptivePolicy.MIN_FONT_SIZE_FIRST)
        if (this.subStatus() !== '') {
          Text(this.subStatus()).fontSize(12).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).width('100%')
            .fontColor(this.loading && this.syncStatus ? this.palette.accent : $r('app.color.text_tertiary'))
        }
        if (this.tab === 1) { this.ConnectionPill() }
      }.layoutWeight(1).alignItems(HorizontalAlign.Start)
      if (this.tab === 1 && this.loading) { LoadingProgress().width(20).height(20).color(this.palette.accent) }
      if (this.tab !== 1) { this.Action() }
    }.width('100%').constraintSize({ minHeight: 76, maxWidth: CONTENT_MAX_WIDTH }).padding({ left: 24, right: 24, top: 12, bottom: 16 })
  }
}
