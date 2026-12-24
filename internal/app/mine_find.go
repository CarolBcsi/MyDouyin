package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

// A match points into the original playlist. A nil index leaves the grid unfiltered.
type mineFind struct {
	query   string
	hits    []int
	scanned int
}

func (f *mineFind) count(total int) int {
	if f.hits != nil {
		return len(f.hits)
	}
	return total
}

func (f *mineFind) index(i int) int {
	if f.hits != nil {
		return f.hits[i]
	}
	return i
}

func (f *mineFind) bar(c *ui.Context, inset float32, list *ui.ListState, total int, more, busy bool, match func(int, []string) bool, load func()) {
	ui.Row(c.Key("mine-find")).Height(42).PaddingX(inset).Gap(10).AlignItems(ui.Center).Children(func() {
		before := f.query
		ui.Row(c.Key("field")).Width(280).MinWidth(0).Shrink(1).Height(32).Radius(8).Padding(0, 6, 0, 10).Gap(6).AlignItems(ui.Center).Background(pal.searchTint).Border(1, pal.searchBorder).Children(func() {
			ui.Icon(c, iconSearch).Size(13, 13).TextColor(pal.faint)
			ui.TextInputBase(c.Key("in"), &f.query).Grow(1).MinWidth(0).FontSize(13).Label(tl("搜索当前列表")).Placeholder(tl("搜索标题、作者或简介"))
			if f.query != "" && iconButton(c.Key("clear"), iconClose, 11, pal.muted, "清空搜索").Clicked() {
				f.query = ""
			}
		})
		if before != f.query {
			*list = ui.ListState{}
			f.hits = nil
			f.scanned = 0
		}
		label := fmt.Sprintf("已加载 %d 条", total)
		if strings.TrimSpace(f.query) != "" {
			if f.hits == nil || total != f.scanned {
				words := strings.Fields(strings.ToLower(f.query))
				f.hits = make([]int, 0)
				for i := range total {
					if match(i, words) {
						f.hits = append(f.hits, i)
					}
				}
				f.scanned = total
			}
			label = fmt.Sprintf("匹配 %d 条 · 已加载 %d 条", len(f.hits), total)
		}
		ui.Text(c, tl(label)).FontSize(12).TextColor(pal.muted).SingleLine()
		if more && f.hits != nil && ui.Button(c.Key("more"), tl("加载更多")).Disabled(busy).Clicked() {
			load()
		}
	})
}

func (a *app) mineFindBar(c *ui.Context, p *page) {
	if dl := p.dramas; dl != nil {
		if dl.needLogin {
			return
		}
		a.syncCollectedMixesList(dl)
		p.find.bar(c, 24, &dl.gridList, len(dl.items), !dl.done, dl.fetching, func(i int, words []string) bool {
			d := dl.items[i]
			return matchesHistory(words, d.Title+"\n"+d.Desc, d.Author)
		}, func() { a.moreDramas(p) })
		return
	}
	if l := p.music; l != nil {
		p.find.bar(c, 24, &l.list, len(l.items), !l.done, l.fetching, func(i int, words []string) bool {
			return matchesHistory(words, l.items[i].Title, l.items[i].Author)
		}, func() { a.moreMusic(p) })
		return
	}
	p.find.bar(c, 24, &p.gridList, len(p.list), !p.done && p.next != nil, p.fetching, func(i int, words []string) bool {
		v := &p.list[i].v
		return matchesHistory(words, v.Desc+"\n"+v.Mix.Name, v.Author+"\n"+v.AuthorHandle)
	}, func() { a.more(p) })
}
