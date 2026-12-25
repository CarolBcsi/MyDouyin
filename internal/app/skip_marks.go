package app

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

// skipMarks are where an episode's opening ends and its ending starts, read
// from how many comments fly: players skip both, and few comments are sent
// there. Zero for one that does not show. n, dur and loaded are what they were
// read from.
type skipMarks struct {
	n      int
	dur    time.Duration
	loaded bool

	intro, outro time.Duration
}

// skipHint is what the 片头片尾 menu offers for a title besides the lengths
// everyone gets, and the words the opening's is offered in.
type skipHint struct {
	introLabel   string
	intro, outro time.Duration // how long each is, 0 for unknown
}

const (
	markBin  = 10 * time.Second
	markBusy = 40 // comments a bin in the story itself: with fewer, chance makes the steps
)

// readSkipMarks finds the marks in list, time-ordered. The ending needs all of
// the danmaku (loaded), or a part still to come would look like one.
func readSkipMarks(list []dmBullet, dur time.Duration, loaded bool) skipMarks {
	m := skipMarks{n: len(list), dur: dur, loaded: loaded}
	if dur < 8*time.Minute || len(list) == 0 {
		return m
	}
	bins := make([]int, int(dur/markBin)+1)
	for _, b := range list {
		if i := int(b.At / markBin); i >= 0 && i < len(bins) {
			bins[i]++
		}
	}
	median := func(from, to int) int {
		s := slices.Sorted(slices.Values(bins[from:to]))
		return s[len(s)/2]
	}
	// The first comments of an episode greet it, so its opening is quiet from
	// 0:30 on, until the story starts at once. A scene ahead of the opening is
	// busy: nothing is skipped then.
	if busy := median(20, 30); busy >= markBusy {
		for i := 3; i <= 18; i++ {
			if bins[i]*10 < busy*6 {
				continue
			}
			if i >= 6 && min(bins[i+1], bins[i+2])*10 >= busy*8 && (bins[i-1]+bins[i-2]+bins[i-3])*10 <= 3*busy*4 {
				m.intro = time.Duration(i) * markBin
			}
			break
		}
	}
	if !loaded {
		return m
	}
	// The last bin the story fills; all after it is quiet, though not empty as
	// danmaku that failed to load would be.
	n := len(bins)
	if busy := median(n-48, n-24); busy >= markBusy {
		last := n - 1
		for last > n-30 && bins[last]*10 < busy*4 {
			last--
		}
		after := 0
		for _, c := range bins[last+1:] {
			after += c
		}
		if quiet := n - 1 - last; quiet >= 3 && last > n-30 && bins[last]*10 >= busy*4 && after >= quiet {
			m.outro = time.Duration(last+1) * markBin
		}
	}
	return m
}

func (pl *pluginPlayer) skipMarks(dur time.Duration) skipMarks {
	if m := &pl.marks; m.n != len(pl.danmaku) || m.dur != dur || m.loaded != pl.dmLoaded {
		*m = readSkipMarks(pl.danmaku, dur, pl.dmLoaded)
	}
	return pl.marks
}

func (pl *pluginPlayer) skipHint(dur time.Duration) skipHint {
	m := pl.skipMarks(dur)
	return skipHint{introLabel: "使用识别到的片头", intro: m.intro, outro: onOff(m.outro > 0, dur-m.outro, 0)}
}

// pluginSkipButton offers to skip the opening or ending playing now, once: a
// rule for every episode is the 片头片尾 menu's, which has the same lengths.
func (a *app) pluginSkipButton(c *ui.Context, p *pluginApp, pl *pluginPlayer, at, dur time.Duration) {
	if a.clear || pl.pl.vp == nil || pl.loading || pl.finished || pl.isLive() || pl.isAudioStage() {
		return
	}
	m := pl.skipMarks(dur)
	var label string
	switch {
	case m.intro > 0 && at < m.intro-3*time.Second:
		label = "跳过片头"
	case m.outro > 0 && at >= m.outro && pl.canNext():
		label = "跳过片尾"
	default:
		return
	}
	btn := ui.ButtonBase(c.Key("pl-"+p.id+"-skip-now")).Absolute().Right(16).Bottom(100).Height(34).PaddingX(16).Radius(17).
		Center().FocusRing(false).Label(tl(label)).Border(1, ui.RGBA(255, 255, 255, 0.28))
	btn.Background(ui.RGBA(0, 0, 0, onOff(btn.Hovered(), float32(0.85), 0.62))).Children(func() {
		ui.Text(c, tl(label)).FontSize(13).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
	})
	if !btn.Clicked() {
		return
	}
	if label == "跳过片头" {
		a.pluginSeek(p, pl, m.intro)
		a.toast = "已跳过片头，想每集都跳可在「片头片尾」里设置"
		return
	}
	a.toast = "已跳过片尾，播放下一集"
	a.pluginFinish(p, pl)
}
