package core

import (
	"context"
	"net/http"
	"testing"

	"douyin/internal/plugin"
)

type fakeTimelineInstance struct {
	fakeDongpianInstance
	cards  []plugin.CatalogCard
	detail plugin.WorkDetail
}

func (f *fakeTimelineInstance) BrowseCatalog(_ context.Context, _ plugin.BrowseQuery) (plugin.BrowsePage, error) {
	return plugin.BrowsePage{Cards: f.cards, Page: 1, HasMore: false}, nil
}

func (f *fakeTimelineInstance) Detail(_ context.Context, _ string) (plugin.WorkDetail, error) {
	return f.detail, nil
}

func (f *fakeTimelineInstance) AllEpisodes(_ context.Context, _ string) ([]plugin.EpisodeItem, error) {
	return nil, nil
}

func timelineManifest() plugin.Manifest {
	return plugin.Manifest{
		ID:           "twitter_timeline_test",
		Name:         "MyTwitterTest",
		Label:        "推特测试",
		Group:        plugin.GroupVideoCommunity,
		AccentColor:  "#1D9BF0",
		Layout:       plugin.LayoutTimeline,
		Capabilities: []string{plugin.CapHome, plugin.CapCatalog, plugin.CapDetail, plugin.CapSearch, plugin.CapComments, plugin.CapCommentPost, plugin.CapInteract},
		Channels: []plugin.ChannelSpec{
			{
				ID:    "home",
				Title: "主页",
				Kind:  "grid",
				Filters: []plugin.FilterGroup{{
					Key:   "category",
					Label: "频道",
					Options: []plugin.FilterOption{
						{Value: "home", Label: "为你推荐"},
						{Value: "following", Label: "正在关注"},
					},
				}},
			},
			{ID: "video", Title: "视频", Kind: "short_feed"},
		},
	}
}

func TestPluginTimelineLayoutForwardsRichTweetFieldsAndNoHero(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{EnableRemoteWeb: true})
	fake := &fakeTimelineInstance{
		cards: []plugin.CatalogCard{
			{
				ID:                 "tweet-101",
				WorkID:             "tweet-101",
				Title:              "Mika 最新版本已经支持 ChatGPT 的 SkyDive 了",
				ContentKind:        "gallery",
				Actors:             []string{"王赞"},
				Description:        "Mika 最新版本已经支持 ChatGPT 的 SkyDive 了，和在电脑上完全一致的体验，but for phone。\n\nMika: github.com/wangzan101/mika",
				AvatarURL:          "https://pbs.twimg.com/profile_images/wangzan.jpg",
				AuthorID:           "wangzan101",
				AuthorToken:        "9001",
				AuthorHandle:       "@wangzan101",
				AuthorVerified:     "blue",
				AuthorAvatarSquare: false,
				RepostedBy:         "OpenAI",
				Pinned:             true,
				TimeText:           "38 分钟前",
				PosterURL:          "https://pbs.twimg.com/media/mika1.jpg",
				PosterAspect:       0.75,
				Playable:           true,
				Media: []plugin.GalleryImage{
					{URL: "https://pbs.twimg.com/media/mika1.jpg", Width: 900, Height: 1200},
					{URL: "https://pbs.twimg.com/media/mika2.jpg", Width: 900, Height: 1200},
				},
				LinkCard: &plugin.LinkCard{
					Kind:        "link",
					URL:         "https://xiaohu.ai/p/intelligent-ui",
					Domain:      "xiaohu.ai",
					Title:       "ChatGPT Intelligent UI 怎么造",
					Description: "Markdown + JSX 方案详解",
					ImageURL:    "https://pbs.twimg.com/card_img/xiaohu.jpg",
					ImageAspect: 1.91,
				},
				Quoted: &plugin.QuotedPost{
					ID:                 "tweet-quoted-99",
					AuthorID:           "wangzan101",
					AuthorToken:        "9001",
					AuthorName:         "王赞",
					AuthorHandle:       "@wangzan101",
					AuthorAvatar:       "https://pbs.twimg.com/profile_images/wangzan.jpg",
					AuthorVerified:     "blue",
					AuthorAvatarSquare: true,
					TimeText:           "5 天前",
					Text:               "几乎所有的 Agent 都在做这件事",
					PosterURL:          "https://pbs.twimg.com/media/quoted.jpg",
					Playable:           false,
				},
				Translation: &plugin.PostTranslation{
					Text:       "Mika latest version now supports ChatGPT SkyDive.",
					SourceLang: "zh",
					Provider:   "Grok",
				},
				Translatable: true,
				Social: &plugin.NoteSocial{
					Likes:     97,
					Comments:  6,
					Shares:    19,
					Views:     10420,
					Collects:  14,
					Liked:     true,
					Collected: true,
					Reposted:  true,
				},
			},
			{
				ID:           "tweet-text-only",
				WorkID:       "tweet-text-only",
				Title:        "纯文字推文没有媒体图",
				ContentKind:  "gallery",
				Actors:       []string{"JetSquirrel"},
				Description:  "DuckLocal 开源近 3 个月，终于收获了第 1000 GitHub Star!",
				AuthorID:     "JetSquirrel2048",
				AuthorHandle: "@JetSquirrel2048",
				TimeText:     "11 小时前",
			},
		},
		detail: plugin.WorkDetail{
			Card: plugin.CatalogCard{
				ID:             "tweet-101",
				WorkID:         "tweet-101",
				Title:          "Mika 最新版本已经支持 ChatGPT 的 SkyDive 了",
				ContentKind:    "gallery",
				Actors:         []string{"王赞"},
				Description:    "Mika 最新版本已经支持 ChatGPT 的 SkyDive 了",
				AvatarURL:      "https://pbs.twimg.com/profile_images/wangzan.jpg",
				AuthorID:       "wangzan101",
				AuthorHandle:   "@wangzan101",
				AuthorVerified: "blue",
				TimeText:       "38 分钟前",
			},
			Description: "Mika 最新版本已经支持 ChatGPT 的 SkyDive 了（完整详情正文）",
			Images: []plugin.GalleryImage{
				{URL: "https://pbs.twimg.com/media/mika-full.jpg", Width: 1200, Height: 1600},
			},
			Social: &plugin.NoteSocial{
				AuthorID:     "wangzan101",
				AuthorName:   "王赞",
				AuthorHandle: "@wangzan101",
				Likes:        102,
				Comments:     7,
				Shares:       20,
				Views:        12000,
				Collects:     15,
				Liked:        true,
				Collected:    false,
				Reposted:     true,
				Following:    true,
			},
		},
	}

	c.Plugins().RegisterCustom(timelineManifest(), func(m plugin.Manifest, cfg plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		fake.M, fake.Hist, fake.cfg = m, h, cfg
		return fake, nil
	})
	const mode = Mode("twitter_timeline_test")

	var page FeedPage
	if st := call(t, c, "GET", "/api/v1/modes/twitter_timeline_test/feed?channel=home", nil, &page); st != http.StatusOK {
		t.Fatalf("feed status = %d", st)
	}
	if page.Hero != nil {
		t.Fatalf("timeline layout must not synthesize a hero banner, got %+v", page.Hero)
	}
	if len(page.Items) != 2 {
		t.Fatalf("len(items) = %d, want 2", len(page.Items))
	}

	rich := page.Items[0]
	if rich.Extra["authorHandle"] != "@wangzan101" {
		t.Fatalf("authorHandle = %#v, want @wangzan101", rich.Extra["authorHandle"])
	}
	if rich.Extra["authorVerified"] != "blue" {
		t.Fatalf("authorVerified = %#v, want blue", rich.Extra["authorVerified"])
	}
	if rich.Extra["repostedBy"] != "OpenAI" {
		t.Fatalf("repostedBy = %#v, want OpenAI", rich.Extra["repostedBy"])
	}
	if rich.Extra["pinned"] != true {
		t.Fatalf("pinned = %#v, want true", rich.Extra["pinned"])
	}
	if rich.Extra["pubTime"] != "38 分钟前" {
		t.Fatalf("pubTime = %#v", rich.Extra["pubTime"])
	}
	if rich.Extra["fullText"] == nil || rich.Extra["fullText"] == "" {
		t.Fatalf("missing fullText: %#v", rich.Extra)
	}
	if rich.Extra["playable"] != true {
		t.Fatalf("playable = %#v, want true", rich.Extra["playable"])
	}
	if rich.Extra["likeCount"] != float64(97) || rich.Extra["commentCount"] != float64(6) || rich.Extra["repostCount"] != float64(19) || rich.Extra["viewCount"] != float64(10420) || rich.Extra["collectCount"] != float64(14) {
		t.Fatalf("engagement counts mismatch: %#v", rich.Extra)
	}
	if rich.Extra["liked"] != true || rich.Extra["collected"] != true || rich.Extra["reposted"] != true {
		t.Fatalf("interaction flags mismatch: %#v", rich.Extra)
	}

	mediaSlice, ok := rich.Extra["media"].([]any)
	if !ok || len(mediaSlice) != 2 {
		t.Fatalf("media = %#v, want 2 items", rich.Extra["media"])
	}
	firstMedia, _ := mediaSlice[0].(map[string]any)
	wantProxied(t, "media[0].url", firstMedia["url"].(string), "https://pbs.twimg.com/media/mika1.jpg", mode)

	linkCard, ok := rich.Extra["linkCard"].(map[string]any)
	if !ok || linkCard["domain"] != "xiaohu.ai" || linkCard["title"] != "ChatGPT Intelligent UI 怎么造" {
		t.Fatalf("linkCard = %#v", rich.Extra["linkCard"])
	}
	wantProxied(t, "linkCard.thumbUrl", linkCard["thumbUrl"].(string), "https://pbs.twimg.com/card_img/xiaohu.jpg", mode)

	quoted, ok := rich.Extra["quoted"].(map[string]any)
	if !ok || quoted["id"] != "tweet-quoted-99" || quoted["authorHandle"] != "@wangzan101" || quoted["authorAvatarSquare"] != true {
		t.Fatalf("quoted = %#v", rich.Extra["quoted"])
	}
	wantProxied(t, "quoted.authorAvatar", quoted["authorAvatar"].(string), "https://pbs.twimg.com/profile_images/wangzan.jpg", mode)
	wantProxied(t, "quoted.posterUrl", quoted["posterUrl"].(string), "https://pbs.twimg.com/media/quoted.jpg", mode)

	trans, ok := rich.Extra["translation"].(map[string]any)
	if !ok || trans["provider"] != "Grok" || trans["sourceLang"] != "zh" {
		t.Fatalf("translation = %#v", rich.Extra["translation"])
	}

	textOnly := page.Items[1]
	if textOnly.Cover != "" {
		t.Fatalf("text-only tweet Cover = %q, want empty", textOnly.Cover)
	}
	if _, hasMedia := textOnly.Extra["media"]; hasMedia {
		t.Fatalf("text-only tweet should not carry media: %#v", textOnly.Extra["media"])
	}

	var det Detail
	if st := call(t, c, "GET", "/api/v1/modes/twitter_timeline_test/detail?id=tweet-101", nil, &det); st != http.StatusOK {
		t.Fatalf("detail status = %d", st)
	}
	if det.Card.Extra["fullText"] != "Mika 最新版本已经支持 ChatGPT 的 SkyDive 了（完整详情正文）" {
		t.Fatalf("detail fullText = %#v", det.Card.Extra["fullText"])
	}
	if det.Card.Extra["viewCount"] != float64(12000) || det.Card.Extra["repostCount"] != float64(20) || det.Card.Extra["reposted"] != true {
		t.Fatalf("detail social extras = %#v", det.Card.Extra)
	}
	detMedia, ok := det.Card.Extra["media"].([]any)
	if !ok || len(detMedia) != 1 {
		t.Fatalf("detail media = %#v, want 1 full-res photo", det.Card.Extra["media"])
	}
	firstDetMedia, _ := detMedia[0].(map[string]any)
	wantProxied(t, "detail.media[0].url", firstDetMedia["url"].(string), "https://pbs.twimg.com/media/mika-full.jpg", mode)
}
