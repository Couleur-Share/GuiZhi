import { AppPreferences } from '../services/AppPreferences';
import { hapticTap } from '../services/Haptics';
import { pressFeedback } from '../services/InterfaceMotion';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { ThemePalette } from '../services/ThemePalette';
import { PrimaryAction } from './Actions';
import { relativeTime } from '../core/RelativeTime';

// 归知 2.0 服务端连接面板：
// - 已连接态：紧凑自适应高度，展示服务概览、3 列缓存统计、全宽同步/连通性检测与带防误触二次确认的连接管理卡片；
// - 未连接态：扫码/粘贴连接码快捷配对 + 手动填写 HTTPS 地址与设备 Bearer Token。
@Component
export struct ServerConnectSheet {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop connected: boolean = false;
  @Prop origin: string = '';
  @Prop deviceName: string = '';
  @Prop deviceId: string = '';
  @Prop serverVersion: string = '';
  @Prop itemCount: number = 0;
  @Prop wikiCount: number = 0;
  @Prop lastSyncedAt: number = 0;
  @Prop busy: boolean = false;
  @Prop syncing: boolean = false;
  @Prop syncStatus: string = '';
  @Prop statusMessage: string = '';
  @Prop error: string = '';
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop safeBottomVp: number = 0;

  @State serverUrlInput: string = 'https://guizhi.couleurapp.com';
  @State tokenInput: string = '';
  @State deviceNameInput: string = '我的鸿蒙手机';
  @State pairingCodeInput: string = '';
  // 二次确认状态：'' | 'logout'（仅清凭证）| 'wipe'（断开并清空缓存）
  @State pendingAction: string = '';

  onScan: () => void = () => {};
  onConnectCode: (code: string) => void = () => {};
  onConnectManual: (origin: string, token: string, deviceName: string) => void = () => {};
  onSyncNow: () => void = () => {};
  onCheckConnection: () => void = () => {};
  onDisconnect: (clearCache: boolean) => void = () => {};
  onClose: () => void = () => {};

  private displayHost(): string {
    if (!this.origin) return '归知服务端';
    return this.origin.replace(/^https?:\/\//i, '').replace(/\/+$/, '');
  }

  private lastSyncLabel(): string {
    if (this.syncing) return '同步中';
    if (this.lastSyncedAt <= 0) return '未同步';
    return relativeTime(this.lastSyncedAt, Date.now());
  }

  private metaLine(): string {
    const parts: string[] = [];
    if (this.deviceName) parts.push(this.deviceName);
    if (this.serverVersion) parts.push(`服务端 ${this.serverVersion}`);
    if (this.deviceId) parts.push(`#${this.deviceId.slice(0, 8)}`);
    return parts.join(' · ');
  }

  @Builder
  private StatTile(value: string, label: string, compactValue: boolean = false) {
    Column({ space: 4 }) {
      Text(value)
        .fontSize(compactValue ? 14 : 20)
        .fontWeight(FontWeight.Bold)
        .fontColor($r('app.color.text_primary'))
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
      Text(label)
        .fontSize(11)
        .fontColor($r('app.color.text_tertiary'))
        .maxLines(1)
    }
      .layoutWeight(1)
      .height(66)
      .justifyContent(FlexAlign.Center)
      .alignItems(HorizontalAlign.Center)
      .padding({ left: 8, right: 8 })
      .backgroundColor($r('app.color.surface_muted'))
      .borderRadius(14)
  }

  @Builder
  private ManageActionRow(
    key: string,
    icon: Resource,
    title: string,
    subtitle: string,
    confirmText: string,
    danger: boolean,
    onConfirm: () => void
  ) {
    Column({ space: 10 }) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: 12 }) {
          Column() {
            SymbolGlyph(icon)
              .fontSize(18)
              .fontColor([danger ? $r('app.color.error') : $r('app.color.text_secondary')])
              .accessibilityLevel('no')
          }
            .width(36).height(36).borderRadius(11)
            .justifyContent(FlexAlign.Center)
            .backgroundColor(danger ? $r('app.color.error_soft') : $r('app.color.surface_muted'))

          Column({ space: 2 }) {
            Text(title)
              .fontSize(15).fontWeight(FontWeight.Medium)
              .fontColor(danger ? $r('app.color.error') : $r('app.color.text_primary'))
              .maxLines(1)
            Text(subtitle)
              .fontSize(12).lineHeight(17)
              .fontColor($r('app.color.text_tertiary'))
              .maxLines(2)
          }.alignItems(HorizontalAlign.Start).layoutWeight(1)

          SymbolGlyph($r('sys.symbol.chevron_right'))
            .fontSize(13).fontColor([$r('app.color.text_tertiary')]).accessibilityLevel('no')
        }.width('100%').padding({ left: 16, right: 16, top: 13, bottom: 13 })
      }
        .width('100%').padding(0).borderRadius(16)
        .backgroundColor(Color.Transparent)
        .enabled(!this.busy && !this.syncing)
        .clickEffect(pressFeedback(this.settings))
        .onClick(() => {
          hapticTap(this.settings);
          this.pendingAction = this.pendingAction === key ? '' : key;
        })

      if (this.pendingAction === key) {
        Row({ space: 8 }) {
          Button('取消', { type: ButtonType.Normal })
            .layoutWeight(1).height(38).fontSize(13).borderRadius(12)
            .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
            .enabled(!this.busy && !this.syncing)
            .clickEffect(pressFeedback(this.settings))
            .onClick(() => { this.pendingAction = ''; })

          Button(confirmText, { type: ButtonType.Normal })
            .layoutWeight(1).height(38).fontSize(13).fontWeight(FontWeight.Medium).borderRadius(12)
            .backgroundColor(danger ? $r('app.color.error_soft') : this.palette.soft)
            .fontColor(danger ? $r('app.color.error') : this.palette.accent)
            .enabled(!this.busy && !this.syncing)
            .clickEffect(pressFeedback(this.settings))
            .onClick(() => {
              this.pendingAction = '';
              onConfirm();
            })
        }.width('100%').padding({ left: 16, right: 16, bottom: 14 })
      }
    }.width('100%')
  }

  @Builder
  private ConnectedBody() {
    // 1. 服务状态 + 数据概览 + 同步操作主卡
    Column({ space: 14 }) {
      Row({ space: 12 }) {
        Column() {
          SymbolGlyph($r('sys.symbol.link'))
            .fontSize(22).fontColor([this.palette.accent]).accessibilityLevel('no')
        }
          .width(46).height(46).borderRadius(14)
          .justifyContent(FlexAlign.Center)
          .backgroundColor(this.palette.soft)

        Column({ space: 3 }) {
          Text(this.displayHost())
            .fontSize(17).fontWeight(FontWeight.Bold)
            .fontColor($r('app.color.text_primary'))
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(this.origin)
            .fontSize(12).fontColor($r('app.color.text_secondary'))
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
            .copyOption(CopyOptions.LocalDevice)
          if (this.metaLine()) {
            Text(this.metaLine())
              .fontSize(11).fontColor($r('app.color.text_tertiary'))
              .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
      }.width('100%')

      // 3 列关键统计卡片
      Row({ space: 8 }) {
        this.StatTile(`${this.itemCount}`, '知识条目')
        this.StatTile(`${this.wikiCount}`, '知识 Wiki')
        this.StatTile(this.lastSyncLabel(), '上次同步', true)
      }.width('100%')

      // 主操作与连通性检查（统一全宽圆角按钮，消除零散小胶囊）
      Column({ space: 10 }) {
        PrimaryAction({
          label: this.syncing ? (this.syncStatus || '正在增量同步…') : '立即增量同步',
          icon: $r('sys.symbol.arrow_clockwise'),
          active: !this.busy && !this.syncing,
          settings: this.settings,
          onAction: () => {
            this.pendingAction = '';
            this.onSyncNow();
          }
        })

        Button({ type: ButtonType.Normal }) {
          Row({ space: 8 }) {
            if (this.busy && !this.syncing) {
              LoadingProgress().width(16).height(16).color($r('app.color.text_secondary'))
            } else {
              SymbolGlyph($r('sys.symbol.wifi')).fontSize(17)
                .fontColor([$r('app.color.text_primary')]).accessibilityLevel('no')
            }
            Text(this.busy && !this.syncing ? '正在检查连通性…' : '检查服务端连通性')
              .fontSize(15).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
          }.justifyContent(FlexAlign.Center).width('100%')
        }
          .width('100%').height(46).borderRadius(14)
          .backgroundColor($r('app.color.surface_muted'))
          .enabled(!this.busy && !this.syncing)
          .clickEffect(pressFeedback(this.settings))
          .onClick(() => {
            this.pendingAction = '';
            this.onCheckConnection();
          })
      }.width('100%')
    }
      .padding(18).width('100%')
      .backgroundColor($r('app.color.surface'))
      .borderRadius(20)
      .border({ width: 0.5, color: $r('app.color.border_subtle') })
      .clip(true)

    // 2. 连接管理分组卡片（原生设置行风格 + 二次确认）
    Text('连接管理')
      .fontSize(12).fontWeight(FontWeight.Medium)
      .fontColor($r('app.color.text_tertiary'))
      .width('100%').padding({ left: 6, top: 2 })

    Column() {
      this.ManageActionRow(
        'logout',
        $r('sys.symbol.link_slash'),
        '仅清除设备凭证',
        '保留离线知识库与 Wiki 缓存，下次重连可继续浏览',
        '确认清除凭证',
        false,
        () => this.onDisconnect(false)
      )
      Divider().color($r('app.color.border_subtle')).margin({ left: 64, right: 16 })
      this.ManageActionRow(
        'wipe',
        $r('sys.symbol.trash'),
        '断开连接并清空本机缓存',
        '移除访问令牌，并删除本机已同步的正文与离线图片',
        '确认断开并清空',
        true,
        () => this.onDisconnect(true)
      )
    }
      .width('100%')
      .backgroundColor($r('app.color.surface'))
      .borderRadius(20)
      .border({ width: 0.5, color: $r('app.color.border_subtle') })
      .clip(true)
  }

  @Builder
  private DisconnectedBody() {
    Column({ space: 12 }) {
      Text('直连自托管 guizhi-server，访问令牌由系统 Asset Store 硬件加密保管（禁止云同步）。')
        .fontSize(13).lineHeight(20).fontColor($r('app.color.text_secondary')).width('100%')

      PrimaryAction({
        label: this.busy ? '正在连接…' : '扫描连接二维码',
        icon: $r('sys.symbol.qrcode'),
        active: !this.busy,
        settings: this.settings,
        onAction: this.onScan
      })

      Row({ space: 8 }) {
        TextInput({ placeholder: '或粘贴连接码（guizhi://connect?...）', text: this.pairingCodeInput })
          .layoutWeight(1).height(46).fontSize(14).borderRadius(12)
          .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
          .defaultFocus(false).enableKeyboardOnFocus(false)
          .enabled(!this.busy)
          .onChange((val: string) => { this.pairingCodeInput = val; })

        if (this.pairingCodeInput.trim().length > 0) {
          Button('连接', { type: ButtonType.Normal })
            .height(46).padding({ left: 16, right: 16 }).fontSize(14).fontWeight(FontWeight.Medium)
            .borderRadius(12).backgroundColor(this.palette.soft).fontColor(this.palette.accent)
            .enabled(!this.busy).clickEffect(pressFeedback(this.settings))
            .onClick(() => this.onConnectCode(this.pairingCodeInput))
        }
      }.width('100%')
    }
      .padding(18).width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
      .border({ width: 0.5, color: $r('app.color.border_subtle') }).clip(true)

    Column({ space: 12 }) {
      Text('手动填写服务地址与令牌').fontSize(15).fontWeight(FontWeight.Medium)
        .fontColor($r('app.color.text_primary')).width('100%')

      Column({ space: 6 }) {
        Text('HTTPS 服务地址').fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
        TextInput({ placeholder: 'https://guizhi.couleurapp.com', text: this.serverUrlInput })
          .height(46).fontSize(14).borderRadius(12).type(InputType.URL)
          .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
          .defaultFocus(false).enableKeyboardOnFocus(false)
          .enabled(!this.busy)
          .onChange((val: string) => { this.serverUrlInput = val; })
      }.width('100%')

      Column({ space: 6 }) {
        Text('设备访问令牌').fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
        TextInput({ placeholder: 'gzt_... 或服务端管理令牌', text: this.tokenInput })
          .height(46).fontSize(14).borderRadius(12).type(InputType.Password)
          .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
          .defaultFocus(false).enableKeyboardOnFocus(false)
          .enabled(!this.busy)
          .onChange((val: string) => { this.tokenInput = val; })
      }.width('100%')

      Column({ space: 6 }) {
        Text('设备名称').fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
        TextInput({ placeholder: '我的鸿蒙手机', text: this.deviceNameInput })
          .height(46).fontSize(14).borderRadius(12).maxLength(60)
          .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
          .defaultFocus(false).enableKeyboardOnFocus(false)
          .enabled(!this.busy)
          .onChange((val: string) => { this.deviceNameInput = val; })
      }.width('100%')

      PrimaryAction({
        label: this.busy ? (this.syncing ? '正在首次同步…' : '正在验证连接…') : '验证并连接',
        icon: $r('sys.symbol.link'),
        active: !this.busy && this.serverUrlInput.trim().length > 0 && this.tokenInput.trim().length >= 12,
        settings: this.settings,
        onAction: () => this.onConnectManual(this.serverUrlInput, this.tokenInput, this.deviceNameInput)
      })
    }
      .padding(18).width('100%').backgroundColor($r('app.color.surface')).borderRadius(20)
      .border({ width: 0.5, color: $r('app.color.border_subtle') }).clip(true)
  }

  build() {
    // bindSheet(height: SheetSize.FIT_CONTENT) 自带滚动容器；不可在外层再套无高度 Scroll，否则 SheetPage 会塌陷为 1px。
    Column({ space: 14 }) {
      // 顶栏：标题 + 在线状态徽章 + 原生圆形关闭按钮
      Row({ space: 10 }) {
        Text(this.connected ? '归知服务端' : '连接归知服务端')
          .fontSize(21).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary'))
        if (this.connected) {
          Row({ space: 4 }) {
            SymbolGlyph($r('sys.symbol.checkmark_circle_fill'))
              .fontSize(12).fontColor([$r('app.color.success')]).accessibilityLevel('no')
            Text('已直连').fontSize(11).fontWeight(FontWeight.Medium).fontColor($r('app.color.success'))
          }
            .padding({ left: 8, right: 9, top: 4, bottom: 4 })
            .borderRadius(999)
            .backgroundColor($r('app.color.success_soft'))
        }
        Blank()
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph($r('sys.symbol.xmark')).fontSize(16).fontColor([$r('app.color.text_secondary')])
        }
          .width(36).height(36)
          .backgroundColor($r('app.color.surface_muted'))
          .clickEffect(pressFeedback(this.settings))
          .accessibilityText('关闭')
          .onClick(this.onClose)
      }.width('100%')

      if (this.error) {
        Row({ space: 8 }) {
          SymbolGlyph($r('sys.symbol.exclamationmark_circle'))
            .fontSize(16).fontColor([$r('app.color.error')]).accessibilityLevel('no')
          Text(this.error).fontSize(13).lineHeight(19).fontColor($r('app.color.error'))
            .layoutWeight(1).copyOption(CopyOptions.LocalDevice)
        }
          .padding({ left: 14, right: 14, top: 11, bottom: 11 }).width('100%')
          .backgroundColor($r('app.color.error_soft')).borderRadius(14)
      }

      if (this.statusMessage || (this.syncing && this.syncStatus)) {
        Row({ space: 8 }) {
          if (this.busy || this.syncing) {
            LoadingProgress().width(16).height(16).color(this.palette.accent)
          } else {
            SymbolGlyph($r('sys.symbol.checkmark_circle_fill'))
              .fontSize(16).fontColor([this.palette.accent]).accessibilityLevel('no')
          }
          Text(this.syncing && this.syncStatus ? this.syncStatus : this.statusMessage)
            .fontSize(13).lineHeight(19).fontColor(this.palette.accent).layoutWeight(1)
        }
          .padding({ left: 14, right: 14, top: 11, bottom: 11 }).width('100%')
          .backgroundColor(this.palette.soft).borderRadius(14)
      }

      if (this.connected) {
        this.ConnectedBody()
      } else {
        this.DisconnectedBody()
      }
    }
      .width('100%')
      .constraintSize({ maxWidth: CONTENT_MAX_WIDTH })
      .padding({ left: 20, right: 20, top: 18, bottom: 32 + this.safeBottomVp })
  }
}
