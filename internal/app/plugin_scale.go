package app

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

// plugin_scale.go is the 显示大小 of a timeline (MyTwitter) or feed
// (MyZhihu) plugin: the content lays out at one of pluginScalePresets,
// saved per plugin in <profile>/<id>-<layout>-ui.json. Lengths are written
// at 100% and pass through tlPx/tlFont.

var pluginScalePresets = []int{100, 110, 120, 125}

type pluginUIScale struct {
	pct    int
	loaded bool
}

type pluginUIPrefs struct {
	ScalePct int `json:"scalePct,omitempty"`
}

func tlPx(base, scale float32) float32 {
	return float32(math.Round(float64(base * scale)))
}

func tlFont(base, scale float32) float32 {
	return float32(math.Round(float64(base*scale)*2)) / 2
}

// defaultScalePct is 100% for the split-pane feed reader (MyZhihu) and 120%
// for timeline plugins (MyTwitter).
func (p *pluginApp) defaultScalePct() int {
	if p != nil && p.manifest.Layout == plugin.LayoutFeed {
		return 100
	}
	return 120
}

func (p *pluginApp) normalizeScalePct(pct int) int {
	for _, v := range pluginScalePresets {
		if pct == v {
			return pct
		}
	}
	return p.defaultScalePct()
}

func (p *pluginApp) uiScalePct() int {
	if p == nil || p.ui.pct <= 0 {
		return p.defaultScalePct()
	}
	return p.normalizeScalePct(p.ui.pct)
}

func (p *pluginApp) uiScale() float32 {
	return float32(p.uiScalePct()) / 100.0
}

func (a *app) pluginUIPrefsPath(p *pluginApp) string {
	if a == nil || p == nil || strings.TrimSpace(p.id) == "" {
		return ""
	}
	dir := strings.TrimSpace(a.pluginProfileDir())
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, p.id+"-"+string(p.manifest.Layout)+"-ui.json")
}

func (a *app) ensurePluginUIPrefsLoaded(p *pluginApp) {
	if p == nil || p.ui.loaded {
		return
	}
	p.ui.loaded = true
	path := a.pluginUIPrefsPath(p)
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var prefs pluginUIPrefs
	if json.Unmarshal(raw, &prefs) == nil && prefs.ScalePct > 0 {
		p.ui.pct = p.normalizeScalePct(prefs.ScalePct)
	}
}

func (a *app) setPluginUIScalePct(p *pluginApp, pct int) {
	if p == nil {
		return
	}
	pct = p.normalizeScalePct(pct)
	p.ui.loaded = true
	p.ui.pct = pct
	path := a.pluginUIPrefsPath(p)
	if path == "" {
		return
	}
	data, err := json.Marshal(pluginUIPrefs{ScalePct: pct})
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// pluginScaleToggle is a compact pill showing the scale that steps to the
// next preset.
func (a *app) pluginScaleToggle(c *ui.Context, p *pluginApp, key string) {
	s := p.uiScale()
	curPct := p.uiScalePct()
	lbl := fmt.Sprintf("%d%%", curPct)
	h := tlPx(28, s)
	b := ui.ButtonBase(c.Key(key)).Height(h).PaddingX(tlPx(9, s)).Radius(h / 2).
		Center().FocusRing(false).Label(tl("显示大小"))
	b.Background(onOff(b.Hovered(), pal.hover, pal.pillBg)).Border(1, pal.hairline).Children(func() {
		rawText(c, lbl).FontSize(tlFont(11.5, s)).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine()
	})
	if b.Clicked() {
		next := pluginScalePresets[0]
		for i, v := range pluginScalePresets {
			if v == curPct {
				next = pluginScalePresets[(i+1)%len(pluginScalePresets)]
				break
			}
		}
		a.setPluginUIScalePct(p, next)
	}
}
