package app

import (
	"fmt"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/hub"
)

func rectContrastOnGround(t *testing.T, tt *ui.Tester, logicalW float32, r ui.Rect) int {
	t.Helper()
	lum := func(c color.RGBA) int { return (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000 }
	img := tt.Image()
	sx := float32(img.Bounds().Dx()) / logicalW
	gx := min(img.Bounds().Dx()-1, max(0, int(r.X*sx)))
	gy := min(img.Bounds().Dy()-1, max(0, int(r.Y*sx)-2))
	ground := lum(img.RGBAAt(gx, gy))
	far := 0
	for y := max(0, int(r.Y*sx)); y < min(img.Bounds().Dy(), int((r.Y+r.H)*sx)); y++ {
		for x := max(0, int(r.X*sx)); x < min(img.Bounds().Dx(), int((r.X+r.W)*sx)); x++ {
			d := lum(img.RGBAAt(x, y)) - ground
			if d < 0 {
				d = -d
			}
			if d > far {
				far = d
			}
		}
	}
	return far
}

// sideRowTitleContrast measures the contrast of the title text in a mixSideRow
// (right-hand text column, top line, excluding the thumbnail & duration badge).
func sideRowTitleContrast(t *testing.T, tt *ui.Tester, logicalW float32, text string) int {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("%q not shown: %q", text, tt.Texts())
	}
	titleRect := ui.Rect{
		X: r.X + r.W*0.56,
		Y: r.Y + 8,
		W: r.W*0.42 - 10,
		H: 22,
	}
	return rectContrastOnGround(t, tt, logicalW, titleRect)
}

// cardTitleContrast measures the contrast of the title text in a portrait card
// (first line immediately below the 3:4 cover, excluding cover & status pills).
func cardTitleContrast(t *testing.T, tt *ui.Tester, logicalW float32, text string) int {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("%q not shown: %q", text, tt.Texts())
	}
	coverH := r.W / portraitCovers.ratio()
	titleRect := ui.Rect{
		X: r.X,
		Y: r.Y + coverH + 8,
		W: r.W,
		H: 20,
	}
	return rectContrastOnGround(t, tt, logicalW, titleRect)
}

// #1189: Collecting a mix from mixHead persists to dy-mix-progress.json,
// computes 还有 N 集未观看 + 更新 +K 集 when upstream Updated advances from 7 to
// 10, and clears the +3 update reminder once the mix is opened.
func TestDyMix1189CollectAndUpdateReminderFlow(t *testing.T) {
	var mu sync.Mutex
	upstreamUpdated := 7

	client := newDyDramaAppClient(t, func(r *http.Request) string {
		mu.Lock()
		upd := upstreamUpdated
		mu.Unlock()
		switch r.URL.Path {
		case "/aweme/v1/web/mix/listcollection/":
			return fmt.Sprintf(`{"status_code":0,"cursor":0,"has_more":0,"mix_infos":[{"mix_id":"m1","mix_name":"追更神剧","cover_url":{"url_list":["https://img/m1.jpg"]},"author":{"nickname":"合集作者","sec_uid":"sec_m1"},"statis":{"updated_to_episode":%d,"total_episode":10}}]}`, upd)
		case "/aweme/v1/web/mix/aweme/":
			return `{"status_code":0,"cursor":2,"has_more":0,"aweme_list":[{"aweme_id":"ep1","desc":"第1集 开端","author":{"nickname":"合集作者"},"video":{"duration":40000,"cover":{"url_list":["https://img/e1.jpg"]},"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=e1"]}},"mix_info":{"mix_id":"m1","mix_name":"追更神剧","statis":{"current_episode":1,"updated_to_episode":10}}},{"aweme_id":"ep2","desc":"第2集 反转","author":{"nickname":"合集作者"},"video":{"duration":42000,"cover":{"url_list":["https://img/e2.jpg"]},"play_addr":{"url_list":["https://www.douyin.com/aweme/v1/play/?video_id=e2"]}},"mix_info":{"mix_id":"m1","mix_name":"追更神剧","statis":{"current_episode":2,"updated_to_episode":10}}}]}`
		default:
			return `{"status_code":0}`
		}
	})

	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	dramaPage := &page{title: "短剧", grid: true, done: true}
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		drama:        dramaPage,
		c:            client,
		signedIn:     true,
		settingsFile: settingsPath,
		posted:       make(chan func(), 64),
	})
	a.openHubLog()

	// Step 1: Open mixHead for m1 at Updated=7, collect it from mixHead.
	ep1 := dy.Video{ID: "ep1", Desc: "第1集 开端", Author: "合集作者", Mix: dy.Mix{ID: "m1", Name: "追更神剧", Episode: 1, Updated: 7}}
	ep2 := dy.Video{ID: "ep2", Desc: "第2集 反转", Author: "合集作者", Mix: dy.Mix{ID: "m1", Name: "追更神剧", Episode: 2, Updated: 7}}
	sh := &sheet{done: true, tab: sheetTabMix, v: ep1}
	f := sh.feed(sheetTabMix)
	f.done = true
	f.items = []dy.Video{ep1, ep2}

	panel := ui.NewTester(func(c *ui.Context) { a.commentPanel(c, sh, sideW(1100)) }, 1100, 760)
	panel.Frame()
	if !panel.HasText("收藏合集") || !panel.HasText("还有 7 集未看") {
		t.Fatalf("mixHead missing collect pill or unwatched count: %q", panel.Texts())
	}
	if err := panel.Click("收藏合集"); err != nil {
		t.Fatalf("click 收藏合集: %v", err)
	}
	panel.Frame()
	if !a.isMixCollected("m1") || a.toast != "已收藏合集" || !panel.HasText("已收藏") {
		t.Fatalf("collect from mixHead failed: collected=%v toast=%q texts=%q", a.isMixCollected("m1"), a.toast, panel.Texts())
	}
	if _, err := os.Stat(filepath.Join(dir, dyMixProgressFilename)); err != nil {
		t.Fatalf("dy-mix-progress.json not persisted: %v", err)
	}

	// Mark 2 episodes watched (ep1 via hub history, ep2 via mix ledger).
	a.hub.Record(hub.Item{Source: hub.Douyin, ID: "ep1", Title: ep1.Desc})
	a.recordMixWatched(ep2)
	panel.Frame()
	if !panel.HasText("还有 5 集未看") {
		t.Fatalf("expected 还有 5 集未看 after watching 2 of 7, got: %q", panel.Texts())
	}

	// Step 2: Upstream advances Updated from 7 to 10; open 短剧 → 我的收藏短剧.
	mu.Lock()
	upstreamUpdated = 10
	mu.Unlock()

	a.pages = []*page{dramaPage}
	tt := newTesterSized(a, 1200, 960)
	tt.Frame()
	if err := tt.Click("我的收藏短剧"); err != nil {
		t.Fatalf("click 我的收藏短剧: %v", err)
	}
	waitUntil(t, a, tt, "updated mix card rendered", func() bool {
		return tt.HasText("追更神剧") && tt.HasText("更新 +3 集") && tt.HasText("还有 8 集未观看")
	})

	// Step 3: Click the mix card to open its episode page -> clears the +3 update reminder.
	if err := tt.Click("追更神剧"); err != nil {
		t.Fatalf("click mix card: %v", err)
	}
	waitUntil(t, a, tt, "mix episode page opened", func() bool {
		return a.cur().dramaMeta != nil && len(a.cur().list) == 2
	})
	stAfter := a.mixStatusFor("m1", 10, 10, 0, 0, nil)
	if stAfter.HasUpdate || stAfter.NewEpisodes != 0 {
		t.Fatalf("expected +3 update reminder cleared after opening mix, got %+v", stAfter)
	}

	// Go back to 我的收藏短剧 and confirm 更新 +3 集 is gone.
	a.back()
	tt.Frame()
	tt.Frame()
	if tt.HasText("更新 +3 集") {
		t.Fatalf("更新 +3 集 should be cleared after opening mix: %q", tt.Texts())
	}

	// Step 4: Fresh app reloading dy-mix-progress.json preserves collection, watched count, and SeenUpdated.
	reloaded := withRoots(&app{pages: []*page{stub("推荐", 1)}, settingsFile: settingsPath})
	if !reloaded.isMixCollected("m1") {
		t.Fatal("reloaded app lost locally collected mix")
	}
	stReload := reloaded.mixStatusFor("m1", 10, 10, 0, 0, nil)
	if stReload.Watched != 2 || stReload.Unwatched != 8 || stReload.HasUpdate {
		t.Fatalf("reloaded mix status mismatch: %+v", stReload)
	}

	// Step 5: Uncollect toggles back and shows toast.
	a.toggleMixCollectFromVideo(ep1)
	if a.isMixCollected("m1") || a.toast != "已取消收藏合集" {
		t.Fatalf("uncollect failed: collected=%v toast=%q", a.isMixCollected("m1"), a.toast)
	}
}

// #1189: Watched vs unwatched titles render with high/low brightness contrast
// (pal.strong vs pal.faint) in both sheetTabMix and 合集收藏.
func TestDyMix1189BrightnessContrastInMixSheetAndCollectedGrid(t *testing.T) {
	oldPal := pal
	t.Cleanup(func() { pal = oldPal })

	for _, dark := range []bool{true, false} {
		pal = paletteFor(dark, modeDouyin)
		if c, w := mixEpisodeTitleStyle(false, false); c != pal.strong || w != 600 {
			t.Fatalf("dark=%v unwatched episode style = (%v,%d), want (pal.strong,600)", dark, c, w)
		}
		if c, w := mixEpisodeTitleStyle(true, true); c != pal.strong || w != 600 {
			t.Fatalf("dark=%v active episode style = (%v,%d), want (pal.strong,600)", dark, c, w)
		}
		if c, w := mixEpisodeTitleStyle(true, false); c != pal.faint || w != 400 {
			t.Fatalf("dark=%v watched episode style = (%v,%d), want (pal.faint,400)", dark, c, w)
		}
		if c, w := mixCardTitleStyle(dyMixStatus{Total: 10, Unwatched: 4}); c != pal.strong || w != 700 {
			t.Fatalf("dark=%v unfinished mix card style = (%v,%d), want (pal.strong,700)", dark, c, w)
		}
		if c, w := mixCardTitleStyle(dyMixStatus{Total: 5, Unwatched: 0, Finished: true}); c != pal.faint || w != 400 {
			t.Fatalf("dark=%v finished mix card style = (%v,%d), want (pal.faint,400)", dark, c, w)
		}

		a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 32)})
		a.openHubLog()

		ep1 := dy.Video{ID: "v1", Desc: "正在播放第一集", Author: "作者", Mix: dy.Mix{ID: "m1", Name: "测试合集", Episode: 1, Updated: 3}}
		ep2 := dy.Video{ID: "v2", Desc: "已经看过第二集", Author: "作者", Mix: dy.Mix{ID: "m1", Name: "测试合集", Episode: 2, Updated: 3}}
		ep3 := dy.Video{ID: "v3", Desc: "尚未观看第三集", Author: "作者", Mix: dy.Mix{ID: "m1", Name: "测试合集", Episode: 3, Updated: 3}}
		a.hub.Record(hub.Item{Source: hub.Douyin, ID: "v2", Title: ep2.Desc})

		sh := &sheet{done: true, tab: sheetTabMix, v: ep1}
		f := sh.feed(sheetTabMix)
		f.done = true
		f.items = []dy.Video{ep1, ep2, ep3}

		tt := ui.NewTester(func(c *ui.Context) { a.commentPanel(c, sh, sideW(1100)) }, 1100, 760)
		tt.Frame()
		tt.Frame()
		if !tt.HasText("已看") || !tt.HasText("未看") {
			t.Fatalf("dark=%v missing 已看/未看 badges in sheetTabMix: %q", dark, tt.Texts())
		}
		unwatchedContrast := sideRowTitleContrast(t, tt, 1100, "尚未观看第三集")
		watchedContrast := sideRowTitleContrast(t, tt, 1100, "已经看过第二集")
		if unwatchedContrast <= watchedContrast {
			t.Fatalf("dark=%v sheetTabMix unwatched contrast %d should exceed watched contrast %d", dark, unwatchedContrast, watchedContrast)
		}

		// Collected mixes grid: unfinished mix vs finished mix.
		a.setMixCollected(dy.CollectedMix{Mix: dy.Mix{ID: "mix-done", Name: "全看完了的合集", Updated: 2}, Total: 2}, false, true)
		a.recordMixWatched(dy.Video{ID: "d1", Mix: dy.Mix{ID: "mix-done", Episode: 1}})
		a.recordMixWatched(dy.Video{ID: "d2", Mix: dy.Mix{ID: "mix-done", Episode: 2}})

		a.setMixCollected(dy.CollectedMix{Mix: dy.Mix{ID: "mix-todo", Name: "还有未看的合集", Updated: 6}, Total: 6}, false, true)
		a.recordMixWatched(dy.Video{ID: "t1", Mix: dy.Mix{ID: "mix-todo", Episode: 1}})

		gridPage := &page{title: "收藏", grid: true, dramas: a.newCollectedMixesList("暂无收藏的合集")}
		a.pages = []*page{gridPage}
		a.moreDramas(gridPage)
		gtt := newTesterSized(a, 1200, 960)
		waitUntil(t, a, gtt, "collected mixes grid ready", func() bool {
			return gtt.HasText("还有未看的合集") && gtt.HasText("全看完了的合集") && gtt.HasText("还有 5 集未观看") && gtt.HasText("已看完")
		})
		if len(gridPage.dramas.items) < 2 || gridPage.dramas.items[0].ID != "mix-todo" {
			t.Fatalf("dark=%v expected unfinished mix sorted before finished mix, got %+v", dark, gridPage.dramas.items)
		}
		todoContrast := cardTitleContrast(t, gtt, 1200, "还有未看的合集")
		doneContrast := cardTitleContrast(t, gtt, 1200, "全看完了的合集")
		if todoContrast <= doneContrast {
			t.Fatalf("dark=%v collected grid unfinished contrast %d should exceed finished contrast %d", dark, todoContrast, doneContrast)
		}

		// Mix episode page grid: unwatched episode vs watched episode.
		epMeta := dy.Drama{ID: "m1", Kind: dy.DramaKindMix, Title: "测试合集", Updated: 3, Total: 3}
		epGridPage := &page{
			title:     dramaTitle + epMeta.Title,
			grid:      true,
			done:      true,
			covers:    portraitCovers,
			dramaMeta: &epMeta,
			dramas:    &dyDramaList{episodeGrid: true},
			list:      []*slot{{v: ep2}, {v: ep3}},
		}
		a.pages = []*page{epGridPage}
		ett := newTesterSized(a, 1200, 960)
		ett.Frame()
		ett.Frame()
		if !ett.HasText("已看") || !ett.HasText("未看") {
			t.Fatalf("dark=%v missing 已看/未看 badges on mix episode page: %q", dark, ett.Texts())
		}
		epUnwatchedContrast := cardTitleContrast(t, ett, 1200, "尚未观看第三集")
		epWatchedContrast := cardTitleContrast(t, ett, 1200, "已经看过第二集")
		if epUnwatchedContrast <= epWatchedContrast {
			t.Fatalf("dark=%v episode page unwatched contrast %d should exceed watched contrast %d", dark, epUnwatchedContrast, epWatchedContrast)
		}
	}
}

// #1189: Switching to 合集收藏 inside Douyin's 我的收藏 works alongside 全部
// and custom folders, even when the account has zero custom folders.
func TestDyMix1189SavesTabSwitchToCollectedMixes(t *testing.T) {
	t.Parallel()
	client := newDyDramaAppClient(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/aweme/v1/web/collects/list/":
			return `{"status_code":0,"collects_list":[],"has_more":false}`
		case "/aweme/v1/web/aweme/listcollection/":
			return `{"status_code":0,"aweme_list":[{"aweme_id":"sv1","desc":"收藏里的普通视频","author":{"nickname":"小甲"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?sv1"]}}}],"cursor":0,"has_more":0}`
		case "/aweme/v1/web/mix/listcollection/":
			return `{"status_code":0,"cursor":0,"has_more":0,"mix_infos":[{"mix_id":"cm9","mix_name":"云端收藏合集","cover_url":{"url_list":["https://img/cm9.jpg"]},"author":{"nickname":"导演A","sec_uid":"secA"},"statis":{"updated_to_episode":9,"total_episode":9,"current_episode":4,"has_updated_episode":2}}]}`
		default:
			return `{"status_code":0}`
		}
	})

	saves := &page{title: "收藏", next: client.Collected(), grid: true, restart: client.Collected, covers: portraitCovers}
	a := withRoots(&app{
		pages:    []*page{stub("推荐", 1)},
		c:        client,
		signedIn: true,
		paused:   true,
		me:       dy.User{ID: "sec-me", Name: "我自己"},
		posted:   make(chan func(), 64),
	})
	a.mine = map[string]*page{
		"作品":   stub("作品", 1),
		"喜欢":   stub("喜欢", 1),
		"收藏":   saves,
		"观看历史": stub("观看历史", 1),
		"稍后再看": stub("稍后再看", 1),
	}
	for _, p := range a.mine {
		p.grid = true
	}
	a.mineTab = "作品"

	// Also add a locally collected mix to verify cloud + local merge.
	a.setMixCollected(dy.CollectedMix{Mix: dy.Mix{ID: "loc1", Name: "本地收藏合集", Updated: 4}, Author: "本地作者", Total: 4}, false, true)

	tt := newTesterSized(a, 1200, 960)
	a.showMine("收藏")
	tt.Frame()
	waitUntil(t, a, tt, "saves page shows 全部 and 合集收藏", func() bool {
		return tt.HasText("全部") && tt.HasText("合集收藏") && tt.HasText("收藏里的普通视频")
	})

	if err := tt.Click("合集收藏"); err != nil {
		t.Fatalf("click 合集收藏: %v", err)
	}
	waitUntil(t, a, tt, "合集收藏 shows merged cloud and local mixes", func() bool {
		return tt.HasText("云端收藏合集") && tt.HasText("本地收藏合集") && tt.HasText("更新 +2 集") && tt.HasText("还有 5 集未观看") && tt.HasText("还有 4 集未观看")
	})
	if tt.HasText("收藏里的普通视频") {
		t.Fatalf("saved videos should not show while 合集收藏 is active: %q", tt.Texts())
	}

	// Switch back to 全部 restores saved videos.
	if err := tt.Click("全部"); err != nil {
		t.Fatalf("click 全部: %v", err)
	}
	waitUntil(t, a, tt, "restored 全部 saved videos", func() bool {
		return tt.HasText("收藏里的普通视频") && !tt.HasText("云端收藏合集")
	})
}
