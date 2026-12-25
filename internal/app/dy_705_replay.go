package app

import (
	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

func (a *app) creatorTabs(c *ui.Context, p *page) {
	if a.c == nil || p.authorID == "" {
		a.authorWorksHeader(c, p)
		return
	}
	tabs := []string{"作品", "合集", "短剧"}
	if p.user != nil && p.user.UID != "" {
		tabs = append(tabs, "直播回放")
	}
	cur := "作品"
	switch {
	case p.replays:
		cur = "直播回放"
	case p.dramas != nil:
		cur = onOff(p.dramas.creatorMixes, "合集", "短剧")
	}
	ui.Row(c.Key("creator-tabs")).Padding(0, 24, 0, 24).Children(func() {
		ui.Box(c).Padding(0, 0, 10, 0).Children(func() {
			(&settingsUI{c: c}).seg("creator-content", "主页内容", cur, tabs, func(tab string) {
				if tab == cur {
					return
				}
				if p.replays || p.dramas != nil {
					a.back()
				}
				switch tab {
				case "作品":
					return
				case "合集":
					a.openCreatorDramas(a.cur(), true)
				case "短剧":
					a.openCreatorDramas(a.cur(), false)
				case "直播回放":
					base := a.cur()
					if base.user == nil {
						return
					}
					u := *base.user
					client := a.c
					restart := func() dy.Pager[dy.Video] { return client.LiveReplays(u) }
					a.open(&page{title: base.title, authorID: base.authorID, user: base.user, grid: true, replays: true, next: restart(), restart: restart})
				}
			})
		})
		if cur == "作品" {
			a.authorWorksHeader(c, p)
		}
	})
}

func replayDate(v dy.Video) string {
	if v.Created.IsZero() {
		return "日期未知"
	}
	return v.Created.Format("2006-01-02")
}

func (a *app) replayList(c *ui.Context, p *page) {
	a.registerBackToTopList(&p.gridList)
	p.gridList.KeepOffset = true
	ui.List(c.Key("creator-replays"), &p.gridList, len(p.list)+1, func(i int) {
		if i >= len(p.list)-2 && p.msg == "" {
			a.more(p)
		}
		if i == len(p.list) {
			ui.Row(c).Padding(20).Justify(ui.Center).Gap(10).AlignItems(ui.Center).Children(func() {
				text := "载入中…"
				switch {
				case p.msg != "":
					text = p.msg
					if ui.Button(c.Key("retry-replays"), tl("重试")).Clicked() {
						p.msg = ""
						a.more(p)
					}
				case p.done && i == 0:
					text = "暂无可播放的直播回放"
				case p.done:
					text = "没有更多了"
				}
				ui.Text(c, tl(text)).FontSize(13).TextColor(pal.muted)
			})
			return
		}
		v := p.list[i].v
		ui.Column(c.Key(v.ID)).Padding(0, barGutter, 8, 24).Children(func() {
			if i == 0 || replayDate(p.list[i-1].v) != replayDate(v) {
				ui.Text(c, tl(replayDate(v))).FontSize(15).FontWeight(boldWeight(700)).TextColor(pal.strong).Margin(10, 0, 8, 0)
			}
			b := ui.ButtonBase(c.Key("play")).Row().Label(rawStr(v.Desc)).AlignItems(ui.Center).Justify(ui.Start).Gap(14).Padding(8).Radius(12)
			if b.Hovered() {
				b.Background(pal.hover)
			}
			b.Children(func() {
				ui.Box(c).Size(160, 90).Radius(8).Clip().Background(pal.well).Children(func() {
					if bmp := a.img.getSized(v.Cover, coverEdge); bmp != nil {
						ui.Image(c, bmp).Fill().Fit(ui.Cover)
					}
					ui.Box(c).Absolute().Right(5).Bottom(5).Radius(4).Padding(2, 5).Background(ui.RGBA(0, 0, 0, 0.65)).Children(func() {
						ui.Text(c, tl(lengthLabel(v))).FontSize(12).TextColor(white)
					})
				})
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(8).Children(func() {
					ui.Text(c, rawStr(v.Desc)).FontSize(14).FontWeight(boldWeight(600)).TextColor(pal.strong).MaxLines(2)
					if !v.Created.IsZero() {
						ui.Text(c, rawStr(v.Created.Format("15:04"))).FontSize(12).TextColor(pal.muted)
					}
				})
			})
			if b.Clicked() {
				a.play(p, i)
			}
		})
	}).Grow(1)
}
