package plugin

import (
	"context"
	"strings"
	"testing"
	"time"
)

// #1563: an account of the international edition signs in on rednote.com, and
// only webapi.rednote.com takes its session. Every request then goes to that
// site, after a restart too; the plugin's own QR code is the mainland site's.
func TestXHSImportsARedNoteSession1563(t *testing.T) {
	t.Parallel()
	a1 := strings.Repeat("a", 52)
	for name, paste := range map[string]string{
		"web sign-in": `{"url":"https://www.rednote.com/","cookie":"a1=` + a1 + `; web_session=overseas"}`,
		"curl":        "curl 'https://webapi.rednote.com/api/sns/web/v2/user/me' -b 'a1=" + a1 + "; web_session=overseas'",
		"bare cookie": "a1=" + a1 + "; web_session=overseas",
	} {
		t.Run(name, func(t *testing.T) {
			site, dir := newXHSSite(t, confirmInBody), t.TempDir()
			inst := site.open(t, dir)
			if err := inst.ImportCookie(paste); err != nil {
				t.Fatal(err)
			}
			xhsSignedIn(t, "after import", inst)
			_ = inst.Close()

			site.take()
			inst = site.open(t, dir)
			xhsSignedIn(t, "after a restart", inst)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if _, err := inst.HomeFeed(ctx, ""); err != nil {
				t.Fatal(err)
			}
			api := 0
			for _, r := range site.take() {
				if r.host == "webapi.rednote.com" {
					api++
				}
				if strings.HasSuffix(r.host, ".xiaohongshu.com") && r.host != "pages.xiaohongshu.com" {
					t.Errorf("a RedNote account asked %s%s", r.host, r.path)
				}
			}
			if api < 2 {
				t.Errorf("%d requests to webapi.rednote.com, want user/me and the feed", api)
			}

			if _, err := inst.QRSessionStart(ctx); err != nil {
				t.Fatal(err)
			}
			for _, r := range site.take() {
				if strings.HasSuffix(r.path, "/qrcode/create") && r.host != "edith.xiaohongshu.com" {
					t.Errorf("QR code made on %s", r.host)
				}
			}
		})
	}
}
