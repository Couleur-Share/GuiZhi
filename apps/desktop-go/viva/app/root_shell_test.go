package app

import (
	"errors"
	"fmt"
	"image/color"
	"slices"
	"sync"
	"testing"
	"time"

	vapp "github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"

	"guizhi-mygo-shell/native/services/servicestest"
	"guizhi-mygo-shell/native/settings"
	"guizhi-mygo-shell/viva/island"
	"guizhi-mygo-shell/viva/locales"
	"guizhi-mygo-shell/viva/reader"
	"guizhi-mygo-shell/viva/screens/shell"
)

// fakeShell 记下外壳收到的调用：关闭请求、关闭对话框的结果。
type fakeShell struct {
	mu            sync.Mutex
	handle        bool // OnCloseRequest 的返回值
	closeRequests int
	results       []closeResult
	cancels       int
}

type closeResult struct {
	action   string
	remember bool
}

func (s *fakeShell) Attach(*Host) {}

func (s *fakeShell) OnCloseRequest() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closeRequests++
	return s.handle
}

func (s *fakeShell) CloseDialogResult(action string, remember bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.results = append(s.results, closeResult{action, remember})
}

func (s *fakeShell) CloseDialogCancel() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancels++
}

func (s *fakeShell) got() ([]closeResult, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.results), s.cancels
}

const closeDialogTitle = "关闭应用"

func (f *rootFixture) dialogOpen() bool { return f.session.HasText(closeDialogTitle) }

// clickRemember 点「记住我的选择」右边的文字：翻转，不取键盘焦点。
func (f *rootFixture) clickRemember(t *testing.T) {
	t.Helper()
	n, ok := f.session.AccessByRole(gfx.RoleCheckbox, locales.CloseDialogRememberChoice())
	if !ok {
		t.Fatal("没有找到复选框「记住我的选择」")
	}
	if err := f.session.Click(n.Bounds.X+n.Bounds.Width+16, n.Bounds.Y+n.Bounds.Height/2); err != nil {
		t.Fatal(err)
	}
	f.frames(t, 3)
}

// 外壳要求弹出关闭对话框（window:showCloseDialog）：下一帧出现；选「最小化到托盘」把结果交给外壳，不写设置（没勾记住）。
func TestRootCloseDialogRoutesMinimize(t *testing.T) {
	sh := &fakeShell{}
	f := openRoot(t, func(o *Options) { o.Shell = sh })
	if f.dialogOpen() {
		t.Fatal("前提不成立：一开始不应显示关闭对话框")
	}
	f.root.showCloseDialog() // 任意 goroutine 都可以
	f.frames(t, 4)
	if !f.dialogOpen() {
		t.Fatal("外壳要求之后应显示关闭对话框")
	}
	if err := f.session.ClickLabel(locales.CloseDialogMinimizeToTray()); err != nil {
		t.Fatal(err)
	}
	f.frames(t, 3)
	results, cancels := sh.got()
	if len(results) != 1 || results[0] != (closeResult{"minimize", false}) || cancels != 0 {
		t.Errorf("外壳收到 %+v（取消 %d 次），期望一次 minimize、不记住", results, cancels)
	}
	if f.dialogOpen() {
		t.Error("选择之后对话框应当关上")
	}
	if got := f.fake.Values().UI.CloseAction; got != settings.CloseAsk || f.fake.Updates() != 0 {
		t.Errorf("没勾记住时不应写设置：CloseAction=%q，写入 %d 次", got, f.fake.Updates())
	}
}

// 勾上「记住我的选择」再选「退出应用」：先把关闭行为写进设置（渲染层 setCloseAction），再交外壳（remember=true）。
func TestRootCloseDialogRememberWritesSettings(t *testing.T) {
	sh := &fakeShell{}
	f := openRoot(t, func(o *Options) { o.Shell = sh })
	f.root.showCloseDialog()
	f.frames(t, 4)
	f.clickRemember(t)
	if err := f.session.ClickLabel(locales.CloseDialogExitApp()); err != nil {
		t.Fatal(err)
	}
	f.frames(t, 3)
	results, _ := sh.got()
	if len(results) != 1 || results[0] != (closeResult{"exit", true}) {
		t.Errorf("外壳收到 %+v，期望一次 exit 且记住", results)
	}
	if got := f.fake.Values().UI.CloseAction; got != settings.CloseExit {
		t.Errorf("设置里的关闭行为 = %q，期望 exit", got)
	}
	if f.fake.Updates() != 1 {
		t.Errorf("写设置 %d 次，期望 1", f.fake.Updates())
	}
}

// 记住选择时写设置失败（AGENTS.md：失败要可理解）：弹错误提示并记日志；这次操作仍交给外壳（外壳在内存里记住了本次选择）。
func TestRootCloseDialogRememberWriteFailureStillProceeds(t *testing.T) {
	sh := &fakeShell{}
	log := &servicestest.Logger{}
	f := openRoot(t, func(o *Options) { o.Shell, o.Services.Log = sh, log })
	f.root.showCloseDialog()
	f.frames(t, 4)
	f.clickRemember(t)
	f.fake.FailWith(errors.New("磁盘已满"))
	if err := f.session.ClickLabel(locales.CloseDialogMinimizeToTray()); err != nil {
		t.Fatal(err)
	}
	f.frames(t, 3)
	results, _ := sh.got()
	if len(results) != 1 || results[0] != (closeResult{"minimize", true}) {
		t.Errorf("写入失败时仍应把结果交给外壳：%+v", results)
	}
	if f.root.Notifier().Len() != 1 {
		t.Errorf("写入失败应弹出 1 条错误提示，实际 %d 条", f.root.Notifier().Len())
	}
	entries := log.Entries()
	if len(entries) != 1 || entries[0].Action != locales.NativeSettingsSaveAction() || entries[0].Message != "磁盘已满" {
		t.Errorf("日志不对：%+v", entries)
	}
}

// 只关对话框（Esc、遮罩、关闭钮）：通知外壳复位等待标记，否则下次点关闭不会再弹。
func TestRootCloseDialogCancelResetsShell(t *testing.T) {
	sh := &fakeShell{}
	f := openRoot(t, func(o *Options) { o.Shell = sh })
	f.root.showCloseDialog()
	f.frames(t, 4)
	if err := f.session.Keys("Escape"); err != nil {
		t.Fatal(err)
	}
	f.frames(t, 3)
	results, cancels := sh.got()
	if len(results) != 0 || cancels != 1 {
		t.Errorf("外壳收到结果 %+v、取消 %d 次，期望只有 1 次取消", results, cancels)
	}
	if f.dialogOpen() {
		t.Error("Esc 之后对话框应当关上")
	}
	// 之后外壳可以再次要求弹出，且复选框是复位的。
	f.root.showCloseDialog()
	f.frames(t, 4)
	if !f.dialogOpen() {
		t.Fatal("再次要求之后应当再次显示")
	}
	if n, ok := f.session.AccessByRole(gfx.RoleCheckbox, locales.CloseDialogRememberChoice()); !ok || n.Checked {
		t.Errorf("再次打开时复选框应复位：%+v 找到=%v", n, ok)
	}
}

// 没有外壳（截图、对照）时，对话框的结果无处可交，也不能崩。
func TestRootCloseDialogWithoutShell(t *testing.T) {
	f := openRoot(t, nil)
	f.root.showCloseDialog()
	f.frames(t, 4)
	if err := f.session.ClickLabel(locales.CloseDialogMinimizeToTray()); err != nil {
		t.Fatal(err)
	}
	f.frames(t, 3)
	if f.dialogOpen() {
		t.Error("没有外壳时选择之后对话框也应当关上")
	}
}

// runOnUI：任意 goroutine 排队，窗口线程下一帧开头按次序执行，并请求重绘。
func TestRootRunOnUIRunsInOrderOnNextFrame(t *testing.T) {
	f := openRoot(t, nil)
	var order []int
	before := f.redraws.Load()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		f.root.runOnUI(func() { order = append(order, 1) })
		f.root.runOnUI(func() { order = append(order, 2) })
	}()
	wg.Wait()
	if len(order) != 0 {
		t.Fatal("排队的任务不应在调用线程上立刻执行")
	}
	if f.redraws.Load() < before+2 {
		t.Errorf("排队应请求重绘：%d → %d", before, f.redraws.Load())
	}
	f.frames(t, 1)
	if !slices.Equal(order, []int{1, 2}) {
		t.Errorf("执行顺序 %v，期望 [1 2]", order)
	}
	f.frames(t, 2)
	if len(order) != 2 {
		t.Errorf("任务只应执行一次：%v", order)
	}
}

// 界面命令：settings:open 打开设置页；还没迁移的命令留痕（不假装执行了），页面不变。
func TestRootDispatchCommands(t *testing.T) {
	log := &servicestest.Logger{}
	f := openRoot(t, func(o *Options) { o.Page, o.Module, o.Services.Log = shell.PageSettings, shell.ModuleImports, log })

	// 托盘「新建」：渲染层先回到主页再请求采集——页面切换是真的；这个夹具没有采集服务、没有装配对话框，要留痕而不是假装做了（装配了采集的情形见 root_capture_test.go）。
	f.root.dispatch(CommandNewItem)
	f.frames(t, 2)
	if f.root.Window().Page != shell.PageHome {
		t.Error("item:new 应当先回到主页")
	}
	entries := log.Entries()
	if len(entries) != 1 || entries[0].Action != locales.NativeShellCommandAction() || entries[0].Message != locales.NativeShellCommandNotMigrated("item:new") {
		t.Errorf("日志不对：%+v", entries)
	}

	// 快捷键只发事件、不切页面：停在设置页时 newItem 快捷键不会把人带回主页（渲染层 shortcut:newItem 只是一个事件）。
	f.root.dispatch(CommandOpenSettings)
	f.frames(t, 2)
	if f.root.Window().Page != shell.PageSettings {
		t.Fatal("settings:open 应当打开设置页")
	}
	f.root.dispatch(CommandShortcutNewItem)
	f.frames(t, 2)
	if f.root.Window().Page != shell.PageSettings {
		t.Error("newItem 快捷键不应切换页面")
	}
	entries = log.Entries()
	if len(entries) != 2 || entries[1].Message != locales.NativeShellCommandNotMigrated("shortcut:newItem") {
		t.Errorf("快捷键命令也要留痕：%+v", entries)
	}
}

// fakeHostWindow 与 fakeHostApp 记下 Host 对窗口与应用做的事（带次序，用来核对「先销毁岛、再隐藏」）。
type hostTrace struct{ calls []string }

func (h *hostTrace) add(s string) { h.calls = append(h.calls, s) }

type fakeHostWindow struct {
	trace             *hostTrace
	hidden, minimized bool
}

func (w *fakeHostWindow) Show()           { w.trace.add("show"); w.hidden = false }
func (w *fakeHostWindow) Hide()           { w.trace.add("hide"); w.hidden = true }
func (w *fakeHostWindow) Close()          { w.trace.add("close") }
func (w *fakeHostWindow) Hidden() bool    { return w.hidden }
func (w *fakeHostWindow) Minimized() bool { return w.minimized }

type fakeHostApp struct{ trace *hostTrace }

func (a *fakeHostApp) Quit() { a.trace.add("quit") }
func (a *fakeHostApp) AddStatusItem(vapp.StatusItemConfig) (*vapp.StatusItem, error) {
	a.trace.add("status")
	return nil, nil
}

type traceCloser struct{ trace *hostTrace }

func (c *traceCloser) Close() { c.trace.add("island-closed") }

// 收到托盘：先销毁网页岛（WebView 子进程只在窗口可见时存在），再隐藏窗口。
func TestHostHideClosesIslandsBeforeHiding(t *testing.T) {
	f := openRoot(t, nil)
	trace := &hostTrace{}
	win := &fakeHostWindow{trace: trace}
	host := &Host{app: &fakeHostApp{trace}, win: win, root: f.root}
	f.root.islands.Track(&traceCloser{trace})
	f.root.islands.Track(&traceCloser{trace})

	host.Hide()
	if want := []string{"island-closed", "island-closed", "hide"}; !slices.Equal(trace.calls, want) {
		t.Errorf("调用次序 %v，期望 %v", trace.calls, want)
	}
	if host.Visible() {
		t.Error("隐藏之后 Visible 应为假")
	}
	win.minimized = true
	if !host.Minimized() {
		t.Error("Minimized 应反映窗口状态")
	}
	host.Show()
	if !host.Visible() {
		t.Error("Show 之后 Visible 应为真")
	}
	host.Close()
	host.Quit()
	if tail := trace.calls[len(trace.calls)-3:]; !slices.Equal(tail, []string{"show", "close", "quit"}) {
		t.Errorf("Show/Close/Quit 没有如实转给窗口与应用：%v", tail)
	}
}

// 关根（窗口关闭）时也销毁仍开着的岛，不留 WebView 子进程。
func TestRootCloseClosesIslands(t *testing.T) {
	f := openRoot(t, nil)
	trace := &hostTrace{}
	f.root.islands.Track(&traceCloser{trace})
	f.root.Close()
	if len(trace.calls) != 1 {
		t.Errorf("Close 应销毁登记的岛：%v", trace.calls)
	}
}

// OnCloseRequest：外壳接管了就不关，没接管照常关闭；没有外壳时不设处理函数（关窗口就是关闭）。
func TestCloseGate(t *testing.T) {
	if closeGate(nil) != nil {
		t.Fatal("没有外壳时不应设置关闭处理函数")
	}
	for _, handled := range []bool{true, false} {
		sh := &fakeShell{handle: handled}
		allowed := 0
		closeGate(sh)(func() { allowed++ })
		if sh.closeRequests != 1 {
			t.Errorf("handled=%v：外壳应收到 1 次关闭请求，实际 %d", handled, sh.closeRequests)
		}
		if (allowed == 1) == handled {
			t.Errorf("handled=%v：放行 %d 次——接管了就不该放行，没接管就该放行", handled, allowed)
		}
	}
}

// ── 最小化延时释放与收托盘释放（P1.2 / P2.1）──

// idleOpener 与 idlePage 是假的岛打开器：只数打开与关闭，不拉起 WebView2。
type idlePage struct {
	cfg    island.Config
	closes int
}

func (p *idlePage) Post(string)                    {}
func (p *idlePage) Place(reader.Surface, gfx.Rect) {}
func (p *idlePage) Focus()                         {}
func (p *idlePage) Close()                         { p.closes++ }

type idleOpener struct{ pages []*idlePage }

func (o *idleOpener) Open(cfg island.Config, _ func()) (reader.Page, error) {
	p := &idlePage{cfg: cfg}
	o.pages = append(o.pages, p)
	return p, nil
}

func (o *idleOpener) last() *idlePage { return o.pages[len(o.pages)-1] }

type idleSurface struct{}

func (idleSurface) NativeView(gfx.NativeViewID, gfx.Rect) {}
func (idleSurface) RequestFrameIn(time.Duration)          {}
func (idleSurface) PixelScale() float32                   { return 1 }

var (
	idleTheme  = reader.Theme{Hue: 210, Saturation: 35, BasePx: 16, Motion: reader.MotionStandard}
	idleBounds = gfx.Rect{Width: 600, Height: 400}
)

// idleRig 是带知识库、整窗壁纸与假阅读岛宿主的根；OnHiddenTrim 的调用记在 trims 里。
// 注意：根每帧的收尾会替知识库关掉「这一帧没画」的阅读岛，所以阅读岛打开之后测试不再出帧，只用 DrainShell 排空界面线程的任务。
type idleRig struct {
	f      *rootFixture
	bg     *servicestest.BackgroundImagesFake
	host   *reader.Host
	opener *idleOpener
	trims  chan struct{}
	// restores 记录 OnForegroundRestore 的调用。
	restores chan struct{}
}

func openIdleRig(t *testing.T, delay time.Duration) *idleRig {
	t.Helper()
	ir := &idleRig{bg: &servicestest.BackgroundImagesFake{}, opener: &idleOpener{}, trims: make(chan struct{}, 8), restores: make(chan struct{}, 8)}
	ir.bg.Put("wall.png", wallpaperPNG(t, color.NRGBA{B: 255, A: 255}))
	ir.f = openRoot(t, func(o *Options) {
		o.Services.Library = &servicestest.Library{}
		o.Services.BackgroundImages = ir.bg
		o.MinimizeIdleDelay = delay
		o.OnHiddenTrim = func() { ir.trims <- struct{}{} }
		o.OnForegroundRestore = func() { ir.restores <- struct{}{} }
	})
	ir.host = reader.New(reader.Options{Opener: ir.opener})
	ir.f.root.library.SetReader(ir.host)
	ir.f.setBackground(t, "wall.png", true)
	ir.waitWallpaper(t)
	return ir
}

// waitWallpaper 出帧直到整窗壁纸读完、有位图可画。
func (ir *idleRig) waitWallpaper(t *testing.T) {
	t.Helper()
	waitUntil(t, "壁纸位图加载", func() bool {
		ir.f.frames(t, 1)
		return ir.f.root.wallpaper.Retained() > 0
	})
}

// openReader 画一帧阅读区并让页面握手；编辑视图握手之后宿主才知道页面里是编辑器。
func (ir *idleRig) openReader(t *testing.T, view reader.View) *idlePage {
	t.Helper()
	ir.host.Frame(idleSurface{}, idleBounds, reader.Request{
		ItemID: "item-1", Tab: reader.TabBody, View: view, Theme: idleTheme, Lang: reader.LangZh,
	})
	p := ir.opener.last()
	p.cfg.OnMessage(fmt.Sprintf(`{"t":"ready","v":%d}`, reader.ProtocolVersion))
	return p
}

// openViewer 要求显示图片查看器并画一帧（开岛）。
func (ir *idleRig) openViewer() *idlePage {
	v := ir.host.Viewer()
	v.Show([]reader.Image{{Src: "local-image://a.png"}}, 0, idleTheme, reader.LangZh)
	v.Frame(idleSurface{}, idleBounds)
	return ir.opener.last()
}

var readOnlyView = reader.View{Kind: reader.ViewOriginal, Content: "# 标题", SourceKind: "body"}

// awaitTrim 排空界面线程任务，直到 OnHiddenTrim 被调用一次。
func (ir *idleRig) awaitTrim(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ir.f.root.DrainShell()
		select {
		case <-ir.trims:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("等待 OnHiddenTrim 超时")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// expectNoTrim 在 d 时长内持续排空任务，期间 OnHiddenTrim 不应被调用。
func (ir *idleRig) expectNoTrim(t *testing.T, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		ir.f.root.DrainShell()
		select {
		case <-ir.trims:
			t.Fatal("不应调用 OnHiddenTrim")
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 最小化超过延时：只读阅读岛与查看岛销毁、壁纸缓存释放、OnHiddenTrim 触发一次；恢复窗口后阅读岛与壁纸按需重新出现。
func TestRootOnMinimizeSuspendsReadOnlyReaderAndReleasesWallpaper(t *testing.T) {
	ir := openIdleRig(t, 15*time.Millisecond)
	reading := ir.openReader(t, readOnlyView)
	viewer := ir.openViewer()
	if !ir.host.Open() || !ir.host.Viewer().Open() {
		t.Fatal("前置：阅读岛与查看岛应已打开")
	}

	ir.f.root.OnMinimize(true)
	ir.awaitTrim(t)
	if ir.host.Open() || reading.closes != 1 {
		t.Errorf("只读阅读岛应销毁：open=%v closes=%d", ir.host.Open(), reading.closes)
	}
	if ir.host.Viewer().Open() || ir.host.Viewer().Active() || viewer.closes != 1 {
		t.Errorf("查看岛应销毁：open=%v active=%v closes=%d", ir.host.Viewer().Open(), ir.host.Viewer().Active(), viewer.closes)
	}
	if n := ir.f.root.wallpaper.Retained(); n != 0 {
		t.Errorf("壁纸缓存应释放：%d", n)
	}
	ir.expectNoTrim(t, 80*time.Millisecond) // 只触发一次

	// 恢复：请求重绘；下一帧壁纸重新读取，阅读区重新出现时阅读岛按需重开。
	before := ir.f.redraws.Load()
	ir.f.root.OnMinimize(false)
	if ir.f.redraws.Load() <= before {
		t.Error("恢复窗口应请求重绘")
	}
	ir.waitWallpaper(t)
	if ir.bg.Reads() != 2 {
		t.Errorf("恢复后壁纸应重新读取一次：reads=%d", ir.bg.Reads())
	}
	opens := len(ir.opener.pages)
	ir.openReader(t, readOnlyView)
	if len(ir.opener.pages) != opens+1 || !ir.host.Open() {
		t.Errorf("恢复后阅读区重新出现应重开岛：pages %d → %d", opens, len(ir.opener.pages))
	}
}

// 在超时之前恢复窗口：定时器取消，不关岛、不释放壁纸、不触发 OnHiddenTrim。
func TestRootOnMinimizeRestoreBeforeTimeoutCancelsSuspend(t *testing.T) {
	ir := openIdleRig(t, 80*time.Millisecond)
	reading := ir.openReader(t, readOnlyView)

	ir.f.root.OnMinimize(true)
	ir.f.root.OnMinimize(false)
	ir.expectNoTrim(t, 300*time.Millisecond)
	if !ir.host.Open() || reading.closes != 0 {
		t.Errorf("取消后不应关岛：open=%v closes=%d", ir.host.Open(), reading.closes)
	}
	if ir.f.root.wallpaper.Retained() == 0 {
		t.Error("取消后不应释放壁纸")
	}

	// 连续最小化两次：只有最后一次的定时器有效（第一次的作废）。
	ir.f.root.OnMinimize(true)
	ir.f.root.OnMinimize(true)
	ir.awaitTrim(t)
	ir.expectNoTrim(t, 150*time.Millisecond)
}

// 编辑态：超时之后编辑岛保持打开、不被销毁；壁纸照常释放、OnHiddenTrim 照常触发。
func TestRootOnMinimizeNeverClosesTheEditor(t *testing.T) {
	ir := openIdleRig(t, 15*time.Millisecond)
	editor := ir.openReader(t, reader.View{Kind: reader.ViewEditor, Content: "# 草稿", SourceKind: "body"})

	ir.f.root.OnMinimize(true)
	ir.awaitTrim(t)
	if !ir.host.Open() || !ir.host.Ready() || editor.closes != 0 {
		t.Errorf("编辑岛必须原样保留：open=%v ready=%v closes=%d", ir.host.Open(), ir.host.Ready(), editor.closes)
	}
	if n := ir.f.root.wallpaper.Retained(); n != 0 {
		t.Errorf("编辑态下壁纸缓存仍应释放：%d", n)
	}
}

// Root.Close 取消最小化等待：到期后不再碰阅读岛、不触发 OnHiddenTrim；关根之后再最小化也不会启动定时器。
func TestRootCloseCancelsMinimizeTimer(t *testing.T) {
	ir := openIdleRig(t, 80*time.Millisecond)
	reading := ir.openReader(t, readOnlyView)

	ir.f.root.OnMinimize(true)
	ir.f.root.minMu.Lock()
	armed := ir.f.root.minTimer != nil
	ir.f.root.minMu.Unlock()
	if !armed {
		t.Fatal("前置：最小化后应已启动定时器")
	}
	ir.f.root.Close()
	ir.expectNoTrim(t, 300*time.Millisecond)
	if !ir.host.Open() || reading.closes != 0 {
		t.Errorf("关根后到期的定时器不应碰阅读岛：open=%v closes=%d", ir.host.Open(), reading.closes)
	}
	ir.f.root.OnMinimize(true)
	ir.f.root.minMu.Lock()
	armed = ir.f.root.minTimer != nil
	ir.f.root.minMu.Unlock()
	if armed {
		t.Error("关根之后不应再启动定时器")
	}
}

// MinimizeIdleDelay：0 取默认 30 秒；负数关闭释放（不启动定时器，OnMinimize 只记状态）。
func TestRootMinimizeIdleDelayDefaultsAndDisable(t *testing.T) {
	f := openRoot(t, nil)
	if got := f.root.minimizeDelay(); got != 30*time.Second {
		t.Errorf("默认延时应为 30 秒：%v", got)
	}
	f.root.OnMinimize(true)
	f.root.minMu.Lock()
	armed := f.root.minTimer != nil
	f.root.minMu.Unlock()
	if !armed {
		t.Error("默认延时下最小化应启动定时器")
	}
	f.root.OnMinimize(false)
	f.root.minMu.Lock()
	armed = f.root.minTimer != nil
	f.root.minMu.Unlock()
	if armed {
		t.Error("恢复后定时器应已取消")
	}

	ir := openIdleRig(t, -1)
	reading := ir.openReader(t, readOnlyView)
	ir.f.root.OnMinimize(true)
	ir.expectNoTrim(t, 100*time.Millisecond)
	if !ir.host.Open() || reading.closes != 0 || ir.f.root.wallpaper.Retained() == 0 {
		t.Error("延时为负数时不应释放任何东西")
	}
}

// Host.Hide：先关岛、释放壁纸（隐藏之前已经释放）、再隐藏窗口，最后异步通知 OnHiddenTrim。
func TestHostHideReleasesWallpaperAndNotifiesTrim(t *testing.T) {
	ir := openIdleRig(t, -1)
	trace := &hostTrace{}
	win := &retainProbeWindow{fakeHostWindow: fakeHostWindow{trace: trace}, root: ir.f.root}
	host := &Host{app: &fakeHostApp{trace}, win: win, root: ir.f.root}
	ir.f.root.islands.Track(&traceCloser{trace})

	host.Hide()
	if want := []string{"island-closed", "hide"}; !slices.Equal(trace.calls, want) {
		t.Errorf("调用次序 %v，期望 %v", trace.calls, want)
	}
	if win.retainedAtHide != 0 {
		t.Errorf("隐藏窗口之前壁纸应已释放：%d", win.retainedAtHide)
	}
	ir.awaitTrim(t)
	if n := ir.f.root.wallpaper.Retained(); n != 0 {
		t.Errorf("收托盘后壁纸缓存应为空：%d", n)
	}
}

// retainProbeWindow 记下 Hide 被调用那一刻壁纸缓存还占多少字节。
type retainProbeWindow struct {
	fakeHostWindow
	root           *Root
	retainedAtHide int
}

func (w *retainProbeWindow) Hide() {
	w.retainedAtHide = w.root.wallpaper.Retained()
	w.fakeHostWindow.Hide()
}

// 没有 OnHiddenTrim 回调时 Hide 与最小化释放都不出错。
func TestHostHideWithoutTrimCallback(t *testing.T) {
	f := openRoot(t, nil)
	trace := &hostTrace{}
	host := &Host{app: &fakeHostApp{trace}, win: &fakeHostWindow{trace: trace}, root: f.root}
	host.Hide()
	f.root.notifyHiddenTrim()
	if want := []string{"hide"}; !slices.Equal(trace.calls, want) {
		t.Errorf("调用次序 %v，期望 %v", trace.calls, want)
	}
}

// awaitRestore 排空界面线程任务，直到 OnForegroundRestore 被调用一次。
func (ir *idleRig) awaitRestore(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		ir.f.root.DrainShell()
		select {
		case <-ir.restores:
			return
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("等待 OnForegroundRestore 超时")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// expectNoRestore 在 d 时长内持续排空任务，期间 OnForegroundRestore 不应被调用。
func (ir *idleRig) expectNoRestore(t *testing.T, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		ir.f.root.DrainShell()
		select {
		case <-ir.restores:
			t.Fatal("不应调用 OnForegroundRestore")
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// settleTrim 等后台裁剪 goroutine 收尾（OnHiddenTrim 返回后它还会核对一次前后台状态），避免测试里的恢复动作与之交叠。
func settleTrim() { time.Sleep(50 * time.Millisecond) }

// Host.Hide → Host.Show：收托盘触发 OnHiddenTrim，再显示触发恰好一次 OnForegroundRestore；之后再激活不重复触发。
func TestHostShowAfterHideRestoresForegroundOnce(t *testing.T) {
	ir := openIdleRig(t, -1)
	trace := &hostTrace{}
	host := &Host{app: &fakeHostApp{trace}, win: &fakeHostWindow{trace: trace}, root: ir.f.root}

	host.Hide()
	ir.awaitTrim(t)
	settleTrim()
	ir.expectNoRestore(t, 50*time.Millisecond) // 隐藏期间不恢复

	host.Show()
	ir.awaitRestore(t)
	ir.expectNoRestore(t, 80*time.Millisecond) // 只触发一次

	ir.f.root.OnActivate()
	ir.f.root.OnActivate()
	host.Show()
	ir.expectNoRestore(t, 80*time.Millisecond)
}

// 最小化超时挂起 → OnMinimize(false) 恢复：触发一次 OnForegroundRestore；随后的 OnActivate 不重复。
func TestRootOnMinimizeRestoreTriggersForegroundRestore(t *testing.T) {
	ir := openIdleRig(t, 15*time.Millisecond)
	ir.f.root.OnMinimize(true)
	ir.awaitTrim(t)
	settleTrim()
	ir.expectNoRestore(t, 50*time.Millisecond) // 仍最小化：不恢复

	ir.f.root.OnMinimize(false)
	ir.awaitRestore(t)
	ir.f.root.OnActivate()
	ir.expectNoRestore(t, 80*time.Millisecond)
}

// 最小化超时挂起 → 直接 OnActivate（例如从任务栏点开）：同样触发一次，之后的 OnMinimize(false) 不重复。
func TestRootOnActivateAfterMinimizeIdleTriggersForegroundRestore(t *testing.T) {
	ir := openIdleRig(t, 15*time.Millisecond)
	ir.f.root.OnMinimize(true)
	ir.awaitTrim(t)
	settleTrim()

	ir.f.root.OnActivate()
	ir.awaitRestore(t)
	ir.f.root.OnMinimize(false)
	ir.expectNoRestore(t, 80*time.Millisecond)
}

// 没进入过后台裁剪时：Show、OnActivate、短暂最小化后恢复都不误触发 OnForegroundRestore。
func TestRootForegroundRestoreNotTriggeredWithoutBackgroundTrim(t *testing.T) {
	ir := openIdleRig(t, 80*time.Millisecond)
	trace := &hostTrace{}
	host := &Host{app: &fakeHostApp{trace}, win: &fakeHostWindow{trace: trace}, root: ir.f.root}

	host.Show()
	ir.f.root.OnActivate()
	ir.f.root.OnMinimize(true)
	ir.f.root.OnMinimize(false) // 超时前恢复：从未进入后台
	ir.f.root.OnActivate()
	ir.expectNoRestore(t, 200*time.Millisecond)
}

// 没有 OnForegroundRestore 回调：进入后台再回前台不出错，并复位后台标记。
func TestRootForegroundRestoreWithoutCallback(t *testing.T) {
	f := openRoot(t, nil)
	f.root.notifyHiddenTrim()
	if !f.root.bgTrimmed.Load() {
		t.Fatal("进入后台裁剪应标记 bgTrimmed")
	}
	f.root.OnActivate()
	if f.root.bgTrimmed.Load() {
		t.Error("回到前台应复位 bgTrimmed")
	}
}

// 裁剪还没跑完窗口就回到了前台：恢复回调先于「进入后台」执行会让进程停在后台模式，所以裁剪收尾时补发一次恢复。
func TestRootForegroundRestoreReissuedWhenTrimFinishesAfterRestore(t *testing.T) {
	gate, entered := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var seq []string
	record := func(s string) { mu.Lock(); seq = append(seq, s); mu.Unlock() }
	f := openRoot(t, func(o *Options) {
		o.OnHiddenTrim = func() { close(entered); <-gate; record("background") }
		o.OnForegroundRestore = func() { record("foreground") }
	})
	f.root.notifyHiddenTrim()
	<-entered
	f.root.OnActivate() // 裁剪仍在进行
	waitUntil(t, "第一次恢复", func() bool { mu.Lock(); defer mu.Unlock(); return len(seq) == 1 })
	close(gate)
	waitUntil(t, "裁剪收尾后补发恢复", func() bool { mu.Lock(); defer mu.Unlock(); return len(seq) == 3 })
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"foreground", "background", "foreground"}; !slices.Equal(seq, want) {
		t.Errorf("调用次序 %v，期望 %v（最后一次必须是恢复）", seq, want)
	}
}

// OnForegroundRestore panic：被接住并写日志（动作名是英文诊断标识），不拖垮进程；之后仍可再次进入后台并恢复。
func TestRootForegroundRestorePanicIsRecovered(t *testing.T) {
	log := &servicestest.Logger{}
	calls := make(chan struct{}, 4)
	f := openRoot(t, func(o *Options) {
		o.Services.Log = log
		o.OnForegroundRestore = func() { calls <- struct{}{}; panic("boom") }
	})
	for i := 0; i < 2; i++ {
		f.root.notifyHiddenTrim()
		f.root.OnActivate()
		select {
		case <-calls:
		case <-time.After(10 * time.Second):
			t.Fatalf("第 %d 次：OnForegroundRestore 未被调用", i+1)
		}
		want := i + 1
		waitUntil(t, "panic 日志", func() bool { return len(log.Entries()) == want })
	}
	for _, e := range log.Entries() {
		if e.Scope != "native" || e.Action != "memory-qos" || e.Message != "panic: boom" {
			t.Errorf("日志不对：%+v", e)
		}
	}
}
