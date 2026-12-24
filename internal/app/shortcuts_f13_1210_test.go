package app

import (
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

// #1210: F13–F24 bind, parse, persist, qualify as global hotkeys (alone or
// with any combination of Ctrl/Alt/Shift/Super), trigger in-app actions, and
// can be picked directly in 设置 without a physical F13–F24 key.
func TestShortcutsF13ToF24AndManualPicker1210(t *testing.T) {
	t.Parallel()
	for k := ui.KeyF13; k <= ui.KeyF24; k++ {
		want := fmt.Sprintf("F%d", k-ui.KeyF1+1)
		got, ok := parseCombos("Ctrl+Shift+Super+" + want)
		if !ok || len(got) != 1 || got[0] != (keyCombo{ui.Ctrl | ui.Shift | ui.Super, k}) {
			t.Fatalf("parseCombos(%q) = (%v, %v)", want, got, ok)
		}
		if !globalKeyOK(keyCombo{0, k}) || !globalKeyOK(got[0]) {
			t.Fatalf("globalKeyOK rejected %s", want)
		}
		if acc := got[0].accelerator(); acc == "" {
			t.Fatalf("empty accelerator for %s", want)
		}
	}

	file := filepath.Join(t.TempDir(), "settings.json")
	a := newBrowserChromeTestApp()
	a.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(a) })
	a.openSettings(settingsKeys)
	tt := newTester(a)
	tt.Frame()

	// Record Ctrl + Shift + Super (Win/⌘) + F14 purely by clicking modifiers
	// and the F13–F24 picker, then verify it triggers and persists.
	clickScrolled(t, tt, "修改新建标签页的快捷键")
	tt.Frame()
	superLabel := onOff(runtime.GOOS == "darwin", "⌘", "Win")
	for _, lbl := range []string{"手动按住 Ctrl", "手动按住 Shift", "手动按住 " + superLabel, "展开 F13–F24 按键选择"} {
		clickScrolled(t, tt, lbl)
		tt.Frame()
	}
	clickScrolled(t, tt, "选择按键 F14")
	tt.Frame()

	wantCombo := keyCombo{ui.Ctrl | ui.Shift | ui.Super, ui.KeyF14}
	if got := a.bound(actBrowserNewTab).combos; len(got) != 1 || got[0] != wantCombo {
		t.Fatalf("bound actBrowserNewTab = %v, want [%v]", got, wantCombo)
	}

	// Trigger the F14 combo in browser mode.
	a.settingsOpen = false
	a.setBrowserMode(true)
	tt.Frame()
	before := len(a.browser.tabs)
	tt.Key(wantCombo.mods, wantCombo.key)
	tt.Frame()
	if len(a.browser.tabs) != before+1 {
		t.Fatalf("tabs = %d after %v, want %d", len(a.browser.tabs), wantCombo, before+1)
	}

	// Persist across reload.
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}
	reloaded := newBrowserChromeTestApp()
	reloaded.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(reloaded) })
	if got := reloaded.bound(actBrowserNewTab).combos; len(got) != 1 || got[0] != wantCombo {
		t.Fatalf("reloaded actBrowserNewTab = %v, want [%v]", got, wantCombo)
	}
}
