package app

import (
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/hub"
	"douyin/internal/plugin"
)

var iconPencil = strokeIcon(`<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>`)

const bookmarkFolderNameMax = 20

// bookmarkPicker chooses which of the user's own 收藏夹 a work is in (#1367),
// as B站's 添加到收藏夹 does for its own.
type bookmarkPicker struct {
	open     bool
	item     hub.Item
	bili     *biliPlayer // the player it was opened from, whose window shows it; nil for the main window
	selected map[string]bool
	name     string
	err      string
}

func (a *app) openBookmarkPicker(it hub.Item, bp *biliPlayer) {
	if a.hub == nil || strings.TrimSpace(it.ID) == "" {
		return
	}
	p := bookmarkPicker{open: true, item: it, bili: bp, selected: map[string]bool{}}
	for _, f := range a.hub.Folders() {
		p.selected[f.ID] = f.Has(it)
	}
	a.bookmarkPick = p
}

func (a *app) bookmarkPickerCreate() {
	p := &a.bookmarkPick
	f, err := a.hub.CreateFolder(p.name)
	if err != nil {
		p.err = err.Error()
		return
	}
	p.selected[f.ID] = true
	p.name, p.err = "", ""
}

func (a *app) bookmarkPickerSave() {
	p := &a.bookmarkPick
	if strings.TrimSpace(p.name) != "" { // a name typed and not yet added is meant
		if a.bookmarkPickerCreate(); p.err != "" {
			return
		}
	}
	var ids, names []string
	for _, f := range a.hub.Folders() {
		if p.selected[f.ID] {
			ids, names = append(ids, f.ID), append(names, f.Name)
		}
	}
	a.hub.SetBookmarkFolders(p.item, ids)
	a.hubRev++
	p.open = false
	msg := "已加入本地收藏"
	switch {
	case len(names) == 1:
		msg = "已收藏到「" + names[0] + "」"
	case len(names) > 1:
		msg = "已收藏到 " + strconv.Itoa(len(names)) + " 个收藏夹"
	}
	a.biliNotify(p.bili, msg)
}

// bookmarkPickerDialog draws the picker in the window it was opened from:
// win is a detached B站 window's player, nil the main window's.
func (a *app) bookmarkPickerDialog(c *ui.Context, win *biliPlayer) {
	p := &a.bookmarkPick
	from := p.bili
	if from != nil && from.owner == nil {
		from = nil
	}
	if !p.open || a.hub == nil || from != win {
		return
	}
	ui.DialogBase(c.Key("bookmark-picker"), &p.open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.5))
		panel.Width(340).MaxHeight(460).Padding(18, 20).Gap(12).Radius(16).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 18, 44, -10, pal.cardShadow).Label(tl("选择本地收藏夹"))
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("选择本地收藏夹")).FontSize(15).FontWeight(boldWeight(700)).TextColor(pal.strong).Grow(1)
			if iconButton(c.Key("bookmark-picker-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				p.open = false
			}
		})
		rawText(c, hubItemTitle(p.item)).FontSize(12.5).TextColor(pal.muted).SingleLine()
		ui.Box(c).Height(1).Background(pal.hairline)
		if folders := a.hub.Folders(); len(folders) == 0 {
			ui.Text(c, tl("还没有收藏夹，在下面新建一个")).FontSize(12.5).TextColor(pal.faint).Padding(8, 0)
		} else {
			ui.Scroll(c.Key("bookmark-picker-list")).MaxHeight(230).Gap(6).Children(func() {
				for _, f := range folders {
					sel := p.selected[f.ID]
					row := ui.ButtonBase(c.Key("bmf:"+f.ID)).Row().FillWidth().Padding(9, 10).Gap(10).Radius(8).
						AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(rawStr(f.Name)).AccessSelected(sel)
					switch {
					case sel:
						row.Background(pal.accent.Alpha(0.12)).Border(1, pal.accent.Alpha(0.4))
					case row.Hovered():
						row.Background(pal.hover).Border(1, pal.hairline)
					default:
						row.Background(pal.pillBg).Border(1, pal.hairline)
					}
					row.Children(func() {
						ui.Box(c).Size(16, 16).Radius(4).Center().
							Background(onOff(sel, pal.accent, ui.Transparent)).
							Border(1, onOff(sel, pal.accent, pal.faint)).Children(func() {
							if sel {
								ui.Icon(c, iconCheck).Size(11, 11).TextColor(white)
							}
						})
						rawText(c, f.Name).FontSize(13).FontWeight(boldWeight(onOff(sel, 600, 400))).TextColor(pal.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
						rawText(c, strconv.Itoa(len(f.Items))).FontSize(11.5).TextColor(pal.faint).SingleLine()
					})
					if row.Clicked() {
						p.selected[f.ID] = !sel
					}
				}
			})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			in := bookmarkFolderInput(c, "bookmark-picker-name", &p.name)
			create := ui.Button(c.Key("bookmark-picker-create"), tl("新建")).Disabled(strings.TrimSpace(p.name) == "").Clicked()
			if in.Submitted() || create {
				a.bookmarkPickerCreate()
			}
		})
		if p.err != "" {
			ui.Text(c, tl(p.err)).FontSize(12).TextColor(pal.accent)
		}
		ui.Text(c, tl("不选也会留在「本地收藏」里")).FontSize(12).TextColor(pal.faint)
		ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("bookmark-picker-cancel"), tl("取消")).Clicked() {
				p.open = false
			}
			if ui.Button(c.Key("bookmark-picker-save"), tl("确认")).Clicked() {
				a.bookmarkPickerSave()
			}
		})
	})
}

func bookmarkFolderInput(c *ui.Context, key string, name *string) ui.Element {
	return ui.TextInputBase(c.Key(key), name).Grow(1).MinWidth(0).Height(32).PaddingX(10).Radius(8).
		Background(pal.searchTint).Border(1, pal.searchBorder).FontSize(13).MaxLength(bookmarkFolderNameMax).
		Placeholder(tl("收藏夹名称")).Label(tl("收藏夹名称"))
}

// bookmarkFolderButton opens the picker for it, beside a star that saves it
// in one click. bp is the B站 player it stands in, if one.
func (a *app) bookmarkFolderButton(c *ui.Context, key string, it hub.Item, height float32, darkOverlay bool, bp *biliPlayer) {
	in := a.hub.InFolder(it)
	b := ui.ButtonBase(c.Key(key)).Size(height, height).Radius(height / 2).Center().FocusRing(false).
		Label(tl("选择本地收藏夹")).Tooltip(tl("选择本地收藏夹"))
	if darkOverlay {
		b.Background(ui.RGBA(255, 255, 255, onOff(b.Hovered(), float32(0.24), 0.14))).Border(1, ui.RGBA(255, 255, 255, 0.24))
	} else {
		b.Background(onOff(b.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
	}
	b.Children(func() {
		ui.Icon(c, iconFolder).Size(13.5, 13.5).TextColor(onOff(in, starColor, onOff(darkOverlay, white, pal.text)))
	})
	if b.Clicked() {
		a.openBookmarkPicker(it, bp)
	}
}

// barFolderNeed is what barFolderButton takes of a bar, with its gap.
const barFolderNeed = 39

// barFolderButton opens the picker for s from 抖音 and TikTok's bar, which
// 清屏 keeps while it hides the rail, its 收藏 and its 更多 (#1367).
func (a *app) barFolderButton(c *ui.Context, s *slot) {
	it, ok := a.shortVideoBookmarkItem(s)
	if !ok {
		return
	}
	ink := onOff(a.hub.InFolder(it), starColor, white)
	if iconButton(c.Key("local-folder"), iconFolder, 17, ink, "选择本地收藏夹").Tooltip(tl("加入本地收藏夹…")).Clicked() {
		a.openBookmarkPicker(it, nil)
	}
}

// bookmarkKind is the 视频/图文 filter of 本地收藏.
type bookmarkKind uint8

const (
	bookmarkAllKinds bookmarkKind = iota
	bookmarkVideos
	bookmarkGraphics
)

func (k bookmarkKind) takes(it hub.Item) bool {
	return k == bookmarkAllKinds || it.Graphic() == (k == bookmarkGraphics)
}

// bookmarkFolderEdit is what the folder bar is doing besides choosing one.
type bookmarkFolderEdit uint8

const (
	bookmarkFolderIdle bookmarkFolderEdit = iota
	bookmarkFolderCreate
	bookmarkFolderRename
	bookmarkFolderDelete
)

func bookmarkChip(c *ui.Context, key string, icon *ui.SVG, text, label string, on bool, n int) bool {
	b := ui.ButtonBase(c.Key(key)).Row().Height(28).PaddingX(12).Gap(5).Radius(14).Shrink(0).
		AlignItems(ui.Center).FocusRing(false).Label(rawStr(label)).AccessSelected(on)
	bg, tc := ui.Transparent, pal.muted
	switch {
	case on:
		bg, tc = pal.tabActiveBg, pal.text
		b.Border(1, pal.tabActiveBd)
	case b.Hovered():
		bg, tc = pal.tabHoverBg, pal.text
	}
	b.Background(bg)
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(13, 13).TextColor(onOff(on, starColor, pal.faint))
		}
		rawText(c, text).FontSize(12.5).FontWeight(boldWeight(onOff(on, 600, 500))).TextColor(tc).SingleLine()
		if n > 0 {
			rawText(c, strconv.Itoa(n)).FontSize(12).FontWeight(boldWeight(onOff(on, 600, 500))).TextColor(onOff(on, pal.accent, pal.faint)).SingleLine()
		}
	})
	return b.Clicked()
}

// bookmarkFolderBar is the folders of 本地收藏: choosing one, and making,
// renaming and deleting them.
func (a *app) bookmarkFolderBar(c *ui.Context, folders []hub.Folder, total int) {
	u := &a.hubUI
	at := slices.IndexFunc(folders, func(f hub.Folder) bool { return f.ID == u.bookmarkFolder })
	choose := func(id string) {
		u.bookmarkFolder, u.bookmarkList = id, ui.ListState{}
	}
	done := func() { u.folderEdit, u.folderName, u.folderErr = bookmarkFolderIdle, "", "" }
	ui.Row(c.Key("hub-bookmark-folders")).Height(40).Padding(0, 16, 4, 20).Gap(6).AlignItems(ui.Center).Children(func() {
		switch u.folderEdit {
		case bookmarkFolderCreate, bookmarkFolderRename:
			in := bookmarkFolderInput(c, "bookmark-folder-name", &u.folderName).AutoFocus().MaxWidth(240)
			save := ui.Button(c.Key("bookmark-folder-save"), tl("保存")).Clicked()
			if in.Submitted() || save {
				var err error
				if u.folderEdit == bookmarkFolderRename {
					err = a.hub.RenameFolder(u.bookmarkFolder, u.folderName)
				} else {
					var f hub.Folder
					if f, err = a.hub.CreateFolder(u.folderName); err == nil {
						choose(f.ID)
					}
				}
				if err != nil {
					u.folderErr = err.Error()
				} else {
					done()
				}
				c.Invalidate()
			}
			if ui.Button(c.Key("bookmark-folder-cancel"), tl("取消")).Clicked() {
				done()
			}
			if u.folderErr != "" {
				ui.Text(c, tl(u.folderErr)).FontSize(12).TextColor(pal.accent).SingleLine().Shrink(1).MinWidth(0)
			}
			return
		case bookmarkFolderDelete:
			if at < 0 {
				break
			}
			ui.Text(c, tl("删除「"+folders[at].Name+"」？里面的作品仍在本地收藏")).FontSize(12.5).TextColor(pal.muted).SingleLine().Shrink(1).MinWidth(0)
			if ui.Button(c.Key("bookmark-folder-keep"), tl("取消")).Clicked() {
				done()
			}
			if ui.Button(c.Key("bookmark-folder-delete-yes"), tl("确认删除")).Clicked() {
				a.hub.DeleteFolder(folders[at].ID)
				choose("")
				done()
				c.Invalidate()
			}
			return
		}
		ui.ScrollHorizontal(c.Key("bookmark-folder-scroll")).Shrink(1).MinWidth(0).Height(36).Gap(6).AlignItems(ui.Center).Children(func() {
			if bookmarkChip(c, "bmf-chip:", nil, tl("全部收藏"), tl("全部收藏"), at < 0, total) {
				choose("")
			}
			for _, f := range folders {
				if bookmarkChip(c, "bmf-chip:"+f.ID, iconFolder, f.Name, f.Name, u.bookmarkFolder == f.ID, len(f.Items)) {
					choose(f.ID)
				}
			}
		})
		if at >= 0 {
			if iconButton(c.Key("bookmark-folder-rename"), iconPencil, 13, pal.muted, "重命名收藏夹").Tooltip(tl("重命名收藏夹")).Shrink(0).Clicked() {
				u.folderEdit, u.folderName = bookmarkFolderRename, folders[at].Name
			}
			if iconButton(c.Key("bookmark-folder-delete"), iconTrash, 13, pal.muted, "删除收藏夹").Tooltip(tl("删除收藏夹")).Shrink(0).Clicked() {
				u.folderEdit = bookmarkFolderDelete
			}
		}
		if iconButton(c.Key("bookmark-folder-new"), iconPlus, 13, pal.muted, "新建收藏夹").Tooltip(tl("新建收藏夹")).Shrink(0).Clicked() {
			u.folderEdit = bookmarkFolderCreate
		}
	})
}

// removeFromBookmarkFolder takes it out of the folder shown; it stays
// bookmarked.
func (a *app) removeFromBookmarkFolder(it hub.Item) {
	var ids []string
	for _, f := range a.hub.Folders() {
		if f.Has(it) && f.ID != a.hubUI.bookmarkFolder {
			ids = append(ids, f.ID)
		}
	}
	a.hub.SetBookmarkFolders(it, ids)
	a.toast = "已移出收藏夹"
}

// hubSourceReady reports whether src can be opened here: a built-in mode, or
// a plugin that is installed. A work outlives the plugin it was saved from.
func (a *app) hubSourceReady(src hub.Source) bool {
	if src == "" || slices.Contains(builtinHubSources, src) {
		return true
	}
	reg := a.ensurePluginRegistry()
	if reg == nil {
		return false
	}
	_, ok := reg.Manifest(string(src))
	return ok
}

// hubSourceMissing says why it cannot be opened, and reports whether that
// is so.
func (a *app) hubSourceMissing(it hub.Item) bool {
	if a.hubSourceReady(it.Source) {
		return false
	}
	a.toast = "「" + a.hubSourceLabel(it.Source) + "」插件没有启用，在「设置 → 插件市场」安装后就能打开"
	return true
}

// marketPluginLabels names the official plugins, for the works of one that
// is not installed.
var marketPluginLabels = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for _, m := range plugin.SeedMarketItems() {
		out[m.ID] = m.Label
	}
	return out
})

// dyContentKind is v's hub.Item.ContentKind, "" while v is not loaded.
func dyContentKind(v dy.Video) string {
	switch {
	case v.Live != nil:
		return ""
	case v.IsAlbum() || v.AwemeType == 68 || v.AwemeType == 2:
		return plugin.ContentKindGallery
	case v.PlayURL != "":
		return "video"
	}
	return ""
}

// shortVideoBookmarkItem is s's post as 本地收藏 keeps it; ok is false for a
// room, a replay or a file, which it does not.
func (a *app) shortVideoBookmarkItem(s *slot) (it hub.Item, ok bool) {
	if a.hub == nil || s == nil || strings.TrimSpace(s.v.ID) == "" || s.v.Live != nil || s.v.IsReplay() || isLocalVideo(s.v) {
		return hub.Item{}, false
	}
	return hub.Item{
		Source:      a.shortVideoSource(),
		ID:          s.v.ID,
		Title:       s.v.Desc,
		Author:      s.v.Author,
		UID:         s.v.AuthorUID,
		Cover:       s.v.Cover,
		ContentKind: dyContentKind(s.v),
		Duration:    s.v.Duration,
	}, true
}
