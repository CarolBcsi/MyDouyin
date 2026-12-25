package app

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	"douyin/internal/aisub"
	"douyin/internal/plugin"
	"douyin/internal/yt"
)

// X hands over its translations; Reddit has none to give, so the app
// translates its posts and replies as they show, with the translator YouTube's
// comments use. What comes back is kept with the plugin's other translations
// (pluginTimeline), so 译, 显示原文 and the replies' bar work as on X.

const (
	hostTransBatch     = 12
	hostTransListRunes = 600 // the list shows a few lines of a post's text
)

type hostTransJob struct {
	key, text string
	asked     bool // by a click, rather than by 译 being on
}

type timelineHostTrans struct {
	svc     yt.Service // nil where the site translates by itself
	queue   []hostTransJob
	running int
}

// pluginHostTransAuto has text, about to show under key, translated where the
// app does that and 译 is on.
func (a *app) pluginHostTransAuto(p *pluginApp, key, text string) {
	if p.tl.host.svc == nil || p.tl.autoTranslateOff || p.tl.transFetched[key] != nil || p.tl.transBusy[key] ||
		p.tl.transErr[key] != "" || !timelineLooksForeignText(text) || !ytCommentNeedsTranslation(text, a.ytCommentTarget()) {
		return
	}
	a.pluginHostTransQueue(p, hostTransJob{key: key, text: text})
}

func (a *app) pluginHostTransQueue(p *pluginApp, job hostTransJob) {
	if p.tl.transBusy == nil {
		p.tl.transBusy = map[string]bool{}
	}
	if p.tl.transBusy[job.key] {
		return
	}
	p.tl.transBusy[job.key] = true
	delete(p.tl.transErr, job.key)
	p.tl.host.queue = append(p.tl.host.queue, job)
	if len(p.tl.host.queue) == 1 { // the rest of the frame joins the batch
		go a.post(func() { a.pluginHostTransSend(p) })
	}
}

// pluginHostTransSend sends the next batches. One that fails whole fails the
// rest of the queue with it, as in ytSendCommentQueue.
func (a *app) pluginHostTransSend(p *pluginApp) {
	if !a.pluginAlive(p) {
		return
	}
	h := &p.tl.host
	if p.tl.autoTranslateOff {
		h.queue = slices.DeleteFunc(h.queue, func(j hostTransJob) bool {
			if !j.asked {
				delete(p.tl.transBusy, j.key)
			}
			return !j.asked
		})
	}
	for h.running < commentTransParallel && len(h.queue) > 0 {
		n := min(hostTransBatch, len(h.queue))
		batch := slices.Clone(h.queue[:n])
		h.queue = slices.Delete(h.queue, 0, n)
		svc, target := h.svc, a.ytCommentTarget()
		custom, useCustom := a.customTranslation()
		h.running++
		go func() {
			out := hostTranslate(svc, custom, useCustom, batch, target)
			a.post(func() {
				h.running--
				if !a.pluginAlive(p) {
					return
				}
				failed := 0
				for i, job := range batch {
					if out[i] == "" {
						failed++
					}
					p.hostTransDone(job, out[i], onOff(useCustom, "AI", "Google"))
				}
				if failed == len(batch) {
					for _, job := range h.queue {
						p.hostTransDone(job, "", "")
					}
					h.queue = nil
				}
				a.pluginHostTransSend(p)
			})
		}()
	}
}

// hostTransDone keeps job's translation, "" for one that failed.
func (p *pluginApp) hostTransDone(job hostTransJob, text, provider string) {
	delete(p.tl.transBusy, job.key)
	if text == "" {
		if p.tl.transErr == nil {
			p.tl.transErr = map[string]string{}
		}
		p.tl.transErr[job.key] = tl("翻译失败")
		return
	}
	if p.tl.transFetched == nil {
		p.tl.transFetched = map[string]*plugin.PostTranslation{}
	}
	p.tl.transFetched[job.key] = &plugin.PostTranslation{Text: text, Provider: provider}
	if job.asked {
		p.pluginShowReplyTrans(job.key, true)
	}
}

// hostTranslate is the jobs' translations, in order, "" for one that failed.
// It goes line by line, which keeps the paragraphs and a post's title apart.
func hostTranslate(svc yt.Service, custom aisub.Config, useCustom bool, jobs []hostTransJob, target string) []string {
	type place struct{ job, line int }
	var cues []yt.SubtitleCue
	var places []place
	lines := make([][]string, len(jobs))
	for i, job := range jobs {
		lines[i] = strings.Split(job.text, "\n")
		for j, line := range lines[i] {
			if strings.ContainsFunc(line, unicode.IsLetter) {
				cues = append(cues, yt.SubtitleCue{Text: line})
				places = append(places, place{i, j})
			}
		}
	}
	got, missing := make([]int, len(jobs)), make([]int, len(jobs))
	for k, text := range ytTranslateCues(svc, custom, useCustom, cues, target) {
		at := places[k]
		if text == "" {
			missing[at.job]++
			continue
		}
		got[at.job]++
		lines[at.job][at.line] = strings.Join(strings.Fields(text), " ")
	}
	out := make([]string, len(jobs))
	for i := range jobs {
		// The custom translator gives nothing for a line in the target language.
		if got[i] > 0 && (useCustom || missing[i] == 0) {
			out[i] = strings.Join(lines[i], "\n")
		}
	}
	return out
}

// pluginHostTransPost is a post's title and text as they show, translated as
// one, under the line that says so.
func (a *app) pluginHostTransPost(c *ui.Context, p *pluginApp, key, id, title, body string, maxRunes int) (string, string) {
	text := title + "\n" + body
	if r := []rune(text); maxRunes > 0 && len(r) > maxRunes {
		text = string(r[:maxRunes])
	}
	cacheKey := fmt.Sprintf("tw:%s#%d", id, len(text)) // the list's may be cut short of the post's
	a.pluginHostTransAuto(p, cacheKey, text)
	tv := pluginTimelineResolveTrans(p, cacheKey, text, nil)
	a.pluginTimelineTransBar(c, p, key, cacheKey, text, tv, false, id, false, false)
	if !tv.showTrans {
		return title, body
	}
	title, body, _ = strings.Cut(tv.text, "\n")
	return title, strings.TrimSpace(body)
}
