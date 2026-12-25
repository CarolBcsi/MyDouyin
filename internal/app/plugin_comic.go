package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/comic"
	"douyin/internal/plugin"
)

type comicReadMode uint8

const (
	comicReadWebtoon comicReadMode = iota // 条漫瀑布流 (default)
	comicReadSingle                       // 页漫单页
	comicReadDual                         // 宽屏双页
)

type comicReadDir uint8

const (
	comicDirLTR comicReadDir = iota // 左开 (LTR)
	comicDirRTL                     // 右开 (日漫 RTL)
)

const (
	comicStartPageSaved = -1 // use chapter's saved PageIndex (or 0)
	comicStartPageLast  = -2 // jump to last page (used when turning back to previous chapter)

	comicWebtoonWidthMinPct     = 35
	comicWebtoonWidthMaxPct     = 100
	comicWebtoonWidthDefaultPct = 65
	comicWebtoonWidthStepPct    = 5
	comicWebtoonMinColWidthPx   = float32(320)
	comicWebtoonPrevRowHeightPx = float32(70) // 38px button + 16px top/bottom padding
)

var comicWebtoonWidthPresets = []int{50, 65, 80, 100}

func clampComicWebtoonWidthPct(pct int) int {
	if pct <= 0 {
		return comicWebtoonWidthDefaultPct
	}
	if pct < comicWebtoonWidthMinPct {
		return comicWebtoonWidthMinPct
	}
	if pct > comicWebtoonWidthMaxPct {
		return comicWebtoonWidthMaxPct
	}
	return pct
}

func (a *app) comicWebtoonWidthPctValue() int {
	if a == nil {
		return comicWebtoonWidthDefaultPct
	}
	return clampComicWebtoonWidthPct(a.comicWebtoonWidthPct)
}

func (a *app) setComicWebtoonWidthPct(pct int) {
	if a == nil {
		return
	}
	a.comicWebtoonWidthPct = clampComicWebtoonWidthPct(pct)
	a.saveSettings()
}

// comicWebtoonColumnWidth computes the rendered strip column width for winW at
// widthPct (35..100%), leaving balanced side margins on wide PC windows while
// keeping a readable minimum floor on narrow windows (#1300).
func comicWebtoonColumnWidth(winW float32, widthPct int) float32 {
	if winW <= 0 {
		return 0
	}
	pct := clampComicWebtoonWidthPct(widthPct)
	if pct >= comicWebtoonWidthMaxPct {
		return winW
	}
	target := winW * float32(pct) / 100
	minW := min(winW, comicWebtoonMinColWidthPx)
	return min(winW, max(minW, target))
}

func comicWebtoonSideMargin(winW, colW float32) float32 {
	return max(0, (winW-colW)/2)
}

// comicPageCounterText formats the chapter progress pill as "12/34", returning
// "" when total <= 0 so loading/empty states never display "0/0" (#1300).
func comicPageCounterText(pageIdx, total int) string {
	if total <= 0 {
		return ""
	}
	idx := max(0, min(total-1, pageIdx))
	return fmt.Sprintf("%d/%d", idx+1, total)
}

// comicWebtoonVisiblePageIndex returns the 0-based page index currently in view
// while scrolling a vertical strip chapter, accounting for topOffset (toolbar +
// optional prev-chapter header) and clamping smoothly to 0 at top and N-1 at bottom.
func comicWebtoonVisiblePageIndex(pageHeights []float32, scrollY, maxScrollY, viewportH, topOffset, fallbackH float32) int {
	n := len(pageHeights)
	if n == 0 {
		return -1
	}
	if n == 1 || scrollY <= 1 {
		return 0
	}
	if maxScrollY > 0 && scrollY >= maxScrollY-2 {
		return n - 1
	}
	if fallbackH <= 0 {
		fallbackH = 600
	}
	anchorY := scrollY + viewportH*0.4 - topOffset
	if anchorY <= 0 {
		return 0
	}
	var acc float32
	for i, h := range pageHeights {
		if h <= 0 {
			h = fallbackH
		}
		if anchorY < acc+h || i == n-1 {
			return i
		}
		acc += h
	}
	return n - 1
}

func comicWebtoonPageOffsetY(pageHeights []float32, targetIdx int, topOffset float32) (float32, bool) {
	if targetIdx <= 0 || targetIdx >= len(pageHeights) {
		return max(0, topOffset), true
	}
	y := max(0, topOffset)
	for i := 0; i < targetIdx; i++ {
		if pageHeights[i] <= 0 {
			return 0, false
		}
		y += pageHeights[i]
	}
	return y, true
}

type pluginComicExploreState struct {
	sourceKey string
	tabIdx    int
}

type comicFlatCategory struct {
	Label    string
	Category string
	Param    string
}

type comicCachedCategoryPage struct {
	page comic.CategoryPage
	flat []comicFlatCategory
}

type pluginComicCategoryState struct {
	sourceKey     string
	category      string
	param         string
	optValues     map[int]string
	cache         map[string]comicCachedCategoryPage
	loadingSource string
	err           string
	gen           int
}

type pluginComicState struct {
	readMode        comicReadMode
	readDir         comicReadDir
	sourcesOpen     bool
	checkingUpdates bool
	sources         pluginComicSourcesState
	local           pluginComicLocalState
	explore         pluginComicExploreState
	cat             pluginComicCategoryState
}

func (s *pluginComicState) inputFocused(c *ui.Context) bool {
	if s == nil {
		return false
	}
	return s.sources.inputFocused(c)
}

func pluginComicManager(p *pluginApp) *comic.Manager {
	if p == nil || p.inst == nil {
		return nil
	}
	if mp, ok := p.inst.(comic.ManagerProvider); ok {
		return mp.ComicManager()
	}
	return nil
}

func pluginComicReader(p *pluginApp) plugin.ComicReader {
	if p == nil || p.inst == nil {
		return nil
	}
	if cr, ok := p.inst.(plugin.ComicReader); ok {
		return cr
	}
	return nil
}

type pluginComicDetailState struct {
	card        plugin.CatalogCard
	sourceKey   string
	comicID     string
	detail      plugin.WorkDetail
	episodes    []plugin.EpisodeItem
	groups      []string
	activeGroup int
	reverseSort bool

	inShelf     bool
	shelfBusy   bool
	progress    comic.ReadProgress
	hasProgress bool

	loading bool
	loaded  bool
	err     string
	gen     int
	cancel  context.CancelFunc
	scroll  ui.ScrollState
}

type pluginComicReaderState struct {
	bookID    string
	bookTitle string
	sourceKey string
	comicID   string

	episodes []plugin.EpisodeItem
	chapter  plugin.ComicChapter

	pageIdx     int
	pendingPage int
	loading     bool
	err         string
	gen         int
	cancel      context.CancelFunc

	toolbarVisible bool
	tocOpen        bool
	widthMenuOpen  bool
	scroll         ui.ScrollState
	tocScroll      ui.ScrollState
	pageHeights    []float32
	zoom           comicZoom
	tap            comicTap
	hold           comicHold
	turned         time.Time  // the wheel's last page
	full           bool       // the window is in full screen, as last laid out
	hud            hgStageHUD // the pointer's hiding in full screen
	barOver        bool       // the pointer is at the toolbar in full screen
	barUntil       time.Time  // the toolbar a click brought up in full screen
	lastColW       float32
	jumpToPage     int // >= 0: apply scroll Y once heights are known

	lastSavedChapter string
	lastSavedPage    int
	lastSaveAt       time.Time

	detailRef *pluginComicDetailState
}

func (a *app) pluginOpenComicDetail(p *pluginApp, card plugin.CatalogCard) {
	if p == nil {
		return
	}
	card.ID = strings.TrimSpace(card.ID)
	if card.ID == "" {
		return
	}
	if a.pluginPlayingFor(p) {
		a.pluginStopPlayerFor(p)
	}
	sourceKey, comicID, _ := comic.DecodeComicID(card.ID)
	st := &pluginComicDetailState{
		card:      card,
		sourceKey: sourceKey,
		comicID:   comicID,
	}
	if mgr := pluginComicManager(p); mgr != nil && sourceKey != "" && comicID != "" {
		st.inShelf = mgr.IsInShelf(sourceKey, comicID)
		if prog, ok := mgr.GetProgress(sourceKey, comicID); ok {
			st.progress = prog
			st.hasProgress = true
		}
	}
	pg := &pluginPage{
		kind:        pluginPageComicDetail,
		title:       pluginFirstNonEmpty(card.Title, card.ID),
		comicDetail: st,
	}
	p.push(pg)
	a.pluginComicLoadDetail(p, pg)
}

func (a *app) pluginComicCloseDetail(st *pluginComicDetailState) {
	if st == nil {
		return
	}
	st.gen++
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.loading = false
}

func (a *app) pluginComicLoadDetail(p *pluginApp, pg *pluginPage) {
	if p == nil || p.inst == nil || pg == nil || pg.comicDetail == nil {
		return
	}
	st := pg.comicDetail
	if st.cancel != nil {
		st.cancel()
		st.cancel = nil
	}
	st.gen++
	gen := st.gen
	st.loading = true
	st.err = ""
	ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
	st.cancel = cancel
	inst := p.inst
	bookID := st.card.ID
	sourceKey, comicID := st.sourceKey, st.comicID
	mgr := pluginComicManager(p)

	go func() {
		defer cancel()
		detail, err := inst.Detail(ctx, bookID)
		var eps []plugin.EpisodeItem
		if err == nil {
			eps, _ = inst.AllEpisodes(ctx, bookID)
		}
		var (
			inShelf bool
			hasProg bool
			prog    comic.ReadProgress
			fromMgr bool
		)
		if mgr != nil && sourceKey != "" && comicID != "" {
			fromMgr = true
			inShelf = mgr.IsInShelf(sourceKey, comicID)
			prog, hasProg = mgr.GetProgress(sourceKey, comicID)
		}
		a.post(func() {
			if !a.pluginAlive(p) || st.gen != gen {
				return
			}
			st.cancel = nil
			st.loading = false
			if err != nil {
				st.err = err.Error()
				return
			}
			st.loaded = true
			st.err = ""
			st.detail = detail
			st.episodes = eps
			st.groups = comicChapterGroups(eps)
			if st.activeGroup >= len(st.groups) {
				st.activeGroup = 0
			}
			if title := pluginFirstNonEmpty(detail.Card.Title, st.card.Title, st.card.ID); title != "" {
				pg.title = title
			}
			if fromMgr {
				st.inShelf = inShelf
				st.progress = prog
				st.hasProgress = hasProg
			} else if detail.Social != nil {
				st.inShelf = detail.Social.Collected
			}
		})
	}()
}

func comicChapterGroups(eps []plugin.EpisodeItem) []string {
	var groups []string
	hasEmpty := false
	hasNamed := false
	for _, ep := range eps {
		t := strings.TrimSpace(ep.Track)
		if t == "" {
			hasEmpty = true
			continue
		}
		hasNamed = true
		if !slices.Contains(groups, t) {
			groups = append(groups, t)
		}
	}
	if hasNamed && hasEmpty {
		groups = append([]string{"正篇"}, groups...)
	}
	return groups
}

func (st *pluginComicDetailState) visibleEpisodes() []plugin.EpisodeItem {
	if st == nil || len(st.episodes) == 0 {
		return nil
	}
	var out []plugin.EpisodeItem
	if len(st.groups) > 1 && st.activeGroup >= 0 && st.activeGroup < len(st.groups) {
		want := st.groups[st.activeGroup]
		for _, ep := range st.episodes {
			t := strings.TrimSpace(ep.Track)
			if t == "" {
				t = "正篇"
			}
			if t == want {
				out = append(out, ep)
			}
		}
	} else {
		out = append(out, st.episodes...)
	}
	if st.reverseSort {
		slices.Reverse(out)
	}
	return out
}

func (a *app) pluginComicToggleShelf(p *pluginApp, st *pluginComicDetailState) {
	if p == nil || st == nil || st.shelfBusy {
		return
	}
	wantOn := !st.inShelf
	if !wantOn && st.sourceKey == comic.LocalSourceKey {
		p.comic.local.removing = st // asks first: the copy may be the only one left
		return
	}
	mgr := pluginComicManager(p)
	if mgr != nil && st.sourceKey != "" && st.comicID != "" {
		var err error
		if !wantOn {
			err = mgr.RemoveFromShelf(st.sourceKey, st.comicID)
		} else {
			cover := st.detail.Card.PosterURL
			if cover == "" {
				cover = st.card.PosterURL
			}
			if ticket, ok := comic.DecodeComicImageURI(cover); ok {
				cover = ticket.ImageKey
			}
			author := ""
			if len(st.detail.Card.Actors) > 0 {
				author = st.detail.Card.Actors[0]
			} else if len(st.card.Actors) > 0 {
				author = st.card.Actors[0]
			}
			tags := st.detail.Card.Genres
			if len(tags) == 0 {
				tags = st.card.Genres
			}
			entry := comic.ShelfEntry{
				SourceKey:        st.sourceKey,
				ComicID:          st.comicID,
				Title:            pluginFirstNonEmpty(st.detail.Card.Title, st.card.Title, st.comicID),
				Cover:            cover,
				Author:           author,
				Tags:             slices.Clone(tags),
				TotalChapters:    len(st.episodes),
				LatestUpdateTime: st.detail.EpisodeProgressText,
			}
			if st.hasProgress {
				entry.LastChapterID = st.progress.ChapterID
				entry.LastChapterTitle = st.progress.ChapterTitle
				entry.LastChapterIndex = st.progress.ChapterIndex
				entry.LastPageIndex = st.progress.PageIndex
			}
			err = mgr.AddToShelf(entry)
		}
		if err != nil {
			a.toast = err.Error()
			return
		}
		st.inShelf = wantOn
		if wantOn {
			a.toast = "已加入书架"
		} else {
			a.toast = "已移出书架"
		}
		a.pluginLoadHomeFor(p, false)
		return
	}

	inter, ok := p.inst.(plugin.Interactor)
	if !ok {
		return
	}
	st.shelfBusy = true
	workID := st.card.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		err := inter.Interact(ctx, workID, plugin.InteractCollect, wantOn)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.shelfBusy = false
			if err != nil {
				a.toast = err.Error()
				return
			}
			st.inShelf = wantOn
			if wantOn {
				a.toast = "已加入书架"
			} else {
				a.toast = "已移出书架"
			}
			a.pluginLoadHomeFor(p, false)
		})
	}()
}

func (a *app) pluginComicDetailView(c *ui.Context, p *pluginApp, pg *pluginPage) {
	if pg == nil || pg.comicDetail == nil {
		return
	}
	st := pg.comicDetail
	prefix := "pl-" + p.id + "-comic-detail"
	winW, _ := a.roomSize(c)
	avail := winW - a.pageLeft()
	inset := pageMargin(avail)
	innerW := max(420, avail-inset*2-barGutter)

	a.registerBackToTopScroll(&st.scroll)
	ui.Scroll(c.Key(prefix+"-scroll:"+st.card.ID)).Grow(1).Padding(12, inset+barGutter, 32, inset).Gap(20).
		TrackScroll(&st.scroll).Children(func() {
		a.pluginErrorBanner(c, prefix, st.err, func() { a.pluginComicLoadDetail(p, pg) })

		title := pluginFirstNonEmpty(st.detail.Card.Title, st.card.Title, st.card.ID)
		posterURL := pluginFirstNonEmpty(st.detail.Card.PosterURL, st.card.PosterURL)
		authors := st.detail.Card.Actors
		if len(authors) == 0 {
			authors = st.card.Actors
		}
		tags := comicDetailTags(st)
		updateText := pluginFirstNonEmpty(st.detail.EpisodeProgressText, st.detail.Card.Remarks, st.card.Remarks)
		synopsis := pluginFirstNonEmpty(st.detail.Description, st.detail.Card.Description, st.card.Description)

		// Header card: cover + metadata + primary CTAs.
		ui.Row(c.Key(prefix+"-hero")).Padding(18, 20).Gap(20).Radius(14).
			Background(pal.raised).Border(1, pal.cardBorder).AlignItems(ui.Start).Children(func() {
			const coverW, coverH = 168, 236
			coverBox := ui.Box(c.Key(prefix+"-cover")).Size(coverW, coverH).Radius(11).Clip().
				Background(pal.well).Border(1, pal.cardBorder)
			coverBox.Children(func() {
				if p.img != nil && posterURL != "" {
					if bmp := p.img.getSized(posterURL, coverEdge); bmp != nil {
						ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Transition(coverFadeFor(bmp))
					}
				}
			})

			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(10).Children(func() {
				rawText(c, title).FontSize(22).FontWeight(boldWeight(700)).TextColor(pal.strong)

				ui.Row(c).Gap(14).AlignItems(ui.Center).Wrap().Children(func() {
					if len(authors) > 0 {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Text(c, tl("作者：")).FontSize(12.5).TextColor(pal.faint)
							rawText(c, strings.Join(authors, " / ")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.text)
						})
					}
					if updateText != "" {
						ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
							ui.Text(c, tl("更新：")).FontSize(12.5).TextColor(pal.faint)
							rawText(c, updateText).FontSize(12.5).TextColor(pal.muted)
						})
					}
					if len(st.episodes) > 0 {
						ui.Text(c, tl(fmt.Sprintf("共 %d 话", len(st.episodes)))).FontSize(12.5).TextColor(pal.muted)
					}
				})

				if len(tags) > 0 {
					ui.Row(c.Key(prefix + "-tags")).Gap(6).Wrap().Children(func() {
						for i, tag := range tags[:min(16, len(tags))] {
							tlItem := tag
							btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-tag:%d:%s", prefix, i, tlItem.Label))).
								Height(26).PaddingX(10).Radius(13).AlignItems(ui.Center).
								Cursor(ui.CursorPointer).FocusRing(false).Label(rawStr(tlItem.Label))
							hovered := btn.Hovered()
							btn.Background(onOff(hovered, pal.accent.Alpha(0.14), pal.pillBg)).
								Border(1, onOff(hovered, pal.accent.Alpha(0.45), pal.pillBorder)).
								Children(func() {
									rawText(c, tlItem.Label).FontSize(11.5).FontWeight(boldWeight(onOff(hovered, 600, 500))).
										TextColor(onOff(hovered, pal.accent, pal.text)).SingleLine()
								})
							if btn.Clicked() {
								a.pluginComicOpenTag(p, st, tlItem)
							}
						}
					})
				}

				if synopsis != "" {
					rawText(c, synopsis).FontSize(13.5).LineHeight(1.55).TextColor(pal.text).MaxLines(5)
				}

				// Action buttons row.
				ui.Row(c).Gap(10).AlignItems(ui.Center).Margin(6, 0, 0, 0).Wrap().Children(func() {
					resumeChID := ""
					resumePage := 0
					ctaLabel := "开始阅读"
					if st.hasProgress && strings.TrimSpace(st.progress.ChapterID) != "" {
						resumeChID = st.progress.ChapterID
						resumePage = st.progress.PageIndex
						ctaLabel = "继续阅读"
					} else if len(st.episodes) > 0 {
						resumeChID = pluginFirstNonEmpty(st.episodes[0].ID, st.episodes[0].Token)
					}

					readBtn := ui.ButtonBase(c.Key(prefix + "-read-cta")).Height(38).PaddingX(18).Gap(6).Radius(10).
						AlignItems(ui.Center).FocusRing(false).Label(tl(ctaLabel)).
						Disabled(st.loading && len(st.episodes) == 0 && resumeChID == "").
						Background(pal.accent)
					readBtn.Children(func() {
						ui.Icon(c, iconPlay).Size(13, 13).TextColor(white)
						ui.Text(c, tl(ctaLabel)).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
					})
					if readBtn.Clicked() {
						a.pluginOpenComicReader(p, st, resumeChID, resumePage)
					}

					shelfLbl := onOff(st.inShelf, "已在书架", "加入书架")
					shelfBtn := ui.ButtonBase(c.Key(prefix+"-shelf-btn")).Height(38).PaddingX(16).Gap(6).Radius(10).
						AlignItems(ui.Center).FocusRing(false).Label(tl(shelfLbl)).Disabled(st.shelfBusy).
						Background(onOff(st.inShelf, pal.accent.Alpha(0.14), pal.pillBg)).
						Border(1, onOff(st.inShelf, pal.accent.Alpha(0.45), pal.pillBorder))
					shelfBtn.Children(func() {
						ui.Icon(c, onOff(st.inShelf, iconCheck, iconPlus)).Size(14, 14).
							TextColor(onOff(st.inShelf, pal.accent, pal.text))
						ui.Text(c, tl(shelfLbl)).FontSize(13.5).FontWeight(boldWeight(600)).
							TextColor(onOff(st.inShelf, pal.accent, pal.text)).SingleLine()
					})
					if shelfBtn.Clicked() {
						a.pluginComicToggleShelf(p, st)
					}

					if st.hasProgress && strings.TrimSpace(st.progress.ChapterTitle) != "" {
						progText := st.progress.ChapterTitle
						if st.progress.PageIndex > 0 {
							progText = fmt.Sprintf("%s · P%d", progText, st.progress.PageIndex+1)
						}
						rawText(c, progText).FontSize(12).TextColor(pal.muted).SingleLine()
					}
				})
			})
		})

		// Chapters section.
		ui.Column(c.Key(prefix+"-chapters")).Padding(16, 18).Gap(12).Radius(14).
			Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, tl("章节目录")).FontSize(16.5).FontWeight(boldWeight(700)).TextColor(pal.strong)
				if len(st.episodes) > 0 {
					ui.Text(c, tl(fmt.Sprintf("共 %d 话", len(st.episodes)))).FontSize(12).TextColor(pal.muted)
				}
				ui.Box(c).Grow(1)
				sortLbl := onOff(st.reverseSort, "倒序", "正序")
				if a.pluginPill(c, prefix+"-sort", sortLbl, st.reverseSort) {
					st.reverseSort = !st.reverseSort
				}
			})

			if len(st.groups) > 1 {
				ui.Row(c.Key(prefix + "-groups")).Gap(6).Wrap().Children(func() {
					for i, g := range st.groups {
						idx := i
						label := g
						on := st.activeGroup == idx
						btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-grp:%d", prefix, idx))).Height(28).PaddingX(12).Radius(14).
							Center().FocusRing(false).Label(rawStr(label)).
							Background(onOff(on, pal.accent.Alpha(0.14), pal.pillBg)).
							Border(1, onOff(on, pal.accent.Alpha(0.45), pal.pillBorder))
						btn.Children(func() {
							rawText(c, label).FontSize(12.5).FontWeight(boldWeight(onOff(on, 600, 500))).
								TextColor(onOff(on, pal.accent, pal.muted)).SingleLine()
						})
						if btn.Clicked() {
							st.activeGroup = idx
						}
					}
				})
			}

			if st.loading && len(st.episodes) == 0 {
				ui.Text(c, tl("正在加载章节列表…")).FontSize(13).TextColor(pal.muted).Padding(12, 0)
			} else if visible := st.visibleEpisodes(); len(visible) == 0 {
				ui.Text(c, tl("暂无可用章节")).FontSize(13).TextColor(pal.muted).Padding(12, 0)
			} else {
				const chGap = float32(10)
				chCols := max(2, min(6, int((innerW-36+chGap)/170)))
				cellW := max(110, (innerW-36-chGap*float32(chCols-1))/float32(chCols))
				for i := 0; i < len(visible); i += chCols {
					end := min(len(visible), i+chCols)
					rowEps := visible[i:end]
					ui.Row(c.Key(fmt.Sprintf("%s-ch-row:%d", prefix, i))).Gap(chGap).Children(func() {
						for j, ep := range rowEps {
							item := ep
							chID := pluginFirstNonEmpty(item.ID, item.Token)
							chTitle := pluginEpisodeLabel(item, i+j)
							active := st.hasProgress && st.progress.ChapterID != "" && st.progress.ChapterID == chID
							btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-ch:%d:%s", prefix, i+j, chID))).
								Width(cellW).Height(36).PaddingX(10).Radius(8).AlignItems(ui.Center).
								FocusRing(false).Label(rawStr(chTitle))
							bg := pal.pillBg
							bd := pal.pillBorder
							tc := pal.text
							if active {
								bg, bd, tc = pal.accent.Alpha(0.14), pal.accent.Alpha(0.45), pal.accent
							} else if btn.Hovered() {
								bg, tc = pal.pillHoverBg, pal.strong
							}
							btn.Background(bg).Border(1, bd).Children(func() {
								rawText(c, chTitle).FontSize(12.5).FontWeight(boldWeight(onOff(active, 600, 500))).
									TextColor(tc).SingleLine().Shrink(1).MinWidth(0)
							})
							if btn.Clicked() {
								startPage := 0
								if active && st.progress.PageIndex > 0 {
									startPage = st.progress.PageIndex
								}
								a.pluginOpenComicReader(p, st, chID, startPage)
							}
						}
					})
				}
			}
		})

		// Recommendations (if any).
		if len(st.detail.Variants) > 0 {
			recCards := make([]plugin.CatalogCard, 0, min(18, len(st.detail.Variants)))
			hasAnyCover := false
			for _, v := range st.detail.Variants {
				if v.ID == "" || v.ID == st.card.ID {
					continue
				}
				if strings.TrimSpace(v.PosterURL) != "" {
					hasAnyCover = true
				}
				recCards = append(recCards, plugin.CatalogCard{
					ID:          v.ID,
					Title:       pluginFirstNonEmpty(v.Title, v.ID),
					PosterURL:   v.PosterURL,
					Remarks:     v.Remarks,
					ContentKind: "comic",
				})
				if len(recCards) >= 18 {
					break
				}
			}
			if len(recCards) > 0 {
				ui.Column(c.Key(prefix+"-recs")).Padding(16, 18).Gap(12).Radius(14).
					Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
						ui.Text(c, tl("相关推荐")).FontSize(16.5).FontWeight(boldWeight(700)).TextColor(pal.strong)
						ui.Text(c, tl(fmt.Sprintf("共 %d 部", len(recCards)))).FontSize(12).TextColor(pal.muted)
					})
					if hasAnyCover {
						recInnerW := max(260, innerW-36)
						recCols := max(3, min(7, int((recInnerW+pluginPosterGap)/(148+pluginPosterGap))))
						recCardW := max(108, (recInnerW-pluginPosterGap*float32(recCols-1))/float32(recCols))
						a.pluginCardGrid(c, p, prefix+"-rec-grid", recCards, recCols, recCardW)
					} else {
						ui.Row(c).Gap(8).Wrap().Children(func() {
							for i, rc := range recCards {
								rec := rc
								btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-rec:%d:%s", prefix, i, rec.ID))).
									Height(32).PaddingX(12).Radius(8).AlignItems(ui.Center).FocusRing(false).
									Label(rawStr(rec.Title)).Background(pal.pillBg).Border(1, pal.pillBorder)
								if btn.Hovered() {
									btn.Background(pal.pillHoverBg)
								}
								btn.Children(func() {
									rawText(c, rec.Title).FontSize(12.5).TextColor(pal.text).SingleLine().MaxWidth(220)
								})
								if btn.Clicked() {
									a.pluginOpenComicDetail(p, rec)
								}
							}
						})
					}
				})
			}
		}
	})
}

func comicDetailTags(st *pluginComicDetailState) []plugin.TagLink {
	if st == nil {
		return nil
	}
	var out []plugin.TagLink
	seen := map[string]bool{}
	add := func(item plugin.TagLink) {
		lbl := strings.TrimSpace(item.Label)
		if lbl == "" || seen[lbl] {
			return
		}
		seen[lbl] = true
		item.Label = lbl
		if item.SourceKey == "" {
			item.SourceKey = st.sourceKey
		}
		out = append(out, item)
	}
	for _, t := range st.detail.Tags {
		add(t)
	}
	if len(out) == 0 {
		raw := st.detail.Card.Genres
		if len(raw) == 0 {
			raw = st.card.Genres
		}
		for _, g := range raw {
			add(plugin.TagLink{Label: g, SourceKey: st.sourceKey})
		}
	}
	return out
}

func comicSourceHasSearch(p *pluginApp, sourceKey string) bool {
	sourceKey = strings.TrimSpace(sourceKey)
	if p == nil || sourceKey == "" {
		return false
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return false
	}
	for _, s := range mgr.EnabledSources() {
		if s.Key == sourceKey {
			return s.HasSearch
		}
	}
	return false
}

func (a *app) pluginComicOpenTag(p *pluginApp, st *pluginComicDetailState, tag plugin.TagLink) {
	if p == nil {
		return
	}
	label := strings.TrimSpace(tag.Label)
	if label == "" {
		return
	}
	srcKey := strings.TrimSpace(tag.SourceKey)
	if srcKey == "" && st != nil {
		srcKey = strings.TrimSpace(st.sourceKey)
	}
	action := strings.ToLower(strings.TrimSpace(tag.Action))

	// Explicit list target: BrowseCatalog with Filters["list"].
	if action == "list" || strings.TrimSpace(tag.List) != "" {
		listID := pluginFirstNonEmpty(tag.List, tag.Param, label)
		pg := &pluginPage{
			kind:   pluginPageSearch,
			title:  label,
			list:   listID,
			search: newPluginCardList(),
		}
		p.push(pg)
		a.pluginLoadSearchPage(p, pg, false)
		return
	}

	// Explicit category target: BrowseCatalog with Kind="category", category/param/source.
	if action == "category" || strings.TrimSpace(tag.Category) != "" {
		cat := pluginFirstNonEmpty(tag.Category, tag.Query, label)
		filters := map[string]string{"category": cat}
		if param := strings.TrimSpace(tag.Param); param != "" {
			filters["param"] = param
		}
		if srcKey != "" {
			filters["source"] = srcKey
		}
		pg := &pluginPage{
			kind:  pluginPageSearch,
			title: label,
			list:  "category:" + cat,
			browse: &plugin.BrowseQuery{
				Kind:    "category",
				Genre:   cat,
				Filters: filters,
			},
			search: newPluginCardList(),
		}
		p.push(pg)
		a.pluginLoadSearchPage(p, pg, false)
		return
	}

	// Explicit URL target when no search/category/list action was declared.
	if action == "" && strings.TrimSpace(tag.URL) != "" {
		if itemID, _, searchQ, ok := p.manifest.MatchOpen(tag.URL); ok {
			if itemID != "" {
				a.pluginOpenCardFor(p, plugin.CatalogCard{ID: itemID, Title: label, ContentKind: "comic"})
				return
			}
			if searchQ != "" {
				pg := &pluginPage{
					kind:   pluginPageSearch,
					title:  label,
					query:  searchQ,
					search: newPluginCardList(),
				}
				p.push(pg)
				a.pluginLoadSearchPage(p, pg, false)
				return
			}
		}
		filters := map[string]string{"tag": label, "url": strings.TrimSpace(tag.URL)}
		if srcKey != "" && comicSourceHasSearch(p, srcKey) {
			filters["source"] = srcKey
		}
		pg := &pluginPage{
			kind:  pluginPageSearch,
			title: label,
			list:  "tag:" + label,
			browse: &plugin.BrowseQuery{
				Query:   label,
				Filters: filters,
			},
			search: newPluginCardList(),
		}
		p.push(pg)
		a.pluginLoadSearchPage(p, pg, false)
		return
	}

	// Default fallback: navigate to tag search in this comic plugin (scoping to the
	// comic's source when that source supports search).
	query := pluginFirstNonEmpty(tag.Query, label)
	var bq *plugin.BrowseQuery
	if srcKey != "" && comicSourceHasSearch(p, srcKey) {
		bq = &plugin.BrowseQuery{
			Query:   query,
			Filters: map[string]string{"source": srcKey},
		}
	}
	pg := &pluginPage{
		kind:   pluginPageSearch,
		title:  label,
		query:  query,
		browse: bq,
		search: newPluginCardList(),
	}
	p.push(pg)
	a.pluginLoadSearchPage(p, pg, false)
}

func (a *app) pluginOpenComicReader(p *pluginApp, detail *pluginComicDetailState, chapterID string, startPage int) {
	if p == nil {
		return
	}
	if pluginComicReader(p) == nil {
		a.toast = "漫画阅读器未就绪"
		return
	}
	bookID := ""
	bookTitle := ""
	var eps []plugin.EpisodeItem
	if detail != nil {
		bookID = detail.card.ID
		bookTitle = pluginFirstNonEmpty(detail.detail.Card.Title, detail.card.Title, detail.card.ID)
		eps = slices.Clone(detail.episodes)
	}
	if bookID == "" {
		return
	}
	sourceKey, comicID, _ := comic.DecodeComicID(bookID)
	r := &pluginComicReaderState{
		bookID:         bookID,
		bookTitle:      bookTitle,
		sourceKey:      sourceKey,
		comicID:        comicID,
		episodes:       eps,
		pendingPage:    startPage,
		toolbarVisible: true,
		jumpToPage:     -1,
		detailRef:      detail,
	}
	pg := &pluginPage{
		kind:        pluginPageComicReader,
		title:       bookTitle,
		comicReader: r,
	}
	p.push(pg)
	a.pluginComicLoadChapter(p, r, chapterID, startPage)
}

func (a *app) pluginComicCloseReader(p *pluginApp, r *pluginComicReaderState) {
	if r == nil {
		return
	}
	a.pluginComicSaveProgress(p, r)
	r.gen++
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.loading = false
	if a.activePlugin() == p && a.enlarged() {
		a.setFullScreen(false)
	}
}

// comicToggleFullScreen is 全屏 in the comic reader, which fills the window
// anyway: it has no 网页全屏 for Escape to leave first or a video to take on.
// So it is the window's own full screen, the user's too.
func (a *app) comicToggleFullScreen() {
	on := !a.fullScreen()
	a.tookScreen = on
	a.setWindowFull(on)
	a.theater = false
}

// barRoom is what the toolbar takes of the pages' height: nothing in full
// screen, where it comes and goes over them.
func (r *pluginComicReaderState) barRoom(h float32) float32 {
	return onOff(r.toolbarVisible && !r.full, h, 0)
}

func (a *app) pluginComicLoadChapter(p *pluginApp, r *pluginComicReaderState, chapterID string, startPage int) {
	if p == nil || r == nil {
		return
	}
	cr := pluginComicReader(p)
	if cr == nil {
		r.err = "漫画阅读器未就绪"
		return
	}
	if r.chapter.ChapterID != "" && len(r.chapter.Pages) > 0 {
		a.pluginComicSaveProgress(p, r)
	}
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
	r.gen++
	gen := r.gen
	r.loading = true
	r.err = ""
	r.pendingPage = startPage
	ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
	r.cancel = cancel
	bookID := r.bookID

	go func() {
		defer cancel()
		ch, err := cr.ComicChapter(ctx, bookID, chapterID)
		a.post(func() {
			if !a.pluginAlive(p) || r.gen != gen {
				return
			}
			r.cancel = nil
			r.loading = false
			if err != nil {
				r.err = err.Error()
				return
			}
			r.chapter = ch
			if ch.BookTitle != "" {
				r.bookTitle = ch.BookTitle
			}
			// Fill PrevID / NextID from detail episode list if the source didn't populate them.
			if (r.chapter.PrevID == "" || r.chapter.NextID == "") && len(r.episodes) > 0 {
				for i, ep := range r.episodes {
					id := pluginFirstNonEmpty(ep.ID, ep.Token)
					if id == r.chapter.ChapterID {
						if r.chapter.PrevID == "" && i > 0 {
							r.chapter.PrevID = pluginFirstNonEmpty(r.episodes[i-1].ID, r.episodes[i-1].Token)
						}
						if r.chapter.NextID == "" && i+1 < len(r.episodes) {
							r.chapter.NextID = pluginFirstNonEmpty(r.episodes[i+1].ID, r.episodes[i+1].Token)
						}
						if r.chapter.Title == "" {
							r.chapter.Title = pluginEpisodeLabel(ep, i)
						}
						if r.chapter.Total == 0 {
							r.chapter.Total = len(r.episodes)
							r.chapter.Index = i
						}
						break
					}
				}
			}

			n := len(ch.Pages)
			target := 0
			switch {
			case startPage == comicStartPageLast && n > 0:
				target = n - 1
				if p.comic.readMode == comicReadDual && n > 1 && target%2 == 1 {
					target--
				}
			case startPage >= 0:
				target = startPage
			case ch.PageIndex > 0:
				target = ch.PageIndex
			}
			if n > 0 {
				target = max(0, min(n-1, target))
			} else {
				target = 0
			}
			r.pageIdx = target
			r.scroll = ui.ScrollState{}
			r.pageHeights = make([]float32, n)
			if p.comic.readMode == comicReadWebtoon && target > 0 {
				r.jumpToPage = target
			} else {
				r.jumpToPage = -1
			}
			comicWarmPages(p, r.chapter.Pages, r.pageIdx, 3)
			a.pluginComicSaveProgress(p, r)
		})
	}()
}

// comicWarmPages prefetches up to ahead pages beyond curIdx using the @read:
// cache key shared with p.img.getReadable(url).
func comicWarmPages(p *pluginApp, pages []plugin.ComicPage, curIdx, ahead int) {
	if p == nil || p.img == nil || len(pages) == 0 {
		return
	}
	for d := 1; d <= ahead; d++ {
		idx := curIdx + d
		if idx < 0 || idx >= len(pages) {
			continue
		}
		u := strings.TrimSpace(pages[idx].URL)
		if u == "" {
			continue
		}
		p.img.picture("@read:"+u, u, photoEdge, false, true, imageLaneSoft)
	}
}

func (a *app) pluginComicSaveProgress(p *pluginApp, r *pluginComicReaderState) {
	if p == nil || r == nil || r.chapter.ChapterID == "" {
		return
	}
	cr := pluginComicReader(p)
	if cr == nil {
		return
	}
	n := len(r.chapter.Pages)
	pageIdx := r.pageIdx
	if n > 0 {
		pageIdx = max(0, min(n-1, pageIdx))
	} else {
		pageIdx = 0
	}
	var frac float64
	if r.scroll.MaxY > 0 {
		frac = float64(r.scroll.Y) / float64(r.scroll.MaxY)
		if frac < 0 {
			frac = 0
		} else if frac > 1 {
			frac = 1
		}
	} else if n > 1 {
		frac = float64(pageIdx) / float64(n-1)
	}

	cp := plugin.ComicProgress{
		BookID:         r.bookID,
		ChapterID:      r.chapter.ChapterID,
		ChapterTitle:   r.chapter.Title,
		ChapterIndex:   r.chapter.Index,
		PageIndex:      pageIdx,
		TotalPages:     n,
		ScrollFraction: frac,
	}
	r.lastSavedChapter = r.chapter.ChapterID
	r.lastSavedPage = pageIdx
	r.lastSaveAt = time.Now()

	if r.detailRef != nil {
		r.detailRef.progress = comic.ReadProgress{
			SourceKey:      r.sourceKey,
			ComicID:        r.comicID,
			ChapterID:      cp.ChapterID,
			ChapterTitle:   cp.ChapterTitle,
			ChapterIndex:   cp.ChapterIndex,
			PageIndex:      cp.PageIndex,
			TotalPages:     cp.TotalPages,
			ScrollFraction: cp.ScrollFraction,
			UpdatedAt:      r.lastSaveAt,
		}
		r.detailRef.hasProgress = true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = cr.SaveComicProgress(ctx, cp)
	cancel()
}

func (a *app) pluginComicStepPage(p *pluginApp, r *pluginComicReaderState, logicalDelta int) {
	if p == nil || r == nil || r.loading || logicalDelta == 0 {
		return
	}
	n := len(r.chapter.Pages)
	if n == 0 {
		return
	}
	step := 1
	if p.comic.readMode == comicReadDual {
		step = 2
	}
	next := r.pageIdx + logicalDelta*step
	if next >= n {
		if r.chapter.NextID != "" {
			a.pluginComicLoadChapter(p, r, r.chapter.NextID, 0)
			return
		}
		a.toast = "已经是最后一页"
		return
	}
	if next < 0 {
		if r.pageIdx > 0 {
			r.pageIdx = 0
			comicWarmPages(p, r.chapter.Pages, r.pageIdx, 3)
			a.pluginComicSaveProgress(p, r)
			return
		}
		if r.chapter.PrevID != "" {
			a.pluginComicLoadChapter(p, r, r.chapter.PrevID, comicStartPageLast)
			return
		}
		a.toast = "已经是第一页"
		return
	}
	r.pageIdx = next
	comicWarmPages(p, r.chapter.Pages, r.pageIdx, 3)
	a.pluginComicSaveProgress(p, r)
}

func (a *app) pluginComicTurnByArrow(p *pluginApp, r *pluginComicReaderState, arrowDir int) {
	// arrowDir: -1 for Left, +1 for Right.
	// In LTR: Right (+1) = next (+1), Left (-1) = prev (-1).
	// In RTL: Left (-1) = next (+1), Right (+1) = prev (-1).
	logical := arrowDir
	if p.comic.readDir == comicDirRTL {
		logical = -arrowDir
	}
	a.pluginComicStepPage(p, r, logical)
}

// comicDualSpreadIndices returns the (leftIdx, rightIdx) page indices for a
// 2-page spread starting at pageIdx. A -1 index means an empty slot.
// In LTR: left = pageIdx, right = pageIdx + 1.
// In RTL: right = pageIdx, left = pageIdx + 1.
func comicDualSpreadIndices(pageIdx, total int, dir comicReadDir) (leftIdx, rightIdx int) {
	if total <= 0 || pageIdx < 0 || pageIdx >= total {
		return -1, -1
	}
	first := pageIdx
	second := -1
	if pageIdx+1 < total {
		second = pageIdx + 1
	}
	if dir == comicDirRTL {
		return second, first
	}
	return first, second
}

func (a *app) comicWheelZoomRow(s *settingsUI) {
	conflict := a.browser.wheelKey == browserWheelCtrl
	note := onOff(conflict, "请先将滚轮切换标签页改为 Alt、Shift 或关闭", "在漫画画布上缩放，放大后拖动查看，Ctrl + 0 还原。macOS 也可用 ⌘")
	s.row("Ctrl + 滚轮缩放漫画", note, func() {
		on := a.comicWheelZoom
		if ui.Switch(s.c.Key("comicWheelZoom"), &on).Label(tl("漫画滚轮缩放开关")).Changed() && !conflict {
			a.comicWheelZoom = on
		}
	})
}

type comicZoom struct {
	pagePct int
	pan     ui.Point
	wheel   float32
	until   time.Time
	shown   comicPose // as last drawn
	from    comicPose // eased from since at
	at      time.Time
}

// comicPose is how the pages are drawn: scaled by z and moved by x, y.
type comicPose struct{ z, x, y float32 }

// comicZoomEase is how long a double click's or a long press's zoom takes.
const comicZoomEase = 220 * time.Millisecond

// ease has the pages move from where they are to the zoom set next.
func (z *comicZoom) ease(now time.Time) { z.from, z.at = z.shown, now }

// reset takes the zoom off, easing on from now.
func (z *comicZoom) reset(now time.Time) {
	*z = comicZoom{shown: z.shown}
	z.ease(now)
}

// pose is where to draw the pages on a canvas w by h, and whether they are
// still moving.
func (z *comicZoom) pose(now time.Time, w, h float32) (p comicPose, moving bool) {
	s := max(1, float32(z.pagePct)/100)
	x, y := w*(s-1)/2, h*(s-1)/2
	z.pan.X, z.pan.Y = min(x, max(-x, z.pan.X)), min(y, max(-y, z.pan.Y))
	p = comicPose{s, z.pan.X, z.pan.Y}
	if t := now.Sub(z.at); t < comicZoomEase && z.from.z > 0 {
		k := ui.EaseOut(float32(t) / float32(comicZoomEase))
		p = comicPose{z.from.z + (p.z-z.from.z)*k, z.from.x + (p.x-z.from.x)*k, z.from.y + (p.y-z.from.y)*k}
		moving = true
	}
	z.shown = p
	return p, moving
}

// comicTapZoomPct is what a double click on a page zooms it to.
const comicTapZoomPct = 200

// comicTapWait is how long after its press a click waits to act, for a
// second press to make it a double click: under the systems' 500 ms, which
// a turned page would seem to lag by.
const comicTapWait = 300 * time.Millisecond

// comicTap is a click on the pages that waits for a second one.
type comicTap struct {
	down   time.Time // the last press
	act    func()    // what the click does, nil for none waiting
	double bool      // the last press was a double click's, its first click not to act
}

// comicHoldWait is how long a press stays still to magnify the page: over
// comicTapWait, so that a slow click still turns one.
const comicHoldWait = 500 * time.Millisecond

// comicHold is a press on the pages, which magnifies them under the pointer
// from comicHoldWait until it lets go (#1436).
type comicHold struct {
	at   time.Time
	x, y float32
	off  bool // it moved first, or drags a page already zoomed
	on   bool
}

// comicHoldInput takes whether the pages are pressed, with the pointer at x, y
// on a canvas w by h, and returns when to look again.
func (r *pluginComicReaderState) comicHoldInput(now time.Time, held bool, x, y, w, h float32) time.Duration {
	hold := &r.hold
	x, y = min(w, max(0, x)), min(h, max(0, y))
	switch {
	case !held:
		if hold.on {
			r.zoom.reset(now)
		}
		*hold = comicHold{}
	case hold.on:
		// The point under the pointer stays the one it would be unzoomed, so
		// that moving over the canvas shows the whole page.
		s := float32(comicTapZoomPct) / 100
		r.zoom.pan = ui.Point{X: (1 - s) * (x - w/2), Y: (1 - s) * (y - h/2)}
	case hold.off:
	case hold.at.IsZero():
		*hold = comicHold{at: now, x: x, y: y, off: r.zoom.pagePct > 100}
		return comicHoldWait
	case math.Hypot(float64(x-hold.x), float64(y-hold.y)) > 6:
		hold.off = true
	case now.Sub(hold.at) >= comicHoldWait:
		hold.on = true
		r.zoom.ease(now)
		r.zoom.zoomTo(comicTapZoomPct, x, y, w, h)
	default:
		return comicHoldWait - now.Sub(hold.at)
	}
	return 0
}

// comicWheelTurn turns a page with the wheel alone; with a key held it zooms
// or switches tabs. A wheel spun, or a swipe, does not run through a chapter.
func (a *app) comicWheelTurn(p *pluginApp, r *pluginComicReaderState, ev ui.InputEvent) bool {
	if ev.Kind != ui.InputScroll || ev.Mods != 0 || ev.DY == 0 {
		return false
	}
	z := &r.zoom
	if ev.Momentum || r.hold.on || ev.Time.Sub(r.turned) < onOff(ev.Precise, 400*time.Millisecond, 150*time.Millisecond) {
		z.wheel = 0
		return true
	}
	if ev.Precise {
		if z.wheel += ev.DY; math.Abs(float64(z.wheel)) < wheelZoomNotch {
			return true
		}
	}
	z.wheel, r.turned = 0, ev.Time
	a.pluginComicStepPage(p, r, onOff(ev.DY > 0, 1, -1))
	return true
}

// zoomTo zooms the pages, on a canvas w by h, to pct, keeping the point at
// x, y in place.
func (z *comicZoom) zoomTo(pct int, x, y, w, h float32) {
	ratio := float32(pct) / float32(max(100, z.pagePct))
	z.pagePct = pct
	z.pan.X = ratio*z.pan.X + (1-ratio)*(x-w/2)
	z.pan.Y = ratio*z.pan.Y + (1-ratio)*(y-h/2)
}

// comicTapInput zooms the pages in at a double click, or back out.
func (r *pluginComicReaderState) comicTapInput(w, h float32) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputPointerDown || ev.Button != 0 {
			return false
		}
		// The system counts on through slower clicks, each of which acted.
		quick, third := ev.Clicks > 1 && ev.Time.Sub(r.tap.down) < comicTapWait, r.tap.double
		r.tap.down, r.tap.double = ev.Time, quick
		if !quick {
			return false
		}
		r.tap.act = nil
		if !third {
			if r.zoom.pagePct > 100 {
				r.zoom.reset(ev.Time)
			} else {
				r.zoom.ease(ev.Time)
				r.zoom.zoomTo(comicTapZoomPct, ev.X, ev.Y, w, h)
			}
			r.zoom.until = ev.Time.Add(wheelZoomBadgeTime)
		}
		return true
	}
}

func (a *app) comicZoomInput(r *pluginComicReaderState, mode comicReadMode, w, h float32) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll || !browserWheelCtrl.held(ev.Mods) {
			return false
		}
		if ev.Momentum || ev.DY == 0 {
			return true
		}
		z := &r.zoom
		dy := ev.DY
		if ev.Precise {
			z.wheel += dy
			if math.Abs(float64(z.wheel)) < wheelZoomNotch {
				return true
			}
			dy, z.wheel = z.wheel, 0
		}
		d := onOff(dy < 0, 1, -1)
		if mode == comicReadWebtoon {
			a.setComicWebtoonWidthPct(a.comicWebtoonWidthPctValue() + d*comicWebtoonWidthStepPct)
		} else {
			old := max(100, z.pagePct)
			z.zoomTo(min(400, max(100, old+d*25)), ev.X, ev.Y, w, h)
		}
		z.until = ev.Time.Add(wheelZoomBadgeTime)
		return true
	}
}

func (a *app) pluginComicReaderView(c *ui.Context, p *pluginApp, pg *pluginPage) {
	if pg == nil || pg.comicReader == nil {
		return
	}
	r := pg.comicReader
	prefix := "pl-" + p.id + "-comic-reader"
	winW, winH := a.roomSize(c)
	if full := a.fullScreen(); full != r.full {
		r.full, r.hud, r.barUntil = full, hgStageHUD{}, time.Time{}
	}

	// Keyboard shortcuts when no modal or text input is focused.
	if !a.pluginModalOpen() && !a.settingsOpen && !c.FocusTakesText() {
		mode := p.comic.readMode
		if c.Shortcut(0, ui.KeyBackspace) && !c.ShortcutRepeated() {
			a.pluginPopFor(p) // the comic's page, which every reader opens from
			return
		}
		full := a.bound(actFullscreen).combos
		if f11 := (keyCombo{0, ui.KeyF11}); !a.comboBoundIn(f11, scopePlayer) {
			full = append(slices.Clone(full), f11)
		}
		for _, k := range full {
			if c.Shortcut(k.mods, k.key) && !c.ShortcutRepeated() {
				a.comicToggleFullScreen()
			}
		}
		if (a.comicWheelZoom || mode != comicReadWebtoon && r.zoom.pagePct > 100) && !r.tocOpen && (c.Shortcut(ui.Ctrl, ui.Key0) || c.Shortcut(ui.Cmd, ui.Key0)) {
			r.zoom = comicZoom{until: c.Now().Add(wheelZoomBadgeTime)}
			if mode == comicReadWebtoon {
				a.setComicWebtoonWidthPct(comicWebtoonWidthDefaultPct)
			}
		}
		if c.Shortcut(0, ui.KeyBracketLeft) && r.chapter.PrevID != "" && !r.loading {
			a.pluginComicLoadChapter(p, r, r.chapter.PrevID, 0)
		}
		if c.Shortcut(0, ui.KeyBracketRight) && r.chapter.NextID != "" && !r.loading {
			a.pluginComicLoadChapter(p, r, r.chapter.NextID, 0)
		}
		if mode == comicReadWebtoon {
			scrollStep := max(float32(240), winH*0.72)
			if c.Shortcut(0, ui.KeySpace) || c.Shortcut(0, ui.KeyDown) {
				r.scroll.ScrollTo(0, min(r.scroll.MaxY, r.scroll.Y+scrollStep), ui.Smooth)
			}
			if c.Shortcut(0, ui.KeyUp) {
				r.scroll.ScrollTo(0, max(0, r.scroll.Y-scrollStep), ui.Smooth)
			}
		} else {
			if c.Shortcut(0, ui.KeyLeft) {
				a.pluginComicTurnByArrow(p, r, -1)
			}
			if c.Shortcut(0, ui.KeyRight) {
				a.pluginComicTurnByArrow(p, r, 1)
			}
			if c.Shortcut(0, ui.KeySpace) || c.Shortcut(0, ui.KeyDown) {
				a.pluginComicStepPage(p, r, 1)
			}
			if c.Shortcut(0, ui.KeyUp) {
				a.pluginComicStepPage(p, r, -1)
			}
		}
	}

	readerBg := ui.Hex("#0d0f14")
	root := ui.Box(c.Key(prefix + "-root")).Fill().Background(readerBg)
	showBar, showPointer := r.toolbarVisible, true
	px, py, over := root.PointerPosition()
	if r.full {
		// Only the top edge brings the toolbar up: moving over the pages, as to
		// turn one, does not cover them (#1436).
		r.barOver = over && py < onOff[float32](r.barOver, comicToolbarH, comicBarEdge)
		showBar = r.barOver || r.tocOpen || r.widthMenuOpen || len(r.chapter.Pages) == 0
		if left := r.barUntil.Sub(c.Now()); left > 0 {
			showBar = true
			c.After(left)
		}
		var hideIn time.Duration
		if showPointer, hideIn = r.hud.want(c.Now(), px, py, over, showBar); hideIn > 0 {
			c.After(hideIn)
		}
		if !showPointer {
			root.Cursor(ui.CursorNone)
		}
	}
	root.Children(func() {
		// Main reading canvas.
		switch {
		case r.loading && len(r.chapter.Pages) == 0:
			ui.Column(c).Fill().Center().Gap(10).Children(func() {
				ui.Text(c, tl("正在加载漫画章节…")).FontSize(14).TextColor(ui.RGBA(255, 255, 255, 0.78))
			})
		case r.err != "" && len(r.chapter.Pages) == 0:
			ui.Column(c).Fill().Center().Padding(0, 32).Children(func() {
				a.pluginErrorBanner(c, prefix, r.err, func() {
					a.pluginComicLoadChapter(p, r, r.chapter.ChapterID, r.pendingPage)
				})
			})
		case len(r.chapter.Pages) == 0:
			ui.Column(c).Fill().Center().Children(func() {
				ui.Text(c, tl("本话暂无可显示的图片")).FontSize(14).TextColor(ui.RGBA(255, 255, 255, 0.72))
			})
		default:
			mode := p.comic.readMode
			canvas := ui.Box(c.Key(prefix + "-canvas")).Fill().Clip()
			if !r.tocOpen {
				wheel, tap := a.comicZoomInput(r, mode, winW, winH), r.comicTapInput(winW, winH)
				canvas.HandleInput(func(ev ui.InputEvent) bool {
					return a.comicWheelZoom && wheel(ev) || mode != comicReadWebtoon && (tap(ev) || a.comicWheelTurn(p, r, ev))
				})
			}
			canvas.Children(func() {
				if mode == comicReadWebtoon {
					a.pluginComicWebtoonCanvas(c, p, r, prefix, winW, winH)
					return
				}
				if c.Preferences().ReduceMotion {
					r.zoom.at = time.Time{}
				}
				pose, moving := r.zoom.pose(c.Now(), winW, winH)
				if moving {
					c.Invalidate()
				}
				ui.Box(c.Key(prefix+"-spread")).Fill().Scale(pose.z, pose.z).Translate(pose.x, pose.y).Children(func() {
					if mode == comicReadDual {
						a.pluginComicDualCanvas(c, p, r, prefix, winW, winH)
					} else {
						a.pluginComicSingleCanvas(c, p, r, prefix, winW, winH)
					}
				})
				held := a.pluginComicClickZones(c, p, r, prefix+"-zones", showBar, showPointer)
				if wait := r.comicHoldInput(c.Now(), held, px, py, winW, winH); wait > 0 {
					c.After(wait)
				} else if !r.zoom.at.Before(c.Now()) { // it began just now
					c.Invalidate()
				}
			})
			if left := r.zoom.until.Sub(c.Now()); left > 0 {
				c.After(left)
				pct := onOff(mode == comicReadWebtoon, a.comicWebtoonWidthPctValue(), max(100, r.zoom.pagePct))
				ui.Row(c.Key(prefix+"-zoom")).Absolute().Top(68).Right(18).ZIndex(35).Padding(6, 12).Radius(16).
					Background(ui.RGBA(15, 17, 24, 0.8)).PassThrough().Children(func() {
					rawText(c, fmt.Sprintf("%d%%", pct)).FontSize(14).TextColor(white).PassThrough()
				})
			}
		}

		// Floating / collapsible reader toolbar.
		counter := comicPageCounterText(r.pageIdx, len(r.chapter.Pages))
		if showBar {
			a.pluginComicToolbar(c, p, r, prefix)
			if r.widthMenuOpen && p.comic.readMode == comicReadWebtoon {
				a.pluginComicWidthPopover(c, p, r, prefix, winW)
			}
		} else if !r.full {
			r.widthMenuOpen = false
			pill := ui.ButtonBase(c.Key(prefix+"-show-tb")).Absolute().Top(12).Right(16+a.comicCaptionRight(c)).ZIndex(40).
				Height(32).PaddingX(12).Gap(6).Radius(16).AlignItems(ui.Center).FocusRing(false).
				Label(tl("显示工具栏")).Background(ui.RGBA(15, 17, 24, 0.82)).
				Border(1, ui.RGBA(255, 255, 255, 0.14))
			pill.Children(func() {
				if counter != "" {
					rawText(c, counter).FontSize(12).FontWeight(boldWeight(600)).FontFeatures(digitFeatures(c)).TextColor(white).SingleLine()
				}
				ui.Text(c, tl("工具栏")).FontSize(12).TextColor(ui.RGBA(255, 255, 255, 0.82)).SingleLine()
			})
			if pill.Clicked() {
				r.toolbarVisible = true
			}
		}

		// Corner live page-counter HUD ("12/34"), hidden when loading/empty or TOC covers it (#1300).
		if counter != "" && !r.tocOpen {
			ui.Row(c.Key(prefix+"-page-hud")).Absolute().Bottom(16).Right(18).ZIndex(35).
				Height(26).PaddingX(10).Radius(13).AlignItems(ui.Center).PassThrough().
				Background(ui.RGBA(15, 17, 24, 0.78)).Border(1, ui.RGBA(255, 255, 255, 0.14)).Children(func() {
				rawText(c, counter).FontSize(12).FontWeight(boldWeight(600)).FontFeatures(digitFeatures(c)).
					TextColor(ui.RGBA(255, 255, 255, 0.92)).SingleLine()
			})
		}

		// Chapter TOC drawer overlay.
		if r.tocOpen {
			a.pluginComicTOCDrawer(c, p, r, prefix, winH)
		}
	})
}

func (a *app) pluginComicWebtoonCanvas(c *ui.Context, p *pluginApp, r *pluginComicReaderState, prefix string, winW, winH float32) {
	pages := r.chapter.Pages
	if len(r.pageHeights) != len(pages) {
		r.pageHeights = make([]float32, len(pages))
	}
	colW := comicWebtoonColumnWidth(winW, a.comicWebtoonWidthPctValue())
	topPad := r.barRoom(62)
	prevHeaderH := onOff(r.chapter.PrevID != "", comicWebtoonPrevRowHeightPx, 0)
	topOffset := topPad + prevHeaderH

	// Keep the user near the same panel when adjusting reading width/margins.
	if r.lastColW > 0 && colW > 0 && math.Abs(float64(colW-r.lastColW)) > 1 && r.jumpToPage < 0 {
		ratio := colW / r.lastColW
		for i := range r.pageHeights {
			r.pageHeights[i] *= ratio
		}
		if r.scroll.MaxY > 0 {
			r.scroll.MaxY *= ratio
		}
		if r.scroll.Y > 0 {
			scaledY := max(0, (r.scroll.Y-topOffset)*ratio+topOffset)
			r.scroll.Y = scaledY
		}
	}
	r.lastColW = colW

	// Apply deferred page jump on initial chapter resume.
	if r.jumpToPage > 0 && r.jumpToPage < len(r.pageHeights) {
		if y, ready := comicWebtoonPageOffsetY(r.pageHeights, r.jumpToPage, topOffset); ready {
			r.scroll.ScrollTo(0, y, ui.Animation{})
			r.jumpToPage = -1
		}
	}

	// Track visible page index from current scroll Y.
	if visIdx := comicWebtoonVisiblePageIndex(r.pageHeights, r.scroll.Y, r.scroll.MaxY, winH, topOffset, colW*1.4); visIdx >= 0 && visIdx != r.pageIdx {
		r.pageIdx = visIdx
		if r.lastSavedChapter != r.chapter.ChapterID || r.lastSavedPage != visIdx {
			if time.Since(r.lastSaveAt) >= 1200*time.Millisecond {
				a.pluginComicSaveProgress(p, r)
			}
		}
	}

	comicWarmPages(p, pages, r.pageIdx, 3)

	ui.Scroll(c.Key(prefix+"-webtoon:"+r.chapter.ChapterID)).Fill().Padding(topPad, 0, 32, 0).Gap(0).
		AlignItems(ui.Center).TrackScroll(&r.scroll).Children(func() {
		if r.chapter.PrevID != "" {
			ui.Row(c.Key(prefix+"-wt-prev-wrap")).Width(colW).Padding(16, 16).Justify(ui.Center).Children(func() {
				btn := ui.ButtonBase(c.Key(prefix+"-wt-prev")).Height(38).PaddingX(20).Radius(10).Center().
					FocusRing(false).Label(tl("载入上一话")).
					Background(ui.RGBA(255, 255, 255, 0.08)).Border(1, ui.RGBA(255, 255, 255, 0.16))
				btn.Children(func() {
					ui.Text(c, tl("载入上一话")).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
				})
				if btn.Clicked() {
					a.pluginComicLoadChapter(p, r, r.chapter.PrevID, 0)
				}
			})
		}

		// Zero-gap vertical webtoon strip column.
		ui.Column(c.Key(prefix + "-wt-col")).Width(colW).Gap(0).Children(func() {
			for i, pg := range pages {
				var bmp *ui.Bitmap
				if p.img != nil && pg.URL != "" {
					bmp = p.img.getReadable(pg.URL)
				}
				sliceH := colW * 1.4
				if bmp != nil {
					if bw, bh := bmp.Size(); bw > 0 && bh > 0 {
						sliceH = colW * float32(bh) / float32(bw)
					}
				} else if pg.Width > 0 && pg.Height > 0 {
					sliceH = colW * float32(pg.Height) / float32(pg.Width)
				}
				r.pageHeights[i] = sliceH

				slot := ui.Box(c.Key(fmt.Sprintf("%s-wt-p:%d", prefix, i))).Width(colW).Height(sliceH).
					Center().Background(ui.Hex("#141720"))
				slot.Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Contain)
					} else if key := "@read:" + pg.URL; p.img.failedAt(key) {
						btn := ui.ButtonBase(c.Key("retry")).Absolute().Top(0).Left(0).Right(0).Bottom(0).FocusRing(false).Label(tl("重试"))
						btn.Children(func() { pictureFailed(c, p.img, key, ui.RGBA(255, 255, 255, 0.55)) })
						if btn.Clicked() {
							retryPicture(p.img, key)
						}
					} else {
						rawText(c, fmt.Sprintf("P%d", i+1)).FontSize(13).TextColor(ui.RGBA(255, 255, 255, 0.45))
					}
				})
			}
		})

		// End-of-chapter navigation banner.
		ui.Row(c.Key(prefix+"-wt-next-wrap")).Width(colW).Padding(24, 16, 40, 16).Gap(12).Justify(ui.Center).Children(func() {
			if r.chapter.PrevID != "" {
				prevBtn := ui.ButtonBase(c.Key(prefix+"-wt-end-prev")).Height(40).PaddingX(18).Radius(10).Center().
					FocusRing(false).Label(tl("上一话")).
					Background(ui.RGBA(255, 255, 255, 0.08)).Border(1, ui.RGBA(255, 255, 255, 0.16))
				prevBtn.Children(func() {
					ui.Text(c, tl("上一话")).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
				})
				if prevBtn.Clicked() {
					a.pluginComicLoadChapter(p, r, r.chapter.PrevID, 0)
				}
			}
			if r.chapter.NextID != "" {
				nextBtn := ui.ButtonBase(c.Key(prefix + "-wt-end-next")).Height(40).PaddingX(24).Radius(10).Center().
					FocusRing(false).Label(tl("继续阅读下一话")).Background(pal.accent)
				nextBtn.Children(func() {
					ui.Text(c, tl("继续阅读下一话")).FontSize(14).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
				})
				if nextBtn.Clicked() {
					a.pluginComicLoadChapter(p, r, r.chapter.NextID, 0)
				}
			} else {
				ui.Text(c, tl("已是最新一话")).FontSize(13.5).TextColor(ui.RGBA(255, 255, 255, 0.6))
			}
		})
	})
}

func (a *app) pluginComicSingleCanvas(c *ui.Context, p *pluginApp, r *pluginComicReaderState, prefix string, winW, winH float32) {
	pages := r.chapter.Pages
	idx := max(0, min(len(pages)-1, r.pageIdx))
	r.pageIdx = idx
	comicWarmPages(p, pages, idx, 3)

	topPad, side, bottom := r.barRoom(56), onOff(r.full, float32(0), 16), onOff(r.full, float32(0), 12)
	stageH := max(200, winH-topPad)
	stage := ui.Box(c.Key(prefix+"-single-stage")).Fill().Padding(topPad, side, bottom, side).Center()
	stage.Children(func() {
		a.pluginComicPageFrame(c, p, fmt.Sprintf("%s-single:%d", prefix, idx), pages[idx], winW-2*side, stageH-bottom)
	})
}

func (a *app) pluginComicDualCanvas(c *ui.Context, p *pluginApp, r *pluginComicReaderState, prefix string, winW, winH float32) {
	pages := r.chapter.Pages
	idx := max(0, min(len(pages)-1, r.pageIdx))
	r.pageIdx = idx
	comicWarmPages(p, pages, idx, 4)

	leftIdx, rightIdx := comicDualSpreadIndices(idx, len(pages), p.comic.readDir)
	topPad, side, bottom := r.barRoom(56), onOff(r.full, float32(0), 16), onOff(r.full, float32(0), 12)
	stageH := max(200, winH-topPad-bottom)
	halfW := max(160, (winW-2*side-4)/2)

	stage := ui.Box(c.Key(prefix+"-dual-stage")).Fill().Padding(topPad, side, bottom, side).Center()
	stage.Children(func() {
		ui.Row(c.Key(prefix + "-dual-row")).Fill().Gap(4).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			// The pages meet in the middle, as a drawing across both does.
			ui.Row(c.Key(prefix + "-dual-left")).Width(halfW).Height(stageH).AlignItems(ui.Center).Justify(ui.End).Children(func() {
				if leftIdx >= 0 && leftIdx < len(pages) {
					a.pluginComicPageFrame(c, p, fmt.Sprintf("%s-dual-l:%d", prefix, leftIdx), pages[leftIdx], halfW, stageH)
				}
			})
			ui.Row(c.Key(prefix + "-dual-right")).Width(halfW).Height(stageH).AlignItems(ui.Center).Children(func() {
				if rightIdx >= 0 && rightIdx < len(pages) {
					a.pluginComicPageFrame(c, p, fmt.Sprintf("%s-dual-r:%d", prefix, rightIdx), pages[rightIdx], halfW, stageH)
				}
			})
		})
	})
}

func (a *app) pluginComicPageFrame(c *ui.Context, p *pluginApp, key string, pg plugin.ComicPage, maxW, maxH float32) {
	var bmp *ui.Bitmap
	if p.img != nil && pg.URL != "" {
		bmp = p.img.getReadable(pg.URL)
	}
	if bmp != nil {
		if bw, bh := bmp.Size(); bw > 0 && bh > 0 {
			fit := min(maxW/float32(bw), maxH/float32(bh))
			maxW, maxH = float32(bw)*fit, float32(bh)*fit
		}
		ui.Image(c, bmp).Width(maxW).Height(maxH).Fit(ui.Contain)
		return
	}
	ui.Text(c, tl(onOff(p.img.gaveUp("@read:"+pg.URL), "图片加载失败，点击重试", "图片载入中…"))).FontSize(13).TextColor(ui.RGBA(255, 255, 255, 0.6))
}

// pluginComicClickZones turn the page at the left and right thirds and take
// the toolbar away or bring it back, showBar now, in the middle, where a page
// that failed is asked for again instead. It reports whether one is pressed.
func (a *app) pluginComicClickZones(c *ui.Context, p *pluginApp, r *pluginComicReaderState, keyPrefix string, showBar, showPointer bool) (held bool) {
	zone := func(key, label string, act func()) {
		btn := ui.ButtonBase(c.Key(keyPrefix + key)).Grow(1).FillHeight().FocusRing(false).Label(tl(label))
		if !showPointer {
			btn.Cursor(ui.CursorNone)
		}
		held = held || btn.Pressed()
		if r.zoom.pagePct > 100 {
			if dx, dy, ok := btn.Dragged(); ok && (dx != 0 || dy != 0) {
				r.zoom.pan.X += dx
				r.zoom.pan.Y += dy
				c.Invalidate()
			}
			if _, _, dragged := btn.DragEnded(); dragged {
				return
			}
		}
		if btn.Clicked() && !r.hold.on && !(r.tap.double && c.Now().Sub(r.tap.down) < comicTapWait) {
			if r.tap.act != nil { // the click before, elsewhere
				r.tap.act()
			}
			r.tap.act = act
		}
	}
	ui.Row(c.Key(keyPrefix)).Absolute().Top(onOff(r.full, float32(0), 56)).Left(0).Right(0).Bottom(0).Children(func() {
		zone("-left", "向左翻页", func() { a.pluginComicTurnByArrow(p, r, -1) })
		zone("-mid", "切换工具栏", func() {
			if r.retryPages(p) {
				return
			}
			if !r.full {
				r.toolbarVisible = !r.toolbarVisible
			} else if showBar {
				r.barUntil = time.Time{}
			} else {
				r.barUntil = c.Now().Add(controlsHideAfter)
			}
		})
		zone("-right", "向右翻页", func() { a.pluginComicTurnByArrow(p, r, 1) })
	})
	if act := r.tap.act; act != nil {
		if left := r.tap.down.Add(comicTapWait).Sub(c.Now()); left > 0 {
			c.After(left)
			return held
		}
		r.tap.act = nil
		act()
		c.Invalidate()
	}
	return held
}

// retryPages asks again for the pages showing that failed, and reports whether
// any had.
func (r *pluginComicReaderState) retryPages(p *pluginApp) bool {
	shown := []int{r.pageIdx}
	if p.comic.readMode == comicReadDual {
		left, right := comicDualSpreadIndices(r.pageIdx, len(r.chapter.Pages), p.comic.readDir)
		shown = []int{left, right}
	}
	retried := false
	for _, i := range shown {
		if i >= 0 && i < len(r.chapter.Pages) && retryPicture(p.img, "@read:"+r.chapter.Pages[i].URL) {
			retried = true
		}
	}
	return retried
}

// comicToolbarH is the height of the reader's toolbar.
const comicToolbarH = 54

// comicBarEdge is how near the top of a full screen brings the toolbar up.
const comicBarEdge = 12

// comicCaptionRight is what the window's own buttons, Windows' minimize,
// maximize and close, take at the right of the reader's top.
func (a *app) comicCaptionRight(c *ui.Context) float32 {
	if a.fullScreen() || a.splitHorizontal() {
		return 0
	}
	return c.TitleBar().Right
}

func (a *app) pluginComicToolbar(c *ui.Context, p *pluginApp, r *pluginComicReaderState, prefix string) {
	ui.Row(c.Key(prefix+"-toolbar")).Absolute().Top(0).Left(0).Right(0).Height(comicToolbarH).ZIndex(45).
		Padding(0, 14+a.comicCaptionRight(c), 0, brandBarLeft()).Gap(8).AlignItems(ui.Center).
		Background(ui.RGBA(15, 17, 24, 0.9)).Border(1, ui.RGBA(255, 255, 255, 0.08)).Children(func() {
		if iconButton(c.Key(prefix+"-tb-back"), iconBack, 18, white, "返回").Clicked() {
			a.pluginPopFor(p)
			return
		}

		// Title + Chapter + page counter.
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			title := pluginFirstNonEmpty(r.bookTitle, r.chapter.BookTitle, r.bookID)
			rawText(c, title).FontSize(14).FontWeight(boldWeight(700)).TextColor(white).SingleLine().Shrink(1).MinWidth(0).MaxWidth(200)
			if r.chapter.Title != "" {
				rawText(c, r.chapter.Title).FontSize(12.5).TextColor(ui.RGBA(255, 255, 255, 0.72)).SingleLine().Shrink(1).MinWidth(0).MaxWidth(180)
			}
			if counter := comicPageCounterText(r.pageIdx, len(r.chapter.Pages)); counter != "" {
				ui.Row(c).Height(22).PaddingX(8).Radius(11).AlignItems(ui.Center).
					Background(ui.RGBA(255, 255, 255, 0.12)).Children(func() {
					rawText(c, counter).FontSize(11.5).FontWeight(boldWeight(600)).FontFeatures(digitFeatures(c)).TextColor(white).SingleLine()
				})
			}
		})

		// Reading mode pills: 条漫 / 单页 / 双页.
		for _, opt := range []struct {
			mode  comicReadMode
			label string
		}{
			{comicReadWebtoon, "条漫"},
			{comicReadSingle, "单页"},
			{comicReadDual, "双页"},
		} {
			o := opt
			on := p.comic.readMode == o.mode
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-mode:%d", prefix, o.mode))).Height(28).PaddingX(10).Radius(14).
				Center().FocusRing(false).Label(tl(o.label)).
				Background(onOff(on, pal.accent, ui.RGBA(255, 255, 255, 0.08)))
			btn.Children(func() {
				ui.Text(c, tl(o.label)).FontSize(12).FontWeight(boldWeight(onOff(on, 600, 500))).TextColor(white).SingleLine()
			})
			if btn.Clicked() {
				p.comic.readMode = o.mode
				if o.mode != comicReadWebtoon {
					r.widthMenuOpen = false
				}
			}
		}

		// Webtoon reading width / margin control button (#1300).
		if p.comic.readMode == comicReadWebtoon {
			widthPct := a.comicWebtoonWidthPctValue()
			wBtn := ui.ButtonBase(c.Key(prefix+"-width-btn")).Height(28).PaddingX(10).Radius(14).Center().
				FocusRing(false).Label(tl("条漫宽度")).
				Background(onOff(r.widthMenuOpen, pal.accent, ui.RGBA(255, 255, 255, 0.08))).
				Border(1, onOff(r.widthMenuOpen, pal.accent, ui.RGBA(255, 255, 255, 0.16)))
			wBtn.Children(func() {
				ui.Text(c, tl(fmt.Sprintf("宽度 %d%%", widthPct))).FontSize(12).FontWeight(boldWeight(600)).FontFeatures(digitFeatures(c)).TextColor(white).SingleLine()
			})
			if wBtn.Clicked() {
				r.widthMenuOpen = !r.widthMenuOpen
				if r.widthMenuOpen {
					r.tocOpen = false
				}
			}
		}

		// Direction toggle: 左开 / 右开.
		dirLbl := onOff(p.comic.readDir == comicDirRTL, "右开", "左开")
		dirBtn := ui.ButtonBase(c.Key(prefix+"-dir")).Height(28).PaddingX(10).Radius(14).Center().
			FocusRing(false).Label(tl(dirLbl)).
			Background(onOff(p.comic.readDir == comicDirRTL, pal.accent.Alpha(0.32), ui.RGBA(255, 255, 255, 0.08))).
			Border(1, ui.RGBA(255, 255, 255, 0.16))
		dirBtn.Children(func() {
			ui.Text(c, tl(dirLbl)).FontSize(12).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
		})
		if dirBtn.Clicked() {
			if p.comic.readDir == comicDirRTL {
				p.comic.readDir = comicDirLTR
			} else {
				p.comic.readDir = comicDirRTL
			}
		}

		// Prev / Next chapter buttons.
		prevBtn := ui.ButtonBase(c.Key(prefix + "-tb-prev")).Height(28).PaddingX(10).Radius(8).Center().
			FocusRing(false).Label(tl("上一话")).Disabled(r.chapter.PrevID == "" || r.loading).
			Background(ui.RGBA(255, 255, 255, 0.08))
		prevBtn.Children(func() {
			ui.Text(c, tl("上一话")).FontSize(12).TextColor(onOff(r.chapter.PrevID == "", ui.RGBA(255, 255, 255, 0.35), white)).SingleLine()
		})
		if prevBtn.Clicked() && r.chapter.PrevID != "" {
			a.pluginComicLoadChapter(p, r, r.chapter.PrevID, 0)
		}

		nextBtn := ui.ButtonBase(c.Key(prefix + "-tb-next")).Height(28).PaddingX(10).Radius(8).Center().
			FocusRing(false).Label(tl("下一话")).Disabled(r.chapter.NextID == "" || r.loading).
			Background(ui.RGBA(255, 255, 255, 0.08))
		nextBtn.Children(func() {
			ui.Text(c, tl("下一话")).FontSize(12).TextColor(onOff(r.chapter.NextID == "", ui.RGBA(255, 255, 255, 0.35), white)).SingleLine()
		})
		if nextBtn.Clicked() && r.chapter.NextID != "" {
			a.pluginComicLoadChapter(p, r, r.chapter.NextID, 0)
		}

		// TOC drawer toggle.
		tocBtn := ui.ButtonBase(c.Key(prefix + "-tb-toc")).Height(28).PaddingX(10).Radius(8).Center().
			FocusRing(false).Label(tl("目录")).
			Background(onOff(r.tocOpen, pal.accent, ui.RGBA(255, 255, 255, 0.08)))
		tocBtn.Children(func() {
			ui.Text(c, tl("目录")).FontSize(12).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
		})
		if tocBtn.Clicked() {
			r.tocOpen = !r.tocOpen
			if r.tocOpen {
				r.widthMenuOpen = false
			}
		}

		full := iconButton(c.Key(prefix+"-tb-full"), onOff(r.full, iconShrink, iconExpand), 16, white, onOff(r.full, "退出全屏", "全屏"))
		a.keyBadge(c, full, actFullscreen)
		if full.Clicked() {
			a.comicToggleFullScreen()
		}

		if r.full { // it hides by itself
			return
		}
		// Hide toolbar button.
		hideBtn := ui.ButtonBase(c.Key(prefix + "-tb-hide")).Height(28).PaddingX(8).Radius(8).Center().
			FocusRing(false).Label(tl("收起工具栏")).Background(ui.RGBA(255, 255, 255, 0.08))
		hideBtn.Children(func() {
			ui.Text(c, tl("收起")).FontSize(12).TextColor(ui.RGBA(255, 255, 255, 0.78)).SingleLine()
		})
		if hideBtn.Clicked() {
			r.toolbarVisible = false
			r.widthMenuOpen = false
		}
	})
}

func (a *app) pluginComicWidthPopover(c *ui.Context, _ *pluginApp, r *pluginComicReaderState, prefix string, _ float32) {
	widthPct := a.comicWebtoonWidthPctValue()
	sideMarginPct := (100 - widthPct) / 2

	ui.Column(c.Key(prefix+"-width-pop")).Absolute().Top(58).Right(16).Width(286).ZIndex(48).
		Padding(12, 14).Gap(10).Radius(12).Background(ui.Hex("#161922")).
		Border(1, ui.RGBA(255, 255, 255, 0.14)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, tl("条漫排版宽度")).FontSize(13).FontWeight(boldWeight(700)).TextColor(white).Grow(1).SingleLine()
			ui.Text(c, tl(fmt.Sprintf("留白 %d%%", sideMarginPct))).FontSize(11.5).FontFeatures(digitFeatures(c)).
				TextColor(ui.RGBA(255, 255, 255, 0.65)).SingleLine()
			if widthPct != comicWebtoonWidthDefaultPct {
				resetBtn := ui.ButtonBase(c.Key(prefix + "-width-reset")).Height(22).PaddingX(7).Radius(6).Center().
					FocusRing(false).Label(tl("重置")).Background(ui.RGBA(255, 255, 255, 0.1))
				resetBtn.Children(func() {
					ui.Text(c, tl("重置")).FontSize(11).TextColor(ui.RGBA(255, 255, 255, 0.85)).SingleLine()
				})
				if resetBtn.Clicked() {
					a.setComicWebtoonWidthPct(comicWebtoonWidthDefaultPct)
				}
			}
		})

		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			decBtn := ui.ButtonBase(c.Key(prefix+"-width-dec")).Size(28, 28).Radius(7).Center().
				FocusRing(false).Label(tl("收窄条漫宽度")).Disabled(widthPct <= comicWebtoonWidthMinPct).
				Background(ui.RGBA(255, 255, 255, 0.1))
			decBtn.Children(func() {
				rawText(c, "−").FontSize(15).FontWeight(boldWeight(700)).
					TextColor(onOff(widthPct <= comicWebtoonWidthMinPct, ui.RGBA(255, 255, 255, 0.3), white))
			})
			if decBtn.Clicked() {
				a.setComicWebtoonWidthPct(widthPct - comicWebtoonWidthStepPct)
			}

			v := float64(widthPct)
			if ui.Slider(c.Key(prefix+"-width-slider"), &v, comicWebtoonWidthMinPct, comicWebtoonWidthMaxPct).
				Step(comicWebtoonWidthStepPct).Grow(1).Label(tl("条漫阅读宽度滑块")).Changed() {
				a.setComicWebtoonWidthPct(int(math.Round(v)))
			}

			incBtn := ui.ButtonBase(c.Key(prefix+"-width-inc")).Size(28, 28).Radius(7).Center().
				FocusRing(false).Label(tl("加宽条漫宽度")).Disabled(widthPct >= comicWebtoonWidthMaxPct).
				Background(ui.RGBA(255, 255, 255, 0.1))
			incBtn.Children(func() {
				rawText(c, "+").FontSize(15).FontWeight(boldWeight(700)).
					TextColor(onOff(widthPct >= comicWebtoonWidthMaxPct, ui.RGBA(255, 255, 255, 0.3), white))
			})
			if incBtn.Clicked() {
				a.setComicWebtoonWidthPct(widthPct + comicWebtoonWidthStepPct)
			}

			rawText(c, fmt.Sprintf("%d%%", widthPct)).FontSize(12).FontWeight(boldWeight(600)).FontFeatures(digitFeatures(c)).
				TextColor(white).Width(38).SingleLine()
		})

		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			for _, preset := range comicWebtoonWidthPresets {
				pct := preset
				on := widthPct == pct
				lbl := fmt.Sprintf("%d%%", pct)
				btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-width-preset:%d", prefix, pct))).
					Grow(1).Height(26).Radius(7).Center().FocusRing(false).Label(rawStr(lbl)).
					Background(onOff(on, pal.accent, ui.RGBA(255, 255, 255, 0.08))).
					Border(1, onOff(on, pal.accent, ui.RGBA(255, 255, 255, 0.14)))
				btn.Children(func() {
					rawText(c, lbl).FontSize(11.5).FontWeight(boldWeight(onOff(on, 700, 500))).FontFeatures(digitFeatures(c)).
						TextColor(white).SingleLine()
				})
				if btn.Clicked() {
					a.setComicWebtoonWidthPct(pct)
				}
			}
		})
	})
}

func (a *app) pluginComicTOCDrawer(c *ui.Context, p *pluginApp, r *pluginComicReaderState, prefix string, winH float32) {
	// Backdrop click dismisses drawer.
	back := ui.ButtonBase(c.Key(prefix + "-toc-back")).Absolute().Top(54).Left(0).Right(0).Bottom(0).ZIndex(50).
		FocusRing(false).Label(tl("关闭目录")).Background(ui.RGBA(0, 0, 0, 0.45))
	if back.Clicked() {
		r.tocOpen = false
	}

	ui.Column(c.Key(prefix+"-toc-drawer")).Absolute().Top(54).Right(0).Bottom(0).Width(300).ZIndex(55).
		Padding(14, 14).Gap(10).Background(ui.Hex("#161922")).
		Border(1, ui.RGBA(255, 255, 255, 0.1)).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("章节目录")).FontSize(15).FontWeight(boldWeight(700)).TextColor(white).Grow(1)
			if iconButton(c.Key(prefix+"-toc-close"), iconClose, 14, ui.RGBA(255, 255, 255, 0.7), "关闭").Clicked() {
				r.tocOpen = false
			}
		})

		ui.Scroll(c.Key(prefix + "-toc-scroll")).Grow(1).MinHeight(0).MaxHeight(max(200, winH-110)).Gap(4).
			TrackScroll(&r.tocScroll).Children(func() {
			if len(r.episodes) == 0 {
				ui.Text(c, tl("暂无目录信息")).FontSize(12.5).TextColor(ui.RGBA(255, 255, 255, 0.6))
				return
			}
			for i, ep := range r.episodes {
				item := ep
				chID := pluginFirstNonEmpty(item.ID, item.Token)
				chTitle := pluginEpisodeLabel(item, i)
				cur := chID == r.chapter.ChapterID
				row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-toc-item:%d:%s", prefix, i, chID))).
					FillWidth().Height(34).PaddingX(10).Radius(8).AlignItems(ui.Center).
					FocusRing(false).Label(rawStr(chTitle)).
					Background(onOff(cur, pal.accent.Alpha(0.24), ui.Transparent))
				if !cur && row.Hovered() {
					row.Background(ui.RGBA(255, 255, 255, 0.08))
				}
				row.Children(func() {
					rawText(c, chTitle).FontSize(13).FontWeight(boldWeight(onOff(cur, 600, 400))).
						TextColor(onOff(cur, pal.accent, ui.RGBA(255, 255, 255, 0.88))).SingleLine().Shrink(1).MinWidth(0)
				})
				if row.Clicked() {
					r.tocOpen = false
					if !cur {
						a.pluginComicLoadChapter(p, r, chID, 0)
					}
				}
			}
		})
	})
}

func comicExploreSources(mgr *comic.Manager) []comic.SourceMeta {
	if mgr == nil {
		return nil
	}
	enabled := mgr.EnabledSources()
	if len(enabled) == 0 {
		return nil
	}
	out := make([]comic.SourceMeta, 0, len(enabled))
	for _, s := range enabled {
		if s.HasExplore {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return enabled
	}
	return out
}

func comicCategorySources(mgr *comic.Manager) []comic.SourceMeta {
	if mgr == nil {
		return nil
	}
	enabled := mgr.EnabledSources()
	out := make([]comic.SourceMeta, 0, len(enabled))
	for _, s := range enabled {
		if s.HasCategory {
			out = append(out, s)
		}
	}
	return out
}

func comicFlattenCategories(cp comic.CategoryPage) []comicFlatCategory {
	var out []comicFlatCategory
	seen := make(map[string]bool)
	for _, part := range cp.Parts {
		for _, item := range part.Categories {
			catVal := pluginFirstNonEmpty(item.Category, item.Label)
			if catVal == "" || seen[catVal] {
				continue
			}
			seen[catVal] = true
			out = append(out, comicFlatCategory{
				Label:    pluginFirstNonEmpty(item.Label, item.Category),
				Category: catVal,
				Param:    strings.TrimSpace(item.Param),
			})
		}
	}
	return out
}

func comicCategoryFilterVisible(f comic.CategoryFilter, activeCat string) bool {
	if len(f.Options) == 0 {
		return false
	}
	if activeCat == "" {
		return true
	}
	if len(f.ShowWhen) > 0 && !slices.Contains(f.ShowWhen, activeCat) {
		return false
	}
	if len(f.NotShowWhen) > 0 && slices.Contains(f.NotShowWhen, activeCat) {
		return false
	}
	return true
}

func comicVisibleCategoryFilters(filters []comic.CategoryFilter, activeCat string) []comic.CategoryFilter {
	out := make([]comic.CategoryFilter, 0, len(filters))
	for _, f := range filters {
		if comicCategoryFilterVisible(f, activeCat) {
			out = append(out, f)
		}
	}
	return out
}

func comicFilterHasOption(opts []comic.SettingOption, val string) bool {
	for _, o := range opts {
		if o.Value == val {
			return true
		}
	}
	return false
}

func comicDefaultFilterValue(f comic.CategoryFilter) string {
	if f.Default != "" && comicFilterHasOption(f.Options, f.Default) {
		return f.Default
	}
	if len(f.Options) > 0 {
		return f.Options[0].Value
	}
	return ""
}

func comicResolveCategoryOptions(visible []comic.CategoryFilter, selected map[int]string) []string {
	if len(visible) == 0 {
		return nil
	}
	out := make([]string, len(visible))
	for i, f := range visible {
		if v, ok := selected[i]; ok && comicFilterHasOption(f.Options, v) {
			out[i] = v
			continue
		}
		out[i] = comicDefaultFilterValue(f)
	}
	return out
}

func comicShelfToCatalogCard(e comic.ShelfEntry) plugin.CatalogCard {
	var poster string
	if strings.TrimSpace(e.Cover) != "" {
		poster = comic.EncodeComicImageURI(comic.ImageTicket{
			SourceKey: e.SourceKey,
			ComicID:   e.ComicID,
			ImageKey:  e.Cover,
			Thumb:     true,
		})
	}
	var remarks string
	switch {
	case e.HasUpdate && e.LastChapterTitle != "":
		remarks = fmt.Sprintf("有更新 · %s", e.LastChapterTitle)
	case e.HasUpdate:
		remarks = "有更新"
	case e.LastChapterTitle != "" && e.LastPageIndex > 0:
		remarks = fmt.Sprintf("%s · P%d", e.LastChapterTitle, e.LastPageIndex+1)
	case e.LastChapterTitle != "":
		remarks = e.LastChapterTitle
	case e.TotalChapters > 0:
		remarks = fmt.Sprintf("共%d话", e.TotalChapters)
	}
	var actors []string
	if author := strings.TrimSpace(e.Author); author != "" {
		actors = []string{author}
	}
	return plugin.CatalogCard{
		ID:          comic.EncodeComicID(e.SourceKey, e.ComicID),
		Title:       pluginFirstNonEmpty(e.Title, e.ComicID),
		ContentKind: "comic",
		PosterURL:   poster,
		Remarks:     remarks,
		Actors:      actors,
		Genres:      slices.Clone(e.Tags),
	}
}

func comicSummaryToCatalogCard(c comic.ComicSummary, fallbackSource string) plugin.CatalogCard {
	srcKey := pluginFirstNonEmpty(c.SourceKey, fallbackSource)
	var poster string
	if strings.TrimSpace(c.Cover) != "" && srcKey != "" {
		poster = comic.EncodeComicImageURI(comic.ImageTicket{
			SourceKey: srcKey,
			ComicID:   c.ID,
			ImageKey:  c.Cover,
			Thumb:     true,
		})
	}
	var actors []string
	if sub := strings.TrimSpace(c.Subtitle); sub != "" {
		actors = []string{sub}
	}
	var score string
	if c.Stars > 0 {
		score = strconv.FormatFloat(c.Stars, 'f', 1, 64)
	}
	return plugin.CatalogCard{
		ID:          comic.EncodeComicID(srcKey, c.ID),
		Title:       pluginFirstNonEmpty(c.Title, c.ID),
		ContentKind: "comic",
		PosterURL:   poster,
		Remarks:     c.Subtitle,
		Description: c.Description,
		Language:    c.Language,
		Score:       score,
		Actors:      actors,
		Genres:      slices.Clone(c.Tags),
	}
}

func comicSummariesToCatalogCards(items []comic.ComicSummary, fallbackSource string) []plugin.CatalogCard {
	out := make([]plugin.CatalogCard, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" {
			continue
		}
		out = append(out, comicSummaryToCatalogCard(it, fallbackSource))
	}
	return out
}

func appendUniqueCards(dst, incoming []plugin.CatalogCard) ([]plugin.CatalogCard, int) {
	if len(incoming) == 0 {
		return dst, 0
	}
	seen := make(map[string]bool, len(dst))
	for _, c := range dst {
		if id := strings.TrimSpace(c.ID); id != "" {
			seen[id] = true
		}
	}
	added := 0
	for _, c := range incoming {
		id := strings.TrimSpace(c.ID)
		if id != "" {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		dst = append(dst, c)
		added++
	}
	return dst, added
}

func comicResolveExploreTabIndex(src comic.SourceMeta, requested int) int {
	if len(src.ExploreTabs) == 0 {
		if requested < 0 {
			return 0
		}
		return requested
	}
	for i, t := range src.ExploreTabs {
		idx := t.Index
		if idx < 0 {
			idx = i
		}
		if idx == requested {
			return idx
		}
	}
	first := src.ExploreTabs[0].Index
	if first < 0 {
		return 0
	}
	return first
}

func comicExploreTabTitle(src comic.SourceMeta, tabIdx int) string {
	for i, t := range src.ExploreTabs {
		idx := t.Index
		if idx < 0 {
			idx = i
		}
		if idx == tabIdx {
			return strings.TrimSpace(t.Title)
		}
	}
	return ""
}

func pluginComicFetchHomeFeed(
	ctx context.Context,
	mgr *comic.Manager,
	reqSourceKey string,
	reqTabIdx int,
	cursor string,
	more bool,
) (plugin.HomeFeed, string, int, error) {
	var sections []plugin.FeedSection
	if !more {
		shelfEntries := mgr.Shelf()
		if len(shelfEntries) > 0 {
			cards := make([]plugin.CatalogCard, 0, len(shelfEntries))
			for _, e := range shelfEntries {
				cards = append(cards, comicShelfToCatalogCard(e))
			}
			sections = append(sections, plugin.FeedSection{
				ID:    "shelf",
				Title: "追更书架",
				Cards: cards,
			})
		}
	}

	exploreSources := comicExploreSources(mgr)
	if len(exploreSources) == 0 {
		return plugin.HomeFeed{Sections: sections}, "", 0, nil
	}

	page := 1
	if n, err := strconv.Atoi(strings.TrimSpace(cursor)); err == nil && n > 0 {
		page = n
	}

	reqSourceKey = strings.TrimSpace(reqSourceKey)
	var candidates []comic.SourceMeta
	explicitFound := false
	if reqSourceKey != "" {
		for _, s := range exploreSources {
			if s.Key == reqSourceKey {
				candidates = []comic.SourceMeta{s}
				explicitFound = true
				break
			}
		}
	}
	if !explicitFound {
		if !more && page == 1 && len(exploreSources) > 1 {
			candidates = exploreSources[:min(3, len(exploreSources))]
		} else {
			candidates = exploreSources[:1]
		}
	}

	var (
		chosen    comic.SourceMeta
		activeTab int
		exp       comic.ExplorePage
		err       error
	)
	for _, cand := range candidates {
		tabIdx := comicResolveExploreTabIndex(cand, reqTabIdx)
		chosen = cand
		activeTab = tabIdx
		exp, err = mgr.Explore(ctx, cand.Key, tabIdx, page, cursor)
		if err == nil {
			break
		}
	}
	if err != nil {
		if len(sections) > 0 {
			return plugin.HomeFeed{Sections: sections}, chosen.Key, activeTab, nil
		}
		return plugin.HomeFeed{}, chosen.Key, activeTab, err
	}

	for i, sh := range exp.Shelves {
		if len(sh.Items) == 0 {
			continue
		}
		sections = append(sections, plugin.FeedSection{
			ID:    fmt.Sprintf("explore-%s-%d-%d", chosen.Key, activeTab, i),
			Title: pluginFirstNonEmpty(sh.Title, chosen.Name, chosen.Key),
			Cards: comicSummariesToCatalogCards(sh.Items, chosen.Key),
		})
	}
	if len(exp.Items) > 0 {
		tabTitle := comicExploreTabTitle(chosen, activeTab)
		sections = append(sections, plugin.FeedSection{
			ID:    fmt.Sprintf("explore-%s-%d", chosen.Key, activeTab),
			Title: pluginFirstNonEmpty(tabTitle, chosen.Name, chosen.Key),
			Cards: comicSummariesToCatalogCards(exp.Items, chosen.Key),
		})
	}

	out := plugin.HomeFeed{Sections: sections}
	if exp.HasMore {
		out.HasMore = true
		if exp.NextCursor != "" {
			out.NextCursor = exp.NextCursor
		} else {
			out.NextCursor = strconv.Itoa(page + 1)
		}
	} else if exp.MaxPage > 0 && page < exp.MaxPage {
		out.HasMore = true
		out.NextCursor = strconv.Itoa(page + 1)
	}
	return out, chosen.Key, activeTab, nil
}

func (a *app) pluginRawPill(c *ui.Context, key, label string, active bool) bool {
	btn := ui.ButtonBase(c.Key(key)).Height(28).PaddingX(12).Radius(14).Center().FocusRing(false).Label(rawStr(label))
	bg, tc := pal.pillBg, pal.muted
	switch {
	case active:
		bg, tc = pal.accent.Alpha(0.14), pal.accent
		btn.Border(1, pal.accent.Alpha(0.4))
	case btn.Hovered():
		bg, tc = pal.pillHoverBg, pal.text
		btn.Border(1, pal.pillBorder)
	default:
		btn.Border(1, pal.pillBorder)
	}
	btn.Background(bg).Children(func() {
		rawText(c, label).FontSize(12.5).FontWeight(boldWeight(onOff(active, 600, 500))).TextColor(tc).SingleLine()
	})
	return btn.Clicked()
}

func (a *app) pluginComicSelectExploreSource(p *pluginApp, sourceKey string) {
	if p == nil {
		return
	}
	sourceKey = strings.TrimSpace(sourceKey)
	if p.comic.explore.sourceKey == sourceKey && p.homeLoaded {
		return
	}
	p.comic.explore.sourceKey = sourceKey
	p.comic.explore.tabIdx = 0
	p.homeLoading = false
	pluginResetScrollAndSticky(&p.homeScroll, &p.homeSticky)
	a.pluginLoadHomeFor(p, false)
}

func (a *app) pluginComicSelectExploreTab(p *pluginApp, tabIdx int) {
	if p == nil {
		return
	}
	if p.comic.explore.tabIdx == tabIdx && p.homeLoaded {
		return
	}
	p.comic.explore.tabIdx = tabIdx
	p.homeLoading = false
	pluginResetScrollAndSticky(&p.homeScroll, &p.homeSticky)
	a.pluginLoadHomeFor(p, false)
}

func pluginComicHasExploreBar(p *pluginApp) bool {
	if p == nil {
		return false
	}
	exploreSources := comicExploreSources(pluginComicManager(p))
	if len(exploreSources) == 0 {
		return false
	}
	if len(exploreSources) > 1 {
		return true
	}
	activeSource := exploreSources[0]
	for _, s := range exploreSources {
		if s.Key == p.comic.explore.sourceKey {
			activeSource = s
			break
		}
	}
	return len(activeSource.ExploreTabs) > 1
}

func (a *app) pluginComicExploreBar(c *ui.Context, p *pluginApp) {
	if p == nil {
		return
	}
	a.pluginComicRenderExploreBar(c, p, "pl-"+p.id+"-comic-exp", false)
}

func (a *app) pluginComicRenderExploreBar(c *ui.Context, p *pluginApp, prefix string, floating bool) ui.Element {
	if p == nil {
		return ui.Element{}
	}
	mgr := pluginComicManager(p)
	exploreSources := comicExploreSources(mgr)
	if len(exploreSources) == 0 {
		return ui.Element{}
	}

	activeSource := exploreSources[0]
	for _, s := range exploreSources {
		if s.Key == p.comic.explore.sourceKey {
			activeSource = s
			break
		}
	}
	activeTab := comicResolveExploreTabIndex(activeSource, p.comic.explore.tabIdx)

	showSources := len(exploreSources) > 1
	showTabs := len(activeSource.ExploreTabs) > 1
	if !showSources && !showTabs {
		return ui.Element{}
	}

	bar := pluginStickyBarContainer(c, prefix+"-bar", floating, 12, 16, 10, 12)
	bar.Children(func() {
		if showSources {
			ui.Row(c.Key(prefix + "-sources")).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, tl("漫画源")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.faint).Margin(0, 4, 0, 0)
				for _, s := range exploreSources {
					src := s
					lbl := pluginFirstNonEmpty(src.Name, src.Key)
					if a.pluginRawPill(c, prefix+"-src:"+src.Key, lbl, activeSource.Key == src.Key) && activeSource.Key != src.Key {
						a.pluginComicSelectExploreSource(p, src.Key)
					}
				}
			})
		}
		if showTabs {
			ui.Row(c.Key(prefix + "-tabs")).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, tl("栏目")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.faint).Margin(0, 4, 0, 0)
				for i, tab := range activeSource.ExploreTabs {
					tIdx := tab.Index
					if tIdx < 0 {
						tIdx = i
					}
					lbl := strings.TrimSpace(tab.Title)
					if lbl == "" {
						lbl = tl(fmt.Sprintf("分页 %d", i+1))
					}
					if a.pluginRawPill(c, fmt.Sprintf("%s-tab:%s:%d", prefix, activeSource.Key, tIdx), lbl, activeTab == tIdx) && activeTab != tIdx {
						p.comic.explore.sourceKey = activeSource.Key
						a.pluginComicSelectExploreTab(p, tIdx)
					}
				}
			})
		}
	})
	return bar
}

func (a *app) pluginComicResetSourceCaches(p *pluginApp) {
	if p == nil {
		return
	}
	p.comic.cat.gen++
	p.comic.cat.cache = nil
	p.comic.cat.loadingSource = ""
	p.comic.cat.err = ""

	mgr := pluginComicManager(p)
	if mgr == nil {
		p.comic.explore = pluginComicExploreState{}
		p.comic.cat.sourceKey = ""
		p.comic.cat.category = ""
		p.comic.cat.param = ""
		p.comic.cat.optValues = nil
		return
	}

	expSources := comicExploreSources(mgr)
	if p.comic.explore.sourceKey != "" {
		found := false
		for _, s := range expSources {
			if s.Key == p.comic.explore.sourceKey {
				p.comic.explore.tabIdx = comicResolveExploreTabIndex(s, p.comic.explore.tabIdx)
				found = true
				break
			}
		}
		if !found {
			p.comic.explore = pluginComicExploreState{}
		}
	}

	catSources := comicCategorySources(mgr)
	if p.comic.cat.sourceKey != "" {
		found := false
		for _, s := range catSources {
			if s.Key == p.comic.cat.sourceKey {
				found = true
				break
			}
		}
		if !found {
			p.comic.cat.sourceKey = ""
			p.comic.cat.category = ""
			p.comic.cat.param = ""
			p.comic.cat.optValues = nil
		}
	}
}

func comicSyncCategoryFiltersMap(p *pluginApp) {
	if p == nil {
		return
	}
	if p.catFilters == nil {
		p.catFilters = map[string]string{}
	}
	for k := range p.catFilters {
		if k == "source" || k == "category" || strings.HasPrefix(k, "opt") {
			delete(p.catFilters, k)
		}
	}
	cat := &p.comic.cat
	if cat.sourceKey != "" {
		p.catFilters["source"] = cat.sourceKey
	}
	if cat.category != "" {
		p.catFilters["category"] = cat.category
	}
	for idx, val := range cat.optValues {
		p.catFilters[fmt.Sprintf("opt%d", idx)] = val
	}
}

func (a *app) pluginComicLoadCategories(p *pluginApp, sourceKey string, force bool) {
	if p == nil {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	sourceKey = strings.TrimSpace(sourceKey)
	if sourceKey == "" {
		return
	}
	cat := &p.comic.cat
	if !force {
		if cat.loadingSource == sourceKey || cat.err != "" {
			return
		}
	}
	cat.gen++
	gen := cat.gen
	cat.sourceKey = sourceKey
	cat.loadingSource = sourceKey
	cat.err = ""

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		cp, err := mgr.Categories(ctx, sourceKey)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) || cat.gen != gen {
				return
			}
			cat.loadingSource = ""
			if err != nil {
				cat.err = err.Error()
				return
			}
			flat := comicFlattenCategories(cp)
			if cat.cache == nil {
				cat.cache = map[string]comicCachedCategoryPage{}
			}
			cat.cache[sourceKey] = comicCachedCategoryPage{
				page: cp,
				flat: flat,
			}

			// Reconcile active category against loaded Parts.
			matched := false
			if cat.category != "" {
				for _, fc := range flat {
					if fc.Category == cat.category {
						cat.param = fc.Param
						matched = true
						break
					}
				}
			}
			if !matched {
				if len(flat) > 0 {
					cat.category = flat[0].Category
					cat.param = flat[0].Param
				} else {
					cat.category = ""
					cat.param = ""
				}
				cat.optValues = map[int]string{}
			}
			comicSyncCategoryFiltersMap(p)
			a.pluginComicLoadCatalog(p, mgr, false)
		})
	}()
}

func (a *app) pluginComicSelectCategorySource(p *pluginApp, sourceKey string) {
	if p == nil {
		return
	}
	sourceKey = strings.TrimSpace(sourceKey)
	if sourceKey == "" {
		return
	}
	cat := &p.comic.cat
	cat.sourceKey = sourceKey
	cat.category = ""
	cat.param = ""
	cat.optValues = map[int]string{}
	cat.err = ""
	comicSyncCategoryFiltersMap(p)
	if p.catalog != nil {
		p.catalog.reset()
	}
	a.pluginComicLoadCategories(p, sourceKey, true)
}

func (a *app) pluginComicSelectCategory(p *pluginApp, item comicFlatCategory) {
	if p == nil {
		return
	}
	cat := &p.comic.cat
	cat.category = item.Category
	cat.param = item.Param
	cat.optValues = map[int]string{}
	comicSyncCategoryFiltersMap(p)
	if p.catalog != nil {
		pluginResetScrollAndSticky(&p.catalog.scroll, &p.catalog.sticky)
	}
	if mgr := pluginComicManager(p); mgr != nil {
		a.pluginComicLoadCatalog(p, mgr, false)
	}
}

func (a *app) pluginComicSelectCategoryOption(p *pluginApp, optIdx int, val string) {
	if p == nil || optIdx < 0 {
		return
	}
	cat := &p.comic.cat
	if cat.optValues == nil {
		cat.optValues = map[int]string{}
	}
	cat.optValues[optIdx] = val
	comicSyncCategoryFiltersMap(p)
	if p.catalog != nil {
		pluginResetScrollAndSticky(&p.catalog.scroll, &p.catalog.sticky)
	}
	if mgr := pluginComicManager(p); mgr != nil {
		a.pluginComicLoadCatalog(p, mgr, false)
	}
}

func (a *app) pluginComicRefreshCatalog(p *pluginApp) {
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	catSources := comicCategorySources(mgr)
	if len(catSources) == 0 {
		a.pluginLoadCatalogFor(p, false)
		return
	}
	activeSource := catSources[0].Key
	for _, s := range catSources {
		if s.Key == p.comic.cat.sourceKey {
			activeSource = s.Key
			break
		}
	}
	a.pluginComicLoadCategories(p, activeSource, true)
}

func (a *app) pluginComicLoadCatalog(p *pluginApp, mgr *comic.Manager, more bool) {
	if p == nil || mgr == nil || p.catalog == nil {
		return
	}
	l := p.catalog
	if more && l.loading {
		return
	}

	catSources := comicCategorySources(mgr)
	if len(catSources) == 0 {
		l.reset()
		l.loaded = true
		return
	}

	cat := &p.comic.cat
	activeSource := catSources[0].Key
	matchedSource := false
	for _, s := range catSources {
		if s.Key == cat.sourceKey {
			activeSource = s.Key
			matchedSource = true
			break
		}
	}
	if !matchedSource {
		cat.sourceKey = activeSource
		cat.category = ""
		cat.param = ""
		cat.optValues = map[int]string{}
		comicSyncCategoryFiltersMap(p)
	}

	if cat.loadingSource != "" || cat.err != "" {
		return
	}
	cached, hasCached := cat.cache[activeSource]
	if !hasCached {
		a.pluginComicLoadCategories(p, activeSource, false)
		return
	}

	if cat.category == "" && len(cached.flat) > 0 {
		cat.category = cached.flat[0].Category
		cat.param = cached.flat[0].Param
		comicSyncCategoryFiltersMap(p)
	}
	if cat.category == "" {
		l.reset()
		l.loaded = true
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

	visible := comicVisibleCategoryFilters(cached.page.Filters, cat.category)
	options := comicResolveCategoryOptions(visible, cat.optValues)
	sourceKey := activeSource
	category := cat.category
	param := cat.param

	l.loading = true
	l.err = ""
	gen := l.gen

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		sp, err := mgr.CategoryComics(ctx, sourceKey, category, param, options, reqPage)
		cancel()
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
			l.err = ""
			cards := comicSummariesToCatalogCards(sp.Items, sourceKey)
			added := l.appendUnique(cards)
			l.page = reqPage + 1
			l.hasMore = (sp.HasMore || (sp.MaxPage > 0 && reqPage < sp.MaxPage)) && added > 0
		})
	}()
}

func (a *app) pluginComicCatalogView(c *ui.Context, p *pluginApp) {
	inset, cols, cardW := a.pluginPosterLayout(c)
	prefix := "pl-" + p.id
	mgr := pluginComicManager(p)
	catSources := comicCategorySources(mgr)
	cat := &p.comic.cat

	p.catalog.sticky.applyPendingReset(&p.catalog.scroll)
	a.registerBackToTopScroll(&p.catalog.scroll)
	var renderFilters func(barPrefix string, floating bool) ui.Element
	showSticky, hideInFlow := false, false
	if len(catSources) > 0 {
		activeSource := catSources[0].Key
		for _, s := range catSources {
			if s.Key == cat.sourceKey {
				activeSource = s.Key
				break
			}
		}
		cached, hasCached := cat.cache[activeSource]
		visibleFilters := comicVisibleCategoryFilters(cached.page.Filters, cat.category)
		resolvedOpts := comicResolveCategoryOptions(visibleFilters, cat.optValues)
		loadingCats := cat.loadingSource == activeSource
		showSticky, hideInFlow = p.catalog.sticky.update(p.catalog.scroll.Y)
		renderFilters = func(barPrefix string, floating bool) ui.Element {
			bar := pluginStickyBarContainer(c, barPrefix+"-cat-filters", floating, 14, 16, 10, 12)
			bar.Children(func() {
				ui.Row(c.Key(barPrefix + "-comic-cat-sources")).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
					ui.Text(c, tl("漫画源")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.faint).Margin(0, 4, 0, 0)
					for _, s := range catSources {
						src := s
						lbl := pluginFirstNonEmpty(src.Name, src.Key)
						if a.pluginRawPill(c, barPrefix+"-csrc:"+src.Key, lbl, activeSource == src.Key) && activeSource != src.Key {
							a.pluginComicSelectCategorySource(p, src.Key)
						}
					}
				})
				if hasCached && len(cached.flat) > 0 {
					ui.Row(c.Key(barPrefix + "-comic-cat-items:" + activeSource)).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						if title := strings.TrimSpace(cached.page.Title); title != "" {
							rawText(c, title).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.faint).Margin(0, 4, 0, 0)
						} else {
							ui.Text(c, tl("分类")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.faint).Margin(0, 4, 0, 0)
						}
						for i, fc := range cached.flat {
							item := fc
							active := cat.category == item.Category
							if a.pluginRawPill(c, fmt.Sprintf("%s-cat:%s:%d", barPrefix, activeSource, i), item.Label, active) && !active {
								a.pluginComicSelectCategory(p, item)
							}
						}
					})
				} else if loadingCats {
					ui.Text(c, tl("正在加载漫画分类…")).FontSize(12.5).TextColor(pal.muted)
				}
				for fi, f := range visibleFilters {
					filterIdx, filter, curVal := fi, f, resolvedOpts[fi]
					ui.Row(c.Key(fmt.Sprintf("%s-copt:%s:%d", barPrefix, activeSource, filterIdx))).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
						if lbl := strings.TrimSpace(filter.Label); lbl != "" {
							rawText(c, lbl).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.faint).Margin(0, 4, 0, 0)
						} else {
							ui.Text(c, tl(fmt.Sprintf("筛选 %d", filterIdx+1))).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.faint).Margin(0, 4, 0, 0)
						}
						for oi, opt := range filter.Options {
							o := opt
							optLabel := pluginFirstNonEmpty(o.Text, o.Value)
							if optLabel == "" {
								optLabel = tl("全部")
							}
							active := curVal == o.Value
							if a.pluginRawPill(c, fmt.Sprintf("%s-copt:%s:%d:%d", barPrefix, activeSource, filterIdx, oi), optLabel, active) && !active {
								a.pluginComicSelectCategoryOption(p, filterIdx, o.Value)
							}
						}
					})
				}
			})
			return bar
		}
	}
	ui.Scroll(c.Key(prefix+"-catalog-scroll")).Grow(1).Padding(8, inset+barGutter, 28, inset).Gap(16).
		TrackScroll(&p.catalog.scroll).Children(func() {
		if len(catSources) == 0 {
			if mgr == nil || len(mgr.EnabledSources()) == 0 {
				a.pluginComicEmptyState(c, p)
				return
			}
			ui.Text(c, tl("当前已启用的漫源暂不支持分类浏览")).FontSize(13.5).TextColor(pal.muted).Padding(20, 0)
			return
		}

		activeSource := catSources[0].Key
		for _, s := range catSources {
			if s.Key == cat.sourceKey {
				activeSource = s.Key
				break
			}
		}
		loadingCats := cat.loadingSource == activeSource
		if hideInFlow {
			ui.Box(c.Key(prefix + "-cat-filters-spacer")).Height(p.catalog.sticky.headerH)
		} else {
			p.catalog.sticky.trackHeight(c, renderFilters(prefix, false))
		}

		if cat.err != "" {
			a.pluginErrorBanner(c, prefix+":comic-cats", cat.err, func() {
				a.pluginComicLoadCategories(p, activeSource, true)
			})
		} else {
			a.pluginErrorBanner(c, prefix+":catalog", p.catalog.err, func() {
				a.pluginLoadCatalogFor(p, false)
			})
		}

		if (p.catalog.loading || loadingCats) && len(p.catalog.items) == 0 {
			ui.Text(c, tl("正在加载漫画分类…")).FontSize(13.5).TextColor(pal.muted).Padding(20, 0)
			return
		}
		if p.catalog.loaded && len(p.catalog.items) == 0 && p.catalog.err == "" && cat.err == "" {
			ui.Text(c, tl("没有符合筛选条件的漫画")).FontSize(13.5).TextColor(pal.muted).Padding(20, 0)
			return
		}

		a.pluginCardGridWithAspect(c, p, prefix+"-cat-grid", p.catalog.items, cols, cardW, p.catalogScopeAspects()...)
		a.pluginLoadMoreBtn(c, prefix+":catalog", &p.catalog.auto, len(p.catalog.items), p.catalog.loading, p.catalog.hasMore, p.catalog.err, func() {
			a.pluginLoadCatalogFor(p, true)
		})
	})
	if showSticky && renderFilters != nil {
		pluginStickyOverlay(c, prefix+"-cat-sticky-wrap", a.pageLeft()+inset, inset+barGutter, &p.catalog.sticky, func() ui.Element {
			return renderFilters(prefix+"-sticky", true)
		})
	}
}
