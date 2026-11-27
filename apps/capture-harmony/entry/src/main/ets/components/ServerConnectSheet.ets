import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import { CONTENT_MAX_WIDTH } from '../services/Layout';
import { PrimaryAction, SecondaryAction } from './Actions';
import { relativeTime } from '../core/RelativeTime';

// 归知 2.0 服务端连接面板（M2-1）：支持扫码、粘贴连接链接或手动输入 HTTPS 服务地址 + 设备 Bearer Token。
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
  @Prop statusMessage: string = '';
  @Prop error: string = '';
  @Prop settings: AppPreferences = new AppPreferences();

  @State serverUrlInput: string = 'https://guizhi.couleurapp.com';
  @State tokenInput: string = '';
  @State deviceNameInput: string = '我的鸿蒙手机';
  @State pairingCodeInput: string = '';
  @State showManualForm: boolean = true;

  onScan: () => void = () => {};
  onConnectCode: (code: string) => void = () => {};
  onConnectManual: (origin: string, token: string, deviceName: string) => void = () => {};
  onSyncNow: () => void = () => {};
  onCheckConnection: () => void = () => {};
  onDisconnect: (clearCache: boolean) => void = () => {};
  onClose: () => void = () => {};

  build() {
    Scroll() {
      Column({ space: 16 }) {
        Row() {
          Text(this.connected ? '归知服务端连接' : '连接归知 2.0 服务端')
            .fontSize(22).fontWeight(FontWeight.Bold).fontColor($r('app.color.text_primary')).layoutWeight(1)
          Button('关闭').height(40).fontSize(14).backgroundColor(Color.Transparent)
            .fontColor($r('app.color.text_secondary')).onClick(this.onClose)
        }.width('100%')

        if (this.error) {
          Text(this.error).fontSize(13).lineHeight(20).fontColor($r('app.color.error'))
            .padding(14).width('100%').backgroundColor($r('app.color.surface')).borderRadius(14)
            .copyOption(CopyOptions.LocalDevice)
        }
        if (this.statusMessage) {
          Text(this.statusMessage).fontSize(13).lineHeight(20).fontColor(this.palette.accent)
            .padding(14).width('100%').backgroundColor(this.palette.soft).borderRadius(14)
        }

        if (this.connected) {
          Column({ space: 12 }) {
            Row({ space: 10 }) {
              SymbolGlyph($r('sys.symbol.checkmark_circle_fill')).fontSize(24).fontColor([this.palette.accent])
              Column({ space: 2 }) {
                Text('已直连归知服务端').fontSize(16).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
                Text(this.origin).fontSize(13).fontColor($r('app.color.text_secondary')).copyOption(CopyOptions.LocalDevice)
              }.alignItems(HorizontalAlign.Start).layoutWeight(1)
            }.width('100%')
            Divider().color($r('app.color.border_subtle'))
            Text(`本机缓存：${this.itemCount} 条知识 · ${this.wikiCount} 页 Wiki`).fontSize(13).fontColor($r('app.color.text_secondary')).width('100%')
            if (this.lastSyncedAt > 0) {
              Text(`上次同步：${relativeTime(this.lastSyncedAt, Date.now())}`).fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
            }
            if (this.serverVersion) {
              Text(`服务端版本：${this.serverVersion}${this.deviceId ? ` · 设备 ${this.deviceId.slice(0, 8)}` : ''}`)
                .fontSize(12).fontColor($r('app.color.text_tertiary')).width('100%')
            }
            PrimaryAction({
              label: this.syncing ? '正在同步…' : '立即增量同步',
              icon: $r('sys.symbol.arrow_clockwise'),
              active: !this.busy && !this.syncing,
              settings: this.settings,
              onAction: this.onSyncNow
            })
            SecondaryAction({
              label: '检查连通性',
              active: !this.busy && !this.syncing,
              settings: this.settings,
              onAction: this.onCheckConnection
            })
          }.padding(18).width('100%').backgroundColor($r('app.color.surface')).borderRadius(18)

          Column({ space: 10 }) {
            SecondaryAction({
              label: '断开连接并清空本机缓存',
              active: !this.busy && !this.syncing,
              settings: this.settings,
              onAction: () => this.onDisconnect(true)
            })
            SecondaryAction({
              label: '仅清除凭证（保留离线阅读缓存）',
              active: !this.busy && !this.syncing,
              settings: this.settings,
              onAction: () => this.onDisconnect(false)
            })
          }.width('100%')
        } else {
          Column({ space: 12 }) {
            Text('直连自托管 guizhi-server，访问令牌由系统 Asset Store 加密保管（禁止云同步）。')
              .fontSize(13).lineHeight(20).fontColor($r('app.color.text_secondary')).width('100%')
            PrimaryAction({
              label: '扫描连接二维码',
              icon: $r('sys.symbol.qrcode'),
              active: !this.busy,
              settings: this.settings,
              onAction: this.onScan
            })
            TextInput({ placeholder: '或粘贴连接码（guizhi://connect?...）', text: this.pairingCodeInput })
              .height(46).fontSize(14).borderRadius(12)
              .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
              .enabled(!this.busy)
              .onChange((val: string) => { this.pairingCodeInput = val; })
            if (this.pairingCodeInput.trim().length > 0) {
              SecondaryAction({
                label: '解析并连接',
                active: !this.busy,
                settings: this.settings,
                onAction: () => this.onConnectCode(this.pairingCodeInput)
              })
            }
          }.padding(18).width('100%').backgroundColor($r('app.color.surface')).borderRadius(18)

          Column({ space: 12 }) {
            Text('手动填写服务端与访问令牌').fontSize(15).fontWeight(FontWeight.Medium)
              .fontColor($r('app.color.text_primary')).width('100%')
            TextInput({ placeholder: 'https://guizhi.couleurapp.com', text: this.serverUrlInput })
              .height(46).fontSize(14).borderRadius(12).type(InputType.URL)
              .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
              .enabled(!this.busy)
              .onChange((val: string) => { this.serverUrlInput = val; })
            TextInput({ placeholder: '设备 Bearer Token（gzt_... 或管理令牌）', text: this.tokenInput })
              .height(46).fontSize(14).borderRadius(12).type(InputType.Password)
              .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
              .enabled(!this.busy)
              .onChange((val: string) => { this.tokenInput = val; })
            TextInput({ placeholder: '设备名称', text: this.deviceNameInput })
              .height(46).fontSize(14).borderRadius(12).maxLength(60)
              .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
              .enabled(!this.busy)
              .onChange((val: string) => { this.deviceNameInput = val; })
            PrimaryAction({
              label: this.busy ? '正在验证连接…' : '验证并连接',
              icon: $r('sys.symbol.link'),
              active: !this.busy && this.serverUrlInput.trim().length > 0 && this.tokenInput.trim().length >= 12,
              settings: this.settings,
              onAction: () => this.onConnectManual(this.serverUrlInput, this.tokenInput, this.deviceNameInput)
            })
          }.padding(18).width('100%').backgroundColor($r('app.color.surface')).borderRadius(18)
        }
      }.width('100%').constraintSize({ maxWidth: CONTENT_MAX_WIDTH }).padding({ left: 20, right: 20, top: 16, bottom: 32 })
    }.width('100%').height('100%').align(Alignment.Top).scrollBar(BarState.Off)
  }
}
