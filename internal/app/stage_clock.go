package app

import (
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/egoist/mygo/ui"
)

// stageClock is 设置 → 播放与弹幕 → 画面与交互's 播放画面时间显示 (#1077, #1177):
// whether the picture shows the time of day, and when.
type stageClock string

const (
	stageClockOff    stageClock = "" // the default
	stageClockFull   stageClock = "fullScreen"
	stageClockAlways stageClock = "always"

	stageClockTZDefault = "Asia/Shanghai"
	stageClockTZLocal   = "local"
)

// stageClocks are the choices in 设置, in their order.
var stageClocks = []struct {
	clock stageClock
	label string
}{
	{stageClockOff, "关闭"},
	{stageClockFull, "仅全屏显示"},
	{stageClockAlways, "始终显示"},
}

type stageClockZone struct {
	id           string
	label        string
	fallbackName string
	fallbackOff  int // seconds east of UTC when LoadLocation is unavailable
}

var stageClockZones = []stageClockZone{
	{stageClockTZDefault, "中国 · 北京 (UTC+8)", "CST", 8 * 3600},
	{stageClockTZLocal, "跟随系统", "", 0},
	{"Asia/Tokyo", "日本 · 东京 (UTC+9)", "JST", 9 * 3600},
	{"Asia/Seoul", "韩国 · 首尔 (UTC+9)", "KST", 9 * 3600},
	{"Asia/Singapore", "新加坡 (UTC+8)", "SGT", 8 * 3600},
	{"Europe/London", "英国 · 伦敦 (UTC+0)", "GMT", 0},
	{"Europe/Paris", "法国 · 巴黎 (UTC+1)", "CET", 1 * 3600},
	{"America/New_York", "美国 · 纽约 (UTC-5)", "EST", -5 * 3600},
	{"America/Los_Angeles", "美国 · 洛杉矶 (UTC-8)", "PST", -8 * 3600},
	{"Australia/Sydney", "澳大利亚 · 悉尼 (UTC+10)", "AEST", 10 * 3600},
}

var (
	stageClockLoadLocFn = time.LoadLocation
	stageClockLocMu     sync.Mutex
	stageClockLocCache  = map[string]*time.Location{}
)

// parseStageClock reads a saved choice; anything else is off.
func parseStageClock(s string) stageClock {
	for _, c := range stageClocks {
		if string(c.clock) == s {
			return c.clock
		}
	}
	return stageClockOff
}

// parseStageClockTZ normalizes a saved timezone choice; unset or unknown values
// default to Beijing time (Asia/Shanghai, UTC+8) (#1177).
func parseStageClockTZ(s string) string {
	for _, z := range stageClockZones {
		if z.id == s {
			return z.id
		}
	}
	return stageClockTZDefault
}

func stageClockZoneByID(id string) stageClockZone {
	for _, z := range stageClockZones {
		if z.id == id {
			return z
		}
	}
	return stageClockZones[0]
}

func stageClockTZByLabel(label string) string {
	for _, z := range stageClockZones {
		if z.label == label {
			return z.id
		}
	}
	return stageClockTZDefault
}

// resolveStageClockLocation resolves a normalized timezone id to a *time.Location,
// falling back deterministically to time.FixedZone if LoadLocation fails (e.g. Windows without tzdata).
func resolveStageClockLocation(id string) *time.Location {
	if id == stageClockTZLocal {
		return time.Local
	}
	z := stageClockZoneByID(id)
	stageClockLocMu.Lock()
	if loc := stageClockLocCache[z.id]; loc != nil {
		stageClockLocMu.Unlock()
		return loc
	}
	stageClockLocMu.Unlock()

	loc, err := stageClockLoadLocFn(z.id)
	if err != nil || loc == nil {
		return time.FixedZone(z.fallbackName, z.fallbackOff)
	}
	stageClockLocMu.Lock()
	stageClockLocCache[z.id] = loc
	stageClockLocMu.Unlock()
	return loc
}

func (a *app) stageClockLocation() *time.Location {
	if a.stageClockTZ == "" {
		// Uninitialized zero-value app in tests that bypass loadSettings keeps local time.
		return time.Local
	}
	return resolveStageClockLocation(a.stageClockTZ)
}

func (k stageClock) label() string {
	for _, c := range stageClocks {
		if c.clock == k {
			return c.label
		}
	}
	return stageClocks[0].label
}

// shows reports whether the clock is over a picture full is whether it
// fills the screen.
func (k stageClock) shows(full bool) bool {
	return k == stageClockAlways || k == stageClockFull && full
}

func stageClockFormat(now time.Time, showDate, hideYear, showSeconds bool) string {
	switch {
	case showDate && hideYear && showSeconds:
		return now.Format("01-02 15:04:05")
	case showDate && hideYear:
		return now.Format("01-02 15:04")
	case showDate && showSeconds:
		return now.Format("2006-01-02 15:04:05")
	case showDate:
		return now.Format("2006-01-02 15:04")
	case showSeconds:
		return now.Format("15:04:05")
	default:
		return now.Format("15:04")
	}
}

func stageClockNextTick(now time.Time, showSeconds bool) time.Duration {
	step := time.Minute
	if showSeconds {
		step = time.Second
	}
	return now.Truncate(step).Add(step).Sub(now)
}

// Where the clock sits: stageClockInset from the picture's side, and
// stageClockTop down, or stageClockTopUnder while the player's controls show,
// clear of the back button and the title strip at the top.
const (
	stageClockInset    = 16
	stageClockTop      = 14
	stageClockTopUnder = 60
)

// drawStageClock puts the time over a player's stage, full telling whether
// it fills the screen and controls how far its controls show, 0 to 1. The
// pill passes every click to the picture and wakes once a minute (or once a
// second when 精确到秒 is enabled).
func (a *app) drawStageClock(c *ui.Context, full bool, controls float32) {
	if !a.stageClock.shows(full) {
		return
	}
	now := c.Now().In(a.stageClockLocation())
	c.After(stageClockNextTick(now, a.stageClockSeconds))
	text := stageClockFormat(now, a.stageClockDate, a.stageClockHideYear, a.stageClockSeconds)
	if a.stageClockFixed {
		controls = 0
	}
	pill := ui.Row(c.Key("stage-clock")).Absolute().Top(stageClockTop+(stageClockTopUnder-stageClockTop)*min(max(controls, 0), 1)).
		PaddingY(4).PaddingX(10).Radius(100).Background(ui.RGBA(0, 0, 0, 0.42)).Border(1, white.Alpha(0.12)).
		PassThrough().AccessHidden(true).ZIndex(19)
	if a.stageClockLeft {
		pill.Left(stageClockInset)
	} else {
		pill.Right(stageClockInset)
	}
	pill.Children(func() {
		ui.Text(c, rawStr(text)).FontSize(15).FontWeight(boldWeight(600)).FontFeatures(digitFeatures(c)).TextColor(white.Alpha(0.92)).SingleLine().PassThrough()
	})
}

// stageIndicatorTop is how far down the stage the value a key set shows
// (stageIndicator), under the clock where that sits at the top left.
func (a *app) stageIndicatorTop() float32 {
	if a.stageClock != stageClockOff && a.stageClockLeft {
		return stageClockTopUnder + 40
	}
	return 56
}

// stageClockRows are 播放画面时间显示 and its sub-options while enabled (#1077, #1177).
func (a *app) stageClockRows(s *settingsUI) {
	s.row("播放画面时间显示", "在播放画面上角显示当前时间（时:分），不挡画面点击；全屏时看时间无需退出全屏", func() {
		labels := make([]string, len(stageClocks))
		for i, k := range stageClocks {
			labels[i] = k.label
		}
		s.seg("stageClock", "播放画面时间显示选择", a.stageClock.label(), labels, func(v string) {
			for _, k := range stageClocks {
				if k.label == v {
					a.stageClock = k.clock
				}
			}
		})
	})
	if a.stageClock == stageClockOff {
		return
	}
	s.row("时间显示位置", "", func() {
		s.seg("stageClockLeft", "时间显示位置选择", onOff(a.stageClockLeft, "左上角", "右上角"), []string{"右上角", "左上角"}, func(v string) {
			a.stageClockLeft = v == "左上角"
		})
	})
	s.row("固定时间位置", "控制栏显示时保持在顶角，关闭后自动下移避开按钮", func() {
		ui.Switch(s.c.Key("stageClockFixed"), &a.stageClockFixed).Label(tl("固定时间位置开关"))
	})
	s.row("精确到秒", "显示时:分:秒；关闭时每分钟刷新以降低空闲开销", func() {
		ui.Switch(s.c.Key("stageClockSeconds"), &a.stageClockSeconds).Label(tl("精确到秒开关"))
	})
	s.row("显示日期", "在时间前显示年月日（YYYY-MM-DD）", func() {
		ui.Switch(s.c.Key("stageClockDate"), &a.stageClockDate).Label(tl("显示日期开关"))
	})
	if a.stageClockDate {
		s.row("隐藏年份", "仅显示月-日（MM-DD）", func() {
			ui.Switch(s.c.Key("stageClockHideYear"), &a.stageClockHideYear).Label(tl("隐藏年份开关"))
		})
	}
	s.row("地区 / 时区", "默认东八区北京时间，可切换其他常见时区或跟随系统", func() {
		cur := stageClockZoneByID(parseStageClockTZ(a.stageClockTZ)).label
		opts := make([]string, len(stageClockZones))
		for i, z := range stageClockZones {
			opts[i] = z.label
		}
		if trSelect(s.c.Key("stageClockTZ"), &cur, opts).Width(188).Label(tl("时间显示时区选择")).Changed() {
			a.stageClockTZ = stageClockTZByLabel(cur)
		}
	})
}
