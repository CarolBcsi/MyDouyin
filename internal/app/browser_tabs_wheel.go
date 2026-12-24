package app

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// 修饰键 + 鼠标滚轮切换标签页 (#1208): with the key chosen held, the wheel
// switches to the next tab to the right as it turns down, the one to the
// left as it turns up, or the other way round if reversed. Ctrl, when 允许
// Ctrl + 鼠标滚轮缩放界面 (#965) is on too, switches tabs only over a tab
// bar and zooms everywhere else; Alt and Shift, or Ctrl alone, switch over
// the whole window.

// browserWheelKey is the key that, held, has the wheel switch tabs.
type browserWheelKey string

const (
	browserWheelOff   browserWheelKey = ""
	browserWheelCtrl  browserWheelKey = "ctrl"
	browserWheelAlt   browserWheelKey = "alt"
	browserWheelShift browserWheelKey = "shift"
)

// browserWheelKeys are its choices with their labels, in the order shown.
var browserWheelKeys = []struct {
	key   browserWheelKey
	label string
}{
	{browserWheelOff, "关闭"},
	{browserWheelCtrl, "Ctrl"},
	{browserWheelAlt, "Alt"},
	{browserWheelShift, "Shift"},
}

func normalizeBrowserWheelKey(s string) browserWheelKey {
	for _, k := range browserWheelKeys {
		if string(k.key) == s {
			return k.key
		}
	}
	return browserWheelOff
}

// held reports whether mods are k and nothing else. Ctrl takes ⌘ too on
// macOS, as the wheel's zoom does.
func (k browserWheelKey) held(mods ui.Modifiers) bool {
	var want ui.Modifiers
	switch k {
	case browserWheelCtrl:
		want = ui.Ctrl | ui.Cmd
	case browserWheelAlt:
		want = ui.Alt
	case browserWheelShift:
		want = ui.Shift
	default:
		return false
	}
	return mods&want != 0 && mods&^want == 0
}

func init() {
	for zh, en := range map[string]string{
		"漫画滚轮缩放已使用 Ctrl，请选 Alt、Shift 或先关闭漫画滚轮缩放": "Comic zoom uses Ctrl. Choose Alt or Shift, or turn off comic zoom first.",

		"修饰键 + 鼠标滚轮切换标签页": "Modifier + Mouse Wheel Switches Tabs",
		"按住所选按键滚动滚轮切到相邻标签页：向下滚切到右侧下一个，向上滚切到左侧上一个": "Hold the chosen key and turn the wheel to switch to a neighboring tab: down for the next tab to the right, up for the previous one to the left",
		"修饰键 + 鼠标滚轮切换标签页选择":     "Modifier + mouse wheel switches tabs selection",
		"反转滚轮切换方向":              "Reverse Wheel Switching Direction",
		"向上滚切到右侧下一个，向下滚切到左侧上一个": "Up switches to the next tab to the right, down to the previous one to the left",
		"反转滚轮切换方向开关":            "Reverse wheel switching direction toggle",
		"与 Ctrl + 滚轮缩放界面同时开启":   "Also On: Ctrl + Wheel Zooms the Interface",
		"鼠标在标签栏上时 Ctrl + 滚轮切换标签页，在窗口其他位置仍缩放界面；想在整个窗口都能切换，可改用 Alt 或 Shift": "Over a tab bar, Ctrl + wheel switches tabs; anywhere else in the window it still zooms. To switch from anywhere, choose Alt or Shift instead",
	} {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}

// windowWheel takes ev if it is a wheel turn the whole window answers, as
// set: switching tabs or zooming. The comic canvas takes its own zoom first.
func (a *app) windowWheel(ev ui.InputEvent) bool {
	if ev.Kind == ui.InputScroll {
		a.stopHoverPreview()
	}
	return a.browserWheelSwitch(ev, false) || a.zoomWheel(ev)
}

// browserTabBarWheel is the wheel over a tab bar, where Ctrl switches tabs
// even while it zooms the window elsewhere.
func (a *app) browserTabBarWheel(ev ui.InputEvent) bool {
	return a.browserWheelSwitch(ev, true)
}

// browserWheelSwitch takes ev if it is a wheel turn with the key chosen
// held, while there are tabs to switch between, and switches. A touchpad's
// small moves add up to a notch (wheelZoomNotch) before they switch, and
// its fling's momentum switches none, so that a light swipe goes one tab.
func (a *app) browserWheelSwitch(ev ui.InputEvent, overTabBar bool) bool {
	key := a.browser.wheelKey
	if ev.Kind != ui.InputScroll || !a.browser.on || len(a.browser.tabs) < 2 || !key.held(ev.Mods) {
		return false
	}
	if key == browserWheelCtrl && a.wheelZoom && !overTabBar {
		return false
	}
	d := ev.DY
	if d == 0 {
		d = ev.DX // macOS sends Shift's wheel sideways
	}
	if ev.Momentum || d == 0 {
		return true
	}
	if ev.Precise {
		a.browser.wheelAcc += d
		if math.Abs(float64(a.browser.wheelAcc)) < wheelZoomNotch {
			return true
		}
		d, a.browser.wheelAcc = a.browser.wheelAcc, 0
	}
	step := onOff(d > 0, 1, -1)
	if a.browser.wheelReverse {
		step = -step
	}
	a.cycleBrowserTab(step)
	return true
}

// browserWheelSwitchRows are its choice and, chosen, its direction, under
// 浏览器标签页模式 in 设置.
func (a *app) browserWheelSwitchRows(s *settingsUI) {
	c := s.c
	note := onOff(a.comicWheelZoom, "漫画滚轮缩放已使用 Ctrl，请选 Alt、Shift 或先关闭漫画滚轮缩放", "按住所选按键滚动滚轮切到相邻标签页：向下滚切到右侧下一个，向上滚切到左侧上一个")
	s.row("修饰键 + 鼠标滚轮切换标签页", note, func() {
		cur := browserWheelKeys[0].label
		opts := make([]string, len(browserWheelKeys))
		for i, k := range browserWheelKeys {
			opts[i] = k.label
			if k.key == a.browser.wheelKey {
				cur = k.label
			}
		}
		s.seg("browserWheelSwitchKey", "修饰键 + 鼠标滚轮切换标签页选择", cur, opts, func(v string) {
			for _, k := range browserWheelKeys {
				if k.label == v && !(k.key == browserWheelCtrl && a.comicWheelZoom) {
					a.browser.wheelKey = k.key
				}
			}
			a.saveSettings()
			a.redraw()
		})
	})
	if a.browser.wheelKey == browserWheelOff {
		return
	}
	s.row("反转滚轮切换方向", "向上滚切到右侧下一个，向下滚切到左侧上一个", func() {
		if ui.Switch(c.Key("browserWheelSwitchReverse"), &a.browser.wheelReverse).Label(tl("反转滚轮切换方向开关")).Changed() {
			a.saveSettings()
		}
	})
	if a.browser.wheelKey == browserWheelCtrl && a.wheelZoom {
		s.row("与 Ctrl + 滚轮缩放界面同时开启", "鼠标在标签栏上时 Ctrl + 滚轮切换标签页，在窗口其他位置仍缩放界面；想在整个窗口都能切换，可改用 Alt 或 Shift", nil)
	}
}
