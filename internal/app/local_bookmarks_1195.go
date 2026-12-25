package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

func (a *app) isLocalBookmarked(src hub.Source, id string) bool {
	if a.hub == nil || strings.TrimSpace(id) == "" {
		return false
	}
	return a.hub.IsBookmarked(src, id)
}

func (a *app) toggleLocalBookmark(it hub.Item) bool {
	if a.hub == nil || strings.TrimSpace(it.ID) == "" {
		return false
	}
	saved := a.hub.ToggleBookmark(it)
	a.hubRev++
	return saved
}

func (a *app) removeLocalBookmark(it hub.Item) {
	if a.hub == nil || strings.TrimSpace(it.ID) == "" {
		return
	}
	if a.hub.RemoveBookmark(it.Source, it.ID) {
		a.hubRev++
		a.toast = "已取消本地收藏"
	}
}

// toggleDouyinLocalBookmark saves or removes a Douyin/TikTok video in the local
// bookmark store when the user clicks 收藏 without signing into an account.
func (a *app) toggleDouyinLocalBookmark(s *slot) {
	it, ok := a.shortVideoBookmarkItem(s)
	if !ok {
		return
	}
	saved := a.hub.ToggleBookmark(it)
	a.hubRev++
	s.v.Saved = saved
	a.toast = onOff(saved, "未登录账号，已保存到「本地收藏」", "已从「本地收藏」移除")
}

// openHubBookmarks opens the cross-mode Hub dialog directly on 本地收藏.
func (a *app) openHubBookmarks() {
	a.hubCheckpointActive()
	a.hubEnsureBookmarked()
	a.hubUI.open, a.hubUI.mode, a.hubUI.clearAsk = true, hubPanelBookmarks, false
}

// hubEnsureBookmarked ensures image caches exist for sources present in local bookmarks.
func (a *app) hubEnsureBookmarked() {
	if a.hub == nil {
		return
	}
	seen := map[hub.Source]bool{}
	for _, it := range a.hub.Bookmarks() {
		if it.Source != "" {
			seen[it.Source] = true
		}
	}
	for _, src := range a.allHubSources() {
		if seen[src] && src != hub.TikTok {
			a.hubEnsure(src)
		}
	}
}

func (a *app) hubModeSwitcher(c *ui.Context) {
	count := 0
	if a.hub != nil {
		count = a.hub.BookmarkCount()
	}
	ui.Row(c.Key("hub-mode-switch")).Height(30).Padding(2).Gap(2).Radius(9).
		AlignItems(ui.Center).Background(pal.well).Border(1, pal.hairline).Children(func() {
		tab := func(key, label string, badge int, active bool, act func()) {
			b := ui.ButtonBase(c.Key("hub-mode:" + key)).Row().Height(24).PaddingX(10).Gap(4).Radius(7).
				AlignItems(ui.Center).FocusRing(false).Label(tl(label))
			bg, tc := ui.Transparent, pal.muted
			switch {
			case active:
				bg, tc = pal.tabActiveBg, pal.strong
				b.Border(1, pal.tabActiveBd)
			case b.Hovered():
				bg, tc = pal.tabHoverBg, pal.text
			}
			b.Background(bg)
			b.Children(func() {
				ui.Text(c, tl(label)).FontSize(12).FontWeight(onOff(active, 600, 500)).TextColor(tc).SingleLine()
				if badge > 0 {
					rawText(c, fmt.Sprintf("(%d)", badge)).FontSize(11.5).FontWeight(onOff(active, 600, 500)).
						TextColor(onOff(active, pal.accent, pal.faint)).SingleLine()
				}
			})
			if b.Clicked() {
				act()
			}
		}
		tab("history", "观看记录", 0, a.hubUI.mode == hubPanelHistory, func() {
			a.openHubHistory()
		})
		tab("bookmarks", "本地收藏", count, a.hubUI.mode == hubPanelBookmarks, func() {
			a.openHubBookmarks()
		})
	})
}

func bookmarkSearchField(c *ui.Context, query *string) {
	ui.Row(c.Key("bookmark-field")).Width(300).Shrink(1).Height(32).Radius(8).Padding(0, 4, 0, 10).Gap(6).
		AlignItems(ui.Center).Background(pal.searchTint).Border(1, pal.searchBorder).Children(func() {
		ui.Icon(c, iconSearch).Size(13, 13).TextColor(pal.faint)
		in := ui.TextInputBase(c.Key("bookmark-input"), query).Grow(1).MinWidth(0).
			Placeholder(tl("搜索本地收藏…")).FontSize(13).Label(tl("搜索本地收藏"))
		if *query != "" && iconButton(c.Key("bookmark-clear"), iconClose, 12, pal.muted, "清空搜索").Clicked() {
			*query = ""
			in.Focus()
		}
	})
}

func (a *app) hubBookmarksPanel(c *ui.Context, panelW float32, cols int) {
	var all []hub.Item
	if a.hub != nil {
		all = a.hub.Bookmarks()
	}
	u := &a.hubUI

	var folders []hub.Folder
	if a.hub != nil {
		folders = a.hub.Folders()
	}
	inFolder := func(hub.Item) bool { return true }
	if i := slices.IndexFunc(folders, func(f hub.Folder) bool { return f.ID == u.bookmarkFolder }); i >= 0 {
		keys := map[string]bool{}
		for _, key := range folders[i].Items {
			keys[key] = true
		}
		inFolder = func(it hub.Item) bool { return keys[it.Key()] }
	} else {
		u.bookmarkFolder = ""
	}

	ui.Row(c.Key("hub-bookmarks-search")).Padding(0, 16, 6, 20).Gap(6).AlignItems(ui.Center).Children(func() {
		bookmarkSearchField(c, &u.bookmarkQuery)
		ui.Box(c).Grow(1)
		for i, k := range [...]struct{ text, label string }{{"全部类型", "全部类型"}, {"视频", "只看视频"}, {"图文", "只看图文"}} {
			if bookmarkChip(c, "bm-kind:"+k.text, nil, tl(k.text), tl(k.label), u.bookmarkKind == bookmarkKind(i), 0) {
				u.bookmarkKind, u.bookmarkList = bookmarkKind(i), ui.ListState{}
			}
		}
	})
	a.bookmarkFolderBar(c, folders, len(all))

	query := strings.TrimSpace(u.bookmarkQuery)
	words := strings.Fields(strings.ToLower(query))
	matched := make([]hub.Item, 0, len(all))
	counts := map[hub.Source]int{}
	for _, it := range all {
		if !inFolder(it) || !u.bookmarkKind.takes(it) {
			continue
		}
		if len(words) > 0 && !matchesHistory(words, it.Title, it.Author+" "+a.hubSourceLabel(it.Source)) {
			continue
		}
		matched = append(matched, it)
		counts[""]++
		if it.Source != "" {
			counts[it.Source]++
		}
	}

	// Build source list in hub order plus any extra bookmarked source so no item is hidden.
	sources := make([]hub.Source, 0, len(counts))
	known := map[hub.Source]bool{}
	for _, src := range a.allHubSources() {
		if counts[src] > 0 || u.bookmarkFilter == src {
			sources = append(sources, src)
			known[src] = true
		}
	}
	for _, it := range matched {
		if it.Source != "" && !known[it.Source] {
			sources = append(sources, it.Source)
			known[it.Source] = true
		}
	}
	if u.bookmarkFilter != "" && !known[u.bookmarkFilter] {
		sources = append(sources, u.bookmarkFilter)
	}

	ui.ScrollHorizontal(c.Key("hub-bookmark-filters")).Shrink(0).Height(40).Padding(0, 16, 4, 20).Gap(6).AlignItems(ui.Center).Children(func() {
		chip := func(key, label string, on bool, n int, act func()) {
			b := ui.ButtonBase(c.Key("hub-bm-filter:" + key)).Row().Height(28).PaddingX(12).Gap(4).Radius(14).
				AlignItems(ui.Center).FocusRing(false).Label(tl(label))
			bg, tc := ui.Transparent, pal.muted
			switch {
			case on:
				bg, tc = pal.tabActiveBg, pal.text
				b.Border(1, pal.tabActiveBd)
			case b.Hovered():
				bg, tc = pal.tabHoverBg, pal.text
			}
			b.Background(bg)
			b.Children(func() {
				ui.Text(c, tl(label)).FontSize(12.5).FontWeight(onOff(on, 600, 500)).TextColor(tc).SingleLine()
				if n > 0 {
					rawText(c, strconv.Itoa(n)).FontSize(12).FontWeight(onOff(on, 600, 500)).TextColor(onOff(on, pal.accent, pal.faint)).SingleLine()
				}
			})
			if b.Clicked() {
				act()
			}
		}
		chip("all", "全部", u.bookmarkFilter == "", counts[""], func() {
			u.bookmarkFilter = ""
			u.bookmarkList = ui.ListState{}
		})
		for _, src := range sources {
			s := src
			chip(string(s), a.hubSourceLabel(s), u.bookmarkFilter == s, counts[s], func() {
				u.bookmarkFilter = s
				u.bookmarkList = ui.ListState{}
			})
		}
	})

	visible := make([]hub.Item, 0, len(matched))
	for _, it := range matched {
		if u.bookmarkFilter != "" && it.Source != u.bookmarkFilter {
			continue
		}
		visible = append(visible, it)
	}

	if len(visible) == 0 {
		ui.Column(c).Gap(4).Padding(20, 22).Children(func() {
			if query != "" {
				ui.Text(c, tl("没有匹配的本地收藏")).FontSize(14).FontWeight(600).TextColor(pal.muted)
			} else if u.bookmarkKind != bookmarkAllKinds || u.bookmarkFilter != "" {
				ui.Text(c, tl("没有符合筛选的收藏")).FontSize(14).FontWeight(600).TextColor(pal.muted)
			} else if u.bookmarkFolder != "" {
				ui.Text(c, tl("这个收藏夹还没有作品")).FontSize(14).FontWeight(600).TextColor(pal.muted)
				ui.Text(c, tl("在播放页、笔记页或列表里点文件夹图标，选这个收藏夹。")).FontSize(12.5).TextColor(pal.faint)
			} else {
				ui.Text(c, tl("还没有本地收藏")).FontSize(14).FontWeight(600).TextColor(pal.muted)
				ui.Text(c, tl("在任意模式的播放页、笔记页或观看记录里点星标即可本地收藏，无需登录且不会被历史记录覆盖。")).FontSize(12.5).TextColor(pal.faint)
			}
		})
		return
	}

	now := time.Now()
	colW := hubColW(panelW, cols)
	nRows := (len(visible) + cols - 1) / cols
	when := func(it hub.Item) string {
		t := it.SavedAt
		if t.IsZero() {
			t = it.WatchedAt
		}
		return hubWhen(t, now)
	}
	u.bookmarkList.Key = func(row int) any {
		if row >= nRows {
			return "hub-bm-foot"
		}
		return fmt.Sprintf("bm:%d:%s", cols, visible[row*cols].Key())
	}
	remove := a.removeLocalBookmark
	if u.bookmarkFolder != "" {
		remove = a.removeFromBookmarkFolder
	}
	ui.List(c.Key("hub-bookmarks"), &u.bookmarkList, nRows+1, func(row int) {
		if row == nRows {
			ui.Box(c.Key("hub-bm-foot")).Height(14)
			return
		}
		start := row * cols
		line := visible[start:min(start+cols, len(visible))]
		a.hubEntries(c, "hub-bm-line:"+line[0].Key(), line, colW, when, remove)
	}).Grow(1)
}

// localBookmarkPill renders a 1-click 本地收藏 / 已本地收藏 star button for
// players and note detail views.
func (a *app) localBookmarkPill(c *ui.Context, key string, it hub.Item, height float32, darkOverlay bool) bool {
	return a.localBookmarkPillIn(c, key, it, height, darkOverlay, nil)
}

// localBookmarkPillIn is localBookmarkPill in bp's window.
func (a *app) localBookmarkPillIn(c *ui.Context, key string, it hub.Item, height float32, darkOverlay bool, bp *biliPlayer) bool {
	if a.hub == nil || strings.TrimSpace(it.ID) == "" {
		return false
	}
	saved := a.isLocalBookmarked(it.Source, it.ID)
	text := onOff(saved, "已本地收藏", "本地收藏")
	accLabel := onOff(saved, "取消本地收藏", "加入本地收藏")
	btn := ui.ButtonBase(c.Key(key)).Row().Height(height).PaddingX(10).Gap(5).Radius(height / 2).
		AlignItems(ui.Center).FocusRing(false).Label(tl(accLabel))
	switch {
	case darkOverlay && saved:
		btn.Background(starColor.Alpha(0.24)).Border(1, starColor.Alpha(0.62))
	case darkOverlay:
		btn.Background(ui.RGBA(255, 255, 255, onOff(btn.Hovered(), float32(0.24), 0.14))).
			Border(1, ui.RGBA(255, 255, 255, 0.24))
	case saved:
		btn.Background(starColor.Alpha(onOff(btn.Hovered(), float32(0.22), 0.14))).
			Border(1, starColor.Alpha(0.55))
	default:
		btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
	}
	textCol := onOff(darkOverlay, white, pal.text)
	if saved {
		textCol = onOff(darkOverlay, starColor, pal.strong)
	}
	btn.Children(func() {
		ui.Icon(c, onOff(saved, iconStar, iconStarLine)).Size(13.5, 13.5).TextColor(onOff(saved, starColor, textCol))
		ui.Text(c, tl(text)).FontSize(12).FontWeight(onOff(saved, 600, 500)).TextColor(textCol).SingleLine()
	})
	a.bookmarkFolderButton(c, key+"-folder", it, height, darkOverlay, bp)
	if btn.Clicked() {
		a.biliNotify(bp, onOff(a.toggleLocalBookmark(it), "已加入本地收藏", "已取消本地收藏"))
		return true
	}
	return false
}

func pluginPlayerBookmarkItem(p *pluginApp, pl *pluginPlayer) hub.Item {
	if p == nil || pl == nil || strings.TrimSpace(pl.card.ID) == "" {
		return hub.Item{}
	}
	card := pl.detail.Card
	if card.Title == "" {
		card = pl.card
	}
	isLive := pl.isLive()
	title := pluginFirstNonEmpty(card.Title, pl.card.Title, pl.card.ID)
	poster := pluginFirstNonEmpty(pl.detail.Card.PosterURL, pl.card.PosterURL)
	kind := pluginFirstNonEmpty(pl.detail.Card.ContentKind, pl.card.ContentKind)
	author := pluginFirstNonEmpty(pl.detail.EpisodeProgressText, pl.detail.Card.Remarks, pl.card.Remarks, card.Area, pl.card.Area)
	it := hub.Item{
		Source:      p.hubSource(),
		ID:          strings.TrimSpace(pl.card.ID),
		Title:       title,
		Author:      author,
		Cover:       poster,
		ContentKind: kind,
		Live:        isLive,
	}
	if !isLive {
		it.Episode = pl.currentEpisodeNum()
		it.EpisodeTitle = pl.currentEpisodeTitle()
		it.Duration = pl.duration()
		it.Progress = pl.currentPos()
	}
	return it
}

func pluginNoteBookmarkItem(p *pluginApp, card plugin.CatalogCard, detail *plugin.WorkDetail, st *pluginNoteState) hub.Item {
	if p == nil || strings.TrimSpace(card.ID) == "" {
		return hub.Item{}
	}
	title := card.Title
	poster := card.PosterURL
	kind := card.ContentKind
	author := ""
	if len(card.Actors) > 0 {
		author = card.Actors[0]
	}
	if detail != nil {
		title = pluginFirstNonEmpty(detail.Card.Title, title)
		poster = pluginFirstNonEmpty(detail.Card.PosterURL, poster)
		kind = pluginFirstNonEmpty(detail.Card.ContentKind, kind)
		if author == "" && len(detail.Card.Actors) > 0 {
			author = detail.Card.Actors[0]
		}
	}
	if st != nil {
		author = pluginFirstNonEmpty(st.social.AuthorName, author)
	}
	return hub.Item{
		Source:      p.hubSource(),
		ID:          strings.TrimSpace(card.ID),
		Title:       pluginFirstNonEmpty(title, card.ID),
		Author:      author,
		Cover:       poster,
		ContentKind: kind,
	}
}

func (a *app) tvPlayerBookmarkItem(tp *tvPlayer) hub.Item {
	if tp == nil {
		return hub.Item{}
	}
	if tp.live {
		name := strings.TrimSpace(tp.channel.Name)
		if name == "" {
			return hub.Item{}
		}
		id := tvHubEncodeLiveID(tp.channel.Group, name)
		if a.tv != nil {
			a.tv.rememberLiveChannel(id, tp.channel)
		}
		return hub.Item{
			Source: hub.TVBox,
			ID:     id,
			Title:  name,
			Author: tvJoin("直播", tp.channel.Group),
			Cover:  tp.channel.Logo,
			Live:   true,
		}
	}
	if strings.TrimSpace(tp.site.Key) == "" || strings.TrimSpace(tp.vod.ID) == "" {
		return hub.Item{}
	}
	ep, _ := tp.episode()
	epIdx := tp.vodEpisodeIndex()
	epNum := 0
	if epIdx >= 0 {
		epNum = epIdx + 1
	}
	return hub.Item{
		Source:   hub.TVBox,
		ID:       tvHubEncodeID(tp.site.Key, tp.vod.ID),
		Episode:  epNum,
		Title:    tp.title(),
		Author:   tvJoin(tp.site.Name, ep.Name),
		Cover:    tvFirst(tp.vod.CoverURL, tp.detail.Vod.CoverURL),
		Duration: tp.duration(),
		Progress: tp.currentPos(),
	}
}

// localFavDockRow is 本地收藏 in the sidebars whose entries 设置 does not list
// one by one: 红果, 人人, YouTube, MyTV and the plugins. 设置 → 外观与窗口
// hides it in all of them (#1512).
func (a *app) localFavDockRow(c *ui.Context, key string, tint ui.Color, look dockLook) {
	if a.localFavDockOff {
		return
	}
	if dockRow(c, key, iconStar, "本地收藏", a.hubUI.open && a.hubUI.mode == hubPanelBookmarks, tint, look, "") {
		a.openHubBookmarks()
	}
}

// localFavDockRows is how many rows localFavDockRow adds to a sidebar.
func (a *app) localFavDockRows() int { return onOff(a.localFavDockOff, 0, 1) }
