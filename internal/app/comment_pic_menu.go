package app

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"douyin/internal/dy"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

var (
	writeCommentPicClipboard = func(d transfer.Data) error { return mygo.Clipboard.Write(d) }
	saveCommentPicDialog     = func(opts mygo.SaveDialogOptions) (string, error) { return mygo.Dialog.Save(opts) }
	readClipboardFiles       = func() ([]string, error) { return mygo.Clipboard.ReadFiles() }
)

func commentPicSaveBase(commentID string, idx int) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(commentID) {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
		if b.Len() >= 24 {
			break
		}
	}
	if b.Len() == 0 {
		if idx > 0 {
			return fmt.Sprintf("comment-%d", idx+1)
		}
		return "comment"
	}
	return fmt.Sprintf("comment-%s-%d", b.String(), idx+1)
}

func (a *app) openCommentPicViewer(img *images, pics []dy.CommentPic, idx int, saveBase string) {
	a.openPicViewer(img, pics, idx)
	if a.picViewer.open {
		a.picViewer.fromComment = true
		if saveBase != "" {
			a.picViewer.saveBase = saveBase
		}
	}
}

func (a *app) commentPicThumbMenu(el ui.Element, cm dy.Comment, idx int) {
	if idx < 0 || idx >= len(cm.Pics) {
		return
	}
	pic := cm.Pics[idx]
	fullURL := pic.Full()
	saveBase := commentPicSaveBase(cm.ID, idx)
	setToast := func(msg string) { a.toast = msg }
	el.ContextMenu(func(m *ui.Menu) {
		if m.Item(tl("查看大图")).Chosen() {
			a.openCommentPicViewer(a.img, cm.Pics, idx, saveBase)
		}
		if fullURL != "" {
			if m.Item(tl("复制图片")).Chosen() {
				a.copyCommentPic(a.img, fullURL, setToast)
			}
			if m.Item(tl("图片另存为…")).Chosen() {
				a.saveCommentPicToFile(&a.picViewer, a.img, fullURL, "保存评论图片", saveBase, a.win, setToast)
			}
			if m.Item(tl("在浏览器中打开")).Chosen() {
				a.openInBrowser(fullURL)
			}
		}
		if a.mode == modeDouyin && pic.CanCollectSticker() {
			if m.Item(tl("添加到表情")).Chosen() && !a.picViewer.collecting {
				a.collectCommentSticker(&a.picViewer, pic)
			}
		}
	})
}

func (a *app) commentPicPreviewMenu(el ui.Element, v *picViewer, pic dy.CommentPic, fullURL string, parent *mygo.Window, setToast func(string)) {
	if v == nil || fullURL == "" {
		return
	}
	el.ContextMenu(func(m *ui.Menu) {
		if m.Item(tl("复制图片")).Chosen() {
			a.copyCommentPic(v.img, fullURL, setToast)
		}
		if m.Item(tl("图片另存为…")).Chosen() {
			a.saveCommentPic(v, fullURL, parent, setToast)
		}
		if m.Item(tl("在浏览器中打开")).Chosen() {
			a.openInBrowser(fullURL)
		}
		if v.fromComment && m.Item(tl("查看原评论")).Chosen() {
			v.open = false
		}
		if a.mode == modeDouyin && v == &a.picViewer && v.img == a.img && pic.CanCollectSticker() {
			if m.Item(tl("添加到表情")).Chosen() && !v.collecting {
				a.collectCommentSticker(v, pic)
			}
		}
	})
}

func (a *app) saveCommentPicToFile(v *picViewer, im *images, rawURL, saveTitle, saveBase string, parent *mygo.Window, setToast func(string)) {
	if im == nil || rawURL == "" {
		return
	}
	if v != nil {
		if v.saving {
			return
		}
		v.saving = true
	}
	if parent == nil {
		parent = a.win
	}
	if saveTitle == "" {
		saveTitle = "保存评论图片"
	}
	if saveBase == "" {
		saveBase = "comment"
	}
	go func() {
		finish := func(msg string) {
			a.post(func() {
				if v != nil {
					v.saving = false
				}
				if msg != "" {
					setToast(msg)
				}
			})
		}
		data, err := im.fetch(rawURL)
		if err != nil {
			finish("下载图片失败：" + err.Error())
			return
		}
		ext := guessImageExt(rawURL, data)
		dest, err := saveCommentPicDialog(mygo.SaveDialogOptions{
			Parent:      parent,
			Title:       tl(saveTitle),
			DefaultPath: saveBase + ext,
		})
		if err != nil {
			finish("保存失败：" + err.Error())
			return
		}
		if dest == "" {
			finish("")
			return
		}
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			finish("保存失败：" + err.Error())
			return
		}
		finish("已保存图片")
	}()
}

func isClipboardImageExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
		return true
	}
	return false
}

// isClipboardImageText reports whether text accompanying a clipboard image is
// likely an image URL, file path, or filename rather than normal prose.
func isClipboardImageText(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.ContainsAny(s, "\r\n") {
		return false
	}
	if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "file") {
		if isClipboardImageExt(filepath.Ext(u.Path)) {
			return true
		}
	}
	return isClipboardImageExt(filepath.Ext(s))
}

func (a *app) pasteCommentImage(sh *sheet, pasted string) bool {
	if sh == nil || sh.draft.sending {
		return false
	}
	files := clipboardPictures(pasted, 1)
	if len(files) == 0 {
		return false
	}
	a.attachCommentImageBytes(sh, files[0].data, files[0].name, true)
	return true
}

type pictureFile struct {
	name string
	data []byte
}

// clipboardPictures returns up to limit pictures of the clipboard, pasted
// being its text.
func clipboardPictures(pasted string, limit int) []pictureFile {
	var out []pictureFile
	// 1. Copied local image file(s) from Windows Explorer / macOS Finder / copyCommentPic.
	if readClipboardFiles != nil {
		if files, err := readClipboardFiles(); err == nil {
			for _, f := range files {
				if len(out) == limit || !isClipboardImageExt(filepath.Ext(f)) {
					continue
				}
				if raw, err := os.ReadFile(f); err == nil && len(raw) > 0 {
					out = append(out, pictureFile{filepath.Base(f), raw})
				}
			}
		}
	}
	// 2. Bitmap / PNG on clipboard (screenshots, browser "Copy image", WeChat/QQ).
	// Allow image paste when clipboard text is empty or only an image URL/filename.
	if len(out) > 0 || pasted != "" && !isClipboardImageText(pasted) {
		return out
	}
	if raw := readClipboardImage(); len(raw) > 0 {
		out = append(out, pictureFile{"clipboard.png", raw})
	}
	return out
}
