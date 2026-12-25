package app

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/egoist/mygo/ui"
)

// The window speaks Chinese, or English with 界面语言 / Language set to
// English (#228). The code keeps its Chinese: settings, choices and the
// values compared stay as they are, and only what the window shows goes
// through tl on its way to the screen.

const (
	langChinese = "zh-Hans"
	langEnglish = "en"
)

// uiEnglish is whether the window shows English.
var (
	uiEnglish atomic.Bool
	uiLangMu  sync.Mutex
)

func init() { syncMygoLocale(false) }

// setUILang switches the window's language: "en" for English, anything
// else for Chinese. The next frame shows it.
func setUILang(lang string) {
	english := lang == langEnglish
	uiLangMu.Lock()
	uiEnglish.Store(english)
	syncMygoLocale(english)
	uiLangMu.Unlock()
}

// syncMygoLocale keeps MyGo's own controls, context menus, menu roles, and
// native dialog buttons on the same language as MyDouyin (#501). SetLanguages
// enforces the chosen language on any OS locale without writing a separate
// locale file under PathUserData or mutating macOS user defaults in tests.
func syncMygoLocale(english bool) {
	tag := langChinese
	if english {
		tag = langEnglish
	}
	if langs := mygo.App.Languages(); len(langs) == 1 && langs[0] == tag {
		return
	}
	mygo.App.SetLanguages(tag)
}

// uiLang is the language for settings.json: "en", or "" for Chinese.
func uiLang() string {
	if uiEnglish.Load() {
		return langEnglish
	}
	return ""
}

// tl is s as the window shows it: s itself in Chinese, and in English its
// line of enText, or, for s made of a template of enText and the values
// filled into it ("已关注 " + name, fmt.Sprintf("共 %d 集", n)), the
// template's English with each value translated in turn. What enText
// does not know stays as it is: a title, a name, a comment.
func tl(s string) string {
	if !uiEnglish.Load() {
		if trMissed != nil && hasHan(s) {
			english(s)
		}
		return s
	}
	if !cjk(s) {
		return s
	}
	return english(s)
}

// trMissed, set by the tests' audit (DY_I18N_MISSED), hears each string tl
// is given whose English still has Chinese, in either language.
var trMissed func(zh, en string)

func english(s string) string {
	en, ok := enText[s]
	if !ok {
		en = trMatch(s, 0)
	}
	if trMissed != nil && hasHan(en) {
		trMissed(s, en)
	}
	return en
}

// langSegmented is the bilingual Language segmented control in 设置 → 外观与窗口:
// each language keeps its own native name so anyone can always switch back.
func langSegmented(c *ui.Context) {
	cur := onOff(uiEnglish.Load(), "English", "简体中文")
	ui.Row(c.Key("uiLang")).Padding(3).Gap(2).Radius(9).AlignItems(ui.Center).
		Background(onOff(pal.dark, ui.RGBA(0, 0, 0, 0.28), ui.RGBA(17, 20, 30, 0.06))).
		Border(1, pal.hairline).Label("Language / 界面语言").Children(func() {
		for _, opt := range []string{"简体中文", "English"} {
			on := opt == cur
			b := ui.ButtonBase(c.Key("uiLang:" + opt)).Height(26).PaddingX(10).Radius(6).Center().FocusRing(false).
				AccessSelected(on).Label(opt)
			switch {
			case on:
				b.Background(onOff(pal.dark, ui.Hex("#2c2e38"), ui.Hex("#ffffff")))
			case b.Hovered() || b.FocusVisible():
				b.Background(pal.hover)
			}
			b.Children(func() {
				ui.Text(c, opt).FontSize(12).FontWeight(boldWeight(onOff(on, 600, 500))).
					TextColor(onOff(on, pal.strong, pal.muted)).SingleLine()
			})
			if b.Clicked() && !on {
				setUILang(onOff(opt == "English", langEnglish, ""))
			}
		}
	})
}

// countEnglish is a count as English says it: 999, 12.3K, 4.5M, 1.2B.
func countEnglish(n int64) string {
	for _, u := range []struct {
		at  float64
		suf string
	}{{1e9, "B"}, {1e6, "M"}, {1e3, "K"}} {
		if f := float64(n); f >= u.at {
			return strings.TrimSuffix(strconv.FormatFloat(f/u.at, 'f', 1, 64), ".0") + u.suf
		}
	}
	return strconv.FormatInt(n, 10)
}

// agoEnglish is ago in English: 5 min ago, 3 h ago, 2 days ago, then Jan 2,
// with the year if not this one.
func agoEnglish(t, now time.Time, d time.Duration) string {
	switch {
	case d < time.Hour:
		return strconv.Itoa(max(1, int(d.Minutes()))) + " min ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d.Hours())) + " h ago"
	case d < 48*time.Hour:
		return "1 day ago"
	case d < 7*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + " days ago"
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	default:
		return t.Format("Jan 2, 2006")
	}
}

// trSelect is ui.Select showing its options through tl. *selected and
// options stay the code's own, so what it compares and saves is the same
// in either language.
func trSelect(c *ui.Context, selected *string, options []string) ui.Element {
	if !uiEnglish.Load() {
		return styledSelect(c, selected, options)
	}
	shown := make([]string, len(options))
	for i, o := range options {
		shown[i] = tl(o)
	}
	pick := tl(*selected)
	e := styledSelect(c, &pick, shown)
	if i := slices.Index(shown, pick); i >= 0 {
		*selected = options[i]
	}
	return e
}

// styledSelect matches ui.Select's look and returned trigger Element while
// guaranteeing an opaque popup panel background (#537). The root window theme
// leaves Background transparent so the native video layer shows through, which
// otherwise makes ui.Select popups outside themed dialogs translucent.
func styledSelect(c *ui.Context, selected *string, options []string) ui.Element {
	t := c.Theme()
	sel := ui.SelectBase(c, selected)
	b := sel.Trigger
	face := t.Surface
	if b.Pressed() {
		face = t.SurfacePressed
	} else if b.Hovered() {
		face = t.SurfaceHover
	}
	b.Padding(t.Space(1.5), t.Space(3.5)).Gap(t.Space(1.5)).Radius(t.Radius).
		Background(face).TextColor(t.Text).Justify(ui.SpaceBetween).MinWidth(t.Space(35))
	if t.Border.A > 0 {
		b.Border(1, t.Border)
	}
	b.Children(func() {
		ui.Text(c, *selected).SingleLine()
		ui.Box(c).Size(t.Space(2.5), t.Space(2.5)).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
			var path ui.Path
			path.MoveTo(r.X+r.W*0.1, r.Y+r.H*0.3).LineTo(r.X+r.W*0.5, r.Y+r.H*0.7).LineTo(r.X+r.W*0.9, r.Y+r.H*0.3)
			p.StrokePath(&path, 1.5, t.TextMuted)
		})
	})
	popupBg := t.Background
	if popupBg.A < 255 {
		popupBg = pal.popover
		if popupBg.A < 255 {
			popupBg = onOff(t.Dark, baseDark.Background, baseLight.Background)
		}
	}
	sel.Popup(func(panel ui.Element) {
		panel.Margin(t.Space(1), 0, 0, 0).Padding(t.Space(1)).Radius(t.Radius+2).
			Background(popupBg).Border(1, t.Border).
			Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.18))
		ui.Scroll(c).Shrink(1).Children(func() {
			for _, opt := range options {
				item := sel.Item(opt).Padding(t.Space(1.5), t.Space(2.5)).Radius(t.Radius)
				switch {
				case item.Highlighted():
					item.Background(t.Accent).TextColor(t.AccentText)
				case opt == *selected:
					item.Background(t.Surface)
				}
				item.Children(func() { ui.Text(c, opt).SingleLine() })
			}
		})
	})
	return b
}

// tiktokRegionSelect renders the TikTok region dropdown with two-column rows
// (ISO code + localized region name) plus a custom-code option (#1255), while
// keeping the opaque popup panel geometry from styledSelect.
func tiktokRegionSelect(c *ui.Context, selected *string) ui.Element {
	t := c.Theme()
	sel := ui.SelectBase(c, selected)
	b := sel.Trigger
	face := t.Surface
	if b.Pressed() {
		face = t.SurfacePressed
	} else if b.Hovered() {
		face = t.SurfaceHover
	}
	b.Padding(t.Space(1.5), t.Space(3.5)).Gap(t.Space(1.5)).Radius(t.Radius).
		Background(face).TextColor(t.Text).Justify(ui.SpaceBetween).MinWidth(t.Space(35))
	if t.Border.A > 0 {
		b.Border(1, t.Border)
	}
	b.Children(func() {
		ui.Text(c, tl(*selected)).SingleLine()
		ui.Box(c).Size(t.Space(2.5), t.Space(2.5)).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
			var path ui.Path
			path.MoveTo(r.X+r.W*0.1, r.Y+r.H*0.3).LineTo(r.X+r.W*0.5, r.Y+r.H*0.7).LineTo(r.X+r.W*0.9, r.Y+r.H*0.3)
			p.StrokePath(&path, 1.5, t.TextMuted)
		})
	})
	popupBg := t.Background
	if popupBg.A < 255 {
		popupBg = pal.popover
		if popupBg.A < 255 {
			popupBg = onOff(t.Dark, baseDark.Background, baseLight.Background)
		}
	}
	sel.Popup(func(panel ui.Element) {
		panel.Margin(t.Space(1), 0, 0, 0).Padding(t.Space(1)).Radius(t.Radius+2).
			Background(popupBg).Border(1, t.Border).
			Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.18))
		ui.Scroll(c).Shrink(1).Children(func() {
			for _, preset := range tiktokRegionPresets {
				item := sel.Item(preset.label).Row().AlignItems(ui.Center).
					Padding(t.Space(1.5), t.Space(2.5)).Radius(t.Radius).Label(tl(preset.label))
				switch {
				case item.Highlighted():
					item.Background(t.Accent).TextColor(t.AccentText)
				case preset.label == *selected:
					item.Background(t.Surface)
				}
				item.Children(func() {
					ui.Text(c, preset.code).FontWeight(boldWeight(600)).SingleLine()
					ui.Spacer(c)
					ui.Text(c, tl(preset.name)).TextColor(onOff(item.Highlighted(), t.AccentText, t.TextMuted)).SingleLine()
				})
			}
			customItem := sel.Item(tiktokRegionCustomChoice).
				Padding(t.Space(1.5), t.Space(2.5)).Radius(t.Radius).Label(tl(tiktokRegionCustomChoice))
			switch {
			case customItem.Highlighted():
				customItem.Background(t.Accent).TextColor(t.AccentText)
			case tiktokRegionCustomChoice == *selected:
				customItem.Background(t.Surface)
			}
			customItem.Children(func() {
				ui.Text(c, tl(tiktokRegionCustomChoice)).SingleLine()
			})
		})
	})
	return b
}

// cjk is whether s has Chinese in it, or Chinese punctuation: （）、：「」.
func cjk(s string) bool {
	for _, r := range s {
		if r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFF65 || r >= 0x2E80 && unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func hasHan(s string) bool {
	for _, r := range s {
		if r >= 0x2E80 && unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// A template is a line of enText with verbs, matched against the whole of
// a string the window shows.
type template struct {
	re    *regexp.Regexp
	probe string // its longest fixed part: a string without it cannot match
	en    string
	fixed int // how many runes it fixes: the more, the sooner it is tried
}

// A piece is a line of enText a string can start with: its Chinese, or for
// a template that starts and ends with fixed text, re to match it.
type piece struct {
	zh, en string
	re     *regexp.Regexp
}

var (
	templatesOnce sync.Once
	templates     []template
	pieces        map[rune][]piece // by their first rune, the longest first

	trMu   sync.Mutex
	trSeen = map[string]string{} // what trMatch gave each string asked for
)

// verbRE finds the fmt verbs of a template: %% stays a percent sign.
var verbRE = regexp.MustCompile(`%(?:%|(\[\d+\])?[-+# 0]*\d*(?:\.\d+)?[a-zA-Z])`)

func compileTemplates() {
	pieces = map[rune][]piece{}
	addPiece := func(p piece) {
		_, size := utf8.DecodeRuneInString(p.zh)
		first := p.zh[:size]
		if strings.HasPrefix(p.zh, "%d") { // "%d 部待上线" starts with a number
			first = "-0123456789"
		}
		for _, r := range first {
			pieces[r] = append(pieces[r], p)
		}
	}
	for zh, en := range enText {
		if !strings.Contains(zh, "%") {
			addPiece(piece{zh: zh, en: en})
			continue
		}
		var re strings.Builder
		re.WriteString(`(?s)^`)
		probe, fixed, verbs, last := "", 0, 0, 0
		adjacent, afterVerb := false, false // %s%s: no telling where one value ends
		addFixed := func(s string) {
			re.WriteString(regexp.QuoteMeta(s))
			fixed += len([]rune(strings.ReplaceAll(s, " ", ""))) // " · " fixes less than "（）"
			if len(s) > len(probe) {
				probe = s
			}
		}
		for _, m := range verbRE.FindAllStringIndex(zh, -1) {
			v := zh[m[0]:m[1]]
			if afterVerb && m[0] == last && v != "%%" {
				adjacent = true
			}
			addFixed(zh[last:m[0]])
			last = m[1]
			afterVerb = v != "%%"
			if v == "%%" {
				addFixed("%")
				continue
			}
			verbs++
			if v[len(v)-1] == 'd' {
				re.WriteString(`(-?\d+)`)
			} else {
				re.WriteString(`(.*?)`) // "" too: onOff(want, "", "取消") + "赞评论"
			}
		}
		if verbs == 0 || adjacent {
			continue
		}
		addFixed(zh[last:])
		if first := verbRE.FindStringIndex(zh); (first[0] > 0 || strings.HasPrefix(zh, "%d")) && last < len(zh) {
			addPiece(piece{zh, en, regexp.MustCompile(re.String())})
		}
		re.WriteString(`$`)
		templates = append(templates, template{regexp.MustCompile(re.String()), probe, en, fixed})
	}
	slices.SortFunc(templates, func(a, b template) int {
		if a.fixed != b.fixed {
			return b.fixed - a.fixed
		}
		if a.en != b.en {
			return strings.Compare(a.en, b.en)
		}
		return len(b.probe) - len(a.probe) // "快速打开 %s" before "快速打开%s", which takes the space in
	})
	for _, ps := range pieces {
		slices.SortFunc(ps, func(a, b piece) int {
			if len(a.zh) != len(b.zh) {
				return len(b.zh) - len(a.zh)
			}
			return strings.Compare(a.zh, b.zh)
		})
	}
}

// segment is s as pieces of enText one after another, each the longest
// that fits, with what is not Chinese between them kept: what += built,
// as "1 部待上线 · 1 部已上线" + " · 正在检查…". ok is false if some Chinese fits none.
func segment(s string, depth int) (en string, ok bool) {
	var b strings.Builder
	write := func(en string) { // words of two pieces apart: 热门推荐, Popular For You
		last, _ := utf8.DecodeLastRuneInString(b.String())
		first, _ := utf8.DecodeRuneInString(en)
		if b.Len() > 0 && wordRune(last) && wordRune(first) {
			b.WriteByte(' ')
		}
		b.WriteString(en)
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		matched := false
		for _, p := range pieces[r] {
			if p.re == nil {
				if strings.HasPrefix(s[i:], p.zh) {
					write(p.en)
					i += len(p.zh)
					matched = true
					break
				}
			} else if m := p.re.FindStringSubmatch(s[i:]); m != nil {
				write(fillTemplate(p.en, m[1:], depth))
				i += len(m[0])
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		if r >= 0x2E80 && unicode.Is(unicode.Han, r) {
			return s, false
		}
		b.WriteString(s[i : i+size])
		i += size
	}
	return b.String(), !hasHan(b.String())
}

func wordRune(r rune) bool { return r < 0x2E80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) }

// trMatch is s through the templates, or else as pieces one after another
// (segment), or s itself, remembered for the next frame.
func trMatch(s string, depth int) string {
	trMu.Lock()
	en, ok := trSeen[s]
	trMu.Unlock()
	if ok {
		return en
	}
	templatesOnce.Do(compileTemplates)
	// The first template whose English is all English, or else the first
	// that fits: "B站首页 · 热门 · 弹幕（⌘4）" splits at its （ first.
	en = s
	for _, t := range templates {
		if !strings.Contains(s, t.probe) {
			continue
		}
		if m := t.re.FindStringSubmatch(s); m != nil {
			e := fillTemplate(t.en, m[1:], depth)
			if !hasHan(e) {
				en = e
				break
			}
			if en == s {
				en = e
			}
		}
	}
	if hasHan(en) {
		if e, ok := segment(s, depth); ok {
			en = e
		}
	}
	trMu.Lock()
	if len(trSeen) > 4096 {
		clear(trSeen)
	}
	trSeen[s] = en
	trMu.Unlock()
	return en
}

// fillTemplate puts values, each translated, in place of en's verbs, in
// order or by their [n].
func fillTemplate(en string, values []string, depth int) string {
	next := 0
	return verbRE.ReplaceAllStringFunc(en, func(v string) string {
		if v == "%%" {
			return "%"
		}
		i := next
		if strings.HasPrefix(v, "%[") {
			n, _ := strconv.Atoi(v[2:strings.IndexByte(v, ']')])
			i = n - 1
		}
		next = i + 1
		if i < 0 || i >= len(values) {
			return v
		}
		val := values[i]
		if depth < 4 && cjk(val) {
			if e, ok := enText[val]; ok {
				return e
			}
			return trMatch(val, depth+1)
		}
		return val
	})
}
