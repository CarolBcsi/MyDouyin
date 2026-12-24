package app

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/fq"
	"douyin/internal/hg"
	"douyin/internal/hub"
	livepkg "douyin/internal/live"
	"douyin/internal/plugin"
	"douyin/internal/rr"
	"douyin/internal/tvbox"
	"douyin/internal/xm"
	"douyin/internal/yt"
)

// browser_tabs_open.go owns browser-style background/foreground link opening
// (middle-click, Cmd/Ctrl+click, context menu "在后台新标签页打开") and Omnibox
// URL routing across Douyin, TikTok, Bilibili, YouTube, Hongguo, Fanqie, and plugins.

var (
	browserURLRe                = regexp.MustCompile(`https?://[^\s<>"{}|\\^` + "`" + `\x00-\x1f]+`)
	browserBiliAVRe             = regexp.MustCompile(`(?i)(?:^|[\s/])av(\d+)(?:$|[/?#\s])`)
	browserDouyinLiveRe         = regexp.MustCompile(`(?i)live\.douyin\.com/([A-Za-z0-9_.\-]+)`)
	browserTikTokVideoRe        = regexp.MustCompile(`(?i)/video/(\d{6,})`)
	browserTikTokUserRe         = regexp.MustCompile(`(?i)/@([A-Za-z0-9_.\-]+)`)
	browserFanqieBookRe         = regexp.MustCompile(`(?i)(?:/page/|[?&]book_id=)(\d{4,})`)
	browserHongguoIDRe          = regexp.MustCompile(`(?i)(?:[?&](?:series_id|book_id)=|/detail/)(\d{4,})`)
	browserBareURLHostRe        = regexp.MustCompile(`(?i)^(?:www\.|m\.|mobile\.|v\.|vm\.|vt\.|live\.|space\.)?(?:bilibili\.com|b23\.tv|youtube\.com|youtu\.be|douyin\.com|iesdouyin\.com|tiktok\.com|fanqienovel\.com|hongguoduanju\.com|xiaohongshu\.com|xhslink\.com|x\.com|twitter\.com|fxtwitter\.com|vxtwitter\.com|fixupx\.com|instagram\.com|instagr\.am)/`)
	browserOmniboxEmptyPrefixRe = regexp.MustCompile(`(?i)^(?:b|bili|bilibili|yt|youtube|dy|douyin|tt|tiktok|hg|hongguo|fq|fanqie|rr|renren|tv|tvbox|xm|ximalaya|live)\s*[:：]\s*$`)
)

// browserCardInput attaches the middle-click new-tab gesture to el when Browser
// Tab Mode is active. In classic mode it does nothing. Cmd/Ctrl+Click is handled
// via browserHandleCardClick on el.Clicked() so the button's ClickModifiers are
// preserved and the normal same-tab click does not also fire.
func (a *app) browserCardInput(el ui.Element, openInTab func(background bool)) {
	if !a.browser.on || openInTab == nil {
		return
	}
	el.HandleInput(func(ev ui.InputEvent) bool {
		if !a.browser.on {
			return false
		}
		if ev.Kind == ui.InputPointerDown && ev.Button == 2 {
			a.autoScroll.stop()
			openInTab(true)
			return true
		}
		return false
	})
}

// browserHandleCardClick intercepts Cmd/Ctrl+Click (background) and
// Cmd/Ctrl+Shift+Click (foreground) on a clicked card button when Browser Mode
// is active, returning true when it opened a new tab.
func (a *app) browserHandleCardClick(el ui.Element, openInTab func(background bool)) bool {
	if !a.browser.on || openInTab == nil {
		return false
	}
	mods := el.ClickModifiers()
	if mods&ui.Cmd == 0 {
		return false
	}
	openInTab(mods&ui.Shift == 0)
	return true
}

func (a *app) browserAddTabMenuItems(m *ui.Menu, openInTab func(background bool)) {
	if !a.browser.on || openInTab == nil {
		return
	}
	if m.Item(tl("在后台新标签页打开")).Chosen() {
		openInTab(true)
	}
	if m.Item(tl("在新标签页打开")).Chosen() {
		openInTab(false)
	}
}

// browserCardGesture adds middle-click, Cmd/Ctrl+click, and a right-click tab
// menu to cards/links that do not already have a ContextMenu.
func (a *app) browserCardGesture(el ui.Element, openInTab func(background bool)) {
	if !a.browser.on || openInTab == nil {
		return
	}
	a.browserCardInput(el, openInTab)
	el.ContextMenu(func(m *ui.Menu) {
		a.browserAddTabMenuItems(m, openInTab)
	})
}

// browserCardWithCoverMenu preserves classic coverMenu when Browser Mode is off
// and merges the new-tab items alongside 下载封面 when Browser Mode is on.
func (a *app) browserCardWithCoverMenu(el ui.Element, im *images, cover, prefix, title, id string, openInTab func(background bool)) {
	if !a.browser.on || openInTab == nil {
		a.coverMenu(el, im, cover, prefix, title, id)
		return
	}
	a.browserCardInput(el, openInTab)
	hasCover := im != nil && strings.TrimSpace(cover) != ""
	el.ContextMenu(func(m *ui.Menu) {
		a.browserAddTabMenuItems(m, openInTab)
		if hasCover {
			m.Separator()
			if m.Item(tl("下载封面")).Chosen() {
				a.downloadCover(cover, prefix, title, id, im.fetch)
			}
		}
	})
}

// browserYTCardMenu preserves classic ytCardMenu when Browser Mode is off and
// appends YouTube's existing cover/hide/history items to the tab context menu
// when Browser Mode is on.
func (a *app) browserYTCardMenu(el ui.Element, y *ytApp, v yt.Video, openInTab func(background bool)) {
	if !a.browser.on || openInTab == nil {
		a.ytCardMenu(el, y, v)
		return
	}
	a.browserCardInput(el, openInTab)
	_, canHide := y.svc.(ytHiding)
	history := y.showingHistory()
	hasCover := y.img != nil && strings.TrimSpace(v.Cover) != ""
	hasYTActions := hasCover || (canHide && v.ID != "")
	el.ContextMenu(func(m *ui.Menu) {
		a.browserAddTabMenuItems(m, openInTab)
		if !hasYTActions {
			return
		}
		m.Separator()
		if hasCover && m.Item(tl("下载封面")).Chosen() {
			a.downloadCover(v.Cover, "YouTube", v.Title, v.ID, y.img.fetch)
		}
		if !canHide || v.ID == "" {
			return
		}
		if history {
			if m.Item(tl("从观看记录中移除")).Chosen() {
				a.ytRemoveFromHistory(v)
			}
			return
		}
		if m.Item(tl("不感兴趣")).Chosen() {
			a.ytNotInterested(v)
		}
		if v.ChannelID != "" && m.Item(tl("不看此频道")).Chosen() {
			a.ytBlockChannel(v)
		}
	})
}

// browserDyCardMenu preserves classic dyCoverMenu when Browser Mode is off and
// attaches new-tab gestures plus a combined context menu when Browser Mode is on.
func (a *app) browserDyCardMenu(el ui.Element, p *page, s *slot, cover string, openInTab func(background bool)) {
	if !a.browser.on || openInTab == nil {
		a.dyCoverMenu(el, p, s, cover)
		return
	}
	a.browserCardInput(el, openInTab)
	v := s.v
	previewable := a.dyPreviewable(v)
	if a.browser.dyDirectPreview && previewable {
		if el.RightClicked() && !a.gesture.took {
			a.openDyPreview(p, s)
		}
		return
	}
	cov := cmp.Or(cover, v.Poster, v.WideCover)
	hasCover := strings.TrimSpace(cov) != ""
	el.ContextMenu(func(m *ui.Menu) {
		a.browserAddTabMenuItems(m, openInTab)
		if previewable || hasCover {
			m.Separator()
		}
		if previewable && m.Item(tl("快速预览")).Chosen() {
			a.openDyPreview(p, s)
		}
		if hasCover && m.Item(tl("下载封面")).Chosen() {
			a.downloadDyCover(v, cov)
		}
	})
}

func browserSingleLineTitle(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func (a *app) biliUPLineWithTab(c *ui.Context, owner bili.Author, after string) {
	if !a.browser.on || owner.MID <= 0 || owner.Name == "" {
		biliUPLine(c, owner.Name, after, a.biliSpaceOpener(owner))
		return
	}
	ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
		up := ui.ButtonBase(c.Key("up")).Row().Gap(5).AlignItems(ui.Center).Shrink(1).MinWidth(0).Radius(3).
			Cursor(ui.CursorPointer).Label(tl("查看 " + owner.Name + " 的主页"))
		openSpace := func(bg bool) {
			a.browserOpenBiliSpaceTabWithAvatar(owner.MID, owner.Name, owner.Avatar, bg)
		}
		a.browserCardGesture(up, openSpace)
		up.Children(func() {
			biliUPBadge(c)
			ui.Text(c, tl(owner.Name)).FontSize(12).TextColor(onOff(up.Hovered(), pal.accent, pal.muted)).SingleLine().Shrink(1).MinWidth(0)
		})
		if up.Clicked() && !a.browserHandleCardClick(up, openSpace) {
			a.biliOpenSpace(owner.MID, owner.Name, owner.Avatar)
		}
		if after != "" {
			ui.Text(c, tl("· "+after)).FontSize(12).TextColor(pal.faint).SingleLine().Shrink(1).MinWidth(0)
		}
	})
}

// --- Target tab openers ---

func (a *app) browserRunBackgroundSafe(t *browserTab, background bool, fn func()) {
	if t == nil {
		return
	}
	t.lastActiveAt = a.clockNow()
	if !background {
		a.browserRunInTab(t, fn)
		return
	}
	savedTheater := a.theater
	savedTheaterPrev := a.theaterPrev
	a.theater = false
	a.browserRunInTab(t, fn)
	a.theater = savedTheater
	a.theaterPrev = savedTheaterPrev
}

func (a *app) browserOpenBiliVideoTab(v bili.Video, background bool) *browserTab {
	if strings.TrimSpace(v.BVID) == "" && v.EPID <= 0 {
		return nil
	}
	t := a.openModeBrowserTab(modeBili, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(biliFirstNonEmpty(v.Title, v.BVID))
	a.browserRunBackgroundSafe(t, background, func() {
		if v.EPID > 0 {
			a.biliOpenPGCInMain(0, v.EPID, v.Title, v.Cover, 0)
			return
		}
		a.biliOpenVideoInMain(v, 0, nil, false)
	})
	return t
}

func (a *app) browserOpenBiliLiveTab(room bili.LiveRoom, background bool) *browserTab {
	if room.RoomID <= 0 {
		return nil
	}
	t := a.openModeBrowserTab(modeBili, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(biliFirstNonEmpty(room.Title, room.UName, fmt.Sprintf("直播间 %d", room.RoomID)))
	a.browserRunBackgroundSafe(t, background, func() {
		a.biliOpenLive(room)
	})
	return t
}

func (a *app) browserOpenBiliSpaceTab(mid int64, name string, background bool) *browserTab {
	return a.browserOpenBiliSpaceTabWithAvatar(mid, name, "", background)
}

func (a *app) browserOpenBiliSpaceTabWithAvatar(mid int64, name, avatar string, background bool) *browserTab {
	if mid <= 0 {
		return nil
	}
	t := a.openModeBrowserTab(modeBili, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(biliFirstNonEmpty(name, fmt.Sprintf("UP 主 %d", mid)))
	a.browserRunBackgroundSafe(t, background, func() {
		a.biliOpenSpace(mid, name, avatar)
	})
	return t
}

func (a *app) browserOpenYTVideoTab(v yt.Video, background bool) *browserTab {
	if strings.TrimSpace(v.ID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeYouTube, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(ytFirstNonEmpty(v.Title, v.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		a.ytOpenVideo(v)
	})
	return t
}

func (a *app) browserOpenYTChannelTab(channelID, name, avatar string, background bool) *browserTab {
	if strings.TrimSpace(channelID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeYouTube, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(ytFirstNonEmpty(name, channelID))
	a.browserRunBackgroundSafe(t, background, func() {
		a.ytOpenChannel(channelID, name, avatar)
	})
	return t
}

func (a *app) browserOpenDouyinVideoTab(mode appMode, v dy.Video, background bool) *browserTab {
	if mode != modeTikTok {
		mode = modeDouyin
	}
	title := browserSingleLineTitle(cmp.Or(v.Desc, v.Author, "视频"))
	prevTab := a.browserActiveTab()
	var prevPages []*page
	if background && prevTab != nil && prevTab.kind == browserTabMode && prevTab.mode == mode {
		prevPages = a.pages
	}
	t := a.openModeBrowserTab(mode, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = title
	a.browserRunBackgroundSafe(t, background, func() {
		s := &slot{v: v}
		p := &page{title: title, done: true, list: []*slot{s}}
		if !background && len(a.pages) > 0 {
			a.open(p)
			return
		}
		a.pages = []*page{p}
		a.paused = background
		a.sheet = nil
		if !background {
			a.fill()
		}
	})
	if background && prevPages != nil && len(a.pages) == 1 && (len(prevPages) == 0 || a.pages[0] != prevPages[0]) {
		a.pages = prevPages
	}
	return t
}

func (a *app) browserOpenDouyinAuthorTab(mode appMode, name, id, handle string, background bool) *browserTab {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	if mode != modeTikTok {
		mode = modeDouyin
	}
	title := browserSingleLineTitle(cmp.Or(name, handle, id))
	if title != "" && !strings.HasPrefix(title, "@") {
		title = "@" + title
	}
	prevTab := a.browserActiveTab()
	var prevPages []*page
	if background && prevTab != nil && prevTab.kind == browserTabMode && prevTab.mode == mode {
		prevPages = a.pages
	}
	t := a.openModeBrowserTab(mode, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = title
	a.browserRunBackgroundSafe(t, background, func() {
		if len(a.pages) == 0 {
			a.pages = []*page{{title: title, authorID: id, grid: true, covers: portraitCovers}}
			if a.openAuthorFn != nil {
				a.openAuthorFn(&page{}, name, id)
				return
			}
		}
		if !background {
			a.openAuthorHandle(a.cur(), name, id, handle)
			return
		}
		q := &page{title: title, authorID: id, grid: true, covers: portraitCovers}
		if mode == modeTikTok && a.tt != nil {
			q.next = a.tt.Posts(id)
			go func() {
				if u, err := a.tt.ProfileWithHandle(id, handle); err == nil {
					a.post(func() { q.user = &u })
				}
			}()
		} else if mode == modeDouyin && a.c != nil {
			q.next = a.c.Posts(id)
			go func() {
				if u, err := a.c.Profile(id); err == nil {
					a.post(func() { q.user = &u; a.noteAuthorLive(u) })
				}
			}()
		}
		a.pages = []*page{q}
	})
	if background && prevPages != nil && len(a.pages) == 1 && (len(prevPages) == 0 || a.pages[0] != prevPages[0]) {
		a.pages = prevPages
	}
	return t
}

func (a *app) browserOpenHGSeriesTab(s hg.Series, background bool) *browserTab {
	if strings.TrimSpace(s.ID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeHongguo, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(hgFirstNonEmpty(s.Title, s.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		a.hgOpenDetail(s)
	})
	return t
}

func (a *app) browserOpenFQBookTab(b fq.BookSummary, background bool) *browserTab {
	if strings.TrimSpace(b.BookID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeFanqie, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(fqFirstNonEmpty(b.Title, b.BookID))
	a.browserRunBackgroundSafe(t, background, func() {
		a.fqOpenBook(b)
	})
	return t
}

func (a *app) browserOpenXMAlbumTab(album xm.Album, background bool) *browserTab {
	if strings.TrimSpace(album.ID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeXimalaya, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(xmFirstNonEmpty(album.Title, album.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		a.xmOpenAlbum(album)
	})
	return t
}

func (a *app) browserOpenRRDramaTab(d rr.Drama, background bool) *browserTab {
	return a.browserOpenRRDramaAtTab(d, "", 0, 0, background)
}

func (a *app) browserOpenRRDramaAtTab(d rr.Drama, epSID string, epNo int, resume time.Duration, background bool) *browserTab {
	if strings.TrimSpace(d.ID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeRenren, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(rrFirstNonEmpty(d.Title, d.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		if epSID != "" || epNo > 0 || resume > 0 {
			a.rrOpenDramaAt(d, epSID, epNo, resume)
			return
		}
		a.rrOpenDrama(d)
	})
	return t
}

func (a *app) browserOpenTVVodTab(v tvbox.Vod, background bool) *browserTab {
	if strings.TrimSpace(v.ID) == "" && strings.TrimSpace(v.Title) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeTVBox, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(tvFirst(v.Title, v.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		if v.SiteKey == "" && a.tv != nil {
			v.SiteKey = a.tv.activeSiteKey
		}
		if v.Folder && v.ID != "" {
			a.tvOpenFolder(v.SiteKey, v)
			return
		}
		a.tvOpenVod(v)
	})
	return t
}

func (a *app) browserOpenTVVodAtTab(siteKey string, v tvbox.Vod, epIdx int, route string, progress time.Duration, background bool) *browserTab {
	if strings.TrimSpace(v.ID) == "" && strings.TrimSpace(v.Title) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeTVBox, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(tvFirst(v.Title, v.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		if siteKey == "" && a.tv != nil {
			siteKey = a.tv.activeSiteKey
		}
		a.tvOpenVodAt(siteKey, v, epIdx, route, progress)
	})
	return t
}

func (a *app) browserOpenTVMergedVodTab(m tvbox.MergedVod, background bool) *browserTab {
	if len(m.Hits) == 0 && strings.TrimSpace(m.Title) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeTVBox, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(tvFirst(m.Title, m.Key))
	a.browserRunBackgroundSafe(t, background, func() {
		a.tvOpenMergedVod(m)
	})
	return t
}

func (a *app) browserOpenTVDiscoverTab(item tvbox.DiscoverItem, background bool) *browserTab {
	if strings.TrimSpace(item.Title) == "" && strings.TrimSpace(item.ID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeTVBox, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(tvFirst(item.Title, item.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		a.tvOpenDiscoverItem(item)
	})
	return t
}

func (a *app) browserOpenLiveRoomTab(ch liveChanDrag, background bool) *browserTab {
	if !livepkg.IsLivePlatform(ch.Platform) || strings.TrimSpace(ch.RoomID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(modeLive, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(firstNonEmptyStr(ch.Title, ch.Name, livePlatformLabel(ch.Platform)+" "+ch.RoomID))
	a.browserRunBackgroundSafe(t, background, func() {
		a.liveOpenVideoInSlot(0, ch)
	})
	return t
}

func (a *app) browserResolveTabPlugin(t *browserTab, id string) *pluginApp {
	if t != nil && t.plugin != nil {
		return t.plugin
	}
	if a.plugins != nil && a.plugins[id] != nil {
		return a.plugins[id]
	}
	return a.ensurePlugin(id)
}

func (a *app) browserOpenPluginCardTab(pluginID string, card plugin.CatalogCard, background bool) *browserTab {
	id := strings.TrimSpace(pluginID)
	if id == "" || strings.TrimSpace(card.ID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(pluginMode(id), background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(pluginFirstNonEmpty(card.Title, card.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		if p := a.browserResolveTabPlugin(t, id); p != nil {
			a.pluginOpenCardFor(p, card)
		}
	})
	return t
}

func (a *app) browserOpenPluginHistoryTab(pluginID string, e plugin.HistoryEntry, background bool) *browserTab {
	id := strings.TrimSpace(pluginID)
	if id == "" || strings.TrimSpace(e.VariantID) == "" {
		return nil
	}
	t := a.openModeBrowserTab(pluginMode(id), background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(pluginFirstNonEmpty(e.Title, e.VariantID))
	a.browserRunBackgroundSafe(t, background, func() {
		if p := a.browserResolveTabPlugin(t, id); p != nil {
			a.pluginOpenHistoryEntryFor(p, e)
		}
	})
	return t
}

func (a *app) browserOpenPluginShortDramaTab(pluginID string, it plugin.ShortDramaItem, background bool) *browserTab {
	id := strings.TrimSpace(pluginID)
	if id == "" || (strings.TrimSpace(it.Card.ID) == "" && strings.TrimSpace(it.Entry.Token) == "") {
		return nil
	}
	t := a.openModeBrowserTab(pluginMode(id), background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(pluginFirstNonEmpty(it.Card.Title, it.Card.ID))
	a.browserRunBackgroundSafe(t, background, func() {
		if p := a.browserResolveTabPlugin(t, id); p != nil {
			a.pluginOpenShortDramaFor(p, it)
		}
	})
	return t
}

func (a *app) browserOpenSearchTab(mode appMode, query string, background bool) *browserTab {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	t := a.openModeBrowserTab(mode, background)
	t.lastActiveAt = a.clockNow()
	t.customTitle = browserSingleLineTitle(q)
	a.browserRunSearchInTab(t, mode, q, background)
	return t
}

func (a *app) browserHubItemMode(it hub.Item) appMode {
	switch it.Source {
	case hub.TikTok:
		return modeTikTok
	case hub.Hongguo:
		return modeHongguo
	case hub.Bili:
		return modeBili
	case hub.YouTube:
		return modeYouTube
	case hub.Renren:
		return modeRenren
	case hub.TVBox:
		return modeTVBox
	case hub.Fanqie:
		return modeFanqie
	case hub.Live:
		return modeLive
	case hub.Ximalaya:
		return modeXimalaya
	default:
		if m, ok := a.lookupPluginManifest(string(it.Source)); ok {
			return pluginMode(m.ID)
		}
		return modeDouyin
	}
}

func (a *app) browserOpenHubItemTab(it hub.Item, background bool) *browserTab {
	if it.ID == "" && !(it.Source == hub.Douyin && it.Live) {
		return nil
	}
	mode := a.browserHubItemMode(it)
	title := browserSingleLineTitle(cmp.Or(it.Title, it.ID))
	prevTab := a.browserActiveTab()
	var prevPages []*page
	if background && prevTab != nil && prevTab.kind == browserTabMode && prevTab.mode == mode && (mode == modeDouyin || mode == modeTikTok) {
		prevPages = a.pages
	}
	t := a.openModeBrowserTab(mode, background)
	t.lastActiveAt = a.clockNow()
	if title != "" {
		t.customTitle = title
	}
	a.browserRunBackgroundSafe(t, background, func() {
		switch mode {
		case modeDouyin, modeTikTok:
			if mode == modeDouyin && it.Live {
				if !background {
					a.hubOpenDouyinLive(it)
				}
				return
			}
			var fetch func(string) (dy.Video, error)
			if mode == modeTikTok {
				if tt := a.ensureTikTokClient(); tt != nil {
					fetch = tt.Video
				}
			} else if a.c != nil {
				fetch = a.c.Video
			}
			v := dy.Video{ID: it.ID, Desc: it.Title, Author: it.Author, Cover: it.Cover, Duration: it.Duration}
			s := &slot{v: v, resolve: fetch, resume: it.ResumeAt()}
			p := &page{title: cmp.Or(title, "视频"), done: true, list: []*slot{s}}
			if !background {
				if fetch != nil {
					a.openVideoByID(it.ID, fetch)
				} else {
					a.pages = []*page{p}
				}
				return
			}
			a.pages = []*page{p}
			a.paused = true
			a.sheet = nil
		default:
			a.hubResume(it)
		}
	})
	if background && prevPages != nil && len(a.pages) == 1 && (len(prevPages) == 0 || a.pages[0] != prevPages[0]) {
		a.pages = prevPages
	}
	return t
}

// --- Omnibox Suggestions & Clipboard Media Detection ---

func browserOmniboxSuggestionQuery(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || browserOmniboxEmptyPrefixRe.MatchString(trimmed) {
		return "", false
	}
	if _, rest, ok := parseBrowserOmniboxPrefix(trimmed); ok {
		return rest, true
	}
	if prefix, rest := browserStripOmniboxPrefix(trimmed); prefix != "" {
		rest = strings.TrimSpace(rest)
		if rest == "" {
			return "", false
		}
		return rest, true
	}
	return trimmed, true
}

func (a *app) browserOmniboxMatchOpenTabs(query string, limit int) []*browserTab {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return nil
	}
	cur := a.browserActiveTab()
	var out []*browserTab
	for _, t := range a.browser.tabs {
		if t == nil || t.kind != browserTabMode {
			continue
		}
		if cur != nil && cur.kind == browserTabNew && t.id == cur.id {
			continue
		}
		modeTitle := a.modeTitle(t.mode)
		fields := []string{
			a.browserTabTitle(t),
			modeTitle,
			tl(modeTitle),
			a.modeAboutOf(t.mode).short,
			t.customTitle,
			t.mode.String(),
		}
		matched := false
		for _, f := range fields {
			if f != "" && strings.Contains(strings.ToLower(f), needle) {
				matched = true
				break
			}
		}
		if matched {
			out = append(out, t)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return out
}

func (a *app) browserOmniboxSuggestions(query string) (tabs []*browserTab, history []hub.Item, searches []hub.Query) {
	q, ok := browserOmniboxSuggestionQuery(query)
	if !ok {
		return nil, nil, nil
	}
	const maxPerSection = 4
	tabs = a.browserOmniboxMatchOpenTabs(q, maxPerSection)
	needle := strings.ToLower(q)
	if a.hub != nil {
		for _, it := range a.hub.Recent(40) {
			if strings.Contains(strings.ToLower(it.Title), needle) || strings.Contains(strings.ToLower(it.Author), needle) {
				history = append(history, it)
				if len(history) >= maxPerSection {
					break
				}
			}
		}
		for _, sq := range a.hub.Searches(30) {
			if strings.Contains(strings.ToLower(sq.Text), needle) {
				searches = append(searches, sq)
				if len(searches) >= maxPerSection {
					break
				}
			}
		}
	}
	return tabs, history, searches
}

func browserMatchClipboardURL(raw string) (candidate string, platformLabel string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 2048 {
		return "", "", false
	}
	if cand := extractBrowserCandidateURL(s); cand != "" {
		u, err := url.Parse(cand)
		if err != nil || u.Hostname() == "" {
			return "", "", false
		}
		host := strings.ToLower(u.Hostname())
		switch {
		case host == "b23.tv" || strings.HasSuffix(host, ".b23.tv") || hostMatchesDomain(host, "bilibili.com") || bili.IsShortLink(cand):
			return cand, "哔哩哔哩", true
		case hostMatchesDomain(host, "youtube.com") || host == "youtu.be" || hostMatchesDomain(host, "youtube-nocookie.com"):
			return cand, "YouTube", true
		case hostMatchesDomain(host, "douyin.com") || hostMatchesDomain(host, "iesdouyin.com"):
			return cand, "抖音", true
		case hostMatchesDomain(host, "tiktok.com"):
			return cand, "TikTok", true
		case hostMatchesDomain(host, "fanqienovel.com"):
			return cand, "番茄小说", true
		case strings.Contains(host, "hongguo"):
			return cand, "红果短剧", true
		case hostMatchesDomain(host, "xiaohongshu.com") || hostMatchesDomain(host, "xhslink.com"):
			return cand, "小红书", true
		case hostMatchesDomain(host, "instagram.com") || host == "instagr.am":
			return cand, "Instagram", true
		default:
			return "", "", false
		}
	}
	if bvid := bili.ExtractBVID(s); bvid != "" {
		return bvid, "哔哩哔哩", true
	}
	return "", "", false
}

func (a *app) matchPluginURL(candidate string) (pluginID, itemID, searchQuery, label string, ok bool) {
	if a.pluginReg == nil {
		return "", "", "", "", false
	}
	id, itemID, _, sq, matched := a.pluginReg.MatchOpen(candidate)
	if !matched || id == "" {
		return "", "", "", "", false
	}
	label = id
	if m, has := a.pluginReg.Manifest(id); has {
		label = pluginDisplayLabel(m)
	}
	return id, itemID, sq, label, true
}

func (a *app) browserMatchClipboardURLForApp(raw string) (candidate, platformLabel string, ok bool) {
	if cand, plat, matched := browserMatchClipboardURL(raw); matched {
		return cand, plat, true
	}
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 2048 {
		return "", "", false
	}
	cand := extractBrowserCandidateURL(s)
	if cand == "" {
		return "", "", false
	}
	if _, _, _, label, matched := a.matchPluginURL(cand); matched {
		return cand, label, true
	}
	return "", "", false
}

// --- Smart Omnibox URL & Prefix Router ---

func (a *app) browserTargetTab(mode appMode, customTitle string, background bool) *browserTab {
	if !a.browser.on { // the one window goes to mode, and browserRunInTab runs there
		if a.mode != mode {
			a.switchMainMode(mode)
		}
		return &browserTab{kind: browserTabMode, mode: mode}
	}
	title := browserSingleLineTitle(customTitle)
	if background {
		t := a.openModeBrowserTab(mode, true)
		t.lastActiveAt = a.clockNow()
		if title != "" {
			t.customTitle = title
		}
		return t
	}
	if cur := a.browserActiveTab(); cur != nil && cur.kind == browserTabNew {
		a.switchMainMode(mode)
		cur.lastActiveAt = a.clockNow()
		if title != "" && cur.kind == browserTabMode {
			cur.customTitle = title
		}
		return cur
	}
	if cur := a.browserActiveTab(); cur != nil && cur.mode == mode && (!mode.isPlugin() || cur.pluginID == a.resolvePluginID(mode)) {
		cur.lastActiveAt = a.clockNow()
		if title != "" {
			cur.customTitle = title
		}
		return cur
	}
	t := a.openModeBrowserTab(mode, false)
	t.lastActiveAt = a.clockNow()
	if title != "" {
		t.customTitle = title
	}
	return t
}

func (a *app) browserRunSearchInTab(t *browserTab, mode appMode, q string, background bool) {
	prevTab := a.browserActiveTab()
	prevQuery := a.query
	var prevPages []*page
	if background && prevTab != nil && prevTab.kind == browserTabMode && prevTab.mode == mode && (mode == modeDouyin || mode == modeTikTok) {
		prevPages = a.pages
	}
	a.browserRunBackgroundSafe(t, background, func() {
		a.browserRunModeSearch(mode, q, background)
	})
	if background && prevTab != nil && prevTab.kind == browserTabMode && prevTab.mode == mode && (mode == modeDouyin || mode == modeTikTok) {
		a.query = prevQuery
		if prevPages != nil && len(a.pages) > 0 && (len(prevPages) == 0 || a.pages[0] != prevPages[0]) {
			a.pages = prevPages
		}
	}
}

func (a *app) browserRunModeSearch(mode appMode, q string, background bool) {
	q = strings.TrimSpace(q)
	if q == "" {
		return
	}
	switch mode {
	case modeDouyin:
		a.query = q
		if a.hub != nil && background {
			a.hub.RecordSearch(q, hub.Douyin)
		}
		if a.c == nil {
			return
		}
		if background {
			p := a.searchPage(q)
			a.pages = []*page{p}
			a.paused = true
			a.loadSearchHeader(p)
			return
		}
		if len(a.pages) > 0 {
			a.search(q)
		} else {
			p := a.searchPage(q)
			a.pages = []*page{p}
			a.loadSearchHeader(p)
		}
	case modeTikTok:
		a.query = q
		if a.hub != nil && background {
			a.hub.RecordSearch(q, hub.TikTok)
		}
		if a.tt == nil {
			return
		}
		if background {
			a.pages = []*page{{title: "搜索：" + q, query: q, next: a.tt.Search(q), grid: true}}
			a.paused = true
			return
		}
		if len(a.pages) > 0 {
			a.search(q)
		} else {
			a.pages = []*page{{title: "搜索：" + q, query: q, next: a.tt.Search(q), grid: true}}
		}
	case modeBili:
		a.biliSearch(q)
	case modeYouTube:
		a.ytSearch(q)
	case modeHongguo:
		a.hgSearch(q)
	case modeFanqie:
		a.fqSearch(q)
	case modeRenren:
		a.rrSearch(q)
	case modeTVBox:
		a.tvSearch(q)
	case modeXimalaya:
		a.xmSearch(q)
	case modeLive:
		a.liveRunSearch(q)
	default:
		if mode.isPlugin() {
			if id := a.resolvePluginID(mode); id != "" {
				a.pluginSearch(id, q)
			}
		}
	}
}

func parseBrowserOmniboxPrefix(raw string) (appMode, string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(strings.ToLower(s), "http://") || strings.HasPrefix(strings.ToLower(s), "https://") {
		return modeNone, "", false
	}
	sepIdx := -1
	sepLen := 1
	for i, r := range s {
		if r == ':' {
			sepIdx = i
			sepLen = 1
			break
		}
		if r == '：' {
			sepIdx = i
			sepLen = len("：")
			break
		}
		if r == ' ' || r == '\t' || r == '/' {
			return modeNone, "", false
		}
	}
	if sepIdx <= 0 {
		return modeNone, "", false
	}
	prefix := strings.ToLower(strings.TrimSpace(s[:sepIdx]))
	rest := strings.TrimSpace(s[sepIdx+sepLen:])
	if rest == "" {
		return modeNone, "", false
	}
	switch prefix {
	case "b", "bili", "bilibili":
		return modeBili, rest, true
	case "yt", "youtube":
		return modeYouTube, rest, true
	case "dy", "douyin":
		return modeDouyin, rest, true
	case "tt", "tiktok":
		return modeTikTok, rest, true
	case "hg", "hongguo":
		return modeHongguo, rest, true
	case "fq", "fanqie":
		return modeFanqie, rest, true
	case "rr", "renren":
		return modeRenren, rest, true
	case "tv", "tvbox":
		return modeTVBox, rest, true
	case "xm", "ximalaya":
		return modeXimalaya, rest, true
	case "live":
		return modeLive, rest, true
	default:
		return modeNone, "", false
	}
}

func extractBrowserCandidateURL(raw string) string {
	s := strings.TrimSpace(raw)
	if m := browserURLRe.FindString(s); m != "" {
		return strings.TrimRight(m, ".,;!?)]}'\"，。！？；）】》")
	}
	if browserBareURLHostRe.MatchString(s) {
		tok := strings.Fields(s)[0]
		return "https://" + strings.TrimRight(tok, ".,;!?)]}'\"，。！？；）】》")
	}
	return ""
}

func hostMatchesDomain(host, domain string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func (a *app) findPluginIDForURL(candidate string, fallbackIDs ...string) string {
	if a.pluginReg != nil {
		for _, m := range a.pluginReg.Manifests() {
			if _, _, _, ok := m.MatchOpen(candidate); ok {
				return m.ID
			}
		}
		for _, id := range fallbackIDs {
			if _, ok := a.pluginReg.Manifest(id); ok {
				return id
			}
		}
	}
	for _, id := range fallbackIDs {
		if _, ok := knownPluginManifest(id); ok {
			return id
		}
	}
	return ""
}

func (a *app) findXHSPluginID(candidate string) string {
	return a.findPluginIDForURL(candidate, "xhs", "myxhs")
}

func (a *app) browserOpenDouyinURLInTab(t *browserTab, candidate string, background bool) {
	u, err := url.Parse(strings.TrimSpace(candidate))
	if err != nil {
		return
	}
	if m := dyVideoLink.FindStringSubmatch(u.Path + "?" + u.RawQuery); len(m) == 2 {
		vid := m[1]
		t.customTitle = vid
		a.browserRunBackgroundSafe(t, background, func() {
			if !background {
				a.openDouyinLink(candidate)
				return
			}
			var fetch func(string) (dy.Video, error)
			if a.c != nil {
				fetch = a.c.Video
			}
			s := &slot{v: dy.Video{ID: vid}, resolve: fetch}
			a.pages = []*page{{title: vid, done: true, list: []*slot{s}}}
			a.paused = true
			a.sheet = nil
		})
		return
	}
	if m := dyUserLink.FindStringSubmatch(u.Path); len(m) == 2 && m[1] != "self" {
		uid := m[1]
		t.customTitle = uid
		a.browserRunBackgroundSafe(t, background, func() {
			if !background && len(a.pages) > 0 {
				a.openDouyinLink(candidate)
				return
			}
			q := &page{title: "@" + uid, authorID: uid, grid: true, covers: portraitCovers}
			if a.c != nil {
				q.next = a.c.Posts(uid)
			}
			a.pages = []*page{q}
			if background {
				a.paused = true
				a.sheet = nil
			}
		})
		return
	}
	a.browserRunSearchInTab(t, modeDouyin, candidate, background)
}

func (a *app) browserOpenOmnibox(raw string, background bool) bool {
	q := strings.TrimSpace(raw)
	if q == "" {
		return false
	}

	// 1. Platform search prefixes (b:, yt:, dy:, tt:, hg:, fq:, rr:, tv:, xm:, live:).
	if mode, rest, ok := parseBrowserOmniboxPrefix(q); ok {
		t := a.browserTargetTab(mode, rest, background)
		a.browserRunSearchInTab(t, mode, rest, background)
		return true
	}

	// 2. Bare Bilibili BV1... or av12345 ID (or inside pasted text/URL).
	if bvid := bili.ExtractBVID(q); bvid != "" {
		t := a.browserTargetTab(modeBili, bvid, background)
		a.browserRunBackgroundSafe(t, background, func() {
			a.biliOpenVideoInMain(bili.Video{BVID: bvid, Title: bvid}, 0, nil, false)
		})
		return true
	}
	if m := browserBiliAVRe.FindStringSubmatch(q); len(m) == 2 {
		if aid, err := strconv.ParseInt(m[1], 10, 64); err == nil && aid > 0 {
			bvid := bili.AVToBV(aid)
			if bvid != "" {
				t := a.browserTargetTab(modeBili, bvid, background)
				a.browserRunBackgroundSafe(t, background, func() {
					a.biliOpenVideoInMain(bili.Video{AID: aid, BVID: bvid, Title: bvid}, 0, nil, false)
				})
				return true
			}
		}
	}

	// 3. URLs (direct or embedded inside share copy).
	if candidate := extractBrowserCandidateURL(q); candidate != "" {
		if u, err := url.Parse(candidate); err == nil && u.Hostname() != "" {
			host := strings.ToLower(u.Hostname())
			switch {
			// Bilibili: live, space, b23.tv short link, or any bilibili.com URL.
			case host == "b23.tv" || strings.HasSuffix(host, ".b23.tv") || bili.IsShortLink(candidate):
				t := a.browserTargetTab(modeBili, "哔哩哔哩", background)
				a.browserRunBackgroundSafe(t, background, func() {
					b := a.ensureBili()
					if b == nil || b.svc == nil {
						return
					}
					if !background {
						a.followLink(modeBili, candidate, 0)
						return
					}
					svc := b.svc
					tabID := t.id
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
						defer cancel()
						to, err := svc.ResolveShortLink(ctx, candidate)
						a.post(func() {
							if err != nil || to == "" {
								to = candidate
							}
							target := a.browserTabByID(tabID)
							if target == nil {
								return
							}
							a.browserRunBackgroundSafe(target, target.id != a.browser.activeID, func() {
								a.biliOpenLink(to)
							})
						})
					}()
				})
				return true
			case hostMatchesDomain(host, "bilibili.com"):
				if m := biliLivePattern.FindStringSubmatch(candidate); len(m) == 2 {
					if rid, err := strconv.ParseInt(m[1], 10, 64); err == nil && rid > 0 {
						title := fmt.Sprintf("直播间 %d", rid)
						t := a.browserTargetTab(modeBili, title, background)
						a.browserRunBackgroundSafe(t, background, func() {
							a.biliOpenLive(bili.LiveRoom{RoomID: rid, Title: title})
						})
						return true
					}
				}
				if m := biliSpacePattern.FindStringSubmatch(candidate); len(m) == 2 {
					if mid, err := strconv.ParseInt(m[1], 10, 64); err == nil && mid > 0 {
						title := fmt.Sprintf("UP 主 %d", mid)
						t := a.browserTargetTab(modeBili, title, background)
						a.browserRunBackgroundSafe(t, background, func() {
							a.biliOpenSpace(mid, "", "")
						})
						return true
					}
				}
				t := a.browserTargetTab(modeBili, "哔哩哔哩", background)
				a.browserRunBackgroundSafe(t, background, func() {
					if !a.biliOpenLink(candidate) {
						a.biliSearch(candidate)
					}
				})
				return true

			// YouTube: watch, youtu.be, shorts, live, embed, or general youtube.com URL.
			case hostMatchesDomain(host, "youtube.com") || host == "youtu.be" || hostMatchesDomain(host, "youtube-nocookie.com"):
				if vid := yt.ExtractVideoID(candidate); vid != "" {
					t := a.browserTargetTab(modeYouTube, vid, background)
					a.browserRunBackgroundSafe(t, background, func() {
						a.ytOpenVideo(yt.Video{ID: vid, Title: vid})
					})
					return true
				}
				t := a.browserTargetTab(modeYouTube, "YouTube", background)
				a.browserRunBackgroundSafe(t, background, func() {
					a.ytSearch(candidate)
				})
				return true

			// Douyin: video, note, user, live.douyin.com, v.douyin.com short links.
			case hostMatchesDomain(host, "douyin.com") || hostMatchesDomain(host, "iesdouyin.com"):
				if dy.IsShortLink(candidate) {
					t := a.browserTargetTab(modeDouyin, "抖音", background)
					a.browserRunBackgroundSafe(t, background, func() {
						if a.c == nil {
							return
						}
						if !background {
							a.followLink(modeDouyin, candidate, 0)
							return
						}
						client := a.c
						tabID := t.id
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
							defer cancel()
							to, err := client.ResolveShortLink(ctx, candidate)
							a.post(func() {
								if err != nil || to == "" {
									to = candidate
								}
								target := a.browserTabByID(tabID)
								if target == nil {
									return
								}
								a.browserOpenDouyinURLInTab(target, to, target.id != a.browser.activeID)
							})
						}()
					})
					return true
				}
				if m := browserDouyinLiveRe.FindStringSubmatch(candidate); len(m) == 2 {
					t := a.browserTargetTab(modeDouyin, m[1], background)
					if room := douyinLiveRoom(candidate); room != "" && !background {
						a.browserRunInTab(t, func() { a.hubOpenDouyinLive(hub.Item{ID: room, Title: "直播"}) })
						return true
					}
					a.browserRunSearchInTab(t, modeDouyin, m[1], background)
					return true
				}
				title := "抖音"
				if m := dyVideoLink.FindStringSubmatch(u.Path + "?" + u.RawQuery); len(m) == 2 {
					title = m[1]
				} else if m := dyUserLink.FindStringSubmatch(u.Path); len(m) == 2 && m[1] != "self" {
					title = m[1]
				}
				t := a.browserTargetTab(modeDouyin, title, background)
				a.browserOpenDouyinURLInTab(t, candidate, background)
				return true

			// TikTok: tiktok.com, vm.tiktok.com, vt.tiktok.com.
			case hostMatchesDomain(host, "tiktok.com"):
				title := "TikTok"
				if m := browserTikTokVideoRe.FindStringSubmatch(u.Path); len(m) == 2 {
					vid := m[1]
					t := a.browserTargetTab(modeTikTok, vid, background)
					a.browserRunBackgroundSafe(t, background, func() {
						if !background {
							if a.tt != nil {
								a.openVideoByID(vid, a.tt.Video)
							}
							return
						}
						var fetch func(string) (dy.Video, error)
						if a.tt != nil {
							fetch = a.tt.Video
						}
						s := &slot{v: dy.Video{ID: vid}, resolve: fetch}
						a.pages = []*page{{title: vid, done: true, list: []*slot{s}}}
						a.paused = true
						a.sheet = nil
					})
					return true
				}
				if m := browserTikTokUserRe.FindStringSubmatch(u.Path); len(m) == 2 {
					title = "@" + m[1]
					t := a.browserTargetTab(modeTikTok, title, background)
					a.browserRunSearchInTab(t, modeTikTok, m[1], background)
					return true
				}
				t := a.browserTargetTab(modeTikTok, title, background)
				a.browserRunSearchInTab(t, modeTikTok, candidate, background)
				return true

			// Fanqie: fanqienovel.com/page/<bookID> or general fanqienovel.com URL.
			case hostMatchesDomain(host, "fanqienovel.com"):
				if m := browserFanqieBookRe.FindStringSubmatch(u.Path + "?" + u.RawQuery); len(m) == 2 {
					bookID := m[1]
					t := a.browserTargetTab(modeFanqie, bookID, background)
					a.browserRunBackgroundSafe(t, background, func() {
						a.fqOpenBook(fq.BookSummary{SourceID: fq.BuiltinSourceID, BookID: bookID})
					})
					return true
				}
				t := a.browserTargetTab(modeFanqie, "番茄小说", background)
				a.browserRunBackgroundSafe(t, background, func() {
					a.fqSearch(candidate)
				})
				return true

			// Hongguo: hongguoduanju.com / *hongguo* URLs.
			case strings.Contains(host, "hongguo"):
				if m := browserHongguoIDRe.FindStringSubmatch(u.Path + "?" + u.RawQuery); len(m) == 2 {
					seriesID := m[1]
					t := a.browserTargetTab(modeHongguo, seriesID, background)
					a.browserRunBackgroundSafe(t, background, func() {
						a.hgOpenDetail(hg.Series{ID: seriesID})
					})
					return true
				}
				t := a.browserTargetTab(modeHongguo, "红果短剧", background)
				a.browserRunBackgroundSafe(t, background, func() {
					a.hgSearch(candidate)
				})
				return true

			// Xiaohongshu: xiaohongshu.com / xhslink.com -> xhs plugin if registered, else search.
			case hostMatchesDomain(host, "xiaohongshu.com") || hostMatchesDomain(host, "xhslink.com"):
				if id := a.findXHSPluginID(candidate); id != "" {
					pm := pluginMode(id)
					t := a.browserTargetTab(pm, "小红书", background)
					a.browserRunBackgroundSafe(t, background, func() {
						a.pluginSearch(id, candidate)
					})
					return true
				}

			case hostMatchesDomain(host, "instagram.com") || host == "instagr.am":
				if id := a.findPluginIDForURL(candidate, "ins", "instagram", "myins"); id != "" {
					pm := pluginMode(id)
					t := a.browserTargetTab(pm, "Instagram", background)
					a.browserRunBackgroundSafe(t, background, func() {
						a.pluginSearch(id, candidate)
					})
					return true
				}

			default:
				if id, itemID, sq, label, ok := a.matchPluginURL(candidate); ok {
					pm := pluginMode(id)
					title := pluginFirstNonEmpty(itemID, sq, label)
					t := a.browserTargetTab(pm, title, background)
					a.browserRunBackgroundSafe(t, background, func() {
						a.pluginSearch(id, candidate)
					})
					return true
				}
			}
		}
	}

	// 4. Plain keywords without prefix: search in active tab's mode.
	targetMode := a.mode
	if cur := a.browserActiveTab(); cur != nil && cur.mode != modeNone {
		targetMode = cur.mode
	}
	if targetMode == modeNone {
		targetMode = modeDouyin
	}
	t := a.browserTargetTab(targetMode, q, background)
	a.browserRunSearchInTab(t, targetMode, q, background)
	return true
}
