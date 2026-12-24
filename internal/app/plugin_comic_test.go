package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/comic"
	"douyin/internal/plugin"
)

func makeTestHalfColorPNG(t *testing.T, w, h int, top, bottom color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	mid := h / 2
	for y := 0; y < h; y++ {
		col := top
		if y >= mid {
			col = bottom
		}
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestIsRadioPluginExcludesComic(t *testing.T) {
	t.Parallel()
	comicPlugin := &pluginApp{
		id: "comic",
		manifest: plugin.Manifest{
			ID:           "comic",
			Name:         "MyComic",
			Label:        "漫画",
			Group:        plugin.GroupReadListen,
			Capabilities: []string{plugin.CapHome, plugin.CapCatalog, plugin.CapDetail, plugin.CapSearch, plugin.CapComic, plugin.CapComicSources},
		},
	}
	if isRadioPlugin(comicPlugin) {
		t.Fatal("isRadioPlugin(comic) = true, want false")
	}
	if isRadioCard(comicPlugin, plugin.CatalogCard{ID: "src::m1", ContentKind: "comic"}) {
		t.Fatal("isRadioCard(comic) = true, want false")
	}

	radioPlugin := &pluginApp{
		id: "radio",
		manifest: plugin.Manifest{
			ID:           "radio",
			Name:         "MyRadio",
			Label:        "网络电台",
			Group:        plugin.GroupReadListen,
			Capabilities: []string{plugin.CapHome, plugin.CapCatalog, plugin.CapDetail, plugin.CapSearch},
		},
	}
	if !isRadioPlugin(radioPlugin) {
		t.Fatal("isRadioPlugin(radio) = false, want true")
	}
}

func TestComicDualSpreadIndices(t *testing.T) {
	t.Parallel()
	// LTR: left = page i, right = page i+1.
	l, r := comicDualSpreadIndices(0, 3, comicDirLTR)
	if l != 0 || r != 1 {
		t.Fatalf("LTR(0,3) = (%d,%d), want (0,1)", l, r)
	}
	l, r = comicDualSpreadIndices(2, 3, comicDirLTR)
	if l != 2 || r != -1 {
		t.Fatalf("LTR(2,3) = (%d,%d), want (2,-1)", l, r)
	}

	// RTL: right = page i, left = page i+1.
	l, r = comicDualSpreadIndices(0, 3, comicDirRTL)
	if l != 1 || r != 0 {
		t.Fatalf("RTL(0,3) = (%d,%d), want (1,0)", l, r)
	}
	l, r = comicDualSpreadIndices(2, 3, comicDirRTL)
	if l != -1 || r != 2 {
		t.Fatalf("RTL(2,3) = (%d,%d), want (-1,2)", l, r)
	}
}

func TestPluginComicEndToEndFlow(t *testing.T) {
	t.Parallel()
	red := color.RGBA{R: 220, G: 40, B: 40, A: 255}
	blue := color.RGBA{R: 40, G: 80, B: 220, A: 255}
	green := color.RGBA{R: 40, G: 180, B: 90, A: 255}

	coverPNG := makeTestHalfColorPNG(t, 64, 96, green, blue)
	// Scrambled comic page: top half is RED, bottom half is BLUE.
	// modifyImage in the Venera source swaps top & bottom halves -> BLUE top, RED bottom.
	scrambledPagePNG := makeTestHalfColorPNG(t, 64, 96, red, blue)

	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `[{"key":"test_manga","name":"Test Manga Source","fileName":"test_manga.js","version":"1.0.0","description":"Local test comic source"}]`)
		case "/test_manga.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = fmt.Fprintf(w, `
class TestMangaSource extends ComicSource {
  name = "Test Manga Source"
  key = "test_manga"
  version = "1.0.0"
  description = "Local test comic source"

  settings = {
    quality: {
      title: "Image Quality",
      type: "select",
      options: [
        { value: "high", text: "High" },
        { value: "low", text: "Low" }
      ],
      default: "high"
    },
    webp: {
      title: "Prefer WebP",
      type: "switch",
      default: false
    },
    endpoint: {
      title: "Custom Host",
      type: "input",
      default: "default.local"
    }
  }

  account = {
    login: async (acc, pwd) => {
      if (!acc || pwd !== "secret") throw "bad credentials";
      return "ok";
    },
    logout: () => {}
  }

  explore = [
    {
      title: "Featured",
      type: "singlePageWithMultiPart",
      load: async () => ({
        "热门推荐": [
          new Comic({
            id: "m1",
            title: "测试漫画",
            subTitle: "测试作者",
            cover: %q + "/cover.png",
            tags: ["热血", "奇幻"]
          })
        ]
      })
    }
  ]

  search = {
    load: async (keyword, options, page) => ({
      comics: [
        new Comic({
          id: "m1",
          title: "测试漫画",
          subTitle: "测试作者",
          cover: %q + "/cover.png",
          tags: ["热血", "奇幻"]
        })
      ],
      maxPage: 1
    })
  }

  comic = {
    loadInfo: async (id) => new ComicDetails({
      title: "测试漫画",
      cover: %q + "/cover.png",
      description: "这是一部用于桌面端端到端测试的漫画简介。",
      tags: {
        "作者": ["测试作者"],
        "题材": ["热血", "奇幻"]
      },
      updateTime: "2026-12-21",
      chapters: new Map([
        ["正篇", new Map([
          ["ch1", "第1话 启程"],
          ["ch2", "第2话 觉醒"]
        ])],
        ["番外", new Map([
          ["ex1", "番外篇 幕后"]
        ])]
      ])
    }),

    loadEp: async (comicId, epId) => {
      if (epId === "ch2") {
        return { images: [%q + "/page0.png", %q + "/page1.png"] };
      }
      return { images: [%q + "/page0.png", %q + "/page1.png", %q + "/page2.png"] };
    },

    onImageLoad: (url, comicId, epId) => {
      const modifyImage = %s
        function modifyImage(image) {
          const w = image.width;
          const h = image.height;
          const half = Math.floor(h / 2);
          const out = Image.empty(w, h);
          out.fillImageRangeAt(0, 0, image, 0, half, w, half);
          out.fillImageRangeAt(0, half, image, 0, 0, w, half);
          return out;
        }
      %s;
      if (url.indexOf("/page") >= 0) {
        return { url, modifyImage };
      }
      return { url };
    }
  }
}
`, srvURL, srvURL, srvURL, srvURL, srvURL, srvURL, srvURL, srvURL, "`", "`")
		case "/cover.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(coverPNG)
		case "/page0.png", "/page1.png", "/page2.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(scrambledPagePNG)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	env := newPluginTestEnv(t)
	reg := env.a.ensurePluginRegistry()
	bundle, ok := plugin.BuiltinBundle("comic")
	if !ok {
		t.Fatal("BuiltinBundle(\"comic\") not found")
	}
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(comic): %v", err)
	}

	env.a.switchMode(pluginMode("comic"))
	p := env.a.ensureActivePlugin()
	if p == nil {
		t.Fatal("active comic plugin is nil")
	}
	if isRadioPlugin(p) {
		t.Fatal("comic plugin must not be treated as radio")
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		t.Fatal("pluginComicManager returned nil; native comic factory was not registered")
	}
	if pluginComicReader(p) == nil {
		t.Fatal("pluginComicReader returned nil")
	}

	// Empty state renders cleanly before any source is installed.
	env.wait(t, "empty comic home loaded", func() bool { return p.homeLoaded })
	env.tt.Frame()
	if !strings.Contains(strings.Join(env.tt.Texts(), "\n"), "尚未安装漫源") {
		t.Fatalf("expected empty-state prompt before source install; texts=%q", env.tt.Texts())
	}

	// Subscribe repo & install local Venera .js source with allowLocal=true.
	mgr.SetRepoAllowLoopbackForTest(true)
	ctx := context.Background()
	sub, err := mgr.AddRepo(ctx, srv.URL+"/index.json")
	if err != nil {
		t.Fatalf("AddRepo: %v", err)
	}
	if len(sub.Sources) != 1 || sub.Sources[0].Key != "test_manga" {
		t.Fatalf("unexpected repo sources: %+v", sub.Sources)
	}
	if _, err := mgr.InstallSourceFromURL(ctx, sub.Sources[0].URL, sub.URL, true); err != nil {
		t.Fatalf("InstallSourceFromURL: %v", err)
	}

	// Exercise Venera Source Manager dialog (repo list, settings form, account form).
	p.comic.sourcesOpen = true
	p.comic.sources.expandedRepos = map[string]bool{sub.URL: true}
	p.comic.sources.settingsOpenKey = "test_manga"
	env.tt.Frame()
	if !env.a.pluginModalOpen() {
		t.Fatal("pluginModalOpen should be true while comic sources dialog is open")
	}
	if err := mgr.SetSourceSetting("test_manga", "quality", "low"); err != nil {
		t.Fatalf("SetSourceSetting(select): %v", err)
	}
	if err := mgr.SetSourceSetting("test_manga", "webp", true); err != nil {
		t.Fatalf("SetSourceSetting(switch): %v", err)
	}
	p.comic.sources.settingsOpenKey = ""
	p.comic.sources.authOpenKey = "test_manga"
	env.tt.Frame()
	if err := mgr.SourceLogin(ctx, "test_manga", "reader1", "secret"); err != nil {
		t.Fatalf("SourceLogin: %v", err)
	}
	if !mgr.Sources()[0].SignedIn {
		t.Fatal("expected SignedIn=true after SourceLogin")
	}
	if err := mgr.SourceLogout(ctx, "test_manga"); err != nil {
		t.Fatalf("SourceLogout: %v", err)
	}
	// Esc closes comic source manager modal.
	if !env.a.pluginEscape() || p.comic.sourcesOpen {
		t.Fatal("pluginEscape should close comic sources dialog")
	}

	// Browse Home feed and verify comic card + comic-img:// cover.
	env.a.pluginLoadHomeFor(p, false)
	env.wait(t, "comic home sections loaded", func() bool {
		return p.homeLoaded && len(p.homeSections) > 0 && len(p.homeSections[0].Cards) > 0
	})
	homeCard := p.homeSections[0].Cards[0]
	if homeCard.ID != "test_manga::m1" || !strings.HasPrefix(homeCard.PosterURL, comic.ImageScheme) {
		t.Fatalf("unexpected home comic card: %+v", homeCard)
	}

	// Search comic.
	env.a.pluginSearchFor(p, "测试")
	env.wait(t, "comic search loaded", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageSearch && top.search != nil && top.search.loaded && len(top.search.items) > 0
	})

	// Open Comic Detail via pluginOpenCardFor and verify grouped chapters, sort, and shelf toggle.
	env.a.pluginOpenCardFor(p, homeCard)
	env.wait(t, "comic detail loaded", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageComicDetail && top.comicDetail != nil && top.comicDetail.loaded
	})
	det := p.top().comicDetail
	if len(det.groups) != 2 || det.groups[0] != "正篇" || det.groups[1] != "番外" {
		t.Fatalf("unexpected chapter groups: %v", det.groups)
	}
	if vis := det.visibleEpisodes(); len(vis) != 2 || vis[0].ID != "ch1" || vis[1].ID != "ch2" {
		t.Fatalf("unexpected 正篇 episodes: %+v", vis)
	}
	det.reverseSort = true
	if vis := det.visibleEpisodes(); len(vis) != 2 || vis[0].ID != "ch2" || vis[1].ID != "ch1" {
		t.Fatalf("unexpected reversed episodes: %+v", vis)
	}
	det.reverseSort = false
	det.activeGroup = 1
	if vis := det.visibleEpisodes(); len(vis) != 1 || vis[0].ID != "ex1" {
		t.Fatalf("unexpected 番外 episodes: %+v", vis)
	}
	det.activeGroup = 0

	// Toggle bookshelf membership via Manager.
	env.a.pluginComicToggleShelf(p, det)
	if !det.inShelf || !mgr.IsInShelf("test_manga", "m1") {
		t.Fatal("expected comic to be added to shelf")
	}
	env.a.pluginComicToggleShelf(p, det)
	if det.inShelf || mgr.IsInShelf("test_manga", "m1") {
		t.Fatal("expected comic to be removed from shelf")
	}
	env.a.pluginComicToggleShelf(p, det)
	if !det.inShelf || !mgr.IsInShelf("test_manga", "m1") {
		t.Fatal("expected comic re-added to shelf")
	}

	// Open Comic Reader on ch1 page 0.
	env.a.pluginOpenComicReader(p, det, "ch1", 0)
	env.wait(t, "comic chapter loaded", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageComicReader && top.comicReader != nil && !top.comicReader.loading && len(top.comicReader.chapter.Pages) == 3
	})
	reader := p.top().comicReader
	page0URL := reader.chapter.Pages[0].URL
	if !strings.HasPrefix(page0URL, comic.ImageScheme) {
		t.Fatalf("expected comic-img:// page URL, got %q", page0URL)
	}

	// Verify ImageFetcher + modifyImage descrambling swapped top (red) and bottom (blue) -> top is now BLUE, bottom is RED.
	fetcher, ok := p.inst.(plugin.ImageFetcher)
	if !ok {
		t.Fatal("comic instance does not implement plugin.ImageFetcher")
	}
	imgBytes, _, handled, err := fetcher.FetchImage(ctx, page0URL)
	if err != nil || !handled {
		t.Fatalf("FetchImage(%q) = handled=%v err=%v", page0URL, handled, err)
	}
	decodedImg, err := png.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		t.Fatalf("png.Decode descrambled image: %v", err)
	}
	topPx := color.RGBAModel.Convert(decodedImg.At(10, 10)).(color.RGBA)
	botPx := color.RGBAModel.Convert(decodedImg.At(10, 80)).(color.RGBA)
	if topPx != blue || botPx != red {
		t.Fatalf("descrambled pixels = top:%v bot:%v, want top:%v bot:%v", topPx, botPx, blue, red)
	}

	// Verify Desktop p.img.getReadable decodes the comic-img:// URL seamlessly in Webtoon mode.
	p.comic.readMode = comicReadWebtoon
	env.wait(t, "webtoon page 0 bitmap decoded via getReadable", func() bool {
		return p.img.getReadable(page0URL) != nil
	})

	// Switch to Single-page RTL mode and test keyboard Left/Right navigation across pages & chapter boundary!
	p.comic.readMode = comicReadSingle
	p.comic.readDir = comicDirRTL
	env.tt.Frame()

	// RTL: Left advances page (0 -> 1 -> 2 -> next chapter ch2 page 0).
	env.tt.Key(0, ui.KeyLeft)
	if reader.pageIdx != 1 {
		t.Fatalf("RTL Left from 0: pageIdx=%d, want 1", reader.pageIdx)
	}
	env.tt.Key(0, ui.KeyLeft)
	if reader.pageIdx != 2 {
		t.Fatalf("RTL Left from 1: pageIdx=%d, want 2", reader.pageIdx)
	}
	env.tt.Key(0, ui.KeyLeft)
	env.wait(t, "RTL Left at last page auto-advances to ch2", func() bool {
		return !reader.loading && reader.chapter.ChapterID == "ch2" && reader.pageIdx == 0
	})

	// RTL: Right retreats across chapter boundary (ch2 page 0 -> ch1 last page 2).
	env.tt.Key(0, ui.KeyRight)
	env.wait(t, "RTL Right at first page retreats to ch1 last page", func() bool {
		return !reader.loading && reader.chapter.ChapterID == "ch1" && reader.pageIdx == 2
	})

	// Switch to Dual-page RTL mode and verify step by 2 & rendering.
	p.comic.readMode = comicReadDual
	reader.pageIdx = 0
	env.tt.Frame()
	env.tt.Key(0, ui.KeyLeft) // RTL Left advances by 2 -> page 2.
	if reader.pageIdx != 2 {
		t.Fatalf("Dual RTL Left from 0: pageIdx=%d, want 2", reader.pageIdx)
	}

	// TOC drawer opens and Esc closes TOC drawer first without popping reader.
	reader.tocOpen = true
	env.tt.Frame()
	if !env.a.pluginEscape() || reader.tocOpen || p.top().kind != pluginPageComicReader {
		t.Fatal("first Esc should close TOC drawer while staying in reader")
	}

	// Second Esc saves progress (ch1 page 2) and pops back to Comic Detail.
	if !env.a.pluginEscape() || p.top().kind != pluginPageComicDetail {
		t.Fatalf("second Esc should exit comic reader back to detail, got top=%+v", p.top())
	}
	prog, hasProg := mgr.GetProgress("test_manga", "m1")
	if !hasProg || prog.ChapterID != "ch1" || prog.PageIndex != 2 {
		t.Fatalf("saved progress = (%+v, %v), want ch1 page 2", prog, hasProg)
	}

	// Reopen Comic Reader with saved progress and verify resume at ch1 page 2!
	env.a.pluginOpenComicReader(p, det, "", comicStartPageSaved)
	env.wait(t, "comic reader resumed saved progress", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageComicReader && top.comicReader != nil && !top.comicReader.loading && top.comicReader.chapter.ChapterID == "ch1"
	})
	if got := p.top().comicReader.pageIdx; got != 2 {
		t.Fatalf("resumed pageIdx = %d, want 2", got)
	}
}

func installTestComicPlugin(t *testing.T) (*pluginTestEnv, *pluginApp, *comic.Manager) {
	t.Helper()
	env := newPluginTestEnv(t)
	reg := env.a.ensurePluginRegistry()
	bundle, ok := plugin.BuiltinBundle("comic")
	if !ok {
		t.Fatal("BuiltinBundle(\"comic\") not found")
	}
	if _, err := reg.Install(bundle); err != nil {
		t.Fatalf("Install(comic): %v", err)
	}
	env.a.switchMode(pluginMode("comic"))
	p := env.a.ensureActivePlugin()
	if p == nil {
		t.Fatal("active comic plugin is nil")
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		t.Fatal("pluginComicManager returned nil")
	}
	return env, p, mgr
}

func TestComicSourceNetworkRoutingUIAndState(t *testing.T) {
	t.Parallel()
	env, p, mgr := installTestComicPlugin(t)

	// Install a source with NO SettingsSchema to verify the settings panel
	// still opens for per-source network routing configuration.
	const script = `
class BareSource extends ComicSource {
  name = "Bare Network Source"
  key = "bare_net"
  version = "1.0.0"
  explore = [{
    title: "Home",
    type: "multiPageComicList",
    load: async () => ({ comics: [], maxPage: 1 })
  }]
}
`
	if _, err := mgr.InstallSourceScript(script, "", "", false); err != nil {
		t.Fatalf("InstallSourceScript: %v", err)
	}

	p.comic.sourcesOpen = true
	p.comic.sources.settingsOpenKey = "bare_net"
	env.tt.Frame()
	texts := strings.Join(env.tt.Texts(), "\n")
	for _, want := range []string{"网络路由", "跟随全局", "直连", "自定义代理"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("expected network routing UI to show %q; texts=%q", want, texts)
		}
	}

	// Switch to direct mode via UI click.
	if err := env.tt.Click("直连"); err != nil {
		t.Fatalf("click 直连: %v", err)
	}
	env.tt.Frame()
	if got := mgr.Sources()[0].NetworkMode; got != comic.NetworkModeDirect {
		t.Fatalf("after clicking 直连: NetworkMode=%q, want %q", got, comic.NetworkModeDirect)
	}
	if !env.tt.HasText("已更新漫源网络路由") {
		t.Fatalf("expected toast 已更新漫源网络路由 in frame texts=%q", env.tt.Texts())
	}

	// Clicking 自定义代理 reveals the proxy input box without prematurely failing.
	if err := env.tt.Click("自定义代理"); err != nil {
		t.Fatalf("click 自定义代理: %v", err)
	}
	env.tt.Frame()
	if !p.comic.sources.netCustomEditing["bare_net"] {
		t.Fatal("expected netCustomEditing[bare_net] = true after selecting 自定义代理")
	}
	if got := mgr.Sources()[0].NetworkMode; got != comic.NetworkModeDirect {
		t.Fatalf("NetworkMode should remain direct until proxy saved, got %q", got)
	}

	// Saving an invalid proxy URL fails and surfaces statusErr.
	if env.a.pluginComicSetSourceNetwork(mgr, &p.comic.sources, "bare_net", comic.NetworkModeCustom, "://bad-url") {
		t.Fatal("expected invalid custom proxy to fail")
	}
	if p.comic.sources.statusErr == "" {
		t.Fatal("expected statusErr to be populated on invalid proxy URL")
	}
	if got := mgr.Sources()[0].NetworkMode; got != comic.NetworkModeDirect {
		t.Fatalf("NetworkMode should stay direct on error, got %q", got)
	}

	// Saving a valid custom proxy URL succeeds and persists.
	if !env.a.pluginComicSetSourceNetwork(mgr, &p.comic.sources, "bare_net", comic.NetworkModeCustom, "http://127.0.0.1:7890") {
		t.Fatalf("expected valid custom proxy to succeed, statusErr=%q", p.comic.sources.statusErr)
	}
	src := mgr.Sources()[0]
	if src.NetworkMode != comic.NetworkModeCustom || src.ProxyURL != "http://127.0.0.1:7890" {
		t.Fatalf("saved network config = (%q, %q), want (custom, http://127.0.0.1:7890)", src.NetworkMode, src.ProxyURL)
	}
	if p.comic.sources.netCustomEditing["bare_net"] {
		t.Fatal("expected netCustomEditing cleared after successful save")
	}

	// Switch back to follow global.
	if err := env.tt.Click("跟随全局"); err != nil {
		t.Fatalf("click 跟随全局: %v", err)
	}
	env.tt.Frame()
	if got := mgr.Sources()[0].NetworkMode; got != comic.NetworkModeGlobal {
		t.Fatalf("after clicking 跟随全局: NetworkMode=%q, want %q", got, comic.NetworkModeGlobal)
	}
}

func TestComicWebLoginHelpersAndCurlImport(t *testing.T) {
	// Session name helper produces isolated deterministic comic-web-<hash> names.
	s1 := comicWebSessionName("/tmp/profA", "mycomic")
	s2 := comicWebSessionName("/tmp/profA", "picacg")
	if !strings.HasPrefix(s1, "comic-web-") || s1 == s2 {
		t.Fatalf("unexpected session names: s1=%q s2=%q", s1, s2)
	}

	// URL normalization allows bare mirror domains and rejects non-http(s) schemes.
	if got := comicNormalizeWebURL("mirror.mycomic.test/login"); got != "https://mirror.mycomic.test/login" {
		t.Fatalf("comicNormalizeWebURL bare = %q", got)
	}
	if got := comicNormalizeWebURL("http://127.0.0.1:8080/a"); got != "http://127.0.0.1:8080/a" {
		t.Fatalf("comicNormalizeWebURL http = %q", got)
	}
	for _, bad := range []string{"", "javascript:alert(1)", "file:///etc/passwd"} {
		if got := comicNormalizeWebURL(bad); got != "" {
			t.Fatalf("comicNormalizeWebURL(%q) = %q, want empty", bad, got)
		}
	}

	// Cookie formatter skips expired items, deduplicates, and joins k=v; ...
	now := time.Now()
	formatted := comicFormatWebCookies([]mygo.Cookie{
		{Name: "cf_clearance", Value: "tok1", Expires: now.Add(time.Hour)},
		{Name: "expired", Value: "old", Expires: now.Add(-time.Minute)},
		{Name: "session", Value: "abc"},
		{Name: "cf_clearance", Value: "tok2", Expires: now.Add(2 * time.Hour)},
	}, now)
	if formatted != "cf_clearance=tok2; session=abc" {
		t.Fatalf("comicFormatWebCookies = %q, want %q", formatted, "cf_clearance=tok2; session=abc")
	}

	// Manual cookie normalizer keeps cURL intact (preserving User-Agent + Cookie)
	// while still normalizing JSON exports.
	curlInput := `curl 'https://cf.example/api' -H 'User-Agent: TestBrowser/99.0' -H 'Cookie: cf_clearance=pass99'`
	if got := comicNormalizeManualCookieInput(curlInput); got != curlInput {
		t.Fatalf("cURL input should be preserved intact, got %q", got)
	}
	if got := comicNormalizeManualCookieInput(`[{"name":"sid","value":"xyz"}]`); got != "sid=xyz" {
		t.Fatalf("JSON cookie normalize = %q, want sid=xyz", got)
	}

	// End-to-end: source WITHOUT account block receives Cookie + User-Agent from Copy as cURL,
	// and WebView button renders when WebViewAvailable is true.
	var (
		mu    sync.Mutex
		gotCK string
		gotUA string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotCK = r.Header.Get("Cookie")
		gotUA = r.Header.Get("User-Agent")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	env, p, mgr := installTestComicPlugin(t)
	script := fmt.Sprintf(`
class CfSource extends ComicSource {
  name = "CF Protected"
  key = "cf_src"
  version = "1.0.0"
  explore = [{
    title: "Home",
    type: "multiPageComicList",
    load: async () => {
      await Network.get(%q + "/feed");
      return { comics: [new Comic({ id: "c1", title: "CF Comic" })], maxPage: 1 };
    }
  }]
}
`, srv.URL)
	if _, err := mgr.InstallSourceScript(script, srv.URL+"/cf.js", "", true); err != nil {
		t.Fatalf("InstallSourceScript: %v", err)
	}

	oldAvail := comicWebViewAvailableFn
	comicWebViewAvailableFn = func() bool { return true }
	defer func() { comicWebViewAvailableFn = oldAvail }()

	p.comic.sourcesOpen = true
	p.comic.sources.authOpenKey = "cf_src"
	env.tt.Frame()
	texts := strings.Join(env.tt.Texts(), "\n")
	for _, want := range []string{"过盾 / Cookie", "网页登录 / 过盾", "导入 Cookie"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("expected non-account source UI to show %q; texts=%q", want, texts)
		}
	}

	// Import cURL via desktop helper (passes raw cURL to SourceImportWebCookies).
	curl := fmt.Sprintf("curl '%s/feed' -H 'User-Agent: CustomBrowser/99.0' -H 'Cookie: cf_clearance=pass123'", srv.URL)
	env.a.pluginComicSourceImportCookies(p, "cf_src", srv.URL, curl)
	env.wait(t, "cURL cookie import finished", func() bool {
		return !p.comic.sources.authBusy && p.comic.sources.statusMsg == "漫源 Cookie 导入成功"
	})

	// Explore request must carry BOTH cf_clearance cookie and extracted User-Agent!
	if _, err := mgr.Explore(context.Background(), "cf_src", 0, 1, ""); err != nil {
		t.Fatalf("Explore after cURL import: %v", err)
	}
	mu.Lock()
	ck, ua := gotCK, gotUA
	mu.Unlock()
	if !strings.Contains(ck, "cf_clearance=pass123") {
		t.Fatalf("server received Cookie=%q, want cf_clearance=pass123", ck)
	}
	if ua != "CustomBrowser/99.0" {
		t.Fatalf("server received User-Agent=%q, want CustomBrowser/99.0", ua)
	}

	// Headless test has a.win == nil: opening WebView modal reports clean error,
	// and a synthetic open webModal is dismissed cleanly by pluginEscape.
	env.a.pluginComicOpenWebModal(p, mgr.Sources()[0])
	if p.comic.sources.statusErr == "" {
		t.Fatal("expected statusErr when opening WebView without desktop window")
	}
	p.comic.sources.webModal = &pluginComicWebModal{
		sourceKey:  "cf_src",
		sourceName: "CF Protected",
		urlDraft:   srv.URL,
		currentURL: srv.URL,
	}
	if !env.a.pluginModalOpen() {
		t.Fatal("pluginModalOpen should be true while webModal is open")
	}
	if !env.a.pluginEscape() || p.comic.sources.webModal != nil {
		t.Fatal("pluginEscape should close comic webModal")
	}
	if !p.comic.sourcesOpen {
		t.Fatal("closing webModal via Esc should keep sources dialog open underneath")
	}
}

func TestComicInteractivePromptAndNoticesBridge(t *testing.T) {
	t.Parallel()
	// 1. Verify data URL base64 image decoding (PNG, JPEG with whitespace, invalid rejection).
	pngBytes := makeTestHalfColorPNG(t, 48, 24, color.RGBA{R: 255, G: 0, B: 0, A: 255}, color.RGBA{R: 0, G: 0, B: 255, A: 255})
	pngDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	bmp, err := decodeComicDataURLBitmap(pngDataURL)
	if err != nil || bmp == nil {
		t.Fatalf("decodeComicDataURLBitmap(PNG): bmp=%v err=%v", bmp, err)
	}
	if bw, bh := bmp.Size(); bw != 48 || bh != 24 {
		t.Fatalf("decoded PNG size = (%d,%d), want (48,24)", bw, bh)
	}

	var jpegBuf bytes.Buffer
	jImg := image.NewRGBA(image.Rect(0, 0, 32, 16))
	if err := jpeg.Encode(&jpegBuf, jImg, nil); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	b64Jpeg := base64.StdEncoding.EncodeToString(jpegBuf.Bytes())
	jpegDataURL := "data:image/jpeg;base64," + b64Jpeg[:10] + "\n" + b64Jpeg[10:]
	jbmp, err := decodeComicDataURLBitmap(jpegDataURL)
	if err != nil || jbmp == nil {
		t.Fatalf("decodeComicDataURLBitmap(JPEG): bmp=%v err=%v", jbmp, err)
	}
	for _, bad := range []string{"", "https://example.com/a.png", "data:text/html;base64,PGI+", "data:image/png;base64,!!!invalid!!!"} {
		if _, err := decodeComicDataURLBitmap(bad); err == nil {
			t.Fatalf("decodeComicDataURLBitmap(%q) expected error, got nil", bad)
		}
	}

	// 2. End-to-end CAPTCHA input (with retry), select dialog, notice toast, and Esc cancel.
	env, p, mgr := installTestComicPlugin(t)
	script := fmt.Sprintf(`
class CaptchaSource extends ComicSource {
  name = "Captcha Source"
  key = "cap_src"
  version = "1.0.0"

  settings = {
    pickNode: {
      title: "Select Mirror",
      type: "callback",
      callback: async () => {
        const idx = await UI.showSelectDialog("选择线路", ["线路A", "线路B", "线路C"], 1);
        if (idx == null || idx < 0) {
          UI.showMessage("已取消选择");
          return;
        }
        UI.showMessage("已切换线路：" + idx);
      }
    }
  }

  account = {
    login: async (acc, pwd) => {
      const code1 = await UI.showInputDialog("输入图形验证码", (v) => {
        if (v !== "7391") return "验证码错误，请重试";
        return null;
      }, %q);
      if (code1 !== "7391") throw "captcha cancelled";
      UI.showMessage("欢迎回来，" + acc);
      return "ok";
    },
    logout: () => {}
  }

  explore = [{
    title: "Home",
    type: "multiPageComicList",
    load: async () => ({ comics: [], maxPage: 1 })
  }]
}
`, pngDataURL)
	if _, err := mgr.InstallSourceScript(script, "", "", false); err != nil {
		t.Fatalf("InstallSourceScript: %v", err)
	}

	// Open sources dialog and trigger login -> CAPTCHA prompt pops up.
	p.comic.sourcesOpen = true
	env.a.pluginComicSourceLogin(p, "cap_src", "hero", "pw")
	env.wait(t, "first captcha prompt pending", func() bool {
		return len(mgr.PendingPrompts()) > 0
	})
	firstID := mgr.PendingPrompts()[0].ID

	// Render frame -> CAPTCHA dialog renders with decoded bitmap.
	env.tt.Frame()
	if !env.a.pluginModalOpen() {
		t.Fatal("pluginModalOpen should be true for pending prompt")
	}
	if p.comic.sources.prompt.imageBmp == nil {
		t.Fatalf("expected CAPTCHA imageBmp decoded, imageErr=%q", p.comic.sources.prompt.imageErr)
	}
	if !strings.Contains(strings.Join(env.tt.Texts(), "\n"), "输入图形验证码") {
		t.Fatalf("expected prompt title on screen; texts=%q", env.tt.Texts())
	}

	// Submit WRONG code -> script re-prompts with validation message and new prompt ID.
	p.comic.sources.prompt.inputDraft = "0000"
	if err := env.tt.Click("提交"); err != nil {
		t.Fatalf("click 提交 (wrong code): %v", err)
	}
	env.wait(t, "retry captcha prompt with new ID", func() bool {
		ps := mgr.PendingPrompts()
		return len(ps) > 0 && ps[0].ID != firstID
	})
	env.tt.Frame()
	if p.comic.sources.prompt.inputDraft != "" {
		t.Fatalf("expected inputDraft reset on new prompt ID, got %q", p.comic.sources.prompt.inputDraft)
	}
	if !strings.Contains(strings.Join(env.tt.Texts(), "\n"), "验证码错误，请重试") {
		t.Fatalf("expected retry error message on screen; texts=%q", env.tt.Texts())
	}

	// Submit RIGHT code -> login finishes and UI.showMessage drains into a.toast!
	p.comic.sources.prompt.inputDraft = "7391"
	if err := env.tt.Click("提交"); err != nil {
		t.Fatalf("click 提交 (right code): %v", err)
	}
	env.wait(t, "login completed after captcha", func() bool {
		return !p.comic.sources.authBusy && mgr.Sources()[0].SignedIn
	})
	env.tt.Frame()
	if p.comic.sources.statusMsg != "欢迎回来，hero" || !env.tt.HasText("欢迎回来，hero") {
		t.Fatalf("expected notice 欢迎回来，hero preserved; statusMsg=%q texts=%q", p.comic.sources.statusMsg, env.tt.Texts())
	}

	// Test select prompt from callback setting.
	cbDone := make(chan error, 1)
	go func() {
		cbDone <- mgr.RunSourceSettingCallback(context.Background(), "cap_src", "pickNode")
	}()
	env.wait(t, "select prompt pending", func() bool {
		ps := mgr.PendingPrompts()
		return len(ps) > 0 && ps[0].Kind == "select"
	})
	env.tt.Frame()
	if !strings.Contains(strings.Join(env.tt.Texts(), "\n"), "选择线路") {
		t.Fatalf("expected select prompt title on screen; texts=%q", env.tt.Texts())
	}
	if err := env.tt.Click("线路C"); err != nil {
		t.Fatalf("click 线路C: %v", err)
	}
	if err := <-cbDone; err != nil {
		t.Fatalf("RunSourceSettingCallback: %v", err)
	}
	env.tt.Frame()
	if p.comic.sources.statusMsg != "已切换线路：2" || !env.tt.HasText("已切换线路：2") {
		t.Fatalf("expected select notice 已切换线路：2; statusMsg=%q texts=%q", p.comic.sources.statusMsg, env.tt.Texts())
	}

	// Test cancelling a pending prompt via pluginEscape().
	cbDone2 := make(chan error, 1)
	go func() {
		cbDone2 <- mgr.RunSourceSettingCallback(context.Background(), "cap_src", "pickNode")
	}()
	env.wait(t, "second select prompt pending", func() bool {
		return len(mgr.PendingPrompts()) > 0
	})
	if !env.a.pluginEscape() {
		t.Fatal("pluginEscape should cancel active prompt")
	}
	if err := <-cbDone2; err != nil {
		t.Fatalf("second callback err: %v", err)
	}
	env.tt.Frame()
	if p.comic.sources.statusMsg != "已取消选择" || !env.tt.HasText("已取消选择") {
		t.Fatalf("expected cancel notice 已取消选择; statusMsg=%q texts=%q", p.comic.sources.statusMsg, env.tt.Texts())
	}
}

func TestComicExploreMultiTabAndDynamicCategoryFilters(t *testing.T) {
	t.Parallel()
	// 1. Pure unit tests for ShowWhen / NotShowWhen filter resolution.
	filters := []comic.CategoryFilter{
		{
			Label:       "地区",
			Options:     []comic.SettingOption{{Value: "", Text: "全部"}, {Value: "jp", Text: "日漫"}},
			NotShowWhen: []string{"排行榜"},
		},
		{
			Label:       "排序",
			Options:     []comic.SettingOption{{Value: "-id", Text: "最新"}, {Value: "hot", Text: "热门"}},
			Default:     "-id",
			NotShowWhen: []string{"排行榜"},
		},
		{
			Label:    "榜单周期",
			Options:  []comic.SettingOption{{Value: "day", Text: "日榜"}, {Value: "week", Text: "周榜"}},
			Default:  "day",
			ShowWhen: []string{"排行榜"},
		},
	}
	visAll := comicVisibleCategoryFilters(filters, "全部")
	if len(visAll) != 2 || visAll[0].Label != "地区" || visAll[1].Label != "排序" {
		t.Fatalf("visible(全部) = %+v, want [地区, 排序]", visAll)
	}
	if opts := comicResolveCategoryOptions(visAll, map[int]string{0: "jp"}); len(opts) != 2 || opts[0] != "jp" || opts[1] != "-id" {
		t.Fatalf("resolve(全部, opt0=jp) = %v, want [jp -id]", opts)
	}
	visRank := comicVisibleCategoryFilters(filters, "排行榜")
	if len(visRank) != 1 || visRank[0].Label != "榜单周期" {
		t.Fatalf("visible(排行榜) = %+v, want [榜单周期]", visRank)
	}
	if opts := comicResolveCategoryOptions(visRank, nil); len(opts) != 1 || opts[0] != "day" {
		t.Fatalf("resolve(排行榜, nil) = %v, want [day]", opts)
	}

	// 2. Full Desktop UI integration test with 2 multi-tab / multi-filter sources.
	env, p, mgr := installTestComicPlugin(t)

	const alphaScript = `
class AlphaManga extends ComicSource {
  name = "Alpha Manga"
  key = "src_alpha"
  version = "1.0.0"

  explore = [
    {
      title: "热门连载",
      type: "multiPageComicList",
      load: async (page) => ({
        comics: [
          new Comic({ id: "a-t0-p" + page, title: "Alpha Tab0 P" + page })
        ],
        maxPage: 2
      })
    },
    {
      title: "新作榜单",
      type: "multiPageComicList",
      load: async (page) => ({
        comics: [
          new Comic({ id: "a-t1-p" + page, title: "Alpha Tab1 P" + page })
        ],
        maxPage: 1
      })
    }
  ]

  category = {
    title: "分类",
    parts: [{
      name: "主题",
      type: "fixed",
      categories: ["全部", "排行榜"],
      itemType: "category",
      categoryParams: ["p-all", "p-rank"]
    }]
  }

  categoryComics = {
    optionList: [
      { label: "地区", options: ["-全部", "jp-日漫", "cn-国漫"], notShowWhen: ["排行榜"] },
      { label: "排序", options: ["-id-最新", "hot-热门"], default: "-id", notShowWhen: ["排行榜"] },
      { label: "榜单周期", options: ["day-日榜", "week-周榜"], default: "day", showWhen: ["排行榜"] }
    ],
    load: async (cat, param, options, page) => ({
      comics: [
        new Comic({
          id: "cat-" + cat + "-" + options.join("_") + "-p" + page,
          title: cat + "|" + param + "|" + options.join(",")
        })
      ],
      maxPage: 1
    })
  }
}
`
	const betaScript = `
class BetaManga extends ComicSource {
  name = "Beta Manga"
  key = "src_beta"
  version = "1.0.0"

  explore = [
    {
      title: "Beta精选",
      type: "multiPageComicList",
      load: async (page) => ({
        comics: [
          new Comic({ id: "b-t0-p" + page, title: "Beta Home P" + page })
        ],
        maxPage: 1
      })
    }
  ]

  category = {
    title: "题材",
    parts: [{
      name: "频道",
      type: "fixed",
      categories: ["科幻", "悬疑"],
      itemType: "category"
    }]
  }

  categoryComics = {
    optionList: [
      { label: "状态", options: ["all-全部", "done-完结"] }
    ],
    load: async (cat, param, options, page) => ({
      comics: [
        new Comic({
          id: "beta-" + cat + "-" + options.join("_"),
          title: "Beta|" + cat + "|" + options.join(",")
        })
      ],
      maxPage: 1
    })
  }
}
`
	if _, err := mgr.InstallSourceScript(alphaScript, "", "", false); err != nil {
		t.Fatalf("InstallSourceScript(alpha): %v", err)
	}
	if _, err := mgr.InstallSourceScript(betaScript, "", "", false); err != nil {
		t.Fatalf("InstallSourceScript(beta): %v", err)
	}

	// Explore: Home renders multi-source & multi-tab filter bar and paginates properly.
	env.a.pluginComicRefreshViews(p)
	env.wait(t, "alpha explore tab 0 page 1 loaded", func() bool {
		return p.homeLoaded && len(p.homeSections) > 0 && len(p.homeSections[0].Cards) == 1 && p.homeSections[0].Cards[0].Title == "Alpha Tab0 P1"
	})
	if !p.homeHasMore {
		t.Fatal("expected p.homeHasMore = true for 2-page explore tab")
	}
	env.tt.Frame()
	homeTexts := strings.Join(env.tt.Texts(), "\n")
	for _, want := range []string{"漫画源", "Alpha Manga", "Beta Manga", "栏目", "热门连载", "新作榜单"} {
		if !strings.Contains(homeTexts, want) {
			t.Fatalf("expected explore filter bar to show %q; texts=%q", want, homeTexts)
		}
	}

	// Load page 2 of Tab 0 -> appends onto existing section instead of dropping!
	env.a.pluginLoadHomeFor(p, true)
	env.wait(t, "alpha explore tab 0 page 2 appended", func() bool {
		return !p.homeLoading && len(p.homeSections) > 0 && len(p.homeSections[0].Cards) == 2
	})
	if p.homeSections[0].Cards[1].Title != "Alpha Tab0 P2" {
		t.Fatalf("page 2 card = %+v, want Alpha Tab0 P2", p.homeSections[0].Cards[1])
	}

	// Switch to Tab 1 ("新作榜单") via UI click.
	if err := env.tt.Click("新作榜单"); err != nil {
		t.Fatalf("click 新作榜单: %v", err)
	}
	env.wait(t, "alpha explore tab 1 loaded", func() bool {
		return p.homeLoaded && len(p.homeSections) > 0 && len(p.homeSections[0].Cards) == 1 && p.homeSections[0].Cards[0].Title == "Alpha Tab1 P1"
	})

	// Switch Explore source to Beta Manga via UI click -> tab resets to 0.
	if err := env.tt.Click("Beta Manga"); err != nil {
		t.Fatalf("click Beta Manga: %v", err)
	}
	env.wait(t, "beta explore loaded", func() bool {
		return p.homeLoaded && p.comic.explore.sourceKey == "src_beta" && p.comic.explore.tabIdx == 0 &&
			len(p.homeSections) > 0 && p.homeSections[0].Cards[0].Title == "Beta Home P1"
	})

	// Category: switch to Catalog root and verify linked dynamic filters.
	env.a.pluginSelectRootFor(p, pluginRootCatalog)
	env.wait(t, "alpha initial category comics loaded", func() bool {
		return p.catalog.loaded && len(p.catalog.items) == 1 && p.catalog.items[0].Title == "全部|p-all|,-id"
	})
	env.tt.Frame()
	catTexts := strings.Join(env.tt.Texts(), "\n")
	for _, want := range []string{"漫画源", "Alpha Manga", "Beta Manga", "全部", "排行榜", "地区", "日漫", "排序", "最新"} {
		if !strings.Contains(catTexts, want) {
			t.Fatalf("expected category filter bar to show %q; texts=%q", want, catTexts)
		}
	}
	if strings.Contains(catTexts, "榜单周期") {
		t.Fatalf("expected 榜单周期 hidden for category 全部; texts=%q", catTexts)
	}

	// Pick option 0 ("日漫") -> CategoryComics receives ["jp", "-id"].
	if err := env.tt.Click("日漫"); err != nil {
		t.Fatalf("click 日漫: %v", err)
	}
	env.wait(t, "alpha category opt0=jp loaded", func() bool {
		return p.catalog.loaded && len(p.catalog.items) == 1 && p.catalog.items[0].Title == "全部|p-all|jp,-id"
	})

	// Switch category to "排行榜" -> resets opt*, hides 地区/排序, shows 榜单周期 (default day)!
	if err := env.tt.Click("排行榜"); err != nil {
		t.Fatalf("click 排行榜: %v", err)
	}
	env.wait(t, "alpha ranking category loaded with reset opts", func() bool {
		return p.catalog.loaded && len(p.catalog.items) == 1 && p.catalog.items[0].Title == "排行榜|p-rank|day"
	})
	env.tt.Frame()
	rankTexts := strings.Join(env.tt.Texts(), "\n")
	if !strings.Contains(rankTexts, "榜单周期") || !strings.Contains(rankTexts, "周榜") {
		t.Fatalf("expected 榜单周期 visible for 排行榜; texts=%q", rankTexts)
	}
	if strings.Contains(rankTexts, "地区") || strings.Contains(rankTexts, "排序") {
		t.Fatalf("expected 地区/排序 hidden for 排行榜; texts=%q", rankTexts)
	}

	// Pick "周榜" -> CategoryComics receives ["week"].
	if err := env.tt.Click("周榜"); err != nil {
		t.Fatalf("click 周榜: %v", err)
	}
	env.wait(t, "alpha ranking week loaded", func() bool {
		return p.catalog.loaded && len(p.catalog.items) == 1 && p.catalog.items[0].Title == "排行榜|p-rank|week"
	})

	// Switch Category source to Beta Manga -> resets category & opt*, loads Beta categories + comics.
	if err := env.tt.Click("Beta Manga"); err != nil {
		t.Fatalf("click Beta Manga in category: %v", err)
	}
	env.wait(t, "beta category comics loaded", func() bool {
		return p.catalog.loaded && p.comic.cat.sourceKey == "src_beta" && p.comic.cat.category == "科幻" &&
			len(p.catalog.items) == 1 && p.catalog.items[0].Title == "Beta|科幻|all"
	})
	if len(p.comic.cat.optValues) != 0 {
		t.Fatalf("expected optValues reset after source switch, got %+v", p.comic.cat.optValues)
	}

	// pluginComicRefreshViews clears category cache and reloads active catalog view.
	env.a.pluginComicRefreshViews(p)
	if len(p.comic.cat.cache) != 0 {
		t.Fatalf("expected category cache cleared by pluginComicRefreshViews, got len=%d", len(p.comic.cat.cache))
	}
	env.wait(t, "beta category reloaded after refresh views", func() bool {
		return p.catalog.loaded && len(p.catalog.items) == 1 && p.catalog.items[0].Title == "Beta|科幻|all"
	})
}

func TestPluginComicDetailRecommendCoverCards(t *testing.T) {
	t.Parallel()
	coverPNG := makeTestHalfColorPNG(t, 48, 68, color.RGBA{R: 40, G: 140, B: 220, A: 255}, color.RGBA{R: 220, G: 120, B: 40, A: 255})
	var recCoverHits int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rec1.png" || r.URL.Path == "/rec2.png" {
			mu.Lock()
			recCoverHits++
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(coverPNG)
	}))
	defer srv.Close()

	env, p, mgr := installTestComicPlugin(t)
	script := fmt.Sprintf(`
class RecCardsSource extends ComicSource {
  name = "Rec Cards"
  key = "rec_cards"

  comic = {
    loadInfo: async (id) => ({
      title: id === "r1" ? "推荐漫画一" : "主漫画",
      cover: %q + "/main.png",
      chapters: { ep1: "第1话" },
      recommend: id === "r1" ? [] : [
        { id: "c1", title: "主漫画", cover: %q + "/main.png" },
        { id: "r1", title: "推荐漫画一", subTitle: "作者甲", cover: %q + "/rec1.png" },
        { id: "r2", title: "推荐漫画二", subTitle: "作者乙", cover: %q + "/rec2.png" }
      ]
    })
  }
}
`, srv.URL, srv.URL, srv.URL, srv.URL)
	if _, err := mgr.InstallSourceScript(script, srv.URL, "", true); err != nil {
		t.Fatalf("InstallSourceScript: %v", err)
	}

	env.a.pluginOpenComicDetail(p, plugin.CatalogCard{
		ID:          comic.EncodeComicID("rec_cards", "c1"),
		Title:       "主漫画",
		ContentKind: "comic",
	})
	env.wait(t, "detail loaded with recommendations", func() bool {
		pg := p.top()
		return pg != nil && pg.comicDetail != nil && pg.comicDetail.loaded
	})

	// Wait for recommendation cover images to be requested via poster cards.
	env.wait(t, "recommendation covers fetched", func() bool {
		env.tt.Frame()
		mu.Lock()
		n := recCoverHits
		mu.Unlock()
		return n >= 2
	})

	texts := strings.Join(env.tt.Texts(), "\n")
	for _, want := range []string{"相关推荐", "共 2 部", "推荐漫画一", "推荐漫画二", "作者甲", "作者乙"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("expected detail view to render %q; texts=%q", want, texts)
		}
	}

	// Clicking a recommended cover card opens its detail page with its cover prefilled.
	if err := env.tt.Click("推荐漫画一"); err != nil {
		t.Fatalf("click 推荐漫画一: %v", err)
	}
	env.wait(t, "recommended comic detail loaded", func() bool {
		pg := p.top()
		return pg != nil && pg.comicDetail != nil && pg.comicDetail.comicID == "r1" && pg.comicDetail.loaded
	})
	if got := p.top().comicDetail.card.PosterURL; got == "" {
		t.Fatal("expected clicked recommendation card to carry PosterURL")
	}
}
