package app

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"douyin/internal/dy"
	"github.com/egoist/mygo/ui"
)

type descLink struct {
	start, end int
	secUID     string
}

var descToken = regexp.MustCompile(webURLPattern.String() + `|[#@][^\s\p{Z}#@，。！？、：；,.!?:;（）()「」『』【】《》<>"“”‘’]+`)

func splitDescLinks(text string, mentions ...dy.Mention) []descLink {
	if len(mentions) > 1 {
		mentions = slices.Clone(mentions)
		slices.SortStableFunc(mentions, func(a, b dy.Mention) int { return a.Start - b.Start })
	}
	var links []descLink
	plain := func(from, to int) {
		for _, loc := range descToken.FindAllStringIndex(text[from:to], -1) {
			start, end := from+loc[0], from+loc[1]
			if text[start] == '@' && start > from {
				prev := text[start-1]
				if prev >= 'a' && prev <= 'z' || prev >= 'A' && prev <= 'Z' || prev >= '0' && prev <= '9' || strings.ContainsRune("._%+-", rune(prev)) {
					continue // an email address
				}
			}
			if text[start] == 'h' {
				spans := webURLSpans(text[start:end])
				if len(spans) == 0 {
					continue
				}
				end = start + spans[0][1]
			}
			links = append(links, descLink{start: start, end: end})
		}
	}
	last := 0
	for _, m := range mentions {
		if m.Start < last || m.End <= m.Start+1 || m.End > len(text) || text[m.Start] != '@' || m.SecUID == "" {
			continue
		}
		plain(last, m.Start)
		links = append(links, descLink{start: m.Start, end: m.End, secUID: m.SecUID})
		last = m.End
	}
	plain(last, len(text))
	return links
}

var (
	descTag      = ui.Hex("#f1c941")
	descTagHover = ui.Hex("#ffd75e")
)

func descLinkInk(kind byte, color ui.Color, hovered bool) ui.Color {
	if kind != '@' {
		return onOff(hovered, descTagHover, descTag)
	}
	return onOff(hovered, white, color)
}

// descText keeps captions and signatures in a single wrapping paragraph.
func (a *app) descText(c *ui.Context, p *page, s *slot, text string, size float32, color, hover ui.Color, hovered *bool) {
	a.descTextAt(c, "", p, s, text, size, 2, color, hover, hovered)
}

// descTextAt renders text with #话题, @某人 and web links clamped to lines (0 for
// unrestricted) and returns the paragraph element so callers can check Truncated().
func (a *app) descTextAt(c *ui.Context, key string, p *page, s *slot, text string, size float32, lines int, color, hover ui.Color, hovered *bool) ui.Element {
	var mentions []dy.Mention
	if s != nil {
		mentions = s.v.Mentions
	}
	links := splitDescLinks(text, mentions...)
	style := func(e ui.Element) ui.Element {
		e = e.FontSize(size).TextColor(color).Selectable()
		if lines > 0 {
			e = e.MaxLines(lines)
		}
		if s != nil {
			e.TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, 0.4))
		}
		return e
	}
	if len(links) == 0 {
		if key != "" {
			return style(ui.Text(c.Key(key), tl(text)))
		}
		return style(ui.Text(c, tl(text)))
	}
	first := links[0].start
	var rt ui.Element
	if key != "" {
		rt = ui.RichText(c.Key(key), ui.Span{Text: text[:first]})
	} else {
		rt = ui.RichText(c, ui.Span{Text: text[:first]})
	}
	return style(rt).Children(func() {
		last := first
		for _, link := range links {
			if last < link.start {
				ui.RichText(c, ui.Span{Text: text[last:link.start]})
			}
			label := text[link.start:link.end]
			b := ui.Link(c.Key("desc-link:"+strconv.Itoa(link.start)), tl(label), "").FontSize(size).
				DecorationColor(ui.RGBA(0, 0, 0, 0))
			over := b.Hovered()
			if s != nil {
				b.TextColor(descLinkInk(label[0], color, over)).TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, 0.4))
			} else {
				b.TextColor(onOff(over, hover, color))
			}
			if over && hovered != nil {
				*hovered = true
			}
			if label[0] == 'h' {
				a.webLink(b, a.mode, label)
			} else if b.Clicked() {
				if label[0] == '#' {
					a.mentionSeq++
					if a.c != nil {
						a.search(label[1:])
					}
				} else {
					a.openDescMention(p, s, strings.TrimSpace(label[1:]), link.secUID)
				}
			}
			last = link.end
		}
		if last < len(text) {
			ui.RichText(c, ui.Span{Text: text[last:]})
		}
	})
}

func (a *app) openDescMention(p *page, s *slot, name, secUID string) {
	a.mentionSeq++
	if secUID != "" {
		a.openAuthor(p, name, secUID)
		return
	}
	if s != nil && s.v.Author == name && s.v.AuthorID != "" {
		a.openAuthorAt(p, name, s.v.AuthorID, s.v.AuthorHandle, s.v)
		return
	}
	if a.c != nil {
		a.searchMention(p, name, a.c.SearchMention)
	}
}

func (a *app) searchMention(p *page, name string, find func(string) (dy.User, error)) {
	seq, mode, gen, idx, client := a.mentionSeq, a.mode, p.gen, p.idx, a.c
	go func() {
		u, err := find(name)
		a.post(func() {
			if a.mentionSeq != seq || a.mode != mode || a.c != client || a.cur() != p || p.gen != gen || p.idx != idx {
				return
			}
			if err == nil && u.ID != "" {
				a.openAuthorHandle(p, u.Name, u.ID, u.Handle)
				return
			}
			if a.c != nil {
				a.search(name)
			}
		})
	}()
}
