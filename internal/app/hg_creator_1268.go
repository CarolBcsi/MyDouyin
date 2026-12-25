package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
)

type hgAuthorWorksState struct {
	open     bool
	loading  bool
	loaded   bool
	gen      int
	seriesID string
	author   string
	items    []hg.Series
	err      hg.ErrorInfo
}

func (st *hgAuthorWorksState) sync(seriesID, author string) {
	author = strings.TrimSpace(author)
	if st.seriesID == seriesID && st.author == author {
		return
	}
	st.open = false
	st.loading = false
	st.loaded = false
	st.gen++
	st.seriesID = seriesID
	st.author = author
	st.items = nil
	st.err = hg.ErrorInfo{}
}

func hgExcludedAuthorWorkIDs(series hg.Series, rel hg.RelatedWorks, novel *hg.RelatedNovel) map[string]bool {
	excluded := map[string]bool{}
	if series.ID != "" {
		excluded[series.ID] = true
	}
	for _, ad := range hgDisplayAdaptations(series, rel, novel) {
		if ad.Series.ID != "" {
			excluded[ad.Series.ID] = true
		}
	}
	return excluded
}

func hgVisibleAuthorWorks(items []hg.Series, series hg.Series, rel hg.RelatedWorks, novel *hg.RelatedNovel) []hg.Series {
	if len(items) == 0 {
		return nil
	}
	excluded := hgExcludedAuthorWorkIDs(series, rel, novel)
	out := make([]hg.Series, 0, len(items))
	for _, it := range items {
		if it.ID == "" || excluded[it.ID] {
			continue
		}
		out = append(out, it)
	}
	return out
}

func (a *app) hgLoadPlayerAuthorWorks(hp *hgPlayer) {
	h := a.hg
	if h == nil || h.svc == nil || hp == nil {
		return
	}
	author := strings.TrimSpace(hp.series.Author)
	if author == "" || hp.authorWorks.loading {
		return
	}
	hp.authorWorks.sync(hp.series.ID, author)
	hp.authorWorks.gen++
	hp.authorWorks.loading = true
	hp.authorWorks.err = hg.ErrorInfo{}
	gen := hp.authorWorks.gen
	series := hp.series
	excluded := hgExcludedAuthorWorkIDs(hp.series, hp.related, hgEffectivePlayerNovel(hp))
	svc := h.svc

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hgRelatedFetchTimeout)
		items, err := hg.FetchAuthorWorks(ctx, svc, series, excluded)
		cancel()
		a.postTab(h, func() {
			if a.hg != h || h.player != hp || hp.authorWorks.gen != gen || hp.series.ID != series.ID {
				return
			}
			hp.authorWorks.loading = false
			if err != nil {
				hp.authorWorks.err = hg.ClassifyError(err)
				return
			}
			hp.authorWorks.loaded = true
			hp.authorWorks.items = items
		})
	}()
}

func (a *app) hgLoadDetailAuthorWorks(p *hgPage) {
	h := a.hg
	if h == nil || h.svc == nil || p == nil {
		return
	}
	author := strings.TrimSpace(p.series.Author)
	if author == "" || p.authorWorks.loading {
		return
	}
	p.authorWorks.sync(p.series.ID, author)
	p.authorWorks.gen++
	p.authorWorks.loading = true
	p.authorWorks.err = hg.ErrorInfo{}
	gen := p.authorWorks.gen
	pageGen := p.gen
	series := p.series
	excluded := hgExcludedAuthorWorkIDs(p.series, p.related, hgEffectiveRelatedNovel(p))
	svc := h.svc

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), hgRelatedFetchTimeout)
		items, err := hg.FetchAuthorWorks(ctx, svc, series, excluded)
		cancel()
		a.post(func() {
			if a.hg != h || p.gen != pageGen || p.authorWorks.gen != gen || p.series.ID != series.ID {
				return
			}
			p.authorWorks.loading = false
			if err != nil {
				p.authorWorks.err = hg.ClassifyError(err)
				return
			}
			p.authorWorks.loaded = true
			p.authorWorks.items = items
		})
	}()
}

// hgInfoAuthorSection renders the drama author between 基本信息 and 同系列 / 同名版本
// inside the player drawer's 简介 tab (#1268). Same-author dramas are fetched
// lazily only when the user opens the author section.
func (a *app) hgInfoAuthorSection(c *ui.Context, h *hgApp, hp *hgPlayer) {
	if hp == nil {
		return
	}
	author := strings.TrimSpace(hp.series.Author)
	hp.authorWorks.sync(hp.series.ID, author)
	if author == "" {
		return
	}

	ui.Column(c.Key("hg-drawer-author:" + hp.series.ID)).Gap(8).Children(func() {
		toggleText := onOff(hp.authorWorks.open, "收起", "查看同作者剧集")
		btn := ui.ButtonBase(c.Key("hg-drawer-author-toggle:"+hp.series.ID)).FillWidth().Row().
			Padding(8, 10).Gap(8).Radius(10).AlignItems(ui.Center).Justify(ui.SpaceBetween).
			FocusRing(false).Label(tl("作者：" + author))
		btn.Background(onOff(btn.Hovered() || hp.authorWorks.open, pal.hover, pal.well)).
			Border(1, onOff(hp.authorWorks.open, pal.accent.Alpha(0.4), pal.hairline))
		btn.Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Icon(c, iconUser).Size(13, 13).TextColor(pal.muted)
				ui.Text(c, tl("作者：")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.muted).SingleLine()
				rawText(c, author).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine().Shrink(1).MinWidth(0)
			})
			ui.Text(c, tl(toggleText)).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
		})
		if btn.Clicked() {
			hp.authorWorks.open = !hp.authorWorks.open
			if hp.authorWorks.open && !hp.authorWorks.loaded && !hp.authorWorks.loading {
				a.hgLoadPlayerAuthorWorks(hp)
			}
		}

		if !hp.authorWorks.open {
			return
		}
		visible := hgVisibleAuthorWorks(hp.authorWorks.items, hp.series, hp.related, hgEffectivePlayerNovel(hp))
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("同作者其他剧集")).FontSize(13).FontWeight(boldWeight(700)).TextColor(pal.strong)
			if hp.authorWorks.loaded && len(visible) > 0 {
				ui.Text(c, tl(fmt.Sprintf("共 %d 部", len(visible)))).FontSize(11.5).TextColor(pal.muted)
			}
		})
		switch {
		case hp.authorWorks.loading:
			ui.Text(c, tl("正在加载同作者剧集…")).FontSize(12).TextColor(pal.faint)
		case hp.authorWorks.err.Kind != hg.ErrKindNone:
			if retry := ui.ButtonBase(c.Key("hg-drawer-author-retry")).Height(28).PaddingX(10).Radius(8).
				Center().FocusRing(false).Label(tl("加载失败，点击重试")).
				Background(pal.well).Border(1, pal.hairline); retry.Children(func() {
				ui.Text(c, tl("加载失败，点击重试")).FontSize(12).TextColor(pal.accent)
			}).Clicked() {
				a.hgLoadPlayerAuthorWorks(hp)
			}
		case len(visible) == 0:
			ui.Text(c, tl("暂无该作者的其他剧集")).FontSize(12).TextColor(pal.faint)
		default:
			for i, item := range visible {
				a.hgDrawerRelatedSeriesRow(c, h, "author", i, item)
			}
		}
	})
}

func (a *app) hgDetailAuthorPill(c *ui.Context, _ *hgApp, p *hgPage) {
	if p == nil {
		return
	}
	author := strings.TrimSpace(p.series.Author)
	p.authorWorks.sync(p.series.ID, author)
	if author == "" {
		return
	}
	ui.Row(c.Key("hg-detail-author")).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Text(c, tl("作者")).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.faint)
		ab := ui.ButtonBase(c.Key("author:" + author)).Height(26).PaddingX(10).Radius(13).Gap(4).
			AlignItems(ui.Center).FocusRing(false).Label(tl("作者：" + author))
		ab.Background(onOff(ab.Hovered() || p.authorWorks.open, pal.pillHoverBg, pal.pillBg)).
			Border(1, onOff(p.authorWorks.open, pal.accent.Alpha(0.4), pal.pillBorder))
		ab.Children(func() {
			ui.Icon(c, iconUser).Size(12, 12).TextColor(pal.muted)
			rawText(c, author).FontSize(12).TextColor(pal.text).SingleLine()
		})
		if ab.Clicked() {
			p.authorWorks.open = true
			if !p.authorWorks.loaded && !p.authorWorks.loading {
				a.hgLoadDetailAuthorWorks(p)
			}
		}
	})
}

func (a *app) hgDetailAuthorSection(c *ui.Context, h *hgApp, p *hgPage) {
	if p == nil {
		return
	}
	author := strings.TrimSpace(p.series.Author)
	p.authorWorks.sync(p.series.ID, author)
	if author == "" {
		return
	}

	ui.Column(c.Key("hg-detail-author-section:"+p.seriesID)).FillWidth().Padding(16).Gap(12).Radius(14).
		Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
		toggleText := onOff(p.authorWorks.open, "收起", "查看同作者剧集")
		hdr := ui.ButtonBase(c.Key("hg-detail-author-toggle:" + p.seriesID)).FillWidth().Row().
			Gap(10).AlignItems(ui.Center).Justify(ui.SpaceBetween).FocusRing(false).Label(tl("同作者其他剧集"))
		hdr.Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl("同作者其他剧集")).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
				rawText(c, author).FontSize(12.5).TextColor(pal.muted).SingleLine()
			})
			ui.Text(c, tl(toggleText)).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
		})
		if hdr.Clicked() {
			p.authorWorks.open = !p.authorWorks.open
			if p.authorWorks.open && !p.authorWorks.loaded && !p.authorWorks.loading {
				a.hgLoadDetailAuthorWorks(p)
			}
		}

		if !p.authorWorks.open {
			return
		}
		visible := hgVisibleAuthorWorks(p.authorWorks.items, p.series, p.related, hgEffectiveRelatedNovel(p))
		switch {
		case p.authorWorks.loading:
			ui.Text(c, tl("正在加载同作者剧集…")).FontSize(12.5).TextColor(pal.faint)
		case p.authorWorks.err.Kind != hg.ErrKindNone:
			a.hgErrorBanner(c, "author:"+p.seriesID, p.authorWorks.err, func() {
				a.hgLoadDetailAuthorWorks(p)
			})
		case len(visible) == 0:
			ui.Text(c, tl("暂无该作者的其他剧集")).FontSize(12.5).TextColor(pal.faint)
		default:
			ui.ScrollHorizontal(c.Key("hg-author-works-row:"+p.seriesID)).Height(268+barGutter).Padding(0, 0, barGutter, 0).Gap(14).AlignItems(ui.Start).Children(func() {
				for i, item := range visible {
					a.hgSeriesCard(c.Key(fmt.Sprintf("author-work:%s:%d", item.ID, i)), h, item).Width(154)
				}
			})
		}
	})
}
