package app

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo"
)

// fakeSizedWindow is a window that keeps what the layout asks of it. Its
// content fills it, as under macOS' hidden title bar.
type fakeSizedWindow struct {
	maximized, fullScreen, minimized bool
	sizes                            [][2]int
}

func (w *fakeSizedWindow) IsMaximized() bool             { return w.maximized }
func (w *fakeSizedWindow) IsFullScreen() bool            { return w.fullScreen }
func (w *fakeSizedWindow) IsMinimized() bool             { return w.minimized }
func (w *fakeSizedWindow) SetMinimumSize(int, int)       {}
func (w *fakeSizedWindow) Bounds() mygo.Rectangle        { return mygo.Rectangle{} }
func (w *fakeSizedWindow) ContentBounds() mygo.Rectangle { return mygo.Rectangle{} }
func (w *fakeSizedWindow) SetSize(width, height int) {
	w.sizes = append(w.sizes, [2]int{width, height})
}
func (w *fakeSizedWindow) SetContentSize(width, height int) { w.SetSize(width, height) }

// #1007: a window maximized while 推荐 plays, then restored too small for
// the regular layout (网页全屏 comes on by itself), goes back to the size
// the user gave the normal window once 网页全屏 is left by hand, not to the
// maximized frame: a normal window that large hangs past the screen, its
// edges out of reach of a drag until full screen and back healed it.
func TestWindowSize1007LeavingTheaterRestoresTheNormalWindowsSize(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 3)}})
	win := &fakeSizedWindow{}
	a.syncWindowSize(win, 1200, 800, 1) // the user's window
	win.maximized = true
	a.syncWindowSize(win, 1920, 1040, 1)
	win.maximized = false
	a.syncWindowSize(win, 900, 560, 1) // restored, smaller than the regular layout needs
	if !a.theater || !a.autoTheater {
		t.Fatalf("shrunk while playing: theater %v, auto %v, want 网页全屏 on its own", a.theater, a.autoTheater)
	}
	if len(win.sizes) != 0 {
		t.Fatalf("in 网页全屏 the window was sized %v", win.sizes)
	}

	a.escape() // out of 网页全屏, as Esc or a back press does
	a.syncWindowSize(win, 900, 560, 1)
	if want := [][2]int{{1200, 800}}; len(win.sizes) != 1 || win.sizes[0] != want[0] {
		t.Fatalf("out of 网页全屏 the window was sized %v, want %v", win.sizes, want)
	}
}

// #1007: a maximized window whose view is smaller than the regular layout
// (a small display, or 界面大小 zoomed) keeps its maximized state when
// 网页全屏 is left: sizing it would have left a maximized window of a
// normal window's size, which no drag on its edges resizes.
func TestWindowSize1007MaximizedWindowIsNeverSized(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 3)}})
	win := &fakeSizedWindow{}
	a.syncWindowSize(win, 1200, 800, 1)
	win.maximized = true
	a.syncWindowSize(win, 1024, 550, 1.25)
	if !a.theater {
		t.Fatal("a maximized window too small for the layout: no 网页全屏 while playing")
	}
	a.escape()
	for range 3 {
		a.syncWindowSize(win, 1024, 550, 1.25)
	}
	if len(win.sizes) != 0 {
		t.Fatalf("the maximized window was sized %v", win.sizes)
	}

	win.maximized = false // restored by the user: the layout sizes it again
	a.syncWindowSize(win, 1024, 550, 1.25)
	if want := [2]int{1500, 1000}; len(win.sizes) != 1 || win.sizes[0] != want {
		t.Fatalf("restored, the window was sized %v, want %v", win.sizes, want)
	}
}

// A full-screen window's frame is not the regular layout's size either.
func TestWindowSize1007FullScreenFrameIsNotTheRegularSize(t *testing.T) {
	t.Parallel()
	a := withRoots(&app{pages: []*page{stub("推荐", 3)}})
	win := &fakeSizedWindow{}
	a.syncWindowSize(win, 1200, 800, 1)
	win.fullScreen = true
	a.syncWindowSize(win, 1920, 1080, 1) // a frame before 网页全屏 follows full screen
	if a.regularSize != [2]int{1200, 800} {
		t.Fatalf("regular size = %v after full screen, want the normal window's 1200x800", a.regularSize)
	}
}

// winSizedWindow is a window as Windows has it: whole pixels, sizes in DIPs
// at the display's scale, and invisible resize borders at its left, right
// and bottom that count in its bounds and its least size, not its content.
type winSizedWindow struct {
	fakeSizedWindow
	scale                    float64
	left, top, right, bottom int // px
	frameW, frameH           int // px
	minW, minH               int // DIPs
	sized                    int // times the layout sized it
}

func newWinSizedWindow(scale float64) *winSizedWindow {
	border := int(math.Round(8 * scale))
	return &winSizedWindow{scale: scale, frameW: 2 * border, frameH: border}
}

func (w *winSizedWindow) px(dip int) int { return int(math.Round(float64(dip) * w.scale)) }
func (w *winSizedWindow) dip(px int) int { return int(math.Round(float64(px) / w.scale)) }

func (w *winSizedWindow) Bounds() mygo.Rectangle {
	return mygo.Rectangle{Width: w.dip(w.right - w.left), Height: w.dip(w.bottom - w.top)}
}

func (w *winSizedWindow) ContentBounds() mygo.Rectangle {
	return mygo.Rectangle{Width: w.dip(w.right - w.left - w.frameW), Height: w.dip(w.bottom - w.top - w.frameH)}
}

func (w *winSizedWindow) SetMinimumSize(width, height int) { w.minW, w.minH = width, height }

func (w *winSizedWindow) resize(width, height int) {
	w.sized++
	w.right, w.bottom = w.left+max(width, w.px(w.minW)), w.top+max(height, w.px(w.minH))
}

func (w *winSizedWindow) SetSize(width, height int) { w.resize(w.px(width), w.px(height)) }
func (w *winSizedWindow) SetContentSize(width, height int) {
	w.resize(w.px(width)+w.frameW, w.px(height)+w.frameH)
}

// view is the size a frame of the view zoomed by z has.
func (w *winSizedWindow) view(z float32) (float32, float32) {
	return float32(float64(w.right-w.left-w.frameW)/w.scale) / z, float32(float64(w.bottom-w.top-w.frameH)/w.scale) / z
}

// #1417: at its least size on Windows, dragging the left or the top edge out
// moved the whole window with the pointer, and the right and bottom ones did
// nothing: the invisible borders left the content smaller than the regular
// layout needs, and every frame sized the window back. Each step places the
// window as Windows' sizing loop does, from the rectangle the drag began with.
func TestWindowSize1417DraggingAnEdgeOutOfTheLeastSize(t *testing.T) {
	t.Parallel()
	type edge struct{ dx, dy int }
	edges := map[string]edge{
		"left": {-1, 0}, "right": {1, 0}, "top": {0, -1}, "bottom": {0, 1},
		"top left": {-1, -1}, "top right": {1, -1}, "bottom left": {-1, 1}, "bottom right": {1, 1},
	}
	for _, scale := range []float64{1, 1.25, 1.5, 1.75, 2} {
		for _, z := range uiScales {
			for name, e := range edges {
				t.Run(fmt.Sprintf("%v/%v/%s", scale, z, name), func(t *testing.T) {
					a := &app{} // the regular layout, nothing playing
					win := newWinSizedWindow(scale)
					win.left, win.top = 3000, 3000
					win.SetSize(int(1300*z), int(900*z))
					frame := func() {
						w, h := win.view(z)
						a.syncWindowSize(win, w, h, z)
					}
					drag := func(by int) {
						l, tp, r, b := win.left, win.top, win.right, win.bottom
						for d := 0; d != by; d += by / max(by, -by) {
							win.left, win.top, win.right, win.bottom = l, tp, r, b
							if w := max(r-l+d*max(e.dx, -e.dx), win.px(win.minW)); e.dx < 0 {
								win.left = r - w
							} else {
								win.right = l + w
							}
							if h := max(b-tp+d*max(e.dy, -e.dy), win.px(win.minH)); e.dy < 0 {
								win.top = b - h
							} else {
								win.bottom = tp + h
							}
							want := [4]int{win.left, win.top, win.right, win.bottom}
							frame()
							if got := [4]int{win.left, win.top, win.right, win.bottom}; got != want {
								t.Fatalf("dragged by %d px the window went to %v, want %v", d, got, want)
							}
						}
					}
					frame()
					drag(-int(900 * scale * float64(z))) // in, well past the least size
					// The other sides at their least too, as after a corner's drag.
					win.right, win.bottom = win.left+win.px(win.minW), win.top+win.px(win.minH)
					win.sized = 0
					for range 3 {
						frame()
					}
					if win.sized != 0 {
						t.Fatalf("at rest at its least size the window was sized %d times", win.sized)
					}
					drag(400)
				})
			}
		}
	}
}
