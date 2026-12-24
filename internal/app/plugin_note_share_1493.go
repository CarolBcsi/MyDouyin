package app

import (
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

// xhsNoteURL is the web page of a 小红书 note, "" for another plugin's work.
// Its ID is xhs:<note>:<xsec_token> (encodeNoteID in the plugin): without the
// token the site shows the note to nobody.
func xhsNoteURL(workID string) string {
	rest, ok := strings.CutPrefix(strings.TrimSpace(workID), "xhs:")
	note, token, _ := strings.Cut(rest, ":")
	if !ok || note == "" {
		return ""
	}
	link := "https://www.xiaohongshu.com/explore/" + url.PathEscape(note)
	if token, err := url.PathUnescape(token); err == nil && token != "" {
		link += "?xsec_token=" + url.QueryEscape(token) + "&xsec_source=pc_search"
	}
	return link
}

func (a *app) copyNoteLink(link, title string) {
	text, done := link, "已复制笔记链接，粘贴给朋友即可打开"
	if title = strings.TrimSpace(title); title != "" {
		text, done = title+"\n"+link, "已复制标题和链接，粘贴给朋友即可打开"
	}
	if err := copyText(text); err != nil {
		a.toast = "复制失败：" + err.Error()
		return
	}
	a.toast = done
}

// noteShareMenu is what sharing a note offers besides a click's 复制链接.
func (a *app) noteShareMenu(m *ui.Menu, link, title string) {
	if m.Item(tl("复制笔记链接")).Chosen() {
		a.copyNoteLink(link, "")
	}
	if strings.TrimSpace(title) != "" && m.Item(tl("复制标题和链接")).Chosen() {
		a.copyNoteLink(link, title)
	}
	if m.Item(tl("在浏览器中打开")).Chosen() {
		a.openInBrowser(link)
	}
}

// noteCardMenu is a waterfall card's right click: its link, where the plugin
// has one, and its cover.
func (a *app) noteCardMenu(el ui.Element, p *pluginApp, card plugin.CatalogCard, title string) {
	link := xhsNoteURL(card.ID)
	if link == "" {
		a.coverMenu(el, p.img, card.PosterURL, p.id, title, card.ID)
		return
	}
	el.ContextMenu(func(m *ui.Menu) {
		a.noteShareMenu(m, link, card.Title)
		if p.img != nil && strings.TrimSpace(card.PosterURL) != "" {
			m.Separator()
			if m.Item(tl("下载封面")).Chosen() {
				a.downloadCover(card.PosterURL, p.id, title, card.ID, p.img.fetch)
			}
		}
	})
}
