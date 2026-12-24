package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/fq"
	"douyin/internal/hg"
	"douyin/internal/hub"
	livepkg "douyin/internal/live"
	"douyin/internal/plugin"
	"douyin/internal/rr"
	"douyin/internal/tvbox"
	"douyin/internal/xm"
	"douyin/internal/yt"
)

func newBrowserOpenTestApp(t *testing.T) *app {
	t.Helper()
	dir := t.TempDir()
	b := newBiliApp(bili.Config{})
	y := newYTApp(yt.Config{})
	y.svc = &stubYTService{}
	h := newHGApp(hg.Config{})
	f := newFQApp(fq.Config{Dir: dir})
	a := &app{
		mode:           modeDouyin,
		bili:           b,
		yt:             y,
		hg:             h,
		fq:             f,
		newBiliService: func(bili.Config) bili.Service { return nil },
		newYTService:   func(yt.Config) yt.Service { return y.svc },
		newHGService:   func(hg.Config) (hg.Service, error) { return nil, nil },
		newFQService:   func(fq.Config) (*fq.Service, error) { return nil, nil },
	}
	a.setBrowserMode(true)
	return a
}

func TestBrowserTabsOmniboxRoutingForegroundAndBackground(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		input     string
		wantMode  appMode
		wantTitle string
		check     func(t *testing.T, a *app, tab *browserTab)
	}{
		{
			name:      "bili-bvid",
			input:     "BV1xx411c7mD",
			wantMode:  modeBili,
			wantTitle: "BV1xx411c7mD",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.bili == nil || tab.bili.top() == nil || tab.bili.top().kind != biliPagePlayer || tab.bili.top().video.BVID != "BV1xx411c7mD" {
					t.Fatalf("expected bili player for BV1xx411c7mD, got %+v", tab.bili)
				}
			},
		},
		{
			name:      "bili-av",
			input:     "av170001",
			wantMode:  modeBili,
			wantTitle: bili.AVToBV(170001),
			check: func(t *testing.T, a *app, tab *browserTab) {
				wantBV := bili.AVToBV(170001)
				if tab.bili == nil || tab.bili.top() == nil || tab.bili.top().video.BVID != wantBV {
					t.Fatalf("expected bili player for %s, got %+v", wantBV, tab.bili)
				}
			},
		},
		{
			name:      "yt-short-url",
			input:     "https://youtu.be/dQw4w9WgXcQ",
			wantMode:  modeYouTube,
			wantTitle: "dQw4w9WgXcQ",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.yt == nil || tab.yt.top() == nil || tab.yt.top().kind != ytPagePlayer || tab.yt.top().video.ID != "dQw4w9WgXcQ" {
					t.Fatalf("expected yt player for dQw4w9WgXcQ, got %+v", tab.yt)
				}
			},
		},
		{
			name:      "douyin-video-url",
			input:     "https://www.douyin.com/video/7300000000000000000",
			wantMode:  modeDouyin,
			wantTitle: "7300000000000000000",
		},
		{
			name:      "fanqie-page-url",
			input:     "https://fanqienovel.com/page/7100000000000000000",
			wantMode:  modeFanqie,
			wantTitle: "7100000000000000000",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.fq == nil || tab.fq.top() == nil || tab.fq.top().kind != fqPageDetail || tab.fq.top().detail == nil || tab.fq.top().detail.bookID != "7100000000000000000" {
					t.Fatalf("expected fq book detail for 7100000000000000000, got %+v", tab.fq)
				}
			},
		},
		{
			name:      "hongguo-url",
			input:     "https://hongguoduanju.com/detail?series_id=7601365416262257726",
			wantMode:  modeHongguo,
			wantTitle: "7601365416262257726",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.hg == nil || tab.hg.top() == nil || tab.hg.top().kind != hgPageDetail || tab.hg.top().seriesID != "7601365416262257726" {
					t.Fatalf("expected hg detail for 7601365416262257726, got %+v", tab.hg)
				}
			},
		},
		{
			name:      "prefix-bili",
			input:     "b: golang",
			wantMode:  modeBili,
			wantTitle: "golang",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.bili == nil || tab.bili.top() == nil || tab.bili.top().kind != biliPageSearch || tab.bili.top().query != "golang" {
					t.Fatalf("expected bili search for golang, got %+v", tab.bili)
				}
			},
		},
		{
			name:      "prefix-yt",
			input:     "yt: lofi",
			wantMode:  modeYouTube,
			wantTitle: "lofi",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.yt == nil || tab.yt.top() == nil || tab.yt.top().kind != ytPageSearch || tab.yt.top().query != "lofi" {
					t.Fatalf("expected yt search for lofi, got %+v", tab.yt)
				}
			},
		},
		{
			name:      "prefix-fq",
			input:     "fq: 诡秘",
			wantMode:  modeFanqie,
			wantTitle: "诡秘",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.fq == nil || tab.fq.top() == nil || tab.fq.top().kind != fqPageSearch || tab.fq.top().search == nil || tab.fq.top().search.query != "诡秘" {
					t.Fatalf("expected fq search for 诡秘, got %+v", tab.fq)
				}
			},
		},
		{
			name:      "prefix-hg",
			input:     "hg: 总裁",
			wantMode:  modeHongguo,
			wantTitle: "总裁",
			check: func(t *testing.T, a *app, tab *browserTab) {
				if tab.hg == nil || tab.hg.top() == nil || tab.hg.top().kind != hgPageSearch || tab.hg.top().search == nil || tab.hg.top().search.query != "总裁" {
					t.Fatalf("expected hg search for 总裁, got %+v", tab.hg)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run("fg/"+tc.name, func(t *testing.T) {
			a := newBrowserOpenTestApp(t)
			nt := a.openNewBrowserTab()
			if len(a.browser.tabs) != 2 || nt.kind != browserTabNew {
				t.Fatalf("expected active new tab, got tabs=%d kind=%v", len(a.browser.tabs), nt.kind)
			}
			if !a.browserOpenOmnibox(tc.input, false) {
				t.Fatalf("browserOpenOmnibox(%q, false) returned false", tc.input)
			}
			// Foreground from New Tab converts the New Tab in place rather than spawning a 3rd tab.
			if len(a.browser.tabs) != 2 {
				t.Fatalf("expected New Tab conversion (2 tabs), got %d", len(a.browser.tabs))
			}
			if a.browser.activeID != nt.id {
				t.Fatalf("expected activeID=%d, got %d", nt.id, a.browser.activeID)
			}
			if nt.kind != browserTabMode || nt.mode != tc.wantMode {
				t.Fatalf("got kind=%v mode=%v, want mode=%v", nt.kind, nt.mode, tc.wantMode)
			}
			if nt.customTitle != tc.wantTitle {
				t.Fatalf("got title=%q, want %q", nt.customTitle, tc.wantTitle)
			}
			if tc.check != nil {
				tc.check(t, a, nt)
			}
		})

		t.Run("bg/"+tc.name, func(t *testing.T) {
			a := newBrowserOpenTestApp(t)
			fg := a.browserActiveTab()
			if !a.browserOpenOmnibox(tc.input, true) {
				t.Fatalf("browserOpenOmnibox(%q, true) returned false", tc.input)
			}
			if len(a.browser.tabs) != 2 {
				t.Fatalf("expected 2 tabs after background open, got %d", len(a.browser.tabs))
			}
			if a.browser.activeID != fg.id {
				t.Fatalf("background omnibox changed activeID to %d, want %d", a.browser.activeID, fg.id)
			}
			bg := a.browser.tabs[1]
			if bg.kind != browserTabMode || bg.mode != tc.wantMode {
				t.Fatalf("bg tab kind=%v mode=%v, want mode=%v", bg.kind, bg.mode, tc.wantMode)
			}
			if bg.customTitle != tc.wantTitle {
				t.Fatalf("bg tab title=%q, want %q", bg.customTitle, tc.wantTitle)
			}
			if tc.check != nil {
				tc.check(t, a, bg)
			}
		})
	}
}

func TestBrowserTabsOmniboxPlainKeywordUsesActiveTabMode(t *testing.T) {
	t.Parallel()
	a := newBrowserOpenTestApp(t)
	a.mode = modeBili
	nt := a.openNewBrowserTab()
	if nt.mode != modeBili {
		t.Fatalf("expected new tab modeBili, got %v", nt.mode)
	}
	if !a.browserOpenOmnibox("音乐现场", false) {
		t.Fatal("expected plain keyword omnibox to succeed")
	}
	if nt.kind != browserTabMode || nt.mode != modeBili {
		t.Fatalf("expected converted bili tab, got kind=%v mode=%v", nt.kind, nt.mode)
	}
	if nt.bili == nil || nt.bili.top() == nil || nt.bili.top().kind != biliPageSearch || nt.bili.top().query != "音乐现场" {
		t.Fatalf("expected bili search page for 音乐现场, got %+v", nt.bili)
	}
}

func TestBrowserTabsBackgroundCardOpeners(t *testing.T) {
	t.Parallel()
	a := newBrowserOpenTestApp(t)
	fg := a.browserActiveTab()
	tail := a.openModeBrowserTab(modeRenren, true)
	if a.browser.activeID != fg.id || len(a.browser.tabs) != 2 {
		t.Fatalf("setup failed: active=%d tabs=%d", a.browser.activeID, len(a.browser.tabs))
	}

	biliTab := a.browserOpenBiliVideoTab(bili.Video{BVID: "BV1ab411c7mD", Title: "B站测试视频"}, true)
	if biliTab == nil || a.browser.activeID != fg.id || a.browser.tabs[1] != biliTab || a.browser.tabs[len(a.browser.tabs)-1] != tail {
		t.Fatalf("bili background tab not inserted right after active tab: active=%d tabs=%+v", a.browser.activeID, a.browser.tabs)
	}
	if biliTab.mode != modeBili || biliTab.customTitle != "B站测试视频" {
		t.Fatalf("bili tab mismatch: mode=%v title=%q", biliTab.mode, biliTab.customTitle)
	}

	ytTab := a.browserOpenYTVideoTab(yt.Video{ID: "dQw4w9WgXcQ", Title: "YT Test Video"}, true)
	if ytTab == nil || a.browser.activeID != fg.id || a.browser.tabs[1] != ytTab {
		t.Fatalf("yt background tab not inserted right after active tab")
	}
	if ytTab.mode != modeYouTube || ytTab.customTitle != "YT Test Video" {
		t.Fatalf("yt tab mismatch: mode=%v title=%q", ytTab.mode, ytTab.customTitle)
	}

	dyTab := a.browserOpenDouyinVideoTab(modeDouyin, dy.Video{ID: "7301", Desc: "抖音测试视频", Author: "作者甲"}, true)
	if dyTab == nil || a.browser.activeID != fg.id || a.browser.tabs[1] != dyTab {
		t.Fatalf("douyin background tab not inserted right after active tab")
	}
	if dyTab.mode != modeDouyin || dyTab.customTitle != "抖音测试视频" || dyTab.short == nil || len(dyTab.short.pages) != 1 || dyTab.short.pages[0].list[0].v.ID != "7301" {
		t.Fatalf("douyin tab state mismatch: %+v", dyTab)
	}

	hgTab := a.browserOpenHGSeriesTab(hg.Series{ID: "hg-101", Title: "红果短剧测试"}, true)
	if hgTab == nil || a.browser.activeID != fg.id || a.browser.tabs[1] != hgTab {
		t.Fatalf("hg background tab not inserted right after active tab")
	}
	if hgTab.mode != modeHongguo || hgTab.customTitle != "红果短剧测试" {
		t.Fatalf("hg tab mismatch: mode=%v title=%q", hgTab.mode, hgTab.customTitle)
	}

	fqTab := a.browserOpenFQBookTab(fq.BookSummary{SourceID: fq.BuiltinSourceID, BookID: "fq-202", Title: "番茄小说测试"}, true)
	if fqTab == nil || a.browser.activeID != fg.id || a.browser.tabs[1] != fqTab {
		t.Fatalf("fq background tab not inserted right after active tab")
	}
	if fqTab.mode != modeFanqie || fqTab.customTitle != "番茄小说测试" {
		t.Fatalf("fq tab mismatch: mode=%v title=%q", fqTab.mode, fqTab.customTitle)
	}

	if len(a.browser.tabs) != 7 {
		t.Fatalf("expected 7 total tabs (fg + 5 bg + tail), got %d", len(a.browser.tabs))
	}
	if a.browser.activeID != fg.id {
		t.Fatalf("expected foreground tab %d to remain active, got %d", fg.id, a.browser.activeID)
	}
}

func TestBrowserTabsDirectDouyinPreviewSettingAndRightClickDispatch(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	fresh := &app{}
	fresh.loadSettings(file)
	if fresh.browser.dyDirectPreview {
		t.Fatal("direct preview should default to off")
	}
	fresh.browser.dyDirectPreview = true
	flushTestSettings(t, fresh)
	reloaded := &app{}
	reloaded.loadSettings(file)
	if !reloaded.browser.dyDirectPreview {
		t.Fatal("direct preview was not persisted")
	}

	a, tt := coverFeed(t)
	a.setBrowserMode(true)
	a.browser.layout = browserTabsSide
	a.browser.sideCollapsed = true
	settleDockFrames(tt)
	if a.browser.dyDirectPreview {
		t.Fatal("direct preview must stay off by default in browser mode")
	}
	r, ok := tt.Find("推荐视频1")
	if !ok {
		t.Fatal("could not find a rendered Douyin video card")
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	tt.RightClickAt(cx, cy)
	tt.Frame()
	if a.dyPreview.open || !slices.Contains(tt.Menu(), "在新标签页打开") {
		t.Fatalf("off: preview open %v, menu %q", a.dyPreview.open, tt.Menu())
	}
	tt.CloseMenu()

	a.browser.dyDirectPreview = true
	tt.Frame()
	tt.RightClickAt(cx, cy)
	tt.Frame()
	if !a.dyPreview.open || len(tt.Menu()) != 0 {
		t.Fatalf("on: preview open %v, menu %q", a.dyPreview.open, tt.Menu())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	before := len(a.browser.tabs)
	tt.PressButton(2, cx, cy)
	tt.ReleaseButton(2, cx, cy)
	tt.Frame()
	if len(a.browser.tabs) != before+1 || a.dyPreview.open {
		t.Fatalf("middle click with direct preview: tabs=%d want %d, preview=%v", len(a.browser.tabs), before+1, a.dyPreview.open)
	}
	tt.ClickAtWith(ui.Cmd, cx, cy)
	tt.Frame()
	if len(a.browser.tabs) != before+2 {
		t.Fatalf("Cmd+click with direct preview: tabs=%d want %d", len(a.browser.tabs), before+2)
	}
	a.mouseGestures = true
	tt.PressButton(1, cx, cy)
	tt.Move(cx+80, cy)
	tt.ReleaseButton(1, cx+80, cy)
	tt.Frame()
	if a.dyPreview.open {
		t.Fatal("right-drag gesture must not open the direct preview")
	}
}

func TestBrowserTabsMiddleClickCardSpawnsBackgroundTabWithoutAutoScroll(t *testing.T) {
	t.Parallel()
	a, tt := autoScrollGridApp(t, 20)
	a.setBrowserMode(true)
	// Base scaffold browser_tabs_chrome.go:169/195 reuses a static "btab"/"bstab" key
	// across tabs; collapsing the sidebar keeps browser.on and full card rendering active.
	a.browser.layout = browserTabsSide
	a.browser.sideCollapsed = true
	settleDockFrames(tt)

	fg := a.browserActiveTab()
	rect, ok := tt.Find("精选视频 2")
	if !ok {
		t.Fatal("could not find rendered Douyin grid card 精选视频 2")
	}
	cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2

	// Middle-click (Button: 2) on a rendered grid card spawns a background tab without starting autoScroll.
	tt.PressButton(2, cx, cy)
	tt.ReleaseButton(2, cx, cy)
	tt.Frame()

	if a.autoScroll.on() {
		t.Fatalf("middle-clicking a card in browser mode must not start autoScroll (phase=%v)", a.autoScroll.phase)
	}
	if len(a.browser.tabs) != 2 {
		t.Fatalf("expected 2 tabs after middle-click, got %d", len(a.browser.tabs))
	}
	if a.browser.activeID != fg.id {
		t.Fatalf("middle-click must keep foreground tab %d active, got %d", fg.id, a.browser.activeID)
	}
	if a.cur() != a.picks {
		t.Fatalf("middle-click must keep foreground page on grid, got %q", a.cur().title)
	}
	bg := a.browser.tabs[1]
	if bg.customTitle != "精选视频 2" || bg.short == nil || len(bg.short.pages) != 1 || bg.short.pages[0].list[0].v.ID != "pick-1" {
		t.Fatalf("unexpected background tab state: title=%q short=%+v", bg.customTitle, bg.short)
	}

	// Cmd+Click spawns another background tab; Cmd+Shift+Click spawns and activates a foreground tab.
	tt.ClickAtWith(ui.Cmd, cx, cy)
	tt.Frame()
	if len(a.browser.tabs) != 3 || a.browser.activeID != fg.id {
		t.Fatalf("Cmd+Click expected 3 tabs with active=%d, got tabs=%d active=%d", fg.id, len(a.browser.tabs), a.browser.activeID)
	}

	// Right-click menu offers both browser tab items.
	tt.RightClickAt(cx, cy)
	menu := tt.Menu()
	if !slices.Contains(menu, "在后台新标签页打开") || !slices.Contains(menu, "在新标签页打开") {
		t.Fatalf("expected browser tab items in card context menu, got %v", menu)
	}
	if err := tt.ChooseMenuItem("在后台新标签页打开"); err != nil {
		t.Fatalf("ChooseMenuItem failed: %v", err)
	}
	tt.Frame()
	if len(a.browser.tabs) != 4 || a.browser.activeID != fg.id {
		t.Fatalf("context menu background open expected 4 tabs with active=%d, got tabs=%d active=%d", fg.id, len(a.browser.tabs), a.browser.activeID)
	}

	// Cmd+Shift+Click opens in a foreground new tab.
	tt.ClickAtWith(ui.Cmd|ui.Shift, cx, cy)
	tt.Frame()
	if len(a.browser.tabs) != 5 || a.browser.activeID == fg.id {
		t.Fatalf("Cmd+Shift+Click expected 5 tabs with new foreground tab, got tabs=%d active=%d (fg=%d)", len(a.browser.tabs), a.browser.activeID, fg.id)
	}
}

func TestBrowserTabsOmniboxMatchOpenTabsAndSuggestions(t *testing.T) {
	t.Parallel()
	a := newBrowserOpenTestApp(t)
	a.hub, _ = hub.OpenLog("")

	// Seed 5 matching Bilibili tabs to test limit=4 and case-insensitive matching.
	for i := 1; i <= 5; i++ {
		tab := a.openModeBrowserTab(modeBili, true)
		tab.customTitle = fmt.Sprintf("Golang 教程 %d", i)
	}
	ytTab := a.openModeBrowserTab(modeYouTube, true)
	ytTab.customTitle = "LoFi Hip Hop Radio"

	// Seed hub recent history (>4 matches by Title and Author) and searches (>4 matches).
	for i := 1; i <= 5; i++ {
		a.hub.Record(hub.Item{
			Source:    hub.Bili,
			ID:        fmt.Sprintf("BV1go411c7m%d", i),
			Title:     fmt.Sprintf("GoLang 实战课 %d", i),
			Author:    "架构师",
			WatchedAt: time.Now().Add(-time.Duration(i) * time.Minute),
		})
	}
	a.hub.Record(hub.Item{
		Source:    hub.YouTube,
		ID:        "yt-author-match",
		Title:     "Concurrency Patterns",
		Author:    "GolangWeekly",
		WatchedAt: time.Now().Add(time.Minute),
	})
	for i := 1; i <= 5; i++ {
		a.hub.RecordSearch(fmt.Sprintf("golang tip %d", i), hub.Bili)
	}
	a.hub.RecordSearch("rust async", hub.YouTube)

	// Open a New Tab and make sure it is never included in matched open tabs.
	nt := a.openNewBrowserTab()
	nt.customTitle = "golang newtab should be skipped"

	if got := a.browserOmniboxMatchOpenTabs("", 4); len(got) != 0 {
		t.Fatalf("empty query matched %d tabs, want 0", len(got))
	}
	if got := a.browserOmniboxMatchOpenTabs("GOLANG", 4); len(got) != 4 {
		t.Fatalf("browserOmniboxMatchOpenTabs(GOLANG, 4) returned %d tabs, want 4", len(got))
	} else {
		for _, mt := range got {
			if mt.id == nt.id || mt.kind != browserTabMode {
				t.Fatalf("matched non-mode or active new tab: %+v", mt)
			}
		}
	}
	// Match by mode name / mode title.
	if got := a.browserOmniboxMatchOpenTabs("youtube", 4); len(got) != 1 || got[0].id != ytTab.id {
		t.Fatalf("match by mode name youtube = %+v, want ytTab %d", got, ytTab.id)
	}

	// Pure prefix with empty rest must return no suggestions.
	for _, purePrefix := range []string{"", "   ", "b:", "b:   ", "yt:", "dy: ", "fq：", "tt:"} {
		tabs, hist, searches := a.browserOmniboxSuggestions(purePrefix)
		if len(tabs) != 0 || len(hist) != 0 || len(searches) != 0 {
			t.Fatalf("pure prefix %q returned suggestions (%d,%d,%d), want (0,0,0)", purePrefix, len(tabs), len(hist), len(searches))
		}
	}

	// Non-empty query (both plain and prefixed) caps each bucket at 4 and matches Title/Author/Query.
	for _, q := range []string{"golang", "b: golang"} {
		tabs, hist, searches := a.browserOmniboxSuggestions(q)
		if len(tabs) != 4 {
			t.Fatalf("query %q tabs = %d, want 4", q, len(tabs))
		}
		if len(hist) != 4 {
			t.Fatalf("query %q history = %d, want 4", q, len(hist))
		}
		if hist[0].ID != "yt-author-match" {
			t.Fatalf("query %q expected newest author-matched item first, got %+v", q, hist[0])
		}
		if len(searches) != 4 {
			t.Fatalf("query %q searches = %d, want 4", q, len(searches))
		}
	}
}

func TestBrowserTabsNewTabOmniboxSwitchToExistingTabAndRecentHistoryBackground(t *testing.T) {
	t.Parallel()
	a := newBrowserOpenTestApp(t)
	a.hub, _ = hub.OpenLog("")
	a.hub.Record(hub.Item{
		Source: hub.Bili,
		ID:     "BV1xx411c7mD",
		Title:  "Golang 并发模式精讲",
		Author: "Go大师",
	})
	a.hub.RecordSearch("golang 内存模型", hub.Bili)

	existing := a.openModeBrowserTab(modeBili, false)
	existing.customTitle = "Golang 深度解析"
	nt := a.openNewBrowserTab()
	nt.omnibox = "golang"

	tt := ui.NewTester(func(c *ui.Context) {
		testViewMu.Lock()
		defer testViewMu.Unlock()
		a.browserNewTabView(c)
	}, 1100, 760)
	tt.Frame()

	// Verify suggestion sections render and New Tab header stays clean (no "新标签页" header).
	if !tt.HasText("已打开的标签页") || !tt.HasText("切换到标签页") {
		t.Fatal("expected open-tab suggestion section and 切换到标签页 badge")
	}
	if !tt.HasText("最近历史") || !tt.HasText("历史搜索") {
		t.Fatal("expected recent history and search history suggestion sections")
	}

	tabsBefore := len(a.browser.tabs)

	// Clicking "切换到标签页" activates existing tab instead of creating a duplicate tab.
	if err := tt.Click("切换到标签页"); err != nil {
		t.Fatalf("click 切换到标签页: %v", err)
	}
	tt.Frame()

	if a.browser.activeID != existing.id {
		t.Fatalf("activeID = %d, want existing tab %d", a.browser.activeID, existing.id)
	}
	if len(a.browser.tabs) != tabsBefore {
		t.Fatalf("tab count changed from %d to %d; should switch instead of duplicating", tabsBefore, len(a.browser.tabs))
	}

	// Switch back to New Tab, keep omnibox="golang", and middle-click the Recent History suggestion row to open in background.
	a.activateBrowserTab(nt.id)
	tt.Frame()
	if histRect, ok := tt.Find("Golang 并发模式精讲"); ok {
		hx, hy := histRect.X+histRect.W/2, histRect.Y+histRect.H/2
		tt.PressButton(2, hx, hy)
		tt.ReleaseButton(2, hx, hy)
		tt.Frame()
		if a.browser.activeID != nt.id || len(a.browser.tabs) != tabsBefore+1 {
			t.Fatalf("middle-click omnibox history row expected active=%d tabs=%d, got active=%d tabs=%d", nt.id, tabsBefore+1, a.browser.activeID, len(a.browser.tabs))
		}
		tabsBefore = len(a.browser.tabs)
	} else {
		t.Fatal("expected Golang 并发模式精讲 in omnibox recent history suggestions")
	}

	// Clicking a past search suggestion row executes browserOpenOmnibox in foreground.
	if err := tt.Click("golang 内存模型"); err != nil {
		t.Fatalf("click past search suggestion: %v", err)
	}
	tt.Frame()
	if nt.kind != browserTabMode || nt.customTitle != "golang 内存模型" {
		t.Fatalf("clicking search suggestion expected converted tab with title golang 内存模型, got kind=%v title=%q", nt.kind, nt.customTitle)
	}

	// Open a fresh New Tab with empty omnibox and verify Recent History cards support middle-click and right-click background open.
	nt2 := a.openNewBrowserTab()
	tabsBefore = len(a.browser.tabs)
	tt.Frame()

	recRect, ok := tt.Find("Golang 并发模式精讲")
	if !ok {
		t.Fatal("expected recent history card Golang 并发模式精讲 on New Tab Page")
	}
	rx, ry := recRect.X+recRect.W/2, recRect.Y+recRect.H/2

	// Middle-click spawns a background Bilibili tab while keeping New Tab active.
	tt.PressButton(2, rx, ry)
	tt.ReleaseButton(2, rx, ry)
	tt.Frame()

	if a.browser.activeID != nt2.id {
		t.Fatalf("middle-click recent card changed active tab to %d, want %d", a.browser.activeID, nt2.id)
	}
	if len(a.browser.tabs) != tabsBefore+1 {
		t.Fatalf("middle-click recent card expected %d tabs, got %d", tabsBefore+1, len(a.browser.tabs))
	}
	bgTab := a.browser.tabs[a.browserActiveIndex()+1]
	if bgTab.mode != modeBili || bgTab.customTitle != "Golang 并发模式精讲" || bgTab.lastActiveAt.IsZero() {
		t.Fatalf("unexpected background history tab: mode=%v title=%q lastActiveAt=%v", bgTab.mode, bgTab.customTitle, bgTab.lastActiveAt)
	}

	// Right-click menu offers 在后台新标签页打开 on Recent History cards.
	tt.RightClickAt(rx, ry)
	menu := tt.Menu()
	if !slices.Contains(menu, "在后台新标签页打开") {
		t.Fatalf("expected 在后台新标签页打开 in recent card context menu, got %v", menu)
	}
	if err := tt.ChooseMenuItem("在后台新标签页打开"); err != nil {
		t.Fatalf("ChooseMenuItem failed: %v", err)
	}
	tt.Frame()

	if a.browser.activeID != nt2.id || len(a.browser.tabs) != tabsBefore+2 {
		t.Fatalf("right-click background open expected %d tabs with active=%d, got tabs=%d active=%d", tabsBefore+2, nt2.id, len(a.browser.tabs), a.browser.activeID)
	}
}

func TestBrowserTabsMatchClipboardURL(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		raw      string
		wantCand string
		wantPlat string
		wantOK   bool
	}{
		{
			name:     "bili-bare-bv",
			raw:      "BV1xx411c7mD",
			wantCand: "BV1xx411c7mD",
			wantPlat: "哔哩哔哩",
			wantOK:   true,
		},
		{
			name:     "bili-lowercase-bv-in-copy",
			raw:      "强烈推荐看看 bv1xx411c7mD 太好看了",
			wantCand: "BV1xx411c7mD",
			wantPlat: "哔哩哔哩",
			wantOK:   true,
		},
		{
			name:     "bili-video-url",
			raw:      "https://www.bilibili.com/video/BV1xx411c7mD/?spm_id_from=333",
			wantCand: "https://www.bilibili.com/video/BV1xx411c7mD/?spm_id_from=333",
			wantPlat: "哔哩哔哩",
			wantOK:   true,
		},
		{
			name:     "bili-b23-short",
			raw:      "【测试】 https://b23.tv/abc1234",
			wantCand: "https://b23.tv/abc1234",
			wantPlat: "哔哩哔哩",
			wantOK:   true,
		},
		{
			name:     "bili-bare-host",
			raw:      "www.bilibili.com/video/BV1xx411c7mD",
			wantCand: "https://www.bilibili.com/video/BV1xx411c7mD",
			wantPlat: "哔哩哔哩",
			wantOK:   true,
		},
		{
			name:     "youtube-watch",
			raw:      "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			wantCand: "https://www.youtube.com/watch?v=dQw4w9WgXcQ",
			wantPlat: "YouTube",
			wantOK:   true,
		},
		{
			name:     "youtube-short",
			raw:      "https://youtu.be/dQw4w9WgXcQ",
			wantCand: "https://youtu.be/dQw4w9WgXcQ",
			wantPlat: "YouTube",
			wantOK:   true,
		},
		{
			name:     "douyin-share-copy",
			raw:      "5.38 复制打开抖音，看看作品 https://v.douyin.com/iRNBho6u/ 03/11",
			wantCand: "https://v.douyin.com/iRNBho6u/",
			wantPlat: "抖音",
			wantOK:   true,
		},
		{
			name:     "iesdouyin",
			raw:      "https://www.iesdouyin.com/share/video/7300000000000000000/",
			wantCand: "https://www.iesdouyin.com/share/video/7300000000000000000/",
			wantPlat: "抖音",
			wantOK:   true,
		},
		{
			name:     "tiktok",
			raw:      "https://www.tiktok.com/@creator/video/7300000000000000000",
			wantCand: "https://www.tiktok.com/@creator/video/7300000000000000000",
			wantPlat: "TikTok",
			wantOK:   true,
		},
		{
			name:     "fanqie",
			raw:      "https://fanqienovel.com/page/7100000000000000000",
			wantCand: "https://fanqienovel.com/page/7100000000000000000",
			wantPlat: "番茄小说",
			wantOK:   true,
		},
		{
			name:     "hongguo",
			raw:      "https://hongguoduanju.com/detail?series_id=7601365416262257726",
			wantCand: "https://hongguoduanju.com/detail?series_id=7601365416262257726",
			wantPlat: "红果短剧",
			wantOK:   true,
		},
		{
			name:     "xiaohongshu",
			raw:      "https://www.xiaohongshu.com/explore/65a1b2c3d4e5",
			wantCand: "https://www.xiaohongshu.com/explore/65a1b2c3d4e5",
			wantPlat: "小红书",
			wantOK:   true,
		},
		{
			name:     "xhslink",
			raw:      "小红书笔记 http://xhslink.com/a/abc123",
			wantCand: "http://xhslink.com/a/abc123",
			wantPlat: "小红书",
			wantOK:   true,
		},
		{
			name:   "reject-empty",
			raw:    "   ",
			wantOK: false,
		},
		{
			name:   "reject-plain-text",
			raw:    "just some regular clipboard text without media links",
			wantOK: false,
		},
		{
			name:   "reject-unrelated-url",
			raw:    "https://github.com/egoist/mygo/issues/1",
			wantOK: false,
		},
		{
			name:   "reject-unrelated-url-with-bv-like-path",
			raw:    "https://example.com/BV1xx411c7mD",
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cand, plat, ok := browserMatchClipboardURL(tc.raw)
			if ok != tc.wantOK || cand != tc.wantCand || plat != tc.wantPlat {
				t.Fatalf("browserMatchClipboardURL(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.raw, cand, plat, ok, tc.wantCand, tc.wantPlat, tc.wantOK)
			}
		})
	}
}

func TestBrowserTabsNewTabClipboardBannerRenderClickAndDismiss(t *testing.T) {
	origRead, origWatch := browserReadClipboard, watchClipboard
	t.Cleanup(func() { browserReadClipboard, watchClipboard = origRead, origWatch })
	var changed func()
	watchClipboard = func(fn func()) func() {
		changed = fn
		return func() { changed = nil }
	}

	clipText := "https://youtu.be/dQw4w9WgXcQ"
	readCount := 0
	browserReadClipboard = func() string {
		readCount++
		return clipText
	}

	a := newBrowserOpenTestApp(t)
	a.posted = make(chan func(), 16)
	nt := a.openNewBrowserTab()

	tt := ui.NewTester(func(c *ui.Context) {
		testViewMu.Lock()
		defer testViewMu.Unlock()
		a.browserNewTabView(c)
	}, 1100, 760)
	tt.Frame()
	tt.Frame()
	if readCount != 0 {
		t.Fatal("read the clipboard while drawing the new tab")
	}
	drainPost(t, a)
	tt.Frame()

	// Clipboard should be cached rather than polled on every single frame.
	if readCount != 1 {
		t.Fatalf("expected clipboard to be read once across back-to-back frames, got %d", readCount)
	}
	if !tt.HasText("从剪贴板打开链接") || !tt.HasText("YouTube") {
		t.Fatal("expected clipboard banner with 从剪贴板打开链接 and YouTube platform badge")
	}

	// Middle-click on banner opens the link in a background tab without leaving New Tab.
	bannerRect, ok := tt.Find("从剪贴板打开链接")
	if !ok {
		t.Fatal("could not find 从剪贴板打开链接 banner")
	}
	bx, by := bannerRect.X+bannerRect.W/2, bannerRect.Y+bannerRect.H/2
	tt.PressButton(2, bx, by)
	tt.ReleaseButton(2, bx, by)
	tt.Frame()

	if a.browser.activeID != nt.id {
		t.Fatalf("middle-click clipboard banner changed active tab to %d, want %d", a.browser.activeID, nt.id)
	}
	if len(a.browser.tabs) != 3 {
		t.Fatalf("expected 3 tabs after middle-clicking clipboard banner, got %d", len(a.browser.tabs))
	}
	bgYT := a.browser.tabs[a.browserActiveIndex()+1]
	if bgYT.mode != modeYouTube || bgYT.customTitle != "dQw4w9WgXcQ" {
		t.Fatalf("unexpected background clipboard tab: mode=%v title=%q", bgYT.mode, bgYT.customTitle)
	}

	// Dismissing hides the banner for the dismissed link.
	if err := tt.Click("忽略剪贴板链接"); err != nil {
		t.Fatalf("click dismiss clipboard banner: %v", err)
	}
	tt.Frame()
	if tt.HasText("从剪贴板打开链接") {
		t.Fatal("expected clipboard banner to hide after dismiss")
	}

	// New link on clipboard re-shows the banner, and left-clicking opens it in foreground.
	clipText = "BV1xx411c7mD"
	changed()
	changed()
	waitUntil(t, a, tt, "new clipboard link", func() bool { return readCount == 2 })
	if !tt.HasText("从剪贴板打开链接") || !tt.HasText("哔哩哔哩") {
		t.Fatal("expected clipboard banner to reappear for new Bilibili BV link")
	}
	if err := tt.Click("从剪贴板打开链接"); err != nil {
		t.Fatalf("click clipboard banner open: %v", err)
	}
	tt.Frame()

	if nt.kind != browserTabMode || nt.mode != modeBili || nt.customTitle != "BV1xx411c7mD" {
		t.Fatalf("expected foreground open from clipboard banner to convert New Tab into Bili BV1xx411c7mD, got kind=%v mode=%v title=%q",
			nt.kind, nt.mode, nt.customTitle)
	}
}

func TestBrowserTabsBackgroundOpenersPreserveActiveStateAndSetLastActiveAt(t *testing.T) {
	t.Parallel()
	a := newBrowserOpenTestApp(t)
	fixedNow := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return fixedNow }

	// Active Douyin tab with explicit page stack, theater=false, paused=false, query="keep-me".
	rootPage := stub("推荐", 2)
	a.pages = []*page{rootPage}
	a.query = "keep-me"
	a.theater = false
	a.paused = false
	a.ytTheater = true // verifies YouTube background open does not leak theater=true into foreground!
	fg := a.browserActiveTab()

	opened := []*browserTab{
		a.browserOpenBiliVideoTab(bili.Video{BVID: "BV1ab411c7mD", Title: "B站后台"}, true),
		a.browserOpenYTVideoTab(yt.Video{ID: "dQw4w9WgXcQ", Title: "YT后台"}, true),
		a.browserOpenDouyinVideoTab(modeDouyin, dy.Video{ID: "7309", Desc: "抖音后台"}, true),
		a.browserOpenHGSeriesTab(hg.Series{ID: "hg-9", Title: "红果后台"}, true),
		a.browserOpenFQBookTab(fq.BookSummary{SourceID: fq.BuiltinSourceID, BookID: "fq-9", Title: "番茄后台"}, true),
		a.browserOpenSearchTab(modeBili, "后台搜索", true),
	}
	if !a.browserOpenOmnibox("https://www.douyin.com/video/7300000000000000000", true) {
		t.Fatal("background omnibox douyin video returned false")
	}
	opened = append(opened, a.browser.tabs[a.browserActiveIndex()+1])

	for i, tab := range opened {
		if tab == nil {
			t.Fatalf("opened[%d] is nil", i)
		}
		if !tab.lastActiveAt.Equal(fixedNow) {
			t.Fatalf("opened[%d] (%q) lastActiveAt = %v, want %v", i, tab.customTitle, tab.lastActiveAt, fixedNow)
		}
	}

	if a.browser.activeID != fg.id || a.mode != modeDouyin {
		t.Fatalf("active tab disrupted: activeID=%d (want %d) mode=%v", a.browser.activeID, fg.id, a.mode)
	}
	if len(a.pages) != 1 || a.pages[0] != rootPage {
		t.Fatalf("foreground page stack disrupted: got %d pages", len(a.pages))
	}
	if a.theater {
		t.Fatal("background YouTube open leaked a.theater=true into active tab")
	}
	if a.paused {
		t.Fatal("background opener paused active tab")
	}
	if a.query != "keep-me" {
		t.Fatalf("background opener overwrote foreground query: got %q, want %q", a.query, "keep-me")
	}
}

func newBrowserRemainingPlatformsTestApp(t *testing.T, browserOn bool) *app {
	t.Helper()
	dir := t.TempDir()
	b := newBiliApp(bili.Config{})
	y := newYTApp(yt.Config{})
	y.svc = &stubYTService{}
	h := newHGApp(hg.Config{})
	f := newFQApp(fq.Config{Dir: dir})
	x := newXMApp(xm.Config{}, nil)
	r := newRRApp(rr.Config{})
	tv := newTVApp(tvbox.Config{}, nil, nil)
	tv.activeSiteKey = "site1"
	tv.loaded = &tvbox.LoadedConfig{
		Sites: []tvbox.Site{{Key: "site1", Name: "测试站", Type: tvbox.SiteCMSJSON, API: "http://cms/api", Searchable: 1}},
	}
	ml := newLiveApp(true)
	ml.follows, _ = livepkg.NewFollowStore("")

	manifest := plugin.Manifest{ID: "testplug", Name: "测试插件"}
	internPluginManifest(manifest)
	p := newPluginApp("testplug", manifest, nil, nil, "")

	a := &app{
		mode:           modeDouyin,
		bili:           b,
		yt:             y,
		hg:             h,
		fq:             f,
		xm:             x,
		rr:             r,
		tv:             tv,
		ml:             ml,
		plugins:        map[string]*pluginApp{"testplug": p},
		newBiliService: func(bili.Config) bili.Service { return nil },
		newYTService:   func(yt.Config) yt.Service { return y.svc },
		newHGService:   func(hg.Config) (hg.Service, error) { return nil, nil },
		newFQService:   func(fq.Config) (*fq.Service, error) { return nil, nil },
	}
	if browserOn {
		a.setBrowserMode(true)
	}
	return a
}

func TestBrowserTabsRemainingPlatformOpenersForegroundAndBackground(t *testing.T) {
	t.Parallel()
	fixedNow := time.Date(2026, 12, 19, 15, 30, 0, 0, time.UTC)

	type openerCase struct {
		name      string
		wantMode  appMode
		wantTitle string
		open      func(a *app, bg bool) *browserTab
		verify    func(t *testing.T, tab *browserTab)
	}

	cases := []openerCase{
		{
			name:      "xm-album",
			wantMode:  modeXimalaya,
			wantTitle: "三体 广播剧",
			open: func(a *app, bg bool) *browserTab {
				return a.browserOpenXMAlbumTab(xm.Album{ID: "xm-101", Title: "  三体\n广播剧  "}, bg)
			},
			verify: func(t *testing.T, tab *browserTab) {
				if tab.xm == nil || tab.xm.top() == nil || tab.xm.top().kind != xmPageDetail || tab.xm.top().detail == nil || tab.xm.top().detail.albumID != "xm-101" {
					t.Fatalf("expected xm album detail xm-101, got %+v", tab.xm)
				}
			},
		},
		{
			name:      "rr-drama",
			wantMode:  modeRenren,
			wantTitle: "权力的游戏",
			open: func(a *app, bg bool) *browserTab {
				return a.browserOpenRRDramaTab(rr.Drama{ID: "rr-202", Title: "权力的游戏"}, bg)
			},
			verify: func(t *testing.T, tab *browserTab) {
				if tab.rr == nil || tab.rr.top() == nil || tab.rr.top().kind != rrPagePlayer || tab.rr.player == nil || tab.rr.player.drama.ID != "rr-202" {
					t.Fatalf("expected rr drama player rr-202, got %+v", tab.rr)
				}
			},
		},
		{
			name:      "tv-vod",
			wantMode:  modeTVBox,
			wantTitle: "星际穿越",
			open: func(a *app, bg bool) *browserTab {
				return a.browserOpenTVVodTab(tvbox.Vod{SiteKey: "site1", ID: "tv-303", Title: "星际穿越"}, bg)
			},
			verify: func(t *testing.T, tab *browserTab) {
				if tab.tv == nil || tab.tv.top() == nil || tab.tv.top().kind != tvPagePlayer || tab.tv.player == nil || tab.tv.player.vod.ID != "tv-303" {
					t.Fatalf("expected tv vod player tv-303, got %+v", tab.tv)
				}
			},
		},
		{
			name:      "live-room",
			wantMode:  modeLive,
			wantTitle: "测试直播间",
			open: func(a *app, bg bool) *browserTab {
				return a.browserOpenLiveRoomTab(liveChanDrag{
					Platform: livepkg.PlatformBili,
					RoomID:   "22637261",
					Name:     "测试主播",
					Title:    "测试直播间",
				}, bg)
			},
			verify: func(t *testing.T, tab *browserTab) {
				if tab.ml == nil || len(tab.ml.cells) == 0 || tab.ml.cells[0] == nil {
					t.Fatalf("expected live tab ml with slot 0, got %+v", tab.ml)
				}
				c0 := tab.ml.cells[0]
				if c0.platform != livepkg.PlatformBili || c0.roomID != "22637261" || c0.title != "测试直播间" {
					t.Fatalf("expected live slot 0 bili/22637261/测试直播间, got %v/%q/%q", c0.platform, c0.roomID, c0.title)
				}
			},
		},
		{
			name:      "plugin-card",
			wantMode:  pluginMode("testplug"),
			wantTitle: "插件测试片",
			open: func(a *app, bg bool) *browserTab {
				return a.browserOpenPluginCardTab("testplug", plugin.CatalogCard{ID: "pl-404", Title: "插件测试片"}, bg)
			},
			verify: func(t *testing.T, tab *browserTab) {
				if tab.pluginID != "testplug" {
					t.Fatalf("expected pluginID=testplug, got %q", tab.pluginID)
				}
				if tab.plugin == nil || tab.plugin.top() == nil || tab.plugin.top().kind != pluginPagePlayer || tab.plugin.player == nil || tab.plugin.player.card.ID != "pl-404" {
					t.Fatalf("expected plugin player pl-404, got %+v", tab.plugin)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run("bg/"+tc.name, func(t *testing.T) {
			a := newBrowserRemainingPlatformsTestApp(t, true)
			a.now = func() time.Time { return fixedNow }
			rootPage := stub("推荐", 2)
			a.pages = []*page{rootPage}
			a.query = "stay-put"
			a.theater = true
			fg := a.browserActiveTab()
			tail := a.openModeBrowserTab(modeBili, true)

			tab := tc.open(a, true)
			if tab == nil {
				t.Fatal("expected non-nil tab")
			}
			if tab.mode != tc.wantMode {
				t.Fatalf("mode = %v, want %v", tab.mode, tc.wantMode)
			}
			if tab.customTitle != tc.wantTitle {
				t.Fatalf("customTitle = %q, want %q", tab.customTitle, tc.wantTitle)
			}
			if tab.lastActiveAt.IsZero() || !tab.lastActiveAt.Equal(fixedNow) {
				t.Fatalf("lastActiveAt = %v, want %v", tab.lastActiveAt, fixedNow)
			}
			// Foreground tab must remain active and completely undisturbed.
			if a.browser.activeID != fg.id || a.mode != modeDouyin {
				t.Fatalf("background open stole focus: activeID=%d (want %d) mode=%v", a.browser.activeID, fg.id, a.mode)
			}
			if len(a.browser.tabs) != 3 || a.browser.tabs[1] != tab || a.browser.tabs[2] != tail {
				t.Fatalf("background tab not inserted right after active tab: %+v", a.browser.tabs)
			}
			if len(a.pages) != 1 || a.pages[0] != rootPage || a.query != "stay-put" || !a.theater {
				t.Fatalf("foreground state disturbed: pages=%d query=%q theater=%v", len(a.pages), a.query, a.theater)
			}
			tc.verify(t, tab)
		})

		t.Run("fg/"+tc.name, func(t *testing.T) {
			a := newBrowserRemainingPlatformsTestApp(t, true)
			a.now = func() time.Time { return fixedNow }
			fg := a.browserActiveTab()

			tab := tc.open(a, false)
			if tab == nil {
				t.Fatal("expected non-nil tab")
			}
			if a.browser.activeID != tab.id || a.browser.activeID == fg.id {
				t.Fatalf("foreground open did not activate new tab: activeID=%d want=%d (prev=%d)", a.browser.activeID, tab.id, fg.id)
			}
			if a.mode != tc.wantMode || tab.mode != tc.wantMode {
				t.Fatalf("mode = %v / tab.mode = %v, want %v", a.mode, tab.mode, tc.wantMode)
			}
			if tab.customTitle != tc.wantTitle {
				t.Fatalf("customTitle = %q, want %q", tab.customTitle, tc.wantTitle)
			}
			if tab.lastActiveAt.IsZero() {
				t.Fatal("expected non-zero lastActiveAt")
			}
			tc.verify(t, tab)
		})
	}

	t.Run("invalid-inputs-return-nil", func(t *testing.T) {
		a := newBrowserRemainingPlatformsTestApp(t, true)
		if a.browserOpenXMAlbumTab(xm.Album{}, true) != nil {
			t.Fatal("empty xm album should return nil")
		}
		if a.browserOpenRRDramaTab(rr.Drama{}, true) != nil {
			t.Fatal("empty rr drama should return nil")
		}
		if a.browserOpenTVVodTab(tvbox.Vod{}, true) != nil {
			t.Fatal("empty tv vod should return nil")
		}
		if a.browserOpenLiveRoomTab(liveChanDrag{Platform: livepkg.PlatformBili, RoomID: ""}, true) != nil {
			t.Fatal("empty live roomID should return nil")
		}
		if a.browserOpenLiveRoomTab(liveChanDrag{Platform: "unknown", RoomID: "123"}, true) != nil {
			t.Fatal("invalid live platform should return nil")
		}
		if a.browserOpenPluginCardTab("", plugin.CatalogCard{ID: "x"}, true) != nil {
			t.Fatal("empty pluginID should return nil")
		}
		if a.browserOpenPluginCardTab("testplug", plugin.CatalogCard{}, true) != nil {
			t.Fatal("empty plugin card ID should return nil")
		}
		if len(a.browser.tabs) != 1 {
			t.Fatalf("invalid openers spawned tabs: got %d", len(a.browser.tabs))
		}
	})
}

func TestBrowserTabsRemainingPlatformCardsGesturesAndClassicMode(t *testing.T) {
	t.Parallel()
	t.Run("classic-mode-unaffected", func(t *testing.T) {
		a := newBrowserRemainingPlatformsTestApp(t, false)
		a.mode = modeLive
		ch := livepkg.Channel{ID: "ch-1", Platform: livepkg.PlatformBili, RoomID: "998877", Name: "经典主播"}
		v := tvbox.Vod{SiteKey: "site1", ID: "tv-1", Title: "经典电影", CoverURL: "https://example.com/poster.jpg"}

		tt := ui.NewTester(func(c *ui.Context) {
			testViewMu.Lock()
			defer testViewMu.Unlock()
			ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
				ui.Box(c).Width(280).Children(func() {
					a.liveChannelRow(c, a.ml, ch)
				})
				ui.Box(c).Width(180).Children(func() {
					a.tvVodCard(c.Key("tv-classic"), a.tv, v, false)
				})
			})
		}, 800, 640)
		tt.Frame()

		// Live card context menu in classic mode has ONLY 独立窗口打开 (no browser tab items).
		liveRect, ok := tt.Find("经典主播")
		if !ok {
			t.Fatal("could not find 经典主播")
		}
		tt.RightClickAt(liveRect.X+liveRect.W/2, liveRect.Y+liveRect.H/2)
		liveMenu := tt.Menu()
		if !slices.Contains(liveMenu, "独立窗口打开") {
			t.Fatalf("classic live menu missing 独立窗口打开: %v", liveMenu)
		}
		if slices.Contains(liveMenu, "在后台新标签页打开") || slices.Contains(liveMenu, "在新标签页打开") {
			t.Fatalf("classic live menu should not show browser tab items: %v", liveMenu)
		}

		// TVBox card context menu in classic mode has 搜索同名影片 & 下载封面 (no browser tab items).
		tvRect, ok := tt.Find("经典电影")
		if !ok {
			t.Fatal("could not find 经典电影")
		}
		tt.RightClickAt(tvRect.X+tvRect.W/2, tvRect.Y+tvRect.H/2)
		tvMenu := tt.Menu()
		if !slices.Contains(tvMenu, "搜索同名影片") || !slices.Contains(tvMenu, "下载封面") {
			t.Fatalf("classic tv menu missing original items: %v", tvMenu)
		}
		if slices.Contains(tvMenu, "在后台新标签页打开") || slices.Contains(tvMenu, "在新标签页打开") {
			t.Fatalf("classic tv menu should not show browser tab items: %v", tvMenu)
		}

		// Left-click in classic mode opens in place without enabling browser mode.
		if err := tt.Click("经典电影"); err != nil {
			t.Fatalf("click classic tv card: %v", err)
		}
		tt.Frame()
		if a.browser.on || len(a.browser.tabs) != 0 {
			t.Fatalf("classic mode click affected browser mode: on=%v tabs=%d", a.browser.on, len(a.browser.tabs))
		}
		if a.tv.player == nil || a.tv.player.vod.ID != "tv-1" {
			t.Fatalf("classic mode tv click did not open vod in place: %+v", a.tv.player)
		}
	})

	t.Run("browser-mode-cards-middle-click-and-menus", func(t *testing.T) {
		a := newBrowserRemainingPlatformsTestApp(t, true)
		fg := a.browserActiveTab()

		al := xm.Album{ID: "xm-1", Title: "喜马专辑卡"}
		dr := rr.Drama{ID: "rr-1", Title: "人人剧集卡"}
		vod := tvbox.Vod{SiteKey: "site1", ID: "tv-1", Title: "影视点播卡", CoverURL: "https://example.com/c.jpg"}
		ch := livepkg.Channel{ID: "ch-1", Platform: livepkg.PlatformBili, RoomID: "123456", Name: "直播主播卡"}
		hit := hub.Item{Source: hub.Bili, ID: "BV1xx411c7mD", Title: "跨平台记录卡"}
		pcard := plugin.CatalogCard{ID: "pl-1", Title: "插件内容卡"}
		a.hubUI.open = true

		tt := ui.NewTester(func(c *ui.Context) {
			testViewMu.Lock()
			defer testViewMu.Unlock()
			ui.Column(c).Fill().Padding(12).Gap(10).Children(func() {
				ui.Row(c).Gap(12).Children(func() {
					ui.Box(c).Width(150).Children(func() { a.xmAlbumCard(c.Key("xm-c"), a.xm, al, 0) })
					ui.Box(c).Width(150).Children(func() { a.rrDramaCard(c.Key("rr-c"), a.rr, dr, nil) })
					ui.Box(c).Width(150).Children(func() { a.tvVodCard(c.Key("tv-c"), a.tv, vod, false) })
					ui.Box(c).Width(150).Children(func() {
						a.pluginPosterCard(c, a.plugins["testplug"], "pl-c", pcard, 140, "", func(plugin.CatalogCard) {}, nil)
					})
				})
				ui.Row(c).Gap(12).Children(func() {
					ui.Box(c).Width(260).Children(func() { a.liveChannelRow(c, a.ml, ch) })
					ui.Box(c).Width(360).Children(func() { a.hubRow(c, "hub-c", hit, "10:00", nil) })
				})
			})
		}, 980, 720)
		tt.Frame()

		// Middle-click each platform card spawns a background tab without switching focus.
		wantLabels := []struct {
			label string
			mode  appMode
		}{
			{"喜马专辑卡", modeXimalaya},
			{"人人剧集卡", modeRenren},
			{"影视点播卡", modeTVBox},
			{"插件内容卡", pluginMode("testplug")},
			{"直播主播卡", modeLive},
			{"跨平台记录卡", modeBili},
		}
		for i, wl := range wantLabels {
			rect, ok := tt.Find(wl.label)
			if !ok {
				t.Fatalf("could not find rendered card %q", wl.label)
			}
			cx, cy := rect.X+rect.W/2, rect.Y+rect.H/2
			tt.PressButton(2, cx, cy)
			tt.ReleaseButton(2, cx, cy)
			tt.Frame()

			if a.browser.activeID != fg.id {
				t.Fatalf("middle-click %q changed activeID to %d, want %d", wl.label, a.browser.activeID, fg.id)
			}
			if len(a.browser.tabs) != i+2 {
				t.Fatalf("after middle-click %q expected %d tabs, got %d", wl.label, i+2, len(a.browser.tabs))
			}
			bg := a.browser.tabs[a.browserActiveIndex()+1]
			if bg.mode != wl.mode {
				t.Fatalf("middle-click %q opened mode=%v, want %v", wl.label, bg.mode, wl.mode)
			}
		}
		// Middle-clicking a Hub row in background must keep the Hub overlay open.
		if !a.hubUI.open {
			t.Fatal("background hub tab open should keep hubUI.open=true")
		}

		// Live card context menu merges browser tab items WITH 独立窗口打开.
		liveRect, _ := tt.Find("直播主播卡")
		tt.RightClickAt(liveRect.X+liveRect.W/2, liveRect.Y+liveRect.H/2)
		liveMenu := tt.Menu()
		if !slices.Contains(liveMenu, "在后台新标签页打开") || !slices.Contains(liveMenu, "在新标签页打开") || !slices.Contains(liveMenu, "独立窗口打开") {
			t.Fatalf("browser mode live menu missing expected items: %v", liveMenu)
		}

		// TVBox card context menu merges browser tab items WITH 搜索同名影片.
		tvRect, _ := tt.Find("影视点播卡")
		tt.RightClickAt(tvRect.X+tvRect.W/2, tvRect.Y+tvRect.H/2)
		tvMenu := tt.Menu()
		if !slices.Contains(tvMenu, "在后台新标签页打开") || !slices.Contains(tvMenu, "在新标签页打开") || !slices.Contains(tvMenu, "搜索同名影片") {
			t.Fatalf("browser mode tv menu missing expected items: %v", tvMenu)
		}

		// Choosing 新标签页打开 on Hub row closes hubUI.open and activates the new tab.
		hubRect, _ := tt.Find("跨平台记录卡")
		tt.RightClickAt(hubRect.X+hubRect.W/2, hubRect.Y+hubRect.H/2)
		if err := tt.ChooseMenuItem("在新标签页打开"); err != nil {
			t.Fatalf("ChooseMenuItem on hub row failed: %v", err)
		}
		tt.Frame()
		if a.hubUI.open {
			t.Fatal("foreground hub tab open should close hubUI.open")
		}
		if a.browser.activeID == fg.id {
			t.Fatal("foreground hub tab open should activate the newly opened tab")
		}
	})
}
