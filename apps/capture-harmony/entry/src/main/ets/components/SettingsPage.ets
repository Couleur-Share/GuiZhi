import { pasteboard } from '@kit.BasicServicesKit';
import { AppPreferences, clonePreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { panelMaterial } from '../services/ImmersiveAppearance';
import { animationSpeedLabel, pressFeedback, revealTransition } from '../services/InterfaceMotion';
import { appVersionLabel } from '../services/AppVersion';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { hapticTap } from '../services/Haptics';
import { relativeTime } from '../core/RelativeTime';
import {
  appearanceSummary, cacheSummary, captureSummary, clientVersionDisplay, customizedPreferenceCount,
  formatCacheBytes, hasLocalCache, serverSummary
} from '../v2/SettingsSummary';
import { AppearanceSettings } from './AppearanceSettings';
import { SettingChoiceRow, SettingSwitchRow, SettingsRouteRow } from './SettingsRows';

// 归知 2.0 设置页：按任务对象分三组——服务与本机数据（服务端、离线缓存与安全）、使用偏好（收集、外观）、应用信息（关于）。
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
  @Prop lastSyncedAt: number = 0;
  @Prop cacheBytes: number = 0;
  @Prop endOffset: number = 112;
  @Prop safeBottomVp: number = 0;
  // NavPathStack 是控制器而非响应式数据，不能加 @State，否则 build 期间会触发 AceStateMgmt 告警。
  private routes: NavPathStack = new NavPathStack();
  private version: string = appVersionLabel();
  // 行内二次确认：'' | 'clearCache' | 'resetPrefs'；切页或返回时重置。
  @State pendingConfirm: string = '';
  // 「开源许可与致谢」折叠状态；切页或返回时收起。
  @State licenseExpanded: boolean = false;

  onNotice: (message: string) => void = () => {};
  onRetryHolding: () => void = () => {};
  onChange: (settings: AppPreferences) => void = () => {};
  onReset: () => void = () => {};
  onOpenConnect: () => void = () => {};
  onClearCache: () => void = () => {};
  onDetail: (visible: boolean) => void = () => {};

  private update(key: string, value: string): void {
    const next = clonePreferences(this.settings);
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

  private resetTransient(): void {
    this.pendingConfirm = '';
    this.licenseExpanded = false;
  }

  private open(name: string): void {
    this.resetTransient();
    if (this.routes.size() === 0) this.routes.pushPath({ name: name }, !this.settings.reduceMotion);
  }
  private back(): boolean { this.resetTransient(); this.routes.pop(!this.settings.reduceMotion); return true; }

  private async copyVersionInfo(): Promise<void> {
    hapticTap(this.settings);
    try {
      await pasteboard.getSystemPasteboard().setData(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, clientVersionDisplay(this.version))
      );
      this.onNotice('已复制客户端版本');
    } catch {
      this.onNotice('复制失败，请稍后重试');
    }
  }

  private serverDetail(): string {
    const synced = this.lastSyncedAt > 0 ? relativeTime(this.lastSyncedAt, Date.now()) : '';
    return serverSummary(this.connected, this.serverOrigin, synced);
  }

  @Builder
  private Paragraph(text: string) {
    Text(text).fontSize(14).lineHeight(23).fontColor($r('app.color.text_secondary'))
      .padding(20).width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
  }

  @Builder
  private GroupTitle(text: string) {
    Text(text).fontSize(12).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_tertiary'))
      .width('100%').padding({ left: 6, top: 4 })
  }

  // 主按钮 + 行内二次确认：点击主按钮展开「取消 / 确认」，确认后才执行 onConfirm。
  @Builder
  private ConfirmAction(key: string, label: string, confirmLabel: string, danger: boolean, enabled: boolean,
    onConfirm: () => void) {
    Column({ space: 8 }) {
      Button(label, { type: ButtonType.Normal }).height(54).width('100%').fontSize(15)
        .fontColor($r('app.color.text_primary')).backgroundColor($r('app.color.surface')).borderRadius(20)
        .clickEffect(pressFeedback(this.settings)).enabled(enabled)
        .onClick(() => {
          hapticTap(this.settings);
          this.pendingConfirm = this.pendingConfirm === key ? '' : key;
        })
      if (this.pendingConfirm === key && enabled) {
        Row({ space: 8 }) {
          Button('取消', { type: ButtonType.Normal })
            .layoutWeight(1).height(42).fontSize(14).borderRadius(14)
            .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
            .clickEffect(pressFeedback(this.settings))
            .onClick(() => { this.pendingConfirm = ''; })
          Button(confirmLabel, { type: ButtonType.Normal })
            .layoutWeight(1).height(42).fontSize(14).fontWeight(FontWeight.Medium).borderRadius(14)
            .backgroundColor(danger ? $r('app.color.error_soft') : this.palette.soft)
            .fontColor(danger ? $r('app.color.error') : this.palette.accent)
            .clickEffect(pressFeedback(this.settings))
            .onClick(() => { this.pendingConfirm = ''; onConfirm(); })
        }.width('100%')
      }
    }.width('100%')
  }

  // @Builder 内不能写局部变量，偏离默认值的项数与可否重置由方法给出。
  private customCount(): number { return customizedPreferenceCount(this.settings); }
  private canReset(): boolean { return !this.busy && this.customCount() > 0; }

  // 「恢复默认偏好」行：置于设置首页「使用偏好」分组末尾，沿用 SettingsRouteRow 的无底框 22fp 主题色图标规范。
  @Builder
  private PreferenceResetRow(key: string) {
    Column() {
      Button({ type: ButtonType.Normal }) {
        Row({ space: 12 }) {
          Column() {
            SymbolGlyph($r('sys.symbol.arrow_counterclockwise'))
              .fontSize(22)
              .fontColor([this.palette.accent])
              .accessibilityLevel('no')
          }.width(44).height(44).borderRadius(14).justifyContent(FlexAlign.Center)

          Column({ space: 4 }) {
            Text('恢复默认偏好')
              .fontSize(16).fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_primary'))
              .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            Text(this.customCount() > 0 ? '不影响草稿、缓存与服务端连接' : '当前已是默认设置')
              .fontSize(13).lineHeight(18).fontColor($r('app.color.text_secondary')).maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)

          SymbolGlyph(this.pendingConfirm === key ? $r('sys.symbol.chevron_up') : $r('sys.symbol.chevron_down'))
            .fontSize(12).fontColor([$r('app.color.text_tertiary')]).accessibilityLevel('no')
        }.width('100%').padding(18).constraintSize({ minHeight: 76 })
      }
        .width('100%').padding(0).borderRadius(20)
        .backgroundColor(Color.Transparent)
        .enabled(this.canReset())
        .opacity(this.canReset() ? 1 : 0.5)
        .clickEffect(pressFeedback(this.settings))
        .accessibilityText(this.customCount() > 0 ? '恢复默认偏好，不影响草稿、缓存与服务端连接' : '恢复默认偏好，当前已是默认设置')
        .onClick(() => {
          hapticTap(this.settings);
          this.pendingConfirm = this.pendingConfirm === key ? '' : key;
        })

      if (this.pendingConfirm === key && this.canReset()) {
        Row({ space: 8 }) {
          Button('取消', { type: ButtonType.Normal })
            .layoutWeight(1).height(40).fontSize(14).borderRadius(12)
            .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
            .clickEffect(pressFeedback(this.settings))
            .onClick(() => { this.pendingConfirm = ''; })
          Button('确认恢复默认', { type: ButtonType.Normal })
            .layoutWeight(1).height(40).fontSize(14).fontWeight(FontWeight.Medium).borderRadius(12)
            .backgroundColor(this.palette.soft).fontColor(this.palette.accent)
            .clickEffect(pressFeedback(this.settings))
            .onClick(() => { this.pendingConfirm = ''; this.onReset(); })
        }.width('100%').padding({ left: 18, right: 18, bottom: 16 })
      }
    }.width('100%')
  }

  // 「关于归知」顶部品牌与版本卡片：点击版本行复制「版本 · HarmonyOS NEXT」。
  @Builder
  private AboutBrandCard() {
    Column() {
      Column({ space: 10 }) {
        Image($r('app.media.app_icon')).width(64).height(64).borderRadius(16)
          .border({ width: 0.5, color: $r('app.color.border_subtle') })
        Text('归知').fontSize(22).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
        Text('自托管优先的 AI 个人知识与 Agent 记忆中枢').fontSize(13).lineHeight(20)
          .fontColor($r('app.color.text_secondary')).textAlign(TextAlign.Center)
      }.width('100%').padding({ left: 24, right: 24, top: 26, bottom: 20 })
      Divider().color($r('app.color.border_subtle')).margin({ left: 18, right: 18 })
      Button({ type: ButtonType.Normal }) {
        Row({ space: 12 }) {
          Text('客户端版本').fontSize(14).fontColor($r('app.color.text_secondary'))
          Row({ space: 10 }) {
            // Button 内部子 Text 不可挂 copyOption，否则会注册独立手势吞掉整行单击复制事件。
            Text(clientVersionDisplay(this.version)).fontSize(14).fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_primary'))
              .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis }).flexShrink(1)
            Text('复制').fontSize(13).fontWeight(FontWeight.Medium).fontColor(this.palette.accent)
          }.layoutWeight(1).justifyContent(FlexAlign.End)
        }.width('100%').padding({ left: 18, right: 18, top: 15, bottom: 15 })
      }
        .width('100%').padding(0).borderRadius(0).backgroundColor(Color.Transparent)
        .clickEffect(pressFeedback(this.settings))
        .accessibilityText(`客户端版本，${clientVersionDisplay(this.version)}，点击复制`)
        .onClick(() => { this.copyVersionInfo(); })
    }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
      .border({ width: 0.5, color: $r('app.color.border_subtle') }).clip(true)
  }

  // 「开源许可与致谢」折叠卡片：图标沿用无底框 44×44 / 22fp 线性主题色规范，内容严格取自仓库 NOTICE。
  @Builder
  private LicenseCard() {
    Column() {
      Button({ type: ButtonType.Normal }) {
        Row({ space: 12 }) {
          Column() {
            SymbolGlyph($r('sys.symbol.doc_plaintext')).fontSize(22)
              .fontColor([this.palette.accent]).accessibilityLevel('no')
          }.width(44).height(44).borderRadius(14).justifyContent(FlexAlign.Center)
          Column({ space: 4 }) {
            Text('GNU AGPL-3.0 开源许可').fontSize(16).fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_primary'))
            Text('Copyright © 2026 Couleur-Share').fontSize(13).lineHeight(18)
              .fontColor($r('app.color.text_secondary')).maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)
          SymbolGlyph(this.licenseExpanded ? $r('sys.symbol.chevron_up') : $r('sys.symbol.chevron_down'))
            .fontSize(12).fontColor([$r('app.color.text_tertiary')]).accessibilityLevel('no')
        }.width('100%').padding(18).constraintSize({ minHeight: 76 })
      }
        .width('100%').padding(0).borderRadius(20).backgroundColor(Color.Transparent)
        .clickEffect(pressFeedback(this.settings))
        .accessibilityText(`GNU AGPL-3.0 开源许可，${this.licenseExpanded ? '已展开' : '已收起'}，点击切换第三方归属说明`)
        .onClick(() => {
          hapticTap(this.settings);
          this.licenseExpanded = !this.licenseExpanded;
        })
      if (this.licenseExpanded) {
        Divider().color($r('app.color.border_subtle')).margin({ left: 74, right: 18 })
        Text('归知以 GNU Affero General Public License v3.0（AGPL-3.0）发布。\n\n• 早期应用骨架源自 PromptHub（Copyright © 2025-2026 legeling，AGPL-3.0）。\n• 部分采集来源标识路径取自 Simple Icons（CC0-1.0），各平台名称与商标归原所有者所有，仅用于标识条目来源。')
          .fontSize(12).lineHeight(20).fontColor($r('app.color.text_secondary'))
          .padding({ left: 18, right: 18, top: 12, bottom: 16 }).width('100%')
          .copyOption(CopyOptions.LocalDevice)
      }
    }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
      .border({ width: 0.5, color: $r('app.color.border_subtle') }).clip(true)
  }

  @Builder
  private CollectionPreferences() {
    this.GroupTitle('采集与系统分享')
    Column() {
      SettingChoiceRow({ title: '默认收集方式', icon: $r('sys.symbol.doc_text'), settings: this.settings,
        value: this.settings.defaultMode === 'auto' ? '自动识别' : this.settings.defaultMode === 'urls' ? '采集链接' : '保存文字',
        interactive: !this.busy, items: [
          { value: '自动识别', action: () => this.update('mode', 'auto') },
          { value: '采集链接', action: () => this.update('mode', 'urls') },
          { value: '保存文字', action: () => this.update('mode', 'text') }
        ] })
      Divider().color($r('app.color.border_subtle')).margin({ left: 50 }).width('82%')
      SettingSwitchRow({ title: '系统分享后自动提交', icon: $r('sys.symbol.paperplane'), settings: this.settings,
        value: this.settings.autoSendShare, interactive: !this.busy, onChange: (checked: boolean) => this.update('autoSend', `${checked}`) })
    }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
    Text('「自动识别」与「采集链接」遇到文字加链接时，都会提取链接并将附言存为个人批注（搜索与问答优先参考）。系统分享始终先存本机草稿；开启自动提交后，仅在前台且已连接服务端时自动发送。')
      .fontSize(12).lineHeight(20).fontColor($r('app.color.text_secondary')).width('100%').padding({ left: 8, right: 8, bottom: 4 })
    this.GroupTitle('编辑与列表显示')
    Column() {
      SettingChoiceRow({ title: '列表摘要行数', icon: $r('sys.symbol.list_square_bill'), settings: this.settings,
        value: this.settings.previewLines === 3 ? '精简 · 1 行' : '详细 · 3 行', interactive: !this.busy, items: [
          { value: '精简 · 1 行', action: () => this.update('preview', '3') },
          { value: '详细 · 3 行', action: () => this.update('preview', '6') }
        ] })
      Divider().color($r('app.color.border_subtle')).margin({ left: 50 }).width('82%')
      SettingSwitchRow({ title: '编辑时显示字数', icon: $r('sys.symbol.square_and_pencil'), settings: this.settings,
        value: this.settings.showCount, interactive: !this.busy, onChange: (checked: boolean) => this.update('count', `${checked}`) })
    }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
    Text('同时控制收集页「待发送草稿」与「知识库」列表的摘要行数。')
      .fontSize(12).lineHeight(20).fontColor($r('app.color.text_secondary')).width('100%').padding(8)
  }

  private destinationTitleOptions(): NavigationTitleOptions {
    return {
      barStyle: BarStyle.STACK,
      scrollEffectOptions: { scrollEffectType: ScrollEffectType.GRADUAL_BLUR },
      systemMaterial: panelMaterial(this.settings)
    };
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
            this.Paragraph('设备访问令牌保存在鸿蒙系统 Asset Store（禁止云同步），请求强制禁用重定向，防止凭证外泄。更换服务端或清除凭证请在设置页「归知服务端」中操作。')
            this.Paragraph(`本机离线缓存：${this.itemCount} 条知识 · ${this.wikiCount} 页 Wiki（占用 ${formatCacheBytes(this.cacheBytes)}），保存在应用私有沙箱中，支持飞行模式检索与阅读。`)
            this.ConfirmAction('clearCache', '清空本机离线缓存', '确认清空缓存', true,
              !this.busy && hasLocalCache(this.itemCount, this.wikiCount, this.cacheBytes), () => this.onClearCache())
          } else {
            this.AboutBrandCard()
            this.GroupTitle('开源许可与致谢')
            this.LicenseCard()
          }
        }.width('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH }).padding({ left: 20, right: 20, top: 68, bottom: 32 + this.safeBottomVp })
      }.width('100%').height('100%').align(Alignment.Top).scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
    }.title(name === 'appearance' ? '外观、动效与握姿' : name === 'capture' ? '收集偏好' : name === 'privacy' ? '离线缓存与安全' : '关于归知', this.destinationTitleOptions())
      .backgroundColor($r('app.color.page_background')).onBackPressed(() => this.back())
      .onShown(() => { this.resetTransient(); this.onDetail(true); })
      .onHidden(() => { this.resetTransient(); this.onDetail(false); })
  }

  build() {
    Navigation(this.routes) {
      Scroll() {
        Column({ space: 12 }) {
          Text('设置').fontSize(30).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
            .width('100%').padding({ left: 4, top: 16, bottom: 14 })
          this.GroupTitle('服务与本机数据')
          Column() {
            SettingsRouteRow({
              title: '归知服务端',
              detail: this.serverDetail(),
              icon: $r('sys.symbol.link'),
              settings: this.settings,
              grouped: true,
              badgeText: this.connected ? '已连接' : '',
              onOpen: this.onOpenConnect
            })
            Divider().color($r('app.color.border_subtle')).margin({ left: 74, right: 18 })
            SettingsRouteRow({
              title: '离线缓存与安全',
              detail: cacheSummary(this.itemCount, this.wikiCount, this.cacheBytes),
              icon: $r('sys.symbol.lock_shield'),
              settings: this.settings,
              grouped: true,
              onOpen: () => this.open('privacy')
            })
          }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
            .transition(revealTransition(this.settings))
          this.GroupTitle('使用偏好')
          Column() {
            SettingsRouteRow({
              title: '收集偏好',
              detail: captureSummary(this.settings.defaultMode, this.settings.autoSendShare),
              icon: $r('sys.symbol.doc_text'),
              settings: this.settings,
              grouped: true,
              onOpen: () => this.open('capture')
            })
            Divider().color($r('app.color.border_subtle')).margin({ left: 74, right: 18 })
            SettingsRouteRow({
              title: '外观、动效与握姿',
              detail: appearanceSummary(this.palette.label, this.settings.theme, this.settings.reduceMotion,
                animationSpeedLabel(this.settings.animationSpeed)),
              icon: $r('sys.symbol.paintpalette'),
              settings: this.settings,
              grouped: true,
              onOpen: () => this.open('appearance')
            })
            Divider().color($r('app.color.border_subtle')).margin({ left: 74, right: 18 })
            this.PreferenceResetRow('resetPrefs')
          }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
            .transition(revealTransition(this.settings, 1))
          this.GroupTitle('应用信息')
          Column() {
            SettingsRouteRow({
              title: '关于归知',
              detail: `版本 ${this.version} · 应用信息与开源许可`,
              icon: $r('sys.symbol.info_circle'),
              settings: this.settings,
              grouped: true,
              onOpen: () => this.open('about')
            })
          }.width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
            .transition(revealTransition(this.settings, 2))
        }.padding({ left: 20, right: 20, bottom: this.endOffset }).width('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
      }.height('100%').width('100%').align(Alignment.Top).scrollBar(BarState.Off).edgeEffect(EdgeEffect.Spring)
        .clipContent(ContentClipMode.SAFE_AREA)
    }.mode(NavigationMode.Stack).hideTitleBar(true).navDestination(this.Destination).width('100%').height('100%')
      .backgroundColor($r('app.color.page_background'))
  }
}
