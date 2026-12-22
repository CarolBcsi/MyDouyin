package core

import (
	"context"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

func (p *pluginMode) radioLibrary(ctx context.Context) (FeedPage, error) {
	recent, err := p.Recent(ctx)
	if err != nil {
		return FeedPage{}, err
	}
	var page FeedPage
	add := func(id, title string, items []hub.Item) {
		shelf := Shelf{ID: id, Title: title, Aspect: Aspect1x1}
		for _, it := range items {
			if it.Source == hubSource(p.mode) {
				shelf.Items = append(shelf.Items, p.catalogCard(plugin.CatalogCard{
					ID: it.ID, Title: it.Title, PosterURL: it.Cover, ContentKind: "radio", Remarks: it.Author,
				}))
			}
		}
		if len(shelf.Items) > 0 {
			page.Shelves = append(page.Shelves, shelf)
		}
	}
	history := hub.Merge(p.e.hub.Recent(0), recent)
	add("history", "收听历史", p.e.hub.Visible(history))
	add("bookmarks", "本地收藏", p.e.hub.Bookmarks())
	return page, nil
}

func (p *pluginMode) collectStation(id string, on bool) (PlayActions, error) {
	if id == "" {
		return PlayActions{}, errBadRequest("缺少电台 ID")
	}
	src := hubSource(p.mode)
	if on {
		p.mu.Lock()
		meta, ok := p.activePlays[id]
		p.mu.Unlock()
		if !ok {
			return PlayActions{}, errNotFound("请先播放电台")
		}
		p.e.hub.SaveBookmark(hub.Item{
			Source: src, ID: id, Title: meta.title, Cover: meta.posterURL, Author: meta.remarks,
			ContentKind: "radio", Live: true,
		})
	} else {
		p.e.hub.RemoveBookmark(src, id)
	}
	if err := p.e.hub.Flush(); err != nil {
		return PlayActions{}, err
	}
	return PlayActions{CanCollect: true, Collected: on}, nil
}
