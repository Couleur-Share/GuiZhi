import { SymbolGlyphModifier } from '@kit.ArkUI';
import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { pressFeedback } from '../services/InterfaceMotion';
import { panelMaterial } from '../services/ImmersiveAppearance';

@Component
export struct SettingChoiceRow {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop title: string = '';
  @Prop value: string = '';
  @Prop icon: Resource = $r('sys.symbol.paintpalette_fill');
  @Prop interactive: boolean = true;
  items: MenuElement[] = [];

  @Builder
  private ChoiceMenu() {
    Menu() {
      ForEach(this.items, (item: MenuElement) => {
        MenuItem({ content: item.value,
          symbolEndIcon: item.value === this.value ? new SymbolGlyphModifier($r('sys.symbol.checkmark')) : undefined })
          .selected(item.value === this.value).enabled(this.interactive)
          .onClick(() => { if (this.interactive && item.action) item.action(); })
      }, (item: MenuElement) => JSON.stringify(item.value))
    }
  }

  build() {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 12 }) {
        SymbolGlyph(this.icon).fontSize(22).fontColor([this.palette.accent])
        Text(this.title).fontSize(16).fontColor($r('app.color.text_primary')).layoutWeight(1)
          .textAlign(TextAlign.Start)
        Text(this.value).fontSize(13).fontColor($r('app.color.text_secondary')).constraintSize({ maxWidth: '42%' })
        SymbolGlyph($r('sys.symbol.chevron_down')).fontSize(12).fontColor([$r('app.color.text_tertiary')])
      }.width('100%').constraintSize({ minHeight: 60 }).padding({ left: 16, right: 16, top: 8, bottom: 8 })
    }.width('100%').padding(0).backgroundColor(Color.Transparent).borderRadius(16)
      .enabled(this.interactive).opacity(this.interactive ? 1 : 0.5).clickEffect(pressFeedback(this.settings))
      .accessibilityText(`${this.title}，${this.value}`)
      .bindMenu(this.ChoiceMenu(), { placement: Placement.BottomRight, systemMaterial: panelMaterial(this.settings) })
  }
}

@Component
export struct SettingSwitchRow {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop title: string = '';
  @Prop value: boolean = false;
  @Prop icon: Resource = $r('sys.symbol.livephoto');
  @Prop interactive: boolean = true;
  onChange: (value: boolean) => void = () => {};
  build() {
    Button({ type: ButtonType.Normal }) {
      Row({ space: 12 }) {
        SymbolGlyph(this.icon).fontSize(22).fontColor([this.palette.accent]).accessibilityLevel('no')
        Text(this.title).fontSize(16).fontColor($r('app.color.text_primary')).layoutWeight(1)
          .textAlign(TextAlign.Start)
        Toggle({ type: ToggleType.Switch, isOn: this.value }).selectedColor(this.palette.accent)
          .enabled(this.interactive).hitTestBehavior(HitTestMode.None).accessibilityLevel('no')
      }.width('100%').constraintSize({ minHeight: 60 }).padding({ left: 16, right: 16, top: 8, bottom: 8 })
    }.width('100%').padding(0).backgroundColor(Color.Transparent).borderRadius(16)
      .enabled(this.interactive).opacity(this.interactive ? 1 : 0.5).clickEffect(pressFeedback(this.settings))
      .accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.SWITCH)
      .accessibilityText(this.title).accessibilityChecked(this.value)
      .onClick(() => { if (this.interactive) this.onChange(!this.value); })
  }
}

@Component
export struct SettingsRouteRow {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop title: string = '';
  @Prop detail: string = '';
  @Prop icon: Resource = $r('sys.symbol.paintpalette_fill');
  // 分组模式：行背景透明，由外层分组卡片提供 surface 与圆角；左侧固定 44×44 图标区保证跨行对齐。
  @Prop grouped: boolean = false;
  // 标题右侧的在线状态胶囊文案（空串不显示）。
  @Prop badgeText: string = '';
  // 图标区使用主题色浅底衬。
  @Prop softIconBg: boolean = false;
  onOpen: () => void = () => {};
  build() {
    Button({ type: ButtonType.Normal }) {
      Row({ space: this.grouped ? 12 : 14 }) {
        if (this.grouped) {
          Column() {
            SymbolGlyph(this.icon).fontSize(22).fontColor([this.palette.accent]).accessibilityLevel('no')
          }.width(44).height(44).borderRadius(14).justifyContent(FlexAlign.Center)
            .backgroundColor(this.softIconBg ? this.palette.soft : Color.Transparent)
        } else {
          SymbolGlyph(this.icon).fontSize(24).fontColor([this.palette.accent])
        }
        Column({ space: 4 }) {
          Row({ space: 8 }) {
            Text(this.title).fontSize(16).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
              .flexShrink(1).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            if (this.badgeText) {
              Row({ space: 4 }) {
                SymbolGlyph($r('sys.symbol.checkmark_circle_fill'))
                  .fontSize(12).fontColor([$r('app.color.success')]).accessibilityLevel('no')
                Text(this.badgeText).fontSize(11).fontWeight(FontWeight.Medium).fontColor($r('app.color.success'))
              }.padding({ left: 8, right: 9, top: 4, bottom: 4 }).borderRadius(999)
                .backgroundColor($r('app.color.success_soft'))
            }
          }.width('100%')
          Text(this.detail).fontSize(13).fontColor($r('app.color.text_secondary')).maxLines(2)
        }.layoutWeight(1).alignItems(HorizontalAlign.Start)
        SymbolGlyph($r('sys.symbol.chevron_right')).fontSize(14).fontColor([$r('app.color.text_tertiary')])
      }.padding(18).width('100%').constraintSize({ minHeight: this.grouped ? 76 : 80 })
    }.width('100%').padding(0).borderRadius(20)
      .backgroundColor(this.grouped ? Color.Transparent : $r('app.color.surface'))
      .clickEffect(pressFeedback(this.settings))
      .accessibilityText(`${this.title}${this.badgeText ? '，' + this.badgeText : ''}，${this.detail}`).onClick(this.onOpen)
  }
}
