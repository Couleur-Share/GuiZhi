import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { animationSpeedLabel, pressFeedback, revealTransition } from '../services/InterfaceMotion';
import { appVersionLabel } from '../services/AppVersion';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { AppearanceSettings } from './AppearanceSettings';
import { SettingChoiceRow, SettingSwitchRow, SettingsRouteRow } from './SettingsRows';

// 归知 2.0 设置页：服务端连接入口置顶，保留外观与动效、收集偏好、关于归知。
@Component
export struct SettingsPage {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop busy: boolean = false;
  @Prop holdingMessage: string = '等待握持识别';
  @Prop connected: boolean = false;
  @Prop serverOrigin: string = '';
  @Prop itemCount: number = 0;
  @Prop wikiCount: number = 0;
  @State routes: NavPathStack = new NavPathStack();
  private version: string = appVersionLabel();

  onRetryHolding: () => void = () => {};
  onChange: (settings: AppPreferences) => void = () => {};
  onReset: () => void = () => {};
  onOpenConnect: () => void = () => {};
  onClearCache: () => void = () => {};
  onDetail: (visible: boolean) => void = () => {};

  private update(key: string, value: string): void {
    const next = JSON.parse(JSON.stringify(this.settings)) as AppPreferences;
    switch (key) {
      case 'themeColor': next.themeColor = value; break;
      case 'theme': next.theme = value; break;
      case 'material': next.material = value; break;
      case 'tabStyle': next.tabStyle = value; break;
      case 'speed': next.animationSpeed = value; break;
      case 'light': next.lightFeedback = value === 'true'; break;
      case 'motion': next.reduceMotion = value === 'true'; break;
      case 'hand': next.handedness = value === 'true'; break;
      case 'mode': next.defaultMode = value === 'urls' ? 'urls' : value === 'text' ? 'text' : 'auto'; break;
      case 'preview': next.previewLines = value === '6' ? 6 : 3; break;
      case 'count': next.showCount = value === 'true'; break;
      case 'autoSend': next.autoSendShare = value === 'true'; break;
    }
    this.onChange(next);
  }

  private open(name: string): void {
    if (this.routes.size() === 0) this.routes.pushPath({ name: name }, !this.settings.reduceMotion);
  }
  private back(): boolean { this.routes.pop(!this.settings.reduceMotion); return true; }

  @Builder
  private Paragraph(text: string) {
    Text(text).fontSize(14).lineHeight(23).fontColor($r('app.color.text_secondary'))
      .padding(20).width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
  }

  @Builder
  private CollectionPreferences() {
    Column() {
      SettingChoiceRow({ title: '默认收集方式', icon: $r('sys.symbol.doc_text'), settings: this.settings,
        value: this.settings.defaultMode === 'auto' ? '自动识别' : this.settings.defaultMode === 'urls' ? '采集链接' : '保存文字',
        interactive: !this.busy, items: [
          { value: '自动识别', action: () => this.update('mode', 'auto') },
          { value: '采集链接', action: () => this.update('mode', 'urls') },
          { value: '保存文字', action: () => this.update('mode', 'text') }
        ] })
      Divider().color($r('app.color.border_subtle')).margin({ left: 50 }).width('82%')
      SettingChoiceRow({ title: '内容预览', icon: $r('sys.symbol.list_square_bill'), settings: this.settings,
        value: this.settings.previewLines === 3 ? '精简 · 1 行' : '详细 · 3 行', interactive: !this.busy, items: [
          { value: '精简 · 1 行', action: () => this.update('preview', '3') },
          { value: '详细 · 3 行', action: () => this.update('preview', '6') }
        ] })
      Divider().color($r('app.color.border_subtle')).margin({ left: 50 }).width('82%')
      SettingSwitchRow({ title: '编辑时显示字数', icon: $r('sys.symbol.doc_text'), settings: this.settings,
        value: this.settings.showCount, interactive: !this.busy, onChange: (checked: boolean) => this.update('count', `${checked}`) })
      Divider().color($r('app.color.border_subtle')).margin({ left: 50 }).width('82%')
      SettingSwitchRow({ title: '分享后自动提交服务端', icon: $r('sys.symbol.paperplane'), settings: this.settings,
        value: this.settings.autoSendShare, interactive: !this.busy, onChange: (checked: boolean) => this.update('autoSend', `${checked}`) })
    }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
    Text('混合内容（文字 + 链接）按链接采集时，链接外的文字将自动保存为个人批注（T1）。高风控平台链接可手动在收集页使用“应用内抓取”。')
      .fontSize(12).lineHeight(20).fontColor($r('app.color.text_secondary')).width('100%').padding(8)
  }

  @Builder
  private Destination(name: string) {
    NavDestination() {
      Scroll() {
        Column({ space: 12 }) {
          if (name === 'appearance') {
            AppearanceSettings({ settings: this.settings, busy: this.busy, holdingMessage: this.holdingMessage,
              onRetryHolding: this.onRetryHolding, onChange: (key: string, value: string) => this.update(key, value) })
          } else if (name === 'capture') {
            this.CollectionPreferences()
          } else if (name === 'privacy') {
            SettingsRouteRow({
              title: '管理归知服务端连接',
              detail: this.connected ? this.serverOrigin : '尚未连接',
              icon: $r('sys.symbol.link'),
              settings: this.settings,
              onOpen: this.onOpenConnect
            })
            this.Paragraph('设备访问令牌保存在鸿蒙系统 Asset Store（禁止云同步），请求强制禁用重定向，防止凭证外泄。')
            this.Paragraph(`本机离线缓存：${this.itemCount} 条知识 · ${this.wikiCount} 页 Wiki，保存在应用私有沙箱中，支持飞行模式检索与阅读。`)
            Button('清空本机离线缓存', { type: ButtonType.Normal }).height(54).width('100%').fontSize(15)
              .fontColor($r('app.color.text_primary')).backgroundColor($r('app.color.surface')).borderRadius(20)
              .clickEffect(pressFeedback(this.settings)).enabled(!this.busy && (this.itemCount > 0 || this.wikiCount > 0))
              .onClick(this.onClearCache)
          } else {
            Column({ space: 12 }) {
              Image($r('app.media.app_icon')).width(64).height(64).borderRadius(16)
              Text('归知').fontSize(22).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
              Text(`${this.version} · 归知 2.0 鸿蒙端`).fontSize(13).fontColor($r('app.color.text_secondary'))
              Text('自托管优先的 AI 个人知识与记忆中枢。').fontSize(14).fontColor($r('app.color.text_secondary'))
            }.width('100%').padding(28).backgroundColor($r('app.color.surface')).borderRadius(20)
            Button('恢复默认外观与偏好', { type: ButtonType.Normal }).height(54).width('100%').fontSize(15)
              .fontColor($r('app.color.text_primary')).backgroundColor($r('app.color.surface')).borderRadius(20)
              .clickEffect(pressFeedback(this.settings)).enabled(!this.busy).onClick(this.onReset)
            Text('只重置外观与收集偏好，保留本机草稿、离线缓存和服务端连接。').fontSize(12).lineHeight(20)
              .fontColor($r('app.color.text_secondary')).padding(8).width('100%')
          }
        }.width('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH }).padding({ left: 20, right: 20, top: 12, bottom: 32 })
      }.width('100%').height('100%').align(Alignment.Top).scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
    }.title(name === 'appearance' ? '外观与动效' : name === 'capture' ? '收集偏好' : name === 'privacy' ? '同步与隐私' : '关于归知')
      .backgroundColor($r('app.color.page_background')).onBackPressed(() => this.back())
      .onShown(() => this.onDetail(true)).onHidden(() => this.onDetail(false))
  }

  build() {
    Navigation(this.routes) {
      Scroll() {
        Column({ space: 12 }) {
          Text('设置').fontSize(30).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
            .width('100%').padding({ left: 4, top: 16, bottom: 14 })
          SettingsRouteRow({
            title: '归知服务端',
            detail: this.connected ? `${this.serverOrigin} · ${this.itemCount} 条` : '点击配置地址与设备令牌',
            icon: $r('sys.symbol.link'),
            settings: this.settings,
            onOpen: this.onOpenConnect
          }).transition(revealTransition(this.settings))
          SettingsRouteRow({
            title: '外观与动效',
            detail: `${this.palette.label} · ${this.settings.reduceMotion ? '减少动效' : animationSpeedLabel(this.settings.animationSpeed) + '动效'}`,
            icon: $r('sys.symbol.paintpalette_fill'),
            settings: this.settings,
            onOpen: () => this.open('appearance')
          }).transition(revealTransition(this.settings, 1))
          SettingsRouteRow({
            title: '收集偏好',
            detail: '默认方式、预览、字数与自动提交',
            icon: $r('sys.symbol.doc_text'),
            settings: this.settings,
            onOpen: () => this.open('capture')
          }).transition(revealTransition(this.settings, 2))
          SettingsRouteRow({
            title: '同步与隐私',
            detail: '安全凭证与离线缓存管理',
            icon: $r('sys.symbol.lock_shield'),
            settings: this.settings,
            onOpen: () => this.open('privacy')
          }).transition(revealTransition(this.settings, 3))
          SettingsRouteRow({
            title: '关于归知',
            detail: `${this.version} · 恢复默认偏好`,
            icon: $r('sys.symbol.info_circle'),
            settings: this.settings,
            onOpen: () => this.open('about')
          }).transition(revealTransition(this.settings, 4))
        }.padding({ left: 20, right: 20, bottom: 112 }).width('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
      }.height('100%').width('100%').align(Alignment.Top).scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
    }.mode(NavigationMode.Stack).hideTitleBar(true).navDestination(this.Destination).width('100%').height('100%')
      .backgroundColor($r('app.color.page_background'))
  }
}
