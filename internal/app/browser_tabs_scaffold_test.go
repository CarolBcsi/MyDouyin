package app

import "testing"

func TestBrowserTabsScaffold(t *testing.T) {
	t.Parallel()
	a := &app{mode: modeDouyin}
	if a.browser.on {
		t.Fatal("browser mode should default to off in classic mode")
	}
	a.setBrowserMode(true)
	if !a.browser.on || len(a.browser.tabs) != 1 {
		t.Fatalf("expected 1 initial tab when enabling browser mode, got on=%v tabs=%d", a.browser.on, len(a.browser.tabs))
	}
	nt := a.openNewBrowserTab()
	if len(a.browser.tabs) != 2 || a.browser.activeID != nt.id || !a.browserActiveIsNewTab() {
		t.Fatalf("expected active new tab, got tabs=%d active=%d", len(a.browser.tabs), a.browser.activeID)
	}
	a.closeBrowserTab(nt.id)
	if len(a.browser.tabs) != 1 {
		t.Fatalf("expected 1 tab after closing new tab, got %d", len(a.browser.tabs))
	}
	a.setBrowserMode(false)
	if a.browser.on {
		t.Fatal("expected browser mode off")
	}
}
