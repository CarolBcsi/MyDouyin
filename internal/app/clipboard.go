package app

import (
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var watchClipboard = func(changed func()) func() {
	if testing.Testing() {
		return func() {}
	}
	return mygo.Clipboard.OnChanged(changed)
}

// Clipboard reads can pump native events. Queue them outside the view and
// check that the field is still mounted both before and after the read.
func (a *app) suggestClipboard(c *ui.Context, field ui.Element, read func() string, apply func(string)) {
	type watch struct {
		off                  func()
		pending, gone, dirty bool
		next                 time.Time
	}
	w := ui.Local(field, "clipboard", func() watch { return watch{} })
	refresh := func() {
		if w.gone || a.quitting {
			return
		}
		w.dirty = true
		if w.pending || a.inTray {
			return
		}
		w.pending = true
		a.post(func() {
			defer func() { w.pending = false }()
			if w.gone || a.quitting || a.inTray {
				return
			}
			w.dirty = false
			raw := read()
			if a.inTray {
				w.dirty = true
			}
			if !w.gone && !a.quitting && !w.dirty {
				apply(raw)
			}
		})
	}
	if w.off == nil {
		w.off = watchClipboard(refresh)
		field.OnUnmount(func() {
			w.gone = true
			w.off()
			apply("")
		})
		w.dirty = true
	}
	// Some Linux desktops do not announce clipboard ownership changes.
	if runtime.GOOS == "linux" && !a.inTray {
		if !c.Now().Before(w.next) {
			w.next = c.Now().Add(1500 * time.Millisecond)
			w.dirty = true
		}
		c.After(w.next.Sub(c.Now()))
	}
	if w.dirty && !w.pending && !a.inTray {
		refresh()
	}
}

func (a *app) pasteButton(button ui.Element, read func() string, apply func(string)) {
	if !button.Clicked() {
		return
	}
	pending := ui.Local(button, "paste", func() bool { return false })
	if *pending {
		return
	}
	*pending = true
	button.OnUnmount(func() { *pending = false })
	a.post(func() {
		defer func() { *pending = false }()
		if *pending && !a.quitting && !a.inTray {
			text := read()
			if *pending && !a.quitting && !a.inTray {
				apply(text)
			}
		}
	})
}
