package main

// 服务端主密钥（归知 2.0 / M1-A）：由宿主机环境变量 GUIZHI_MASTER_KEY（32 字节，hex 或 base64）注入，
// 用 AES-256-GCM 加解密落盘的敏感值，并作为备份仓库密钥的 keyProtector（对应桌面端的 Windows DPAPI）。
// 未配置主密钥时，服务端拒绝持久化明文外部密钥（API Key 等），见 server_channels.go 的 guardSecretWrite。
// 注意：本文件不得把主密钥或其派生值写进日志与错误信息。
// Server master key (env-injected, AES-256-GCM); never logged.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
)

// masterKeyEnv 是主密钥环境变量名。
const masterKeyEnv = "GUIZHI_MASTER_KEY"

// sealedPrefix 标记 secretBox 产出的密文字符串：enc:v1:<base64url(nonce||ciphertext)>。
const sealedPrefix = "enc:v1:"

var (
	errNoMasterKey  = errors.New("服务端未配置 " + masterKeyEnv + "，拒绝持久化明文密钥")
	errSealedFormat = errors.New("密文格式不合法")
)

// parseMasterKey 接受 64 位十六进制，或解码后恰为 32 字节的 base64（标准 / URL，带或不带填充）。
func parseMasterKey(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, errors.New(masterKeyEnv + " 为空")
	}
	if len(s) == 64 {
		if k, err := hex.DecodeString(s); err == nil {
			return k, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if k, err := enc.DecodeString(s); err == nil && len(k) == 32 {
			return k, nil
		}
	}
	return nil, errors.New(masterKeyEnv + " 必须是 32 字节的 hex（64 个字符）或 base64")
}

// secretBox 用主密钥做 AES-256-GCM；零值不可用，经 newSecretBox 创建。
type secretBox struct {
	key  []byte
	aead cipher.AEAD
}

// newSecretBox 在 master 为空时返回 (nil, nil)：调用方据此判断“未配置主密钥”。
func newSecretBox(master string) (*secretBox, error) {
	if strings.TrimSpace(master) == "" {
		return nil, nil
	}
	key, err := parseMasterKey(master)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &secretBox{key: key, aead: aead}, nil
}

// Seal 加密 plain；aad 把密文绑定到用途（如 "backup-key"），换用途解不开。
func (b *secretBox) Seal(plain []byte, aad string) (string, error) {
	if b == nil {
		return "", errNoMasterKey
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := b.aead.Seal(nonce, nonce, plain, []byte(aad))
	return sealedPrefix + base64.RawURLEncoding.EncodeToString(out), nil
}

// Open 解密 Seal 的产物；任何格式或认证失败都只返回通用错误，不回显内容。
func (b *secretBox) Open(sealed, aad string) ([]byte, error) {
	if b == nil {
		return nil, errNoMasterKey
	}
	body, ok := strings.CutPrefix(sealed, sealedPrefix)
	if !ok {
		return nil, errSealedFormat
	}
	raw, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || len(raw) < b.aead.NonceSize()+b.aead.Overhead() {
		return nil, errSealedFormat
	}
	n := b.aead.NonceSize()
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], []byte(aad))
	if err != nil {
		return nil, errSealedFormat
	}
	return plain, nil
}

// subKey 由主密钥派生用途独立的子密钥（HMAC-SHA256），用于会话签名等，避免主密钥直接参与多种用途。
func (b *secretBox) subKey(label string) []byte {
	if b == nil {
		return nil
	}
	m := hmac.New(sha256.New, b.key)
	m.Write([]byte("guizhi/server/" + label))
	return m.Sum(nil)
}

// envKeyProtector 把 secretBox 适配成备份仓库的 keyProtector（桌面端对应 DPAPI 的 localStateProtector）。
type envKeyProtector struct{ box *secretBox }

func (p envKeyProtector) Backend() string { return "env-master-key" }
func (p envKeyProtector) Available() bool { return p.box != nil }

// Secure：主密钥由宿主机 0600 的 .env 注入，等价于系统密钥环的一档保护，因此在配置后视为安全。
func (p envKeyProtector) Secure() bool { return p.box != nil }

func (p envKeyProtector) Wrap(key []byte) ([]byte, error) {
	s, err := p.box.Seal([]byte(base64.StdEncoding.EncodeToString(key)), "backup-repository-key")
	if err != nil {
		return nil, err
	}
	return []byte(s), nil
}

func (p envKeyProtector) Unwrap(wrapped []byte) ([]byte, error) {
	plain, err := p.box.Open(string(wrapped), "backup-repository-key")
	if err != nil {
		return nil, errors.New("无法解锁备份仓库")
	}
	key, err := base64.StdEncoding.DecodeString(string(plain))
	if err != nil || len(key) != keyBytes {
		return nil, errors.New("无法解锁备份仓库")
	}
	return key, nil
}

// newServerKeyProtector 返回服务端使用的 keyProtector；未配置主密钥时为 nil（自动完整备份保持暂停，只能用恢复口令）。
func newServerKeyProtector(box *secretBox) keyProtector {
	if box == nil {
		return nil
	}
	return envKeyProtector{box: box}
}
