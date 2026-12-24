package app

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/ui"
)

// globalMuteKeyNote is what 快捷键 says of 全局静音 / 取消静音's key.
const globalMuteKeyNote = "静音或恢复全部模式与窗口的声音；在别的程序里也能按"

// appMuteKeyNote is what 快捷键 says of 应用静音 / 取消静音's key.
const appMuteKeyNote = "静音全部模式、小窗和独立播放窗口，切视频、切模式仍静音；再按恢复各自原来的音量"

// setGlobalMute silences every player the app has, in every mode, 小窗, 分屏
// and detached window, or gives each back its sound (#981). loudness, sound
// and the detached windows' gains read globalMute, so each player's own
// volume and mute stay as they were, and what opens meanwhile opens silent.
func (a *app) setGlobalMute(on bool) {
	for _, w := range a.allWindows() {
		w.globalMute = on
		w.setVolume(w.volume, w.muted) // the window's players, 分屏's and B 站's windows
		for _, lw := range w.liveWindows() {
			lw.cell.applyVolume(lw.cell.volume, lw.cell.muted)
		}
		w.invalidateWindow()
	}
	a.toast = onOff(on, "已全局静音", "已取消全局静音")
	a.redraw()
}

func (a *app) toggleGlobalMute() { a.setGlobalMute(!a.globalMute) }

// maxVideoMutes is how many videos 临时单视频静音 remembers (#980), the one
// muted longest ago forgotten first, so that settings.json stays small.
const maxVideoMutes = 500

// videoMutes are the short videos muted for themselves, by ID, oldest
// first as settings.json keeps them.
type videoMutes struct {
	ids []string
	set map[string]bool
}

func (m *videoMutes) has(id string) bool { return m.set[id] }

func (m *videoMutes) add(id string) {
	if id == "" || m.set[id] {
		return
	}
	if m.set == nil {
		m.set = map[string]bool{}
	}
	if len(m.ids) >= maxVideoMutes {
		delete(m.set, m.ids[0])
		m.ids = slices.Delete(m.ids, 0, 1)
	}
	m.ids = append(m.ids, id)
	m.set[id] = true
}

// remove forgets id, and reports whether it was muted.
func (m *videoMutes) remove(id string) bool {
	if !m.set[id] {
		return false
	}
	delete(m.set, id)
	m.ids = slices.DeleteFunc(m.ids, func(x string) bool { return x == id })
	return true
}

// load puts back the IDs settings.json kept, the newest maxVideoMutes.
func (m *videoMutes) load(ids []string) {
	*m = videoMutes{}
	for _, id := range ids[max(0, len(ids)-maxVideoMutes):] {
		m.add(id)
	}
}

// temporaryMuteKey identifies the active non-Douyin player. The player pointer
// keeps the mute local to the current playback session, while episode indexes
// clear it when a shared player advances to another item.
func (a *app) temporaryMuteKey() string {
	var key string
	switch a.mode {
	case modeBili:
		if a.bili != nil && a.bili.player != nil {
			bp := a.bili.player
			key = fmt.Sprintf("bili:%p:%s:%d:%d", bp, bp.video.BVID, bp.partIdx, bp.pgcEpIdx)
		}
	case modeYouTube:
		if a.yt != nil && a.yt.player != nil {
			key = fmt.Sprintf("youtube:%p:%s", a.yt.player, a.yt.player.video.ID)
		}
	case modeHongguo:
		if a.hg != nil && a.hg.player != nil {
			key = fmt.Sprintf("hongguo:%p:%d:%d", a.hg.player, a.hg.player.epIdx, a.hg.player.epGroup)
		}
	case modeRenren:
		if a.rr != nil && a.rr.player != nil {
			key = fmt.Sprintf("renren:%p:%d:%d", a.rr.player, a.rr.player.epIdx, a.rr.player.epGroup)
		}
	case modeTVBox:
		if a.tv != nil && a.tv.player != nil {
			key = fmt.Sprintf("tv:%p:%d:%d", a.tv.player, a.tv.player.routeIdx, a.tv.player.epIdx)
		}
	case modeLive:
		if a.ml != nil {
			_, cell := a.livePipCell()
			if cell != nil {
				key = fmt.Sprintf("live:%p", cell)
			}
		}
	case modeXimalaya:
		if a.xm != nil && a.xm.player.active {
			key = fmt.Sprintf("ximalaya:%p:%d", a.xm, a.xm.player.queueIdx)
		}
	case modeFanqie:
		if a.fq != nil && a.fq.tts.engine != nil {
			key = fmt.Sprintf("fanqie:%p", a.fq)
		}
	default:
		if a.mode.isPlugin() {
			if p := a.activePlugin(); p != nil && p.player != nil {
				key = fmt.Sprintf("plugin:%p", p.player)
			}
		}
	}
	if key != "" && a.browser.on {
		key = fmt.Sprintf("tab:%d:%s", a.browser.activeID, key)
	}
	return key
}

// shownVideoMuted reports whether the active short video or player is muted
// temporarily for itself (#980, #1173).
func (a *app) shownVideoMuted() bool {
	s := a.shownVideo()
	if s != nil {
		return a.videoMutes.has(s.v.ID)
	}
	key := a.temporaryMuteKey()
	return key != "" && key == a.videoMuteKey
}

// toggleVideoMute mutes a short video by ID, remembered when it shows again.
func (a *app) toggleVideoMute(s *slot) {
	if s == nil || s.v.ID == "" {
		return
	}
	on := !a.videoMutes.remove(s.v.ID)
	if on {
		a.videoMutes.add(s.v.ID)
	}
	a.setVolume(a.volume, a.muted)
	switch {
	case on:
		a.indicate("当前视频已临时静音", "")
	case a.globalMute:
		a.indicate("当前视频已取消临时静音，全局静音仍开着", "")
	default:
		a.indicate("当前视频已恢复声音", "")
	}
}

// toggleActiveVideoMute applies temporary mute to the active video or audio
// player in every mode that has a player. Short videos retain their ID-based
// remembered mute behavior.
func (a *app) toggleActiveVideoMute(s *slot) {
	if s != nil {
		a.toggleVideoMute(s)
		return
	}
	key := a.temporaryMuteKey()
	if key == "" {
		return
	}
	on := a.videoMuteKey != key
	if on {
		a.videoMuteKey = key
	} else {
		a.videoMuteKey = ""
	}
	a.setVolume(a.volume, a.muted)
	a.indicate(onOff(on, "当前媒体已临时静音", "当前媒体已恢复声音"), "")
}

// unmuteShownVideo forgets that the video showing was muted for itself, as
// its sound is turned up or down or unmuted (#980).
func (a *app) unmuteShownVideo() {
	if s := a.shownVideo(); s != nil {
		a.videoMutes.remove(s.v.ID)
	}
	a.videoMuteKey = ""
}

// syncVideoMute gives the players the sound of the video showing once that
// changes between one muted for itself and one not, however it came to
// show: a key, the wheel, a click, 连播 or the way back (#980).
func (a *app) syncVideoMute() {
	key := a.temporaryMuteKey()
	if a.shownVideoMuted() != a.videoMuteOn || key != a.videoMuteAppliedKey {
		a.setVolume(a.volume, a.muted)
	}
}

// appMuteKeys registers 应用静音 / 取消静音's keys on the window c draws: the
// main window, 小窗 or a detached player's, after that window's own keys.
func (a *app) appMuteKeys(c *ui.Context) {
	for _, k := range a.bound(actAppMute).combos {
		c.OnShortcut(k.mods, k.key, func() {
			if !c.ShortcutRepeated() {
				a.toggleGlobalMute()
			}
		})
	}
}

// toggleCurrentTabMute toggles one browser tab, or the classic main window.
func (a *app) toggleCurrentTabMute() {
	if a.browser.on {
		if t := a.browserActiveTab(); t != nil {
			t.muted = !t.muted
			a.browserApplyTabVolume(t)
			a.saveSettings()
			a.indicate(onOff(t.muted, "当前标签页已静音", "当前标签页已恢复声音"), "")
		}
		return
	}
	a.setVolume(a.volume, !a.muted)
	a.indicate(onOff(a.muted, "当前窗口已静音", "当前窗口已恢复声音"), "")
}

// tabMuteKeys toggles only the current browser tab. In classic mode it maps to
// the main window's local mute state and never changes globalMute.
func (a *app) tabMuteKeys(c *ui.Context) {
	for _, k := range a.bound(actTabMute).combos {
		c.OnShortcut(k.mods, k.key, func() {
			if !c.ShortcutRepeated() {
				a.toggleCurrentTabMute()
			}
		})
	}
}
