package app

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/plugin"
	"douyin/internal/yt"
	"github.com/egoist/mygo/ui"
)

// webURLPattern finds the web addresses written in a text. Chinese words run
// on after an address without a space, so only what an address may hold counts.
var webURLPattern = regexp.MustCompile(`https?://[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)

// webURLSpans is where the web addresses in text are, the punctuation that
// ends a sentence left out.
func webURLSpans(text string) [][2]int {
	var out [][2]int
	for _, m := range webURLPattern.FindAllStringIndex(text, -1) {
		link := strings.TrimRight(text[m[0]:m[1]], ".,;:!?)]'")
		if _, rest, _ := strings.Cut(link, "://"); rest != "" {
			out = append(out, [2]int{m[0], m[0] + len(link)})
		}
	}
	return out
}

// webLink has el, a link to raw shown in the channel from, open it when
// clicked (followLink), and gives it a menu to open it elsewhere.
func (a *app) webLink(el ui.Element, from appMode, raw string) {
	el.ContextMenu(func(m *ui.Menu) {
		if a.browser.on && !a.linksInBrowser && a.linkNamesContent(raw) {
			if m.Item(tl("在后台新标签页打开")).Chosen() {
				a.browserOpenOmnibox(raw, true)
			}
		}
		if m.Item(tl("在外部浏览器打开")).Chosen() {
			a.openInBrowser(raw)
		}
		if m.Item(tl("复制链接")).Chosen() {
			if err := copyText(raw); err != nil {
				a.toast = "复制失败：" + err.Error()
			}
		}
	})
	if el.Clicked() {
		a.followLink(from, raw, el.ClickModifiers())
	}
}

// followLink opens raw, a link clicked in the channel from. What from itself
// shows opens there. What another channel or an installed plugin shows opens
// in that one, unless 设置 leaves such links to the browser. Anything else goes
// to the browser, and so does every link clicked with Alt held.
func (a *app) followLink(from appMode, raw string, mods ui.Modifiers) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	if mods&ui.Alt != 0 {
		a.openInBrowser(raw)
		return
	}
	resolve := a.shortLinkResolver(from, raw)
	if resolve == nil {
		a.followFullLink(from, raw, mods)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		to, err := resolve(ctx, raw)
		a.post(func() {
			if err != nil || to == "" {
				to = raw
			}
			a.followFullLink(from, to, mods)
		})
	}()
}

// shortLinkResolver is what reads the short link raw through to where it
// leads, nil when raw is not one or would go to the browser anyway.
func (a *app) shortLinkResolver(from appMode, raw string) func(context.Context, string) (string, error) {
	switch {
	case bili.IsShortLink(raw) && (from == modeBili || !a.linksInBrowser):
		if b := a.ensureBili(); b != nil && b.svc != nil {
			return b.svc.ResolveShortLink
		}
	case dy.IsShortLink(raw) && (from == modeDouyin || !a.linksInBrowser):
		if a.c != nil {
			return a.c.ResolveShortLink
		}
	}
	return nil
}

func (a *app) followFullLink(from appMode, raw string, mods ui.Modifiers) {
	if !a.linksInBrowser && a.browser.on && mods&ui.Cmd != 0 && a.linkNamesContent(raw) {
		a.browserOpenOmnibox(raw, true)
		return
	}
	switch {
	case from == modeBili && a.biliOpenLink(raw):
	case from == modeDouyin && a.mode == modeDouyin && a.openDouyinLink(raw):
	case a.linksInBrowser || !a.linkNamesContent(raw):
		a.openInBrowser(raw)
	default:
		// A plugin's own links stay in the pane they were clicked in.
		if id, _, _, _, ok := a.matchPluginURL(raw); ok && from == pluginMode(id) {
			a.pluginSearch(id, raw)
			return
		}
		a.browserOpenOmnibox(raw, false)
	}
}

// linkNamesContent reports whether raw is the address of something a channel
// or an installed plugin shows: a video, a book, a person. A site's other
// pages, which browserOpenOmnibox would search for, are not.
func (a *app) linkNamesContent(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	at := u.Path + "?" + u.RawQuery
	switch {
	case hostMatchesDomain(host, "bilibili.com"):
		return bili.ExtractBVID(raw) != "" || browserBiliAVRe.MatchString(u.Path) ||
			biliLivePattern.MatchString(raw) || biliSpacePattern.MatchString(raw) ||
			biliEPPattern.MatchString(u.Path) || biliSSPattern.MatchString(u.Path) ||
			host == "search.bilibili.com" && u.Query().Get("keyword") != ""
	case hostMatchesDomain(host, "youtube.com") || host == "youtu.be" || hostMatchesDomain(host, "youtube-nocookie.com"):
		return yt.ExtractVideoID(raw) != ""
	case hostMatchesDomain(host, "douyin.com") || hostMatchesDomain(host, "iesdouyin.com"):
		if m := dyUserLink.FindStringSubmatch(u.Path); m != nil && m[1] != "self" {
			return true
		}
		return dyVideoLink.MatchString(at) || douyinLiveRoom(raw) != ""
	case hostMatchesDomain(host, "tiktok.com"):
		return browserTikTokVideoRe.MatchString(u.Path) || browserTikTokUserRe.MatchString(u.Path)
	case hostMatchesDomain(host, "fanqienovel.com"):
		return browserFanqieBookRe.MatchString(at)
	case strings.Contains(host, "hongguo"):
		return browserHongguoIDRe.MatchString(at)
	}
	id, itemID, _, _, ok := a.matchPluginURL(raw)
	if !ok || itemID == "" {
		return false
	}
	// These sites give their lists, articles and people IDs that look like a
	// post's, which the plugin would open as one.
	m, _ := a.pluginReg.Manifest(id)
	switch m.Layout {
	case plugin.LayoutTimeline:
		if strings.EqualFold(id, "reddit") || hostMatchesDomain(host, "reddit.com") || hostMatchesDomain(host, "redd.it") {
			return strings.Contains(u.Path, "/comments/") || hostMatchesDomain(host, "redd.it")
		}
		return strings.Contains(u.Path, "/status/")
	case plugin.LayoutWaterfall:
		return !strings.HasPrefix(u.Path, "/user/")
	}
	return true
}

// douyinLiveRoom is the room a live.douyin.com address names, "" for others.
func douyinLiveRoom(raw string) string {
	if m := browserDouyinLiveRe.FindStringSubmatch(raw); m != nil && liveRoomCode.MatchString(m[1]) {
		return m[1]
	}
	return ""
}
