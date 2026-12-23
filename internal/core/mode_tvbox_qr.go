package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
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

// tvboxHeader, sent as "1", says that the client shows a netdisk's code while
// it waits for a play and opens a site's folders. iOS and the web client send
// none: they get no folders in a search, and no wait for a scan they cannot
// offer (#1411).
const tvboxHeader = "X-MyDouyin-TVBox"

type tvboxClientKey struct{}

func fullTVBoxClient(ctx context.Context) bool { return ctx.Value(tvboxClientKey{}) != nil }

// qrRelay passes the engine's codes on to clients until stopped.
type qrRelay struct {
	cancel context.CancelFunc
	done   chan struct{}
	shown  atomic.Bool // a code was shown
}

func (r *qrRelay) stop() {
	r.cancel()
	<-r.done
}

// relayQR sends clients the QR codes the paired engine shows until stopped,
// which a call to one of its spiders is bracketed with (#1411). The engine
// keeps the dialog of the desktop's MyTV; only its picture, and the toast that
// names the app to scan with, are of use here. With login, a route's name such
// as 优汐智1, it also presses that netdisk's button in the login list the
// config center opens, and closes what that opened when stopped.
func (t *tvboxMode) relayQR(site tvbox.Site, login string) *qrRelay {
	ctx, cancel := context.WithCancel(context.Background())
	r := &qrRelay{cancel: cancel, done: make(chan struct{})}
	if site.Type != tvbox.SiteSpider {
		close(r.done)
		return r
	}
	go func() {
		defer close(r.done)
		var sent TVBoxQR
		dialog, now := 0, TVBoxQR{}
		list, button, pressed := 0, 0, false
		defer func() {
			if sent.Image != "" {
				t.e.events.Emit(EvTVBoxQR, TVBoxQR{})
			}
			if pressed {
				t.closeDialogs(dialog, list)
			}
		}()
		var cursor int64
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
					} else if n := tvbox.PanLoginNode(ev.Dialog.Content, login); n != nil {
						list, button = ev.Dialog.ID, n.ID
					}
				case "dismiss":
					if ev.ID == 0 || ev.ID == dialog {
						dialog, now = 0, TVBoxQR{}
					}
					if ev.ID == list {
						list = 0
					}
				case "toast":
					if msg := strings.TrimSpace(ev.Text); strings.Contains(msg, "扫码") {
						now.Message = msg
					}
				}
			}
			// The first answer replays dialogs long over: only what is open
			// after a whole batch counts.
			if list != 0 && !pressed {
				pressed = true
				_ = t.svc.SendCompanionUIInput(ctx, map[string]any{"dialog": list, "type": "click", "view": button})
			}
			if now != sent && (now.Image != "" || sent.Image != "") {
				sent = now
				if now.Image != "" {
					r.shown.Store(true)
				}
				t.e.events.Emit(EvTVBoxQR, now)
			}
		}
	}()
	return r
}

// closeDialogs closes the engine's dialogs ids, the topmost first, so that a
// code nobody scanned does not stay open there.
func (t *tvboxMode) closeDialogs(ids ...int) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for _, id := range ids {
		if id != 0 {
			_ = t.svc.SendCompanionUIInput(ctx, map[string]any{"dialog": id, "type": "cancel"})
		}
	}
}

// unscanned is a site that wants its netdisk logged in to first.
func unscanned(err error) bool {
	return errors.Is(err, tvbox.ErrNeedInteraction) || errors.Is(err, tvbox.ErrNoPlayableURL) && strings.Contains(err.Error(), "扫码")
}

// playAfterLogin plays episode ei of route once its netdisk is logged in to.
// A spider shows its own code once per run of the engine, so after one missed
// code every play failed at once with nothing to scan (#1411). The
// subscription's config center shows a new one at any time. Nothing tells when
// it has been scanned, so the site is asked again until it plays; without a
// login it answers at once. ok is false when no code came up.
func (t *tvboxMode) playAfterLogin(ctx context.Context, site tvbox.Site, route tvbox.PlayRoute, ei int) (res *tvbox.PlayResult, err error, ok bool) {
	cfg, err := t.config(ctx)
	if err != nil || cfg == nil {
		return nil, err, false
	}
	i := slices.IndexFunc(cfg.Sites, tvbox.IsConfigCenterSite)
	if i < 0 {
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, siteTimeout(site))
	defer cancel()
	card, found := tvbox.FindLoginCard(ctx, t.svc, cfg.Sites[i])
	if !found {
		return nil, nil, false
	}
	relay := t.relayQR(site, route.Flag)
	defer relay.stop()
	if _, err := t.svc.SpiderAction(ctx, cfg.Sites[i], card.Action); err != nil {
		return nil, err, false
	}
	opened := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err(), relay.shown.Load()
		case <-time.After(tvboxScanPoll):
		}
		if !relay.shown.Load() {
			if time.Since(opened) > tvboxCodeWait {
				return nil, nil, false
			}
			continue
		}
		if res, err = t.svc.Play(ctx, site, route.Flag, route.Episodes[ei].URL); !unscanned(err) {
			return res, err, true
		}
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
