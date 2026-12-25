package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	browserTopBarHeight      float32 = 42
	browserSideBarWidth      float32 = 220
	browserMaxClosedTabs     int     = 20
	browserEdgePeekZone      float32 = 14
	browserEdgePeekLinger            = 260 * time.Millisecond
	browserHoverPreviewDelay         = 350 * time.Millisecond
	browserBgTickInterval            = 250 * time.Millisecond
)

type browserGroupColorPreset struct {
	label string
	hex   string
}

var browserGroupColorPresets = []browserGroupColorPreset{
	{label: "蓝色", hex: "#3b82f6"},
	{label: "粉色", hex: "#ec4899"},
	{label: "绿色", hex: "#22c55e"},
	{label: "橙色", hex: "#f97316"},
	{label: "紫色", hex: "#a855f7"},
}

type browserTabGroup struct {
	id        uint64
	name      string
	colorHex  string
	collapsed bool
}

type browserSavedGroup struct {
	ID        uint64 `json:"id"`
	Name      string `json:"name,omitempty"`
	ColorHex  string `json:"colorHex,omitempty"`
	Collapsed bool   `json:"collapsed,omitempty"`
}

type browserVolumePreset struct {
	label string
	scale float64
}

var browserTabVolumePresets = []browserVolumePreset{
	{label: "100%", scale: 1.0},
	{label: "75%", scale: 0.75},
	{label: "50%", scale: 0.50},
	{label: "25%", scale: 0.25},
}

type browserSavedTab struct {
	Kind        string  `json:"kind,omitempty"`
	Mode        string  `json:"mode,omitempty"`
	PluginID    string  `json:"pluginId,omitempty"`
	Pinned      bool    `json:"pinned,omitempty"`
	Muted       bool    `json:"muted,omitempty"`
	VolumeScale float64 `json:"volumeScale,omitempty"`
	GroupID     uint64  `json:"groupId,omitempty"`
	CustomTitle string  `json:"customTitle,omitempty"`
	NoAutoSleep bool    `json:"noAutoSleep,omitempty"`
	Omnibox     string  `json:"omnibox,omitempty"`
	Query       string  `json:"query,omitempty"`
	TargetID    string  `json:"targetId,omitempty"`
}

type browserTabForwardEntry struct {
	shortPage       *page
	shortGridPlay   bool
	shortGridPage   *page
	shortGridIdx    int
	shortGridPaused bool
	biliPage        *biliPage
	ytPage          *ytPage
	hgPage          *hgPage
	fqPage          *fqPage
	rrPage          *rrPage
	tvPage          *tvPage
	xmPage          *xmPage
	pluginPage      *pluginPage
}

type browserTabPreviewInfo struct {
	title    string
	platform string
	status   string
	playing  bool
	muted    bool
	sleeping bool
	hasProg  bool
	at       time.Duration
	dur      time.Duration
	coverURL string
	coverImg *images
}

type browserTabLayout string

type browserTabOpenPosition string

const (
	browserTabsTop         browserTabLayout       = "top"
	browserTabsSide        browserTabLayout       = "side"
	browserTabsAfterActive browserTabOpenPosition = "after"
	browserTabsEnd         browserTabOpenPosition = "end"
)

func normalizeBrowserTabOpenPosition(raw string) browserTabOpenPosition {
	if strings.EqualFold(strings.TrimSpace(raw), string(browserTabsEnd)) {
		return browserTabsEnd
	}
	return browserTabsAfterActive
}

func normalizeBrowserTabLayout(raw string) browserTabLayout {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(browserTabsSide), "vertical", "left", "arc":
		return browserTabsSide
	default:
		return browserTabsTop
	}
}

type browserTabKind uint8

const (
	browserTabMode browserTabKind = iota
	browserTabNew
)

// shortTabSession holds isolated per-tab browsing and playback state for
// Douyin and TikTok while sharing the underlying platform client, account, and
// cover cache on app.
type shortTabSession struct {
	mode        appMode
	pages       []*page
	stacks      map[*page][]*page
	query       string
	paused      bool
	held        *slot
	sheet       *sheet
	picks       *page
	feed        *page
	appFeed     *page
	home        *page
	orbitPicks  *page
	follow      *page
	friends     *page
	live        *page
	drama       *page
	mine        map[string]*page
	mineTab     string
	mineFrom    []*page
	tab         int
	tabPages    map[int]*page
	liveChat    *liveRoomView
	theater     bool
	theaterPrev bool
}

// browserTab represents a single browser-like tab in desktop Browser Mode.
type browserTab struct {
	id           uint64
	kind         browserTabKind
	mode         appMode
	pluginID     string
	pinned       bool
	muted        bool
	volumeScale  float64
	savedMuted   bool // legacy/classic restore tracking
	sleeping     bool
	noAutoSleep  bool // 禁止自动休眠此标签页 (#1211): only a manual 休眠此标签页 sleeps it
	lastActiveAt time.Time
	groupID      uint64
	forward      []browserTabForwardEntry
	customTitle  string
	omnibox      string
	omniboxBox   ui.Handle
	focusOmni    bool
	stage        modeMemory

	short  *shortTabSession
	bili   *biliApp
	yt     *ytApp
	hg     *hgApp
	fq     *fqApp
	rr     *rrApp
	tv     *tvApp
	ml     *liveApp
	xm     *xmApp
	plugin *pluginApp
}

// browserWorkspace owns the desktop multi-tab browser mode state. When on is
// false, the application runs in classic single-surface mode with zero
// behavioral change.
type browserWorkspace struct {
	dismissedLink   string
	on              bool
	layout          browserTabLayout
	openPosition    browserTabOpenPosition
	sideCollapsed   bool
	wheelKey        browserWheelKey // held, has the wheel switch tabs (#1208)
	wheelReverse    bool
	wheelAcc        float32 // a touchpad's moves toward a tab switch
	restoreSession  bool
	autoPip         bool
	sleepMinutes    int
	sleepCustom     bool   // 设置 shows the 自定义 minutes field (#1211)
	sleepDraft      string // the minutes typed there
	dyDirectPreview bool   // right-click preview for supported Douyin cards in Browser Mode

	topPeek   bool
	topPeekAt time.Time

	// The top tab strip's scroll, and where the wheel's notches take it (#1207).
	topScroll   ui.ScrollState
	topScrollTo float32

	sidePeek   bool
	sidePeekAt time.Time

	tabs         []*browserTab
	activeID     uint64
	hoveredTabID uint64
	nextID       uint64
	closed       []*browserTab
	switching    bool

	groups      []*browserTabGroup
	nextGroupID uint64

	// Inline tab group rename popover state.
	groupRenameID    uint64
	groupRenameText  string
	groupRenameBox   ui.Handle
	groupRenameFocus bool

	// Tracks whether a side panel with >=2 tabs claimed Ctrl+Tab this frame.
	panelTabsActive bool

	// Drag-to-reorder and tear-out transient pointer state.
	dragTabID    uint64
	dragStartX   float32
	dragStartY   float32
	dragCurX     float32
	dragCurY     float32
	dragActive   bool
	dragVertical bool
	dragBounds   map[uint64]ui.Rect
	dropMark     int // 1 + where in this strip a tab dragged from another window goes, 0 for none

	// Hover preview card transient state.
	hoverPreviewID    uint64
	hoverPreviewSince time.Time
	hoverPreviewRect  ui.Rect

	// Searchable All-Tabs Switcher popover state (Cmd+Shift+A / '⌄').
	switcherOpen  bool
	switcherQuery string
	switcherBox   ui.Handle
	switcherFocus bool

	// 快速打开频道, the panel a right click on + opens (#1346): the channels
	// pinned in front, by appMode.String, and how often each was opened.
	quick       browserQuickPanel
	quickPins   []string
	channelUses map[string]int

	// Pending restored session applied once window/services are ready.
	pendingRestoreTabs    []browserSavedTab
	pendingRestoreGroups  []browserSavedGroup
	pendingRestoreActive  int
	pendingRestoreWindows []browserSavedWindow
	pendingRestoreReady   bool

	// Auto-PiP origin tab tracking.
	autoPipTabID uint64

	// Background tab ticker throttle, and whether the next tick without a
	// frame is on its way.
	lastBgTick time.Time
	bgTickNext bool

	// Shared canonical mode instances whose backend Service, Store, and cover
	// cache are reused across sibling tabs of the same platform.
	sharedBili    *biliApp
	sharedYT      *ytApp
	sharedHG      *hgApp
	sharedFQ      *fqApp
	sharedRR      *rrApp
	sharedTV      *tvApp
	sharedML      *liveApp
	sharedXM      *xmApp
	sharedPlugins map[string]*pluginApp
}

func (a *app) browserLayout() browserTabLayout {
	return normalizeBrowserTabLayout(string(a.browser.layout))
}

func (a *app) browserActiveTab() *browserTab {
	if !a.browser.on {
		return nil
	}
	for _, t := range a.browser.tabs {
		if t != nil && t.id == a.browser.activeID {
			return t
		}
	}
	if len(a.browser.tabs) > 0 {
		return a.browser.tabs[0]
	}
	return nil
}

func (a *app) browserActiveIndex() int {
	for i, t := range a.browser.tabs {
		if t != nil && t.id == a.browser.activeID {
			return i
		}
	}
	if len(a.browser.tabs) > 0 {
		return 0
	}
	return -1
}

func (a *app) browserActiveIsNewTab() bool {
	t := a.browserActiveTab()
	return a.browser.on && t != nil && t.kind == browserTabNew
}

func browserTabVolumeScale(t *browserTab) float64 {
	if t == nil || t.volumeScale <= 0 || t.volumeScale >= 0.999 {
		return 1.0
	}
	if t.volumeScale < 0.1 {
		return 0.1
	}
	return t.volumeScale
}

func (a *app) setBrowserTabVolumeScale(id uint64, scale float64) {
	t := a.browserTabByID(id)
	if t == nil {
		return
	}
	if scale <= 0 || scale >= 0.999 {
		t.volumeScale = 0
	} else {
		t.volumeScale = max(0.1, min(1.0, scale))
	}
	if t.muted {
		t.muted = false
	}
	a.browserApplyTabVolume(t)
	a.saveSettings()
	a.redraw()
}
