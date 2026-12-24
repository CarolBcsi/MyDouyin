package core

import (
	"context"
	"net/http"
	"testing"

	"douyin/internal/plugin"
)

type fakeFeedInstance struct {
	fakeDongpianInstance
	cards   []plugin.CatalogCard
	detail  plugin.WorkDetail
	chapter plugin.ChapterContent
}

func (f *fakeFeedInstance) BrowseCatalog(_ context.Context, _ plugin.BrowseQuery) (plugin.BrowsePage, error) {
	return plugin.BrowsePage{Cards: f.cards, Page: 1, HasMore: false}, nil
}

func (f *fakeFeedInstance) Detail(_ context.Context, _ string) (plugin.WorkDetail, error) {
	return f.detail, nil
}

func (f *fakeFeedInstance) AllEpisodes(_ context.Context, _ string) ([]plugin.EpisodeItem, error) {
	return []plugin.EpisodeItem{
		{ID: "answer:101", Number: 1, Title: "我滴谱面完成啦 · 288 赞同", Token: "answer:101"},
		{ID: "answer:102", Number: 2, Title: "知乎用户 · 12 赞同", Token: "answer:102"},
	}, nil
}

func (f *fakeFeedInstance) ReadChapter(_ context.Context, _, _ string) (plugin.ChapterContent, error) {
	return f.chapter, nil
}

func (f *fakeFeedInstance) SaveChapterProgress(_ context.Context, _ plugin.ChapterProgress) error {
	return nil
}

func feedManifest() plugin.Manifest {
	return plugin.Manifest{
		ID:           "zhihu_feed_test",
		Name:         "MyZhihuTest",
		Label:        "知乎测试",
		Group:        plugin.GroupReadListen,
		AccentColor:  "#1772F6",
		Layout:       plugin.LayoutFeed,
		Capabilities: []string{plugin.CapHome, plugin.CapCatalog, plugin.CapDetail, plugin.CapReader, plugin.CapComments, plugin.CapInteract},
		Channels: []plugin.ChannelSpec{
			{ID: "follow", Title: "关注", Kind: "grid"},
			{ID: "recommend", Title: "推荐", Kind: "grid"},
			{ID: "hot", Title: "热榜", Kind: "grid"},
		},
	}
}

func TestPluginFeedLayoutMapsCardMetadataAndEmptyCovers(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{EnableRemoteWeb: true})
	fake := &fakeFeedInstance{
		cards: []plugin.CatalogCard{
			{
				ID:          "answer:101",
				WorkID:      "question:900",
				Title:       "如何评价 Deepseek V4.1-Flash-1214?",
				ContentKind: "answer",
				Area:        "我滴谱面完成啦 回答了问题 · 2 小时前",
				Description: "我在阿里 ATH 事业部，AI 部门的数据分析师，因为日常拉满在用的，说一下感受吧",
				Remarks:     "我滴谱面完成啦 · 288 赞同",
				Actors:      []string{"我滴谱面完成啦"},
				Directors:   []string{"阿里巴巴数据分析师"},
				AvatarURL:   "https://picx.zhimg.com/v2-avatar.jpg",
				AuthorID:    "analyst-token",
				AuthorToken: "analyst-token",
				HeatValue:   288,
				Score:       "52",
				Social:      &plugin.NoteSocial{Likes: 288, Collects: 98, Comments: 52},
			},
			{
				ID:          "answer:202",
				WorkID:      "question:901",
				Title:       "网红都那么美，为什么当不了明星?",
				ContentKind: "answer",
				PosterURL:   "https://picx.zhimg.com/v2-photo.jpg",
				Description: "[图片]学校里边 120 块钱一天的模特",
				Remarks:     "天天开心 · 3037 赞同",
				Actors:      []string{"天天开心"},
				AvatarURL:   "https://picx.zhimg.com/v2-avatar2.jpg",
				HeatValue:   3037,
				Score:       "211",
				Social:      &plugin.NoteSocial{Likes: 3037, Collects: 622, Comments: 211},
			},
			{
				ID:          "question:303",
				WorkID:      "question:303",
				Title:       "《沙丘 3》宣布相关活动调整，具体是什么情况?",
				ContentKind: "question",
				Remarks:     "1200 万热度 · 1524 回答",
				Description: "最新电影动态汇总",
				Score:       "1524",
			},
		},
		detail: plugin.WorkDetail{
			Card: plugin.CatalogCard{
				ID:          "question:900",
				WorkID:      "question:900",
				Title:       "如何评价 Deepseek V4.1-Flash-1214?",
				ContentKind: "question",
				Remarks:     "1524 个回答",
			},
			Description:         "问题补充说明",
			CurrentEpisodeCount: 2,
			TotalEpisodeCount:   1524,
			EpisodeProgressText: "关注者 3,988 · 被浏览 120,000",
		},
		chapter: plugin.ChapterContent{
			BookID:     "question:900",
			ItemID:     "answer:101",
			Title:      "我滴谱面完成啦 · 288 赞同",
			Paragraphs: []string{"第一段正文内容。", "", "第二段正文内容。"},
			Images: []plugin.ChapterImage{
				{Index: 1, URL: "https://picx.zhimg.com/v2-inline.jpg", Ratio: 0.75},
			},
			Index:  0,
			Total:  2,
			NextID: "answer:102",
		},
	}
	c.Plugins().RegisterCustom(feedManifest(), func(m plugin.Manifest, cfg plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		fake.M, fake.Hist, fake.cfg = m, h, cfg
		return fake, nil
	})
	const mode = Mode("zhihu_feed_test")

	var page FeedPage
	if st := call(t, c, "GET", "/api/v1/modes/zhihu_feed_test/feed?channel=recommend", nil, &page); st != http.StatusOK {
		t.Fatalf("feed status = %d", st)
	}
	if page.Hero != nil {
		t.Fatalf("feed layout should not inject a hero banner, got %+v", page.Hero)
	}
	if len(page.Items) != 3 {
		t.Fatalf("len(items) = %d, want 3", len(page.Items))
	}

	textOnly := page.Items[0]
	if textOnly.Cover != "" {
		t.Fatalf("text-only answer Cover = %q, want empty", textOnly.Cover)
	}
	if textOnly.Author != "我滴谱面完成啦" {
		t.Fatalf("Author = %q, want author name (not headline)", textOnly.Author)
	}
	if got := textOnly.Extra["authorHeadline"]; got != "阿里巴巴数据分析师" {
		t.Fatalf("authorHeadline = %v, want 阿里巴巴数据分析师", got)
	}
	if got := textOnly.Extra["excerpt"]; got != "我在阿里 ATH 事业部，AI 部门的数据分析师，因为日常拉满在用的，说一下感受吧" {
		t.Fatalf("excerpt = %v", got)
	}
	if got := textOnly.Extra["moment"]; got != "我滴谱面完成啦 回答了问题 · 2 小时前" {
		t.Fatalf("moment = %v", got)
	}
	if got := textOnly.Extra["likeCount"]; got != float64(288) {
		t.Fatalf("likeCount = %#v, want 288", got)
	}
	if got := textOnly.Extra["upvoteCount"]; got != float64(288) {
		t.Fatalf("upvoteCount = %#v, want 288", got)
	}
	if got := textOnly.Extra["collectCount"]; got != float64(98) {
		t.Fatalf("collectCount = %#v, want 98", got)
	}
	if got := textOnly.Extra["commentCount"]; got != float64(52) {
		t.Fatalf("commentCount = %#v, want 52", got)
	}
	wantProxied(t, "authorAvatar", pluginExtraString(textOnly.Extra, "authorAvatar"), "https://picx.zhimg.com/v2-avatar.jpg", mode)

	withImage := page.Items[1]
	wantProxied(t, "withImage.Cover", withImage.Cover, "https://picx.zhimg.com/v2-photo.jpg", mode)

	hotQ := page.Items[2]
	if hotQ.Cover != "" {
		t.Fatalf("question without thumbnail Cover = %q, want empty", hotQ.Cover)
	}
	if got := hotQ.Extra["answerCount"]; got != float64(1524) {
		t.Fatalf("question answerCount = %#v, want 1524", got)
	}
	if _, hasComment := hotQ.Extra["commentCount"]; hasComment {
		t.Fatalf("question card should not mislabel answerCount as commentCount: %#v", hotQ.Extra)
	}

	var det Detail
	if st := call(t, c, "GET", "/api/v1/modes/zhihu_feed_test/detail?id=question:900", nil, &det); st != http.StatusOK {
		t.Fatalf("detail status = %d", st)
	}
	if got := det.Card.Extra["answerCount"]; got != float64(1524) {
		t.Fatalf("detail answerCount = %#v, want 1524", got)
	}
	if got := det.Card.Extra["progressText"]; got != "关注者 3,988 · 被浏览 120,000" {
		t.Fatalf("detail progressText = %#v", got)
	}

	var ch ReadChapter
	if st := call(t, c, "GET", "/api/v1/modes/zhihu_feed_test/chapter?book=question:900&item=answer:101", nil, &ch); st != http.StatusOK {
		t.Fatalf("chapter status = %d", st)
	}
	if len(ch.Images) != 1 || ch.Images[0].Index != 1 {
		t.Fatalf("chapter images = %+v, want 1 image at index 1", ch.Images)
	}
	wantProxied(t, "chapter.Images[0].URL", ch.Images[0].URL, "https://picx.zhimg.com/v2-inline.jpg", mode)
}

func TestPluginFeedAnswerDetailForwardsQuestionMetadataAndImages(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{EnableRemoteWeb: true})
	fake := &fakeFeedInstance{
		detail: plugin.WorkDetail{
			Card: plugin.CatalogCard{
				ID:          "answer:101",
				WorkID:      "question:900",
				Title:       "如何看待大模型移动端交互？",
				ContentKind: "answer",
				Actors:      []string{"答主甲"},
				Genres:      []string{"人工智能", "移动开发"},
			},
			Description:         "单条回答摘要",
			QuestionDesc:        "随着端侧与云端模型提速，手机端阅读体验该如何重新设计？",
			QuestionImages:      []plugin.GalleryImage{{URL: "https://picx.zhimg.com/v2-q-desc.jpg"}},
			FollowerCount:       3988,
			CurrentEpisodeCount: 1,
			TotalEpisodeCount:   1524,
			EpisodeProgressText: "关注者 3,988 · 被浏览 120,000",
			Social:              &plugin.NoteSocial{Likes: 288, Comments: 52},
		},
	}
	c.Plugins().RegisterCustom(feedManifest(), func(m plugin.Manifest, cfg plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		fake.M, fake.Hist, fake.cfg = m, h, cfg
		return fake, nil
	})
	const mode = Mode("zhihu_feed_test")

	var det Detail
	if st := call(t, c, "GET", "/api/v1/modes/zhihu_feed_test/detail?id=answer:101", nil, &det); st != http.StatusOK {
		t.Fatalf("detail status = %d", st)
	}
	if det.PostBody != nil {
		t.Fatalf("answer detail should not synthesize gallery PostBody from questionImages")
	}
	if got := det.Card.Extra["answerCount"]; got != float64(1524) {
		t.Fatalf("answer detail answerCount = %#v, want 1524", got)
	}
	if got := det.Card.Extra["followerCount"]; got != float64(3988) {
		t.Fatalf("answer detail followerCount = %#v, want 3988", got)
	}
	if got := det.Card.Extra["progressText"]; got != "关注者 3,988 · 被浏览 120,000" {
		t.Fatalf("answer detail progressText = %#v", got)
	}
	if got := det.Card.Extra["questionDesc"]; got != "随着端侧与云端模型提速，手机端阅读体验该如何重新设计？" {
		t.Fatalf("answer detail questionDesc = %#v", got)
	}
	imgs, ok := det.Card.Extra["questionImages"].([]any)
	if !ok || len(imgs) != 1 {
		t.Fatalf("answer detail questionImages = %#v, want 1 URL", det.Card.Extra["questionImages"])
	}
	wantProxied(t, "questionImages[0]", imgs[0].(string), "https://picx.zhimg.com/v2-q-desc.jpg", mode)
}
