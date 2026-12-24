package app

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"douyin/internal/hub"

	"github.com/egoist/mygo/ui"
)

// quickPanelRows are the channels 快速打开频道 shows, from the top down.
func quickPanelRows(a *app, tt *ui.Tester) []string {
	type row struct {
		name string
		y    float32
	}
	var rows []row
	for _, m := range a.quickChannels() {
		name := a.modeAboutOf(m).short
		if r, ok := tt.Find("在新标签页打开" + name); ok {
			rows = append(rows, row{name, r.Y})
		}
	}
	slices.SortFunc(rows, func(x, y row) int { return int(x.y - y.y) })
	names := make([]string, len(rows))
	for i, r := range rows {
		names[i] = r.name
	}
	return names
}

// A right click on +, along the top or in the sidebar, offers the five
// channels most used, and every other one under 更多频道; a click opens one in
// a new tab. A pinned channel stays in front, through a restart too (#1346).
func TestBrowserQuickPanel1346(t *testing.T) {
	t.Parallel()
	for _, layout := range []browserTabLayout{browserTabsTop, browserTabsSide} {
		t.Run(string(layout), func(t *testing.T) {
			a := newQuickPluginApp(t, `{"browserMode":true,"browserTabLayout":"`+string(layout)+`","hiddenModes":["renren"],"channelUses":{"zhihu":3}}`)
			for i := range 4 {
				a.hub.Record(hub.Item{Source: hub.Bili, ID: fmt.Sprint("BV", i), Title: "视频"})
				a.hub.Record(hub.Item{Source: "gone", ID: fmt.Sprint(i), Title: "已卸载插件的视频"})
			}
			a.hub.Record(hub.Item{Source: hub.YouTube, ID: "yt", Title: "视频"})
			tt := newTester(a)
			tt.Frame()
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			open := func() {
				t.Helper()
				if err := tt.RightClick("新建标签页"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}

			open()
			if got, want := quickPanelRows(a, tt), []string{"B站", "知乎", "YouTube", "抖音", "红果"}; !slices.Equal(got, want) {
				t.Fatalf("channels %q, want %q", got, want)
			}
			click("更多频道")
			if got := quickPanelRows(a, tt); len(got) != len(a.quickChannels()) || !slices.Contains(got, "漫画") || slices.Contains(got, "人人") {
				t.Fatalf("更多频道 shows %q", got)
			}
			click("把漫画固定在前面")
			if got := quickPanelRows(a, tt); got[0] != "漫画" || got[1] != "B站" {
				t.Fatalf("with 漫画 pinned: %q", got)
			}
			n := len(a.browser.tabs)
			click("在新标签页打开知乎")
			if cur := a.browserActiveTab(); len(a.browser.tabs) != n+1 || cur.pluginID != "zhihu" || len(quickPanelRows(a, tt)) != 0 {
				t.Fatalf("%d tabs, active %+v, panel %q; want 知乎 in a new tab and no panel", len(a.browser.tabs), cur, quickPanelRows(a, tt))
			}
			click("新建标签页") // the left button
			if !a.browserActiveIsNewTab() || len(quickPanelRows(a, tt)) != 0 {
				t.Fatal("a click on + did not just open a new tab page")
			}

			open()
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if got := quickPanelRows(a, tt); len(got) != 0 {
				t.Fatalf("Esc left %q", got)
			}
			open()
			tt.ClickAt(1000, 700)
			tt.Frame()
			if got := quickPanelRows(a, tt); len(got) != 0 {
				t.Fatalf("a click outside left %q", got)
			}

			open()
			click("在新标签页打开知乎") // 5 to B站's 4 by now
			a.incognito = true
			for range 2 { // these do not count
				open()
				click("在新标签页打开B站")
			}
			a.incognito = false
			open()
			if got := quickPanelRows(a, tt); got[1] != "知乎" || got[2] != "B站" {
				t.Fatalf("with 知乎 opened once more: %q", got)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			if err := a.flushSettings(); err != nil {
				t.Fatal(err)
			}
			saved, err := os.ReadFile(a.settingsFile)
			if err != nil {
				t.Fatal(err)
			}
			a = newQuickPluginApp(t, string(saved))
			tt = newTester(a)
			tt.Frame()
			open()
			if got := quickPanelRows(a, tt); len(got) != quickChannelCount || got[0] != "漫画" || got[1] != "知乎" {
				t.Fatalf("after a restart: %q, want 漫画 in front, then 知乎", got)
			}
		})
	}
}

// The panel keeps inside a small window full of tabs (#1346). Find cuts what
// it finds at the window's edges, so the panel must stand clear of them.
func TestBrowserQuickPanelStaysInside1346(t *testing.T) {
	t.Parallel()
	for _, layout := range []browserTabLayout{browserTabsTop, browserTabsSide} {
		a := newQuickPluginApp(t, `{"browserMode":true,"browserTabLayout":"`+string(layout)+`"}`)
		for range 30 {
			a.openModeBrowserTab(modeBili, true)
		}
		a.openNewBrowserTab() // a video goes to 网页全屏 in a window this small
		const w, h, edge = 420, 320, 8
		tt := newTesterSized(a, w, h)
		tt.Frame()
		if layout == browserTabsTop { // the + stands after the last tab
			tt.Advance(time.Second)
			a.browser.topScroll.ScrollTo(a.browser.topScroll.MaxX, 0, ui.Smooth)
			tt.Frame()
			tt.Advance(time.Second)
		}
		if err := tt.RightClick("新建标签页"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("更多频道"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if r, ok := tt.Find("快速打开频道"); !ok || r.X < edge || r.Y < edge || r.X+r.W > w-edge || r.Y+r.H > h-edge {
			t.Fatalf("%s: panel at %+v in %dx%d", layout, r, w, h)
		}
		if _, ok := tt.Find("收起"); !ok {
			t.Fatalf("%s: no 收起 in the panel", layout)
		}
	}
}
