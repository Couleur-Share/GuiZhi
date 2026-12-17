package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"guizhi-mygo-shell/aiflow"
)

func writesModelSettings(args []json.RawMessage) bool {
	var settings map[string]json.RawMessage
	if len(args) == 0 || json.Unmarshal(args[0], &settings) != nil {
		return false
	}
	for key := range settings {
		if aiSettingsKeys[key] {
			return true
		}
	}
	return false
}

const proxyPasswordAAD = "networkProxy:password"

// 已有明文代理配置在下一次保存时加密。启动时绝不把密文当密码发给代理。
func (l *Library) openServerProxy(raw string) (any, error) {
	if raw == "" {
		return nil, nil
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return nil, errors.New("无法解析代理配置")
	}
	if pass := str(value["password"]); strings.HasPrefix(pass, sealedPrefix) {
		plain, err := l.secretBox.Open(pass, proxyPasswordAAD)
		if err != nil {
			return nil, errors.New("无法解密代理密码")
		}
		value["password"] = string(plain)
	}
	return value, nil
}

func (l *Library) prepareServerProxy(raw json.RawMessage, old networkProxySettings) ([]byte, any, error) {
	var input map[string]any
	if err := json.Unmarshal(raw, &input); err != nil {
		return nil, nil, errors.New("代理配置无效")
	}
	p := normalizeNetworkProxy(input)
	if p.Password == "" && old.Password != "" && input["clearPassword"] != true {
		if p.Protocol != old.Protocol || p.Host != old.Host || p.Port != old.Port || p.Username != old.Username {
			return nil, nil, errors.New("更换代理或账号前请清除旧密码，或填写新密码")
		}
		p.Password = old.Password
	}
	plain, err := json.Marshal(p)
	if err != nil {
		return nil, nil, err
	}
	var runtime map[string]any
	if err := json.Unmarshal(plain, &runtime); err != nil {
		return nil, nil, err
	}
	if p.Password != "" {
		p.Password, err = l.secretBox.Seal([]byte(p.Password), proxyPasswordAAD)
		if err != nil {
			return nil, nil, err
		}
	}
	stored, err := json.Marshal(p)
	return stored, runtime, err
}

// 仅供已认证的 Web 管理员按 ID 选取已保存的模型。引用不是授权凭证。
const webRefPrefix = "guizhi-ref:"

func webRef(kind string, row *omap) string {
	return webRefPrefix + kind + ":" + encodeURIComponent(str(row.vals["id"]))
}

func rejectAIRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// 服务端端点不接受 URL 内嵌凭据。保留归知的末尾 # 显式路径约定。
func publicAIURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	if u.User == nil && u.RawQuery == "" && u.Fragment == "" {
		return raw
	}
	u.User, u.RawQuery, u.Fragment = nil, "", ""
	return u.String()
}

// 仅在 HTTP 边界裁剪，进程内 Bridge 的问答、媒体和 Wiki 仍读取完整配置。
func (l *Library) webSettings(ctx context.Context) (map[string]any, error) {
	settings, err := l.baseSettings(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := l.readAIConfig()
	if err != nil {
		return nil, errors.New("无法读取服务端模型配置，请检查加密设置")
	}
	proxy := normalizeNetworkProxy(settings["networkProxy"])
	settings["hasProxyPassword"] = proxy.Password != ""
	proxy.Password = ""
	settings["networkProxy"] = proxy
	settings["serverCredentials"] = true
	settings["modelRouteDefaults"] = cfg.Routes
	for kind, rows := range map[string][]*omap{"p": cfg.Providers, "m": cfg.Models} {
		public := make([]any, 0, len(rows))
		for _, row := range rows {
			out := map[string]any{}
			for _, field := range []string{"id", "name", "provider", "providerId", "apiProtocol", "model", "isDefault", "capabilities", "enabled", "lastVerifiedAt"} {
				if v, ok := row.get(field); ok {
					out[field] = v
				}
			}
			out["apiUrl"] = publicAIURL(str(row.vals["apiUrl"]))
			out["hasKey"] = apiKeyOf(row) != ""
			if out["hasKey"] == true {
				out["credentialRef"] = webRef(kind, row)
			}
			public = append(public, out)
		}
		if kind == "p" {
			settings["aiProviders"] = public
		} else {
			settings["aiModels"] = public
		}
	}
	return settings, nil
}

func (c *aiConfigFile) webCredential(ref string) *omap {
	for _, row := range c.Providers {
		if webRef("p", row) == ref {
			return row
		}
	}
	for _, row := range c.Models {
		if webRef("m", row) == ref {
			return row
		}
	}
	return nil
}

var errWebCredential = errors.New("模型凭据或端点已变化，请刷新设置并重新输入密钥")

// 在 aiConfigMu 内按稳定 ID 合并。引用只可留在原条目，或由同端点下的模型继承供应商。
func resolveWebKeys(current *aiConfigFile, providers, models []any) error {
	for _, group := range []struct {
		kind string
		rows []any
	}{{"p", providers}, {"m", models}} {
		seen := map[string]bool{}
		for _, value := range group.rows {
			row, err := asObject(value, "模型服务配置")
			if err != nil {
				return err
			}
			id := jsTrim(str(row.vals["id"]))
			if seen[id] {
				return errors.New("模型服务 ID 重复")
			}
			seen[id] = true
			raw := jsTrim(str(row.vals["apiUrl"]))
			if raw == "" || publicAIURL(raw) != raw {
				return errors.New("请使用不含登录信息、查询参数或片段的模型服务地址")
			}
			key := apiKeyOf(row)
			if key == webRefPrefix+"clear" {
				row.set("apiKey", "")
				continue
			}
			if key != "" && !strings.HasPrefix(key, webRefPrefix) {
				continue
			}
			own := webRef(group.kind, row)
			if key == "" {
				key = own
			}
			old := current.webCredential(key)
			if old == nil {
				if apiKeyOf(row) == "" {
					continue
				}
				return errWebCredential
			}
			parent := group.kind == "m" && key == webRefPrefix+"p:"+encodeURIComponent(str(row.vals["providerId"]))
			if key != own && !parent {
				return errWebCredential
			}
			if prev := current.webCredential(own); prev != nil && str(prev.vals["providerId"]) != str(row.vals["providerId"]) {
				return errWebCredential
			}
			provider := jsTrim(str(row.vals["provider"]))
			if raw != old.vals["apiUrl"] || provider != old.vals["provider"] ||
				normalizeProtocol(row.vals["apiProtocol"], provider, raw) != old.vals["apiProtocol"] {
				return errWebCredential
			}
			row.set("apiKey", apiKeyOf(old))
		}
	}
	return nil
}

// 只为归知自己拼出的请求地址提供鉴权，不复用客户端的任意请求头。
func (l *Library) bindWebCredential(ch string, args []json.RawMessage) (string, error) {
	if len(args) == 0 {
		return "", nil
	}
	var input struct {
		Ref    string `json:"credentialRef"`
		APIURL string `json:"apiUrl"`
		Model  string `json:"model"`
	}
	if err := json.Unmarshal(args[0], &input); err != nil {
		return "", errWebCredential
	}
	if input.Ref == "" {
		// 新端点保存前的连通性测试只使用这次提交的值，也要防止上游回显。
		if ch == chMediaTestTranscription {
			var draft struct {
				APIKey string `json:"apiKey"`
			}
			if err := json.Unmarshal(args[0], &draft); err != nil {
				return "", errWebCredential
			}
			return draft.APIKey, nil
		}
		for name, v := range decodeAIRequest(args).Headers {
			switch strings.ToLower(name) {
			case "authorization", "x-api-key", "x-goog-api-key":
				if v != nil {
					return strings.TrimPrefix(*v, "Bearer "), nil
				}
			}
		}
		return "", nil
	}
	cfg, err := l.readAIConfig()
	if err != nil {
		return "", errWebCredential
	}
	row := cfg.webCredential(input.Ref)
	if row == nil || apiKeyOf(row) == "" {
		return "", errWebCredential
	}
	key := apiKeyOf(row)
	raw, proto := str(row.vals["apiUrl"]), str(row.vals["apiProtocol"])
	if raw == "" || raw != publicAIURL(raw) {
		return "", errWebCredential
	}
	if ch == chMediaTestTranscription {
		if input.APIURL != raw {
			return "", errWebCredential
		}
		args[0], err = json.Marshal(map[string]string{"apiUrl": raw, "apiKey": key, "model": input.Model})
		return key, err
	}
	req := decodeAIRequest(args)
	base := aiflow.ResolveProtocolBase(raw, proto)
	list := req.Method == http.MethodGet && ch == chAIHTTPRequest && req.URL == aiflow.BuildModelsEndpoint(base)
	chat := req.Method == http.MethodPost && req.URL == aiflow.BuildChatEndpoint(base)
	embed := req.Method == http.MethodPost && ch == chAIHTTPRequest && req.URL != "" && req.URL == aiflow.BuildEmbeddingsEndpoint(base)
	if !list && !chat && !embed {
		return "", errWebCredential
	}
	accept := "application/json"
	if ch == chAIHTTPStream {
		accept = "text/event-stream"
	}
	req.Headers = map[string]*string{}
	for k, v := range aiflow.BuildHeaders(proto, key, aiflow.HeaderOptions{Accept: accept, UseNativeGeminiAuth: list}) {
		req.Headers[k] = &v
	}
	args[0], err = json.Marshal(req)
	return key, err
}
