package core

import (
	"context"
	"net/http"
	"testing"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

// videoTabNotes is MyXHS as a visitor sees it (#1100): the site's video feed
// (shortDramaFeed) comes back empty, while browseCatalog for the 视频 channel
// answers with the notes of 推荐, photo notes among them.
type videoTabNotes struct {
	socialNotes
	shortCalls int
}

func (f *videoTabNotes) ShortDramaFeed(context.Context, string, string, int) (plugin.ShortDramaFeed, error) {
	f.mu.Lock()
	f.shortCalls++
	f.mu.Unlock()
	return plugin.ShortDramaFeed{}, nil
}

func (f *videoTabNotes) BrowseCatalog(_ context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	f.mu.Lock()
	f.browseQueries = append(f.browseQueries, q)
	f.mu.Unlock()
	return plugin.BrowsePage{
		Cards: []plugin.CatalogCard{
			{ID: "n1", Title: "春日穿搭", ContentKind: plugin.ContentKindGallery, PosterURL: "https://cdn.example/n1.jpg"},
			{ID: "v1", Title: "跳舞", ContentKind: "video", PosterURL: "https://cdn.example/v1.jpg"},
		},
		Page: q.Page, HasMore: true,
	}, nil
}

func TestWaterfallVideoChannelListsTheCatalogsVideos(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{EnableRemoteWeb: true})
	fake := &videoTabNotes{}
	m := notesManifest()
	m.Channels = append(m.Channels, plugin.ChannelSpec{ID: "video", Title: "视频", Kind: "short_feed"})
	t.Cleanup(func() { hub.UnregisterSource(hub.Source(m.ID)) })
	c.Plugins().RegisterCustom(m, func(m plugin.Manifest, cfg plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		fake.M, fake.Hist, fake.cfg = m, h, cfg
		return fake, nil
	})

	var page FeedPage
	if st := call(t, c, "GET", "/api/v1/modes/notes_test/feed?channel=video", nil, &page); st != http.StatusOK {
		t.Fatalf("video channel status = %d", st)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "v1" {
		t.Fatalf("video channel items = %+v, want the video note alone", page.Items)
	}
	if it := page.Items[0]; !it.IsVertical || it.Aspect != Aspect9x16 {
		t.Fatalf("video card = %+v, want a vertical swipe card", it)
	}
	if !page.HasMore || page.NextCursor != "2" {
		t.Fatalf("video channel paging = %q/%v", page.NextCursor, page.HasMore)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.shortCalls != 0 || len(fake.browseQueries) != 1 || fake.browseQueries[0].Kind != "video" {
		t.Fatalf("short calls = %d, browse queries = %+v; want one browseCatalog for kind video", fake.shortCalls, fake.browseQueries)
	}
}
