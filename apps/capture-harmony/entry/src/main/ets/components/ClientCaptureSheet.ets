import { webview } from '@kit.ArkWeb';
import { AppPreferences } from '../services/AppPreferences';
import { ThemePalette } from '../services/ThemePalette';
import {
  ClientPayloadRequest,
  RawArkWebExtract,
  buildClientPayloadRequest,
  detectHighRiskRoute,
  isShareRedirectHost
} from '../v2/ClientCaptureRouter';
import {
  ArkWebExtractStep,
  CLIENT_CAPTURE_NET_HOOK,
  CLIENT_DESKTOP_USER_AGENT,
  buildExtractKickoffScript,
  buildExtractPollScript,
  parseArkWebExtractStep
} from '../v2/ClientCaptureScripts';
import { PrimaryAction } from './Actions';

const POLL_INTERVAL_MS: number = 250;
const POLL_MAX_TRIES: number = 24; // 24 × 250ms ≈ 6s，略长于页内详情请求的 5.5s 超时
const AUTO_SUBMIT_DELAY_MS: number = 600;

// 端侧住宅网/登录态页面抓取工作台（M2-4）：内嵌持久 Cookie ArkWeb，提取平台详情回传 /api/capture/client-payload。
// 抖音 / 小红书一律用桌面 UA 并被动捕获页面自己的详情响应；遇到验证码 / 登录只提示，由用户在页面内手动完成。
@Component
export struct ClientCaptureSheet {
  @Consume('capturePalette') palette: ThemePalette;
  @Prop @Watch('onTargetChanged') targetUrl: string = '';
  @Prop @Watch('onNotePropChanged') initialNote: string = '';
  @Prop autoSubmit: boolean = false;
  @Prop submitting: boolean = false;
  @Prop settings: AppPreferences = new AppPreferences();
  @Prop safeBottomVp: number = 0;

  @State currentUrl: string = '';
  @State pageTitle: string = '';
  @State loadingProgress: number = 0;
  @State userNote: string = '';
  @State extractError: string = '';
  @State statusHint: string = '';
  @State extracting: boolean = false;
  @State attached: boolean = false;
  @State noteFocused: boolean = false;

  private controller: webview.WebviewController = new webview.WebviewController();
  private docStartScripts: Array<ScriptItem> = [{ script: CLIENT_CAPTURE_NET_HOOK, scriptRules: ['*'] }];
  private autoTried: boolean = false;
  private pollTimer: number = -1;
  private autoTimer: number = -1;
  private disposed: boolean = false;

  onSubmitPayload: (payload: ClientPayloadRequest) => Promise<void> = async () => {};
  onClose: () => void = () => {};

  aboutToAppear(): void {
    this.currentUrl = this.targetUrl;
    this.userNote = this.initialNote;
  }

  aboutToDisappear(): void {
    this.disposed = true;
    this.clearTimers();
  }

  onTargetChanged(): void {
    this.loadTarget();
  }

  onNotePropChanged(): void {
    this.userNote = this.initialNote;
  }

  private clearTimers(): void {
    if (this.pollTimer !== -1) {
      clearTimeout(this.pollTimer);
      this.pollTimer = -1;
    }
    if (this.autoTimer !== -1) {
      clearTimeout(this.autoTimer);
      this.autoTimer = -1;
    }
  }

  // 首跳短链就要带上正确 UA：先设 UA 再 loadUrl（抖音 / 小红书用桌面 UA，其余恢复系统默认）。
  private loadTarget(): void {
    if (!this.attached || !this.targetUrl) return;
    this.clearTimers();
    this.autoTried = false;
    this.extractError = '';
    this.statusHint = '';
    this.currentUrl = this.targetUrl;
    try {
      if (detectHighRiskRoute(this.targetUrl).desktopUa) {
        this.controller.setCustomUserAgent(CLIENT_DESKTOP_USER_AGENT);
      } else {
        this.controller.setCustomUserAgent(webview.WebviewController.getDefaultUserAgent());
      }
      this.controller.loadUrl(this.targetUrl);
    } catch (err) {
      this.extractError = (err as Error).message || '页面加载失败，请关闭后重试';
    }
  }

  private platformBanner(): string {
    const route = detectHighRiskRoute(this.currentUrl || this.targetUrl);
    return route.highRisk ? `${route.label} · 端侧登录态抓取` : '端侧网页抓取';
  }

  private sleep(ms: number): Promise<void> {
    return new Promise<void>((resolve: () => void) => {
      this.pollTimer = setTimeout(() => {
        this.pollTimer = -1;
        resolve();
      }, ms);
    });
  }

  // 两阶段提取：kickoff 同步返回（可能 pending），随后轮询页内详情请求结果，不依赖 runJavaScript 等待 Promise。
  private async collectStep(): Promise<ArkWebExtractStep> {
    const fallback = this.currentUrl || this.targetUrl;
    let step = parseArkWebExtractStep(await this.controller.runJavaScript(buildExtractKickoffScript(fallback)));
    const probeId = step.probeId;
    let tries = 0;
    while (step.status === 'pending' && tries < POLL_MAX_TRIES && !this.disposed) {
      await this.sleep(POLL_INTERVAL_MS);
      if (this.disposed) break;
      step = parseArkWebExtractStep(await this.controller.runJavaScript(buildExtractPollScript(probeId, fallback)));
      tries++;
    }
    if (step.status === 'pending') {
      step.status = 'error';
      step.reason = '等待平台返回详情超时，请在页面内完成验证或稍后重试';
    }
    return step;
  }

  // silent=true 为页面加载完成后的自动提取：未就绪只温和提示，不报红字错误。
  private async runExtract(silent: boolean): Promise<void> {
    if (this.extracting || this.submitting || this.disposed) return;
    this.extracting = true;
    if (!silent) {
      this.extractError = '';
      this.statusHint = '';
    }
    try {
      const step = await this.collectStep();
      if (this.disposed) return;
      if (step.status === 'ready') {
        const extracted: RawArkWebExtract = {
          url: step.url,
          title: step.title,
          html: step.html,
          ssrJson: step.ssrJson
        };
        const payload = buildClientPayloadRequest(this.targetUrl, extracted, this.userNote);
        const submitResult: Promise<void> = this.onSubmitPayload(payload);
        await submitResult;
        this.statusHint = '';
        return;
      }
      const reason = step.reason || '页面暂未就绪，请稍候再试';
      if (silent) {
        this.statusHint = reason;
      } else {
        this.extractError = reason;
      }
    } catch (err) {
      const message = (err as Error).message || '页面提取失败，请等待加载完成后重试';
      if (silent) {
        this.statusHint = message;
      } else {
        this.extractError = message;
      }
    } finally {
      this.extracting = false;
    }
  }

  // 页面离开短链跳板后，自动静默提取一次；用户正在写批注时不打扰。
  private scheduleAutoSubmit(): void {
    if (!this.autoSubmit || this.autoTried || this.noteFocused || this.disposed) return;
    if (!/^https?:\/\//i.test(this.currentUrl) || isShareRedirectHost(this.currentUrl)) return;
    this.autoTried = true;
    if (this.autoTimer !== -1) clearTimeout(this.autoTimer);
    this.autoTimer = setTimeout(() => {
      this.autoTimer = -1;
      if (this.noteFocused || this.disposed) {
        this.autoTried = false;
        return;
      }
      this.runExtract(true).catch(() => {});
    }, AUTO_SUBMIT_DELAY_MS);
  }

  private resolvedDarkMode(): WebDarkMode {
    if (this.settings.theme === 'dark') return WebDarkMode.On;
    if (this.settings.theme === 'light') return WebDarkMode.Off;
    return WebDarkMode.Auto;
  }

  private resolvedKeyboardAppearance(): WebKeyboardAppearanceMode {
    if (this.settings.theme === 'dark') return WebKeyboardAppearanceMode.DARK_IMMERSIVE;
    if (this.settings.theme === 'light') return WebKeyboardAppearanceMode.LIGHT_IMMERSIVE;
    return WebKeyboardAppearanceMode.IMMERSIVE;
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
      } else if (this.statusHint) {
        Text(this.statusHint).fontSize(12).fontColor($r('app.color.text_secondary'))
          .padding({ left: 16, right: 16, top: 6, bottom: 6 }).width('100%')
          .backgroundColor($r('app.color.surface'))
      }

      // 持久登录态 ArkWeb（保留手机住宅网 Cookie 与本地存储）；目标页在控制器就绪后按平台 UA 加载
      Web({ src: '', controller: this.controller })
        .javaScriptAccess(true)
        .domStorageAccess(true)
        .databaseAccess(true)
        .onlineImageAccess(true)
        .mixedMode(MixedMode.Compatible)
        .cacheMode(CacheMode.Default)
        .darkMode(this.resolvedDarkMode())
        .keyboardAppearance(this.resolvedKeyboardAppearance())
        .backgroundColor($r('app.color.page_background'))
        .runJavaScriptOnDocumentStart(this.docStartScripts)
        .onControllerAttached(() => {
          this.attached = true;
          this.loadTarget();
        })
        .onProgressChange((event) => {
          this.loadingProgress = event.newProgress;
        })
        .onTitleReceive((event) => {
          if (event.title) this.pageTitle = event.title;
        })
        .onPageEnd((event) => {
          if (event.url) this.currentUrl = event.url;
          this.loadingProgress = 100;
          this.scheduleAutoSubmit();
        })
        .width('100%')
        .layoutWeight(1)

      // 底部批注 + 提取提交栏
      Column({ space: 8 }) {
        TextInput({ placeholder: '随手写句批注（可选，随页面一起保存）', text: this.userNote })
          .height(42).fontSize(13).borderRadius(10)
          .backgroundColor($r('app.color.surface_muted')).fontColor($r('app.color.text_primary'))
          .defaultFocus(false).enableKeyboardOnFocus(false)
          .onChange((val: string) => { this.userNote = val; })
          .onEditChange((editing: boolean) => { this.noteFocused = editing; })
        PrimaryAction({
          label: this.extracting || this.submitting ? '正在提取并上传…' : '页面就绪 · 提取并存入归知',
          icon: $r('sys.symbol.paperplane'),
          active: !this.extracting && !this.submitting && this.targetUrl.length > 0,
          settings: this.settings,
          onAction: () => { this.runExtract(false); }
        })
      }.width('100%').padding({ left: 16, right: 16, top: 10, bottom: 16 + this.safeBottomVp })
        .backgroundColor($r('app.color.surface'))
    }.width('100%').height('100%')
  }
}
