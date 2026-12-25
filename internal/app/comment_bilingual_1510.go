package app

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/aisub"
	"douyin/internal/plugin"
	"douyin/internal/yt"
)

// 一键翻译 and 自动双语 over YouTube's comments and X's replies (#1510).
// 一键翻译 translates every foreign comment loaded; 自动双语, a setting,
// does so by itself as comments load and shows each translation under its
// original. Both only queue: the comment list drawing is what sends the next
// requests, so a list left behind asks for nothing more.

const (
	// YouTube's go to the custom translator or the free chain, many to a
	// request; X translates a post at a time.
	ytCommentTransBatch   = 12
	commentTransParallel  = 2
	pluginTransMaxFailRun = 3 // X's failures in a row that drop the queue
)

// setCommentBilingual turns 自动双语 on or off. Off puts the originals back
// and drops what is still queued.
func (a *app) setCommentBilingual(on bool) {
	a.commentBilingual = on
	if a.yt != nil && a.yt.player != nil && a.yt.player.comments != nil {
		cf := a.yt.player.comments
		cf.transSeen = 0
		if !on {
			for _, cm := range cf.transQueue {
				delete(cf.trans, cm.ID)
			}
			cf.transQueue = nil
		}
		for _, t := range cf.trans {
			t.show = on && t.text != ""
		}
	}
	for _, p := range a.plugins {
		for key := range p.tl.transFetched {
			if strings.HasPrefix(key, "cm:") {
				p.pluginShowReplyTrans(key, on)
			}
		}
	}
	a.saveSettings()
}

// commentTransBar is the line over a comment list: how the translating goes,
// 一键翻译 and 自动双语. It reports whether 一键翻译 was clicked.
func (a *app) commentTransBar(c *ui.Context, key string, busy bool, padX float32) (all bool) {
	ui.Row(c.Key(key)).Padding(6, padX, 6, padX).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, tl(onOff(busy, "正在翻译评论…", "外语评论翻译"))).FontSize(12).TextColor(pal.muted).Grow(1).Shrink(1).MinWidth(0).SingleLine()
		chip := func(id, label string, lit bool) ui.Element {
			b := ui.ButtonBase(c.Key(key + id)).Height(24).PaddingX(10).Radius(12).Center().Shrink(0).
				FocusRing(false).Cursor(ui.CursorPointer).Label(tl(label))
			b.Background(onOff(lit, pal.accent.Alpha(0.16), onOff(b.Hovered(), pal.hover, pal.pillBg))).Children(func() {
				ui.Text(c, tl(label)).FontSize(11.5).FontWeight(boldWeight(onOff(lit, 600, 500))).
					TextColor(onOff(lit, pal.accent, pal.muted)).SingleLine()
			})
			return b
		}
		all = chip("-all", "一键翻译", false).Disabled(busy).Clicked()
		if chip("-auto", onOff(a.commentBilingual, "自动双语：开", "自动双语：关"), a.commentBilingual).Clicked() {
			a.setCommentBilingual(!a.commentBilingual)
		}
	})
	ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
	return all
}

// ---------- YouTube ----------

// allLoaded is every comment that has come, the replies of open threads with
// their comment.
func (f *ytCommentFeed) allLoaded() []yt.Comment {
	out := slices.Clone(f.items)
	for _, cm := range f.items {
		if th := f.threads[cm.ID]; th != nil && th.open {
			out = append(out, th.items...)
		}
	}
	return out
}

// ytCommentTransBar draws the bar over yp's comments and moves their queue on.
func (a *app) ytCommentTransBar(c *ui.Context, yp *ytPlayer) {
	cf := yp.comments
	if len(cf.items) == 0 {
		return
	}
	busy := cf.transRunning > 0 || len(cf.transQueue) > 0
	if a.commentTransBar(c, "yt-cm-trans", busy, cmPadX) {
		if !a.ytQueueComments(cf, true) {
			a.toast = "没有需要翻译的评论"
		}
	}
	if a.commentBilingual {
		n := len(cf.items)
		for _, th := range cf.threads {
			if th.open {
				n += len(th.items)
			}
		}
		if n != cf.transSeen {
			cf.transSeen = n
			a.ytQueueComments(cf, false)
		}
	}
	a.ytSendCommentQueue(yp)
}

// ytQueueComments queues the foreign comments not translated yet, those that
// failed too when all is set, which also shows the translations hidden. It
// reports whether there was anything to do.
func (a *app) ytQueueComments(cf *ytCommentFeed, all bool) (found bool) {
	target := a.ytCommentTarget()
	for _, cm := range cf.allLoaded() {
		t := cf.trans[cm.ID]
		switch {
		case t != nil && t.text != "":
			if all {
				found, t.show = true, true
			}
			continue
		case t != nil && (t.busy || !all), cm.ID == "", !ytCommentNeedsTranslation(cm.Text, target):
			continue
		}
		if cf.trans == nil {
			cf.trans = map[string]*ytCommentTrans{}
		}
		cf.trans[cm.ID] = &ytCommentTrans{busy: true}
		cf.transQueue = append(cf.transQueue, cm)
		found = true
	}
	return found
}

// ytSendCommentQueue sends the next batches. One that fails whole fails the
// rest of the queue with it: every translator behind it has just refused.
func (a *app) ytSendCommentQueue(yp *ytPlayer) {
	cf := yp.comments
	if a.yt == nil || a.yt.svc == nil {
		return
	}
	svc, target := a.yt.svc, a.ytCommentTarget()
	for cf.transRunning < commentTransParallel && len(cf.transQueue) > 0 {
		n := min(ytCommentTransBatch, len(cf.transQueue))
		batch := slices.Clone(cf.transQueue[:n])
		cf.transQueue = cf.transQueue[n:]
		cues := make([]yt.SubtitleCue, n)
		for i, cm := range batch {
			cues[i].Text = cm.Text
		}
		custom, useCustom := a.customTranslation()
		bilingual := a.commentBilingual
		cf.transRunning++
		go func() {
			out := ytTranslateCues(svc, custom, useCustom, cues, target)
			a.post(func() {
				cf.transRunning--
				failed := 0
				for i, cm := range batch {
					t := cf.trans[cm.ID]
					if t == nil {
						continue
					}
					t.busy, t.text = false, out[i]
					t.failed = t.text == ""
					t.show = !t.failed && (a.commentBilingual || !bilingual)
					if t.failed {
						failed++
					}
				}
				if failed == len(batch) {
					for _, cm := range cf.transQueue {
						if t := cf.trans[cm.ID]; t != nil {
							t.busy, t.failed = false, true
						}
					}
					cf.transQueue = nil
				}
			})
		}()
	}
}

// ytTranslateCues is cues' translations, in order, "" for one that failed.
func ytTranslateCues(svc yt.Service, custom aisub.Config, useCustom bool, cues []yt.SubtitleCue, target string) []string {
	var got []yt.SubtitleCue
	if useCustom {
		got = ytCustomTranslate(svc, custom, cues, target)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		got, _ = svc.TranslateSubtitles(ctx, cues, target)
		cancel()
	}
	out := make([]string, len(cues))
	if len(got) == len(cues) {
		for i := range got {
			out[i] = strings.TrimSpace(got[i].Translated)
		}
	}
	return out
}

// ---------- X ----------

// pluginCommentTrans is the queue over one post's replies: comment IDs. What
// comes back is kept with the plugin's other translations (pluginTimeline).
type pluginCommentTrans struct {
	queue   []hostTransJob // key is the comment's ID
	running []string
	auto    bool // the queue is 自动双语's
	seen    int  // how many comments were loaded when last queued
	failRun int
}

func (p *pluginApp) pluginShowReplyTrans(key string, show bool) {
	if p.tl.transOverride == nil {
		p.tl.transOverride = map[string]int8{}
	}
	p.tl.transOverride[key] = onOff[int8](show, 1, -1)
}

// eachLoaded calls fn for every comment that has come, replies too.
func (cm *pluginComments) eachLoaded(fn func(plugin.CommentItem)) {
	for _, it := range cm.items {
		fn(it)
		replies := it.Replies
		if rs := cm.expanded[it.ID]; rs != nil {
			replies = rs.items
		}
		for _, r := range replies {
			fn(r.CommentItem)
		}
	}
}

// pluginReplyTransBar draws the bar over a post's replies, where the plugin
// translates, and moves their queue on.
func (a *app) pluginReplyTransBar(c *ui.Context, p *pluginApp, key string, cm *pluginComments) {
	if !p.supportsTranslate() || len(cm.items) == 0 {
		return
	}
	q := &cm.trans
	a.pluginReapReplyTrans(p, q)
	if a.commentTransBar(c, key, len(q.queue)+len(q.running) > 0, tlPx(24, p.uiScale())) {
		q.auto = false
		if !a.pluginQueueReplies(p, cm, true) {
			a.toast = "没有需要翻译的评论"
		}
	}
	if a.commentBilingual {
		n := 0
		cm.eachLoaded(func(plugin.CommentItem) { n++ })
		if n != q.seen {
			q.seen, q.auto = n, true
			a.pluginQueueReplies(p, cm, false)
		}
	} else {
		q.seen = 0
		if q.auto {
			q.queue = nil
		}
	}
	parallel := onOff(p.tl.host.svc != nil, commentTransParallel*hostTransBatch, commentTransParallel)
	for len(q.running) < parallel && len(q.queue) > 0 {
		id, text := q.queue[0].key, q.queue[0].text
		q.queue = q.queue[1:]
		q.running = append(q.running, id)
		a.pluginTimelineFetchTranslation(p, "cm:"+id, id, text)
	}
}

// pluginReapReplyTrans takes the replies answered off q.
func (a *app) pluginReapReplyTrans(p *pluginApp, q *pluginCommentTrans) {
	q.running = slices.DeleteFunc(q.running, func(id string) bool {
		key := "cm:" + id
		if p.tl.transBusy[key] {
			return false
		}
		if p.tl.transErr[key] != "" {
			q.failRun++
		} else {
			q.failRun = 0
			if q.auto && !a.commentBilingual { // turned off meanwhile
				p.pluginShowReplyTrans(key, false)
			}
		}
		return true
	})
	if q.failRun >= pluginTransMaxFailRun {
		q.queue, q.failRun = nil, 0
	}
}

// pluginQueueReplies is ytQueueComments for a post's replies.
func (a *app) pluginQueueReplies(p *pluginApp, cm *pluginComments, all bool) (found bool) {
	target := a.ytCommentTarget()
	cm.eachLoaded(func(it plugin.CommentItem) {
		key := "cm:" + it.ID
		body := strings.TrimSpace(timelineReplyCard(it).Description)
		switch {
		case it.ID == "":
			return
		case pluginTimelineResolveTrans(p, key, body, it.Translation).tr != nil:
			if all {
				found = true
				p.pluginShowReplyTrans(key, true)
			}
			return
		case p.tl.transFetched[key] != nil, p.tl.transBusy[key], slices.ContainsFunc(cm.trans.queue, func(j hostTransJob) bool { return j.key == it.ID }),
			!all && p.tl.transErr[key] != "",
			!it.Translatable && !timelineLooksForeignText(body), !ytCommentNeedsTranslation(body, target):
			return
		}
		cm.trans.queue = append(cm.trans.queue, hostTransJob{key: it.ID, text: body})
		found = true
	})
	return found
}

// pluginReplyBilingual is a reply's view with 自动双语 on: the original stays
// and under is its translation, "" for none or one the reader has hidden.
func (a *app) pluginReplyBilingual(p *pluginApp, cacheKey, body string, tv timelineTransView) (view timelineTransView, under string) {
	if !a.commentBilingual || tv.tr == nil || p.tl.transOverride[cacheKey] < 0 ||
		!ytCommentNeedsTranslation(body, a.ytCommentTarget()) {
		return tv, ""
	}
	tv.showTrans, tv.text = true, body
	return tv, strings.TrimSpace(tv.tr.Text)
}

func init() {
	enText = mergeEnText(enText, map[string]string{
		"外语评论翻译":    "Translate comments",
		"正在翻译评论…":   "Translating comments…",
		"一键翻译":      "Translate all",
		"自动双语：开":    "Auto bilingual: On",
		"自动双语：关":    "Auto bilingual: Off",
		"没有需要翻译的评论": "No comments to translate",
	})
}
