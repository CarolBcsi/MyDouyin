package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestClipboardSuggestionLifetime(t *testing.T) {
	old := watchClipboard
	defer func() { watchClipboard = old }()
	var changed func()
	unsubscribed := false
	watchClipboard = func(fn func()) func() {
		changed = fn
		return func() { unsubscribed = true }
	}
	a := &app{posted: make(chan func(), 8)}
	visible := true
	reads := 0
	value := ""
	tt := ui.NewTester(func(c *ui.Context) {
		if !visible {
			return
		}
		a.suggestClipboard(c, ui.Box(c), func() string {
			reads++
			switch reads {
			case 1:
				changed() // A new clipboard owner during the nested loop.
			case 2:
				a.inTray = true
			}
			return "suggestion"
		}, func(s string) { value = s })
	}, 200, 80)
	drainPost(t, a)
	tt.Frame()
	drainPost(t, a)
	tt.Frame()
	changed()
	if reads != 2 || value != "" || len(a.posted) != 0 {
		t.Fatal("used stale clipboard text or kept reading in the tray")
	}
	a.inTray = false
	tt.Frame()
	drainPost(t, a)
	if reads != 3 || value != "suggestion" {
		t.Fatal("missing clipboard update after tray restore")
	}
	changed()
	visible = false
	tt.Frame()
	drainPost(t, a)
	changed()
	if !unsubscribed || reads != 3 || value != "" || len(a.posted) != 0 {
		t.Fatal("a closed dialog kept its clipboard suggestion or listener")
	}
}

func TestClipboardPasteDismissedDuringRead(t *testing.T) {
	a := &app{posted: make(chan func(), 8)}
	visible := true
	reads := 0
	var tt *ui.Tester
	tt = ui.NewTester(func(c *ui.Context) {
		if visible {
			a.pasteButton(ui.Button(c, "Paste"), func() string {
				reads++
				visible = false
				tt.Frame()
				return "discard"
			}, func(string) { t.Fatal("pasted into a dismissed dialog") })
		}
	}, 200, 80)
	for range 2 {
		if err := tt.Click("Paste"); err != nil {
			t.Fatal(err)
		}
	}
	if reads != 0 || len(a.posted) != 1 {
		t.Fatal("expected a single pending read after two clicks")
	}
	drainPost(t, a)
	if reads != 1 {
		t.Fatal("missing paste")
	}
}
