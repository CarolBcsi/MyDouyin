package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// browser_tabs_newtab.go renders the Browser New Tab Page (Omnibox URL / search
// input with smart suggestions dropdown, platform prefix chips, clipboard link
// quick-open banner, platform quick launch card grid with middle-click
// background opening, and recent cross-platform history strip).

const browserClipboardPollInterval = 1500 * time.Millisecond

// browserReadClipboard reads clipboard text for New Tab media link detection.
// Headless tests skip the OS pasteboard unless they explicitly override this hook.
var browserReadClipboard = func() string {
	if testing.Testing() {
		return ""
	}
	return mygo.Clipboard.ReadText()
}

type browserClipboardCache struct {
	owner     *app
	tabID     uint64
	checkedAt time.Time
	raw       string
	candidate string
	platform  string
	ok        bool
	dismissed string
}

var browserClipCache browserClipboardCache

func browserResetClipboardCache() {
	browserClipCache = browserClipboardCache{}
}

func (a *app) browserClipboardSuggestion(tabID uint64, now time.Time) (candidate, platform string, ok bool) {
	if browserReadClipboard == nil {
		return "", "", false
	}
	if now.IsZero() {
		now = a.clockNow()
	}
	needRead := browserClipCache.owner != a ||
		browserClipCache.tabID != tabID ||
		browserClipCache.checkedAt.IsZero() ||
		now.Sub(browserClipCache.checkedAt) >= browserClipboardPollInterval

	if browserClipCache.owner != a {
		browserClipCache = browserClipboardCache{owner: a}
	}
	if needRead {
		raw := browserReadClipboard()
		browserClipCache.tabID = tabID
		browserClipCache.checkedAt = now
		if raw != browserClipCache.raw {
			browserClipCache.raw = raw
			browserClipCache.candidate, browserClipCache.platform, browserClipCache.ok = a.browserMatchClipboardURLForApp(raw)
		}
	}
	if !browserClipCache.ok || browserClipCache.candidate == "" {
		return "", "", false
	}
	if browserClipCache.candidate == browserClipCache.dismissed {
		return "", "", false
	}
	return browserClipCache.candidate, browserClipCache.platform, true
}

func (a *app) browserDismissClipboardURL(candidate string) {
	browserClipCache.owner = a
	browserClipCache.dismissed = candidate
	a.redraw()
}

type browserOmniboxChip struct {
	key    string
	label  string
	prefix string
}

var browserOmniboxChips = []browserOmniboxChip{
	{key: "all", label: "全部", prefix: ""},
	{key: "bili", label: "B站 b:", prefix: "b: "},
	{key: "yt", label: "YouTube yt:", prefix: "yt: "},
	{key: "dy", label: "抖音 dy:", prefix: "dy: "},
	{key: "hg", label: "红果 hg:", prefix: "hg: "},
	{key: "fq", label: "番茄 fq:", prefix: "fq: "},
}

func browserStripOmniboxPrefix(raw string) (matchedPrefix, rest string) {
	trimmed := strings.TrimLeft(raw, " \t")
	lower := strings.ToLower(trimmed)
	for _, ch := range browserOmniboxChips {
		if ch.prefix == "" {
			continue
		}
		tok := strings.TrimSpace(ch.prefix) // e.g. "b:"
		if strings.HasPrefix(lower, tok) {
			return ch.prefix, strings.TrimLeft(trimmed[len(tok):], " \t")
		}
	}
	return "", trimmed
}

func (a *app) browserLaunchModeInTab(t *browserTab, mode appMode) {
	if t == nil {
		return
	}
	if a.browser.activeID != t.id {
		a.activateBrowserTab(t.id)
	}
	a.switchMainMode(mode)
}

func (a *app) browserNewTabView(c *ui.Context) {
	t := a.browserActiveTab()
	if t == nil {
		return
	}
	roomW, _ := a.roomSize(c)
	omniW := max(float32(280), min(float32(600), roomW-48))
	gridW := max(float32(300), min(float32(920), roomW-56))

	ui.Scroll(c.Key("browser-newtab")).Fill().Background(pal.bg).Children(func() {
		ui.Column(c.Key("browser-newtab-inner")).FillWidth().Padding(44, 28, 44, 28).Gap(24).
			AlignItems(ui.Center).Children(func() {
			// Omnibox, Smart Suggestions, Prefix Chips & Clipboard Banner
			ui.Column(c.Key("browser-omnibox-section")).Width(omniW).Gap(10).AlignItems(ui.Center).Children(func() {
				focused := c.Focused(t.omniboxBox)
				omniBar := ui.Row(c.Key("browser-omnibox-bar")).FillWidth().Height(44).
					Padding(0, 6, 0, 14).Gap(8).Radius(14).AlignItems(ui.Center).
					Background(onOff(focused, pal.searchFocus, pal.searchTint)).
					Border(1, onOff(focused, pal.focusBorder, pal.searchBorder)).
					Shadow(0, 6, 20, -8, pal.searchShadow)

				omniBar.Children(func() {
					ui.Icon(c, iconSearch).Size(16, 16).TextColor(onOff(focused, pal.accent, pal.muted)).Shrink(0)
					in := ui.TextInputBase(c.Key("browser-omnibox"), &t.omnibox).Bind(&t.omniboxBox).
						Grow(1).Shrink(1).MinWidth(0).FontSize(14).
						TextColor(pal.text).PlaceholderColor(pal.faint).
						Placeholder(tl("输入关键词搜索或粘贴视频链接")).Label(tl("地址与搜索栏"))
					if t.focusOmni {
						t.focusOmni = false
						in.Focus()
					}
					if in.Submitted() {
						a.browserOpenOmnibox(t.omnibox, false)
					}
					if t.omnibox != "" {
						if iconButton(c.Key("browser-omnibox-clear"), iconClose, 12, pal.muted, "清空搜索").Tooltip(tl("清空搜索")).Clicked() {
							t.omnibox = ""
							in.Focus()
						}
					}
					goBtn := ui.ButtonBase(c.Key("browser-omnibox-go")).Size(32, 32).Radius(10).Center().
						FocusRing(false).Label(tl("前往或搜索")).Tooltip(tl("前往或搜索"))
					goBtn.Background(onOff(goBtn.Hovered(), pal.accent.Alpha(0.88), pal.accent))
					goBtn.Children(func() {
						ui.Icon(c, iconBrowserGo).Size(15, 15).TextColor(white)
					})
					if goBtn.Clicked() {
						a.browserOpenOmnibox(t.omnibox, false)
					}
				})

				// Smart Suggestions Dropdown (Open Tabs, Recent History, Past Searches)
				if strings.TrimSpace(t.omnibox) != "" {
					suggTabs, suggHist, suggSearches := a.browserOmniboxSuggestions(t.omnibox)
					if len(suggTabs) > 0 || len(suggHist) > 0 || len(suggSearches) > 0 {
						ui.Column(c.Key("browser-omnibox-suggest")).FillWidth().Padding(8, 8).Gap(4).Radius(12).
							Background(pal.raised).Border(1, pal.cardBorder).
							Shadow(0, 8, 24, -8, pal.searchShadow).Children(func() {
							if len(suggTabs) > 0 {
								ui.Text(c, tl("已打开的标签页")).FontSize(11).FontWeight(600).
									TextColor(pal.faint).Padding(4, 8, 2, 8)
								for _, mt := range suggTabs {
									match := mt
									tabTitle := a.browserTabTitle(match)
									row := ui.ButtonBase(c.Key(fmt.Sprintf("omni-tab-%d", match.id))).Row().
										FillWidth().Height(34).Padding(0, 8).Gap(8).Radius(8).
										AlignItems(ui.Center).FocusRing(false).Label(rawStr(tabTitle))
									if row.Hovered() {
										row.Background(pal.hover)
									}
									row.Children(func() {
										if bmp := a.modeLogo(match.mode); bmp != nil {
											ui.Image(c, bmp).Size(16, 16).Radius(4).Fit(ui.Contain).Shrink(0)
										} else {
											ui.Icon(c, iconCompass).Size(14, 14).TextColor(pal.muted).Shrink(0)
										}
										ui.Text(c, rawStr(tabTitle)).FontSize(13).FontWeight(500).
											TextColor(pal.strong).SingleLine().Grow(1).Shrink(1).MinWidth(0)
										ui.Box(c).Height(22).Padding(0, 8).Radius(999).Center().Shrink(0).
											Background(pal.accent.Alpha(0.14)).Children(func() {
											ui.Text(c, tl("切换到标签页")).FontSize(11).FontWeight(600).
												TextColor(pal.accent).SingleLine()
										})
									})
									if row.Clicked() {
										a.activateBrowserTab(match.id)
									}
								}
							}

							if len(suggHist) > 0 {
								if len(suggTabs) > 0 {
									ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
								}
								ui.Text(c, tl("最近历史")).FontSize(11).FontWeight(600).
									TextColor(pal.faint).Padding(4, 8, 2, 8)
								for idx, item := range suggHist {
									it := item
									itemTitle := strings.TrimSpace(it.Title)
									if itemTitle == "" {
										itemTitle = it.ID
									}
									srcLabel := tl(a.hubSourceLabel(it.Source))
									srcColor := a.hubSourceColor(it.Source)

									row := ui.ButtonBase(c.Key(fmt.Sprintf("omni-hist-%d", idx))).Row().
										FillWidth().Height(34).Padding(0, 8).Gap(8).Radius(8).
										AlignItems(ui.Center).FocusRing(false).Label(rawStr(itemTitle))
									if row.Hovered() {
										row.Background(pal.hover)
									}
									openHist := func(bg bool) {
										a.browserOpenHubItemTab(it, bg)
									}
									a.browserCardGesture(row, openHist)
									row.Children(func() {
										ui.Box(c).Size(7, 7).Radius(4).Background(srcColor).Shrink(0)
										ui.Text(c, rawStr(itemTitle)).FontSize(13).TextColor(pal.strong).
											SingleLine().Grow(1).Shrink(1).MinWidth(0)
										ui.Text(c, rawStr(srcLabel)).FontSize(11).TextColor(pal.muted).
											SingleLine().Shrink(0)
									})
									if row.Clicked() && !a.browserHandleCardClick(row, openHist) {
										a.hubOpenItem(it)
									}
								}
							}

							if len(suggSearches) > 0 {
								if len(suggTabs) > 0 || len(suggHist) > 0 {
									ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
								}
								ui.Text(c, tl("历史搜索")).FontSize(11).FontWeight(600).
									TextColor(pal.faint).Padding(4, 8, 2, 8)
								for idx, sq := range suggSearches {
									q := sq
									row := ui.ButtonBase(c.Key(fmt.Sprintf("omni-search-%d", idx))).Row().
										FillWidth().Height(32).Padding(0, 8).Gap(8).Radius(8).
										AlignItems(ui.Center).FocusRing(false).Label(rawStr(q.Text))
									if row.Hovered() {
										row.Background(pal.hover)
									}
									openSearch := func(bg bool) {
										a.browserOpenOmnibox(q.Text, bg)
									}
									a.browserCardGesture(row, openSearch)
									row.Children(func() {
										ui.Icon(c, iconSearch).Size(13, 13).TextColor(pal.muted).Shrink(0)
										ui.Text(c, rawStr(q.Text)).FontSize(13).TextColor(pal.text).
											SingleLine().Grow(1).Shrink(1).MinWidth(0)
									})
									if row.Clicked() && !a.browserHandleCardClick(row, openSearch) {
										a.browserOpenOmnibox(q.Text, false)
									}
								}
							}
						})
					}
				}

				activePrefix, rest := browserStripOmniboxPrefix(t.omnibox)
				ui.Row(c.Key("browser-omnibox-chips")).Wrap().Gap(6).Justify(ui.Center).Children(func() {
					for _, chip := range browserOmniboxChips {
						ch := chip
						selected := activePrefix == ch.prefix
						b := ui.ButtonBase(c.Key("browser-chip-"+ch.key)).Height(26).Padding(0, 10).Radius(999).
							Center().FocusRing(false).Label(tl(ch.label))
						switch {
						case selected:
							b.Background(pal.accent.Alpha(0.16)).Border(1, pal.accent.Alpha(0.45))
						case b.Hovered():
							b.Background(pal.pillHoverBg).Border(1, pal.cardHoverBd)
						default:
							b.Background(pal.pillBg).Border(1, pal.pillBorder)
						}
						b.Children(func() {
							ui.Text(c, tl(ch.label)).FontSize(12).FontWeight(onOff(selected, 600, 500)).
								TextColor(onOff(selected, pal.accent, pal.muted)).SingleLine()
						})
						if b.Clicked() {
							if ch.prefix == "" {
								t.omnibox = rest
							} else {
								t.omnibox = ch.prefix + rest
							}
							t.focusOmni = true
							c.Resolve(t.omniboxBox).Focus()
						}
					}
				})

				// Clipboard Media Link One-Click Banner
				if clipCandidate, clipPlatform, ok := a.browserClipboardSuggestion(t.id, c.Now()); ok {
					banner := ui.Row(c.Key("browser-clip-banner")).FillWidth().Height(36).
						Padding(0, 8, 0, 12).Gap(8).Radius(999).AlignItems(ui.Center).
						Background(pal.raised).Border(1, pal.cardBorder)
					banner.Children(func() {
						openBtn := ui.ButtonBase(c.Key("browser-clip-open")).Row().Grow(1).Shrink(1).MinWidth(0).
							Height(30).Padding(0, 4).Gap(8).Radius(999).AlignItems(ui.Center).
							FocusRing(false).Label(tl("从剪贴板打开链接"))
						if openBtn.Hovered() {
							openBtn.Background(pal.hover)
						}
						openClip := func(bg bool) {
							a.browserOpenOmnibox(clipCandidate, bg)
						}
						a.browserCardGesture(openBtn, openClip)
						openBtn.Children(func() {
							ui.Icon(c, iconLink).Size(13, 13).TextColor(pal.accent).Shrink(0)
							ui.Text(c, tl("从剪贴板打开链接")).FontSize(12).FontWeight(600).
								TextColor(pal.strong).SingleLine().Shrink(0)
							ui.Box(c).Height(20).Padding(0, 7).Radius(999).Center().Shrink(0).
								Background(pal.accent.Alpha(0.14)).Children(func() {
								ui.Text(c, tl(clipPlatform)).FontSize(11).FontWeight(600).
									TextColor(pal.accent).SingleLine()
							})
							ui.Text(c, rawStr(browserTabSnippet(clipCandidate, 44))).FontSize(11.5).
								TextColor(pal.muted).SingleLine().Grow(1).Shrink(1).MinWidth(0)
						})
						if openBtn.Clicked() && !a.browserHandleCardClick(openBtn, openClip) {
							openClip(false)
						}
						if iconButton(c.Key("browser-clip-dismiss"), iconClose, 12, pal.muted, "忽略剪贴板链接").
							Tooltip(tl("忽略剪贴板链接")).Clicked() {
							a.browserDismissClipboardURL(clipCandidate)
						}
					})
				}
			})

			// Platform Quick-Launch Cards Grid
			ui.Column(c.Key("browser-newtab-platforms")).Width(gridW).Gap(10).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, tl("快速启动")).FontSize(13).FontWeight(600).TextColor(pal.muted).Grow(1)
					ui.Text(c, tl("中键点击可在后台新标签页打开")).FontSize(11.5).TextColor(pal.faint)
				})
				cols := max(2, min(5, int((gridW+10)/172)))
				cardW := (gridW - float32(cols-1)*10) / float32(cols)

				ui.Row(c.Key("browser-newtab-modes")).FillWidth().Wrap().Gap(10).Children(func() {
					for _, m := range a.modes.shown() {
						mode := m
						title := tl(a.modeTitle(mode))
						about := a.modeAboutOf(mode)
						sub := tl(about.sub)

						card := ui.ButtonBase(c.Key("nt-"+mode.String())).Row().Width(cardW).Height(64).
							Padding(10, 12).Gap(10).Radius(12).AlignItems(ui.Center).
							FocusRing(false).Label(rawStr(title))
						hovered := card.Hovered()
						card.Background(onOff(hovered, pal.pillHoverBg, pal.raised)).
							Border(1, onOff(hovered, pal.cardHoverBd, pal.cardBorder))

						openModeTab := func(bg bool) {
							if nt := a.openModeBrowserTab(mode, bg); nt != nil {
								nt.lastActiveAt = a.clockNow()
							}
						}
						a.browserCardInput(card, openModeTab)
						card.ContextMenu(func(menu *ui.Menu) {
							if menu.Item(tl("在当前标签页打开")).Chosen() {
								a.browserLaunchModeInTab(t, mode)
							}
							if menu.Item(tl("在后台新标签页打开")).Chosen() {
								openModeTab(true)
							}
						})

						card.Children(func() {
							if bmp := a.modeLogo(mode); bmp != nil {
								ui.Image(c, bmp).Size(32, 32).Radius(8).Fit(ui.Contain).Shrink(0)
							} else {
								ui.Box(c).Size(32, 32).Radius(8).Background(pal.hover).Center().Shrink(0).Children(func() {
									ui.Icon(c, iconCompass).Size(16, 16).TextColor(pal.muted)
								})
							}
							ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, rawStr(title)).FontSize(13.5).FontWeight(600).
									TextColor(pal.strong).SingleLine()
								if sub != "" {
									ui.Text(c, rawStr(sub)).FontSize(11.5).TextColor(pal.muted).SingleLine()
								}
							})
						})
						if card.Clicked() && !a.browserHandleCardClick(card, openModeTab) {
							a.browserLaunchModeInTab(t, mode)
						}
					}
				})
			})

			// Recent Cross-Platform History Strip
			if a.hub != nil {
				if recent := a.hub.Recent(6); len(recent) > 0 {
					ui.Column(c.Key("browser-newtab-recent-sec")).Width(gridW).Gap(10).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
							ui.Text(c, tl("最近观看与阅读")).FontSize(13).FontWeight(600).TextColor(pal.muted).Grow(1)
							allBtn := ui.ButtonBase(c.Key("browser-newtab-history-all")).Padding(2, 8).Radius(6).
								FocusRing(false).Label(tl("查看全部"))
							if allBtn.Hovered() {
								allBtn.Background(pal.hover)
							}
							allBtn.Children(func() {
								ui.Text(c, tl("查看全部")).FontSize(12).TextColor(pal.accent)
							})
							if allBtn.Clicked() {
								a.openHubHistory()
							}
						})
						rCols := max(2, min(3, int((gridW+10)/260)))
						rCardW := (gridW - float32(rCols-1)*10) / float32(rCols)

						ui.Row(c.Key("browser-newtab-recent")).FillWidth().Wrap().Gap(10).Children(func() {
							for idx, item := range recent {
								it := item
								itemTitle := strings.TrimSpace(it.Title)
								if itemTitle == "" {
									itemTitle = it.ID
								}
								srcLabel := tl(a.hubSourceLabel(it.Source))
								srcColor := a.hubSourceColor(it.Source)
								meta, ep := hubItemEpisode(it)
								if it.Episode > 0 && it.ContentKind != "movie" {
									ep = pluginFirstNonEmpty(ep, fmt.Sprintf("EP %d", it.Episode))
									if meta != "" {
										meta = meta + " · " + ep
									} else {
										meta = ep
									}
								}

								rc := ui.ButtonBase(c.Key(fmt.Sprintf("nt-rec-%d", idx))).Column().
									Width(rCardW).Height(62).Padding(10, 12).Gap(5).Radius(11).
									FocusRing(false).Label(rawStr(itemTitle))
								hovered := rc.Hovered()
								rc.Background(onOff(hovered, pal.pillHoverBg, pal.raised)).
									Border(1, onOff(hovered, pal.cardHoverBd, pal.cardBorder))
								openHistTab := func(bg bool) {
									a.browserOpenHubItemTab(it, bg)
								}
								a.browserCardInput(rc, openHistTab)
								rc.ContextMenu(func(menu *ui.Menu) {
									if menu.Item(tl("在当前标签页打开")).Chosen() {
										a.hubOpenItem(it)
									}
									a.browserAddTabMenuItems(menu, openHistTab)
								})
								rc.Children(func() {
									ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
										ui.Box(c).Size(7, 7).Radius(4).Background(srcColor).Shrink(0)
										ui.Text(c, rawStr(srcLabel)).FontSize(11).FontWeight(600).
											TextColor(pal.muted).SingleLine()
										if meta != "" {
											ui.Text(c, rawStr(meta)).FontSize(11).TextColor(pal.faint).
												SingleLine().Grow(1).Shrink(1).MinWidth(0)
										}
									})
									ui.Text(c, rawStr(itemTitle)).FontSize(13).FontWeight(500).
										TextColor(pal.strong).SingleLine()
								})
								if rc.Clicked() && !a.browserHandleCardClick(rc, openHistTab) {
									a.hubOpenItem(it)
								}
							}
						})
					})
				}
			}
		})
	})
}
