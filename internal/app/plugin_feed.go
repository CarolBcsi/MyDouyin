package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

// plugin_feed.go is the desktop split-pane reader for a plugin whose manifest
// says "layout": "feed" (MyZhihu):
//   - Left dock: unified MyDouyin sidebar dock hosting channels (关注 / 推荐 /
//     热榜 / 专栏 / 圈子 / 视频 / 主页) and history, matching all other modes.
//   - Top bar: brand switcher (or narrow back), centered pill search box
//     (with 大家都在搜 in the search dropdown), and the scale pill
//     alongside the account and settings controls.
//   - Left pane: dense independently scrollable feed list (or drilled-in answer
//     list for a question, with ← 返回 to restore the feed in place).
//   - Right pane: clean reading canvas with immediate full content and a
//     minimal sticky bottom action bar (‹ 1 / N › when multi-answer + vote,
//     collect, comment toggle).
//   - Comments pane: docked 3rd column on wide windows (>=1240px) or right-side
//     overlay drawer on medium/narrow/focus windows.

const (
	pluginFeedWideMinW           = 1240
	pluginFeedNarrowMaxW         = 860
	pluginFeedListW              = 388
	pluginFeedListMedW           = 338
	pluginFeedCmW                = 352
	pluginFeedSheetMaxW          = 710
	pluginFeedHotPerPage         = 10
	pluginFeedPageLimit          = 15
	pluginFeedHeaderH    float32 = 44
	pluginFeedFooterH    float32 = 52

	// The panes' bars float this far in from their edges, but for the top one,
	// where content would peek out above the header; content scrolls under
	// them, coming to rest clear of them.
	feedBarInset  float32 = 8
	feedBarRight          = feedBarInset + barGutter // clear of the scrollbar, in line with the content
	feedHeadClear         = pluginFeedHeaderH + feedBarInset
	feedFootClear         = feedBarInset + pluginFeedFooterH + feedBarInset
)

var (
	iconVoteUp    = fillIcon(`<path d="M12 6 4.5 17h15z"/>`)
	iconVoteDown  = fillIcon(`<path d="M12 18 4.5 7h15z"/>`)
	iconFlame     = fillIcon(`<path d="M12.9 2.3c.5 2.9-.9 4.7-2.2 6.2-1.2 1.3-2.4 2.6-2.4 4.8 0 1.4.8 2.6 2 3.1-.5-.8-.6-1.8-.1-2.8.4-.9 1.1-1.5 1.8-2.2.5 1.3 1.7 2.2 1.7 3.9 0 1.1-.5 2-1.2 2.7 2.8-.7 4.9-3.3 4.9-6.4 0-3.6-2.2-6.9-4.5-9.3zM7.6 9.6C5.9 11.2 5 13.1 5 15.1c0 3.6 3 6.5 6.8 6.5.8 0 1.5-.1 2.2-.4-1.4-.4-2.4-1.7-2.4-3.2 0-1.1.4-2.1 1.1-2.9-1.1.4-2.2.1-2.8-.8-.6-.8-.6-2-.1-3-.7.4-1.5.9-2.2 1.3z"/>`)
	iconFlameLine = strokeIcon(`<path d="M8.5 14.5A2.5 2.5 0 0 0 11 12c0-1.38-.5-2-1-3-1.072-2.143-.224-4.054 2-6 .5 2.5 2 4.9 4 6.5 2 1.6 3 3.5 3 5.5a7 7 0 1 1-14 0c0-1.153.433-2.294 1-3a2.5 2.5 0 0 0 2.5 2.5z"/>`)
	iconBookOpen  = strokeIcon(`<path d="M2 5.5A2.5 2.5 0 0 1 4.5 3H12v17H4.5A2.5 2.5 0 0 0 2 22.5z"/><path d="M22 5.5A2.5 2.5 0 0 0 19.5 3H12v17h7.5a2.5 2.5 0 0 1 2.5 2.5z"/>`)
	iconFeedFocus = strokeIcon(`<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M9 4v16"/>`)
	iconFeedNext  = strokeIcon(`<path d="m9 18 6-6-6-6"/>`)
)

// pluginFeed holds a feed-layout plugin's channels, split-pane selection,
// question drill-down, cached chapter bodies, comments, and optimistic votes.
type pluginFeed struct {
	chans       []plugin.ChannelSpec
	chansAuth   int8 // 1 signed out, 2 signed in
	chansBusy   bool
	chanID      string
	lists       map[string]*pluginCardList
	scroll      ui.ScrollState
	scrollOwner string

	selByScope      map[string]string
	readIDs         map[string]bool
	shown           map[string][]string // per account, the IDs 推荐 showed (feed_seen.go)
	focusMode       bool
	commentsOpen    bool
	narrowReading   bool
	wantSearchFocus bool

	readerScroll ui.ScrollState
	readerOwner  string
	cmScroll     ui.ScrollState
	cmOwner      string
	descExpanded map[string]bool

	hotSearch        []plugin.CatalogCard
	hotSearchLoaded  bool
	hotSearchLoading bool
	hotSearchErr     string
	hotSearchPage    int
	hotSearchGen     int

	qStates   map[string]*pluginFeedQState
	qAnsIdx   map[string]int
	drill     *pluginFeedDrill
	galStates map[string]*pluginFeedGalState

	expanded map[string]*pluginFeedExpanded
	comments map[string]*pluginFeedCommentBox
	votes    map[string]*pluginFeedVote
}

type pluginFeedGalState struct {
	detail  *plugin.WorkDetail
	loading bool
	err     string
	gen     int
}

type pluginFeedQState struct {
	qid     string
	detail  *plugin.WorkDetail
	answers *pluginCardList
	loading bool
	err     string
	gen     int
}

type pluginFeedDrill struct {
	qid         string
	originTitle string
	originCard  plugin.CatalogCard
	selectedID  string
	scroll      ui.ScrollState
}

type pluginFeedExpanded struct {
	open    bool
	loading bool
	err     string
	chapter *plugin.ChapterContent
	gen     int
}

type pluginFeedCommentBox struct {
	open       bool
	sortLatest bool
	cm         *pluginComments
}

type pluginFeedVote struct {
	voted     bool
	downvoted bool
	collected bool
	delta     int64
	busyLike  bool
	busyCol   bool
	err       string
}

// pluginFeedQuestion backs a directly pushed question page (e.g. from URL or
// hot search click), rendered with the same split-pane answer reader.
type pluginFeedQuestion struct {
	qid          string
	card         plugin.CatalogCard
	detail       *plugin.WorkDetail
	answers      *pluginCardList
	selectedID   string
	descExpanded bool
	loading      bool
	err          string
	scroll       ui.ScrollState
	gen          int
}

func pluginIsFeed(p *pluginApp) bool {
	return p != nil && p.manifest.Layout == plugin.LayoutFeed
}

func pluginFeedDockIcon(id string) *ui.SVG {
	switch id {
	case "follow":
		return iconFollow
	case "recommend":
		return iconCompass
	case "hot":
		return iconFlameLine
	case "column":
		return iconBookOpen
	case "pin":
		return iconFriends
	case "zvideo", "video":
		return iconFilm
	case "me":
		return iconUser
	default:
		return iconGrid
	}
}

func (a *app) pluginFeedAvailW(c *ui.Context) float32 {
	winW, _ := a.roomSize(c)
	return max(float32(320), winW-a.pageLeft()-10)
}

func (f *pluginFeed) commentInputFocused(c *ui.Context) bool {
	if f == nil || !f.commentsOpen {
		return false
	}
	for _, box := range f.comments {
		if box != nil && box.cm != nil && c.Focused(box.cm.inputBox) {
			return true
		}
	}
	return false
}

func (p *pluginApp) feedChannels() []plugin.ChannelSpec {
	if len(p.feed.chans) > 0 {
		return p.feed.chans
	}
	return p.manifest.Channels
}

func (p *pluginApp) feedChannel() (plugin.ChannelSpec, bool) {
	chans := p.feedChannels()
	if p.feed.chanID != "" {
		for _, ch := range chans {
			if ch.ID == p.feed.chanID {
				return ch, true
			}
		}
	}
	for _, ch := range chans {
		if ch.ID == "recommend" {
			return ch, true
		}
	}
	if len(chans) > 0 {
		return chans[0], true
	}
	return plugin.ChannelSpec{}, false
}

// feedTab is the filter chanID's tabs set and the tab it is at, both empty for
// a channel without tabs. The tabs work as a waterfall channel's do.
func (p *pluginApp) feedTab(chanID string) (key, tab string) {
	for _, ch := range p.feedChannels() {
		if ch.ID == chanID {
			key, _ = waterfallTabs(ch)
			return key, p.waterfallTab(ch)
		}
	}
	return "", ""
}

// feedListID names the list chanID shows, one for each of its tabs.
func (p *pluginApp) feedListID(chanID string) string {
	if _, tab := p.feedTab(chanID); tab != "" {
		return chanID + ":" + tab
	}
	return chanID
}

func (p *pluginApp) feedList(chanID string) *pluginCardList {
	if p.feed.lists == nil {
		p.feed.lists = map[string]*pluginCardList{}
	}
	id := p.feedListID(chanID)
	l := p.feed.lists[id]
	if l == nil {
		l = newPluginCardList()
		p.feed.lists[id] = l
	}
	return l
}

func (p *pluginApp) feedExpanded(cardID string) *pluginFeedExpanded {
	if p.feed.expanded == nil {
		p.feed.expanded = map[string]*pluginFeedExpanded{}
	}
	exp := p.feed.expanded[cardID]
	if exp == nil {
		exp = &pluginFeedExpanded{}
		p.feed.expanded[cardID] = exp
	}
	return exp
}

func (p *pluginApp) feedCommentBox(cardID string) *pluginFeedCommentBox {
	if p.feed.comments == nil {
		p.feed.comments = map[string]*pluginFeedCommentBox{}
	}
	box := p.feed.comments[cardID]
	if box == nil {
		box = &pluginFeedCommentBox{cm: newPluginComments(cardID)}
		p.feed.comments[cardID] = box
	}
	return box
}

func (p *pluginApp) feedVote(cardID string) *pluginFeedVote {
	if p.feed.votes == nil {
		p.feed.votes = map[string]*pluginFeedVote{}
	}
	v := p.feed.votes[cardID]
	if v == nil {
		v = &pluginFeedVote{}
		p.feed.votes[cardID] = v
	}
	return v
}

func (p *pluginApp) feedQState(qid string) *pluginFeedQState {
	if p.feed.qStates == nil {
		p.feed.qStates = map[string]*pluginFeedQState{}
	}
	qs := p.feed.qStates[qid]
	if qs == nil {
		qs = &pluginFeedQState{qid: qid, answers: newPluginCardList()}
		p.feed.qStates[qid] = qs
	}
	return qs
}

func (p *pluginApp) feedMarkRead(id string) {
	if id == "" {
		return
	}
	if p.feed.readIDs == nil {
		p.feed.readIDs = map[string]bool{}
	}
	p.feed.readIDs[id] = true
}

func (p *pluginApp) feedSelectedID(scope string, items []plugin.CatalogCard) string {
	if len(items) == 0 {
		return ""
	}
	if p.feed.selByScope != nil {
		if id := p.feed.selByScope[scope]; id != "" {
			for _, it := range items {
				if it.ID == id {
					return id
				}
			}
		}
	}
	if p.feed.selByScope == nil {
		p.feed.selByScope = map[string]string{}
	}
	p.feed.selByScope[scope] = items[0].ID
	p.feedMarkRead(items[0].ID)
	return items[0].ID
}

func (p *pluginApp) feedSetSelected(scope, id string) {
	if p.feed.selByScope == nil {
		p.feed.selByScope = map[string]string{}
	}
	p.feed.selByScope[scope] = id
	p.feedMarkRead(id)
}

func (a *app) pluginFeedEnsure(p *pluginApp) {
	if p == nil || p.inst == nil {
		return
	}
	a.pluginEnsureEmojis(p)
	if p.hasCap(plugin.CapCookieAuth) && !p.authChecked {
		return
	}
	if st := pluginAuthState(p); p.feed.chansAuth != st && !p.feed.chansBusy {
		a.pluginFeedLoadChannels(p, st)
	}
	if !p.feed.hotSearchLoaded && !p.feed.hotSearchLoading && p.feed.hotSearchErr == "" {
		a.pluginFeedLoadHotSearch(p)
	}
	ch, ok := p.feedChannel()
	if !ok {
		return
	}
	if l := p.feedList(ch.ID); !l.loaded && !l.loading && l.err == "" {
		a.pluginFeedLoad(p, ch.ID, false)
	}
}

func (a *app) pluginFeedOnAuthChanged(p *pluginApp) {
	if !pluginIsFeed(p) {
		return
	}
	p.feed.chansAuth = 0
	p.feed.lists = map[string]*pluginCardList{}
	p.feed.expanded = map[string]*pluginFeedExpanded{}
	p.feed.qStates = map[string]*pluginFeedQState{}
	p.feed.qAnsIdx = map[string]int{}
	p.feed.drill = nil
	p.feed.hotSearchLoaded = false
	p.feed.hotSearchErr = ""
	p.feed.hotSearchPage = 0
	a.pluginFeedLoadHotSearch(p)
	if ch, ok := p.feedChannel(); ok {
		a.pluginFeedLoad(p, ch.ID, false)
	}
	if top := p.top(); top != nil && top.kind == pluginPageFeedQuestion && top.feedQ != nil {
		a.pluginFeedLoadQuestion(p, top.feedQ)
	}
}

func (a *app) pluginFeedLoadChannels(p *pluginApp, st int8) {
	p.feed.chansBusy = true
	inst := p.inst
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		specs, err := inst.Channels(ctx)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			p.feed.chansBusy = false
			p.feed.chansAuth = st
			if err == nil && len(specs) > 0 {
				p.feed.chans = specs
				a.pluginChannelsRead(p, specs, p.feed.chanID)
			}
		})
	}()
}

func (a *app) pluginFeedLoad(p *pluginApp, chanID string, more bool) {
	limit := pluginFeedPageLimit
	if chanID == "hot" {
		limit = 50
	}
	q := plugin.BrowseQuery{Kind: chanID, Limit: limit}
	if key, tab := p.feedTab(chanID); key != "" {
		q.Filters = map[string]string{key: tab}
	}
	if self := p.tl.selfProf; chanID == "me" && self != nil && self.prof == nil {
		a.pluginLoadUserProfile(p, self) // it failed before
	}
	a.pluginFeedLoadPage(p, p.feedList(chanID), q, more)
}

func (a *app) pluginFeedLoadPage(p *pluginApp, l *pluginCardList, q plugin.BrowseQuery, more bool) {
	if l.loading || p.inst == nil {
		return
	}
	reqPage := 1
	if more {
		if !l.hasMore {
			return
		}
		reqPage = max(1, l.page)
	} else {
		l.reset()
	}
	l.loading = true
	l.err = ""
	gen := l.gen
	q.Page = reqPage
	inst := p.inst
	// 推荐 leaves out what it showed the account before (feed_seen.go).
	var shown map[string]bool
	if q.Kind == "recommend" && p.authInfo.SignedIn {
		shown = map[string]bool{}
		for _, id := range a.pluginFeedShown(p) {
			shown[id] = true
		}
	}
	go func() {
		var cards []plugin.CatalogCard
		var res plugin.BrowsePage
		var err error
		for range feedShownMaxPages {
			ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
			res, err = inst.BrowseCatalog(ctx, q)
			cancel()
			if err != nil {
				break
			}
			q.Page++
			cards = append(cards, res.Cards...)
			// An empty page with more after it is not the end either: 赞同 finds
			// its cards among everything else the user did.
			if !res.HasMore || slices.ContainsFunc(cards, func(card plugin.CatalogCard) bool { return !shown[card.ID] }) {
				break
			}
		}
		a.post(func() {
			if !a.pluginAlive(p) || l.gen != gen {
				return
			}
			l.loading = false
			if err != nil {
				l.err = err.Error()
				return
			}
			l.loaded = true
			// Pages of nothing but what was shown stand as they came, rather
			// than leave the list empty.
			if fresh := slices.DeleteFunc(slices.Clone(cards), func(card plugin.CatalogCard) bool { return shown[card.ID] }); len(fresh) > 0 {
				cards = fresh
			}
			from := len(l.items)
			added := l.appendUnique(cards)
			if shown != nil {
				a.keepPluginFeedShown(p, l.items[from:])
			}
			l.page = q.Page
			l.hasMore = res.HasMore && (added > 0 || len(cards) == 0)
		})
	}()
}

func (a *app) pluginFeedLoadHotSearch(p *pluginApp) {
	if p == nil || p.inst == nil || p.feed.hotSearchLoading {
		return
	}
	p.feed.hotSearchLoading = true
	p.feed.hotSearchErr = ""
	p.feed.hotSearchGen++
	gen := p.feed.hotSearchGen
	inst := p.inst
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		res, err := inst.BrowseCatalog(ctx, plugin.BrowseQuery{
			Page:    1,
			Limit:   30,
			Filters: map[string]string{"list": "hot_search"},
		})
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) || p.feed.hotSearchGen != gen {
				return
			}
			p.feed.hotSearchLoading = false
			if err != nil {
				p.feed.hotSearchErr = err.Error()
				return
			}
			p.feed.hotSearchLoaded = true
			p.feed.hotSearch = res.Cards
			p.feed.hotSearchPage = 0
		})
	}()
}

func (a *app) pluginFeedSelect(p *pluginApp, chanID string) {
	hadDrill := p.feed.drill != nil
	p.feed.drill = nil
	p.feed.narrowReading = false
	if len(p.stack) == 0 && p.root == pluginRootFeed {
		if cur, ok := p.feedChannel(); ok && cur.ID == chanID {
			if hadDrill {
				return
			}
			p.feed.scrollOwner = ""
			a.pluginFeedLoad(p, chanID, false)
			return
		}
	}
	for len(p.stack) > 0 {
		a.pluginPopFor(p)
	}
	p.root = pluginRootFeed
	p.feed.chanID = chanID
	a.pluginEnsureLoadedFor(p)
}

func (a *app) pluginFeedEnsureChapter(p *pluginApp, cardID string) *pluginFeedExpanded {
	exp := p.feedExpanded(cardID)
	exp.open = true
	if exp.chapter == nil && !exp.loading && exp.err == "" {
		a.pluginFeedLoadChapter(p, exp, cardID, "")
	}
	return exp
}

func (a *app) pluginFeedLoadChapter(p *pluginApp, exp *pluginFeedExpanded, bookID, itemID string) {
	cr := pluginReaderOf(p)
	if cr == nil || exp.loading {
		return
	}
	exp.loading = true
	exp.err = ""
	exp.gen++
	gen := exp.gen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		ch, err := cr.ReadChapter(ctx, bookID, itemID)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) || exp.gen != gen {
				return
			}
			exp.loading = false
			if err != nil {
				exp.err = err.Error()
				return
			}
			exp.chapter = &ch
		})
	}()
}

func (a *app) pluginFeedEnsureGalleryDetail(p *pluginApp, cardID string) *pluginFeedGalState {
	if p == nil || cardID == "" {
		return nil
	}
	if p.feed.galStates == nil {
		p.feed.galStates = map[string]*pluginFeedGalState{}
	}
	gs := p.feed.galStates[cardID]
	if gs == nil {
		gs = &pluginFeedGalState{}
		p.feed.galStates[cardID] = gs
	}
	if gs.detail == nil && !gs.loading && gs.err == "" && p.inst != nil {
		gs.loading = true
		gs.gen++
		gen := gs.gen
		inst := p.inst
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
			det, err := inst.Detail(ctx, cardID)
			cancel()
			a.post(func() {
				if !a.pluginAlive(p) || gs.gen != gen {
					return
				}
				gs.loading = false
				if err != nil {
					gs.err = err.Error()
					return
				}
				gs.detail = &det
			})
		}()
	}
	return gs
}

func feedImageButtonLabel(idx, total int) string {
	if total <= 1 {
		return tl("查看图片")
	}
	return fmt.Sprintf(tl("查看图片 %d/%d"), idx+1, total)
}

func (a *app) pluginFeedEnsureQDetail(p *pluginApp, qid string) *pluginFeedQState {
	qs := p.feedQState(qid)
	if qs.detail == nil && !qs.loading && qs.err == "" && p.inst != nil && p.hasCap(plugin.CapDetail) {
		qs.loading = true
		qs.gen++
		gen := qs.gen
		inst := p.inst
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
			det, err := inst.Detail(ctx, qid)
			cancel()
			a.post(func() {
				if !a.pluginAlive(p) || qs.gen != gen {
					return
				}
				qs.loading = false
				if err != nil {
					qs.err = err.Error()
					return
				}
				qs.detail = &det
			})
		}()
	}
	return qs
}

func (a *app) pluginFeedEnsureQState(p *pluginApp, qid string) *pluginFeedQState {
	qs := a.pluginFeedEnsureQDetail(p, qid)
	if !qs.answers.loaded && !qs.answers.loading && qs.answers.err == "" {
		a.pluginFeedLoadPage(p, qs.answers, plugin.BrowseQuery{Filters: map[string]string{"list": qid}}, false)
	}
	return qs
}

func (a *app) pluginFeedEnterDrill(p *pluginApp, qid, originTitle string, originCard plugin.CatalogCard) {
	if p == nil || !strings.HasPrefix(qid, "question:") {
		return
	}
	selID := ""
	if strings.HasPrefix(originCard.ID, "answer:") {
		selID = originCard.ID
	}
	p.feed.drill = &pluginFeedDrill{
		qid:         qid,
		originTitle: originTitle,
		originCard:  originCard,
		selectedID:  selID,
	}
	a.pluginFeedEnsureQState(p, qid)
}

func feedDrillItems(drill *pluginFeedDrill, qs *pluginFeedQState) []plugin.CatalogCard {
	if drill == nil {
		return nil
	}
	var out []plugin.CatalogCard
	hasOrigin := strings.HasPrefix(drill.originCard.ID, "answer:")
	if hasOrigin {
		out = append(out, drill.originCard)
	}
	if qs != nil && qs.answers != nil {
		for _, it := range qs.answers.items {
			if hasOrigin && it.ID == drill.originCard.ID {
				continue
			}
			out = append(out, it)
		}
	}
	return out
}

func (a *app) pluginFeedToggleVote(p *pluginApp, workID string, wantUp bool) {
	if !p.authInfo.SignedIn {
		a.pluginOpenAuth(p)
		return
	}
	v := p.feedVote(workID)
	if v.busyLike {
		return
	}
	ia, ok := p.inst.(plugin.Interactor)
	if !ok || !p.hasCap(plugin.CapInteract) {
		return
	}
	prevVoted, prevDown, prevDelta := v.voted, v.downvoted, v.delta
	var on bool
	if wantUp {
		v.voted = !v.voted
		v.downvoted = false
		on = v.voted
		v.delta += onOff(on, int64(1), -1)
	} else {
		if v.voted {
			v.voted = false
			v.delta--
			on = false
		} else {
			v.downvoted = !v.downvoted
			return
		}
	}
	v.busyLike = true
	v.err = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		err := ia.Interact(ctx, workID, plugin.InteractLike, on)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			v.busyLike = false
			if err != nil {
				v.voted, v.downvoted, v.delta = prevVoted, prevDown, prevDelta
				v.err = err.Error()
			}
		})
	}()
}

func (a *app) pluginFeedToggleCollect(p *pluginApp, workID string) {
	if !p.authInfo.SignedIn {
		a.pluginOpenAuth(p)
		return
	}
	v := p.feedVote(workID)
	if v.busyCol {
		return
	}
	ia, ok := p.inst.(plugin.Interactor)
	if !ok || !p.hasCap(plugin.CapInteract) {
		return
	}
	v.collected = !v.collected
	on := v.collected
	v.busyCol = true
	v.err = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		err := ia.Interact(ctx, workID, plugin.InteractCollect, on)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			v.busyCol = false
			if err != nil {
				v.collected = !on
				v.err = err.Error()
			}
		})
	}()
}

func feedCommentLikeState(p *pluginApp, commentID string, origLiked bool, origCount int64) (liked bool, count int64) {
	liked = origLiked
	count = origCount
	if p != nil && p.feed.votes != nil {
		if v := p.feed.votes["comment:"+commentID]; v != nil && v.delta != 0 {
			liked = v.delta > 0
			count = max(int64(0), origCount+v.delta)
		}
	}
	return liked, count
}

func (a *app) pluginFeedToggleCommentLike(p *pluginApp, commentID string, origLiked bool) {
	if !p.authInfo.SignedIn {
		a.pluginOpenAuth(p)
		return
	}
	key := "comment:" + commentID
	v := p.feedVote(key)
	if v.busyLike {
		return
	}
	ia, ok := p.inst.(plugin.Interactor)
	if !ok || !p.hasCap(plugin.CapInteract) {
		return
	}
	curLiked := origLiked
	if v.delta != 0 {
		curLiked = v.delta > 0
	}
	wantOn := !curLiked
	prevVoted, prevDelta := v.voted, v.delta
	v.voted = wantOn
	if wantOn == origLiked {
		v.delta = 0
	} else if wantOn {
		v.delta = 1
	} else {
		v.delta = -1
	}
	v.busyLike = true
	v.err = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		err := ia.Interact(ctx, key, plugin.InteractLike, wantOn)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			v.busyLike = false
			if err != nil {
				v.voted, v.delta = prevVoted, prevDelta
				v.err = err.Error()
			}
		})
	}()
}

func (a *app) pluginFeedOpenQuestion(p *pluginApp, qid string, card plugin.CatalogCard) {
	if p == nil || strings.TrimSpace(qid) == "" {
		return
	}
	qCard := card
	qCard.ID = qid
	qCard.WorkID = qid
	qCard.ContentKind = "question"
	fq := &pluginFeedQuestion{
		qid:     qid,
		card:    qCard,
		answers: newPluginCardList(),
	}
	pg := &pluginPage{
		kind:  pluginPageFeedQuestion,
		title: pluginFirstNonEmpty(card.Title, qid),
		feedQ: fq,
	}
	p.push(pg)
	a.pluginFeedLoadQuestion(p, fq)
}

func (a *app) pluginFeedLoadQuestion(p *pluginApp, fq *pluginFeedQuestion) {
	if p == nil || p.inst == nil || fq == nil || fq.loading {
		return
	}
	fq.loading = true
	fq.err = ""
	fq.gen++
	gen := fq.gen
	inst := p.inst
	qid := fq.qid
	a.pluginFeedLoadAnswers(p, fq, false)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		det, derr := inst.Detail(ctx, qid)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) || fq.gen != gen {
				return
			}
			fq.loading = false
			if derr != nil {
				fq.err = derr.Error()
				return
			}
			fq.detail = &det
			if det.Card.Title != "" {
				fq.card.Title = det.Card.Title
			}
			if det.Description != "" {
				fq.card.Description = det.Description
			}
			if det.Card.Remarks != "" {
				fq.card.Remarks = det.Card.Remarks
			}
			if len(det.Card.Genres) > 0 {
				fq.card.Genres = det.Card.Genres
			}
			if det.Card.Score != "" {
				fq.card.Score = det.Card.Score
			}
		})
	}()
}

func (a *app) pluginFeedLoadAnswers(p *pluginApp, fq *pluginFeedQuestion, more bool) {
	a.pluginFeedLoadPage(p, fq.answers, plugin.BrowseQuery{Filters: map[string]string{"list": fq.qid}}, more)
}

// ---------- Keyboard Navigation & Escape ----------

// pluginFeedEscape handles layered Escape for the split reader before popping
// any page stack: comments overlay -> narrow reading -> question drill-down ->
// focus mode.
func (a *app) pluginFeedEscape(p *pluginApp) bool {
	if !pluginIsFeed(p) {
		return false
	}
	if top := p.top(); top != nil && top.kind != pluginPageSearch && top.kind != pluginPageFeedQuestion {
		return false
	}
	if p.feed.commentsOpen {
		p.feed.commentsOpen = false
		return true
	}
	if p.feed.narrowReading {
		p.feed.narrowReading = false
		return true
	}
	if p.feed.drill != nil {
		p.feed.drill = nil
		return true
	}
	if p.feed.focusMode {
		p.feed.focusMode = false
		return true
	}
	return false
}

func (a *app) pluginFeedActiveContext(p *pluginApp) (scope string, items []plugin.CatalogCard, selected plugin.CatalogCard, ok bool) {
	if p == nil {
		return "", nil, plugin.CatalogCard{}, false
	}
	if top := p.top(); top != nil {
		switch top.kind {
		case pluginPageSearch:
			if top.search == nil {
				return "", nil, plugin.CatalogCard{}, false
			}
			scope = "search:" + top.query + ":" + top.list
			if p.feed.drill != nil {
				qs := p.feedQState(p.feed.drill.qid)
				items = feedDrillItems(p.feed.drill, qs)
				if len(items) == 0 {
					return "drill:" + p.feed.drill.qid, nil, plugin.CatalogCard{}, false
				}
				sel := p.feed.drill.selectedID
				for _, it := range items {
					if it.ID == sel {
						return "drill:" + p.feed.drill.qid, items, it, true
					}
				}
				p.feed.drill.selectedID = items[0].ID
				return "drill:" + p.feed.drill.qid, items, items[0], true
			}
			items = top.search.items
		case pluginPageFeedQuestion:
			if top.feedQ == nil || top.feedQ.answers == nil {
				return "", nil, plugin.CatalogCard{}, false
			}
			scope = "feedq:" + top.feedQ.qid
			items = top.feedQ.answers.items
		default:
			return "", nil, plugin.CatalogCard{}, false
		}
	} else {
		if p.feed.drill != nil {
			qs := p.feedQState(p.feed.drill.qid)
			items = feedDrillItems(p.feed.drill, qs)
			if len(items) == 0 {
				return "drill:" + p.feed.drill.qid, nil, plugin.CatalogCard{}, false
			}
			sel := p.feed.drill.selectedID
			for _, it := range items {
				if it.ID == sel {
					return "drill:" + p.feed.drill.qid, items, it, true
				}
			}
			p.feed.drill.selectedID = items[0].ID
			return "drill:" + p.feed.drill.qid, items, items[0], true
		}
		ch, okCh := p.feedChannel()
		if !okCh {
			return "", nil, plugin.CatalogCard{}, false
		}
		scope = "chan:" + p.feedListID(ch.ID)
		items = p.feedList(ch.ID).items
	}
	if len(items) == 0 {
		return scope, nil, plugin.CatalogCard{}, false
	}
	selID := p.feedSelectedID(scope, items)
	for _, it := range items {
		if it.ID == selID {
			return scope, items, it, true
		}
	}
	return scope, items, items[0], true
}

func (a *app) pluginFeedStepList(p *pluginApp, delta int) {
	scope, items, sel, ok := a.pluginFeedActiveContext(p)
	if !ok || len(items) == 0 {
		return
	}
	idx := 0
	for i, it := range items {
		if it.ID == sel.ID {
			idx = i
			break
		}
	}
	next := max(0, min(len(items)-1, idx+delta))
	if next == idx {
		return
	}
	nextCard := items[next]
	if strings.HasPrefix(scope, "drill:") && p.feed.drill != nil {
		p.feed.drill.selectedID = nextCard.ID
		p.feedMarkRead(nextCard.ID)
	} else {
		p.feedSetSelected(scope, nextCard.ID)
	}
	p.feed.readerScroll = ui.ScrollState{}
	p.feed.cmScroll = ui.ScrollState{}
}

func (a *app) pluginFeedStepAnswer(p *pluginApp, delta int) {
	_, _, sel, ok := a.pluginFeedActiveContext(p)
	if !ok {
		return
	}
	if p.feed.drill != nil {
		a.pluginFeedStepList(p, delta)
		return
	}
	if !strings.HasPrefix(sel.ID, "question:") {
		return
	}
	qs := p.feedQState(sel.ID)
	n := len(qs.answers.items)
	if n <= 1 {
		return
	}
	if p.feed.qAnsIdx == nil {
		p.feed.qAnsIdx = map[string]int{}
	}
	cur := p.feed.qAnsIdx[sel.ID]
	next := max(0, min(n-1, cur+delta))
	if next != cur {
		p.feed.qAnsIdx[sel.ID] = next
		p.feed.readerScroll = ui.ScrollState{}
		p.feed.cmScroll = ui.ScrollState{}
		if next >= n-2 && qs.answers.hasMore && !qs.answers.loading {
			a.pluginFeedLoadPage(p, qs.answers, plugin.BrowseQuery{Filters: map[string]string{"list": sel.ID}}, true)
		}
	}
}

func (a *app) pluginFeedResolvedReadingCard(p *pluginApp, sel plugin.CatalogCard) plugin.CatalogCard {
	if strings.HasPrefix(sel.ID, "question:") {
		qs := p.feedQState(sel.ID)
		if len(qs.answers.items) > 0 {
			idx := 0
			if p.feed.qAnsIdx != nil {
				idx = max(0, min(len(qs.answers.items)-1, p.feed.qAnsIdx[sel.ID]))
			}
			return qs.answers.items[idx]
		}
	}
	return sel
}

func (a *app) pluginFeedKeys(c *ui.Context) {
	p := a.activePlugin()
	if !pluginIsFeed(p) {
		return
	}
	if top := p.top(); top != nil && top.kind != pluginPageSearch && top.kind != pluginPageFeedQuestion {
		return
	}
	c.OnShortcut(0, ui.KeyJ, func() { a.pluginFeedStepList(p, 1) })
	c.OnShortcut(0, ui.KeyK, func() { a.pluginFeedStepList(p, -1) })
	if a.pluginUpDownOverrideFor(p) == pluginInputVolume {
		c.OnShortcut(0, ui.KeyUp, a.onKey(c, actVolumeUp, func() { a.nudgeVolume(a.volumeKeyDelta()) }))
		c.OnShortcut(0, ui.KeyDown, a.onKey(c, actVolumeDown, func() { a.nudgeVolume(-a.volumeKeyDelta()) }))
	} else {
		c.OnShortcut(0, ui.KeyDown, func() { a.pluginFeedStepList(p, 1) })
		c.OnShortcut(0, ui.KeyUp, func() { a.pluginFeedStepList(p, -1) })
	}
	c.OnShortcut(0, ui.KeyRight, func() { a.pluginFeedStepAnswer(p, 1) })
	c.OnShortcut(0, ui.KeyLeft, func() { a.pluginFeedStepAnswer(p, -1) })
	c.OnShortcut(0, ui.KeyC, func() {
		if !c.ShortcutRepeated() {
			p.feed.commentsOpen = !p.feed.commentsOpen
		}
	})
	c.OnShortcut(0, ui.KeyF, func() {
		if !c.ShortcutRepeated() {
			p.feed.focusMode = !p.feed.focusMode
		}
	})
	c.OnShortcut(0, ui.KeyL, func() {
		if !c.ShortcutRepeated() {
			if _, _, sel, ok := a.pluginFeedActiveContext(p); ok {
				rc := a.pluginFeedResolvedReadingCard(p, sel)
				a.pluginFeedToggleVote(p, rc.ID, true)
			}
		}
	})
	c.OnShortcut(0, ui.KeyS, func() {
		if !c.ShortcutRepeated() {
			if _, _, sel, ok := a.pluginFeedActiveContext(p); ok {
				rc := a.pluginFeedResolvedReadingCard(p, sel)
				a.pluginFeedToggleCollect(p, rc.ID)
			}
		}
	})
	c.OnShortcut(0, ui.KeySlash, func() {
		if !c.ShortcutRepeated() && p.hasCap(plugin.CapSearch) {
			p.feed.wantSearchFocus = true
		}
	})
}

// ---------- Colors & Formatting Helpers ----------

func feedBackdropColor() ui.Color {
	return onOff(pal.dark, pal.bg, ui.Hex("#F5F7FB"))
}

// feedGlass makes bar a floating bar of Liquid Glass, h tall.
func feedGlass(bar ui.Element, h float32) ui.Element {
	return bar.Height(h).Radius(h/2).Material(glassLook()).ZIndex(5).
		Shadow(0, 6, 20, -6, ui.RGBA(15, 23, 42, onOff(pal.dark, float32(0.5), 0.16)))
}

// feedBarWheel has the wheel over bar scroll what scrolls under it.
func feedBarWheel(bar ui.Element, scroll *ui.ScrollState) ui.Element {
	return bar.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll || ev.Mods != 0 || math.Abs(float64(ev.DY)) <= math.Abs(float64(ev.DX)) {
			return false
		}
		to := max(0, min(scroll.Y+ev.DY, scroll.MaxY))
		if ev.Precise {
			scroll.Y = to
		} else {
			scroll.ScrollTo(scroll.X, to, timelineWheelGlide)
		}
		return true
	})
}

// feedHeader is the floating glass bar at the top of a pane, over scroll.
func feedHeader(c *ui.Context, key, label string, scroll *ui.ScrollState) ui.Element {
	return feedBarWheel(feedGlass(ui.Row(c.Key(key)), pluginFeedHeaderH), scroll).
		Absolute().Top(0).Left(feedBarInset).Right(feedBarRight).
		PaddingX(16).Gap(8).AlignItems(ui.Center).Label(tl(label))
}

func feedLinkColor() ui.Color {
	return onOff(pal.dark, ui.Hex("#68ABFF"), ui.Hex("#145FD1"))
}

func feedBlueTextColor() ui.Color {
	return onOff(pal.dark, ui.Hex("#68ABFF"), pal.accent)
}

func feedMutedColor() ui.Color {
	return onOff(pal.dark, pal.muted, ui.Hex("#667085"))
}

func feedTopicBgColor() ui.Color {
	return onOff(pal.dark, pal.accent.Alpha(0.16), ui.Hex("#EEF5FE"))
}

func feedHotColor() ui.Color {
	return onOff(pal.dark, ui.Hex("#FF7A45"), ui.Hex("#E8581C"))
}

func feedRankTopColor() ui.Color {
	return onOff(pal.dark, ui.Hex("#FF7A45"), ui.Hex("#E8581C"))
}

func feedRankRestColor() ui.Color {
	return onOff(pal.dark, pal.faint, ui.Hex("#9196A1"))
}

func feedCardAuthor(card plugin.CatalogCard) string {
	if len(card.Actors) > 0 {
		if s := strings.TrimSpace(card.Actors[0]); s != "" {
			return s
		}
	}
	return ""
}

func feedCardHeadline(card plugin.CatalogCard) string {
	if len(card.Directors) > 0 {
		if s := strings.TrimSpace(card.Directors[0]); s != "" {
			return s
		}
	}
	return ""
}

func feedFormatVoteCount(n int64) string {
	if n <= 0 {
		return "0"
	}
	if uiEnglish.Load() {
		return countEnglish(n)
	}
	if n >= 100_000_000 {
		s := strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e8), ".0")
		return s + " 亿"
	}
	if n >= 10_000 {
		s := strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e4), ".0")
		return s + " 万"
	}
	return strconv.FormatInt(n, 10)
}

func feedParseQuestionStats(progress string) (followers, visits string) {
	for _, part := range strings.Split(progress, "·") {
		p := strings.TrimSpace(part)
		if rest, ok := strings.CutPrefix(p, "关注者"); ok {
			followers = strings.TrimSpace(rest)
		} else if rest, ok := strings.CutPrefix(p, "被浏览"); ok {
			visits = strings.TrimSpace(rest)
		}
	}
	return followers, visits
}

func feedTruncateInlinePreview(s string, availW, fontSize float32, lines int) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.TrimRight(s, ".… ")
	if s == "" {
		return ""
	}
	if fontSize <= 0 {
		fontSize = 15
	}
	if lines <= 0 {
		lines = 2
	}
	budget := max(20.0, float64(availW/fontSize)*float64(lines)-7.5)
	runes := []rune(s)
	var b strings.Builder
	var used float64
	for i := 0; i < len(runes); {
		if runes[i] == '[' {
			end := -1
			limit := min(len(runes), i+18)
			for j := i + 1; j < limit; j++ {
				if runes[j] == '[' || runes[j] == '\n' {
					break
				}
				if runes[j] == ']' {
					if j > i+1 {
						end = j
					}
					break
				}
			}
			if end > 0 {
				const emojiW = 1.3
				if used+emojiW > budget {
					break
				}
				for k := i; k <= end; k++ {
					b.WriteRune(runes[k])
				}
				used += emojiW
				i = end + 1
				continue
			}
		}
		r := runes[i]
		w := 1.0
		if r < 0x80 {
			w = 0.55
		}
		if used+w > budget {
			break
		}
		b.WriteRune(r)
		used += w
		i++
	}
	out := strings.TrimRight(b.String(), ".… ")
	if out == "" {
		return ""
	}
	return out + "… "
}

func (a *app) pluginSquareAvatar(c *ui.Context, p *pluginApp, avatarURL, author string, size, radius float32) {
	key := "@cmav:" + avatarURL
	edge := avatarEdge
	if size > 56 {
		key = "@cmav320:" + avatarURL
		edge = thumbEdge
	}
	box := ui.Box(c.Key("sqav:"+avatarURL+":"+author)).Size(size, size).Radius(radius).Clip().Shrink(0).Background(pal.accent.Alpha(0.12)).Center()
	box.Children(func() {
		if avatarURL != "" && p.img != nil {
			if bmp := p.img.getKeyed(key, avatarURL, edge); bmp != nil {
				ui.Image(c, bmp).Absolute().Top(0).Bottom(0).Left(0).Right(0).Fit(ui.Cover).PassThrough()
				return
			}
		}
		r := []rune(author)
		initial := "?"
		if len(r) > 0 {
			initial = string(r[0])
		}
		rawText(c, initial).FontSize(size * 0.44).FontWeight(boldWeight(700)).TextColor(feedBlueTextColor())
	})
}

func feedFollowTarget(card plugin.CatalogCard) string {
	if tok := strings.TrimSpace(card.AuthorToken); tok != "" {
		id := pluginFirstNonEmpty(card.AuthorID, tok)
		return "user:" + id + ":" + tok
	}
	if id := strings.TrimSpace(card.AuthorID); id != "" {
		return "user:" + id + ":" + id
	}
	return card.ID
}

// ---------- Top Navigation Bar ----------

func (a *app) pluginFeedTopRight(c *ui.Context, p *pluginApp) {
	if !pluginIsFeed(p) {
		return
	}
	if top := p.top(); top != nil && top.kind != pluginPageSearch && top.kind != pluginPageFeedQuestion {
		return
	}
	a.pluginScaleToggle(c, p, "pl-"+p.id+"-scale")
}

func (a *app) pluginFeedTopBar(c *ui.Context, p *pluginApp) {
	prefix := "pl-" + p.id
	isNarrow := a.pluginFeedAvailW(c) < pluginFeedNarrowMaxW

	ui.Row(c.Key(prefix+"-topbar")).Height(topBarHeight).Padding(0, 8, 0, brandBarLeft()).Gap(4).
		AlignItems(ui.Center).DragWindow().Children(func() {
		a.topLeft(c, prefix+"-top-left", func() {
			if isNarrow && p.feed.narrowReading && p.top() == nil {
				backBtn := ui.ButtonBase(c.Key(prefix+"-narrow-back")).Row().Height(30).Padding(0, 10, 0, 6).Gap(4).
					Radius(7).AlignItems(ui.Center).FocusRing(false).Label(tl("列表"))
				backBtn.Background(onOff(backBtn.Hovered(), pal.hover, pal.pillBg))
				backBtn.Children(func() {
					ui.Icon(c, iconBack).Size(15, 15).TextColor(pal.strong)
					ui.Text(c, tl("列表")).FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine()
				})
				if backBtn.Clicked() {
					p.feed.narrowReading = false
				}
				return
			}
			if top := p.top(); top != nil {
				if iconButton(c.Key(prefix+"-back"), iconBack, 18, pal.muted, "返回").Clicked() {
					a.pluginPopFor(p)
				}
				if top.kind != pluginPagePlayer && top.title != "" {
					rawText(c, top.title).FontSize(15).FontWeight(boldWeight(600)).TextColor(pal.text).SingleLine().Shrink(1).MinWidth(0).MaxWidth(220)
				}
			} else {
				a.brandSwitcher(c)
			}
		})

		if !p.hasCap(plugin.CapSearch) {
			return
		}

		left, fieldW := a.searchField(c)
		if fieldW < 120 {
			return
		}
		focused := c.Focused(p.searchBox)
		field := ui.Row(c.Key(prefix+"-search-field")).Absolute().Top(10).Left(left).Width(fieldW).Height(36).
			Radius(18).Padding(0, 6, 0, 14).Gap(6).AlignItems(ui.Center).
			Background(onOff(focused, pal.searchFocus, pal.searchTint)).
			Border(1, onOff(focused, pal.focusBorder, pal.searchBorder)).
			Shadow(0, 6, 18, -8, pal.searchShadow)
		p.searchFieldEl = field
		field.Children(func() {
			in := ui.TextInputBase(c.Key(prefix+"-search"), &p.searchQuery).Bind(&p.searchBox).
				Grow(1).MinWidth(0).Placeholder(tl(p.searchPlaceholder())).FontSize(13.5).
				Label(tl("搜索 " + p.displayLabel()))
			if p.feed.wantSearchFocus {
				in.Focus()
				p.feed.wantSearchFocus = false
			}
			if searchEntered(c, in, p.searchQuery) {
				a.pluginSearchFor(p, p.searchQuery)
			} else if in.Changed() {
				a.pluginSuggestFor(p)
			}
			if p.searchQuery != "" {
				if iconButton(c.Key(prefix+"-search-clear"), iconClose, 12, pal.muted, "清空搜索").Clicked() {
					p.searchQuery = ""
					p.suggests, p.sugFor = nil, ""
					p.cancelSuggest()
				}
			}
			ui.Box(c).Width(1).Height(16).Background(pal.hairline)
			goBtn := ui.ButtonBase(c.Key(prefix + "-go")).Height(28).PaddingX(10).Gap(4).Radius(14).
				AlignItems(ui.Center).FocusRing(false).Label(tl("搜索按钮"))
			if goBtn.Hovered() {
				goBtn.Background(pal.hover)
			}
			goBtn.Children(func() {
				ui.Icon(c, iconSearch).Size(13.5, 13.5).TextColor(onOff(goBtn.Hovered(), pal.accent, pal.text))
				if fieldW >= searchIconW+40 {
					ui.Text(c, tl("搜索")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(onOff(goBtn.Hovered(), pal.accent, pal.text)).SingleLine()
				}
			})
			if goBtn.Clicked() {
				a.pluginSearchFor(p, p.searchQuery)
			}
		})
	})
}

// ---------- Search Dropdown: 大家都在搜 (on-demand instead of permanent rail) ----------

func (a *app) pluginFeedHotSearchPopover(c *ui.Context, p *pluginApp, left, width, top float32) {
	if p == nil {
		return
	}
	if !p.feed.hotSearchLoaded && !p.feed.hotSearchLoading && p.feed.hotSearchErr == "" {
		a.pluginFeedLoadHotSearch(p)
	}
	items := p.feed.hotSearch
	history := a.searchHistory(p.hubSource())
	recents := history.Searches(1)
	if len(items) == 0 && len(recents) == 0 && !p.feed.hotSearchLoading {
		return
	}

	prefix := "pl-" + p.id + "-hotpop"
	popW := max(width, float32(300))
	maxPages := max(1, (len(items)+pluginFeedHotPerPage-1)/pluginFeedHotPerPage)
	page := p.feed.hotSearchPage % maxPages
	start := page * pluginFeedHotPerPage
	end := min(len(items), start+pluginFeedHotPerPage)
	var slice []plugin.CatalogCard
	if start < len(items) {
		slice = items[start:end]
	}

	ui.Column(c.Key(prefix)).Absolute().Top(top).Left(left).Width(popW).Padding(10, 10).Gap(6).Radius(10).
		Background(pal.popover).Border(1, pal.popoverBd).Shadow(0, 12, 32, -6, pal.cardShadow).ZIndex(65).Children(func() {
		if len(recents) > 0 {
			a.hubRecentRows(c, history, func(w string) {
				p.searchQuery = w
				a.pluginSearchFor(p, w)
			})
			if len(slice) > 0 {
				ui.Box(c).Height(1).FillWidth().Background(pal.hairline)
			}
		}

		if len(slice) > 0 || p.feed.hotSearchLoading {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Padding(2, 4).Children(func() {
				ui.Icon(c, iconFlame).Size(14, 14).TextColor(feedHotColor())
				ui.Text(c, tl("大家都在搜")).FontSize(12.5).FontWeight(boldWeight(700)).TextColor(pal.strong).Grow(1).SingleLine()
				rot := ui.Row(c.Key(prefix+":rot")).Padding(2, 6).Gap(4).Radius(5).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).Label(tl("换一换"))
				if rot.Hovered() {
					rot.Background(pal.hover)
				}
				rot.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
						if len(items) > pluginFeedHotPerPage {
							p.feed.hotSearchPage = (page + 1) % maxPages
						} else {
							a.pluginFeedLoadHotSearch(p)
						}
						p.feed.wantSearchFocus = true
						return true
					}
					return false
				})
				rot.Children(func() {
					ui.Icon(c, iconRefresh).Size(11.5, 11.5).TextColor(onOff(rot.Hovered(), pal.accent, pal.muted))
					ui.Text(c, tl("换一换")).FontSize(11.5).TextColor(onOff(rot.Hovered(), pal.accent, pal.muted)).SingleLine()
				})
			})
		}

		if len(slice) == 0 && p.feed.hotSearchLoading {
			ui.Text(c, tl("载入中…")).FontSize(12).TextColor(pal.muted).Padding(4, 6)
			return
		}

		for i, item := range slice {
			it := item
			row := ui.Row(c.Key(fmt.Sprintf("%s:r:%d:%d", prefix, page, i))).FillWidth().Height(30).PaddingX(8).
				Gap(7).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(rawStr(it.Title))
			if row.Hovered() {
				row.Background(pal.hover)
			}
			row.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					if strings.HasPrefix(it.ID, "question:") {
						a.pluginFeedOpenQuestion(p, pluginFirstNonEmpty(it.WorkID, it.ID), it)
					} else {
						p.searchQuery = it.Title
						a.pluginSearchFor(p, it.Title)
					}
					return true
				}
				return false
			})
			row.Children(func() {
				ui.Box(c).Size(4, 4).Radius(2).Background(pal.faint).Shrink(0)
				rawText(c, it.Title).FontSize(13).TextColor(onOff(row.Hovered(), feedBlueTextColor(), pal.text)).
					SingleLine().Grow(1).Shrink(1).MinWidth(0)
				if heat := strings.TrimSpace(it.Remarks); heat != "" {
					rawText(c, heat).FontSize(11.5).TextColor(pal.faint).SingleLine().Shrink(0)
				}
				if badge := strings.TrimSpace(it.Score); badge != "" {
					isNew := badge == "新"
					bBg := onOff(isNew, pal.accent.Alpha(onOff(pal.dark, float32(0.22), 0.12)), feedHotColor().Alpha(onOff(pal.dark, float32(0.22), 0.14)))
					bFg := onOff(isNew, feedBlueTextColor(), feedHotColor())
					ui.Box(c).Size(17, 17).Radius(3).Center().Shrink(0).Background(bBg).Children(func() {
						rawText(c, badge).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(bFg).SingleLine()
					})
				}
			})
		}
	})
}

// ---------- Split-Pane Workspace (Master List + Full Reader + Comments) ----------

type feedWorkspaceSource struct {
	scope       string
	title       string
	isHot       bool
	isDrill     bool
	drillOrigin string
	onExitDrill func()
	headerExtra func(c *ui.Context)
	list        *pluginCardList
	items       []plugin.CatalogCard
	onRefresh   func()
	onLoadMore  func()
}

func (a *app) pluginFeedView(c *ui.Context, p *pluginApp) {
	ch, ok := p.feedChannel()
	if !ok {
		return
	}
	l, listID := p.feedList(ch.ID), p.feedListID(ch.ID)
	if p.feed.scrollOwner != listID {
		p.feed.scrollOwner = listID
		p.feed.scroll = ui.ScrollState{}
	}

	if p.feed.drill != nil {
		drill := p.feed.drill
		qs := a.pluginFeedEnsureQState(p, drill.qid)
		items := feedDrillItems(drill, qs)
		a.pluginFeedSplitWorkspace(c, p, "pl-"+p.id+"-drill:"+drill.qid, feedWorkspaceSource{
			scope:       "drill:" + drill.qid,
			title:       pluginFirstNonEmpty(drill.originCard.Title, "问题回答"),
			isDrill:     true,
			drillOrigin: pluginFirstNonEmpty(drill.originTitle, ch.Title, "列表"),
			onExitDrill: func() { p.feed.drill = nil },
			list:        qs.answers,
			items:       items,
			onRefresh: func() {
				a.pluginFeedLoadPage(p, qs.answers, plugin.BrowseQuery{Filters: map[string]string{"list": drill.qid}}, false)
			},
			onLoadMore: func() {
				a.pluginFeedLoadPage(p, qs.answers, plugin.BrowseQuery{Filters: map[string]string{"list": drill.qid}}, true)
			},
		}, &drill.scroll)
		return
	}

	var head func(c *ui.Context)
	if ch.ID == "me" && p.authInfo.SignedIn {
		head = func(c *ui.Context) { a.pluginFeedMeHead(c, p, ch) }
	}
	a.pluginFeedSplitWorkspace(c, p, "pl-"+p.id+"-feed:"+listID, feedWorkspaceSource{
		scope:       "chan:" + listID,
		title:       pluginFirstNonEmpty(ch.Title, ch.ID),
		isHot:       ch.ID == "hot",
		headerExtra: head,
		list:        l,
		items:       l.items,
		onRefresh:   func() { a.pluginFeedLoad(p, ch.ID, false) },
		onLoadMore:  func() { a.pluginFeedLoad(p, ch.ID, true) },
	}, &p.feed.scroll)
}

// pluginFeedMeHead tops 主页: who is signed in, over the channel's tabs.
func (a *app) pluginFeedMeHead(c *ui.Context, p *pluginApp, ch plugin.ChannelSpec) {
	key := "pl-" + p.id + "-me"
	a.ensureTimelineSelfProfile(p)
	a.pluginFeedUserCompactHeader(c, p, key, p.tl.selfProf)
	_, tabs := waterfallTabs(ch)
	cur := p.waterfallTab(ch)
	ui.Row(c.Key(key+"-tabs")).FillWidth().Padding(0, 12, 10, 12).Gap(6).Wrap().Children(func() {
		for _, tab := range tabs {
			if !a.pluginPill(c, key+"-tab:"+tab.Value, pluginFirstNonEmpty(tab.Label, tab.Value), tab.Value == cur) {
				continue
			}
			if tab.Value == cur {
				p.feed.scrollOwner = ""
				a.pluginFeedLoad(p, ch.ID, false)
				continue
			}
			if p.wf.tab == nil {
				p.wf.tab = map[string]string{}
			}
			p.wf.tab[ch.ID] = tab.Value
			a.pluginEnsureLoadedFor(p)
		}
	})
}

func (a *app) pluginFeedSearchView(c *ui.Context, p *pluginApp, pg *pluginPage) {
	if pg == nil || pg.search == nil {
		return
	}
	l := pg.search
	title := onOff(pg.list != "", pg.title, pg.query)
	if p.feed.drill != nil {
		drill := p.feed.drill
		qs := a.pluginFeedEnsureQState(p, drill.qid)
		items := feedDrillItems(drill, qs)
		a.pluginFeedSplitWorkspace(c, p, "pl-"+p.id+"-sdrill:"+drill.qid, feedWorkspaceSource{
			scope:       "drill:" + drill.qid,
			title:       pluginFirstNonEmpty(drill.originCard.Title, "问题回答"),
			isDrill:     true,
			drillOrigin: pluginFirstNonEmpty(drill.originTitle, title, "结果"),
			onExitDrill: func() { p.feed.drill = nil },
			list:        qs.answers,
			items:       items,
			onRefresh: func() {
				a.pluginFeedLoadPage(p, qs.answers, plugin.BrowseQuery{Filters: map[string]string{"list": drill.qid}}, false)
			},
			onLoadMore: func() {
				a.pluginFeedLoadPage(p, qs.answers, plugin.BrowseQuery{Filters: map[string]string{"list": drill.qid}}, true)
			},
		}, &drill.scroll)
		return
	}

	var extra func(c *ui.Context)
	if pg.user != nil {
		extra = func(c *ui.Context) {
			a.pluginFeedUserCompactHeader(c, p, "pl-"+p.id+"-u:"+pg.user.who.ID, pg.user)
		}
	}
	a.pluginFeedSplitWorkspace(c, p, "pl-"+p.id+"-search:"+pg.query+":"+pg.list, feedWorkspaceSource{
		scope:       "search:" + pg.query + ":" + pg.list,
		title:       title,
		headerExtra: extra,
		list:        l,
		items:       l.items,
		onRefresh:   func() { a.pluginLoadSearchPage(p, pg, false) },
		onLoadMore:  func() { a.pluginLoadSearchPage(p, pg, true) },
	}, &l.scroll)
}

func (a *app) pluginFeedQuestionView(c *ui.Context, p *pluginApp, pg *pluginPage) {
	fq := pg.feedQ
	if fq == nil {
		return
	}
	// Mirror fq.detail / fq.answers into qStates so reading pane renders full
	// question metadata, topic pills, and stats consistently.
	qs := p.feedQState(fq.qid)
	if fq.detail != nil {
		qs.detail = fq.detail
	}
	a.pluginFeedSplitWorkspace(c, p, "pl-"+p.id+"-feedq:"+fq.qid, feedWorkspaceSource{
		scope:       "feedq:" + fq.qid,
		title:       pluginFirstNonEmpty(fq.card.Title, fq.qid),
		isDrill:     true,
		drillOrigin: "列表",
		onExitDrill: func() { a.pluginPopFor(p) },
		list:        fq.answers,
		items:       fq.answers.items,
		onRefresh:   func() { a.pluginFeedLoadQuestion(p, fq) },
		onLoadMore:  func() { a.pluginFeedLoadAnswers(p, fq, true) },
	}, &fq.scroll)
}

func (a *app) pluginFeedSplitWorkspace(c *ui.Context, p *pluginApp, prefix string, src feedWorkspaceSource, listScroll *ui.ScrollState) {
	s := p.uiScale()
	availW := a.pluginFeedAvailW(c)
	isNarrow := availW < pluginFeedNarrowMaxW
	isWide := availW >= pluginFeedWideMinW
	showList := (!p.feed.focusMode && !isNarrow) || (isNarrow && !p.feed.narrowReading)
	showReader := !isNarrow || p.feed.narrowReading
	dockedComments := p.feed.commentsOpen && isWide && !p.feed.focusMode
	drawerComments := p.feed.commentsOpen && !dockedComments

	listW := min(tlPx(pluginFeedListW, s), max(float32(310), availW*0.26))
	if !isWide {
		listW = min(tlPx(pluginFeedListMedW, s), max(float32(280), availW*0.34))
	}
	if isNarrow {
		listW = availW
	}
	cmW := min(tlPx(pluginFeedCmW, s), max(float32(300), availW*0.25))

	// Resolve selected card from the active list.
	var selCard plugin.CatalogCard
	hasSel := false
	if len(src.items) > 0 {
		var selID string
		if src.isDrill && p.feed.drill != nil && strings.HasPrefix(src.scope, "drill:") {
			selID = p.feed.drill.selectedID
			for _, it := range src.items {
				if it.ID == selID {
					selCard = it
					hasSel = true
					break
				}
			}
			if !hasSel {
				selCard = src.items[0]
				p.feed.drill.selectedID = selCard.ID
				p.feedMarkRead(selCard.ID)
				hasSel = true
			}
		} else {
			selID = p.feedSelectedID(src.scope, src.items)
			for _, it := range src.items {
				if it.ID == selID {
					selCard = it
					hasSel = true
					break
				}
			}
		}
	}

	// Resolve the active reading card (for question cards on 热榜, show its
	// stepped answer; for answer/article/pin/video/list, show the card itself).
	var readCard plugin.CatalogCard
	var qState *pluginFeedQState
	var ansIdx, ansTotal int
	if hasSel {
		readCard = selCard
		if strings.HasPrefix(selCard.ID, "question:") {
			qState = a.pluginFeedEnsureQState(p, selCard.ID)
			if len(qState.answers.items) > 0 {
				if p.feed.qAnsIdx == nil {
					p.feed.qAnsIdx = map[string]int{}
				}
				ansIdx = max(0, min(len(qState.answers.items)-1, p.feed.qAnsIdx[selCard.ID]))
				p.feed.qAnsIdx[selCard.ID] = ansIdx
				ansTotal = len(qState.answers.items)
				readCard = qState.answers.items[ansIdx]
				if qState.detail != nil && qState.detail.Card.Title != "" && readCard.Title == "" {
					readCard.Title = qState.detail.Card.Title
				}
			}
		} else if strings.HasPrefix(selCard.WorkID, "question:") {
			qState = a.pluginFeedEnsureQDetail(p, selCard.WorkID)
			if src.isDrill && len(src.items) > 1 {
				for i, it := range src.items {
					if it.ID == selCard.ID {
						ansIdx = i
						ansTotal = len(src.items)
						break
					}
				}
			}
		}
	}

	if hasSel && p.feed.readerOwner != readCard.ID {
		p.feed.readerOwner = readCard.ID
		p.feed.readerScroll = ui.ScrollState{}
	}

	workspace := ui.Box(c.Key(prefix+"-ws")).Grow(1).FillWidth().MinHeight(0).
		Margin(0, 4, 0, 0).Clip()
	workspace.Children(func() {
		ui.Row(c.Key(prefix + "-cols")).Fill().AlignItems(ui.Stretch).Children(func() {
			// 1. LEFT PANE: Dense Scannable List
			if showList {
				pane := ui.Column(c.Key(prefix + "-left")).FillHeight().MinHeight(0).Shrink(0)
				if isNarrow {
					pane.Grow(1).MinWidth(0)
				} else {
					pane.Width(listW)
				}
				pane.Children(func() {
					a.pluginFeedLeftPane(c, p, prefix+":list", src, selCard.ID, listScroll, isNarrow)
				})
			}

			// 2. RIGHT PANE: Full Reading Canvas + Minimal Sticky Bottom Bar
			if showReader {
				readerW := availW
				if showList && !isNarrow {
					readerW -= listW
				}
				if dockedComments && hasSel {
					readerW -= cmW
				}
				readerW = max(float32(160), readerW)
				ui.Column(c.Key(prefix + "-right")).Grow(1).MinWidth(0).FillHeight().MinHeight(0).Children(func() {
					if !hasSel {
						a.pluginFeedReaderPlaceholder(c, p, prefix+":empty", src)
						return
					}
					a.pluginFeedReaderPane(c, p, prefix+":rd", src, selCard, readCard, qState, ansIdx, ansTotal, readerW)
				})
			}

			// 3. DOCKED 3RD COLUMN COMMENTS (wide screens only)
			if dockedComments && hasSel {
				ui.Column(c.Key(prefix + "-cm-dock")).Width(cmW).FillHeight().MinHeight(0).Shrink(0).Children(func() {
					a.pluginFeedCommentsPane(c, p, prefix+":cm:"+readCard.ID, readCard)
				})
			}
		})

		// 4. DRAWER COMMENTS OVERLAY (medium / narrow / focus screens)
		if drawerComments && hasSel {
			drawerW := min(tlPx(368, s), max(float32(300), availW-24))
			backdrop := ui.ButtonBase(c.Key(prefix + "-cm-backdrop")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
				Background(ui.RGBA(0, 0, 0, onOff(pal.dark, float32(0.45), 0.22))).FocusRing(false).ZIndex(40).Label(tl("关闭评论"))
			if backdrop.Clicked() {
				p.feed.commentsOpen = false
			}
			ui.Column(c.Key(prefix+"-cm-drawer")).Absolute().Top(0).Right(0).Bottom(0).Width(drawerW).
				Background(pal.raised).Border(1, pal.hairline).Shadow(-10, 0, 32, 0, pal.cardShadow).ZIndex(45).Children(func() {
				a.pluginFeedCommentsPane(c, p, prefix+":cm:"+readCard.ID, readCard)
			})
		}
	})
}

// ---------- Left Pane: Header + Compact Feed Rows ----------

func (a *app) pluginFeedLeftPane(c *ui.Context, p *pluginApp, key string, src feedWorkspaceSource, selID string, scroll *ui.ScrollState, isNarrow bool) {
	l := src.list

	// Subheader: channel title or ← 返回<origin> when drilled into a question
	feedHeader(c, key+":head", "列表顶栏", scroll).Children(func() {
		if src.isDrill && src.onExitDrill != nil {
			back := ui.ButtonBase(c.Key(key+":drill-back")).Row().Height(26).Padding(0, 8, 0, 4).Gap(3).
				Radius(6).AlignItems(ui.Center).FocusRing(false).Label(rawStr(fmt.Sprintf(tl("返回%s"), tl(src.drillOrigin))))
			if back.Hovered() {
				back.Background(pal.hover)
			}
			back.Children(func() {
				ui.Icon(c, iconBack).Size(14, 14).TextColor(feedBlueTextColor())
				rawText(c, fmt.Sprintf(tl("返回%s"), tl(src.drillOrigin))).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(feedBlueTextColor()).SingleLine()
			})
			if back.Clicked() {
				src.onExitDrill()
			}
			ui.Box(c).Grow(1)
			if len(src.items) > 0 {
				rawText(c, fmt.Sprintf(tl("%d 条回答"), len(src.items))).FontSize(12).TextColor(pal.faint).SingleLine()
			}
		} else {
			rawText(c, src.title).FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine().Shrink(1).MinWidth(0)
			if len(src.items) > 0 {
				rawText(c, fmt.Sprintf(tl("%d 条"), len(src.items))).FontSize(12).TextColor(pal.faint).SingleLine()
			}
			ui.Box(c).Grow(1)
		}
		if src.onRefresh != nil && src.isDrill {
			if refreshIconButton(c.Key(key+":refresh"), 14, pal.muted, "刷新").Clicked() {
				src.onRefresh()
			}
		}
	})

	guestBar := !p.authInfo.SignedIn && src.scope == "chan:recommend"
	topPad := feedHeadClear
	if src.headerExtra != nil || guestBar {
		ui.Box(c).Height(feedHeadClear).Shrink(0)
		topPad = 6
	}
	if src.headerExtra != nil {
		src.headerExtra(c)
		ui.Box(c).Height(1).FillWidth().Background(pal.hairline)
	}

	if guestBar {
		a.pluginFeedCompactGuestBar(c, p, key+":guest")
	}

	if len(src.items) == 0 {
		if pluginFeedNeedsAuth(p, l) {
			ui.Column(c).Grow(1).FillWidth().Padding(topPad+14, 16, 20).Children(func() {
				a.pluginFeedAuthPromptCard(c, p, key+":auth")
			})
			return
		}
		ui.Column(c).Grow(1).FillWidth().Padding(topPad+10, 14, 16).Gap(10).Children(func() {
			if l != nil && l.err != "" {
				a.pluginErrorBanner(c, key+":err", l.err, src.onRefresh)
			}
			switch {
			case l == nil || l.loading || (!l.loaded && l.err == ""):
				ui.Text(c, tl("正在加载内容…")).FontSize(13).TextColor(pal.muted).Padding(16, 4)
			case l.hasMore:
				ui.Text(c, tl("最近的记录里还没有，可以继续往前找")).FontSize(13).TextColor(pal.muted).Padding(16, 4, 0, 4)
				a.pluginLoadMoreBtn(c, key+":more", nil, 0, false, true, "", src.onLoadMore)
			default:
				ui.Text(c, tl("这里暂时没有内容")).FontSize(13).TextColor(pal.muted).Padding(16, 4)
			}
		})
		return
	}

	a.registerBackToTopScroll(scroll)
	ui.Scroll(c.Key(key+":scroll")).Grow(1).FillWidth().MinHeight(0).Padding(topPad, 8+barGutter, 16, 8).
		ScrollbarInsets(topPad, 0, 8, 0).TrackScroll(scroll).Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			for idx, item := range src.items {
				card := item
				active := card.ID == selID
				read := p.feed.readIDs != nil && p.feed.readIDs[card.ID]
				a.pluginFeedListRow(c, p, fmt.Sprintf("%s:row:%d:%s", key, idx, card.ID), src, idx+1, card, active, read, func() {
					if src.isDrill && p.feed.drill != nil && strings.HasPrefix(src.scope, "drill:") {
						p.feed.drill.selectedID = card.ID
						p.feedMarkRead(card.ID)
					} else {
						p.feedSetSelected(src.scope, card.ID)
					}
					p.feed.readerScroll = ui.ScrollState{}
					p.feed.cmScroll = ui.ScrollState{}
					if isNarrow {
						p.feed.narrowReading = true
					}
				})
			}

			if l != nil && src.onLoadMore != nil {
				a.pluginErrorBanner(c, key+":more-err", l.err, src.onLoadMore)
				a.pluginLoadMoreBtn(c, key+":more", &l.auto, len(src.items), l.loading, l.hasMore, l.err, src.onLoadMore)
			}
		})
	})
}

func (a *app) pluginFeedListRow(c *ui.Context, p *pluginApp, key string, src feedWorkspaceSource, rank int, card plugin.CatalogCard, active, read bool, onSelect func()) {
	card = p.bindPoster(card)
	s := p.uiScale()
	author := feedCardAuthor(card)
	v := p.feedVote(card.ID)
	votes := max(int64(0), int64(card.HeatValue)+v.delta)
	excerpt := strings.TrimSpace(card.Description)
	title := pluginFirstNonEmpty(card.Title, card.ID)
	// Every answer in a question's list has the question's title, so a row
	// there is who answered and what they say.
	isAnswer := src.isDrill && author != ""
	if isAnswer {
		title = author
	}

	row := ui.ButtonBase(c.Key(key)).FillWidth().Padding(tlPx(10, s), tlPx(12, s)).Radius(14).
		AlignItems(ui.Start).Justify(ui.Start).FocusRing(false).Label(rawStr(title))
	if active {
		row.Background(onOff(pal.dark, ui.RGBA(255, 255, 255, 0.10), white)).Shadow(0, 4, 14, -4, ui.RGBA(15, 23, 42, 0.14))
	} else if row.Hovered() {
		row.Background(onOff(pal.dark, pal.hover, ui.RGBA(255, 255, 255, 0.5)))
	}

	row.Children(func() {
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Start).Children(func() {
			if src.isHot {
				rkColor := onOff(rank <= 3, feedRankTopColor(), feedRankRestColor())
				ui.Box(c).Width(20).Shrink(0).Padding(1, 0, 0, 0).Center().Children(func() {
					rawText(c, strconv.Itoa(rank)).FontSize(tlFont(14, s)).FontWeight(boldWeight(700)).TextColor(rkColor).SingleLine()
				})
			}

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3.5).Children(func() {
				if area := strings.TrimSpace(card.Area); area != "" && !src.isDrill {
					rawText(c, area).FontSize(tlFont(11, s)).TextColor(pal.faint).SingleLine()
				}
				titleColor := pal.strong
				titleWeight := 600
				if read && !active {
					titleColor = pal.muted
					titleWeight = 500
				}
				if isAnswer {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						a.pluginAvatar(c, p, card.AvatarURL, author, tlPx(20, s))
						rawText(c, author).FontSize(tlFont(12, s)).FontWeight(500).TextColor(feedMutedColor()).SingleLine().Shrink(1).MinWidth(0)
					})
					if excerpt != "" {
						rawText(c, excerpt).FontSize(tlFont(13, s)).LineHeight(1.5).MaxLines(3).
							TextColor(onOff(read && !active, pal.muted, pal.strong))
					}
				} else {
					rawText(c, title).FontSize(tlFont(13.5, s)).FontWeight(boldWeight(titleWeight)).LineHeight(1.38).MaxLines(2).TextColor(titleColor)
				}

				if excerpt != "" && !isAnswer {
					rawText(c, excerpt).FontSize(tlFont(12, s)).LineHeight(1.42).MaxLines(2).TextColor(feedMutedColor())
				}

				ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
					if src.isHot && card.Remarks != "" {
						rawText(c, card.Remarks).FontSize(tlFont(11, s)).TextColor(feedHotColor()).SingleLine().Shrink(1).MinWidth(0)
					} else {
						if !src.isDrill && author != "" {
							rawText(c, author).FontSize(tlFont(11, s)).TextColor(pal.faint).SingleLine().Shrink(1).MinWidth(0)
						}
						if votes > 0 {
							rawText(c, feedFormatVoteCount(votes)+tl(" 赞")).FontSize(tlFont(11, s)).TextColor(pal.faint).SingleLine().Shrink(0)
						}
						if cmN, _ := strconv.Atoi(strings.TrimSpace(card.Score)); cmN > 0 {
							lbl := fmt.Sprintf(tl("%d 评"), cmN)
							if card.ContentKind == "question" {
								lbl = fmt.Sprintf(tl("%d 回答"), cmN)
							}
							rawText(c, lbl).FontSize(tlFont(11, s)).TextColor(pal.faint).SingleLine().Shrink(0)
						}
					}
				})
			})

			if card.PosterURL != "" {
				thumbW, thumbH := tlPx(76, s), tlPx(64, s)
				ui.Box(c).Size(thumbW, thumbH).Radius(10).Clip().Shrink(0).Background(pal.well).Margin(2, 0, 0, 0).Children(func() {
					if p.img != nil {
						if bmp := p.img.getSized(card.PosterURL, thumbEdge); bmp != nil {
							ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Transition(coverFadeFor(bmp))
						}
					}
					if card.ContentKind == "video" {
						ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Background(ui.RGBA(0, 0, 0, 0.28)).Children(func() {
							ui.Icon(c, iconPlay).Size(13, 13).TextColor(white)
						})
					}
				})
			}
		})
	})

	if row.Clicked() && onSelect != nil {
		onSelect()
	}
}

func (a *app) pluginFeedCompactGuestBar(c *ui.Context, p *pluginApp, key string) {
	ui.Row(c.Key(key)).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).Background(pal.accent.Alpha(0.06)).Children(func() {
		ui.Text(c, tl("未登录 · 仅展示热榜精选")).FontSize(12).TextColor(pal.muted).Grow(1).SingleLine()
		btn := ui.ButtonBase(c.Key(key + ":login")).Height(24).PaddingX(10).Radius(12).Center().FocusRing(false).Label(tl("登录知乎"))
		btn.Background(onOff(btn.Hovered(), pal.accent.Alpha(0.88), pal.accent))
		btn.Children(func() {
			ui.Text(c, tl("登录知乎")).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
		})
		if btn.Clicked() {
			a.pluginOpenAuth(p)
		}
	})
	ui.Box(c).Height(1).FillWidth().Background(pal.hairline)
}

func (a *app) pluginFeedUserCompactHeader(c *ui.Context, p *pluginApp, key string, up *pluginUserPage) {
	prof := up.prof
	name, avatar := up.who.Name, ""
	if prof != nil {
		name, avatar = pluginFirstNonEmpty(prof.Name, name), prof.Avatar
	}
	ui.Row(c.Key(key)).FillWidth().Padding(10, 12).Gap(10).AlignItems(ui.Center).Children(func() {
		a.pluginAvatar(c, p, avatar, name, 40)
		ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			rawText(c, name).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine()
			if prof != nil && prof.Desc != "" {
				rawText(c, prof.Desc).FontSize(12).TextColor(pal.muted).SingleLine()
			}
		})
		if prof != nil && p.hasCap(plugin.CapInteract) && prof.ID != p.authInfo.UserID {
			target := plugin.UserList(up.who)
			st := p.noteState(target, &plugin.NoteSocial{Following: prof.Following})
			following := st.social.Following
			lbl := onOff(following, "已关注", "+ 关注")
			b := ui.ButtonBase(c.Key(key + ":follow")).Height(26).PaddingX(10).Radius(6).Center().FocusRing(false).Label(tl(lbl))
			b.Background(onOff(following, pal.well, onOff(b.Hovered(), pal.accent.Alpha(0.88), pal.accent)))
			b.Children(func() {
				ui.Text(c, tl(lbl)).FontSize(12).FontWeight(boldWeight(600)).TextColor(onOff(following, pal.muted, white)).SingleLine()
			})
			if b.Clicked() {
				a.pluginInteract(p, st, target, plugin.InteractFollow)
			}
		}
	})
}

// ---------- Right Pane: Full Content Reader + Minimal Sticky Bottom Bar ----------

func feedContentKindLabel(card plugin.CatalogCard) string {
	switch {
	case card.ContentKind == "video" || strings.HasPrefix(card.ID, "zvideo:"):
		return "视频"
	case card.ContentKind == plugin.ContentKindGallery:
		return "图集"
	case strings.HasPrefix(card.ID, "favlist:"):
		return "收藏夹"
	case card.ContentKind == plugin.ContentKindList || strings.HasPrefix(card.ID, "column:"):
		return "专栏"
	case card.ContentKind == "pin" || strings.HasPrefix(card.ID, "pin:"):
		return "想法"
	case card.ContentKind == "article" || strings.HasPrefix(card.ID, "article:"):
		return "文章"
	case card.ContentKind == "answer" || strings.HasPrefix(card.ID, "answer:"):
		return "回答"
	case card.ContentKind == "question" || strings.HasPrefix(card.ID, "question:"):
		return "问题"
	default:
		return "内容"
	}
}

func (a *app) pluginFeedReaderPlaceholder(c *ui.Context, p *pluginApp, key string, src feedWorkspaceSource) {
	feedHeader(c, key+":head", "阅读顶栏", &p.feed.readerScroll).Left(feedBarRight)
	ui.Column(c.Key(key)).Grow(1).FillWidth().MinHeight(0).Center().Padding(32).Gap(10).Children(func() {
		ui.Icon(c, iconBookOpen).Size(28, 28).TextColor(pal.faint)
		msg := "选择左侧条目开始阅读"
		if src.list != nil && src.list.loading {
			msg = "正在加载内容…"
		}
		ui.Text(c, tl(msg)).FontSize(14).TextColor(pal.muted)
	})
}

func (a *app) pluginFeedReaderPane(
	c *ui.Context,
	p *pluginApp,
	key string,
	src feedWorkspaceSource,
	selCard, readCard plugin.CatalogCard,
	qState *pluginFeedQState,
	ansIdx, ansTotal int,
	readerW float32,
) {
	s := p.uiScale()
	availW := a.pluginFeedAvailW(c)
	isNarrow := availW < pluginFeedNarrowMaxW

	// Trigger chapter load immediately for readable content (answer / article / pin / guest question)
	isVideo := readCard.ContentKind == "video"
	isGallery := readCard.ContentKind == plugin.ContentKindGallery
	isList := readCard.ContentKind == plugin.ContentKindList
	isQuestionOnly := strings.HasPrefix(readCard.ID, "question:")

	var exp *pluginFeedExpanded
	if !isVideo && !isGallery && !isList {
		if !isQuestionOnly || !p.authInfo.SignedIn {
			exp = a.pluginFeedEnsureChapter(p, readCard.ID)
		}
	}

	// Determine question ID for title drill-down (clicking the question title
	// drills the left pane into that question's answer list).
	drillQID := ""
	if strings.HasPrefix(selCard.ID, "question:") {
		drillQID = selCard.ID
	} else if strings.HasPrefix(readCard.WorkID, "question:") {
		drillQID = readCard.WorkID
	} else if strings.HasPrefix(selCard.WorkID, "question:") {
		drillQID = selCard.WorkID
	}

	sheetTitle := pluginFirstNonEmpty(selCard.Title, readCard.Title, readCard.ID)
	if qState != nil && qState.detail != nil && qState.detail.Card.Title != "" &&
		(strings.HasPrefix(selCard.ID, "question:") || selCard.Title == "") {
		sheetTitle = qState.detail.Card.Title
	}

	// 1. Unified Top Header Rail (aligns pixel-for-pixel with Col 1 & Col 3)
	author := feedCardAuthor(readCard)
	feedHeader(c, key+":head", "阅读顶栏", &p.feed.readerScroll).Left(feedBarRight).Children(func() {
		if isNarrow {
			backBtn := ui.ButtonBase(c.Key(key+":narrow-back")).Row().Height(28).Padding(0, 10, 0, 6).Gap(4).
				Radius(6).AlignItems(ui.Center).FocusRing(false).Label(tl("返回列表"))
			if backBtn.Hovered() {
				backBtn.Background(pal.hover)
			}
			backBtn.Children(func() {
				ui.Icon(c, iconBack).Size(14, 14).TextColor(feedBlueTextColor())
				ui.Text(c, tl("返回列表")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(feedBlueTextColor()).SingleLine()
			})
			if backBtn.Clicked() {
				p.feed.narrowReading = false
			}
		} else {
			kindLbl := feedContentKindLabel(readCard)
			ui.Box(c.Key(key + ":kind-pill")).Height(22).PaddingX(8).Radius(5).Center().Shrink(0).
				Background(feedTopicBgColor()).Children(func() {
				ui.Text(c, tl(kindLbl)).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(feedBlueTextColor()).SingleLine()
			})
			if p.feed.readerScroll.Y > tlPx(80, s) { // the sheet's own title is out of sight
				rawText(c, sheetTitle).FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine().Shrink(1).MinWidth(0)
			}
		}

		ui.Box(c).Grow(1)

		if pluginReaderOf(p) != nil && !isVideo && !isGallery && !isList {
			rdBtn := ui.ButtonBase(c.Key(key + ":ebook")).Row().Height(26).PaddingX(9).Gap(4).Radius(6).
				AlignItems(ui.Center).FocusRing(false).Shrink(0).Label(tl("翻页阅读"))
			if rdBtn.Hovered() {
				rdBtn.Background(pal.hover)
			}
			rdBtn.Children(func() {
				ui.Icon(c, iconBookOpen).Size(13, 13).TextColor(onOff(rdBtn.Hovered(), feedBlueTextColor(), feedMutedColor()))
				ui.Text(c, tl("翻页阅读")).FontSize(12).FontWeight(500).
					TextColor(onOff(rdBtn.Hovered(), feedBlueTextColor(), feedMutedColor())).SingleLine()
			})
			if rdBtn.Clicked() {
				a.pluginOpenReaderWork(p, readCard)
			}
		}

		if !isNarrow {
			focusLbl := onOff(p.feed.focusMode, "退出专注", "专注")
			fBtn := ui.ButtonBase(c.Key(key + ":focus")).Row().Height(26).PaddingX(9).Gap(4).Radius(6).
				AlignItems(ui.Center).FocusRing(false).Shrink(0).Label(tl(focusLbl)).Tooltip(tl("专注阅读 (F)"))
			if p.feed.focusMode {
				fBtn.Background(pal.accent.Alpha(onOff(pal.dark, float32(0.16), 0.10)))
			} else if fBtn.Hovered() {
				fBtn.Background(pal.hover)
			}
			fFg := onOff(p.feed.focusMode, feedBlueTextColor(), onOff(fBtn.Hovered(), pal.strong, feedMutedColor()))
			fBtn.Children(func() {
				ui.Icon(c, iconFeedFocus).Size(13, 13).TextColor(fFg)
				ui.Text(c, tl(focusLbl)).FontSize(12).FontWeight(boldWeight(onOff(p.feed.focusMode, 600, 500))).TextColor(fFg).SingleLine()
			})
			if fBtn.Clicked() {
				p.feed.focusMode = !p.feed.focusMode
			}
		}
	})

	// 2. Scrollable Reading Sheet
	padX := feedBarInset
	bottomPad := onOff(isList, float32(28), feedFootClear+8)
	sheetPadY := onOff(isNarrow, tlPx(18, s), tlPx(26, s))
	sheetPadX := onOff(isNarrow, tlPx(16, s), tlPx(30, s))
	ui.Scroll(c.Key(key+":scroll")).Grow(1).FillWidth().MinHeight(0).
		Padding(feedHeadClear, padX+barGutter, bottomPad, padX+barGutter).
		ScrollbarInsets(feedHeadClear, 0, bottomPad, 0).TrackScroll(&p.feed.readerScroll).Children(func() {
		ui.Row(c).FillWidth().Justify(ui.Center).Children(func() {
			sheetW := min(tlPx(pluginFeedSheetMaxW, s), max(float32(120), readerW-(padX+barGutter)*2))
			sheet := ui.Column(c.Key(key+":sheet:"+readCard.ID)).FillWidth().MaxWidth(tlPx(pluginFeedSheetMaxW, s)).
				Padding(sheetPadY, sheetPadX).Gap(tlPx(14, s)).Radius(18).Background(pal.raised).
				Shadow(0, 8, 28, -10, ui.RGBA(15, 23, 42, onOff(pal.dark, float32(0), 0.14)))
			if bw := sheet.Bounds().W; bw > 0 {
				sheetW = min(sheetW, bw)
			}
			contentW := max(float32(80), sheetW-sheetPadX*2)
			sheet.Children(func() {
				// Topic pills (when question detail is available)
				if qState != nil && qState.detail != nil && len(qState.detail.Card.Genres) > 0 {
					ui.Row(c).Gap(6).Wrap().Children(func() {
						for idx, topic := range qState.detail.Card.Genres {
							tp := strings.TrimSpace(topic)
							if tp == "" {
								continue
							}
							pill := ui.ButtonBase(c.Key(fmt.Sprintf("%s:tp:%d", key, idx))).Height(24).PaddingX(10).
								Radius(12).Center().FocusRing(false).Label(rawStr(tp))
							pill.Background(onOff(pill.Hovered(), pal.press, pal.hover))
							pill.Children(func() {
								rawText(c, tp).FontSize(12).FontWeight(500).TextColor(feedMutedColor()).SingleLine()
							})
							if pill.Clicked() {
								a.pluginSearchFor(p, tp)
							}
						}
					})
				}

				// Clickable Title: clicking a question title drills left pane into that question's answers
				isPin := readCard.ContentKind == "pin"
				if !isPin {
					canDrill := drillQID != "" && !src.isDrill
					titleBtn := ui.ButtonBase(c.Key(key + ":qtitle")).FillWidth().Justify(ui.Start).
						FocusRing(false).Label(rawStr(sheetTitle))
					if canDrill || isList {
						titleBtn.Cursor(ui.CursorPointer)
					}
					titleBtn.Children(func() {
						color := pal.strong
						if (canDrill || isList) && titleBtn.Hovered() {
							color = feedLinkColor()
						}
						rawText(c, sheetTitle).FontSize(tlFont(20, s)).FontWeight(boldWeight(700)).LineHeight(1.38).TextColor(color)
					})
					if titleBtn.Clicked() {
						if isList {
							a.pluginOpenListFor(p, sheetTitle, readCard.ID)
						} else if canDrill {
							a.pluginFeedEnterDrill(p, drillQID, src.title, readCard)
						}
					}
				}

				// Question stats & expandable background description
				a.pluginFeedReaderQuestionMeta(c, p, key+":qmeta", selCard, qState, drillQID, src, contentW)

				ui.Box(c).Height(1).FillWidth().Background(pal.hairline)

				// Author Bio Row
				headline := feedCardHeadline(readCard)
				if author != "" {
					ui.Row(c.Key(key + ":author-row")).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						a.pluginPersonButton(c, p, key+":author", plugin.NoteUser{
							ID:    readCard.AuthorID,
							Name:  author,
							Token: readCard.AuthorToken,
						}, func(hovered bool) {
							ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
								a.pluginSquareAvatar(c, p, readCard.AvatarURL, author, tlPx(34, s), 7)
								ui.Column(c).Gap(2).Shrink(1).MinWidth(0).Children(func() {
									rawText(c, author).FontSize(tlFont(14.5, s)).FontWeight(boldWeight(600)).
										TextColor(onOff(hovered, pal.accent, pal.strong)).SingleLine()
									if headline != "" {
										rawText(c, headline).FontSize(tlFont(12, s)).TextColor(feedMutedColor()).SingleLine()
									}
								})
							})
						})
						ui.Box(c).Grow(1)
						a.pluginFeedFollowButton(c, p, key+":follow", readCard)
					})
				}

				// Body by Content Kind
				switch {
				case isVideo:
					a.pluginFeedVideoBody(c, p, key+":vid", readCard, contentW)
				case isGallery:
					a.pluginFeedGalleryBody(c, p, key+":gal", readCard, contentW)
				case isList:
					a.pluginFeedListBody(c, p, key+":collist", readCard)
				case isQuestionOnly && p.authInfo.SignedIn && qState != nil && qState.answers.loading && len(qState.answers.items) == 0:
					ui.Text(c, tl("正在加载精选回答…")).FontSize(tlFont(14, s)).TextColor(pal.muted).Padding(12, 0)
				case isQuestionOnly && qState != nil && pluginFeedNeedsAuth(p, qState.answers):
					a.pluginFeedAuthPromptCard(c, p, key+":qauth")
				case exp != nil && exp.loading && exp.chapter == nil:
					ui.Text(c, tl("正在加载正文…")).FontSize(tlFont(14, s)).TextColor(pal.muted).Padding(12, 0)
				case exp != nil && exp.err != "" && exp.chapter == nil:
					if strings.Contains(exp.err, "not supported") && strings.TrimSpace(readCard.Description) != "" {
						a.pluginRichText(c, p, key+":fallback-err", strings.TrimSpace(readCard.Description), tlFont(15, s), true).LineHeight(1.76).TextColor(pal.text).Selectable()
					} else {
						a.pluginErrorBanner(c, key+":err", exp.err, func() {
							a.pluginFeedLoadChapter(p, exp, readCard.ID, "")
						})
					}
				case exp != nil && exp.chapter != nil:
					a.pluginFeedChapterContent(c, p, key+":ch", exp.chapter, contentW)
				default:
					if desc := strings.TrimSpace(readCard.Description); desc != "" {
						a.pluginRichText(c, p, key+":fallback", desc, tlFont(15, s), true).LineHeight(1.76).TextColor(pal.text).Selectable()
					}
				}

				// Quiet bottom metadata caption (no extra nested divider line)
				v := p.feedVote(readCard.ID)
				votes := max(int64(0), int64(readCard.HeatValue)+v.delta)
				if votes > 0 && !isList {
					ui.Row(c).FillWidth().Padding(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
						rawText(c, fmt.Sprintf(tl("%s 人赞同"), feedFormatVoteCount(votes))).FontSize(12).TextColor(pal.faint)
					})
				}
			})
		})
	})

	// 2. Minimal Sticky Bottom Action Bar (hidden for column/favlist containers)
	if !isList {
		a.pluginFeedBottomBar(c, p, key+":bar", src, selCard, readCard, qState, ansIdx, ansTotal)
	}
}

func feedParseAnswerCount(remarks string) int {
	for _, part := range strings.Split(remarks, "·") {
		p := strings.TrimSpace(part)
		if !strings.Contains(p, "回答") {
			continue
		}
		var digits strings.Builder
		for _, r := range p {
			if r >= '0' && r <= '9' {
				digits.WriteRune(r)
			}
		}
		if digits.Len() > 0 {
			if n, err := strconv.Atoi(digits.String()); err == nil && n > 0 {
				return n
			}
		}
	}
	return 0
}

func (a *app) pluginFeedReaderQuestionMeta(c *ui.Context, p *pluginApp, key string, selCard plugin.CatalogCard, qState *pluginFeedQState, drillQID string, src feedWorkspaceSource, contentW float32) {
	s := p.uiScale()
	var followers, visits, qDesc string
	var totalAns int
	var qImages []plugin.GalleryImage
	if qState != nil && qState.detail != nil {
		followers, visits = feedParseQuestionStats(qState.detail.EpisodeProgressText)
		qDesc = strings.TrimSpace(qState.detail.Description)
		totalAns = qState.detail.TotalEpisodeCount
		if totalAns <= 0 {
			totalAns = feedParseAnswerCount(qState.detail.Card.Remarks)
		}
		qImages = qState.detail.Images
		if len(qImages) == 0 {
			qImages = qState.detail.Card.Media
		}
	}
	if qDesc == "" && strings.HasPrefix(selCard.ID, "question:") {
		qDesc = strings.TrimSpace(selCard.Description)
	}
	if totalAns <= 0 && strings.HasPrefix(selCard.ID, "question:") {
		totalAns = feedParseAnswerCount(selCard.Remarks)
	}
	if totalAns <= 0 && qState != nil && qState.answers != nil && len(qState.answers.items) > 0 {
		totalAns = len(qState.answers.items)
	}
	if len(qImages) == 0 && strings.HasPrefix(selCard.ID, "question:") {
		qImages = selCard.Media
	}
	var qImgURLs []string
	for _, im := range qImages {
		if u := strings.TrimSpace(im.URL); u != "" {
			qImgURLs = append(qImgURLs, u)
		}
	}
	hasQBody := qDesc != "" || len(qImgURLs) > 0
	canDrill := drillQID != "" && !src.isDrill
	if followers == "" && visits == "" && totalAns <= 0 && !hasQBody && !canDrill {
		return
	}

	if p.feed.descExpanded == nil {
		p.feed.descExpanded = map[string]bool{}
	}
	descKey := pluginFirstNonEmpty(drillQID, selCard.ID)
	expanded := p.feed.descExpanded[descKey]
	needsExpand := len([]rune(qDesc)) > 80 || len(qImgURLs) > 0

	// Question description (问题简介) shown directly below the question title.
	if qDesc != "" && !expanded {
		descEl := rawText(c, qDesc).FontSize(tlFont(13.5, s)).LineHeight(1.62).
			TextColor(onOff(needsExpand, pal.muted, pal.text))
		if needsExpand {
			descEl.MaxLines(3)
		} else {
			descEl.Selectable()
		}
	}

	ui.Row(c.Key(key + ":strip")).FillWidth().Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
		if canDrill {
			lbl := tl("全部回答 ›")
			db := ui.ButtonBase(c.Key(key + ":drill-btn")).Cursor(ui.CursorPointer).FocusRing(false).Label(rawStr(lbl))
			db.Children(func() {
				rawText(c, lbl).FontSize(12).FontWeight(500).TextColor(onOff(db.Hovered(), pal.accent, feedLinkColor())).SingleLine()
			})
			if db.Clicked() {
				a.pluginFeedEnterDrill(p, drillQID, src.title, selCard)
			}
		}
		if totalAns > 0 {
			rawText(c, fmt.Sprintf(tl("%d 个回答"), totalAns)).FontSize(12).TextColor(feedMutedColor()).SingleLine()
		}
		if followers != "" {
			rawText(c, followers+tl(" 人关注")).FontSize(12).TextColor(feedMutedColor()).SingleLine()
		}
		if visits != "" {
			rawText(c, visits+tl(" 浏览")).FontSize(12).TextColor(feedMutedColor()).SingleLine()
		}
		if needsExpand {
			lbl := onOff(expanded, "收起问题背景 ∧", "展开问题背景 ∨")
			b := ui.ButtonBase(c.Key(key + ":desc-btn")).Cursor(ui.CursorPointer).FocusRing(false).Label(tl(lbl))
			b.Children(func() {
				ui.Text(c, tl(lbl)).FontSize(12).FontWeight(500).TextColor(onOff(b.Hovered(), pal.accent, feedLinkColor())).SingleLine()
			})
			if b.Clicked() {
				p.feed.descExpanded[descKey] = !expanded
			}
		}
		if len(qImgURLs) > 0 && !expanded {
			picLbl := tl("查看问题配图")
			if len(qImgURLs) > 1 {
				picLbl = fmt.Sprintf(tl("查看问题配图 (%d)"), len(qImgURLs))
			}
			pb := ui.ButtonBase(c.Key(key + ":qpic-btn")).Cursor(ui.CursorPointer).FocusRing(false).Label(rawStr(picLbl))
			pb.Children(func() {
				rawText(c, picLbl).FontSize(12).FontWeight(500).TextColor(onOff(pb.Hovered(), pal.accent, feedLinkColor())).SingleLine()
			})
			if pb.Clicked() {
				a.openPluginPicViewer(p, qImgURLs, 0)
			}
		}
	})

	if hasQBody && expanded {
		ui.Column(c.Key(key+":desc-box")).FillWidth().Padding(10, 12).Gap(10).Radius(8).
			Background(feedBackdropColor()).Border(1, pal.hairline).Children(func() {
			if qDesc != "" {
				rawText(c, qDesc).FontSize(tlFont(13.5, s)).LineHeight(1.65).TextColor(pal.text).Selectable()
			}
			if len(qImgURLs) > 0 {
				descInnerW := max(float32(80), contentW-26)
				thumbW := min(descInnerW, onOff(len(qImgURLs) == 1, tlPx(240, s), tlPx(136, s)))
				thumbH := onOff(len(qImgURLs) == 1, thumbW*2/3, thumbW*98/136)
				ui.Row(c.Key(key + ":desc-imgs")).Gap(8).Wrap().Children(func() {
					for idx, u := range qImgURLs {
						imgIdx, imgURL := idx, u
						lbl := feedImageButtonLabel(imgIdx, len(qImgURLs))
						ib := ui.ButtonBase(c.Key(fmt.Sprintf("%s:qimg:%d", key, imgIdx))).Size(thumbW, thumbH).
							Radius(7).Clip().Background(pal.well).Cursor(ui.CursorPointer).FocusRing(false).Label(rawStr(lbl))
						ib.Border(1, onOff(ib.Hovered(), pal.accent.Alpha(0.55), pal.hairline))
						ib.Children(func() {
							if p.img != nil {
								fit := onOff(len(qImgURLs) == 1, ui.Contain, ui.Cover)
								if bmp := p.img.getSized(imgURL, coverEdge); bmp != nil {
									ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(fit).Transition(coverFadeFor(bmp)).PassThrough()
								}
								pictureFailed(c, p.img, imgURL, pal.muted)
							}
						})
						if ib.Clicked() && !retryPicture(p.img, imgURL) {
							a.openPluginPicViewer(p, qImgURLs, imgIdx)
						}
					}
				})
			}
		})
	}
}

func (a *app) pluginFeedVideoBody(c *ui.Context, p *pluginApp, key string, card plugin.CatalogCard, contentW float32) {
	card = p.bindPoster(card)
	s := p.uiScale()
	stageH := min(tlPx(330, s), max(tlPx(160, s), contentW*9/16))
	stage := ui.ButtonBase(c.Key(key + ":stage")).FillWidth().Height(stageH).Radius(10).Clip().
		Background(ui.Hex("#0D1017")).FocusRing(false).Label(tl("播放视频"))
	stage.Children(func() {
		if card.PosterURL != "" && p.img != nil {
			if bmp := p.img.getSized(card.PosterURL, coverEdge); bmp != nil {
				ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Transition(coverFadeFor(bmp))
			}
		}
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Background(ui.RGBA(0, 0, 0, 0.30)).Children(func() {
			ui.Box(c).Size(56, 56).Radius(28).Center().Background(pal.accent.Alpha(0.92)).Children(func() {
				ui.Icon(c, iconPlay).Size(22, 22).TextColor(white)
			})
		})
	})
	if stage.Clicked() {
		a.pluginOpenCardFor(p, card)
	}
	if desc := strings.TrimSpace(card.Description); desc != "" {
		a.pluginRichText(c, p, key+":desc", desc, tlFont(14.5, s), true).LineHeight(1.72).TextColor(pal.text).Selectable()
	}
}

func (a *app) pluginFeedGalleryBody(c *ui.Context, p *pluginApp, key string, card plugin.CatalogCard, contentW float32) {
	s := p.uiScale()
	imgs := card.Media
	var gs *pluginFeedGalState
	if len(imgs) == 0 && card.ID != "" {
		gs = a.pluginFeedEnsureGalleryDetail(p, card.ID)
		if gs != nil && gs.detail != nil {
			imgs = gs.detail.Images
			if len(imgs) == 0 {
				imgs = gs.detail.Card.Media
			}
		}
	}
	if len(imgs) == 0 && strings.TrimSpace(card.PosterURL) != "" {
		imgs = []plugin.GalleryImage{{URL: strings.TrimSpace(card.PosterURL)}}
	}

	desc := strings.TrimSpace(card.Description)
	if desc == "" && gs != nil && gs.detail != nil {
		desc = strings.TrimSpace(pluginFirstNonEmpty(gs.detail.Description, gs.detail.Card.Description))
	}
	if desc != "" {
		a.pluginRichText(c, p, key+":desc", desc, tlFont(15, s), true).LineHeight(1.74).TextColor(pal.strong).Selectable()
	}

	var urls []string
	var validImgs []plugin.GalleryImage
	for _, im := range imgs {
		if u := strings.TrimSpace(im.URL); u != "" {
			urls = append(urls, u)
			validImgs = append(validImgs, im)
		}
	}

	if len(urls) == 1 {
		imgW := min(max(float32(80), contentW), tlPx(540, s))
		imgH := min(tlPx(320, s), max(tlPx(120, s), imgW*0.62))
		if validImgs[0].Width > 0 && validImgs[0].Height > 0 {
			ratio := float32(validImgs[0].Height) / float32(validImgs[0].Width)
			imgH = min(tlPx(460, s), max(tlPx(120, s), imgW*ratio))
		}
		imgBtn := ui.ButtonBase(c.Key(key + ":img:0")).Width(imgW).Height(imgH).Radius(10).Clip().
			Background(pal.well).Cursor(ui.CursorPointer).FocusRing(false).Label(tl("查看图片"))
		imgBtn.Border(1, onOff(imgBtn.Hovered(), pal.accent.Alpha(0.55), pal.hairline))
		imgBtn.Children(func() {
			if p.img != nil {
				if bmp := p.img.getSized(urls[0], 960); bmp != nil {
					ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Contain).Transition(coverFadeFor(bmp)).PassThrough()
				}
				pictureFailed(c, p.img, urls[0], pal.muted)
			}
		})
		if imgBtn.Clicked() && !retryPicture(p.img, urls[0]) {
			a.openPluginPicViewer(p, urls, 0)
		}
	} else if len(urls) > 1 {
		cols := 3
		if len(urls) == 2 || len(urls) == 4 {
			cols = 2
		}
		const gap = float32(6)
		gridW := min(max(float32(80), contentW), tlPx(540, s))
		cellW := max(float32(48), (gridW-gap*float32(cols-1))/float32(cols))
		cellH := onOff(cols == 2, cellW*0.78, cellW)
		edge := onOff(cols == 2, 960, coverEdge)
		ui.Column(c.Key(key + ":grid")).Gap(gap).Children(func() {
			for start := 0; start < len(urls); start += cols {
				end := min(len(urls), start+cols)
				ui.Row(c.Key(start)).Gap(gap).Children(func() {
					for idx := start; idx < end; idx++ {
						imgIdx := idx
						u := urls[imgIdx]
						lbl := feedImageButtonLabel(imgIdx, len(urls))
						tile := ui.ButtonBase(c.Key(fmt.Sprintf("%s:img:%d", key, imgIdx))).Size(cellW, cellH).
							Radius(8).Clip().Background(pal.well).Cursor(ui.CursorPointer).FocusRing(false).Label(rawStr(lbl))
						tile.Border(1, onOff(tile.Hovered(), pal.accent.Alpha(0.55), pal.hairline))
						tile.Children(func() {
							if p.img != nil {
								if bmp := p.img.getSized(u, edge); bmp != nil {
									ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Transition(coverFadeFor(bmp)).PassThrough()
								}
								pictureFailed(c, p.img, u, pal.muted)
							}
						})
						if tile.Clicked() && !retryPicture(p.img, u) {
							a.openPluginPicViewer(p, urls, imgIdx)
						}
					}
				})
			}
		})
	}

	btn := ui.ButtonBase(c.Key(key + ":open")).Height(34).PaddingX(14).Radius(8).Center().
		Cursor(ui.CursorPointer).FocusRing(false).
		Background(pal.accent.Alpha(0.11)).Label(tl("查看完整图集"))
	btn.Children(func() {
		ui.Text(c, tl("查看完整图集")).FontSize(13).FontWeight(boldWeight(600)).TextColor(feedBlueTextColor()).SingleLine()
	})
	if btn.Clicked() {
		a.pluginOpenCardFor(p, card)
	}
}

func (a *app) pluginFeedListBody(c *ui.Context, p *pluginApp, key string, card plugin.CatalogCard) {
	s := p.uiScale()
	if desc := strings.TrimSpace(card.Description); desc != "" {
		rawText(c, desc).FontSize(tlFont(14.5, s)).LineHeight(1.72).TextColor(pal.text).Selectable()
	}
	if card.Remarks != "" {
		rawText(c, card.Remarks).FontSize(12.5).TextColor(feedMutedColor())
	}
	open := onOff(strings.HasPrefix(card.ID, "favlist:"), "进入收藏夹 ›", "进入专栏 ›")
	btn := ui.ButtonBase(c.Key(key + ":open")).Height(36).PaddingX(16).Radius(8).Center().FocusRing(false).
		Background(pal.accent).Label(tl(open))
	btn.Children(func() {
		ui.Text(c, tl(open)).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
	})
	if btn.Clicked() {
		a.pluginOpenListFor(p, card.Title, card.ID)
	}
}

func (a *app) pluginFeedFollowButton(c *ui.Context, p *pluginApp, key string, card plugin.CatalogCard) {
	if !p.hasCap(plugin.CapInteract) {
		return
	}
	target := feedFollowTarget(card)
	if target == "" {
		return
	}
	st := p.noteState(target, &plugin.NoteSocial{})
	following := st.social.Following
	lbl := onOff(following, "已关注", "+ 关注")
	btn := ui.ButtonBase(c.Key(key)).Height(28).PaddingX(12).Radius(7).Center().Shrink(0).
		FocusRing(false).Label(tl(lbl))
	bg := onOff(following, pal.well, onOff(btn.Hovered(), pal.accent.Alpha(0.16), pal.accent.Alpha(0.10)))
	fg := onOff(following, feedMutedColor(), feedBlueTextColor())
	btn.Background(bg).Children(func() {
		ui.Text(c, tl(lbl)).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(fg).SingleLine()
	})
	if btn.Clicked() {
		a.pluginInteract(p, st, target, plugin.InteractFollow)
	}
}

func (a *app) pluginFeedChapterContent(c *ui.Context, p *pluginApp, key string, ch *plugin.ChapterContent, contentW float32) {
	s := p.uiScale()
	blockImgs := map[int]plugin.ChapterImage{}
	for _, im := range ch.Images {
		if !im.Inline && strings.TrimSpace(im.URL) != "" {
			blockImgs[im.Index] = im
		}
	}
	var imgURLs []string
	imgOrderByPara := map[int]int{}
	for i := range ch.Paragraphs {
		if im, ok := blockImgs[i]; ok {
			imgOrderByPara[i] = len(imgURLs)
			imgURLs = append(imgURLs, strings.TrimSpace(im.URL))
		}
	}
	lastTextIdx := -1
	for i := len(ch.Paragraphs) - 1; i >= 0; i-- {
		if _, isImg := blockImgs[i]; isImg {
			continue
		}
		if strings.TrimSpace(strings.ReplaceAll(ch.Paragraphs[i], "\uFFFC", "")) != "" {
			lastTextIdx = i
			break
		}
	}
	maxImgW := max(float32(80), contentW)
	// One selection over all paragraphs so dragging selects across paragraphs.
	ui.Column(c.Key(key + ":body")).FillWidth().Gap(tlPx(10, s)).Selectable().Children(func() {
		for i, para := range ch.Paragraphs {
			if im, ok := blockImgs[i]; ok {
				picIdx := imgOrderByPara[i]
				imgURL := strings.TrimSpace(im.URL)
				imgW := min(maxImgW, tlPx(580, s))
				imgH := imgW * 0.56
				var bmp *ui.Bitmap
				if p.img != nil {
					bmp = p.img.getSized(imgURL, 960)
				}
				if im.Ratio > 0 {
					imgH = min(tlPx(500, s), max(tlPx(100, s), imgW*float32(im.Ratio)))
				} else if bmp != nil { // no larger than it is: a formula is a few characters wide
					w, h := bmp.Size()
					imgW = min(imgW, tlPx(float32(w), s))
					imgH = min(tlPx(500, s), imgW*float32(h)/float32(w))
				}
				lbl := feedImageButtonLabel(picIdx, len(imgURLs))
				imgBtn := ui.ButtonBase(c.Key(fmt.Sprintf("%s:img:%d", key, i))).Width(imgW).Height(imgH).
					Radius(8).Clip().Background(pal.well).Cursor(ui.CursorPointer).FocusRing(false).Label(rawStr(lbl))
				hovered := imgBtn.Hovered()
				imgBtn.Border(1, onOff(hovered, pal.accent.Alpha(0.55), pal.hairline))
				imgBtn.Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Contain).Transition(coverFadeFor(bmp)).PassThrough()
					}
					pictureFailed(c, p.img, imgURL, pal.muted)
					if hovered {
						ui.Box(c).Absolute().Right(8).Bottom(8).Size(26, 26).Radius(13).Center().
							Background(ui.RGBA(0, 0, 0, 0.52)).PassThrough().Children(func() {
							ui.Icon(c, iconZoomIn).Size(14, 14).TextColor(white)
						})
					}
				})
				if imgBtn.Clicked() && !retryPicture(p.img, imgURL) {
					a.openPluginPicViewer(p, imgURLs, picIdx)
				}
				continue
			}
			txt := strings.TrimSpace(strings.ReplaceAll(para, "\uFFFC", ""))
			if txt == "" {
				continue
			}
			if i == lastTextIdx && (strings.HasPrefix(txt, "发布于 ") || strings.HasPrefix(txt, "编辑于 ")) {
				rawText(c, txt).FontSize(12).LineHeight(1.5).TextColor(pal.faint).Padding(4, 0, 0, 0)
				continue
			}
			a.pluginRichText(c, p, fmt.Sprintf("%s:p:%d", key, i), txt, tlFont(15, s), true).LineHeight(1.78).TextColor(pal.text)
		}
	})
	if strings.TrimSpace(ch.Notice) != "" {
		ui.Row(c.Key(key+":notice")).FillWidth().Padding(10, 12).Gap(10).Radius(8).AlignItems(ui.Center).
			Background(pal.accent.Alpha(0.08)).Border(1, pal.accent.Alpha(0.22)).Children(func() {
			rawText(c, ch.Notice).FontSize(12.5).TextColor(pal.text).Grow(1).Shrink(1).MinWidth(0)
			if !p.authInfo.SignedIn {
				if ui.Button(c.Key(key+":notice-login"), tl("登录知乎")).Clicked() {
					a.pluginOpenAuth(p)
				}
			}
		})
	}
}

// ---------- Minimal Sticky Bottom Action Bar ----------

func (a *app) pluginFeedBottomBar(
	c *ui.Context,
	p *pluginApp,
	key string,
	src feedWorkspaceSource,
	selCard, readCard plugin.CatalogCard,
	qState *pluginFeedQState,
	ansIdx, ansTotal int,
) {
	v := p.feedVote(readCard.ID)
	voteCount := max(int64(0), int64(readCard.HeatValue)+v.delta)
	commentN, _ := strconv.Atoi(strings.TrimSpace(readCard.Score))

	dock := ui.Row(c.Key(key + ":dock")).Absolute().Left(0).Right(0).Bottom(feedBarInset).Justify(ui.Center).PassThrough().ZIndex(5)
	bar := func() {
		// Left side: Paired vote pill + Collect + Comments toggle
		upTint := onOff(pal.dark, float32(0.16), 0.10)
		upHover := onOff(pal.dark, float32(0.24), 0.16)
		voteBorder := pal.accent.Alpha(onOff(pal.dark, float32(0.28), 0.20))
		ui.Row(c.Key(key+":vote")).Height(34).Radius(17).Clip().AlignItems(ui.Center).Shrink(0).
			Border(1, voteBorder).Children(func() {
			upLbl := tl("赞同")
			if v.voted {
				upLbl = tl("已赞同")
			}
			if voteCount > 0 {
				upLbl += " " + feedFormatVoteCount(voteCount)
			}
			upBtn := ui.ButtonBase(c.Key(key + ":up")).FillHeight().PaddingX(11).Gap(5).
				AlignItems(ui.Center).FocusRing(false).Label(rawStr(upLbl))
			upBg := onOff(v.voted, pal.accent, onOff(upBtn.Hovered(), pal.accent.Alpha(upHover), pal.accent.Alpha(upTint)))
			upFg := onOff(v.voted, white, feedBlueTextColor())
			upBtn.Background(upBg).Children(func() {
				ui.Icon(c, iconVoteUp).Size(10.5, 10.5).TextColor(upFg)
				rawText(c, upLbl).FontSize(13).FontWeight(boldWeight(600)).TextColor(upFg).SingleLine()
			})
			if upBtn.Clicked() {
				a.pluginFeedToggleVote(p, readCard.ID, true)
			}

			ui.Box(c).Width(1).FillHeight().Background(voteBorder)

			downBtn := ui.ButtonBase(c.Key(key + ":down")).Width(30).FillHeight().Center().
				FocusRing(false).Label(tl("反对"))
			downBg := onOff(v.downvoted, pal.accent, onOff(downBtn.Hovered(), pal.accent.Alpha(upHover), pal.accent.Alpha(upTint)))
			downFg := onOff(v.downvoted, white, feedBlueTextColor())
			downBtn.Background(downBg).Children(func() {
				ui.Icon(c, iconVoteDown).Size(10.5, 10.5).TextColor(downFg)
			})
			if downBtn.Clicked() {
				a.pluginFeedToggleVote(p, readCard.ID, false)
			}
		})

		colLbl := onOff(v.collected, "已收藏", "收藏")
		colBtn := ui.ButtonBase(c.Key(key + ":col")).Height(34).PaddingX(12).Gap(5).Radius(17).
			AlignItems(ui.Center).FocusRing(false).Shrink(0).Label(tl(colLbl))
		if v.collected {
			colBtn.Background(pal.accent.Alpha(onOff(pal.dark, float32(0.16), 0.10)))
		} else if colBtn.Hovered() {
			colBtn.Background(pal.hover)
		}
		colFg := onOff(v.collected, feedBlueTextColor(), onOff(colBtn.Hovered(), pal.strong, feedMutedColor()))
		colBtn.Children(func() {
			ui.Icon(c, iconStar).Size(14, 14).TextColor(colFg)
			ui.Text(c, tl(colLbl)).FontSize(13).FontWeight(boldWeight(onOff(v.collected, 600, 500))).TextColor(colFg).SingleLine()
		})
		if colBtn.Clicked() {
			a.pluginFeedToggleCollect(p, readCard.ID)
		}

		if p.hasCap(plugin.CapComments) {
			cmLbl := tl("评论")
			if commentN > 0 {
				cmLbl = fmt.Sprintf(tl("评论 %d"), commentN)
			}
			cmBtn := ui.ButtonBase(c.Key(key + ":cm")).Height(34).PaddingX(12).Gap(5).Radius(17).
				AlignItems(ui.Center).FocusRing(false).Shrink(0).Label(rawStr(cmLbl))
			if p.feed.commentsOpen {
				cmBtn.Background(pal.press)
			} else if cmBtn.Hovered() {
				cmBtn.Background(pal.hover)
			}
			cmFg := onOff(p.feed.commentsOpen, pal.strong, onOff(cmBtn.Hovered(), pal.strong, feedMutedColor()))
			cmBtn.Children(func() {
				ui.Icon(c, iconComment).Size(14, 14).TextColor(cmFg)
				rawText(c, cmLbl).FontSize(13).FontWeight(boldWeight(onOff(p.feed.commentsOpen, 600, 500))).TextColor(cmFg).SingleLine()
			})
			if cmBtn.Clicked() {
				p.feed.commentsOpen = !p.feed.commentsOpen
			}
		}

		// Compact ‹ 1 / N › answer stepper when multiple answers exist
		if ansTotal > 1 {
			ui.Row(c.Key(key + ":stepper")).Height(34).Padding(4).Gap(2).Radius(17).AlignItems(ui.Center).Shrink(0).
				Background(pal.hover).Children(func() {
				prevDisabled := ansIdx <= 0
				prevBtn := ui.ButtonBase(c.Key(key+":prev")).Size(26, 26).Radius(13).Center().
					Disabled(prevDisabled).FocusRing(false).Label(tl("上一条回答")).Tooltip(tl("上一条回答 (←)"))
				if !prevDisabled && prevBtn.Hovered() {
					prevBtn.Background(pal.hover)
				}
				prevBtn.Children(func() {
					ui.Icon(c, iconBack).Size(14, 14).TextColor(onOff(prevDisabled, pal.faint, pal.text))
				})
				if prevBtn.Clicked() {
					a.pluginFeedStepAnswer(p, -1)
				}

				rawText(c, fmt.Sprintf("%d / %d", ansIdx+1, ansTotal)).FontSize(12.5).FontWeight(500).
					TextColor(pal.muted).Padding(0, 6).SingleLine()

				nextDisabled := ansIdx >= ansTotal-1
				nextBtn := ui.ButtonBase(c.Key(key+":next")).Size(26, 26).Radius(13).Center().
					Disabled(nextDisabled).FocusRing(false).Label(tl("下一条回答")).Tooltip(tl("下一条回答 (→)"))
				if !nextDisabled && nextBtn.Hovered() {
					nextBtn.Background(pal.hover)
				}
				nextBtn.Children(func() {
					ui.Icon(c, iconFeedNext).Size(14, 14).TextColor(onOff(nextDisabled, pal.faint, pal.text))
				})
				if nextBtn.Clicked() {
					a.pluginFeedStepAnswer(p, 1)
				}
			})
		}
	}
	dock.Children(func() {
		feedBarWheel(feedGlass(ui.Row(c.Key(key)), pluginFeedFooterH), &p.feed.readerScroll).PaddingX(9).Gap(6).AlignItems(ui.Center).
			Label(tl("阅读底栏")).Children(bar)
	})
}

// ---------- Rightmost Comments Pane / Drawer ----------

func (a *app) pluginFeedCommentsPane(c *ui.Context, p *pluginApp, key string, card plugin.CatalogCard) {
	box := p.feedCommentBox(card.ID)
	box.open = true
	cm := box.cm
	if cm == nil {
		return
	}
	a.pluginEnsureEmojis(p)
	if !cm.loaded && !cm.loading && cm.err == "" {
		a.pluginLoadComments(p, cm, !box.sortLatest)
	}
	if p.feed.cmOwner != card.ID {
		p.feed.cmOwner = card.ID
		p.feed.cmScroll = ui.ScrollState{}
	}

	countHint, _ := strconv.Atoi(strings.TrimSpace(card.Score))
	displayCount := max(countHint, len(cm.items))
	headTitle := tl("评论")
	if displayCount > 0 {
		headTitle = fmt.Sprintf(tl("%d 条评论"), displayCount)
	}

	// Header: count + [ 默认 | 最新 ] + close ×
	feedHeader(c, key+":head", "评论顶栏", &p.feed.cmScroll).Padding(0, 8, 0, 16).Children(func() {
		rawText(c, headTitle).FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.strong).Grow(1).SingleLine()
		segBg := pal.hover
		ui.Row(c.Key(key + ":sort")).Height(28).Padding(3).Gap(2).Radius(14).AlignItems(ui.Center).Background(segBg).Children(func() {
			sortOpt := func(id, lbl string, latest bool) {
				active := box.sortLatest == latest
				b := ui.ButtonBase(c.Key(key + ":sort:" + id)).Height(22).PaddingX(9).Radius(11).Center().FocusRing(false).Label(tl(lbl))
				if active {
					b.Background(onOff(pal.dark, pal.raised, white))
				}
				b.Children(func() {
					ui.Text(c, tl(lbl)).FontSize(11.5).FontWeight(boldWeight(onOff(active, 600, 400))).
						TextColor(onOff(active, pal.strong, onOff(b.Hovered(), pal.strong, feedMutedColor()))).SingleLine()
				})
				if b.Clicked() && box.sortLatest != latest {
					box.sortLatest = latest
					if cm.cancel != nil {
						cm.cancel()
						cm.cancel = nil
					}
					cm.loading = false
					cm.items = nil
					cm.loaded = false
					cm.err = ""
					cm.hasMore = false
					cm.expanded = map[string]*pluginReplyState{}
					cm.cursor = onOff(box.sortLatest, "order:ts", "")
					a.pluginLoadComments(p, cm, false)
				}
			}
			sortOpt("score", "默认", false)
			sortOpt("ts", "最新", true)
		})
		if iconButton(c.Key(key+":close"), iconClose, 13, pal.muted, "关闭评论").Clicked() {
			p.feed.commentsOpen = false
		}
	})

	// Independently scrollable comment list
	_, canPost := p.commentsPoster()
	bottomPad := onOff(canPost, feedFootClear, 16)
	list := ui.Scroll(c.Key(key+":scroll")).Grow(1).FillWidth().MinHeight(0).Padding(feedHeadClear, 12+barGutter, bottomPad, 14).
		ScrollbarInsets(feedHeadClear, 0, bottomPad, 0).TrackScroll(&p.feed.cmScroll)
	list.Children(func() {
		ui.Column(c).FillWidth().Gap(2).Children(func() {
			if cm.loading && len(cm.items) == 0 {
				ui.Text(c, tl("载入中…")).FontSize(13).TextColor(pal.muted).Padding(12, 4)
			} else if cm.err != "" && len(cm.items) == 0 {
				a.pluginErrorBanner(c, key+":err", cm.err, func() {
					cm.cursor = onOff(box.sortLatest, "order:ts", "")
					a.pluginLoadComments(p, cm, false)
				})
			} else if cm.loaded && len(cm.items) == 0 {
				ui.Text(c, tl("还没有评论，来抢沙发")).FontSize(13).TextColor(pal.muted).Padding(12, 4)
			}

			for idx, it := range cm.items {
				if idx > 0 {
					ui.Box(c).Height(1).FillWidth().Background(pal.hairline).Margin(4, 0)
				}
				a.pluginFeedCommentItem(c, p, key+":"+it.ID, cm, it, list.Bounds().Y+feedHeadClear)
			}

			if cm.hasMore {
				lbl := onOff(cm.loading, "载入中…", "展开更多评论")
				moreBtn := ui.ButtonBase(c.Key(key + ":more")).Height(30).PaddingX(8).Radius(6).
					AlignItems(ui.Center).FocusRing(false).Disabled(cm.loading).Label(tl(lbl))
				moreBtn.Children(func() {
					ui.Text(c, tl(lbl)).FontSize(12.5).FontWeight(500).TextColor(onOff(moreBtn.Hovered(), feedBlueTextColor(), feedLinkColor()))
				})
				if moreBtn.Clicked() {
					a.pluginLoadComments(p, cm, false)
				}
			}
		})
	})

	// Sticky bottom composer
	if canPost {
		if cm.replyTo != "" || cm.postErr != "" {
			ui.Column(c.Key(key+":comp-status")).Absolute().Left(feedBarInset).Right(feedBarRight).Bottom(feedFootClear-2).
				Padding(8, 14).Gap(4).Radius(16).Material(glassLook()).ZIndex(5).Children(func() {
				if cm.replyTo != "" {
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, tl("回复 @"+cm.replyName)).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(pal.accent).Grow(1).SingleLine()
						if iconButton(c.Key(key+":post:cancel"), iconClose, 11, pal.muted, "取消回复").Clicked() {
							cm.replyTo = ""
							cm.replyName = ""
						}
					})
				}
				if cm.postErr != "" {
					rawText(c, cm.postErr).FontSize(11.5).TextColor(pal.danger)
				}
			})
		}
		feedBarWheel(feedGlass(ui.Row(c.Key(key+":comp-wrap")), pluginFeedFooterH), &p.feed.cmScroll).
			Absolute().Left(feedBarInset).Right(feedBarRight).Bottom(feedBarInset).PaddingX(9).
			AlignItems(ui.Center).Label(tl("评论底栏")).Children(func() {
			a.pluginFeedCommentComposer(c, p, key+":post", cm)
		})
	}
}

func (a *app) pluginFeedAuthorBadge(c *ui.Context, p *pluginApp) {
	ui.Box(c).Height(16).PaddingX(5).Radius(3).Center().Shrink(0).
		Background(onOff(pal.dark, pal.well, ui.Hex("#F1F2F5"))).Children(func() {
		ui.Text(c, tl("作者")).FontSize(10.5).FontWeight(500).TextColor(feedMutedColor()).SingleLine()
	})
}

func (a *app) pluginFeedCommentFooter(c *ui.Context, p *pluginApp, cm *pluginComments, key string, it plugin.CommentItem, fontSize, iconSize float32) {
	liked, likeCount := feedCommentLikeState(p, it.ID, it.Liked, it.LikeCount)
	meta := it.TimeText
	if it.Location != "" {
		if meta != "" {
			meta += " · "
		}
		meta += it.Location
	}

	ui.Row(c.Key(key + ":foot")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Row(c).Gap(0).AlignItems(ui.Center).Shrink(1).MinWidth(0).Children(func() {
			if meta != "" {
				rawText(c, meta).FontSize(fontSize).TextColor(pal.faint).SingleLine()
			}
			if it.Pinned {
				if meta != "" {
					rawText(c, " · ").FontSize(fontSize).TextColor(pal.faint).SingleLine()
				}
				ui.Text(c, tl("作者置顶")).FontSize(fontSize).TextColor(pal.faint).SingleLine()
			}
		})
		ui.Box(c).Grow(1)
		ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
			if _, ok := p.commentsPoster(); ok {
				rep := ui.ButtonBase(c.Key(key + ":rep")).Row().Gap(3).AlignItems(ui.Center).FocusRing(false).Label(tl("回复"))
				repFg := onOff(rep.Hovered(), pal.accent, pal.faint)
				rep.Children(func() {
					ui.Text(c, tl("回复")).FontSize(fontSize).TextColor(repFg).SingleLine()
				})
				if rep.Clicked() {
					cm.replyTo = it.ID
					cm.replyName = it.Author
					cm.wantFocus = true
				}
			}

			likeLbl := tl("赞")
			if likeCount > 0 {
				likeLbl = feedFormatVoteCount(likeCount)
			}
			likeBtn := ui.ButtonBase(c.Key(key + ":like")).Row().Gap(3).AlignItems(ui.Center).FocusRing(false).Label(rawStr(likeLbl))
			likeFg := onOff(liked, ui.Hex("#F1403C"), onOff(likeBtn.Hovered(), pal.strong, pal.faint))
			likeBtn.Children(func() {
				ui.Icon(c, iconHeartFill).Size(iconSize, iconSize).TextColor(likeFg)
				rawText(c, likeLbl).FontSize(fontSize).TextColor(likeFg).SingleLine()
			})
			if likeBtn.Clicked() {
				a.pluginFeedToggleCommentLike(p, it.ID, it.Liked)
			}
		})
	})
}

func (a *app) pluginFeedReplyItem(c *ui.Context, p *pluginApp, cm *pluginComments, key string, r plugin.CommentReplyItem) ui.Element {
	s := p.uiScale()
	who := plugin.NoteUser{ID: r.AuthorID, Name: r.Author, Token: r.AuthorToken}
	return ui.Row(c.Key(key)).FillWidth().Gap(7).AlignItems(ui.Start).Children(func() {
		a.pluginPersonButton(c, p, key+":av", who, func(bool) {
			a.pluginSquareAvatar(c, p, r.Avatar, r.Author, 22, 4)
		})
		ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
				a.pluginPersonButton(c, p, key+":name", who, func(hovered bool) {
					rawText(c, r.Author).FontSize(tlFont(12.5, s)).FontWeight(boldWeight(600)).
						TextColor(onOff(hovered, pal.accent, pal.strong)).SingleLine()
				})
				if r.IsAuthor {
					a.pluginFeedAuthorBadge(c, p)
				}
				if r.ReplyTo != "" {
					ui.Text(c, tl("回复")).FontSize(12).TextColor(feedMutedColor()).SingleLine()
					rawText(c, r.ReplyTo).FontSize(tlFont(12.5, s)).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine()
				}
			})
			a.pluginRichText(c, p, key+":txt", r.Text, tlFont(13, s), true).LineHeight(1.58).TextColor(pal.text).Selectable()
			a.pluginNoteCommentPics(c, p, key, r.CommentItem)
			a.pluginFeedCommentFooter(c, p, cm, key, r.CommentItem, 11.5, 11.5)
		})
	})
}

// pluginFeedReplies is a comment's replies, folded or not in one panel: the
// replies shown unasked stay put as the others come and go under them.
// folding, if any, is told how much shorter 收起回复 makes the panel.
func (a *app) pluginFeedReplies(c *ui.Context, p *pluginApp, cm *pluginComments, key string, root plugin.CommentItem, folding func(folded float32)) {
	rs := cm.expanded[root.ID]
	replies, more := root.Replies, root.ReplyHasMore || root.ReplyCount > int64(len(root.Replies))
	if rs != nil {
		replies, more = rs.items, rs.hasMore
	}
	if len(replies) == 0 && !more {
		return
	}
	size := tlFont(12, p.uiScale())
	action := func(id, label string, color ui.Color, disabled bool) bool {
		b := ui.ButtonBase(c.Key(key+":"+id)).Padding(2, 0).FocusRing(false).Disabled(disabled).Label(tl(label))
		b.Children(func() {
			ui.Text(c, tl(label)).FontSize(size).FontWeight(500).TextColor(onOff(b.Hovered() && !disabled, feedBlueTextColor(), color)).SingleLine()
		})
		return b.Clicked()
	}
	ui.Column(c.Key(key+":reps")).FillWidth().Gap(8).Margin(4, 0, 0, 0).Padding(8, 10).Radius(12).
		Background(onOff(pal.dark, pal.hover, ui.RGBA(255, 255, 255, 0.55))).Children(func() {
		var firstMore ui.Element
		for i, r := range replies {
			item := a.pluginFeedReplyItem(c, p, cm, key+":r:"+r.ID, r)
			if i == len(root.Replies) {
				firstMore = item
			}
		}
		loading := rs != nil && rs.loading
		unfolded := rs != nil && len(rs.items) > len(root.Replies)
		if !more && !loading && !unfolded {
			return
		}
		foot := ui.Row(c.Key(key + ":acts")).FillWidth().Gap(14).AlignItems(ui.Center)
		foot.Children(func() {
			label := "继续展开回复"
			switch {
			case loading:
				label = "载入回复中…"
			case rs != nil && rs.err != "":
				label = "回复加载失败，重试"
			case !unfolded:
				label = fmt.Sprintf("展开 %d 条回复", root.ReplyCount)
			}
			if more || loading {
				if action("more", label, onOff(loading, feedMutedColor(), feedLinkColor()), loading) {
					a.pluginLoadReplies(p, cm, root)
				}
			}
			if unfolded && action("fold", "收起回复 ∧", feedMutedColor(), false) {
				if folding != nil {
					folding(foot.Bounds().Y - firstMore.Bounds().Y)
				}
				delete(cm.expanded, root.ID)
			}
		})
	})
}

func (a *app) pluginFeedCommentItem(c *ui.Context, p *pluginApp, key string, cm *pluginComments, it plugin.CommentItem, viewTop float32) {
	s := p.uiScale()
	who := plugin.NoteUser{ID: it.AuthorID, Name: it.Author, Token: it.AuthorToken}
	row := ui.Column(c.Key(key)).FillWidth().Padding(8, 2).Gap(5)
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
			a.pluginPersonButton(c, p, key+":av", who, func(bool) {
				a.pluginSquareAvatar(c, p, it.Avatar, it.Author, 28, 6)
			})
			ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					a.pluginPersonButton(c, p, key+":name", who, func(hovered bool) {
						rawText(c, it.Author).FontSize(tlFont(13, s)).FontWeight(boldWeight(600)).
							TextColor(onOff(hovered, pal.accent, pal.strong)).SingleLine()
					})
					if it.IsAuthor {
						a.pluginFeedAuthorBadge(c, p)
					}
				})
				a.pluginRichText(c, p, key+":txt", it.Text, tlFont(13.5, s), true).LineHeight(1.6).TextColor(pal.text).Selectable()
				a.pluginNoteCommentPics(c, p, key, it)
				a.pluginFeedCommentFooter(c, p, cm, key, it, 11.5, 12)

				a.pluginFeedReplies(c, p, cm, key, it, func(folded float32) {
					// The end of a long thread folds up from under the reader:
					// bring its comment back into view.
					if above := min(viewTop-row.Bounds().Y, folded); above > 0 {
						p.feed.cmScroll.Y = max(0, p.feed.cmScroll.Y-above)
					}
				})
			})
		})
	})
}

func (a *app) pluginFeedCommentComposer(c *ui.Context, p *pluginApp, key string, cm *pluginComments) {
	var emojiBtn ui.Element
	hasEmojis := len(p.wf.emojis) > 0
	focused := c.Focused(cm.inputBox)
	ui.Row(c.Key(key+":box")).Grow(1).MinWidth(0).Height(34).Radius(17).Padding(0, 4, 0, 12).Gap(5).AlignItems(ui.Center).
		Background(onOff(focused, pal.raised, pal.hover)).
		Border(1, onOff(focused, pal.accent.Alpha(0.65), ui.Transparent)).Children(func() {
		ph := "理性发言，友善互动"
		if cm.replyTo != "" {
			ph = "写下回复内容…"
		}
		in := ui.TextInputBase(c.Key(key+":in"), &cm.draft).Bind(&cm.inputBox).Grow(1).MinWidth(0).
			Placeholder(tl(ph)).FontSize(13).Label(tl("评论输入框"))
		if cm.wantFocus {
			in.Focus()
			cm.wantFocus = false
		}
		if in.Submitted() {
			a.pluginPostComment(p, cm)
		}
		if hasEmojis {
			eb := ui.ButtonBase(c.Key(key+":emoji")).Size(26, 26).Radius(5).Center().FocusRing(false).Label(tl("选择表情"))
			emojiBtn = eb
			if cm.emojiOpen || eb.Hovered() {
				eb.Background(pal.hover)
			}
			eb.Children(func() {
				ui.Icon(c, iconSmile).Size(15, 15).TextColor(onOff(cm.emojiOpen || eb.Hovered(), pal.accent, feedMutedColor()))
			})
			if eb.Clicked() {
				cm.emojiOpen = !cm.emojiOpen
			}
		}
		disabled := cm.sending || strings.TrimSpace(cm.draft) == ""
		sendBtn := ui.ButtonBase(c.Key(key + ":send")).Height(26).PaddingX(12).Radius(13).Center().
			FocusRing(false).Disabled(disabled).Label(tl("发布"))
		sendBtn.Background(onOff(disabled, pal.press, onOff(sendBtn.Hovered(), pal.accent.Alpha(0.88), pal.accent)))
		sendBtn.Children(func() {
			ui.Text(c, tl(onOff(cm.sending, "…", "发布"))).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(onOff(disabled, pal.faint, white)).SingleLine()
		})
		if sendBtn.Clicked() {
			a.pluginPostComment(p, cm)
		}
	})

	if cm.emojiOpen && hasEmojis {
		keys := make([]string, 0, len(p.wf.emojis))
		for k := range p.wf.emojis {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		ui.PopoverBase(c.Key(key+":emoji-pop"), emojiBtn, &cm.emojiOpen, func(panel ui.Element) {
			panel.AttachTo(emojiBtn, ui.AnchorBottom, ui.AnchorTop).Margin(6, 0, 6, 0).
				Width(252).Height(200).Padding(8).Radius(8).
				Background(pal.raised).Border(1, pal.cardBorder).Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.16)).Label(tl("常用表情"))
			ui.Scroll(c.Key(key + ":emoji-scroll")).Fill().Children(func() {
				const cols = 7
				ui.Column(c).Gap(3).Children(func() {
					for rowStart := 0; rowStart < len(keys); rowStart += cols {
						end := min(rowStart+cols, len(keys))
						ui.Row(c.Key(rowStart)).Gap(3).AlignItems(ui.Center).Children(func() {
							for _, name := range keys[rowStart:end] {
								n := name
								u := p.wf.emojis[n]
								cell := ui.ButtonBase(c.Key(key+":em:"+n)).Size(30, 30).Radius(5).Center().
									FocusRing(false).Label(rawStr(n))
								if cell.Hovered() {
									cell.Background(pal.hover)
								}
								cell.Children(func() {
									if p.img != nil {
										if bmp := p.img.getSized(u, emojiEdge); bmp != nil {
											ui.Image(c, bmp).Size(20, 20)
											return
										}
									}
									rawText(c, strings.Trim(n, "[]")).FontSize(8).TextColor(pal.muted).SingleLine()
								})
								if cell.Clicked() {
									cm.draft += n
									cm.wantFocus = true
								}
							}
						})
					}
				})
			})
		})
	}
}

func pluginFeedNeedsAuth(p *pluginApp, l *pluginCardList) bool {
	if l == nil || l.err == "" || p.authInfo.SignedIn {
		return false
	}
	return pluginGuestRefused(p, l) || strings.Contains(l.err, "登录")
}

func (a *app) pluginFeedAuthPromptCard(c *ui.Context, p *pluginApp, key string) {
	ui.Column(c.Key(key)).FillWidth().Padding(28, 20).Gap(12).Radius(10).AlignItems(ui.Center).
		Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
		ui.Icon(c, iconUser).Size(24, 24).TextColor(pal.accent)
		ui.Text(c, tl("需要登录知乎账号才能查看该频道内容")).FontSize(14).FontWeight(boldWeight(600)).TextColor(pal.strong)
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			loginBtn := ui.ButtonBase(c.Key(key + ":login")).Height(32).PaddingX(16).Radius(7).Center().
				FocusRing(false).Label(tl("登录知乎"))
			loginBtn.Background(onOff(loginBtn.Hovered(), pal.accent.Alpha(0.88), pal.accent))
			loginBtn.Children(func() {
				ui.Text(c, tl("登录知乎")).FontSize(13).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
			})
			if loginBtn.Clicked() {
				a.pluginOpenAuth(p)
			}

			hotBtn := ui.ButtonBase(c.Key(key+":hot")).Height(32).PaddingX(14).Radius(7).Center().
				FocusRing(false).Label(tl("查看热榜")).Border(1, pal.accent.Alpha(0.5))
			if hotBtn.Hovered() {
				hotBtn.Background(pal.accent.Alpha(0.08))
			}
			hotBtn.Children(func() {
				ui.Text(c, tl("查看热榜")).FontSize(13).FontWeight(500).TextColor(feedBlueTextColor()).SingleLine()
			})
			if hotBtn.Clicked() {
				a.pluginFeedSelect(p, "hot")
			}
		})
	})
}
