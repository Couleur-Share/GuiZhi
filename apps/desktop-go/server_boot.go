package main

// 服务端 Library 装配（归知 2.0 / M1-A）：与桌面 main.go 的初始化顺序一致，但不创建窗口、托盘、
// 快捷键、更新器与本机对话框，也不登记依赖它们的频道（见 server_channels.go 的白名单）。
// 无 build tag：Windows 单测可以直接在临时目录里拉起完整的 Library 与 Bridge；入口见 server_main.go。
// Headless Library assembly mirroring main.go without any desktop shell.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// serverRuntime 是装配好的服务端内核；Shutdown 幂等，退出前调用。
type serverRuntime struct {
	Lib      *Library
	Bridge   *Bridge
	Paths    Paths
	Shutdown func()
}

// bootServerLibrary 在 dataDir（与桌面 userData 同构：data/knowledge.db、data/assets、config）上拉起内核。
// box 为主密钥加解密器，用于备份仓库密钥保护；nil 表示未配置主密钥。
func bootServerLibrary(ctx context.Context, dataDir string, box *secretBox) (*serverRuntime, error) {
	if dataDir == "" {
		return nil, errors.New("未指定数据目录")
	}
	paths := Paths{UserData: dataDir}
	for _, d := range []string{paths.DataDir(), paths.ConfigDir(), paths.ImagesDir(), paths.VideosDir(), paths.AttachmentsDir(), paths.LogsDir()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("无法创建数据目录 %s：%w", d, err)
		}
	}
	dbPath := paths.DatabasePath()
	lease, err := initDatabaseFile(ctx, dbPath, dbInitOptions{BackupsDir: paths.BackupsDir()})
	if err != nil {
		return nil, fmt.Errorf("数据库初始化失败：%w", err)
	}
	db, err := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{BusyTimeout: dbWriteBusyTimeout})
	if err != nil {
		lease.release()
		return nil, fmt.Errorf("打开数据库失败：%w", err)
	}
	roDB, roErr := sqlite.Open(ctx, dbPath, sqlite.OpenOptions{ReadOnly: true})
	if roErr != nil {
		log.Printf("[db] 打开只读连接失败，读查询回落到读写连接：%v", roErr)
		roDB = nil
	}
	configureSQLiteMemory(ctx, db, roDB)
	var bgIntegrity *integrityBackground
	if integrityRecheckDue.Load() {
		bgIntegrity = startBackgroundIntegrityCheck(ctx, dbPath, integrityBgStartDelay, time.Now)
	}
	shutdownDB := sync.OnceFunc(func() {
		bgIntegrity.Stop()
		if roDB != nil {
			roDB.Close()
		}
		db.Close()
		writeCleanShutdownMarker(dbPath)
		lease.release()
	})

	b := &Bridge{handlers: map[string]handler{}, sends: map[string]func([]json.RawMessage){}, seen: map[string]int{}, missing: map[string]int{}, db: db}
	lib := &Library{db: db, ro: roDB, integrityStop: bgIntegrity.Stop, dbPath: dbPath, configDir: paths.ConfigDir(), paths: paths, appData: dataDir}
	lib.protector = newServerKeyProtector(box)
	lib.secretBox = box
	// 无头服务端没有 WebView2：不创建 platformCap（否则会把服务端二进制当浏览器子进程拉起，重复 serve 撞端口退出）。
	// 平台采集改走客户端载荷（/api/capture/client-payload）。
	lib.headlessServer = true
	lib.cloudSlot = make(chan struct{}, 1)
	if err := lib.initAIPolicy(ctx); err != nil {
		shutdownDB()
		return nil, fmt.Errorf("初始化 AI 隐私规则失败：%w", err)
	}
	if err := lib.initTranscriptIndex(ctx); err != nil {
		shutdownDB()
		return nil, fmt.Errorf("初始化转写检索失败：%w", err)
	}
	if err := lib.initPDFIndex(ctx); err != nil {
		shutdownDB()
		return nil, fmt.Errorf("初始化 PDF 索引失败：%w", err)
	}
	if err := lib.initPostImages(ctx); err != nil {
		shutdownDB()
		return nil, fmt.Errorf("初始化多图笔记失败：%w", err)
	}
	if err := lib.initTriage(ctx); err != nil {
		shutdownDB()
		return nil, fmt.Errorf("初始化整理建议失败：%w", err)
	}
	if err := lib.initReviewQueue(ctx); err != nil {
		shutdownDB()
		return nil, fmt.Errorf("初始化回顾队列失败：%w", err)
	}
	raw, _ := lib.readRawSetting(ctx, "networkProxy")
	proxy, err := lib.openServerProxy(raw)
	if err != nil {
		shutdownDB()
		return nil, err
	}
	activeNetProxy.Apply(proxy)
	lib.backfillMissingFts(ctx)
	lib.cleanupLegacyShareBoilerplateNotes(ctx)        // 存量分享口令批注一次性清洗（见 db_backfill.go）
	lib.initServerLocalASR()                           // 独立转写 Sidecar（GUIZHI_LOCAL_ASR_URL）：登记内置转写模型；失败只打日志
	lib.extractOverride = lib.extractWithClientPayload // 先于 registerImport：队列创建时读取
	lib.jobs = newBackgroundJobRuntime(lib, nil)
	registerServerHandlers(lib, b)
	lib.aiWorker = newServerAIWorker(lib, b)
	if err := lib.aiWorker.sync(ctx); err != nil {
		lib.aiWorker.client.Close()
		shutdownDB()
		return nil, fmt.Errorf("初始化后台 AI 任务失败：%w", err)
	}
	if err := lib.imports.Recover(ctx); err != nil {
		log.Printf("[import] 恢复遗留任务失败：%v", err)
	}
	lib.jobs.Start()

	var once sync.Once
	return &serverRuntime{Lib: lib, Bridge: b, Paths: paths, Shutdown: func() {
		once.Do(func() {
			lib.jobs.Stop()
			lib.aiWorker.client.Close()
			shutdownLibrary(lib, shutdownDB)
		})
	}}, nil
}

// registerServerHandlers 登记服务端会用到的处理器；桌面专属的（窗口、托盘、快捷键、更新器、本机对话框相关）不登记。
func registerServerHandlers(lib *Library, b *Bridge) {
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
	lib.registerMedia(b)
	lib.registerServerFunasrStatus(b)     // 服务端只读 funasr:status；安装 / 更新 / 卸载频道不登记
	lib.registerServerToolsAndPlatform(b) // 服务端只读 ytdlp/ffmpeg/platformCapture 状态；安装、登录类频道不登记
	lib.registerArticleAsk(b)
	lib.registerThemedReading(b)
	lib.registerExport(b)
	lib.registerInbox(b)
	lib.registerImportList(b)
	lib.registerSettings(b)
	lib.registerMcpTokens(b)
	renderer := &rendererBackupSettings{}
	lib.registerBackup(b, renderer)
	b.registerSimpleBoot(renderer)
	proxy := newAIProxy(lib.configuredAIHosts)
	proxy.client.CheckRedirect = rejectAIRedirect
	proxy.client.Transport = aiGuardTransport{lib, proxy.client.Transport}
	proxy.register(b)
}
