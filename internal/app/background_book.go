package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// An audiobook, 喜马拉雅 or 番茄听书, plays on as another mode shows (#463,
// #1469). By default it pauses once that mode has sound of its own; with
// a.bookOverlap both play. Two audiobooks never play at once.

func init() {
	for zh, en := range map[string]string{
		"听书时允许其他平台同时出声":   "Play audiobooks alongside other platforms",
		"听书时允许其他平台同时出声开关": "Play audiobooks alongside other platforms switch",
		"切到其他平台会接着听书，喜马拉雅和番茄听书都一样。关闭时，其他平台一出声听书就暂停；打开后两边一起播放": "Ximalaya and Fanqie audiobooks play on as you switch platforms. Off, they pause once another platform has sound; on, both play together",
		"后台听书":    "Background audiobook",
		"暂停听书":    "Pause audiobook",
		"继续听书":    "Resume audiobook",
		"关闭后台听书":  "Stop background audiobook",
		"回到%s：%s": "Back to %s: %s",
	} {
		enText[zh] = en
	}
}

// fqTTSBehind is whether MyFanqie is out of sight, so what it reads aloud
// plays behind another mode. A browser tab is not: its tab shows it plays.
func (a *app) fqTTSBehind() bool {
	return a.mode != modeFanqie && !a.fqBeside() && !a.fqHosted() && !a.browser.on
}

// fqTTSGoing is whether 番茄听书 reads aloud, or goes on to the next chapter.
func (a *app) fqTTSGoing() bool {
	if a.fq == nil {
		return false
	}
	t := &a.fq.tts
	return t.state.Active && !t.state.Paused && !t.state.ChapterDone || t.autoStartItem != ""
}

// bookClashes is whether the audiobook of mode book, behind the mode shown,
// has to pause for what plays now.
func (a *app) bookClashes(book appMode) bool {
	switch {
	case a.mode == book:
		return false
	case a.mode == modeXimalaya && a.xmActivelyPlaying(), a.mode == modeFanqie && a.fqTTSGoing():
		return true
	}
	return !a.bookOverlap && a.otherModeAudioPlaying()
}

// bookYields is bookClashes, or that the mode shown is about to play.
func (a *app) bookYields(book appMode) bool {
	return a.bookClashes(book) || !a.bookOverlap && modeAutoPlaysOnEnter(a.mode)
}

// yieldFQTTS pauses 番茄听书 behind a mode that has sound of its own, as
// xmBgTick does 喜马拉雅.
func (a *app) yieldFQTTS() {
	if a.fqTTSBehind() && a.fqTTSGoing() && a.bookClashes(modeFanqie) {
		a.fqTTSPause()
	}
}

// bookSession is the audiobook to show and drive: the shown mode's own,
// else the one playing.
func (a *app) bookSession() (appMode, mediaSession, bool) {
	fq, fqOK := a.fqTTSMediaSession()
	xm, xmOK := a.xmMediaSession()
	if fqOK && (!xmOK || a.mode == modeFanqie || a.mode != modeXimalaya && !xm.playing) {
		return modeFanqie, fq, true
	}
	return modeXimalaya, xm, xmOK
}

// backgroundBook is bookSession behind the mode shown.
func (a *app) backgroundBook() (appMode, mediaSession, bool) {
	m, s, ok := a.bookSession()
	return m, s, ok && m != a.mode && !a.browser.on
}

// bookPlayToggle is what pauses the audiobook playing, nil while none does.
// 番茄听书 read in MyFanqie itself is not among them.
func (a *app) bookPlayToggle() func() {
	switch {
	case a.xmActivelyPlaying():
		return a.xmTogglePlay
	case a.fqTTSBehind() && a.fqTTSGoing():
		return a.fqTTSToggle
	}
	return nil
}

// backgroundBookBadge is the audiobook playing on behind this mode, beside
// the mode switcher: back to it, pause or resume, and stop.
func (a *app) backgroundBookBadge(c *ui.Context) {
	m, s, ok := a.backgroundBook()
	if !ok {
		return
	}
	button := func(key, label string, draw func(color ui.Color)) bool {
		b := ui.ButtonBase(c.Key(key)).Size(26, 26).Radius(7).Center().FocusRing(false).Label(tl(label)).Tooltip(tl(label))
		if b.Hovered() || b.FocusVisible() {
			b.Background(pal.press)
		}
		b.Children(func() { draw(onOff(b.Hovered(), pal.strong, pal.text)) })
		return b.Clicked()
	}
	ui.Row(c.Key("bg-book")).Height(30).Padding(0, 2).Radius(8).AlignItems(ui.Center).Shrink(0).
		Background(pal.hover).Border(1, pal.hairline).Label(tl("后台听书")).Children(func() {
		if button("bg-book-open", fmt.Sprintf("回到%s：%s", a.modeAboutOf(m).short, s.title), func(ui.Color) { ui.Image(c, a.modeLogo(m)).Size(18, 18) }) {
			a.switchMode(m)
		}
		if button("bg-book-play", onOff(s.playing, "暂停听书", "继续听书"), func(color ui.Color) {
			ui.Icon(c, onOff(s.playing, iconPause, iconPlay)).Size(12, 12).TextColor(color)
		}) {
			s.toggle()
		}
		if button("bg-book-stop", "关闭后台听书", func(color ui.Color) {
			ui.Icon(c, iconClose).Size(12, 12).TextColor(color)
		}) {
			s.stop()
		}
	})
}

func (a *app) bookOverlapRow(c *ui.Context, row func(string, string, func())) {
	row("听书时允许其他平台同时出声", "切到其他平台会接着听书，喜马拉雅和番茄听书都一样。关闭时，其他平台一出声听书就暂停；打开后两边一起播放", func() {
		ui.Switch(c.Key("bookOverlap"), &a.bookOverlap).Label(tl("听书时允许其他平台同时出声开关"))
	})
}
