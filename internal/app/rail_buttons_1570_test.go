package app

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// #1570: 设置 takes buttons off the rail beside the video and puts 下载 on it,
// which is not there at first; the author and 更多 stay. It is kept.
func TestRailButtons1570(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	rail := func(a *app, height int) *ui.Tester {
		p := a.pages[0]
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Background(ui.RGB(20, 20, 24)).Children(func() { a.rail(c, p, p.list[0], float32(height), 1, true) })
		}, 400, height)
		tt.Frame()
		return tt
	}
	shows := func(what string, tt *ui.Tester, want map[string]bool) {
		t.Helper()
		for label, on := range want {
			if _, ok := tt.Find(label); ok != on {
				t.Errorf("%s: %s shown %v", what, label, ok)
			}
		}
	}

	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsFile: file})
	shows("at first", rail(a, 760), map[string]bool{"点赞": true, "评论": true, "收藏": true, "分享": true, "听抖音": true, "更多": true, "下载": false})

	a.openModeSettings(modeDouyin)
	tt := newTester(a)
	tt.Frame()
	clickScrolled(t, tt, "右侧功能栏")
	for _, label := range []string{"评论", "分享", "听抖音", "下载"} {
		clickScrolled(t, tt, "显示 "+label)
		tt.Frame()
	}
	tt.Advance(time.Second) // the switches have slid
	tt.Frame()
	for _, b := range railButtons {
		in, ok := tt.AccessByRole(ui.RoleSwitch, "显示 "+b.label)
		if !ok || in.Checked != a.railShows(b.id) {
			t.Errorf("%s's switch is %v, the rail shows it %v", b.label, in.Checked, a.railShows(b.id))
		}
	}
	shot(t, tt, "1570-settings.png")
	flushTestSettings(t, a)

	next := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	next.loadSettings(file)
	tt = rail(next, 760)
	shot(t, tt, "1570-rail.png")
	shows("chosen", tt, map[string]bool{"点赞": true, "评论": false, "收藏": true, "分享": false, "听抖音": false, "更多": true, "下载": true})
	next.listen = true
	tt.Frame()
	shows("听抖音 on", tt, map[string]bool{"听抖音": true})

	// The rail with every button fits a stage of any height it fitted before.
	next.listen, next.railFlipped = false, map[string]bool{"download": true}
	for _, h := range []int{480, 560, 620, 700, 760} {
		tt := rail(next, h)
		if r, ok := tt.Find("作者主页"); !ok || r.Y < 0 {
			t.Errorf("%d high, the author is at %v", h, r.Y)
		}
	}
}

// The rail's 下载 saves the video in one press, once it is ready (#1570).
func TestRailDownload1570(t *testing.T) {
	t.Parallel()
	p := stub("推荐", 1)
	s := p.list[0]
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "gone", http.StatusNotFound) })
	a := withRoots(&app{pages: []*page{p}, dir: t.TempDir(), c: c, railFlipped: map[string]bool{"download": true}})
	tt := newTester(a)
	click(t, tt, "下载")
	tt.Frame()
	if s.saved != "" {
		t.Fatal("saving before the video is ready")
	}
	ready(t, s)
	tt.Frame()
	shot(t, tt, "1570-stage.png")
	click(t, tt, "下载")
	if s.saved != "保存中…" || a.paused {
		t.Fatalf("after a press: saved %q, paused %v", s.saved, a.paused)
	}
}
