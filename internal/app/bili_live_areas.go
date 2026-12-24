package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
)

// biliLiveNav is the area the 直播 lobby lists, by Bilibili's own tree.
type biliLiveNav struct {
	groups      []bili.LiveAreaGroup
	loading     bool
	group, area int64 // 0: 推荐, and all of the group
	pinned      int64 // the area picked out of sight of the strip, shown first in it
	expanded    bool  // the group's areas are all laid out
	query       string
}

// biliLoadLiveAreas fetches the area tree once; a failed fetch is tried again
// with the lobby's next load.
func (a *app) biliLoadLiveAreas() {
	b := a.bili
	nav := &b.liveNav
	if nav.groups != nil || nav.loading {
		return
	}
	nav.loading = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
		groups, err := b.svc.LiveAreas(ctx)
		cancel()
		a.post(func() {
			nav.loading = false
			if err == nil {
				nav.groups = groups
			}
		})
	}()
}

func (a *app) biliSelectLiveArea(group, area int64, pin bool) {
	nav := &a.bili.liveNav
	if pin {
		nav.pinned = area
	} else if group != nav.group {
		nav.pinned = 0
	}
	nav.group, nav.area, nav.query, nav.expanded = group, area, "", false
	a.biliLoadLiveLobby(true)
}

func (a *app) biliLiveAreaBar(c *ui.Context, b *biliApp, inset float32) {
	nav := &b.liveNav
	if len(nav.groups) == 0 {
		return
	}
	ui.Row(c.Key("bili-live-nav")).Padding(0, inset+barGutter, 0, inset).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.ScrollHorizontal(c.Key("bili-live-groups")).Grow(1).MinWidth(0).Height(40 + barGutter).PaddingBottom(barGutter).Gap(8).AlignItems(ui.Center).Children(func() {
			if a.biliPill(c, "bili-live-rec", "推荐", nav.group == 0) {
				a.biliSelectLiveArea(0, 0, false)
			}
			for _, g := range nav.groups {
				if a.biliPill(c, fmt.Sprintf("bili-live-group:%d", g.ID), g.Name, nav.group == g.ID) {
					a.biliSelectLiveArea(g.ID, 0, false)
				}
			}
		})
		liveAreaSearch(c, "bili-live", &nav.query)
	})

	// Searching spans all groups.
	query := strings.ToLower(strings.TrimSpace(nav.query))
	type match struct {
		group int64
		area  bili.LiveArea
	}
	var matches []match
	for _, g := range nav.groups {
		if query == "" && g.ID != nav.group {
			continue
		}
		for _, area := range g.Areas {
			if query != "" && !strings.Contains(strings.ToLower(area.Name), query) {
				continue
			}
			m := match{g.ID, area}
			if query == "" && !nav.expanded && area.ID == nav.pinned {
				matches = append([]match{m}, matches...)
			} else {
				matches = append(matches, m)
			}
		}
	}
	if query == "" && len(matches) == 0 {
		return
	}
	pills := func() {
		if query == "" && a.biliPill(c, "bili-live-area:0", "全部", nav.area == 0) {
			a.biliSelectLiveArea(nav.group, 0, false)
		}
		if len(matches) == 0 {
			ui.Text(c, tl("未找到匹配的分区")).FontSize(13).TextColor(pal.muted)
		}
		for _, m := range matches {
			if a.biliPill(c, fmt.Sprintf("bili-live-area:%d", m.area.ID), m.area.Name, nav.area == m.area.ID) {
				a.biliSelectLiveArea(m.group, m.area.ID, query != "" || nav.expanded)
			}
		}
	}
	ui.Row(c.Key("bili-live-areas")).Padding(0, inset+barGutter, 6, inset).Gap(12).AlignItems(ui.Start).Children(func() {
		if nav.expanded || query != "" {
			ui.Scroll(c.Key("bili-live-areas-all")).Grow(1).MinWidth(0).MaxHeight(224).Children(func() {
				ui.Row(c).Wrap().Gap(8).PaddingRight(barGutter).Children(pills)
			})
		} else {
			ui.ScrollHorizontal(c.Key("bili-live-areas-strip")).Grow(1).MinWidth(0).Height(30 + barGutter).PaddingBottom(barGutter).Gap(8).AlignItems(ui.Center).Children(pills)
		}
		if query == "" && len(matches) > 12 && a.biliPill(c, "bili-live-areas-more", onOff(nav.expanded, "收起 ▴", "更多 ▾"), nav.expanded) {
			nav.expanded = !nav.expanded
		}
	})
}
