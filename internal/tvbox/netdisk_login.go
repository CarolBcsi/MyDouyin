package tvbox

import (
	"context"
	"strings"
)

// Finding a subscription's own netdisk login: its config center site, the card
// there that opens the login list, and the netdisk's button in that list.

// NodeText collects all visible text inside a dialog node tree, skipping
// decorative chevrons so clickable group rows get clean labels and matching.
func NodeText(n *CompanionUINode) string {
	if n == nil {
		return ""
	}
	var parts []string
	var walk func(*CompanionUINode)
	walk = func(cur *CompanionUINode) {
		if cur == nil {
			return
		}
		if s := strings.TrimSpace(cur.Text); s != "" && s != "›" && s != ">" {
			parts = append(parts, s)
		}
		for _, ch := range cur.Children {
			walk(ch)
		}
	}
	walk(n)
	return strings.Join(parts, " ")
}

// panAliases are the names spiders such as 饭太硬's and FishConfig give each netdisk.
var panAliases = [][]string{
	{"夸克", "夸父", "QUARK"},
	{"UC", "优汐"},
	{"百度", "嘟嘟", "BAIDU"},
	{"阿里", "阿狸", "ALI"},
	{"115", "PAN115"},
	{"天翼", "189", "TIANYI"},
	{"移动", "139", "YIDONG"},
	{"迅雷", "XUNLEI"},
	{"123", "PAN123"},
	{"光鸭", "GUANGYA"},
}

// NetdiskLine reports whether a line's name is a netdisk's, whose playing may
// ask for a login. Two-letter and numeric names count only as they stand.
func NetdiskLine(flag string) bool {
	name, _, _ := strings.Cut(strings.ToUpper(flag), "#")
	name = strings.TrimSpace(name)
	for _, names := range panAliases {
		for _, alias := range names {
			if name == alias || len(alias) > 3 && strings.Contains(name, alias) {
				return true
			}
		}
	}
	return strings.Contains(name, "网盘") || strings.Contains(name, "云盘")
}

func MatchesPanApp(text, app string) bool {
	upperApp := strings.ToUpper(strings.TrimSpace(app))
	upperTxt := strings.ToUpper(text)
	if upperApp == "" || upperTxt == "" {
		return false
	}
	for _, names := range panAliases {
		appHit := false
		for _, alias := range names {
			if strings.HasPrefix(upperApp, alias) || strings.Contains(upperApp, alias) {
				appHit = true
				break
			}
		}
		if !appHit {
			continue
		}
		for _, alias := range names {
			if strings.Contains(upperTxt, alias) {
				return true
			}
		}
	}
	return false
}

// PanLoginNode finds the clickable login entry of app's netdisk (夸克, UC…)
// inside a spider's login list — both 饭太硬's 「我的夸父- 未登录」 buttons and
// FishConfig's clickable group rows such as 「夸克网盘 扫码登录夸克账号」.
func PanLoginNode(n *CompanionUINode, app string) *CompanionUINode {
	if n == nil {
		return nil
	}
	if n.Clickable {
		txt := NodeText(n)
		if !strings.Contains(txt, "清除") && !strings.Contains(txt, "禁用") &&
			(strings.Contains(txt, "未登录") || strings.Contains(txt, "登录") || strings.Contains(txt, "扫码") || strings.Contains(txt, "授权")) &&
			MatchesPanApp(txt, app) {
			return n
		}
	}
	for _, ch := range n.Children {
		if hit := PanLoginNode(ch, app); hit != nil {
			return hit
		}
	}
	return nil
}

// IsConfigCenterSite reports whether s is a TVBox netdisk config/login
// center (e.g. 王二小's 🐮配置┃中心🐮, 饭太硬's 🗂我的云盘┃配置, or 摸鱼's 🍼┆设置┆中心).
func IsConfigCenterSite(s Site) bool {
	if s.Type != SiteSpider {
		return false
	}
	keyLower := strings.ToLower(strings.TrimSpace(s.Key))
	apiLower := strings.ToLower(strings.TrimSpace(s.API))
	lower := keyLower + " " + apiLower + " " + strings.ToLower(s.Name)
	return strings.Contains(s.Name, "配置") ||
		strings.Contains(s.Name, "设置") ||
		strings.Contains(lower, "panconfig") ||
		strings.Contains(lower, "fishconfig") ||
		strings.Contains(lower, "mydrive") ||
		strings.Contains(lower, "wexconfig") ||
		strings.HasSuffix(apiLower, "config") ||
		strings.HasSuffix(keyLower, "config")
}

// FindLoginCard is the config center's card that opens its netdisk login
// dialog, on its home or the first page of one of its first categories.
func FindLoginCard(ctx context.Context, svc Service, site Site) (Vod, bool) {
	h, err := svc.Home(ctx, site)
	if err != nil {
		return Vod{}, false
	}
	if v, ok := loginCard(h.Items); ok {
		return v, true
	}
	for _, cat := range h.Categories[:min(len(h.Categories), 3)] {
		if p, err := svc.Category(ctx, site, cat.ID, 1, nil); err == nil {
			if v, ok := loginCard(p.Items); ok {
				return v, true
			}
		}
	}
	return Vod{}, false
}

// loginCard finds a login card: an action named Login…, or one titled
// 登入 / 登录 (the 清除…Cookie cards beside it are neither).
func loginCard(items []Vod) (Vod, bool) {
	for _, v := range items {
		if strings.Contains(strings.ToLower(v.Action), "login") || strings.Contains(v.Title, "登入") || strings.Contains(v.Title, "登录") {
			return v, true
		}
	}
	return Vod{}, false
}
