package app

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

type biliCollectionKey struct {
	id     int64
	season bool
}

type biliMineCollection struct {
	bili.Collection
	kind   string // 合集, 订阅夹 or 系列
	videos *biliVideoList
}

// biliCollections is a row of 合集 and the videos of the one chosen: those
// the account collected, or an uploader's own.
type biliCollections struct {
	items           []biliMineCollection
	active          *biliMineCollection
	loaded, loading bool
	err             string
	gen             int
	videos          func(context.Context, bili.Collection) (bili.Collection, []bili.Video, error)
}

func (col *biliMineCollection) key() biliCollectionKey {
	return biliCollectionKey{col.ID, col.Season}
}

func (col *biliMineCollection) label() string {
	label := tl(col.kind) + " · " + col.Title
	if col.Count > 0 {
		label += fmt.Sprintf(" (%d)", col.Count)
	}
	return label
}

func (a *app) biliLoadMineCollections() {
	cols := &a.bili.mine.collections
	cs, ok := a.bili.svc.(bili.CollectionService)
	if !ok {
		cols.loaded, cols.items = true, nil
		return
	}
	cols.videos = cs.CollectionVideos
	a.biliLoadCollections(cols, "订阅夹", cs.CollectedFolders)
}

func (a *app) biliLoadSpaceCollections(sp *biliSpaceState) {
	cs, ok := a.bili.svc.(bili.SpaceCollectionService)
	if !ok {
		return
	}
	owner := bili.Author{MID: sp.mid, Name: biliFirstNonEmpty(sp.profile.Name, sp.fallbackName)}
	sp.collections.videos = func(ctx context.Context, col bili.Collection) (bili.Collection, []bili.Video, error) {
		col, items, err := cs.SpaceCollectionVideos(ctx, col)
		for i := range items {
			items[i].Owner = owner // the lists leave out whose videos they are
		}
		return col, items, err
	}
	a.biliLoadCollections(&sp.collections, "系列", func(ctx context.Context) ([]bili.Collection, error) {
		return cs.SpaceCollections(ctx, sp.mid)
	})
}

// biliLoadCollections lists into cols what list gives; kind names those that are no 合集.
func (a *app) biliLoadCollections(cols *biliCollections, kind string, list func(context.Context) ([]bili.Collection, error)) {
	if cols.loading {
		return
	}
	b := a.bili
	cols.loading = true
	cols.err = ""
	cols.gen++
	gen := cols.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
		found, err := list(ctx)
		cancel()
		a.post(func() {
			if a.bili != b || cols.gen != gen {
				return
			}
			cols.loading = false
			if err != nil {
				cols.err = err.Error()
				return
			}
			cols.loaded = true
			// Each refresh owns fresh video lists, even when the selection survives.
			cols.items = make([]biliMineCollection, len(found))
			if len(found) == 0 {
				cols.active = nil
				return
			}
			active := &cols.items[0]
			for i, col := range found {
				cols.items[i] = biliMineCollection{Collection: col, kind: onOff(col.Season, "合集", kind)}
				if cols.active != nil && cols.items[i].key() == cols.active.key() {
					active = &cols.items[i]
				}
			}
			a.biliSelectCollection(cols, active)
		})
	}()
}

func (a *app) biliSelectCollection(cols *biliCollections, col *biliMineCollection) {
	b := a.bili
	cols.active = col
	if col.videos != nil && col.videos.err == "" {
		return
	}
	list := &biliVideoList{loading: true}
	col.videos = list
	request, videos := col.Collection, cols.videos
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
		info, items, err := videos(ctx, request)
		cancel()
		a.post(func() {
			if a.bili != b {
				return
			}
			list.loading = false
			if err != nil {
				list.err = err.Error()
				return
			}
			list.items = items
			list.loaded = true
			col.Title = biliFirstNonEmpty(info.Title, col.Title)
			if info.Count > 0 {
				col.Count = info.Count
			}
			if info.Owner.Name != "" {
				col.Owner.Name = info.Owner.Name
			}
			if info.Owner.MID > 0 {
				col.Owner.MID = info.Owner.MID
			}
		})
	}()
}

func (a *app) biliCollectionsBody(c *ui.Context, b *biliApp, cols *biliCollections, empty string, reload func()) {
	winW, _ := a.roomSize(c)
	inset := biliFeedMargin(winW - a.pageLeft())
	if cols.err != "" {
		ui.Column(c).Padding(16, inset).Children(func() {
			a.biliErrorBanner(c, "collections", cols.err, reload)
		})
	}
	if len(cols.items) == 0 {
		if cols.err == "" {
			text := onOff(cols.loading, "载入合集与订阅中…", empty)
			ui.Column(c).Grow(1).Center().Children(func() {
				ui.Text(c, tl(text)).FontSize(12.5).TextColor(pal.faint)
			})
		}
		return
	}

	ui.ScrollHorizontal(c.Key("bili-collections-bar")).Height(40+barGutter).Padding(8, inset+barGutter, barGutter, inset).Gap(8).AlignItems(ui.Center).Children(func() {
		for i := range cols.items {
			col := &cols.items[i]
			if a.biliPill(c, fmt.Sprintf("bcol:%t:%d", col.Season, col.ID), col.label(), cols.active == col) {
				a.biliSelectCollection(cols, col)
			}
		}
	})
	active := cols.active
	col, list := active.Collection, active.videos
	key := fmt.Sprintf("collection:%t:%d", col.Season, col.ID)
	if len(list.items) > 0 {
		a.biliPlaylistActionBarWithExtra(c, key, inset, len(list.items), func(order biliPlayOrder) {
			a.biliOpenCollectionPlaylist(col, list.items, -1, order)
		}, func() {
			if col.Owner.Name != "" && a.biliPill(c, "up:"+key, tl("UP 主")+" · "+col.Owner.Name, false) {
				a.biliOpenSpace(col.Owner.MID, col.Owner.Name, "")
			}
		})
	}
	list.onOpen = func(idx int, _ bili.Video) {
		a.biliOpenCollectionPlaylist(col, list.items, idx, biliPlayOrderSeq)
	}
	a.biliVideoGrid(c, b, key, list, "暂无可播放的视频", nil, func() { a.biliSelectCollection(cols, active) })
}
