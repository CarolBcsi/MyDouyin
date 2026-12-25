package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
)

type railButtonSpec struct {
	id, label, note string
	extra           bool // not on the rail until it is asked for
}

// railButtons are the buttons of the video's rail that 设置 takes off it or
// puts on it (#1570), top to bottom. The author and 更多 always stay.
var railButtons = []railButtonSpec{
	{id: "like", label: "点赞"},
	{id: "comments", label: "评论"},
	{id: "collects", label: "收藏"},
	{id: "share", label: "分享"},
	{id: "download", label: "下载", note: "一键下载当前视频或图文，不必打开「更多」", extra: true},
	{id: "listen", label: "听抖音"},
}

// railShows reports whether the rail has the button id.
func (a *app) railShows(id string) bool {
	i := slices.IndexFunc(railButtons, func(b railButtonSpec) bool { return b.id == id })
	return i >= 0 && railButtons[i].extra == a.railFlipped[id]
}

// parseRailFlipped reads a settings file's buttons that are not as railButtons
// has them.
func parseRailFlipped(saved []string) map[string]bool {
	var out map[string]bool
	for _, b := range railButtons {
		if slices.Contains(saved, b.id) {
			if out == nil {
				out = map[string]bool{}
			}
			out[b.id] = true
		}
	}
	return out
}

func (a *app) railSettings(s *settingsUI) {
	s.disclosure("rail-buttons", "右侧功能栏", "选择视频右侧显示哪些按钮，TikTok 同样生效；作者头像和「更多」始终显示", "", false, &a.settingsRailOpen, func() {
		for _, b := range railButtons {
			s.row(b.label, b.note, func() {
				on := a.railShows(b.id)
				if ui.Switch(s.c.Key("rail:"+b.id), &on).Label(tl("显示 " + b.label)).Changed() {
					if a.railFlipped == nil {
						a.railFlipped = map[string]bool{}
					}
					if on == b.extra {
						a.railFlipped[b.id] = true
					} else {
						delete(a.railFlipped, b.id)
					}
					a.shareOpen = false // its panel goes with 分享
				}
			})
		}
	})
}

// railDownload is the rail's 下载, as 更多's.
func (a *app) railDownload(c *ui.Context, s *slot, icon float32) {
	label, ic := "下载", iconDownload
	switch {
	case s.saved == "保存中…":
		label = "保存中…"
	case strings.HasPrefix(s.saved, "已存到"):
		label, ic = "已下载", iconCheck
	}
	b := railAction(c, "download", ic, icon, label, label, white)
	a.keyBadge(c, b, actDownload)
	if !canSave(s) {
		b.Opacity(0.55)
	}
	if b.Clicked() {
		a.downloadKey(s)
	}
}
