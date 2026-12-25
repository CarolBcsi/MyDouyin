package app

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	"douyin/internal/dy"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Browser tab mode's windows (#1347). Each is a full window with its own tab
// strip, modes and settings, and is an app of its own: what loads, plays or
// times out in it finds its own tabs, whichever window is in front.
//
// The first window's app is the host. It keeps what there is one of: the
// settings file, the services and logins, the downloads, the tray. The host
// lives as long as the program does. Closing the first window while others
// are open has it take the place of the one in front (closeFirstWindow).

func init() {
	for zh, en := range map[string]string{
		"合并到窗口":        "Merge into Window",
		"%s 等 %d 个标签页": "%s and %d Tabs in All",
	} {
		enText[zh] = en
	}
}

// browserSavedWindow is a window besides the first, as settings.json keeps it.
type browserSavedWindow struct {
	Tabs   []browserSavedTab   `json:"tabs"`
	Groups []browserSavedGroup `json:"groups,omitempty"`
	Active int                 `json:"active,omitempty"`
	Bounds *windowBounds       `json:"bounds,omitempty"`
}

func (w browserSavedWindow) equal(o browserSavedWindow) bool {
	return slices.Equal(w.Tabs, o.Tabs) && slices.Equal(w.Groups, o.Groups) &&
		w.Active == o.Active && equalWindowBounds(w.Bounds, o.Bounds)
}

// hostApp is the first window's app.
func (a *app) hostApp() *app {
	if a.host != nil {
		return a.host
	}
	return a
}

func (a *app) allWindows() []*app {
	r := a.hostApp()
	return append([]*app{r}, r.windows...)
}

// frontWindow is the window besides a that had the keyboard last, nil when a
// is the only one or the app is quitting.
func (a *app) frontWindow() *app {
	var front *app
	for _, w := range a.allWindows() {
		if w != a && !w.quitting && (front == nil || w.focusSeq > front.focusSeq) {
			front = w
		}
	}
	return front
}

// windowOf is the app whose full window w is, a when none is.
func (a *app) windowOf(w *mygo.Window) *app {
	for _, o := range a.allWindows() {
		if w != nil && o.win == w {
			return o
		}
	}
	return a
}

func (a *app) invalidateWindow() {
	if a.win != nil && !a.quitting {
		a.win.Invalidate()
	}
}

func (a *app) windowFocused() {
	r := a.hostApp()
	r.focusSeq++
	a.focusSeq = r.focusSeq
	for _, w := range a.allWindows() {
		w.cameBack()
	}
}

func (a *app) windowsBlurred() {
	for _, w := range a.allWindows() {
		w.windowBlurred()
	}
}

// --- Opening and closing ---

// openWindow opens another window at r, with no tab yet: it shows nothing
// until one is moved or restored into it.
func (a *app) openWindow(r mygo.Rectangle) *app {
	h := a.hostApp()
	w := &app{
		host: h, hgOpenAhead: h.hgOpenAhead, hgOneEngine: h.hgOneEngine,
		c: h.c, dir: h.dir, cacheDir: h.cacheDir, settingsFile: h.settingsFile,
		pluginReg: h.pluginReg, hub: h.hub, accounts: h.accounts,
		img: h.img, photos: h.photos,
		now: h.now, appActive: h.appActive, posted: h.posted,
		openExternalURL: h.openExternalURL, quit: h.quit,
		mode: modeDouyin,
	}
	w.web.a, w.ttWeb.a, w.ytWeb.a = w, w, w
	if h.c != nil {
		w.bindDouyin(h.c)
		w.web.session.Store(h.web.session.Load())
	}
	s := h.current().clone()
	w.applySettings(s, false, "")
	w.browser.on, w.browser.sideCollapsed = true, s.BrowserSideCollapsed
	w.globalMute = h.globalMute
	w.loadLocalVideos()
	w.browserInstallTabPointers(&browserTab{kind: browserTabMode, mode: modeDouyin, short: w.browserNewShortSession(modeDouyin)})
	w.adoptAccounts()
	w.hostRev, w.hostSaved = h.settingsRev, s
	w.saved = w.current().clone()
	w.windowBounds = &windowBounds{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
	h.windows = append(h.windows, w)
	h.focusSeq++
	w.focusSeq = h.focusSeq
	if h.win == nil { // a test's, which has no windows
		return w
	}
	opts := w.windowOptions()
	opts.Position = &mygo.Point{X: r.X, Y: r.Y}
	opts.Width, opts.Height = r.Width, r.Height
	w.win = mygo.NewWindow(opts)
	w.syncAlwaysOnTop()
	w.win.OnClose(func(*mygo.CloseEvent) { w.letGo() })
	w.win.OnClosed(w.letGo)
	w.watchWindow()
	return w
}

// windowView draws a full window.
func (a *app) windowView(c *ui.Context) {
	if a.host == nil {
		a.view(c)
		return
	}
	if len(a.browser.tabs) == 0 {
		return
	}
	prev := pal
	defer func() { pal = prev }()
	a.followHost()
	a.view(c)
}

// closeWindow closes a window besides the first.
func (a *app) closeWindow() {
	a.letGo()
	if a.win != nil {
		a.win.Close()
	}
}

// letGo stops what the window plays and leaves its tabs with those that
// 恢复刚关闭的标签页 brings back.
func (a *app) letGo() {
	a.stopHoverPreview()
	h := a.host
	if h == nil || a.quitting {
		return
	}
	if h.settingsWin == a {
		h.settingsWin, h.settingsOpen, h.settingsWasOpen = nil, false, false
	}
	a.stashTabs()
	a.quitting = true
	a.keepWatched()
	if a.watchTimer != nil {
		a.watchTimer.Stop()
	}
	a.closeAISubSession()
	a.preload.close()
	a.clipPreload.close()
	a.closeClip()
	a.closeLiveRoom()
	a.setPip(false)
	a.mainVideo.hide()
	if a.split.on {
		a.splitClose()
	}
	a.ytWeb.closed, a.guestSigner.closed = true, true
	a.ytWeb.destroy()
	a.destroyGuestLiveSigner()
	a.followAway(false)
	if a.awake != nil {
		a.awake()
		a.awake = nil
	}
	a.dropNowPlaying()
	if h.quitting { // the settings keep the window, to open again
		return
	}
	h.windows = slices.DeleteFunc(h.windows, func(w *app) bool { return w == a })
	h.saveSettings()
	h.redraw()
}

// stashTabs stops every tab of a and, unless the app is quitting, puts them
// with the first window's closed ones, to load anew if reopened.
func (a *app) stashTabs() {
	h := a.hostApp()
	a.browserPrepareShutdown()
	tabs := a.browser.tabs
	if a != h {
		tabs = slices.Concat(a.browser.closed, tabs)
	}
	for _, t := range tabs {
		if t == nil || t.kind != browserTabMode {
			continue
		}
		saved := a.browserExportSavedTab(t)
		if t.bili != nil {
			for _, bw := range slices.Clone(t.bili.windows) {
				bw.close()
			}
		}
		if t.ml != nil {
			for _, lw := range slices.Clone(t.ml.windows) {
				lw.close()
			}
		}
		a.browserCheckpointBackgroundTab(t)
		a.browserSuspendTabMedia(t, t.id != a.browser.activeID)
		if h.quitting {
			continue
		}
		closed := &browserTab{
			id: h.nextBrowserTabID(), kind: browserTabMode, mode: t.mode, pluginID: t.pluginID,
			muted: t.muted, volumeScale: t.volumeScale, customTitle: t.customTitle, noAutoSleep: t.noAutoSleep, omnibox: t.omnibox,
		}
		browserSetRestoredContext(h, closed, saved.Query, saved.TargetID)
		h.browser.closed = append(h.browser.closed, closed)
	}
	if n := len(h.browser.closed) - browserMaxClosedTabs; n > 0 {
		h.browser.closed = h.browser.closed[n:]
	}
}

// closeFirstWindow closes the first window while w is open. Its app is the
// host, which has to stay, so it takes w's tabs and place, and w's window is
// the one that goes.
func (a *app) closeFirstWindow(w *app) {
	a.stashTabs()
	a.browser.tabs, a.browser.groups, a.browser.activeID = nil, nil, 0
	a.takeOver(w)
	_ = a.flushSettings()
}

// takeOver has a, the first window, become w: its tabs before a's own, its
// groups and its place on the screen.
func (a *app) takeOver(w *app) {
	active := w.browserActiveTab()
	groups := map[uint64]uint64{}
	for _, g := range w.browser.groups {
		if g != nil {
			a.browser.nextGroupID++
			groups[g.id] = a.browser.nextGroupID
			moved := *g
			moved.id = a.browser.nextGroupID
			a.browser.groups = append(a.browser.groups, &moved)
		}
	}
	bounds := w.frame()
	for _, t := range slices.Clone(w.browser.tabs) {
		if t != nil {
			group := groups[t.groupID]
			w.giveTab(t, a, len(a.browser.tabs))
			t.groupID = group
		}
	}
	w.browser.tabs = nil
	if active != nil {
		a.activateBrowserTab(active.id)
	}
	a.placeWindow(bounds)
	w.closeWindow()
	a.saveSettings()
}

// frame is the window's outer box on the screen.
func (a *app) frame() mygo.Rectangle {
	if a.win != nil {
		return a.win.Bounds()
	}
	if b := a.windowBounds; b != nil {
		return mygo.Rectangle{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
	}
	return mygo.Rectangle{}
}

func (a *app) placeWindow(r mygo.Rectangle) {
	if r.Width <= 0 || r.Height <= 0 {
		return
	}
	if a.win == nil {
		a.windowBounds = &windowBounds{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}
		return
	}
	if a.win.IsFullScreen() {
		a.win.SetFullScreen(false)
	}
	a.win.SetBounds(r)
	a.showMain()
}

// --- Moving tabs between windows ---

// movesAlive tells whether t goes to another window playing on. Its players
// know no window, but MyLive's chats, a book read aloud and MyXimalaya's
// clock run by the window they started in: those stop, and start again where
// they were. So does a video still loading when the window's next tab is of
// the same mode, which would drop what comes.
func (a *app) movesAlive(t, next *browserTab) bool {
	switch t.mode {
	case modeLive, modeFanqie, modeXimalaya:
		return false
	case modeBili:
		if t.bili != nil && t.bili.live != nil {
			return false
		}
	}
	if t.plugin != nil && a.pluginHostsReader(t.plugin) {
		return false
	}
	return next == nil || next.kind == browserTabMode && next.mode != t.mode || a.browserTabPlaying(t)
}

// giveTab moves t from a to dst's tab at pos, or with pos -1 where 新标签页打开位置
// has a new tab go. dst shows it.
func (a *app) giveTab(t *browserTab, dst *app, pos int) {
	idx := a.browserTabIndex(t.id)
	if idx < 0 || dst == a {
		return
	}
	active := t.id == a.browser.activeID
	var next *browserTab
	if rest := len(a.browser.tabs) - 1; rest > 0 {
		next = a.browser.tabs[onOff(idx < rest, idx+1, idx-1)]
	}
	if t.id == a.browser.autoPipTabID {
		a.setPip(false)
		a.browser.autoPipTabID = 0
	}
	if t.kind == browserTabMode {
		if active {
			a.setPip(false)
			if a.notes != nil || a.dms != nil {
				a.closeInbox()
			}
			a.closeLiveRoom() // which the other window connects to again
			a.browserCaptureCurrentIntoTab(t)
		} else if t.short != nil && t.short.liveChat != nil {
			if chat := t.short.liveChat; chat.cancel != nil {
				chat.cancel()
			}
			t.short.liveChat.closeWeb()
			t.short.liveChat = nil
		}
		if a.movesAlive(t, next) {
			if active {
				a.browserDetachTabVisuals(t)
			}
		} else {
			a.browserSuspendTabMedia(t, !active)
			t.sleeping = true // loads again as it shows
		}
		if t.bili != nil {
			for _, bw := range t.bili.windows {
				bw.app = dst
			}
		}
		if t.ml != nil {
			for _, lw := range t.ml.windows {
				lw.app = dst
			}
		}
	}
	a.browserClearTransientUI()

	query, target, _ := browserTakeRestoredContext(t)
	a.browser.tabs = slices.Delete(a.browser.tabs, idx, idx+1)
	if t.groupID != 0 {
		a.browserPruneEmptyGroup(t.groupID)
	}
	delete(a.browser.dragBounds, t.id)
	t.id, t.groupID, t.stage = dst.nextBrowserTabID(), 0, modeMemory{}
	browserSetRestoredContext(dst, t, query, target)
	if active {
		a.browser.activeID = 0
		if next != nil {
			a.activateBrowserTab(next.id)
		}
	}

	if pos < 0 {
		dst.insertBrowserTabAfterActive(t)
	} else {
		pinned := 0
		for pinned < len(dst.browser.tabs) && dst.browser.tabs[pinned].pinned {
			pinned++
		}
		pos = onOff(t.pinned, min(pos, pinned), max(min(pos, len(dst.browser.tabs)), pinned))
		dst.browser.tabs = slices.Insert(dst.browser.tabs, pos, t)
	}
	dst.activateBrowserTab(t.id)
	a.redraw()
	dst.redraw()
}

// mergeTab moves the tab id into dst at pos, as giveTab does, and brings dst
// to the front. A window whose last tab left closes.
func (a *app) mergeTab(id uint64, dst *app, pos int) bool {
	t := a.browserTabByID(id)
	if t == nil || dst == nil || dst == a || dst.quitting {
		return false
	}
	switch {
	case len(a.browser.tabs) > 1:
		a.giveTab(t, dst, pos)
	case a.host == nil: // the first window's app has to stay: it becomes dst
		if pos < 0 {
			pos = onOff(dst.browserTabOpenPosition() == browserTabsAfterActive, dst.browserActiveIndex()+1, len(dst.browser.tabs))
		}
		a.takeOver(dst)
		// takeOver put dst's tabs after a's own.
		if from, to := a.browserTabIndex(id), min(pos, len(a.browser.tabs)-1); !t.pinned && from >= 0 {
			for to < len(a.browser.tabs)-1 && a.browser.tabs[to+1].pinned {
				to++
			}
			a.moveBrowserTab(from, to)
		}
		a.activateBrowserTab(id)
		dst = a
	default:
		a.giveTab(t, dst, pos)
		a.closeWindow()
	}
	dst.showMain()
	dst.saveSettings()
	return true
}

// detachBrowserTabToWindow is the tab menu's 移到独立窗口.
func (a *app) detachBrowserTabToWindow(id uint64) bool {
	return a.tearOffTab(id, a.nextFrame())
}

// nextFrame is the frame of a window opened from a: its size, a step off.
func (a *app) nextFrame() mygo.Rectangle {
	r := a.frame()
	if a.win != nil && (a.win.IsMaximized() || a.win.IsFullScreen()) {
		r.Width, r.Height = launchWinW, launchWinH
		if b := a.windowBounds; b != nil {
			r = mygo.Rectangle{X: b.X, Y: b.Y, Width: b.Width, Height: b.Height}
		}
	}
	r.X, r.Y = r.X+40, r.Y+40
	return r
}

// tearOffTab opens a window at r for the tab id. A window's only tab has one
// already, which moves there.
func (a *app) tearOffTab(id uint64, r mygo.Rectangle) bool {
	t := a.browserTabByID(id)
	if t == nil || !a.browser.on {
		return false
	}
	if a.win != nil {
		if fit, ok := restoreSavedWindowBounds(&windowBounds{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}, mygo.Screen.Displays()); ok {
			r = fit
		}
	}
	if len(a.browser.tabs) < 2 {
		a.placeWindow(r)
		return false
	}
	w := a.openWindow(r)
	a.giveTab(t, w, 0)
	w.saveSettings()
	return true
}

// windowLabel names the window in the tab menu's 合并到窗口.
func (a *app) windowLabel() string {
	title := browserTabSnippet(a.browserTabTitle(a.browserActiveTab()), 24)
	if n := len(a.browser.tabs); n > 1 {
		return fmt.Sprintf(tl("%s 等 %d 个标签页"), title, n)
	}
	return title
}

// --- Dragging a tab out, and over another window ---

// dragPoint is where on the screen the pointer drags, x and y being where in
// a's view.
func (a *app) dragPoint(x, y float32) mygo.Point {
	if a.win != nil {
		return mygo.Screen.CursorScreenPoint()
	}
	r := a.frame()
	return mygo.Point{X: r.X + int(x), Y: r.Y + int(y)}
}

func inFrame(r mygo.Rectangle, p mygo.Point) bool {
	return p.X >= r.X && p.X < r.X+r.Width && p.Y >= r.Y && p.Y < r.Y+r.Height
}

// tabSlotAt is the place in the tab strip a tab dropped at p takes, false off
// the strip or while it is away.
func (a *app) tabSlotAt(p mygo.Point) (int, bool) {
	r, zoom := a.frame(), float32(1)
	if a.win != nil {
		r, zoom = a.win.ContentBounds(), a.fitZoom()
	}
	x, y := float32(p.X-r.X)/zoom, float32(p.Y-r.Y)/zoom
	side := a.browserSideBarDocked(nil)
	if x < 0 || y < 0 || !(side && x < browserSideBarWidth || a.browserTopBarVisible(nil) && y < browserTopBarHeight) {
		return 0, false
	}
	slot := 0
	for i, t := range a.browser.tabs {
		b, ok := a.browser.dragBounds[t.id]
		if ok && onOff(side, y > b.Y+b.H/2, x > b.X+b.W/2) {
			slot = i + 1
		}
	}
	return slot, true
}

// dropWindow is the window whose tab strip p is over, and the place there. a,
// dragging, is in front of the others, and of those the last used is.
func (a *app) dropWindow(p mygo.Point) (*app, int) {
	if own := a.frame(); own.Width == 0 || inFrame(own, p) {
		return nil, 0
	}
	var over *app
	for _, w := range a.allWindows() {
		if w == a || w.quitting || w.win != nil && (!w.win.IsVisible() || w.win.IsMinimized()) || !inFrame(w.frame(), p) {
			continue
		}
		if over == nil || w.focusSeq > over.focusSeq {
			over = w
		}
	}
	if over != nil {
		if slot, ok := over.tabSlotAt(p); ok {
			return over, slot
		}
	}
	return nil, 0
}

// markDrop shows in w, and in no other window, that the tab dragged goes to
// slot. w is nil for none.
func (a *app) markDrop(w *app, slot int) {
	for _, o := range a.allWindows() {
		mark := onOff(o == w, slot+1, 0)
		if o.browser.dropMark != mark {
			o.browser.dropMark = mark
			o.invalidateWindow()
		}
	}
}

// dragTabOver follows a tab dragged to p and reports whether it is over
// another window's tab strip.
func (a *app) dragTabOver(p mygo.Point) bool {
	w, slot := a.dropWindow(p)
	a.markDrop(w, slot)
	return w != nil
}

// dropTab ends the drag of the tab id at p: over another window's tab strip
// it goes there, and off its own, which out says of p in this window, into a
// window of its own.
func (a *app) dropTab(id uint64, p mygo.Point, out bool) {
	w, slot := a.dropWindow(p)
	a.markDrop(nil, 0)
	if w != nil {
		a.mergeTab(id, w, slot)
		return
	}
	if own := a.frame(); !out && (own.Width == 0 || inFrame(own, p)) {
		return
	}
	r := a.nextFrame()
	r.X, r.Y = p.X-140, p.Y-int(browserTopBarHeight/2) // the new window's first tab under the pointer
	a.tearOffTab(id, r)
}

// browserDropMark draws the line where a tab dragged from another window goes.
func (a *app) browserDropMark(c *ui.Context) {
	if a.browser.dropMark == 0 {
		return
	}
	side := a.browserSideBarDocked(c)
	at := float32(8)
	if n := min(a.browser.dropMark-1, len(a.browser.tabs)); n > 0 {
		b := a.browser.dragBounds[a.browser.tabs[n-1].id]
		at = onOff(side, b.Y+b.H, b.X+b.W)
	} else if len(a.browser.tabs) > 0 {
		b := a.browser.dragBounds[a.browser.tabs[0].id]
		at = onOff(side, b.Y, b.X)
	}
	line := ui.Box(c.Key("browser-drop-mark")).Absolute().ZIndex(90).Radius(2).Background(pal.accent)
	if side {
		line.Top(at-1.5).Left(8).Size(browserSideBarWidth-16, 3)
	} else {
		line.Left(at-1.5).Top(5).Size(3, browserTopBarHeight-9)
	}
}

// --- What windows share ---

// ownSettings are the settings each window has for itself.
var ownSettings = []string{
	"Mode", "PlaybackSpeed", "ClearScreen", "WindowBounds", "BrowserMode", "BrowserSideCollapsed",
	"BrowserSavedTabs", "BrowserSavedGroups", "BrowserSavedActive", "BrowserSavedWindows",
}

// mergeSettings puts into dst what changed from was to now.
func mergeSettings(dst *settings, was, now settings) {
	d, w, n := reflect.ValueOf(dst).Elem(), reflect.ValueOf(was), reflect.ValueOf(now)
	for i := range d.NumField() {
		if slices.Contains(ownSettings, d.Type().Field(i).Name) || reflect.DeepEqual(w.Field(i).Interface(), n.Field(i).Interface()) {
			continue
		}
		d.Field(i).Set(n.Field(i))
	}
}

// shareSettings gives the host what changed in this window's settings, which
// it saves and the other windows take from it.
func (a *app) shareSettings() {
	if a.quitting {
		return
	}
	h := a.host
	if s := a.current(); !s.equal(a.saved) {
		s = s.clone()
		was := h.current()
		next := was
		mergeSettings(&next, a.saved, s)
		a.saved = s
		if !next.equal(was) {
			h.applySettings(next.clone(), false, "")
		}
	}
	h.saveSettings()
}

// followHost takes what changed in the host's settings and logins since the
// last frame.
func (a *app) followHost() {
	h := a.host
	if a.hostRev != h.settingsRev {
		a.shareSettings() // first what changed here
		a.hostRev = h.settingsRev
		mine := a.current()
		next := mine
		mergeSettings(&next, a.hostSaved, h.saved)
		a.hostSaved = h.saved
		if !next.equal(mine) {
			a.applySettings(next.clone(), false, "")
			a.saved = a.current().clone()
		}
	}
	a.adoptAccounts()
}

// loginOn is the account in use on Douyin, or with tt on TikTok, and whether
// it is logged in.
func (a *app) loginOn(tt bool) (dy.User, bool) {
	if a.isTikTok() == tt {
		return a.me, a.signedIn
	}
	if s := onOff(tt, a.ttSnap, a.dySnap); s != nil {
		return s.me, s.signedIn
	}
	return dy.User{}, false
}

// adoptAccounts takes the host's logins, once they changed: logging in, out
// and switching accounts all happen there.
func (a *app) adoptAccounts() {
	h := a.host
	for i, tt := range []bool{false, true} {
		me, in := h.loginOn(tt)
		key := fmt.Sprint(in, h.acctGen, me.UID)
		if a.hostAccount[i] == key {
			continue
		}
		first := a.hostAccount[i] == ""
		a.hostAccount[i] = key
		if was, _ := a.loginOn(tt); !tt && !first && was.UID != "" && was.UID != me.UID {
			a.resetAccount()
		}
		if a.isTikTok() == tt {
			a.me, a.signedIn = me, in
		} else {
			snap := onOff(tt, &a.ttSnap, &a.dySnap)
			if *snap == nil {
				*snap = &platformSnapshot{}
			}
			(*snap).me, (*snap).signedIn = me, in
		}
		if !tt && in && a.douyinStarted {
			a.loadAccount()
		}
	}
}

// settingsOver draws 设置. There is one, the host's, shown in the window that
// opened it last.
func (a *app) settingsOver(c *ui.Context) {
	h := a.host
	if h == nil {
		if a.settingsWin == nil {
			a.settingsDialog(c)
		}
		return
	}
	if a.settingsOpen && h.settingsWin != a {
		if h.settingsWin != nil {
			h.settingsWin.settingsOpen = false
		}
		h.settingsWin, h.settingsOpen, h.settingsWasOpen = a, true, true
		h.settingsQuery = a.settingsQuery
		if a.settingsWasOpen { // openSettings chose the page
			h.settingsPage, h.settingsModeGroup = a.settingsPage, a.settingsModeGroup
			h.settingsAISubOpen = h.settingsAISubOpen || a.settingsAISubOpen
			h.settingsTVAdvOpen = h.settingsTVAdvOpen || a.settingsTVAdvOpen
			h.settingsTaskMgrOpen = h.settingsTaskMgrOpen || a.settingsTaskMgrOpen
		} else {
			h.settingsPage, h.settingsModeGroup = settingsModes, modeGroupOf(a.mode)
		}
	}
	if h.settingsWin != a {
		a.settingsOpen, a.settingsWasOpen = false, false
		return
	}
	h.settingsOpen = h.settingsOpen && a.settingsOpen
	h.settingsDialog(c)
	a.settingsOpen, a.settingsWasOpen = h.settingsOpen, h.settingsOpen
	if h.toast != "" {
		a.toast, h.toast = h.toast, ""
	}
	h.saveSettings()
	if !h.settingsOpen {
		h.settingsWin = nil
		if h.loginOpen || h.ttWeb.layout { // a login the settings opened
			h.showMain()
		}
	}
}

// holdSettings keeps 设置 shown in another window from counting as open in the
// first one, for its frame. The func it returns ends that.
func (a *app) holdSettings() func() {
	w := a.settingsWin
	if w == nil {
		return func() {}
	}
	open := a.settingsOpen
	a.settingsOpen = false
	return func() {
		if a.settingsOpen { // opened here meanwhile
			w.settingsOpen, a.settingsWin, a.settingsWasOpen = false, nil, false
		} else {
			a.settingsOpen = open
		}
	}
}

// mediaWindow is the window the media keys and 全局播放 / 暂停 go to: the last
// used of those playing, or else of those with something to play.
func (a *app) mediaWindow() *app {
	windows := a.allWindows()
	slices.SortStableFunc(windows, func(x, y *app) int { return y.focusSeq - x.focusSeq })
	var ready *app
	for _, w := range windows {
		toggle, playing := w.mainPlayControl()
		if playing {
			return w
		}
		if toggle != nil && ready == nil {
			ready = w
		}
	}
	if ready != nil {
		return ready
	}
	return a.hostApp()
}

// dropNowPlaying leaves the system's media controls to another window.
func (a *app) dropNowPlaying() {
	if n := &a.nowPlaying; n.off != nil {
		n.off()
		n.off = nil
	}
}

// --- Keeping windows across launches ---

func (a *app) exportSavedWindows() []browserSavedWindow {
	if a.browser.pendingRestoreReady {
		return slices.Clone(a.browser.pendingRestoreWindows)
	}
	var out []browserSavedWindow
	for _, w := range a.windows {
		tabs, groups, active := w.browserExportSavedSession()
		if len(tabs) > 0 {
			out = append(out, browserSavedWindow{Tabs: tabs, Groups: groups, Active: active, Bounds: w.savedMainWindowBounds()})
		}
	}
	return out
}

// restoreWindows opens the windows saved, in place of those open.
func (a *app) restoreWindows(saved []browserSavedWindow) {
	for _, w := range slices.Clone(a.windows) {
		w.closeWindow()
	}
	for _, s := range saved {
		if len(s.Tabs) == 0 {
			continue
		}
		r := a.nextFrame()
		if s.Bounds != nil {
			r = mygo.Rectangle{X: s.Bounds.X, Y: s.Bounds.Y, Width: s.Bounds.Width, Height: s.Bounds.Height}
		}
		if a.win != nil {
			if fit, ok := restoreSavedWindowBounds(&windowBounds{X: r.X, Y: r.Y, Width: r.Width, Height: r.Height}, mygo.Screen.Displays()); ok {
				r = fit
			}
		}
		a.openWindow(r).browserRestoreSavedSession(s.Tabs, s.Groups, s.Active)
	}
}

// mergeWindowMenu is the tab menu's 合并到窗口, listing the other windows.
func (a *app) mergeWindowMenu(m *ui.Menu, t *browserTab) {
	windows := a.allWindows()
	if len(windows) < 2 {
		return
	}
	m.Submenu(tl("合并到窗口"), func(sub *ui.Menu) {
		for _, w := range windows {
			if w != a && sub.Item(rawStr(strings.TrimSpace(w.windowLabel()))).Chosen() {
				a.mergeTab(t.id, w, -1)
			}
		}
	})
}
