package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

type fakeRedditPlugin struct {
	emptyPluginInstance
	mu             sync.Mutex
	signedIn       bool
	nickname       string
	userID         string
	avatar         string
	queries        []plugin.BrowseQuery
	commentQueries []string
	cardsByKey     map[string][]plugin.CatalogCard
	details        map[string]plugin.WorkDetail
	commentsByKey  map[string]plugin.CommentsPage
	replyPages     map[string]plugin.CommentsPage
	profiles       map[string]plugin.UserProfile
	interacts      []string
	posted         []plugin.CommentPostInput
	settingsSchema plugin.SettingsSchema
}

func testGradientPNG(t *testing.T, w, h int, c1, c2 color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		ty := float64(y) / float64(max(1, h-1))
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(max(1, w-1))
			f := (tx*0.6 + ty*0.4)
			r := uint8(float64(c1.R)*(1-f) + float64(c2.R)*f)
			g := uint8(float64(c1.G)*(1-f) + float64(c2.G)*f)
			b := uint8(float64(c1.B)*(1-f) + float64(c2.B)*f)
			// Subtle diagonal stripe highlight so cards read as rich imagery.
			if ((x+y)/24)%2 == 0 {
				r = uint8(min(255, int(r)+10))
				g = uint8(min(255, int(g)+10))
				b = uint8(min(255, int(b)+10))
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newFakeRedditManifest(t *testing.T) plugin.Manifest {
	t.Helper()
	return plugin.Manifest{
		ID:          "reddit",
		Name:        "MyReddit",
		Label:       "Reddit",
		Version:     "0.1.0",
		Group:       plugin.GroupVideoCommunity,
		AccentColor: "#FF4500",
		Layout:      plugin.LayoutTimeline,
		HomePreload: true,
		SearchHint:  "搜索帖子、r/社区、u/用户 或粘贴 reddit.com 链接直开…",
		PNGBytes:    testGradientPNG(t, 64, 64, color.RGBA{255, 69, 0, 255}, color.RGBA{255, 112, 52, 255}),
		Capabilities: []string{
			plugin.CapHome,
			plugin.CapCatalog,
			plugin.CapDetail,
			plugin.CapSearch,
			plugin.CapSuggest,
			plugin.CapCookieAuth,
			plugin.CapComments,
			plugin.CapCommentPost,
			plugin.CapInteract,
			plugin.CapSettings,
		},
		Channels: []plugin.ChannelSpec{
			{
				ID: "home", Title: "首页", Kind: "grid",
				Filters: []plugin.FilterGroup{{
					Key: "category", Label: "排序",
					Options: []plugin.FilterOption{
						{Value: "best", Label: "推荐"},
						{Value: "hot", Label: "热门"},
						{Value: "new", Label: "最新"},
						{Value: "rising", Label: "上升"},
					},
				}},
			},
			{
				ID: "popular", Title: "热门", Kind: "grid",
				Filters: []plugin.FilterGroup{{
					Key: "category", Label: "排序",
					Options: []plugin.FilterOption{
						{Value: "hot", Label: "热门"},
						{Value: "top", Label: "精华"},
						{Value: "new", Label: "最新"},
						{Value: "rising", Label: "上升"},
					},
				}},
			},
			{
				ID: "explore", Title: "社区", Kind: "grid",
				Filters: []plugin.FilterGroup{{
					Key: "category", Label: "社区",
					Options: []plugin.FilterOption{
						{Value: "all", Label: "全站"},
						{Value: "technology", Label: "科技"},
						{Value: "programming", Label: "编程"},
						{Value: "LocalLLaMA", Label: "AI"},
						{Value: "worldnews", Label: "资讯"},
						{Value: "gaming", Label: "游戏"},
						{Value: "movies", Label: "影视"},
						{Value: "AskReddit", Label: "问答"},
					},
				}},
			},
			{ID: "video", Title: "视频", Kind: "short_feed"},
		},
		CatalogFilters: []plugin.FilterGroup{
			{
				Key: "sort", Label: "排序",
				Options: []plugin.FilterOption{
					{Value: "relevance", Label: "相关性"},
					{Value: "hot", Label: "热门"},
					{Value: "top", Label: "高赞"},
					{Value: "new", Label: "最新"},
				},
			},
			{
				Key: "t", Label: "时间",
				Options: []plugin.FilterOption{
					{Value: "all", Label: "全部"},
					{Value: "day", Label: "今天"},
					{Value: "week", Label: "本周"},
				},
			},
		},
		Open: plugin.OpenMatcher{
			URLHosts:          []string{"reddit.com", "www.reddit.com", "old.reddit.com", "redd.it"},
			IDPattern:         `(?:/comments/|^/)([a-z0-9]{5,10})(?:/|$)`,
			IDQueryParams:     []string{"id"},
			SearchQueryParams: []string{"q", "query"},
		},
	}
}

func (f *fakeRedditPlugin) AuthStatus(context.Context) (plugin.AuthInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.signedIn {
		return plugin.AuthInfo{
			SignedIn: true,
			Nickname: pluginFirstNonEmpty(f.nickname, "u/gopher_dev"),
			UserID:   pluginFirstNonEmpty(f.userID, "gopher_dev"),
			Avatar:   f.avatar,
		}, nil
	}
	return plugin.AuthInfo{IsGuest: true}, nil
}

func (f *fakeRedditPlugin) Channels(context.Context) ([]plugin.ChannelSpec, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	specs := slicesClone(f.M.Channels)
	if f.signedIn {
		specs = append(specs,
			plugin.ChannelSpec{ID: "saved", Title: "收藏", Kind: "grid"},
			plugin.ChannelSpec{
				ID: "me", Title: "我的", Kind: "grid",
				Filters: []plugin.FilterGroup{{
					Key: "category", Label: "栏目",
					Options: []plugin.FilterOption{
						{Value: "posts", Label: "帖子"},
						{Value: "replies", Label: "评论"},
						{Value: "media", Label: "媒体"},
						{Value: "likes", Label: "已赞"},
					},
				}},
			},
		)
	}
	return specs, nil
}

func (f *fakeRedditPlugin) BrowseCatalog(_ context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, q)
	var keys []string
	if list := q.Filters["list"]; list != "" {
		if q.Sort != "" {
			keys = append(keys, "list:"+list+":"+q.Sort)
		}
		keys = append(keys, "list:"+list)
	}
	if q.Query != "" {
		keys = append(keys, "search:"+q.Query+":"+q.Sort, "search:"+q.Query)
	}
	if cat := q.Filters["category"]; cat != "" {
		keys = append(keys, q.Kind+":"+cat)
	}
	keys = append(keys, q.Kind, "default")
	for _, k := range keys {
		if cards, ok := f.cardsByKey[k]; ok {
			return plugin.BrowsePage{Cards: append([]plugin.CatalogCard(nil), cards...), Page: q.Page}, nil
		}
	}
	return plugin.BrowsePage{Page: q.Page}, nil
}

func (f *fakeRedditPlugin) Detail(_ context.Context, id string) (plugin.WorkDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d, ok := f.details[id]; ok {
		return d, nil
	}
	return plugin.WorkDetail{}, nil
}

func (f *fakeRedditPlugin) Comments(_ context.Context, workID, cursor, rootCommentID, _ string) (plugin.CommentsPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commentQueries = append(f.commentQueries, workID+"|"+cursor+"|"+rootCommentID)
	if rootCommentID != "" {
		if pg, ok := f.replyPages[rootCommentID]; ok {
			return pg, nil
		}
		return plugin.CommentsPage{RootID: rootCommentID}, nil
	}
	if cursor != "" {
		if pg, ok := f.commentsByKey[workID+"|"+cursor]; ok {
			return pg, nil
		}
	}
	if pg, ok := f.commentsByKey[workID]; ok {
		return pg, nil
	}
	return plugin.CommentsPage{}, nil
}

func (f *fakeRedditPlugin) PostComment(_ context.Context, in plugin.CommentPostInput) (plugin.CommentItem, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posted = append(f.posted, in)
	return plugin.CommentItem{
		ID:           fmt.Sprintf("t1_new%d", len(f.posted)),
		Author:       "gopher_dev",
		AuthorID:     "gopher_dev",
		AuthorHandle: "u/gopher_dev",
		Text:         in.Text,
		TimeText:     "刚刚",
		LikeCount:    1,
		Liked:        true,
	}, nil
}

func (f *fakeRedditPlugin) Interact(_ context.Context, workID, action string, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interacts = append(f.interacts, fmt.Sprintf("%s/%s/%v", workID, action, on))
	return nil
}

func (f *fakeRedditPlugin) UserProfile(_ context.Context, id string) (plugin.UserProfile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if prof, ok := f.profiles[id]; ok {
		return prof, nil
	}
	return plugin.UserProfile{ID: id, Name: id, RedID: "u/" + id}, nil
}

func (f *fakeRedditPlugin) SettingsSchema(context.Context) (plugin.SettingsSchema, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.settingsSchema.Title != "" {
		return f.settingsSchema, nil
	}
	return plugin.SettingsSchema{
		Title: "Reddit 偏好设置",
		Sections: []plugin.SettingsSection{
			{
				ID:    "prefs",
				Title: "内容与社区",
				Fields: []plugin.SettingField{
					{Key: "show_nsfw", Kind: plugin.SettingKindToggle, Label: "显示 NSFW (18+) 内容", BoolValue: false},
					{
						Key:   "favorite_subs",
						Kind:  plugin.SettingKindList,
						Label: "收藏社区 (Subreddits)",
						Items: []plugin.SettingListItem{
							{ID: "programming", Title: "r/programming", Subtitle: "编程与软件工程", Removable: true},
							{ID: "LocalLLaMA", Title: "r/LocalLLaMA", Subtitle: "开源大模型社区", Removable: true},
						},
					},
					{Key: "oauth_token", Kind: plugin.SettingKindPassword, Label: "可选 OAuth Bearer Token", Placeholder: "输入 OAuth Token"},
				},
			},
		},
	}, nil
}

func (f *fakeRedditPlugin) CallAction(context.Context, string, map[string]string) (plugin.ActionResult, error) {
	sc, _ := f.SettingsSchema(context.Background())
	return plugin.ActionResult{Message: "已保存", Schema: &sc}, nil
}

// fakeRedditScriptLikePlugin also implements plugin.Translator (just like real
// moejs *scriptInstance does unconditionally), verifying supportsTranslate()
// stays false for Reddit in production.
type fakeRedditScriptLikePlugin struct {
	*fakeRedditPlugin
}

func (f *fakeRedditScriptLikePlugin) Translate(context.Context, string, string) (plugin.PostTranslation, error) {
	return plugin.PostTranslation{}, plugin.ErrUnsupported
}

func registerFakeReddit(t *testing.T, a *app, inst plugin.Instance) {
	t.Helper()
	m := newFakeRedditManifest(t)
	reg := a.ensurePluginRegistry()
	reg.RegisterCustom(m, func(man plugin.Manifest, _ plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
		switch x := inst.(type) {
		case *fakeRedditPlugin:
			x.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		case *fakeRedditScriptLikePlugin:
			x.BaseInstance = plugin.BaseInstance{M: man, Hist: hist}
		}
		return inst, nil
	})
	internPluginManifest(m)
}

func saveOptionalRedditShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("REDDIT_UI_SHOTS_DIR"))
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Advance(600 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	img := tt.Image()
	if img == nil {
		t.Fatalf("tt.Image() returned nil for %s", name)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, name)
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func installRedditTestImages(t *testing.T, p *pluginApp) {
	t.Helper()
	assets := map[string][]byte{
		"https://img.test/av-prog.png":  testGradientPNG(t, 96, 96, color.RGBA{255, 69, 0, 255}, color.RGBA{249, 115, 22, 255}),
		"https://img.test/av-desk.png":  testGradientPNG(t, 96, 96, color.RGBA{99, 102, 241, 255}, color.RGBA{139, 92, 246, 255}),
		"https://img.test/av-tech.png":  testGradientPNG(t, 96, 96, color.RGBA{14, 165, 233, 255}, color.RGBA{2, 132, 199, 255}),
		"https://img.test/av-ai.png":    testGradientPNG(t, 96, 96, color.RGBA{16, 185, 129, 255}, color.RGBA{5, 150, 105, 255}),
		"https://img.test/av-vid.png":   testGradientPNG(t, 96, 96, color.RGBA{239, 68, 68, 255}, color.RGBA{220, 38, 38, 255}),
		"https://img.test/gal-1.png":    testGradientPNG(t, 640, 480, color.RGBA{30, 58, 138, 255}, color.RGBA{56, 189, 248, 255}),
		"https://img.test/gal-2.png":    testGradientPNG(t, 640, 480, color.RGBA{124, 45, 18, 255}, color.RGBA{251, 146, 60, 255}),
		"https://img.test/gal-3.png":    testGradientPNG(t, 640, 480, color.RGBA{6, 78, 59, 255}, color.RGBA{52, 211, 153, 255}),
		"https://img.test/gal-4.png":    testGradientPNG(t, 640, 480, color.RGBA{88, 28, 135, 255}, color.RGBA{192, 132, 252, 255}),
		"https://img.test/gal-5.png":    testGradientPNG(t, 640, 480, color.RGBA{153, 27, 27, 255}, color.RGBA{248, 113, 113, 255}),
		"https://img.test/gal-6.png":    testGradientPNG(t, 640, 480, color.RGBA{17, 24, 39, 255}, color.RGBA{75, 85, 99, 255}),
		"https://img.test/link-cov.png": testGradientPNG(t, 640, 360, color.RGBA{15, 23, 42, 255}, color.RGBA{59, 130, 246, 255}),
		"https://img.test/vid-cov.png":  testGradientPNG(t, 640, 360, color.RGBA{24, 24, 27, 255}, color.RGBA{234, 88, 12, 255}),
		"https://img.test/xp-cov.png":   testGradientPNG(t, 640, 360, color.RGBA{49, 46, 129, 255}, color.RGBA{129, 140, 248, 255}),
	}
	fallback := assets["https://img.test/gal-1.png"]
	p.img.fetch = func(u string) ([]byte, error) {
		if raw, ok := assets[u]; ok {
			return raw, nil
		}
		return fallback, nil
	}
}

func makeRichRedditFixture() *fakeRedditPlugin {
	progCard := plugin.CatalogCard{
		ID:           "t3_prog01",
		WorkID:       "t3_prog01",
		Area:         "r/programming",
		Title:        "Go 1.26 Green Tea GC slashes tail latency by 40% in production services",
		Description:  "We rolled out the new allocator across 300+ microservices last week. Shoutout to r/golang and u/robpike for the design notes.\n\nMemory overhead dropped 18% with zero code changes.",
		ContentKind:  plugin.ContentKindGallery,
		Actors:       []string{"torvalds"},
		AuthorID:     "torvalds",
		AuthorHandle: "u/torvalds",
		AvatarURL:    "https://img.test/av-prog.png",
		TimeText:     "2小时前",
		Pinned:       true,
		Badges: []plugin.CardBadge{
			{Text: "Discussion"},
			{Text: "OC", Color: "#10B981"},
		},
		Social: &plugin.NoteSocial{
			AuthorID:     "torvalds",
			AuthorName:   "torvalds",
			AuthorHandle: "u/torvalds",
			AuthorAvatar: "https://img.test/av-prog.png",
			TimeText:     "2小时前",
			Likes:        1420,
			Comments:     84,
		},
	}

	galleryCard := plugin.CatalogCard{
		ID:           "t3_gal02",
		WorkID:       "t3_gal02",
		Area:         "r/battlestations",
		Title:        "Minimal walnut & aluminum desktop studio built for Go + Metal development",
		Description:  "Swipe through all 6 angles including cable management and evening ambient lighting.",
		ContentKind:  plugin.ContentKindGallery,
		Actors:       []string{"deskcraft"},
		AuthorID:     "deskcraft",
		AuthorHandle: "u/deskcraft",
		AvatarURL:    "https://img.test/av-desk.png",
		TimeText:     "4小时前",
		Badges: []plugin.CardBadge{
			{Text: "Showcase", Color: "#6366F1"},
		},
		Media: []plugin.GalleryImage{
			{URL: "https://img.test/gal-1.png", Width: 640, Height: 480},
			{URL: "https://img.test/gal-2.png", Width: 640, Height: 480},
			{URL: "https://img.test/gal-3.png", Width: 640, Height: 480},
			{URL: "https://img.test/gal-4.png", Width: 640, Height: 480},
			{URL: "https://img.test/gal-5.png", Width: 640, Height: 480},
			{URL: "https://img.test/gal-6.png", Width: 640, Height: 480},
		},
		Social: &plugin.NoteSocial{
			AuthorID:     "deskcraft",
			AuthorName:   "deskcraft",
			AuthorHandle: "u/deskcraft",
			AuthorAvatar: "https://img.test/av-desk.png",
			TimeText:     "4小时前",
			Likes:        3850,
			Comments:     216,
		},
	}

	linkCardPost := plugin.CatalogCard{
		ID:           "t3_lnk03",
		WorkID:       "t3_lnk03",
		Area:         "r/technology",
		Title:        "Open-source desktop GPU compositor hits 120fps Liquid Glass rendering under 2% CPU",
		Description:  "",
		ContentKind:  plugin.ContentKindGallery,
		Actors:       []string{"sysarch"},
		AuthorID:     "sysarch",
		AuthorHandle: "u/sysarch",
		AvatarURL:    "https://img.test/av-tech.png",
		TimeText:     "6小时前",
		LinkCard: &plugin.LinkCard{
			Kind:        "link",
			URL:         "https://arstechnica.com/gadgets/2026/12/liquid-glass-compositor/",
			Domain:      "arstechnica.com",
			Title:       "Inside the new zero-copy Metal compositor architecture",
			Description: "Benchmarks across M4 Pro and discrete GPUs.",
			ImageURL:    "https://img.test/link-cov.png",
			ImageAspect: 16.0 / 9.0,
		},
		Social: &plugin.NoteSocial{
			AuthorID:     "sysarch",
			AuthorName:   "sysarch",
			AuthorHandle: "u/sysarch",
			AuthorAvatar: "https://img.test/av-tech.png",
			TimeText:     "6小时前",
			Likes:        912,
			Comments:     63,
		},
	}

	crosspostCard := plugin.CatalogCard{
		ID:           "t3_xpost04",
		WorkID:       "t3_xpost04",
		Area:         "r/LocalLLaMA",
		Title:        "4-bit quantized 32B coding model running at 68 tok/s locally",
		Description:  "",
		ContentKind:  plugin.ContentKindGallery,
		Actors:       []string{"llamafan"},
		AuthorID:     "llamafan",
		AuthorHandle: "u/llamafan",
		AvatarURL:    "https://img.test/av-ai.png",
		TimeText:     "8小时前",
		Badges: []plugin.CardBadge{
			{Text: "Spoiler", Color: "#F59E0B"},
		},
		Quoted: &plugin.QuotedPost{
			ID:           "t3_ml99",
			AuthorID:     "researcher",
			AuthorName:   "r/MachineLearning",
			AuthorHandle: "u/researcher",
			TimeText:     "10小时前",
			Text:         "[R] Sub-4-bit KV cache compression with lossless long-context recall",
			PosterURL:    "https://img.test/xp-cov.png",
			PosterAspect: 16.0 / 9.0,
		},
		Social: &plugin.NoteSocial{
			AuthorID:     "llamafan",
			AuthorName:   "llamafan",
			AuthorHandle: "u/llamafan",
			AuthorAvatar: "https://img.test/av-ai.png",
			TimeText:     "8小时前",
			Likes:        2240,
			Comments:     195,
		},
	}

	videoCard := plugin.CatalogCard{
		ID:           "t3_vid05",
		WorkID:       "t3_vid05",
		Area:         "r/videos",
		Title:        "Time-lapse of Tokyo rain turning into sunrise over Shibuya crossing",
		Description:  "",
		Playable:     true,
		PosterURL:    "https://img.test/vid-cov.png",
		PosterAspect: 16.0 / 9.0,
		Remarks:      "01:48",
		Actors:       []string{"cinematog"},
		AuthorID:     "cinematog",
		AuthorHandle: "u/cinematog",
		AvatarURL:    "https://img.test/av-vid.png",
		TimeText:     "12小时前",
		Badges: []plugin.CardBadge{
			{Text: "NSFW", Color: "#EF4444"},
		},
		Social: &plugin.NoteSocial{
			AuthorID:     "cinematog",
			AuthorName:   "cinematog",
			AuthorHandle: "u/cinematog",
			AuthorAvatar: "https://img.test/av-vid.png",
			TimeText:     "12小时前",
			Likes:        5120,
			Comments:     341,
		},
	}

	subHotCard := plugin.CatalogCard{
		ID:           "t3_subhot1",
		WorkID:       "t3_subhot1",
		Area:         "r/programming",
		Title:        "Why lock-free ring buffers shine for real-time UI event loops",
		Description:  "Deep dive into cache line padding and memory ordering.",
		ContentKind:  plugin.ContentKindGallery,
		Actors:       []string{"kerneldev"},
		AuthorID:     "kerneldev",
		AuthorHandle: "u/kerneldev",
		AvatarURL:    "https://img.test/av-prog.png",
		TimeText:     "1小时前",
		Badges:       []plugin.CardBadge{{Text: "Architecture"}},
		Social:       &plugin.NoteSocial{Likes: 890, Comments: 72},
	}
	subTopCard := plugin.CatalogCard{
		ID:           "t3_subtop1",
		WorkID:       "t3_subtop1",
		Area:         "r/programming",
		Title:        "Top all-time post in r/programming: Writing a compiler in a weekend",
		Description:  "Complete annotated walkthrough from lexer to x86_64 codegen.",
		ContentKind:  plugin.ContentKindGallery,
		Actors:       []string{"compilers"},
		AuthorID:     "compilers",
		AuthorHandle: "u/compilers",
		AvatarURL:    "https://img.test/av-prog.png",
		TimeText:     "3天前",
		Social:       &plugin.NoteSocial{Likes: 12400, Comments: 640},
	}

	return &fakeRedditPlugin{
		cardsByKey: map[string][]plugin.CatalogCard{
			"home:best":                {progCard, galleryCard, linkCardPost, crosspostCard, videoCard},
			"explore:LocalLLaMA":       {crosspostCard},
			"explore:programming":      {subHotCard, progCard},
			"list:sub:programming:hot": {subHotCard, progCard},
			"list:sub:programming:top": {subTopCard},
			"list:sub:programming:new": {progCard},
			"list:sub:golang:hot":      {progCard},
			"list:user:robpike:":       {progCard},
			"search:metal:relevance":   {linkCardPost},
			"search:metal:top":         {galleryCard},
			"search:metal:new":         {crosspostCard},
		},
		details: map[string]plugin.WorkDetail{
			"t3_prog01": {
				Card:        progCard,
				Description: progCard.Description,
				Social:      progCard.Social,
			},
			"t3_gal02": {
				Card:        galleryCard,
				Images:      galleryCard.Media,
				Description: galleryCard.Description,
				Social:      galleryCard.Social,
			},
		},
		commentsByKey: map[string]plugin.CommentsPage{
			"t3_prog01": {
				Comments: []plugin.CommentItem{
					{
						ID:           "t1_c1",
						Author:       "torvalds",
						AuthorID:     "torvalds",
						AuthorHandle: "u/torvalds",
						Avatar:       "https://img.test/av-prog.png",
						IsAuthor:     true,
						Pinned:       true,
						Text:         "Happy to answer benchmark questions — check r/golang for the profiling traces too.",
						TimeText:     "2小时前",
						LikeCount:    128,
						ReplyCount:   2,
						Replies: []plugin.CommentReplyItem{
							{
								CommentItem: plugin.CommentItem{
									ID:           "t1_c1_r1",
									Author:       "gopher_alice",
									AuthorID:     "gopher_alice",
									AuthorHandle: "u/gopher_alice",
									Text:         "Did you enable GOGC tuning or keep default settings?",
									TimeText:     "1小时前",
									LikeCount:    42,
								},
								ReplyTo: "u/torvalds",
							},
							{
								CommentItem: plugin.CommentItem{
									ID:           "t1_c1_r2",
									Author:       "torvalds",
									AuthorID:     "torvalds",
									AuthorHandle: "u/torvalds",
									IsAuthor:     true,
									Text:         "100% default GOGC=100, only GOMEMLIMIT set to 85% of container RAM.",
									TimeText:     "45分钟前",
									LikeCount:    67,
								},
								ReplyTo: "u/gopher_alice",
							},
						},
					},
					{
						ID:           "t1_c2",
						Author:       "rustacean",
						AuthorID:     "rustacean",
						AuthorHandle: "u/rustacean",
						Text:         "Impressive p99 win! Small object locality matters way more than people think.",
						TimeText:     "1小时前",
						LikeCount:    89,
					},
				},
			},
			"t3_prog01|sort:top": {
				Comments: []plugin.CommentItem{
					{
						ID:           "t1_top1",
						Author:       "perf_eng",
						AuthorID:     "perf_eng",
						AuthorHandle: "u/perf_eng",
						Text:         "Top-voted comment: p99 dropped from 19ms to 11ms on our API gateway.",
						TimeText:     "2小时前",
						LikeCount:    512,
					},
				},
			},
			"t3_prog01|sort:new": {
				Comments: []plugin.CommentItem{
					{
						ID:           "t1_new_c",
						Author:       "fresh_reader",
						AuthorID:     "fresh_reader",
						AuthorHandle: "u/fresh_reader",
						Text:         "Newest comment: just upgraded our staging cluster to test this!",
						TimeText:     "1分钟前",
						LikeCount:    3,
					},
				},
			},
			"t3_gal02": {
				Comments: []plugin.CommentItem{
					{
						ID:           "t1_g1",
						Author:       "woodworker",
						AuthorID:     "woodworker",
						AuthorHandle: "u/woodworker",
						Text:         "That walnut desk finish looks clean. What monitor arm is that?",
						TimeText:     "3小时前",
						LikeCount:    94,
					},
				},
			},
		},
		profiles: map[string]plugin.UserProfile{
			"robpike": {
				ID:    "robpike",
				Name:  "robpike",
				RedID: "u/robpike",
				Desc:  "Co-creator of Go and Plan 9.",
				Fans:  98400,
				Posts: 31200,
				Liked: 67200,
			},
		},
	}
}

func TestPluginRedditSplitPaneFeedDetailSubredditAndResponsive(t *testing.T) {
	origCopy := copyText
	var copied []string
	copyText = func(s string) error {
		copied = append(copied, s)
		return nil
	}
	t.Cleanup(func() { copyText = origCopy })

	env := newPluginTestEnv(t)
	fake := makeRichRedditFixture()
	registerFakeReddit(t, env.a, fake)

	// 1. Wide 1440x900 Light Theme: Liquid Glass split-pane with feed cards + right Sign-In/Communities.
	env.tt.SetSize(1440, 900)
	env.a.switchMode(pluginMode("reddit"))
	p := env.a.activePlugin()
	installRedditTestImages(t, p)

	env.wait(t, "reddit home feed rendered", func() bool {
		return env.tt.HasText("Go 1.26 Green Tea GC slashes tail latency by 40% in production services") &&
			env.tt.HasText("Minimal walnut & aluminum desktop studio built for Go + Metal development")
	})

	// Wait for procedural test images to decode so screenshots have full color artwork.
	env.wait(t, "reddit feed images decoded", func() bool {
		for _, k := range []string{
			"@tlgrid:https://img.test/gal-1.png",
			"@tlgrid:https://img.test/gal-2.png",
			"@tlgrid:https://img.test/gal-3.png",
			"@tlgrid:https://img.test/gal-4.png",
			"@tlgrid:https://img.test/link-cov.png",
		} {
			if p.img.m[k] == nil || p.img.m[k].bmp == nil {
				return false
			}
		}
		return true
	})

	// Assert Reddit-native UI elements and absence of Twitter-only elements.
	for _, want := range []string{
		"首页", "热门", "社区", "视频",
		"登录 Reddit", "热门社区", "r/programming", "r/LocalLLaMA",
		"Discussion", "OC", "+2", "插件设置", "120%",
	} {
		if !env.tt.HasText(want) {
			t.Fatalf("reddit wide light shell missing %q: %q", want, env.tt.Texts())
		}
	}
	texts := env.tt.Texts()
	for _, forbidden := range []string{"登录 X", "有什么新鲜事", "译", "自动翻译", "转发", "查看"} {
		if slices.Contains(texts, forbidden) {
			t.Fatalf("reddit wide shell should NOT render X-only %q: %q", forbidden, texts)
		}
	}

	saveOptionalRedditShot(t, env.tt, "reddit_light_feed.png")

	// 2. Multi-image gallery (>4): clicking a gallery photo passes ALL 6 images to picViewer!
	if err := env.tt.Click("查看图片"); err != nil {
		t.Fatalf("click gallery photo: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 6 {
		t.Fatalf("picViewer open=%v len=%d, want open=true len=6", env.a.picViewer.open, len(env.a.picViewer.pics))
	}
	env.a.picViewer.open = false
	env.tt.Frame()

	// 3. Clicking a post opens it beside the list on the right Liquid Glass sheet!
	if err := env.tt.Click("Go 1.26 Green Tea GC slashes tail latency by 40% in production services"); err != nil {
		t.Fatalf("click post title: %v", err)
	}
	env.wait(t, "post detail and comments opened beside list", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageGallery &&
			top.gallery != nil && top.gallery.card.ID == "t3_prog01" &&
			env.tt.HasText("最佳") && env.tt.HasText("高赞") && env.tt.HasText("最新") &&
			env.tt.HasText("Happy to answer benchmark questions") &&
			env.tt.HasText("Did you enable GOGC tuning or keep default settings?")
	})
	for _, want := range []string{"复制链接", "作者", "置顶", "128", "收起回复 ∧", "84 条评论"} {
		if !env.tt.HasText(want) {
			t.Fatalf("reddit detail missing %q: %q", want, env.tt.Texts())
		}
	}

	saveOptionalRedditShot(t, env.tt, "reddit_light_detail.png")

	// 4. Copy link produces canonical Reddit URL (stripping t3_ prefix).
	if err := env.tt.Click("复制链接"); err != nil {
		t.Fatalf("click 复制链接: %v", err)
	}
	env.tt.Frame()
	if len(copied) == 0 || copied[len(copied)-1] != "https://www.reddit.com/r/programming/comments/prog01/" {
		t.Fatalf("copied = %v, want reddit canonical URL", copied)
	}
	// Let the copy toast dismiss cleanly before subsequent visual snapshots.
	env.tt.Advance(5 * time.Second)
	env.tt.Frame()

	// 5. Clicking a Reddit comment body MUST NOT push a new post detail page!
	p.tl.detailScroll.Y = 300
	env.tt.Frame()
	stackBefore := len(p.stack)
	cmRect, ok := env.tt.Find("Impressive p99 win! Small object locality matters way more than people think.")
	if !ok {
		t.Fatalf("could not find second comment body")
	}
	env.tt.ClickAt(cmRect.X+12, cmRect.Y+6)
	env.tt.Frame()
	if len(p.stack) != stackBefore || p.top().gallery.card.ID != "t3_prog01" {
		t.Fatalf("clicking Reddit comment should not drill into new page, stack=%d id=%q", len(p.stack), p.top().gallery.card.ID)
	}

	// 6. Collapsing and expanding a comment's sub-replies works in place.
	if err := env.tt.Click("收起回复 ∧"); err != nil {
		t.Fatalf("click 收起回复 ∧: %v", err)
	}
	env.tt.Frame()
	if env.tt.HasText("Did you enable GOGC tuning or keep default settings?") {
		t.Fatalf("sub-replies should be collapsed")
	}
	if !env.tt.HasText("展开 2 条回复 ∨") {
		t.Fatalf("missing unfold toggle 展开 2 条回复 ∨: %q", env.tt.Texts())
	}
	if err := env.tt.Click("展开 2 条回复 ∨"); err != nil {
		t.Fatalf("click 展开 2 条回复 ∨: %v", err)
	}
	env.tt.Frame()
	if !env.tt.HasText("Did you enable GOGC tuning or keep default settings?") {
		t.Fatalf("sub-replies should be restored after unfold")
	}
	p.tl.detailScroll.Y = 0
	env.tt.Frame()

	// 7. Comment sort pills switch cleanly: 高赞 (sort:top) -> 最新 (sort:new) -> 最佳 ("").
	if err := env.tt.Click("高赞"); err != nil {
		t.Fatalf("click 高赞: %v", err)
	}
	env.wait(t, "top sorted comments loaded", func() bool {
		return env.tt.HasText("Top-voted comment: p99 dropped from 19ms to 11ms on our API gateway.")
	})
	topSortRect, ok := env.tt.Find("高赞")
	if !ok {
		t.Fatalf("could not locate 高赞 sort button")
	}
	// Click 最新 immediately to the right of 高赞 (avoiding the left feed tab also named 最新).
	env.tt.ClickAt(topSortRect.X+topSortRect.W+24, topSortRect.Y+topSortRect.H/2)
	env.wait(t, "new sorted comments loaded", func() bool {
		return env.tt.HasText("Newest comment: just upgraded our staging cluster to test this!")
	})
	if err := env.tt.Click("最佳"); err != nil {
		t.Fatalf("click 最佳: %v", err)
	}
	env.wait(t, "best sorted comments restored", func() bool {
		return env.tt.HasText("Happy to answer benchmark questions")
	})

	// 8. Dark theme split-pane detail + 6-image gallery detail screenshot!
	env.a.setPluginTheme("reddit", "dark")
	env.tt.Frame()
	saveOptionalRedditShot(t, env.tt, "reddit_dark_detail.png")

	if err := env.tt.Click("Minimal walnut & aluminum desktop studio built for Go + Metal development"); err != nil {
		t.Fatalf("click gallery card: %v", err)
	}
	env.wait(t, "gallery detail opened", func() bool {
		return p.top() != nil && p.top().gallery != nil && p.top().gallery.card.ID == "t3_gal02" &&
			env.tt.HasText("That walnut desk finish looks clean.")
	})
	saveOptionalRedditShot(t, env.tt, "reddit_dark_gallery.png")

	// Back to Light theme for Subreddit page & Settings checks.
	env.a.setPluginTheme("reddit", "light")
	env.a.pluginPopFor(p)
	env.tt.Frame()

	// 9. Clicking r/programming pill opens Subreddit page with [热门|最新|精华|上升] + 加入 button.
	if err := env.tt.Click("r/programming"); err != nil {
		t.Fatalf("click r/programming pill: %v", err)
	}
	env.wait(t, "subreddit page loaded", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageSearch && top.list == "sub:programming" &&
			env.tt.HasText("Why lock-free ring buffers shine for real-time UI event loops")
	})
	for _, want := range []string{"r/programming", "热门", "最新", "精华", "上升", "加入"} {
		if !env.tt.HasText(want) {
			t.Fatalf("subreddit page missing %q: %q", want, env.tt.Texts())
		}
	}
	saveOptionalRedditShot(t, env.tt, "reddit_light_subreddit.png")

	// Switching subreddit sort tab to 精华 sends Sort: "top".
	if err := env.tt.Click("精华"); err != nil {
		t.Fatalf("click 精华: %v", err)
	}
	env.wait(t, "subreddit top posts loaded", func() bool {
		return env.tt.HasText("Top all-time post in r/programming: Writing a compiler in a weekend")
	})

	// 10. Signed-in interactions: Join subreddit, Upvote, Save, Reply composer, and NO 1-line home tweet composer.
	fake.mu.Lock()
	fake.signedIn = true
	fake.mu.Unlock()
	env.a.pluginRefreshAuthFor(p)
	env.wait(t, "signed in reddit", func() bool { return p.authInfo.SignedIn })

	if err := env.tt.Click("加入"); err != nil {
		t.Fatalf("click 加入: %v", err)
	}
	env.wait(t, "subreddit joined", func() bool {
		return env.tt.HasText("已加入")
	})

	// Return to Home: verify NO inline 1-line tweet composer on Reddit Home!
	env.a.pluginPopFor(p)
	env.tt.Frame()
	env.wait(t, "signed-in dock has 收藏 and 我的", func() bool {
		return env.tt.HasText("收藏") && env.tt.HasText("我的")
	})
	if env.tt.HasText("有什么新鲜事？") || env.tt.HasText("发帖") {
		t.Fatalf("reddit home must NOT show 1-line tweet composer: %q", env.tt.Texts())
	}

	// Upvote + Save on feed card invoke InteractLike and InteractCollect.
	if err := env.tt.Click("赞同"); err != nil {
		t.Fatalf("click upvote pill: %v", err)
	}
	env.wait(t, "upvote recorded", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return slices.Contains(fake.interacts, "t3_prog01/like/true")
	})

	// 11. Clicking 插件设置 opens Reddit's declarative Settings modal 1-click.
	if err := env.tt.Click("插件设置"); err != nil {
		t.Fatalf("click 插件设置: %v", err)
	}
	env.wait(t, "reddit settings modal loaded", func() bool {
		return env.tt.HasText("Reddit 偏好设置") &&
			env.tt.HasText("显示 NSFW (18+) 内容") &&
			env.tt.HasText("收藏社区 (Subreddits)") &&
			env.tt.HasText("可选 OAuth Bearer Token")
	})
	env.a.pluginEscape()
	env.tt.Frame()

	// 12. Open post detail + narrow window (<1000px) collapses cleanly to single column!
	env.a.pluginOpenCardFor(p, fake.cardsByKey["home:best"][0])
	env.wait(t, "detail opened before narrow resize", func() bool {
		return p.top() != nil && p.top().kind == pluginPageGallery && env.tt.HasText("128")
	})
	// Clicking comment 回复 (right beside upvote count 128) focuses the inline reply composer targeting u/torvalds.
	up128, ok := env.tt.Find("128")
	if !ok {
		t.Fatalf("could not find comment upvote count 128")
	}
	env.tt.ClickAt(up128.X+up128.W+36, up128.Y+up128.H/2)
	env.tt.Frame()
	cm := p.top().gallery.comments
	if cm == nil || cm.replyTo != "t1_c1" {
		t.Fatalf("clicking 回复 should target comment t1_c1 in reply composer, got %+v", cm)
	}
	cm.draft = "Awesome GC writeup!"
	env.tt.Frame()
	if err := env.tt.Click("发送回复"); err != nil {
		t.Fatalf("click 发送回复: %v", err)
	}
	env.wait(t, "posted reply visible", func() bool {
		return env.tt.HasText("Awesome GC writeup!")
	})

	env.tt.SetSize(800, 900)
	env.tt.Frame()
	env.tt.Frame()
	if p.tl.readerW != 0 {
		t.Fatalf("narrow 800x900 should collapse to single column (readerW=0), got %v", p.tl.readerW)
	}
	if env.tt.HasText("Minimal walnut & aluminum desktop studio built for Go + Metal development") {
		t.Fatalf("narrow single column should hide feed list while post detail is open")
	}
	saveOptionalRedditShot(t, env.tt, "reddit_narrow_detail.png")

	if err := env.tt.Click("返回"); err != nil {
		t.Fatalf("click 返回 in narrow mode: %v", err)
	}
	env.wait(t, "narrow back returns to feed list", func() bool {
		return len(p.stack) == 0 && env.tt.HasText("Minimal walnut & aluminum desktop studio built for Go + Metal development")
	})
}

func TestPluginRedditSearchTabsTokensURLsAndTranslateGuard(t *testing.T) {
	env := newPluginTestEnv(t)
	fake := makeRichRedditFixture()
	// Wrap in script-like type that implements plugin.Translator (like real moejs runtime).
	registerFakeReddit(t, env.a, &fakeRedditScriptLikePlugin{fakeRedditPlugin: fake})

	env.tt.SetSize(1440, 900)
	env.a.switchMode(pluginMode("reddit"))
	p := env.a.activePlugin()
	env.tt.Frame()

	// 1. Even when inst implements plugin.Translator, Reddit supportsTranslate() MUST be false.
	if p.supportsTranslate() {
		t.Fatal("Reddit plugin must return supportsTranslate() == false even on scriptInstance-like Translator")
	}
	if env.tt.HasText("译") || env.tt.HasText("自动翻译") {
		t.Fatalf("Reddit must not render translate toggle: %q", env.tt.Texts())
	}

	// 2. Accent color helper returns #FF4500 for Reddit (from manifest AccentColor).
	if got := pluginTimelineAccent(p); got != ui.Hex("#FF4500") {
		t.Fatalf("pluginTimelineAccent(reddit) = %+v, want #FF4500", got)
	}

	// 3. Dock icons match Reddit & Twitter conventions.
	if pluginTimelineDockIcon(p, "popular") != iconFlameLine {
		t.Fatal("popular dock icon should be iconFlameLine")
	}
	if pluginTimelineDockIcon(p, "explore") != iconCompass {
		t.Fatal("reddit explore dock icon should be iconCompass")
	}
	if pluginTimelineDockIcon(p, "saved") != iconBookmark {
		t.Fatal("saved dock icon should be iconBookmark")
	}
	twApp := &pluginApp{id: "twitter", manifest: plugin.Manifest{ID: "twitter", Layout: plugin.LayoutTimeline}}
	if pluginTimelineDockIcon(twApp, "explore") != iconSearch {
		t.Fatal("twitter explore dock icon must stay iconSearch")
	}

	// 4. timelineHasDistinctTitle unit checks.
	if !timelineHasDistinctTitle("Real Title", "Detailed body paragraph") {
		t.Fatal("expected distinct title + body to return true")
	}
	if timelineHasDistinctTitle("Same text", "Same text") {
		t.Fatal("identical title and body must return false")
	}
	if timelineHasDistinctTitle("Hello world", "Hello world and more") {
		t.Fatal("body prefixed by title must return false")
	}
	if timelineHasDistinctTitle("Only title", "") {
		t.Fatal("empty body must return false in timelineHasDistinctTitle")
	}

	// 5. timelineWordSegs parses r/sub and u/user alongside #tag and @mention.
	segs := timelineSegs("Check r/golang, u/robpike, @OpenAI, #go and https://reddit.com/r/golang", nil)
	var kinds []string
	for _, s := range segs {
		if s.kind != noteSegText {
			kinds = append(kinds, fmt.Sprintf("%d:%s", s.kind, s.text))
		}
	}
	wantSegs := []string{
		fmt.Sprintf("%d:r/golang", noteSegTopic),
		fmt.Sprintf("%d:u/robpike", noteSegAt),
		fmt.Sprintf("%d:@OpenAI", noteSegAt),
		fmt.Sprintf("%d:#go", noteSegTopic),
		fmt.Sprintf("%d:https://reddit.com/r/golang", noteSegURL),
	}
	if !slices.Equal(kinds, wantSegs) {
		t.Fatalf("timelineSegs = %v, want %v", kinds, wantSegs)
	}

	// 6. timelinePostURLFor builds canonical Reddit URLs.
	for _, tc := range []struct {
		card plugin.CatalogCard
		want string
	}{
		{
			card: plugin.CatalogCard{ID: "t3_abc123", Area: "r/programming"},
			want: "https://www.reddit.com/r/programming/comments/abc123/",
		},
		{
			card: plugin.CatalogCard{ID: "t3_xyz789"},
			want: "https://www.reddit.com/comments/xyz789/",
		},
	} {
		if got := timelinePostURLFor(p, tc.card, nil); got != tc.want {
			t.Fatalf("timelinePostURLFor(%+v) = %q, want %q", tc.card, got, tc.want)
		}
	}

	// 7. linkNamesContent accepts Reddit post & redd.it URLs and rejects subreddit/user pages.
	for link, want := range map[string]bool{
		"https://www.reddit.com/r/golang/comments/1abcde/go_release/": true,
		"https://redd.it/1abcde":              true,
		"https://www.reddit.com/r/golang/":    false,
		"https://www.reddit.com/user/robpike": false,
	} {
		if got := env.a.linkNamesContent(link); got != want {
			t.Errorf("linkNamesContent(%q) = %v, want %v", link, got, want)
		}
	}

	// 8. Search reads sort tabs from manifest CatalogFilters (relevance/hot/top/new) and initializes pg.sort = "relevance".
	env.a.pluginSearchFor(p, "metal")
	env.wait(t, "reddit search relevance loaded", func() bool {
		return env.tt.HasText("Open-source desktop GPU compositor hits 120fps Liquid Glass rendering under 2% CPU")
	})
	if p.top().sort != "relevance" {
		t.Fatalf("expected initial reddit search sort = relevance, got %q", p.top().sort)
	}
	for _, tab := range []string{"相关性", "热门", "高赞", "最新"} {
		if !env.tt.HasText(tab) {
			t.Fatalf("reddit search missing manifest sort tab %q: %q", tab, env.tt.Texts())
		}
	}
	if err := env.tt.Click("高赞"); err != nil {
		t.Fatalf("click search 高赞: %v", err)
	}
	env.wait(t, "reddit search top loaded", func() bool {
		return env.tt.HasText("Minimal walnut & aluminum desktop studio built for Go + Metal development")
	})

	// 9. Clicking u/robpike opens user profile with u/robpike (never @u/robpike) and Karma stats.
	env.a.pluginOpenUser(p, plugin.NoteUser{ID: "robpike", Name: "u/robpike"})
	env.wait(t, "reddit user profile loaded", func() bool {
		return env.tt.HasText("Co-creator of Go and Plan 9.") && env.tt.HasText("u/robpike") && env.tt.HasText("总声望")
	})
	if env.tt.HasText("@u/robpike") {
		t.Fatalf("reddit profile should not double-prefix @u/robpike: %q", env.tt.Texts())
	}
}

func TestPluginRedditWheelOverFloatingBar(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	cards := make([]plugin.CatalogCard, 25)
	for i := range cards {
		cards[i] = plugin.CatalogCard{
			ID:           fmt.Sprintf("t3_w%02d", i),
			Area:         "r/programming",
			Title:        fmt.Sprintf("Reddit thread headline #%d about systems engineering", i),
			Description:  strings.Repeat("Detailed discussion paragraph. ", 18),
			ContentKind:  plugin.ContentKindGallery,
			Actors:       []string{"dev"},
			AuthorID:     "dev",
			AuthorHandle: "u/dev",
			TimeText:     "1小时前",
			Social:       &plugin.NoteSocial{Likes: int64(100 + i), Comments: int64(10 + i)},
		}
	}
	fake := makeRichRedditFixture()
	fake.cardsByKey["home:best"] = cards
	registerFakeReddit(t, env.a, fake)

	env.tt.SetSize(1440, 900)
	env.a.switchMode(pluginMode("reddit"))
	p := env.a.activePlugin()
	env.wait(t, "reddit wheel list tall enough", func() bool { return p.wf.scroll.MaxY > 1200 })

	feed := p.tl.wheel.feedBox
	before := p.wf.scroll.Y
	// Scroll directly over the floating glass tab bar at the top of the list.
	env.tt.Scroll(feed.X+200, feed.Y+20, 0, 120)
	if got := p.wf.scroll.Y - before; got != 120 {
		t.Fatalf("wheel over floating glass bar scrolled %v, want 120", got)
	}
	// Scroll over the right topics area while topics fit.
	before = p.wf.scroll.Y
	env.tt.Scroll(feed.X+feed.W+200, feed.Y+200, 0, 100)
	if got := p.wf.scroll.Y - before; got != 100 {
		t.Fatalf("wheel beside list scrolled %v, want 100", got)
	}
}

func clickRightPaneAccessButton(t *testing.T, tt *ui.Tester, name string, minX float32) {
	t.Helper()
	for _, info := range tt.AccessAll() {
		if info.Name == name && !info.Offscreen && info.Bounds.W > 0 && info.Bounds.H > 0 && info.Bounds.X >= minX {
			tt.ClickAt(info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2)
			tt.Frame()
			return
		}
	}
	t.Fatalf("could not find visible button %q with X >= %.0f", name, minX)
}

func TestPluginRedditBuiltinEndToEnd(t *testing.T) {
	nowSec := time.Now().Unix()

	// Real PNG images served over HTTP from the same httptest.Server (no p.img.fetch stub).
	pngAssets := map[string][]byte{
		"/img/av-prog.png":  testGradientPNG(t, 96, 96, color.RGBA{255, 69, 0, 255}, color.RGBA{249, 115, 22, 255}),
		"/img/av-desk.png":  testGradientPNG(t, 96, 96, color.RGBA{99, 102, 241, 255}, color.RGBA{139, 92, 246, 255}),
		"/img/av-tech.png":  testGradientPNG(t, 96, 96, color.RGBA{14, 165, 233, 255}, color.RGBA{2, 132, 199, 255}),
		"/img/av-ai.png":    testGradientPNG(t, 96, 96, color.RGBA{16, 185, 129, 255}, color.RGBA{5, 150, 105, 255}),
		"/img/av-vid.png":   testGradientPNG(t, 96, 96, color.RGBA{239, 68, 68, 255}, color.RGBA{220, 38, 38, 255}),
		"/img/av-me.png":    testGradientPNG(t, 96, 96, color.RGBA{245, 158, 11, 255}, color.RGBA{234, 88, 12, 255}),
		"/img/gal-1.png":    testGradientPNG(t, 640, 480, color.RGBA{30, 58, 138, 255}, color.RGBA{56, 189, 248, 255}),
		"/img/gal-2.png":    testGradientPNG(t, 640, 480, color.RGBA{124, 45, 18, 255}, color.RGBA{251, 146, 60, 255}),
		"/img/gal-3.png":    testGradientPNG(t, 640, 480, color.RGBA{6, 78, 59, 255}, color.RGBA{52, 211, 153, 255}),
		"/img/gal-4.png":    testGradientPNG(t, 640, 480, color.RGBA{88, 28, 135, 255}, color.RGBA{192, 132, 252, 255}),
		"/img/gal-5.png":    testGradientPNG(t, 640, 480, color.RGBA{153, 27, 27, 255}, color.RGBA{248, 113, 113, 255}),
		"/img/link-cov.png": testGradientPNG(t, 640, 360, color.RGBA{15, 23, 42, 255}, color.RGBA{59, 130, 246, 255}),
		"/img/xp-cov.png":   testGradientPNG(t, 640, 360, color.RGBA{49, 46, 129, 255}, color.RGBA{129, 140, 248, 255}),
		"/img/vid-cov.png":  testGradientPNG(t, 640, 360, color.RGBA{24, 24, 27, 255}, color.RGBA{234, 88, 12, 255}),
	}

	var (
		mu              sync.Mutex
		srvURL          string
		guestBlocked    = true
		commentRequests []string
		voteReqs        []url.Values
		voteModhashes   []string
		saveReqs        []url.Values
		subscribeReqs   []url.Values
		commentPostReqs []url.Values
		subListingPaths []string
		searchQueries   []url.Values
		suggestQueries  []string
		userAboutHits   []string
		userSubHits     []string
		imageHits       = map[string]int{}
	)

	listing := func(after string, children ...map[string]any) map[string]any {
		return map[string]any{
			"kind": "Listing",
			"data": map[string]any{
				"after":    after,
				"modhash":  "mh_e2e_777",
				"children": children,
			},
		}
	}
	postThing := func(d map[string]any) map[string]any {
		return map[string]any{"kind": "t3", "data": d}
	}
	commentThing := func(id, author, body string, score int, isOP, pinned bool, replies any) map[string]any {
		return map[string]any{
			"kind": "t1",
			"data": map[string]any{
				"id":           id,
				"author":       author,
				"body":         body,
				"score":        score,
				"likes":        nil,
				"is_submitter": isOP,
				"stickied":     pinned,
				"created_utc":  nowSec - 1800,
				"replies":      replies,
			},
		}
	}

	makeHomePosts := func(base string) []map[string]any {
		progPost := postThing(map[string]any{
			"id":                  "e2eprog1",
			"title":               "Go 1.26 Green Tea GC slashes p99 tail latency by 40% in production",
			"selftext":            "### Production Rollout\n\nWe deployed the new allocator across **300+ services** with zero code changes.\n\n- Tail latency p99 dropped 40%\n- Shoutout to r/golang and u/robpike",
			"subreddit":           "programming",
			"author":              "torvalds",
			"created_utc":         nowSec - 7200,
			"score":               1420,
			"likes":               nil,
			"num_comments":        84,
			"num_crossposts":      9,
			"saved":               false,
			"stickied":            true,
			"is_self":             true,
			"is_original_content": true,
			"link_flair_text":     "Discussion",
			"sr_detail":           map[string]any{"community_icon": base + "/img/av-prog.png"},
		})

		galleryPost := postThing(map[string]any{
			"id":              "e2egal2",
			"title":           "Minimal walnut & aluminum desktop studio built for Go + Metal development",
			"selftext":        "Five angles including cable routing and warm evening lighting.",
			"subreddit":       "battlestations",
			"author":          "deskcraft",
			"created_utc":     nowSec - 14400,
			"score":           3850,
			"likes":           nil,
			"num_comments":    216,
			"saved":           false,
			"is_gallery":      true,
			"link_flair_text": "Showcase",
			"sr_detail":       map[string]any{"community_icon": base + "/img/av-desk.png"},
			"gallery_data": map[string]any{
				"items": []any{
					map[string]any{"media_id": "g1"},
					map[string]any{"media_id": "g2"},
					map[string]any{"media_id": "g3"},
					map[string]any{"media_id": "g4"},
					map[string]any{"media_id": "g5"},
				},
			},
			"media_metadata": map[string]any{
				"g1": map[string]any{"status": "valid", "s": map[string]any{"u": base + "/img/gal-1.png", "x": 640, "y": 480}},
				"g2": map[string]any{"status": "valid", "s": map[string]any{"u": base + "/img/gal-2.png", "x": 640, "y": 480}},
				"g3": map[string]any{"status": "valid", "s": map[string]any{"u": base + "/img/gal-3.png", "x": 640, "y": 480}},
				"g4": map[string]any{"status": "valid", "s": map[string]any{"u": base + "/img/gal-4.png", "x": 640, "y": 480}},
				"g5": map[string]any{"status": "valid", "s": map[string]any{"u": base + "/img/gal-5.png", "x": 640, "y": 480}},
			},
		})

		crossPost := postThing(map[string]any{
			"id":           "e2exp3",
			"title":        "4-bit quantized 32B coding model running at 68 tok/s locally",
			"selftext":     "",
			"subreddit":    "LocalLLaMA",
			"author":       "llamafan",
			"created_utc":  nowSec - 21600,
			"score":        2240,
			"num_comments": 195,
			"spoiler":      true,
			"sr_detail":    map[string]any{"community_icon": base + "/img/av-ai.png"},
			"crosspost_parent_list": []any{
				map[string]any{
					"id":          "mlorig99",
					"title":       "[R] Sub-4-bit KV cache compression with lossless long-context recall",
					"subreddit":   "MachineLearning",
					"author":      "researcher",
					"created_utc": nowSec - 28800,
					"is_video":    false,
					"preview": map[string]any{
						"images": []any{
							map[string]any{"source": map[string]any{"url": base + "/img/xp-cov.png", "width": 640, "height": 360}},
						},
					},
				},
			},
		})

		linkPost := postThing(map[string]any{
			"id":                     "e2elnk4",
			"title":                  "Open-source GPU compositor hits 120fps Liquid Glass rendering under 2% CPU",
			"selftext":               "",
			"subreddit":              "technology",
			"author":                 "sysarch",
			"created_utc":            nowSec - 25200,
			"score":                  912,
			"num_comments":           63,
			"is_self":                false,
			"domain":                 "arstechnica.com",
			"url_overridden_by_dest": "https://arstechnica.com/gadgets/2026/12/liquid-glass-compositor/",
			"sr_detail":              map[string]any{"community_icon": base + "/img/av-tech.png"},
			"preview": map[string]any{
				"images": []any{
					map[string]any{"source": map[string]any{"url": base + "/img/link-cov.png", "width": 640, "height": 360}},
				},
			},
		})

		videoPost := postThing(map[string]any{
			"id":           "e2evid5",
			"title":        "Time-lapse of Tokyo rain turning into sunrise over Shibuya crossing",
			"selftext":     "",
			"subreddit":    "videos",
			"author":       "cinematog",
			"created_utc":  nowSec - 32400,
			"score":        5120,
			"num_comments": 341,
			"is_video":     true,
			"sr_detail":    map[string]any{"community_icon": base + "/img/av-vid.png"},
			"preview": map[string]any{
				"images": []any{
					map[string]any{"source": map[string]any{"url": base + "/img/vid-cov.png", "width": 640, "height": 360}},
				},
			},
			"secure_media": map[string]any{
				"reddit_video": map[string]any{
					"hls_url":      "https://v.redd.it/e2evid5/HLSPlaylist.m3u8",
					"fallback_url": "https://v.redd.it/e2evid5/DASH_720.mp4",
					"duration":     84,
					"width":        1280,
					"height":       720,
					"is_gif":       false,
				},
			},
		})

		return []map[string]any{progPost, galleryPost, crossPost, linkPost, videoPost}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raw, ok := pngAssets[r.URL.Path]; ok {
			mu.Lock()
			imageHits[r.URL.Path]++
			mu.Unlock()
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(raw)
			return
		}

		mu.Lock()
		base := srvURL
		blocked := guestBlocked
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/me.json":
			if !strings.Contains(r.Header.Get("Cookie"), "reddit_session=") {
				_ = json.NewEncoder(w).Encode(map[string]any{})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "t2",
				"data": map[string]any{
					"id":            "u_gopher",
					"name":          "gopher_dev",
					"snoovatar_img": base + "/img/av-me.png",
					"total_karma":   24680,
					"link_karma":    8420,
					"comment_karma": 16260,
					"modhash":       "mh_e2e_777",
				},
			})

		case "/r/popular/hot.json":
			if blocked && !strings.Contains(r.Header.Get("Cookie"), "reddit_session=") {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`<!doctype html><html><body>Whoa there, pardner! Your request has been blocked by network security.</body></html>`))
				return
			}
			_ = json.NewEncoder(w).Encode(listing("", makeHomePosts(base)...))

		case "/best.json":
			_ = json.NewEncoder(w).Encode(listing("t3_e2epage2", makeHomePosts(base)...))

		case "/r/programming/hot.json":
			mu.Lock()
			subListingPaths = append(subListingPaths, r.URL.Path)
			mu.Unlock()
			subHot := postThing(map[string]any{
				"id":              "subhot1",
				"title":           "Lock-free ring buffers for 120fps desktop UI event loops",
				"selftext":        "Cache-line padding and acquire/release ordering benchmarks.",
				"subreddit":       "programming",
				"author":          "kerneldev",
				"created_utc":     nowSec - 3600,
				"score":           890,
				"num_comments":    72,
				"is_self":         true,
				"link_flair_text": "Systems",
				"sr_detail":       map[string]any{"community_icon": base + "/img/av-prog.png"},
			})
			_ = json.NewEncoder(w).Encode(listing("", subHot, makeHomePosts(base)[0]))

		case "/r/programming/new.json":
			mu.Lock()
			subListingPaths = append(subListingPaths, r.URL.Path)
			mu.Unlock()
			subNew := postThing(map[string]any{
				"id":           "subnew1",
				"title":        "Brand new post in r/programming: Writing a zero-alloc JSON scanner",
				"selftext":     "Fresh benchmark numbers on Apple Silicon and Zen 5.",
				"subreddit":    "programming",
				"author":       "parserdev",
				"created_utc":  nowSec - 120,
				"score":        14,
				"num_comments": 3,
				"is_self":      true,
				"sr_detail":    map[string]any{"community_icon": base + "/img/av-prog.png"},
			})
			_ = json.NewEncoder(w).Encode(listing("", subNew))

		case "/r/programming/comments/e2eprog1.json", "/comments/e2eprog1.json":
			sortParam := r.URL.Query().Get("sort")
			mu.Lock()
			commentRequests = append(commentRequests, r.URL.Path+"?sort="+sortParam)
			mu.Unlock()

			progPost := makeHomePosts(base)[0]
			var threads []map[string]any
			switch sortParam {
			case "top":
				threads = []map[string]any{
					commentThing("c_top1", "perf_eng", "Top-voted benchmark: p99 dropped from 19ms to 11ms across our API gateway.", 512, false, false, ""),
				}
			case "new":
				threads = []map[string]any{
					commentThing("c_new1", "fresh_reader", "Newest comment: just rolled this out to staging and CPU dropped immediately!", 4, false, false, ""),
				}
			default:
				deepReply := commentThing("c1_r2", "torvalds", "100% default GOGC=100, only GOMEMLIMIT set to 85% of container RAM.", 67, true, false, "")
				directReply := commentThing("c1_r1", "gopher_alice", "Did you tune GOGC or keep default runtime settings?", 42, false, false, listing("", deepReply))
				root1 := commentThing("c1", "torvalds", "Happy to answer benchmark questions — check r/golang for the full pprof traces.", 128, true, true, listing("", directReply))
				root2 := commentThing("c2", "rustacean", "Impressive p99 win! Small object locality matters way more than people assume.", 89, false, false, "")
				for user, th := range map[string]map[string]any{"torvalds": root1, "gopher_alice": directReply, "rustacean": root2} {
					th["data"].(map[string]any)["author_fullname"] = "t2_" + user
				}
				threads = []map[string]any{root1, root2}
			}
			_ = json.NewEncoder(w).Encode([]any{listing("", progPost), listing("", threads...)})

		case "/api/user_data_by_account_ids.json":
			out := map[string]any{}
			for i, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
				out[id] = map[string]any{"profile_img": base + []string{"/img/av-prog.png", "/img/av-ai.png", "/img/av-vid.png"}[i%3]}
			}
			_ = json.NewEncoder(w).Encode(out)

		case "/api/vote":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			mu.Lock()
			voteReqs = append(voteReqs, vals)
			voteModhashes = append(voteModhashes, r.Header.Get("X-Modhash"))
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))

		case "/api/save", "/api/unsave":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			vals.Set("_path", r.URL.Path)
			mu.Lock()
			saveReqs = append(saveReqs, vals)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))

		case "/api/subscribe":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			mu.Lock()
			subscribeReqs = append(subscribeReqs, vals)
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))

		case "/api/comment":
			body, _ := io.ReadAll(r.Body)
			vals, _ := url.ParseQuery(string(body))
			mu.Lock()
			commentPostReqs = append(commentPostReqs, vals)
			n := len(commentPostReqs)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"json": map[string]any{
					"errors": []any{},
					"data": map[string]any{
						"things": []any{
							commentThing(fmt.Sprintf("c_posted_%d", n), "gopher_dev", vals.Get("text"), 1, false, false, ""),
						},
					},
				},
			})

		case "/user/torvalds/about.json":
			mu.Lock()
			userAboutHits = append(userAboutHits, r.URL.Path)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "t2",
				"data": map[string]any{
					"id":            "u_torvalds",
					"name":          "torvalds",
					"snoovatar_img": base + "/img/av-prog.png",
					"total_karma":   98400,
					"link_karma":    31200,
					"comment_karma": 67200,
					"subreddit": map[string]any{
						"title":              "torvalds",
						"public_description": "Systems performance and kernel hacking.",
						"user_is_subscriber": false,
					},
				},
			})

		case "/user/torvalds/submitted.json":
			mu.Lock()
			userSubHits = append(userSubHits, r.URL.Path)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(listing("", makeHomePosts(base)[0]))

		case "/search.json":
			mu.Lock()
			searchQueries = append(searchQueries, r.URL.Query())
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(listing("", makeHomePosts(base)[3]))

		case "/api/subreddit_autocomplete_v2.json":
			mu.Lock()
			suggestQueries = append(suggestQueries, r.URL.Query().Get("query"))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kind": "Listing",
				"data": map[string]any{
					"children": []any{
						map[string]any{
							"kind": "t5",
							"data": map[string]any{
								"display_name": "programming",
								"title":        "Computer Programming",
								"subscribers":  6200000,
								"over18":       false,
							},
						},
					},
				},
			})

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	mu.Lock()
	srvURL = srv.URL
	mu.Unlock()

	// Install the REAL embedded Reddit plugin bundle via env.a.applyInstalledBundle.
	env := newPluginTestEnv(t)
	bundle, ok := plugin.BuiltinBundle("reddit")
	if !ok {
		t.Fatal("plugin.BuiltinBundle(\"reddit\") not found")
	}
	if _, err := env.a.applyInstalledBundle(bundle); err != nil {
		t.Fatalf("applyInstalledBundle(reddit): %v", err)
	}
	p := env.a.ensurePlugin("reddit")
	if p == nil || p.inst == nil {
		t.Fatal("ensurePlugin(\"reddit\") returned nil instance")
	}
	if err := p.inst.Reconfigure(plugin.RuntimeConfig{
		BaseURL:    srv.URL,
		ProfileDir: filepath.Join(t.TempDir(), "reddit-e2e-profile"),
	}); err != nil {
		t.Fatalf("Reconfigure reddit baseURL: %v", err)
	}

	// (a) Verify real scriptInstance HasTranslate() == false, #FF4500 accent, guest right pane, and 403 block sign-in prompt!
	probe, ok := p.inst.(interface{ HasTranslate() bool })
	if !ok {
		t.Fatalf("real builtin reddit instance %T does not expose HasTranslate() bool", p.inst)
	}
	if probe.HasTranslate() {
		t.Fatal("real builtin reddit plugin must report HasTranslate() == false")
	}
	if p.supportsTranslate() {
		t.Fatal("p.supportsTranslate() must be false for builtin reddit plugin")
	}

	env.tt.SetSize(1440, 900)
	env.a.switchMode(pluginMode("reddit"))
	env.tt.Frame()
	if got := pluginTimelineAccent(p); got != ui.Hex("#FF4500") {
		t.Fatalf("pluginTimelineAccent(reddit) = %+v, want #FF4500", got)
	}

	env.wait(t, "guest 403 block renders friendly sign-in prompt and right pane", func() bool {
		return env.tt.HasText("登录 Reddit") &&
			env.tt.HasText("热门社区") &&
			env.tt.HasText("登录后继续浏览更多帖子")
	})
	guestTexts := env.tt.Texts()
	for _, forbidden := range []string{"译", "自动翻译", "登录 X", "有什么新鲜事", "Whoa there, pardner"} {
		if slices.Contains(guestTexts, forbidden) {
			t.Fatalf("guest view must NOT contain %q: %q", forbidden, guestTexts)
		}
	}

	// (b) Import cookie -> AuthStatus succeeds -> Home feed (/best.json) loads all normalized cards & real HTTP PNGs!
	env.a.pluginImportCookieFor(p, "reddit_session=e2e_sess_999; loid=e2e_loid")
	env.wait(t, "signed-in auth and real normalized home feed loaded", func() bool {
		return p.authInfo.SignedIn &&
			p.authInfo.UserID == "gopher_dev" &&
			env.tt.HasText("收藏") &&
			env.tt.HasText("我的") &&
			env.tt.HasText("Go 1.26 Green Tea GC slashes p99 tail latency by 40% in production") &&
			env.tt.HasText("Minimal walnut & aluminum desktop studio built for Go + Metal development") &&
			env.tt.HasText("4-bit quantized 32B coding model running at 68 tok/s locally") &&
			env.tt.HasText("Open-source GPU compositor hits 120fps Liquid Glass rendering under 2% CPU") &&
			env.tt.HasText("Time-lapse of Tokyo rain turning into sunrise over Shibuya crossing")
	})

	// Verify normalized Reddit card details from real plugin.ts (title, excerpt, r/programming pill, flairs, +1 5-photo gallery, crosspost, link card, v.redd.it video).
	for _, want := range []string{
		"r/programming", "Discussion", "OC", "+1",
		"r/MachineLearning", "[R] Sub-4-bit KV cache compression with lossless long-context recall",
		"arstechnica.com", "1:24",
	} {
		if !env.tt.HasText(want) {
			t.Fatalf("home feed missing normalized element %q: %q", want, env.tt.Texts())
		}
	}

	// Wait for real PNG images served from httptest.Server to decode through p.img.
	env.wait(t, "real HTTP PNG images decoded", func() bool {
		for _, path := range []string{"/img/gal-1.png", "/img/gal-2.png", "/img/gal-3.png", "/img/gal-4.png", "/img/link-cov.png", "/img/xp-cov.png"} {
			k := "@tlgrid:" + srv.URL + path
			if p.img.m[k] == nil || p.img.m[k].bmp == nil {
				return false
			}
		}
		vidKey := "@tlfull:" + srv.URL + "/img/vid-cov.png"
		return p.img.m[vidKey] != nil && p.img.m[vidKey].bmp != nil
	})
	mu.Lock()
	if imageHits["/img/gal-1.png"] == 0 || imageHits["/img/vid-cov.png"] == 0 {
		mu.Unlock()
		t.Fatalf("expected real HTTP image fetches from httptest.Server, hits=%v", imageHits)
	}
	mu.Unlock()

	// Clicking 5-photo gallery passes all 5 images to picViewer.
	if err := env.tt.Click("查看图片"); err != nil {
		t.Fatalf("click 5-photo gallery: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 5 {
		t.Fatalf("picViewer open=%v len=%d, want open=true len=5", env.a.picViewer.open, len(env.a.picViewer.pics))
	}
	env.a.picViewer.open = false
	env.tt.Frame()

	saveOptionalRedditShot(t, env.tt, "reddit_builtin_e2e_home.png")

	// (c) Open post beside list -> nested comments -> switch sort (最佳 -> 高赞 -> 最新) -> upvote, save, join, reply!
	if err := env.tt.Click("Go 1.26 Green Tea GC slashes p99 tail latency by 40% in production"); err != nil {
		t.Fatalf("click r/programming post: %v", err)
	}
	env.wait(t, "real detail sheet and nested comments loaded", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageGallery && top.gallery != nil &&
			top.gallery.card.ID == "t3_e2eprog1" &&
			env.tt.HasText("Happy to answer benchmark questions") &&
			env.tt.HasText("Did you tune GOGC or keep default runtime settings?") &&
			env.tt.HasText("100% default GOGC=100, only GOMEMLIMIT set to 85% of container RAM.")
	})
	env.wait(t, "pictures of the comments' authors after the comments", func() bool {
		items := p.top().gallery.comments.items
		if len(items) != 2 || len(items[0].Replies) == 0 {
			return false
		}
		for _, url := range []string{items[0].Avatar, items[0].Replies[0].Avatar, items[1].Avatar} {
			pic := p.img.m["@cmav:"+url]
			if url == "" || pic == nil || pic.bmp == nil {
				return false
			}
		}
		return true
	})
	for _, want := range []string{"最佳", "高赞", "最新", "作者", "置顶", "128", "加入"} {
		if !env.tt.HasText(want) {
			t.Fatalf("detail sheet missing %q: %q", want, env.tt.Texts())
		}
	}

	// Let setup/login toasts dismiss cleanly before capturing crisp full-window renders.
	env.tt.Advance(5 * time.Second)
	env.tt.Frame()

	// Capture Light split-pane screenshot of REAL builtin Reddit plugin running inside internal/app!
	saveOptionalRedditShot(t, env.tt, "reddit_builtin_e2e_light_detail.png")

	// Capture Dark split-pane screenshot of REAL builtin Reddit plugin running inside internal/app!
	env.a.setPluginTheme("reddit", "dark")
	env.tt.Frame()
	saveOptionalRedditShot(t, env.tt, "reddit_builtin_e2e_dark_detail.png")
	env.a.setPluginTheme("reddit", "light")
	env.tt.Frame()

	// Switch comment sort: 最佳 -> 高赞 (sort=top) -> 最新 (sort=new) -> back to 最佳.
	clickRightPaneAccessButton(t, env.tt, "高赞", 600)
	env.wait(t, "top comments loaded from mock server", func() bool {
		return env.tt.HasText("Top-voted benchmark: p99 dropped from 19ms to 11ms across our API gateway.")
	})
	clickRightPaneAccessButton(t, env.tt, "最新", 600)
	env.wait(t, "new comments loaded from mock server", func() bool {
		return env.tt.HasText("Newest comment: just rolled this out to staging and CPU dropped immediately!")
	})
	mu.Lock()
	gotCommentReqs := slices.Clone(commentRequests)
	mu.Unlock()
	if !slices.Contains(gotCommentReqs, "/r/programming/comments/e2eprog1.json?sort=top") ||
		!slices.Contains(gotCommentReqs, "/r/programming/comments/e2eprog1.json?sort=new") {
		t.Fatalf("commentRequests = %v, want /r/programming/comments/e2eprog1.json?sort=top and sort=new", gotCommentReqs)
	}
	clickRightPaneAccessButton(t, env.tt, "最佳", 600)
	env.wait(t, "best comments restored", func() bool {
		return env.tt.HasText("Happy to answer benchmark questions")
	})

	// Toggle Upvote (POST /api/vote), Save (POST /api/save), Subreddit Join (POST /api/subscribe), and Post Reply (POST /api/comment)!
	clickRightPaneAccessButton(t, env.tt, "赞同", 600)
	env.wait(t, "POST /api/vote hit mock server", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(voteReqs) == 1 && voteReqs[0].Get("id") == "t3_e2eprog1" && voteReqs[0].Get("dir") == "1" && voteModhashes[0] == "mh_e2e_777"
	})

	clickRightPaneAccessButton(t, env.tt, "收藏", 600)
	env.wait(t, "POST /api/save hit mock server", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(saveReqs) == 1 && saveReqs[0].Get("_path") == "/api/save" && saveReqs[0].Get("id") == "t3_e2eprog1"
	})

	clickRightPaneAccessButton(t, env.tt, "加入", 600)
	env.wait(t, "POST /api/subscribe hit mock server from detail sheet", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(subscribeReqs) == 1 &&
			subscribeReqs[0].Get("action") == "sub" &&
			subscribeReqs[0].Get("sr_name") == "programming" &&
			env.tt.HasText("已加入")
	})

	// Reply to nested sub-reply c1_r1 to prove BOTH POST /api/comment AND in-thread sub-reply rendering!
	cm := p.top().gallery.comments
	if cm == nil {
		t.Fatal("expected gallery comments state")
	}
	cm.replyTo = "t1_c1_r1"
	cm.replyName = "u/gopher_alice"
	cm.draft = "Verified end-to-end with real plugin.ts!"
	env.tt.Frame()
	if err := env.tt.Click("发送回复"); err != nil {
		t.Fatalf("click 发送回复: %v", err)
	}
	env.wait(t, "POST /api/comment hit mock server and reply rendered in thread", func() bool {
		mu.Lock()
		posted := len(commentPostReqs) == 1 &&
			commentPostReqs[0].Get("thing_id") == "t1_c1_r1" &&
			commentPostReqs[0].Get("text") == "Verified end-to-end with real plugin.ts!" &&
			commentPostReqs[0].Get("uh") == "mh_e2e_777"
		mu.Unlock()
		return posted && env.tt.HasText("Verified end-to-end with real plugin.ts!")
	})

	// (d) Click r/programming -> opens subreddit page (/r/programming/hot.json) -> switch to 最新 (/r/programming/new.json) -> toggle 已加入/加入 (/api/subscribe)!
	env.a.pluginPopFor(p)
	env.tt.Frame()
	if err := env.tt.Click("r/programming"); err != nil {
		t.Fatalf("click r/programming pill: %v", err)
	}
	env.wait(t, "r/programming subreddit hot feed loaded", func() bool {
		return p.top() != nil && p.top().kind == pluginPageSearch && p.top().list == "sub:programming" &&
			env.tt.HasText("Lock-free ring buffers for 120fps desktop UI event loops")
	})
	if err := env.tt.Click("最新"); err != nil {
		t.Fatalf("click subreddit 最新 sort tab: %v", err)
	}
	env.wait(t, "r/programming new feed loaded", func() bool {
		return env.tt.HasText("Brand new post in r/programming: Writing a zero-alloc JSON scanner")
	})
	mu.Lock()
	gotSubPaths := slices.Clone(subListingPaths)
	mu.Unlock()
	if !slices.Contains(gotSubPaths, "/r/programming/hot.json") || !slices.Contains(gotSubPaths, "/r/programming/new.json") {
		t.Fatalf("subListingPaths = %v, want /r/programming/hot.json and /r/programming/new.json", gotSubPaths)
	}

	// Toggle 已加入 -> unsub, then 加入 -> sub on subreddit page header!
	if err := env.tt.Click("已加入"); err != nil {
		t.Fatalf("click 已加入 on subreddit page: %v", err)
	}
	env.wait(t, "subreddit unsub hit /api/subscribe", func() bool {
		mu.Lock()
		ok := len(subscribeReqs) == 2 && subscribeReqs[1].Get("action") == "unsub" && subscribeReqs[1].Get("sr_name") == "programming"
		mu.Unlock()
		st := p.noteState("sub:programming", nil)
		return ok && st != nil && !st.busy[plugin.InteractFollow] && env.tt.HasText("加入")
	})
	if err := env.tt.Click("加入"); err != nil {
		t.Fatalf("click 加入 on subreddit page: %v", err)
	}
	env.wait(t, "subreddit re-sub hit /api/subscribe", func() bool {
		mu.Lock()
		ok := len(subscribeReqs) == 3 && subscribeReqs[2].Get("action") == "sub" && subscribeReqs[2].Get("sr_name") == "programming"
		mu.Unlock()
		st := p.noteState("sub:programming", nil)
		return ok && st != nil && !st.busy[plugin.InteractFollow] && env.tt.HasText("已加入")
	})

	// Also exercise user profile (/user/torvalds/about.json + submitted.json), search (/search.json), and suggest (/api/subreddit_autocomplete_v2.json)!
	env.a.pluginOpenUser(p, plugin.NoteUser{ID: "torvalds", Name: "u/torvalds"})
	env.wait(t, "user profile loaded from real plugin.ts", func() bool {
		return env.tt.HasText("Systems performance and kernel hacking.") && env.tt.HasText("总声望")
	})
	if env.tt.HasText("31.2K 帖子") {
		t.Fatalf("reddit user header must show karma (总声望), not link_karma labeled as 帖子: %q", env.tt.Texts())
	}

	env.a.pluginSearchFor(p, "compositor")
	env.wait(t, "search results loaded from /search.json", func() bool {
		return env.tt.HasText("Open-source GPU compositor hits 120fps Liquid Glass rendering under 2% CPU")
	})

	sugs, err := p.inst.Suggest(context.Background(), "prog")
	if err != nil || len(sugs) != 1 || sugs[0].Label != "r/programming" {
		t.Fatalf("Suggest(prog) = %+v err=%v", sugs, err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(userAboutHits) == 0 || len(userSubHits) == 0 || len(searchQueries) == 0 || len(suggestQueries) == 0 {
		t.Fatalf("missing mock hits: userAbout=%v userSub=%v search=%v suggest=%v",
			userAboutHits, userSubHits, searchQueries, suggestQueries)
	}
}
