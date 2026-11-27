import { webview } from '@kit.ArkWeb';
import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import {
  CLIENT_EXTRACT_SCRIPT,
  ClientPayloadRequest,
  buildClientPayloadRequest,
  detectHighRiskRoute,
  parseArkWebExtractResult
} from '../v2/ClientCaptureRouter';
import { PrimaryAction } from './Actions';

// 端侧住宅网/登录态页面抓取工作台（M2-4）：内嵌持久 Cookie ArkWeb，提取 HTML + SSR JSON 回传 /api/capture/client-payload。
@Component
export struct ClientCaptureSheet {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop targetUrl: string = '';
  @Prop initialNote: string = '';
  @Prop submitting: boolean = false;
  @Prop settings: AppPreferences = new AppPreferences();

  @State currentUrl: string = '';
  @State pageTitle: string = '';
  @State loadingProgress: number = 0;
  @State userNote: string = '';
  @State extractError: string = '';
  @State extracting: boolean = false;

  private controller: webview.WebviewController = new webview.WebviewController();

  onSubmitPayload: (payload: ClientPayloadRequest) => Promise<void> = async () => {};
  onClose: () => void = () => {};

  aboutToAppear(): void {
    this.currentUrl = this.targetUrl;
    this.userNote = this.initialNote;
  }

  private platformBanner(): string {
    const route = detectHighRiskRoute(this.currentUrl || this.targetUrl);
    return route.highRisk ? `${route.label} · 端侧登录态抓取` : '端侧网页抓取';
  }

  private async extractAndSubmit(): Promise<void> {
    if (this.extracting || this.submitting) return;
    this.extracting = true;
    this.extractError = '';
    try {
      const jsOut = await this.controller.runJavaScript(CLIENT_EXTRACT_SCRIPT);
      const extracted = parseArkWebExtractResult(jsOut);
      const payload = buildClientPayloadRequest(
        this.currentUrl || this.targetUrl,
        extracted,
        this.userNote
      );
      await this.onSubmitPayload(payload);
    } catch (err) {
      this.extractError = (err as Error).message || '页面提取失败，请等待加载完成后重试';
    } finally {
      this.extracting = false;
    }
  }

  build() {
    Column({ space: 0 }) {
      // 顶栏
      Row({ space: 10 }) {
        Column({ space: 2 }) {
          Text(this.platformBanner()).fontSize(15).fontWeight(FontWeight.Medium).fontColor($r('app.color.text_primary'))
          Text(this.pageTitle || this.currentUrl).fontSize(12).fontColor($r('app.color.text_secondary'))
            .maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
        }.alignItems(HorizontalAlign.Start).layoutWeight(1)
        Button('关闭').height(38).fontSize(14).backgroundColor(Color.Transparent)
          .fontColor($r('app.color.text_secondary')).onClick(this.onClose)
      }.width('100%').padding({ left: 16, right: 12, top: 10, bottom: 8 })

      if (this.loadingProgress > 0 && this.loadingProgress < 100) {
        Progress({ value: this.loadingProgress, total: 100, type: ProgressType.Linear })
          .color(this.palette.accent).width('100%').height(2)
      }

      if (this.extractError) {
        Text(this.extractError).fontSize(12).fontColor($r('app.color.error'))
          .padding({ left: 16, right: 16, top: 6, bottom: 6 }).width('100%')
          .backgroundColor($r('app.color.surface'))
      }

      // 持久登录态 ArkWeb（保留手机住宅网 Cookie 与本地存储）
      Web({ src: this.targetUrl, controller: this.controller })
        .javaScriptAccess(true)
        .domStorageAccess(true)
        .databaseAccess(true)
        .onlineImageAccess(true)
        .mixedMode(MixedMode.Compatible)
        .cacheMode(CacheMode.Default)
        .onProgressChange((event) => {
          this.loadingProgress = event.newProgress;
        })
        .onTitleReceive((event) => {
          if (event.title) this.pageTitle = event.title;
        })
        .onPageEnd((event) => {
          if (event.url) this.currentUrl = event.url;
          this.loadingProgress = 100;
        })
        .width('100%')
        .layoutWeight(1)

      // 底部批注 + 提取提交栏
      Column({ space: 8 }) {
        TextInput({ placeholder: '随手批注（可选，将随页面存入 T1 批注字段）', text: this.userNote })
          .height(42).fontSize(13).borderRadius(10)
          .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
          .onChange((val: string) => { this.userNote = val; })
        PrimaryAction({
          label: this.extracting || this.submitting ? '正在提取并上传…' : '页面就绪 · 提取并存入归知',
          icon: $r('sys.symbol.paperplane'),
          active: !this.extracting && !this.submitting && this.targetUrl.length > 0,
          settings: this.settings,
          onAction: () => { this.extractAndSubmit(); }
        })
      }.width('100%').padding({ left: 16, right: 16, top: 10, bottom: 16 })
        .backgroundColor($r('app.color.surface'))
    }.width('100%').height('100%').backgroundColor($r('app.color.page_background'))
  }
}
