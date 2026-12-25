package app

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

func (m *fakeMusic) volume() float64 { m.mu.Lock(); defer m.mu.Unlock(); return m.vol }

// mutePage is 推荐 with n short videos, each with music that keeps the
// volume it was given.
func mutePage(n int) (*page, []*fakeMusic) {
	p := stub("推荐", n)
	var music []*fakeMusic
	for i, s := range p.list {
		s.v.ID = string(rune('A' + i))
		m := &fakeMusic{}
		s.music = m
		music = append(music, m)
	}
	return p, music
}

func TestStartupVolumeMemory(t *testing.T) {
	t.Parallel()
	a := settingsApp(t, `{}`)
	a.setVolume(0.23, false)
	a.ml = a.newLiveGrid()
	a.liveSetVolumeForCell(a.ml.cells[0], 0.31)
	a.liveSetVolumeForCell(a.ml.cells[1], 0)
	window := a.liveNewWindow(newLiveCell(-1))
	a.liveSetVolumeForCell(window.cell, 0.16)
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(a.settingsFile)
	next.ml = next.newLiveGrid()
	cells := next.ml.cells
	if next.volume != 0.23 || cells[0].volume != 0.31 || cells[1].volume != 0 || cells[2].volume != 1 {
		t.Fatalf("reloaded main %g, MyLive %g/%g/%g", next.volume, cells[0].volume, cells[1].volume, cells[2].volume)
	}
	if got := next.liveInitialVolume(-1); got != 0.16 {
		t.Fatalf("reloaded detached window volume %g", got)
	}
	next.liveSetVolumeForCell(cells[0], 0.42)
	flushTestSettings(t, next)
	reloaded := &app{}
	reloaded.loadSettings(a.settingsFile)
	if got := reloaded.newLiveGrid().cells[0].volume; got != 0.42 {
		t.Fatalf("changing only a live slot was lost: %g", got)
	}
	reloaded.bili = &biliApp{}
	reloaded.setVolume(0, false)
	if got := reloaded.biliNewWindow().volume; got != 0 {
		t.Fatalf("Bilibili window raised zero volume to %g", got)
	}
}

func TestStartupVolumeFixed(t *testing.T) {
	t.Parallel()
	a := settingsApp(t, `{"volume":1.8,"volumeBoost":true,"liveVolumes":{"0":0.8}}`)
	tt := newTester(a)
	a.openSettings(settingsWatch)
	tt.Frame()
	tvClickScrolled(t, a, tt, "固定音量")
	tt.Frame()
	if !tt.HasText("50%") {
		t.Fatal("fixed volume should start at 50%")
	}
	tvClickScrolled(t, a, tt, "启动音量百分比")
	tt.Key(0, ui.KeyHome)
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tvClickScrolled(t, a, tt, "启动时静音开关")
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	shot(t, tt, "startup-volume.png")
	if a.loudness() != 1.8 || !tt.HasText("2%") {
		t.Fatalf("changing the startup setting affected current volume %g or missed slider change", a.loudness())
	}
	flushTestSettings(t, a)
	p, music := mutePage(1)
	next := withRoots(&app{
		pages: []*page{p}, posted: make(chan func(), 64),
		newBiliService: func(bili.Config) bili.Service { return &stubBiliService{} },
	})
	next.loadSettings(a.settingsFile)
	if !next.globalMute || music[0].volume() != 0 || next.volume != 0.02 || next.newLiveGrid().cells[0].volume != 0.02 {
		t.Fatalf("startup mute %v, output %g, volume %g", next.globalMute, music[0].volume(), next.volume)
	}
	next.toggleGlobalMute()
	if music[0].volume() != 0.02 {
		t.Fatalf("unmuted playback at %g", music[0].volume())
	}
	next.setVolume(0.34, false)
	next.switchMode(modeBili)
	if got := next.biliNewWindow().volume; got != 0.34 {
		t.Fatalf("switching to Bilibili reset volume to %g", got)
	}
	flushTestSettings(t, next)
	restarted := &app{}
	restarted.loadSettings(a.settingsFile)
	if restarted.volume != 0.02 {
		t.Fatalf("restart used session volume %g", restarted.volume)
	}
}

func TestMuteOnStartup(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(file)
	a.setVolume(0.7, false)
	tt := newTester(a)
	a.openSettings(settingsWatch)
	tt.Frame()
	tvClickScrolled(t, a, tt, "启动时静音开关")
	tt.Frame()
	shot(t, tt, "startup-mute.png")
	if a.loudness() != 0.7 {
		t.Fatal("enabling the preference muted the current session")
	}
	flushTestSettings(t, a)
	for range 2 {
		p, music := mutePage(2)
		next := withRoots(&app{pages: []*page{p}})
		next.loadSettings(file)
		if !next.globalMute || next.volume != 0.7 || next.muted || music[0].volume() != 0 {
			t.Fatalf("startup: global %v volume %g muted %v music %g", next.globalMute, next.volume, next.muted, music[0].volume())
		}
		next.toggleGlobalMute()
		player := newTester(next)
		player.Frame()
		player.Key(0, ui.KeyS)
		player.Frame()
		if p.idx != 1 || music[1].volume() != 0.7 {
			t.Fatalf("after unmuting: video %d volume %g", p.idx, music[1].volume())
		}
		flushTestSettings(t, next)
	}
}

// #981: 应用静音's key silences every mode's player, the volumes kept, and
// they stay silent through a change of video; pressed again, each has its
// sound back, a pane muted before still muted.
func TestMute981AppKeyAcrossModes(t *testing.T) {
	t.Parallel()
	p, music := mutePage(3)
	a := withRoots(&app{pages: []*page{p}, volume: 0.8})
	a.split.sideMuted = true // a pane muted before stays muted after
	bw := &biliWindow{app: a, volume: 0.5}
	key := keyCombo{ui.Alt | ui.Shift, ui.KeyM}
	a.bindKey(actAppMute, 0, key)
	tt := newTester(a)
	tt.Frame()

	tt.Key(key.mods, key.key)
	tt.Frame()
	if !a.globalMute || a.volume != 0.8 || a.muted {
		t.Fatalf("after the key: global %v volume %g muted %v; want on at 0.8 unmuted", a.globalMute, a.volume, a.muted)
	}
	for m := range appMode(modeCount) {
		if g, muted := a.sound(m); g != 0 || !muted {
			t.Fatalf("%v under 全局静音 plays at %g muted %v", m, g, muted)
		}
	}
	if g, muted := bw.sound(); g != 0 || !muted {
		t.Fatalf("a detached B 站 window plays at %g muted %v", g, muted)
	}
	for i, m := range music {
		if m.volume() != 0 {
			t.Fatalf("video %d plays at %g", i, m.volume())
		}
	}
	tt.Key(0, ui.KeyS)
	tt.Frame()
	if a.cur().idx != 1 || a.loudness() != 0 || music[1].volume() != 0 {
		t.Fatalf("next video: at %d, loudness %g, its music at %g; want 1 silent", a.cur().idx, a.loudness(), music[1].volume())
	}

	tt.Key(key.mods, key.key)
	tt.Frame()
	if a.globalMute || a.loudness() != 0.8 || music[1].volume() != 0.8 {
		t.Fatalf("pressed again: global %v loudness %g music %g; want off at 0.8", a.globalMute, a.loudness(), music[1].volume())
	}
	if g, muted := bw.sound(); g != 0.5 || muted {
		t.Fatalf("the B 站 window back at %g muted %v; want 0.5", g, muted)
	}
	a.split.on, a.split.side = true, modeBili
	if g, muted := a.sound(modeBili); g != 0 || !muted {
		t.Fatalf("the side pane muted before: %g muted %v", g, muted)
	}
	if g, muted := a.sound(modeHongguo); g != 0.8 || muted {
		t.Fatalf("红果 back at %g muted %v; want 0.8", g, muted)
	}
}

// #981: turning the volume up under 全局静音 changes it for after, from the
// volume set rather than from silence, and keeps the sound off.
func TestMute981NudgeKeepsVolume(t *testing.T) {
	t.Parallel()
	a := &app{volume: 0.7}
	a.setGlobalMute(true)
	a.nudgeVolume(0.1)
	if !a.globalMute || a.volume != 0.8 || a.loudness() != 0 {
		t.Fatalf("nudged: global %v volume %g loudness %g; want on at 0.8, silent", a.globalMute, a.volume, a.loudness())
	}
	a.setGlobalMute(false)
	if a.loudness() != 0.8 {
		t.Fatalf("after: %g; want 0.8", a.loudness())
	}
}

// #981: 全局静音 / 取消静音 is unbound by default; bound, it takes its key
// system wide, which toggles 全局静音 with the window in the background, and
// the settings keep it until 恢复默认.
func TestMute981GlobalHotkey(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	host := newFakeGlobalShortcutHost()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, globalKeys: host})
	a.loadSettings(file)
	a.setVolume(0.6, false)
	t.Cleanup(func() { stopSettingsSave(a) })
	if len(a.bound(actGlobalMute).combos) != 0 || len(a.bound(actAppMute).combos) != 0 || len(host.callbacks) != 0 {
		t.Fatalf("defaults: 全局静音 %q 应用静音 %q registered %v", a.bound(actGlobalMute).name, a.bound(actAppMute).name, host.callbacks)
	}

	a.keyRec = &keyRecording{id: actGlobalMute, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyM})
	if a.keyRec == nil || len(host.callbacks) != 0 {
		t.Fatalf("plain M taken system wide: %v", host.callbacks)
	}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Ctrl | ui.Alt, Key: ui.KeyM})
	cb := host.callbacks["Ctrl+Alt+M"]
	if a.keyRec != nil || cb == nil {
		t.Fatalf("Ctrl+Alt+M not registered: %v", host.callbacks)
	}
	cb()
	if !a.globalMute || a.loudness() != 0 {
		t.Fatalf("hotkey: global %v loudness %g", a.globalMute, a.loudness())
	}
	cb()
	if a.globalMute || a.loudness() != 0.6 {
		t.Fatalf("hotkey again: global %v loudness %g; want 0.6", a.globalMute, a.loudness())
	}

	flushTestSettings(t, a)
	nextHost := newFakeGlobalShortcutHost()
	next := &app{globalKeys: nextHost}
	next.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(next) })
	if nextHost.callbacks["Ctrl+Alt+M"] == nil {
		t.Fatalf("read back: %v registered %v", next.keyOverrides, nextHost.callbacks)
	}
	next.resetKeys()
	if len(nextHost.callbacks) != 0 || len(next.bound(actGlobalMute).combos) != 0 {
		t.Fatalf("恢复默认 left %v", nextHost.callbacks)
	}
}

// #980: Shift+M mutes the video showing alone. The next plays at the volume
// set, going back to the muted one finds it muted, and Shift+M or a turn of
// the volume over it gives it its sound back and forgets it.
func TestMute980VideoMuteByID(t *testing.T) {
	t.Parallel()
	p, music := mutePage(3)
	a := withRoots(&app{pages: []*page{p}, volume: 0.8})
	tt := newTester(a)
	tt.Frame()
	press := func(mods ui.Modifiers, k ui.Key) {
		t.Helper()
		a.lastNav = time.Time{}
		tt.Key(mods, k)
		tt.Frame()
		tt.Frame() // the frame after a step gives the players the new video's sound
	}
	// preload is video i's player opened ahead at the sound playing then.
	preload := func(i int, vol float64) *fakeMusic {
		m := &fakeMusic{vol: vol}
		p.list[i].music = m
		return m
	}

	press(ui.Shift, ui.KeyM)
	if !a.videoMutes.has("A") || music[0].volume() != 0 || a.loudness() != 0 || a.indicator.label != "当前视频已临时静音" {
		t.Fatalf("Shift+M on A: muted %v, music %g, loudness %g, indicator %q", a.videoMutes.has("A"), music[0].volume(), a.loudness(), a.indicator.label)
	}
	b := preload(1, 0)
	press(0, ui.KeyS)
	if a.cur().idx != 1 || b.volume() != 0.8 || a.loudness() != 0.8 {
		t.Fatalf("on to B: at %d, music %g, loudness %g; want B at 0.8", a.cur().idx, b.volume(), a.loudness())
	}
	again := preload(0, 0.8)
	press(0, ui.KeyW)
	if a.cur().idx != 0 || again.volume() != 0 || a.loudness() != 0 {
		t.Fatalf("back to A: at %d, music %g, loudness %g; want A silent", a.cur().idx, again.volume(), a.loudness())
	}
	press(ui.Shift, ui.KeyM)
	if a.videoMutes.has("A") || again.volume() != 0.8 || a.indicator.label != "当前视频已恢复声音" {
		t.Fatalf("Shift+M again: muted %v, music %g, indicator %q", a.videoMutes.has("A"), again.volume(), a.indicator.label)
	}

	press(ui.Shift, ui.KeyM)
	press(ui.Shift, ui.KeyEqual) // 增大音量
	if a.videoMutes.has("A") || a.volume != 0.85 || again.volume() != 0.85 {
		t.Fatalf("volume up over A: muted %v, volume %g, music %g; want forgotten at 0.85", a.videoMutes.has("A"), a.volume, again.volume())
	}
}

// #980 with #981: under 全局静音 every video is silent; lifted, the video
// muted for itself stays muted and the others have their sound.
func TestMute980GlobalMuteFirst(t *testing.T) {
	t.Parallel()
	p, music := mutePage(2)
	a := withRoots(&app{pages: []*page{p}, volume: 0.7})
	tt := newTester(a)
	tt.Frame()
	a.toggleVideoMute(a.shownVideo())
	a.setGlobalMute(true)
	if a.loudness() != 0 || music[0].volume() != 0 || music[1].volume() != 0 {
		t.Fatalf("全局静音: loudness %g, A %g, B %g", a.loudness(), music[0].volume(), music[1].volume())
	}
	a.toggleVideoMute(a.shownVideo())
	a.toggleVideoMute(a.shownVideo())
	if a.indicator.label != "当前视频已临时静音" || a.loudness() != 0 {
		t.Fatalf("toggled twice under 全局静音: %q loudness %g", a.indicator.label, a.loudness())
	}
	a.setGlobalMute(false)
	if a.loudness() != 0 || music[0].volume() != 0 {
		t.Fatalf("全局静音 lifted over A: loudness %g, A %g; want A still silent", a.loudness(), music[0].volume())
	}
	b := &fakeMusic{} // B's player, opened ahead while A was silent
	p.list[1].music = b
	tt.Key(0, ui.KeyS)
	tt.Frame()
	tt.Frame()
	if a.cur().idx != 1 || a.loudness() != 0.7 || b.volume() != 0.7 {
		t.Fatalf("on to B: at %d, loudness %g, B %g; want 0.7", a.cur().idx, a.loudness(), b.volume())
	}
}

// #980: the videos muted for themselves are kept in settings.json, the
// newest maxVideoMutes of them.
func TestMute980RememberedBounded(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	p, _ := mutePage(1)
	a := withRoots(&app{pages: []*page{p}})
	a.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(a) })
	a.toggleVideoMute(a.shownVideo())
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(next) })
	if !next.videoMutes.has("A") {
		t.Fatalf("read back: %v", next.videoMutes.ids)
	}

	var m videoMutes
	for i := range maxVideoMutes + 1 {
		m.add(fmt.Sprint(i))
	}
	if len(m.ids) != maxVideoMutes || len(m.set) != maxVideoMutes || m.has("0") || !m.has(fmt.Sprint(maxVideoMutes)) {
		t.Fatalf("%d muted: kept %d (%d), 0 kept %v", maxVideoMutes+1, len(m.ids), len(m.set), m.has("0"))
	}
	ids := make([]string, 600)
	for i := range ids {
		ids[i] = fmt.Sprint(i)
	}
	m.load(ids)
	if len(m.ids) != maxVideoMutes || m.has("99") || !m.has("100") || !m.has("599") {
		t.Fatalf("600 read: kept %d, 99 %v, 100 %v", len(m.ids), m.has("99"), m.has("100"))
	}
}

func TestMute1173CurrentTabIsIndependentInClassicAndBrowserModes(t *testing.T) {
	t.Parallel()
	classic := &app{volume: 0.8}
	classic.toggleCurrentTabMute()
	if !classic.muted || classic.globalMute || classic.volume != 0.8 {
		t.Fatalf("classic tab mute changed the wrong state: muted=%v global=%v volume=%g", classic.muted, classic.globalMute, classic.volume)
	}
	classic.toggleCurrentTabMute()
	if classic.muted {
		t.Fatal("classic tab mute did not toggle back")
	}

	active := &browserTab{id: 2}
	background := &browserTab{id: 1}
	browser := &app{volume: 0.8, browser: browserWorkspace{on: true, activeID: 2, tabs: []*browserTab{background, active}}}
	browser.toggleCurrentTabMute()
	if !active.muted || background.muted || browser.muted || browser.globalMute {
		t.Fatalf("browser tab mute leaked: active=%v background=%v window=%v global=%v", active.muted, background.muted, browser.muted, browser.globalMute)
	}
	browser.toggleCurrentTabMute()
	if active.muted {
		t.Fatal("browser tab mute did not toggle back")
	}
}

func TestMute1173TabMuteBindingPersists(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(a) })
	a.bindKey(actTabMute, 0, keyCombo{ui.Ctrl | ui.Alt, ui.KeyT})
	if len(a.bound(actTabMute).combos) != 1 || a.bound(actTabMute).combos[0] != (keyCombo{ui.Ctrl | ui.Alt, ui.KeyT}) {
		t.Fatalf("tab mute binding = %q", a.bound(actTabMute).name)
	}
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}
	next := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	next.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(next) })
	if len(next.bound(actTabMute).combos) != 1 || next.bound(actTabMute).combos[0] != (keyCombo{ui.Ctrl | ui.Alt, ui.KeyT}) {
		t.Fatalf("tab mute binding did not persist: %q", next.bound(actTabMute).name)
	}
}

func TestMute1173TemporaryMuteFollowsNonShortVideo(t *testing.T) {
	t.Parallel()
	a := &app{mode: modeBili, volume: 0.8, bili: &biliApp{player: &biliPlayer{video: bili.Video{BVID: "BV-one"}}}}
	key := a.temporaryMuteKey()
	if key == "" {
		t.Fatal("B 站 player did not produce a temporary mute key")
	}
	a.toggleActiveVideoMute(nil)
	if !a.shownVideoMuted() || a.loudness() != 0 {
		t.Fatalf("B 站 temporary mute not applied: muted=%v loudness=%g", a.shownVideoMuted(), a.loudness())
	}
	a.bili.player.video.BVID = "BV-two"
	if a.shownVideoMuted() {
		t.Fatal("temporary mute leaked to the next B 站 video")
	}
}

func TestMute1173ReboundVideoMuteWorksInBili(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		mode:   modeBili,
		volume: 0.8,
		bili: &biliApp{
			stack:  []*biliPage{{kind: biliPagePlayer}},
			player: &biliPlayer{video: bili.Video{BVID: "BV-one"}},
		},
	})
	rebound := keyCombo{ui.Alt, ui.KeyM}
	a.bindKey(actVideoMute, 0, rebound)
	tt := ui.NewTester(func(c *ui.Context) {
		testViewMu.Lock()
		defer testViewMu.Unlock()
		a.playerKeys(c, false, false)
	}, 600, 400)
	tt.Frame()
	tt.Key(rebound.mods, rebound.key)
	tt.Frame()
	if !a.shownVideoMuted() || a.muted {
		t.Fatalf("rebound videoMute in B 站: shownVideoMuted=%v muted=%v; want true, false", a.shownVideoMuted(), a.muted)
	}
}
