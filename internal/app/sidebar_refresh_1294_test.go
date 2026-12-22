package app

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/plugin"
	"douyin/internal/rr"
	"douyin/internal/yt"
)

func clickDockItem(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Name == label && info.Bounds.W > 0 && info.Bounds.X < 90 {
			tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
			return
		}
	}
	t.Fatalf("dock item %q not found in left sidebar; texts=%q", label, tt.Texts())
}

func assertNoRefreshBtn(t *testing.T, tt *ui.Tester, where string) {
	t.Helper()
	if tt.HasText("刷新") || tt.HasText("刷新热门") {
		t.Fatalf("%s should not render redundant standalone 刷新 button; texts=%q", where, tt.Texts())
	}
}

func waitAppPost(t *testing.T, a *app, tt *ui.Tester, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(giveUp)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			tt.Frame()
			return
		}
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(8 * time.Millisecond):
		}
	}
	t.Fatalf("timeout waiting for %s; texts=%q", what, tt.Texts())
}

func TestSidebarRefresh1294_YouTube(t *testing.T) {
	t.Parallel()
	var homeCalls, searchCalls atomic.Int32
	var failHome atomic.Bool
	svc := &stubYTService{
		homeFn: func(context.Context, string) (yt.FeedPage, error) {
			n := homeCalls.Add(1)
			if failHome.Load() {
				return yt.FeedPage{}, errors.New("yt home down")
			}
			return yt.FeedPage{Items: []yt.Video{{ID: fmt.Sprintf("yt1294home%02d", n), Title: fmt.Sprintf("YT首页批%d", n)}}}, nil
		},
		searchFn: func(context.Context, string, string) (yt.FeedPage, error) {
			n := searchCalls.Add(1)
			return yt.FeedPage{Items: []yt.Video{{ID: fmt.Sprintf("yt1294srch%02d", n), Title: fmt.Sprintf("YT搜索批%d", n)}}}, nil
		},
	}
	a := withRoots(&app{
		pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 128),
		settingsFile: filepath.Join(t.TempDir(), "settings.json"),
		newYTService: func(yt.Config) yt.Service { return svc },
	})
	stubOfflineServices(a)
	tt := newTester(a)
	t.Cleanup(func() { a.ytClose(); a.settingsSave.cancel() })

	a.switchMode(modeYouTube)
	waitYTPost(t, a, tt, func() bool { return tt.HasText("YT首页批1") })
	assertNoRefreshBtn(t, tt, "YouTube home")

	clickDockItem(t, tt, "首页")
	waitYTPost(t, a, tt, func() bool { return tt.HasText("YT首页批2") })
	tt.Key(0, ui.KeyF5)
	waitYTPost(t, a, tt, func() bool { return tt.HasText("YT首页批3") })
	tt.Key(ui.Cmd, ui.KeyR)
	waitYTPost(t, a, tt, func() bool { return tt.HasText("YT首页批4") })

	a.ytSearch("golang")
	waitYTPost(t, a, tt, func() bool { return tt.HasText("YT搜索批1") })
	assertNoRefreshBtn(t, tt, "YouTube search")
	tt.Key(0, ui.KeyF5)
	waitYTPost(t, a, tt, func() bool { return tt.HasText("YT搜索批2") })

	a.ytSelectRoot(ytRootHome)
	failHome.Store(true)
	clickDockItem(t, tt, "首页")
	waitYTPost(t, a, tt, func() bool { return tt.HasText("yt home down") && tt.HasText("重试") })
	failHome.Store(false)
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	waitYTPost(t, a, tt, func() bool { return tt.HasText("YT首页批6") })
}

func TestSidebarRefresh1294_Renren(t *testing.T) {
	t.Parallel()
	var homeCalls, filterCalls, rankCalls, searchCalls atomic.Int32
	var failHome atomic.Bool
	svc := &stubRRService{
		categoriesFn: func(context.Context) ([]rr.Channel, error) {
			return []rr.Channel{{ID: "ch1", Name: "精选", Position: "HOME"}}, nil
		},
		homePageFn: func(context.Context, string, int) (rr.HomePage, error) {
			n := homeCalls.Add(1)
			if failHome.Load() {
				return rr.HomePage{}, errors.New("rr home err")
			}
			return rr.HomePage{Sections: []rr.Section{{Name: "热播", Items: []rr.Drama{{ID: fmt.Sprintf("d%d", n), Title: fmt.Sprintf("人人首页批%d", n)}}}}}, nil
		},
		filterPanelFn: func(context.Context) ([]rr.FilterRow, error) {
			return []rr.FilterRow{{Type: "area", Name: "地区", Options: []rr.FilterOption{{Name: "全部", Value: ""}}}}, nil
		},
		filterSearchFn: func(context.Context, rr.FilterQuery) (rr.Page[rr.Drama], error) {
			n := filterCalls.Add(1)
			return rr.Page[rr.Drama]{Items: []rr.Drama{{ID: fmt.Sprintf("f%d", n), Title: fmt.Sprintf("人人分类批%d", n)}}}, nil
		},
		rankHomeFn: func(context.Context) ([]rr.RankContainer, error) {
			return []rr.RankContainer{{ID: 1, Name: "热榜", Boards: []rr.RankBoard{{ID: 10, Name: "美剧榜"}}}}, nil
		},
		rankListFn: func(context.Context, int64, int, int) (rr.Page[rr.Drama], error) {
			n := rankCalls.Add(1)
			return rr.Page[rr.Drama]{Items: []rr.Drama{{ID: fmt.Sprintf("r%d", n), Title: fmt.Sprintf("人人榜单批%d", n)}}}, nil
		},
		searchFn: func(context.Context, string, string, int) (rr.Page[rr.Drama], error) {
			n := searchCalls.Add(1)
			return rr.Page[rr.Drama]{Items: []rr.Drama{{ID: fmt.Sprintf("s%d", n), Title: fmt.Sprintf("人人搜索批%d", n)}}}, nil
		},
	}
	a, tt, _ := newRRTestApp(t, svc, nil)
	a.switchMode(modeRenren)

	waitAppPost(t, a, tt, "rr home 1", func() bool { return tt.HasText("人人首页批1") })
	assertNoRefreshBtn(t, tt, "Renren home")
	clickDockItem(t, tt, "首页")
	waitAppPost(t, a, tt, "rr home 2", func() bool { return tt.HasText("人人首页批2") })
	tt.Key(0, ui.KeyF5)
	waitAppPost(t, a, tt, "rr home 3", func() bool { return tt.HasText("人人首页批3") })

	clickDockItem(t, tt, "分类")
	waitAppPost(t, a, tt, "rr filter 1", func() bool { return tt.HasText("人人分类批1") })
	assertNoRefreshBtn(t, tt, "Renren filter")
	clickDockItem(t, tt, "分类")
	waitAppPost(t, a, tt, "rr filter 2", func() bool { return tt.HasText("人人分类批2") })

	clickDockItem(t, tt, "榜单")
	waitAppPost(t, a, tt, "rr rank 1", func() bool { return tt.HasText("人人榜单批1") })
	assertNoRefreshBtn(t, tt, "Renren rank")
	clickDockItem(t, tt, "榜单")
	waitAppPost(t, a, tt, "rr rank 2", func() bool { return tt.HasText("人人榜单批2") })

	a.rrSearch("权力的游戏")
	waitAppPost(t, a, tt, "rr search 1", func() bool { return tt.HasText("人人搜索批1") })
	assertNoRefreshBtn(t, tt, "Renren search")
	tt.Key(0, ui.KeyF5)
	waitAppPost(t, a, tt, "rr search 2", func() bool { return tt.HasText("人人搜索批2") })

	a.rrSelectRoot(rrRootHome)
	failHome.Store(true)
	clickDockItem(t, tt, "首页")
	waitAppPost(t, a, tt, "rr error", func() bool { return tt.HasText("rr home err") && tt.HasText("重试") })
	failHome.Store(false)
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	waitAppPost(t, a, tt, "rr recovered", func() bool { return tt.HasText("人人首页批5") })
}

func TestSidebarRefresh1294_PluginStandardRoots(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	a, tt, dp := env.a, env.tt, env.dp

	a.switchMode(modePlugin)
	p := a.activePlugin()
	env.wait(t, "plugin home loaded", func() bool { return p.homeLoaded })
	assertNoRefreshBtn(t, tt, "plugin home")

	homeCount := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.homeCalls) }
	browseCount := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.browseCalls) }
	shortCount := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.shortCalls) }
	calCount := func() int { dp.mu.Lock(); defer dp.mu.Unlock(); return len(dp.calCalls) }

	before := homeCount()
	clickDockItem(t, tt, "推荐")
	env.wait(t, "plugin home re-click", func() bool { return homeCount() > before && !p.homeLoading })

	// Deep inside a pushed page: clicking active root pops first without reloading; clicking again refreshes.
	p.stack = append(p.stack, &pluginPage{kind: pluginPageSearch, title: "子页", search: newPluginCardList()})
	tt.Frame()
	beforePop := homeCount()
	a.pluginSelectRootFor(p, pluginRootHome)
	tt.Frame()
	if len(p.stack) != 0 || homeCount() != beforePop {
		t.Fatalf("clicking active root from stack should pop first without reload: stack=%d calls=%d->%d", len(p.stack), beforePop, homeCount())
	}
	a.pluginSelectRootFor(p, pluginRootHome)
	env.wait(t, "second click refreshes", func() bool { return homeCount() > beforePop && !p.homeLoading })

	beforeF5 := homeCount()
	tt.Key(0, ui.KeyF5)
	env.wait(t, "F5 refreshes plugin home", func() bool { return homeCount() > beforeF5 && !p.homeLoading })

	clickDockItem(t, tt, "影视库")
	env.wait(t, "catalog loaded", func() bool { return p.catalog.loaded })
	assertNoRefreshBtn(t, tt, "plugin catalog")
	bc := browseCount()
	clickDockItem(t, tt, "影视库")
	env.wait(t, "catalog refreshed", func() bool { return browseCount() > bc && !p.catalog.loading })

	clickDockItem(t, tt, "短剧")
	env.wait(t, "short drama loaded", func() bool { return p.shortLoaded })
	assertNoRefreshBtn(t, tt, "plugin short drama")
	sc := shortCount()
	clickDockItem(t, tt, "短剧")
	env.wait(t, "short drama refreshed", func() bool { return shortCount() > sc && !p.shortLoading })

	clickDockItem(t, tt, "追剧周表")
	env.wait(t, "calendar loaded", func() bool { return p.calLoaded })
	assertNoRefreshBtn(t, tt, "plugin calendar")
	cc := calCount()
	clickDockItem(t, tt, "追剧周表")
	env.wait(t, "calendar refreshed", func() bool { return calCount() > cc && !p.calLoading })

	clickDockItem(t, tt, "AI 找片")
	tt.Frame()
	if a.refreshFunc() != nil {
		t.Fatal("AI 找片 static root must not register destructive F5 refresh")
	}
}

type sidebarRefreshPluginStub struct {
	emptyPluginInstance
	browseFn func(context.Context, plugin.BrowseQuery) (plugin.BrowsePage, error)
}

func (s *sidebarRefreshPluginStub) BrowseCatalog(ctx context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	return s.browseFn(ctx, q)
}

func TestSidebarRefresh1294_PluginFeedAndSocial(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	a, tt := env.a, env.tt
	reg := a.ensurePluginRegistry()

	var feedCalls, wfCalls atomic.Int32
	feedInst := &sidebarRefreshPluginStub{browseFn: func(context.Context, plugin.BrowseQuery) (plugin.BrowsePage, error) {
		n := feedCalls.Add(1)
		return plugin.BrowsePage{Cards: []plugin.CatalogCard{{ID: fmt.Sprintf("fcard-%d", n), Title: fmt.Sprintf("Feed批%d", n)}}}, nil
	}}
	feedMan := plugin.Manifest{
		ID: "sr1294_feed", Version: "1.0.0", Name: "SRFeed", Label: "知乎测试",
		Group: "reading", Capabilities: []string{plugin.CapCatalog}, Layout: plugin.LayoutFeed,
		Channels: []plugin.ChannelSpec{{ID: "recommend", Title: "推荐", Kind: "feed"}},
	}
	reg.RegisterCustom(feedMan, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		feedInst.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return feedInst, nil
	})
	internPluginManifest(feedMan)

	a.switchMode(pluginMode("sr1294_feed"))
	pFeed := a.activePlugin()
	env.wait(t, "feed loaded", func() bool { l := pFeed.feedList("recommend"); return l.loaded && !l.loading && len(l.items) > 0 })
	assertNoRefreshBtn(t, tt, "feed plugin channel root")
	firstTitle := pFeed.feedList("recommend").items[0].Title
	clickDockItem(t, tt, "推荐")
	env.wait(t, "feed refreshed", func() bool {
		l := pFeed.feedList("recommend")
		return l.loaded && !l.loading && len(l.items) > 0 && l.items[0].Title != firstTitle
	})
	secondTitle := pFeed.feedList("recommend").items[0].Title
	tt.Key(0, ui.KeyF5)
	env.wait(t, "feed F5", func() bool {
		l := pFeed.feedList("recommend")
		return l.loaded && !l.loading && len(l.items) > 0 && l.items[0].Title != secondTitle
	})

	wfInst := &sidebarRefreshPluginStub{browseFn: func(context.Context, plugin.BrowseQuery) (plugin.BrowsePage, error) {
		n := wfCalls.Add(1)
		return plugin.BrowsePage{Cards: []plugin.CatalogCard{{ID: fmt.Sprintf("wcard-%d", n), Title: fmt.Sprintf("瀑布流批%d", n)}}}, nil
	}}
	wfMan := plugin.Manifest{
		ID: "sr1294_ins", Version: "1.0.0", Name: "SRIns", Label: "图集测试",
		Group: "social", Capabilities: []string{plugin.CapCatalog}, Layout: plugin.LayoutWaterfall,
		Channels: []plugin.ChannelSpec{{ID: "home", Title: "首页", View: plugin.ChannelViewMasonry}},
	}
	reg.RegisterCustom(wfMan, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		wfInst.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return wfInst, nil
	})
	internPluginManifest(wfMan)

	a.switchMode(pluginMode("sr1294_ins"))
	env.wait(t, "waterfall 1", func() bool { return tt.HasText("瀑布流批1") })
	assertNoRefreshBtn(t, tt, "waterfall plugin")
	clickDockItem(t, tt, "首页")
	env.wait(t, "waterfall 2", func() bool { return tt.HasText("瀑布流批2") })
	tt.Key(0, ui.KeyF5)
	env.wait(t, "waterfall 3", func() bool { return tt.HasText("瀑布流批3") })
}

func TestSidebarRefresh1294_BiliPopularAndTikTok(t *testing.T) {
	t.Parallel()
	var popCalls atomic.Int32
	svc := &stubBiliService{
		popularFn: func(context.Context, int) ([]bili.Video, bool, error) {
			n := popCalls.Add(1)
			return []bili.Video{{BVID: fmt.Sprintf("BV1pop%d", n), Title: fmt.Sprintf("B站热门批%d", n), Owner: bili.Author{Name: "UP"}}}, false, nil
		},
	}
	a := withRoots(&app{
		pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 128),
		settingsFile:   filepath.Join(t.TempDir(), "settings.json"),
		newBiliService: func(bili.Config) bili.Service { return svc },
	})
	stubOfflineServices(a)
	tt := newTester(a)
	t.Cleanup(func() { a.biliClose(); a.settingsSave.cancel() })

	a.switchMode(modeBili)
	a.biliSelectRoot(biliRootPopular)
	waitUntil(t, a, tt, "bili popular 1", func() bool { return tt.HasText("B站热门批1") })
	assertNoRefreshBtn(t, tt, "Bilibili popular")
	clickDockItem(t, tt, "热门")
	waitUntil(t, a, tt, "bili popular 2", func() bool { return tt.HasText("B站热门批2") })
	tt.Key(0, ui.KeyF5)
	waitUntil(t, a, tt, "bili popular 3", func() bool { return tt.HasText("B站热门批3") })

	a.ttFeed = numberedList("For You", false)
	a.mode = modeTikTok
	a.pages = []*page{a.ttFeed}
	a.fill()
	settleList(t, a, tt, a.ttFeed)
	clickDockItem(t, tt, "For You")
	settleList(t, a, tt, a.ttFeed)
	if got := firstDesc(a.ttFeed); got != "For You第2批" {
		t.Fatalf("after For You re-click = %q, want For You第2批", got)
	}
}
