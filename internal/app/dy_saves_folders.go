package app

import (
	"errors"
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// dySavesFolders holds the custom favorites folders filter bar state for
// Douyin's 我的收藏 page (#1097).
type dySavesFolders struct {
	folders  []dy.CollectFolder
	activeID string // "" shows 全部 (all saved videos via c.Collected)
	loaded   bool
	loading  bool
	dirty    bool // set after creating or modifying folders via collectFolderPicker
	err      string
	gen      int
	allPager func() dy.Pager[dy.Video]
}

func (a *app) ensureSavesFolders(p *page) *dySavesFolders {
	if p == nil || a.isTikTok() || (!a.signedIn && !a.hasLocalCollectedMixes()) {
		return nil
	}
	if p.savesFolders == nil {
		all := p.restart
		if all == nil && a.c != nil {
			client := a.c
			all = client.Collected
		}
		p.savesFolders = &dySavesFolders{allPager: all}
	}
	return p.savesFolders
}

func (a *app) loadSavesFolders(p *page, force bool) {
	st := a.ensureSavesFolders(p)
	if st == nil || (!force && st.loading) {
		return
	}
	if !a.signedIn || a.c == nil {
		st.loaded = true
		st.loading = false
		st.dirty = false
		return
	}
	st.gen++
	gen := st.gen
	st.loading = true
	st.dirty = false
	if force {
		st.err = ""
	}
	client := a.c
	go func() {
		folders, err := client.CollectFolders()
		a.post(func() {
			if st.gen != gen || a.c != client {
				return
			}
			st.loading = false
			if err != nil {
				if errors.Is(err, dy.ErrNeedLogin) {
					a.recheckLogin("读取收藏夹")
				}
				st.err = "收藏夹读取失败"
				return
			}
			st.folders = folders
			st.loaded = true
			st.err = ""
			if st.activeID != "" && st.activeID != savesMixesTabID && st.activeID != savesMusicTabID && !slices.ContainsFunc(folders, func(f dy.CollectFolder) bool { return f.ID == st.activeID }) {
				st.activeID = ""
				p.restart = st.allPager
				p.refreshBack, p.refreshForward = nil, nil
				a.empty(p)
				a.fill()
			}
		})
	}()
}

func (a *app) selectSavesFolder(p *page, folderID string) {
	st := a.ensureSavesFolders(p)
	if st == nil {
		return
	}
	same := st.activeID == folderID
	st.activeID = folderID
	if folderID == savesMixesTabID {
		p.find = mineFind{}
		p.playing = false
		a.sheet, a.paused = nil, false
		p.dramas, p.music = a.newCollectedMixesList("暂无收藏的合集"), nil
		a.moreDramas(p)
		return
	}
	if folderID == savesMusicTabID {
		p.find = mineFind{}
		p.playing = false
		a.sheet, a.paused = nil, false
		p.dramas, p.music = nil, a.newDyMusicList()
		return
	}
	if folderID == "" {
		p.restart = st.allPager
	} else if a.c != nil {
		client := a.c
		p.restart = func() dy.Pager[dy.Video] { return client.CollectFolderVideos(folderID) }
	}
	if same && p.dramas == nil && p.music == nil {
		a.refresh(p)
		return
	}
	p.refreshBack, p.refreshForward = nil, nil
	a.empty(p)
	a.sheet, a.paused = nil, false
	a.fill()
	if st.dirty || st.err != "" {
		a.loadSavesFolders(p, true)
	}
}

// invalidateSavesFolders marks Douyin's 收藏 folder list dirty so revisiting
// 我的收藏 reloads newly created folders and updated item counts.
func (a *app) invalidateSavesFolders() {
	mark := func(mine map[string]*page) {
		if mine == nil {
			return
		}
		if p := mine["收藏"]; p != nil && p.savesFolders != nil {
			p.savesFolders.dirty = true
		}
	}
	if !a.isTikTok() {
		mark(a.mine)
	}
	if a.dySnap != nil {
		mark(a.dySnap.mine)
	}
	for _, tab := range a.browser.tabs {
		if tab.short != nil && tab.short.mode == modeDouyin {
			mark(tab.short.mine)
		}
	}
}

func (a *app) savesFoldersBar(c *ui.Context, p *page) {
	st := a.ensureSavesFolders(p)
	if st == nil {
		return
	}
	if (!st.loaded || st.dirty) && !st.loading && st.err == "" {
		a.loadSavesFolders(p, false)
	}
	if st.activeID == savesMixesTabID && p.dramas == nil {
		p.dramas = a.newCollectedMixesList("暂无收藏的合集")
		a.moreDramas(p)
	}
	if st.activeID == savesMusicTabID && p.music == nil {
		p.music = a.newDyMusicList()
	}
	ui.ScrollHorizontal(c.Key("dy-saves-folders")).Height(36+barGutter).Padding(2, 24, barGutter, 24).Gap(8).AlignItems(ui.Center).Children(func() {
		if a.biliPill(c, "dy-saves-all", "全部", st.activeID == "") {
			a.selectSavesFolder(p, "")
		}
		if a.savesMixesPill(c, st.activeID == savesMixesTabID) {
			a.selectSavesFolder(p, savesMixesTabID)
		}
		if a.biliPill(c, "dy-saves-music", "音乐", st.activeID == savesMusicTabID) {
			a.selectSavesFolder(p, savesMusicTabID)
		}
		for _, f := range st.folders {
			if savesFolderPill(c, "dy-saves-f:"+f.ID, f.Name, f.Total, st.activeID == f.ID) {
				a.selectSavesFolder(p, f.ID)
			}
		}
		switch {
		case st.loading && len(st.folders) == 0:
			ui.Text(c, tl("正在读取收藏夹…")).FontSize(12).TextColor(pal.faint).SingleLine()
		case st.err != "" && len(st.folders) == 0:
			ui.Text(c, tl(st.err)).FontSize(12).TextColor(pal.faint).SingleLine()
			if a.biliPill(c, "dy-saves-retry", "重试", false) {
				a.loadSavesFolders(p, true)
			}
		}
	})
}

func savesFolderPill(c *ui.Context, key, name string, total int, active bool) bool {
	btn := ui.ButtonBase(c.Key(key)).Height(30).PaddingX(12).Gap(5).Radius(6).Center().FocusRing(false).Label(rawStr(name))
	bg, tc := pal.pillBg, pal.muted
	switch {
	case active:
		bg, tc = pal.accent.Alpha(0.14), pal.accent
		btn.Border(1, pal.accent.Alpha(0.38))
	case btn.Hovered():
		bg, tc = pal.pillHoverBg, pal.text
	}
	btn.Background(bg).Children(func() {
		ui.Text(c, rawStr(name)).FontSize(12.5).FontWeight(boldWeight(onOff(active, 600, 500))).TextColor(tc).SingleLine()
		if total > 0 {
			countColor := onOff(active, pal.accent.Alpha(0.75), pal.faint)
			ui.Text(c, strconv.Itoa(total)).FontSize(11.5).TextColor(countColor).SingleLine()
		}
	})
	return btn.Clicked()
}
