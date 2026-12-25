package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
	"douyin/internal/hg"
)

const hgRelatedFetchTimeout = 6 * time.Second

var (
	hgBadgeComicColor = ui.Hex("#7c5cff")
	hgBadgeLiveColor  = ui.Hex("#2e9e6f")
	hgBadgeWarnColor  = ui.Hex("#e08b36")
	hgHeatTextColor   = ui.Hex("#e09f3e")
)

// hgLoadDetailRelated resolves the source novel, all adaptations of the same
// story, and parallel same-genre motion-comic recommendations via the shared
// hg.ResolveRelated aggregator (#423).
func (a *app) hgLoadDetailRelated(p *hgPage, gen int, id string) {
	h := a.hg
	if h == nil || h.svc == nil || p == nil || id == "" {
		return
	}
	p.relatedGen++
	p.relatedLoading = true
	relGen := p.relatedGen
	series := p.series
	if series.ID == "" {
		series.ID = id
	}
	isComic := p.isComic
	cachedComics := hgComicDiscoverSnapshot(h)
	var preSeasons []hg.Season
	if !p.seasonsLoading && len(p.seasons) > 0 {
		preSeasons = slices.Clone(p.seasons)
	}
	var preRecs []hg.Series
	if !p.recLoading && len(p.recommends) > 0 && !p.isComic {
		preRecs = slices.Clone(p.recommends)
	}
	svc := h.svc

	go func() {
		res := hg.ResolveRelated(context.Background(), svc, series, hg.RelatedOptions{
			IncludeComicRecs:    true,
			AllowComicDiscover:  isComic,
			CachedComics:        cachedComics,
			PreloadedSeasons:    preSeasons,
			PreloadedRecommends: preRecs,
			Timeout:             hgRelatedFetchTimeout,
		})
		a.post(func() {
			if a.hg != h || p.gen != gen || p.relatedGen != relGen {
				return
			}
			p.relatedLoading = false
			p.relatedLoaded = true
			p.related = res
			if len(p.seasons) <= 1 && len(res.Seasons) > 1 {
				p.seasons = slices.Clone(res.Seasons)
				for i := range p.seasons {
					p.seasons[i].Current = p.seasons[i].SeriesID == p.seriesID
				}
			}
			h.saveDetailCache(p)
		})
	}()
}

// hgLoadPlayerRelated resolves related works for the active player series when
// the user views the player drawer's 简介 tab.
func (a *app) hgLoadPlayerRelated(hp *hgPlayer) {
	h := a.hg
	if h == nil || h.svc == nil || hp == nil || hp.series.ID == "" || hp.relatedLoading {
		return
	}
	id := hp.series.ID
	if cached := h.detailCache[id]; cached != nil && cached.relatedLoaded && time.Since(cached.savedAt) < hgDetailCacheTTL {
		hp.related = cached.related.Clone()
		hp.relatedLoaded = true
		return
	}
	hp.relatedGen++
	hp.relatedLoading = true
	relGen := hp.relatedGen
	series := hp.series
	isComic := hg.IsMotionComic(series)
	cachedComics := hgComicDiscoverSnapshot(h)
	preSeasons := slices.Clone(hp.seasons)
	svc := h.svc

	go func() {
		res := hg.ResolveRelated(context.Background(), svc, series, hg.RelatedOptions{
			IncludeComicRecs:   true,
			AllowComicDiscover: isComic,
			CachedComics:       cachedComics,
			PreloadedSeasons:   preSeasons,
			Timeout:            hgRelatedFetchTimeout,
		})
		a.postTab(h, func() {
			if a.hg != h || h.player != hp || hp.relatedGen != relGen || hp.series.ID != id {
				return
			}
			hp.relatedLoading = false
			hp.relatedLoaded = true
			hp.related = res
			if len(hp.seasons) == 0 && len(res.Seasons) > 0 {
				hp.seasons = slices.Clone(res.Seasons)
			}
		})
	}()
}

func hgEffectiveRelatedNovel(p *hgPage) *hg.RelatedNovel {
	if p == nil {
		return nil
	}
	if p.related.Novel != nil {
		return p.related.Novel
	}
	return p.series.RelatedNovel
}

func hgEffectivePlayerNovel(hp *hgPlayer) *hg.RelatedNovel {
	if hp == nil {
		return nil
	}
	if hp.related.Novel != nil {
		return hp.related.Novel
	}
	return hp.series.RelatedNovel
}

func hgDisplayAdaptations(series hg.Series, rel hg.RelatedWorks, novel *hg.RelatedNovel) []hg.Adaptation {
	if len(rel.Adaptations) > 0 && (novel != nil || len(rel.Adaptations) > 1) {
		out := slices.Clone(rel.Adaptations)
		for i := range out {
			if out[i].Current && series.ID != "" && out[i].Series.ID == series.ID {
				out[i].Series = hg.MergeRelatedSeries(out[i].Series, series)
			}
		}
		return out
	}
	if novel != nil && series.ID != "" {
		return []hg.Adaptation{{
			Series:  series,
			Kind:    hg.AdaptationSameNovel,
			Current: true,
		}}
	}
	return nil
}

// hgDetailRemainingRecommends filters p.recommends for display so cards already
// shown in the adaptation checklist or parallel comic recommendations are not
// duplicated, without mutating p.recommends.
func hgDetailRemainingRecommends(p *hgPage) []hg.Series {
	if p == nil || len(p.recommends) == 0 {
		return nil
	}
	shown := map[string]bool{}
	novel := hgEffectiveRelatedNovel(p)
	for _, ad := range hgDisplayAdaptations(p.series, p.related, novel) {
		if ad.Series.ID != "" {
			shown[ad.Series.ID] = true
		}
	}
	for _, rec := range p.related.ComicRecs {
		if rec.ID != "" {
			shown[rec.ID] = true
		}
	}
	if len(shown) == 0 {
		return p.recommends
	}
	out := make([]hg.Series, 0, len(p.recommends))
	for _, rec := range p.recommends {
		if rec.ID != "" && shown[rec.ID] {
			continue
		}
		out = append(out, rec)
	}
	return out
}

func hgNovelStatusText(status int) string {
	switch status {
	case 0:
		return "已完结"
	case 1:
		return "连载中"
	case 3:
		return "今日更新"
	default:
		return ""
	}
}

func hgAdaptationRelationBadge(ad hg.Adaptation) (string, ui.Color) {
	if ad.Series.IsUpcoming() {
		return "待上线", hgBadgeWarnColor
	}
	if ad.Kind == hg.AdaptationSeason && ad.SeasonLabel != "" {
		return ad.SeasonLabel, pal.muted
	}
	if !ad.Current {
		if ad.Kind == hg.AdaptationSameNovel {
			return "同原著不同版", pal.muted
		}
		if ad.Kind == hg.AdaptationSameTitle {
			return "同名不同版", pal.muted
		}
	}
	return "", ui.Color{}
}

// hgDetailRelatedSection renders the desktop detail page's 「相关作品」 section:
// the 「原著 → 改编作品」 complete mapping list (with current work marked and
// click-through to every other adaptation) alongside 「同类型漫剧推荐」 (#423).
func (a *app) hgDetailRelatedSection(c *ui.Context, h *hgApp, p *hgPage) {
	novel := hgEffectiveRelatedNovel(p)
	adaptations := hgDisplayAdaptations(p.series, p.related, novel)
	comicRecs := p.related.ComicRecs
	if len(adaptations) == 0 && len(comicRecs) == 0 {
		return
	}

	ui.Column(c.Key("hg-related-section:" + p.seriesID)).Gap(14).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("相关作品")).FontSize(15).FontWeight(boldWeight(700)).TextColor(pal.strong)
			if len(adaptations) > 0 {
				ui.Text(c, tl(fmt.Sprintf("共 %d 部改编", len(adaptations)))).FontSize(12).TextColor(pal.muted)
			}
		})

		if len(adaptations) > 0 {
			heading := "同系列 / 同名版本"
			if novel != nil {
				heading = "原著 → 改编作品"
			}
			ui.Column(c.Key("hg-adapt-card:"+p.seriesID)).FillWidth().Padding(16).Gap(12).Radius(14).
				Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
				ui.Text(c, tl(heading)).FontSize(13.5).FontWeight(boldWeight(700)).TextColor(pal.strong)

				if novel != nil {
					a.hgRelatedNovelBanner(c, h, "detail", novel, p.series.Title, false)
				}

				ui.Column(c.Key("hg-adapt-list")).Gap(8).Children(func() {
					for i, ad := range adaptations {
						a.hgAdaptationRow(c, h, "detail", i, ad, false, func(target hg.Series) {
							a.hgOpenDetail(target)
						})
					}
				})
			})
		}

		if len(comicRecs) > 0 {
			ui.Column(c.Key("hg-comic-recs:" + p.seriesID)).Gap(10).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, tl("同类型漫剧推荐")).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
					if genre := hgComicSearchKeyword(p.series); genre != "" {
						hgSoftTag(c, genre)
					}
				})
				ui.ScrollHorizontal(c.Key("hg-comic-recs-row:"+p.seriesID)).Height(268+barGutter).Padding(0, 0, barGutter, 0).Gap(14).AlignItems(ui.Start).Children(func() {
					for i, rec := range comicRecs {
						a.hgSeriesCard(c.Key(fmt.Sprintf("comic-rec:%s:%d", rec.ID, i)), h, rec).Width(154)
					}
				})
			})
		}
	})
}

func (a *app) hgRelatedNovelBanner(c *ui.Context, h *hgApp, scope string, novel *hg.RelatedNovel, fallbackTitle string, compact bool) {
	if novel == nil {
		return
	}
	bookID := strings.TrimSpace(novel.BookID)
	fullTitle := hgFirstNonEmpty(novel.Title, novel.ShortTitle, fallbackTitle)
	displayTitle := hgFirstNonEmpty(novel.ShortTitle, novel.Title, fallbackTitle)
	padV, padH := float32(10), float32(12)
	if compact {
		padV, padH = 8, 10
	}

	ui.Row(c.Key("hg-novel-banner:"+scope+":"+bookID)).FillWidth().Padding(padV, padH).Gap(10).Radius(10).
		AlignItems(ui.Center).Background(pal.well).Border(1, pal.hairline).Children(func() {
		if !compact {
			ui.Box(c).Size(36, 48).Radius(6).Clip().Background(fanqieAccent.Alpha(0.12)).Center().Children(func() {
				if novel.CoverURL != "" && h != nil && h.img != nil {
					if bmp := h.img.getSized(novel.CoverURL, thumbEdge); bmp != nil {
						ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover)
						return
					}
				}
				ui.Icon(c, fqIconBookOpen).Size(16, 16).TextColor(fanqieAccent)
			})
		}
		ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				hgTag(c, "番茄原著", fanqieAccent)
				rawText(c, displayTitle).FontSize(onOff(compact, float32(13), 14)).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine().Shrink(1).MinWidth(0)
			})
			var metaParts []string
			if st := hgNovelStatusText(novel.Status); st != "" {
				metaParts = append(metaParts, tl(st))
			}
			if novel.Reads > 0 {
				metaParts = append(metaParts, biliCount(novel.Reads))
			}
			for i, tag := range novel.Tags {
				if i >= 3 {
					break
				}
				if t := strings.TrimSpace(tag); t != "" {
					metaParts = append(metaParts, t)
				}
			}
			if len(metaParts) > 0 {
				rawText(c, strings.Join(metaParts, " · ")).FontSize(11.5).TextColor(pal.muted).SingleLine()
			}
		})
		if bookID != "" {
			nb := ui.ButtonBase(c.Key("hg-related-novel-open:" + scope)).Height(onOff(compact, float32(28), 32)).PaddingX(onOff(compact, float32(10), 12)).Gap(5).Radius(8).
				AlignItems(ui.Center).FocusRing(false).Label(tl("阅读原著"))
			nb.Background(onOff(nb.Hovered(), fanqieAccent.Alpha(0.18), fanqieAccent.Alpha(0.1))).Border(1, fanqieAccent.Alpha(0.35))
			nb.Children(func() {
				ui.Icon(c, fqIconBookOpen).Size(13, 13).TextColor(fanqieAccent)
				ui.Text(c, tl("阅读原著")).FontSize(12).FontWeight(boldWeight(600)).TextColor(fanqieAccent).SingleLine()
			})
			if nb.Clicked() {
				a.fqOpenBookByID(fq.BuiltinSourceID, bookID, fullTitle, novel.CoverURL)
			}
		}
	})
}

func (a *app) hgAdaptationRow(c *ui.Context, h *hgApp, scope string, idx int, ad hg.Adaptation, compact bool, onSelect func(hg.Series)) {
	s := ad.Series
	title := hgFirstNonEmpty(s.Title, ad.SeasonLabel, "未命名剧集")
	fmtLabel := hg.AdaptationFormatLabel(s)
	fmtColor := hgBadgeLiveColor
	if hg.IsMotionComic(s) {
		fmtColor = hgBadgeComicColor
	}
	relLabel, relColor := hgAdaptationRelationBadge(ad)

	coverW, coverH := float32(44), float32(58)
	if compact {
		coverW, coverH = 38, 50
	}
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("hg-adapt:%s:%s:%d", scope, s.ID, idx))).FillWidth().Row().
		Padding(onOff(compact, float32(8), 10), onOff(compact, float32(10), 12)).Gap(10).Radius(10).
		AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(rawStr(title)).Disabled(ad.Current)
	switch {
	case ad.Current:
		btn.Background(pal.accent.Alpha(0.08)).Border(1, pal.accent.Alpha(0.38))
	case btn.Hovered():
		btn.Background(pal.hover).Border(1, pal.cardHoverBd)
	default:
		btn.Background(pal.well).Border(1, pal.hairline)
	}
	btn.Children(func() {
		ui.Box(c).Size(coverW, coverH).Radius(6).Clip().Background(pal.press).Children(func() {
			if s.CoverURL != "" && h != nil && h.img != nil {
				if bmp := h.img.getSized(s.CoverURL, thumbEdge); bmp != nil {
					ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover)
				}
			}
		})
		ui.Column(c).Gap(5).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				titleColor := pal.text
				if ad.Current || btn.Hovered() {
					titleColor = pal.strong
				}
				rawText(c, title).FontSize(onOff(compact, float32(13), 13.5)).FontWeight(boldWeight(600)).TextColor(titleColor).SingleLine().Shrink(1).MinWidth(0)
				if ad.Current {
					hgTag(c, "正在观看", pal.accent)
				}
				hgTag(c, fmtLabel, fmtColor)
				if relLabel != "" && !compact {
					hgTag(c, relLabel, relColor)
				}
			})
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				if status := s.DisplayStatus(); status != "" {
					ui.Text(c, tl(status)).FontSize(11.5).TextColor(pal.muted).SingleLine()
				}
				if score := strings.TrimSpace(s.Score); score != "" {
					ui.Text(c, tl(score)).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(hgHeatTextColor).SingleLine()
				}
				if len(s.Actors) > 0 {
					actors := strings.Join(s.Actors[:min(3, len(s.Actors))], " / ")
					rawText(c, actors).FontSize(11.5).TextColor(pal.faint).SingleLine().Shrink(1).MinWidth(0)
				}
			})
		})
		if !ad.Current && !compact {
			ui.Text(c, tl("查看")).FontSize(12).FontWeight(boldWeight(600)).TextColor(onOff(btn.Hovered(), pal.accent, pal.muted)).SingleLine()
		}
	})
	if !ad.Current && btn.Clicked() && onSelect != nil {
		onSelect(s)
	}
}

// hgInfoRelatedSection renders the player drawer's inline related works at the
// bottom of 简介: original novel link, complete adaptation checklist (with the
// active work labeled 正在观看 and clicking another switching playback),
// same-genre motion-comic recommendations, and general related dramas (#423).
func (a *app) hgInfoRelatedSection(c *ui.Context, h *hgApp, hp *hgPlayer) {
	novel := hgEffectivePlayerNovel(hp)
	adaptations := hgDisplayAdaptations(hp.series, hp.related, novel)
	comicRecs := hp.related.ComicRecs
	recs := hp.related.Recommends

	if hp.relatedLoading && !hp.relatedLoaded && len(adaptations) == 0 && len(comicRecs) == 0 && len(recs) == 0 {
		ui.Box(c).Height(1).Background(pal.hairline)
		ui.Text(c, tl("正在加载相关作品…")).FontSize(12.5).TextColor(pal.faint)
		return
	}
	if len(adaptations) == 0 && len(comicRecs) == 0 && len(recs) == 0 {
		return
	}

	ui.Box(c).Height(1).Background(pal.hairline)

	if len(adaptations) > 0 {
		heading := "同系列 / 同名版本"
		if novel != nil {
			heading = "原著 → 改编作品"
		}
		ui.Column(c.Key("hg-drawer-adapt")).Gap(8).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl(heading)).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
				ui.Text(c, tl(fmt.Sprintf("共 %d 部改编", len(adaptations)))).FontSize(11.5).TextColor(pal.muted)
			})
			if novel != nil {
				a.hgRelatedNovelBanner(c, h, "drawer", novel, hp.series.Title, true)
			}
			for i, ad := range adaptations {
				a.hgAdaptationRow(c, h, "drawer", i, ad, true, func(target hg.Series) {
					a.hgPlayerSwitchSeries(target)
				})
			}
		})
	}

	if len(comicRecs) > 0 {
		ui.Column(c.Key("hg-drawer-comics")).Gap(8).Children(func() {
			ui.Text(c, tl("同类型漫剧推荐")).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
			for i, rec := range comicRecs {
				a.hgDrawerRelatedSeriesRow(c, h, "comic", i, rec)
			}
		})
	}

	if len(recs) > 0 {
		ui.Column(c.Key("hg-drawer-recs")).Gap(8).Children(func() {
			ui.Text(c, tl("相关推荐")).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
			for i, rec := range recs {
				a.hgDrawerRelatedSeriesRow(c, h, "rec", i, rec)
			}
		})
	}
}

func (a *app) hgDrawerRelatedSeriesRow(c *ui.Context, h *hgApp, group string, idx int, s hg.Series) {
	title := hgFirstNonEmpty(s.Title, "未命名剧集")
	btn := ui.ButtonBase(c.Key(fmt.Sprintf("hg-drel:%s:%s:%d", group, s.ID, idx))).FillWidth().Row().
		Padding(8, 10).Gap(10).Radius(10).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(rawStr(title))
	btn.Background(onOff(btn.Hovered(), pal.hover, pal.well)).Border(1, onOff(btn.Hovered(), pal.cardHoverBd, pal.hairline))
	btn.Children(func() {
		ui.Box(c).Size(36, 48).Radius(6).Clip().Background(pal.press).Children(func() {
			if s.CoverURL != "" && h != nil && h.img != nil {
				if bmp := h.img.getSized(s.CoverURL, thumbEdge); bmp != nil {
					ui.Image(c, bmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover)
				}
			}
		})
		ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			rawText(c, title).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(onOff(btn.Hovered(), pal.strong, pal.text)).SingleLine()
			ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
				if status := s.DisplayStatus(); status != "" {
					ui.Text(c, tl(status)).FontSize(11).TextColor(pal.muted).SingleLine()
				}
				if score := strings.TrimSpace(s.Score); score != "" {
					ui.Text(c, tl(score)).FontSize(11).FontWeight(boldWeight(600)).TextColor(hgHeatTextColor).SingleLine()
				}
			})
		})
	})
	if btn.Clicked() {
		a.hgPlayerSwitchSeries(s)
	}
}
