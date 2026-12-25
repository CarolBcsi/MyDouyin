package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/text/language"

	"douyin/internal/media"
	"douyin/internal/plugin"
	"douyin/internal/tiktok"
)

const (
	pluginSubtitleMaxBytes     = 8 << 20
	pluginSubtitleFetchTimeout = 15 * time.Second
	pluginPlayProgressInterval = 12 * time.Second
	pluginPlayProgressTimeout  = 10 * time.Second
)

var reASSOverride = regexp.MustCompile(`\{[^}]*\}`)

func init() {
	entries := map[string]string{
		"已保存密钥（留空保持不变）":              "Saved secret (leave empty to keep)",
		"打开插件设置":                     "Open Plugin Settings",
		"请先完成插件配置":                   "Plugin setup required",
		"当前暂无可浏览内容，打开插件设置填写服务器地址或偏好后即可加载。": "Nothing to browse yet. Open Plugin Settings to configure the server or preferences.",
		"进度同步":                       "Progress sync",
		"已看":                         "Watched",
		"标记已看":                       "Mark as watched",
		"媒体库":                        "Library",
		"切换音轨":                       "Switch audio track",
		"正在切换音轨…":                    "Switching audio track…",
		"切换音轨失败：%s":                  "Failed to switch audio track: %s",
		"字幕：%s":                      "Subtitles: %s",
	}
	for zh, en := range entries {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}

// parsePluginSubtitle parses WebVTT, SRT, and ASS/SSA subtitle text into sorted cues.
func parsePluginSubtitle(raw, format string) []tiktok.SubtitleCue {
	s := strings.TrimPrefix(raw, "\uFEFF")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")

	fmtLow := strings.ToLower(strings.TrimSpace(format))
	if fmtLow == "ass" || fmtLow == "ssa" || looksLikeASS(s) {
		return parseASSSubtitles(s)
	}
	return tiktok.ParseWebVTT(s)
}

func looksLikeASS(s string) bool {
	if strings.Contains(s, "[Events]") || strings.Contains(s, "[Script Info]") {
		return true
	}
	for _, line := range strings.Split(s, "\n") {
		t := strings.TrimSpace(line)
		if len(t) >= 9 && strings.EqualFold(t[:9], "Dialogue:") {
			return true
		}
	}
	return false
}

func parseASSSubtitles(s string) []tiktok.SubtitleCue {
	startIdx, endIdx, textIdx := 1, 2, 9
	inEvents := false
	hasEventsHeader := strings.Contains(s, "[Events]")
	var cues []tiktok.SubtitleCue

	for _, rawLine := range strings.Split(s, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEvents = strings.EqualFold(line, "[Events]")
			continue
		}
		if hasEventsHeader && !inEvents {
			continue
		}
		if len(line) >= 7 && strings.EqualFold(line[:7], "Format:") {
			cols := strings.Split(line[7:], ",")
			for i, col := range cols {
				switch strings.ToLower(strings.TrimSpace(col)) {
				case "start":
					startIdx = i
				case "end":
					endIdx = i
				case "text":
					textIdx = i
				}
			}
			continue
		}
		if len(line) >= 9 && strings.EqualFold(line[:9], "Dialogue:") {
			needCols := max(textIdx, max(startIdx, endIdx)) + 1
			fields := strings.SplitN(strings.TrimSpace(line[9:]), ",", needCols)
			if len(fields) < needCols {
				continue
			}
			start, ok1 := parseASSTimestamp(fields[startIdx])
			end, ok2 := parseASSTimestamp(fields[endIdx])
			if !ok1 || !ok2 || end <= start {
				continue
			}
			text := cleanASSText(fields[textIdx])
			if text == "" {
				continue
			}
			cues = append(cues, tiktok.SubtitleCue{
				Start: start,
				End:   end,
				Text:  text,
			})
		}
	}
	sort.SliceStable(cues, func(a, b int) bool {
		if cues[a].Start != cues[b].Start {
			return cues[a].Start < cues[b].Start
		}
		return cues[a].End < cues[b].End
	})
	return cues
}

func cleanASSText(raw string) string {
	s := reASSOverride.ReplaceAllString(raw, "")
	s = strings.ReplaceAll(s, `\N`, "\n")
	s = strings.ReplaceAll(s, `\n`, "\n")
	s = strings.ReplaceAll(s, `\h`, " ")
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}

func (pl *pluginPlayer) resetTrackState() {
	if pl == nil {
		return
	}
	pl.subTracks = nil
	pl.subIdx = -1
	pl.subCues = nil
	pl.subLoadedURL = ""
	pl.subLoading = false
	pl.subGen++
	pl.mkvAudioTracks = nil
	pl.mkvAudioNum = 0
	pl.wantMKVAudioNum = 0
	pl.mkvSubTracks = nil
	pl.embedSubNum, pl.embedAway = 0, 0
	pl.embedSubAuto = false
	pl.subPicked = false
	pl.subPicture = subtitlePicture{}
	pl.audioTracks = nil
	pl.activeAudioID = ""
	pl.previewSpec = nil
	pl.previewFrames = nil
	pl.previewFramesDur = 0
	if pl.previewImg != nil {
		pl.previewImg.clear()
		pl.previewImg = nil
	}
	pl.lastProgressSentAt = time.Time{}
}

func (pl *pluginPlayer) trackProvider() tvTrackProvider {
	if pl == nil {
		return nil
	}
	if pl.pl.live != nil {
		return pl.pl.live
	}
	if prov, ok := pl.pl.vp.(tvTrackProvider); ok {
		return prov
	}
	return nil
}

func (pl *pluginPlayer) activeSubtitle(at time.Duration) string {
	if pl == nil || pl.subOff {
		return ""
	}
	if pl.embedSubNum != 0 {
		if prov := pl.trackProvider(); prov != nil {
			return prov.MKVSubtitleAt(pl.embedSubNum, at)
		}
		return ""
	}
	if pl.subIdx >= 0 && len(pl.subCues) > 0 {
		return tiktok.ActiveSubtitle(pl.subCues, at)
	}
	return ""
}

func (pl *pluginPlayer) hasAudioTracks() bool {
	if pl == nil || pl.isLive() {
		return false
	}
	return len(pl.mkvAudioTracks) > 1 || len(pl.audioTracks) > 1
}

func pluginSubtitleMatchesLang(tr plugin.SubtitleTrack, preferredLang string) bool {
	want, _ := tiktok.NormalizeSubtitleLang(preferredLang)
	wantLow := strings.ToLower(strings.TrimSpace(want))
	if wantLow == "" || wantLow == "und" {
		return false
	}
	trNorm, _ := tiktok.NormalizeSubtitleLang(tr.Lang)
	if strings.EqualFold(trNorm, want) {
		return true
	}
	combined := strings.ToLower(tr.Lang + " " + tr.Label)
	switch wantLow {
	case "zh-hans":
		return strings.Contains(combined, "zh-hans") || strings.Contains(combined, "chs") ||
			strings.Contains(combined, "简") || strings.Contains(combined, "chi") ||
			strings.Contains(combined, "zho") || strings.Contains(combined, "中文")
	case "zh-hant":
		return strings.Contains(combined, "zh-hant") || strings.Contains(combined, "cht") ||
			strings.Contains(combined, "繁")
	case "en":
		return strings.Contains(combined, "eng") || strings.Contains(combined, "english") ||
			strings.Contains(combined, "英")
	default:
		return strings.Contains(combined, wantLow)
	}
}

// pluginOwnsSubtitleDefault reports plugins (MyEmby, MyJellyfin) whose own
// 默认字幕语言 picks the subtitle: it marks that track Default, or none where
// the user wants none (#1363). For any other plugin pluginPickInitialSubtitle picks.
func pluginOwnsSubtitleDefault(p *pluginApp) bool {
	return p != nil && (p.id == "emby" || p.id == "jellyfin")
}

// pluginSubtitleLang is a track's language as its tag has it, "" if unknown,
// and for Chinese its script, Hans or Hant, where the tag or text tells.
func pluginSubtitleLang(tag, text string) (base, script string) {
	low := strings.ToLower(strings.TrimSpace(tag))
	switch low {
	case "chs", "sc":
		return "zh", "Hans"
	case "cht", "tc":
		return "zh", "Hant"
	case "cmn":
		low = "zh"
	}
	if t, err := language.Parse(low); err == nil && t != language.Und {
		b, _ := t.Base()
		base = b.String()
		if sc, _ := t.Script(); base == "zh" && strings.Contains(low, "-") {
			return base, sc.String()
		}
	}
	if base != "zh" {
		return base, ""
	}
	text = strings.ToLower(text)
	has := func(s string) bool { return strings.Contains(text, s) }
	switch hans, hant := has("简") || has("chs") || has("simplified"), has("繁") || has("cht") || has("traditional"); {
	case hans && !hant:
		script = "Hans"
	case hant && !hans:
		script = "Hant"
	}
	return base, script
}

// pluginFindEmbeddedSubtitle is the embedded track that stands in for tr: one
// of its language, rather text than pictures, and rather with its name, script
// and forced flag, 0 where there is none. A track of no known language goes by
// its name alone.
func pluginFindEmbeddedSubtitle(subs []media.SubtitleTrack, tr plugin.SubtitleTrack) uint64 {
	base, script := pluginSubtitleLang(tr.Lang, tr.Label)
	best, pick := -1, uint64(0)
	for _, s := range subs {
		sBase, sScript := pluginSubtitleLang(s.Language, s.Name+" "+s.Label)
		name := strings.ToLower(strings.TrimSpace(s.Name))
		named := name != "" && strings.Contains(strings.ToLower(tr.Label), name)
		if sBase != base || base == "" && !named || script != "" && sScript != "" && script != sScript {
			continue
		}
		score := 0
		if !s.Picture() {
			score += 8
		}
		if named {
			score += 4
		}
		if script == sScript {
			score += 2
		}
		if s.Forced == tr.Forced {
			score++
		}
		if score > best {
			best, pick = score, s.TrackNum
		}
	}
	return pick
}

// pluginFallBackToEmbedded shows the embedded track of the same language in
// place of an Emby/Jellyfin server track that loaded empty, as those of a .strm
// file do (#1363). The server track stays the one chosen, so a line without
// embedded tracks and back finds it again.
func pluginFallBackToEmbedded(p *pluginApp, pl *pluginPlayer) {
	if !pluginOwnsSubtitleDefault(p) || pl.embedSubNum != 0 || pl.subIdx < 0 || pl.subIdx >= len(pl.subTracks) || pl.subLoading || len(pl.subCues) > 0 {
		return
	}
	tr := pl.subTracks[pl.subIdx]
	if pl.subLoadedURL == "" || pl.subLoadedURL != strings.TrimSpace(tr.URL) {
		return // it failed to load: it may not be empty
	}
	pl.embedSubNum = pluginFindEmbeddedSubtitle(pl.mkvSubTracks, tr)
}

func pluginPickInitialSubtitle(tracks []plugin.SubtitleTrack, preferredLang string) int {
	if len(tracks) == 0 {
		return -1
	}
	langDef := -1
	langFirst := -1
	defIdx := -1
	for i, tr := range tracks {
		if strings.TrimSpace(tr.URL) == "" {
			continue
		}
		if tr.Default && defIdx < 0 {
			defIdx = i
		}
		if preferredLang != "" && pluginSubtitleMatchesLang(tr, preferredLang) {
			if langFirst < 0 {
				langFirst = i
			}
			if tr.Default && langDef < 0 {
				langDef = i
			}
		}
	}
	switch {
	case langDef >= 0:
		return langDef
	case langFirst >= 0:
		return langFirst
	case defIdx >= 0:
		return defIdx
	default:
		return -1
	}
}

// pickedSubtitle is where tracks has the server track the user picked, -1
// where they picked none or it is gone.
func (pl *pluginPlayer) pickedSubtitle(tracks []plugin.SubtitleTrack) int {
	if !pl.subPicked || pl.subIdx < 0 || pl.subIdx >= len(pl.subTracks) {
		return -1
	}
	cur := pl.subTracks[pl.subIdx]
	return slices.IndexFunc(tracks, func(tr plugin.SubtitleTrack) bool {
		return tr.ID == cur.ID && tr.Label == cur.Label && tr.Lang == cur.Lang
	})
}

func (a *app) pluginInitStreamTracks(p *pluginApp, pl *pluginPlayer, stream plugin.ResolvedStream) {
	if pl == nil {
		return
	}
	// The same episode opened again, as on another line, keeps what the user picked.
	picked, kept := pl.pickedSubtitle(stream.Subtitles), pl.subPicked && pl.embedSubNum != 0
	pl.subTracks = slices.Clone(stream.Subtitles)
	pl.subIdx = -1
	pl.subCues = nil
	pl.subLoadedURL = ""
	pl.subLoading = false
	pl.subGen++
	pl.audioTracks = slices.Clone(stream.AudioTracks)

	if len(pl.audioTracks) > 0 {
		keep := false
		if pl.activeAudioID != "" {
			for _, tr := range pl.audioTracks {
				if tr.ID == pl.activeAudioID {
					keep = true
					break
				}
			}
		}
		if !keep {
			pl.activeAudioID = ""
			for _, tr := range pl.audioTracks {
				if tr.Default {
					pl.activeAudioID = tr.ID
					break
				}
			}
			if pl.activeAudioID == "" {
				pl.activeAudioID = pl.audioTracks[0].ID
			}
		}
	} else {
		pl.activeAudioID = ""
	}

	switch {
	case pl.subOff:
	case picked >= 0:
		a.pluginLoadSubtitleTrack(p, pl, picked)
	case kept:
	case !a.subtitlesOff && !a.aiSub.on:
		idx := pluginPickInitialSubtitle(pl.subTracks, a.preferredSubtitleLang())
		if pluginOwnsSubtitleDefault(p) {
			idx = slices.IndexFunc(pl.subTracks, func(tr plugin.SubtitleTrack) bool { return tr.Default && strings.TrimSpace(tr.URL) != "" })
		}
		if idx >= 0 {
			a.pluginLoadSubtitleTrack(p, pl, idx)
		}
	}
	a.pluginInitSeekPreview(p, pl, stream)
	a.pluginSyncMKVTracks(p, pl)
}

func (a *app) pluginSyncMKVTracks(p *pluginApp, pl *pluginPlayer) {
	if pl == nil {
		return
	}
	prov := pl.trackProvider()
	if prov == nil || pl.isLive() {
		if pl.embedSubNum != 0 {
			pl.embedAway = pl.embedSubNum
		}
		pl.mkvAudioTracks, pl.mkvAudioNum, pl.mkvSubTracks, pl.embedSubNum = nil, 0, nil, 0
		return
	}
	audio, activeAudio, subs := prov.MKVTracks()
	pl.mkvAudioTracks = audio
	pl.mkvAudioNum = activeAudio
	pl.mkvSubTracks = subs
	has := func(num uint64) bool {
		return slices.ContainsFunc(subs, func(s media.SubtitleTrack) bool { return s.TrackNum == num })
	}
	if pl.embedSubNum != 0 && !has(pl.embedSubNum) {
		pl.embedSubNum, pl.embedAway = 0, pl.embedSubNum
	}
	if pl.embedAway != 0 && has(pl.embedAway) {
		if pl.embedSubNum == 0 && pl.subIdx < 0 && !pl.subOff {
			pl.embedSubNum = pl.embedAway
		}
		pl.embedAway = 0
	}
	pluginFallBackToEmbedded(p, pl)
	// Tracks listed with none picked: the user's 默认字幕语言 has none among them.
	left := pluginOwnsSubtitleDefault(p) && len(pl.subTracks) > 0
	if len(subs) > 0 && !left && pl.subIdx < 0 && !pl.subOff && !a.subtitlesOff && !a.aiSub.on && !pl.embedSubAuto {
		pl.embedSubAuto = true
		lang := pluginFirstNonEmpty(pl.stream.SubtitleLang, a.preferredSubtitleLang()) // MyEmby / MyJellyfin have their own 默认字幕语言
		if pick := pickEmbeddedSubtitle(subs, lang); pick != 0 && pl.embedSubNum == 0 {
			pl.embedSubNum = pick
		}
	}
}

func (a *app) pluginLoadSubtitleTrack(p *pluginApp, pl *pluginPlayer, idx int) {
	if pl == nil {
		return
	}
	if idx < 0 || idx >= len(pl.subTracks) {
		pl.subIdx = -1
		pl.subCues = nil
		pl.subLoadedURL = ""
		pl.subLoading = false
		pl.subGen++
		return
	}
	tr := pl.subTracks[idx]
	pl.subIdx = idx
	pl.embedSubNum = 0
	pl.subOff = false
	if strings.TrimSpace(tr.URL) == "" {
		pl.subCues = nil
		pl.subLoadedURL = ""
		pl.subLoading = false
		return
	}
	if pl.subLoadedURL == tr.URL && len(pl.subCues) > 0 {
		return
	}
	pl.subGen++
	gen := pl.subGen
	pl.subLoading = true
	pl.subCues = nil

	headers := make(map[string]string, len(pl.stream.Headers)+len(tr.Headers))
	for k, v := range pl.stream.Headers {
		headers[k] = v
	}
	for k, v := range tr.Headers {
		headers[k] = v
	}
	var hc *http.Client
	if p != nil && p.inst != nil {
		hc = p.inst.MediaClient()
	}
	if hc == nil {
		hc = http.DefaultClient
	}
	rawURL := strings.TrimSpace(tr.URL)
	format := tr.Format

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginSubtitleFetchTimeout)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			a.postTab(p, func() {
				if a.pluginAlive(p) && p.player == pl && pl.subGen == gen {
					pl.subLoading = false
				}
			})
			return
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := hc.Do(req)
		if err != nil {
			a.postTab(p, func() {
				if a.pluginAlive(p) && p.player == pl && pl.subGen == gen {
					pl.subLoading = false
				}
			})
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			a.postTab(p, func() {
				if a.pluginAlive(p) && p.player == pl && pl.subGen == gen {
					pl.subLoading = false
				}
			})
			return
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, pluginSubtitleMaxBytes))
		var cues []tiktok.SubtitleCue
		if err == nil {
			cues = parsePluginSubtitle(string(body), format)
		}
		a.postTab(p, func() {
			if !a.pluginAlive(p) || p.player != pl || pl.subGen != gen {
				return
			}
			pl.subLoading = false
			if err == nil {
				pl.subLoadedURL = rawURL
				pl.subCues = cues
				pluginFallBackToEmbedded(p, pl)
			}
		})
	}()
}

func (a *app) pluginSelectEmbeddedSubtitle(pl *pluginPlayer, trackNum uint64) {
	if pl == nil {
		return
	}
	a.pluginLoadSubtitleTrack(nil, pl, -1)
	pl.subOff = false
	pl.embedSubNum, pl.embedAway = trackNum, 0
	pl.embedSubAuto = true
}

func isPictureTrack(subs []media.SubtitleTrack, num uint64) bool {
	return num != 0 && slices.ContainsFunc(subs, func(s media.SubtitleTrack) bool { return s.TrackNum == num && s.Picture() })
}

func (a *app) pluginSubtitleOverlay(c *ui.Context, p *pluginApp, pl *pluginPlayer, at time.Duration, subBottom float32, stage ui.Rect, controls bool) {
	if a.clear || a.aiSub.on || pl == nil || pl.subOff {
		return
	}
	if isPictureTrack(pl.mkvSubTracks, pl.embedSubNum) {
		if prov := pl.trackProvider(); prov != nil {
			pl.subPicture.draw(c, "pl-"+pl.pluginID+"-subtitle-picture-", prov, pl.embedSubNum, pl.pl.vp, a.mainVideo.orientationOf(pl.pl.vp), at, pl.paused,
				a.rateOf(p.mode()), stage, onOff(controls, subBottom, 0))
		}
		return
	}
	pl.subPicture = subtitlePicture{}
	text := pl.activeSubtitle(at)
	if text == "" {
		return
	}
	ui.Row(c.Key("pl-"+pl.pluginID+"-subtitle-layer")).Absolute().Left(64).Right(64).Bottom(subBottom).
		Justify(ui.Center).AlignItems(ui.End).PassThrough().ZIndex(6).Children(func() {
		size := a.subtitleFont(stage.H)
		ui.Box(c.Key("pl-"+pl.pluginID+"-subtitle-pill")).MaxWidth(size*44).Padding(size*0.38, size*0.85).Radius(10).
			Background(ui.RGBA(0, 0, 0, 0.62)).PassThrough().Children(func() {
			rawText(c, text).FontSize(size).FontWeight(boldWeight(600)).TextColor(white).MaxLines(3).TextAlign(ui.Center).PassThrough()
		})
	})
}

func pluginAudioURLKind(rawURL, fallback string) string {
	low := strings.ToLower(strings.TrimSpace(rawURL))
	if strings.Contains(low, ".m3u8") {
		return "hls"
	}
	return fallback
}

func (a *app) pluginAudioMenu(c *ui.Context, p *pluginApp, pl *pluginPlayer) {
	if !pl.hasAudioTracks() {
		return
	}
	prefix := "pl-" + p.id
	useMKV := len(pl.mkvAudioTracks) > 1
	active := (useMKV && pl.mkvAudioNum != 0) || (!useMKV && pl.activeAudioID != "")
	btn := chip(c.Key(prefix+"-audio"), "音轨", active)
	btn.Label(tl("音轨"))
	a.pickerMenu(c, prefix+"-audio-menu", btn, &pl.audioMenuOpen, 240, func() {
		if useMKV {
			seen := make(map[string]int, len(pl.mkvAudioTracks))
			for i, tr := range pl.mkvAudioTracks {
				track := tr
				lbl := pluginFirstNonEmpty(track.Label, fmt.Sprintf("音轨 %d", i+1))
				seen[lbl]++
				if seen[lbl] > 1 {
					lbl = fmt.Sprintf("%s (%d)", lbl, seen[lbl])
				}
				on := track.TrackNum == pl.mkvAudioNum
				row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-audio-mkv:%d", prefix, track.TrackNum))).
					Role(ui.RoleMenuItemRadio).Checked(on).Height(30).PaddingX(10).Radius(7).
					AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(rawStr(lbl))
				if row.Hovered() {
					row.Background(vid.press)
				}
				row.Children(func() {
					rawText(c, lbl).FontSize(12.5).FontWeight(boldWeight(onOff(on, 700, 500))).
						TextColor(onOff(on, vid.accent, vid.text)).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				})
				if row.Clicked() && !on {
					pl.audioMenuOpen = false
					a.pluginSelectMKVAudioTrack(p, pl, track.TrackNum)
				}
			}
			return
		}
		seen := make(map[string]int, len(pl.audioTracks))
		for i, tr := range pl.audioTracks {
			track := tr
			lbl := pluginFirstNonEmpty(track.Label, track.Lang, fmt.Sprintf("音轨 %d", i+1))
			seen[lbl]++
			if seen[lbl] > 1 {
				lbl = fmt.Sprintf("%s (%d)", lbl, seen[lbl])
			}
			on := track.ID != "" && track.ID == pl.activeAudioID
			row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-audio-pl:%d:%s", prefix, i, track.ID))).
				Role(ui.RoleMenuItemRadio).Checked(on).Height(30).PaddingX(10).Radius(7).
				AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(rawStr(lbl))
			if row.Hovered() {
				row.Background(vid.press)
			}
			row.Children(func() {
				rawText(c, lbl).FontSize(12.5).FontWeight(boldWeight(onOff(on, 700, 500))).
					TextColor(onOff(on, vid.accent, vid.text)).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			})
			if row.Clicked() && !on {
				pl.audioMenuOpen = false
				a.pluginSelectPluginAudioTrack(p, pl, track)
			}
		}
	})
}

func (a *app) pluginSelectMKVAudioTrack(p *pluginApp, pl *pluginPlayer, trackNum uint64) {
	if p == nil || pl == nil || pl.isLive() || trackNum == 0 || trackNum == pl.mkvAudioNum {
		return
	}
	rawURL := strings.TrimSpace(pl.stream.StreamURL)
	if rawURL == "" {
		return
	}
	swapPos := pl.currentPos()
	wasPaused := pl.paused
	if pl.cancel != nil {
		pl.cancel()
		pl.cancel = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	pl.cancel = cancel
	pl.loading = true
	pl.loadGen++
	pl.status = "正在切换音轨…"
	pl.wantMKVAudioNum = trackNum
	gen := pl.loadGen

	urlKind, transcoded := pl.stream.URLKind, pl.stream.Transcoded
	isAudioCard := pl.isAudioCard()
	headers := pl.stream.Headers
	var mc *http.Client
	if p.inst != nil {
		mc = p.inst.MediaClient()
	}
	native := a.win != nil && media.NativeAvailable

	go func() {
		opts := media.StreamOptions{
			Headers:    headers,
			Client:     mc,
			FilterAds:  !isAudioCard,
			AudioTrack: trackNum,
			OneReader:  transcoded,
		}
		mediaPlayers, err := a.openPluginResolvedStream(ctx, rawURL, urlKind, false, isAudioCard, opts, native)
		a.postTab(p, func() {
			if !a.pluginAlive(p) || p.player != pl || pl.loadGen != gen || ctx.Err() != nil {
				mediaPlayers.close()
				cancel()
				return
			}
			pl.loading = false
			pl.cancel = nil
			pl.status = ""
			cancel()
			if err != nil {
				mediaPlayers.close()
				a.toast = fmt.Sprintf("切换音轨失败：%s", err.Error())
				return
			}
			pl.pl.close()
			pl.pl = mediaPlayers
			pl.watch = pictureWatch{}
			pl.errMsg = ""
			pl.finished = false
			a.pluginSyncMKVTracks(p, pl)
			if pl.mkvAudioNum == 0 {
				pl.mkvAudioNum = trackNum
			}
			pl.applySpeed(a.rateOf(p.mode()))
			if swapPos > 0 {
				pl.seekMedia(swapPos)
			}
			volumeNow.Store(a.loudness())
			pl.paused = wasPaused
			if pl.paused {
				pl.pauseMedia()
			} else {
				pl.playMedia(a.sound(p.mode()))
			}
		})
	}()
}

func (a *app) pluginSelectPluginAudioTrack(p *pluginApp, pl *pluginPlayer, tr plugin.AudioTrack) {
	if p == nil || pl == nil || pl.isLive() || strings.TrimSpace(tr.ID) == "" || tr.ID == pl.activeAudioID {
		return
	}
	swapPos := pl.currentPos()
	wasPaused := pl.paused
	if pl.cancel != nil {
		pl.cancel()
		pl.cancel = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	pl.cancel = cancel
	pl.loading = true
	pl.loadGen++
	pl.status = "正在切换音轨…"
	gen := pl.loadGen

	tok := pl.currentEpisodeToken()
	inst := p.inst
	isAudioCard := pl.isAudioCard()
	headers := pl.stream.Headers
	fallbackKind := pl.stream.URLKind
	var mc *http.Client
	if inst != nil {
		mc = inst.MediaClient()
	}
	native := a.win != nil && media.NativeAvailable

	go func() {
		rawURL := strings.TrimSpace(tr.StreamURL)
		urlKind, transcoded := pluginAudioURLKind(rawURL, fallbackKind), tr.Transcoded
		var resolvedStream *plugin.ResolvedStream
		var err error

		if rawURL == "" {
			if tok == "" || inst == nil {
				err = fmt.Errorf("未解析到有效视频流地址")
			} else {
				rctx, rcancel := context.WithTimeout(ctx, pluginRequestTimeout)
				st, rerr := inst.ResolvePlayable(rctx, tok, tr.ID)
				rcancel()
				if rerr != nil {
					err = rerr
				} else {
					resolvedStream = &st
					rawURL, transcoded = strings.TrimSpace(st.StreamURL), st.Transcoded
					urlKind = pluginFirstNonEmpty(st.URLKind, pluginAudioURLKind(rawURL, fallbackKind))
					if len(st.Headers) > 0 {
						headers = st.Headers
					}
				}
			}
		}

		var mediaPlayers players
		if err == nil {
			if rawURL == "" {
				err = fmt.Errorf("未解析到有效视频流地址")
			} else {
				opts := media.StreamOptions{
					Headers:   headers,
					Client:    mc,
					FilterAds: !isAudioCard,
					OneReader: transcoded,
				}
				mediaPlayers, err = a.openPluginResolvedStream(ctx, rawURL, urlKind, false, isAudioCard, opts, native)
			}
		}

		a.postTab(p, func() {
			if !a.pluginAlive(p) || p.player != pl || pl.loadGen != gen || ctx.Err() != nil {
				mediaPlayers.close()
				cancel()
				return
			}
			pl.loading = false
			pl.cancel = nil
			pl.status = ""
			cancel()
			if err != nil {
				mediaPlayers.close()
				a.toast = fmt.Sprintf("切换音轨失败：%s", err.Error())
				return
			}
			pl.pl.close()
			pl.pl = mediaPlayers
			pl.watch = pictureWatch{}
			pl.errMsg = ""
			pl.finished = false
			pl.stream.StreamURL, pl.stream.Transcoded = rawURL, transcoded
			if urlKind != "" {
				pl.stream.URLKind = urlKind
			}
			if len(headers) > 0 {
				pl.stream.Headers = headers
			}
			if resolvedStream != nil {
				if resolvedStream.PlaySessionID != "" {
					pl.stream.PlaySessionID = resolvedStream.PlaySessionID
				}
				if resolvedStream.MediaSourceID != "" {
					pl.stream.MediaSourceID = resolvedStream.MediaSourceID
				}
				if len(resolvedStream.AudioTracks) > 0 {
					pl.audioTracks = slices.Clone(resolvedStream.AudioTracks)
				}
				if ps := resolvedStream.EffectivePreviewSprites(); ps != nil {
					pl.stream.PreviewSprites = ps
					a.pluginInitSeekPreview(p, pl, pl.stream)
				}
			}
			pl.activeAudioID = tr.ID
			a.pluginSyncMKVTracks(p, pl)
			pl.applySpeed(a.rateOf(p.mode()))
			if swapPos > 0 {
				pl.seekMedia(swapPos)
			}
			volumeNow.Store(a.loudness())
			pl.paused = wasPaused
			if pl.paused {
				pl.pauseMedia()
			} else {
				pl.playMedia(a.sound(p.mode()))
			}
		})
	}()
}

// pluginEmitPlayProgress asynchronously reports a playback lifecycle or
// position event to plugins implementing plugin.PlayProgressReporter.
func (a *app) pluginEmitPlayProgress(p *pluginApp, pl *pluginPlayer, event string, pos, dur time.Duration, paused bool) {
	if a == nil || p == nil || pl == nil || p.inst == nil || a.incognito {
		return
	}
	if !p.hasCap(plugin.CapPlayProgress) {
		return
	}
	rep, ok := p.inst.(plugin.PlayProgressReporter)
	if !ok {
		return
	}
	if pos < 0 {
		pos = 0
	}
	if dur < 0 {
		dur = 0
	}
	ev := plugin.PlayProgressEvent{
		Event:         event,
		WorkID:        pluginFirstNonEmpty(pl.card.ID, pl.detail.Card.ID),
		EpisodeID:     pl.currentEpisodeID(),
		EpisodeToken:  pl.currentEpisodeToken(),
		PositionSec:   pos.Seconds(),
		DurationSec:   dur.Seconds(),
		Paused:        paused,
		PlaySessionID: pl.stream.PlaySessionID,
		MediaSourceID: pl.stream.MediaSourceID,
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginPlayProgressTimeout)
		defer cancel()
		_ = rep.ReportPlayProgress(ctx, ev)
	}()
}
