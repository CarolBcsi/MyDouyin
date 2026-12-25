package app

import (
	"container/list"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/tiktok"
)

// Automatic translation for TikTok captions and comments (#1190).
// Cache and batch-queue state live exclusively on the UI goroutine.

const (
	ttTransCacheMax      = 2048
	ttTransMaxConcurrent = 2
	ttTransBatchMax      = 12
)

type ttTransKey struct{ target, text string }
type ttTransEntry struct {
	key   ttTransKey
	value string
}

type ttCommentJob struct {
	sh         *sheet
	text, targ string
	tr         *commentTrans
}

type ttTransState struct {
	items    map[ttTransKey]*list.Element
	lru      *list.List
	inFlight int
	pending  []ttCommentJob
}

func (s *ttTransState) get(target, text string) (string, bool) {
	if el, ok := s.items[ttTransKey{target, text}]; ok {
		s.lru.MoveToFront(el)
		return el.Value.(ttTransEntry).value, true
	}
	return "", false
}

func (s *ttTransState) put(target, text, translated string) {
	text, translated = strings.TrimSpace(text), strings.TrimSpace(translated)
	if text == "" || translated == "" {
		return
	}
	if s.items == nil {
		s.items, s.lru = make(map[ttTransKey]*list.Element, 64), list.New()
	}
	key := ttTransKey{target, text}
	if el, ok := s.items[key]; ok {
		el.Value = ttTransEntry{key, translated}
		s.lru.MoveToFront(el)
		return
	}
	s.items[key] = s.lru.PushFront(ttTransEntry{key, translated})
	if s.lru.Len() > ttTransCacheMax {
		oldest := s.lru.Back()
		delete(s.items, oldest.Value.(ttTransEntry).key)
		s.lru.Remove(oldest)
	}
}

func (a *app) setTTAutoTranslate(on bool) {
	a.ttAutoTranslate, a.ttAutoTransSet = on, true
	target := a.ytCommentTarget()
	if !on {
		for _, job := range a.ttTrans.pending {
			job.tr.busy, job.tr.autoTried = false, false
		}
		a.ttTrans.pending = nil
	}
	if s := a.shownVideo(); s != nil {
		s.descShowTrans = on && s.descTrans != "" && (s.descTransTarget == "" || s.descTransTarget == target)
		if on {
			s.descAutoTried, s.descTransFailed = false, false
		}
	}
	if a.sheet != nil {
		for _, tr := range a.sheet.trans {
			if tr != nil {
				tr.show = on && tr.text != "" && (tr.target == "" || tr.target == target)
				if on {
					tr.autoTried, tr.failed = false, false
				}
			}
		}
	}
}

func (a *app) ttCaptionCanTranslate(s *slot) bool {
	return a.isTikTok() && s != nil && ytCommentNeedsTranslation(s.v.Desc, a.ytCommentTarget())
}

// ttEnsureAutoDesc translates a TikTok caption automatically when enabled.
func (a *app) ttEnsureAutoDesc(s *slot) {
	if !a.isTikTok() || !a.ttAutoTranslate || s == nil {
		return
	}
	desc, target := strings.TrimSpace(s.v.Desc), a.ytCommentTarget()
	if !ytCommentNeedsTranslation(desc, target) {
		return
	}
	if s.descTransTarget != "" && s.descTransTarget != target {
		s.descTrans, s.descTransTarget, s.descShowTrans, s.descTransFailed, s.descAutoTried = "", "", false, false, false
	}
	if s.descTrans != "" || s.descTranslating || s.descAutoTried {
		return
	}
	if cached, ok := a.ttTrans.get(target, desc); ok {
		s.descTrans, s.descTransTarget, s.descShowTrans, s.descTransFailed, s.descAutoTried = cached, target, true, false, true
		return
	}
	fn := a.translateText
	if fn == nil {
		var fb func(string, string) (string, error)
		if tt := a.tt; tt != nil {
			fb = func(t, lang string) (string, error) { return tt.TranslateDescription(s.v.ID, t, lang) }
		}
		fn = a.preferCustomText(fb)
	}
	if fn == nil {
		return
	}
	s.descTranslating, s.descTransFailed, s.descAutoTried, s.descTransTarget = true, false, true, target
	go func() {
		translated, err := fn(desc, target)
		a.post(func() {
			s.descTranslating = false
			translated = strings.TrimSpace(translated)
			if err != nil || translated == "" {
				s.descTransFailed = true
				return
			}
			a.ttTrans.put(target, desc, translated)
			s.descTrans, s.descTransTarget, s.descTransFailed = translated, target, false
			if a.ttAutoTranslate {
				s.descShowTrans = true
			}
		})
	}()
}

func (a *app) ttBatchTranslator() func(texts []string, target string) []string {
	if fn := a.translateText; fn != nil {
		return func(texts []string, target string) []string {
			out := make([]string, len(texts))
			for i, t := range texts {
				if v, err := fn(t, target); err == nil {
					out[i] = strings.TrimSpace(v)
				}
			}
			return out
		}
	}
	var fallback func([]tiktok.SubtitleCue, string) ([]tiktok.SubtitleCue, error)
	if tt := a.tt; tt != nil {
		fallback = func(cues []tiktok.SubtitleCue, target string) ([]tiktok.SubtitleCue, error) {
			out := make([]tiktok.SubtitleCue, len(cues))
			if strings.HasPrefix(strings.ToLower(target), "zh") && len(cues) > 1 {
				var idx []int
				var single []tiktok.SubtitleCue
				for i, cue := range cues {
					if !strings.ContainsAny(cue.Text, "\r\n") {
						idx, single = append(idx, i), append(single, cue)
					}
				}
				if len(single) > 1 {
					if res, err := tt.TranslateCues(single, target); err == nil && len(res) == len(single) {
						for k, i := range idx {
							out[i].Text = strings.TrimSpace(res[k].Text)
						}
					}
				}
			}
			for i, cue := range cues {
				if out[i].Text == "" {
					if v, err := tt.TranslateText(cue.Text, target); err == nil {
						out[i].Text = strings.TrimSpace(v)
					}
				}
			}
			return out, nil
		}
	}
	batchFn := a.preferCustomCues(fallback)
	if batchFn == nil {
		return nil
	}
	return func(texts []string, target string) []string {
		cues := make([]tiktok.SubtitleCue, len(texts))
		for i, t := range texts {
			cues[i].Text = t
		}
		out := make([]string, len(texts))
		if res, err := batchFn(cues, target); err == nil {
			for i := 0; i < len(out) && i < len(res); i++ {
				out[i] = strings.TrimSpace(res[i].Text)
			}
		}
		return out
	}
}

// ttEnsureAutoComment queues a visible TikTok comment or reply for translation.
func (a *app) ttEnsureAutoComment(sh *sheet, cm dy.Comment) {
	if !a.isTikTok() || !a.ttAutoTranslate || sh == nil || cm.ID == "" {
		return
	}
	text, target := strings.TrimSpace(cm.Text), a.ytCommentTarget()
	if !ytCommentNeedsTranslation(text, target) {
		return
	}
	if sh.trans == nil {
		sh.trans = map[string]*commentTrans{}
	}
	tr := sh.trans[cm.ID]
	if tr != nil && tr.target != "" && tr.target != target {
		delete(sh.trans, cm.ID)
		tr = nil
	}
	if tr != nil && (tr.busy || tr.text != "" || tr.autoTried) {
		return
	}
	if cached, ok := a.ttTrans.get(target, text); ok {
		sh.trans[cm.ID] = &commentTrans{text: cached, target: target, show: true, autoTried: true}
		return
	}
	if a.translateText == nil && a.tt == nil {
		if _, ok := a.customTranslation(); !ok {
			return
		}
	}
	tr = &commentTrans{target: target, busy: true, autoTried: true}
	sh.trans[cm.ID] = tr
	a.ttTrans.pending = append(a.ttTrans.pending, ttCommentJob{sh: sh, text: text, targ: target, tr: tr})
}

// ttFlushCommentQueue dispatches queued comments in bounded concurrent batches.
func (a *app) ttFlushCommentQueue() {
	if !a.isTikTok() || !a.ttAutoTranslate {
		return
	}
	for a.ttTrans.inFlight < ttTransMaxConcurrent && len(a.ttTrans.pending) > 0 {
		var batch []ttCommentJob
		var target string
		rem := a.ttTrans.pending[:0]
		for _, job := range a.ttTrans.pending {
			if a.sheet != job.sh {
				job.tr.busy, job.tr.autoTried = false, false
				continue
			}
			if cached, ok := a.ttTrans.get(job.targ, job.text); ok {
				job.tr.busy, job.tr.failed, job.tr.text, job.tr.target, job.tr.show = false, false, cached, job.targ, a.ttAutoTranslate
				continue
			}
			if len(batch) < ttTransBatchMax && (target == "" || target == job.targ) {
				target, batch = job.targ, append(batch, job)
			} else {
				rem = append(rem, job)
			}
		}
		a.ttTrans.pending = rem
		fn := a.ttBatchTranslator()
		if len(batch) == 0 || fn == nil {
			for _, job := range batch {
				job.tr.busy, job.tr.autoTried = false, false
			}
			return
		}
		var uniq []string
		seen, jobIdx := make(map[string]int, len(batch)), make([]int, len(batch))
		for i, job := range batch {
			if idx, ok := seen[job.text]; ok {
				jobIdx[i] = idx
			} else {
				jobIdx[i], seen[job.text], uniq = len(uniq), len(uniq), append(uniq, job.text)
			}
		}
		a.ttTrans.inFlight++
		go func(target string) {
			results := fn(uniq, target)
			a.post(func() {
				a.ttTrans.inFlight--
				for i, job := range batch {
					job.tr.busy = false
					tr := ""
					if idx := jobIdx[i]; idx < len(results) {
						tr = strings.TrimSpace(results[idx])
					}
					if tr == "" {
						job.tr.failed = true
						continue
					}
					a.ttTrans.put(target, job.text, tr)
					job.tr.text, job.tr.target, job.tr.failed = tr, target, false
					if a.ttAutoTranslate {
						job.tr.show = true
					}
				}
				a.ttFlushCommentQueue()
			})
		}(target)
	}
}

func ttDiffersFromOriginal(orig, tr string) bool {
	tr = strings.TrimSpace(tr)
	return tr != "" && !strings.EqualFold(strings.TrimSpace(orig), tr)
}

func ttTranslateLabel(busy, show, failed, hasText, bilingual bool, idleLbl, origLbl string) string {
	switch {
	case busy:
		return "翻译中…"
	case show && hasText:
		return onOff(bilingual, "隐藏译文", origLbl)
	case failed:
		return "翻译失败，重试"
	case bilingual && hasText:
		return "显示译文"
	}
	return idleLbl
}

func (a *app) ttDescTranslateLabel(s *slot, compact bool) string {
	return ttTranslateLabel(s.descTranslating, s.descShowTrans, s.descTransFailed, s.descTrans != "", a.ttAutoTranslate && !compact, "查看翻译", "查看原文")
}

func (a *app) ttCommentTranslateLabel(tr *commentTrans) string {
	if tr == nil {
		return "翻译"
	}
	return ttTranslateLabel(tr.busy, tr.show, tr.failed, tr.text != "", a.ttAutoTranslate, "翻译", "原文")
}

func (a *app) ttCaptionTranslationBlock(c *ui.Context, s *slot, hovered *bool) {
	if !a.isTikTok() || !a.ttAutoTranslate || s == nil || !s.descShowTrans || !ttDiffersFromOriginal(s.v.Desc, s.descTrans) {
		return
	}
	row := ui.Row(c.Key("caption-trans:"+s.v.ID)).AlignItems(ui.Stretch).Gap(7).Margin(2, 0, 0, 0)
	if row.Hovered() && hovered != nil {
		*hovered = true
	}
	row.Children(func() {
		ui.Box(c).Width(2).Radius(1).Background(ui.RGBA(255, 255, 255, 0.58))
		el := ui.Text(c.Key("caption-trans-text:"+s.v.ID), rawStr(s.descTrans)).FontSize(13.5).
			TextColor(ui.RGBA(255, 255, 255, 0.94)).TextShadow(0, 1, 2, ui.RGBA(0, 0, 0, 0.55)).Selectable().Shrink(1).MinWidth(0)
		if !s.descOpen {
			el.MaxLines(2)
		}
	})
}

func (a *app) ttCommentTranslationBlock(c *ui.Context, cmID, original, translated string, size float32) {
	if !ttDiffersFromOriginal(original, translated) {
		return
	}
	ui.Row(c.Key("cm-trans:"+cmID)).AlignItems(ui.Stretch).Gap(8).Padding(4, 8, 4, 8).Radius(6).
		Background(onOff(pal.dark, ui.RGBA(255, 255, 255, 0.05), ui.RGBA(17, 20, 30, 0.04))).Children(func() {
		ui.Box(c).Width(2).Radius(1).Background(pal.accent.Alpha(0.75))
		ui.Text(c.Key("cm-trans-text:"+cmID), rawStr(translated)).FontSize(max(12.5, size-0.5)).
			LineHeight(cmLineHeight).TextColor(pal.strong).Selectable().Grow(1).Shrink(1).MinWidth(0)
	})
}

func (a *app) ttCommentAutoTranslateBar(c *ui.Context, sh *sheet) {
	if !a.isTikTok() || sh == nil {
		return
	}
	status := onOff(a.ttAutoTranslate && a.ttTrans.inFlight > 0, "自动翻译中…", "自动翻译标题与评论")
	chipLabel := onOff(a.ttAutoTranslate, "自动翻译：开", "自动翻译：关")
	ui.Row(c.Key("tt-auto-trans-bar")).Padding(6, cmPadX, 6, cmPadX).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, tl(status)).FontSize(12).TextColor(pal.muted).Grow(1).SingleLine()
		btn := ui.ButtonBase(c.Key("tt-auto-trans-toggle")).Height(24).PaddingX(10).Radius(12).Center().
			FocusRing(false).Cursor(ui.CursorPointer).Label(tl(chipLabel))
		bg := onOff(pal.dark, ui.RGBA(255, 255, 255, 0.06), ui.RGBA(17, 20, 30, 0.05))
		if a.ttAutoTranslate {
			bg = pal.accent.Alpha(onOff[float32](btn.Hovered(), 0.24, 0.16))
		} else if btn.Hovered() {
			bg = pal.hover
		}
		btn.Background(bg).Children(func() {
			ui.Text(c, tl(chipLabel)).FontSize(11.5).FontWeight(boldWeight(onOff(a.ttAutoTranslate, 600, 500))).
				TextColor(onOff(a.ttAutoTranslate, pal.accent, pal.muted)).SingleLine()
		})
		if btn.Clicked() {
			a.setTTAutoTranslate(!a.ttAutoTranslate)
		}
	})
	ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
}
