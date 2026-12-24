package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestBrowserTabsPerTabStageKeyIsolation(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	t1 := a.browser.tabs[0]
	t2 := a.openModeBrowserTab(modeDouyin, true)

	childY := map[uint64]float32{}
	tt := ui.NewTester(func(c *ui.Context) {
		testViewMu.Lock()
		defer testViewMu.Unlock()
		a.browserWrapContent(c, func() {
			sc := ui.Scroll(c.Key("same-platform-feed")).Fill()
			sc.Children(func() {
				body := ui.Column(c).FillWidth().Height(2400)
				body.Children(func() {
					ui.Text(c, rawStr(fmt.Sprintf("tab-body-%d", a.browser.activeID))).FontSize(14)
				})
				childY[a.browser.activeID] = body.Bounds().Y
			})
		})
	}, 900, 600)
	tt.Frame()
	baseY := childY[t1.id]

	// Scroll tab 1 down inside the stage area.
	tt.Scroll(450, 300, 0, 260)
	tt.Frame()
	if childY[t1.id] >= baseY {
		t.Fatalf("expected tab 1 body Y to move up after scrolling, got %v (base %v)", childY[t1.id], baseY)
	}

	// Switch to sibling tab 2 of the exact same platform: stage key must differ so
	// tab 2 starts unscrolled at baseY rather than inheriting tab 1's scroll state.
	a.activateBrowserTab(t2.id)
	tt.Frame()
	if diff := childY[t2.id] - baseY; diff < -0.5 || diff > 0.5 {
		t.Fatalf("sibling tab 2 inherited tab 1 scroll offset: body Y = %v, want %v", childY[t2.id], baseY)
	}

	// Scroll tab 2 down as well, then switch back to tab 1: tab 1 must NOT inherit
	// tab 2's scroll offset either (zero bidirectional widget state collision).
	tt.Scroll(450, 300, 0, 320)
	tt.Frame()
	if childY[t2.id] >= baseY {
		t.Fatalf("expected tab 2 body Y to move up after scrolling, got %v (base %v)", childY[t2.id], baseY)
	}
	a.activateBrowserTab(t1.id)
	tt.Frame()
	if diff := childY[t1.id] - baseY; diff < -0.5 || diff > 0.5 {
		t.Fatalf("tab 1 inherited tab 2 scroll offset: body Y = %v, want %v", childY[t1.id], baseY)
	}
}

func TestBrowserTabsMuteButtonDoesNotSwitchActiveTab(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	t1 := a.browser.tabs[0]
	t2 := a.openModeBrowserTab(modeBili, true)
	// Make inactive background tab t2 muted so its speaker button is visible
	// while t1 remains the active tab.
	t2.muted = true

	tt := newTester(a)
	tt.Frame()

	// 1. Top bar unpinned background tab: click mute button without switching to t2.
	muteRect, ok := tt.Find("取消静音标签页")
	if !ok {
		t.Fatal("expected mute button on inactive unpinned tab in top bar")
	}
	plusRect, ok := tt.Find("新建标签页")
	if !ok {
		t.Fatal("expected '+' button in top bar")
	}
	closeRect, ok := tt.Find("关闭标签页")
	if !ok {
		t.Fatal("expected '×' button in top bar")
	}
	dropRect, ok := tt.Find("全部标签页")
	if !ok {
		t.Fatal("expected '⌄' all-tabs button in top bar")
	}
	wantY := float32(24.0)
	for name, r := range map[string]ui.Rect{
		"⌄":   dropRect,
		"🔊/🔇": muteRect,
		"×":   closeRect,
		"+":   plusRect,
	} {
		midY := r.Y + r.H/2
		if diff := midY - wantY; diff < -0.1 || diff > 0.1 {
			t.Fatalf("top bar %s center Y = %v, want %v (rect=%+v)", name, midY, wantY, r)
		}
	}

	tt.ClickAt(muteRect.X+muteRect.W/2, muteRect.Y+muteRect.H/2)
	tt.Frame()
	if t2.muted {
		t.Fatal("expected clicking mute button to unmute t2")
	}
	if a.browser.activeID != t1.id {
		t.Fatalf("clicking mute button switched active tab to %d, want %d", a.browser.activeID, t1.id)
	}

	// 2. Top bar pinned background tab: click mute overlay button without switching.
	t2.muted = true
	a.togglePinBrowserTab(t2.id)
	tt.Frame()

	pinMuteRect, ok := tt.Find("取消静音标签页")
	if !ok {
		t.Fatal("expected clickable mute badge on pinned tab in top bar")
	}
	tt.ClickAt(pinMuteRect.X+pinMuteRect.W/2, pinMuteRect.Y+pinMuteRect.H/2)
	tt.Frame()
	if t2.muted {
		t.Fatal("expected clicking pinned tab mute badge to unmute t2")
	}
	if a.browser.activeID != t1.id {
		t.Fatalf("clicking pinned tab mute badge switched active tab to %d, want %d", a.browser.activeID, t1.id)
	}

	// 3. Vertical sidebar: test both pinned and unpinned background tab mute buttons.
	a.setBrowserTabLayout(browserTabsSide)
	t2.muted = true
	tt.Frame()

	sidePinMute, ok := tt.Find("取消静音标签页")
	if !ok {
		t.Fatal("expected clickable mute badge on pinned tab in sidebar")
	}
	tt.ClickAt(sidePinMute.X+sidePinMute.W/2, sidePinMute.Y+sidePinMute.H/2)
	tt.Frame()
	if t2.muted {
		t.Fatal("expected sidebar pinned mute click to unmute t2")
	}
	if a.browser.activeID != t1.id {
		t.Fatalf("sidebar pinned mute click switched active tab to %d, want %d", a.browser.activeID, t1.id)
	}

	// Unpin t2 and test sidebar unpinned mute button.
	a.togglePinBrowserTab(t2.id)
	t2.muted = true
	tt.Frame()

	sideMute, ok := tt.Find("取消静音标签页")
	if !ok {
		t.Fatal("expected mute button on unpinned tab in sidebar")
	}
	tt.ClickAt(sideMute.X+sideMute.W/2, sideMute.Y+sideMute.H/2)
	tt.Frame()
	if t2.muted {
		t.Fatal("expected sidebar unpinned mute click to unmute t2")
	}
	if a.browser.activeID != t1.id {
		t.Fatalf("sidebar unpinned mute click switched active tab to %d, want %d", a.browser.activeID, t1.id)
	}
}

func TestBrowserTabsDragToReorderTopAndSideBar(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	t1 := a.browser.tabs[0]
	t2 := a.openModeBrowserTab(modeBili, true)
	t3 := a.openModeBrowserTab(modeYouTube, true)
	// Order is [t1, t3, t2] because background opens insert right after active t1.

	tt := newTester(a)
	tt.Frame()

	// Verify sub-threshold pointer jitter (< 8 DIP) clicks/activates rather than dragging.
	t3Rect, ok := tt.Find(a.browserTabTitle(t3))
	if !ok {
		t.Fatal("expected t3 tab in top bar")
	}
	tt.Press(t3Rect.X+t3Rect.W/2, t3Rect.Y+t3Rect.H/2)
	tt.Move(t3Rect.X+t3Rect.W/2+3, t3Rect.Y+t3Rect.H/2)
	tt.Release(t3Rect.X+t3Rect.W/2+3, t3Rect.Y+t3Rect.H/2)
	tt.Frame()
	if a.browser.activeID != t3.id {
		t.Fatalf("sub-threshold click should activate t3 (%d), got activeID=%d", t3.id, a.browser.activeID)
	}
	if a.browser.tabs[0].id != t1.id || a.browser.tabs[1].id != t3.id || a.browser.tabs[2].id != t2.id {
		t.Fatalf("sub-threshold jitter reordered tabs unexpectedly: [%d, %d, %d]", a.browser.tabs[0].id, a.browser.tabs[1].id, a.browser.tabs[2].id)
	}

	// Drag first tab (t1) across sibling bounds to the rightmost position in top bar.
	r1, ok := tt.Find(a.browserTabTitle(t1))
	if !ok {
		t.Fatal("expected t1 tab in top bar")
	}
	r2, ok := tt.Find(a.browserTabTitle(t2))
	if !ok {
		t.Fatal("expected t2 tab in top bar")
	}
	tt.Press(r1.X+r1.W/2, r1.Y+r1.H/2)
	tt.Move(r2.X+r2.W*0.75, r2.Y+r2.H/2)
	tt.Release(r2.X+r2.W*0.75, r2.Y+r2.H/2)
	tt.Frame()

	if a.browser.tabs[0].id != t3.id || a.browser.tabs[1].id != t2.id || a.browser.tabs[2].id != t1.id {
		t.Fatalf("after top bar drag right: got [%d, %d, %d], want [%d, %d, %d]",
			a.browser.tabs[0].id, a.browser.tabs[1].id, a.browser.tabs[2].id, t3.id, t2.id, t1.id)
	}

	// Switch to vertical sidebar and drag bottom tab (t1) vertically back to top.
	a.setBrowserTabLayout(browserTabsSide)
	tt.Frame()

	sTop, ok := tt.Find(a.browserTabTitle(t3))
	if !ok {
		t.Fatal("expected t3 in vertical sidebar")
	}
	sBot, ok := tt.Find(a.browserTabTitle(t1))
	if !ok {
		t.Fatal("expected t1 in vertical sidebar")
	}
	tt.Press(sBot.X+sBot.W/2, sBot.Y+sBot.H/2)
	tt.Move(sTop.X+sTop.W/2, sTop.Y+sTop.H*0.25)
	tt.Release(sTop.X+sTop.W/2, sTop.Y+sTop.H*0.25)
	tt.Frame()

	if a.browser.tabs[0].id != t1.id {
		t.Fatalf("after vertical sidebar drag up: first tab = %d, want %d (order: [%d, %d, %d])",
			a.browser.tabs[0].id, t1.id, a.browser.tabs[0].id, a.browser.tabs[1].id, a.browser.tabs[2].id)
	}
}

func TestBrowserTabsGroupPillCollapseExpandAndContextMenu(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	t1 := a.browser.tabs[0]
	t2 := a.openModeBrowserTab(modeBili, true)
	t3 := a.openModeBrowserTab(modeYouTube, true)

	grp := &browserTabGroup{id: 1, name: "追番组", colorHex: "#3b82f6"}
	a.browser.groups = []*browserTabGroup{grp}
	a.browser.nextGroupID = 1
	t2.groupID = grp.id
	t3.groupID = grp.id

	tt := newTester(a)
	tt.Frame()

	if !tt.HasText("追番组") {
		t.Fatal("expected group pill '追番组' in top bar")
	}
	t2Title := a.browserTabTitle(t2)
	t3Title := a.browserTabTitle(t3)
	if !tt.HasText(t2Title) || !tt.HasText(t3Title) {
		t.Fatalf("expected grouped tabs visible before collapse: has t2=%v t3=%v", tt.HasText(t2Title), tt.HasText(t3Title))
	}

	// Click group pill -> collapses group and hides inactive tabs t2 and t3.
	if err := tt.Click("追番组"); err != nil {
		t.Fatalf("click group pill to collapse: %v", err)
	}
	tt.Frame()
	if !grp.collapsed {
		t.Fatal("expected group to be collapsed after clicking group pill")
	}
	if tt.HasText(t2Title) || tt.HasText(t3Title) {
		t.Fatalf("inactive grouped tabs should be hidden when collapsed: t2=%v t3=%v", tt.HasText(t2Title), tt.HasText(t3Title))
	}

	// Activate t2 while group stays collapsed -> active tab t2 must remain visible,
	// while inactive t3 stays hidden.
	a.activateBrowserTab(t2.id)
	tt.Frame()
	if !tt.HasText(t2Title) {
		t.Fatal("active tab inside collapsed group must remain visible")
	}
	if tt.HasText(t3Title) {
		t.Fatal("inactive tab inside collapsed group should remain hidden")
	}

	// Click group pill again -> expands group and restores t3.
	if err := tt.Click("追番组"); err != nil {
		t.Fatalf("click group pill to expand: %v", err)
	}
	tt.Frame()
	if grp.collapsed {
		t.Fatal("expected group to be expanded after second click")
	}
	if !tt.HasText(t3Title) {
		t.Fatal("expected t3 visible again after expanding group")
	}

	// Right-click tab t1 (ungrouped) -> verify enhanced tab context menu items exist.
	if err := tt.RightClick(a.browserTabTitle(t1)); err != nil {
		t.Fatalf("right-click t1: %v", err)
	}
	tt.Frame()
	tabMenu := map[string]bool{}
	for _, item := range tt.Menu() {
		tabMenu[item] = true
	}
	for _, want := range []string{"静音其他标签页", "休眠此标签页", "移到独立窗口", "新建标签分组", "加入分组：追番组"} {
		if !tabMenu[want] {
			t.Fatalf("expected context menu item %q on ungrouped tab, got menu=%v", want, tt.Menu())
		}
	}
	tt.CloseMenu()
	tt.Frame()

	// Right-click group pill -> verify group context menu items exist.
	if err := tt.RightClick("追番组"); err != nil {
		t.Fatalf("right-click group pill: %v", err)
	}
	tt.Frame()
	grpMenu := map[string]bool{}
	for _, item := range tt.Menu() {
		grpMenu[item] = true
	}
	for _, want := range []string{"折叠分组", "静音分组内标签", "取消静音分组", "解散分组", "关闭分组"} {
		if !grpMenu[want] {
			t.Fatalf("expected group context menu item %q, got menu=%v", want, tt.Menu())
		}
	}
	tt.CloseMenu()
	tt.Frame()

	// Switch to vertical sidebar and verify group pill collapse works there too.
	a.activateBrowserTab(t1.id)
	a.setBrowserTabLayout(browserTabsSide)
	tt.Frame()
	if err := tt.Click("追番组"); err != nil {
		t.Fatalf("click group pill in sidebar: %v", err)
	}
	tt.Frame()
	if !grp.collapsed {
		t.Fatal("expected sidebar group pill click to collapse group")
	}
	if tt.HasText(t2Title) || tt.HasText(t3Title) {
		t.Fatal("expected inactive grouped tabs hidden in collapsed sidebar group")
	}
}

func TestBrowserTabsSwitcherSearchFilterInlineMuteAndShortcuts(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	t1 := a.browser.tabs[0]
	t2 := a.openModeBrowserTab(modeBili, true)
	t3 := a.openModeBrowserTab(modeYouTube, true)
	t4 := a.openModeBrowserTab(modeHongguo, true)
	t2.muted = true
	t3.sleeping = true
	a.closeBrowserTab(t4.id) // populate Recently Closed

	tt := newTester(a)
	tt.Frame()

	// 1. Cmd+Shift+A opens switcher and auto-focuses the search input.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyA)
	tt.Frame()
	if !a.browser.switcherOpen {
		t.Fatal("expected Cmd+Shift+A to open tab switcher")
	}
	if !tt.Focused("搜索已打开的标签页") {
		t.Fatal("expected switcher search input to be auto-focused on open")
	}
	if !tt.HasText("正在播放声音") {
		t.Fatal("expected '正在播放声音' section when a tab is muted/playing")
	}
	if !tt.HasText("最近关闭") {
		t.Fatal("expected '最近关闭' section when closed tabs exist")
	}

	// 2. Inline mute button inside switcher toggles t2.muted WITHOUT closing switcher
	// or switching away from active tab t1.
	muteRect, ok := tt.Find("取消静音标签页")
	if !ok {
		t.Fatal("expected inline mute button in switcher")
	}
	// Click the mute button inside the switcher popover (Y > browserTopBarHeight).
	if muteRect.Y < browserTopBarHeight {
		// Find in switcher by scanning all accessible nodes below top bar.
		found := false
		for _, item := range tt.AccessAll() {
			if item.Name == "取消静音标签页" && item.Bounds.Y > browserTopBarHeight {
				muteRect = item.Bounds
				found = true
				break
			}
		}
		if !found {
			t.Fatal("expected inline mute button inside switcher popover below top bar")
		}
	}
	tt.ClickAt(muteRect.X+muteRect.W/2, muteRect.Y+muteRect.H/2)
	tt.Frame()
	if t2.muted {
		t.Fatal("expected clicking switcher inline mute to unmute t2")
	}
	if !a.browser.switcherOpen {
		t.Fatal("clicking switcher inline mute must NOT close switcher")
	}
	if a.browser.activeID != t1.id {
		t.Fatalf("clicking switcher inline mute switched active tab to %d, want %d", a.browser.activeID, t1.id)
	}

	// 3. Filter switcher list via live search query.
	a.browser.switcherQuery = "YouTube"
	tt.Frame()
	if tt.HasText("最近关闭") {
		t.Fatal("expected '最近关闭' section hidden while search query is non-empty")
	}
	// Verify matching tab (t3) is present in the switcher popover and non-matching t2 is filtered out.
	var foundYTInPopover, foundBiliInPopover bool
	ytTitle := a.browserTabTitle(t3)
	biliTitle := a.browserTabTitle(t2)
	for _, item := range tt.AccessAll() {
		if item.Bounds.Y <= browserTopBarHeight {
			continue
		}
		if item.Name == ytTitle {
			foundYTInPopover = true
		}
		if item.Name == biliTitle {
			foundBiliInPopover = true
		}
	}
	if !foundYTInPopover || foundBiliInPopover {
		t.Fatalf("switcher filter mismatch: foundYT=%v foundBili=%v", foundYTInPopover, foundBiliInPopover)
	}

	// 4. Esc closes switcher cleanly.
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.browser.switcherOpen {
		t.Fatal("expected Esc to close tab switcher")
	}

	// 5. Clicking leading '⌄' button opens switcher; clicking outside closes it.
	if err := tt.Click("全部标签页"); err != nil {
		t.Fatalf("click '⌄' all-tabs button: %v", err)
	}
	tt.Frame()
	if !a.browser.switcherOpen {
		t.Fatal("expected clicking '⌄' button to open tab switcher")
	}
	// Click well outside the 360px-wide popover (x=900, y=500).
	tt.ClickAt(900, 500)
	tt.Frame()
	if a.browser.switcherOpen {
		t.Fatal("expected clicking outside backdrop to close tab switcher")
	}
}

func TestBrowserTabsHoverPreviewDelayAndHide(t *testing.T) {
	t.Parallel()
	a := newBrowserChromeTestApp()
	a.setBrowserMode(true)
	t2 := a.openModeBrowserTab(modeBili, true)
	t2.muted = true

	tt := newTester(a)
	tt.Frame()

	t2Title := a.browserTabTitle(t2)
	r, ok := tt.Find(t2Title)
	if !ok {
		t.Fatalf("expected t2 (%q) in top bar", t2Title)
	}

	// Move pointer over tab t2: preview must NOT show before 350ms delay.
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if tt.HasText("已静音") {
		t.Fatal("hover preview should not appear immediately before 350ms delay")
	}

	// Advance past browserHoverPreviewDelay (350ms): preview card renders with status pill.
	tt.Advance(browserHoverPreviewDelay + 30*time.Millisecond)
	tt.Frame()
	if !tt.HasText("已静音") {
		t.Fatal("expected hover preview card with '已静音' status pill after 350ms hover")
	}

	// Opening the switcher immediately hides the hover preview card.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyA)
	tt.Frame()
	if a.browser.hoverPreviewID != 0 {
		t.Fatalf("opening switcher should clear hoverPreviewID, got %d", a.browser.hoverPreviewID)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Move pointer away from tab strip -> hover preview stays hidden.
	tt.Move(600, 400)
	tt.Frame()
	tt.Advance(browserHoverPreviewDelay + 30*time.Millisecond)
	tt.Frame()
	if tt.HasText("已静音") {
		t.Fatal("hover preview should hide once pointer leaves tab")
	}
}
