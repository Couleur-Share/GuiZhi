package main

// 服务端单租户鉴权（归知 2.0 / M1-A）。三类凭证互不混用：
//  1. Web 会话 Cookie：POST /api/auth/login 用管理密码（= GUIZHI_AUTH_TOKEN）换取，HttpOnly + SameSite=Lax；
//  2. 客户端 Bearer Token：管理员经 /api/auth/tokens 为每台设备签发，落盘只存 SHA-256 哈希，可单设备吊销；
//  3. MCP Token 由 /mcp 处理器自行校验（M1-B），不经本文件。
// 所有凭证比较都经 tokenEqual（先哈希再 ConstantTimeCompare），不泄露长度与前缀信息。
// Single-tenant auth: session cookie, per-device bearer tokens (hash at rest), constant-time compare.

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	deviceTokenPrefix = "gzt_"
	sessionTTL        = 14 * 24 * time.Hour
	maxDeviceTokens   = 64
)

// principalKind 区分请求主体；只有 session / admin 能管理设备令牌。
type principalKind string

const (
	principalSession principalKind = "session"
	principalAdmin   principalKind = "admin-token"
	principalDevice  principalKind = "device"
)

type principal struct {
	Kind        principalKind
	DeviceID    string
	sessionHash [32]byte
}

func (p principal) isAdmin() bool { return p.Kind == principalSession || p.Kind == principalAdmin }

// deviceRecord 是落盘的设备令牌记录；TokenHash 为十六进制 SHA-256，绝不保存明文。
type deviceRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TokenHash  string `json:"tokenHash"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt"`
}

// deviceInfo 是对外列举的设备信息（不含哈希）。
type deviceInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	CreatedAt  int64  `json:"createdAt"`
	LastUsedAt int64  `json:"lastUsedAt"`
}

type authFile struct {
	Version int            `json:"version"`
	Devices []deviceRecord `json:"devices"`
}

// authStore 持有管理凭证摘要、设备令牌与内存会话。
type authStore struct {
	mu        sync.Mutex
	path      string
	adminHash [32]byte
	devices   []deviceRecord
	sessions  map[[32]byte]time.Time // sha256(cookie 值) → 过期时间；进程重启后会话失效
	now       func() time.Time
}

func newAuthStore(configDir, adminToken string) (*authStore, error) {
	if strings.TrimSpace(adminToken) == "" {
		return nil, errors.New("未配置管理令牌（GUIZHI_AUTH_TOKEN）：服务端拒绝在无鉴权状态下启动")
	}
	if len(adminToken) < 12 {
		return nil, errors.New("管理令牌过短：至少 12 个字符（建议 `openssl rand -hex 32`）")
	}
	a := &authStore{
		path:      filepath.Join(configDir, "server-auth.json"),
		adminHash: sha256.Sum256([]byte(adminToken)),
		sessions:  map[[32]byte]time.Time{},
		now:       time.Now,
	}
	if raw, err := os.ReadFile(a.path); err == nil {
		var f authFile
		if json.Unmarshal(raw, &f) != nil {
			return nil, errors.New("server-auth.json 已损坏：请修复或删除后重新签发设备令牌")
		}
		a.devices = f.Devices
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return a, nil
}

// tokenEqual 常量时间比较两个字符串：先各自哈希成定长摘要，避免长度泄露。
func tokenEqual(a, b string) bool {
	ha, hb := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func (a *authStore) adminMatches(candidate string) bool {
	h := sha256.Sum256([]byte(candidate))
	return subtle.ConstantTimeCompare(h[:], a.adminHash[:]) == 1
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newSession 为通过管理密码校验的请求签发会话；返回 Cookie 值与过期时间。
func (a *authStore) newSession() (string, time.Time, error) {
	v, err := randomToken(32)
	if err != nil {
		return "", time.Time{}, err
	}
	exp := a.now().Add(sessionTTL)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweepSessionsLocked()
	a.sessions[sha256.Sum256([]byte(v))] = exp
	return v, exp, nil
}

func (a *authStore) sweepSessionsLocked() {
	now := a.now()
	for k, exp := range a.sessions {
		if !exp.After(now) {
			delete(a.sessions, k)
		}
	}
}

func (a *authStore) sessionValid(cookie string) bool {
	if cookie == "" {
		return false
	}
	key := sha256.Sum256([]byte(cookie))
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[key]
	if ok && !exp.After(a.now()) {
		delete(a.sessions, key)
		return false
	}
	return ok
}

func (a *authStore) endSession(cookie string) {
	a.mu.Lock()
	delete(a.sessions, sha256.Sum256([]byte(cookie)))
	a.mu.Unlock()
}

// bearer 校验 Authorization: Bearer 的值：先比管理令牌，再逐个比设备令牌哈希（全部走常量时间比较，不提前退出）。
func (a *authStore) bearer(token string) (principal, bool) {
	if token == "" {
		return principal{}, false
	}
	if a.adminMatches(token) {
		return principal{Kind: principalAdmin}, true
	}
	if !strings.HasPrefix(token, deviceTokenPrefix) {
		return principal{}, false
	}
	h := sha256.Sum256([]byte(token))
	a.mu.Lock()
	defer a.mu.Unlock()
	found := -1
	for i, d := range a.devices {
		want, err := hex.DecodeString(d.TokenHash)
		if err == nil && subtle.ConstantTimeCompare(h[:], want) == 1 {
			found = i
		}
	}
	if found < 0 {
		return principal{}, false
	}
	// 最近使用时间只在内存里更新，避免每个请求都落盘；下次写盘（签发/吊销）时一并保存。
	a.devices[found].LastUsedAt = a.now().UnixMilli()
	return principal{Kind: principalDevice, DeviceID: a.devices[found].ID}, true
}

// issueDevice 签发新设备令牌；明文只在此返回一次。
func (a *authStore) issueDevice(name string) (deviceInfo, string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > 64 {
		return deviceInfo{}, "", errors.New("设备名称必须为 1-64 个字符")
	}
	secret, err := randomToken(32)
	if err != nil {
		return deviceInfo{}, "", err
	}
	idRaw, err := randomToken(9)
	if err != nil {
		return deviceInfo{}, "", err
	}
	token := deviceTokenPrefix + secret
	hash := sha256.Sum256([]byte(token))
	rec := deviceRecord{ID: idRaw, Name: name, TokenHash: hex.EncodeToString(hash[:]), CreatedAt: a.now().UnixMilli()}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.devices) >= maxDeviceTokens {
		return deviceInfo{}, "", errors.New("设备令牌数量已达上限，请先吊销不再使用的设备")
	}
	a.devices = append(a.devices, rec)
	if err := a.saveLocked(); err != nil {
		a.devices = a.devices[:len(a.devices)-1]
		return deviceInfo{}, "", err
	}
	return deviceInfo{ID: rec.ID, Name: rec.Name, CreatedAt: rec.CreatedAt}, token, nil
}

func (a *authStore) listDevices() []deviceInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]deviceInfo, 0, len(a.devices))
	for _, d := range a.devices {
		out = append(out, deviceInfo{ID: d.ID, Name: d.Name, CreatedAt: d.CreatedAt, LastUsedAt: d.LastUsedAt})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt < out[j].CreatedAt })
	return out
}

// revokeDevice 吊销单个设备；ID 不存在返回 false。
func (a *authStore) revokeDevice(id string) (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i, d := range a.devices {
		if tokenEqual(d.ID, id) {
			prev := append([]deviceRecord(nil), a.devices...)
			a.devices = append(a.devices[:i:i], a.devices[i+1:]...)
			if err := a.saveLocked(); err != nil {
				a.devices = prev
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}

// saveLocked 原子写入 server-auth.json（0600）；只含哈希。
func (a *authStore) saveLocked() error {
	raw, err := json.MarshalIndent(authFile{Version: 1, Devices: a.devices}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return err
	}
	tmp := a.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return renameReplace(tmp, a.path)
}

// loginLimiter 是登录失败的内存限流：同一来源 15 分钟内失败 5 次即锁定，另有全局上限防分布式爆破。
type loginLimiter struct {
	mu       sync.Mutex
	fails    map[string][]time.Time
	now      func() time.Time
	window   time.Duration
	perKey   int
	globalN  int
	maxKeys  int
	lastTrim time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{fails: map[string][]time.Time{}, now: time.Now, window: 15 * time.Minute, perKey: 5, globalN: 40, maxKeys: 4096}
}

func (l *loginLimiter) prune(key string) []time.Time {
	cutoff := l.now().Add(-l.window)
	list := l.fails[key]
	i := 0
	for i < len(list) && !list[i].After(cutoff) {
		i++
	}
	list = list[i:]
	if len(list) == 0 {
		delete(l.fails, key)
		return nil
	}
	l.fails[key] = list
	return list
}

// allow 返回是否允许尝试；被限流时给出建议等待时间。
func (l *loginLimiter) allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, k := range []struct {
		key string
		max int
	}{{key, l.perKey}, {"*", l.globalN}} {
		list := l.prune(k.key)
		if len(list) >= k.max {
			return false, list[0].Add(l.window).Sub(l.now())
		}
	}
	return true, 0
}

func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.fails) >= l.maxKeys { // 防止来源键无限增长占内存：超限时只记全局计数
		key = "*"
	}
	now := l.now()
	l.fails[key] = append(l.fails[key], now)
	if key != "*" {
		l.fails["*"] = append(l.fails["*"], now)
	}
}

func (l *loginLimiter) success(key string) {
	l.mu.Lock()
	delete(l.fails, key)
	l.mu.Unlock()
}
