package main

// 服务端 IPC 频道白名单与入参守卫（归知 2.0 / M1-A）。
// /api/rpc 与 /api/send 只放行下表中的频道：凡是依赖桌面窗口、本机对话框、本机路径读写、托管工具安装、
// 自更新、重启的频道（dialog:*、funasr:*、app:relaunch、window:*、shell:*、updater:*、config:*、backup:restore 等）一律不放行。
// 新增频道必须显式加入白名单——默认拒绝。M1-B 的 MCP 管理频道（mcp:*）由其自行追加。
// Server-side channel allowlist: default deny; desktop-only, local-path and tool-install channels are never exposed.

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
)

// serverInvokeAllow 是 POST /api/rpc/{channel} 允许的频道。
var serverInvokeAllow = stringSet(
	"ai:httpRequest", "ai:httpStream", "ai:usageClear", "ai:usageRecord", "ai:usageSummary",
	"app:getRuntimePaths", // 服务端用脱敏实现覆盖（见 serverRuntimePathsHandler）
	"articleAsk:cancelSearch", "articleAsk:context", "articleAsk:search",
	"ask:deleteSession", "ask:getSession", "ask:listSessions", "ask:saveSession", "askSession:meta", "askSession:query",
	"backgroundJob:list", "backgroundJob:pause", "backgroundJob:resume",
	"backup:create", "backup:delete", "backup:list",
	"collection:create", "collection:delete", "collection:list", "collection:update",
	"export:aiHandoff", "image:readBase64",
	"import:cancel", "import:clearFinished", "import:clearTerminal", "import:clearTerminalPreview", "import:enqueue",
	"import:list", "import:pause", "import:queueState", "import:remove", "import:resume", "import:retry",
	"inbox:acknowledgeImportWarning", "inbox:aiClassificationSources", "inbox:applyAiClassification", "inbox:list",
	"inbox:markReviewed", "inbox:organize",
	"knowledge:bulkUpdate", "knowledge:counts", "knowledge:create", "knowledge:deleteForever", "knowledge:emptyTrash",
	"knowledge:get", "knowledge:list", "knowledge:moveToTrash", "knowledge:restore", "knowledge:saveDraft",
	"knowledge:selection", "knowledge:setStatus", "knowledge:update",
	"mcp:createToken", "mcp:listTokens", "mcp:revokeToken", "mcp:updateTokenScope",
	"funasr:status",
	"ffmpeg:status", "platformCapture:listComments", "platformCapture:status", "ytdlp:status", // 只读；安装 / 登录类频道不放行
	"media:capabilities", "media:formatTranscript", "media:refreshForumDiscussion", "media:summarize",
	"media:testTranscription", "media:transcribe",
	"semantic:applyEmbeddings", "semantic:clear", "semantic:listPending", "semantic:search", "semantic:status",
	"settings:get", "settings:set",
	"tag:create", "tag:delete", "tag:list", "tag:update",
	"themedReading:cancel", "themedReading:continueOffline", "themedReading:generate", "themedReading:get",
	"themedReading:listTasks", "themedReading:preview", "themedReading:references", "themedReading:regenerateAsset",
	"themedReading:remove", "themedReading:restorePrevious", "themedReading:resume", "themedReading:searchConfig",
	"themedReading:state",
	"wiki:backlinkCounts", "wiki:catalog", "wiki:compiler", "wiki:deletePage", "wiki:getPage", "wiki:graph",
	"wiki:listRevisions", "wiki:restoreRevision", "wiki:search", "wiki:status", "wiki:updatePage",
)

// serverAdminOnlyChannels 是只允许管理员主体（Web 会话或管理令牌）调用的频道：普通设备令牌（gzt_…）一律 403。
// 设备只通过任务接口使用配置，不开放密钥管理、底层 HTTP 代理与测试接口。
var serverAdminOnlyChannels = stringSet("mcp:createToken", "mcp:listTokens", "mcp:revokeToken", "mcp:updateTokenScope",
	"media:testTranscription", "settings:get", "settings:set", "ai:httpRequest", "ai:httpStream",
	"ai:usageClear", "themedReading:searchConfig")

// serverSendAllow 是 POST /api/send/{channel}（对应 ipcRenderer.send，单向）允许的频道。
var serverSendAllow = stringSet("ai:httpCancel", "log:appError")

func stringSet(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// channelNameRe 限定频道名字符集；白名单之外的名字根本不进入 Bridge 查找。
var channelNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*:[A-Za-z][A-Za-z0-9]*$`)

// secretKeyRe 匹配“看起来是机密”的字段名：apiKey / api_key / api-key / secret / password / token。
var secretKeyRe = regexp.MustCompile(`(?i)(api[-_]?key|secret|passw(or)?d|token)`)

// secretWriteChannels 是会把外部密钥落盘的频道；未配置主密钥时拒绝带机密字段的写入。
var secretWriteChannels = stringSet("settings:set")

var errMasterKeyRequired = errors.New("服务端未配置 " + masterKeyEnv + "，拒绝保存 API Key 等机密；请在宿主机 .env 中配置后重启")

// containsSecretValue 递归检查 JSON 里是否有非空的机密字段值。
func containsSecretValue(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok && s != "" && secretKeyRe.MatchString(k) {
				return true
			}
			if containsSecretValue(val) {
				return true
			}
		}
	case []any:
		for _, e := range x {
			if containsSecretValue(e) {
				return true
			}
		}
	}
	return false
}

// guardSecretWrite 在未配置主密钥时拒绝落盘机密。
func guardSecretWrite(channel string, args []json.RawMessage, hasMasterKey bool) error {
	if hasMasterKey || !secretWriteChannels[channel] {
		return nil
	}
	for _, raw := range args {
		var v any
		if json.Unmarshal(raw, &v) == nil && containsSecretValue(v) {
			return errMasterKeyRequired
		}
	}
	return nil
}

// uploadRef 是上传后返回给客户端的引用：`upload:<安全文件名>`，导入时由服务端映射回暂存目录。
const uploadRefPrefix = "upload:"

var uploadNameRe = regexp.MustCompile(`^[a-f0-9]{16}-[A-Za-z0-9._-]{1,96}$`)

// resolveUploadRef 把 upload:<name> 解析为暂存目录里的绝对路径；名字必须是上传接口生成的格式（防路径穿越）。
func resolveUploadRef(ref, uploadsDir string) (string, bool) {
	name, ok := strings.CutPrefix(ref, uploadRefPrefix)
	if !ok || !uploadNameRe.MatchString(name) || filepath.Base(name) != name {
		return "", false
	}
	return filepath.Join(uploadsDir, name), true
}

// rewriteImportInputs 处理 import:enqueue：kind=file 只允许 upload:<name> 引用（服务端不信任客户端给的本机路径，
// 否则任何已登录主体都能让服务端读取任意文件）；通过校验的引用被改写成暂存目录里的绝对路径。
func rewriteImportInputs(args []json.RawMessage, uploadsDir string) ([]json.RawMessage, error) {
	if len(args) == 0 {
		return args, nil
	}
	var inputs []map[string]any
	if err := json.Unmarshal(args[0], &inputs); err != nil {
		return nil, errors.New("采集参数不合法")
	}
	for _, in := range inputs {
		if in["kind"] != "file" {
			continue
		}
		ref, _ := in["input"].(string)
		full, ok := resolveUploadRef(ref, uploadsDir)
		if !ok {
			return nil, errors.New("服务端只接受先经 /api/files/upload 上传的文件（input 形如 upload:<文件名>）")
		}
		in["input"] = full
	}
	raw, err := json.Marshal(inputs)
	if err != nil {
		return nil, err
	}
	out := append([]json.RawMessage{raw}, args[1:]...)
	return out, nil
}

// serverRuntimePathsHandler 返回脱敏的运行时路径：Web 端启动时会读它，但不应拿到服务器真实目录。
func serverRuntimePathsHandler() handler {
	return func(_ context.Context, _ []json.RawMessage) (any, error) {
		return map[string]any{
			"userDataPath": "(server)", "dataDir": "(server)", "databasePath": "(server)",
			"backupsDir": "(server)", "logsDir": "(server)",
		}, nil
	}
}

var (
	bearerRedactRe = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{6,}`)
	skRedactRe     = regexp.MustCompile(`\b(sk|gzt|ghp)[-_][A-Za-z0-9_-]{8,}`)
	googleKeyRe    = regexp.MustCompile(`AIza[A-Za-z0-9_-]{20,}`)
	keyFieldRe     = regexp.MustCompile(`(?i)((?:[?&](?:key|api[_-]?key)|x-(?:goog-)?api-key)\s*[:=]\s*)[^&\s"']+`)
)

// redactError 去掉错误文本里可能出现的令牌 / API Key 形状字符串，避免经错误响应泄露。
func redactError(msg string) string {
	msg = bearerRedactRe.ReplaceAllString(msg, "${1}[已隐藏]")
	msg = keyFieldRe.ReplaceAllString(msg, "${1}[已隐藏]")
	msg = googleKeyRe.ReplaceAllString(msg, "[已隐藏]")
	return skRedactRe.ReplaceAllString(msg, "[已隐藏]")
}
