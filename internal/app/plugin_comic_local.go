package app

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/comic"
)

// pluginComicLocalState is importing comics from this computer (#1464).
type pluginComicLocalState struct {
	open     bool // choosing between files and a folder
	busy     bool
	removing *pluginComicDetailState // asked about before its copy is deleted
}

func init() {
	for zh, en := range map[string]string{
		"导入本地漫画": "Import local comics",
		"导入中…":   "Importing…",
		"图片会复制一份到书架，导入后可以删除原文件":                   "The pictures are copied to your shelf, so the originals can go afterwards",
		"选择文件（CBZ、ZIP、EPUB）":                      "Choose files (CBZ, ZIP, EPUB)",
		"选择图片文件夹":                                 "Choose a folder of pictures",
		"支持 webp、jpg、png、gif 和 bmp。文件夹里每个子文件夹算一话": "webp, jpg, png, gif and bmp. Each folder inside makes a chapter",
		"漫画文件": "Comic files",
		"移出书架并删除导入的副本？":               "Remove from the shelf and delete the imported copy?",
		"原文件不受影响。如果原文件已经删了，就再也找不回来了。": "The original is left alone. If it is already gone, the comic cannot be recovered.",
		"移出并删除":           "Remove and delete",
		"已导入《%s》":         "Imported “%s”",
		"已导入 %d 部漫画":      "Imported %d comics",
		"，跳过 %d 张无法识别的图片": ", skipping %d unreadable pictures",
		"导入漫画失败：%s":       "Couldn't import the comic: %s",
		"已移出书架，导入的副本已删除":  "Removed from the shelf, and the imported copy deleted",
	} {
		enText[zh] = en
	}
}

func (a *app) pluginComicLocalButton(c *ui.Context, p *pluginApp, prefix string) {
	busy := p.comic.local.busy
	btn := ui.ButtonBase(c.Key(prefix + "-comic-local")).Height(32).PaddingX(12).Gap(6).Radius(16).
		AlignItems(ui.Center).FocusRing(false).Label(tl("导入本地漫画")).Disabled(busy)
	btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder).Children(func() {
		ui.Icon(c, fqIconImport).Size(14, 14).TextColor(pal.text)
		ui.Text(c, tl(onOff(busy, "导入中…", "导入本地漫画"))).FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine()
	})
	if btn.Clicked() {
		p.comic.local.open = true
	}
}

func (a *app) pluginComicLocalDialogs(c *ui.Context, p *pluginApp) bool {
	st := &p.comic.local
	prefix := "pl-" + p.id + "-comic-local"
	dialog := func(open *bool, title string, body func()) {
		panelW, panelH, _ := dialogSafeSize(c, 420, 320, 32, 48)
		ui.DialogBase(c.Key(prefix+"-dialog"), open, func(back, panel ui.Element) {
			back.Background(ui.RGBA(0, 0, 0, 0.5))
			panel.Width(panelW).MaxHeight(panelH).Padding(20, 22).Gap(12).Radius(16).Background(pal.popover).
				Border(1, pal.popoverBd).Shadow(0, 24, 64, -12, pal.cardShadow).Label(tl(title))
			ui.Text(c, tl(title)).FontSize(16).FontWeight(boldWeight(700)).TextColor(pal.strong)
			body()
		})
	}
	switch {
	case st.open:
		dialog(&st.open, "导入本地漫画", func() {
			ui.Text(c, tl("图片会复制一份到书架，导入后可以删除原文件")).FontSize(13).LineHeight(1.5).TextColor(pal.text)
			if ui.Button(c.Key(prefix+"-files"), tl("选择文件（CBZ、ZIP、EPUB）")).Clicked() {
				a.pluginComicImportLocal(p, false)
			}
			if ui.Button(c.Key(prefix+"-folder"), tl("选择图片文件夹")).Clicked() {
				a.pluginComicImportLocal(p, true)
			}
			ui.Text(c, tl("支持 webp、jpg、png、gif 和 bmp。文件夹里每个子文件夹算一话")).FontSize(12).LineHeight(1.5).TextColor(pal.muted)
		})
		return true
	case st.removing != nil:
		open := true
		dialog(&open, "移出书架并删除导入的副本？", func() {
			ui.Text(c, tl("原文件不受影响。如果原文件已经删了，就再也找不回来了。")).FontSize(13).LineHeight(1.5).TextColor(pal.text)
			ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
				if ui.Button(c.Key(prefix+"-keep"), tl("取消")).Clicked() {
					open = false
				}
				if ui.Button(c.Key(prefix+"-remove"), tl("移出并删除")).Clicked() {
					a.pluginComicRemoveLocal(p, st.removing)
					open = false
				}
			})
		})
		if !open {
			st.removing = nil
		}
		return true
	}
	return false
}

// pluginComicImportLocal picks comic files, or a folder of pictures, and
// copies them onto the shelf.
func (a *app) pluginComicImportLocal(p *pluginApp, folder bool) {
	mgr := pluginComicManager(p)
	if mgr == nil || p.comic.local.busy {
		return
	}
	p.comic.local.open, p.comic.local.busy = false, true
	opts := mygo.OpenDialogOptions{Parent: a.win, Title: tl("导入本地漫画"), Multiple: true, Directory: folder}
	if !folder {
		opts.Filters = []mygo.FileFilter{{Name: tl("漫画文件"), Extensions: []string{"cbz", "zip", "epub"}}}
	}
	open := fqOpenDialogFn
	go func() {
		paths, err := open(opts)
		var done []comic.ShelfEntry
		skipped := 0
		for _, path := range paths {
			entry, n, ierr := mgr.ImportLocal(context.Background(), path)
			if ierr != nil {
				err = fmt.Errorf("%s：%w", filepath.Base(path), ierr)
				continue
			}
			done = append(done, entry)
			skipped += n
		}
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			p.comic.local.busy = false
			if len(done) > 0 {
				msg := tl(fmt.Sprintf("已导入《%s》", done[0].Title))
				if len(done) > 1 {
					msg = tl(fmt.Sprintf("已导入 %d 部漫画", len(done)))
				}
				if skipped > 0 {
					msg += tl(fmt.Sprintf("，跳过 %d 张无法识别的图片", skipped))
				}
				a.toast = msg
				a.pluginLoadHomeFor(p, false)
			}
			if err != nil {
				a.toast = "导入漫画失败：" + err.Error()
			}
		})
	}()
}

// pluginComicRemoveLocal takes an imported comic off the shelf with its copy,
// and leaves its page, which has nothing left to open.
func (a *app) pluginComicRemoveLocal(p *pluginApp, st *pluginComicDetailState) {
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	if err := mgr.RemoveFromShelf(st.sourceKey, st.comicID); err != nil {
		a.toast = err.Error()
		return
	}
	p.hist.Remove(st.card.ID)
	st.inShelf = false
	if top := p.top(); top != nil && top.comicDetail == st {
		a.pluginPopFor(p)
	}
	a.toast = "已移出书架，导入的副本已删除"
	a.pluginLoadHomeFor(p, false)
}
