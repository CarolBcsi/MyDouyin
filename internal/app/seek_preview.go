package app

import (
	"strings"
	"time"

	"douyin/internal/media"

	"github.com/egoist/mygo/ui"
)

// frameSheetEdge is the most pixels a preview sheet is decoded to a side:
// Bilibili's HD sheets, 4800×2700, come at half their size, a frame 240×135
// for a box at most 200 points wide; every other sheet is smaller and whole.
const frameSheetEdge = 2400

// seekFrameSize is how large the seek tip shows a picture w×h.
func seekFrameSize(w, h int) (tw, th float32) {
	th = 128
	tw = th * float32(w) / float32(h)
	if tw > 200 { // a landscape video's frames
		tw, th = 200, 200*float32(h)/float32(w)
	}
	return tw, th
}

// seekTip is what floats over a progress bar w wide under the pointer, at
// pointer of it, as bilibili.com's: the frame at t from fr, drawn from im, when
// the video has preview frames, and text, its time and what is there, below.
// It is built in the bar's Children.
func seekTip(c *ui.Context, im *images, fr *media.Frames, w, pointer float32, t time.Duration, text string) {
	if im != nil {
		if url, fx, fy, fw, fh, ok := fr.At(t); ok {
			var src ui.Rect
			bmp := im.getSized(url, min(fr.SheetSize(), frameSheetEdge))
			if bmp != nil {
				// A sheet past frameSheetEdge comes scaled down to it, its
				// frames' boxes with it; its full side, the longer, tells by
				// how much. A sheet cut short of the frame, as a last one may
				// be, shows none.
				bw, bh := bmp.Size()
				k := float32(1)
				if fr.SheetSize() > frameSheetEdge && max(bw, bh) >= frameSheetEdge-1 {
					k = max(float32(bw)/float32(fr.Cols*fr.W), float32(bh)/float32(fr.Rows*fr.H))
				}
				src = ui.Rect{X: float32(fx) * k, Y: float32(fy) * k, W: float32(fw) * k, H: float32(fh) * k}
				if src.X+src.W > float32(bw)+0.5 || src.Y+src.H > float32(bh)+0.5 {
					bmp = nil
				}
			}
			if bmp != nil {
				tw, th := seekFrameSize(fw, fh)
				tx := max(0, min(w-tw, w*pointer-tw/2))
				ui.Box(c.Key("seek-frame")).Absolute().Bottom(48).Left(tx).Width(tw).Height(th).Radius(6).Clip().
					Border(1, ui.RGBA(255, 255, 255, 0.6)).PassThrough().Label(tl("预览画面")).Draw(func(p *ui.Painter, r ui.Rect) {
					p.ImageRegion(bmp, src, r, ui.ImageOptions{})
				})
			}
		}
	}
	tipW := float32(60)
	if strings.Contains(text, " · ") { // a chapter or a sponsor segment after the time
		tipW = min(max(120, float32(len([]rune(text))*10+24)), min(280, w))
	}
	x := max(0, min(w-tipW, w*pointer-tipW/2))
	ui.Box(c.Key("seek-tip")).Absolute().Bottom(20).Left(x).Width(tipW).Height(24).PaddingX(8).Radius(6).Center().
		Background(ui.RGBA(0, 0, 0, 0.78)).PassThrough().Children(func() {
		ui.Text(c, tl(text)).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
	})
}

// miniProgress is bilibili.com's thin line along a stage's foot while its
// controls are hidden (#335): how far the video is, at() of dur, without
// moving the mouse, in fill as the bar's played stretch. It fades in as the
// controls (controlsAlpha) fade out; 小窗 leaves it out, and so does 全屏
// (full) with 全屏隐藏进度条 on (#1513).
func (a *app) miniProgress(c *ui.Context, key string, full bool, at func() time.Duration, dur time.Duration, playing bool, controlsAlpha float32, fill ui.Color) {
	if a.pipOn || full && a.fsHideProgress || dur <= 0 || controlsAlpha >= 0.99 {
		return
	}
	ui.Box(c.Key(key)).Absolute().Left(0).Right(0).Bottom(0).Height(3).
		Opacity(1 - controlsAlpha).PassThrough().Label(tl("迷你进度条")).
		Draw(func(p *ui.Painter, r ui.Rect) {
			f := max(0, min(1, float32(at())/float32(dur)))
			if playing {
				p.AnimationFrameRate(progressFPS)
			}
			p.Fill(r, ui.RGBA(255, 255, 255, 0.25), 0)
			p.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * f, H: r.H}, fill, 0)
		})
}
