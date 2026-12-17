package main

// 对应 packages/db/src/{collection,tag,knowledge}.ts 的只读查询，及 knowledge.ipc.ts 里的
// collection:list / tag:list / knowledge:counts 三个频道。输出形状与 TS 一致（字段名、null、数字类型），
// 由 library_test.go 对着 TS 生成的 golden.json 校验。

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	sqlite "guizhi-mygo-shell/internal/sqldb"
)

// writeMu 串行化写操作：MyGo 事务不能穿插读取，写入采用先读后写，需保证读到写之间无他人插入。
type Library struct {
	db *sqlite.DB
	// ro 是同一个库文件上的只读连接，专给纯读的热路径（列表、检索、计数）使用，
	// 让慢查询不再占住 db 这条连接而拖住其他 IPC；为 nil 时 rdb() 回落到 db（MCP 与单测）。
	// 注意：写入后的读取仍然安全——SQLite 每条语句读取已提交数据，ro 看得到 db 上已提交的写入。
	// ro is a read-only connection to the same file for hot read paths; nil falls back to db.
	ro *sqlite.DB
	// integrityStop 停止后台完整性复检（db_integrity_bg.go）；换库前必须先停，它持有数据库文件的句柄。nil 表示没在跑。
	integrityStop func()
	writeMu       sync.Mutex
	configDir     string // 对应 userData/config，放 ai-models.json
	// aiConfigMu 串行化 ai-models.json 的「读 → 合并 → 写」全过程（persistSharedAIConfig、writeBuiltinTranscription、服务端启动同步）。
	aiConfigMu sync.Mutex
	// localASRURL 是服务端独立转写 Sidecar 的基址（GUIZHI_LOCAL_ASR_URL 归一化后，如 http://guizhi-asr:8620/v1）；桌面端恒为空。
	localASRURL string
	cloudSlot   chan struct{} // 新增计费任务串行执行，避免多个调度器重复放大。
	sem         semanticState
	paths       Paths
	images      imageState
	openDialog  openDialogFn // 选择图片的对话框；测试里替换
	relaunch    func()       // 重启应用；测试里替换
	jobs        *BackgroundJobRuntime
	aiWorker    *serverAIWorker
	imports     *importQueue
	crawl       *crawlService // 文档批次调度（crawl_service.go）
	toolsHTTP   *http.Client  // 托管工具下载/版本查询用的 HTTP 客户端；空则按网络代理设置新建（测试注入）
	// 导入管线的可替换环节：url 类抽取（采集一族接入点）、抽取产物的清理、热门评论采集、文件选择、测试用整体替换
	extractURL        func(ctx context.Context, task map[string]any, onStage func(string)) (*extractedContent, error)
	disposeExtracted  func(*extractedContent)
	webRenderer       webRenderer  // 渲染进程（渲染切片接入前为空）
	webFetcher        *safeFetcher // 网页采集的出站抓取；空则用 defaultSafeFetcher（测试注入）
	captureComments   func(ctx context.Context, task map[string]any, itemID string) error
	pickFiles         func(multiple bool, filters []dialogFilter) ([]string, error)
	funasrOnce        sync.Once
	aiChatHTTP        *http.Client // 测试注入；为空时用按网络代理选路的默认客户端
	searchHTTP        *http.Client // 联网搜索的出站客户端（测试注入；空则用不跟随重定向的代理客户端）
	readingSearch     readingSearchState
	articleAsk        articleAskDeps
	aiChatHTTPOnce    sync.Once
	aiChatHTTPDefault *http.Client
	funasrEng         *funasrEngine                      // 本地转写引擎（FunASR）托管状态，首次使用时创建
	pickExecutable    func(title string) (string, error) // 选择 yt-dlp / ffmpeg 可执行文件；取消返回空串
	extractOverride   importExtractFn
	forumPost         forumPostDeps // 论坛抓取 / 总结的可注入依赖；零值即生产行为（测试用）
	videoTestDeps     *videoDeps    // 测试注入：非 nil 时视频采集用它替换设置读取与真实依赖
	pickDirectory     func(title string) (string, error)
	saveFileDialog    func(title, defaultPath string, filters []dialogFilter) (string, error)
	// 系统外壳的打开能力（外部链接、打开文件/目录、资源管理器定位）：main 默认接 mygo.Shell，Viva 路径换成不依赖 mygo 事件循环的实现
	// （viva_platform.go）。测试不注入时走 library_shell.go 里的安全兜底。
	openExternal     func(url string) error
	openPath         func(path string) error
	showItemInFolder func(path string)
	// 主题阅读一族迁移前的接入点：取消这些条目的主题阅读任务；返回仍被主题阅读快照租用的资产文件名
	cancelThemedReading     func(ids []string)
	leasedSnapshotAssets    func() []string
	pushMu                  sync.RWMutex
	push                    func(channel string, payload any) // 向主窗口推送事件；窗口创建后由 main 设置
	sc                      shortcutState                     // 快捷键配置（shortcuts.go）
	cfg                     configState                       // 配置迁移的 read→apply 状态（config_transfer.go）
	appData                 string                            // %APPDATA%（getPath(\"appData\")）；空则读环境变量
	hasActiveThemedReading  func() bool
	retireIdleThemedReading func() // 主题阅读一族迁移前的接入点：恢复前让空闲的主题阅读 worker 退场
	dbPath                  string // 在线数据库文件路径（备份 VACUUM INTO 的来源）
	backup                  backupState
	secretBox               *secretBox          // 服务端主密钥加解密器：非 nil 时 ai-models.json 的 apiKey 落盘加密（aiconfig.go）；桌面端为 nil，行为不变
	protector               keyProtector        // 备份仓库密钥保护的注入点：服务端用 GUIZHI_MASTER_KEY（server_secret.go）；nil 走平台默认（Windows DPAPI）
	themedAbort             func(taskID string) // 主题阅读运行时：中止正在执行的任务（取消频道调用）
	// 以下三个仅供测试注入替身（对应 TS 里对 chatCompletion / searchReadingWeb / generateImage 的模块换桩）；生产为 nil
	chatFn           aiChatFunc
	searchFn         func(ctx context.Context, query, scenario string) ([]readingSearchResult, error)
	imageFn          func(ctx context.Context, prompt, aspect string, cfg aiClientConfig, o imageGenOptions) (generatedImage, error)
	themedRT         *themedRuntime    // 主题阅读运行时（任务队列与执行）
	platformCap      *platformSessions // 登录态平台采集（WebView2 持久会话）；无头服务端恒为 nil
	headlessServer   bool              // guizhi-server 无头装配：没有内置浏览器，平台采集必须由客户端（鸿蒙「应用内抓取」）提供载荷
	readingViewsOnce sync.Once
	readingViewHost  *readingViewHost                                              // 主题阅读视图（沙箱 iframe 宿主状态）
	themedVerify     func(ctx context.Context, versionJSON string) (string, error) // 运行检查：隔离环境运行生成页并返回故障说明；空表示不做运行检查
}

func asInt(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case float64:
		return int64(n)
	}
	return 0
}

// rdb 返回纯读查询应使用的连接：有只读连接用只读连接，否则用主连接。
// 只有不写库、也不依赖 writeMu 的查询才能走它；写事务与"先读后写"仍用 l.db。
func (l *Library) rdb() *sqlite.DB {
	if l.ro != nil {
		return l.ro
	}
	return l.db
}

// closeDatabases 关闭主连接与只读连接。换库、退出前必须一起关：
// Windows 上任何一个句柄还开着，都会让换库的文件改名失败。返回第一个错误，但两个都会尝试关闭。
func (l *Library) closeDatabases() error {
	if l.integrityStop != nil {
		l.integrityStop() // 后台复检有自己的连接，先停并等它关掉
	}
	var first error
	if l.ro != nil {
		if err := l.ro.Close(); err != nil {
			first = err
		}
	}
	if err := l.db.Close(); err != nil && first == nil {
		first = err
	}
	return first
}

func (l *Library) collectionList(ctx context.Context) (any, error) {
	rows, err := l.rdb().Query(ctx, `SELECT c.id, c.name, c.icon, c.sort_order, c.created_at, c.updated_at, (
		 SELECT COUNT(*) FROM knowledge_items i
		 WHERE i.collection_id = c.id AND i.deleted_at IS NULL
	   ) AS item_count
	   FROM collections c ORDER BY c.sort_order, c.created_at`)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows.Values))
	for _, r := range rows.Values {
		out = append(out, map[string]any{
			"id": r[0], "name": r[1], "icon": r[2], "sortOrder": r[3],
			"itemCount": r[6], "createdAt": r[4], "updatedAt": r[5],
		})
	}
	return out, nil
}

func (l *Library) tagList(ctx context.Context) (any, error) {
	rows, err := l.rdb().Query(ctx, `SELECT t.id, t.name, t.color_key, t.created_at, t.updated_at, (
		 SELECT COUNT(*) FROM knowledge_item_tags kit
		 JOIN knowledge_items i ON i.id = kit.item_id
		 WHERE kit.tag_id = t.id AND i.deleted_at IS NULL
	   ) AS item_count
	   FROM tags t ORDER BY t.name`)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(rows.Values))
	for _, r := range rows.Values {
		out = append(out, map[string]any{
			"id": r[0], "name": r[1], "colorKey": r[2], "itemCount": r[5],
			"createdAt": r[3], "updatedAt": r[4],
		})
	}
	return out, nil
}

// FacetCountsQuery 对应 KnowledgeFacetCountsQuery。
type FacetCountsQuery struct {
	Scope           string `json:"scope"`
	CollectionID    string `json:"collectionId"`
	TagID           string `json:"tagId"`
	Platform        string `json:"platform"`
	Search          string `json:"search"`
	SearchMode      string `json:"searchMode"`
	IncludeArchived bool   `json:"includeArchived"`
}

type facetSQL struct {
	join, where string
	params      []any
}

// buildFacetCountSql 对应 knowledge.ts 的同名函数；omit 为不施加的分面（"collection"|"tag"|"platform"|""）。
func buildFacetCountSql(q FacetCountsQuery, omit string) facetSQL {
	var cond []string
	var params []any
	switch q.Scope {
	case "uncategorized":
		cond = append(cond, "i.deleted_at IS NULL", "i.collection_id IS NULL", "i.status != 'archived'")
	case "favorites":
		cond = append(cond, "i.deleted_at IS NULL", "i.is_favorite = 1")
	case "archived":
		cond = append(cond, "i.deleted_at IS NULL", "i.status = 'archived'")
	case "trash":
		cond = append(cond, "i.deleted_at IS NOT NULL")
	default: // "all" 与未知值
		cond = append(cond, "i.deleted_at IS NULL")
		if !q.IncludeArchived {
			cond = append(cond, "i.status != 'archived'")
		}
	}
	if omit != "collection" && q.CollectionID != "" {
		cond = append(cond, "i.collection_id = ?")
		params = append(params, q.CollectionID)
	}
	if omit != "tag" && q.TagID != "" {
		cond = append(cond, "EXISTS (SELECT 1 FROM knowledge_item_tags kit WHERE kit.item_id = i.id AND kit.tag_id = ?)")
		params = append(params, q.TagID)
	}
	if omit != "platform" && q.Platform != "" {
		cond = append(cond, "EXISTS (SELECT 1 FROM source_records sr WHERE sr.item_id = i.id AND sr.platform = ?)")
		params = append(params, q.Platform)
	}

	term := strings.TrimFunc(q.Search, jsSpace)
	var match string
	var hasMatch bool
	if term != "" {
		mode := FtsMatchMode(q.SearchMode)
		if mode != FtsRecall {
			mode = FtsPhrase
		}
		match, hasMatch = BuildFtsMatchQuery(term, mode)
		if !hasMatch {
			cond = append(cond, "0")
		}
	}
	join := ""
	if hasMatch {
		join = `JOIN (
        SELECT item_id, ` + knowledgeFtsBM25 + ` AS fts_rank FROM knowledge_fts
        WHERE knowledge_fts MATCH ?
      ) f ON f.item_id = i.id`
		params = append([]any{match}, params...)
	}
	return facetSQL{join: join, where: "WHERE " + strings.Join(cond, " AND "), params: params}
}

func (l *Library) knowledgeCounts(ctx context.Context, q FacetCountsQuery) (any, error) {
	scope, err := l.rdb().Query(ctx, `SELECT
		 SUM(CASE WHEN deleted_at IS NULL AND collection_id IS NULL AND status != 'archived' THEN 1 ELSE 0 END),
		 SUM(CASE WHEN deleted_at IS NULL AND status != 'archived' THEN 1 ELSE 0 END),
		 SUM(CASE WHEN deleted_at IS NULL AND is_favorite = 1 THEN 1 ELSE 0 END),
		 SUM(CASE WHEN deleted_at IS NULL AND status = 'archived' THEN 1 ELSE 0 END),
		 SUM(CASE WHEN deleted_at IS NOT NULL THEN 1 ELSE 0 END)
	   FROM knowledge_items`)
	if err != nil {
		return nil, err
	}
	group := func(sql string, p facetSQL) (map[string]int64, error) {
		rows, err := l.rdb().Query(ctx, sql, p.params...)
		if err != nil {
			return nil, err
		}
		m := map[string]int64{}
		for _, r := range rows.Values {
			if k, ok := r[0].(string); ok {
				m[k] = asInt(r[1])
			}
		}
		return m, nil
	}
	cs := buildFacetCountSql(q, "collection")
	byCollection, err := group(`SELECT i.collection_id, COUNT(*) AS count FROM knowledge_items i
	   `+cs.join+` `+cs.where+`
	   AND collection_id IS NOT NULL
	   GROUP BY collection_id`, cs)
	if err != nil {
		return nil, err
	}
	ts := buildFacetCountSql(q, "tag")
	byTag, err := group(`SELECT facet_tag.tag_id AS tag_id, COUNT(*) AS count
	   FROM knowledge_items i
	   JOIN knowledge_item_tags facet_tag ON facet_tag.item_id = i.id
	   `+ts.join+` `+ts.where+`
	   GROUP BY facet_tag.tag_id`, ts)
	if err != nil {
		return nil, err
	}
	ps := buildFacetCountSql(q, "platform")
	byPlatform, err := group(`SELECT s.platform AS platform, COUNT(DISTINCT s.item_id) AS count
	   FROM source_records s
	   JOIN knowledge_items i ON i.id = s.item_id
	   `+ps.join+` `+ps.where+`
	   AND s.platform IS NOT NULL
	   GROUP BY s.platform`, ps)
	if err != nil {
		return nil, err
	}
	s := scope.Values[0]
	return map[string]any{
		"uncategorized": asInt(s[0]), "all": asInt(s[1]), "favorites": asInt(s[2]),
		"archived": asInt(s[3]), "trash": asInt(s[4]),
		"byCollection": byCollection, "byTag": byTag, "byPlatform": byPlatform,
	}, nil
}

// register 把本文件的频道登记到 Bridge。
func (l *Library) register(b *Bridge) {
	b.handlers["collection:list"] = func(ctx context.Context, _ []json.RawMessage) (any, error) {
		return l.collectionList(ctx)
	}
	b.handlers["tag:list"] = func(ctx context.Context, _ []json.RawMessage) (any, error) {
		return l.tagList(ctx)
	}
	b.handlers["knowledge:counts"] = func(ctx context.Context, args []json.RawMessage) (any, error) {
		q := FacetCountsQuery{Scope: "all"} // 与 TS 一致：未传查询时用 { scope: "all" }
		if len(args) > 0 && string(args[0]) != "null" {
			if err := json.Unmarshal(args[0], &q); err != nil {
				return nil, err
			}
		}
		return l.knowledgeCounts(ctx, q)
	}
}
