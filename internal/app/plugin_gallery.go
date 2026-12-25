package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/plugin"
)

type pluginGallery struct {
	card     plugin.CatalogCard
	images   []plugin.GalleryImage
	index    int
	err      string
	cancel   context.CancelFunc
	comments *pluginComments
	detail   *plugin.WorkDetail // as loaded, for a waterfall plugin's note page
}

func (a *app) pluginLoadGallery(p *pluginApp, pg *pluginPage) {
	g := pg.gallery
	inst := p.inst
	if inst == nil {
		g.err = tl("图片没载入")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
	g.cancel = cancel
	g.err = ""
	go func() {
		defer cancel()
		detail, err := inst.Detail(ctx, g.card.ID)
		a.post(func() {
			if !a.pluginAlive(p) || p.top() != pg {
				return
			}
			g.cancel = nil
			if err != nil {
				g.err = err.Error()
				return
			}
			g.applyDetail(pluginIsSocialFeed(p), detail)
		})
	}()
}

func pluginGalleryAllowsTextOnly(waterfall bool, detail plugin.WorkDetail) bool {
	if strings.TrimSpace(detail.Description) != "" || strings.TrimSpace(detail.Card.Description) != "" {
		return true
	}
	return waterfall && strings.TrimSpace(detail.Card.Title) != ""
}

func (g *pluginGallery) applyDetail(waterfall bool, detail plugin.WorkDetail) {
	hasText := pluginGalleryAllowsTextOnly(waterfall, detail)
	g.card.Title = pluginFirstNonEmpty(detail.Card.Title, g.card.Title)
	g.card.Area = pluginFirstNonEmpty(detail.Card.Area, g.card.Area)
	g.card.Remarks = pluginFirstNonEmpty(detail.Card.Remarks, g.card.Remarks)
	g.card.Description = pluginFirstNonEmpty(detail.Description, detail.Card.Description, g.card.Description)
	if len(g.card.Actors) == 0 && len(detail.Card.Actors) > 0 {
		g.card.Actors = detail.Card.Actors
	}
	g.card.AvatarURL = pluginFirstNonEmpty(detail.Card.AvatarURL, g.card.AvatarURL)
	g.card.AuthorID = pluginFirstNonEmpty(detail.Card.AuthorID, g.card.AuthorID)
	g.card.AuthorToken = pluginFirstNonEmpty(detail.Card.AuthorToken, g.card.AuthorToken)
	g.card.AuthorHandle = pluginFirstNonEmpty(detail.Card.AuthorHandle, g.card.AuthorHandle)
	g.card.TimeText = pluginFirstNonEmpty(detail.Card.TimeText, g.card.TimeText)
	if len(detail.Card.Badges) > 0 {
		g.card.Badges = detail.Card.Badges
	}
	if detail.Card.LinkCard != nil {
		g.card.LinkCard = detail.Card.LinkCard
	}
	if len(g.card.Media) == 0 && len(detail.Card.Media) > 0 {
		g.card.Media = detail.Card.Media
	}
	if g.card.Quoted == nil && detail.Card.Quoted != nil {
		g.card.Quoted = detail.Card.Quoted
	}
	if detail.Social != nil {
		g.card.Social = detail.Social
	} else if g.card.Social == nil && detail.Card.Social != nil {
		g.card.Social = detail.Card.Social
	}
	if detail.Translation != nil {
		g.card.Translation = detail.Translation
	} else if g.card.Translation == nil && detail.Card.Translation != nil {
		g.card.Translation = detail.Card.Translation
	}
	g.card.Translatable = g.card.Translatable || detail.Card.Translatable
	g.images = detail.Images
	g.detail = &detail
	if len(g.images) == 0 && !hasText {
		g.err = tl("这个图文已经没有图片了")
	} else {
		g.err = ""
	}
}

func (a *app) pluginGalleryView(c *ui.Context, p *pluginApp, pg *pluginPage) {
	g := pg.gallery
	winW, winH := a.roomSize(c)
	inset := pluginPageInset(winW)
	width := winW - a.pageLeft() - 2*inset
	narrow := width < 710
	prefix := "pl-" + p.id + "-gallery"
	if pluginIsTimeline(p) {
		a.pluginTimelineGalleryView(c, p, pg)
		return
	}
	if pluginIsWaterfall(p) {
		var cm *pluginComments
		if _, ok := p.commentsCapable(); ok {
			if g.comments == nil {
				g.comments = newPluginComments(g.card.ID)
			}
			cm = g.comments
		}
		a.pluginNoteLayout(c, p, prefix+"-note", g.card, g.detail, cm, g, func() {
			switch {
			case g.err != "":
				a.pluginErrorBanner(c, prefix, g.err, func() { a.pluginLoadGallery(p, pg) })
			case len(g.images) > 0:
				a.pluginGalleryPicture(c, p, g, prefix)
				a.pluginGalleryImageActions(c, p, g, prefix)
			case g.detail == nil:
				pluginGalleryCover(c, p, g, "载入中…")
			default:
				a.pluginGalleryTextStage(c, p, prefix, g, winH)
			}
		})
		return
	}
	body := ui.Row(c.Key(prefix)).Grow(1).MinHeight(0).Padding(6, inset, 16, inset).Gap(18).AlignItems(ui.Stretch)
	if narrow {
		body.Column().Gap(12)
	}
	body.Children(func() {
		frame := ui.Box(c.Key(prefix + "-image")).Radius(12).Clip().Center().Background(pal.well).MinWidth(0).MinHeight(0)
		if narrow {
			frame.Height(max(100, (winH-topBarHeight-34)*0.64))
		} else {
			frame.Grow(1)
		}
		frame.HandleInput(a.pluginNoteStageWheel(p, g.card.ID, g))
		frame.Children(func() {
			if g.err != "" {
				a.pluginErrorBanner(c, prefix, g.err, func() { a.pluginLoadGallery(p, pg) })
				return
			}
			if len(g.images) > 0 {
				a.pluginGalleryPicture(c, p, g, prefix)
				a.pluginGalleryImageActions(c, p, g, prefix)
				return
			}
			if g.detail == nil {
				pluginGalleryCover(c, p, g, "载入中…")
				return
			}
			a.pluginGalleryTextStage(c, p, prefix, g, winH)
		})
		info := ui.Scroll(c.Key(prefix+"-text")).MinWidth(0).MinHeight(0).Gap(12).Padding(8, barGutter, 12, 0)
		if narrow {
			info.Grow(1)
		} else {
			info.Width(min(380, width*0.34))
		}
		info.Children(func() {
			rawText(c, g.card.Title).FontSize(19).FontWeight(boldWeight(700)).TextColor(pal.strong)
			if g.card.Remarks != "" {
				rawText(c, g.card.Remarks).FontSize(13).TextColor(pal.muted)
			}
			if g.card.Description != "" && g.card.Description != g.card.Title {
				rawText(c, g.card.Description).FontSize(15).LineHeight(1.5).TextColor(pal.text)
			}
			if _, ok := p.commentsCapable(); ok && g.err == "" {
				if g.comments == nil {
					g.comments = newPluginComments(g.card.ID)
				}
				ui.Box(c).Height(1).Background(pal.hairline).Margin(4, 0, 0, 0)
				a.pluginCommentsSection(c, p, g.comments, "评论")
			}
		})
	})
}

func (a *app) openPluginPicViewer(p *pluginApp, urls []string, idx int) {
	if p == nil || p.img == nil || len(urls) == 0 {
		return
	}
	cleaned := make([]string, 0, len(urls))
	mappedIdx := 0
	for i, raw := range urls {
		u := strings.TrimSpace(raw)
		if u == "" {
			continue
		}
		if i == idx {
			mappedIdx = len(cleaned)
		}
		cleaned = append(cleaned, u)
	}
	if len(cleaned) == 0 {
		return
	}
	if mappedIdx < 0 || mappedIdx >= len(cleaned) {
		mappedIdx = 0
	}
	pics := make([]dy.CommentPic, len(cleaned))
	for i, u := range cleaned {
		pics[i] = dy.CommentPic{Origin: u}
	}
	a.openPicViewer(p.img, pics, mappedIdx)
	a.picViewer.label = "查看原图"
	a.picViewer.saveTitle = "保存图片"
	a.picViewer.saveBase = pluginFirstNonEmpty(p.id, "photo")
	a.picViewer.fullEdge = photoEdge
	a.picViewer.readable = true
	a.picViewer.wheelSteps = len(pics) > 1
}

// pluginGalleryCover stands in for g's first picture while it loads: the
// cover its card already shows, or text when that has not loaded either.
func pluginGalleryCover(c *ui.Context, p *pluginApp, g *pluginGallery, text string) {
	if bmp, _ := p.img.loadedCopy(g.card.PosterURL); bmp != nil {
		ui.Image(c, bmp).Absolute().Top(0).Bottom(0).Left(0).Right(0).Fit(ui.Contain).PassThrough()
		return
	}
	ui.Text(c, tl(text)).TextColor(pal.muted).PassThrough()
}

func (a *app) pluginGalleryPicture(c *ui.Context, p *pluginApp, g *pluginGallery, prefix string) {
	n := len(g.images)
	if !c.FocusTakesText() && !p.authOpen && !a.picViewer.open {
		if c.Shortcut(0, ui.KeyLeft) && g.index > 0 {
			g.index--
		}
		if c.Shortcut(0, ui.KeyRight) && g.index < n-1 {
			g.index++
		}
	}
	url := g.images[g.index].URL
	// The grid may already have a smaller copy under the bare URL.
	key := "@gallery:" + url
	bmp := p.img.getKeyed(key, url, commentFullEdge)
	// The pictures a step away load ahead, the next two first: each takes
	// 70–220 ms to fetch and decode (MSI, 2026-12-18), shown as 图片载入中….
	for _, d := range []int{1, 2, -1} {
		if i := g.index + d; i >= 0 && i < n {
			u := g.images[i].URL
			p.img.warm("@gallery:"+u, u, commentFullEdge)
		}
	}
	if p.img.gaveUp(key) && bmp == nil {
		ui.Column(c).Center().Gap(10).Children(func() {
			ui.Text(c, tl("图片没载入")).TextColor(pal.muted)
			if ui.Button(c.Key(prefix+"-retry"), tl("重试")).Clicked() {
				p.img.retry(key)
			}
		})
	} else {
		zoomBtn := ui.ButtonBase(c.Key(prefix + "-zoom")).Absolute().Top(0).Bottom(0).Left(0).Right(0).
			Center().Cursor(ui.CursorPointer).FocusRing(false).Label(tl("查看原图"))
		zoomBtn.Children(func() {
			switch {
			case bmp != nil:
				ui.Image(c, bmp).Absolute().Top(0).Bottom(0).Left(0).Right(0).Fit(ui.Contain).PassThrough()
			case g.index == 0:
				pluginGalleryCover(c, p, g, "图片载入中…")
			default:
				ui.Text(c, tl("图片载入中…")).TextColor(pal.muted).PassThrough()
			}
		})
		if zoomBtn.Clicked() {
			urls := make([]string, 0, n)
			for _, im := range g.images {
				urls = append(urls, im.URL)
			}
			a.openPluginPicViewer(p, urls, g.index)
		}
	}
	if n < 2 {
		return
	}
	ui.Box(c).Absolute().Bottom(12).Right(12).Radius(14).Padding(5, 11).Background(ui.RGBA(0, 0, 0, 0.58)).PassThrough().Children(func() {
		rawText(c, fmt.Sprintf("%d / %d", g.index+1, n)).FontSize(12).FontWeight(boldWeight(600)).TextColor(white)
	})
	if isInsPlugin(p) {
		dots := min(n, 10)
		start := 0
		if n > dots {
			start = min(max(0, g.index-dots/2), n-dots)
		}
		ui.Row(c).Absolute().Bottom(14).Left(0).Right(0).Justify(ui.Center).Gap(5).PassThrough().Children(func() {
			for i := range dots {
				ui.Box(c).Size(6, 6).Radius(3).Background(onOff(start+i == g.index, insBlue, ui.RGBA(255, 255, 255, 0.48)))
			}
		})
	}
	for _, nav := range []struct {
		delta int
		icon  *ui.SVG
		label string
	}{{-1, iconBack, "上一张"}, {1, iconNext, "下一张"}} {
		next := g.index + nav.delta
		if next < 0 || next >= n {
			continue
		}
		side := ui.Box(c).Absolute().Top(0).Bottom(0).Width(44).Center()
		if nav.delta < 0 {
			side.Left(12)
		} else {
			side.Right(12)
		}
		side.Children(func() {
			b := ui.ButtonBase(c.Key(prefix+nav.label)).Size(44, 44).Radius(22).Center().Label(tl(nav.label))
			b.Background(ui.RGBA(0, 0, 0, onOff(b.Hovered(), float32(0.65), 0.42)))
			b.Children(func() { ui.Icon(c, nav.icon).Size(20, 20).TextColor(white) })
			if b.Clicked() {
				g.index = next
			}
		})
	}
}

func (a *app) pluginGalleryTextStage(c *ui.Context, p *pluginApp, prefix string, g *pluginGallery, winH float32) {
	author, avatar, meta := "", g.card.AvatarURL, strings.TrimSpace(g.card.Remarks)
	if len(g.card.Actors) > 0 {
		author = strings.TrimSpace(g.card.Actors[0])
	}
	if g.detail != nil && g.detail.Social != nil {
		s := g.detail.Social
		author = pluginFirstNonEmpty(strings.TrimSpace(s.AuthorName), author)
		avatar = pluginFirstNonEmpty(strings.TrimSpace(s.AuthorAvatar), avatar)
		if t := strings.TrimSpace(s.TimeText); t != "" {
			meta = t
		}
	}
	title := strings.TrimSpace(g.card.Title)
	desc := strings.TrimSpace(g.card.Description)
	bodyMaxH := max(180, winH-topBarHeight-220)

	ui.Column(c.Key(prefix+"-text-stage")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().Padding(64, 44, 36, 44).Children(func() {
		ui.Column(c.Key(prefix+"-text-card")).MaxWidth(560).FillWidth().Padding(26, 30).Gap(14).Radius(18).
			Background(pal.raised).Border(1, pal.cardBorder).Shadow(0, 14, 36, -12, pal.cardShadow).Children(func() {
			if author != "" {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					a.pluginAvatar(c, p, avatar, author, 34)
					ui.Column(c).Gap(2).Shrink(1).MinWidth(0).Children(func() {
						rawText(c, author).FontSize(14.5).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine()
						if meta != "" {
							rawText(c, meta).FontSize(12).TextColor(pal.faint).SingleLine()
						}
					})
				})
			}
			ui.Box(c).Width(28).Height(3).Radius(2).Background(pal.accent)
			ui.Scroll(c.Key(prefix + "-text-body")).MaxHeight(bodyMaxH).FillWidth().Gap(10).Children(func() {
				sameHead := desc != "" && (title == "" || desc == title ||
					strings.HasPrefix(desc, strings.TrimSuffix(title, "…")) ||
					strings.HasPrefix(desc, strings.TrimSuffix(title, "...")))
				if sameHead {
					rawText(c, desc).FontSize(18).LineHeight(1.65).TextColor(pal.strong).Selectable()
				} else {
					if title != "" {
						rawText(c, title).FontSize(19).FontWeight(boldWeight(700)).LineHeight(1.45).TextColor(pal.strong).Selectable()
					}
					if desc != "" {
						rawText(c, desc).FontSize(16).LineHeight(1.65).TextColor(pal.text).Selectable()
					}
				}
			})
		})
	})
}
