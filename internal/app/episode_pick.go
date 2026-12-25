package app

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
	"douyin/internal/plugin"
)

func init() {
	enText["选集下载"] = "Pick episodes"
	enText["选择要下载的集数"] = "Pick episodes to download"
	enText["集数，如 1-10、15"] = "Episodes, e.g. 1-10, 15"
	enText["要选中的集数"] = "Episodes to select"
	enText["选中"] = "Select"
	enText["集数要写成 1-10、15 这样"] = "Write episodes like 1-10, 15"
	enText["没有可选的第 %s 集"] = "No episode to select in %s"
	enText["已选 %d 集"] = "%d selected"
}

// episodePick is 选集下载 (#1430), the dialog 红果's dramas and a plugin's
// series share: some of one season's episodes, by their tiles or their
// numbers, to queue as 下载全部 queues them all.
type episodePick struct {
	open   bool
	title  string
	items  []episodePickItem
	chosen map[int]bool // by place in items
	text   string       // the numbers typed
	err    string       // what is wrong with them
	list   ui.ListState
	save   func(chosen []int) // queues items' chosen places, in order
}

type episodePickItem struct {
	num   int
	state string // "已下载" or "下载中": nothing left to pick; "" for the rest
}

// openEpisodePick shows items to pick from, none chosen yet.
func (a *app) openEpisodePick(title string, items []episodePickItem, save func([]int)) {
	a.epPick = episodePick{open: true, title: title, items: items, chosen: map[int]bool{}, save: save}
}

// choose adds the episodes numbered in ranges, those there are to pick.
func (e *episodePick) choose(ranges [][2]int) (found bool) {
	for i, it := range e.items {
		if it.state == "" && slices.ContainsFunc(ranges, func(r [2]int) bool { return it.num >= r[0] && it.num <= r[1] }) {
			e.chosen[i] = true
			found = true
		}
	}
	return found
}

// chooseTyped adds the episodes typed, which stay to be corrected when
// they name none.
func (e *episodePick) chooseTyped() {
	ranges, ok := parseEpisodeRanges(e.text)
	switch {
	case !ok:
		e.err = "集数要写成 1-10、15 这样"
	case !e.choose(ranges):
		e.err = fmt.Sprintf("没有可选的第 %s 集", strings.TrimSpace(e.text))
	default:
		e.text, e.err = "", ""
	}
}

// chosenPlaces is the places in items chosen, in order.
func (e *episodePick) chosenPlaces() []int {
	var out []int
	for i := range e.items {
		if e.chosen[i] {
			out = append(out, i)
		}
	}
	return out
}

var episodeRangeReplacer = strings.NewReplacer("第", "", "集", "", "，", ",", "、", ",", "；", ",", ";", ",",
	"－", "-", "—", "-", "–", "-", "~", "-", "～", "-", "至", "-", "到", "-")

// parseEpisodeRanges reads "1-10、15" as the first and last number of each
// part, the lower first; not ok when a part is no number or range, or there
// is none.
func parseEpisodeRanges(s string) (out [][2]int, ok bool) {
	for _, part := range strings.Split(episodeRangeReplacer.Replace(s), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		lo, hi, isRange := strings.Cut(part, "-")
		from, err := strconv.Atoi(strings.TrimSpace(lo))
		if err != nil || from <= 0 {
			return nil, false
		}
		to := from
		if isRange {
			if to, err = strconv.Atoi(strings.TrimSpace(hi)); err != nil || to <= 0 {
				return nil, false
			}
		}
		out = append(out, [2]int{min(from, to), max(from, to)})
	}
	return out, len(out) > 0
}

// episodePickPill is the 选集下载 beside a drawer's 下载全部.
func episodePickPill(c *ui.Context) bool {
	b := ui.ButtonBase(c).Height(26).PaddingX(10).Radius(13).Center().FocusRing(false).Label(tl("选集下载"))
	b.Background(onOff(b.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder).Children(func() {
		ui.Text(c, tl("选集下载")).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.text).SingleLine()
	})
	return b.Clicked()
}

// hgPickEpisodes opens 选集下载 on eps, all of series', at quality.
func (a *app) hgPickEpisodes(series hg.Series, eps []hg.Episode, quality string) {
	items := make([]episodePickItem, len(eps))
	for i, ep := range eps {
		items[i].num = hgEpisodeNumber(eps, i)
		if j := a.dls().find(platformHongguo, ep.ID); j != nil && (j.cancel != nil || j.queued) {
			items[i].state = "下载中"
		} else if dst, err := hgEpisodeDst(series.Title, items[i].num, len(eps)); err == nil && onDiskFile(dst) {
			items[i].state = "已下载"
		}
	}
	a.openEpisodePick(series.Title, items, func(chosen []int) { a.hgQueueEpisodes(series, eps, chosen, quality) })
}

// pluginPickEpisodes opens 选集下载 on the episodes of pl at indices, the
// season its drawer shows.
func (a *app) pluginPickEpisodes(p *pluginApp, pl *pluginPlayer, indices []int) {
	eps, group := pl.episodes, pluginDownloadGroup(p, pl)
	items := make([]episodePickItem, len(indices))
	for i, idx := range indices {
		items[i].num = pluginEpisodeNum(eps[idx], idx)
		if j, saving := a.pluginDownloadJob(p, strings.TrimSpace(eps[idx].Token)); saving {
			items[i].state = "下载中"
		} else if j != nil && j.Completed && rrSavedFile(j.Dst) != "" {
			items[i].state = "已下载"
		}
	}
	a.openEpisodePick(pluginFirstNonEmpty(pl.detail.Card.Title, pl.card.Title), items, func(chosen []int) {
		picked := make([]plugin.EpisodeItem, len(chosen))
		for i, at := range chosen {
			picked[i] = eps[indices[at]]
			picked[i].Number = items[at].num
		}
		a.pluginQueueEpisodes(p, pl, picked, group)
	})
}

func (a *app) episodePickDialog(c *ui.Context) {
	e := &a.epPick
	if !e.open {
		return
	}
	w, h := a.roomSize(c)
	panelW := min(580, w-32)
	const pad, gap, cellMin = 22, 8, 64
	inner := panelW - 2*pad - barGutter
	cols := max(3, int((inner+gap)/(cellMin+gap)))
	cellW := (inner - float32(cols-1)*gap) / float32(cols)
	rows := (len(e.items) + cols - 1) / cols
	const rowH = 36 + gap
	panelH := min(float32(rows)*rowH+196, 540, h-32)

	ui.DialogBase(c.Key("ep-pick"), &e.open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.5))
		panel.Width(panelW).Height(panelH).Padding(20, pad).Gap(12).Radius(16).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 18, 44, -10, pal.cardShadow).Label(tl("选择要下载的集数"))

		ui.Row(c.Key("ep-pick-head")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, tl("选择要下载的集数")).FontSize(16).FontWeight(boldWeight(700)).TextColor(pal.strong)
				ui.Text(c, rawStr(e.title)).FontSize(12).TextColor(pal.muted).SingleLine()
			})
			if iconButton(c.Key("ep-pick-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				e.open = false
			}
		})

		ui.Row(c.Key("ep-pick-tools")).Gap(8).AlignItems(ui.Center).Children(func() {
			field := ui.Row(c.Key("ep-pick-field")).Height(32).Grow(1).Shrink(1).MinWidth(0).Radius(8).PaddingX(10).
				AlignItems(ui.Center).Background(pal.pillBg).Border(1, onOff(e.err != "", pal.accent, pal.pillBorder))
			field.Children(func() {
				in := ui.TextInputBase(c.Key("ep-pick-input"), &e.text).Grow(1).MinWidth(0).FontSize(13).
					TextColor(pal.text).PlaceholderColor(pal.faint).Placeholder(tl("集数，如 1-10、15")).Label(tl("要选中的集数"))
				if in.Changed() {
					e.err = ""
				}
				if in.Submitted() {
					e.chooseTyped()
				}
			})
			if ui.Button(c.Key("ep-pick-add"), tl("选中")).Disabled(strings.TrimSpace(e.text) == "").Clicked() {
				e.chooseTyped()
			}
			if ui.Button(c.Key("ep-pick-all"), tl("全选")).Clicked() {
				for i, it := range e.items {
					e.chosen[i] = it.state == ""
				}
			}
			if ui.Button(c.Key("ep-pick-invert"), tl("反选")).Clicked() {
				for i, it := range e.items {
					e.chosen[i] = it.state == "" && !e.chosen[i]
				}
			}
		})
		if e.err != "" {
			ui.Text(c, tl(e.err)).FontSize(12).TextColor(pal.accent).SingleLine()
		}

		ui.List(c.Key("ep-pick-list"), &e.list, rows, func(row int) {
			ui.Row(c).Height(rowH).Gap(gap).Children(func() {
				for i := row * cols; i < min(len(e.items), (row+1)*cols); i++ {
					e.tile(c, i, cellW)
				}
			})
		}).Grow(1).MinHeight(0)

		chosen := e.chosenPlaces()
		ui.Row(c.Key("ep-pick-foot")).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl(fmt.Sprintf("已选 %d 集", len(chosen)))).FontSize(12.5).TextColor(pal.muted).SingleLine()
			ui.Spacer(c)
			label := fmt.Sprintf("下载所选 (%d)", len(chosen))
			if ui.Button(c.Key("ep-pick-save"), tl(label)).Disabled(len(chosen) == 0).Clicked() {
				e.open = false
				e.save(chosen)
			}
		})
	})
}

// tile is episode i of the grid, pressed to choose it or not.
func (e *episodePick) tile(c *ui.Context, i int, w float32) {
	it, on := e.items[i], e.chosen[i]
	name := tl(fmt.Sprintf("第%d集", it.num))
	label := name
	if it.state != "" {
		label += " · " + tl(it.state)
	}
	b := ui.ButtonBase(c.Key(fmt.Sprintf("ep-pick:%d", i))).Row().Width(w).Height(36).Gap(4).Radius(8).Center().
		FocusRing(false).Disabled(it.state != "").AccessSelected(on).Label(rawStr(label))
	tc := pal.text
	switch {
	case it.state == "已下载":
		watchedEpisodeFill(b)
		tc = pal.muted
	case it.state != "":
		b.Background(pal.accent.Alpha(0.06)).Border(1, pal.hairline)
		tc = pal.faint
	case on:
		b.Background(pal.accent.Alpha(0.14)).Border(1, pal.accent.Alpha(0.6))
		tc = pal.accent
	default:
		b.Background(onOff(b.Hovered(), pal.hover, pal.pillBg)).Border(1, pal.hairline)
	}
	b.Children(func() {
		switch {
		case it.state == "已下载":
			ui.Icon(c, iconCheck).Size(11, 11).TextColor(tvOKColor)
		case it.state != "":
			ui.Icon(c, iconDownload).Size(11, 11).TextColor(pal.faint)
		}
		ui.Text(c, strconv.Itoa(it.num)).FontSize(13).FontWeight(boldWeight(onOff(on, 700, 500))).TextColor(tc).SingleLine()
	})
	if b.Clicked() {
		e.chosen[i] = !on
	}
}
