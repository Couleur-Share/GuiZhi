package main

// Remote HTTP MCP 2.0 的 Token 与 Scope 管理（docs/agents/server-v2-plan.md §5.1）。
//
// 每个 Token 绑定一份 mcpScope（可见合集）与 allowWrite（默认 false）。
// 持久化在 <configDir>/mcp-tokens.json：只存 SHA-256 哈希，明文只在签发那一刻返回一次，绝不落盘、不进日志。
// 无 build tag：Linux 服务端与 Windows 桌面端共用。

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const (
	mcpTokensFileName = "mcp-tokens.json"
	mcpTokenPrefix    = "gzmcp_"
	mcpMaxTokens      = 50
	mcpMaxTokenName   = 80
)

// MCPTokenRecord 是一枚 MCP Token 的服务端记录（只含哈希，不含明文）。
type MCPTokenRecord struct {
	ID              string
	Name            string
	TokenHash       string
	Scope           mcpScope
	AllowWrite      bool
	AllowCloudQuery bool
	CreatedAt       int64
}

// clone 深拷贝记录：Scope 里的切片不能与存储或其他请求共享。
func (r *MCPTokenRecord) clone() *MCPTokenRecord {
	c := *r
	c.Scope.AllowedCollections = append([]string{}, r.Scope.AllowedCollections...)
	return &c
}

// publicMap 是给设置页的视图：没有哈希，也没有任何可还原 Token 的信息。
func (r *MCPTokenRecord) publicMap() map[string]any {
	return map[string]any{
		"id": r.ID, "name": r.Name, "mode": r.Scope.Mode,
		"allowedCollectionIds": append([]string{}, r.Scope.AllowedCollections...),
		"allowUncategorized":   r.Scope.AllowUncategorized, "allowWrite": r.AllowWrite, "allowCloudQuery": r.AllowCloudQuery, "createdAt": r.CreatedAt,
	}
}

type mcpTokenDisk struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	TokenHash            string   `json:"tokenHash"`
	Mode                 string   `json:"mode"`
	AllowedCollectionIDs []string `json:"allowedCollectionIds"`
	AllowUncategorized   bool     `json:"allowUncategorized"`
	AllowWrite           bool     `json:"allowWrite"`
	AllowCloudQuery      bool     `json:"allowCloudQuery,omitempty"`
	CreatedAt            int64    `json:"createdAt"`
}

type mcpTokensFile struct {
	Version int            `json:"version"`
	Tokens  []mcpTokenDisk `json:"tokens"`
}

// mcpTokenStore 对 mcp-tokens.json 做串行化读写。同一路径在进程内共用一个实例（见 mcpTokensFor），
// 每次操作都重读文件：文件很小，换来外部改动（如手工吊销）即时生效。
type mcpTokenStore struct {
	mu   sync.Mutex
	path string
}

var mcpTokenStores sync.Map // 绝对路径 → *mcpTokenStore

// mcpTokensFor 返回 configDir 对应的 Token 存储（进程内单例）。
func mcpTokensFor(configDir string) *mcpTokenStore {
	abs, err := filepath.Abs(filepath.Join(configDir, mcpTokensFileName))
	if err != nil {
		abs = filepath.Join(configDir, mcpTokensFileName)
	}
	v, _ := mcpTokenStores.LoadOrStore(abs, &mcpTokenStore{path: abs})
	return v.(*mcpTokenStore)
}

func hashMCPToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func generateMCPToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return mcpTokenPrefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// load 读取全部记录；文件不存在是空列表，损坏则报错（绝不当作空列表覆盖回去）。
func (s *mcpTokenStore) load() ([]*MCPTokenRecord, error) {
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f mcpTokensFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("%s 不是合法的 JSON：%w", mcpTokensFileName, err)
	}
	out := make([]*MCPTokenRecord, 0, len(f.Tokens))
	for _, d := range f.Tokens {
		scope := mcpScope{Mode: "all", AllowedCollections: []string{}, AllowUncategorized: d.AllowUncategorized}
		if d.Mode == "selected" {
			scope.Mode = "selected"
			scope.AllowedCollections = uniqueStrings(append([]string{}, d.AllowedCollectionIDs...))
		}
		out = append(out, &MCPTokenRecord{ID: d.ID, Name: d.Name, TokenHash: d.TokenHash, Scope: scope, AllowWrite: d.AllowWrite, AllowCloudQuery: d.AllowCloudQuery, CreatedAt: d.CreatedAt})
	}
	return out, nil
}

// save 原子写回：先写临时文件再改名，权限 0600（哈希虽不可逆，也不该被其他用户读到）。
func (s *mcpTokenStore) save(recs []*MCPTokenRecord) error {
	f := mcpTokensFile{Version: 1, Tokens: make([]mcpTokenDisk, 0, len(recs))}
	for _, r := range recs {
		f.Tokens = append(f.Tokens, mcpTokenDisk{ID: r.ID, Name: r.Name, TokenHash: r.TokenHash, Mode: r.Scope.Mode,
			AllowedCollectionIDs: append([]string{}, r.Scope.AllowedCollections...), AllowUncategorized: r.Scope.AllowUncategorized,
			AllowWrite: r.AllowWrite, AllowCloudQuery: r.AllowCloudQuery, CreatedAt: r.CreatedAt})
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// buildMCPTokenScope 校验并规整 Scope：mode 必须明确，合集 id 去重去空。
func buildMCPTokenScope(mode string, ids []string, allowUncategorized bool) (mcpScope, error) {
	switch mode {
	case "all":
		return mcpScope{Mode: "all", AllowedCollections: []string{}, AllowUncategorized: true}, nil
	case "selected":
		clean := []string{}
		for _, id := range uniqueStrings(ids) {
			if id = jsTrim(id); id != "" {
				clean = append(clean, id)
			}
		}
		return mcpScope{Mode: "selected", AllowedCollections: uniqueStrings(clean), AllowUncategorized: allowUncategorized}, nil
	}
	return mcpScope{}, fmt.Errorf("mode 无效：%q（可选 all / selected）", mode)
}

// Create 签发新 Token。返回的明文只此一次，调用方负责交给用户。
func (s *mcpTokenStore) Create(name string, scope mcpScope, allowWrite bool) (*MCPTokenRecord, string, error) {
	name = jsTrim(name)
	if name == "" {
		return nil, "", errors.New("Token 名称不能为空")
	}
	if len([]rune(name)) > mcpMaxTokenName {
		return nil, "", fmt.Errorf("Token 名称不能超过 %d 个字符", mcpMaxTokenName)
	}
	token, err := generateMCPToken()
	if err != nil {
		return nil, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load()
	if err != nil {
		return nil, "", err
	}
	if len(recs) >= mcpMaxTokens {
		return nil, "", fmt.Errorf("Token 数量已达上限 %d，请先吊销不用的 Token", mcpMaxTokens)
	}
	rec := &MCPTokenRecord{ID: newUUID(), Name: name, TokenHash: hashMCPToken(token), Scope: scope, AllowWrite: allowWrite, CreatedAt: nowMs()}
	if err := s.save(append(recs, rec)); err != nil {
		return nil, "", err
	}
	return rec.clone(), token, nil
}

// List 列出全部 Token（按签发时间升序）。
func (s *mcpTokenStore) List() ([]*MCPTokenRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Revoke 吊销 Token；不存在返回 false。
func (s *mcpTokenStore) Revoke(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load()
	if err != nil {
		return false, err
	}
	kept := make([]*MCPTokenRecord, 0, len(recs))
	for _, r := range recs {
		if r.ID != id {
			kept = append(kept, r)
		}
	}
	if len(kept) == len(recs) {
		return false, nil
	}
	return true, s.save(kept)
}

// Update 修改 Token 的可见范围与写权限（nil 表示保持不变）；不存在返回 (nil, nil)。
func (s *mcpTokenStore) Update(id string, scope *mcpScope, allowWrite, allowCloudQuery *bool) (*MCPTokenRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load()
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		if r.ID != id {
			continue
		}
		if scope != nil {
			r.Scope = *scope
		}
		if allowCloudQuery != nil {
			r.AllowCloudQuery = *allowCloudQuery
		}
		if allowWrite != nil {
			r.AllowWrite = *allowWrite
		}
		return r.clone(), s.save(recs)
	}
	return nil, nil
}

// AddAllowedCollection 把合集并入 selected 模式 Token 的可见范围（save_note 新建合集后调用）；mode=all 时无事发生。
func (s *mcpTokenStore) AddAllowedCollection(id, collectionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load()
	if err != nil {
		return err
	}
	for _, r := range recs {
		if r.ID != id || r.Scope.Mode != "selected" {
			continue
		}
		for _, existing := range r.Scope.AllowedCollections {
			if existing == collectionID {
				return nil
			}
		}
		r.Scope.AllowedCollections = append(r.Scope.AllowedCollections, collectionID)
		return s.save(recs)
	}
	return nil
}

// Resolve 按明文 Token 查记录。逐条恒定时间比较哈希且不提前返回，查找耗时与命中位置无关。
func (s *mcpTokenStore) Resolve(token string) (*MCPTokenRecord, bool) {
	if token == "" {
		return nil, false
	}
	s.mu.Lock()
	recs, err := s.load()
	s.mu.Unlock()
	if err != nil {
		return nil, false
	}
	presented := []byte(hashMCPToken(token))
	var found *MCPTokenRecord
	for _, r := range recs {
		if subtle.ConstantTimeCompare([]byte(r.TokenHash), presented) == 1 {
			found = r
		}
	}
	if found == nil {
		return nil, false
	}
	return found.clone(), true
}

// mcpBearerToken 取出 Authorization: Bearer 后的 Token（scheme 不区分大小写）。
func mcpBearerToken(header string) string {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(rest)
}

// ── Bridge 频道：Web 设置页管理 Token ──

type mcpTokenArgs struct {
	ID                   string   `json:"id"`
	Name                 string   `json:"name"`
	Mode                 string   `json:"mode"`
	AllowedCollectionIDs []string `json:"allowedCollectionIds"`
	AllowUncategorized   *bool    `json:"allowUncategorized"`
	AllowWrite           *bool    `json:"allowWrite"`
	AllowCloudQuery      *bool    `json:"allowCloudQuery"`
}

func mcpTokenFail(err error) (any, error) {
	return map[string]any{"success": false, "error": err.Error()}, nil
}

func decodeMCPTokenArgs(a []json.RawMessage) (mcpTokenArgs, error) {
	var in mcpTokenArgs
	if len(a) == 0 {
		return in, errors.New("缺少参数")
	}
	if err := json.Unmarshal(a[0], &in); err != nil {
		return in, fmt.Errorf("参数不是合法对象：%w", err)
	}
	return in, nil
}

// registerMcpTokens 注册 mcp:listTokens / createToken / revokeToken / updateTokenScope。
// 失败一律返回 {success:false, error}，不抛给调用方。
func (l *Library) registerMcpTokens(b *Bridge) {
	store := func() *mcpTokenStore { return mcpTokensFor(l.configDir) }
	b.handlers["mcp:listTokens"] = func(ctx context.Context, a []json.RawMessage) (any, error) {
		recs, err := store().List()
		if err != nil {
			return mcpTokenFail(err)
		}
		out := make([]map[string]any, 0, len(recs))
		for _, r := range recs {
			out = append(out, r.publicMap())
		}
		return map[string]any{"success": true, "tokens": out}, nil
	}
	b.handlers["mcp:createToken"] = func(ctx context.Context, a []json.RawMessage) (any, error) {
		in, err := decodeMCPTokenArgs(a)
		if err != nil {
			return mcpTokenFail(err)
		}
		scope, err := buildMCPTokenScope(in.Mode, in.AllowedCollectionIDs, in.AllowUncategorized != nil && *in.AllowUncategorized)
		if err != nil {
			return mcpTokenFail(err)
		}
		rec, token, err := store().Create(in.Name, scope, in.AllowWrite != nil && *in.AllowWrite)
		if err != nil {
			return mcpTokenFail(err)
		}
		return map[string]any{"success": true, "token": token, "record": rec.publicMap()}, nil
	}
	b.handlers["mcp:revokeToken"] = func(ctx context.Context, a []json.RawMessage) (any, error) {
		in, err := decodeMCPTokenArgs(a)
		if err != nil {
			return mcpTokenFail(err)
		}
		ok, err := store().Revoke(in.ID)
		if err != nil {
			return mcpTokenFail(err)
		}
		if !ok {
			return mcpTokenFail(errors.New("找不到该 Token"))
		}
		return map[string]any{"success": true}, nil
	}
	b.handlers["mcp:updateTokenScope"] = func(ctx context.Context, a []json.RawMessage) (any, error) {
		in, err := decodeMCPTokenArgs(a)
		if err != nil {
			return mcpTokenFail(err)
		}
		var scope *mcpScope
		if in.Mode != "" {
			s, err := buildMCPTokenScope(in.Mode, in.AllowedCollectionIDs, in.AllowUncategorized != nil && *in.AllowUncategorized)
			if err != nil {
				return mcpTokenFail(err)
			}
			scope = &s
		}
		rec, err := store().Update(in.ID, scope, in.AllowWrite, in.AllowCloudQuery)
		if err != nil {
			return mcpTokenFail(err)
		}
		if rec == nil {
			return mcpTokenFail(errors.New("找不到该 Token"))
		}
		return map[string]any{"success": true, "record": rec.publicMap()}, nil
	}
}
