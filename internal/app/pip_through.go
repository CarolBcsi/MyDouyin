package app

import "log"

// pipThrough is 小窗鼠标穿透 (#1523): while on, 小窗 plays in sight and lets
// the mouse through to what is under it, as a game in full screen. Its key
// is then the way back, so it goes on only with that key taken, and off as
// the key goes or 小窗 closes. The key is taken system wide while 小窗 is
// open and no longer, so that it can have a default without keeping it from
// other apps.
type pipThrough struct {
	on          bool
	acc, keyErr string // the key taken system wide, and why it was not
}

// pipThroughKeyNote is what 快捷键 says of 小窗鼠标穿透's key.
const pipThroughKeyNote = "小窗照常播放，但不再挡鼠标，点击直达下面的程序；再按一次恢复。小窗打开时在别的程序里也能按"

// endPipThrough is 小窗 closed: the next one takes the mouse.
func (a *app) endPipThrough() {
	a.releasePipThroughKey()
	a.pipThrough = pipThrough{}
}

func (a *app) releasePipThroughKey() {
	if a.pipThrough.acc != "" {
		unregisterAccelerators(a.globalShortcuts(), a.pipThrough.acc)
		a.pipThrough.acc = ""
	}
}

// applyPipThroughKey takes 小窗鼠标穿透's key, as bound, while 小窗 is open.
func (a *app) applyPipThroughKey() {
	a.releasePipThroughKey()
	st := &a.pipThrough
	st.keyErr = ""
	if gs, want := a.globalShortcuts(), a.boundAccelerator(actPipThrough); gs != nil && a.pipOn && want != "" {
		if err := registerAccelerators(gs, want, func() { a.togglePipThrough(); a.redraw() }); err != nil {
			log.Printf("douyin: 小窗鼠标穿透: %v", err)
			st.keyErr = "这个键被别的程序占用了，换一个"
		} else {
			st.acc = want
		}
	}
	if st.on && st.acc == "" {
		st.on = false
		a.syncPipThrough()
	}
}

// togglePipThrough is 小窗's 鼠标穿透 button and its key.
func (a *app) togglePipThrough() {
	if !a.pipOn {
		return
	}
	st := &a.pipThrough
	if !st.on && st.acc == "" {
		a.applyPipThroughKey() // another app may have let it go since
		if st.acc == "" {
			*a.pipIndicator() = indicator{label: onOff(st.keyErr != "", "穿透快捷键被别的程序占用，先换一个", "先给「小窗鼠标穿透」设快捷键"), fresh: true}
			return
		}
	}
	st.on = !st.on
	a.pipMenus.dismiss()
	a.pipPress = pipPress{}
	a.syncPipThrough()
	*a.pipIndicator() = indicator{label: onOff(st.on, "鼠标穿透已开启，按 "+a.bound(actPipThrough).name+" 恢复", "鼠标穿透已关闭"), fresh: true}
}

// syncPipThrough has 小窗 take the mouse or let it through. One 隐身模式 hid
// lets it through anyway, and is synced as it shows (stealthApply).
func (a *app) syncPipThrough() {
	if a.pip != nil && !a.stealth.hides(a.pip) {
		a.pip.SetIgnoreMouseEvents(a.pipThrough.on)
	}
}

// pipThroughLabel names 小窗's 鼠标穿透 button, with the key that is the way
// back.
func (a *app) pipThroughLabel() string {
	if a.pipThrough.on {
		return "关闭鼠标穿透"
	}
	return "鼠标穿透（" + a.bound(actPipThrough).name + "）"
}
