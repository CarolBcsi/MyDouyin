package app

// enTextComicReader1300: English strings for desktop comic reader strip width margins (#1300).
var enTextComicReader1300 = map[string]string{
	"条漫宽度":     "Strip width",
	"宽度 %d%%":  "Width %d%%",
	"条漫排版宽度":   "Strip reading width",
	"留白 %d%%":  "Margin %d%%",
	"收窄条漫宽度":   "Narrow strip width",
	"加宽条漫宽度":   "Widen strip width",
	"条漫阅读宽度滑块": "Strip reading width slider",

	"Ctrl + 滚轮缩放漫画": "Ctrl + wheel zooms comics",
	"漫画滚轮缩放开关":      "Comic wheel zoom toggle",
	"在漫画画布上缩放，放大后拖动查看，Ctrl + 0 还原。macOS 也可用 ⌘": "Zoom over the comic, drag to pan and press Ctrl + 0 to reset. On macOS you can also use ⌘.",
	"请先将滚轮切换标签页改为 Alt、Shift 或关闭":               "First change wheel tab switching to Alt, Shift or Off",
}

func init() {
	enText = mergeEnText(enText, enTextComicReader1300)
}
