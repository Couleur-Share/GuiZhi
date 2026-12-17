package main

// 服务端独立本地转写 Sidecar（guizhi-asr）接入：guizhi-server 自身不内嵌 Python / ffmpeg，
// 由 docker-compose 里的独立推理容器提供 OpenAI 兼容的 /v1/audio/transcriptions，
// 服务端通过 GUIZHI_LOCAL_ASR_URL 发现它，启动时把它登记为内置「本地转写引擎」，并提供只读状态频道。
// Server-side wiring for the standalone SenseVoice sidecar container.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

// localASREnv 是 Sidecar 基址环境变量，例如 http://guizhi-asr:8620/v1。
const localASREnv = "GUIZHI_LOCAL_ASR_URL"

// localASRStatusTimeout 是 funasr:status 探测 Sidecar 的超时。
const localASRStatusTimeout = 2 * time.Second

// normalizeLocalASRURL 校验并归一化 Sidecar 基址：仅 http / https；去尾部 "/"；缺路径时补 "/v1"。
// 空串返回 ("", nil) 表示未启用；字面量 IP 命中 AI 端点禁区（云元数据 / 组播 / 0.0.0.0/8 / link-local）直接拒绝。
func normalizeLocalASRURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%s 不是合法 URL", localASREnv)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("%s 仅支持 http / https", localASREnv)
	}
	if u.Host == "" || u.Hostname() == "" {
		return "", fmt.Errorf("%s 缺少主机名", localASREnv)
	}
	if addr, perr := netip.ParseAddr(u.Hostname()); perr == nil && isForbiddenAIEndpointAddr(addr) {
		return "", fmt.Errorf("%s 指向不允许访问的地址 %s", localASREnv, addr.String())
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	if u.Path == "" {
		u.Path = "/v1"
	}
	return u.String(), nil
}

// isLocalASRURL 判断 apiURL 是否指向「本地转写引擎」：桌面托管的 127.0.0.1:8620，或服务端配置的 Sidecar。
func (l *Library) isLocalASRURL(apiURL string) bool {
	if isManagedFunasrURL(apiURL) {
		return true
	}
	if l.localASRURL == "" {
		return false
	}
	a, errA := url.Parse(strings.TrimSuffix(strings.TrimSpace(apiURL), "#"))
	b, errB := url.Parse(l.localASRURL)
	if errA != nil || errB != nil || a.Host == "" || b.Host == "" {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// syncServerLocalASRConfig 启动时把 Sidecar 登记进 ai-models.json：provider / model 以 Sidecar 地址覆盖，
// audioText 仅在未配置或指向不存在的模型时才接上，不覆盖用户的选择。
func (l *Library) syncServerLocalASRConfig() error {
	l.aiConfigMu.Lock()
	defer l.aiConfigMu.Unlock()
	cfg, err := l.readAIConfig()
	if err != nil {
		return err
	}
	providers, models, routes := upsertBuiltinTranscriptionAt(cfg, l.localASRURL, false, nowIso())
	return l.replaceAIConfig(providers, models, routes)
}

// initServerLocalASR 读取环境变量并同步配置；任何失败只打日志，不阻塞启动。
func (l *Library) initServerLocalASR() {
	raw := strings.TrimSpace(os.Getenv(localASREnv))
	if raw == "" {
		return
	}
	norm, err := normalizeLocalASRURL(raw)
	if err != nil {
		log.Printf("[asr] 忽略无效的本地转写地址：%v", err)
		return
	}
	l.localASRURL = norm
	if err := l.syncServerLocalASRConfig(); err != nil {
		log.Printf("[asr] 同步本地转写配置失败（服务继续启动）：%v", err)
		return
	}
	log.Printf("[asr] 已接入本地转写 Sidecar：%s", norm)
}

// registerServerFunasrStatus 登记服务端只读的 funasr:status：不访问本机 Python 目录，仅探测 Sidecar 的 /models。
func (l *Library) registerServerFunasrStatus(b *Bridge) {
	b.handlers["funasr:status"] = func(ctx context.Context, _ []json.RawMessage) (any, error) {
		if l.localASRURL == "" {
			return funasrStatus{Installed: false, Running: false, InstallSupported: false, UpdateSupported: false}, nil
		}
		return funasrStatus{
			Installed: true, Running: l.probeLocalASR(ctx), Version: "sidecar",
			InstallSupported: false, UpdateSupported: false,
		}, nil
	}
}

// probeLocalASR 以 2 秒超时请求 Sidecar 的 GET /models；2xx 视为运行中。
func (l *Library) probeLocalASR(ctx context.Context) bool {
	tr := newProxiedTransport()
	defer tr.CloseIdleConnections()
	cctx, cancel := context.WithTimeout(ctx, localASRStatusTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, strings.TrimRight(l.localASRURL, "/")+"/models", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer local")
	resp, err := (&http.Client{Transport: tr, Timeout: localASRStatusTimeout}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode <= 299
}

// newLocalASRHTTPClient 返回直连本地转写服务的客户端，不经外部代理并禁止 AI 重定向。
func newLocalASRHTTPClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: rejectAIRedirect,
	}
}
