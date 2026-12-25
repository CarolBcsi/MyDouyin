package app

import (
	"context"
	"fmt"

	"github.com/egoist/mygo/ui"
)

type biliFavBatchState struct {
	active       bool
	busy         bool
	moveMenuOpen bool
	selected     map[int64]bool
}

func (m *biliMineState) resetFavBatch() {
	if m == nil {
		return
	}
	m.favBatch.active = false
	m.favBatch.moveMenuOpen = false
	m.favBatch.selected = nil
}

func (m *biliMineState) toggleFavSelection(aid int64) {
	if m == nil || aid <= 0 {
		return
	}
	if m.favBatch.selected == nil {
		m.favBatch.selected = map[int64]bool{}
	}
	if m.favBatch.selected[aid] {
		delete(m.favBatch.selected, aid)
	} else {
		m.favBatch.selected[aid] = true
	}
}

func (m *biliMineState) favSelectedAIDs(fl *biliVideoList) []int64 {
	if m == nil || fl == nil || len(m.favBatch.selected) == 0 {
		return nil
	}
	aids := make([]int64, 0, len(m.favBatch.selected))
	for _, v := range fl.items {
		if v.AID > 0 && m.favBatch.selected[v.AID] {
			aids = append(aids, v.AID)
		}
	}
	return aids
}

func (m *biliMineState) favSelectableCount(fl *biliVideoList) int {
	if fl == nil {
		return 0
	}
	n := 0
	for _, v := range fl.items {
		if v.AID > 0 {
			n++
		}
	}
	return n
}

func (m *biliMineState) adjustFolderCount(folderID int64, delta int) {
	if m == nil {
		return
	}
	for i := range m.folders {
		if m.folders[i].ID == folderID {
			m.folders[i].Count = max(0, m.folders[i].Count+delta)
			return
		}
	}
}

func biliFavPillButton(c *ui.Context, key, label string, primary, disabled bool) ui.Element {
	btn := ui.ButtonBase(c.Key(key)).Row().Height(30).PaddingX(12).Radius(15).
		AlignItems(ui.Center).FocusRing(false).Disabled(disabled).Label(tl(label))
	tc := pal.text
	switch {
	case disabled:
		btn.Background(pal.pillBg).Border(1, pal.hairline)
		tc = pal.faint
	case primary:
		btn.Background(onOff(btn.Hovered(), pal.accent.Alpha(0.9), pal.accent))
		tc = white
	default:
		btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
	}
	btn.Children(func() {
		ui.Text(c, tl(label)).FontSize(12.5).FontWeight(boldWeight(onOff(primary && !disabled, 600, 500))).TextColor(tc).SingleLine()
	})
	return btn
}

func (a *app) biliFavFolderActionBar(c *ui.Context, m *biliMineState, folderID int64, folderTitle string, folderCount int, fl *biliVideoList, inset float32) {
	if !m.favBatch.active {
		a.biliPlaylistActionBarWithExtra(c, fmt.Sprintf("fav-%d", folderID), inset, max(len(fl.items), folderCount), func(order biliPlayOrder) {
			a.biliOpenFavFolderPlaylist(folderID, folderTitle, fl, -1, order)
		}, func() {
			if biliFavPillButton(c, fmt.Sprintf("bfav-clean:%d", folderID), "清除失效视频", false, m.favBatch.busy).Clicked() {
				a.biliFavCleanInvalid(m, folderID, fl)
			}
			if biliFavPillButton(c, fmt.Sprintf("bfav-mgr:%d", folderID), "批量管理", false, m.favBatch.busy || len(fl.items) == 0).Clicked() {
				m.favBatch.active = true
				m.favBatch.moveMenuOpen = false
				m.favBatch.selected = nil
			}
		})
		return
	}

	aids := m.favSelectedAIDs(fl)
	selCount := len(aids)
	totalSelectable := m.favSelectableCount(fl)
	allSelected := totalSelectable > 0 && selCount == totalSelectable

	ui.Row(c.Key(fmt.Sprintf("bili-fav-batch:%d", folderID))).Padding(8, inset+barGutter, 4, inset).Gap(8).AlignItems(ui.Center).Children(func() {
		selLabel := onOff(allSelected, "取消全选", "全选")
		if biliFavPillButton(c, "bfav-sel-all", selLabel, false, m.favBatch.busy || totalSelectable == 0).Clicked() {
			if allSelected {
				m.favBatch.selected = nil
			} else {
				m.favBatch.selected = make(map[int64]bool, totalSelectable)
				for _, v := range fl.items {
					if v.AID > 0 {
						m.favBatch.selected[v.AID] = true
					}
				}
			}
		}

		ui.Text(c, tl(fmt.Sprintf("已选 %d 项", selCount))).FontSize(12.5).FontWeight(500).TextColor(pal.muted).SingleLine()

		if biliFavPillButton(c, "bfav-batch-del", "取消收藏", selCount > 0, selCount == 0 || m.favBatch.busy).Clicked() {
			m.favBatch.moveMenuOpen = false
			a.biliFavBatchDelete(m, folderID, fl, aids)
		}

		canMove := selCount > 0 && len(m.folders) >= 2 && !m.favBatch.busy
		moveBtn := biliFavPillButton(c, "bfav-batch-move", "移动到…", false, !canMove)
		if moveBtn.Clicked() {
			m.favBatch.moveMenuOpen = !m.favBatch.moveMenuOpen
		}
		if m.favBatch.moveMenuOpen && canMove {
			openFlag := true
			ui.PopoverBase(c.Key(fmt.Sprintf("bili-fav-move-pop:%d", folderID)), moveBtn, &openFlag, func(panel ui.Element) {
				panel.Width(228).MarginTop(4).Padding(6).Gap(2).Radius(10).
					Background(pal.popover).Border(1, pal.popoverBd).Shadow(0, 10, 28, -6, pal.cardShadow)
				for _, f := range m.folders {
					if f.ID == folderID {
						continue
					}
					dst := f
					item := ui.ButtonBase(c.Key(fmt.Sprintf("bfav-move-dst:%d", dst.ID))).Row().FillWidth().MinHeight(32).
						Padding(6, 10).Gap(8).Radius(7).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(tl(dst.Title))
					if item.Hovered() {
						item.Background(pal.hover)
					}
					item.Children(func() {
						ui.Text(c, tl(dst.Title)).FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
						ui.Text(c, fmt.Sprintf("%d", dst.Count)).FontSize(11.5).TextColor(pal.faint).SingleLine()
					})
					if item.Clicked() {
						m.favBatch.moveMenuOpen = false
						a.biliFavBatchMove(m, folderID, dst.ID, fl, aids)
					}
				}
			})
			if !openFlag {
				m.favBatch.moveMenuOpen = false
			}
		}

		if biliFavPillButton(c, "bfav-batch-clean", "清除失效视频", false, m.favBatch.busy).Clicked() {
			m.favBatch.moveMenuOpen = false
			a.biliFavCleanInvalid(m, folderID, fl)
		}

		ui.Spacer(c)

		if biliFavPillButton(c, "bfav-batch-done", "退出管理", false, false).Clicked() {
			m.resetFavBatch()
		}
	})
}

func (a *app) biliFavRefreshAfterBatch(m *biliMineState, folderID int64) {
	m.foldersLoaded = false
	a.biliLoadMineFolders()
	a.biliLoadFavFolderVideos(folderID, true)
}

func (a *app) biliFavBatchDelete(m *biliMineState, folderID int64, fl *biliVideoList, aids []int64) {
	b := a.bili
	if b == nil || b.svc == nil || !b.signedIn || m == nil || folderID <= 0 || len(aids) == 0 || m.favBatch.busy {
		return
	}
	m.favBatch.busy = true
	svc := b.svc
	aidSet := make(map[int64]bool, len(aids))
	for _, id := range aids {
		aidSet[id] = true
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
		err := svc.BatchDeleteFavResources(ctx, folderID, aids)
		cancel()
		a.post(func() {
			if a.bili != b || b.mine != m {
				return
			}
			m.favBatch.busy = false
			if err != nil {
				a.toast = err.Error()
				return
			}
			removed := fl.removeByAIDs(aidSet)
			for id := range aidSet {
				delete(m.favBatch.selected, id)
			}
			m.adjustFolderCount(folderID, -removed)
			a.toast = fmt.Sprintf("已取消收藏 %d 个视频", len(aids))
			a.biliFavRefreshAfterBatch(m, folderID)
		})
	}()
}

func (a *app) biliFavBatchMove(m *biliMineState, srcFolderID, dstFolderID int64, fl *biliVideoList, aids []int64) {
	b := a.bili
	if b == nil || b.svc == nil || !b.signedIn || m == nil || srcFolderID <= 0 || dstFolderID <= 0 || len(aids) == 0 || m.favBatch.busy {
		return
	}
	m.favBatch.busy = true
	svc := b.svc
	aidSet := make(map[int64]bool, len(aids))
	for _, id := range aids {
		aidSet[id] = true
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
		err := svc.MoveFavResources(ctx, srcFolderID, dstFolderID, aids)
		cancel()
		a.post(func() {
			if a.bili != b || b.mine != m {
				return
			}
			m.favBatch.busy = false
			if err != nil {
				a.toast = err.Error()
				return
			}
			removed := fl.removeByAIDs(aidSet)
			for id := range aidSet {
				delete(m.favBatch.selected, id)
			}
			m.adjustFolderCount(srcFolderID, -removed)
			m.adjustFolderCount(dstFolderID, len(aids))
			delete(m.favLists, dstFolderID)
			a.toast = fmt.Sprintf("已移动 %d 个视频", len(aids))
			a.biliFavRefreshAfterBatch(m, srcFolderID)
		})
	}()
}

func (a *app) biliFavCleanInvalid(m *biliMineState, folderID int64, fl *biliVideoList) {
	b := a.bili
	if b == nil || b.svc == nil || !b.signedIn || m == nil || folderID <= 0 || m.favBatch.busy {
		return
	}
	m.favBatch.busy = true
	svc := b.svc

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), biliRequestTimeout)
		err := svc.CleanInvalidFavResources(ctx, folderID)
		cancel()
		a.post(func() {
			if a.bili != b || b.mine != m {
				return
			}
			m.favBatch.busy = false
			if err != nil {
				a.toast = err.Error()
				return
			}
			if fl != nil {
				invalidAIDs := map[int64]bool{}
				for _, v := range fl.items {
					if v.Invalid && v.AID > 0 {
						invalidAIDs[v.AID] = true
						delete(m.favBatch.selected, v.AID)
					}
				}
				removed := fl.removeByAIDs(invalidAIDs)
				m.adjustFolderCount(folderID, -removed)
			}
			a.toast = "已清除失效视频"
			a.biliFavRefreshAfterBatch(m, folderID)
		})
	}()
}
