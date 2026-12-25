package app

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"douyin/internal/yt"
)

// YouTube comments' 翻译 (#1125): a comment, or a reply, not in the window's
// language offers 翻译 on its meta line. It goes to the custom translator
// when one is set up, else to the free chain YouTube's subtitles use, over
// YouTube's own proxy. The translation stays with the comment, so 原文 and
// 翻译 switch back and forth without asking again; a failure says so on the
// button, which tries again.

type ytCommentTrans struct {
	text       string
	show, busy bool
	failed     bool
}

// ytCommentTarget is the language comments translate into: the window's.
func (a *app) ytCommentTarget() string {
	if uiLang() == langEnglish {
		return "en"
	}
	return a.subtitleTranslateTarget()
}

// ytCommentNeedsTranslation is whether text is worth translating into
// target: not already Chinese for Chinese, not plain ASCII for English.
func ytCommentNeedsTranslation(text, target string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	if strings.HasPrefix(target, "zh") {
		return !yt.IsChinese(text)
	}
	for _, r := range text {
		if r > unicode.MaxASCII && unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// ytCommentBody is cm's text: its translation once asked for, in its place or,
// with 自动双语 on (#1510), under it.
func (a *app) ytCommentBody(c *ui.Context, yp *ytPlayer, cm yt.Comment, size float32) {
	t := yp.comments.trans[cm.ID]
	switch {
	case t == nil || !t.show || t.text == "":
		a.ytCommentText(c, cm.Text, size)
	case a.commentBilingual:
		a.ytCommentText(c, cm.Text, size)
		a.ttCommentTranslationBlock(c, cm.ID, cm.Text, t.text, size)
	default:
		a.ytCommentText(c, t.text, size)
	}
}

// ytCommentTranslateLabel is what cm's button says, "" for none.
func (a *app) ytCommentTranslateLabel(yp *ytPlayer, cm yt.Comment) string {
	t := yp.comments.trans[cm.ID]
	switch {
	case t != nil && t.busy:
		return "翻译中…"
	case t != nil && t.show:
		return onOff(a.commentBilingual, "隐藏译文", "原文")
	case t != nil && t.failed:
		return "翻译失败，重试"
	case t != nil && t.text != "":
		return onOff(a.commentBilingual, "显示译文", "翻译")
	case !ytCommentNeedsTranslation(cm.Text, a.ytCommentTarget()):
		return ""
	}
	return "翻译"
}

// ytToggleCommentTranslation translates cm, or switches between its
// translation and the original once it has come.
func (a *app) ytToggleCommentTranslation(yp *ytPlayer, cm yt.Comment) {
	y := a.yt
	cf := yp.comments
	t := cf.trans[cm.ID]
	switch {
	case t != nil && t.busy:
		return
	case t != nil && t.text != "":
		t.show = !t.show
		return
	case y == nil || y.svc == nil:
		return
	}
	if cf.trans == nil {
		cf.trans = map[string]*ytCommentTrans{}
	}
	t = &ytCommentTrans{busy: true}
	cf.trans[cm.ID] = t
	svc, target := y.svc, a.ytCommentTarget()
	custom, useCustom := a.customTranslation()
	cues := []yt.SubtitleCue{{Text: cm.Text}}
	go func() {
		var out []yt.SubtitleCue
		var err error
		if useCustom {
			out = ytCustomTranslate(svc, custom, cues, target)
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			out, err = svc.TranslateSubtitles(ctx, cues, target)
			cancel()
		}
		text := ""
		if err == nil && len(out) == 1 {
			text = strings.TrimSpace(out[0].Translated)
		}
		a.post(func() {
			t.busy, t.failed = false, text == ""
			t.text, t.show = text, text != ""
		})
	}()
}
