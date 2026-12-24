package app

import (
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"douyin/internal/plugin"
)

func TestComicWebtoonWidthClampingAndPersistence(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   int
		want int
	}{
		{-10, comicWebtoonWidthDefaultPct},
		{0, comicWebtoonWidthDefaultPct},
		{10, comicWebtoonWidthMinPct},
		{35, 35},
		{50, 50},
		{65, 65},
		{80, 80},
		{100, 100},
		{140, comicWebtoonWidthMaxPct},
	}
	for _, tc := range cases {
		if got := clampComicWebtoonWidthPct(tc.in); got != tc.want {
			t.Errorf("clampComicWebtoonWidthPct(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}

	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	a := &app{settingsFile: settingsPath}
	if got := a.comicWebtoonWidthPctValue(); got != comicWebtoonWidthDefaultPct {
		t.Fatalf("initial width = %d, want default %d", got, comicWebtoonWidthDefaultPct)
	}

	a.setComicWebtoonWidthPct(50)
	flushTestSettings(t, a)

	reloaded := &app{}
	reloaded.loadSettings(settingsPath)
	if got := reloaded.comicWebtoonWidthPctValue(); got != 50 {
		t.Fatalf("reloaded width = %d, want 50", got)
	}

	// Out-of-bounds value clamps before persisting.
	reloaded.settingsFile = settingsPath
	reloaded.setComicWebtoonWidthPct(20)
	flushTestSettings(t, reloaded)

	reloaded2 := &app{}
	reloaded2.loadSettings(settingsPath)
	if got := reloaded2.comicWebtoonWidthPctValue(); got != comicWebtoonWidthMinPct {
		t.Fatalf("clamped reloaded width = %d, want %d", got, comicWebtoonWidthMinPct)
	}
}

func TestComicWebtoonColumnWidthAndSideMargins(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		winW       float32
		pct        int
		wantColW   float32
		wantMargin float32
	}{
		{"wide 1920 at 50%", 1920, 50, 960, 480},
		{"wide 1920 at default 65%", 1920, 0, 1248, 336},
		{"wide 1920 at 80%", 1920, 80, 1536, 192},
		{"wide 1920 at 100%", 1920, 100, 1920, 0},
		{"wide 1280 at 50%", 1280, 50, 640, 320},
		{"narrow 400 keeps min floor 320", 400, 50, 320, 40},
		{"tiny 280 never exceeds window", 280, 50, 280, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCol := comicWebtoonColumnWidth(tc.winW, tc.pct)
			if math.Abs(float64(gotCol-tc.wantColW)) > 0.5 {
				t.Fatalf("comicWebtoonColumnWidth(%v, %d) = %v, want %v", tc.winW, tc.pct, gotCol, tc.wantColW)
			}
			gotMargin := comicWebtoonSideMargin(tc.winW, gotCol)
			if math.Abs(float64(gotMargin-tc.wantMargin)) > 0.5 {
				t.Fatalf("comicWebtoonSideMargin(%v, %v) = %v, want %v", tc.winW, gotCol, gotMargin, tc.wantMargin)
			}
		})
	}
}

func TestComicPageCounterAndScrollTracking(t *testing.T) {
	t.Parallel()
	// 0-page / loading state must not render "0/0" or "1/1".
	if got := comicPageCounterText(0, 0); got != "" {
		t.Fatalf("comicPageCounterText(0, 0) = %q, want empty", got)
	}
	if got := comicPageCounterText(-3, 34); got != "1/34" {
		t.Fatalf("comicPageCounterText(-3, 34) = %q, want 1/34", got)
	}
	if got := comicPageCounterText(11, 34); got != "12/34" {
		t.Fatalf("comicPageCounterText(11, 34) = %q, want 12/34", got)
	}
	if got := comicPageCounterText(99, 34); got != "34/34" {
		t.Fatalf("comicPageCounterText(99, 34) = %q, want 34/34", got)
	}

	// Track scroll positions from 1/N through N/N with toolbar topOffset.
	heights := make([]float32, 34)
	for i := range heights {
		heights[i] = 1000
	}
	const (
		viewportH = float32(900)
		topOffset = float32(62)
		maxScroll = float32(34000) + topOffset - viewportH
	)

	if idx := comicWebtoonVisiblePageIndex(heights, 0, maxScroll, viewportH, topOffset, 1000); idx != 0 {
		t.Fatalf("top scroll idx = %d, want 0 (1/34)", idx)
	}
	// Page 12 spans [11000, 12000) relative to topOffset; anchor = scrollY + 360 - 62 = scrollY + 298.
	// At scrollY = 11200, anchor = 11498 -> page index 11 -> "12/34".
	idx12 := comicWebtoonVisiblePageIndex(heights, 11200, maxScroll, viewportH, topOffset, 1000)
	if idx12 != 11 || comicPageCounterText(idx12, len(heights)) != "12/34" {
		t.Fatalf("mid scroll idx=%d counter=%q, want 11 (12/34)", idx12, comicPageCounterText(idx12, len(heights)))
	}
	if idxEnd := comicWebtoonVisiblePageIndex(heights, maxScroll, maxScroll, viewportH, topOffset, 1000); idxEnd != 33 {
		t.Fatalf("bottom scroll idx = %d, want 33 (34/34)", idxEnd)
	}

	// Short final page: scrolled all the way to bottom must still reach N/N.
	shortPages := []float32{300, 300, 300, 300}
	if idx := comicWebtoonVisiblePageIndex(shortPages, 400, 400, 800, 0, 300); idx != 3 {
		t.Fatalf("short pages bottom idx = %d, want 3 (4/4)", idx)
	}

	// Jump offset includes topOffset.
	if y, ok := comicWebtoonPageOffsetY(heights, 2, topOffset); !ok || y != 2062 {
		t.Fatalf("comicWebtoonPageOffsetY(2) = (%v, %v), want (2062, true)", y, ok)
	}
	if _, ok := comicWebtoonPageOffsetY([]float32{1000, 0, 1000}, 2, topOffset); ok {
		t.Fatal("expected ready=false when prior page height is unmeasured")
	}
}

type stubCustomComicPlugin struct {
	*emptyPluginInstance
	chapter plugin.ComicChapter
}

func (s *stubCustomComicPlugin) ComicChapter(_ context.Context, _, _ string) (plugin.ComicChapter, error) {
	return s.chapter, nil
}

func (s *stubCustomComicPlugin) SaveComicProgress(_ context.Context, _ plugin.ComicProgress) error {
	return nil
}

func TestComicReaderUIWidthPopoverAndLivePageCounter(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	env.a.settingsFile = filepath.Join(t.TempDir(), "settings.json")

	pages := make([]plugin.ComicPage, 34)
	for i := range pages {
		pages[i] = plugin.ComicPage{Index: i, Width: 900, Height: 1900}
	}
	customInst := &stubCustomComicPlugin{
		emptyPluginInstance: &emptyPluginInstance{},
		chapter: plugin.ComicChapter{
			BookID:    "custom-1",
			BookTitle: "条漫测试",
			ChapterID: "ep-1",
			Title:     "第1话",
			Pages:     pages,
		},
	}

	manifest := plugin.Manifest{
		ID:      "custom-comic-plugin",
		Name:    "Custom Comic",
		Version: "1.0.0",
	}
	reg := env.a.ensurePluginRegistry()
	reg.RegisterCustom(manifest, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		customInst.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		return customInst, nil
	})
	internPluginManifest(manifest)
	env.a.switchMode(pluginMode(manifest.ID))
	p := env.a.ensureActivePlugin()
	if p == nil {
		t.Fatal("active custom comic plugin is nil")
	}

	// 1. Loading / 0-page state must not display "0/0" or "1/1".
	reader := &pluginComicReaderState{
		bookID:         "custom-1",
		bookTitle:      "条漫测试",
		toolbarVisible: true,
		loading:        true,
		jumpToPage:     -1,
	}
	p.push(&pluginPage{kind: pluginPageComicReader, title: "条漫测试", comicReader: reader})
	env.tt.Frame()
	if texts := strings.Join(env.tt.Texts(), "\n"); strings.Contains(texts, "0/0") || strings.Contains(texts, "1/1") {
		t.Fatalf("loading comic reader showed bogus page counter: %q", texts)
	}

	// 2. Loaded 34-page webtoon chapter shows "1/34" and tracks scroll to "12/34".
	reader.loading = false
	reader.chapter = customInst.chapter
	reader.pageHeights = make([]float32, len(pages))
	env.tt.Frame()
	if !env.tt.HasText("1/34") {
		t.Fatalf("expected 1/34 counter on first page; texts=%q", env.tt.Texts())
	}

	// Compute scroll Y corresponding to page 12 (index 11) with current rendered heights.
	var page12Y float32 = 62
	for i := 0; i < 11; i++ {
		page12Y += reader.pageHeights[i]
	}
	reader.scroll.Y = page12Y
	reader.scroll.MaxY = page12Y * 3
	env.tt.Frame()
	if reader.pageIdx != 11 {
		t.Fatalf("pageIdx after scroll = %d, want 11", reader.pageIdx)
	}
	if !env.tt.HasText("12/34") {
		t.Fatalf("expected 12/34 counter after scrolling; texts=%q", env.tt.Texts())
	}

	// 3. Toolbar width button opens popover; picking 50% and stepping -5% updates & persists width.
	if err := env.tt.Click("条漫宽度"); err != nil {
		t.Fatalf("click 条漫宽度: %v; texts=%q", err, env.tt.Texts())
	}
	env.tt.Frame()
	if !reader.widthMenuOpen {
		t.Fatal("expected widthMenuOpen=true after clicking 条漫宽度")
	}
	if err := env.tt.Click("50%"); err != nil {
		t.Fatalf("click 50%% preset: %v; texts=%q", err, env.tt.Texts())
	}
	env.tt.Frame()
	if got := env.a.comicWebtoonWidthPctValue(); got != 50 {
		t.Fatalf("width after 50%% preset = %d, want 50", got)
	}
	if err := env.tt.Click("收窄条漫宽度"); err != nil {
		t.Fatalf("click 收窄条漫宽度: %v", err)
	}
	env.tt.Frame()
	if got := env.a.comicWebtoonWidthPctValue(); got != 45 {
		t.Fatalf("width after decrement = %d, want 45", got)
	}

	// Esc closes width popover first without leaving the comic reader.
	if !env.a.pluginEscape() || reader.widthMenuOpen || p.top().kind != pluginPageComicReader {
		t.Fatalf("first Esc should close width popover while staying in reader (widthMenuOpen=%v)", reader.widthMenuOpen)
	}

	// Collapsing toolbar still shows corner HUD "12/34".
	reader.toolbarVisible = false
	env.tt.Frame()
	if !env.tt.HasText("12/34") {
		t.Fatalf("collapsed toolbar must still display live page counter 12/34; texts=%q", env.tt.Texts())
	}
}
