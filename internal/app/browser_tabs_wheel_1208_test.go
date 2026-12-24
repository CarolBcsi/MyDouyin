package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

// wheelTabsApp is 推荐 in the first of three tabs, the two others MyBili
// in the background.
func wheelTabsApp(t *testing.T) (*app, *ui.Tester) {
	t.Helper()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	a.openModeBrowserTab(modeBili, true)
	a.openModeBrowserTab(modeBili, true)
	tt := newTester(a)
	tt.Frame()
	tt.Frame()
	return a, tt
}

func activeTabIndex(a *app) int { return a.browserTabIndex(a.browser.activeID) }

// #1208: off, as it starts, a modifier and the wheel switch no tab.
func TestBrowserWheelSwitchOffByDefault1208(t *testing.T) {
	t.Parallel()
	a, tt := wheelTabsApp(t)
	if a.browser.wheelKey != browserWheelOff {
		t.Fatalf("wheel switching starts as %q, want off", a.browser.wheelKey)
	}
	for _, mods := range []ui.Modifiers{ui.Ctrl, ui.Alt, ui.Shift} {
		tt.HoldModifiers(mods)
		tt.Wheel(400, 24, 0, 120)
		tt.Wheel(550, 400, 0, 120)
		tt.Frame()
	}
	if i := activeTabIndex(a); i != 0 {
		t.Fatalf("switched to tab %d with wheel switching off", i)
	}
}

// #1208: with Alt chosen, Alt + wheel anywhere in the window, 推荐's
// picture too, goes down to the next tab and up to the one before, or the
// other way round reversed; the wheel without Alt still steps 推荐.
func TestBrowserWheelSwitchAltAnywhere1208(t *testing.T) {
	t.Parallel()
	a, tt := wheelTabsApp(t)
	a.browser.wheelKey = browserWheelAlt
	p := a.cur()

	tt.HoldModifiers(ui.Alt)
	tt.Wheel(550, 400, 0, 120)
	tt.Frame()
	if i := activeTabIndex(a); i != 1 || p.idx != 0 {
		t.Fatalf("Alt + wheel down over 推荐: tab %d, video %d; want tab 1, video 0", i, p.idx)
	}
	tt.Wheel(550, 400, 0, -120)
	tt.Frame()
	if i := activeTabIndex(a); i != 0 {
		t.Fatalf("Alt + wheel up: tab %d, want 0", i)
	}

	a.browser.wheelReverse = true
	tt.Wheel(550, 400, 0, -120)
	tt.Frame()
	if i := activeTabIndex(a); i != 1 {
		t.Fatalf("reversed, Alt + wheel up: tab %d, want 1", i)
	}
	tt.Wheel(550, 400, 0, 120)
	tt.Frame()
	if i := activeTabIndex(a); i != 0 {
		t.Fatalf("reversed, Alt + wheel down: tab %d, want 0", i)
	}

	tt.HoldModifiers(0)
	tt.Wheel(550, 400, 0, 120)
	tt.Frame()
	if i := activeTabIndex(a); i != 0 || p.idx != 1 {
		t.Fatalf("plain wheel: tab %d, video %d; want tab 0, the next video", i, p.idx)
	}
}

// #1208 with #965: Ctrl switches tabs over the tab bar and zooms the window
// everywhere else while both are on; with the zoom off, Ctrl switches
// anywhere.
func TestBrowserWheelSwitchCtrlSharesWithZoom1208(t *testing.T) {
	t.Parallel()
	a, tt := wheelTabsApp(t)
	a.browser.wheelKey = browserWheelCtrl
	a.wheelZoom = true

	tt.HoldModifiers(ui.Ctrl)
	tt.Wheel(400, 24, 0, 120)
	tt.Frame()
	if i := activeTabIndex(a); i != 1 || !zoomIs(a.zoomScale(), 1) {
		t.Fatalf("Ctrl + wheel over the tab bar: tab %d, zoom %v; want tab 1 at 100%%", i, a.zoomScale())
	}
	tt.Wheel(550, 400, 0, -120)
	tt.Frame()
	if i := activeTabIndex(a); i != 1 || !zoomIs(a.zoomScale(), 1.1) {
		t.Fatalf("Ctrl + wheel below it: tab %d, zoom %v; want tab 1 at 110%%", i, a.zoomScale())
	}

	a.wheelZoom = false
	tt.Wheel(550, 400, 0, 120)
	tt.Frame()
	if i := activeTabIndex(a); i != 2 || !zoomIs(a.zoomScale(), 1.1) {
		t.Fatalf("zoom off, Ctrl + wheel below the bar: tab %d, zoom %v; want tab 2 at 110%%", i, a.zoomScale())
	}
}

// #1208: a touchpad's small moves add up to a notch before they switch one
// tab, and its fling's momentum switches none.
func TestBrowserWheelSwitchTouchpadThreshold1208(t *testing.T) {
	t.Parallel()
	a, _ := wheelTabsApp(t)
	a.browser.wheelKey = browserWheelShift
	swipe := func(dy float32, momentum bool) bool {
		return a.browserWheelSwitch(ui.InputEvent{Kind: ui.InputScroll, DY: dy, Mods: ui.Shift, Precise: true, Momentum: momentum}, false)
	}
	for range 2 {
		if !swipe(15, false) {
			t.Fatal("Shift + touchpad not taken")
		}
	}
	if i := activeTabIndex(a); i != 0 {
		t.Fatalf("30 of a touchpad switched to tab %d", i)
	}
	swipe(15, false)
	if i := activeTabIndex(a); i != 1 {
		t.Fatalf("45 of a touchpad: tab %d, want 1", i)
	}
	for range 10 {
		swipe(60, true)
	}
	if i := activeTabIndex(a); i != 1 {
		t.Fatalf("momentum switched to tab %d", i)
	}
	if a.browserWheelSwitch(ui.InputEvent{Kind: ui.InputScroll, DY: 120, Mods: ui.Shift | ui.Ctrl}, false) {
		t.Fatal("Ctrl + Shift taken as Shift")
	}

	a.closeOtherBrowserTabs(a.browser.activeID)
	if a.browserWheelSwitch(ui.InputEvent{Kind: ui.InputScroll, DY: 120, Mods: ui.Shift}, false) {
		t.Fatal("taken with one tab left")
	}
}

func TestBrowserWheelSwitchSettings1208(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.wheelZoom = true
	a.openSettings(settingsLook)
	tt := newTester(a)
	tt.Frame()
	if tt.HasText("反转滚轮切换方向") {
		t.Fatal("reverse shown while wheel switching is off")
	}
	clickScrolled(t, tt, "Ctrl")
	tt.Frame()
	if a.browser.wheelKey != browserWheelCtrl {
		t.Fatalf("picked %q, want ctrl", a.browser.wheelKey)
	}
	if !tt.HasText("与 Ctrl + 滚轮缩放界面同时开启") {
		t.Fatal("no notice of Ctrl shared with the zoom")
	}
	clickScrolled(t, tt, "反转滚轮切换方向开关")
	tt.Frame()
	if !a.browser.wheelReverse {
		t.Fatal("reverse switch did not turn on")
	}
	clickScrolled(t, tt, "Alt")
	tt.Frame()
	if a.browser.wheelKey != browserWheelAlt || tt.HasText("与 Ctrl + 滚轮缩放界面同时开启") {
		t.Fatalf("Alt: key %q, notice still shown %v", a.browser.wheelKey, tt.HasText("与 Ctrl + 滚轮缩放界面同时开启"))
	}

	file := filepath.Join(t.TempDir(), "settings.json")
	s := newBrowserOpenTestApp(t)
	s.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(s) })
	s.browser.wheelKey, s.browser.wheelReverse = browserWheelAlt, true
	s.saveSettings()
	if err := s.flushSettings(); err != nil {
		t.Fatal(err)
	}
	var saved settings
	raw, _ := os.ReadFile(file)
	if err := json.Unmarshal(raw, &saved); err != nil || saved.BrowserWheelSwitchKey != "alt" || !saved.BrowserWheelReverse {
		t.Fatalf("not saved: %s", raw)
	}
	next := newBrowserOpenTestApp(t)
	next.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(next) })
	if next.browser.wheelKey != browserWheelAlt || !next.browser.wheelReverse {
		t.Fatalf("restart: key %q reverse %v", next.browser.wheelKey, next.browser.wheelReverse)
	}
}
