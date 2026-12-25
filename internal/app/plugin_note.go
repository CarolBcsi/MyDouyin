package app

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/plugin"
)

// plugin_note.go is a waterfall plugin's note, laid out as xiaohongshu.com's
// note page: the pictures or the video on the left; on the right the author
// with 关注, the title, the text with its #topics, date and place, the
// comments, and at the foot 说点什么 with the likes, collects and comments,
// which like, collect and follow on the signed-in account (plugin hook
// interact). Image notes come here from pluginGalleryView, video notes from
// pluginPlayerView.

const pluginNotePanelW = 420

var (
	iconStarLine    = strokeIcon(`<path d="M12 2.8l2.8 5.7 6.3.9-4.6 4.4 1.1 6.3L12 17.1l-5.6 3 1.1-6.3L2.9 9.4l6.3-.9z"/>`)
	iconCommentLine = strokeIcon(`<path d="M12 3C6.5 3 2 6.8 2 11.5c0 2.6 1.4 4.9 3.6 6.5L5 21.5l4-2c.9.2 1.9.3 3 .3 5.5 0 10-3.8 10-8.5S17.5 3 12 3z"/>`)
)

type pluginNoteState struct {
	social       plugin.NoteSocial
	busy         map[string]bool
	touched      map[string]bool
	detailMerged bool
	err          string
}

func (p *pluginApp) noteState(workID string, social *plugin.NoteSocial) *pluginNoteState {
	if p.wf.notes == nil {
		p.wf.notes = map[string]*pluginNoteState{}
	}
	st := p.wf.notes[workID]
	if st == nil && social != nil {
		st = &pluginNoteState{social: *social, busy: map[string]bool{}}
		p.wf.notes[workID] = st
	}
	return st
}

// pluginInteract presses 赞, 收藏 or 关注: shown at once, undone if the site
// refuses. Signed out, it asks to sign in.
func (a *app) pluginInteract(p *pluginApp, st *pluginNoteState, workID, action string) {
	ia, ok := p.inst.(plugin.Interactor)
	if !ok || !p.hasCap(plugin.CapInteract) || st.busy[action] {
		return
	}
	if !p.authInfo.SignedIn {
		a.pluginOpenAuth(p)
		return
	}
	s := &st.social
	var on bool
	flip := func() {
		switch action {
		case plugin.InteractLike:
			s.Liked = !s.Liked
			on = s.Liked
			s.Likes = max(0, s.Likes+onOff(on, int64(1), -1))
		case plugin.InteractRepost:
			s.Reposted = !s.Reposted
			on = s.Reposted
			s.Shares = max(0, s.Shares+onOff(on, int64(1), -1))
		case plugin.InteractCollect:
			s.Collected = !s.Collected
			on = s.Collected
			s.Collects = max(0, s.Collects+onOff(on, int64(1), -1))
		case plugin.InteractFollow:
			s.Following = !s.Following
			on = s.Following
		}
	}
	flip()
	if st.touched == nil {
		st.touched = map[string]bool{}
	}
	st.touched[action] = true
	st.busy[action] = true
	st.err = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		err := ia.Interact(ctx, workID, action, on)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.busy[action] = false
			if err != nil {
				flip()
				st.err = err.Error()
				a.toast = err.Error()
			}
		})
	}()
}

func pluginSupportsBoards(p *pluginApp) bool {
	if p == nil || !p.hasCap(plugin.CapInteract) {
		return false
	}
	if _, ok := p.inst.(plugin.CollectionBoarder); !ok {
		return false
	}
	if probe, ok := p.inst.(interface{ HasCollectionBoards() bool }); ok {
		return probe.HasCollectionBoards()
	}
	return true
}

func (a *app) pluginEnsureBoards(p *pluginApp) {
	if !pluginSupportsBoards(p) {
		return
	}
	st := pluginAuthState(p)
	if !p.authInfo.SignedIn {
		if p.wf.boardsAuth != st {
			p.wf.boards = nil
			p.wf.boardsLoaded = false
			p.wf.boardsErr = ""
			p.wf.boardPickWork = ""
			p.wf.boardsAuth = st
		}
		return
	}
	if p.wf.boardsAuth == st && (p.wf.boardsLoaded || p.wf.boardsBusy) {
		return
	}
	a.pluginLoadBoards(p, false)
}

func (a *app) pluginLoadBoards(p *pluginApp, force bool) {
	if !pluginSupportsBoards(p) || !p.authInfo.SignedIn {
		return
	}
	if p.wf.boardsBusy || (!force && p.wf.boardsLoaded && p.wf.boardsAuth == pluginAuthState(p)) {
		return
	}
	cb, ok := p.inst.(plugin.CollectionBoarder)
	if !ok {
		return
	}
	authSt := pluginAuthState(p)
	p.wf.boardsAuth = authSt
	p.wf.boardsBusy = true
	p.wf.boardsErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		boards, err := cb.CollectionBoards(ctx)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) || p.wf.boardsAuth != authSt {
				return
			}
			p.wf.boardsBusy = false
			p.wf.boardsLoaded = true
			if err != nil {
				p.wf.boards = nil
				p.wf.boardsErr = err.Error()
				return
			}
			p.wf.boards = boards
			p.wf.boardsErr = ""
		})
	}()
}

// pluginCollectToBoard saves workID to boardID (or default collection when
// boardID is empty), updating the note's collect state and showing a toast.
func (a *app) pluginCollectToBoard(p *pluginApp, st *pluginNoteState, workID, boardID, boardName string) {
	cb, ok := p.inst.(plugin.CollectionBoarder)
	if !ok || !p.hasCap(plugin.CapInteract) || st == nil || st.busy[plugin.InteractCollect] {
		return
	}
	if !p.authInfo.SignedIn {
		a.pluginOpenAuth(p)
		return
	}
	p.wf.boardPickWork = ""
	s := &st.social
	wasCollected := s.Collected
	prevCollects := s.Collects
	if !wasCollected {
		s.Collected = true
		s.Collects = max(0, s.Collects+1)
	}
	if st.touched == nil {
		st.touched = map[string]bool{}
	}
	st.touched[plugin.InteractCollect] = true
	st.busy[plugin.InteractCollect] = true
	st.err = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		err := cb.CollectToBoard(ctx, workID, boardID)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.busy[plugin.InteractCollect] = false
			if err != nil {
				s.Collected = wasCollected
				s.Collects = prevCollects
				st.err = err.Error()
				a.toast = err.Error()
				return
			}
			if strings.TrimSpace(boardName) != "" {
				a.toast = fmt.Sprintf("已收藏到「%s」", boardName)
			} else {
				a.toast = "已收藏到默认收藏"
			}
		})
	}()
}

func (a *app) pluginBoardPicker(c *ui.Context, p *pluginApp, key, workID string, st *pluginNoteState) {
	ui.Column(c.Key(key)).Padding(10, 12).Gap(8).Radius(12).
		Background(pal.popover).Border(1, pal.cardBorder).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, tl("选择收藏夹")).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.strong).Grow(1)
			refBtn := ui.ButtonBase(c.Key(key+"-refresh")).Height(24).PaddingX(8).Radius(6).Center().
				FocusRing(false).Disabled(p.wf.boardsBusy).Background(pal.pillBg).Border(1, pal.pillBorder).Label(tl("刷新收藏夹"))
			refBtn.Children(func() {
				ui.Text(c, tl("刷新收藏夹")).FontSize(11).TextColor(pal.muted).SingleLine()
			})
			if refBtn.Clicked() {
				a.pluginLoadBoards(p, true)
			}
			closeBtn := ui.ButtonBase(c.Key(key+"-close")).Size(24, 24).Radius(6).Center().
				FocusRing(false).Background(pal.pillBg).Label(tl("关闭"))
			closeBtn.Children(func() {
				ui.Icon(c, iconClose).Size(11, 11).TextColor(pal.muted)
			})
			if closeBtn.Clicked() {
				p.wf.boardPickWork = ""
			}
		})
		ui.Row(c).Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
			defBtn := ui.ButtonBase(c.Key(key+"-default")).Height(28).PaddingX(10).Radius(8).Center().
				FocusRing(false).Background(pal.accent.Alpha(0.14)).Border(1, pal.accent.Alpha(0.45)).Label(tl("默认收藏"))
			defBtn.Children(func() {
				ui.Text(c, tl("默认收藏")).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
			})
			if defBtn.Clicked() {
				a.pluginCollectToBoard(p, st, workID, "", "")
			}
			for _, bd := range p.wf.boards {
				board := bd
				btn := ui.ButtonBase(c.Key(key+"-b-"+board.ID)).Row().Height(28).PaddingX(10).Gap(4).Radius(8).
					AlignItems(ui.Center).FocusRing(false).Background(pal.pillBg).Border(1, pal.pillBorder).Label(rawStr(board.Name))
				if btn.Hovered() {
					btn.Background(pal.pillHoverBg)
				}
				btn.Children(func() {
					rawText(c, board.Name).FontSize(12).TextColor(pal.text).SingleLine()
					if board.Count > 0 {
						rawText(c, fmt.Sprintf("%d", board.Count)).FontSize(11).TextColor(pal.faint).SingleLine()
					}
				})
				if btn.Clicked() {
					a.pluginCollectToBoard(p, st, workID, board.ID, board.Name)
				}
			}
		})
		if p.wf.boardsBusy && len(p.wf.boards) == 0 {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Spinner(c).Size(14, 14).TextColor(pal.accent).Label(tl("正在加载收藏夹…"))
				ui.Text(c, tl("正在加载收藏夹…")).FontSize(11.5).TextColor(pal.muted)
			})
		} else if len(p.wf.boards) == 0 {
			ui.Text(c, tl("暂无自定义收藏夹")).FontSize(11.5).TextColor(pal.faint)
		}
	})
}

// pluginNoteLayout lays a note out as the site's note page, media drawing the
// pictures or the video into the left side.
//
// A video's picture is drawn under the window where the stage leaves it
// clear (nativeSurface), so nothing over the stage may paint: the card has
// no background of its own, only its panel and an image note's side do.
//
// Browsing as one does on the site: Esc, ✕ or a press beside the card goes
// back to the notes; ↑/↓ and the ︿/﹀ buttons step to the note before or after
// in the list it was opened from, as does the wheel past an image note's
// pictures. g is the image note, nil for a video.
func (a *app) pluginNoteLayout(c *ui.Context, p *pluginApp, key string, card plugin.CatalogCard, detail *plugin.WorkDetail, cm *pluginComments, g *pluginGallery, media func()) {
	dark := g == nil
	winW, _ := a.roomSize(c)
	width := winW - a.pageLeft() - 48
	panelW := min(float32(pluginNotePanelW), max(320, width*0.36))
	typing := cm != nil && c.Focused(cm.inputBox)
	if !typing && !p.authOpen {
		if a.pluginUpDownOverrideFor(p) == pluginInputVolume {
			if c.Shortcut(0, ui.KeyUp) {
				a.nudgeVolume(a.volumeKeyDelta())
			}
			if c.Shortcut(0, ui.KeyDown) {
				a.nudgeVolume(-a.volumeKeyDelta())
			}
		} else {
			if c.Shortcut(0, ui.KeyUp) {
				a.pluginNoteStep(p, card.ID, -1)
			}
			if c.Shortcut(0, ui.KeyDown) {
				a.pluginNoteStep(p, card.ID, 1)
			}
		}
	}
	a.pluginEnsureEmojis(p)
	a.pluginEnsureBoards(p)
	if p.wf.boardPickWork != "" && p.wf.boardPickWork != card.ID {
		p.wf.boardPickWork = ""
	}
	prev, next := a.pluginNoteNeighbors(p, card.ID)
	ui.Row(c.Key(key)).Grow(1).MinHeight(0).Padding(4, 24, 20, 24).AlignItems(ui.Stretch).Children(func() {
		// A press beside the card goes back, as on the site's note overlay.
		if ui.ButtonBase(c.Key(key + "-beside")).Absolute().Top(0).Left(0).Right(0).Bottom(0).FocusRing(false).Label(tl("返回")).Clicked() {
			a.pluginPopFor(p)
		}
		ui.Row(c.Key(key+"-card")).Grow(1).MinWidth(0).Radius(20).Clip().AlignItems(ui.Stretch).
			Border(1, pal.cardBorder).ZIndex(1).Children(func() { // over the press-beside area
			m := ui.Box(c.Key(key + "-media")).Grow(1).MinWidth(0)
			if dark { // the video stage fills it, and paints its own black
				m.Column().AlignItems(ui.Stretch)
			} else {
				m.Center().Background(pal.well).HandleInput(a.pluginNoteStageWheel(p, card.ID, g))
			}
			m.Children(func() {
				media()
				iconBtn := func(k string, icon *ui.SVG, label string) bool {
					b := ui.ButtonBase(c.Key(key+k)).Size(40, 40).Radius(20).Center().FocusRing(false).Label(tl(label))
					b.Background(ui.RGBA(0, 0, 0, onOff(b.Hovered(), float32(0.62), 0.38)))
					b.Children(func() { ui.Icon(c, icon).Size(18, 18).TextColor(white) })
					return b.Clicked()
				}
				ui.Box(c).Absolute().Top(16).Left(16).Children(func() {
					if iconBtn("-close", iconClose, "关闭") {
						a.pluginPopFor(p)
					}
				})
				if prev == nil && next == nil {
					return
				}
				ui.Column(c).Absolute().Top(16).Right(16).Gap(10).Children(func() {
					if prev != nil && iconBtn("-prev", iconChevronUp, "上一篇") {
						a.pluginNoteStep(p, card.ID, -1)
					}
					if next != nil && iconBtn("-next", iconChevronDown, "下一篇") {
						a.pluginNoteStep(p, card.ID, 1)
					}
				})
			})
			a.pluginNotePanel(c, p, key+"-panel", card, detail, cm, panelW)
		})
	})
}

// pluginNoteNeighbors are the notes before and after workID in the list it
// was opened from, nil at either end or when it was opened from elsewhere.
func (a *app) pluginNoteNeighbors(p *pluginApp, workID string) (prev, next *plugin.CatalogCard) {
	l := p.wf.seq
	if l == nil {
		return nil, nil
	}
	for i := range l.items {
		if l.items[i].ID != workID {
			continue
		}
		if i > 0 {
			prev = &l.items[i-1]
		}
		if i+1 < len(l.items) {
			next = &l.items[i+1]
		}
		return prev, next
	}
	return nil, nil
}

// Warm just the adjacent video after playback has settled. ResolveEpisode
// fills the same note cache as Detail without opening a media connection.
func (a *app) pluginPreloadNextNote(p *pluginApp, pl *pluginPlayer) {
	if p.preloadingNote || time.Now().Before(p.noteRetryAfter) || p.inst == nil {
		return
	}
	pl.preloadedNext = true
	_, next := a.pluginNoteNeighbors(p, pl.card.ID)
	if next == nil || next.ID == "" || next.ContentKind == plugin.ContentKindGallery {
		return
	}
	p.preloadingNote = true
	inst, id := p.inst, next.ID
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := inst.ResolveEpisode(ctx, id)
		cancel()
		a.post(func() {
			p.preloadingNote = false
			if err != nil {
				p.noteRetryAfter = time.Now().Add(time.Minute)
			}
		})
	}()
}

// pluginNoteStep opens the note delta away from workID in its list, in place
// of this one, so 返回 still goes back to the notes.
func (a *app) pluginNoteStep(p *pluginApp, workID string, delta int) {
	prev, next := a.pluginNoteNeighbors(p, workID)
	to := next
	if delta < 0 {
		to = prev
	}
	if to == nil {
		return
	}
	card := *to
	a.pluginPopFor(p)
	a.pluginOpenCardFor(p, card)
}

// wheelTurnGap is how long the wheel rests between two turns of it.
const wheelTurnGap = 600 * time.Millisecond

// wheelTurn counts the wheel out in steps: one notch, or a trackpad swipe
// past a threshold, is one, the next no sooner than wait after it, and a
// swipe's momentum steps no further.
type wheelTurn struct {
	acc      float32
	at       time.Time // the last step
	last     time.Time // the last event
	pictures bool      // this turn, with no wheelTurnGap in it, has stepped a picture
}

func (w *wheelTurn) step(ev ui.InputEvent, now time.Time, wait time.Duration) int {
	if now.Sub(w.last) >= wheelTurnGap {
		w.pictures = false
	}
	w.last = now
	if ev.Momentum || now.Sub(w.at) < wait {
		return 0
	}
	if w.acc += ev.DY; ev.Precise && w.acc <= 80 && w.acc >= -80 {
		return 0
	}
	delta := onOff(w.acc > 0, 1, -1)
	w.acc, w.at = 0, now
	return delta
}

// noteWheelWait and pictureWheelWait are the least time between two steps of
// the wheel, to another note or video, and to another picture of a note.
const noteWheelWait = 450 * time.Millisecond

func pictureWheelWait(ev ui.InputEvent) time.Duration {
	return onOff(ev.Precise, noteWheelWait, 200*time.Millisecond)
}

// pluginNoteWheel steps the pictures of g by the wheel (#1463), and notes
// where g has no more that way. g is nil over a video. The turn that went
// through the pictures stops at the last: the next one leaves the note.
func (a *app) pluginNoteWheel(p *pluginApp, workID string, g *pluginGallery) func(ui.InputEvent) bool {
	return func(ev ui.InputEvent) bool {
		if a.windowWheel(ev) {
			return true
		}
		if ev.Kind != ui.InputScroll || ev.DY == 0 {
			return false
		}
		w, wait := &p.wf.wheel, noteWheelWait
		if g != nil && len(g.images) > 1 {
			wait = pictureWheelWait(ev)
		}
		delta := w.step(ev, a.clockNow(), wait)
		if delta == 0 {
			return true
		}
		if g != nil && g.index+delta >= 0 && g.index+delta < len(g.images) {
			g.index += delta
			w.pictures = true
		} else if !w.pictures {
			a.pluginNoteStep(p, workID, delta)
		}
		return true
	}
}

func (a *app) pluginNotePanel(c *ui.Context, p *pluginApp, key string, card plugin.CatalogCard, detail *plugin.WorkDetail, cm *pluginComments, w float32) {
	if isInsPlugin(p) {
		a.pluginInsNotePanel(c, p, key, card, detail, cm, w)
		return
	}
	var social *plugin.NoteSocial
	if detail != nil {
		social = detail.Social
	}
	st := p.noteState(card.ID, social)
	ui.Box(c.Key(key + "-rule")).Width(1).Background(pal.hairline)
	ui.Column(c.Key(key)).Width(w).Shrink(0).MinHeight(0).Background(pal.raised).Children(func() {
		// The author and 关注.
		ui.Row(c.Key(key+"-author")).Padding(20, 20, 16, 20).Gap(12).AlignItems(ui.Center).Children(func() {
			name, avatar := "", card.AvatarURL
			if len(card.Actors) > 0 {
				name = card.Actors[0]
			}
			if st != nil {
				name = pluginFirstNonEmpty(st.social.AuthorName, name)
				avatar = pluginFirstNonEmpty(st.social.AuthorAvatar, avatar)
			}
			who := plugin.NoteUser{ID: card.AuthorID, Name: name, Token: card.AuthorToken}
			if st != nil && st.social.AuthorID != "" {
				who.ID, who.Token = st.social.AuthorID, pluginFirstNonEmpty(st.social.AuthorToken, who.Token)
			}
			a.pluginPersonButton(c, p, key+"-who", who, func(hovered bool) {
				a.pluginAvatar(c, p, avatar, name, 40)
				rawText(c, name).FontSize(16).FontWeight(500).TextColor(onOff(hovered, pal.strong, pal.text)).SingleLine().Shrink(1).MinWidth(0)
			})
			ui.Box(c).Grow(1)
			a.localBookmarkPill(c, key+"-local-fav", pluginNoteBookmarkItem(p, card, detail, st), 32, false)
			if st != nil && p.hasCap(plugin.CapInteract) {
				following := st.social.Following
				label := onOff(following, "已关注", "关注")
				b := ui.ButtonBase(c.Key(key + "-follow")).Height(36).PaddingX(22).Radius(18).Center().FocusRing(false).Label(tl(label))
				if following {
					b.Background(onOff(b.Hovered(), pal.hover, pal.well))
				} else {
					b.Background(onOff(b.Hovered(), pal.accent.Alpha(0.88), pal.accent))
				}
				b.Children(func() {
					ui.Text(c, tl(label)).FontSize(15).FontWeight(boldWeight(600)).TextColor(onOff(following, pal.muted, white))
				})
				if b.Clicked() {
					a.pluginInteract(p, st, card.ID, plugin.InteractFollow)
				}
			}
		})

		ui.Scroll(c.Key(key+"-scroll")).Grow(1).MinHeight(0).Padding(0, 20, 16, 20).Gap(10).Children(func() {
			title := card.Title
			desc := card.Description
			if detail != nil {
				title = pluginFirstNonEmpty(detail.Card.Title, title)
				desc = pluginFirstNonEmpty(detail.Description, detail.Card.Description, desc)
			}
			var at []plugin.NoteUser
			if st != nil {
				at = st.social.AtUsers
			}
			// One selection over the title and the text, so a drag selects across them.
			ui.Column(c.Key(key + "-body")).FillWidth().Gap(10).Selectable().Children(func() {
				a.pluginNoteText(c, p, key+"-title", title, noteText{size: 18, weight: 600, at: at, links: true}).LineHeight(1.4).TextColor(pal.strong)
				if desc != "" && desc != title {
					a.pluginNoteText(c, p, key+"-desc", desc, noteText{size: 15.5, at: at, links: true}).LineHeight(1.6).TextColor(pal.text)
				}
			})
			if st != nil {
				if meta := strings.TrimSpace(st.social.TimeText + " " + st.social.Location); meta != "" {
					rawText(c, meta).FontSize(13.5).TextColor(pal.faint)
				}
			}
			ui.Box(c).Height(1).Background(pal.hairline).Margin(10, 0, 6, 0)
			if cm != nil {
				a.pluginNoteComments(c, p, cm, st)
			} else if detail == nil {
				ui.Text(c, tl("载入中…")).FontSize(13).TextColor(pal.muted)
			}
		})

		title := card.Title
		if detail != nil {
			title = pluginFirstNonEmpty(detail.Card.Title, title)
		}
		a.pluginNoteFooter(c, p, key+"-foot", card.ID, title, cm, st)
	})
}

// pluginNoteTopicRe matches the site's inline topic markup, "#旅行[话题]#".
var pluginNoteTopicRe = regexp.MustCompile(`#([^#\[\]\n]+)\[话题\]#`)

// pluginNoteEmojiRe matches a name the site may draw as an emoji, "[微笑R]".
var pluginNoteEmojiRe = regexp.MustCompile(`\[[^\[\]\n]{1,16}\]`)

// pluginEnsureEmojis asks the plugin once for its emojis' pictures.
func (a *app) pluginEnsureEmojis(p *pluginApp) {
	em, ok := p.inst.(plugin.Emojier)
	if !ok || p.wf.emojisAsked {
		return
	}
	p.wf.emojisAsked = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		m, err := em.Emojis(ctx)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			if err != nil {
				p.wf.emojisAsked = false // the next note asks again
				return
			}
			p.wf.emojis = m
		})
	}()
}

// pluginNoteCommentPics are a comment's pictures, larger alone, and a press
// opens them in the app's picture viewer.
func (a *app) pluginNoteCommentPics(c *ui.Context, p *pluginApp, key string, it plugin.CommentItem) {
	if len(it.Images) == 0 || p.img == nil {
		return
	}
	pics := make([]dy.CommentPic, len(it.Images))
	for i, u := range it.Images {
		pics[i] = dy.CommentPic{Thumb: u, Origin: u}
	}
	side := onOff(len(it.Images) == 1, float32(140), 96)
	ui.Row(c.Key(key+"-pics")).Gap(6).Wrap().Margin(2, 0, 0, 0).Children(func() {
		for i, u := range it.Images {
			b := ui.ButtonBase(c.Key(fmt.Sprintf("%s-pic:%d", key, i))).Size(side, side).Radius(8).Clip().
				Background(pal.well).Cursor(ui.CursorPointer).FocusRing(false).Label(tl("查看评论图片"))
			picKey := fmt.Sprintf("@cmimg:%s:%d", it.ID, i)
			b.Children(func() {
				if bmp := p.img.getKeyed(picKey, u, 320); bmp != nil {
					ui.Image(c, bmp).Absolute().Top(0).Bottom(0).Left(0).Right(0).Fit(ui.Cover).PassThrough()
				}
				pictureFailed(c, p.img, picKey, pal.muted)
			})
			if b.Clicked() && !retryPicture(p.img, picKey) {
				a.openPicViewer(p.img, pics, i)
				if pluginIsFeed(p) {
					a.picViewer.fullEdge = photoEdge
					a.picViewer.readable = true
					a.picViewer.saveBase = pluginFirstNonEmpty(p.id, "comment")
				}
			}
		}
	})
}

func pluginNoteLinkColor() ui.Color {
	return onOff(pal.dark, ui.Hex("#8ab4f8"), ui.Hex("#13386c"))
}

// pluginNoteComments is 共 N 条评论 and the comments as the site lists them:
// a reply under its comment, ♡ and the reply count on each.
func (a *app) pluginNoteComments(c *ui.Context, p *pluginApp, cm *pluginComments, st *pluginNoteState) {
	prefix := "pl-" + p.id + "-ncm"
	if !cm.loaded && !cm.loading && cm.err == "" {
		a.pluginLoadComments(p, cm, true)
	}
	ui.Column(c.Key(prefix)).Gap(18).Children(func() {
		total := int64(len(cm.items))
		if st != nil && st.social.Comments > total {
			total = st.social.Comments
		}
		switch {
		case cm.loading && len(cm.items) == 0:
			ui.Text(c, tl("载入中…")).FontSize(13.5).TextColor(pal.muted)
		case total > 0:
			ui.Text(c, tl(fmt.Sprintf("共 %d 条评论", total))).FontSize(14).TextColor(pal.muted)
		}
		if cm.err != "" && len(cm.items) == 0 {
			a.pluginErrorBanner(c, prefix, cm.err, func() { a.pluginLoadComments(p, cm, true) })
			return
		}
		if cm.loaded && len(cm.items) == 0 {
			ui.Text(c, tl("还没有评论，来抢沙发")).FontSize(13.5).TextColor(pal.muted)
		}
		for _, it := range cm.items {
			a.pluginNoteCommentRow(c, p, cm, it)
		}
		if cm.hasMore {
			b := ui.ButtonBase(c.Key(prefix + "-more")).FocusRing(false).Label(tl("展开更多评论")).Disabled(cm.loading)
			b.Children(func() {
				ui.Text(c, tl(onOff(cm.loading, "载入中…", "展开更多评论"))).FontSize(13.5).FontWeight(500).TextColor(pluginNoteLinkColor())
			})
			if b.Clicked() {
				a.pluginLoadComments(p, cm, false)
			}
			// As the site does, the next page comes as the end scrolls into
			// view; the button stays for a page that failed or stalled.
			cm.auto.load(c, b, len(cm.items), !cm.loading && cm.err == "", func() { a.pluginLoadComments(p, cm, false) })
		} else if len(cm.items) > 0 {
			ui.Text(c, tl("- THE END -")).FontSize(12).TextColor(pal.faint).AlignSelf(ui.Center)
		}
	})
}

func (a *app) pluginNoteCommentRow(c *ui.Context, p *pluginApp, cm *pluginComments, it plugin.CommentItem) {
	prefix := "pl-" + p.id + "-ncm"
	ui.Row(c.Key(prefix + ":" + it.ID)).Gap(12).AlignItems(ui.Start).Children(func() {
		a.pluginPersonButton(c, p, prefix+":"+it.ID+"-av", plugin.NoteUser{ID: it.AuthorID, Name: it.Author, Token: it.AuthorToken}, func(bool) {
			a.pluginAvatar(c, p, it.Avatar, it.Author, 36)
		})
		ui.Column(c).Gap(5).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			a.pluginNoteCommentBody(c, p, cm, prefix+":"+it.ID, it, "", 14.5)
			if it.ReplyCount > 0 {
				a.pluginNoteReplies(c, p, cm, it)
			}
		})
	})
}

// pluginNoteCommentBody is a comment's name, text, pictures, then its date
// and place with ♡ and 回复 — the same for a comment and a reply.
func (a *app) pluginNoteCommentBody(c *ui.Context, p *pluginApp, cm *pluginComments, key string, it plugin.CommentItem, replyTo string, size float32) {
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		a.pluginPersonButton(c, p, key+"-name", plugin.NoteUser{ID: it.AuthorID, Name: it.Author, Token: it.AuthorToken}, func(hovered bool) {
			rawText(c, it.Author).FontSize(size - 0.5).TextColor(onOff(hovered, pal.text, pal.muted)).SingleLine().Shrink(1).MinWidth(0)
		})
		if it.IsAuthor {
			ui.Box(c).Radius(8).PaddingX(6).Height(16).Center().Background(pal.accent.Alpha(0.12)).Children(func() {
				ui.Text(c, tl("作者")).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(pal.accent)
			})
		}
	})
	text := it.Text
	if replyTo != "" {
		text = tl("回复") + " " + replyTo + "：" + text
	}
	a.pluginNoteText(c, p, key+"-text", text, noteText{size: size, at: it.AtUsers, links: true}).LineHeight(1.5).TextColor(pal.strong).Selectable()
	a.pluginNoteCommentPics(c, p, key, it)
	ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
		if meta := strings.TrimSpace(it.TimeText + " " + it.Location); meta != "" {
			rawText(c, meta).FontSize(12.5).TextColor(pal.faint).Grow(1)
		} else {
			ui.Box(c).Grow(1)
		}
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, onOff(it.Liked, iconHeartFill, iconHeart)).Size(15, 15).TextColor(onOff(it.Liked, pal.accent, pal.muted))
			rawText(c, onOff(it.LikeCount > 0, fqFormatCompactCount(it.LikeCount), tl("赞"))).FontSize(12.5).TextColor(pal.muted)
		})
		if _, ok := p.commentsPoster(); ok {
			rep := ui.ButtonBase(c.Key(key + "-rep")).Row().Gap(4).AlignItems(ui.Center).FocusRing(false).Label(tl("回复"))
			rep.Children(func() {
				col := onOff(rep.Hovered(), pal.text, pal.muted)
				ui.Icon(c, iconCommentLine).Size(15, 15).TextColor(col)
				rawText(c, onOff(it.ReplyCount > 0 && replyTo == "", fqFormatCompactCount(it.ReplyCount), tl("回复"))).FontSize(12.5).TextColor(col)
			})
			if rep.Clicked() {
				cm.replyTo = it.ID
				cm.replyName = it.Author
				cm.wantFocus = true
			}
		}
	})
}

// pluginNoteReplies is a comment's replies under it, smaller, and 展开 N 条回复.
func (a *app) pluginNoteReplies(c *ui.Context, p *pluginApp, cm *pluginComments, root plugin.CommentItem) {
	prefix := "pl-" + p.id + "-ncm"
	rs := cm.expanded[root.ID]
	if rs == nil && len(root.Replies) > 0 { // the replies the site shows unasked
		rs = &pluginReplyState{items: root.Replies, cursor: root.ReplyCursor, hasMore: root.ReplyHasMore}
		cm.expanded[root.ID] = rs
	}
	ui.Column(c.Key(prefix+"-reps:"+root.ID)).Gap(14).Margin(10, 0, 0, 0).AlignItems(ui.Start).Children(func() {
		if rs != nil {
			for _, r := range rs.items {
				ui.Row(c.Key(prefix + "-rr:" + r.ID)).Gap(10).AlignItems(ui.Start).AlignSelf(ui.Stretch).Children(func() {
					a.pluginPersonButton(c, p, prefix+"-rr:"+r.ID+"-av", plugin.NoteUser{ID: r.AuthorID, Name: r.Author, Token: r.AuthorToken}, func(bool) {
						a.pluginAvatar(c, p, r.Avatar, r.Author, 26)
					})
					ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						a.pluginNoteCommentBody(c, p, cm, prefix+"-rr:"+r.ID, r.CommentItem, r.ReplyTo, 14)
					})
				})
			}
		}
		shown := int64(0)
		if rs != nil {
			shown = int64(len(rs.items))
		}
		switch {
		case rs != nil && rs.loading:
			ui.Text(c, tl("载入回复中…")).FontSize(13).TextColor(pal.muted)
		case rs != nil && rs.err != "":
			if ui.Button(c.Key(prefix+"-repretry:"+root.ID), tl("回复加载失败，重试")).Clicked() {
				a.pluginLoadReplies(p, cm, root)
			}
		case rs == nil || rs.hasMore:
			left := max(1, root.ReplyCount-shown)
			lbl := fmt.Sprintf("展开 %d 条回复", left)
			b := ui.ButtonBase(c.Key(prefix + "-exp:" + root.ID)).FocusRing(false).Label(tl(lbl))
			b.Children(func() {
				ui.Text(c, tl(lbl)).FontSize(13.5).FontWeight(500).TextColor(pluginNoteLinkColor())
			})
			if b.Clicked() {
				a.pluginLoadReplies(p, cm, root)
			}
		}
	})
}

// pluginNoteFooter is the bar at the panel's foot: 说点什么 opening the
// comment box, and ♡, ☆ and 💬 with their counts.
func (a *app) pluginNoteFooter(c *ui.Context, p *pluginApp, key, workID, title string, cm *pluginComments, st *pluginNoteState) {
	_, canPost := p.commentsPoster()
	if cm != nil && (cm.wantFocus || cm.replyTo != "") {
		cm.composing = true
	}
	composing := cm != nil && canPost && cm.composing
	ui.Box(c.Key(key + "-rule")).Height(1).Background(pal.hairline)
	ui.Column(c.Key(key)).Padding(12, 20, 14, 20).Gap(8).Children(func() {
		if st != nil && st.err != "" {
			rawText(c, st.err).FontSize(12).TextColor(pal.danger).MaxLines(2)
		}
		if cm != nil && cm.postErr != "" {
			ui.Text(c, tl("发布失败："+cm.postErr)).FontSize(12).TextColor(pal.danger).MaxLines(2)
		}
		if st != nil && p.wf.boardPickWork == workID && pluginSupportsBoards(p) {
			a.pluginBoardPicker(c, p, key+"-boards", workID, st)
		}
		if composing {
			a.pluginNoteComposer(c, p, key, cm)
			return
		}
		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			if cm != nil && canPost {
				b := ui.ButtonBase(c.Key(key+"-say")).Grow(1).MinWidth(0).Height(40).Radius(20).Padding(0, 16).Gap(8).
					Row().AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(tl("说点什么…"))
				b.Background(onOff(b.Hovered(), pal.hover, pal.well)).Children(func() {
					ui.Icon(c, iconUser).Size(16, 16).TextColor(pal.faint)
					ui.Text(c, tl("说点什么…")).FontSize(14).TextColor(pal.faint).SingleLine()
				})
				if b.Clicked() {
					cm.wantFocus = true
				}
			} else {
				ui.Box(c).Grow(1)
			}
			if st == nil {
				return
			}
			s := st.social
			stat := func(k string, icon *ui.SVG, color ui.Color, n int64, label string, onClick func(), menu func(*ui.Menu)) {
				b := ui.ButtonBase(c.Key(key + "-" + k)).Row().Gap(5).AlignItems(ui.Center).FocusRing(false).Label(tl(label))
				if menu != nil {
					b.ContextMenu(menu)
				}
				b.Children(func() {
					ui.Icon(c, icon).Size(22, 22).TextColor(color).AnimatePose(ui.Pose{Scale: onOff(b.Pressed(), float32(0.88), 1)}, ui.Snappy)
					rawText(c, onOff(n > 0, fqFormatCompactCount(n), tl(label))).FontSize(14).FontWeight(500).TextColor(pal.text)
				})
				if b.Clicked() && onClick != nil {
					onClick()
				}
			}
			interact := p.hasCap(plugin.CapInteract)
			hasBoards := pluginSupportsBoards(p)
			stat("like", onOff(s.Liked, iconHeartFill, iconHeart), onOff(s.Liked, pal.accent, pal.text), s.Likes, "赞", func() {
				if interact {
					a.pluginInteract(p, st, workID, plugin.InteractLike)
				}
			}, nil)
			var collectMenu func(*ui.Menu)
			if hasBoards {
				collectMenu = func(m *ui.Menu) {
					if !p.authInfo.SignedIn {
						return
					}
					if m.Item(tl("收藏到默认收藏")).Chosen() {
						a.pluginCollectToBoard(p, st, workID, "", "")
					}
					if len(p.wf.boards) > 0 {
						m.Separator()
						for _, bd := range p.wf.boards {
							board := bd
							if m.Item(rawStr(board.Name)).Chosen() {
								a.pluginCollectToBoard(p, st, workID, board.ID, board.Name)
							}
						}
					}
					m.Separator()
					if m.Item(tl("选择收藏夹…")).Chosen() {
						p.wf.boardPickWork = workID
						a.pluginLoadBoards(p, true)
					}
					if s.Collected {
						m.Separator()
						if m.Item(tl("取消收藏")).Chosen() {
							p.wf.boardPickWork = ""
							a.pluginInteract(p, st, workID, plugin.InteractCollect)
						}
					}
				}
			}
			stat("collect", onOff(s.Collected, iconStar, iconStarLine), onOff(s.Collected, ui.Hex("#fdbc5f"), pal.text), s.Collects, "收藏", func() {
				if !interact {
					return
				}
				if !p.authInfo.SignedIn {
					a.pluginOpenAuth(p)
					return
				}
				if s.Collected {
					p.wf.boardPickWork = ""
					a.pluginInteract(p, st, workID, plugin.InteractCollect)
					return
				}
				if hasBoards {
					if p.wf.boardPickWork == workID {
						p.wf.boardPickWork = ""
						return
					}
					if len(p.wf.boards) > 0 {
						p.wf.boardPickWork = workID
						return
					}
					if p.wf.boardsBusy || !p.wf.boardsLoaded {
						a.pluginLoadBoards(p, false)
						p.wf.boardPickWork = workID
						return
					}
				}
				a.pluginInteract(p, st, workID, plugin.InteractCollect)
			}, collectMenu)
			stat("comment", iconCommentLine, pal.text, s.Comments, "评论", func() {
				if cm != nil && canPost {
					cm.wantFocus = true
				}
			}, nil)
			if link := xhsNoteURL(workID); link != "" {
				// The icon alone, as on the site: a word beside it leaves 说点什么 no room.
				b := ui.ButtonBase(c.Key(key + "-share")).FocusRing(false).Label(tl("分享")).Tooltip(tl("分享：复制笔记链接")).
					ContextMenu(func(m *ui.Menu) { a.noteShareMenu(m, link, title) })
				b.Children(func() { ui.Icon(c, iconShare).Size(22, 22).TextColor(onOff(b.Hovered(), pal.accent, pal.text)) })
				if b.Clicked() {
					a.copyNoteLink(link, "")
				}
			}
		})
	})
}

// pluginNoteComposer is the comment box the 说点什么 pill opens: it posts, or
// replies to the comment whose 回复 was pressed.
func (a *app) pluginNoteComposer(c *ui.Context, p *pluginApp, key string, cm *pluginComments) {
	if cm.replyTo != "" {
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl("回复 @"+cm.replyName)).FontSize(12.5).TextColor(pal.muted).Grow(1)
		})
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		in := ui.TextInput(c.Key(key+"-input"), &cm.draft).Bind(&cm.inputBox).Grow(1).Height(40).Radius(20).
			Placeholder(tl("说点什么…")).FontSize(14).Label(tl("评论输入框"))
		if cm.wantFocus {
			in.Focus()
			cm.wantFocus = false
		}
		if in.Submitted() {
			a.pluginPostComment(p, cm)
		}
		send := ui.ButtonBase(c.Key(key + "-send")).Height(40).PaddingX(18).Radius(20).Center().FocusRing(false).
			Label(tl("发送")).Disabled(cm.sending || strings.TrimSpace(cm.draft) == "")
		send.Background(onOff(strings.TrimSpace(cm.draft) == "", pal.accent.Alpha(0.45), pal.accent)).Children(func() {
			ui.Text(c, tl(onOff(cm.sending, "…", "发送"))).FontSize(14).FontWeight(boldWeight(600)).TextColor(white)
		})
		if send.Clicked() {
			a.pluginPostComment(p, cm)
		}
		cancel := ui.ButtonBase(c.Key(key + "-cancel")).Height(40).PaddingX(14).Radius(20).Center().FocusRing(false).Label(tl("取消"))
		cancel.Background(onOff(cancel.Hovered(), pal.hover, pal.well)).Children(func() {
			ui.Text(c, tl("取消")).FontSize(14).TextColor(pal.text)
		})
		if cancel.Clicked() {
			cm.replyTo, cm.replyName, cm.draft = "", "", ""
			cm.composing = false
		}
	})
}
