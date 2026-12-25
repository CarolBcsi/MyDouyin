package companiond

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"douyin/internal/netproxy"
)

const (
	defaultTikTokRegion = "US"
	defaultTTSProvider  = "openai"
	clearSecretSentinel = "__clear__"
)

// TTSSettingsView is the public JSON view of OpenAI-compatible TTS settings.
// The raw API key is never returned by GET /admin/api/settings.
type TTSSettingsView struct {
	Provider  string `json:"provider"`
	APIURL    string `json:"apiUrl"`
	APIKeySet bool   `json:"apiKeySet"`
	Model     string `json:"model"`
	Voice     string `json:"voice"`
}

// SettingsView is the JSON payload returned by GET and PUT /admin/api/settings.
type SettingsView struct {
	ServerName   string          `json:"serverName"`
	ProxyURL     string          `json:"proxyUrl"`
	TikTokRegion string          `json:"tiktokRegion"`
	DanmakuBlock []string        `json:"danmakuBlock"`
	TTS          TTSSettingsView `json:"tts"`
}

// TTSSettingsPatch is the optional TTS patch inside PUT /admin/api/settings.
type TTSSettingsPatch struct {
	Provider *string `json:"provider"`
	APIURL   *string `json:"apiUrl"`
	APIKey   *string `json:"apiKey"`
	Model    *string `json:"model"`
	Voice    *string `json:"voice"`
}

// SettingsPatch is the JSON request body accepted by PUT /admin/api/settings.
type SettingsPatch struct {
	ServerName   *string           `json:"serverName"`
	ProxyURL     *string           `json:"proxyUrl"`
	TikTokRegion *string           `json:"tiktokRegion"`
	DanmakuBlock *[]string         `json:"danmakuBlock"`
	TTS          *TTSSettingsPatch `json:"tts"`
}

type persistedTTS struct {
	Provider string `json:"provider"`
	APIURL   string `json:"apiUrl"`
	APIKey   string `json:"apiKey,omitempty"`
	Model    string `json:"model"`
	Voice    string `json:"voice"`
}

type persistedFQTTSMirror struct {
	Provider      string `json:"provider,omitempty"`
	OpenAIBaseURL string `json:"openAIBaseURL,omitempty"`
	OpenAIModel   string `json:"openAIModel,omitempty"`
	OpenAIVoice   string `json:"openAIVoice,omitempty"`
}

type settingsState struct {
	ServerName   string
	ProxyURL     string
	TikTokRegion string
	DanmakuBlock []string
	TTS          persistedTTS
}

type settingsStore struct {
	path        string
	defaultName string
	mu          sync.RWMutex
	cur         settingsState
	extra       map[string]json.RawMessage
}

func openSettingsStore(path, defaultServerName string) (*settingsStore, error) {
	st := &settingsStore{
		path:        path,
		defaultName: strings.TrimSpace(defaultServerName),
		cur: settingsState{
			ServerName:   strings.TrimSpace(defaultServerName),
			TikTokRegion: defaultTikTokRegion,
			DanmakuBlock: []string{},
			TTS:          persistedTTS{Provider: defaultTTSProvider},
		},
		extra: map[string]json.RawMessage{},
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return st, nil
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return st, nil
	}
	var disk struct {
		ServerName   string                `json:"serverName"`
		ProxyURL     string                `json:"proxyUrl"`
		TikTokRegion string                `json:"tiktokRegion"`
		DanmakuBlock []string              `json:"danmakuBlock"`
		TTS          *persistedTTS         `json:"tts"`
		FQTTS        *persistedFQTTSMirror `json:"fqTTS"`
	}
	_ = json.Unmarshal(raw, &disk)

	if v := strings.TrimSpace(disk.ServerName); v != "" {
		st.cur.ServerName = v
	}
	if v := strings.TrimSpace(disk.ProxyURL); v != "" {
		if _, perr := netproxy.Parse(v); perr == nil {
			st.cur.ProxyURL = v
		}
	}
	if v := strings.ToUpper(strings.TrimSpace(disk.TikTokRegion)); v != "" {
		st.cur.TikTokRegion = v
	}
	st.cur.DanmakuBlock = cleanStringList(disk.DanmakuBlock)
	if disk.TTS != nil {
		st.cur.TTS = normalizePersistedTTS(*disk.TTS)
	} else if disk.FQTTS != nil {
		st.cur.TTS = normalizePersistedTTS(persistedTTS{
			Provider: disk.FQTTS.Provider,
			APIURL:   disk.FQTTS.OpenAIBaseURL,
			Model:    disk.FQTTS.OpenAIModel,
			Voice:    disk.FQTTS.OpenAIVoice,
		})
	}
	delete(all, "serverName")
	delete(all, "proxyUrl")
	delete(all, "tiktokRegion")
	delete(all, "danmakuBlock")
	delete(all, "tts")
	delete(all, "fqTTS")
	st.extra = all
	return st, nil
}

func normalizePersistedTTS(in persistedTTS) persistedTTS {
	p := strings.ToLower(strings.TrimSpace(in.Provider))
	if p == "" {
		p = defaultTTSProvider
	}
	return persistedTTS{
		Provider: p,
		APIURL:   strings.TrimSpace(in.APIURL),
		APIKey:   strings.TrimSpace(in.APIKey),
		Model:    strings.TrimSpace(in.Model),
		Voice:    strings.TrimSpace(in.Voice),
	}
}

func cleanStringList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, s := range in {
		v := strings.TrimSpace(s)
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func (st *settingsStore) View() SettingsView {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return stateToView(st.cur)
}

func (st *settingsStore) ServerName() string {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.cur.ServerName
}

func (st *settingsStore) ProxyURL() string {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.cur.ProxyURL
}

func stateToView(s settingsState) SettingsView {
	blocks := append([]string{}, s.DanmakuBlock...)
	if blocks == nil {
		blocks = []string{}
	}
	prov := s.TTS.Provider
	if prov == "" {
		prov = defaultTTSProvider
	}
	return SettingsView{
		ServerName:   s.ServerName,
		ProxyURL:     s.ProxyURL,
		TikTokRegion: s.TikTokRegion,
		DanmakuBlock: blocks,
		TTS: TTSSettingsView{
			Provider:  prov,
			APIURL:    s.TTS.APIURL,
			APIKeySet: s.TTS.APIKey != "",
			Model:     s.TTS.Model,
			Voice:     s.TTS.Voice,
		},
	}
}

func (st *settingsStore) Apply(patch SettingsPatch) (SettingsView, string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()

	next := st.cur
	next.DanmakuBlock = append([]string{}, st.cur.DanmakuBlock...)

	if patch.ServerName != nil {
		name := strings.TrimSpace(*patch.ServerName)
		if name == "" {
			name = st.defaultName
		}
		next.ServerName = name
	}
	if patch.ProxyURL != nil {
		rawProxy := strings.TrimSpace(*patch.ProxyURL)
		if _, err := netproxy.Parse(rawProxy); err != nil {
			return SettingsView{}, "", err
		}
		next.ProxyURL = rawProxy
	}
	if patch.TikTokRegion != nil {
		reg := strings.ToUpper(strings.TrimSpace(*patch.TikTokRegion))
		if reg == "" {
			reg = defaultTikTokRegion
		}
		next.TikTokRegion = reg
	}
	if patch.DanmakuBlock != nil {
		next.DanmakuBlock = cleanStringList(*patch.DanmakuBlock)
	}
	if patch.TTS != nil {
		if patch.TTS.Provider != nil {
			p := strings.ToLower(strings.TrimSpace(*patch.TTS.Provider))
			if p == "" {
				p = defaultTTSProvider
			}
			next.TTS.Provider = p
		}
		if patch.TTS.APIURL != nil {
			next.TTS.APIURL = strings.TrimSpace(*patch.TTS.APIURL)
		}
		if patch.TTS.Model != nil {
			next.TTS.Model = strings.TrimSpace(*patch.TTS.Model)
		}
		if patch.TTS.Voice != nil {
			next.TTS.Voice = strings.TrimSpace(*patch.TTS.Voice)
		}
		if patch.TTS.APIKey != nil {
			k := strings.TrimSpace(*patch.TTS.APIKey)
			switch {
			case k == clearSecretSentinel:
				next.TTS.APIKey = ""
			case k != "":
				next.TTS.APIKey = k
			}
		}
	}
	next.TTS = normalizePersistedTTS(next.TTS)

	if err := st.writeLocked(next); err != nil {
		return SettingsView{}, "", err
	}
	st.cur = next
	return stateToView(next), next.ProxyURL, nil
}

func (st *settingsStore) writeLocked(s settingsState) error {
	if st.path == "" {
		return nil
	}
	doc := make(map[string]any, len(st.extra)+6)
	for k, v := range st.extra {
		doc[k] = v
	}
	blocks := s.DanmakuBlock
	if blocks == nil {
		blocks = []string{}
	}
	doc["serverName"] = s.ServerName
	doc["proxyUrl"] = s.ProxyURL
	doc["tiktokRegion"] = s.TikTokRegion
	doc["danmakuBlock"] = blocks
	doc["tts"] = s.TTS
	if s.TTS.APIURL != "" || s.TTS.Model != "" || s.TTS.Voice != "" {
		doc["fqTTS"] = persistedFQTTSMirror{
			Provider:      s.TTS.Provider,
			OpenAIBaseURL: s.TTS.APIURL,
			OpenAIModel:   s.TTS.Model,
			OpenAIVoice:   s.TTS.Voice,
		}
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic0600(st.path, raw)
}

var machineLocalSettingsKeys = []string{
	"adminToken",
	"adminAddr",
	"companionPort",
	"companionBind",
	"bindAddr",
	"proxyUrl",
	"companion",
	"mode",
	"downloadDir",
	"extPlayerPath",
	"fqSidecarUrl",
	"fqSidecarAllowRemote",
	"fqSidecarChapterPath",
	"hgSignerToken",
	"hgSourceReader",
	"pluginSoftDecode",
}

// ExportBackupSettings serializes settings.json while stripping machine-local
// network/token/path keys so backups stay portable across hosts.
func (st *settingsStore) ExportBackupSettings() (json.RawMessage, error) {
	st.mu.RLock()
	defer st.mu.RUnlock()

	doc := make(map[string]any, len(st.extra)+6)
	for k, v := range st.extra {
		doc[k] = v
	}
	blocks := st.cur.DanmakuBlock
	if blocks == nil {
		blocks = []string{}
	}
	doc["serverName"] = st.cur.ServerName
	doc["tiktokRegion"] = st.cur.TikTokRegion
	doc["danmakuBlock"] = blocks
	// Strip TTS API key in portable settings backups to match desktop keepLocal.
	safeTTS := st.cur.TTS
	safeTTS.APIKey = ""
	doc["tts"] = safeTTS
	if safeTTS.APIURL != "" || safeTTS.Model != "" || safeTTS.Voice != "" {
		doc["fqTTS"] = persistedFQTTSMirror{
			Provider:      safeTTS.Provider,
			OpenAIBaseURL: safeTTS.APIURL,
			OpenAIModel:   safeTTS.Model,
			OpenAIVoice:   safeTTS.Voice,
		}
	}
	for _, k := range machineLocalSettingsKeys {
		delete(doc, k)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(raw), nil
}

// MergeBackupSettings safely merges incoming backup settings while preserving
// machine-local bind addresses, admin tokens, proxyUrl, and existing secrets.
func (st *settingsStore) MergeBackupSettings(raw json.RawMessage) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return st.ProxyURL(), nil
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return "", errBadInput("备份中的 settings 格式无效：" + err.Error())
	}
	for _, k := range machineLocalSettingsKeys {
		delete(all, k)
	}

	var incoming struct {
		ServerName   string                `json:"serverName"`
		TikTokRegion string                `json:"tiktokRegion"`
		DanmakuBlock []string              `json:"danmakuBlock"`
		TTS          *persistedTTS         `json:"tts"`
		FQTTS        *persistedFQTTSMirror `json:"fqTTS"`
	}
	_ = json.Unmarshal(raw, &incoming)

	st.mu.Lock()
	defer st.mu.Unlock()

	next := st.cur
	next.DanmakuBlock = cleanStringList(append(append([]string{}, st.cur.DanmakuBlock...), incoming.DanmakuBlock...))
	if v := strings.TrimSpace(incoming.ServerName); v != "" {
		next.ServerName = v
	}
	if v := strings.ToUpper(strings.TrimSpace(incoming.TikTokRegion)); v != "" {
		next.TikTokRegion = v
	}
	if incoming.TTS != nil {
		if p := strings.ToLower(strings.TrimSpace(incoming.TTS.Provider)); p != "" {
			next.TTS.Provider = p
		}
		if u := strings.TrimSpace(incoming.TTS.APIURL); u != "" {
			next.TTS.APIURL = u
		}
		if m := strings.TrimSpace(incoming.TTS.Model); m != "" {
			next.TTS.Model = m
		}
		if v := strings.TrimSpace(incoming.TTS.Voice); v != "" {
			next.TTS.Voice = v
		}
		if k := strings.TrimSpace(incoming.TTS.APIKey); k != "" && k != clearSecretSentinel {
			next.TTS.APIKey = k
		}
	} else if incoming.FQTTS != nil {
		if p := strings.ToLower(strings.TrimSpace(incoming.FQTTS.Provider)); p != "" {
			next.TTS.Provider = p
		}
		if u := strings.TrimSpace(incoming.FQTTS.OpenAIBaseURL); u != "" {
			next.TTS.APIURL = u
		}
		if m := strings.TrimSpace(incoming.FQTTS.OpenAIModel); m != "" {
			next.TTS.Model = m
		}
		if v := strings.TrimSpace(incoming.FQTTS.OpenAIVoice); v != "" {
			next.TTS.Voice = v
		}
	}
	next.TTS = normalizePersistedTTS(next.TTS)

	delete(all, "serverName")
	delete(all, "tiktokRegion")
	delete(all, "danmakuBlock")
	delete(all, "tts")
	delete(all, "fqTTS")

	nextExtra := make(map[string]json.RawMessage, len(st.extra)+len(all))
	for k, v := range st.extra {
		nextExtra[k] = v
	}
	for k, v := range all {
		nextExtra[k] = v
	}
	prevExtra := st.extra
	st.extra = nextExtra
	if err := st.writeLocked(next); err != nil {
		st.extra = prevExtra
		return "", err
	}
	st.cur = next
	return next.ProxyURL, nil
}

func writeAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
