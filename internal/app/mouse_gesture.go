package app

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// Mouse gestures (#1130), as Edge has them: with 鼠标手势 on in 设置, the
// right button held down and dragged draws strokes, and its release does
// what they stand for: ← goes back, → forward or to the next video, ↑ to
// the top of the list or the video before, ↓ loads the page anew. Until
// the pointer moves gestureThreshold from where it went down nothing is
// taken, so a right click still does what it did: the picture's action
// (#963), a cover's quick preview (#917), a menu. Once it is a gesture, the
// release's click is not one (mouseGesture.took). Esc, another button, or
// the pointer brought back to where it began cancels it.

// gestureThreshold is how far, in DIPs, the held right button moves for a
// gesture to begin, and for each stroke after it to count.
const gestureThreshold = 36

type gestureDir byte

const (
	gestureLeft  gestureDir = 'L'
	gestureRight gestureDir = 'R'
	gestureUp    gestureDir = 'U'
	gestureDown  gestureDir = 'D'
)

func (d gestureDir) arrow() string {
	switch d {
	case gestureLeft:
		return "←"
	case gestureRight:
		return "→"
	case gestureUp:
		return "↑"
	}
	return "↓"
}

type gestureAction uint8

const (
	gestureNone gestureAction = iota
	gestureBack
	gestureForward
	gestureTop
	gestureRefresh
)

// gestureActions are the gestures there are, one stroke each; strokes in
// another order are none.
var gestureActions = map[gestureDir]struct {
	act   gestureAction
	label string
}{
	gestureLeft:  {gestureBack, "返回上一层"},
	gestureRight: {gestureForward, "前进 / 下一个"},
	gestureUp:    {gestureTop, "回到顶部 / 上一个"},
	gestureDown:  {gestureRefresh, "刷新"},
}

// mouseGesture is the right button's press as it is drawn, in the window's
// DIPs.
type mouseGesture struct {
	held     bool
	start    ui.Point
	anchor   ui.Point // where the stroke being drawn began
	at       ui.Point
	strokes  []gestureDir
	canceled bool
	// took is set as the release of a gesture comes, before the element
	// pressed hears of it, and stays until the next press: its right
	// click is no click.
	took bool
}

// active is whether the press became a gesture: the HUD shows, and its
// release is not a click.
func (g *mouseGesture) active() bool { return len(g.strokes) > 0 }

// press takes a press of button at p: the right button starts a gesture;
// another, while one is held, cancels it.
func (g *mouseGesture) press(button int, p ui.Point) {
	g.took = false
	if g.held {
		g.cancel()
		return
	}
	if button == 1 {
		*g = mouseGesture{held: true, start: p, anchor: p, at: p}
	}
}

// cancel gives up the gesture held: its release does nothing, and is still
// no click once it began.
func (g *mouseGesture) cancel() {
	if g.held {
		g.canceled = true
	}
}

// move takes the pointer at p while the right button is held.
func (g *mouseGesture) move(p ui.Point) {
	if !g.held || g.canceled {
		return
	}
	g.at = p
	if g.active() && dist(p, g.start) < gestureThreshold/2 {
		g.canceled = true // brought back to where it began
		return
	}
	dx, dy := p.X-g.anchor.X, p.Y-g.anchor.Y
	if math.Hypot(float64(dx), float64(dy)) < gestureThreshold {
		return
	}
	d := gestureDown
	switch {
	case math.Abs(float64(dx)) >= math.Abs(float64(dy)) && dx < 0:
		d = gestureLeft
	case math.Abs(float64(dx)) >= math.Abs(float64(dy)):
		d = gestureRight
	case dy < 0:
		d = gestureUp
	}
	if n := len(g.strokes); n == 0 || g.strokes[n-1] != d {
		g.strokes = append(g.strokes, d)
	}
	g.anchor = p
}

// release takes the release of button at p, and returns what the gesture
// does: gestureNone for a click, a canceled gesture or strokes that make
// none.
func (g *mouseGesture) release(button int, p ui.Point, canceled bool) gestureAction {
	if !g.held || button != 1 {
		return gestureNone
	}
	if !canceled {
		g.move(p)
	}
	act, began := g.action(), g.active()
	if canceled || g.canceled {
		act = gestureNone
	}
	*g = mouseGesture{took: began}
	return act
}

// action is what the strokes drawn do.
func (g *mouseGesture) action() gestureAction {
	if len(g.strokes) != 1 {
		return gestureNone
	}
	return gestureActions[g.strokes[0]].act
}

// hud is what the HUD says: the strokes, and what letting go does.
func (g *mouseGesture) hud() (arrows, label string) {
	for _, d := range g.strokes {
		arrows += d.arrow()
	}
	switch {
	case g.canceled:
		return arrows, "已取消"
	case g.action() == gestureNone:
		return arrows, "无对应手势"
	}
	return arrows, gestureActions[g.strokes[0]].label
}

func dist(a, b ui.Point) float32 {
	return float32(math.Hypot(float64(a.X-b.X), float64(a.Y-b.Y)))
}

// gestureInput takes the window's input, as root observes it ahead of the
// element it goes to.
func (a *app) gestureInput(ev ui.InputEvent) {
	if !a.mouseGestures {
		return
	}
	at := ui.Point{X: ev.X, Y: ev.Y}
	switch ev.Kind {
	case ui.InputPointerDown:
		a.gesture.press(ev.Button, at)
	case ui.InputPointerUp:
		a.runGesture(a.gesture.release(ev.Button, at, ev.Canceled))
	}
}

// gestureFrame follows the held right button in a pass, and shows the HUD
// of a gesture over root.
func (a *app) gestureFrame(c *ui.Context, root ui.Element) {
	g := &a.gesture
	if !g.held {
		return
	}
	if !a.mouseGestures || !c.WindowActive() {
		*g = mouseGesture{}
		return
	}
	px, py, _ := root.PointerPosition()
	g.move(ui.Point{X: px, Y: py})
	c.AnimationFrame()
	if g.active() {
		gestureHUD(c, g)
	}
}

// runGesture does act.
func (a *app) runGesture(act gestureAction) {
	switch act {
	case gestureBack:
		if a.browser.on && a.browserTabGoBack() {
			return
		}
		a.escape()
	case gestureForward:
		if a.browser.on && a.browserTabGoForward() {
			return
		}
		if step := a.playerStep(); step != nil {
			step(1)
		}
	case gestureTop:
		if a.backToTop.scrolled() {
			a.backToTop.scrollToTop()
		} else if step := a.playerStep(); step != nil {
			step(-1)
		}
	case gestureRefresh:
		if a.browser.on {
			a.browserReloadActiveTab()
		} else if refresh := a.refreshFunc(); refresh != nil {
			refresh()
		}
	default:
		return
	}
	a.redraw()
}

// gestureHUD draws the trail from where the gesture began to the pointer,
// and its arrows and action in a pill by the pointer. The pointer passes
// through to what is under it.
func gestureHUD(c *ui.Context, g *mouseGesture) {
	arrows, label := g.hud()
	color := onOff(g.canceled || g.action() == gestureNone, pal.muted, pal.accent)
	start, at := g.start, g.at
	ui.Box(c.Key("mouse-gesture")).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(95).PassThrough().
		Draw(func(p *ui.Painter, r ui.Rect) {
			var line ui.Path
			p.StrokePath(line.MoveTo(r.X+start.X, r.Y+start.Y).LineTo(r.X+at.X, r.Y+at.Y), 3, color)
		}).
		Children(func() {
			ui.Row(c.Key("mouse-gesture-hud")).Absolute().Left(at.X+18).Top(at.Y+18).Gap(8).Padding(8, 14).
				AlignItems(ui.Center).Radius(18).Background(pal.popover).Border(1, pal.popoverBd).
				Shadow(0, 4, 12, -2, pal.dockShadow).PassThrough().Children(func() {
				ui.Text(c, tl(arrows)).FontSize(18).FontWeight(boldWeight(700)).TextColor(color).PassThrough()
				ui.Text(c, tl(label)).FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.strong).PassThrough()
			})
		})
}
