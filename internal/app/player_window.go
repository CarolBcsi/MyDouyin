package app

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// hidePlayerTitleBar gives a separate player window (MyBili's, MyLive's, the
// detached split) no title bar of its own: the minimize, maximize and close
// buttons sit in the row the window draws at its top, barH tall, as in the
// main window, rather than in a second row above it (#1531).
func hidePlayerTitleBar(o *mygo.WindowOptions, barH int) {
	o.TitleBarStyle = mygo.TitleBarHidden
	o.TitleBarHeight = barH
	o.TrafficLightPosition = &mygo.Point{X: 14, Y: (barH - 14) / 2}
}

// syncPlayerTitleBar keeps those buttons as tall as the row, whose height
// zoom scales, and legible on what is under them.
func syncPlayerTitleBar(w *mygo.Window, barH int, zoom float32, dark bool) {
	if w == nil {
		return
	}
	w.SetTitleBarHeight(int(float32(barH)*zoom + 0.5))
	w.SetWindowButtonsTheme(onOff(dark, mygo.ThemeDark, mygo.ThemeLight))
}

// playerTitleRow makes row a player window's title bar: it drags the window
// and keeps clear of the window's buttons, zero in full screen.
func playerTitleRow(c *ui.Context, row ui.Element, padRight, padLeft float32) ui.Element {
	bar := c.TitleBar()
	return row.Padding(0, padRight+bar.Right, 0, padLeft+bar.Left).DragWindow()
}
