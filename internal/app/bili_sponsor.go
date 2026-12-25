package app

import (
	"context"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/netproxy"
)

// 空降助手 (#278): the segments a SponsorBlock-compatible server marks on B 站
// videos, each category's skipped or muted as it comes, offered for
// skipping, or only colored on the progress bar.

// A category's policy.
const (
	sponsorAuto   = "auto"   // skip it, or mute it, as it comes
	sponsorManual = "manual" // offer to skip it; a highlight offers a jump to it
	sponsorMark   = "mark"   // color it on the progress bar only
	sponsorOff    = "off"
)

var sponsorPolicyNames = map[string]string{sponsorAuto: "自动", sponsorManual: "手动", sponsorMark: "仅标色", sponsorOff: "关闭"}

type sponsorCategory struct {
	key, name, note string
	color           ui.Color
	def             string // its policy until the user picks another
}

// sponsorCategories are bili.SponsorCategories as 空降助手 shows them.
var sponsorCategories = []sponsorCategory{
	{"sponsor", "赞助广告", "恰饭口播与付费推广", ui.Hex("#00d400"), sponsorAuto},
	{"selfpromo", "自我推广", "UP 主自己的周边、频道或活动", ui.Hex("#ffff00"), sponsorManual},
	{"interaction", "三连提醒", "求点赞、投币、关注的口播", ui.Hex("#cc00ff"), sponsorManual},
	{"intro", "片头", "开场动画与过场", ui.Hex("#00ffff"), sponsorManual},
	{"outro", "片尾", "鸣谢与结束画面", ui.Hex("#0202ed"), sponsorManual},
	{"preview", "预告回顾", "内容预告或前情回顾", ui.Hex("#008fd6"), sponsorManual},
	{"padding", "凑时长", "没有内容的空白片段", ui.Hex("#9a9a9a"), sponsorManual},
	{"music_offtopic", "非音乐部分", "音乐视频里与音乐无关的部分", ui.Hex("#ff9900"), sponsorManual},
	{"poi_highlight", "精彩时刻", "进度条上标点，可一键空降", ui.Hex("#ff1684"), sponsorManual},
	{"filler", "离题闲聊", "与主题无关的插曲", ui.Hex("#7300ff"), sponsorMark},
	{"exclusive_access", "品牌合作", "整片的独家或合作内容", ui.Hex("#008a5c"), sponsorMark},
	{"jumpscare", "高能惊吓", "突然的惊吓画面，「自动」为临时静音", ui.Hex("#ff3b3b"), sponsorAuto},
}

func sponsorCategoryOf(key string) (sponsorCategory, bool) {
	for _, c := range sponsorCategories {
		if c.key == key {
			return c, true
		}
	}
	return sponsorCategory{}, false
}

func sponsorName(key string) string {
	if c, ok := sponsorCategoryOf(key); ok {
		return c.name
	}
	return key
}

// sponsorSettings are 空降助手's: off and with no server until the user
// fills one in, no community server built in; each category's policy where
// not its default.
type sponsorSettings struct {
	on        bool
	server    string
	policy    map[string]string
	serverBox ui.Handle
	testing   bool
	reveal    bool // scroll the settings to its panel once
}

func (s *sponsorSettings) ready() bool { return s.on && strings.TrimSpace(s.server) != "" }

func (s *sponsorSettings) policyOf(cat string) string {
	if p, ok := s.policy[cat]; ok {
		return p
	}
	if c, ok := sponsorCategoryOf(cat); ok {
		return c.def
	}
	return sponsorOff
}

// setPolicy keeps only the policies that differ from their category's default.
func (s *sponsorSettings) setPolicy(cat, p string) {
	c, _ := sponsorCategoryOf(cat)
	if p == c.def {
		delete(s.policy, cat)
		return
	}
	if s.policy == nil {
		s.policy = map[string]string{}
	}
	s.policy[cat] = p
}

// loadSponsorPolicy takes the saved policies a category and choice still have.
func loadSponsorPolicy(saved map[string]string) map[string]string {
	var s sponsorSettings
	for cat, p := range saved {
		if _, ok := sponsorCategoryOf(cat); ok && sponsorPolicyNames[p] != "" && !(cat == "poi_highlight" && p == sponsorAuto) {
			s.setPolicy(cat, p)
		}
	}
	return s.policy
}

// sponsorHTTP reaches the server through the system proxy, a server on this
// computer directly.
var sponsorHTTP = &http.Client{Transport: netproxy.NewTransport(func(req *http.Request) (*url.URL, error) {
	if h := req.URL.Hostname(); h == "localhost" || net.ParseIP(h).IsLoopback() {
		return nil, nil
	}
	return (*netproxy.Resolver)(nil).Proxy(req)
})}

func (b *biliApp) sponsorClient() *bili.SponsorClient {
	if b.sponsor == nil {
		b.sponsor = &bili.SponsorClient{HTTP: sponsorHTTP}
	}
	return b.sponsor
}

// biliSponsor is 空降助手 in one player: the video's segments, and what was
// done with the part's.
type biliSponsor struct {
	bvid    string
	segs    []bili.SponsorSegment // every part's
	loading bool
	err     string
	gen     int

	cid      int64           // the part the rest is about
	done     map[string]bool // skipped, dismissed or gone into by hand: left alone this playback
	muted    bool            // in a segment muted as it plays
	offer    string          // the segment offered for skipping now
	undo     sponsorUndo
	hovered  bool // the pointer is on its prompts, which keep the controls up
	menuOpen bool
}

// sponsorUndo is the last skip, for 撤销 until then.
type sponsorUndo struct {
	back  time.Duration
	name  string
	until time.Time
}

const (
	sponsorUndoFor   = 5 * time.Second
	sponsorMergeGap  = time.Second             // segments this close are skipped as one
	sponsorEndMargin = 1500 * time.Millisecond // a skip ending this near the end ends the part
)

func (s *biliSponsor) mark(id string) {
	if s.done == nil {
		s.done = map[string]bool{}
	}
	s.done[id] = true
}

// seekedTo leaves alone the segments the user went into by hand.
func (s *biliSponsor) seekedTo(t time.Duration) {
	for _, sg := range s.segs {
		if t >= sg.Start && t < sg.End {
			s.mark(sg.UUID)
		}
	}
}

// sponsorTarget is the BV the part playing is, its cid, and whether it is
// the video's only part, whose segments may have no cid.
func (bp *biliPlayer) sponsorTarget() (bvid string, cid int64, single bool) {
	if ep, ok := bp.currentPGCEpisode(); ok {
		if strings.HasPrefix(ep.BVID, "BV") {
			return ep.BVID, ep.CID, true
		}
		return "", 0, false
	}
	if !strings.HasPrefix(bp.video.BVID, "BV") {
		return "", 0, false
	}
	return bp.video.BVID, bp.currentCID(), len(bp.detail.Pages) <= 1
}

// part is the segments of the part playing.
func (bp *biliPlayer) sponsorPart() []bili.SponsorSegment {
	bvid, cid, single := bp.sponsorTarget()
	if bvid == "" || bvid != bp.sponsor.bvid {
		return nil
	}
	var out []bili.SponsorSegment
	for _, sg := range bp.sponsor.segs {
		if sg.CID == cid || (sg.CID == 0 && single) {
			out = append(out, sg)
		}
	}
	return out
}

// biliLoadSponsor asks for the segments of the video playing, once a video
// and quietly: playback never waits for them, and a server that does not
// answer leaves the video unmarked.
func (a *app) biliLoadSponsor(bp *biliPlayer) {
	sp := &bp.sponsor
	bvid, cid, _ := bp.sponsorTarget()
	if cid != sp.cid {
		sp.cid, sp.done, sp.muted, sp.offer, sp.undo = cid, nil, false, "", sponsorUndo{}
	}
	if !a.sponsor.ready() || bvid == "" || (bvid == sp.bvid && (sp.loading || sp.err == "")) {
		return
	}
	sp.gen++
	sp.bvid, sp.segs, sp.loading, sp.err = bvid, nil, true, ""
	gen, server, client := sp.gen, a.sponsor.server, a.bili.sponsorClient()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		segs, err := client.Segments(ctx, server, bvid)
		cancel()
		a.post(func() {
			if a.bili == nil || !a.bili.ownsPlayer(bp) || sp.gen != gen {
				return
			}
			sp.loading = false
			if err != nil {
				sp.err = err.Error()
				return
			}
			sp.segs = segs
		})
	}()
}

// sponsorStep is what the segments at a moment ask for: a skip to skipTo
// over the segments skipIDs, a mute, or a segment to offer.
type sponsorStep struct {
	skipTo  time.Duration
	skipIDs []string
	name    string
	mute    bool
	offer   string
}

func (s *biliSponsor) step(segs []bili.SponsorSegment, at time.Duration, policy func(string) string) sponsorStep {
	var st sponsorStep
	muting := func(sg bili.SponsorSegment) bool { return sg.Action == "mute" || sg.Category == "jumpscare" }
	skips := func(sg bili.SponsorSegment) bool {
		return sg.Action == "skip" && !muting(sg) && policy(sg.Category) == sponsorAuto && !s.done[sg.UUID]
	}
	for i, sg := range segs {
		if (sg.Action != "skip" && sg.Action != "mute") || at < sg.Start || at >= sg.End {
			continue
		}
		switch policy(sg.Category) {
		case sponsorAuto:
			if muting(sg) {
				st.mute = true
			} else if skips(sg) && st.skipTo == 0 {
				st.skipTo, st.skipIDs, st.name = sg.End, []string{sg.UUID}, sponsorName(sg.Category)
				for _, o := range segs[i+1:] {
					if o.Start > st.skipTo+sponsorMergeGap {
						break
					}
					if skips(o) {
						st.skipTo, st.skipIDs = max(st.skipTo, o.End), append(st.skipIDs, o.UUID)
					}
				}
			}
		case sponsorManual:
			if st.offer == "" && !s.done[sg.UUID] {
				st.offer = sg.UUID
			}
		}
	}
	return st
}

// biliSponsorTick does what the segment playing asks; true when it moved
// the playhead.
func (a *app) biliSponsorTick(bp *biliPlayer, at, dur time.Duration) bool {
	sp := &bp.sponsor
	var st sponsorStep
	if a.sponsor.ready() {
		st = sp.step(bp.sponsorPart(), at, a.sponsor.policyOf)
	}
	if st.mute != sp.muted {
		sp.muted = st.mute
		bp.applyVolume(a.biliSoundFor(bp))
	}
	sp.offer = st.offer
	if st.skipTo <= 0 {
		return false
	}
	a.biliSponsorSkip(bp, st, at, dur)
	return true
}

func (a *app) biliSponsorSkip(bp *biliPlayer, st sponsorStep, at, dur time.Duration) {
	sp := &bp.sponsor
	for _, id := range st.skipIDs {
		sp.mark(id)
	}
	sp.offer = ""
	sp.undo = sponsorUndo{back: at, name: st.name, until: time.Now().Add(sponsorUndoFor)}
	if dur > 0 && st.skipTo >= dur-sponsorEndMargin {
		a.biliFinish(bp, at, dur) // the next part plays, as when it ends
		return
	}
	bp.jump(st.skipTo)
	bp.dm = dmField{}
}

// biliSponsorUndo goes back to before the last skip, which stays done.
func (a *app) biliSponsorUndo(bp *biliPlayer) {
	back := bp.sponsor.undo.back
	bp.sponsor.undo = sponsorUndo{}
	wasDone := bp.finished
	bp.finished = false
	a.biliSeek(bp, back)
	if wasDone {
		bp.paused = false
		bp.playMedia(a.biliSoundFor(bp))
	}
}

// biliSponsorOverlay is the stage's prompts, above the rotate button: 撤销
// for a skip just made, 跳过 for a segment offered, 空降 to the highlight.
func (a *app) biliSponsorOverlay(c *ui.Context, bp *biliPlayer, at time.Duration, controls bool) {
	sp := &bp.sponsor
	now := time.Now()
	sp.hovered = false
	if !a.sponsor.ready() || (bp.owner == nil && a.pipOn) {
		return
	}
	segs := bp.sponsorPart()
	if !bp.paused {
		next := time.Duration(-1)
		for _, sg := range segs {
			for _, edge := range []time.Duration{sg.Start, sg.End} {
				if edge > at && (next < 0 || edge < next) {
					next = edge
				}
			}
		}
		if next > 0 && next-at < 500*time.Millisecond {
			c.After(next - at)
		}
	}
	var offer, poi *bili.SponsorSegment
	for i, sg := range segs {
		switch {
		case sg.UUID == sp.offer:
			offer = &segs[i]
		case poi == nil && controls && sg.Action == "poi" && a.sponsor.policyOf(sg.Category) == sponsorManual && at < sg.Start-time.Second && !sp.done[sg.UUID]:
			poi = &segs[i]
		}
	}
	undo := sp.undo.until.After(now)
	if undo {
		c.After(sp.undo.until.Sub(now))
	}
	if !undo && offer == nil && poi == nil {
		return
	}
	pill := func(key, label string, accent bool) bool { return biliStagePill(c, key, label, accent) }
	col := ui.Column(c.Key("bili-sponsor-pop")).Absolute().Right(16).Bottom(onOff(controls, rotationVODBottom+rotationButtonSize+10, 24)).Gap(8).AlignItems(ui.End)
	col.Children(func() {
		if undo {
			ui.Row(c).Height(32).PaddingStart(12).Gap(4).Radius(8).AlignItems(ui.Center).Background(ui.RGBA(0, 0, 0, 0.7)).Children(func() {
				ui.Text(c, tl(fmt.Sprintf("已跳过「%s」", tl(sp.undo.name)))).FontSize(12.5).TextColor(ui.RGBA(255, 255, 255, 0.85)).SingleLine()
				if pill("bili-sponsor-undo", "撤销", true) {
					a.biliSponsorUndo(bp)
				}
			})
		}
		if offer != nil {
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				if pill("bili-sponsor-skip", fmt.Sprintf("跳过「%s」", tl(sponsorName(offer.Category))), true) {
					a.biliSponsorSkip(bp, sponsorStep{skipTo: offer.End, skipIDs: []string{offer.UUID}, name: sponsorName(offer.Category)}, at, bp.duration())
				}
				if pill("bili-sponsor-dismiss", "不跳过", false) {
					sp.mark(offer.UUID)
					sp.offer = ""
				}
			})
		}
		if poi != nil && pill("bili-sponsor-poi", "空降到精彩时刻", true) {
			sp.mark(poi.UUID)
			a.biliSeek(bp, poi.Start)
		}
	})
	sp.hovered = col.Hovered()
}

// biliStagePill is a button the stage's prompts offer over the picture, dark
// in either theme; accent rings it in pink.
func biliStagePill(c *ui.Context, key, label string, accent bool) bool {
	b := ui.ButtonBase(c.Key(key)).Row().Height(32).PaddingX(12).Gap(6).Radius(8).AlignItems(ui.Center).FocusRing(false).Label(tl(label))
	b.Background(onOff(b.Hovered(), ui.RGBA(0, 0, 0, 0.86), ui.RGBA(0, 0, 0, 0.7))).Border(1, onOff(accent, pal.accent.Alpha(0.7), ui.RGBA(255, 255, 255, 0.16)))
	b.Children(func() {
		ui.Text(c, tl(label)).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(onOff(accent && b.Hovered(), pal.accent, white)).SingleLine()
	})
	return b.Clicked()
}

// biliSponsorMarks are the colors the progress bar shows: a stretch from..to
// as fractions of the part, or a highlight's moment when poi.
type biliSponsorMark struct {
	from, to float32
	color    ui.Color
	poi      bool
	name     string
}

func (a *app) biliSponsorMarks(bp *biliPlayer, dur time.Duration) []biliSponsorMark {
	if !a.sponsor.ready() || dur <= 0 {
		return nil
	}
	var out []biliSponsorMark
	for _, sg := range bp.sponsorPart() {
		cat, ok := sponsorCategoryOf(sg.Category)
		if !ok || sg.Action == "full" || a.sponsor.policyOf(sg.Category) == sponsorOff {
			continue
		}
		out = append(out, biliSponsorMark{
			from:  min(1, float32(sg.Start)/float32(dur)),
			to:    min(1, float32(sg.End)/float32(dur)),
			color: cat.color,
			poi:   sg.Action == "poi",
			name:  cat.name,
		})
	}
	return out
}

// sponsorMarkAt is the name of the mark under the pointer at frac, a
// highlight within a few pixels of it on a bar w wide.
func sponsorMarkAt(marks []biliSponsorMark, frac, w float32) string {
	for _, m := range marks {
		if m.poi && w > 0 && (m.from-frac)*w <= 6 && (frac-m.from)*w <= 6 {
			return m.name
		}
	}
	for _, m := range marks {
		if !m.poi && frac >= m.from && frac < m.to {
			return m.name
		}
	}
	return ""
}

func drawSponsorMarks(p *ui.Painter, r ui.Rect, y, h float32, marks []biliSponsorMark) {
	for _, m := range marks {
		if m.poi {
			p.Fill(ui.Rect{X: r.X + r.W*m.from - 2, Y: y - 2, W: 4, H: h + 4}, m.color, 2)
			continue
		}
		p.Fill(ui.Rect{X: r.X + r.W*m.from, Y: y, W: max(2, r.W*(m.to-m.from)), H: h}, m.color.Alpha(0.9), 0)
	}
}

// biliSponsorBadges name in the watch header what a whole video is marked.
func (a *app) biliSponsorBadges(c *ui.Context, bp *biliPlayer) {
	if !a.sponsor.ready() {
		return
	}
	for _, sg := range bp.sponsorPart() {
		cat, ok := sponsorCategoryOf(sg.Category)
		if !ok || sg.Action != "full" || a.sponsor.policyOf(sg.Category) == sponsorOff {
			continue
		}
		ui.Row(c.Key("bili-sponsor-full:" + sg.UUID)).Height(22).PaddingX(8).Gap(5).Radius(6).AlignItems(ui.Center).Shrink(0).
			Background(cat.color.Alpha(0.14)).Tooltip(tl("空降助手：整个视频都是这一类")).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(cat.color)
			ui.Text(c, tl(fmt.Sprintf("整片 · %s", tl(cat.name)))).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(pal.text).SingleLine()
		})
	}
}

// biliSponsorMenu is the bar's 空降: switch it, see the part's segments and
// jump to one, or go to its settings.
func (a *app) biliSponsorMenu(c *ui.Context, bp *biliPlayer) {
	sp := &bp.sponsor
	btn := chip(c.Key("bili-sponsor"), "空降", a.sponsor.ready())
	btn.Label(tl("空降助手"))
	if btn.Clicked() {
		sp.menuOpen = !sp.menuOpen
		if sp.menuOpen {
			bp.qualityOpen, bp.speedOpen, bp.volumeOpen, bp.dmSettingsOpen, bp.subtitleOpen, bp.coinOpen = false, false, false, false, false, false
		}
	}
	a.barMenu(c, "bili-sponsor-menu", btn, &sp.menuOpen, 240, func() {
		if choice(c, onOff(a.sponsor.on, "关闭空降助手", "开启空降助手"), false).Clicked() {
			a.sponsor.on = !a.sponsor.on
			a.biliLoadSponsor(bp)
			a.biliSponsorTick(bp, bp.currentPos(), bp.duration())
		}
		if a.sponsor.on {
			n := 0
			for _, sg := range bp.sponsorPart() {
				if sg.Action == "full" || a.sponsor.policyOf(sg.Category) == sponsorOff {
					continue
				}
				n++
				span := biliClock(sg.Start)
				if sg.Action != "poi" {
					span += "–" + biliClock(sg.End)
				}
				if choice(c, span+"  "+tl(sponsorName(sg.Category)), false).Clicked() {
					sp.menuOpen = false
					a.biliSeek(bp, sg.Start)
				}
			}
			status := ""
			switch {
			case sp.loading:
				status = "载入中…"
			case sp.err != "":
				status = "连不上空降助手服务器"
			case n == 0:
				status = "这一 P 没有空降标注"
			}
			if status != "" {
				ui.Text(c, tl(status)).FontSize(12).TextColor(vid.faint).Padding(6, 12)
			}
		}
		if choice(c, "空降设置…", false).Clicked() {
			sp.menuOpen = false
			a.openSponsorSettings()
		}
	})
}

// openSponsorSettings opens 各模式专属 → 哔哩哔哩 with 空降助手 expanded.
func (a *app) openSponsorSettings() {
	a.settingsSponsorOpen, a.sponsor.reveal = true, true
	a.openModeSettings(modeBili)
}

// sponsorRows are 空降助手's settings: on, the server, each category's policy.
func (a *app) sponsorRows(c *ui.Context, row func(string, string, func()), seg func(string, string, string, []string, func(string))) {
	s := &a.sponsor
	if top := ui.Box(c.Key("sponsor-top")); s.reveal {
		top.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart}) // the panel is far down the page
		s.reveal = false
	}
	row("开启空降助手", "按社区标注跳过广告、片头片尾，需先填写服务器", func() {
		ui.Switch(c.Key("sponsorOn"), &s.on).Label(tl("空降助手开关"))
	})
	row("服务器地址", "兼容 SponsorBlock 协议，不内置任何地址", func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("sponsorServer-wrap")).Width(210).Height(32).PaddingX(10).Radius(8).AlignItems(ui.Center).
				Background(pal.searchTint).Border(1, onOff(c.Focused(s.serverBox), pal.focusBorder, pal.searchBorder)).Children(func() {
				ui.TextInputBase(c.Key("sponsorServer"), &s.server).Bind(&s.serverBox).Grow(1).Placeholder("https://...").FontSize(12.5).Label(tl("空降助手服务器地址"))
			})
			b := ui.Button(c.Key("sponsorTest"), tl(onOff(s.testing, "连接中…", "测试连接")))
			if s.testing || strings.TrimSpace(s.server) == "" {
				b.Disabled(true)
			} else if b.Clicked() {
				a.sponsorTest()
			}
		})
	})
	for _, cat := range sponsorCategories {
		row(cat.name, cat.note, func() {
			var labels []string
			for _, p := range []string{sponsorAuto, sponsorManual, sponsorMark, sponsorOff} {
				if p != sponsorAuto || cat.key != "poi_highlight" {
					labels = append(labels, sponsorPolicyNames[p])
				}
			}
			seg("sponsor-"+cat.key, cat.name+"处理方式", sponsorPolicyNames[s.policyOf(cat.key)], labels, func(v string) {
				for p, name := range sponsorPolicyNames {
					if name == v {
						s.setPolicy(cat.key, p)
					}
				}
			})
		})
	}
	row("恢复默认", "各类片段的处理方式回到初始设置", func() {
		if ui.Button(c.Key("sponsorReset"), tl("恢复默认")).Disabled(len(s.policy) == 0).Clicked() {
			s.policy = nil
		}
	})
}

// sponsorTest is 测试连接: the server answers a segment query as the
// protocol says.
func (a *app) sponsorTest() {
	a.sponsor.testing = true
	server := a.sponsor.server
	client := &bili.SponsorClient{HTTP: sponsorHTTP}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := client.Check(ctx, server)
		cancel()
		a.post(func() {
			a.sponsor.testing = false
			a.toast = "空降助手服务器连接正常"
			if err != nil {
				a.toast = "连接失败：" + err.Error()
			}
		})
	}()
}

func cloneSponsorPolicy(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	return maps.Clone(m)
}
