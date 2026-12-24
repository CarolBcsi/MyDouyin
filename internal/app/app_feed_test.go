package app

import (
	"slices"
	"testing"

	"douyin/internal/dy"
)

// App 推荐 follows 推荐's rules: it leaves out ads and what the account was
// shown before, and offers 不感兴趣.
func TestAppFeedFollowsRecommendRules(t *testing.T) {
	t.Parallel()
	ad := testNormalVideo("ad", "")
	ad.Ad = true
	served := false
	p := &page{title: "App 推荐", next: func() ([]dy.Video, error) {
		if served {
			return nil, nil
		}
		served = true
		return []dy.Video{testNormalVideo("seen", ""), ad, testNormalVideo("new", "")}, nil
	}}
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 64), skipAds: true})
	a.appFeed, a.pages = p, []*page{p}
	a.markNotInterested = func(string) error { return nil }
	a.keepShownInFeed([]string{"seen"})
	a.more(p)
	waitPosted(t, a, func() bool { return len(p.list) > 0 && !p.fetching })
	if got := ids(p); !slices.Equal(got, []string{"new"}) {
		t.Fatalf("App 推荐 shows %v, want only the new video", got)
	}
	if !slices.Contains(a.shownInFeed(), "new") {
		t.Error("what App 推荐 showed is not kept for the next run")
	}
	if !a.canMarkNotInterested(p.list[0]) {
		t.Error("App 推荐 offers no 不感兴趣")
	}
}

// 切换账号 and 退出登录 empty App 推荐 as they do 推荐.
func TestAccountChangeEmptiesAppFeed(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, launchPage: "feed"})
	a.appFeed = stub("App 推荐", 3)
	a.appFeed.restart = func() dy.Pager[dy.Video] { return func() ([]dy.Video, error) { return nil, nil } }
	a.resetAccount()
	if n := len(a.appFeed.list); n != 0 {
		t.Fatalf("App 推荐 kept %d videos of the account before", n)
	}
}

// Each Douyin tab has its own App 推荐, kept as the tabs switch.
func TestBrowserTabsKeepTheirOwnAppFeed(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.appFeed = stub("App 推荐", 3)
	a.setBrowserMode(true)
	first, own := a.browser.tabs[0], a.appFeed
	second := a.openModeBrowserTab(modeDouyin, false)
	other := a.appFeed
	if other == nil || other == own {
		t.Fatal("the new tab shares the first tab's App 推荐")
	}
	a.activateBrowserTab(first.id)
	if a.appFeed != own {
		t.Fatal("the first tab lost its App 推荐")
	}
	a.activateBrowserTab(second.id)
	if a.appFeed != other {
		t.Fatal("the second tab lost its App 推荐")
	}
}
