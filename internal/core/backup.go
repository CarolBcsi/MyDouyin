package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"time"
	"unicode/utf8"

	"douyin/internal/davsync"
	"douyin/internal/dy"
)

// Use the desktop v1 envelope, but never overwrite the desktop's more extensive WebDAV backup.
const androidSettingsName = "mydouyin-android-settings.json"

type settingsBackup struct {
	Format     string         `json:"format"`
	Version    int            `json:"version"`
	ExportedAt time.Time      `json:"exportedAt"`
	Platform   string         `json:"platform"`
	AppVersion string         `json:"appVersion"`
	Settings   map[string]any `json:"settings"`
}

// The desktop reads and writes these files too, and means other things by two of
// the settings: danmakuSize is its font size, where 18 is this one's 1, and
// Bilibili in hiddenModes is "bilibili".
const (
	desktopDanmakuSize = 18
	desktopBili        = "bilibili"
)

func desktopModes(modes []Mode) []Mode {
	out := append([]Mode{}, modes...)
	for i, m := range out {
		if m == ModeBili {
			out[i] = desktopBili
		}
	}
	return out
}

// fromDesktop turns the values of a file into this device's.
func fromDesktop(settings map[string]any) {
	if size, ok := settings["danmakuSize"].(float64); ok {
		settings["danmakuSize"] = size / desktopDanmakuSize
	}
	if modes, ok := settings["hiddenModes"].([]any); ok {
		for i, m := range modes {
			if m == desktopBili {
				modes[i] = ModeBili
			}
		}
	}
}

// This list also limits imports. Network configuration (including passwords in URLs),
// device capabilities and any future credentials stay on the device.
func portableSettings(s Settings) map[string]any {
	return map[string]any{
		"theme": s.Theme, "defaultSpeed": s.DefaultSpeed, "defaultMode": s.DefaultMode,
		"hiddenModes": desktopModes(s.HiddenModes), "newModesDisabled": s.NewModesDisabled,
		"hiddenDouyinChannels": append([]string{}, s.HiddenDouyinChannels...), "hiddenDouyinPickTabs": append([]int{}, s.HiddenDouyinPickTabs...),
		"douyinFilter":  DouyinFilter{BlockedAuthors: append([]dy.BlockedAuthor{}, s.DouyinFilter.BlockedAuthors...)},
		"hideDouyinHot": s.HideDouyinHot, "hideTvboxDisk": s.HideTVBoxDisk,
		"skipLive": s.SkipLive, "autoNext": s.AutoNext, "skipIntroOutro": s.SkipIntroOutro,
		"danmaku": s.Danmaku, "danmakuDensity": s.DanmakuDensity, "danmakuSize": s.DanmakuSize * desktopDanmakuSize,
		"danmakuOpacity": s.DanmakuOpacity, "danmakuArea": s.DanmakuArea, "danmakuLines": s.DanmakuLines,
		"danmakuBlock": append([]string{}, s.DanmakuBlock...), "subtitles": s.Subtitles,
		"subtitleBilingual": s.SubtitleBilingual, "subtitleSize": s.SubtitleSize, "oledBlack": s.OLEDBlack,
		"shortVideoScale": s.ShortVideoScale, "loudnessNorm": s.LoudnessNorm, "tiktokRegion": s.TikTokRegion,
		"preferredQuality": s.PreferredQuality, "douyinLiveQuality": s.DouyinLiveQuality,
		"hongguoResolution": s.HongguoResolution, "youtubeQuality": s.YouTubeQuality, "biliAudioQuality": s.BiliAudioQuality,
		"tapToPause": s.TapToPause, "doubleTapLike": s.DoubleTapLike, "doubleTapSeek": s.DoubleTapSeek,
		"backgroundPlayback": s.BackgroundPlayback, "incognito": s.Incognito, "refreshOnEnter": s.RefreshOnEnter,
		"biliSponsor": s.BiliSponsor,
	}
}

func (c *Core) settingsFile(r *http.Request) ([]byte, error) {
	var in struct {
		Theme string `json:"theme"`
	}
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	s := c.env.settings.Get()
	switch in.Theme {
	case "system", "dark", "light":
		s.Theme = in.Theme
	default:
		return nil, errBadRequest("未知主题")
	}
	return json.MarshalIndent(settingsBackup{
		Format: "mydouyin-settings", Version: 1, ExportedAt: time.Now().UTC(),
		Platform: runtime.GOOS + "/" + runtime.GOARCH, AppVersion: c.cfg.AppVersion,
		Settings: portableSettings(s),
	}, "", "  ")
}

func (c *Core) restoreSettingsFile(data []byte) (Settings, error) {
	var file settingsBackup
	if len(data) > maxBody || !utf8.Valid(data) || json.Unmarshal(data, &file) != nil ||
		file.Format != "mydouyin-settings" || file.Version != 1 || file.Settings == nil {
		return Settings{}, errBadRequest("设置备份格式或版本不支持，未修改设置")
	}
	allowed := portableSettings(Settings{})
	for k, v := range file.Settings {
		if _, ok := allowed[k]; !ok {
			delete(file.Settings, k)
			continue
		}
		if v == nil {
			return Settings{}, errBadRequest("设置备份已损坏")
		}
	}
	if theme, ok := file.Settings["theme"]; ok && theme != "dark" && theme != "light" && theme != "system" {
		return Settings{}, errBadRequest("未知主题")
	}
	fromDesktop(file.Settings)
	patch, err := json.Marshal(file.Settings)
	if err != nil {
		return Settings{}, err
	}
	cur, err := c.applySettings(patch)
	if _, ok := file.Settings["theme"]; !ok {
		// Android stores its actual theme separately. A partial backup leaves it alone.
		cur.Theme = ""
	}
	return cur, err
}

func (c *Core) exportSettings(r *http.Request) (any, error) {
	data, err := c.settingsFile(r)
	return string(data), err
}

func (c *Core) importSettings(r *http.Request) (any, error) {
	var in struct {
		Data string `json:"data"`
	}
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	return c.restoreSettingsFile([]byte(in.Data))
}

func (c *Core) webdavSettingsUpload(r *http.Request) (any, error) {
	data, err := c.settingsFile(r)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(r.Context(), webdavTimeout)
	defer cancel()
	dav := c.loadWebDAV().client()
	dir, err := dav.Collection(ctx, true)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, dav.Put(ctx, dir.JoinPath(androidSettingsName), data)
}

func (c *Core) webdavSettingsRestore(r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), webdavTimeout)
	defer cancel()
	dav := c.loadWebDAV().client()
	dir, err := dav.Collection(ctx, false)
	if err != nil {
		return nil, err
	}
	data, ok, err := dav.GetOptional(ctx, dir.JoinPath(androidSettingsName), maxBody)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errBadRequest("云端还没有安卓设置备份")
	}
	c.profileMu.RLock()
	defer c.profileMu.RUnlock()
	return c.restoreSettingsFile(data)
}

func (c *Core) exportSessions(r *http.Request) (any, error) {
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeBody(r, &in); err != nil {
		return nil, err
	}
	files := c.accountFiles()
	if len(files) == 0 {
		return nil, errBadRequest("没有可导出的登录会话")
	}
	items := []davsync.SessionVaultPlatform{{ID: "android", Name: "安卓登录账号", Files: files}}
	data, err := davsync.SealSessionVault(items, in.Password, time.Now(), c.cfg.AppVersion)
	if len(data) > davsync.SessionVaultMaxBytes {
		return nil, errBadRequest("登录会话文件过大")
	}
	return string(data), err
}

func (c *Core) importSessions(r *http.Request) (any, error) {
	var in struct {
		Password string `json:"password"`
		Data     string `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, davsync.SessionVaultMaxBytes+maxBody)).Decode(&in); err != nil {
		return nil, errBadRequest("加密会话文件格式不对或过大")
	}
	payload, err := davsync.OpenSessionVault([]byte(in.Data), in.Password)
	if err != nil {
		return nil, err
	}
	var files []davsync.File
	for _, item := range payload.Items {
		for _, f := range item.Files {
			if davsync.IsAccountPath(f.Path) {
				files = append(files, f)
			}
		}
	}
	if len(files) == 0 {
		return nil, errBadRequest("文件中没有安卓支持的登录会话")
	}
	return c.importFiles(files)
}
