// 阶段 0 验证原型：归知现有渲染进程 + 未改动的 preload，跑在 MyGo 窗口里。
// Go 侧只有一个绑定服务 Bridge（Invoke/Send），按原 IPC 频道名分发；
// 未实现的频道会记录下来，用来量出“渲染进程启动到底需要多少个频道”。
//
// 用法：go run . -dist <apps/desktop-go/dist> -db <fixture/knowledge.db> [-shot out.png] [-wait 6s]
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	sqlite "guizhi-mygo-shell/internal/sqldb"
)

type handler func(ctx context.Context, args []json.RawMessage) (any, error)

// Bridge 是渲染进程唯一的 Go 入口，对应 Electron 的 ipcMain.handle / ipcMain.on。
type Bridge struct {
	mu       sync.Mutex
	handlers map[string]handler
	sends    map[string]func([]json.RawMessage) // ipcRenderer.send 对应的单向频道
	seen     map[string]int                     // 渲染进程调用过的频道及次数
	missing  map[string]int                     // 其中尚未实现的
	db       *sqlite.DB
}

func (b *Bridge) Invoke(ctx context.Context, channel string, args string) (string, error) {
	var list []json.RawMessage
	if args != "" {
		if err := json.Unmarshal([]byte(args), &list); err != nil {
			return "", fmt.Errorf("参数不是 JSON 数组：%w", err)
		}
	}
	b.mu.Lock()
	b.seen[channel]++
	h := b.handlers[channel]
	if h == nil {
		b.missing[channel]++
	}
	b.mu.Unlock()
	if h == nil {
		return "", fmt.Errorf("频道未实现：%s", channel)
	}
	v, err := h(ctx, list)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(v)
	return string(out), err
}

// Send 对应 ipcRenderer.send：单向，无返回值。
func (b *Bridge) Send(channel string, args string) {
	b.mu.Lock()
	b.seen["(send) "+channel]++
	h := b.sends[channel]
	b.mu.Unlock()
	if h == nil {
		return
	}
	var list []json.RawMessage
	_ = json.Unmarshal([]byte(args), &list)
	h(list)
}

func (b *Bridge) report() {
	b.mu.Lock()
	defer b.mu.Unlock()
	keys := func(m map[string]int) []string {
		s := make([]string, 0, len(m))
		for k := range m {
			s = append(s, k)
		}
		sort.Strings(s)
		return s
	}
	fmt.Printf("\n渲染进程启动期间调用了 %d 个不同频道，其中 %d 个未实现：\n", len(b.seen), len(b.missing))
	for _, k := range keys(b.seen) {
		mark := "  "
		if b.missing[k] > 0 {
			mark = "✗ "
		}
		fmt.Printf("  %s%-48s ×%d\n", mark, k, b.seen[k])
	}
}

// rendererScheme 是渲染资源的自定义协议名；WebView2 里页面 origin 固定为 http://guizhi.localhost，
// localStorage 因此能跨启动保留（见 verify/run-localstorage-persist.ps1）。
const rendererScheme = "guizhi"

// rendererOrigin 是页面在 WebView2 里看到的 location.origin（自定义协议在 Windows 上落在 http://<协议>.localhost）。
const rendererOrigin = "http://" + rendererScheme + ".localhost"

func main() {
	if runCaptureChildIfRequested() { // 采集浏览器子进程：只托管隐藏窗口，不走正常启动流程
		return
	}
	dist := flag.String("dist", "", "apps/desktop-go/dist 目录")
	dbPath := flag.String("db", "", "knowledge.db（建议用隔离 fixture）")
	configDir := flag.String("config", "", "config 目录（放 ai-models.json）；不给则 AI 配置读写报错")
	userData := flag.String("userdata", "", "userData 目录（等价 Electron 的 app.getPath(\"userData\")）；不给则取 -db 所在 data 目录的上一级")
	appData := flag.String("appdata", "", "appData 目录（data-path.json 所在的 GuiZhi 上一级）；不给则取 userData 的上一级，避免测试时写到真实 %APPDATA%")
	shot := flag.String("shot", "", "启动后截图到该文件并退出")
	wait := flag.Duration("wait", 6*time.Second, "截图前等待时间")
	shotJS := flag.String("shotjs", "", "截图前在页面里执行的脚本文件（同步脚本，可自行 setTimeout；用于离屏验证交互后的界面）")
	shotAfter := flag.Duration("shotafter", 3*time.Second, "执行 -shotjs 之后、截图之前的等待时间")
	bench := flag.Bool("bench", false, "基准模式：窗口放到屏幕外，渲染进程出现 topbar-search 后打印 READY，之后一直运行直到被终止")
	mcpMode := flag.Bool("mcp", false, "以 stdio MCP server 方式运行（供 Cursor / Codex 等 AI IDE 拉起；stdout 仅 JSON-RPC）")
	backupCLI := flag.Bool("backupcli", false, "备份仓库命令行（与 TS 实现对拍/互通验证用，子命令见 backup_cli.go）；之后的位置参数是子命令及其参数")
	nf := declareNativeFlags()                       // 原生界面（feat/native-ui）的开关，见 native_boot.go
	vf := declareVivaFlags()                         // Viva 原生界面（feat/viva-ui）的开关，见 viva_boot.go
	rawArgs := append([]string(nil), os.Args[1:]...) // 原始参数副本：Viva 单实例锁把它转交给先到的实例
	// 摘掉 --updated / --hidden / --force-run：它们是拉起参数，不是开关，见 launch_args.go
	_ = flag.CommandLine.Parse(stripLaunchArgs(os.Args[1:]))
	if *backupCLI {
		os.Exit(runBackupCLI(flag.Args()))
	}
	// Viva 是产品默认外壳；显式 -native / -shot 走各自的旧路径（见 viva_boot.go 的 active）。
	// 先于数据目录解析与数据库初始化：开关组合冲突就在碰任何数据之前退出。
	if err := checkVivaLaunch(*vf.on, flagGiven("viva"), nf.enabled(), *shot != ""); err != nil {
		failStartup("", err, *shot == "" && !*bench)
	}
	vivaOn := vf.active(nf.enabled(), *shot != "")
	if *dbPath == "" { // 没有显式数据库：正式启动，路径按 Electron 版的规则推断（startup_paths.go）
		exe, _ := os.Executable()
		sp := resolveStartupPaths(startupPaths{Dist: *dist, UserData: *userData, AppData: *appData, Config: *configDir}, exe, packagedBuild == "true", defaultAppDataDir)
		*dbPath, *userData, *appData, *configDir = sp.DB, sp.UserData, sp.AppData, sp.Config
		if *dist == "" {
			*dist = findDistDir(exe)
		}
	}
	if *mcpMode {
		runMcpServer(context.Background(), os.Stdin, os.Stdout, *userData)
		return
	}
	// 仅桌面主进程应用 GC 目标与软内存上限（-backupcli / -mcp 已在上方早退）；用户环境变量 GOGC / GOMEMLIMIT 优先。
	configureRuntimeMemory()
	if (*dist == "" && !nf.enabled() && !vivaOn) || *dbPath == "" { // 原生界面（native、Viva）不加载渲染产物，不需要 dist
		failStartup(*userData, errors.New("找不到渲染产物：请把 dist 目录放在可执行文件旁，或用 -dist 指定"), *shot == "" && !*bench)
	}

	waitForRelaunchParent()
	automation := *shot != "" || *bench // 自动化实例：不占单实例锁、不建托盘、不抢系统快捷键
	// Viva 路径不用 mygo 的单实例锁（它按应用名全局生效，会把参数转给用户正在运行的归知）：Viva 外壳用自己的、按数据目录隔离的锁。
	if !automation && !vivaOn && !mygo.App.RequestSingleInstanceLock() {
		return // 已有实例在跑，参数已转交给它（它会把窗口带到前台）
	}

	ctx := context.Background()
	ud := *userData
	if ud == "" {
		ud = filepath.Dir(filepath.Dir(*dbPath))
	}
	var vivaInst *vivaInstance
	if vivaOn && vf.shellActive(automation) { // 在碰数据库之前抢锁：后来者不该去争数据库租约
		inst, primary, err := claimVivaInstance(ud, rawArgs)
		if err != nil {
			log.Printf("[viva-shell] 单实例锁不可用，按无锁继续：%v", err)
		}
		if !primary {
			return // 已有实例在跑，参数已转交给它（它会把窗口带到前台）
		}
		vivaInst = inst
		defer vivaInst.Close()
	}
	// 自动化实例（截图/对拍/基准）绝不能共用真实安装的 WebView2 配置（%LOCALAPPDATA%\GuiZhi\WebView2）：
	// 渲染进程的 localStorage（设置、网络代理、语言等）存在那里，测试写进去会让真实安装“首次导入旧设置”失效、
	// 还会把默认值同步进真实数据库。2026-11-13 实际发生过。没有显式指定时，把配置放进该次运行的 userData 下。
	// Automation runs must never share the real install's WebView2 profile; keep it under the run's userData.
	if automation && os.Getenv("WEBVIEW2_USER_DATA_FOLDER") == "" {
		os.Setenv("WEBVIEW2_USER_DATA_FOLDER", filepath.Join(ud, "webview2"))
	}
	// 结构初始化/迁移先于插件打开数据库：租约 → 完整性检查 → 升级前备份 → 建表迁移（db_init.go）
	lease, err := initDatabaseFile(ctx, *dbPath, dbInitOptions{BackupsDir: (Paths{UserData: ud}).BackupsDir()})
	if err != nil {
		var live *errLiveDatabaseClient
		if errors.As(err, &live) {
			fmt.Fprintln(os.Stderr, live.Error())
		}
		failStartup(ud, fmt.Errorf("数据库初始化失败：%w", err), !automation) // GUI 子系统无控制台，必须弹窗并落盘
	}
	// 读写连接放宽等待锁的上限：后台完整性复检期间提交要等当前那张表检查完（见 db_integrity_bg.go）。
	db, err := sqlite.Open(ctx, *dbPath, sqlite.OpenOptions{BusyTimeout: dbWriteBusyTimeout})
	if err != nil {
		lease.release()
		failStartup(ud, fmt.Errorf("打开数据库失败：%w", explainSQLiteOpenError(err)), !automation)
	}
	// 只读连接：专给列表、检索、计数等纯读热路径，让慢查询不占住读写连接、不拖住其他 IPC。
	// 打开失败不致命：回落到读写连接（行为与之前一致），只记日志。必须在读写连接打开之后：
	// 只读连接无法恢复遗留的回滚日志/WAL，而读写连接的首次访问会完成恢复。
	// Read-only connection for hot read paths; failure falls back to the read-write connection.
	roDB, roErr := sqlite.Open(ctx, *dbPath, sqlite.OpenOptions{ReadOnly: true})
	if roErr != nil {
		log.Printf("[db] 打开只读连接失败，读查询回落到读写连接：%v", roErr)
		roDB = nil
	}
	configureSQLiteMemory(ctx, db, roDB) // 页缓存封顶（读写 ~4 MiB / 只读 ~2 MiB），失败只记日志
	// 干净退出但距上次校验超过一周：不阻塞启动，窗口出现并等启动期查询跑完后在后台复检（db_integrity_bg.go）。
	// 自动化实例（截图/对拍/基准）不跑，保持结果确定。
	var bgIntegrity *integrityBackground
	if integrityRecheckDue.Load() && !automation {
		bgIntegrity = startBackgroundIntegrityCheck(ctx, *dbPath, integrityBgStartDelay, time.Now)
	}
	// 正常退出：先停后台复检、关库，再留「干净关闭」标记（下次启动据此跳过 quick_check），最后释放租约
	shutdownDB := sync.OnceFunc(func() {
		bgIntegrity.Stop() // 先停：它有自己的连接，且结论决定要不要写标记
		if roDB != nil {
			roDB.Close()
		}
		db.Close()
		writeCleanShutdownMarker(*dbPath)
		lease.release()
	})
	defer shutdownDB()

	b := &Bridge{handlers: map[string]handler{}, sends: map[string]func([]json.RawMessage){}, seen: map[string]int{}, missing: map[string]int{}, db: db}
	lib := &Library{db: db, ro: roDB, integrityStop: bgIntegrity.Stop, dbPath: *dbPath, configDir: *configDir, paths: Paths{UserData: ud}, appData: *appData}
	// 网页渲染：采集浏览器子进程按需启动（首次需要渲染时），空闲 90 s 后自动退出。
	rh := newRenderHost(func() *safeFetcher { return lib.webFetcher })
	lib.webRenderer = rh
	lib.platformCap = newPlatformSessions(lib, ud)
	lib.wirePlatformCapture()
	lib.themedVerify = func(ctx context.Context, versionJSON string) (string, error) {
		return lib.probeReadingPage(rh, ctx, versionJSON)
	}
	if lib.appData == "" {
		lib.appData = filepath.Dir(ud)
	}
	raw, found := lib.readRawSetting(ctx, "networkProxy")
	applyStoredNetworkProxy(raw, found) // 对应 index.ts applyStoredNetworkProxySettings
	lib.backfillMissingFts(ctx)         // 老库里缺的全文索引行（回收站条目、Wiki 页面）补齐
	if !automation {
		lib.prewarmThemedEngineIfUsed(ctx, themedPrewarmDelay) // 库里有主题页才预热渲染引擎，见 themed_prewarm.go
	}
	lib.openDialog = func(multiple bool, name string, exts []string) ([]string, error) {
		return mygo.Dialog.Open(mygo.OpenDialogOptions{Multiple: multiple, Filters: []mygo.FileFilter{{Name: name, Extensions: exts}}})
	}
	lib.pickFiles = func(multiple bool, filters []dialogFilter) ([]string, error) {
		var fs []mygo.FileFilter
		for _, f := range filters {
			fs = append(fs, mygo.FileFilter{Name: f.Name, Extensions: f.Exts})
		}
		return mygo.Dialog.Open(mygo.OpenDialogOptions{Multiple: multiple, Filters: fs})
	}
	lib.pickExecutable = func(title string) (string, error) {
		filters := []mygo.FileFilter{{Name: "All Files", Extensions: []string{"*"}}}
		if runtime.GOOS == "windows" {
			filters = append([]mygo.FileFilter{{Name: "可执行文件", Extensions: []string{"exe"}}}, filters...)
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Filters: filters})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	lib.pickDirectory = func(title string) (string, error) {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Directory: true})
		if err != nil || len(paths) == 0 {
			return "", err
		}
		return paths[0], nil
	}
	lib.saveFileDialog = func(title, defaultPath string, filters []dialogFilter) (string, error) {
		var fs []mygo.FileFilter
		for _, f := range filters {
			fs = append(fs, mygo.FileFilter{Name: f.Name, Extensions: f.Exts})
		}
		return mygo.Dialog.Save(mygo.SaveDialogOptions{Title: title, DefaultPath: defaultPath, Filters: fs})
	}
	// 系统外壳的打开能力：React / native 路径走 mygo.Shell；Viva 路径立即换成不依赖 mygo 循环的实现（viva_platform.go），早于处理器登记与后台任务启动
	lib.openExternal = func(s string) error { return mygo.Shell.OpenExternal(s) }
	lib.openPath = func(s string) error { return mygo.Shell.OpenPath(s) }
	lib.showItemInFolder = func(s string) { mygo.Shell.ShowItemInFolder(s) }
	if vivaOn {
		wireVivaPlatform(lib)
	}
	lib.relaunch = func() {
		if exe, err := os.Executable(); err == nil {
			cmd := exec.Command(exe, os.Args[1:]...)
			cmd.Env = append(os.Environ(), relaunchParentEnv+"="+strconv.Itoa(os.Getpid()))
			_ = cmd.Start()
		}
		quitApp()
	}
	lib.jobs = newBackgroundJobRuntime(lib, func(job map[string]any) { lib.pushMain(chBackgroundJobAvail, job) })
	lib.register(b)
	lib.registerList(b)
	lib.registerWrite(b)
	lib.registerKnowledgeCleanup(b)
	lib.registerKnowledgeBatch(b)
	lib.registerCatalogWrite(b)
	lib.registerInboxWrite(b)
	lib.registerAskSessions(b)
	lib.registerAIUsage(b)
	lib.registerSemantic(b)
	lib.registerWiki(b)
	lib.registerWikiCompiler(b)
	lib.registerKnowledgeDraft(b)
	lib.registerAppRuntime(b)
	lib.registerBackgroundJobs(b)
	lib.registerImport(b)
	lib.registerCrawl(b)
	lib.registerWebSnapshot(b)
	lib.registerManagedTools(b)
	lib.registerFunasr(b)
	lib.registerMedia(b)
	lib.registerArticleAsk(b)
	lib.registerThemedReading(b)
	lib.registerPlatformCapture(b)
	lib.registerExport(b)
	lib.registerMcp(b)
	lib.registerShortcutsIPC(b)
	lib.registerConfigTransfer(b)
	lib.registerLegacyMigration(b)
	lib.registerDataPath(b)
	lib.registerUpdater(b, packagedBuild == "true", quitApp) // 登记时就取函数值，退出时再按当前路径（mygo / Viva）分派
	lc := newAppLifecycle(runtime.GOOS == "windows")
	if !vivaOn {
		lc.setLoginItem = setLoginItemNative
	}
	lc.register(b)
	if err := lib.imports.Recover(ctx); err != nil { // 恢复上次遗留的导入任务
		log.Printf("[import] 恢复遗留任务失败：%v", err)
	}
	lib.registerInbox(b)
	lib.registerImportList(b)
	lib.registerSettings(b)
	renderer := &rendererBackupSettings{}
	lib.registerBackup(b, renderer)
	b.registerSimpleBoot(renderer)
	if !automation {
		lib.jobs.Start() // 对应 backgroundJobs.start()：自动化实例（截图/基准/AI 对拍）不跑后台任务
	}
	newAIProxy(lib.configuredAIHosts).register(b)
	// 启动自检在窗口控制频道登记之后执行（见 WhenReady）。
	ipcSelfCheck := func() {
		if miss := b.unimplementedChannels(); len(miss) > 0 {
			log.Printf("[ipc] 仍有 %d 个渲染进程可调用的频道没有处理器：%s", len(miss), strings.Join(miss, ", "))
		} else {
			log.Printf("[ipc] 渲染进程可调用的 %d 个频道（invoke）+ %d 个（send）均已有处理器", len(rendererInvokeChannels), len(rendererSendChannels))
		}
	}
	if nf.enabled() { // 原生界面：到此为止的初始化全部共用，之后不建 WebView、不绑定 Bridge
		err = runNative(nativeBoot{flags: nf, lib: lib, bridge: b, automation: automation, bench: *bench, shot: *shot, wait: *wait})
		shutdownLibrary(lib, shutdownDB)
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if vivaOn { // Viva 原生界面：同样共用到此为止的初始化，之后不建 WebView、不绑定 Bridge
		err = runViva(vivaBoot{flags: vf, lib: lib, bridge: b, lc: lc, instance: vivaInst, automation: automation, bench: *bench})
		shutdownLibrary(lib, shutdownDB)
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	b.registerLegacyLocalStorage(ud, log.Printf)
	mygo.Bind(b)

	preload, err := os.ReadFile(filepath.Join(*dist, "preload", "preload.js"))
	if err != nil {
		failStartup(ud, fmt.Errorf("读取 preload 失败（安装是否完整？）：%w", err), !automation)
	}
	// 渲染资源走自定义协议而不是 127.0.0.1:<随机端口>：localStorage 按 origin 隔离，端口每次不同会让设置、
	// 界面偏好、首次引导标记每次启动都丢。协议在 WebView2 里的 origin 固定为 http://guizhi.localhost。
	// Renderer assets are served via a custom scheme so the origin (and thus localStorage) stays stable across launches.
	if err := mygo.Protocol.Handle(rendererScheme, http.FileServer(http.Dir(filepath.Join(*dist, "renderer")))); err != nil {
		failStartup(ud, fmt.Errorf("注册渲染资源协议失败：%w", err), !automation)
	}
	origin := rendererScheme + "://localhost"
	// 旧 Electron 版 localStorage 的一次性导入：脚本拼在 preload 前，页面脚本运行前写入（见 legacy_localstorage.go）。
	legacyPreload := legacyLocalStoragePreload(ud, log.Printf)
	// 本地媒体协议必须先于窗口注册；失败只影响图片/视频显示，不阻止启动。
	if err := registerLocalMediaProtocols(lib.paths); err != nil {
		log.Printf("[media] 注册 local-image/local-video 协议失败：%v", err)
	}

	mygo.App.WhenReady(func() {
		manage := !automation // 真实启动：恢复上次窗口、按登录项/设置决定显示或驻留托盘
		stateFile := filepath.Join(ud, "window-state.json")
		launch := windowLaunchState{ShouldMaximize: false, Bounds: windowBounds{Width: 1280, Height: 800}}
		opts := mygo.WindowOptions{
			Title: "归知 GuiZhi（MyGo spike）", Width: 1280, Height: 800, URL: origin + "/",
			Hidden: *shot != "",
			X:      benchX(*bench), Y: benchX(*bench),
			Page: mygo.PageOptions{
				PreloadScript:  legacyPreload + string(preload),
				TrustedOrigins: []string{origin},
			},
		}
		if manage {
			launch = readWindowLaunchState(stateFile, displayWorkAreas())
			opts.Width, opts.Height = launch.Bounds.Width, launch.Bounds.Height
			if launch.HasPosition {
				opts.X, opts.Y = launch.Bounds.X, launch.Bounds.Y
			}
			opts.MinWidth, opts.MinHeight = minWindowWidth, minWindowHeight
			opts.Hidden = true // 等 ready-to-show 再按启动可见性决定
			opts.BackgroundColor = "#1a1d23"
			opts.Frameless = runtime.GOOS == "windows" // 与 Electron 版一致：Windows 用无边框窗口，标题栏由页面自绘
		}
		var win *mygo.Window
		if err := createWindowGuarded(func() { win = mygo.NewWindow(opts) }); err != nil {
			failStartup(ud, err, !automation) // WebView2 缺失等：写日志并弹窗，不再静默消失
		}
		b.registerWindow(win)
		ipcSelfCheck()
		p := win.Page()
		skipGlobal := *shot != "" || *bench // 自动化实例不抢用户正在用的系统级快捷键
		if !skipGlobal {
			lib.sc.mu.Lock()
			lib.sc.native = newMygoShortcutNative(lib, win)
			lib.sc.mu.Unlock()
		}
		lib.startShortcuts(skipGlobal)
		lib.setPush(func(channel string, payload any) {
			if err := ipcEvent.EmitPage(p, ipcPush{Channel: channel, Args: []any{payload}}); err != nil {
				log.Printf("[push] 推送 %s 失败：%v", channel, err)
			}
		})
		lc.mu.Lock()
		lc.win, lc.push = mygoHost{win}, lib.pushMain
		if manage {
			lc.tray = &mygoTray{a: lc, lib: lib, locale: func() string { return "zh-CN" }} // 首次安装默认中文，与渲染进程一致
		}
		lc.quit = mygo.App.Quit
		lc.mu.Unlock()
		wireWindowLifecycle(win, lc, lib, manage, stateFile, launch)
		p.OnDidFailLoad(func(e *mygo.LoadError) { fmt.Println("[FAIL] 页面加载失败：", e) })
		if *bench {
			// 与 Electron 版的就绪判据一致：顶栏搜索框出现在 DOM 里
			go func() {
				for {
					if v, err := p.Eval(`!!document.querySelector('[data-testid="topbar-search"]')`); err == nil && v == true {
						fmt.Println("READY")
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
			}()
		}
		if *shot == "" {
			return
		}
		go func() {
			time.Sleep(*wait)
			if *shotJS != "" {
				script, rerr := os.ReadFile(*shotJS)
				if rerr != nil {
					fmt.Println("[FAIL] 读取 -shotjs：", rerr)
				} else {
					v, eerr := p.Eval(string(script))
					fmt.Printf("[INFO] -shotjs 返回：%v（错误：%v）\n", v, eerr)
					writeShotResult(*shot, v, eerr)
					time.Sleep(*shotAfter)
				}
			}
			if v, err := p.Eval(`document.body.innerText.slice(0,200)`); err == nil {
				fmt.Printf("[INFO] 页面文本：%v\n", v)
			}
			if v, err := p.Eval(`document.getElementById('root') ? document.getElementById('root').childElementCount : -1`); err == nil {
				fmt.Printf("[INFO] #root 子元素数：%v\n", v)
			}
			if v, err := p.Eval(`(()=>{const e=document.querySelector(".titlebar-drag");return e?getComputedStyle(e).getPropertyValue("--app-region"):"无 .titlebar-drag"})()`); err == nil {
				fmt.Printf("[INFO] 拖拽区域 --app-region：%v\n", v)
			}
			png, err := win.CapturePage()
			if err == nil {
				err = os.WriteFile(*shot, png, 0o644)
			}
			if err != nil {
				fmt.Println("[FAIL] 截图：", errors.Unwrap(err), err)
			} else {
				fmt.Printf("[ OK ] 截图 %s（%d 字节）\n", *shot, len(png))
			}
			b.report()
			mygo.App.Quit()
		}()
	})
	err = mygo.App.Run()
	shutdownLibrary(lib, shutdownDB)
	if err != nil {
		log.Fatal(err)
	}
}

// shutdownLibrary 是正常退出时的收尾：先停各后台服务，最后关库（React 版与原生版共用）。
func shutdownLibrary(lib *Library, shutdownDB func()) {
	if lib.crawl != nil { // 对应 closeWebCapture：先暂停运行中的批次，再关库
		lib.crawl.close(context.Background())
	}
	lib.platformCap.close()       // 取消进行中的登录采集并回收其浏览器进程
	lib.readingViews().closeAll() // 关闭所有主题阅读视图并释放素材租约
	if lib.themedRT != nil {      // 对应 shutdownThemedReading：把活动任务标为已中断并等执行线程退出
		lib.themedRT.shutdown(context.Background())
	}
	if lib.funasrEng != nil { // 对应 will-quit：停掉由本进程拉起的转写服务
		lib.funasrEng.stop()
	}
	shutdownDB()
}

// benchX 基准模式下把窗口挪到所有显示器之外（与 Electron 版的 offscreen 模式对应）。
func benchX(on bool) int {
	if on {
		return -32000
	}
	return 0
}

// wireWindowLifecycle 把窗口事件接到 appLifecycle：可见性推送、关闭策略、全屏推送、状态落盘、启动可见性。
func wireWindowLifecycle(win *mygo.Window, lc *appLifecycle, lib *Library, manage bool, stateFile string, launch windowLaunchState) {
	var persist *windowStatePersister
	if manage {
		persist = &windowStatePersister{win: win, file: stateFile}
		persist.attach()
	}
	win.OnShow(func() { lc.emitVisibility(true) })
	win.OnHide(func() { lc.emitVisibility(false) })
	win.OnMinimize(func() { lc.emitVisibility(false) })
	win.OnRestore(func() { lc.emitVisibility(true) })
	win.OnEnterFullScreen(func() { lc.push("window:fullscreen-changed", true) })
	win.OnLeaveFullScreen(func() { lc.push("window:fullscreen-changed", false) })
	win.OnClose(func(e *mygo.CloseEvent) {
		if persist != nil {
			persist.flush() // 即使这次关闭被拦下（隐藏到托盘），也先保存
		}
		if lc.onClose() {
			e.PreventDefault()
		}
	})
	win.OnClosed(func() {
		lc.mu.Lock()
		lc.win = nil
		lc.mu.Unlock()
		lc.destroyTray()
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { lc.setQuitting() })
	mygo.App.OnSecondInstance(func([]string, string) { lc.onSecondInstance() })
	if !manage {
		return
	}
	win.OnReadyToShow(func() {
		minimizeOnLaunch, _ := lib.readBoolSetting(context.Background(), "minimizeOnLaunch")
		vis := resolveLaunchVisibility(os.Args, mygo.App.WasOpenedAtLogin(), minimizeOnLaunch, launch.ShouldMaximize)
		switch {
		case vis.MaximizeNow:
			win.Maximize()
		case vis.MaximizeOnFirstShow:
			var off func()
			off = win.OnShow(func() {
				off()
				win.Maximize()
			})
		}
		if vis.StartHidden {
			lc.createTray()
			lc.emitVisibility(false)
			return
		}
		win.Show()
		lc.emitVisibility(true)
	})
}
