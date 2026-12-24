package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

type dyLiveNav struct {
	tree  []dy.LiveCategory
	path  []dy.LivePartition // the partition listed, under those holding it; none is 全部
	query string
}

func (a *app) selectLivePartition(path ...dy.LivePartition) {
	a.liveNav.path, a.liveNav.query = path, ""
	var parent, sub dy.LivePartition
	if len(path) > 0 {
		parent = path[0]
	}
	if len(path) > 1 {
		sub = path[len(path)-1]
	}
	a.live.restart = func() dy.Pager[dy.Video] { return a.c.LivePartitionRooms(parent, sub) }
	a.refresh(a.live)
}

// findLivePartitions returns the paths to the partitions named like query,
// one that is in several places once.
func findLivePartitions(tree []dy.LiveCategory, query string) (found [][]dy.LivePartition) {
	seen := map[dy.LivePartition]bool{}
	var walk func(nodes []dy.LiveCategory, under []dy.LivePartition)
	walk = func(nodes []dy.LiveCategory, under []dy.LivePartition) {
		for _, node := range nodes {
			p := node.Partition
			path := append(slices.Clone(under), p)
			if len(under) > 0 && !seen[p] && (strings.Contains(strings.ToLower(p.Title), query) || strings.Contains(strings.ToLower(tl(p.Title)), query)) {
				seen[p] = true
				found = append(found, path)
			}
			walk(node.Children, path)
		}
	}
	walk(tree, nil)
	return found
}

// liveAreaSearch is the field finding a live area by name, beside the areas.
func liveAreaSearch(c *ui.Context, key string, query *string) {
	ui.Row(c.Key(key+"-find")).Width(186).Height(30).MarginBottom(barGutter).Radius(8).Padding(0, 4, 0, 10).Gap(6).
		AlignItems(ui.Center).Background(pal.searchTint).Border(1, pal.searchBorder).Children(func() {
		ui.Icon(c, iconSearch).Size(13, 13).TextColor(pal.faint)
		ui.TextInputBase(c.Key(key+"-query"), query).Grow(1).MinWidth(0).
			Placeholder(tl("搜索直播分区")).FontSize(13).Label(tl("搜索直播分区"))
		if *query != "" && iconButton(c.Key(key+"-clear"), iconClose, 11, pal.muted, "清空").Clicked() {
			*query = ""
		}
	})
}

func (a *app) liveCategoriesRow(c *ui.Context) {
	nav := &a.liveNav
	if nav.tree == nil {
		nav.tree = dy.DefaultLiveCategories()
		if client := a.c; client != nil {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
				defer cancel()
				tree := client.LiveCategories(ctx)
				a.post(func() { nav.tree = tree })
			}()
		}
	}
	path := nav.path
	ui.Row(c.Key("dy-live-nav")).Padding(0, 24).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.ScrollHorizontal(c.Key("dy-live-categories")).Grow(1).MinWidth(0).Height(40 + barGutter).PaddingBottom(barGutter).Gap(8).AlignItems(ui.Center).Children(func() {
			if a.biliPill(c, "dy-live-all", "全部", len(path) == 0) {
				a.selectLivePartition()
			}
			for _, category := range nav.tree {
				p := category.Partition
				if a.biliPill(c, "dy-live-cat-"+p.ID, p.Title, len(path) > 0 && path[0].ID == p.ID) {
					a.selectLivePartition(p)
				}
			}
		})
		liveAreaSearch(c, "dy-live", &nav.query)
	})
	subs := func(level int, children func()) {
		ui.ScrollHorizontal(c.Key(fmt.Sprintf("dy-live-subs-%d", level))).Height(38+barGutter).Padding(0, 24, barGutter, 24).Gap(8).AlignItems(ui.Center).Children(children)
	}

	// Searching spans all categories, so a game can be found from 全部 or 聊天.
	if query := strings.ToLower(strings.TrimSpace(nav.query)); query != "" {
		subs(0, func() {
			found := findLivePartitions(nav.tree, query)
			if len(found) == 0 {
				ui.Text(c, tl("未找到匹配的分区")).FontSize(13).TextColor(pal.muted)
			}
			for _, to := range found {
				p := to[len(to)-1]
				if a.biliPill(c, "dy-live-found-"+p.ID, p.Title, len(path) > 0 && path[len(path)-1] == p) {
					a.selectLivePartition(to...)
				}
			}
		})
		return
	}

	// A row for each level of the partition listed, down to what it holds.
	nodes := nav.tree
	for level := 1; level <= len(path); level++ {
		i := slices.IndexFunc(nodes, func(n dy.LiveCategory) bool { return n.Partition.ID == path[level-1].ID })
		if i < 0 || len(nodes[i].Children) == 0 {
			return
		}
		nodes = nodes[i].Children
		under := path[:level:level]
		subs(level, func() {
			if a.biliPill(c, fmt.Sprintf("dy-live-sub-all-%d", level), "全部", len(path) == level) {
				a.selectLivePartition(under...)
			}
			for _, node := range nodes {
				p := node.Partition
				if a.biliPill(c, fmt.Sprintf("dy-live-sub-%d-%s", level, p.ID), p.Title, len(path) > level && path[level].ID == p.ID) {
					a.selectLivePartition(append(under, p)...)
				}
			}
		})
	}
}
