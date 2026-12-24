package core

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

// tocReader is a reader plugin as MyWXRead answers (#1104): its chapters are
// known by their chapterUid, and a picture stands in an empty paragraph.
type tocReader struct {
	fakeDongpianInstance
	asked []string
	saved []plugin.ChapterProgress // the site's record of the book
}

func (f *tocReader) Detail(_ context.Context, id string) (plugin.WorkDetail, error) {
	return plugin.WorkDetail{Card: plugin.CatalogCard{ID: id, Title: "漫画书"}}, nil
}

func (f *tocReader) AllEpisodes(_ context.Context, id string) ([]plugin.EpisodeItem, error) {
	return []plugin.EpisodeItem{
		{ID: "101", Number: 1, Title: "第一章", Token: id + ":101"},
		{ID: "102", Number: 2, Title: "第二章", Token: id + ":102"},
	}, nil
}

func (f *tocReader) ReadChapter(_ context.Context, bookID, itemID string) (plugin.ChapterContent, error) {
	f.mu.Lock()
	f.asked = append(f.asked, itemID)
	f.mu.Unlock()
	if itemID != "101" && itemID != "102" {
		return plugin.ChapterContent{}, errors.New("目录里没有这一章")
	}
	para := 0
	if n := len(f.saved); n > 0 && f.saved[n-1].ItemID == itemID {
		para = f.saved[n-1].Paragraph
	}
	return plugin.ChapterContent{
		BookID: bookID, ItemID: itemID, Title: "第二章", Index: 1, Total: 2, PrevID: "101", Paragraph: para,
		Paragraphs: []string{"", "生￼字", "最后一段"},
		Images: []plugin.ChapterImage{
			{Index: 0, URL: "https://res.weread.qq.com/page1.jpg", Ratio: 1.5},
			{Index: 1, URL: "https://res.weread.qq.com/glyph.png", Inline: true},
		},
	}, nil
}

func (f *tocReader) SaveChapterProgress(_ context.Context, p plugin.ChapterProgress) error {
	f.saved = append(f.saved, p)
	return nil
}

func TestReaderPluginTocJumpAndChapterPictures(t *testing.T) {
	t.Parallel()
	c := startCore(t, Config{EnableRemoteWeb: true})
	fake := &tocReader{}
	m := plugin.Manifest{ID: "reader_test", Label: "测试读书", Group: plugin.GroupReadListen, Capabilities: []string{"detail", "reader"}}
	t.Cleanup(func() { hub.UnregisterSource(hub.Source(m.ID)) })
	c.Plugins().RegisterCustom(m, func(m plugin.Manifest, cfg plugin.RuntimeConfig, h *plugin.HistoryStore) (plugin.Instance, error) {
		fake.M, fake.Hist, fake.cfg = m, h, cfg
		return fake, nil
	})

	var d Detail
	if st := call(t, c, "GET", "/api/v1/modes/reader_test/detail?id=b1", nil, &d); st != http.StatusOK || len(d.Routes) == 0 || len(d.Routes[0].Episodes) != 2 {
		t.Fatalf("detail status=%d routes=%+v", st, d.Routes)
	}
	// The reader's 目录 hands back the episode's id as it got it.
	tocID := d.Routes[0].Episodes[1].ID
	var ch ReadChapter
	if st := call(t, c, "GET", "/api/v1/modes/reader_test/chapter?book=b1&item="+url.QueryEscape(tocID), nil, &ch); st != http.StatusOK {
		t.Fatalf("chapter from toc id %q status = %d (plugin asked %q)", tocID, st, fake.asked)
	}
	if ch.ItemID != "102" || fake.asked[len(fake.asked)-1] != "102" {
		t.Fatalf("chapter = %q, plugin asked %q; want chapter 102", ch.ItemID, fake.asked)
	}
	if len(ch.Images) != 1 || ch.Images[0].Index != 0 || ch.Images[0].Ratio != 1.5 {
		t.Fatalf("images = %+v, want the page picture alone", ch.Images)
	}
	wantProxied(t, "chapter picture", ch.Images[0].URL, "https://res.weread.qq.com/page1.jpg", Mode("reader_test"))
	if ch.Paragraphs[0] != "" || ch.Paragraphs[1] != "生字" {
		t.Fatalf("paragraphs = %q", ch.Paragraphs)
	}

	// A chapter id as the plugin gives it (继续阅读, 下一章) still reads.
	if st := call(t, c, "GET", "/api/v1/modes/reader_test/chapter?book=b1&item=101", nil, &ch); st != http.StatusOK || ch.ItemID != "101" {
		t.Fatalf("plain chapter id status=%d item=%q", st, ch.ItemID)
	}
}
