package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

func TestZhihuReaderPluginMixedContentRouting(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_mix") })

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_mix",
		ManifestJSON: []byte(`{
			"id":"zhihu_mix",
			"version":"0.1.0",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"entry":"plugin.ts",
			"capabilities":["home","catalog","detail","search","reader","comments"],
			"channels":[{"id":"hot","title":"热榜","kind":"grid"}]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			export function homeFeed() {
				return {
					sections: [{
						id: "hot",
						title: "知乎热榜",
						cards: [
							{ id: "question:1001", title: "测试问答", content_kind: "question", playable: false },
							{ id: "pin:2002", title: "测试图集想法", content_kind: "gallery", playable: false },
							{ id: "zvideo:3003", title: "测试知乎视频", content_kind: "video", playable: true }
						]
					}]
				};
			}
			export function detail(id: string) {
				if (id === "pin:2002") {
					return {
						card: { id, title: "测试图集想法", content_kind: "gallery" },
						description: "图集描述文字",
						images: [{ url: "https://example.org/pin1.jpg", width: 600, height: 800 }]
					};
				}
				if (id === "zvideo:3003") {
					return {
						card: { id, title: "测试知乎视频", content_kind: "video", playable: true },
						description: "视频简介"
					};
				}
				return {
					card: { id, title: "测试问答", content_kind: "question" },
					description: "问题简介"
				};
			}
			export function allEpisodes(id: string) {
				if (id === "zvideo:3003") {
					return [{ id: "zvideo:3003", number: 1, title: "播放视频", token: "zvideo:3003" }];
				}
				return [{ id: "answer:1", number: 1, title: "答主甲 · 100 赞同", token: "answer:1" }];
			}
			export function readChapter(bookId: string, itemId: string) {
				return {
					book_id: bookId,
					item_id: itemId || "answer:1",
					title: "答主甲 · 100 赞同",
					paragraphs: ["这是知乎回答的正文内容。"],
					index: 0,
					total: 1
				};
			}
			export function resolvePlayable(token: string) {
				return {
					stream_url: "https://example.org/demo.mp4",
					url_kind: "mp4",
					lines: [{ id: "fhd", provider_id: "fhd", label: "1080P", url: "https://example.org/demo.mp4", url_kind: "mp4" }]
				};
			}
		`)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.a.switchMode(pluginMode("zhihu_mix"))
	t.Cleanup(env.a.pluginsClose)
	env.wait(t, "home loaded", func() bool { return env.tt.HasText("测试问答") })

	p := env.a.activePlugin()
	if p == nil || pluginReaderOf(p) == nil {
		t.Fatalf("expected active reader plugin, got %v", p)
	}

	// 1. Opening a gallery card inside a CapReader plugin must open pluginPageGallery, NOT reader.
	env.a.pluginOpenWorkWithEpisodeID(p, plugin.CatalogCard{
		ID:          "pin:2002",
		Title:       "测试图集想法",
		ContentKind: plugin.ContentKindGallery,
	}, "", "", 0, "", 0)
	if top := p.top(); top == nil || top.kind != pluginPageGallery {
		t.Fatalf("gallery card opened %+v, want pluginPageGallery", top)
	}
	if env.a.pluginHostsReader(p) {
		t.Fatal("gallery card must not open reader")
	}

	// 2. Opening a video card inside a CapReader plugin must open pluginPagePlayer, NOT reader.
	env.a.pluginOpenWorkWithEpisodeID(p, plugin.CatalogCard{
		ID:          "zvideo:3003",
		Title:       "测试知乎视频",
		ContentKind: "video",
		Playable:    true,
	}, "", "", 0, "", 0)
	if top := p.top(); top == nil || top.kind != pluginPagePlayer {
		t.Fatalf("video card opened %+v, want pluginPagePlayer", top)
	}
	if env.a.pluginHostsReader(p) {
		t.Fatal("video card must not open reader")
	}

	// 3. Opening a question/article card inside a CapReader plugin must open the reader.
	env.a.pluginPopFor(p)
	env.a.pluginOpenWorkWithEpisodeID(p, plugin.CatalogCard{
		ID:          "question:1001",
		Title:       "测试问答",
		ContentKind: "question",
	}, "", "", 0, "", 0)
	env.wait(t, "reader hosts question chapter", func() bool {
		return env.a.pluginHostsReader(p) && env.tt.HasText("这是知乎回答的正文内容。")
	})
}

func TestZhihuFeedLayoutWebUI(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_feed") })

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_feed",
		ManifestJSON: []byte(`{
			"id":"zhihu_feed",
			"version":"0.1.0",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"accentColor":"#1772F6",
			"layout":"feed",
			"entry":"plugin.ts",
			"capabilities":["home","catalog","detail","search","reader","comments","comment_post","interact","cookie_auth"],
			"channels":[
				{"id":"follow","title":"关注","kind":"grid"},
				{"id":"recommend","title":"推荐","kind":"grid"},
				{"id":"hot","title":"热榜","kind":"grid"},
				{"id":"column","title":"专栏","kind":"grid"},
				{"id":"pin","title":"想法","kind":"grid"},
				{"id":"zvideo","title":"视频","kind":"grid"}
			]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			export function authStatus() {
				return { signed_in: true, user_id: "u1", nickname: "知乎读者" };
			}
			export function channels() {
				return [
					{ id: "follow", title: "关注", kind: "grid" },
					{ id: "recommend", title: "推荐", kind: "grid" },
					{ id: "hot", title: "热榜", kind: "grid" },
					{ id: "column", title: "专栏", kind: "grid" },
					{ id: "pin", title: "想法", kind: "grid" },
					{ id: "zvideo", title: "视频", kind: "grid" }
				];
			}
			export function browseCatalog(q: any) {
				const list = q?.filters?.list || "";
				if (list === "hot_search") {
					const items = [];
					for (let i = 1; i <= 15; i++) {
						items.push({
							id: "search:热搜词" + i,
							title: "热搜话题第" + i + "条",
							remarks: (600 - i * 10) + " 万",
							score: i === 4 ? "新" : "热"
						});
					}
					return { cards: items, page: 1, has_more: false };
				}
				const kind = q?.kind || "recommend";
				if (kind === "hot") {
					return {
						cards: [
							{
								id: "question:8801",
								work_id: "question:8801",
								title: "知乎热榜第一名问题",
								content_kind: "question",
								remarks: "4813 万热度 · 381 回答",
								description: "这是热榜第一名的问题摘要说明。",
								score: "381"
							}
						],
						page: 1,
						has_more: false
					};
				}
				return {
					cards: [
						{
							id: "answer:5001",
							work_id: "question:8801",
							title: "什么样的人适合做销售？",
							content_kind: "answer",
							actors: ["石室诗士"],
							remarks: "石室诗士 · 562 赞同",
							description: "很多人在销售这件事上很苦恼，专业能力很强却卡在三件事。",
							heat_value: 562,
							score: "16"
						},
						{
							id: "zvideo:5002",
							work_id: "zvideo:5002",
							title: "知乎推荐视频演示",
							content_kind: "video",
							actors: ["视频答主"],
							remarks: "视频答主 · 03:20",
							description: "短视频简介内容。",
							heat_value: 88,
							playable: true
						},
						{
							id: "pin:5003",
							work_id: "pin:5003",
							title: "知乎图文想法演示",
							content_kind: "gallery",
							actors: ["想法答主"],
							remarks: "想法答主 · 2 图",
							description: "图集想法简介。",
							heat_value: 24
						}
					],
					page: 1,
					has_more: false
				};
			}
			export function detail(id: string) {
				if (id === "pin:5003") {
					return {
						card: { id, title: "知乎图文想法演示", content_kind: "gallery" },
						description: "图集详细描述",
						images: [{ url: "https://example.org/p1.jpg", width: 600, height: 800 }]
					};
				}
				if (id === "zvideo:5002") {
					return {
						card: { id, title: "知乎推荐视频演示", content_kind: "video", playable: true },
						description: "视频详细简介"
					};
				}
				return {
					card: { id, title: "知乎热榜第一名问题", content_kind: "question", remarks: "381 个回答" },
					description: "这是问题的完整背景描述。"
				};
			}
			export function allEpisodes(id: string) {
				if (id === "zvideo:5002") {
					return [{ id: "zvideo:5002", number: 1, title: "播放视频", token: "zvideo:5002" }];
				}
				return [{ id: "answer:5001", number: 1, title: "石室诗士 · 562 赞同", token: "answer:5001" }];
			}
			export function readChapter(bookId: string, itemId: string) {
				return {
					book_id: bookId,
					item_id: itemId || "answer:5001",
					title: "石室诗士 · 562 赞同",
					paragraphs: ["这是展开后的完整回答正文第一段。", "这是展开后的完整回答正文第二段。"],
					index: 0,
					total: 1
				};
			}
			export function comments(workId: string) {
				return {
					comments: [{
						id: "cm1",
						author: "评论读者",
						text: "这条回答写得太透彻了！",
						time_text: "10:30",
						like_count: 12,
						replies: [{ id: "r1", author: "回复者", reply_to: "评论读者", text: "深表赞同" }]
					}],
					has_more: false
				};
			}
			export function postComment(inObj: any) {
				return { id: "cm_new", author: "知乎读者", text: inObj.text, time_text: "刚刚" };
			}
			export function interact() { return { ok: true }; }
			export function resolvePlayable() {
				return {
					stream_url: "https://example.org/demo.mp4",
					url_kind: "mp4",
					lines: [{ id: "fhd", provider_id: "fhd", label: "1080P", url: "https://example.org/demo.mp4", url_kind: "mp4" }]
				};
			}
		`)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.tt.SetSize(1400, 960)
	env.a.switchMode(pluginMode("zhihu_feed"))
	t.Cleanup(env.a.pluginsClose)

	// 1. Default 推荐 tab renders channel nav in the left dock (stacked vertically, not in top bar),
	// left compact list, and right full answer immediately (no 阅读全文 wall).
	env.wait(t, "zhihu split reader loaded", func() bool {
		return env.tt.HasText("什么样的人适合做销售？") &&
			env.tt.HasText("这是展开后的完整回答正文第一段。") &&
			env.tt.HasText("赞同 562")
	})
	clearToasts(env.tt)
	for _, want := range []string{"历史", "关注", "推荐", "热榜", "专栏", "想法", "视频", "赞同 562", "评论 16", "全部回答 ›"} {
		if !env.tt.HasText(want) {
			t.Fatalf("missing %q on zhihu split layout; texts=%q", want, env.tt.Texts())
		}
	}
	prevY := float32(-1)
	for _, chLbl := range []string{"关注", "推荐", "热榜", "专栏", "想法", "视频"} {
		r := railButton(t, env.tt, chLbl)
		if r.X >= contentLeft || r.Y < topBarHeight {
			t.Fatalf("channel %q expected in left dock (X<%v, Y>=%v), got %+v", chLbl, contentLeft, topBarHeight, r)
		}
		if prevY >= 0 && r.Y <= prevY {
			t.Fatalf("channel %q expected stacked vertically below prevY=%v, got %+v", chLbl, prevY, r)
		}
		prevY = r.Y
	}

	// 2. Focusing search box opens 大家都在搜 popover, and 换一换 rotates to page 2.
	p := env.a.activePlugin()
	p.feed.wantSearchFocus = true
	env.wait(t, "hot search popover opened on search focus", func() bool {
		return env.tt.HasText("大家都在搜") && env.tt.HasText("热搜话题第1条")
	})
	if err := env.tt.Click("换一换"); err != nil {
		t.Fatalf("click 换一换: %v", err)
	}
	env.wait(t, "hot search rotated", func() bool {
		return env.tt.HasText("热搜话题第11条") && !env.tt.HasText("热搜话题第1条")
	})
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()

	// 3. Clicking 评论 16 opens comments panel (docked 3rd col on 1400px), Esc closes it.
	if err := env.tt.Click("评论 16"); err != nil {
		t.Fatalf("click comments: %v", err)
	}
	env.wait(t, "comments pane loaded", func() bool {
		return env.tt.HasText("这条回答写得太透彻了！") && env.tt.HasText("深表赞同")
	})
	env.tt.Key(0, ui.KeyEscape)
	env.wait(t, "Esc closes comments pane", func() bool {
		return !p.feed.commentsOpen && !env.tt.HasText("这条回答写得太透彻了！")
	})

	// 4. Clicking 赞同 562 updates vote optimistically.
	if err := env.tt.Click("赞同 562"); err != nil {
		t.Fatalf("click upvote: %v", err)
	}
	env.wait(t, "upvote optimistic", func() bool {
		return env.tt.HasText("已赞同 563")
	})

	// 5. Focus mode (F) hides left list; Esc restores it.
	env.tt.Key(0, ui.KeyF)
	env.wait(t, "focus mode hides left list", func() bool {
		return p.feed.focusMode && !env.tt.HasText("知乎推荐视频演示") && env.tt.HasText("这是展开后的完整回答正文第一段。")
	})
	env.tt.Key(0, ui.KeyEscape)
	env.wait(t, "Esc exits focus mode", func() bool {
		return !p.feed.focusMode && env.tt.HasText("知乎推荐视频演示")
	})

	// 6. Narrow width shows single-column list, clicking item enters reading view with 列表 back, Esc returns.
	env.tt.SetSize(800, 800)
	env.wait(t, "narrow shows list only", func() bool {
		return env.tt.HasText("什么样的人适合做销售？") && !env.tt.HasText("这是展开后的完整回答正文第一段。")
	})
	if err := env.tt.Click("什么样的人适合做销售？"); err != nil {
		t.Fatalf("click item in narrow list: %v", err)
	}
	env.wait(t, "narrow entered reading view", func() bool {
		return p.feed.narrowReading && env.tt.HasText("这是展开后的完整回答正文第一段。") && env.tt.HasText("列表")
	})
	env.tt.Key(0, ui.KeyEscape)
	env.wait(t, "Esc returned to narrow list", func() bool {
		return !p.feed.narrowReading && !env.tt.HasText("这是展开后的完整回答正文第一段。")
	})
	env.tt.SetSize(1400, 960)

	// 7. Clicking 热榜 switches to numbered billboard; opening question page works.
	if err := env.tt.Click("热榜"); err != nil {
		t.Fatalf("click 热榜: %v", err)
	}
	env.wait(t, "hot billboard loaded", func() bool {
		return env.tt.HasText("知乎热榜第一名问题") && env.tt.HasText("4813 万热度 · 381 回答")
	})
	env.a.pluginFeedOpenQuestion(p, "question:8801", plugin.CatalogCard{ID: "question:8801", Title: "知乎热榜第一名问题"})
	env.wait(t, "question page opened", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageFeedQuestion
	})
	env.a.pluginPopFor(p)
	env.tt.Frame()

	// 8. Mixed-content video and gallery cards still route to player and gallery when activated from reading pane.
	if err := env.tt.Click("推荐"); err != nil {
		t.Fatalf("click 推荐: %v", err)
	}
	env.wait(t, "back to recommend", func() bool { return env.tt.HasText("知乎推荐视频演示") })

	env.tt.Key(0, ui.KeyJ)
	env.wait(t, "selected video card via J", func() bool { return env.tt.HasText("短视频简介内容。") && env.tt.HasText("播放视频") })
	if err := env.tt.Click("播放视频"); err != nil {
		t.Fatalf("click video: %v", err)
	}
	env.wait(t, "video player opened", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPagePlayer
	})
	env.a.pluginPopFor(p)
	env.wait(t, "returned from video", func() bool { return env.tt.HasText("知乎图文想法演示") })

	env.tt.Key(0, ui.KeyJ)
	env.wait(t, "selected gallery card via J", func() bool { return env.tt.HasText("查看完整图集") })
	if err := env.tt.Click("查看完整图集"); err != nil {
		t.Fatalf("click gallery: %v", err)
	}
	env.wait(t, "gallery opened", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageGallery
	})
}

func TestZhihuEgoFeedAlignmentsAndWebQRAuthTabs(t *testing.T) {
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_ego") })

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_ego",
		ManifestJSON: []byte(`{
			"id":"zhihu_ego",
			"version":"0.1.0",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"accentColor":"#1772F6",
			"layout":"feed",
			"entry":"plugin.ts",
			"network":{"baseUrl":"https://www.zhihu.com","loginUrl":"https://www.zhihu.com/signin"},
			"capabilities":["home","catalog","detail","search","reader","comments","comment_post","interact","cookie_auth","qr_login"],
			"channels":[
				{"id":"follow","title":"关注","kind":"grid"},
				{"id":"recommend","title":"推荐","kind":"grid"},
				{"id":"hot","title":"热榜","kind":"grid"},
				{"id":"column","title":"专栏","kind":"grid"},
				{"id":"pin","title":"圈子","kind":"grid"},
				{"id":"zvideo","title":"视频","kind":"grid"}
			]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			let signedCookie = "";
			export function authStatus() {
				if (signedCookie) return { signed_in: true, user_id: "u1", nickname: "知乎测试" };
				return { signed_in: true, user_id: "u1", nickname: "知乎测试" };
			}
			export function importCookie(raw: string) { signedCookie = raw; }
			export function qrStart() {
				return { session_id: "s1", qr_url: "https://www.zhihu.com/account/scan/login/s1", expires_in_sec: 180, poll_interval_sec: 1, hint: "打开知乎 App 扫码" };
			}
			export function qrPoll() {
				return { status: "failed", message: "知乎风控拦截了扫码登录（40352）" };
			}
			export function channels() {
				return [
					{ id: "follow", title: "关注", kind: "grid" },
					{ id: "recommend", title: "推荐", kind: "grid" },
					{ id: "hot", title: "热榜", kind: "grid" },
					{ id: "column", title: "专栏", kind: "grid" },
					{ id: "pin", title: "圈子", kind: "grid" },
					{ id: "zvideo", title: "视频", kind: "grid" }
				];
			}
			export function browseCatalog(q: any) {
				const list = q?.filters?.list || "";
				if (list === "hot_search") {
					return { cards: [{ id: "search:AI", title: "AI 热搜", remarks: "500 万", score: "热" }], page: 1, has_more: false };
				}
				if (list === "column:col_phys") {
					return {
						cards: [{
							id: "article:9001",
							work_id: "article:9001",
							title: "专栏里的深度长文",
							content_kind: "article",
							actors: ["物理作者"],
							description: "专栏文章内容摘要。",
							heat_value: 11200,
							score: "8"
						}],
						page: 1,
						has_more: false
					};
				}
				const kind = q?.kind || "recommend";
				if (kind === "follow") {
					return {
						cards: [{
							id: "answer:7001",
							work_id: "question:8801",
							title: "存款 50 万买奶茶问题",
							area: "曾加 回答了问题 · 2 小时前",
							content_kind: "answer",
							actors: ["曾加"],
							directors: ["个人理财专栏作者"],
							description: "很多人在消费决策前会犹豫。",
							heat_value: 6182,
							score: "317"
						}],
						page: 1,
						has_more: false
					};
				}
				if (kind === "column") {
					return {
						cards: [{
							id: "column:col_phys",
							work_id: "column:col_phys",
							title: "物理碎碎念专栏",
							content_kind: "list",
							actors: ["物理作者"],
							remarks: "物理作者 · 44 篇内容 · 193 订阅",
							description: "面向知乎排版的学习笔记"
						}],
						page: 1,
						has_more: false
					};
				}
				if (q?.filters?.list === "question:8801") {
					return {
						cards: [{
							id: "answer:7002",
							work_id: "question:8801",
							title: "哈尔滨病猪事件后续将如何调查？",
							content_kind: "answer",
							actors: ["点评校尉"],
							avatar_url: "https://pic1.zhimg.com/v2-dpxw.jpg",
							description: "问题页回答的摘要。",
							heat_value: 3711,
							score: "12"
						}],
						page: 1,
						has_more: false
					};
				}
				if (kind === "pin") {
					return {
						cards: [{
							id: "pin:6001",
							work_id: "pin:6001",
							title: "圈子重复标题不应单独出现",
							content_kind: "pin",
							actors: ["社保硬核核算"],
							directors: ["有事问彭叔 发布了"],
							description: "补缴 18 万社保的硬核分析正文。",
							heat_value: 214,
							score: "98"
						}],
						page: 1,
						has_more: false
					};
				}
				return {
					cards: [{
						id: "answer:7001",
						work_id: "question:8801",
						title: "你对于维持心理健康有什么极简建议？",
						content_kind: "answer",
						actors: ["南亭"],
						directors: ["只要能看完，就能瘦下来。"],
						description: "沉肩坠肘，嘴角微翘。就这八个字。",
						heat_value: 6182,
						score: "317"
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
						title: "哈尔滨病猪事件后续将如何调查？",
						content_kind: "question",
						genres: ["法律", "健康", "食品"],
						remarks: "436 个回答",
						score: "30"
					},
					description: "这是一段超过一百二十个字的较长问题背景描述，用于验证知乎问题详情页在长文本情况下会折叠并显示显示全部按钮，点击后能够展开完整的背景说明文字内容，确保与真实知乎网页版的问题详情头部体验完全一致。补充更多文字以确保长度超过阈值一百二十字以上。",
					current_episode_count: 1,
					total_episode_count: 436,
					episode_progress_text: "关注者 1,025 · 被浏览 1,754,302"
				};
			}
			export function readChapter(bookId: string, itemId: string) {
				if (bookId === "answer:7002") {
					return { book_id: bookId, item_id: bookId, paragraphs: ["问题页里的完整回答正文。", "第二段接着说完。"], index: 0, total: 1 };
				}
				return {
					book_id: bookId,
					item_id: itemId || "answer:7001",
					title: "南亭 · 6182 赞同",
					paragraphs: ["沉肩坠肘，嘴角微翘。", "发布于 2026-04-01 06:58"],
					index: 0,
					total: 1
				};
			}
			export function comments() {
				return {
					comments: [{ id: "c1", author: "读者甲", text: "非常认同！", time_text: "10:00", like_count: 5 }],
					has_more: false
				};
			}
			export function postComment(inObj: any) { return { id: "c2", author: "知乎测试", text: inObj.text }; }
			export function interact() { return { ok: true }; }
		`)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.tt.SetSize(1400, 960)
	env.a.switchMode(pluginMode("zhihu_ego"))
	t.Cleanup(env.a.pluginsClose)

	// 1. Default 推荐 renders full answer immediately in right pane with author bio, headline, + 关注, timestamp, and 赞同 6182.
	env.wait(t, "recommend answer rendered in split reader", func() bool {
		return env.tt.HasText("你对于维持心理健康有什么极简建议？") &&
			env.tt.HasText("圈子") &&
			env.tt.HasText("赞同 6182") &&
			env.tt.HasText("只要能看完，就能瘦下来。") &&
			env.tt.HasText("+ 关注") &&
			env.tt.HasText("发布于 2026-04-01 06:58")
	})
	clearToasts(env.tt)

	// 2. Clicking 全部回答 › drills left pane into that question's answers; stepping right switches answers; Esc restores recommend list.
	if err := env.tt.Click("全部回答 ›"); err != nil {
		t.Fatalf("click 全部回答 ›: %v", err)
	}
	p := env.a.activePlugin()
	env.wait(t, "question drill-down loaded in left pane", func() bool {
		return p.feed.drill != nil &&
			env.tt.HasText("返回推荐") &&
			env.tt.HasText("点评校尉") &&
			env.tt.HasText("1 / 2")
	})
	env.tt.Key(0, ui.KeyRight)
	env.wait(t, "stepped to second answer in drill-down", func() bool {
		return env.tt.HasText("问题页里的完整回答正文。") && env.tt.HasText("2 / 2")
	})
	// A drag from the first paragraph into the second selects across them.
	dragSelect(t, env.tt, "问题页里的完整回答正文。", "第二段接着说完。")
	if got := env.tt.Clipboard(); !strings.Contains(got, "回答正文。\n第二段") {
		t.Fatalf("drag across answer paragraphs copied %q, want text of both", got)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.wait(t, "Esc exited drill-down back to recommend", func() bool {
		return p.feed.drill == nil && !env.tt.HasText("返回推荐")
	})

	// 3. Clicking 评论 317 opens comments panel with composer and comments.
	if err := env.tt.Click("评论 317"); err != nil {
		t.Fatalf("click comments: %v", err)
	}
	env.wait(t, "comments pane open", func() bool {
		return p.feed.commentsOpen && env.tt.HasText("非常认同！") && env.tt.HasText("发布")
	})
	p.feed.commentsOpen = false
	env.tt.Frame()

	// 4. 关注 tab displays action verb header (card.Area).
	if err := env.tt.Click("关注"); err != nil {
		t.Fatalf("click 关注: %v", err)
	}
	env.wait(t, "follow verb header", func() bool {
		return env.tt.HasText("曾加 回答了问题 · 2 小时前") && env.tt.HasText("存款 50 万买奶茶问题")
	})

	// 5. 圈子 tab renders author-first content without duplicating pin title in reading pane.
	if err := env.tt.Click("圈子"); err != nil {
		t.Fatalf("click 圈子: %v", err)
	}
	env.wait(t, "pin author-first card", func() bool {
		return env.tt.HasText("社保硬核核算") && env.tt.HasText("补缴 18 万社保的硬核分析正文。")
	})

	// 6. 专栏 tab drill-down opens column's articles in split view and formats >=10000 as 1.1 万.
	if err := env.tt.Click("专栏"); err != nil {
		t.Fatalf("click 专栏: %v", err)
	}
	env.wait(t, "column list loaded", func() bool {
		return env.tt.HasText("物理碎碎念专栏") && env.tt.HasText("进入专栏 ›")
	})
	if err := env.tt.Click("进入专栏 ›"); err != nil {
		t.Fatalf("click 进入专栏: %v", err)
	}
	env.wait(t, "column articles loaded", func() bool {
		return env.tt.HasText("专栏里的深度长文") && env.tt.HasText("赞同 1.1 万")
	})

	// 7. Question Page renders Topic Pills, stats, expandable background, and full answer body immediately.
	env.a.pluginPopFor(p)
	env.a.pluginFeedOpenQuestion(p, "question:8801", plugin.CatalogCard{ID: "question:8801", Title: "哈尔滨病猪事件后续将如何调查？"})
	env.wait(t, "question split view loaded", func() bool {
		return env.tt.HasText("法律") &&
			env.tt.HasText("健康") &&
			env.tt.HasText("1,025 人关注") &&
			env.tt.HasText("1,754,302 浏览") &&
			env.tt.HasText("展开问题背景 ∨") &&
			env.tt.HasText("点评校尉") &&
			env.tt.HasText("问题页里的完整回答正文。")
	})
	if err := env.tt.Click("评论 12"); err != nil {
		t.Fatalf("click question answer comments: %v", err)
	}
	env.wait(t, "question answer comments shown", func() bool { return env.tt.HasText("非常认同！") })
	p.feed.commentsOpen = false
	env.tt.Frame()

	// 8. Embedded 网页扫码 auth tabs: LayoutFeed shows only 网页扫码 + 导入 Cookie (omitting raw-HTTP 扫码登录),
	// non-feed plugins still allow all 3 modes, zhihu warms up via /explore, and logout preserves device-trust cookies.
	origAvail, origHasWin := pluginWebViewAvailableFn, pluginHasWindowFn
	t.Cleanup(func() {
		pluginWebViewAvailableFn = origAvail
		pluginHasWindowFn = origHasWin
	})
	pluginWebViewAvailableFn = func() bool { return true }
	pluginHasWindowFn = func(*app) bool { return true }

	if !pluginWebQRPreferredOnly(p, true) {
		t.Fatal("pluginWebQRPreferredOnly must be true for LayoutFeed when canWeb is true")
	}
	if pluginWebQRPreferredOnly(p, false) {
		t.Fatal("pluginWebQRPreferredOnly must be false when canWeb is false")
	}
	if pluginWebQRPreferredOnly(&pluginApp{id: "xhs", manifest: plugin.Manifest{ID: "xhs"}}, true) {
		t.Fatal("pluginWebQRPreferredOnly must be false for non-LayoutFeed plugins")
	}
	if got := pluginWebQRWarmupURL("zhihu", "zhihu.com", "https://www.zhihu.com/signin"); got != "https://www.zhihu.com/explore" {
		t.Fatalf("pluginWebQRWarmupURL(zhihu) = %q, want https://www.zhihu.com/explore", got)
	}
	if got := pluginWebQRWarmupURL("other", "example.com", "https://example.com/signin"); got != "" {
		t.Fatalf("pluginWebQRWarmupURL(other) = %q, want empty", got)
	}
	for _, preserve := range []string{"d_c0", "_zap", "_xsrf", "CAPTCHACV", "__zse_ck", "KLBRSID"} {
		if pluginShouldClearWebQRCookie("zhihu", "zhihu.com", mygo.Cookie{Name: preserve, Domain: ".zhihu.com"}) {
			t.Fatalf("zhihu logout must preserve device-trust cookie %q", preserve)
		}
	}
	for _, drop := range []string{"z_c0", "q_c1", "unlock_ticket", "gt_captcha_session"} {
		if !pluginShouldClearWebQRCookie("zhihu", "zhihu.com", mygo.Cookie{Name: drop, Domain: ".zhihu.com"}) {
			t.Fatalf("zhihu logout must clear auth cookie %q", drop)
		}
	}
	if !pluginShouldClearWebQRCookie("other", "example.com", mygo.Cookie{Name: "sid", Domain: ".example.com"}) {
		t.Fatal("non-zhihu logout should clear matching domain cookies")
	}

	p.authInfo = plugin.AuthInfo{}
	env.a.pluginOpenAuth(p)
	env.wait(t, "LayoutFeed auth tabs omit raw-HTTP 扫码登录 and default to 网页扫码", func() bool {
		return p.authByWeb && !env.tt.HasText("扫码登录") && env.tt.HasText("网页扫码") && env.tt.HasText("导入 Cookie")
	})

	// Switching to 导入 Cookie and back to 网页扫码 works cleanly.
	if err := env.tt.Click("导入 Cookie"); err != nil {
		t.Fatalf("click 导入 Cookie: %v", err)
	}
	env.wait(t, "switched to cookie tab", func() bool {
		return p.authByCookie && !p.authByWeb
	})
	if err := env.tt.Click("网页扫码"); err != nil {
		t.Fatalf("click 网页扫码: %v", err)
	}
	env.wait(t, "switched back to web QR tab", func() bool {
		return p.authByWeb && !p.authByCookie
	})
	p.authOpen = false
	env.tt.Frame()

	// Verify cookie filtering and zhihu.com z_c0 gating.
	now := time.Now()
	cookies := []mygo.Cookie{
		{Name: "d_c0", Value: "dc0_val", Domain: ".zhihu.com", Expires: now.Add(time.Hour)},
		{Name: "expired_ck", Value: "old", Domain: ".zhihu.com", Expires: now.Add(-time.Hour)},
		{Name: "other", Value: "x", Domain: ".example.com", Expires: now.Add(time.Hour)},
	}
	cStr, vals := pluginExtractWebCookies(cookies, "zhihu.com", now)
	if strings.Contains(cStr, "expired_ck") || strings.Contains(cStr, "other") || !strings.Contains(cStr, "d_c0=dc0_val") {
		t.Fatalf("pluginExtractWebCookies filtered wrong: %q", cStr)
	}
	if _, ready := pluginWebCookiesReady("zhihu", "zhihu.com", cStr, "", true, vals); ready {
		t.Fatal("zhihu should not be ready without z_c0")
	}
	cookies = append(cookies, mygo.Cookie{Name: "z_c0", Value: "zc0_ok", Domain: "zhihu.com", Expires: now.Add(time.Hour)})
	cStr2, vals2 := pluginExtractWebCookies(cookies, "zhihu.com", now)
	if sig, ready := pluginWebCookiesReady("zhihu", "zhihu.com", cStr2, "", true, vals2); !ready || sig != "zc0_ok" {
		t.Fatalf("zhihu should be ready with z_c0: ready=%v sig=%q", ready, sig)
	}
	if _, ready := pluginWebCookiesReady("other", "example.com", "a=1", "a=1", true, map[string]string{"a": "1"}); ready {
		t.Fatal("generic plugin should wait for cookie change after initial load")
	}
	if _, ready := pluginWebCookiesReady("other", "example.com", "a=1; sid=2", "a=1", true, map[string]string{"a": "1", "sid": "2"}); !ready {
		t.Fatal("generic plugin should become ready when cookies change")
	}

	// Verify cookie watcher goroutine imports cookie and signs in cleanly.
	origRead := pluginReadWebCookiesFn
	t.Cleanup(func() { pluginReadWebCookiesFn = origRead })
	pluginReadWebCookiesFn = func(*mygo.Session, []string, string) ([]mygo.Cookie, error) {
		return cookies, nil
	}
	p.authInfo = plugin.AuthInfo{}
	p.authOpen = true
	p.authByWeb = true
	wctx, wcancel := context.WithCancel(context.Background())
	defer wcancel()
	p.qr.webCancel = wcancel
	gen := p.qr.webGen
	env.a.pluginStartWebCookieWatcher(wctx, p, nil, gen, func() bool {
		return wctx.Err() == nil && env.a.pluginAlive(p) && p.qr.webGen == gen && p.authOpen && p.authByWeb
	}, func(fn func()) {
		env.a.post(func() {
			if wctx.Err() == nil && env.a.pluginAlive(p) && p.qr.webGen == gen && p.authOpen && p.authByWeb {
				fn()
			}
		})
	})
	env.wait(t, "cookie watcher signed in", func() bool {
		return !p.authOpen
	})
}

func TestZhihuUXPolishWordmarkEmojisReplyCollapseAnd125Scale(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_ux") })

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_ux",
		ManifestJSON: []byte(`{
			"id":"zhihu_ux",
			"version":"0.1.0",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"accentColor":"#1772F6",
			"layout":"feed",
			"entry":"plugin.ts",
			"capabilities":["home","catalog","detail","search","reader","comments","comment_post","interact","cookie_auth"],
			"channels":[
				{"id":"follow","title":"关注","kind":"grid"},
				{"id":"recommend","title":"推荐","kind":"grid"},
				{"id":"hot","title":"热榜","kind":"grid"}
			]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			export function authStatus() {
				return { signed_in: true, user_id: "u1", nickname: "知乎测试员" };
			}
			export function channels() {
				return [
					{ id: "follow", title: "关注", kind: "grid" },
					{ id: "recommend", title: "推荐", kind: "grid" },
					{ id: "hot", title: "热榜", kind: "grid" }
				];
			}
			export function emojis() {
				return {
					"[飙泪笑]": "https://pic4.zhimg.com/v2-3bb879be3497db9051c1953cdf98def6.png",
					"[doge]": "https://pic4.zhimg.com/v2-501ff2e1fb7cf3f9326ec5348dc8d84f.png"
				};
			}
			export function browseCatalog(q: any) {
				if (q?.filters?.list === "hot_search") {
					return { cards: [{ id: "search:Go", title: "Go 热搜", remarks: "320 万", score: "热" }], page: 1, has_more: false };
				}
				return {
					cards: [{
						id: "answer:9001",
						work_id: "question:9001",
						title: "测试 125% 缩放与表情评论卡片",
						content_kind: "answer",
						actors: ["测试答主"],
						description: "正文摘要带表情[飙泪笑]",
						heat_value: 100,
						score: "12"
					}],
					page: 1,
					has_more: false
				};
			}
			export function comments(workId: string, cursor: string, rootId: string, replyCursor: string) {
				if (rootId) {
					return {
						comments: [],
						root_id: rootId,
						replies: [
							{ id: "rep1", author: "子回复一", reply_to: "评论甲", text: "展开后的子回复[doge]", time_text: "10:31" },
							{ id: "rep2", author: "子回复二", reply_to: "子回复一", text: "第二条展开回复", time_text: "10:32" }
						],
						reply_cursor: "next_rep",
						reply_has_more: true
					};
				}
				return {
					comments: [{
						id: "cm_root",
						author: "评论甲",
						text: "评论正文里也有表情[飙泪笑]",
						time_text: "10:30",
						like_count: 8,
						reply_count: 5,
						reply_has_more: true,
						replies: [{ id: "pre1", author: "预览回复", text: "初始预览回复" }]
					}],
					has_more: false
				};
			}
			export function postComment(inObj: any) {
				return { id: "cm_new", author: "知乎测试员", text: inObj.text, time_text: "刚刚" };
			}
		`)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.tt.SetSize(1600, 1000)
	env.a.switchMode(pluginMode("zhihu_ux"))
	t.Cleanup(env.a.pluginsClose)

	p := env.a.activePlugin()
	env.wait(t, "zhihu feed + emojis loaded", func() bool {
		return env.tt.HasText("测试 125% 缩放与表情评论卡片") &&
			p.wf.emojis["[飙泪笑]"] != "" &&
			p.feed.hotSearchLoaded
	})
	clearToasts(env.tt)

	// 1. Top bar must NOT render a duplicate "知乎" wordmark button beside brandSwitcher ("MyZhihu").
	if _, dup := env.tt.Find("知乎"); dup {
		t.Fatalf("duplicate 知乎 wordmark button still present in top bar; texts=%q", env.tt.Texts())
	}

	// 2. Default split-reader scale is 100%, and top bar scale toggle steps 100% -> 110% and persists.
	if p.uiScalePct() != 100 || !env.tt.HasText("100%") {
		t.Fatalf("default feed scale = %d%%, want 100%%", p.uiScalePct())
	}
	if err := env.tt.Click("100%"); err != nil {
		t.Fatalf("click top bar 100%% pill: %v", err)
	}
	env.wait(t, "scale stepped to 110%", func() bool {
		return p.uiScalePct() == 110 && env.tt.HasText("110%")
	})
	if raw, err := os.ReadFile(env.a.pluginUIPrefsPath(p)); err != nil || !strings.Contains(string(raw), `"scalePct":110`) {
		t.Fatalf("feed scale not saved: %q, %v", raw, err)
	}
	env.a.setPluginUIScalePct(p, 100)
	env.tt.Frame()

	// 3. Comments drawer renders emojis() and offers emoji picker popover.
	if err := env.tt.Click("评论 12"); err != nil {
		t.Fatalf("click comments: %v", err)
	}
	env.wait(t, "comments pane with emoji loaded", func() bool {
		return env.tt.HasText("评论正文里也有表情[飙泪笑]") && env.tt.HasText("展开 5 条回复") && env.tt.HasText("选择表情")
	})
	if err := env.tt.Click("选择表情"); err != nil {
		t.Fatalf("click 选择表情: %v", err)
	}
	env.wait(t, "emoji picker opened", func() bool {
		return env.tt.HasText("[飙泪笑]")
	})
	if err := env.tt.Click("[飙泪笑]"); err != nil {
		t.Fatalf("click emoji [飙泪笑]: %v", err)
	}
	cb := p.feed.comments["answer:9001"]
	if cb == nil || cb.cm == nil || !strings.Contains(cb.cm.draft, "[飙泪笑]") {
		t.Fatalf("clicking emoji did not append to draft: %+v", cb)
	}
	cb.cm.emojiOpen = false
	env.tt.Frame()

	// 4. Expanding replies shows BOTH 继续展开回复 and 收起回复 ∧; clicking 收起回复 ∧ collapses replies back.
	if err := env.tt.Click("展开 5 条回复"); err != nil {
		t.Fatalf("click 展开 5 条回复: %v", err)
	}
	env.wait(t, "expanded replies show both 继续展开回复 and 收起回复 ∧", func() bool {
		return env.tt.HasText("展开后的子回复[doge]") &&
			env.tt.HasText("继续展开回复") &&
			env.tt.HasText("收起回复 ∧")
	})
	if err := env.tt.Click("收起回复 ∧"); err != nil {
		t.Fatalf("click 收起回复 ∧: %v", err)
	}
	env.wait(t, "replies collapsed back", func() bool {
		return !env.tt.HasText("展开后的子回复[doge]") &&
			!env.tt.HasText("收起回复 ∧") &&
			env.tt.HasText("展开 5 条回复")
	})
}

func TestZhihuInlineTailAndWebAlignedComments(t *testing.T) {
	t.Parallel()
	// 1. Unit check feedTruncateInlinePreview: collapses whitespace, strips trailing
	// ellipses, and never splits inside bracketed emoji tokens like [飙泪笑].
	longWithEmoji := strings.Repeat("凡人修仙传灵界篇剧情细节", 4) + "[飙泪笑]" + strings.Repeat("后续文字", 15) + "..."
	gotTrunc := feedTruncateInlinePreview(longWithEmoji, 520, 18.5, 2)
	if !strings.HasSuffix(gotTrunc, "… ") {
		t.Fatalf("feedTruncateInlinePreview missing trailing ellipsis+space: %q", gotTrunc)
	}
	if strings.Contains(gotTrunc, "……") || strings.Contains(gotTrunc, "...…") {
		t.Fatalf("feedTruncateInlinePreview duplicated ellipses: %q", gotTrunc)
	}
	if strings.Count(gotTrunc, "[") != strings.Count(gotTrunc, "]") {
		t.Fatalf("feedTruncateInlinePreview split inside emoji token: %q", gotTrunc)
	}

	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_align") })

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_align",
		ManifestJSON: []byte(`{
			"id":"zhihu_align",
			"version":"0.1.0",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"accentColor":"#1772F6",
			"layout":"feed",
			"entry":"plugin.ts",
			"capabilities":["home","catalog","detail","search","reader","comments","comment_post","interact","cookie_auth"],
			"channels":[
				{"id":"recommend","title":"推荐","kind":"grid"}
			]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			export const calls: string[] = [];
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
						id: "answer:7701",
						work_id: "question:7701",
						title: "你知道心脏骤停时的“黄金四分钟”吗？",
						content_kind: "answer",
						actors: ["pocky小七"],
						description: "这两年，关于猝死的报道似乎多了起来，有人在运动过程中突然倒地，也有人长期连轴工作之后突发意外，最终都没能救回来。最让人难以接受的是，其实只要现场有人懂基础急救就能改变结局。",
						heat_value: 164,
						score: "27"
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
						title: "你知道心脏骤停时的“黄金四分钟”吗？",
						content_kind: "question",
						remarks: "27 个回答"
					},
					description: "这是一段超过九十个字的详细问题背景描述，用来验证知乎问题详情页的长问题描述会通过内联尾部显示全部链接进行两行截断，点击显示全部之后可以完整展开全部背景说明文字并出现收起按钮，并且不会影响下方回答与评论区的正常排版展示效果。",
					total_episode_count: 1
				};
			}
			export function allEpisodes() {
				return [{ id: "answer:7701", number: 1, title: "pocky小七 · 164 赞同", token: "answer:7701" }];
			}
			export function readChapter(bookId: string, itemId: string) {
				return {
					book_id: bookId,
					item_id: itemId || "answer:7701",
					title: "pocky小七 · 164 赞同",
					paragraphs: ["这是展开后的完整正文第一段。"],
					index: 0,
					total: 1
				};
			}
			export function comments(workId: string, cursor: string, rootId: string, replyCursor: string) {
				if (rootId) {
					return {
						comments: [],
						root_id: rootId,
						replies: [
							{
								id: "rep_child_1",
								author: "急诊医生",
								reply_to: "pocky小七",
								is_author: false,
								text: "非常实用，建议人人都学一遍心肺复苏和AED使用方法。",
								time_text: "12-17",
								location: "上海",
								like_count: 4
							}
						],
						reply_has_more: false
					};
				}
				if (cursor === "order:ts" || cursor.startsWith("order:ts:")) {
					return {
						comments: [{
							id: "cm_latest",
							author: "最新评论者",
							text: "按最新排序返回的第一条评论正文",
							time_text: "刚刚",
							location: "北京",
							like_count: 1
						}],
						cursor: "order:ts:p2",
						has_more: false
					};
				}
				return {
					comments: [{
						id: "cm_top",
						author: "pocky小七",
						is_author: true,
						pinned: true,
						text: "CPR和AED的学习并不难，稍微了解一下就能上手。",
						time_text: "12-16",
						location: "山东",
						like_count: 3,
						reply_count: 2,
						reply_has_more: true,
						replies: [{
							id: "pre_rep_1",
							author: "本人已过保",
							reply_to: "pocky小七",
							text: "说到心跳呼吸骤停经验，我可以分享一下。",
							time_text: "12-16",
							location: "广东",
							like_count: 2
						}]
					}],
					has_more: false
				};
			}
			export function postComment(inObj: any) {
				return { id: "cm_new", author: "知乎测试员", text: inObj.text, time_text: "刚刚" };
			}
			export function interact(workId: string, action: string, on: boolean) {
				calls.push(workId + "|" + action + "|" + String(on));
				return { ok: true };
			}
		`)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.tt.SetSize(1600, 1000)
	env.a.switchMode(pluginMode("zhihu_align"))
	t.Cleanup(env.a.pluginsClose)

	// 2. Right pane immediately displays full body without clicking 阅读全文 ∨.
	env.wait(t, "split reader displays full body", func() bool {
		return env.tt.HasText("你知道心脏骤停时的“黄金四分钟”吗？") && env.tt.HasText("这是展开后的完整正文第一段。")
	})
	clearToasts(env.tt)

	// 3. Open comments pane: verify header, [ 默认 | 最新 ], 作者 pill, 作者置顶, and comment like.
	if err := env.tt.Click("评论 27"); err != nil {
		t.Fatalf("click 评论 27: %v", err)
	}
	env.wait(t, "aligned comments loaded", func() bool {
		return env.tt.HasText("27 条评论") &&
			env.tt.HasText("默认") &&
			env.tt.HasText("最新") &&
			env.tt.HasText("作者") &&
			env.tt.HasText("作者置顶") &&
			env.tt.HasText("CPR和AED的学习并不难，稍微了解一下就能上手。") &&
			env.tt.HasText("说到心跳呼吸骤停经验，我可以分享一下。")
	})

	// Click comment like ("3") -> optimistically increments to "4".
	if err := env.tt.Click("3"); err != nil {
		t.Fatalf("click comment like: %v", err)
	}
	env.wait(t, "comment like incremented", func() bool {
		return env.tt.HasText("4")
	})

	// Expand child replies and collapse back with 收起回复 ∧.
	if err := env.tt.Click("展开 2 条回复"); err != nil {
		t.Fatalf("click 展开 2 条回复: %v", err)
	}
	env.wait(t, "child replies expanded", func() bool {
		return env.tt.HasText("非常实用，建议人人都学一遍心肺复苏和AED使用方法。") && env.tt.HasText("收起回复 ∧")
	})
	if err := env.tt.Click("收起回复 ∧"); err != nil {
		t.Fatalf("click 收起回复 ∧: %v", err)
	}
	env.wait(t, "child replies collapsed", func() bool {
		return !env.tt.HasText("非常实用，建议人人都学一遍心肺复苏和AED使用方法。") && env.tt.HasText("展开 2 条回复")
	})

	// Switch sort to 最新 -> fetches order:ts comments; switch back to 默认 -> restores score comments.
	if err := env.tt.Click("最新"); err != nil {
		t.Fatalf("click 最新: %v", err)
	}
	env.wait(t, "latest comments loaded", func() bool {
		return env.tt.HasText("按最新排序返回的第一条评论正文") && !env.tt.HasText("CPR和AED的学习并不难，稍微了解一下就能上手。")
	})
	if err := env.tt.Click("默认"); err != nil {
		t.Fatalf("click 默认: %v", err)
	}
	env.wait(t, "default comments restored", func() bool {
		return env.tt.HasText("CPR和AED的学习并不难，稍微了解一下就能上手。")
	})

	// 4. Question Detail Page expandable background description ("展开问题背景 ∨") expands cleanly.
	p := env.a.activePlugin()
	p.feed.commentsOpen = false
	env.a.pluginFeedOpenQuestion(p, "question:7701", plugin.CatalogCard{ID: "question:7701", Title: "你知道心脏骤停时的“黄金四分钟”吗？"})
	env.wait(t, "question background toggle visible", func() bool {
		return env.tt.HasText("展开问题背景 ∨")
	})
	if err := env.tt.Click("展开问题背景 ∨"); err != nil {
		t.Fatalf("click 展开问题背景 ∨: %v", err)
	}
	env.wait(t, "question description expanded", func() bool {
		return env.tt.HasText("收起问题背景 ∧") && env.tt.HasText("不会影响下方回答与评论区的正常排版展示效果。")
	})
}

// dragSelect drags from the start of the text from to the end of the text to
// and copies the selection.
func dragSelect(t *testing.T, tt *ui.Tester, from, to string) {
	t.Helper()
	a, okA := tt.Find(from)
	b, okB := tt.Find(to)
	if !okA || !okB {
		t.Fatalf("dragSelect: %q found=%v, %q found=%v", from, okA, to, okB)
	}
	tt.Press(a.X+2, a.Y+a.H/2)
	tt.Move(b.X+b.W-2, b.Y+b.H/2)
	tt.Release(b.X+b.W-2, b.Y+b.H/2)
	tt.Key(ui.Cmd, ui.KeyC)
}

func TestZhihuClickToViewImagesAcrossAllCategories(t *testing.T) {
	t.Parallel()
	var pngBuf bytes.Buffer
	im := image.NewNRGBA(image.Rect(0, 0, 24, 18))
	im.Set(0, 0, color.NRGBA{R: 23, G: 114, B: 246, A: 255})
	if err := png.Encode(&pngBuf, im); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	pngBytes := pngBuf.Bytes()
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	t.Cleanup(imgSrv.Close)

	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_pics") })

	script := fmt.Sprintf(`
		const IMG = %q;
		export function authStatus() {
			return { signed_in: true, user_id: "u1", nickname: "知乎读者" };
		}
		export function channels() {
			return [
				{ id: "recommend", title: "推荐", kind: "grid" },
				{ id: "hot", title: "热榜", kind: "grid" },
				{ id: "pin", title: "圈子", kind: "grid" }
			];
		}
		export function browseCatalog(q: any) {
			const list = q?.filters?.list || "";
			if (list === "hot_search") {
				return { cards: [], page: 1, has_more: false };
			}
			if (list === "question:9901") {
				return {
					cards: [{
						id: "answer:8101",
						work_id: "question:9901",
						title: "带背景配图的热榜问题",
						content_kind: "answer",
						actors: ["答主甲"],
						description: "回答摘要。",
						heat_value: 256,
						score: "4"
					}],
					page: 1,
					has_more: false
				};
			}
			const kind = q?.kind || "recommend";
			if (kind === "hot") {
				return {
					cards: [{
						id: "question:9901",
						work_id: "question:9901",
						title: "带背景配图的热榜问题",
						content_kind: "question",
						remarks: "2000 万热度 · 12 回答",
						score: "12"
					}],
					page: 1,
					has_more: false
				};
			}
			if (kind === "pin") {
				return {
					cards: [{
						id: "pin:8301",
						work_id: "pin:8301",
						title: "三图圈子想法",
						content_kind: "gallery",
						actors: ["圈子答主"],
						description: "圈子三张实拍配图。",
						poster_url: IMG + "/pin1.png",
						media: [
							{ url: IMG + "/pin1.png", width: 800, height: 600 },
							{ url: IMG + "/pin2.png", width: 800, height: 600 },
							{ url: IMG + "/pin3.png", width: 800, height: 600 }
						],
						heat_value: 45,
						score: "3"
					}],
					page: 1,
					has_more: false
				};
			}
			return {
				cards: [
					{
						id: "answer:8101",
						work_id: "question:9901",
						title: "回答正文双图预览测试",
						content_kind: "answer",
						actors: ["答主甲"],
						description: "回答摘要。",
						heat_value: 256,
						score: "4"
					},
					{
						id: "article:8201",
						work_id: "article:8201",
						title: "专栏封面与配图预览测试",
						content_kind: "article",
						actors: ["专栏作者"],
						description: "专栏摘要。",
						heat_value: 128,
						score: "2"
					}
				],
				page: 1,
				has_more: false
			};
		}
		export function detail(id: string) {
			if (id === "article:8201") {
				return {
					card: { id, work_id: id, title: "专栏封面与配图预览测试", author: "专栏作者", content_kind: "article" },
					description: "专栏正文段落。",
					total_episode_count: 1
				};
			}
			if (id === "pin:8301") {
				return {
					card: { id, title: "三图圈子想法", content_kind: "gallery" },
					description: "圈子三张实拍配图。",
					images: [
						{ url: IMG + "/pin1.png", width: 800, height: 600 },
						{ url: IMG + "/pin2.png", width: 800, height: 600 },
						{ url: IMG + "/pin3.png", width: 800, height: 600 }
					]
				};
			}
			return {
				card: {
					id,
					work_id: id,
					title: "带背景配图的热榜问题",
					content_kind: "question",
					remarks: "12 个回答"
				},
				description: "问题背景补充说明文字。",
				images: [
					{ url: IMG + "/qbg1.png" },
					{ url: IMG + "/qbg2.png" }
				],
				total_episode_count: 12,
				episode_progress_text: "关注者 120 · 被浏览 5,600"
			};
		}
		export function allEpisodes(id: string) {
			return [{ id, number: 1, title: "正文", token: id }];
		}
		export function readChapter(bookId: string) {
			if (bookId === "article:8201") {
				return {
					book_id: bookId,
					item_id: bookId,
					title: "专栏封面与配图预览测试",
					paragraphs: ["", "专栏正文段落。", ""],
					images: [
						{ index: 0, url: IMG + "/art_cover.png", ratio: 0.5 },
						{ index: 2, url: IMG + "/art_fig.png", ratio: 0.6 }
					],
					index: 0,
					total: 1
				};
			}
			return {
				book_id: bookId,
				item_id: "answer:8101",
				title: "答主甲 · 256 赞同",
				paragraphs: ["回答第一段可跨段选择。", "", "回答第二段紧接配图后。", ""],
				images: [
					{ index: 1, url: IMG + "/ans1.png", ratio: 0.56 },
					{ index: 3, url: IMG + "/ans2.png", ratio: 0.56 }
				],
				index: 0,
				total: 1
			};
		}
		export function comments() {
			return {
				comments: [{
					id: "cm_pic_1",
					author: "带图评论者",
					text: "评论附图如下",
					images: [IMG + "/cm1.png", IMG + "/cm2.png"],
					time_text: "刚刚",
					like_count: 6
				}],
				has_more: false
			};
		}
		export function interact() { return { ok: true }; }
	`, imgSrv.URL)

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_pics",
		ManifestJSON: []byte(`{
			"id":"zhihu_pics",
			"version":"0.1.2",
			"name":"MyZhihu",
			"label":"知乎",
			"group":"read_listen",
			"accentColor":"#1772F6",
			"layout":"feed",
			"entry":"plugin.ts",
			"capabilities":["home","catalog","detail","search","reader","comments","interact"],
			"channels":[
				{"id":"recommend","title":"推荐","kind":"grid"},
				{"id":"hot","title":"热榜","kind":"grid"},
				{"id":"pin","title":"圈子","kind":"grid"}
			]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(script)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.tt.SetSize(1440, 960)
	env.a.switchMode(pluginMode("zhihu_pics"))
	t.Cleanup(env.a.pluginsClose)
	p := env.a.activePlugin()

	// 1. Answer body images open picViewer inside .Selectable() column, step with KeyRight, close cleanly on Esc, and preserve dragSelect.
	env.wait(t, "answer with images loaded", func() bool {
		return env.tt.HasText("回答第一段可跨段选择。") && env.tt.HasText("回答第二段紧接配图后。")
	})
	clearToasts(env.tt)
	if err := env.tt.Click("查看图片 1/2"); err != nil {
		t.Fatalf("click answer image 1/2: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 2 || env.a.picViewer.idx != 0 || !env.a.picViewer.readable || env.a.picViewer.fullEdge != photoEdge {
		t.Fatalf("answer picViewer state = %+v", env.a.picViewer)
	}
	if !strings.HasSuffix(env.a.picViewer.pics[0].Full(), "/ans1.png") {
		t.Fatalf("answer pic[0] = %q", env.a.picViewer.pics[0].Full())
	}
	env.tt.Key(0, ui.KeyRight)
	env.tt.Frame()
	if env.a.picViewer.idx != 1 || !strings.HasSuffix(env.a.picViewer.pics[1].Full(), "/ans2.png") {
		t.Fatalf("KeyRight did not advance picViewer to ans2.png: idx=%d", env.a.picViewer.idx)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()
	if env.a.picViewer.open {
		t.Fatal("Esc should close picViewer")
	}
	dragSelect(t, env.tt, "回答第一段可跨段选择。", "回答第二段紧接配图后。")
	if got := env.tt.Clipboard(); !strings.Contains(got, "跨段选择。") || !strings.Contains(got, "回答第二段") {
		t.Fatalf("dragSelect across answer with clickable images copied %q", got)
	}

	// 2. Comment images open picViewer at full readable resolution, and Esc closes ONLY picViewer (leaving comments pane open).
	if err := env.tt.Click("评论 4"); err != nil {
		t.Fatalf("click 评论 4: %v", err)
	}
	env.wait(t, "comment with images loaded", func() bool {
		return p.feed.commentsOpen && env.tt.HasText("评论附图如下")
	})
	if err := env.tt.Click("查看评论图片"); err != nil {
		t.Fatalf("click comment image: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 2 || !env.a.picViewer.readable || env.a.picViewer.fullEdge != photoEdge {
		t.Fatalf("comment picViewer state = %+v", env.a.picViewer)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()
	if env.a.picViewer.open || !p.feed.commentsOpen {
		t.Fatalf("Esc should close only picViewer and keep commentsOpen=true: viewer=%v commentsOpen=%v", env.a.picViewer.open, p.feed.commentsOpen)
	}
	p.feed.commentsOpen = false
	env.tt.Frame()

	// 3. Column article cover & inline figure images open picViewer at exact clicked index.
	if err := env.tt.Click("专栏封面与配图预览测试"); err != nil {
		t.Fatalf("select article card: %v", err)
	}
	env.wait(t, "article body loaded", func() bool {
		return env.tt.HasText("专栏正文段落。")
	})
	if err := env.tt.Click("查看图片 2/2"); err != nil {
		t.Fatalf("click article figure 2/2: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 2 || env.a.picViewer.idx != 1 || !strings.HasSuffix(env.a.picViewer.pics[1].Full(), "/art_fig.png") {
		t.Fatalf("article picViewer state = %+v", env.a.picViewer)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()

	// 4. Question background images: both 1-click 查看问题配图 (2) pill AND expanded desc-box thumbnails open picViewer.
	if err := env.tt.Click("热榜"); err != nil {
		t.Fatalf("click 热榜: %v", err)
	}
	env.wait(t, "hot question detail with images loaded", func() bool {
		return env.tt.HasText("展开问题背景 ∨") && env.tt.HasText("查看问题配图 (2)")
	})
	if err := env.tt.Click("查看问题配图 (2)"); err != nil {
		t.Fatalf("click 查看问题配图 (2): %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 2 || !strings.HasSuffix(env.a.picViewer.pics[0].Full(), "/qbg1.png") {
		t.Fatalf("question pill picViewer = %+v", env.a.picViewer)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()

	if err := env.tt.Click("展开问题背景 ∨"); err != nil {
		t.Fatalf("click 展开问题背景 ∨: %v", err)
	}
	env.wait(t, "question background expanded", func() bool {
		return env.tt.HasText("问题背景补充说明文字。")
	})
	if err := env.tt.Click("查看图片 2/2"); err != nil {
		t.Fatalf("click expanded question image 2/2: %v", err)
	}
	if !env.a.picViewer.open || env.a.picViewer.idx != 1 || !strings.HasSuffix(env.a.picViewer.pics[1].Full(), "/qbg2.png") {
		t.Fatalf("expanded question picViewer = idx:%d pics:%+v", env.a.picViewer.idx, env.a.picViewer.pics)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()

	// 5. 圈子 / 想法 multi-image gallery renders inline clickable grid AND stage zoom inside 查看完整图集.
	if err := env.tt.Click("圈子"); err != nil {
		t.Fatalf("click 圈子: %v", err)
	}
	env.wait(t, "pin gallery grid loaded", func() bool {
		return env.tt.HasText("圈子三张实拍配图。") && env.tt.HasText("查看完整图集")
	})
	if err := env.tt.Click("查看图片 3/3"); err != nil {
		t.Fatalf("click pin grid image 3/3: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 3 || env.a.picViewer.idx != 2 || !strings.HasSuffix(env.a.picViewer.pics[2].Full(), "/pin3.png") {
		t.Fatalf("pin grid picViewer = %+v", env.a.picViewer)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()

	if err := env.tt.Click("查看完整图集"); err != nil {
		t.Fatalf("click 查看完整图集: %v", err)
	}
	env.wait(t, "full gallery page loaded", func() bool {
		top := p.top()
		return top != nil && top.kind == pluginPageGallery && len(top.gallery.images) == 3
	})
	if err := env.tt.Click("查看原图"); err != nil {
		t.Fatalf("click 查看原图 inside pluginPageGallery: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 3 {
		t.Fatalf("gallery stage zoom picViewer = %+v", env.a.picViewer)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()
	if env.a.picViewer.open || p.top() == nil || p.top().kind != pluginPageGallery {
		t.Fatalf("first Esc must close picViewer and stay on pluginPageGallery: viewer=%v top=%+v", env.a.picViewer.open, p.top())
	}
	env.a.pluginPopFor(p)
	env.tt.Frame()

	// 6. 翻页阅读 (fqReaderImage) also opens picViewer when clicking an image inside the paged reader.
	if err := env.tt.Click("推荐"); err != nil {
		t.Fatalf("click 推荐: %v", err)
	}
	env.wait(t, "back on recommend", func() bool { return env.tt.HasText("翻页阅读") })
	p.feed.readerScroll.Y = 900
	env.tt.Frame()
	if err := env.tt.Click("翻页阅读"); err != nil {
		t.Fatalf("click 翻页阅读: %v", err)
	}
	env.wait(t, "paged reader opened", func() bool {
		return env.a.pluginHostsReader(p) && env.tt.HasText("查看图片")
	})
	if err := env.tt.Click("查看图片"); err != nil {
		t.Fatalf("click image inside paged reader: %v", err)
	}
	if !env.a.picViewer.open || len(env.a.picViewer.pics) != 2 || !strings.HasSuffix(env.a.picViewer.pics[0].Full(), "/art_cover.png") {
		t.Fatalf("paged reader picViewer = %+v", env.a.picViewer)
	}
	env.tt.Key(0, ui.KeyEscape)
	env.tt.Frame()
}

func TestZhihuThreeColumnHeaderFooterAlignment(t *testing.T) {
	t.Parallel()
	// Serve an 800x600 PNG to verify left-pane thumbnails decode at thumbEdge (320px), not coverEdge (640px).
	var pngBuf bytes.Buffer
	im := image.NewNRGBA(image.Rect(0, 0, 800, 600))
	im.Set(0, 0, color.NRGBA{R: 23, G: 114, B: 246, A: 255})
	if err := png.Encode(&pngBuf, im); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	pngBytes := pngBuf.Bytes()
	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngBytes)
	}))
	t.Cleanup(imgSrv.Close)

	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_3col") })

	script := fmt.Sprintf(`
		const THUMB = %q + "/row_thumb.png";
		export function authStatus() {
			return { signed_in: true, user_id: "u1", nickname: "对齐测试员" };
		}
		export function channels() {
			return [{ id: "recommend", title: "推荐", kind: "grid" }];
		}
		export function emojis() {
			return { "[赞]": %q + "/emoji.png" };
		}
		export function browseCatalog(q: any) {
			if (q?.filters?.list === "hot_search") {
				return { cards: [], page: 1, has_more: false };
			}
			return {
				cards: [
					{
						id: "answer:3101",
						work_id: "question:3101",
						title: "三栏对齐测试回答标题",
						content_kind: "answer",
						actors: ["测试答主"],
						description: "摘要文字用于三栏布局验证。",
						poster_url: THUMB,
						heat_value: 128,
						score: "8"
					},
					{
						id: "article:3102",
						work_id: "article:3102",
						title: "第二条专栏文章测试",
						content_kind: "article",
						actors: ["专栏作者"],
						description: "文章摘要。",
						heat_value: 42,
						score: "3"
					}
				],
				page: 1,
				has_more: false
			};
		}
		export function readChapter(bookId: string) {
			return {
				book_id: bookId,
				item_id: bookId,
				title: "三栏对齐测试回答标题",
				paragraphs: ["第一段正文内容。", "第二段正文内容。"],
				index: 0,
				total: 1
			};
		}
		export function comments() {
			return {
				comments: [{
					id: "cm_align_1",
					author: "评论读者",
					text: "三栏底栏和顶栏应该像素级对齐。",
					time_text: "刚刚",
					like_count: 5
				}],
				has_more: false
			};
		}
		export function postComment(inObj: any) {
			return { id: "cm_new", author: "对齐测试员", text: inObj.text, time_text: "刚刚" };
		}
		export function interact() { return { ok: true }; }
	`, imgSrv.URL, imgSrv.URL)

	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_3col",
		ManifestJSON: []byte(`{
			"id":"zhihu_3col",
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
		Files: map[string][]byte{"plugin.ts": []byte(script)},
	})
	if err != nil {
		t.Fatalf("applyInstalledBundle: %v", err)
	}

	env.tt.SetSize(1400, 900)
	env.a.switchMode(pluginMode("zhihu_3col"))
	t.Cleanup(env.a.pluginsClose)
	p := env.a.activePlugin()

	env.wait(t, "3-column workspace loaded", func() bool {
		return env.tt.HasText("三栏对齐测试回答标题") && env.tt.HasText("第一段正文内容。")
	})
	clearToasts(env.tt)

	// 1. Left-pane thumbnail decodes at thumbEdge (320px), not coverEdge (640px).
	thumbURL := imgSrv.URL + "/row_thumb.png"
	env.wait(t, "left-pane thumbnail decoded", func() bool {
		return p.img != nil && p.img.m[thumbURL] != nil && p.img.m[thumbURL].bmp != nil
	})
	tw, th := p.img.m[thumbURL].bmp.Size()
	if max(tw, th) > thumbEdge {
		t.Fatalf("left-pane thumbnail decoded at %dx%d, want max edge <= %d (thumbEdge)", tw, th, thumbEdge)
	}

	// 2. Open comments pane (docked 3rd column at 1400x900).
	if err := env.tt.Click("评论 8"); err != nil {
		t.Fatalf("click 评论 8: %v", err)
	}
	env.wait(t, "docked comments pane open", func() bool {
		return p.feed.commentsOpen && env.tt.HasText("三栏底栏和顶栏应该像素级对齐。")
	})

	mustAccess := func(name string) ui.AccessInfo {
		t.Helper()
		info, ok := env.tt.Access(name)
		if !ok {
			t.Fatalf("missing accessible element %q; texts=%q", name, env.tt.Texts())
		}
		return info
	}

	checkAlignment := func(label string) {
		t.Helper()
		h1 := mustAccess("列表顶栏").Bounds
		h2 := mustAccess("阅读顶栏").Bounds
		h3 := mustAccess("评论顶栏").Bounds
		if h1.H != pluginFeedHeaderH || h2.H != pluginFeedHeaderH || h3.H != pluginFeedHeaderH {
			t.Fatalf("%s: header heights = (%v, %v, %v), want all %v", label, h1.H, h2.H, h3.H, pluginFeedHeaderH)
		}
		if h1.Y != h2.Y || h2.Y != h3.Y {
			t.Fatalf("%s: header Y mismatch = (%v, %v, %v)", label, h1.Y, h2.Y, h3.Y)
		}

		f2 := mustAccess("阅读底栏").Bounds
		f3 := mustAccess("评论底栏").Bounds
		if f2.H != pluginFeedFooterH || f3.H != pluginFeedFooterH {
			t.Fatalf("%s: footer heights = (%v, %v), want both %v", label, f2.H, f3.H, pluginFeedFooterH)
		}
		if f2.Y != f3.Y {
			t.Fatalf("%s: footer Y mismatch = (%v, %v)", label, f2.Y, f3.Y)
		}
	}

	checkAlignment("100% scale default")

	// Primary actions sit on the LEFT side of Col 2 bottom bar and vertically centered with Col 3's composer.
	f2 := mustAccess("阅读底栏").Bounds
	voteRect := mustAccess("赞同 128").Bounds
	sendRect := mustAccess("发布").Bounds
	if voteRect.X >= f2.X+f2.W/2 {
		t.Fatalf("vote button expected on left half of bottom bar: vote=%+v bar=%+v", voteRect, f2)
	}
	voteMidY := voteRect.Y + voteRect.H/2
	sendMidY := sendRect.Y + sendRect.H/2
	if d := voteMidY - sendMidY; d < -1 || d > 1 {
		t.Fatalf("vote button midY (%v) and composer send button midY (%v) misaligned", voteMidY, sendMidY)
	}

	// 3. Headers & footers stay aligned even at 120% UI scale.
	env.a.setPluginUIScalePct(p, 120)
	env.tt.Frame()
	checkAlignment("120% scale")
	env.a.setPluginUIScalePct(p, 100)
	env.tt.Frame()

	// 4. Replying (cm.replyTo != "") and postErr banners sit ABOVE the footer hairline so Col 2 & Col 3 footers stay aligned.
	cb := p.feedCommentBox("answer:3101")
	cb.cm.replyTo = "cm_align_1"
	cb.cm.replyName = "评论读者"
	cb.cm.postErr = "测试错误提示"
	env.tt.Frame()
	if !env.tt.HasText("回复 @评论读者") || !env.tt.HasText("测试错误提示") {
		t.Fatalf("expected reply & error banners above composer; texts=%q", env.tt.Texts())
	}
	checkAlignment("reply + postErr active")
	cb.cm.replyTo = ""
	cb.cm.replyName = ""
	cb.cm.postErr = ""
	p.feed.commentsOpen = false
	env.tt.Frame()

	// 5. Focus toggle in reader header switches 专注 <-> 退出专注.
	if err := env.tt.Click("专注"); err != nil {
		t.Fatalf("click 专注: %v", err)
	}
	env.wait(t, "focus mode enabled from reader header", func() bool {
		return p.feed.focusMode && env.tt.HasText("退出专注")
	})
	if err := env.tt.Click("退出专注"); err != nil {
		t.Fatalf("click 退出专注: %v", err)
	}
	env.wait(t, "focus mode disabled from reader header", func() bool {
		return !p.feed.focusMode && env.tt.HasText("专注")
	})

	// 6. Narrow width (760x700) renders cleanly with reader header 返回列表 button and no layout panic/overflow.
	env.tt.SetSize(760, 700)
	env.wait(t, "narrow list rendered", func() bool {
		return env.tt.HasText("三栏对齐测试回答标题") && !env.tt.HasText("第一段正文内容。")
	})
	if err := env.tt.Click("三栏对齐测试回答标题"); err != nil {
		t.Fatalf("click card in narrow mode: %v", err)
	}
	env.wait(t, "narrow reading view with header back button", func() bool {
		return p.feed.narrowReading && env.tt.HasText("返回列表") && env.tt.HasText("第一段正文内容。")
	})
	rdHead := mustAccess("阅读顶栏").Bounds
	if rdHead.H != pluginFeedHeaderH || rdHead.W <= 0 || rdHead.X+rdHead.W > 760 {
		t.Fatalf("narrow reader header bounds invalid: %+v", rdHead)
	}
	backRect, ok := env.tt.Find("返回列表")
	if !ok {
		t.Fatalf("narrow reader header missing 返回列表 text")
	}
	if backRect.Y < rdHead.Y || backRect.Y+backRect.H > rdHead.Y+rdHead.H {
		t.Fatalf("返回列表 (%+v) outside reader header (%+v)", backRect, rdHead)
	}
	env.tt.ClickAt(backRect.X+backRect.W/2, backRect.Y+backRect.H/2)
	env.wait(t, "clicked 返回列表 back to narrow list", func() bool {
		return !p.feed.narrowReading && !env.tt.HasText("第一段正文内容。")
	})
}

// In a question's list of answers a row is who answered and what they say. The
// writer's bio belongs to the open answer, not to every row.
func TestZhihuAnswerRowsShowWriterAndAnswer(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("zhihu_rows") })
	script := `
		const Q = "《凡人修仙传》韩立千方百计找来的庚精，为什么最后成了拖油瓶？";
		const rows: any[] = [
			["元旦快乐1107", "参观过提篮桥的会计，决定以后上班只摸鱼", "当时我看书的时候就很疑惑 韩立的青竹蜂云剑是木属性，本身就不易锋利见长，加上金属性的庚精就更疑惑了，因为金克木，对青竹蜂云剑是负面伤害，所以到了灵界他又重新祭炼了。", 129, 28],
			["sxdlb", "火星飞行家", "在人界，青竹蜂云剑本身威力数值为20，庚精作为强化材料，本身威力加成数值是100，所以这时候掺入了庚精的飞剑威力暴涨。", 514, 34],
			["知乎用户SIreLu", "", "你的装备有两个词条，+100攻击和+10%攻击 人界你只有10攻击的时候，前者是极品词条就是庚金，到了灵界就反过来了。", 278, 8],
			["阿伟", "一任阶前，点滴到天明。", "这一点恰恰说明忘语动脑子了。", 196, 8],
			["头铁的一B", "心中自有万马千军。 中国近代史/当代史/农村社会/打游戏", "很简单呀，玩过肉鸽游戏没？ 有些数值在前期是很离谱的，比如前期攻击一百二百的，有个属性是增加500攻击。", 125, 2]
		];
		const cards = rows.map((r, i) => ({
			id: "answer:" + (i + 1), work_id: "question:9", title: Q, content_kind: "answer",
			actors: [r[0]], directors: r[1] ? [r[1]] : undefined, description: r[2], heat_value: r[3], score: String(r[4])
		}));
		export function authStatus() { return { signed_in: true, user_id: "u1", nickname: "读者" }; }
		export function channels() { return [{ id: "recommend", title: "推荐", kind: "grid" }]; }
		export function browseCatalog(q: any) {
			return { cards: q?.filters?.list === "question:9" ? cards : [cards[0]], page: 1, has_more: false };
		}
		export function detail() { return { card: cards[0] }; }
		export function readChapter(id: string) {
			const c = cards.find((x) => x.id === id) || cards[0];
			return { book_id: id, item_id: id, title: Q, paragraphs: [c.description], index: 0, total: 1 };
		}
	`
	if _, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "zhihu_rows",
		ManifestJSON: []byte(`{
			"id":"zhihu_rows","version":"0.1.0","name":"MyZhihu","label":"知乎","group":"read_listen",
			"accentColor":"#1772F6","layout":"feed","entry":"plugin.ts",
			"capabilities":["home","catalog","detail","reader"],
			"channels":[{"id":"recommend","title":"推荐","kind":"grid"}]
		}`),
		Files: map[string][]byte{"plugin.ts": []byte(script)},
	}); err != nil {
		t.Fatal(err)
	}
	env.tt.SetSize(1400, 900)
	env.a.switchMode(pluginMode("zhihu_rows"))
	t.Cleanup(env.a.pluginsClose)
	p := env.a.activePlugin()
	const question = "《凡人修仙传》韩立千方百计找来的庚精，为什么最后成了拖油瓶？"
	env.wait(t, "推荐 with the question's title", func() bool { return env.tt.HasText(question) })
	ch, _ := p.feedChannel()
	env.a.pluginFeedEnterDrill(p, "question:9", "推荐", p.feedList(ch.ID).items[0])
	env.wait(t, "the question's answers", func() bool { return env.tt.HasText("sxdlb") && env.tt.HasText("返回推荐") })
	clearToasts(env.tt)
	if !env.tt.HasText("在人界，青竹蜂云剑本身威力数值为20") {
		t.Errorf("a row does not show its answer: %q", env.tt.Texts())
	}
	if env.tt.HasText("火星飞行家") {
		t.Error("a row shows its writer's bio")
	}
}
