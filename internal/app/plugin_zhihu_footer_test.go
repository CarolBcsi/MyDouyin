package app

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

func installZhihuFooterTestPlugin(t *testing.T, id string) *pluginTestEnv {
	t.Helper()
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource(hub.Source(id)) })

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: id,
		ManifestJSON: []byte(`{
			"id":"` + id + `",
			"version":"0.1.0",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"accentColor":"#1772F6",
			"layout":"feed",
			"entry":"plugin.ts",
			"capabilities":["home","catalog","detail","search","reader","comments","comment_post","interact","cookie_auth"],
			"channels":[{"id":"recommend","title":"推荐","kind":"grid"}]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			export function authStatus() {
				return { signed_in: true, user_id: "u1", nickname: "知乎测试员" };
			}
			export function channels() {
				return [{ id: "recommend", title: "推荐", kind: "grid" }];
			}
			export function emojis() {
				return { "[赞]": "https://example.org/zan.png" };
			}
			export function browseCatalog(q: any) {
				const list = q?.filters?.list || "";
				if (list === "hot_search") {
					return { cards: [], page: 1, has_more: false };
				}
				if (list === "question:6101") {
					return {
						cards: [
							{
								id: "answer:6101",
								work_id: "question:6101",
								title: "底栏迁移与回复缩放回归测试问题",
								content_kind: "answer",
								actors: ["答主甲"],
								description: "第一条回答摘要。",
								heat_value: 193,
								score: "63"
							},
							{
								id: "answer:6102",
								work_id: "question:6101",
								title: "底栏迁移与回复缩放回归测试问题",
								content_kind: "answer",
								actors: ["答主乙"],
								description: "第二条回答摘要。",
								heat_value: 88,
								score: "12"
							}
						],
						page: 1,
						has_more: false
					};
				}
				return {
					cards: [{
						id: "question:6101",
						work_id: "question:6101",
						title: "底栏迁移与回复缩放回归测试问题",
						content_kind: "question",
						remarks: "200 万热度 · 2 回答",
						description: "问题摘要。",
						score: "2"
					}],
					page: 1,
					has_more: false
				};
			}
			export function detail(id: string) {
				return {
					card: { id, work_id: id, title: "底栏迁移与回复缩放回归测试问题", content_kind: "question" },
					description: "问题背景说明。",
					total_episode_count: 2
				};
			}
			export function readChapter(bookId: string) {
				if (bookId === "answer:6102") {
					return { book_id: bookId, item_id: bookId, paragraphs: ["第二条回答完整正文。"], index: 0, total: 1 };
				}
				return {
					book_id: bookId,
					item_id: bookId,
					paragraphs: ["第一条回答完整正文。", "", "图后的续写段落。"],
					images: [{ index: 1, url: "https://example.org/wide-figure.png", ratio: 0.62 }],
					index: 0,
					total: 1
				};
			}
			export function comments(workId: string, cursor: string, rootId: string) {
				if (rootId === "cm_noprev") {
					return {
						comments: [],
						root_id: rootId,
						replies: [
							{ id: "r_np1", author: "回复者一", reply_to: "FALL", text: "展开后的第一条子回复", time_text: "12:30" }
						],
						reply_cursor: "next",
						reply_has_more: true
					};
				}
				if (rootId === "cm_withprev") {
					const replies = [{ id: "r_pre1", author: "lerrorgk", text: "预览子回复内容", time_text: "10:59" }];
					for (let i = 0; i < 39; i++) replies.push({ id: "r_more" + i, author: "丙", text: "子回复" + i, time_text: "11:00" });
					return { comments: [], root_id: rootId, replies };
				}
				return {
					comments: [
						{
							id: "cm_noprev",
							author: "FALL",
							text: "无预览回复的根评论正文",
							time_text: "12:25",
							location: "陕西",
							like_count: 7,
							reply_count: 5,
							reply_has_more: true,
							replies: []
						},
						{
							id: "cm_withprev",
							author: "2567",
							text: "带预览回复的根评论正文",
							time_text: "10:39",
							location: "江苏",
							like_count: 3,
							reply_count: 4,
							reply_has_more: true,
							replies: [
								{ id: "r_pre1", author: "lerrorgk", text: "预览子回复内容", time_text: "10:59" }
							]
						}
					],
					has_more: false
				};
			}
			export function postComment(inObj: any) {
				return { id: "cm_new", author: "知乎测试员", text: inObj.text, time_text: "刚刚" };
			}
			export function interact() { return { ok: true }; }
		`)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}
	return env
}

func TestZhihuReplyToggleScaledAndLeftAligned(t *testing.T) {
	t.Parallel()
	env := installZhihuFooterTestPlugin(t, "zhihu_reply_scale")
	env.tt.SetSize(1440, 960)
	env.a.switchMode(pluginMode("zhihu_reply_scale"))
	t.Cleanup(env.a.pluginsClose)

	env.wait(t, "answer loaded", func() bool {
		return env.tt.HasText("评论 63")
	})
	clearToasts(env.tt)

	if err := env.tt.Click("评论 63"); err != nil {
		t.Fatalf("click 评论 63: %v", err)
	}
	env.wait(t, "comments with reply toggles loaded", func() bool {
		return env.tt.HasText("无预览回复的根评论正文") &&
			env.tt.HasText("展开 5 条回复") &&
			env.tt.HasText("展开 4 条回复")
	})

	cmHead, ok := env.tt.Access("评论顶栏")
	if !ok {
		t.Fatal("missing 评论顶栏")
	}
	bodyRect, ok := env.tt.Find("无预览回复的根评论正文")
	if !ok {
		t.Fatal("missing comment body text")
	}
	exp5Info, ok := env.tt.Access("展开 5 条回复")
	if !ok {
		t.Fatal("missing accessible 展开 5 条回复")
	}
	exp5Text100, ok := env.tt.Find("展开 5 条回复")
	if !ok {
		t.Fatal("missing 展开 5 条回复 text rect")
	}

	// Must NOT be a giant full-width centered banner; must stay compact and left-aligned with the comment column.
	if exp5Info.Bounds.W >= cmHead.Bounds.W*0.60 {
		t.Fatalf("展开 5 条回复 button too wide (%v vs comments col %v); expected compact left-aligned trigger", exp5Info.Bounds.W, cmHead.Bounds.W)
	}
	if dx := exp5Info.Bounds.X - bodyRect.X; dx < -2 || dx > 20 {
		t.Fatalf("展开 5 条回复 not left-aligned with comment body: btn=%+v body=%+v", exp5Info.Bounds, bodyRect)
	}
	if exp5Text100.H > bodyRect.H {
		t.Fatalf("展开 5 条回复 text height (%v) must not exceed comment body height (%v)", exp5Text100.H, bodyRect.H)
	}

	// Scaling UI up to 120% must scale 展开 5 条回复 text size accordingly (no hardcoded 16.5px).
	p := env.a.activePlugin()
	env.a.setPluginUIScalePct(p, 120)
	env.tt.Frame()
	exp5Text120, ok := env.tt.Find("展开 5 条回复")
	if !ok {
		t.Fatal("missing 展开 5 条回复 at 120% scale")
	}
	if exp5Text120.W <= exp5Text100.W || exp5Text120.H <= exp5Text100.H {
		t.Fatalf("展开 5 条回复 did not scale with uiScale: 100%%=%+v 120%%=%+v", exp5Text100, exp5Text120)
	}
	env.a.setPluginUIScalePct(p, 100)
	env.tt.Frame()

	// Expanding replies keeps 继续展开回复 and 收起回复 ∧ left-aligned, compact, and smaller than comment body.
	if err := env.tt.Click("展开 5 条回复"); err != nil {
		t.Fatalf("click 展开 5 条回复: %v", err)
	}
	env.wait(t, "replies expanded", func() bool {
		return env.tt.HasText("展开后的第一条子回复") &&
			env.tt.HasText("继续展开回复") &&
			env.tt.HasText("收起回复 ∧")
	})
	moreInfo, ok := env.tt.Access("继续展开回复")
	if !ok {
		t.Fatal("missing 继续展开回复")
	}
	colInfo, ok := env.tt.Access("收起回复 ∧")
	if !ok {
		t.Fatal("missing 收起回复 ∧")
	}
	if moreInfo.Bounds.W >= cmHead.Bounds.W*0.50 || colInfo.Bounds.W >= cmHead.Bounds.W*0.50 {
		t.Fatalf("expanded reply actions too wide: more=%+v collapse=%+v colW=%v", moreInfo.Bounds, colInfo.Bounds, cmHead.Bounds.W)
	}
	if d := (moreInfo.Bounds.Y + moreInfo.Bounds.H/2) - (colInfo.Bounds.Y + colInfo.Bounds.H/2); d < -1 || d > 1 {
		t.Fatalf("继续展开回复 and 收起回复 ∧ not vertically aligned: more=%+v collapse=%+v", moreInfo.Bounds, colInfo.Bounds)
	}
}

func TestZhihuChapterImageFitsInsideDockedSheetAt120Scale(t *testing.T) {
	t.Parallel()
	env := installZhihuFooterTestPlugin(t, "zhihu_img_fit")
	env.tt.SetSize(1360, 860)
	env.a.switchMode(pluginMode("zhihu_img_fit"))
	t.Cleanup(env.a.pluginsClose)

	env.wait(t, "chapter with inline block image loaded", func() bool {
		return env.tt.HasText("第一条回答完整正文。") && env.tt.HasText("查看图片") && env.tt.HasText("评论 63")
	})
	clearToasts(env.tt)

	// Open docked 3rd-column comments.
	if err := env.tt.Click("评论 63"); err != nil {
		t.Fatalf("click 评论 63: %v", err)
	}
	p := env.a.activePlugin()
	env.wait(t, "docked comments open", func() bool {
		return p.feed.commentsOpen && env.tt.HasText("无预览回复的根评论正文")
	})

	checkImageFits := func(label string, expectDocked bool) {
		t.Helper()
		env.tt.Frame()
		env.tt.Frame() // second frame confirms sheet.Bounds() clamp settles cleanly

		imgInfo, ok := env.tt.Access("查看图片")
		if !ok {
			t.Fatalf("%s: missing chapter image button; texts=%q", label, env.tt.Texts())
		}
		bodyRect, ok := env.tt.Find("第一条回答完整正文。")
		if !ok {
			t.Fatalf("%s: missing chapter body text in reading sheet", label)
		}
		rdHead, ok := env.tt.Access("阅读顶栏")
		if !ok {
			t.Fatalf("%s: missing 阅读顶栏", label)
		}

		imgR := imgInfo.Bounds
		rdR := rdHead.Bounds
		s := p.uiScale()
		sheetPadX := tlPx(30, s)
		sheetRight := rdR.X + rdR.W - sheetPadX // the header is as wide as the sheet
		if imgR.W <= 0 || imgR.H <= 0 {
			t.Fatalf("%s: invalid image bounds %+v", label, imgR)
		}
		if imgR.X < bodyRect.X-1 || imgR.X+imgR.W > sheetRight+1 {
			t.Fatalf("%s: image (%+v) overflows reading sheet inner bounds [%.1f, %.1f] (col=%+v)", label, imgR, bodyRect.X, sheetRight, rdR)
		}
		if imgR.X < rdR.X || imgR.X+imgR.W > rdR.X+rdR.W {
			t.Fatalf("%s: image (%+v) overflows middle reader column (%+v)", label, imgR, rdR)
		}
		ratio := imgR.H / imgR.W
		if ratio < 0.55 || ratio > 0.70 {
			t.Fatalf("%s: image aspect ratio = %.3f (bounds=%+v), want ~0.62", label, ratio, imgR)
		}
		if expectDocked {
			cmHead, ok := env.tt.Access("评论顶栏")
			if !ok {
				t.Fatalf("%s: expected docked 评论顶栏", label)
			}
			if imgR.X+imgR.W >= cmHead.Bounds.X {
				t.Fatalf("%s: image (%+v) overlaps docked comments column (%+v)", label, imgR, cmHead.Bounds)
			}
		}
	}

	// 1. Wide 3-column docked mode at 120% scale (exact bug scenario from screenshot).
	env.a.setPluginUIScalePct(p, 120)
	checkImageFits("1360x860 docked 120%", true)

	// 2. Wide 3-column docked mode at 150% scale (extreme scale clamp).
	env.a.setPluginUIScalePct(p, 150)
	checkImageFits("1360x860 docked 150%", true)

	// 3. Tighter 1280x860 window at 120% scale (comments closed so sheet is directly visible).
	p.feed.commentsOpen = false
	env.tt.SetSize(1280, 860)
	env.a.setPluginUIScalePct(p, 120)
	checkImageFits("1280x860 120%", false)
}

func TestZhihuAnswerCardLoadsQuestionAnswerCountAndVisibleDescription(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource(hub.Source("zhihu_qmeta")) })

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_qmeta",
		ManifestJSON: []byte(`{
			"id":"zhihu_qmeta",
			"version":"0.1.0",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"accentColor":"#1772F6",
			"layout":"feed",
			"entry":"plugin.ts",
			"capabilities":["home","catalog","detail","search","reader","comments","interact","cookie_auth"],
			"channels":[{"id":"recommend","title":"推荐","kind":"grid"}]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			export function authStatus() {
				return { signed_in: true, user_id: "u1", nickname: "知乎测试员" };
			}
			export function channels() {
				return [{ id: "recommend", title: "推荐", kind: "grid" }];
			}
			export function browseCatalog(q: any) {
				if (q?.filters?.list === "hot_search") {
					return { cards: [], page: 1, has_more: false };
				}
				return {
					cards: [{
						id: "answer:7201",
						work_id: "question:7201",
						title: "为什么在家里炒的包菜没有饭店里的好吃？",
						content_kind: "answer",
						actors: ["荔枝"],
						description: "回答摘要。",
						heat_value: 210,
						score: "19"
					}],
					page: 1,
					has_more: false
				};
			}
			export function detail(id: string) {
				return {
					card: {
						id,
						work_id: id,
						title: "为什么在家里炒的包菜没有饭店里的好吃？",
						content_kind: "question",
						genres: ["美食", "烹饪"],
						remarks: "284 个回答"
					},
					description: "家里灶台火力一般，但同样是手撕包菜，为什么饭店炒出来又脆又香？",
					total_episode_count: 284,
					episode_progress_text: "关注者 1,520 · 被浏览 980,000"
				};
			}
			export function readChapter(bookId: string) {
				return {
					book_id: bookId,
					item_id: bookId,
					paragraphs: ["包菜拿到手，撕掉外皮，一劈两半。"],
					index: 0,
					total: 1
				};
			}
		`)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.tt.SetSize(1400, 900)
	env.a.switchMode(pluginMode("zhihu_qmeta"))
	t.Cleanup(env.a.pluginsClose)

	// Viewing an answer:... card automatically fetches Detail("question:7201") and shows
	// the short question description directly under the title plus "284 个回答" beside "全部回答 ›".
	env.wait(t, "answer card loaded parent question meta and visible description", func() bool {
		return env.tt.HasText("包菜拿到手，撕掉外皮，一劈两半。") &&
			env.tt.HasText("家里灶台火力一般，但同样是手撕包菜，为什么饭店炒出来又脆又香？") &&
			env.tt.HasText("全部回答 ›") &&
			env.tt.HasText("284 个回答") &&
			env.tt.HasText("1,520 人关注")
	})

	// Short description (<= 80 runes, no images) is shown in full directly without an extra expand toggle.
	if env.tt.HasText("展开问题背景 ∨") {
		t.Fatalf("short question description should display directly without 展开问题背景 ∨ toggle")
	}

	// "284 个回答" sits immediately to the right of "全部回答 ›" on the same row.
	drillRect, ok := env.tt.Find("全部回答 ›")
	if !ok {
		t.Fatal("missing 全部回答 ›")
	}
	countRect, ok := env.tt.Find("284 个回答")
	if !ok {
		t.Fatal("missing 284 个回答")
	}
	if countRect.X <= drillRect.X {
		t.Fatalf("expected 284 个回答 (%+v) to the right of 全部回答 › (%+v)", countRect, drillRect)
	}
	if d := (countRect.Y + countRect.H/2) - (drillRect.Y + drillRect.H/2); d < -2 || d > 2 {
		t.Fatalf("expected 284 个回答 (%+v) aligned on same row as 全部回答 › (%+v)", countRect, drillRect)
	}
}

// Unfolding a comment's replies leaves the one shown unasked where it is,
// while the others load and once they are there; the first page repeating it
// shows it once. Folding a long thread from its end brings its comment back.
func TestZhihuRepliesUnfoldInPlace(t *testing.T) {
	t.Parallel()
	env := installZhihuFooterTestPlugin(t, "zhihu_unfold")
	env.tt.SetSize(1440, 960)
	env.a.switchMode(pluginMode("zhihu_unfold"))
	env.wait(t, "answer loaded", func() bool { return env.tt.HasText("评论 63") })
	clearToasts(env.tt)
	p := env.a.activePlugin()
	if err := env.tt.Click("评论 63"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "comments", func() bool { return env.tt.HasText("展开 4 条回复") })
	cm := p.feedCommentBox(p.feed.cmOwner).cm
	for i := range 20 { // to scroll past the thread
		cm.items = append(cm.items, plugin.CommentItem{ID: fmt.Sprint("after", i), Author: "乙", Text: fmt.Sprint("后面的评论", i)})
	}
	env.tt.Frame()

	at := func(text string) ui.Rect {
		t.Helper()
		r, ok := env.tt.Find(text)
		if !ok {
			t.Fatalf("%q is gone; texts=%q", text, env.tt.Texts())
		}
		return r
	}
	moved := func(a, b ui.Rect) bool { return max(a.X-b.X, b.X-a.X, a.Y-b.Y, b.Y-a.Y) > 0.1 }
	preview, action := at("预览子回复内容"), at("展开 4 条回复")
	if err := env.tt.Click("展开 4 条回复"); err != nil {
		t.Fatal(err)
	}
	if got := at("预览子回复内容"); moved(got, preview) {
		t.Fatalf("loading moved the reply shown: %+v, was %+v", got, preview)
	}
	if got := at("载入回复中…"); moved(ui.Rect{Y: got.Y}, ui.Rect{Y: action.Y}) {
		t.Fatalf("loading moved the action: %+v, was %+v", got, action)
	}
	env.wait(t, "replies", func() bool { return env.tt.HasText("收起回复 ∧") })
	if got := at("预览子回复内容"); moved(got, preview) {
		t.Fatalf("unfolding moved the reply shown: %+v, was %+v", got, preview)
	}
	n := 0
	for _, s := range env.tt.Texts() {
		if s == "预览子回复内容" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the reply shown unasked shows %d times", n)
	}

	fold := at("收起回复 ∧")
	p.feed.cmScroll.Y = fold.Y - 500
	env.tt.Frame()
	if r := at("带预览回复的根评论正文"); r.H > 0 {
		t.Fatalf("the thread is too short to scroll its comment away: %+v", r)
	}
	if err := env.tt.Click("收起回复 ∧"); err != nil {
		t.Fatal(err)
	}
	head, _ := env.tt.Access("评论顶栏")
	if r := at("带预览回复的根评论正文"); r.H == 0 || r.Y < head.Bounds.Y+head.Bounds.H || r.Y > 300 {
		t.Fatalf("folding left the comment at %+v, header %+v", r, head.Bounds)
	}
	if !env.tt.HasText("展开 4 条回复") {
		t.Fatal("not folded")
	}

	// The wheel over a floating bar scrolls what is under it.
	y := p.feed.cmScroll.Y
	env.tt.Scroll(head.Bounds.X+60, head.Bounds.Y+20, 0, 50)
	if p.feed.cmScroll.Y == y {
		t.Fatal("the wheel over 评论顶栏 scrolled nothing")
	}
}
