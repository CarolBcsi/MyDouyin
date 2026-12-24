package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// #1211: 自定义 takes any whole number of minutes from 1 to 1440, typed in
// 设置, and keeps it across a restart; anything else is turned away and
// leaves the minutes set.
func TestBrowserSleepCustomMinutes1211(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	a.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(a) })
	tt := ui.NewTester(func(c *ui.Context) {
		testViewMu.Lock()
		defer testViewMu.Unlock()
		a.view(c)
	}, 1100, 960)
	a.openSettings(settingsLook)
	a.settingsQuery = "休眠"
	tt.Frame()
	if tt.HasText("自定义休眠分钟数") {
		t.Fatal("custom minutes field shown before 自定义 is chosen")
	}

	if err := tt.Click("自定义"); err != nil {
		t.Fatalf("click 自定义: %v; texts=%q", err, tt.Texts())
	}
	tt.Frame()
	if err := tt.Click("自定义休眠分钟数输入框"); err != nil {
		t.Fatalf("focus the minutes: %v", err)
	}
	tt.Type("3")
	tt.Frame()
	if err := tt.Click("应用"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.browser.sleepMinutes != 3 {
		t.Fatalf("typed 3, sleepMinutes = %d", a.browser.sleepMinutes)
	}

	for _, bad := range []string{"0", "1441", "-5", "2.5", "abc", ""} {
		a.browser.sleepDraft = bad
		if err := tt.Click("应用"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if a.browser.sleepMinutes != 3 || a.browser.sleepDraft != "3" {
			t.Fatalf("%q: sleepMinutes %d, field %q; want 3 kept", bad, a.browser.sleepMinutes, a.browser.sleepDraft)
		}
	}
	a.browser.sleepDraft = "120"
	if err := tt.Click("应用"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.browser.sleepMinutes != 120 {
		t.Fatalf("120: sleepMinutes = %d", a.browser.sleepMinutes)
	}

	flushTestSettings(t, a)
	next := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	next.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(next) })
	if next.browser.sleepMinutes != 120 || next.browserSleepChoice() != "自定义" {
		t.Fatalf("restart: sleepMinutes %d, choice %q", next.browser.sleepMinutes, next.browserSleepChoice())
	}

	if err := tt.Click("30 分钟"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.browser.sleepMinutes != 30 || tt.HasText("自定义休眠分钟数") {
		t.Fatalf("30 分钟: sleepMinutes %d, custom field still shown %v", a.browser.sleepMinutes, tt.HasText("自定义休眠分钟数"))
	}
}

// #1211: after custom minutes idle a background tab sleeps, unless 禁止自动
// 休眠此标签页 is checked on it; 休眠此标签页 still sleeps that one at once.
func TestBrowserNoAutoSleepTab1211(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	a.setBrowserMode(true)
	a.browser.sleepMinutes = 3
	idle := a.openModeBrowserTab(modeBili, false)
	kept := a.openModeBrowserTab(modeYouTube, false)
	a.openNewBrowserTab()

	tt := newTester(a)
	tt.Frame()
	if err := tt.RightClick(a.browserTabTitle(kept)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("禁止自动休眠此标签页"); err != nil {
		t.Fatalf("choose 禁止自动休眠此标签页: %v; menu=%v", err, tt.Menu())
	}
	tt.Frame()
	if !kept.noAutoSleep {
		t.Fatal("the menu did not mark the tab")
	}

	now = now.Add(2 * time.Minute)
	a.browserTickBackgroundTabs(now)
	if idle.sleeping {
		t.Fatal("slept after 2 of 3 minutes")
	}
	now = now.Add(2 * time.Minute)
	a.browserTickBackgroundTabs(now)
	if !idle.sleeping || kept.sleeping {
		t.Fatalf("after 4 minutes: idle sleeping %v, kept sleeping %v; want true, false", idle.sleeping, kept.sleeping)
	}

	saved, groups, active := a.browserExportSavedSession()
	restored, _, _ := newTestBrowserApp()
	restored.setBrowserMode(true)
	restored.browserRestoreSavedSession(saved, groups, active)
	marked := 0
	for _, tab := range restored.browser.tabs {
		if tab.noAutoSleep != (tab.kind == browserTabMode && tab.mode == modeYouTube) {
			t.Fatalf("restored %v tab marked %v", tab.mode, tab.noAutoSleep)
		}
		if tab.noAutoSleep {
			marked++
		}
	}
	if marked != 1 {
		t.Fatalf("%d restored tabs marked, want the YouTube one", marked)
	}

	if err := tt.RightClick(a.browserTabTitle(kept)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("休眠此标签页"); err != nil {
		t.Fatalf("choose 休眠此标签页: %v; menu=%v", err, tt.Menu())
	}
	tt.Frame()
	if !kept.sleeping {
		t.Fatal("休眠此标签页 did not sleep a tab kept from auto-sleep")
	}
}
