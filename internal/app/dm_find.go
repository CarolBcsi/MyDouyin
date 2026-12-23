package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// Search the open chat's in-memory messages. Recent inbox polls may replace
// the tail while a history request is in flight.
type dmFind struct {
	query, applied     string
	hits               []int
	current, scanned   int
	focus, reveal      bool
	cursor             uint64
	busy, done, failed bool
}

func (f *dmFind) selected() int {
	if f == nil || len(f.hits) == 0 {
		return -1
	}
	return f.hits[f.current]
}

func (f *dmFind) mark(row ui.Element, i int) {
	if f.selected() != i {
		return
	}
	row.Background(pal.accent.Alpha(0.16)).Radius(8)
	if f.reveal {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollCenter})
		f.reveal = false
	}
}

func (f *dmFind) move(delta int) {
	if n := len(f.hits); n > 0 {
		f.current = (f.current + delta + n) % n
		f.reveal = true
	}
}

func (f *dmFind) update(ch *dy.Chat, works map[string]dy.Video, me string) {
	if f.query == f.applied && f.scanned == len(ch.Msgs) {
		return
	}
	previous := f.selected()
	changed := f.query != f.applied
	f.applied, f.scanned = f.query, len(ch.Msgs)
	f.hits = f.hits[:0]
	words := strings.Fields(strings.ToLower(f.query))
	if len(words) == 0 {
		return
	}
	for i, m := range ch.Msgs {
		name := m.Sender.Name
		if m.Mine {
			name = me
		} else if !ch.Group && !m.Tip {
			name = ch.Peer.Name + "\n" + ch.Peer.Nickname
		}
		text := m.Text
		if s := m.Share; s.ID != "" {
			w := works[s.ID]
			text = strings.Join([]string{text, s.Title, s.Comment, s.Commenter, w.Desc, w.Author}, "\n")
		}
		if matchesHistory(words, text, name+"\n"+m.Sender.Nickname) {
			if changed || previous < 0 || i <= previous {
				f.current = len(f.hits)
			}
			f.hits = append(f.hits, i)
		}
	}
	if len(f.hits) > 0 {
		f.current = min(f.current, len(f.hits)-1)
		f.reveal = changed || previous < 0 || f.reveal
	}
}

// Both pages are oldest first. Keep just the prefix before the newer
// window, which can include the anchor again with updated media URLs.
func prependDMHistory(older, recent []dy.Message) []dy.Message {
	if len(recent) == 0 {
		return older
	}
	first := recent[0]
	for i, m := range older {
		if m.Index != 0 && first.Index != 0 {
			if m.Index < first.Index {
				continue
			}
		} else if m.Time.Before(first.Time) {
			continue
		}
		older = older[:i]
		break
	}
	if len(older) == 0 {
		return recent
	}
	return append(older[:len(older):len(older)], recent...)
}

func (a *app) loadEarlierDMs(d *dms, ch dy.Chat, f *dmFind) {
	fetch := a.fetchEarlierDMs
	if fetch == nil && a.c != nil {
		fetch = a.c.OlderMessages
	}
	if fetch == nil || f.busy || f.done {
		return
	}
	gen, cursor := a.acctGen, f.cursor
	if cursor == 0 && len(ch.Msgs) > 0 {
		cursor = ch.Msgs[0].Index
	}
	f.busy, f.failed = true, false
	go func() {
		older, next, err := fetch(ch, cursor)
		a.post(func() {
			if a.dms != d || d.find != f || a.acctGen != gen || d.open < 0 || d.open >= len(d.chats) || d.chats[d.open].ID != ch.ID {
				return
			}
			f.busy, f.failed = false, err != nil
			if err != nil {
				return
			}
			f.cursor, f.done = next, next == 0 || next == cursor
			current := &d.chats[d.open]
			before := len(current.Msgs)
			current.Msgs = prependDMHistory(older, current.Msgs)
			added := len(current.Msgs) - before
			if added > 0 {
				for i := range f.hits {
					f.hits[i] += added
				}
				f.update(current, d.works, a.me.Name)
				// Continue at the closest newly loaded match, if there is one.
				for i, index := range f.hits {
					if index >= added {
						break
					}
					f.current = i
				}
				f.reveal = true
			}
		})
	}()
}

func (a *app) dmFindBar(c *ui.Context, d *dms, ch *dy.Chat, f *dmFind) {
	closeBar := func() { d.find = nil }
	ui.Row(c.Key("dm-find")).Padding(4, 8).Gap(3).AlignItems(ui.Center).Children(func() {
		in := ui.TextInput(c.Key("query"), &f.query).Grow(1).MinWidth(0).Height(30).Label(tl("聊天关键词")).Placeholder(tl("消息、昵称或分享标题")).OnShortcut(0, ui.KeyEscape, closeBar).OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEnter || k.Mods != 0 && k.Mods != ui.Shift {
				return false
			}
			f.move(onOff(k.Mods == ui.Shift, -1, 1))
			return true
		})
		if f.focus {
			in.Focus()
			f.focus = false
		}
		f.update(ch, d.works, a.me.Name)
		if f.query != "" {
			ui.Text(c, fmt.Sprintf("%d/%d", min(f.current+1, len(f.hits)), len(f.hits))).FontSize(12).TextColor(pal.muted)
		}
		if iconButton(c.Key("prev"), iconChevronUp, 14, pal.muted, "上一个匹配").Clicked() {
			f.move(-1)
			in.Focus()
		}
		if iconButton(c.Key("next"), iconChevronDown, 14, pal.muted, "下一个匹配").Clicked() {
			f.move(1)
			in.Focus()
		}
		if iconButton(c.Key("close"), iconClose, 14, pal.muted, "关闭聊天查找").Clicked() {
			closeBar()
		}
	})
	ui.Row(c.Key("dm-find-history")).Height(30).PaddingX(12).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, tl(fmt.Sprintf("已加载 %d 条", len(ch.Msgs)))).FontSize(12).TextColor(pal.muted).Grow(1)
		switch {
		case f.done || ch.ShortID == 0:
			ui.Text(c, tl(onOff(f.done, "没有更早的消息了", "仅查找已加载消息"))).FontSize(12).TextColor(pal.faint)
		case f.busy:
			ui.Text(c, tl("载入中…")).FontSize(12).TextColor(pal.faint)
		default:
			if ui.Button(c.Key("older"), tl(onOff(f.failed, "加载失败，点击重试", "加载更早消息"))).Clicked() {
				a.loadEarlierDMs(d, *ch, f)
			}
		}
	})
}
