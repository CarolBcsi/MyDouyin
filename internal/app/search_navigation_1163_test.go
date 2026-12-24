package app

import "testing"

func TestSearchNavigation1163ExitReturnsToPreSearchPage(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	root := a.pages[0]
	searches := []*page{
		{title: "搜索：B", query: "B", grid: true},
		{title: "搜索：C", query: "C", grid: true},
		{title: "搜索：D", query: "D", grid: true},
		{title: "搜索：E", query: "E", grid: true},
		{title: "搜索：F", query: "F", grid: true},
	}
	a.pages = append(a.pages, searches...)
	a.query = "F"

	if !a.canExitShortSearch() || !a.exitShortSearch() {
		t.Fatal("continuous search should offer and execute exit search")
	}
	if len(a.pages) != 1 || a.cur() != root || a.query != "" {
		t.Fatalf("exit search left pages=%d current=%p query=%q", len(a.pages), a.cur(), a.query)
	}
}

func TestSearchNavigation1163BackStillReturnsOneSearchAtATime(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	a.pages = append(a.pages,
		&page{title: "搜索：B", query: "B", grid: true},
		&page{title: "搜索：C", query: "C", grid: true},
	)

	if !a.classicGoBack() || len(a.pages) != 2 || a.cur().query != "B" {
		t.Fatalf("first search back changed pages=%d query=%q", len(a.pages), a.cur().query)
	}
	if !a.classicGoForward() || len(a.pages) != 3 || a.cur().query != "C" {
		t.Fatalf("search forward did not restore C: pages=%d query=%q", len(a.pages), a.cur().query)
	}
}

func TestSearchNavigation1163TikTokSearchPagesCarryQuery(t *testing.T) {
	t.Parallel()
	a, _, _ := newTestBrowserApp()
	// TikTok search pages use the same query marker as Douyin pages.
	p := &page{title: "搜索：TikTok", query: "TikTok", grid: true}
	if !isShortSearchPage(p) || a.canExitShortSearch() {
		t.Fatal("TikTok search page detection should require a page above the root")
	}
}

func TestSearchNavigation1163TopBarButton(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{
		stub("推荐", 1),
		{title: "搜索：B", query: "B", grid: true},
		{title: "搜索：C", query: "C", grid: true},
	}})
	tt := newTester(a)
	if err := tt.Click("返回首页 / 退出搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.pages) != 1 || a.cur().title != "推荐" {
		t.Fatalf("top-bar exit left pages=%d current=%q", len(a.pages), a.cur().title)
	}
}
