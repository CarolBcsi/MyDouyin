// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/beilunyang/openhongguo/sdk"
	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
)

type fqOfflineRoundTripper struct{}

func (fqOfflineRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline test transport")
}

// newOfflineFQService builds an in-memory fq.Service that never touches the network.
func newOfflineFQService(cfg fq.Config) (*fq.Service, error) {
	cfg.Dir = ""
	cfg.DisableOHG = true
	cfg.HTTPClient = &http.Client{Transport: fqOfflineRoundTripper{}}
	cfg.QPS = 100
	cfg.Burst = 100
	return fq.NewService(cfg)
}

func newFQTestApp(t *testing.T, srv *httptest.Server) (*app, *ui.Tester) {
	t.Helper()
	dir := t.TempDir()
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 128),
		newFQService: func(cfg fq.Config) (*fq.Service, error) {
			cfg.Dir = dir
			cfg.DisableOHG = true
			cfg.QPS = 100
			cfg.Burst = 100
			if srv != nil {
				cfg.WebBaseURL = srv.URL
				cfg.SearchBaseURL = srv.URL
				cfg.AppAPIOrigin = srv.URL
				cfg.AppRegisterOrigin = srv.URL
				cfg.HTTPClient = srv.Client()
			} else {
				cfg.HTTPClient = &http.Client{Transport: fqOfflineRoundTripper{}}
			}
			return fq.NewService(cfg)
		},
	})
	tt := newTester(a)
	tt.Frame()
	return a, tt
}

func waitFQ(t *testing.T, a *app, tt *ui.Tester, cond func() bool, desc string) {
	t.Helper()
	deadline := time.After(giveUp)
	for !cond() {
		select {
		case fn := <-a.posted:
			fn()
			tt.Frame()
		case <-deadline:
			t.Fatalf("timed out waiting for %s; texts=%q", desc, tt.Texts())
		}
	}
	tt.Frame()
}

func TestFanqieModeRegistrationAndShortcut(t *testing.T) {
	t.Parallel()
	origLight := lightPal.accent
	origDark := darkPal.accent

	for _, raw := range []string{"fanqie", "fq", "novel", "myfanqie", "FANQIE"} {
		if got := parseAppMode(raw); got != modeFanqie {
			t.Fatalf("parseAppMode(%q) = %v, want modeFanqie", raw, got)
		}
	}
	if modeFanqie.String() != "fanqie" || modeTitle(modeFanqie) != "MyFanqie" || modeLogo(modeFanqie) != fanqieLogo {
		t.Fatalf("mode identity mismatch: str=%q title=%q logo=%v", modeFanqie.String(), modeTitle(modeFanqie), modeLogo(modeFanqie))
	}
	if int(modeFanqie) >= modeCount {
		t.Fatalf("modeFanqie = %d out of modeCount = %d", int(modeFanqie), modeCount)
	}
	if paletteFor(true, modeFanqie).accent != fanqieAccent || paletteFor(false, modeFanqie).accent != fanqieAccent {
		t.Fatal("paletteFor(modeFanqie) did not apply fanqieAccent")
	}
	if lightPal.accent != origLight || darkPal.accent != origDark {
		t.Fatal("paletteFor mutated lightPal/darkPal")
	}
	if what, ok := reservedKey(keyCombo{ui.Cmd, ui.Key6}); !ok || what != "窗口快捷键" {
		t.Fatalf("Cmd+6 reserved = (%q, %v), want window shortcut", what, ok)
	}

	initCalls := 0
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 64),
		newFQService: func(cfg fq.Config) (*fq.Service, error) {
			initCalls++
			return newOfflineFQService(cfg)
		},
	})
	tt := newTester(a)
	tt.Frame()
	if a.fq != nil || initCalls != 0 {
		t.Fatalf("expected lazy fq init in Douyin mode, got fq=%v calls=%d", a.fq, initCalls)
	}

	tt.Key(ui.Cmd, ui.Key6)
	tt.Frame()
	if a.mode != modeFanqie || initCalls != 1 || a.fq == nil {
		t.Fatalf("Cmd+6 failed: mode=%v calls=%d fq=%v", a.mode, initCalls, a.fq)
	}
	if a.showsPlayer() {
		t.Fatal("expected showsPlayer() == false in modeFanqie")
	}
	if !a.mainVideo.off {
		t.Fatal("expected mainVideo.off == true in modeFanqie")
	}
	for _, want := range []string{"MyFanqie", "我的书架", "书架还是空的", "逛逛书城"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q in empty Fanqie shelf: %q", want, tt.Texts())
		}
	}

	// Switch away and back: reuses existing fqApp without re-initializing.
	tt.Key(ui.Cmd, ui.Key1)
	tt.Frame()
	tt.Key(ui.Cmd, ui.Key6)
	tt.Frame()
	if a.mode != modeFanqie || initCalls != 1 {
		t.Fatalf("re-entering modeFanqie re-initialized: mode=%v calls=%d", a.mode, initCalls)
	}

	a.fqClose()
	if a.fq != nil {
		t.Fatal("fqClose did not nil a.fq")
	}
}

func TestFanqieSideDropMessages(t *testing.T) {
	t.Parallel()
	// MyFanqie dragged beside 抖音 or TikTok reads in the side pane (#341).
	for _, cur := range []appMode{modeDouyin, modeTikTok} {
		a := &app{mode: cur}
		if act, msg := a.sideDropOf(modeFanqie); act != dropBeside {
			t.Fatalf("from %v drop fanqie: act=%v %q, want dropBeside", cur, act, msg)
		}
	}
	// 抖音 dragged onto MyFanqie takes the main pane, MyFanqie going beside.
	a := &app{mode: modeFanqie}
	if act, msg := a.sideDropOf(modeDouyin); act != dropSwap || strings.Contains(msg, "共用短视频引擎") {
		t.Fatalf("from fanqie drop douyin: act=%v msg=%q", act, msg)
	}
	// Dragging Douyin/TikTok pair still returns the short-video engine message.
	a.mode = modeDouyin
	if act, msg := a.sideDropOf(modeTikTok); act != dropRefuse || !strings.Contains(msg, "共用短视频引擎") {
		t.Fatalf("from douyin drop tiktok: act=%v msg=%q", act, msg)
	}
	// MyFanqie goes beside a long-video mode, which stays in the main pane.
	a.mode = modeHongguo
	if act, _ := a.sideDropOf(modeFanqie); act != dropBeside {
		t.Fatalf("from hongguo drop fanqie: act=%v, want dropBeside", act)
	}
	// Sideable mode drops cleanly beside modeFanqie.
	a.mode = modeFanqie
	if act, _ := a.sideDropOf(modeBili); act != dropBeside {
		t.Fatalf("from fanqie drop bili: act=%v, want dropBeside", act)
	}
	// MyFanqie in the main pane moves beside with its book, playing or not.
	if act, msg := a.sideDropOf(modeFanqie); act != dropPin || msg != "把主栏的 MyFanqie 放到副栏" {
		t.Fatalf("from fanqie drop fanqie: act=%v %q, want dropPin", act, msg)
	}
}

func TestFanqieSettingsRoundTripAndZeroCache(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(file)
	if a.fqFontSizeValue() != 18 || a.fqLineHeightPctValue() != 175 || a.fqPageWidthValue() != 760 ||
		a.fqPaperThemeValue() != "follow" || a.fqPageModeValue() != "scroll" || a.fqTapTurnValue() != fqTapTurnOff ||
		a.fqCacheLimitMBValue() != 100 || !a.fqRecordHistoryEnabled() {
		t.Fatalf("defaults mismatch: font=%d line=%d width=%d theme=%q mode=%q tap=%q cache=%d hist=%v",
			a.fqFontSizeValue(), a.fqLineHeightPctValue(), a.fqPageWidthValue(),
			a.fqPaperThemeValue(), a.fqPageModeValue(), a.fqTapTurnValue(), a.fqCacheLimitMBValue(), a.fqRecordHistoryEnabled())
	}

	// Explicitly disable cache (0 MB) and change every Fanqie setting.
	a.mode = modeFanqie
	a.fqFontSize = 22
	a.fqLineHeightPct = 200
	a.fqPageWidth = 900
	a.fqPaperTheme = "sepia"
	a.fqPageMode = "paged"
	a.fqTapTurn = fqTapTurnLR
	a.fqSetCacheLimitMB(0)
	a.fqRecordHistoryOff = true
	a.fqSidecarURL = "http://127.0.0.1:8787"
	a.fqSidecarAllowRemote = true
	a.fqSidecarChapterPath = "/v1/chapter"
	flushTestSettings(t, a)

	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	txt := string(raw)
	for _, want := range []string{
		`"mode": "fanqie"`,
		`"fqFontSize": 22`,
		`"fqLineHeight": 200`,
		`"fqPageWidth": 900`,
		`"fqPaperTheme": "sepia"`,
		`"fqPageMode": "paged"`,
		`"fqTapTurn": "lr"`,
		`"fqCacheLimitMB": 0`,
		`"fqRecordHistory": false`,
		`"fqSidecarURL": "http://127.0.0.1:8787"`,
		`"fqSidecarAllowRemote": true`,
		`"fqSidecarChapterPath": "/v1/chapter"`,
	} {
		if !strings.Contains(txt, want) {
			t.Fatalf("saved JSON missing %s:\n%s", want, txt)
		}
	}

	next := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	next.loadSettings(file)
	if next.mode != modeFanqie || next.fqFontSizeValue() != 22 || next.fqLineHeightPctValue() != 200 ||
		next.fqPageWidthValue() != 900 || next.fqPaperThemeValue() != "sepia" || next.fqPageModeValue() != "paged" ||
		next.fqTapTurnValue() != fqTapTurnLR ||
		next.fqCacheLimitMBValue() != 0 || !next.fqCacheLimitSet || next.fqRecordHistoryEnabled() ||
		next.fqSidecarURL != "http://127.0.0.1:8787" || !next.fqSidecarAllowRemote || next.fqSidecarChapterPath != "/v1/chapter" {
		t.Fatalf("round-trip mismatch: tap=%q cache=%d (set=%v) hist=%v sidecar=%q/%v/%q",
			next.fqTapTurnValue(), next.fqCacheLimitMBValue(), next.fqCacheLimitSet, next.fqRecordHistoryEnabled(),
			next.fqSidecarURL, next.fqSidecarAllowRemote, next.fqSidecarChapterPath)
	}
	if cfg := next.fqConfig(); cfg.CacheLimitMB != 0 {
		t.Fatalf("fqConfig().CacheLimitMB = %d, want 0", cfg.CacheLimitMB)
	}

	// Out-of-range values clamp properly on load.
	clampedFile := filepath.Join(t.TempDir(), "clamped.json")
	os.WriteFile(clampedFile, []byte(`{"fqFontSize":99,"fqLineHeight":50,"fqPageWidth":2500,"fqPaperTheme":"bogus","fqPageMode":"weird","fqTapTurn":"invalid","fqCacheLimitMB":99999}`), 0o644)
	clamped := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	clamped.loadSettings(clampedFile)
	if clamped.fqFontSizeValue() != 32 || clamped.fqLineHeightPctValue() != 130 || clamped.fqPageWidthValue() != fqMaxPageWidth ||
		clamped.fqPaperThemeValue() != "follow" || clamped.fqPageModeValue() != "scroll" || clamped.fqTapTurnValue() != fqTapTurnOff || clamped.fqCacheLimitMBValue() != 2048 {
		t.Fatalf("clamp mismatch: font=%d line=%d width=%d theme=%q mode=%q tap=%q cache=%d",
			clamped.fqFontSizeValue(), clamped.fqLineHeightPctValue(), clamped.fqPageWidthValue(),
			clamped.fqPaperThemeValue(), clamped.fqPageModeValue(), clamped.fqTapTurnValue(), clamped.fqCacheLimitMBValue())
	}
}

func TestFanqieSettingsDialogOpensChannelsTab(t *testing.T) {
	t.Parallel()
	a, tt := newFQTestApp(t, nil)
	a.switchMode(modeFanqie)
	tt.Frame()
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.settingsOpen || a.settingsPage != settingsModes || a.settingsModeGroup != modeGroupRead {
		t.Fatalf("expected settings to open on settingsModes/modeGroupRead, got open=%v page=%v group=%v", a.settingsOpen, a.settingsPage, a.settingsModeGroup)
	}
	// Scroll to reveal the 番茄小说 settings card.
	tvClickScrolled(t, a, tt, "左中右")
	tt.Frame()
	if a.fqTapTurnValue() != fqTapTurnLCR {
		t.Fatalf("expected settings 点击翻页 click to set %q, got %q", fqTapTurnLCR, a.fqTapTurnValue())
	}
	tvClickScrolled(t, a, tt, "记录阅读历史开关")
	tt.Frame()
	if a.fqRecordHistoryEnabled() {
		t.Fatal("expected 记录阅读历史开关 click to disable history recording")
	}
}

func TestFanqieVirtualizedCollapsibleTOC1600Chapters(t *testing.T) {
	t.Parallel()
	const numVols = 4
	const perVol = 400
	vols := make([]fq.Volume, numVols)
	order := 1
	for vi := range numVols {
		chs := make([]fq.ChapterMeta, perVol)
		for ci := range perVol {
			chs[ci] = fq.ChapterMeta{
				ItemID: fmt.Sprintf("item-%d", order),
				Title:  fmt.Sprintf("第%d章 卷%d测试章节", order, vi+1),
				Order:  order,
				Locked: order > 1000,
			}
			order++
		}
		vols[vi] = fq.Volume{Name: fmt.Sprintf("第%d卷", vi+1), Chapters: chs}
	}

	d := newFQDetailState(fq.BookSummary{BookID: "7143038691944959011", Title: "十日终焉", Author: "杀虫队队员", WordCount: 2865000})
	d.applyVolumes(vols, nil)
	if len(d.chapters) != numVols*perVol {
		t.Fatalf("chapters = %d, want %d", len(d.chapters), numVols*perVol)
	}
	if len(d.tocRows) != 1+fqTOCSectionSize {
		t.Fatalf("section tocRows = %d, want a volume header and %d chapters", len(d.tocRows), fqTOCSectionSize)
	}
	if !d.tocRows[0].isVolume || d.tocRows[0].volName != "第1卷" || d.tocRows[1].chapter.ItemID != "item-1" {
		t.Fatalf("unexpected ascending TOC head: %+v %+v", d.tocRows[0], d.tocRows[1])
	}

	// Collapse volume 0 -> hides its chapters immediately, and only its own.
	d.toggleVolume(0)
	if len(d.tocRows) != 1 {
		t.Fatalf("after collapse vol 0 tocRows = %d, want its header alone", len(d.tocRows))
	}
	d.setSection(4)
	if len(d.tocRows) != 1+fqTOCSectionSize || d.tocRows[0].volName != "第2卷" || d.tocRows[1].chapter.ItemID != "item-401" {
		t.Fatalf("unexpected fifth section: %d rows, %+v", len(d.tocRows), d.tocRows[0])
	}

	// Reverse order keeps the section and lists it from its last chapter.
	d.toggleReverse()
	if d.tocRows[1].chapter.ItemID != "item-500" || d.tocRows[1].order != 500 || d.tocRows[100].chapter.ItemID != "item-401" {
		t.Fatalf("unexpected reverse section: %+v %+v", d.tocRows[1], d.tocRows[100])
	}

	// Collapse all leaves only volume headers.
	d.setAllCollapsed(true)
	if len(d.tocRows) != 1 {
		t.Fatalf("collapsed-all tocRows = %d, want 1", len(d.tocRows))
	}
}

func TestFanqieBrowseSearchDetailShelfAndFallbackReader(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/rank/recommend/list":
			json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"has_more": true,
					"book_list": []map[string]any{
						{"book_id": "7143038691944959011", "book_name": "十日终焉", "author": "杀虫队队员", "category": "悬疑脑洞", "creation_status": "0", "word_number": 2865000, "score": "9.8"},
					},
				},
			})
		case r.URL.Path == "/api/author/misc/top_book_list/v1/":
			json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"book_list": []map[string]any{
						{"book_id": "7000000000000000002", "book_name": "热门测试书", "author": "甲作者", "word_number": 520000},
					},
				},
			})
		case r.URL.Path == "/api/node/publication/list":
			json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"total_count": 1,
					"publication_list": []map[string]any{
						{"book_id": "7000000000000000003", "book_name": "出版测试书", "author": "乙作者", "book_type": "都市脑洞"},
					},
				},
			})
		case r.URL.Path == "/rank":
			state, _ := json.Marshal(map[string]any{
				"rank": map[string]any{
					"readRankList": []map[string]any{
						{"book_id": "7143038691944959011", "book_name": "十日终焉", "author": "杀虫队队员", "category": "悬疑", "abstract": "当太阳熄灭后。"},
					},
					"newRankList": []map[string]any{
						{"book_id": "7000000000000000009", "book_name": "新书榜测试", "author": "丁作者", "category": "科幻"},
					},
				},
			})
			fmt.Fprintf(w, `<html><script>window.__INITIAL_STATE__=%s;</script></html>`, state)
		case r.URL.Path == "/api/novel/channel/homepage/search/search/v1/":
			json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"has_more": false,
					"ret_data": []map[string]any{
						{"book_id": "7143038691944959011", "title": "十日终焉", "author": "杀虫队队员", "genre": "0", "category": "悬疑", "abstract": "推荐设置喜欢"},
					},
				},
			})
		case r.URL.Path == "/custom/search":
			json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"id": "c-1", "title": "自定义书源小说", "author": "丙作者"},
				},
			})
		case r.URL.Path == "/page/7143038691944959011":
			state, _ := json.Marshal(map[string]any{
				"page": map[string]any{
					"bookId":           "7143038691944959011",
					"bookName":         "十日终焉",
					"author":           "杀虫队队员",
					"abstract":         "当我以为这只是寻常的一天时，一切都变了。",
					"category":         "悬疑脑洞",
					"creationStatus":   "0",
					"wordNumber":       2865000,
					"chapterTotal":     2,
					"lastChapterTitle": "第二章 终焉",
					"volumeNameList":   []string{"第一卷 终焉之地"},
					"chapterListWithVolume": [][]map[string]any{
						{
							{"itemId": "7143038691944959101", "title": "第一章 开始", "needPay": 0},
							{"itemId": "7143038691944959102", "title": "第二章 终焉", "needPay": 1, "isLocked": true},
						},
					},
				},
			})
			fmt.Fprintf(w, `<html><script>window.__INITIAL_STATE__=%s;</script></html>`, state)
		case r.URL.Path == "/api/reader/directory/detail":
			json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"chapterListWithVolume": [][]map[string]any{
						{
							{"itemId": "7143038691944959101", "title": "第一章 开始", "volume_name": "第一卷 终焉之地", "needPay": 0},
							{"itemId": "7143038691944959102", "title": "第二章 终焉", "volume_name": "第一卷 终焉之地", "needPay": 1},
						},
					},
				},
			})
		case r.URL.Path == "/reader/7143038691944959101":
			state, _ := json.Marshal(map[string]any{
				"reader": map[string]any{
					"chapterData": map[string]any{
						"bookId":     "7143038691944959011",
						"itemId":     "7143038691944959101",
						"bookName":   "十日终焉",
						"title":      "第一章 开始",
						"content":    "<p>推荐</p><p>这是一段正文段落。</p>",
						"nextItemId": "7143038691944959102",
					},
				},
			})
			fmt.Fprintf(w, `<html><script>window.__INITIAL_STATE__=%s;</script></html>`, state)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	a.switchMode(modeFanqie)
	tt.Frame()

	// Register an enabled custom declarative BookSource for merged search check.
	if err := a.fq.svc.SaveSource(fq.BookSource{
		ID:         "ext-1",
		Name:       "测试书源",
		BaseURL:    srv.URL,
		Enabled:    true,
		AllowLocal: true,
		SearchURL:  srv.URL + "/custom/search?q={query}",
		SearchMode: fq.RuleModeJSON,
		Search:     fq.SearchRule{List: "items", BookID: "id", Title: "title", Author: "author"},
	}); err != nil {
		t.Fatal(err)
	}
	a.fq.reloadLocal()

	// Empty shelf CTA -> 书城 推荐
	if err := tt.Click("逛逛书城"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.mallRec.loaded }, "mall recommend")
	if !tt.HasText("十日终焉") || !tt.HasText("286.5 万字") {
		t.Fatalf("mall recommend missing book: %q", tt.Texts())
	}

	// Switch to 热门 and 出版 tabs.
	if err := tt.Click("热门"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.mallTop.loaded }, "mall top")
	if !tt.HasText("热门测试书") {
		t.Fatalf("mall top missing book: %q", tt.Texts())
	}

	if err := tt.Click("出版"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.mallPub.loaded }, "mall pub")
	if !tt.HasText("出版测试书") {
		t.Fatalf("mall pub missing book: %q", tt.Texts())
	}

	// 榜单
	a.fqSelectRoot(fqRootRank)
	waitFQ(t, a, tt, func() bool { return a.fq.rank.loaded }, "ranks")
	if !tt.HasText("阅读榜") || !tt.HasText("十日终焉") {
		t.Fatalf("rank view missing board/book: %q", tt.Texts())
	}
	if err := tt.Click("新书榜"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("新书榜测试") {
		t.Fatalf("rank view did not switch to 新书榜: %q", tt.Texts())
	}

	// 搜索 across 全部 sources (built-in + custom).
	a.fqSearch("终焉")
	waitFQ(t, a, tt, func() bool {
		top := a.fq.top()
		return top != nil && top.search != nil && !top.search.list.loading
	}, "merged search")
	if !tt.HasText("十日终焉") || !tt.HasText("自定义书源小说") {
		t.Fatalf("merged search missing items: %q", tt.Texts())
	}
	// Filter to built-in 番茄 only.
	if err := tt.Click("番茄"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.top().search.list.loaded }, "fanqie-only search")
	if !tt.HasText("十日终焉") || tt.HasText("自定义书源小说") {
		t.Fatalf("fanqie-only filter leaked custom item: %q", tt.Texts())
	}

	// Open book detail -> verify metadata, volume TOC, and shelf toggle.
	if err := tt.Click("十日终焉"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool {
		top := a.fq.top()
		return top != nil && top.detail != nil && top.detail.detail != nil && top.detail.dir != nil
	}, "book detail + directory")
	for _, want := range []string{"十日终焉", "杀虫队队员", "已完结", "286.5 万字", "第一卷 终焉之地", "第一章 开始", "第二章 终焉", "锁"} {
		if !tt.HasText(want) {
			t.Fatalf("detail view missing %q: %q", want, tt.Texts())
		}
	}

	// Add to shelf.
	if err := tt.Click("加入书架"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("已在书架") || len(a.fq.shelf) != 1 {
		t.Fatalf("shelf toggle failed: shelf=%d texts=%q", len(a.fq.shelf), tt.Texts())
	}

	// Open chapter 1 -> verify rawText does NOT translate Chinese prose in English UI!
	if err := tt.Click("第一章 开始"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter load")
	setUILang(langEnglish)
	tt.Frame()
	if !tt.HasText("推荐") || !tt.HasText("这是一段正文段落。") {
		setUILang("")
		t.Fatalf("rawText corrupted Chinese prose in English UI: %q", tt.Texts())
	}
	setUILang("")
	tt.Frame()

	// Escape pops reader -> detail (now shows 继续阅读（第 1 章） and 上次读到).
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if top := a.fq.top(); top == nil || top.kind != fqPageDetail {
		t.Fatalf("expected Escape to return to detail, got %+v", top)
	}
	if !tt.HasText("继续阅读（第 1 章）") || !tt.HasText("上次读到") {
		t.Fatalf("detail missing resume badge after reading: %q", tt.Texts())
	}

	// Check 历史 tab has reading record.
	a.fqSelectRoot(fqRootRecent)
	tt.Frame()
	if !tt.HasText("十日终焉") || !tt.HasText("读到第 1 章") {
		t.Fatalf("recent view missing entry: %q", tt.Texts())
	}

	// Check 书架 has the book and remove button works.
	a.fqSelectRoot(fqRootShelf)
	tt.Frame()
	if !tt.HasText("十日终焉") || !tt.HasText("继续阅读") {
		t.Fatalf("shelf view missing book: %q", tt.Texts())
	}
	if err := tt.Click("移出书架"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.fq.shelf) != 0 || !tt.HasText("书架还是空的") {
		t.Fatalf("remove from shelf failed: shelf=%d texts=%q", len(a.fq.shelf), tt.Texts())
	}

	// fqReadableCategory extracts primary Name from JSON array CategoryV2 without leaking raw JSON.
	if got := fqReadableCategory(`[{"ObjectId":539,"Name":"悬疑脑洞"}]`); got != "悬疑脑洞" {
		t.Fatalf("fqReadableCategory(json array) = %q, want 悬疑脑洞", got)
	}
	if got := fqReadableCategory(`{"broken":true}`); got != "" {
		t.Fatalf("fqReadableCategory(json object) = %q, want empty", got)
	}

	// fqOpenBookByID switches from Douyin directly into Fanqie book detail.
	a.switchMode(modeDouyin)
	tt.Frame()
	a.fqOpenBookByID("fanqie", "7143038691944959011", "十日终焉", "")
	tt.Frame()
	if a.mode != modeFanqie || a.fq.top() == nil || a.fq.top().kind != fqPageDetail {
		t.Fatalf("fqOpenBookByID failed: mode=%v top=%+v", a.mode, a.fq.top())
	}
}

type fqTestOHGTransport struct {
	fn func(*sdk.Request) (*sdk.Response, error)
}

func (s fqTestOHGTransport) Do(_ context.Context, req *sdk.Request) (*sdk.Response, error) {
	return s.fn(req)
}

func TestFanqieMallCategoryLoadsDefaultAndPreservesTabs(t *testing.T) {
	t.Parallel()
	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/author/book/category_list/v0/" {
			if r.URL.Query().Get("gender") == "1" {
				_, _ = w.Write([]byte(`{"code":0,"data":[{"category_id":1141,"label":"主分类","name":"西方奇幻"},{"category_id":1140,"label":"主分类","name":"东方仙侠"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":[{"category_id":747,"label":"主分类","name":"女频悬疑"},{"category_id":1140,"label":"主分类","name":"东方仙侠"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"list":[]}}`))
	}))
	defer webSrv.Close()

	ohgTr := fqTestOHGTransport{fn: func(req *sdk.Request) (*sdk.Response, error) {
		u, _ := url.Parse(req.URL)
		switch u.Path {
		case "/service/2/device_register/":
			return &sdk.Response{StatusCode: 200, Body: []byte(`{"new_user":1,"device_id_str":"7100000000000001","install_id_str":"7100000000000002"}`)}, nil
		case "/reading/bookapi/new_category/front/v1/":
			return &sdk.Response{StatusCode: 200, Body: []byte(`{"code":0,"message":"SUCCESS","data":{"category_tab_config":{"tab_type_list":[8,1,0],"tab_name_list":["全部","男生","女生"],"default_tab":8}}}`)}, nil
		case "/reading/bookapi/new_category/landing/v1/":
			cid := u.Query().Get("category_id")
			status := u.Query().Get("book_status")
			title := "悬疑首本书"
			if cid == "1141" {
				title = "奇幻男频书"
			} else if cid == "1140" && status == "0" {
				title = "仙侠完结书"
			} else if cid == "1140" {
				title = "仙侠连载书"
			}
			body := fmt.Sprintf(`{"code":0,"message":"SUCCESS","data":{"offset":10,"has_more":false,"category":{"id":%s,"name":"分类"},"rule":{"book_status":[{"name":"全部","value":"2"},{"name":"完结","value":"0"}]},"book_info":[{"book_id":"7100%s%s","book_name":%q,"author":"作者","category":"测试","word_number":"120000"}]}}`, cid, cid, status, title)
			return &sdk.Response{StatusCode: 200, Body: []byte(body)}, nil
		default:
			return &sdk.Response{StatusCode: 404, Body: []byte(`{}`)}, nil
		}
	}}

	dir := t.TempDir()
	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 128),
		newFQService: func(cfg fq.Config) (*fq.Service, error) {
			cfg.Dir = dir
			cfg.Secrets = fq.NewMemorySecretStore()
			cfg.WebBaseURL = webSrv.URL
			cfg.SearchBaseURL = webSrv.URL
			cfg.HTTPClient = webSrv.Client()
			cfg.OHGTransport = ohgTr
			cfg.QPS = 100
			cfg.Burst = 100
			return fq.NewService(cfg)
		},
	})
	tt := newTester(a)
	a.switchMode(modeFanqie)
	a.fqSelectRoot(fqRootMall)
	a.fqSelectMallTab(fqMallCategory)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return a.fq.mallCat.loaded && !a.fq.mallCat.list.loading }, "initial mall category")
	if a.fq.mallCat.err != "" || a.fq.mallCat.catID != "747" || a.fq.mallCat.activeTab != "8" || !tt.HasText("悬疑首本书") {
		t.Fatalf("unexpected initial category state: err=%q catID=%q tab=%q texts=%q", a.fq.mallCat.err, a.fq.mallCat.catID, a.fq.mallCat.activeTab, tt.Texts())
	}

	// Switch main category + filter: gender tabs (全部/男生/女生) must remain intact.
	a.fqSelectMallCategory("1140")
	waitFQ(t, a, tt, func() bool { return !a.fq.mallCat.list.loading && tt.HasText("仙侠连载书") }, "switch main category")
	a.fqSelectMallCategoryFilter("book_status", "0", false)
	waitFQ(t, a, tt, func() bool { return !a.fq.mallCat.list.loading && tt.HasText("仙侠完结书") }, "apply book_status filter")
	if len(a.fq.mallCat.tabs) != 3 {
		t.Fatalf("expected 3 gender tabs preserved after landing reload, got %+v", a.fq.mallCat.tabs)
	}

	// Switch gender tab to 男生 (1): keeps 东方仙侠 (present in male list), or switches when missing.
	a.fqSelectMallCategory("747")
	waitFQ(t, a, tt, func() bool { return !a.fq.mallCat.list.loading && a.fq.mallCat.catID == "747" }, "back to 747")
	a.fqSelectMallCategoryFilter("book_status", "0", false)
	waitFQ(t, a, tt, func() bool { return !a.fq.mallCat.list.loading }, "filter on 747")
	a.fqSelectMallCategoryTab("1")
	waitFQ(t, a, tt, func() bool { return !a.fq.mallCat.list.loading && tt.HasText("奇幻男频书") }, "switch to male tab")
	if a.fq.mallCat.catID != "1141" || len(a.fq.mallCat.filters) != 0 || len(a.fq.mallCat.tabs) != 3 {
		t.Fatalf("unexpected male tab state: catID=%q filters=%v tabs=%v", a.fq.mallCat.catID, a.fq.mallCat.filters, a.fq.mallCat.tabs)
	}
}

func TestFQDesktopBookScoresRenderedAcrossViews(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, tt := newFQTestApp(t, nil)
	a.switchMode(modeFanqie)
	f := a.ensureFQ()

	// 1. Shelf card renders normalized golden star score and ignores invalid/heat scores.
	if _, err := f.svc.AddToShelf(fq.ShelfItem{
		BookID:   "7143038691944959011",
		SourceID: fq.BuiltinSourceID,
		Title:    "十日终焉",
		Author:   "杀虫队队员",
		Score:    "9.9",
	}); err != nil {
		t.Fatalf("AddToShelf scored: %v", err)
	}
	if _, err := f.svc.AddToShelf(fq.ShelfItem{
		BookID:   "7143038691944959012",
		SourceID: fq.BuiltinSourceID,
		Title:    "无分书",
		Author:   "新人",
		Score:    "2550万热度",
	}); err != nil {
		t.Fatalf("AddToShelf unscored: %v", err)
	}
	f.reloadLocal()
	a.fqSelectRoot(fqRootShelf)
	tt.Frame()
	if !tt.HasText("★ 9.9") {
		t.Fatalf("shelf card missing star score badge; texts=%q", tt.Texts())
	}
	if tt.HasText("2550万热度") {
		t.Fatalf("shelf card leaked heat string into score; texts=%q", tt.Texts())
	}

	// 2. Bookmall cover grid renders ★ 9.6 on poster card.
	a.fqSelectRoot(fqRootMall)
	f.mallTab = fqMallRecommend
	f.mallRec.loaded = true
	f.mallRec.loading = false
	f.mallRec.items = []fq.BookSummary{{
		BookID:   "7617740782291651646",
		SourceID: fq.BuiltinSourceID,
		Title:    "请活到天明时分",
		Author:   "作者A",
		Score:    "9.6",
	}}
	tt.Frame()
	if !tt.HasText("★ 9.6") {
		t.Fatalf("poster card missing ★ 9.6; texts=%q", tt.Texts())
	}

	// 3. Ranks wide card renders ★ 9.5 分 badge.
	a.fqSelectRoot(fqRootRank)
	f.rank.loaded = true
	f.rank.loading = false
	f.rank.boards = []fq.RankBoard{{
		ID:   "top",
		Name: "总榜",
		Items: []fq.BookSummary{{
			BookID:   "7665193065501445145",
			SourceID: fq.BuiltinSourceID,
			Title:    "神通者",
			Author:   "作者B",
			Score:    "9.5",
		}},
	}}
	f.rank.activeBoard = 0
	tt.Frame()
	if !tt.HasText("★ 9.5 分") {
		t.Fatalf("rank wide card missing ★ 9.5 分; texts=%q", tt.Texts())
	}

	// 4. Book detail header displays score from loaded reviews even when detail.Score was empty.
	d := newFQDetailState(fq.BookSummary{
		BookID:   "7276384138653862966",
		SourceID: fq.BuiltinSourceID,
		Title:    "我不是戏神",
		Author:   "三九音域",
	})
	d.detail = &fq.BookDetail{BookSummary: d.summary}
	d.reviews.score = "9.8"
	d.reviews.scoreCount = 123000
	f.push(&fqPage{kind: fqPageDetail, title: d.summary.Title, detail: d})
	tt.Frame()
	if !tt.HasText("★ 9.8 分") || !tt.HasText("12.3万 人评分") {
		t.Fatalf("detail hero missing review fallback score/count; texts=%q", tt.Texts())
	}
}

func TestFQTOCVirtualListCollapseClicks(t *testing.T) {
	t.Parallel()
	makeVols := func(names ...string) []fq.Volume {
		vols := make([]fq.Volume, len(names))
		order := 1
		for vi, name := range names {
			chs := make([]fq.ChapterMeta, 12)
			for ci := range chs {
				chs[ci] = fq.ChapterMeta{
					ItemID: fmt.Sprintf("ch-%d", order),
					Title:  fmt.Sprintf("第%d章 卷%d测试", order, vi+1),
					Order:  order,
				}
				order++
			}
			vols[vi] = fq.Volume{Name: name, Chapters: chs}
		}
		return vols
	}

	t.Run("detail_single_volume_header_click", func(t *testing.T) {
		a, tt := newFQTestApp(t, nil)
		a.switchMode(modeFanqie)
		f := a.ensureFQ()
		d := newFQDetailState(fq.BookSummary{
			BookID:   "7300000000000000001",
			SourceID: fq.BuiltinSourceID,
			Title:    "修仙界搞回收，破产仙子请自重",
			Author:   "欧小皇",
		})
		d.detail = &fq.BookDetail{BookSummary: d.summary}
		d.applyVolumes(makeVols("第一卷：默认"), nil)
		f.push(&fqPage{kind: fqPageDetail, title: d.summary.Title, detail: d})
		tt.Frame()

		if !tt.HasText("第一卷：默认") || !tt.HasText("第1章 卷1测试") {
			t.Fatalf("expected expanded volume before click; texts=%q", tt.Texts())
		}
		if err := tt.Click("第一卷：默认"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !d.collapsed[0] || tt.HasText("第1章 卷1测试") {
			t.Fatalf("expected chapters hidden after collapsing volume; collapsed=%v texts=%q", d.collapsed[0], tt.Texts())
		}
		if err := tt.Click("第一卷：默认"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if d.collapsed[0] || !tt.HasText("第1章 卷1测试") {
			t.Fatalf("expected chapters restored after re-expanding volume; collapsed=%v texts=%q", d.collapsed[0], tt.Texts())
		}
	})

	t.Run("detail_collapse_all_toolbar_click", func(t *testing.T) {
		a, tt := newFQTestApp(t, nil)
		a.switchMode(modeFanqie)
		f := a.ensureFQ()
		d := newFQDetailState(fq.BookSummary{
			BookID:   "7300000000000000002",
			SourceID: fq.BuiltinSourceID,
			Title:    "多卷目录折叠测试",
		})
		d.detail = &fq.BookDetail{BookSummary: d.summary}
		d.applyVolumes(makeVols("第一卷：初入", "第二卷：远行"), nil)
		f.push(&fqPage{kind: fqPageDetail, title: d.summary.Title, detail: d})
		tt.Frame()

		if err := tt.Click("收起全部"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !d.allCollapsed() || tt.HasText("第1章 卷1测试") {
			t.Fatalf("expected all volumes collapsed; texts=%q", tt.Texts())
		}
		if err := tt.Click("展开全部"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if d.allCollapsed() || !tt.HasText("第1章 卷1测试") {
			t.Fatalf("expected volumes expanded again; texts=%q", tt.Texts())
		}
	})

	t.Run("reader_toc_drawer_volume_header_click", func(t *testing.T) {
		a, tt := newFQTestApp(t, nil)
		a.switchMode(modeFanqie)
		f := a.ensureFQ()
		toc := newFQDetailState(fq.BookSummary{
			BookID:   "7300000000000000003",
			SourceID: fq.BuiltinSourceID,
			Title:    "阅读器抽屉折叠测试",
		})
		toc.applyVolumes(makeVols("第一卷：默认"), nil)
		rd := &f.reader
		rd.sourceID = fq.BuiltinSourceID
		rd.bookID = toc.bookID
		rd.itemID = "ch-1"
		rd.order = 1
		rd.chapter = &fq.ChapterContent{
			BookID:     toc.bookID,
			ItemID:     "ch-1",
			Title:      "第1章 卷1测试",
			Paragraphs: []string{"第一段正文。"},
		}
		rd.trimmedParas = []string{"第一段正文。"}
		rd.toc = toc
		rd.tocOpen = true
		f.push(&fqPage{kind: fqPageReader, title: toc.summary.Title})
		tt.Frame()

		if !tt.HasText("第一卷：默认") || !tt.HasText("第3章 卷1测试") {
			t.Fatalf("expected reader TOC expanded before click; texts=%q", tt.Texts())
		}
		if err := tt.Click("第一卷：默认"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !toc.collapsed[0] || tt.HasText("第3章 卷1测试") {
			t.Fatalf("expected reader TOC chapters hidden after collapse; texts=%q", tt.Texts())
		}
		if err := tt.Click("第一卷：默认"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if toc.collapsed[0] || !tt.HasText("第3章 卷1测试") {
			t.Fatalf("expected reader TOC chapters restored after expand; texts=%q", tt.Texts())
		}
	})
}
