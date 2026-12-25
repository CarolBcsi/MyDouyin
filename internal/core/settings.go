package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"douyin/internal/bili"
	"douyin/internal/dy"
)

// Short-video display scale modes for touch/mobile playback (Settings.ShortVideoScale).
const (
	VideoScaleFitCenter   = "fit_center"
	VideoScaleFitTop      = "fit_top"
	VideoScaleCropZoom    = "crop_zoom"
	VideoScaleStretchFill = "stretch_fill"
)

func validShortVideoScale(v string) bool {
	switch v {
	case VideoScaleFitCenter, VideoScaleFitTop, VideoScaleCropZoom, VideoScaleStretchFill:
		return true
	default:
		return false
	}
}

// Which tap pauses touch playback (Settings.TapToPause); the other tap toggles the controls.
const (
	TapToPauseDouble = "double"
	TapToPauseSingle = "single"
)

func validTapToPause(v string) bool { return v == TapToPauseDouble || v == TapToPauseSingle }

// normalizeMarketSources trims, de-duplicates and keeps only http(s) plugin
// market index URLs. An empty result is nil so the JSON field disappears.
func normalizeMarketSources(in []string) []string {
	var out []string
	for _, raw := range in {
		u := strings.TrimSpace(raw)
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			continue
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// Keep in sync with PlaybackController.SPEEDS on Android.
var playbackSpeeds = []float64{0.5, 0.75, 1, 1.25, 1.5, 2, 2.5, 3}

// youtubeQualities are the heights YouTubeQuality takes, 0 for 自动, as the
// desktop's 固定画质 offers them (#128).
var youtubeQualities = []int{0, 2160, 1440, 1080, 720, 480, 360, 240, 144}

// maxDanmakuLines bounds Settings.DanmakuLines; the TV offers 2 to 6 (#748).
const maxDanmakuLines = 12

// Settings are the TV's own (GET/PUT /api/v1/settings).
type Settings struct {
	Theme             string   `json:"theme"` // dark oled
	ProxyURL          string   `json:"proxyUrl"`
	TVBoxUseProxy     bool     `json:"tvboxUseProxy"`
	TVBoxLocalT3      bool     `json:"tvboxLocalT3"`
	SkipLive          bool     `json:"skipLive"`
	AutoNext          bool     `json:"autoNext"`
	Danmaku           bool     `json:"danmaku"`
	DanmakuDensity    float64  `json:"danmakuDensity"` // 0..1 share of comments shown
	DanmakuSize       float64  `json:"danmakuSize"`    // scale, 1 standard
	DanmakuOpacity    float64  `json:"danmakuOpacity"`
	DanmakuArea       float64  `json:"danmakuArea"`  // share of the screen's height from the top
	DanmakuLines      int      `json:"danmakuLines"` // most rows within the area; 0 fills it
	DanmakuBlock      []string `json:"danmakuBlock"`
	Subtitles         bool     `json:"subtitles"`
	SubtitleBilingual bool     `json:"subtitleBilingual"`
	SubtitleSize      float64  `json:"subtitleSize"`
	OLEDBlack         bool     `json:"oledBlack"`       // pure black instead of the blurred ambience beside 9:16
	ShortVideoScale   string   `json:"shortVideoScale"` // fit_center | fit_top | crop_zoom | stretch_fill
	SkipIntroOutro    bool     `json:"skipIntroOutro"`
	LoudnessNorm      bool     `json:"loudnessNorm"`
	DefaultSpeed      float64  `json:"defaultSpeed"`
	TikTokRegion      string   `json:"tiktokRegion"`
	DefaultMode       Mode     `json:"defaultMode"`
	// PreferredQuality is the definition (a qualityRank name, or 最高画质) a
	// Douyin or TikTok video plays in unless picked in the player; empty is 智能.
	// TVBox lines, 人人视频 and live rooms have qualities of their own.
	PreferredQuality string `json:"preferredQuality"`
	// DouyinLiveQuality is the stream (a liveQualityRanks name, or 最高画质) a
	// Douyin live room plays unless picked in the player; empty is 智能 (#835).
	DouyinLiveQuality string `json:"douyinLiveQuality"`
	HongguoResolution int    `json:"hongguoResolution"`
	// YouTubeQuality is the height a YouTube video starts at unless picked in
	// the player, or the highest below it the video has; 0 is 自动 (#758).
	YouTubeQuality int `json:"youtubeQuality"`
	// YouTubeSignedPlay has YouTube videos played as the account where that
	// spares them an ad's wait, as Premium does (#1349). Off, the login plays
	// only what YouTube wants a sign-in for.
	YouTubeSignedPlay bool   `json:"youtubeSignedPlay"`
	BiliAudioQuality  string `json:"biliAudioQuality"`
	// HiddenModes lists platforms the user chose to hide; at least one mode in
	// AllModes always remains visible.
	HiddenModes []Mode `json:"hiddenModes,omitempty"`
	// NewModesDisabled hides newly added modes (not yet in KnownModes) by
	// default when upgrading to a version that adds new platforms.
	NewModesDisabled bool `json:"newModesDisabled,omitempty"`
	// KnownModes tracks which modes this installation has already seen.
	KnownModes []Mode `json:"knownModes,omitempty"`
	// HiddenDouyinChannels are the 抖音 tabs, by dyChannels ID, left out of
	// its top bar; one always stays (#753). It took over hideDouyinPicks.
	HiddenDouyinChannels []string `json:"hiddenDouyinChannels,omitempty"`
	// HiddenDouyinPickTabs only affects the categories within 精选 (#790).
	HiddenDouyinPickTabs []int `json:"hiddenDouyinPickTabs,omitempty"`
	// SkipAds is 跳过广告带货 (#1373), off until turned on: 推荐 and App 推荐
	// leave out ads, as far as DouyinFilter says. Both have the desktop's names.
	SkipAds bool `json:"skipAds"`
	// DouyinFilter is the part of the desktop's douyinFilter this core applies (#1373).
	DouyinFilter DouyinFilter `json:"douyinFilter"`
	// HideDouyinHot leaves 热搜 out of 抖音's search (#753).
	HideDouyinHot bool `json:"hideDouyinHot,omitempty"`
	// HideTVBoxDisk leaves 网盘 out of MyTV's tabs for those who play no
	// drives (#1152); drives stay in 片源.
	HideTVBoxDisk bool `json:"hideTvboxDisk,omitempty"`
	// TapToPause is the phone player's pause tap: double | single.
	TapToPause string `json:"tapToPause"`
	// DoubleTapLike makes a double tap like a phone short video that has likes,
	// whatever TapToPause is (#988). Off, those videos follow TapToPause too (#1095).
	DoubleTapLike bool `json:"doubleTapLike"`
	// DoubleTapSeek makes a double tap at either side of a phone long video
	// seek 10 s. Off, the sides tap like the middle, so a pause tap is never
	// taken for a seek (#1231).
	DoubleTapSeek bool `json:"doubleTapSeek"`
	// BackgroundPlayback keeps a phone video's sound playing after the app
	// leaves the screen, with a media notification.
	BackgroundPlayback bool `json:"backgroundPlayback"`
	// Incognito is 无痕模式 (#1151): plays leave no record, here or with the
	// sites, and 继续观看 / 观看记录 list nothing until it is off again.
	Incognito bool `json:"incognito"`
	// ReleaseSource is 更新线路, the host updates and plugins are asked of first:
	// one of netproxy.ReleaseSources, or "" for 自动 (#1200).
	ReleaseSource string `json:"releaseSource"`
	// PluginMarketURLs are plugin-market indexes merged over the official one,
	// under the desktop's name for them; the companion sync brings the desktop's.
	PluginMarketURLs []string `json:"pluginMarketURLs,omitempty"`
	// RefreshOnEnter has 抖音, 红果短剧 and TikTok load anew each time one is
	// switched to, instead of going on where it was left (#1154).
	RefreshOnEnter bool `json:"refreshOnEnter"`
	// BiliSponsor is B站空降助手 (#1140): Play asks BiliSponsorServer, a
	// SponsorBlock-compatible server for Bilibili, for the segments to skip,
	// as the desktop's fields of the same names do. bsbsb.top stopped in
	// 2026-12 (#1108), so there is no default server.
	BiliSponsor       bool   `json:"biliSponsor"`
	BiliSponsorServer string `json:"biliSponsorServer"`
}

// DouyinFilter is what 推荐 and App 推荐 leave out, under the desktop's names
// for it (dyFilter in internal/app).
type DouyinFilter struct {
	Commerce       bool               `json:"skipCommerce"` // 增强过滤: SkipAds leaves out 挂车带货 and 商单 too
	AdsInPicks     bool               `json:"adsInPicks"`   // SkipAds applies to 精选 as well
	BlockedAuthors []dy.BlockedAuthor `json:"blockedAuthors"`
	Keywords       []string           `json:"keywords"` // 屏蔽关键词 (#1479), in 精选 as well
}

func (f DouyinFilter) rejects(v dy.Video) bool {
	return v.HasKeyword(f.Keywords) || slices.ContainsFunc(f.BlockedAuthors, func(b dy.BlockedAuthor) bool { return b.Matches(v) })
}

var defaultSettings = Settings{
	Theme: "dark", AutoNext: true, Danmaku: true, DanmakuDensity: 1, DanmakuSize: 1,
	DanmakuOpacity: 0.85, DanmakuArea: 0.35, Subtitles: true, SubtitleBilingual: true,
	SubtitleSize: 1, ShortVideoScale: VideoScaleFitCenter, SkipIntroOutro: true, LoudnessNorm: true,
	DefaultSpeed: 1, DefaultMode: ModeTVBox, TikTokRegion: "US",
	TapToPause: TapToPauseDouble, DoubleTapLike: true, DoubleTapSeek: true, YouTubeSignedPlay: true,
}

// settingsStore keeps Settings in a file, written whole on each change.
// Its modes are reconciled once the core knows them all, plugins included:
// reconciling against the built-ins alone would forget every plugin the user
// has seen or hidden (#1149).
type settingsStore struct {
	path string
	mu   sync.Mutex
	s    Settings
	all  []Mode
}

func openSettings(path string) *settingsStore {
	st := &settingsStore{path: path, s: defaultSettings}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &st.s) // a damaged file leaves the defaults
		var legacy struct {
			HideDouyinPicks bool `json:"hideDouyinPicks"`
		}
		if json.Unmarshal(b, &legacy) == nil && legacy.HideDouyinPicks {
			st.s.HiddenDouyinChannels = append(st.s.HiddenDouyinChannels, "picks")
		}
	}
	st.s.HiddenDouyinChannels, _ = dyHiddenChannels(st.s.HiddenDouyinChannels)
	st.s.HiddenDouyinPickTabs, _ = dy.NormalizeHiddenTabs(st.s.HiddenDouyinPickTabs)
	if st.s.TikTokRegion == "" { // saved empty before it had a default
		st.s.TikTokRegion = defaultSettings.TikTokRegion
	}
	if !bili.ValidAudioTier(st.s.BiliAudioQuality) {
		st.s.BiliAudioQuality = bili.AudioTierHighest
	}
	if !validShortVideoScale(st.s.ShortVideoScale) {
		st.s.ShortVideoScale = defaultSettings.ShortVideoScale
	}
	if !validTapToPause(st.s.TapToPause) {
		st.s.TapToPause = defaultSettings.TapToPause
	}
	if !slices.Contains(playbackSpeeds, st.s.DefaultSpeed) {
		st.s.DefaultSpeed = defaultSettings.DefaultSpeed
	}
	if !slices.Contains(youtubeQualities, st.s.YouTubeQuality) {
		st.s.YouTubeQuality = 0
	}
	st.s.PluginMarketURLs = normalizeMarketSources(st.s.PluginMarketURLs)
	return st
}

func (st *settingsStore) updateAllModes(all []Mode) {
	if st == nil || len(all) == 0 {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.all = append([]Mode(nil), all...)
	reconcileModes(&st.s, st.all)
}

// installed shows m, a plugin the user just installed, and saves it as seen,
// so 新增平台默认隐藏 leaves it shown now and after a restart (#1149).
func (st *settingsStore) installed(m Mode, all []Mode) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.all = append([]Mode(nil), all...)
	next := cloneSettings(st.s)
	reconcileModes(&next, st.all)
	next.HiddenModes = slices.DeleteFunc(next.HiddenModes, func(h Mode) bool { return h == m })
	if err := st.write(next); err != nil {
		return err
	}
	st.s = next
	return nil
}

// reconcileModes normalizes HiddenModes, reconciles newly introduced modes
// against KnownModes / NewModesDisabled, and guarantees DefaultMode is visible.
func reconcileModes(s *Settings, all []Mode) {
	if len(all) == 0 {
		return
	}
	s.HiddenModes = dedupKnownModes(s.HiddenModes, all)
	if len(s.HiddenModes) >= len(all) {
		// Corrupted or hand-edited file hid everything: keep the first mode visible.
		s.HiddenModes = slices.DeleteFunc(s.HiddenModes, func(m Mode) bool { return m == all[0] })
	}
	known := dedupKnownModes(s.KnownModes, all)
	if len(known) == 0 {
		// Fresh install or upgrade from pre-#414: mark all current modes as seen
		// without hiding any existing platform.
		s.KnownModes = append([]Mode(nil), all...)
	} else {
		for _, m := range all {
			if slices.Contains(known, m) {
				continue
			}
			known = append(known, m)
			if s.NewModesDisabled && !slices.Contains(s.HiddenModes, m) && len(s.HiddenModes)+1 < len(all) {
				s.HiddenModes = append(s.HiddenModes, m)
			}
		}
		s.KnownModes = known
	}
	if s.DefaultMode == "" || !slices.Contains(all, s.DefaultMode) || slices.Contains(s.HiddenModes, s.DefaultMode) {
		s.DefaultMode = firstVisibleMode(all, s.HiddenModes)
	}
}

func dedupKnownModes(list, all []Mode) []Mode {
	if len(list) == 0 {
		return nil
	}
	out := make([]Mode, 0, len(list))
	for _, m := range list {
		if slices.Contains(all, m) && !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func firstVisibleMode(all, hidden []Mode) Mode {
	for _, m := range all {
		if !slices.Contains(hidden, m) {
			return m
		}
	}
	return all[0]
}

func cloneSettings(s Settings) Settings {
	s.DanmakuBlock = append([]string(nil), s.DanmakuBlock...)
	s.HiddenModes = append([]Mode(nil), s.HiddenModes...)
	s.KnownModes = append([]Mode(nil), s.KnownModes...)
	s.HiddenDouyinChannels = append([]string(nil), s.HiddenDouyinChannels...)
	s.HiddenDouyinPickTabs = slices.Clone(s.HiddenDouyinPickTabs)
	s.PluginMarketURLs = slices.Clone(s.PluginMarketURLs)
	s.DouyinFilter.BlockedAuthors = append([]dy.BlockedAuthor{}, s.DouyinFilter.BlockedAuthors...)
	s.DouyinFilter.Keywords = append([]string{}, s.DouyinFilter.Keywords...)
	return s
}

func (st *settingsStore) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return cloneSettings(st.s)
}

// Patch applies the fields patch names over the current settings, saves,
// and returns the old and new.
func (st *settingsStore) Patch(patch []byte) (old, cur Settings, err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	all := st.all
	if len(all) == 0 {
		all = AllModes
	}
	old = cloneSettings(st.s)
	next := cloneSettings(st.s)
	if err := json.Unmarshal(patch, &next); err != nil {
		return old, old, errBadRequest("设置格式不对：" + err.Error())
	}
	next.PluginMarketURLs = normalizeMarketSources(next.PluginMarketURLs)
	// douyinFilter is taken whole: the desktop leaves out of it what is off or
	// empty, which over the old one would stay on, and an author's missing uid
	// would be the one of the entry decoded over.
	var whole struct {
		DouyinFilter *DouyinFilter `json:"douyinFilter"`
	}
	if json.Unmarshal(patch, &whole) == nil && whole.DouyinFilter != nil {
		next.DouyinFilter = *whole.DouyinFilter
		next.DouyinFilter.Keywords = dy.CleanKeywords(next.DouyinFilter.Keywords)
	}
	if next.DefaultMode != "" {
		if _, ok := parseModeIn(string(next.DefaultMode), all); !ok {
			return old, old, errBadRequest("未知模式：" + string(next.DefaultMode))
		}
	}
	if _, ok := qualityRank[next.PreferredQuality]; next.PreferredQuality != "" && next.PreferredQuality != bestQuality && !ok {
		return old, old, errBadRequest("未知分辨率：" + next.PreferredQuality)
	}
	if _, ok := liveQualityRanks[next.DouyinLiveQuality]; next.DouyinLiveQuality != "" && next.DouyinLiveQuality != bestQuality && !ok {
		return old, old, errBadRequest("未知直播清晰度：" + next.DouyinLiveQuality)
	}
	switch next.HongguoResolution {
	case 0, 360, 480, 540, 720, 1080:
	default:
		return old, old, errBadRequest("未知红果分辨率")
	}
	if next.DanmakuLines < 0 || next.DanmakuLines > maxDanmakuLines {
		return old, old, errBadRequest("弹幕行数超出范围")
	}
	if !slices.Contains(youtubeQualities, next.YouTubeQuality) {
		return old, old, errBadRequest("未知 YouTube 画质")
	}
	if !bili.ValidAudioTier(next.BiliAudioQuality) {
		return old, old, errBadRequest("未知 B 站音质：" + next.BiliAudioQuality)
	}
	next.BiliSponsorServer = strings.TrimSpace(next.BiliSponsorServer)
	if next.BiliSponsorServer != "" {
		if err := bili.CheckSponsorServer(next.BiliSponsorServer); err != nil {
			return old, old, errBadRequest(err.Error())
		}
	}
	if next.DefaultSpeed == 0 {
		next.DefaultSpeed = defaultSettings.DefaultSpeed
	} else if !slices.Contains(playbackSpeeds, next.DefaultSpeed) {
		return old, old, errBadRequest("未知播放倍速")
	}
	if next.ShortVideoScale == "" {
		next.ShortVideoScale = defaultSettings.ShortVideoScale
	} else if !validShortVideoScale(next.ShortVideoScale) {
		return old, old, errBadRequest("未知画面缩放模式：" + next.ShortVideoScale)
	}
	if next.TapToPause == "" {
		next.TapToPause = defaultSettings.TapToPause
	} else if !validTapToPause(next.TapToPause) {
		return old, old, errBadRequest("未知暂停手势：" + next.TapToPause)
	}
	hiddenDY, err := dyHiddenChannels(next.HiddenDouyinChannels)
	if err != nil {
		return old, old, err
	}
	next.HiddenDouyinChannels = hiddenDY
	next.HiddenDouyinPickTabs, err = dy.NormalizeHiddenTabs(next.HiddenDouyinPickTabs)
	if err != nil {
		return old, old, errBadRequest(err.Error())
	}
	if len(next.HiddenModes) > 0 {
		dedup := make([]Mode, 0, len(next.HiddenModes))
		for _, m := range next.HiddenModes {
			valid, ok := parseModeIn(string(m), all)
			if !ok {
				// A client that saves its whole settings may still hold a plugin
				// removed since; hiding what is gone changes nothing (#879).
				continue
			}
			if !slices.Contains(dedup, valid) {
				dedup = append(dedup, valid)
			}
		}
		if len(dedup) >= len(all) {
			return old, old, errBadRequest("至少保留一个启用的平台")
		}
		next.HiddenModes = dedup
		if len(dedup) == 0 {
			next.HiddenModes = nil
		}
	} else {
		next.HiddenModes = nil
	}
	known := dedupKnownModes(next.KnownModes, all)
	if len(known) == 0 {
		known = append([]Mode(nil), all...)
	}
	next.KnownModes = known
	if next.DefaultMode == "" || slices.Contains(next.HiddenModes, next.DefaultMode) {
		next.DefaultMode = firstVisibleMode(all, next.HiddenModes)
	}
	if err := st.write(next); err != nil {
		return old, old, err
	}
	st.s = next
	return old, cloneSettings(next), nil
}

func (st *settingsStore) write(s Settings) error {
	if st.path == "" {
		return nil
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(st.path, b)
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return nil
}
