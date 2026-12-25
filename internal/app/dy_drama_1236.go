package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// Creator profile short-drama tab, episode playback handoff, and enhanced
// existing 短剧 browse page (reusing dyDockDrama / a.drama) (#1236).

const dramaTitle = "短剧："

type dyDramaList struct {
	next           dy.Pager[dy.Drama]
	restart        func() dy.Pager[dy.Drama]
	items          []dy.Drama
	fetching, done bool
	needLogin      bool
	msg, emptyText string
	gen            int
	gridList       ui.ListState
	creatorMixes   bool // the 合集 tab of an author's page, beside 短剧 (#1470)
	collectedMode  bool // true for 我的收藏短剧 & 我的收藏→合集收藏 (#1189)
	episodeGrid    bool // true for mix/drama episode page with watched contrast (#1189)
	syncedRev      int  // last dyMixStore revision merged into items (#1189)
}

func newDyDramaList(restart func() dy.Pager[dy.Drama], needLogin bool, emptyText string) *dyDramaList {
	var next dy.Pager[dy.Drama]
	if restart != nil && !needLogin {
		next = restart()
	}
	return &dyDramaList{next: next, restart: restart, needLogin: needLogin, emptyText: emptyText}
}

func (a *app) moreDramas(p *page) {
	dl := p.dramas
	if dl == nil || dl.fetching || dl.done || dl.needLogin || dl.next == nil {
		return
	}
	dl.fetching, dl.msg = true, ""
	gen, next := dl.gen, dl.next
	go func() {
		items, err := next()
		a.post(func() {
			if p.dramas != dl || dl.gen != gen {
				return
			}
			dl.fetching = false
			if err != nil {
				dl.msg = err.Error()
			} else if len(items) == 0 {
				dl.done = true
			} else {
				if dl.collectedMode {
					dl.items = mergeUniqueDramas(dl.items, items)
					a.sortCollectedMixes(dl.items)
					if s := a.dyMixStore(); s != nil {
						s.mu.Lock()
						dl.syncedRev = s.rev
						s.mu.Unlock()
					}
				} else {
					dl.items = append(dl.items, items...)
				}
			}
		})
	}()
}

// openCreatorDramas lists an author's 短剧, or with mixes their 合集 (#1470).
func (a *app) openCreatorDramas(p *page, mixes bool) {
	if a.c == nil || p == nil || p.authorID == "" {
		return
	}
	client, secUID := a.c, p.authorID
	list, empty := client.CreatorDramas, "该作者暂无短剧"
	if mixes {
		list, empty = client.CreatorMixes, "该作者暂无合集"
	}
	dp := &page{title: p.title, authorID: p.authorID, user: p.user, grid: true, covers: portraitCovers,
		dramas: newDyDramaList(func() dy.Pager[dy.Drama] { return list(secUID) }, false, empty)}
	dp.dramas.creatorMixes = mixes
	a.open(dp)
	a.moreDramas(dp)
}

func (a *app) openDyDrama(d dy.Drama) {
	if a.c == nil || d.ID == "" {
		return
	}
	a.markMixSeen(d.ID, max(d.Updated, d.Total))
	client, meta := a.c, d
	restart := func() dy.Pager[dy.Video] { return client.DramaEpisodes(meta) }
	epPage := &page{
		title:     dramaTitle + firstNonEmptyStr(d.Title, d.ID),
		grid:      true,
		covers:    portraitCovers,
		next:      restart(),
		restart:   restart,
		dramaMeta: &meta,
		dramas:    &dyDramaList{episodeGrid: true},
	}
	a.open(epPage)
	a.more(epPage)
}

func dramaEpisodeBadge(d dy.Drama) string {
	switch {
	case d.Finished && max(d.Total, d.Updated) > 0:
		return fmt.Sprintf("全 %d 集", max(d.Total, d.Updated))
	case d.Updated > 0 && d.Total > 0 && d.Updated >= d.Total:
		return fmt.Sprintf("全 %d 集", d.Total)
	case d.Updated > 0:
		return fmt.Sprintf("更新至 %d 集", d.Updated)
	case d.Total > 0:
		return fmt.Sprintf("全 %d 集", d.Total)
	default:
		return firstNonEmptyStr(d.StatusText, "短剧")
	}
}

func (a *app) collectedDramasPager() dy.Pager[dy.Drama] {
	return a.collectedMixesPager()
}

// dyDramaBrowseHeader enhances the existing dyDockDrama (a.drama) page with
// 小剧场推荐 and 我的收藏短剧 sub-tabs without duplicating the top-level dock item.
func (a *app) dyDramaBrowseHeader(c *ui.Context) {
	if a.drama == nil {
		return
	}
	cur := onOff(a.drama.dramas != nil, "我的收藏短剧", "小剧场推荐")
	ui.Row(c.Key("dy-drama-browse-tabs")).Padding(0, 24, 10, 24).AlignItems(ui.Center).Children(func() {
		(&settingsUI{c: c}).seg("dy-drama-sub", "短剧栏目", cur, []string{"小剧场推荐", "我的收藏短剧"}, func(tab string) {
			if tab == "小剧场推荐" {
				a.drama.dramas = nil
				if len(a.drama.list) == 0 && !a.drama.done {
					a.more(a.drama)
				}
				return
			}
			a.drama.dramas = a.newCollectedMixesList("暂无收藏的短剧")
			if !a.drama.dramas.needLogin {
				a.moreDramas(a.drama)
			}
		})
	})
}

func (a *app) dyDramaEpisodeHeader(c *ui.Context, p *page) {
	d := p.dramaMeta
	if d == nil {
		return
	}
	if p.dramas == nil {
		p.dramas = &dyDramaList{episodeGrid: true}
	}
	loaded := make([]dy.Video, 0, len(p.list))
	for _, s := range p.list {
		loaded = append(loaded, s.v)
	}
	st := a.mixStatusFor(d.ID, d.Updated, d.Total, 0, 0, loaded)
	ui.Row(c.Key("dy-drama-ep-head")).Padding(0, 24, 12, 24).Gap(14).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, rawStr(firstNonEmptyStr(d.Title, d.ID))).FontSize(17).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine().Shrink(1).MinWidth(0)
				ui.Box(c).Padding(2, 7).Radius(6).Background(pal.pillBg).Border(1, pal.pillBorder).Children(func() {
					ui.Text(c, tl(dramaEpisodeBadge(*d))).FontSize(11.5).TextColor(pal.muted).SingleLine()
				})
				if st.Total > 0 {
					if st.Unwatched > 0 {
						ui.Text(c, tl(fmt.Sprintf("还有 %d 集未观看", st.Unwatched))).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
					} else {
						ui.Text(c, tl("已全部看完")).FontSize(12).TextColor(pal.faint).SingleLine()
					}
				}
			})
			meta := strings.Trim(strings.Join([]string{onOff(d.Author != "", "@"+d.Author, ""), onOff(d.Plays > 0, count(int(d.Plays))+" 播放", "")}, " · "), " ·")
			if meta != "" {
				ui.Text(c, rawStr(meta)).FontSize(12).TextColor(pal.faint).SingleLine()
			}
		})
		a.mixCollectButton(c, "dy-drama-collect", d.ID, func() { a.toggleMixCollectFromDrama(*d) })
		if len(p.list) > 0 && ui.Button(c.Key("dy-drama-play-first"), tl("从第 1 集播放")).Clicked() {
			a.recordMixWatched(p.list[0].v)
			a.play(p, 0)
		}
	})
}

func (a *app) dyDramaGrid(c *ui.Context, p *page) {
	dl := p.dramas
	if dl == nil {
		return
	}
	if dl.episodeGrid {
		a.dyDramaEpisodeGrid(c, p)
		return
	}
	if dl.collectedMode {
		a.syncCollectedMixesList(dl)
	}
	if dl.needLogin {
		ui.Column(c.Key("dy-drama-login")).Grow(1).Center().Gap(12).Padding(32).Children(func() {
			ui.Text(c, tl("登录后可查看收藏的短剧与合集")).FontSize(13.5).TextColor(pal.muted)
			if ui.Button(c.Key("dy-drama-login-btn"), tl("登录")).Clicked() {
				a.openLogin()
			}
		})
		return
	}
	w, _ := a.roomSize(c)
	inner := w - a.pageLeft() - 24 - barGutter - 16
	if a.notes != nil || a.dms != nil {
		inner -= 360 + 16
	}
	cols := max(2, int((inner+16)/(portraitCovers.minWidth()+16)))
	n := p.find.count(len(dl.items))
	nRows := (n + cols - 1) / cols
	a.registerBackToTopList(&dl.gridList)
	dl.gridList.KeepOffset = true
	ui.List(c.Key("dy-drama-grid:"+p.title), &dl.gridList, nRows+1, func(row int) {
		if p.find.hits == nil && row >= nRows-1 && !dl.done && dl.msg == "" {
			a.moreDramas(p)
		}
		if row == nRows {
			ui.Row(c.Key("dy-drama-foot")).Padding(24, 0, 32, 0).Justify(ui.Center).Gap(10).AlignItems(ui.Center).Children(func() {
				text := onOff(dl.fetching, "载入中…", onOff(dl.done, onOff(len(dl.items) == 0, firstNonEmptyStr(dl.emptyText, "暂无短剧"), "没有更多了"), ""))
				if p.find.hits != nil && n == 0 && !dl.fetching {
					text = "已加载的内容中没有匹配结果"
				}
				if dl.msg != "" {
					text = dl.msg
					if ui.Button(c.Key("retry-dramas"), tl("重试")).Clicked() {
						dl.msg = ""
						a.moreDramas(p)
					}
				}
				if text != "" {
					ui.Text(c, tl(text)).FontSize(12.5).TextColor(pal.faint)
				}
			})
			return
		}
		ui.Row(c).Padding(0, barGutter, 24, 24).Gap(16).AlignItems(ui.Start).Children(func() {
			for j := range cols {
				if idx := row*cols + j; idx >= n {
					ui.Box(c).Grow(1).Basis(0).MinWidth(0)
				} else {
					a.dyDramaCard(c, dl.items[p.find.index(idx)], dl.collectedMode)
				}
			}
		})
	}).Grow(1).Padding(4, 0, 0, 0)
}

func (a *app) dyDramaEpisodeGrid(c *ui.Context, p *page) {
	w, _ := a.roomSize(c)
	inner := w - a.pageLeft() - 24 - barGutter - 16
	if a.notes != nil || a.dms != nil {
		inner -= 360 + 16
	}
	cols := max(2, int((inner+16)/(portraitCovers.minWidth()+16)))
	nRows := (len(p.list) + cols - 1) / cols
	a.registerBackToTopList(&p.gridList)
	p.gridList.KeepOffset = true
	ui.List(c.Key("dy-drama-ep-grid:"+p.title), &p.gridList, nRows+1, func(row int) {
		if row >= nRows-2 && !p.done && p.msg == "" {
			a.more(p)
		}
		if row == nRows {
			text := ""
			switch {
			case p.msg != "":
				text = p.msg
			case p.fetching:
				text = "载入中…"
			case p.done && len(p.list) == 0:
				text = "没有结果"
			case p.done:
				text = "没有更多了"
			}
			ui.Row(c.Key("dy-drama-ep-foot")).Padding(24, 0, 32, 0).Justify(ui.Center).Children(func() {
				if text != "" {
					ui.Text(c, tl(text)).FontSize(12.5).TextColor(pal.faint)
				}
			})
			return
		}
		ui.Row(c).Padding(0, barGutter, 24, 24).Gap(16).AlignItems(ui.Start).Children(func() {
			for j := range cols {
				if idx := row*cols + j; idx >= len(p.list) {
					ui.Box(c).Grow(1).Basis(0).MinWidth(0)
				} else {
					a.dyDramaEpisodeCard(c, p, idx, p.list[idx])
				}
			}
		})
	}).Grow(1).Padding(4, 0, 0, 0)
}

func (a *app) dyDramaEpisodeCard(c *ui.Context, p *page, idx int, s *slot) {
	v := s.v
	if v.Mix.ID == "" && p.dramaMeta != nil {
		v.Mix.ID = p.dramaMeta.ID
	}
	watched := a.isMixEpisodeWatched(v)
	tc, fw := mixEpisodeTitleStyle(watched, false)
	coverOpacity := onOff[float32](watched, 0.68, 1)
	b := ui.ButtonBase(c.Key("drama-ep:" + firstNonEmptyStr(v.ID, fmt.Sprint(idx)))).
		Column().AlignItems(ui.Stretch).Justify(ui.Start).Gap(8).FocusRing(false).
		Label(rawStr(firstNonEmptyStr(v.Desc, fmt.Sprintf("第 %d 集", v.Mix.Episode)))).
		Cursor(ui.CursorPointer).Grow(1).Basis(0).MinWidth(0)
	b.Children(func() {
		ui.Box(c).AspectRatio(portraitCovers.ratio()).Radius(10).Clip().Background(pal.well).Children(func() {
			if bmp := a.img.getSized(a.cardCover(p, v), coverEdge); bmp != nil {
				ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Opacity(coverOpacity).Transition(coverFadeFor(bmp))
			}
			if b.Hovered() {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(255, 255, 255, 0.06))
			}
			if v.Mix.Episode > 0 {
				ui.Row(c).Absolute().Top(8).Left(8).Height(20).PaddingX(7).Radius(5).AlignItems(ui.Center).
					Background(ui.RGBA(0, 0, 0, 0.65)).Children(func() {
					ui.Text(c, tl(fmt.Sprintf("第 %d 集", v.Mix.Episode))).FontSize(11).FontWeight(boldWeight(600)).TextColor(white)
				})
			}
			if !watched {
				ui.Row(c).Absolute().Top(8).Right(8).Height(20).PaddingX(7).Radius(5).AlignItems(ui.Center).
					Background(pal.accent).Children(func() {
					ui.Text(c, tl("未看")).FontSize(11).FontWeight(boldWeight(700)).TextColor(white)
				})
			} else {
				ui.Row(c).Absolute().Top(8).Right(8).Height(20).PaddingX(7).Radius(5).AlignItems(ui.Center).
					Background(ui.RGBA(0, 0, 0, 0.55)).Children(func() {
					ui.Text(c, tl("已看")).FontSize(11).FontWeight(500).TextColor(ui.RGBA(255, 255, 255, 0.72))
				})
			}
			ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Padding(18, 10, 7, 10).AlignItems(ui.Center).
				Gradient(ui.RGBA(0, 0, 0, 0), ui.RGBA(0, 0, 0, 0.55), 180).Children(func() {
				ui.Icon(c, iconHeart).Size(13, 13).TextColor(white)
				ui.Text(c, tl(count(v.Likes))).FontSize(12).FontWeight(500).TextColor(white).Margin(0, 0, 0, 4).Grow(1)
				ui.Text(c, tl(lengthLabel(v))).FontSize(12).FontWeight(500).TextColor(white)
			})
		})
		ui.Text(c, rawStr(v.Desc)).FontSize(14).FontWeight(boldWeight(fw)).TextColor(tc).MaxLines(2)
	})
	if b.Hovered() {
		a.img.get(v.Poster)
	}
	if b.Clicked() {
		a.recordMixWatched(v)
		a.play(p, idx)
	}
}

func (a *app) dyDramaCard(c *ui.Context, d dy.Drama, collectedMode bool) {
	label := firstNonEmptyStr(d.Title, d.ID)
	var st dyMixStatus
	if collectedMode {
		st = a.mixStatusFor(d.ID, d.Updated, d.Total, 0, 0, nil)
	}
	b := ui.ButtonBase(c.Key("drama:" + d.ID)).Column().AlignItems(ui.Stretch).Justify(ui.Start).
		Gap(8).FocusRing(false).Label(rawStr(label)).Cursor(ui.CursorPointer).Grow(1).Basis(0).MinWidth(0)
	b.Children(func() {
		coverOpacity := float32(1)
		if collectedMode && st.Finished {
			coverOpacity = 0.72
		}
		ui.Box(c).AspectRatio(portraitCovers.ratio()).Radius(10).Clip().Background(pal.well).Children(func() {
			if bmp := a.img.getSized(d.Cover, coverEdge); d.Cover != "" && bmp != nil {
				ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Opacity(coverOpacity).Transition(coverFadeFor(bmp))
			}
			if b.Hovered() {
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(255, 255, 255, 0.06))
			}
			ui.Row(c).Absolute().Top(8).Left(8).Height(20).PaddingX(7).Radius(5).AlignItems(ui.Center).
				Background(ui.RGBA(0, 0, 0, 0.65)).Children(func() {
				ui.Text(c, tl(dramaEpisodeBadge(d))).FontSize(11).FontWeight(boldWeight(600)).TextColor(white)
			})
			if collectedMode && st.HasUpdate {
				ui.Row(c).Absolute().Top(8).Right(8).Height(20).PaddingX(7).Radius(5).AlignItems(ui.Center).
					Background(pal.accent).Children(func() {
					ui.Text(c, tl(fmt.Sprintf("更新 +%d 集", st.NewEpisodes))).FontSize(11).FontWeight(boldWeight(700)).TextColor(white)
				})
			}
			if d.Plays > 0 {
				ui.Row(c).Absolute().Left(0).Right(0).Bottom(0).Padding(16, 10, 7, 10).AlignItems(ui.Center).
					Gradient(ui.RGBA(0, 0, 0, 0), ui.RGBA(0, 0, 0, 0.55), 180).Children(func() {
					ui.Text(c, tl(count(int(d.Plays))+" 播放")).FontSize(11.5).FontWeight(500).TextColor(white)
				})
			}
		})
		titleColor := onOff(b.Hovered(), pal.strong, pal.text)
		titleWeight := 600
		if collectedMode {
			titleColor, titleWeight = mixCardTitleStyle(st)
		}
		ui.Text(c, rawStr(label)).FontSize(14).FontWeight(boldWeight(titleWeight)).TextColor(titleColor).MaxLines(2)
		if collectedMode && st.Total > 0 {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if st.Unwatched > 0 {
					ui.Box(c).Padding(2, 6).Radius(4).Background(pal.accent.Alpha(0.14)).Children(func() {
						ui.Text(c, tl(fmt.Sprintf("还有 %d 集未观看", st.Unwatched))).FontSize(11).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
					})
				} else {
					ui.Box(c).Padding(2, 6).Radius(4).Background(pal.pillBg).Children(func() {
						ui.Text(c, tl("已看完")).FontSize(11).TextColor(pal.faint).SingleLine()
					})
				}
			})
		}
		if sub := firstNonEmptyStr(onOff(d.Author != "", "@"+d.Author, ""), d.Desc); sub != "" {
			ui.Text(c, rawStr(sub)).FontSize(12).TextColor(pal.faint).SingleLine()
		}
	})
	if b.Clicked() {
		a.openDyDrama(d)
	}
}
