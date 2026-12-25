package app

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

// pluginInputMode controls what ↑/↓ keys or the stage wheel do during plugin playback (#1224).
type pluginInputMode string

const (
	pluginInputDefault pluginInputMode = ""
	pluginInputStep    pluginInputMode = "step"
	pluginInputVolume  pluginInputMode = "volume"
	pluginInputScroll  pluginInputMode = "scroll" // the wheel alone: the page scrolls under a timeline's video (#1539)
)

const pluginTimelineWheelNote = "鼠标停在帖子的视频上时，滚轮默认滚动界面，也可以改为调节音量；按住 Alt 滚动临时改为另一种操作"

type pluginInputPrefs struct {
	UpDown pluginInputMode `json:"upDown,omitempty"`
	Wheel  pluginInputMode `json:"wheel,omitempty"`
}

func normalizePluginInputMode(raw pluginInputMode) pluginInputMode {
	return onOff(raw == pluginInputStep || raw == pluginInputVolume, raw, pluginInputDefault)
}

func normalizePluginWheelMode(raw pluginInputMode) pluginInputMode {
	return onOff(raw == pluginInputScroll, raw, normalizePluginInputMode(raw))
}

func normalizePluginInputPrefs(in map[string]pluginInputPrefs) map[string]pluginInputPrefs {
	var out map[string]pluginInputPrefs
	for id, pref := range in {
		id = strings.TrimSpace(id)
		p := pluginInputPrefs{UpDown: normalizePluginInputMode(pref.UpDown), Wheel: normalizePluginWheelMode(pref.Wheel)}
		if id == "" || p == (pluginInputPrefs{}) {
			continue
		}
		if out == nil {
			out = map[string]pluginInputPrefs{}
		}
		out[id] = p
	}
	return out
}

func (m pluginInputMode) label() string {
	switch m {
	case pluginInputStep:
		return "切换视频"
	case pluginInputVolume:
		return "调节音量"
	case pluginInputScroll:
		return "滚动界面"
	default:
		return "跟随默认"
	}
}

func (a *app) pluginInputPref(id string) pluginInputPrefs {
	if a == nil {
		return pluginInputPrefs{}
	}
	p := a.pluginInputPrefs[strings.TrimSpace(id)]
	return pluginInputPrefs{UpDown: normalizePluginInputMode(p.UpDown), Wheel: normalizePluginWheelMode(p.Wheel)}
}

func (a *app) setPluginInputPref(id string, pref pluginInputPrefs) {
	if id = strings.TrimSpace(id); a == nil || id == "" {
		return
	}
	p := pluginInputPrefs{UpDown: normalizePluginInputMode(pref.UpDown), Wheel: normalizePluginWheelMode(pref.Wheel)}
	if p == (pluginInputPrefs{}) {
		delete(a.pluginInputPrefs, id)
		return
	}
	if a.pluginInputPrefs == nil {
		a.pluginInputPrefs = map[string]pluginInputPrefs{}
	}
	a.pluginInputPrefs[id] = p
}

func (a *app) pluginUpDownOverrideFor(p *pluginApp) pluginInputMode {
	if p == nil {
		return pluginInputDefault
	}
	return a.pluginInputPref(p.id).UpDown
}

// pluginEffectiveWheelMode is what the wheel does over the picture. In a
// timeline the video is part of a post that scrolls, so unless the user chose
// otherwise the wheel scrolls it (#1539); 网页全屏 and 全屏 have nothing to scroll.
func (a *app) pluginEffectiveWheelMode(p *pluginApp) pluginInputMode {
	if p == nil {
		return pluginInputVolume
	}
	inPost := pluginIsTimeline(p) && !a.theater
	if w := a.pluginInputPref(p.id).Wheel; w != "" && (w != pluginInputScroll || inPost) {
		return w
	}
	if inPost {
		return pluginInputScroll
	}
	return onOff(pluginIsWaterfall(p) && !a.theater, pluginInputStep, pluginInputVolume)
}

func (a *app) pluginNoteStageWheel(p *pluginApp, workID string, g *pluginGallery) func(ui.InputEvent) bool {
	step := a.pluginNoteWheel(p, workID, g)
	if p == nil || a.pluginInputPref(p.id).Wheel != pluginInputVolume {
		return step
	}
	vol := a.volumeWheel(a.nudgeVolume)
	return func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll && ev.Mods&ui.Alt != 0 {
			return step(ev)
		}
		return vol(ev)
	}
}

func (a *app) pluginStageWheelStep(p *pluginApp, pl *pluginPlayer) func(ui.InputEvent) bool {
	if pluginIsWaterfall(p) && len(pl.episodes) <= 1 {
		return a.pluginNoteWheel(p, pl.card.ID, nil)
	}
	return func(ev ui.InputEvent) bool {
		if a.windowWheel(ev) {
			return true
		}
		if ev.Kind != ui.InputScroll || ev.DY == 0 {
			return false
		}
		if delta := p.wf.wheel.step(ev, a.clockNow(), noteWheelWait); delta != 0 {
			a.pluginStepEpisodeFor(p, delta)
		}
		return true
	}
}

func (a *app) pluginInputControlRow(c *ui.Context, key, pluginID string) {
	pref := a.pluginInputPref(pluginID)
	upDown := []pluginInputMode{pluginInputDefault, pluginInputStep, pluginInputVolume}
	wheel := upDown
	if slices.ContainsFunc(a.pluginManifests(), func(m plugin.Manifest) bool {
		return m.ID == pluginID && m.Layout == plugin.LayoutTimeline
	}) {
		wheel = []pluginInputMode{pluginInputDefault, pluginInputScroll, pluginInputVolume, pluginInputStep}
	}
	pick := func(title, subkey, a11y string, cur *pluginInputMode, modes []pluginInputMode) {
		labels := make([]string, len(modes))
		for i, m := range modes {
			labels[i] = m.label()
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl(title)).FontSize(11.5).TextColor(pal.muted).SingleLine()
			val := cur.label()
			if trSelect(c.Key(key+subkey), &val, labels).Width(104).Label(tl(a11y)).Changed() {
				for i, l := range labels {
					if l == val {
						*cur = modes[i]
						a.setPluginInputPref(pluginID, pref)
						break
					}
				}
			}
		})
	}
	ui.Row(c.Key(key)).Wrap().Gap(10).AlignItems(ui.Center).Children(func() {
		pick("↑/↓ 键", "-updown", "插件 ↑/↓ 键行为选择", &pref.UpDown, upDown)
		pick("画面滚轮", "-wheel", "插件画面滚轮行为选择", &pref.Wheel, wheel)
	})
}
