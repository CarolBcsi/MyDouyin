package davsync

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"time"
)

// Local .mydouyin-sessions files group logins by platform. The WebDAV account file has a separate envelope.
const (
	SessionVaultFormat     = "mydouyin-encrypted-sessions"
	SessionVaultVersion    = 1
	SessionVaultKDF        = "pbkdf2-sha256"
	SessionVaultIterations = 210_000
	SessionVaultMaxIter    = 10_000_000
	SessionVaultMinPass    = MinPassphrase
	SessionVaultMaxBytes   = 32 << 20
	SessionVaultTVPanPath  = "Douyin/tvbox/pan-cookies.json"
)

type SessionVaultEnvelope struct {
	Format     string    `json:"format"`
	Version    int       `json:"version"`
	KDF        string    `json:"kdf"`
	Iterations int       `json:"iterations"`
	Salt       []byte    `json:"salt"`
	Nonce      []byte    `json:"nonce"`
	Ciphertext []byte    `json:"ciphertext"`
	ExportedAt time.Time `json:"exportedAt"`
	AppVersion string    `json:"appVersion"`
}

func (e SessionVaultEnvelope) aad() []byte {
	return fmt.Appendf(nil, "%s/%d/%s/%d", e.Format, e.Version, e.KDF, e.Iterations)
}

type SessionVaultPlatform struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Files []File `json:"files"`
}

type SessionVaultPayload struct {
	ExportedAt time.Time              `json:"exportedAt"`
	Platform   string                 `json:"platform"`
	AppVersion string                 `json:"appVersion"`
	Items      []SessionVaultPlatform `json:"items"`
}

func IsSessionVaultAllowedPath(rel string) bool {
	return IsAccountPath(rel) || rel == SessionVaultTVPanPath
}

func filterSessionVaultItems(items []SessionVaultPlatform) []SessionVaultPlatform {
	out := make([]SessionVaultPlatform, 0, len(items))
	for _, it := range items {
		var files []File
		for _, f := range it.Files {
			if IsSessionVaultAllowedPath(f.Path) && len(bytes.TrimSpace(f.Data)) > 0 {
				files = append(files, File{Path: f.Path, Data: append([]byte(nil), f.Data...)})
			}
		}
		if len(files) > 0 {
			out = append(out, SessionVaultPlatform{ID: it.ID, Name: it.Name, Files: files})
		}
	}
	return out
}

func SealSessionVault(items []SessionVaultPlatform, password string, now time.Time, appVersion string) ([]byte, error) {
	if len([]rune(password)) < SessionVaultMinPass {
		return nil, fmt.Errorf("加密密码至少需要 %d 位字符", SessionVaultMinPass)
	}
	clean := filterSessionVaultItems(items)
	if len(clean) == 0 {
		return nil, errors.New("请至少选择一个平台")
	}
	nowUTC := now.UTC()
	plain, _ := json.Marshal(SessionVaultPayload{
		ExportedAt: nowUTC, Platform: runtime.GOOS + "/" + runtime.GOARCH, AppVersion: appVersion, Items: clean,
	})
	env := SessionVaultEnvelope{
		Format: SessionVaultFormat, Version: SessionVaultVersion, KDF: SessionVaultKDF,
		Iterations: SessionVaultIterations, Salt: make([]byte, 32), ExportedAt: nowUTC, AppVersion: appVersion,
	}
	rand.Read(env.Salt)
	aead, err := gcm(password, env.Salt, env.Iterations)
	if err != nil {
		return nil, err
	}
	env.Nonce = make([]byte, aead.NonceSize())
	rand.Read(env.Nonce)
	env.Ciphertext = aead.Seal(nil, env.Nonce, plain, env.aad())
	return json.MarshalIndent(env, "", "  ")
}
func OpenSessionVault(raw []byte, password string) (SessionVaultPayload, error) {
	var env SessionVaultEnvelope
	if len(raw) == 0 || len(raw) > SessionVaultMaxBytes || json.Unmarshal(raw, &env) != nil || env.Format != SessionVaultFormat || env.Version < 1 {
		return SessionVaultPayload{}, errors.New("这不是有效的 MyDouyin 加密登录会话文件")
	}
	if env.Version > SessionVaultVersion || env.KDF != SessionVaultKDF {
		return SessionVaultPayload{}, errors.New("该加密会话来自更新版本的 MyDouyin，请先更新再导入")
	}
	if password == "" {
		return SessionVaultPayload{}, errors.New("请输入解密密码")
	}
	corruptErr := errors.New("加密会话文件已损坏，未修改本地登录状态")
	if env.Iterations < 1 || env.Iterations > SessionVaultMaxIter || len(env.Salt) < 16 || len(env.Ciphertext) == 0 {
		return SessionVaultPayload{}, corruptErr
	}
	aead, err := gcm(password, env.Salt, env.Iterations)
	if err != nil || len(env.Nonce) != aead.NonceSize() {
		return SessionVaultPayload{}, corruptErr
	}
	plain, err := aead.Open(nil, env.Nonce, env.Ciphertext, env.aad())
	if err != nil {
		return SessionVaultPayload{}, errors.New("密码错误或备份文件已损坏，未修改本地登录状态")
	}
	var payload SessionVaultPayload
	if json.Unmarshal(plain, &payload) != nil {
		return SessionVaultPayload{}, corruptErr
	}
	if payload.Items = filterSessionVaultItems(payload.Items); len(payload.Items) == 0 {
		return SessionVaultPayload{}, errors.New("该加密会话文件中不包含有效的登录会话")
	}
	return payload, nil
}
