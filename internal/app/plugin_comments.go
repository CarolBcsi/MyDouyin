package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

// pluginComments is the comment pane state shared by the plugin player and
// the gallery reader. items are root comments; expanded[rootID] keeps the
// replies of a root comment the user unfolded, with reply pagination state.
type pluginComments struct {
	workID    string
	loaded    bool
	loading   bool
	err       string
	items     []plugin.CommentItem
	cursor    string
	hasMore   bool
	cancel    context.CancelFunc
	gen       int
	expanded  map[string]*pluginReplyState
	draft     string
	inputBox  ui.Handle
	replyTo   string // comment id being replied; "" posts a root comment
	replyName string
	wantFocus bool
	emojiOpen bool      // emoji picker popover is open
	composing bool      // a note's comment box is open (plugin_note.go)
	auto      autoPager // a note's next page of comments loads as its end shows
	sending   bool
	postErr   string
	trans     pluginCommentTrans // 一键翻译 and 自动双语 (comment_bilingual_1510.go)
}

type pluginReplyState struct {
	items     []plugin.CommentReplyItem
	cursor    string
	hasMore   bool
	loading   bool
	err       string
}

// openReplies returns root's replies unfolded, starting from those the
// site shows unasked, which stay where they are as the rest load.
func (cm *pluginComments) openReplies(root plugin.CommentItem) *pluginReplyState {
	rs := cm.expanded[root.ID]
	if rs == nil {
		rs = &pluginReplyState{
			items:   slices.Clone(root.Replies),
			hasMore: root.ReplyHasMore || root.ReplyCount > int64(len(root.Replies)),
		}
		if cm.expanded == nil {
			cm.expanded = map[string]*pluginReplyState{}
		}
		cm.expanded[root.ID] = rs
	}
	return rs
}

// add appends replies but those shown already, as the first page repeats.
func (rs *pluginReplyState) add(replies []plugin.CommentReplyItem) {
	for _, r := range replies {
		if r.ID == "" || !slices.ContainsFunc(rs.items, func(have plugin.CommentReplyItem) bool { return have.ID == r.ID }) {
			rs.items = append(rs.items, r)
		}
	}
}

func (p *pluginApp) commentsCapable() (plugin.Commenter, bool) {
	if p.inst == nil {
		return nil, false
	}
	cm, ok := p.inst.(plugin.Commenter)
	return cm, ok && p.hasCap(plugin.CapComments)
}

func (p *pluginApp) commentsPoster() (plugin.CommentPoster, bool) {
	if p.inst == nil {
		return nil, false
	}
	cp, ok := p.inst.(plugin.CommentPoster)
	return cp, ok && p.hasCap(plugin.CapCommentPost)
}

func newPluginComments(workID string) *pluginComments {
	return &pluginComments{workID: workID, expanded: map[string]*pluginReplyState{}}
}

func (a *app) pluginLoadComments(p *pluginApp, cm *pluginComments, reset bool) {
	cmer, ok := p.commentsCapable()
	if !ok || cm.loading {
		return
	}
	if cm.cancel != nil {
		cm.cancel()
	}
	cursor := ""
	if !reset {
		cursor = cm.cursor
	}
	ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
	cm.cancel = cancel
	cm.gen++
	gen := cm.gen
	cm.loading = true
	cm.err = ""
	go func() {
		defer cancel()
		page, err := cmer.Comments(plugin.WithAvatarsLater(ctx), cm.workID, cursor, "", "")
		a.post(func() {
			if cm.gen != gen {
				return
			}
			cm.loading = false
			cm.cancel = nil
			if err != nil {
				cm.err = err.Error()
				return
			}
			if reset {
				cm.items = nil
			}
			cm.items = append(cm.items, page.Comments...)
			cm.cursor = page.Cursor
			cm.hasMore = page.HasMore
			cm.loaded = true
			a.pluginLoadCommentAvatars(cmer, cm, page.AvatarsCursor)
		})
	}()
}

func (a *app) pluginLoadReplies(p *pluginApp, cm *pluginComments, root plugin.CommentItem) {
	cmer, ok := p.commentsCapable()
	if !ok {
		return
	}
	rs := cm.openReplies(root)
	if rs.loading {
		return
	}
	rs.loading = true
	rs.err = ""
	cursor := rs.cursor
	go func() {
		page, err := cmer.Comments(plugin.WithAvatarsLater(context.Background()), cm.workID, "", root.ID, cursor)
		a.post(func() {
			rs.loading = false
			if err != nil {
				rs.err = err.Error()
				return
			}
			rs.add(page.Replies)
			rs.cursor = page.ReplyCursor
			rs.hasMore = page.ReplyHasMore
			a.pluginLoadCommentAvatars(cmer, cm, page.AvatarsCursor)
		})
	}()
}

// pluginLoadCommentAvatars brings the pictures that comments already shown
// came without.
func (a *app) pluginLoadCommentAvatars(cmer plugin.Commenter, cm *pluginComments, cursor string) {
	if cursor == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), pluginRequestTimeout)
		defer cancel()
		page, err := cmer.Comments(ctx, cm.workID, cursor, "", "")
		if err != nil || len(page.Avatars) == 0 {
			return
		}
		a.post(func() { cm.setAvatars(page.Avatars) })
	}()
}

func (cm *pluginComments) setAvatars(byAuthor map[string]string) {
	set := func(it *plugin.CommentItem) {
		if it.Avatar == "" {
			it.Avatar = byAuthor[it.AuthorID]
		}
	}
	for i := range cm.items {
		set(&cm.items[i])
		for j := range cm.items[i].Replies {
			set(&cm.items[i].Replies[j].CommentItem)
		}
	}
	for _, rs := range cm.expanded {
		for i := range rs.items {
			set(&rs.items[i].CommentItem)
		}
	}
}

func (a *app) pluginPostComment(p *pluginApp, cm *pluginComments) {
	poster, ok := p.commentsPoster()
	if !ok || cm.sending {
		return
	}
	text := strings.TrimSpace(cm.draft)
	if text == "" {
		return
	}
	cm.sending = true
	cm.postErr = ""
	target := cm.replyTo
	replyName := cm.replyName
	go func() {
		item, err := poster.PostComment(context.Background(), plugin.CommentPostInput{
			WorkID:          cm.workID,
			Text:            text,
			TargetCommentID: target,
		})
		a.post(func() {
			cm.sending = false
			if err != nil {
				cm.postErr = err.Error()
				return
			}
			cm.draft = ""
			cm.replyTo = ""
			cm.replyName = ""
			cm.emojiOpen = false
			if p != nil && p.wf.notes != nil {
				if st := p.wf.notes[cm.workID]; st != nil {
					st.social.Comments++
				}
			}
			if target == "" {
				cm.items = append([]plugin.CommentItem{item}, cm.items...)
			} else {
				rep := plugin.CommentReplyItem{CommentItem: item, ReplyTo: replyName}
				rs := cm.expanded[target]
				for i := range cm.items {
					if cm.items[i].ID == target {
						rs = cm.openReplies(cm.items[i])
						cm.items[i].ReplyCount++
						break
					}
					if rootRS := cm.expanded[cm.items[i].ID]; rootRS != nil &&
						slices.ContainsFunc(rootRS.items, func(r plugin.CommentReplyItem) bool { return r.ID == target }) {
						rs = rootRS
						cm.items[i].ReplyCount++
						break
					}
					if slices.ContainsFunc(cm.items[i].Replies, func(r plugin.CommentReplyItem) bool { return r.ID == target }) {
						rs = cm.openReplies(cm.items[i])
						cm.items[i].ReplyCount++
						break
					}
				}
				if rs == nil { // to a reply, which has none of its own shown
					rs = cm.openReplies(plugin.CommentItem{ID: target})
				}
				rs.items = append(rs.items, rep)
			}
		})
	}()
}

func (a *app) pluginRichText(c *ui.Context, p *pluginApp, key, text string, size float32, links bool) ui.Element {
	if p != nil && len(p.wf.emojis) > 0 && strings.Contains(text, "[") {
		return a.pluginNoteText(c, p, key, text, noteText{size: size, links: links})
	}
	return rawText(c, text).FontSize(size)
}

// pluginCommentsSection renders the comment list with reply expansion, paging
// and (when the plugin allows) a composer, under title; with no title the
// pane it sits in names it. Used inside the gallery side panel, the player
// drawer and the reader's comment pane (a reader plugin's book).
func (a *app) pluginCommentsSection(c *ui.Context, p *pluginApp, cm *pluginComments, title string) {
	prefix := "pl-" + p.id + "-cm"
	if cm == nil {
		return
	}
	a.pluginEnsureEmojis(p)
	if !cm.loaded && !cm.loading && cm.err == "" {
		a.pluginLoadComments(p, cm, true)
	}
	ui.Column(c.Key(prefix)).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			if title != "" {
				ui.Text(c, tl(title)).FontSize(13).FontWeight(boldWeight(700)).TextColor(pal.strong)
			}
			if cm.loading && len(cm.items) == 0 {
				ui.Text(c, tl("载入中…")).FontSize(12).TextColor(pal.muted)
			}
		})

		if cm.err != "" && len(cm.items) == 0 {
			a.pluginErrorBanner(c, prefix, cm.err, func() { a.pluginLoadComments(p, cm, true) })
			return
		}
		if cm.loaded && len(cm.items) == 0 && cm.err == "" {
			ui.Text(c, tl("还没有评论，来抢沙发")).FontSize(12.5).TextColor(pal.muted)
		}

		for _, it := range cm.items {
			item := it
			a.pluginCommentRow(c, p, cm, item)
		}
		if cm.hasMore {
			btnLbl := "加载更多评论"
			if cm.loading {
				btnLbl = "载入中…"
			}
			if ui.Button(c.Key(prefix+"-more"), tl(btnLbl)).Disabled(cm.loading).Clicked() {
				a.pluginLoadComments(p, cm, false)
			}
		} else if len(cm.items) > 0 {
			ui.Text(c, tl("没有更多评论了")).FontSize(11.5).TextColor(pal.faint)
		}

		if _, ok := p.commentsPoster(); ok {
			a.pluginComposer(c, p, cm)
		}
	})
}

func (a *app) pluginCommentRow(c *ui.Context, p *pluginApp, cm *pluginComments, it plugin.CommentItem) {
	prefix := "pl-" + p.id + "-cm"
	ui.Column(c.Key(prefix + ":" + it.ID)).Gap(6).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Start).Children(func() {
			a.pluginAvatar(c, p, it.Avatar, it.Author, 30)
			ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					rawText(c, it.Author).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.muted).SingleLine()
					if it.IsAuthor {
						ui.Text(c, tl("作者")).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(pal.accent)
					}
					if it.Pinned {
						ui.Text(c, tl("置顶")).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(pal.accent)
					}
				})
				a.pluginRichText(c, p, prefix+":"+it.ID+":txt", it.Text, 13.5, false).LineHeight(1.45).TextColor(pal.text)
				a.pluginNoteCommentPics(c, p, prefix+":"+it.ID, it)
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					meta := it.TimeText
					if it.Location != "" {
						if meta != "" {
							meta += " · "
						}
						meta += it.Location
					}
					if meta != "" {
						rawText(c, meta).FontSize(11).TextColor(pal.faint)
					}
					if it.LikeCount > 0 {
						ui.Text(c, tl(fmt.Sprintf("赞 %d", it.LikeCount))).FontSize(11).TextColor(pal.faint)
					}
					if _, ok := p.commentsPoster(); ok {
						rep := ui.ButtonBase(c.Key(prefix + "-rep:" + it.ID)).FocusRing(false).Label(tl("回复"))
						rep.Children(func() {
							ui.Text(c, tl("回复")).FontSize(11).FontWeight(boldWeight(600)).TextColor(onOff(rep.Hovered(), pal.accent, pal.faint))
						})
						if rep.Clicked() {
							cm.replyTo = it.ID
							cm.replyName = it.Author
							cm.wantFocus = true
						}
					}
				})
				if pluginIsFeed(p) {
					a.pluginFeedReplies(c, p, cm, prefix+":"+it.ID, it, nil)
				} else if it.ReplyCount > 0 {
					a.pluginReplyBlock(c, p, cm, it, cm.expanded[it.ID])
				}
			})
		})
		ui.Box(c).Height(1).Background(pal.hairline).Margin(4, 0, 0, 38)
	})
}

func (a *app) pluginReplyBlock(c *ui.Context, p *pluginApp, cm *pluginComments, root plugin.CommentItem, rs *pluginReplyState) {
	prefix := "pl-" + p.id + "-cm"
	if rs == nil {
		lbl := fmt.Sprintf("展开 %d 条回复", root.ReplyCount)
		ui.Row(c.Key(prefix+"-exp-row:"+root.ID)).FillWidth().AlignItems(ui.Center).Justify(ui.Start).Children(func() {
			btn := ui.ButtonBase(c.Key(prefix+"-exp:"+root.ID)).Row().Gap(6).Padding(2, 0).
				AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).FocusRing(false).Label(tl(lbl))
			btn.Children(func() {
				ui.Text(c, tl(lbl)).FontSize(11.5).FontWeight(boldWeight(600)).
					TextColor(pal.accent).SingleLine()
			})
			if btn.Clicked() {
				a.pluginLoadReplies(p, cm, root)
			}
		})
		return
	}
	ui.Column(c.Key(prefix+"-reps:"+root.ID)).FillWidth().Gap(8).Margin(6, 0, 0, 0).Children(func() {
		for _, r := range rs.items {
			rep := r
			ui.Row(c.Key(prefix + "-rr:" + rep.ID)).Gap(6).AlignItems(ui.Start).Children(func() {
				a.pluginAvatar(c, p, rep.Avatar, rep.Author, 22)
				ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					name := rep.Author
					if rep.ReplyTo != "" {
						name += " 回复 " + rep.ReplyTo
					}
					rawText(c, name).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(pal.muted).SingleLine()
					a.pluginRichText(c, p, prefix+"-rr:"+rep.ID+":txt", rep.Text, 12.5, false).LineHeight(1.4).TextColor(pal.text)
					a.pluginNoteCommentPics(c, p, prefix+"-rr:"+rep.ID, rep.CommentItem)
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						if rep.TimeText != "" {
							rawText(c, rep.TimeText).FontSize(10.5).TextColor(pal.faint)
						}
						if rep.LikeCount > 0 {
							ui.Text(c, tl(fmt.Sprintf("赞 %d", rep.LikeCount))).FontSize(10.5).TextColor(pal.faint)
						}
						if _, ok := p.commentsPoster(); ok {
							rbtn := ui.ButtonBase(c.Key(prefix + "-rr-rep:" + rep.ID)).FocusRing(false).Label(tl("回复"))
							rbtn.Children(func() {
								ui.Text(c, tl("回复")).FontSize(10.5).FontWeight(boldWeight(600)).
									TextColor(onOff(rbtn.Hovered(), pal.accent, pal.faint))
							})
							if rbtn.Clicked() {
								cm.replyTo = rep.ID
								cm.replyName = rep.Author
								cm.wantFocus = true
							}
						}
					})
				})
			})
		}
		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Justify(ui.Start).Children(func() {
			if rs.loading {
				ui.Text(c, tl("载入回复中…")).FontSize(11.5).TextColor(pal.muted).SingleLine()
			} else if rs.err != "" {
				ui.Text(c, tl("回复加载失败")).FontSize(11.5).TextColor(pal.faint).SingleLine()
				if ui.Button(c.Key(prefix+"-repretry:"+root.ID), tl("重试")).Clicked() {
					a.pluginLoadReplies(p, cm, root)
				}
			} else if rs.hasMore {
				btn := ui.ButtonBase(c.Key(prefix+"-expmore:"+root.ID)).Row().Padding(2, 0).
					AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).FocusRing(false).Label(tl("继续展开回复"))
				btn.Children(func() {
					ui.Text(c, tl("继续展开回复")).FontSize(11.5).FontWeight(boldWeight(600)).
						TextColor(pal.accent).SingleLine()
				})
				if btn.Clicked() {
					a.pluginLoadReplies(p, cm, root)
				}
			}
			if len(rs.items) > 0 {
				col := ui.ButtonBase(c.Key(prefix+"-collapse:"+root.ID)).Row().Padding(2, 0).
					AlignItems(ui.Center).Justify(ui.Start).Cursor(ui.CursorPointer).FocusRing(false).Label(tl("收起回复 ∧"))
				col.Children(func() {
					ui.Text(c, tl("收起回复 ∧")).FontSize(11.5).FontWeight(500).
						TextColor(onOff(col.Hovered(), pal.accent, pal.muted)).SingleLine()
				})
				if col.Clicked() {
					delete(cm.expanded, root.ID)
				}
			}
		})
	})
}

func (a *app) pluginAvatar(c *ui.Context, p *pluginApp, avatarURL, author string, size float32) {
	key := "@cmav:" + avatarURL
	edge := avatarEdge
	if size > 56 {
		key = "@cmav320:" + avatarURL
		edge = thumbEdge
	}
	box := ui.Box(c.Key("cmav:"+avatarURL+":"+author)).Size(size, size).Radius(size / 2).Clip().Background(pal.pillBg).Center()
	box.Children(func() {
		if avatarURL != "" && p.img != nil {
			if bmp := p.img.getKeyed(key, avatarURL, edge); bmp != nil {
				ui.Image(c, bmp).Absolute().Top(0).Bottom(0).Left(0).Right(0).Fit(ui.Cover).PassThrough()
				return
			}
		}
		r := []rune(author)
		initial := "?"
		if len(r) > 0 {
			initial = string(r[0])
		}
		rawText(c, initial).FontSize(size * 0.44).FontWeight(boldWeight(700)).TextColor(pal.muted)
	})
}

func (a *app) pluginComposer(c *ui.Context, p *pluginApp, cm *pluginComments) {
	prefix := "pl-" + p.id + "-cm"
	ui.Column(c.Key(prefix+"-composer")).Gap(5).Margin(6, 0, 0, 0).Children(func() {
		ui.Box(c).Height(1).Background(pal.hairline)
		if cm.replyTo != "" {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl("回复 @"+cm.replyName)).FontSize(11).FontWeight(boldWeight(600)).TextColor(pal.accent).Grow(1)
				if iconButton(c.Key(prefix+"-rep-cancel"), iconClose, 11, pal.muted, "取消回复").Clicked() {
					cm.replyTo = ""
					cm.replyName = ""
				}
			})
		}
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			ph := "发一条友善的评论…"
			if cm.replyTo != "" {
				ph = "写下回复内容…"
			}
			in := ui.TextInput(c.Key(prefix+"-input"), &cm.draft).Bind(&cm.inputBox).Grow(1).Height(34).
				Placeholder(tl(ph)).FontSize(13).Label(tl("评论输入框"))
			if cm.wantFocus {
				in.Focus()
				cm.wantFocus = false
			}
			if in.Submitted() {
				a.pluginPostComment(p, cm)
			}
			if ui.Button(c.Key(prefix+"-send"), tl(onOff(cm.sending, "…", "发布"))).
				Disabled(cm.sending || strings.TrimSpace(cm.draft) == "").Clicked() {
				a.pluginPostComment(p, cm)
			}
		})
		if cm.postErr != "" {
			ui.Text(c, tl("发布失败："+cm.postErr)).FontSize(11.5).TextColor(pal.danger)
		}
	})
}
