package app

import "github.com/egoist/mygo/ui"

// pictureFailed says, on the box of the picture im keeps by key, that it
// failed: that it loads while it is asked for again, then that a press asks
// once more (retryPicture).
func pictureFailed(c *ui.Context, im *images, key string, color ui.Color) {
	if !im.failedAt(key) {
		return
	}
	ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Padding(4).Center().PassThrough().Children(func() {
		ui.Text(c, tl(onOff(im.gaveUp(key), "图片加载失败，点击重试", "图片载入中…"))).FontSize(12.5).TextColor(color).TextAlign(ui.Center)
	})
}

// retryPicture asks again for the picture im keeps by key, on a press on its
// box, and reports whether the press was for that.
func retryPicture(im *images, key string) bool {
	if !im.gaveUp(key) {
		return false
	}
	im.retry(key)
	return true
}
