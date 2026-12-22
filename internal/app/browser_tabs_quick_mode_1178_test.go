package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBrowserTabsQuickModeShortcutAndOpenPosition1178(t *testing.T) {
	t.Parallel()
	a := newBrowserOpenTestApp(t)
	first := a.browserActiveTab()
	if first == nil {
		t.Fatal("missing initial browser tab")
	}

	a.bindKey(actQuickBili, 0, keyCombo{ui.Ctrl | ui.Alt, ui.KeyB})
	if len(a.bound(actQuickBili).combos) != 1 || a.bound(actQuickBili).combos[0] != (keyCombo{ui.Ctrl | ui.Alt, ui.KeyB}) {
		t.Fatalf("quick Bilibili shortcut was not bound: %q", a.bound(actQuickBili).name)
	}
	keyActions[actQuickBili].run(a, nil)
	if len(a.browser.tabs) != 2 || a.browserActiveTab() == nil || a.browserActiveTab().mode != modeBili {
		t.Fatalf("quick mode shortcut did not open Bilibili: tabs=%d active=%+v", len(a.browser.tabs), a.browserActiveTab())
	}
	if a.browser.tabs[0] != first || a.browser.tabs[1].mode != modeBili {
		t.Fatalf("default right placement = %+v", a.browser.tabs)
	}

	a.activateBrowserTab(first.id)
	a.setBrowserTabOpenPosition(browserTabsEnd)
	last := a.openModeBrowserTab(modeYouTube, false)
	if a.browser.tabs[len(a.browser.tabs)-1] != last {
		t.Fatalf("end placement did not append: last=%p want=%p tabs=%+v", a.browser.tabs[len(a.browser.tabs)-1], last, a.browser.tabs)
	}

	a.setBrowserTabOpenPosition(browserTabsAfterActive)
	a.activateBrowserTab(first.id)
	first.pinned = true
	pinnedNeighbor := a.openModeBrowserTab(modeHongguo, false)
	if len(a.browser.tabs) < 2 || a.browser.tabs[1] != pinnedNeighbor || a.browser.tabs[0] != first {
		t.Fatalf("pinned boundary placement = %+v", a.browser.tabs)
	}
}

func TestBrowserTabsQuickModeClassicSwitchAndOpenPositionPersists1178(t *testing.T) {
	t.Parallel()
	classic := &app{mode: modeDouyin}
	classic.quickOpenMode(modeBili)
	if classic.mode != modeBili {
		t.Fatalf("classic quick mode = %v, want Bilibili", classic.mode)
	}

	file := filepath.Join(t.TempDir(), "settings.json")
	a := newBrowserOpenTestApp(t)
	a.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(a) })
	a.setBrowserTabOpenPosition(browserTabsEnd)
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}
	next := newBrowserOpenTestApp(t)
	next.loadSettings(file)
	t.Cleanup(func() { stopSettingsSave(next) })
	if next.browserTabOpenPosition() != browserTabsEnd {
		t.Fatalf("open position did not persist: %q", next.browserTabOpenPosition())
	}
}
