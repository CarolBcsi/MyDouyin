package core

import (
	"context"
	"strings"
	"time"

	"douyin/internal/tvbox"
)

// TVBoxQR is EvTVBoxQR's payload: the netdisk code a site's spider waits to
// be scanned, which the pending play or detail request goes on from by itself.
// An empty Image means none is wanted any more.
type TVBoxQR struct {
	Image   string `json:"image"` // data:image/png;base64,…
	Message string `json:"message"`
}

// relayQR sends clients the QR codes the paired engine shows until stop is
// called, which a call to one of its spiders is bracketed with (#1411). The
// engine keeps the dialog of the desktop's MyTV; only its picture, and the
// toast that names the app to scan with, are of use here.
func (t *tvboxMode) relayQR(site tvbox.Site) (stop func()) {
	if site.Type != tvbox.SiteSpider {
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		var shown TVBoxQR
		defer func() {
			if shown.Image != "" {
				t.e.events.Emit(EvTVBoxQR, TVBoxQR{})
			}
		}()
		var cursor int64
		dialog, now := 0, TVBoxQR{}
		for ctx.Err() == nil {
			resp, err := t.svc.CompanionUIEvents(ctx, cursor, 10000)
			if err != nil {
				select {
				case <-ctx.Done():
				case <-time.After(time.Second):
				}
				continue
			}
			if resp == nil {
				return // no engine with dialogs
			}
			if resp.Reset {
				cursor = 0
			}
			cursor = max(cursor, resp.Cursor)
			for _, ev := range resp.Events {
				switch ev.Type {
				case "show", "update":
					if ev.Dialog == nil {
						continue
					}
					if png := dialogPNG(ev.Dialog.Content); png != "" {
						dialog, now.Image = ev.Dialog.ID, "data:image/png;base64,"+png
					}
				case "dismiss":
					if ev.ID == 0 || ev.ID == dialog {
						dialog, now = 0, TVBoxQR{}
					}
				case "toast":
					if msg := strings.TrimSpace(ev.Text); strings.Contains(msg, "扫码") {
						now.Message = msg
					}
				}
			}
			// The first answer replays dialogs long over: only what is open
			// after a whole batch counts.
			if now != shown && (now.Image != "" || shown.Image != "") {
				shown = now
				t.e.events.Emit(EvTVBoxQR, now)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// dialogPNG is the first picture under n: spiders show one only for a code.
func dialogPNG(n *tvbox.CompanionUINode) string {
	if n == nil {
		return ""
	}
	if n.Kind == "image" && n.PNG != "" {
		return n.PNG
	}
	for _, ch := range n.Children {
		if png := dialogPNG(ch); png != "" {
			return png
		}
	}
	return ""
}
