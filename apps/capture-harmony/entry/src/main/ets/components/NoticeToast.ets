import { AppPreferences } from '../services/AppPreferences';
import { pressFeedback, revealTransition } from '../services/InterfaceMotion';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { ThemePalette } from '../services/ThemePalette';

// 轻量悬浮胶囊提示：用于同步完成、草稿保存、复制结果等瞬态反馈。
// 悬浮在内容层之上，不挤压页面布局或标题，自动淡出，轻触可提前收起。
@Component
export struct NoticeToast {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop message: string = '';
  @Prop settings: AppPreferences = new AppPreferences();
  onDismiss: () => void = () => {};

  build() {
    Row({ space: 8 }) {
      SymbolGlyph($r('sys.symbol.checkmark_circle_fill'))
        .fontSize(16)
        .fontColor([this.palette.accent])
        .accessibilityLevel('no')
      Text(this.message)
        .fontSize(13)
        .fontWeight(FontWeight.Medium)
        .lineHeight(18)
        .fontColor($r('app.color.text_primary'))
        .maxLines(2)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .flexShrink(1)
    }
      .alignItems(VerticalAlign.Center)
      .constraintSize({ maxWidth: CONTENT_MAX_WIDTH - 40 })
      .padding({ left: 14, right: 16, top: 10, bottom: 10 })
      .borderRadius(20)
      .backgroundColor(this.settings.material === 'off' ? $r('app.color.surface_muted') : Color.Transparent)
      .backgroundBlurStyle(this.settings.material === 'off' ? BlurStyle.NONE : BlurStyle.COMPONENT_ULTRA_THICK)
      .border({ width: 0.8, color: $r('app.color.border_subtle') })
      .shadow(ShadowStyle.OUTER_DEFAULT_MD)
      .clickEffect(pressFeedback(this.settings))
      .accessibilityText(`${this.message}，轻触关闭`)
      .transition(revealTransition(this.settings))
      .onClick(this.onDismiss)
  }
}
