package app

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	livepkg "douyin/internal/live"
	"douyin/internal/plugin"
)

// The sidebars of every mode but 抖音 and B 站, which keep an order of their
// own too: what each lists, and which of it is hidden (#1540).

var (
	dockSpecHist      = dockSpec{id: dyDockHist, label: "历史", icon: iconHistory}
	dockSpecLocalFav  = dockSpec{id: dyDockLocalFav, label: "本地收藏", icon: iconStar}
	dockSpecDownloads = dockSpec{id: dyDockDownloads, label: "下载列表", icon: iconDownload}
)

// 聚合直播's two lists, as dockSpec.root.
const (
	liveDockFollows = iota
	liveDockHot
)

var modeDockCatalogs = map[appMode]*dockCatalog{
	modeTikTok: newDockCatalog([]dockSpec{
		dockSpecHist, dockSpecDownloads,
		{id: "tt-feed", icon: iconSpark, label: "For You", isPage: true, root: 0},
		{id: "tt-follow", icon: iconFollow, label: "关注", isPage: true, root: 1},
		{id: "tt-live", icon: iconLive, label: "直播", isPage: true, root: 2},
	}),
	modeHongguo: newDockCatalog([]dockSpec{
		dockSpecHist, dockSpecLocalFav, dockSpecDownloads, // #315
		{id: "orbit", icon: iconOrbit, label: "引力场", isPage: true, root: int(hgRootOrbit)},
		{id: "feed", icon: iconShuffle, label: "刷剧", isPage: true, root: int(hgRootFeed)},
		{id: "discover", icon: iconCompass, label: "发现", isPage: true, root: int(hgRootDiscover)},
		{id: "rank", icon: iconTrend, label: "榜单", isPage: true, root: int(hgRootRank)},
		{id: "filter", icon: iconGrid, label: "分类", isPage: true, root: int(hgRootFilter)},
		{id: "new", icon: iconSpark, label: "上新", isPage: true, root: int(hgRootNew)},
		{id: "track", icon: iconDrama, label: "追剧", isPage: true, root: int(hgRootTrack)},
	}),
	modeYouTube: newDockCatalog([]dockSpec{
		dockSpecHist, dockSpecLocalFav, dockSpecDownloads,
		{id: "home", icon: iconCompass, label: "首页", isPage: true, root: int(ytRootHome)},
		{id: "explore", icon: iconSpark, label: "探索", isPage: true, root: int(ytRootExplore)},
		{id: "subs", icon: iconFollow, label: "订阅", isPage: true, root: int(ytRootSubs)},
		{id: "live", icon: iconLive, label: "直播", isPage: true, root: int(ytRootLive)},
		{id: "mine", icon: iconUser, label: "我的", isPage: true, root: int(ytRootMine)},
	}),
	modeRenren: newDockCatalog([]dockSpec{
		dockSpecHist, dockSpecLocalFav,
		{id: "home", icon: iconCompass, label: "首页", isPage: true, root: int(rrRootHome)},
		{id: "filter", icon: iconGrid, label: "分类", isPage: true, root: int(rrRootFilter)},
		{id: "rank", icon: iconTrend, label: "榜单", isPage: true, root: int(rrRootRank)},
		{id: "mine", icon: iconUser, label: "我的", isPage: true, root: int(rrRootMine)},
	}),
	modeTVBox: newDockCatalog([]dockSpec{
		dockSpecHist, dockSpecLocalFav,
		{id: "discover", icon: iconCompass, label: "发现", isPage: true, root: int(tvRootDiscover)},
		{id: "vod", icon: iconGrid, label: "片库", isPage: true, root: int(tvRootVod)},
		{id: "remote", icon: iconFolder, label: "网盘", isPage: true, root: int(tvRootRemote)},
		{id: "live", icon: iconLive, label: "直播", isPage: true, root: int(tvRootLive)},
		{id: "mine", icon: iconUser, label: "我的", isPage: true, root: int(tvRootMine)},
		{id: "subs", icon: iconLayers, label: "片源"},
	}),
	modeFanqie:   newDockCatalog(fqRoots),
	modeXimalaya: newDockCatalog(xmDockSpecs()),
	modeLive:     newDockCatalog(liveDockSpecs()),
}

func liveDockSpecs() []dockSpec {
	specs := []dockSpec{
		{id: "follows", icon: iconFollow, label: "我的订阅", isPage: true, root: liveDockFollows},
		{id: "hot", icon: iconLive, label: "热门直播", isPage: true, root: liveDockHot},
	}
	for _, p := range liveFilterPlatforms {
		specs = append(specs, dockSpec{id: livePlatformDockID(p), label: livePlatformLabel(p)})
	}
	return specs
}

func livePlatformDockID(p livepkg.Platform) string { return "pf:" + string(p) }

// xmDockSpecs are xmRoots, two of which open one root: their root is the
// place in xmRoots.
func xmDockSpecs() []dockSpec {
	specs := make([]dockSpec, len(xmRoots))
	for i, it := range xmRoots {
		specs[i] = dockSpec{id: it.key, icon: it.icon, label: it.label, isPage: true, root: i}
	}
	return specs
}

const pluginDockChannel = "ch:" // before a channel's id, in its entry's

func pluginDockCatalog(p *pluginApp) *dockCatalog {
	specs := []dockSpec{dockSpecHist, dockSpecLocalFav}
	add := func(id string, icon *ui.SVG, label string, root pluginRootKind) {
		specs = append(specs, dockSpec{id: id, icon: icon, label: label, isPage: true, root: int(root)})
	}
	switch {
	case pluginIsFeed(p):
		for _, ch := range p.feedChannels() {
			add(pluginDockChannel+ch.ID, pluginFeedDockIcon(ch.ID), pluginFirstNonEmpty(ch.Title, ch.ID), pluginRootFeed)
		}
	case pluginIsTimeline(p):
		for _, ch := range p.waterfallChannels() {
			add(pluginDockChannel+ch.ID, pluginTimelineDockIcon(p, ch.ID), pluginFirstNonEmpty(ch.Title, ch.ID), pluginRootTimeline)
		}
	case pluginIsWaterfall(p):
		for _, ch := range p.waterfallChannels() {
			add(pluginDockChannel+ch.ID, pluginWaterfallChannelIcon(p, ch.ID), pluginFirstNonEmpty(ch.Title, ch.ID), pluginRootWaterfall)
		}
	default:
		for _, root := range p.availableRoots() {
			switch root {
			case pluginRootHome:
				add("home", iconCompass, "推荐", root)
			case pluginRootCatalog:
				add("catalog", iconGrid, onOff(p.hasCap(plugin.CapReader) || p.hasCap(plugin.CapComic), "分类", onOff(isRadioPlugin(p), "电台库", "影视库")), root)
			case pluginRootShortDrama:
				add("short", iconDrama, "短剧", root)
			case pluginRootCalendar:
				add("calendar", iconLater, "追剧周表", root)
			case pluginRootAISearch:
				add("ai", iconSpark, "AI 找片", root)
			}
		}
	}
	return newDockCatalog(specs)
}

// modeDockCatalog is what m's sidebar can list: for a plugin not opened yet,
// what its manifest names. It is nil for a mode without one.
func (a *app) modeDockCatalog(m appMode) *dockCatalog {
	if !m.isPlugin() {
		return modeDockCatalogs[m]
	}
	p := a.pluginOfMode(m)
	if p == nil {
		id := a.resolvePluginID(m)
		pm, ok := a.lookupPluginManifest(id)
		if !ok {
			return nil
		}
		p = &pluginApp{id: id, manifest: pm}
	}
	return pluginDockCatalog(p)
}

// modeDockLayout is cat with what m hides of it.
func (a *app) modeDockLayout(m appMode, cat *dockCatalog) dockLayout {
	l := dockLayout{catalog: cat}
	if ids := a.hiddenDocks[m.String()]; len(ids) > 0 {
		l.hidden = make(map[string]bool, len(ids))
		for _, id := range ids {
			l.hidden[id] = true
		}
	}
	return l
}

// setHiddenDock keeps ids as what m's sidebar hides. The map and its lists
// are never written to: the settings saved share them.
func (a *app) setHiddenDock(m appMode, ids []string) {
	next := maps.Clone(a.hiddenDocks)
	if next == nil {
		next = map[string][]string{}
	}
	if len(ids) == 0 {
		delete(next, m.String())
	} else {
		next[m.String()] = ids
	}
	if len(next) == 0 {
		next = nil
	}
	a.hiddenDocks = next
}

// hideDockEntry hides m's entry id, or shows it again. Ids cat does not
// have, as a plugin's channels while signed out, stay as they were.
func (a *app) hideDockEntry(m appMode, cat *dockCatalog, id string, hidden bool) {
	l := a.modeDockLayout(m, cat)
	l.hide(id, hidden, nil)
	a.setHiddenDock(m, slices.Sorted(maps.Keys(l.hidden)))
	if hidden {
		a.leaveHiddenDock(m, id)
	}
}

// parseHiddenDocks reads a settings file's hidden entries, by mode.
func parseHiddenDocks(saved map[string][]string) map[string][]string {
	var out map[string][]string
	for mode, ids := range saved {
		var kept []string
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" {
				kept = append(kept, id)
			}
		}
		if mode = strings.TrimSpace(mode); mode == "" || len(kept) == 0 {
			continue
		}
		if out == nil {
			out = map[string][]string{}
		}
		slices.Sort(kept)
		out[mode] = slices.Compact(kept)
	}
	return out
}

// dockState is how an entry stands in the open mode. One with no click is
// not there now.
type dockState struct {
	on    bool
	dot   string   // names what is new behind it
	tint  ui.Color // in place of the dock's, when set
	click func()
}

type dockItem struct {
	dockSpec
	dockState
}

// shownDock is what m's sidebar draws, top to bottom.
func (a *app) shownDock(m appMode, cat *dockCatalog, state func(dockSpec) dockState) []dockItem {
	items := make([]dockItem, 0, len(cat.order))
	pages := make([]string, 0, len(cat.order))
	for _, id := range cat.order {
		it := dockItem{dockSpec: cat.byID[id]}
		switch {
		case !it.isPage && id == dyDockHist:
			_, favs := cat.byID[dyDockLocalFav]
			it.on, it.click = a.hubUI.open && !(favs && a.hubUI.mode == hubPanelBookmarks), a.openHubHistory
		case !it.isPage && id == dyDockLocalFav:
			if a.localFavDockOff {
				continue
			}
			it.on, it.click = a.hubUI.open && a.hubUI.mode == hubPanelBookmarks, a.openHubBookmarks
		default:
			it.dockState = state(it.dockSpec)
		}
		if it.click == nil {
			continue
		}
		if it.isPage {
			pages = append(pages, id)
		}
		items = append(items, it)
	}
	l := a.modeDockLayout(m, cat)
	return slices.DeleteFunc(items, func(it dockItem) bool { return l.isHidden(it.id, pages) })
}

// modeDock draws m's sidebar.
func (a *app) modeDock(c *ui.Context, key string, m appMode, cat *dockCatalog, winH float32, tint ui.Color, state func(dockSpec) dockState) {
	items := a.shownDock(m, cat, state)
	divs := 0
	for i := 1; i < len(items); i++ {
		if items[i-1].isPage != items[i].isPage {
			divs++
		}
	}
	dock, look := a.dockFrame(c, key, winH, len(items), divs)
	dock.Children(func() {
		for i, it := range items {
			if i > 0 && items[i-1].isPage != it.isPage {
				ui.Box(c.Key(key+"-div-"+it.id)).Height(1).Margin(2, 10).Background(pal.hairline)
			}
			if dockRow(c, key+":"+it.id, it.icon, it.label, it.on, onOff(it.tint != ui.Color{}, it.tint, tint), look, it.dot) {
				it.click()
			}
		}
	})
}

// modeDockState reads and opens the entries of m, nil while m is not open.
func (a *app) modeDockState(m appMode) func(dockSpec) dockState {
	switch {
	case m == modeTikTok && a.isTikTok():
		return a.ttDockState
	case m == modeHongguo && a.hg != nil:
		return a.hgDockState(a.hg)
	case m == modeYouTube && a.yt != nil:
		return a.ytDockState(a.yt)
	case m == modeRenren && a.rr != nil:
		return a.rrDockState(a.rr)
	case m == modeTVBox && a.tv != nil:
		return a.tvDockState(a.tv)
	case m == modeFanqie && a.fq != nil:
		return a.fqDockState(a.fq)
	case m == modeXimalaya && a.xm != nil:
		return a.xmDockState(a.xm)
	case m == modeLive && a.ml != nil:
		return a.liveDockState(a.ml)
	case m.isPlugin():
		if p := a.pluginOfMode(m); p != nil {
			return a.pluginDockState(p)
		}
	}
	return nil
}

// leaveHiddenDock takes m from the page of its entry id, just hidden, to the
// first page its sidebar still shows. A page opened over it stays.
func (a *app) leaveHiddenDock(m appMode, id string) {
	if m == modeTikTok && !a.isTikTok() {
		if s := a.ttSnap; s != nil && len(s.pages) == 1 {
			s.pages = []*page{a.ttDockPage(s.pages[0], a.ttFeed, a.ttFollow, a.ttLive)}
		}
		return
	}
	cat, state := a.modeDockCatalog(m), a.modeDockState(m)
	if state == nil || cat == nil {
		return
	}
	sp := cat.byID[id]
	if !state(sp).on || !a.modeDockLayout(m, cat).isHidden(id, nil) {
		return
	}
	if m == modeLive && !sp.isPage {
		a.livePlatformPicked(a.ml, "")
		return
	}
	shown := m == a.mode || a.split.on && m == a.split.side
	if m == modeHongguo && a.hg.top() != nil && !(shown && a.hg.root == hgRootFeed) {
		return // 刷剧 is a player over its page: it goes with it
	}
	if !shown {
		a.landDock(m) // entering m loads it
		return
	}
	for _, it := range a.shownDock(m, cat, state) {
		if it.isPage {
			it.click()
			return
		}
	}
}

// shownDockRoot is cur, or the first page m's sidebar shows when it hides cur.
func (a *app) shownDockRoot(m appMode, cur int) int {
	cat := modeDockCatalogs[m]
	l := a.modeDockLayout(m, cat)
	first := -1
	for _, id := range cat.order {
		sp := cat.byID[id]
		if !sp.isPage || l.isHidden(id, nil) {
			continue
		}
		if sp.root == cur {
			return cur
		}
		if first < 0 {
			first = sp.root
		}
	}
	return onOff(first < 0, cur, first)
}

// landDock moves m, open but not on screen, off a page its sidebar hides.
func (a *app) landDock(m appMode) {
	switch m {
	case modeHongguo:
		a.landInstance(a.hg)
	case modeYouTube:
		a.landInstance(a.yt)
	case modeRenren:
		a.landInstance(a.rr)
	case modeTVBox:
		a.landInstance(a.tv)
	case modeFanqie:
		a.landInstance(a.fq)
	case modeXimalaya:
		a.landInstance(a.xm)
	case modeLive:
		a.landInstance(a.ml)
	default:
		a.landInstance(a.pluginOfMode(m))
	}
}

// landInstance has a mode's instance, new or off screen, start at a page its
// sidebar shows. It loads nothing.
func (a *app) landInstance(inst any) {
	switch x := inst.(type) {
	case *hgApp:
		x.root = hgRootKind(a.shownDockRoot(modeHongguo, int(x.root)))
	case *ytApp:
		x.root = ytRootKind(a.shownDockRoot(modeYouTube, int(x.root)))
	case *rrApp:
		x.root = rrRootKind(a.shownDockRoot(modeRenren, int(x.root)))
	case *tvApp:
		x.root = tvRootKind(a.shownDockRoot(modeTVBox, int(x.root)))
	case *fqApp:
		x.root = fqRootKind(a.shownDockRoot(modeFanqie, int(x.root)))
	case *xmApp:
		cur := slices.IndexFunc(xmRoots, func(r xmRootSpec) bool { return x.atRoot(r) })
		if to := a.shownDockRoot(modeXimalaya, cur); to != cur {
			x.root, x.subTab = xmRoots[to].root, xmRoots[to].tab
		}
	case *liveApp:
		x.hot.open = a.shownDockRoot(modeLive, onOff(x.hot.open, liveDockHot, liveDockFollows)) == liveDockHot
	case *pluginApp:
		if x == nil {
			return
		}
		cat, state := pluginDockCatalog(x), a.pluginDockState(x)
		l := a.modeDockLayout(x.mode(), cat)
		first := ""
		for _, id := range cat.order {
			sp := cat.byID[id]
			if !sp.isPage || l.isHidden(id, nil) {
				continue
			}
			if state(sp).on {
				return
			}
			if first == "" {
				first = id
			}
		}
		if first == "" {
			return
		}
		x.root = pluginRootKind(cat.byID[first].root)
		if ch, ok := strings.CutPrefix(first, pluginDockChannel); ok {
			if pluginIsFeed(x) {
				x.feed.chanID = ch
			} else {
				x.wf.chanID = ch
			}
		}
	}
}

// pluginChannelsRead settles p on a channel its sidebar shows, once the
// plugin has named its channels and the one it was at is not among them.
func (a *app) pluginChannelsRead(p *pluginApp, chans []plugin.ChannelSpec, at string) {
	there := slices.ContainsFunc(chans, func(ch plugin.ChannelSpec) bool { return ch.ID == at })
	if there && a.startPages[p.mode().String()] == pluginDockChannel+at {
		a.pluginEnsureLoadedFor(p) // its 启动页, there only now (#1568)
		return
	}
	if len(a.hiddenDocks[p.mode().String()]) == 0 || there || len(p.stack) > 0 {
		return
	}
	a.landInstance(p)
	a.pluginEnsureLoadedFor(p)
}

// dockLayoutOf is what m's sidebar can list and what it hides of it: false
// for a mode without one, and for 抖音, whose pages are not its roots.
func (a *app) dockLayoutOf(m appMode) (dockLayout, bool) {
	if m == modeBili {
		return *a.biliLayout(), true
	}
	cat := a.modeDockCatalog(m)
	if cat == nil {
		return dockLayout{}, false
	}
	return a.modeDockLayout(m, cat), true
}

// startRoot is the root of m's 启动页 (#1568), or cur when it has none.
func (a *app) startRoot(m appMode, cur int) int {
	if l, ok := a.dockLayoutOf(m); ok {
		if sp, ok := l.catalog.byID[a.startPages[m.String()]]; ok && sp.isPage {
			return sp.root
		}
	}
	return cur
}

// startInstance has a mode's new instance start at the mode's 启动页, or at
// another page its sidebar shows. It loads nothing.
func (a *app) startInstance(inst any) {
	switch x := inst.(type) {
	case *hgApp:
		x.root = hgRootKind(a.startRoot(modeHongguo, int(x.root)))
	case *ytApp:
		x.root = ytRootKind(a.startRoot(modeYouTube, int(x.root)))
	case *rrApp:
		x.root = rrRootKind(a.startRoot(modeRenren, int(x.root)))
	case *tvApp:
		x.root = tvRootKind(a.startRoot(modeTVBox, int(x.root)))
	case *fqApp:
		x.root = fqRootKind(a.startRoot(modeFanqie, int(x.root)))
	case *xmApp:
		if i := a.startRoot(modeXimalaya, -1); i >= 0 {
			x.root, x.subTab = xmRoots[i].root, xmRoots[i].tab
		}
	case *liveApp:
		x.hot.open = a.startRoot(modeLive, liveDockFollows) == liveDockHot
	case *pluginApp:
		id := a.startPages[x.mode().String()]
		sp, known := pluginDockCatalog(x).byID[id]
		if ch, ok := strings.CutPrefix(id, pluginDockChannel); ok {
			if pluginIsFeed(x) {
				x.feed.chanID = ch
			} else {
				x.wf.chanID = ch
			}
			if !known {
				return // one there only signed in: pluginChannelsRead settles it
			}
		} else if known && sp.isPage {
			x.root = pluginRootKind(sp.root)
		}
	}
	a.landInstance(inst)
}

// setStartPage has m open on its page id from the next launch, "" for the one
// it opens on by itself. The map is never written to: the settings saved
// share it.
func (a *app) setStartPage(m appMode, id string) {
	next := maps.Clone(a.startPages)
	if next == nil {
		next = map[string]string{}
	}
	next[m.String()] = id
	a.startPages = parseStartPages(next)
}

// parseStartPages reads a settings file's start pages, by mode.
func parseStartPages(saved map[string]string) map[string]string {
	var out map[string]string
	for mode, id := range saved {
		if mode, id = strings.TrimSpace(mode), strings.TrimSpace(id); mode == "" || id == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[mode] = id
	}
	return out
}

// startPageRow is m's 启动页 in 设置: one of the pages its sidebar shows.
func (a *app) startPageRow(c *ui.Context, row func(string, string, func()), m appMode) {
	l, ok := a.dockLayoutOf(m)
	if !ok {
		return
	}
	ids, labels, cur := []string{""}, []string{"默认"}, "默认"
	for _, id := range l.ordered() {
		if sp := l.catalog.byID[id]; sp.isPage && !l.isHidden(id, nil) {
			ids, labels = append(ids, id), append(labels, sp.label)
			if id == a.startPages[m.String()] {
				cur = sp.label
			}
		}
	}
	if len(ids) < 3 {
		return // a single page leaves nothing to choose
	}
	row("启动页", "进入这个频道时先打开的页面，下次启动或新开标签页时生效", func() {
		if trSelect(c.Key("startPage:"+m.String()), &cur, labels).Width(140).Label(tl("启动页选择")).Changed() {
			if i := slices.Index(labels, cur); i >= 0 {
				a.setStartPage(m, ids[i])
			}
		}
	})
}

// ttStartPage is the one of TikTok's pages it opens on.
func (a *app) ttStartPage(feed, follow, live *page) *page {
	return a.ttDockPage([]*page{feed, follow, live}[a.startRoot(modeTikTok, 0)], feed, follow, live)
}

// ttDockPage is cur, or the first of TikTok's pages its sidebar shows when it
// hides cur.
func (a *app) ttDockPage(cur, feed, follow, live *page) *page {
	pages := []*page{feed, follow, live}
	if i := slices.Index(pages, cur); i >= 0 {
		if p := pages[a.shownDockRoot(modeTikTok, i)]; p != nil {
			return p
		}
	}
	return cur
}

// sidebarSettings is 设置 → 外观与窗口's list of a mode's sidebar entries,
// one mode at a time: the one in use, until another is chosen (#1540).
func (a *app) sidebarSettings(s *settingsUI) {
	c := s.c
	s.group("侧栏条目", func() {
		modes := slices.DeleteFunc(a.modes.ordered(), func(m appMode) bool {
			return m != modeDouyin && m != modeBili && a.modeDockCatalog(m) == nil
		})
		at := slices.Index(modes, a.sidebarMode)
		if !a.sidebarModeSet || at < 0 {
			at = max(slices.Index(modes, a.mode), 0)
		}
		labels := make([]string, len(modes))
		for i, m := range modes {
			labels[i] = a.modeAboutOf(m).short
			if slices.Contains(labels[:i], labels[i]) { // two plugins of one name
				labels[i] += " (" + m.String() + ")"
			}
		}
		s.row("选择模式", "每个模式和插件分别设置左侧栏显示哪些入口，至少保留一个页面", func() {
			choice := labels[at]
			if trSelect(c.Key("sidebarMode"), &choice, labels).Width(176).Label(tl("侧栏条目的模式")).Changed() {
				if i := slices.Index(labels, choice); i >= 0 {
					a.sidebarMode, a.sidebarModeSet = modes[i], true
				}
			}
		})
		if s.searching() {
			return
		}
		switch m := modes[at]; m {
		case modeDouyin:
			a.dyDock.rows(c, s, "look-dy-dock", dyDockResetNote, a.dyDockAvailablePages(), a.leaveHiddenDockPage)
		case modeBili:
			a.biliLayout().rows(c, s, "look-bili-dock", biliDockResetNote, nil, a.leaveHiddenBiliPage)
		default:
			a.modeDockRows(s, m)
		}
	})
}

func (a *app) modeDockRows(s *settingsUI, m appMode) {
	c := s.c
	cat := a.modeDockCatalog(m)
	l := a.modeDockLayout(m, cat)
	lastPageShown := l.visiblePageCount(nil) <= 1
	for _, id := range cat.order {
		sp := cat.byID[id]
		shown, locked, note := !l.isHidden(id, nil), false, sp.note
		switch {
		case id == dyDockLocalFav && !sp.isPage && a.localFavDockOff:
			shown, locked, note = false, true, "已由上方「侧栏显示本地收藏」统一隐藏"
		case sp.isPage && shown:
			locked = lastPageShown
		}
		s.row(sp.label, note, func() {
			if ui.Switch(c.Key("sidebar:"+m.String()+":"+id), &shown).Label(tl("显示 " + sp.label)).Disabled(locked).Changed() {
				a.hideDockEntry(m, cat, id, !shown)
			}
		})
	}
	if len(a.hiddenDocks[m.String()]) > 0 {
		s.row("重置侧栏", "显示这个模式的所有侧栏入口", func() {
			if ui.Button(c.Key("sidebar-reset"), tl("恢复默认")).Clicked() {
				a.setHiddenDock(m, nil)
			}
		})
	}
}
