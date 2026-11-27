package main

// ai-models.json 的 apiKey 落盘加密（归知 2.0 / M1 终审修复）：仅服务端（Library.secretBox 非 nil）启用。
// 写盘前把所有非空 apiKey 用主密钥封存为 enc:v1:…，读盘后解封为明文给各调用方；桌面端 secretBox 为 nil，行为不变。
// 错误文案不得回显密文、明文或主密钥。
// Encrypt apiKey fields of ai-models.json at rest when the server master key is configured.

import (
	"errors"
	"strings"
)

// aiKeyAAD 把密文绑定到“AI 配置 apiKey”用途，换用途（如备份仓库密钥）解不开。
const aiKeyAAD = "ai-models:apiKey"

var errAIKeyUnseal = errors.New("AI 配置中的密钥无法解密（主密钥可能已更换），请重新录入 API Key")

// transformAIKeys 递归遍历解析后的 JSON（*omap / []any），对每个非空字符串 apiKey 调用 fn 并就地替换。
func transformAIKeys(v any, fn func(string) (string, error)) error {
	switch x := v.(type) {
	case *omap:
		for _, k := range x.keys {
			val := x.vals[k]
			if s, ok := val.(string); ok && k == "apiKey" {
				if s == "" {
					continue
				}
				out, err := fn(s)
				if err != nil {
					return err
				}
				x.vals[k] = out
				continue
			}
			if err := transformAIKeys(val, fn); err != nil {
				return err
			}
		}
	case []any:
		for _, e := range x {
			if err := transformAIKeys(e, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

// sealAIKeys 写盘前加密 apiKey；已带 enc:v1: 前缀的不重复加密。box 为 nil 时不做任何事。
func sealAIKeys(box *secretBox, root any) error {
	if box == nil {
		return nil
	}
	return transformAIKeys(root, func(s string) (string, error) {
		if strings.HasPrefix(s, sealedPrefix) {
			return s, nil
		}
		return box.Seal([]byte(s), aiKeyAAD)
	})
}

// openAIKeys 读盘后解密 apiKey；无前缀的旧明文原样保留（兼容迁移）；解不开返回脱敏错误。box 为 nil 时不做任何事。
func openAIKeys(box *secretBox, root any) error {
	if box == nil {
		return nil
	}
	return transformAIKeys(root, func(s string) (string, error) {
		if !strings.HasPrefix(s, sealedPrefix) {
			return s, nil
		}
		plain, err := box.Open(s, aiKeyAAD)
		if err != nil {
			return "", errAIKeyUnseal
		}
		return string(plain), nil
	})
}
