package app

import (
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"testing"
	"time"

	"douyin/internal/plugin"
	"github.com/egoist/mygo/ui"
)

type wave12FakeVODPlugin struct{ plugin.BaseInstance }

func (f *wave12FakeVODPlugin) Detail(_ context.Context, id string) (plugin.WorkDetail, error) {
	return plugin.WorkDetail{Card: plugin.CatalogCard{ID: id, Title: "测试剧集"}}, nil
}
func (f *wave12FakeVODPlugin) AllEpisodes(_ context.Context, id string) ([]plugin.EpisodeItem, error) {
	return []plugin.EpisodeItem{
		{ID: id + "-1", Number: 1, Title: "第1集", Token: id + "-ep1"},
		{ID: id + "-2", Number: 2, Title: "第2集", Token: id + "-ep2"},
		{ID: id + "-3", Number: 3, Title: "第3集", Token: id + "-ep3"},
	}, nil
}
func (f *wave12FakeVODPlugin) ResolvePlayable(_ context.Context, token, _ string) (plugin.ResolvedStream, error) {
	return plugin.ResolvedStream{StreamURL: "https://cdn.example.com/" + token + ".mp4", URLKind: "mp4", EpisodeID: token, EpisodeToken: token}, nil
}

func wave12TempSettings(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"volume":0.5}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// #1183: cover preview wheel zoom, drag pan, reset, and Settings-gated right/middle click fill & fullscreen.
func TestWave12CoverPreviewZoomPanAndMouseFullscreen(t *testing.T) {
	t.Parallel()
	settingsFile := wave12TempSettings(t)
	a, tt := coverFeed(t)
	a.loadSettings(settingsFile)
	a.setFeedGrid(true)
	a.img = newImages(nil, nil)
	cover := image.NewRGBA(image.Rect(0, 0, 320, 180))
	draw.Draw(cover, cover.Bounds(), image.NewUniform(color.RGBA{R: 40, G: 120, B: 210, A: 255}), image.Point{}, draw.Src)
	bmp := ui.NewBitmap(cover)
	for _, s := range a.feed.list {
		s.v.W, s.v.H = 320, 180
		a.img.m["@full:"+douyinCoverKey(dyPlayerCover(s.v))], a.img.m[s.v.Poster] = &picture{bmp: bmp}, &picture{bmp: bmp}
	}
	tt.Frame()

	rightClickCard(t, tt, "推荐视频1")
	stage, ok := tt.Find("快捷预览封面")
	if !a.dyPreview.open || !ok {
		t.Fatalf("preview did not open: open=%v stage=%v", a.dyPreview.open, ok)
	}
	cx, cy := stage.X+stage.W/2, stage.Y+stage.H/2
	tt.Wheel(cx, cy, 0, -120)
	tt.Wheel(cx, cy, 0, -120)
	tt.Frame()
	zoomed := a.dyPreview.zoomLevel()
	tt.Press(cx, cy)
	tt.Move(cx+36, cy+20)
	tt.Release(cx+36, cy+20)
	tt.Frame()
	if zoomed <= 1.2 || (a.dyPreview.panX == 0 && a.dyPreview.panY == 0) {
		t.Fatalf("zoom/pan failed: zoom=%v pan=(%v,%v)", zoomed, a.dyPreview.panX, a.dyPreview.panY)
	}
	tt.Wheel(cx, cy, 0, 120)
	tt.Frame()
	if a.dyPreview.zoomLevel() >= zoomed {
		t.Fatalf("wheel down did not zoom out: %v -> %v", zoomed, a.dyPreview.zoomLevel())
	}
	tt.Key(0, ui.Key0)
	tt.Frame()
	if a.dyPreview.zoomLevel() != 1 || a.dyPreview.panX != 0 || a.dyPreview.panY != 0 {
		t.Fatalf("Key0 did not reset: %+v", a.dyPreview)
	}
	tt.Wheel(cx, cy, 0, -120)
	tt.Frame()
	tt.ClickAt(cx, cy)
	tt.ClickAt(cx, cy)
	tt.Frame()
	tt.RightClickAt(cx, cy)
	tt.PressButton(2, cx, cy)
	tt.ReleaseButton(2, cx, cy)
	tt.Frame()
	if a.dyPreview.zoomLevel() != 1 || a.dyPreview.winFill || a.dyPreview.sysFS || a.fullScreen() {
		t.Fatalf("reset/disabled mouse check failed: zoom=%v winFill=%v sysFS=%v fs=%v", a.dyPreview.zoomLevel(), a.dyPreview.winFill, a.dyPreview.sysFS, a.fullScreen())
	}
	// Enable via Settings and verify persistence.
	tt.Key(0, ui.KeyEscape)
	a.openSettings(settingsWatch)
	a.settingsQuery = "封面快捷预览"
	tt.Frame()
	if err := tt.Click("封面快捷预览右键中键放大开关"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	flushTestSettings(t, a)
	reloaded := &app{}
	reloaded.loadSettings(settingsFile)
	if !a.dyPreview.mouseZoom || !reloaded.dyPreview.mouseZoom {
		t.Fatalf("dyCoverPreviewMouse not persisted: live=%v reloaded=%v", a.dyPreview.mouseZoom, reloaded.dyPreview.mouseZoom)
	}
	a.settingsQuery, a.settingsOpen = "", false
	tt.Frame()

	rightClickCard(t, tt, "推荐视频1")
	stage, _ = tt.Find("快捷预览封面")
	cx, cy = stage.X+stage.W/2, stage.Y+stage.H/2
	tt.RightClickAt(cx, cy)
	tt.Frame()
	if !a.dyPreview.winFill || a.dyPreview.sysFS {
		t.Fatalf("right click did not enter window-fill: winFill=%v sysFS=%v", a.dyPreview.winFill, a.dyPreview.sysFS)
	}
	tt.RightClickAt(cx, cy)
	tt.Frame()
	if a.dyPreview.winFill {
		t.Fatal("second right click did not exit window-fill")
	}
	tt.PressButton(2, cx, cy)
	tt.ReleaseButton(2, cx, cy)
	tt.Frame()
	if !a.dyPreview.sysFS || !a.fullScreen() {
		t.Fatalf("middle click did not enter fullscreen: sysFS=%v fs=%v", a.dyPreview.sysFS, a.fullScreen())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.dyPreview.sysFS || a.dyPreview.winFill || a.fullScreen() {
		t.Fatalf("Esc did not exit fullscreen: sysFS=%v winFill=%v fs=%v", a.dyPreview.sysFS, a.dyPreview.winFill, a.fullScreen())
	}
	if a.dyPreview.open {
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
	}
	if a.dyPreview.open {
		t.Fatal("Esc did not close preview")
	}
}

// #1147: 弹幕字体大小 in 设置 → 播放与弹幕 → 弹幕与 AI 字幕 syncs & persists.
func TestWave12DanmakuFontSizeSetting(t *testing.T) {
	t.Parallel()
	settingsFile := wave12TempSettings(t)
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(settingsFile)
	a.openSettings(settingsWatch)
	tt := newTester(a)
	tt.Frame()

	tvClickScrolled(t, a, tt, "弹幕字体大小调节")
	tt.Key(0, ui.KeyHome)
	for range 6 {
		tt.Key(0, ui.KeyRight)
	}
	tt.Frame()
	got := a.danmakuStyle().Size
	flushTestSettings(t, a)
	raw, err := os.ReadFile(settingsFile)
	var saved settings
	next := &app{}
	next.loadSettings(settingsFile)
	if got != dmMinSize+6 || err != nil || json.Unmarshal(raw, &saved) != nil || saved.DanmakuSize != got || next.danmakuStyle().Size != got {
		t.Fatalf("danmaku size mismatch: got=%v saved=%v reloaded=%v err=%v", got, saved.DanmakuSize, next.danmakuStyle().Size, err)
	}
	st := a.danmakuStyle()
	st.Size = 26
	a.setDanmakuStyle(st)
	tt.Frame()
	if !tt.HasText("26px") {
		t.Fatal("settings view did not reflect 26px")
	}
}

// #1224: per-plugin Up/Down key and wheel overrides across waterfall & VOD.
func TestWave12PluginUpDownAndWheelControl(t *testing.T) {
	t.Parallel()
	settingsFile := wave12TempSettings(t)
	env := newPluginTestEnv(t)
	env.a.loadSettings(settingsFile)
	env.a.volume = 0.5
	b, _ := plugin.BuiltinBundle("xhs")
	var xhsManifest plugin.Manifest
	_ = json.Unmarshal(b.ManifestJSON, &xhsManifest)
	fakeXHS := &fakeVideoNotesPlugin{}
	reg := env.a.ensurePluginRegistry()
	reg.RegisterCustom(xhsManifest, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		fakeXHS.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return fakeXHS, nil
	})
	internPluginManifest(xhsManifest)
	vodManifest := plugin.Manifest{ID: "wave12vod", Name: "Wave12VOD", Label: "测试点播", Version: "1.0.0", Group: plugin.GroupVODDrama, Capabilities: []string{plugin.CapDetail}}
	reg.RegisterCustom(vodManifest, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		return &wave12FakeVODPlugin{BaseInstance: plugin.BaseInstance{M: man, Hist: hist}}, nil
	})
	internPluginManifest(vodManifest)

	env.tt.SetSize(1600, 1000)
	env.a.switchMode(pluginMode("xhs"))
	px := env.a.activePlugin()
	env.wait(t, "xhs notes", func() bool { return env.tt.HasText("home笔记0") })
	if err := env.tt.Click("home笔记0"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "xhs video", func() bool { return px.player != nil && px.player.card.ID == px.wf.seq.items[0].ID })

	env.a.setPluginInputPref("xhs", pluginInputPrefs{UpDown: pluginInputVolume, Wheel: pluginInputVolume})
	env.tt.Frame()
	vol := env.a.volume
	env.tt.Scroll(500, 500, 0, -120)
	env.tt.Frame()
	if env.a.volume <= vol || px.player.card.ID != px.wf.seq.items[0].ID {
		t.Fatalf("xhs wheel=volume: vol %v->%v, note=%s", vol, env.a.volume, px.player.card.ID)
	}
	vol = env.a.volume
	env.tt.Key(0, ui.KeyDown)
	env.tt.Frame()
	if env.a.volume >= vol || px.player.card.ID != px.wf.seq.items[0].ID {
		t.Fatalf("xhs upDown=volume: vol %v->%v, note=%s", vol, env.a.volume, px.player.card.ID)
	}
	env.tt.Advance(500 * time.Millisecond)
	env.tt.HoldModifiers(ui.Alt)
	env.tt.Scroll(500, 500, 0, 120)
	env.tt.HoldModifiers(0)
	env.wait(t, "xhs Alt+wheel", func() bool { return px.player != nil && px.player.card.ID == px.wf.seq.items[1].ID })

	env.a.switchMode(pluginMode("wave12vod"))
	pv := env.a.activePlugin()
	env.a.pluginOpenWorkAt(pv, plugin.CatalogCard{ID: "drama1", Title: "测试剧集"}, "drama1-ep1", 1, "", 0)
	env.wait(t, "vod episodes", func() bool { return pv.player != nil && len(pv.player.episodes) == 3 })
	env.a.setPluginInputPref("wave12vod", pluginInputPrefs{UpDown: pluginInputVolume, Wheel: pluginInputStep})
	env.tt.Frame()
	vol = env.a.volume
	env.tt.Key(0, ui.KeyUp)
	env.tt.Frame()
	if env.a.volume <= vol || pv.player.epIdx != 0 {
		t.Fatalf("vod upDown=volume: vol %v->%v, ep=%d", vol, env.a.volume, pv.player.epIdx)
	}
	env.tt.Advance(500 * time.Millisecond)
	vol = env.a.volume
	env.tt.Scroll(500, 400, 0, 120)
	env.tt.Frame()
	if pv.player.epIdx != 1 || env.a.volume != vol {
		t.Fatalf("vod wheel=step: ep=%d, vol %v->%v", pv.player.epIdx, vol, env.a.volume)
	}
	env.a.applyKeyPreset(presetSplit)
	env.a.setPluginInputPref("wave12vod", pluginInputPrefs{UpDown: pluginInputStep, Wheel: pluginInputStep})
	env.tt.Frame()
	vol = env.a.volume
	env.tt.Key(0, ui.KeyDown)
	env.tt.Frame()
	if pv.player.epIdx != 2 || env.a.volume != vol {
		t.Fatalf("vod upDown=step under split: ep=%d, vol %v->%v", pv.player.epIdx, vol, env.a.volume)
	}

	flushTestSettings(t, env.a)
	next := &app{}
	next.loadSettings(settingsFile)
	if next.pluginInputPref("xhs") != (pluginInputPrefs{UpDown: pluginInputVolume, Wheel: pluginInputVolume}) ||
		next.pluginInputPref("wave12vod") != (pluginInputPrefs{UpDown: pluginInputStep, Wheel: pluginInputStep}) {
		t.Fatalf("reloaded prefs mismatch: xhs=%+v vod=%+v", next.pluginInputPref("xhs"), next.pluginInputPref("wave12vod"))
	}
	env.a.openSettings(settingsKeys)
	env.a.settingsKeyQuery = "插件快捷键与滚轮"
	env.tt.Frame()
	if !env.tt.HasText("插件快捷键与滚轮") {
		t.Fatal("plugin section missing in 快捷键 settings")
	}
}
