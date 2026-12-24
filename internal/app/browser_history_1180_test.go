package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBrowserHistory1180ClassicBackForwardAndNewNavigation(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.browser.on = false
	search := &page{title: "搜索：猫", grid: true, query: "猫"}
	a.pages = append(a.pages, search)

	if !a.classicGoBack() || len(a.pages) != 1 || !a.classicCanGoForward() {
		t.Fatalf("classic back: pages=%d forward=%d", len(a.pages), len(a.classicForward))
	}
	if !a.classicGoForward() || len(a.pages) != 2 || a.cur() != search || a.classicCanGoForward() {
		t.Fatalf("classic forward: pages=%d current=%p forward=%d", len(a.pages), a.cur(), len(a.classicForward))
	}

	if !a.classicGoBack() {
		t.Fatal("classic second back failed")
	}
	a.open(&page{title: "搜索：狗", grid: true, query: "狗"})
	if a.classicCanGoForward() {
		t.Fatal("new classic navigation must clear forward history")
	}
}

func TestBrowserHistory1180GridVideoRestoresOnForward(t *testing.T) {
	t.Parallel()
	for _, browserMode := range []bool{false, true} {
		t.Run(onOff(browserMode, "browser", "classic"), func(t *testing.T) {
			a, _, _ := newTestBrowserApp()
			a.browser.on = browserMode
			a.paused = true
			playing := &page{title: "推荐", grid: true, playing: true, idx: 3, paused: true}
			a.pages = []*page{playing}
			if browserMode {
				a.browser.tabs = []*browserTab{{id: 1, kind: browserTabMode, mode: modeDouyin}}
				a.browser.activeID = 1
			}

			goBack := a.classicGoBack
			goForward := a.classicGoForward
			canForward := a.classicCanGoForward
			if browserMode {
				goBack = a.browserTabGoBack
				goForward = a.browserTabGoForward
				canForward = func() bool { return a.browserTabCanGoForward(a.browserActiveTab()) }
			}
			for round := range 2 {
				if !goBack() || !canForward() || a.cur().playing || len(a.pages) != 1 {
					t.Fatalf("round %d grid back: pages=%d playing=%v canForward=%v", round, len(a.pages), a.cur().playing, canForward())
				}
				if !goForward() || !a.cur().playing || a.cur().idx != 3 || !a.cur().paused || len(a.pages) != 1 || a.cur() != playing {
					t.Fatalf("round %d grid forward: pages=%d page=%+v", round, len(a.pages), a.cur())
				}
			}
		})
	}
}

func TestMouseSideNavigationSettings1180(t *testing.T) {
	t.Parallel()
	a := &app{mouseSideNavigation: true}
	stored := a.current().MouseSideNavigation
	if stored != nil {
		t.Fatalf("default enabled side navigation should omit setting, got %v", *stored)
	}
	a.mouseSideNavigationConfigured = true
	a.mouseSideNavigation = false
	stored = a.current().MouseSideNavigation
	if stored == nil || *stored {
		t.Fatalf("disabled side navigation was not persisted: %v", stored)
	}
	if !(settings{MouseSideNavigation: nil}).equal(settings{MouseSideNavigation: new(true)}) {
		t.Fatal("missing side navigation setting should equal the enabled default")
	}
}

func TestMouseSideNavigationKeyNamesRemainAvailable(t *testing.T) {
	t.Parallel()
	back, backOK := lookupKey(ui.KeyBack)
	forward, forwardOK := lookupKey(ui.KeyForward)
	if !backOK || !forwardOK || back.label != "鼠标侧键（后退）" || forward.label != "鼠标侧键（前进）" {
		t.Fatalf("side key names changed: back=%q forward=%q", back.label, forward.label)
	}
}
