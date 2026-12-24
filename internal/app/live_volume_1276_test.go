package app

import (
	"math"
	"testing"

	"douyin/internal/bili"
	livepkg "douyin/internal/live"
)

func almostEq1276(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestLiveVolumeDecoupledFromAppVolume_1276(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	a.switchMode(modeLive)
	a.liveOpenRoomInSlot(0, livepkg.PlatformHuya, "660000", "", "", "", "")
	env.settle()

	fp := env.lastPlayer()
	getVol := func() float64 {
		fp.mu.Lock()
		defer fp.mu.Unlock()
		return fp.volume
	}

	// Changing main app volume across 2%, 15%, 100% must leave MyLive cell gain invariant.
	a.liveSetVolumeForCell(a.ml.cells[0], 1.0)
	for _, appVol := range []float64{0.02, 0.15, 1.0} {
		a.setVolume(appVol, false)
		if !almostEq1276(getVol(), 1.0) {
			t.Fatalf("appVol=%v: live gain = %v, want 1.0", appVol, getVol())
		}
	}

	// At low short-video volume (2%), raising MyLive cell slider to 300% reaches full 3.0 gain
	// without mutating a.volume.
	a.setVolume(0.02, false)
	a.liveSetVolumeForCell(a.ml.cells[0], 3.0)
	if !almostEq1276(getVol(), 3.0) {
		t.Fatalf("appVol=0.02 cell=3.0: live gain = %v, want 3.0", getVol())
	}
	if !almostEq1276(a.volume, 0.02) {
		t.Fatalf("adjusting live cell volume mutated app volume: got %v, want 0.02", a.volume)
	}

	// App mute (a.muted) still silences MyLive and unmuting restores cell gain.
	a.setVolume(0.02, true)
	if !almostEq1276(getVol(), 0) {
		t.Fatalf("app mute did not silence live cell: gain = %v", getVol())
	}
	a.setVolume(0.02, false)
	if !almostEq1276(getVol(), 3.0) {
		t.Fatalf("app unmute did not restore live cell gain: got %v, want 3.0", getVol())
	}

	// Global mute hotkey (a.globalMute) silences MyLive and restores cell gain on unmute.
	a.setGlobalMute(true)
	if !almostEq1276(getVol(), 0) {
		t.Fatalf("global mute did not silence live cell: gain = %v", getVol())
	}
	a.setGlobalMute(false)
	if !almostEq1276(getVol(), 3.0) {
		t.Fatalf("global unmute did not restore live cell gain: got %v, want 3.0", getVol())
	}

	// Per-cell mute silences cell without changing a.muted.
	a.liveToggleCellMute(0)
	if !almostEq1276(getVol(), 0) || a.muted {
		t.Fatalf("cell mute: gain=%v a.muted=%v, want (0, false)", getVol(), a.muted)
	}
	a.liveToggleCellMute(0)
	if !almostEq1276(getVol(), 3.0) {
		t.Fatalf("cell unmute: gain=%v, want 3.0", getVol())
	}
}

func TestLiveVolumeSoloAndDetachedWindow_1276(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	a.switchMode(modeLive)
	a.setVolume(0.05, false)

	a.ml.layout = liveLayout2x2
	a.liveOpenRoomInSlot(0, livepkg.PlatformHuya, "101", "", "", "", "")
	env.settle()
	fp0 := env.lastPlayer()
	a.liveOpenRoomInSlot(1, livepkg.PlatformDouyu, "202", "", "", "", "")
	env.settle()
	fp1 := env.lastPlayer()

	volOf := func(p *fakeLiveVideoPlayer) float64 {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.volume
	}

	a.liveSetVolumeForCell(a.ml.cells[0], 1.5)
	a.liveSetVolumeForCell(a.ml.cells[1], 2.0)
	a.ml.cells[1].muted = false
	a.liveApplyVolume()

	if !almostEq1276(volOf(fp0), 1.5) || !almostEq1276(volOf(fp1), 2.0) {
		t.Fatalf("unsoloed gains = (%v, %v), want (1.5, 2.0)", volOf(fp0), volOf(fp1))
	}

	// Solo slot 1 silences slot 0 while keeping slot 1 at its independent 2.0 gain.
	a.liveToggleSolo(1)
	if !almostEq1276(volOf(fp0), 0) || !almostEq1276(volOf(fp1), 2.0) {
		t.Fatalf("solo slot 1 gains = (%v, %v), want (0, 2.0)", volOf(fp0), volOf(fp1))
	}
	a.liveToggleSolo(1)
	if !almostEq1276(volOf(fp0), 1.5) || !almostEq1276(volOf(fp1), 2.0) {
		t.Fatalf("unsolo gains = (%v, %v), want (1.5, 2.0)", volOf(fp0), volOf(fp1))
	}

	// Detached live window uses independent cell volume and still honors global mute.
	lw := a.liveNewWindow(newLiveCell(-1))
	wfp := &fakeLiveVideoPlayer{playing: true}
	lw.cell.pl.vp = wfp
	a.liveSetVolumeForCell(lw.cell, 2.2)
	if !almostEq1276(volOf(wfp), 2.2) {
		t.Fatalf("detached window gain = %v, want 2.2", volOf(wfp))
	}
	a.setVolume(0.02, false)
	if !almostEq1276(volOf(wfp), 2.2) {
		t.Fatalf("detached window affected by app volume: %v", volOf(wfp))
	}
	a.setGlobalMute(true)
	if !almostEq1276(volOf(wfp), 0) {
		t.Fatalf("detached window not silenced by global mute: %v", volOf(wfp))
	}
	a.setGlobalMute(false)
	if !almostEq1276(volOf(wfp), 2.2) {
		t.Fatalf("detached window not restored after global unmute: %v", volOf(wfp))
	}
}

func TestLiveVolumeBrowserTabsMixingAndSwitch_1276(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.volume = 0.1
	a.muted = false
	a.setBrowserMode(true)

	liveTab := a.openModeBrowserTab(modeLive, false)
	liveFP := &fakeHGVideoPlayer{playing: true}
	cell := newLiveCell(0)
	cell.platform = livepkg.PlatformHuya
	cell.roomID = "888"
	cell.volume = 2.0
	cell.pl.vp = liveFP
	liveTab.ml.cells[0] = cell
	liveTab.ml.modeSuspended = false
	a.browserApplyTabVolume(liveTab)

	// At low a.volume=0.1, Live tab plays at full cell.volume (2.0 * tabScale 1.0).
	if !almostEq1276(liveFP.volume, 2.0) {
		t.Fatalf("initial live tab gain = %v, want 2.0", liveFP.volume)
	}

	// Open a Bilibili tab so we can switch tabs and adjust main a.volume.
	bTab := a.openModeBrowserTab(modeBili, false)
	bFP := &fakeHGVideoPlayer{playing: true}
	bTab.bili.player = &biliPlayer{video: bili.Video{BVID: "BV1276"}, pl: players{vp: bFP}}
	a.setVolume(0.05, false)
	if !almostEq1276(bFP.volume, 0.05) {
		t.Fatalf("bili tab gain = %v, want 0.05", bFP.volume)
	}
	if !almostEq1276(liveFP.volume, 2.0) {
		t.Fatalf("background live tab affected by a.volume=0.05: got %v, want 2.0", liveFP.volume)
	}

	// Configure per-tab volume multiplier on Live tab (50%): 0.5 * 2.0 = 1.0,
	// and verify tab switching never re-multiplies by a.volume.
	a.setBrowserTabVolumeScale(liveTab.id, 0.5)
	if !almostEq1276(liveFP.volume, 1.0) {
		t.Fatalf("live tab with 50%% scale = %v, want 1.0", liveFP.volume)
	}
	a.activateBrowserTab(liveTab.id)
	if !almostEq1276(liveFP.volume, 1.0) {
		t.Fatalf("after switching to live tab: gain = %v, want 1.0", liveFP.volume)
	}
	// Adjusting cell volume while live tab is active keeps tabScale (0.5 * 3.0 = 1.5).
	a.liveSetVolumeForCell(a.ml.cells[0], 3.0)
	if !almostEq1276(liveFP.volume, 1.5) {
		t.Fatalf("after cell slider at 300%% with 50%% tab scale: gain = %v, want 1.5", liveFP.volume)
	}
	// Switching away and back preserves 1.5.
	a.activateBrowserTab(bTab.id)
	a.activateBrowserTab(liveTab.id)
	if !almostEq1276(liveFP.volume, 1.5) {
		t.Fatalf("after tab round-trip: gain = %v, want 1.5", liveFP.volume)
	}

	// Tab mute silences live tab and survives cell volume updates until unmuted.
	a.toggleMuteBrowserTab(liveTab.id)
	if !almostEq1276(liveFP.volume, 0) {
		t.Fatalf("muted live tab gain = %v, want 0", liveFP.volume)
	}
	a.liveSetVolumeForCell(a.ml.cells[0], 2.5)
	if !almostEq1276(liveFP.volume, 0) {
		t.Fatalf("muted live tab leaked audio after cell volume change: %v", liveFP.volume)
	}
	a.toggleMuteBrowserTab(liveTab.id)
	if !almostEq1276(liveFP.volume, 1.25) {
		t.Fatalf("unmuted live tab gain = %v, want 1.25 (0.5 * 2.5)", liveFP.volume)
	}
}
