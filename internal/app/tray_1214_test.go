package app

import (
	"testing"
	"time"
)

// #1214: When macOS has a stale hidden status item (not blocked by System
// Settings), makeTray calls SetVisible(true) to bring it back, and hideToTray
// hides the Dock as normal.
func TestTrayRecoversStaleHiddenVisibility1214(t *testing.T) {
	t.Parallel()
	tr := &fakeTray{hidden: true}
	dockVisible := true
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		newTray:      func() (trayHandle, error) { return tr, nil },
		setDockVisFn: func(v bool) { dockVisible = v },
	})
	a.closeToTray = true
	if !a.keepInTray() || !a.hideToTray() {
		t.Fatal("hideToTray returned false")
	}
	if tr.setVisibleRuns == 0 || !tr.Visible() {
		t.Fatalf("stale hidden tray not restored: setVisibleRuns=%d visible=%v", tr.setVisibleRuns, tr.Visible())
	}
	if dockVisible {
		t.Fatal("Dock stayed visible even though tray recovered cleanly")
	}
}

// #1214: When macOS Menu Bar settings suppress the tray icon (Visible stays
// false even after SetVisible(true)), hideToTray keeps the Dock icon visible
// so clicking the Dock icon restores the window via OnActivate, and
// setAlwaysShowTray notifies the user.
func TestTrayBlockedBySystemKeepsDockVisible1214(t *testing.T) {
	t.Parallel()
	tr := &fakeTray{hidden: true, visibleBlocked: true}
	dockVisible := true
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 4),
		newTray:      func() (trayHandle, error) { return tr, nil },
		setDockVisFn: func(v bool) { dockVisible = v },
	})
	a.setAlwaysShowTray(true)
	if a.toast == "" {
		t.Fatal("expected warning toast when alwaysShowTray icon is hidden by macOS")
	}
	a.closeToTray = true
	if !a.keepInTray() || !a.hideToTray() {
		t.Fatal("hideToTray returned false")
	}
	if !dockVisible {
		t.Fatal("Dock was hidden while tray icon is suppressed by macOS; user would be locked out")
	}
	// Clicking the Dock icon reopens the window cleanly.
	a.reopened(false)
	(<-a.posted)()
	if a.inTray {
		t.Fatal("reopened did not restore window from tray")
	}
}

// #1214: When the tray icon is clipped behind a MacBook notch (Occluded=true)
// or becomes occluded after layout, hideToTray keeps or restores the Dock icon.
// When the system hides the tray via OnVisibleChange(false) while in tray,
// the Dock icon is restored immediately. 老板键 still hides the Dock.
func TestTrayOccludedAndVisibleChangeRestoreDock1214(t *testing.T) {
	t.Parallel()
	t.Run("occluded before hide", func(t *testing.T) {
		tr := &fakeTray{occluded: true}
		dockVisible := true
		a := withRoots(&app{
			pages:        []*page{stub("推荐", 1)},
			newTray:      func() (trayHandle, error) { return tr, nil },
			setDockVisFn: func(v bool) { dockVisible = v },
		})
		a.closeToTray = true
		if !a.keepInTray() || !a.hideToTray() {
			t.Fatal("hideToTray returned false")
		}
		if !dockVisible {
			t.Fatal("Dock was hidden while tray icon is occluded behind notch")
		}
	})

	t.Run("occluded after layout recheck", func(t *testing.T) {
		tr := &fakeTray{}
		dockVisible := true
		posted := make(chan func(), 4)
		a := withRoots(&app{
			pages:         []*page{stub("推荐", 1)},
			posted:        posted,
			trayCheckWait: 10 * time.Millisecond,
			newTray:       func() (trayHandle, error) { return tr, nil },
			setDockVisFn:  func(v bool) { dockVisible = v },
		})
		t.Cleanup(a.cancelTrayVisCheck)
		a.closeToTray = true
		if !a.keepInTray() || !a.hideToTray() {
			t.Fatal("hideToTray returned false")
		}
		if dockVisible {
			t.Fatal("expected Dock hidden initially while fresh tray appears reachable")
		}
		tr.occluded = true
		select {
		case fn := <-posted:
			fn()
		case <-time.After(time.Second):
			t.Fatal("post-layout occlusion recheck did not fire")
		}
		if !dockVisible {
			t.Fatal("Dock was not restored after post-layout occlusion detected")
		}
	})

	t.Run("OnVisibleChange false restores Dock", func(t *testing.T) {
		tr := &fakeTray{}
		dockVisible := true
		posted := make(chan func(), 4)
		a := withRoots(&app{
			pages:        []*page{stub("推荐", 1)},
			posted:       posted,
			newTray:      func() (trayHandle, error) { return tr, nil },
			setDockVisFn: func(v bool) { dockVisible = v },
		})
		a.closeToTray = true
		if !a.keepInTray() || !a.hideToTray() {
			t.Fatal("hideToTray returned false")
		}
		if dockVisible {
			t.Fatal("expected Dock hidden while tray is reachable")
		}
		tr.hidden = true
		tr.onVisible(false)
		(<-posted)()
		if !dockVisible {
			t.Fatal("OnVisibleChange(false) did not restore Dock icon")
		}
	})

	t.Run("bossKey still hides Dock even when tray occluded", func(t *testing.T) {
		tr := &fakeTray{occluded: true}
		dockVisible := true
		a := withRoots(&app{
			pages:        []*page{stub("推荐", 1)},
			newTray:      func() (trayHandle, error) { return tr, nil },
			setDockVisFn: func(v bool) { dockVisible = v },
		})
		a.bossKey()
		if !a.bossHidden || dockVisible {
			t.Fatalf("bossKey: bossHidden=%v dockVisible=%v, want true/false", a.bossHidden, dockVisible)
		}
		a.bossKey()
		if a.bossHidden || !dockVisible {
			t.Fatalf("bossKey restore: bossHidden=%v dockVisible=%v, want false/true", a.bossHidden, dockVisible)
		}
	})
}
