// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func compileZhihu(t *testing.T, handler http.Handler) (*scriptInstance, string) {
	t.Helper()
	sub, err := fs.Sub(builtinFS, "builtin/zhihu")
	if err != nil {
		t.Fatalf("fs.Sub builtin/zhihu: %v", err)
	}
	m, err := readManifestFromFS(sub, true, "")
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if !m.HasCapability(CapReader) || !m.HasCapability(CapQRLogin) || !m.HasCapability(CapCookieAuth) {
		t.Fatalf("missing required capabilities: %v", m.Capabilities)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cp, err := compilePluginFS(m, sub)
	if err != nil {
		t.Fatalf("compile zhihu plugin: %v", err)
	}
	profileDir := t.TempDir()
	inst, err := newScriptInstance(m, RuntimeConfig{BaseURL: srv.URL, ProfileDir: profileDir}, nil, cp)
	if err != nil {
		t.Fatalf("newScriptInstance: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	return inst, srv.URL
}

func TestZhihuGuestHotListAndFallbackReader(t *testing.T) {
	t.Parallel()
	const bigQID = "2118024555562399668"
	var mu sync.Mutex
	udidCalls := 0
	hotCalls := 0

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/udid":
			udidCalls++
			http.SetCookie(w, &http.Cookie{Name: "d_c0", Value: "guest-dc0|1", Path: "/"})
			_, _ = w.Write([]byte("guest-dc0"))
		case "/api/v3/feed/topstory/hot-list-web":
			hotCalls++
			// Simulate billboard-er rejecting stale guest d_c0 cookies, then succeeding once cleared.
			if r.Header.Get("Cookie") != "" {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":40352,"need_login":true,"message":"异常"}}`))
				return
			}
			var items []string
			for i := range 50 {
				qid := bigQID
				if i > 0 {
					qid = fmt.Sprintf("211802455556239%04d", 9600+i)
				}
				items = append(items, fmt.Sprintf(
					`{"card_id":"Q_%s","feed_specific":{"answer_count":%d},"target":{"title_area":{"text":"热榜问题 #%d"},"excerpt_area":{"text":"热榜摘要内容 %d"},"image_area":{"url":"https://pic1.zhimg.com/v2-hot-%d.jpg"},"metrics_area":{"text":"%d 万热度"},"link":{"url":"https://www.zhihu.com/question/%s"}}}`,
					qid, 100+i, i+1, i+1, i+1, 5000-i*10, qid,
				))
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":[` + strings.Join(items, ",") + `]}`))
		case "/api/v4/questions/" + bigQID, "/api/v4/questions/" + bigQID + "/feeds":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":40352,"need_login":true,"message":"请登录"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()

	// Fast guest auth status without hitting /api/v4/me or /udid.
	auth, err := inst.AuthStatus(ctx)
	if err != nil {
		t.Fatalf("AuthStatus: %v", err)
	}
	if auth.SignedIn || !auth.IsGuest {
		t.Fatalf("guest AuthStatus = %+v", auth)
	}

	// HomeFeed returns 50-item guest hot list with zero /udid calls and intact 19-digit ID.
	feed, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed: %v", err)
	}
	if len(feed.Sections) < 2 || feed.Sections[0].ID != "hot" {
		t.Fatalf("unexpected guest sections: %+v", feed.Sections)
	}
	if got := feed.Sections[0].Cards[0].ID; got != "question:"+bigQID {
		t.Fatalf("19-digit snowflake ID corrupted: got %q, want %q", got, "question:"+bigQID)
	}
	if !feed.HasMore || feed.NextCursor != "hot:25" {
		t.Fatalf("guest pagination = hasMore:%v cursor:%q", feed.HasMore, feed.NextCursor)
	}

	// Browse hot list returns all 50 items cleanly.
	hotPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "hot", Page: 1, Limit: 50})
	if err != nil {
		t.Fatalf("BrowseCatalog(hot): %v", err)
	}
	if len(hotPage.Cards) != 50 {
		t.Fatalf("hotPage len = %d, want 50", len(hotPage.Cards))
	}

	// Guest clicking a hot question opens reader fallback chapter cleanly with summary + login notice.
	det, err := inst.Detail(ctx, "question:"+bigQID)
	if err != nil {
		t.Fatalf("guest Detail: %v", err)
	}
	if det.Card.Title != "热榜问题 #1" || det.Card.ContentKind != "question" {
		t.Fatalf("guest Detail = %+v", det)
	}
	eps, err := inst.AllEpisodes(ctx, "question:"+bigQID)
	if err != nil || len(eps) != 1 {
		t.Fatalf("guest AllEpisodes = %+v, err=%v", eps, err)
	}
	ch, err := inst.ReadChapter(ctx, "question:"+bigQID, "")
	if err != nil {
		t.Fatalf("guest ReadChapter: %v", err)
	}
	joined := strings.Join(ch.Paragraphs, "\n")
	if !strings.Contains(joined, "热榜摘要内容 1") || !strings.Contains(joined, "扫码登录") {
		t.Fatalf("guest chapter missing summary or login prompt: %q", joined)
	}

	// Verify /udid was never called during anonymous home/browse.
	mu.Lock()
	gotUdid := udidCalls
	mu.Unlock()
	if gotUdid != 0 {
		t.Fatalf("anonymous flow called /udid %d times, want 0", gotUdid)
	}

	// Simulate stale guest d_c0 cookie: billboard-er 403 triggers clearCookies + retry once.
	if err := inst.net.sessions.importCookie("d_c0=stale-guest|1", "127.0.0.1", "127.0.0.1"); err != nil {
		t.Fatalf("seed stale d_c0: %v", err)
	}
	inst.net.sessions.data.IsAuthenticated = false
	retryPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "hot", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("stale guest d_c0 retry failed: %v", err)
	}
	if len(retryPage.Cards) != 10 {
		t.Fatalf("retry hot len = %d, want 10", len(retryPage.Cards))
	}
}

func TestZhihuSignedInEndToEndAndCrypto(t *testing.T) {
	t.Parallel()
	const (
		bigQID   = "2118024555562399668"
		bigAID1  = "2117923350311855754"
		bigAID2  = "2117923350311855799"
		bigArtID = "2098007719546451679"
		bigZVid  = "1878927622077133717"
		bigLens  = "1878927620781106668"
		bigPinID = "2111890485878986501"
		bigCmtID = "1164006629912345678"
	)

	var mu sync.Mutex
	var gotQuestionZse93, gotQuestionZse96 string
	var gotCommentEncrypt, gotCommentZse96, gotCommentBody string
	var gotZVideoVoteZse96 string
	var gotAnswerVoteBody string
	var gotCollectCalled, gotFollowCalled bool

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		bodyBytes, _ := io.ReadAll(r.Body)
		bodyStr := string(bodyBytes)

		switch {
		case r.URL.Path == "/api/v4/me":
			_, _ = w.Write([]byte(`{"id":"3943cb34b3ae","url_token":"alice-zh","name":"知乎测试员","avatar_url":"https://pic1.zhimg.com/me.jpg"}`))

		case r.URL.Path == "/api/v3/feed/topstory/hot-lists/total":
			_, _ = fmt.Fprintf(w, `{"data":[{"card_id":"Q_%s","detail_text":"4750 万热度","children":[{"thumbnail":"https://pic1.zhimg.com/q.jpg"}],"target":{"id":%s,"type":"question","title":"雪花 ID 测试问题","excerpt":"问题摘要","answer_count":279}}]}`, bigQID, bigQID)

		case r.URL.Path == "/api/v4/search/hot_search":
			_, _ = w.Write([]byte(`{"hot_search_queries":[{"query":"Go 语言","hot_show":"120 万"}]}`))

		case r.URL.Path == "/api/v3/feed/topstory/recommend":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v3/feed/topstory/recommend?page_number=2"},"data":[{"type":"feed","target":{"id":%s,"type":"answer","voteup_count":321,"comment_count":13,"excerpt_new":"第一条推荐摘要","question":{"id":%s,"title":"雪花 ID 测试问题"},"author":{"id":"u1","url_token":"author-a","name":"答主甲","avatar_url":"https://pic1.zhimg.com/a.jpg"}}},{"type":"feed","target":{"id":%s,"type":"article","title":"专栏长文标题","voteup_count":99,"excerpt":"专栏摘要","image_url":"https://pic1.zhimg.com/art.jpg","author":{"id":"u2","url_token":"author-b","name":"作者乙"}}}]}`, bigAID1, bigQID, bigArtID)

		case r.URL.Path == "/api/v4/questions/"+bigQID:
			gotQuestionZse93 = r.Header.Get("x-zse-93")
			gotQuestionZse96 = r.Header.Get("x-zse-96")
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"question","title":"雪花 ID 测试问题","detail":"<p>详细问题描述</p>","answer_count":2}`, bigQID)

		case r.URL.Path == "/api/v4/questions/"+bigQID+"/feeds":
			htmlContent := `<script>bad()</script><h2>小节标题</h2><p>第一段文字 &amp; 实体&#39;测试&#39;。</p><figure><img src="data:image/svg+xml;utf8,placeholder" data-original="https://pic4.zhimg.com/v2-hd_r.jpg" data-actualsrc="https://pic4.zhimg.com/v2-mid.jpg" data-rawwidth="1080" data-rawheight="540"/><figcaption>高清配图说明</figcaption></figure><blockquote><p>引用一句名言</p></blockquote><a class="video-box" data-lens-id="` + bigLens + `" data-name="嵌入演示视频" data-poster="https://pic1.zhimg.com/vposter.jpg" href="https://www.zhihu.com/video/` + bigLens + `"></a><ul><li>要点一</li></ul>`
			b, _ := json.Marshal(htmlContent)
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"target":{"id":%s,"type":"answer","voteup_count":888,"comment_count":20,"created_time":1797734469,"excerpt":"第一回答摘要","content":%s,"question":{"id":%s,"title":"雪花 ID 测试问题"},"author":{"id":"u1","url_token":"author-a","name":"答主甲","avatar_url":"https://pic1.zhimg.com/a.jpg"}}},{"target":{"id":%s,"type":"answer","voteup_count":120,"comment_count":5,"created_time":1797734500,"excerpt":"第二回答摘要","content":"<p>第二个回答正文。</p>","question":{"id":%s,"title":"雪花 ID 测试问题"},"author":{"id":"u2","url_token":"author-b","name":"答主乙"}}}]}`, bigAID1, string(b), bigQID, bigAID2, bigQID)

		case r.URL.Path == "/api/articles/"+bigArtID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"article","title":"专栏长文标题","title_image":"https://pic1.zhimg.com/cover.jpg","voteup_count":99,"comment_count":8,"created":1797734000,"author":{"id":"u2","url_token":"author-b","name":"作者乙"},"content":"<p>专栏正文第一段。</p><pre><code>fmt.Println(42)</code></pre>"}`, bigArtID)

		case r.URL.Path == "/api/v4/zvideos/"+bigZVid:
			_, _ = fmt.Fprintf(w, `{"id":%s,"title":"什么是资本","image_url":"https://picx.zhimg.com/zv.jpg","voteup_count":66,"comment_count":3,"author":{"id":"u3","url_token":"author-c","name":"视频主"},"video":{"video_id":%s,"duration":356.64,"playlist":{"hd":{"play_url":"https://vdn3.vzuu.com/HD/demo.mp4","format":"mp4"},"fhd":{"play_url":"https://vdn3.vzuu.com/FHD/demo.mp4","format":"mp4"},"sd":{"play_url":"https://vdn3.vzuu.com/SD/demo.mp4","format":"mp4"},"ld":{"play_url":"https://vdn3.vzuu.com/LD/demo.mp4","format":"mp4"}}}}`, bigZVid, bigLens)

		case r.URL.Path == "/api/v4/videos/"+bigLens:
			_, _ = w.Write([]byte(`{"title":"镜头直解视频","playlist":{"FHD":{"play_url":"https://vdn3.vzuu.com/FHD/lens.mp4","format":"mp4"},"LD":{"play_url":"https://vdn3.vzuu.com/LD/lens.mp4","format":"mp4"}}}`))

		case r.URL.Path == "/api/v4/pins/"+bigPinID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"pin","created":1797734100,"like_count":42,"comment_count":6,"repin_count":2,"author":{"id":"u4","url_token":"author-d","name":"想法作者","avatar_url":"https://pic1.zhimg.com/d.jpg"},"content":[{"type":"text","content":"<p>今日随手拍</p>"},{"type":"image","original_url":"https://picx.zhimg.com/pin1_r.png","width":1206,"height":2622},{"type":"image","url":"https://picx.zhimg.com/pin2.png","width":1000,"height":1000}]}`, bigPinID)

		case r.URL.Path == "/api/v4/search_v3":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"type":"ai_zhida","object":{"id":1,"type":"ai_zhida","title":"应过滤的直答"}},{"type":"search_result","highlight":{"title":"<em>Go</em> 语言实战","description":"带 <em>高亮</em> 的简介"},"object":{"id":%s,"type":"article","title":"Go 语言实战","voteup_count":55,"author":{"name":"作者乙","url_token":"author-b"}}}]}`, bigArtID)

		case r.URL.Path == "/api/v4/search/suggest":
			_, _ = w.Write([]byte(`{"suggest":[{"query":"Go 语言"},{"query":"Golang 并发"}]}`))

		case r.URL.Path == "/api/v4/comment_v5/answers/"+bigAID1+"/root_comment":
			_, _ = fmt.Fprintf(w, `{"counts":{"total_counts":2},"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v4/comment_v5/answers/%s/root_comment?limit=10&offset=next_tok_1"},"data":[{"id":%s,"content":"写得真好","created_time":1797734469,"like_count":7,"liked":false,"child_comment_count":1,"comment_tag":[{"type":"ip_info","text":"广东"}],"author":{"id":"c1","url_token":"summer-1","name":"夏天","avatar_url":"https://pic1.zhimg.com/s.jpg"},"child_comments":[{"id":%s,"content":"赞同","created_time":1797734500,"author":{"id":"c2","url_token":"winter-2","name":"冬天"},"reply_to_author":{"name":"夏天"}}]}]}`, bigAID1, bigCmtID, "1164006629912345699")

		case r.URL.Path == "/api/v4/comment_v5/answers/"+bigAID1+"/comment":
			gotCommentEncrypt = r.Header.Get("x-frontend-encrypt")
			gotCommentZse96 = r.Header.Get("x-zse-96")
			gotCommentBody = bodyStr
			_, _ = fmt.Fprintf(w, `{"id":%s,"content":"测试发表评论","created_time":1797735000,"author":{"id":"3943cb34b3ae","url_token":"alice-zh","name":"知乎测试员"}}`, "1164006629999999999")

		case r.URL.Path == "/api/v4/answers/"+bigAID1+"/voters":
			gotAnswerVoteBody = bodyStr
			_, _ = w.Write([]byte(`{"voteup_count":889}`))

		case r.URL.Path == "/api/v4/zvideos/"+bigZVid+"/voters":
			gotZVideoVoteZse96 = r.Header.Get("x-zse-96")
			_, _ = w.Write([]byte(`{"voteup_count":67}`))

		case r.URL.Path == "/api/v4/collections/contents/answer/"+bigAID1:
			gotCollectCalled = true
			_, _ = w.Write([]byte(`{}`))

		case r.URL.Path == "/api/v4/members/author-a/followers":
			gotFollowCalled = true
			_, _ = w.Write([]byte(`{"follower_count":3020}`))

		case r.URL.Path == "/api/v4/members/author-a":
			_, _ = w.Write([]byte(`{"id":"u1","url_token":"author-a","name":"答主甲","avatar_url":"https://pic1.zhimg.com/a.jpg","headline":"系统工程师","follower_count":3019,"following_count":42,"voteup_count":9999,"is_following":true,"ip_info":"IP 属地北京"}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()

	// 1. Cookie import (Copy as cURL) populates zhihu.com so all subdomains share cookies.
	curlCmd := `curl 'https://www.zhihu.com/api/v4/me' -H 'cookie: z_c0="2|1:0|10:17977|4:z_c0|test"; d_c0="ADC_test_dc0|17977"; _xsrf=xsrf_tok'`
	if err := inst.ImportCookie(curlCmd); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}
	for _, subURL := range []string{
		"https://www.zhihu.com/",
		"https://api.zhihu.com/",
		"https://zhuanlan.zhihu.com/",
		"https://lens.zhihu.com/",
	} {
		u, _ := url.Parse(subURL)
		hdr := inst.net.sessions.cookieHeader(u, "www.zhihu.com")
		if !strings.Contains(hdr, "z_c0=") || !strings.Contains(hdr, "d_c0=") {
			t.Fatalf("imported cookies missing for subdomain %s: %q", subURL, hdr)
		}
	}

	// 2. AuthStatus
	auth, err := inst.AuthStatus(ctx)
	if err != nil || !auth.SignedIn || auth.Nickname != "知乎测试员" || auth.UserID != "alice-zh" {
		t.Fatalf("AuthStatus = %+v, err=%v", auth, err)
	}

	// 3. HomeFeed
	feed, err := inst.HomeFeed(ctx, "")
	if err != nil {
		t.Fatalf("HomeFeed: %v", err)
	}
	if len(feed.Sections) < 4 {
		t.Fatalf("expected chips+hot+channels+recommend, got %d sections", len(feed.Sections))
	}
	if !feed.HasMore || !strings.Contains(feed.NextCursor, "page_number=2") {
		t.Fatalf("recommend pagination = %v %q", feed.HasMore, feed.NextCursor)
	}

	// 4. Question detail + x-zse-96 signing + multi-answer TOC + HTML images + progress save/restore.
	qDet, err := inst.Detail(ctx, "question:"+bigQID)
	if err != nil {
		t.Fatalf("Detail(question): %v", err)
	}
	if qDet.Card.ID != "question:"+bigQID || qDet.CurrentEpisodeCount != 2 {
		t.Fatalf("qDet = %+v", qDet)
	}
	mu.Lock()
	z93, z96 := gotQuestionZse93, gotQuestionZse96
	mu.Unlock()
	if z93 != "101_3_3.0" || !strings.HasPrefix(z96, "2.0_") || len(z96) < 20 {
		t.Fatalf("x-zse-96 headers invalid: x-zse-93=%q x-zse-96=%q", z93, z96)
	}

	eps, err := inst.AllEpisodes(ctx, "question:"+bigQID)
	if err != nil || len(eps) != 2 || eps[0].ID != "answer:"+bigAID1 || eps[1].ID != "answer:"+bigAID2 {
		t.Fatalf("AllEpisodes(question) = %+v, err=%v", eps, err)
	}

	ch, err := inst.ReadChapter(ctx, "question:"+bigQID, "answer:"+bigAID1)
	if err != nil {
		t.Fatalf("ReadChapter(question): %v", err)
	}
	if ch.ItemID != "answer:"+bigAID1 || ch.NextID != "answer:"+bigAID2 || ch.Total != 2 {
		t.Fatalf("chapter nav = %+v", ch)
	}
	if len(ch.Images) < 2 {
		t.Fatalf("expected figure HD image + video poster image, got %+v", ch.Images)
	}
	if ch.Images[0].URL != "https://pic4.zhimg.com/v2-hd_r.jpg" || ch.Images[0].Ratio != 0.5 {
		t.Fatalf("expected data-original HD URL with ratio 0.5, got %+v", ch.Images[0])
	}
	if ch.Paragraphs[ch.Images[0].Index] != "" {
		t.Fatalf("image slot %d must be empty string, got %q", ch.Images[0].Index, ch.Paragraphs[ch.Images[0].Index])
	}
	allText := strings.Join(ch.Paragraphs, "\n")
	if strings.Contains(allText, "bad()") || !strings.Contains(allText, "【小节标题】") || !strings.Contains(allText, "实体'测试'") || !strings.Contains(allText, "高清配图说明") || !strings.Contains(allText, "[视频] 嵌入演示视频 (video:"+bigLens+")") {
		t.Fatalf("HTML conversion mismatch:\n%s", allText)
	}

	// Save reading progress and verify readChapter("") restores it.
	if err := inst.SaveChapterProgress(ctx, ChapterProgress{BookID: "question:" + bigQID, ItemID: "answer:" + bigAID2, Paragraph: 3}); err != nil {
		t.Fatalf("SaveChapterProgress: %v", err)
	}
	restored, err := inst.ReadChapter(ctx, "question:"+bigQID, "")
	if err != nil {
		t.Fatalf("ReadChapter restore: %v", err)
	}
	if restored.ItemID != "answer:"+bigAID2 || restored.Paragraph != 3 || restored.ProgressAt == 0 {
		t.Fatalf("restored chapter = %+v", restored)
	}

	// 5. Zhuanlan Article reading.
	artCh, err := inst.ReadChapter(ctx, "article:"+bigArtID, "")
	if err != nil {
		t.Fatalf("ReadChapter(article): %v", err)
	}
	if artCh.Title != "专栏长文标题" || len(artCh.Images) != 1 || !strings.Contains(strings.Join(artCh.Paragraphs, "\n"), "fmt.Println(42)") {
		t.Fatalf("article chapter = %+v", artCh)
	}

	// 6. ZVideo & Lens MP4 stream resolution (FHD -> HD -> SD -> LD).
	stream, err := inst.ResolvePlayable(ctx, "zvideo:"+bigZVid, "")
	if err != nil {
		t.Fatalf("ResolvePlayable(zvideo): %v", err)
	}
	if stream.StreamURL != "https://vdn3.vzuu.com/FHD/demo.mp4" || len(stream.Lines) != 4 || stream.Lines[0].Quality != "1080P" || stream.Lines[3].Quality != "360P" {
		t.Fatalf("zvideo stream = %+v", stream)
	}
	lensStream, err := inst.ResolvePlayable(ctx, "video:"+bigLens, "")
	if err != nil || lensStream.StreamURL != "https://vdn3.vzuu.com/FHD/lens.mp4" {
		t.Fatalf("lens stream = %+v, err=%v", lensStream, err)
	}

	// 7. Photo Pin gallery detail.
	pinDet, err := inst.Detail(ctx, "pin:"+bigPinID)
	if err != nil {
		t.Fatalf("Detail(pin): %v", err)
	}
	if pinDet.Card.ContentKind != ContentKindGallery || len(pinDet.Images) != 2 || pinDet.Images[0].URL != "https://picx.zhimg.com/pin1_r.png" || pinDet.Social == nil || pinDet.Social.Likes != 42 {
		t.Fatalf("pin gallery detail = %+v", pinDet)
	}

	// 8. Search & Suggest & Direct URL paste.
	searchPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "Go 语言", Page: 1, Limit: 10})
	if err != nil || len(searchPage.Cards) != 1 || searchPage.Cards[0].Title != "Go 语言实战" || searchPage.Cards[0].ID != "article:"+bigArtID {
		t.Fatalf("search = %+v, err=%v", searchPage, err)
	}
	urlPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "https://zhuanlan.zhihu.com/p/" + bigArtID})
	if err != nil || len(urlPage.Cards) != 1 || urlPage.Cards[0].ID != "article:"+bigArtID {
		t.Fatalf("url paste browse = %+v, err=%v", urlPage, err)
	}
	sugs, err := inst.Suggest(ctx, "Go")
	if err != nil || len(sugs) != 2 || sugs[0].Label != "Go 语言" {
		t.Fatalf("suggest = %+v, err=%v", sugs, err)
	}

	// 9. Comments & encrypted postComment (zsEncrypt).
	cmts, err := inst.Comments(ctx, "answer:"+bigAID1, "", "", "")
	if err != nil || len(cmts.Comments) != 1 || cmts.Comments[0].ID != bigCmtID || cmts.Comments[0].Location != "广东" || cmts.Cursor != "next_tok_1" {
		t.Fatalf("comments = %+v, err=%v", cmts, err)
	}
	posted, err := inst.PostComment(ctx, CommentPostInput{WorkID: "answer:" + bigAID1, Text: "测试发表评论"})
	if err != nil || posted.ID != "1164006629999999999" {
		t.Fatalf("PostComment = %+v, err=%v", posted, err)
	}
	mu.Lock()
	cEnc, cSig, cBody := gotCommentEncrypt, gotCommentZse96, gotCommentBody
	mu.Unlock()
	if cEnc != "1" || !strings.HasPrefix(cSig, "2.0_") || cBody == "" || strings.Contains(cBody, "测试发表评论") {
		t.Fatalf("postComment must be zsEncrypt-encoded: encrypt=%q sig=%q body=%q", cEnc, cSig, cBody)
	}

	// 10. Interactions (like answer, like zvideo with x-zse-96, collect, follow).
	if err := inst.Interact(ctx, "answer:"+bigAID1, InteractLike, true); err != nil {
		t.Fatalf("Interact like answer: %v", err)
	}
	if err := inst.Interact(ctx, "zvideo:"+bigZVid, InteractLike, true); err != nil {
		t.Fatalf("Interact like zvideo: %v", err)
	}
	if err := inst.Interact(ctx, "answer:"+bigAID1, InteractCollect, true); err != nil {
		t.Fatalf("Interact collect: %v", err)
	}
	if err := inst.Interact(ctx, "user:author-a:author-a", InteractFollow, true); err != nil {
		t.Fatalf("Interact follow: %v", err)
	}
	mu.Lock()
	if !strings.Contains(gotAnswerVoteBody, `"type":"up"`) || !strings.HasPrefix(gotZVideoVoteZse96, "2.0_") || !gotCollectCalled || !gotFollowCalled {
		t.Fatalf("interactions mismatch: ansBody=%q zvidSig=%q collect=%v follow=%v", gotAnswerVoteBody, gotZVideoVoteZse96, gotCollectCalled, gotFollowCalled)
	}
	mu.Unlock()

	// 11. UserProfile leaves RedID empty.
	prof, err := inst.UserProfile(ctx, "user:u1:author-a")
	if err != nil {
		t.Fatalf("UserProfile: %v", err)
	}
	if prof.Name != "答主甲" || prof.RedID != "" || prof.Location != "北京" || prof.Fans != 3019 {
		t.Fatalf("UserProfile = %+v", prof)
	}
}

func TestZhihuQRLoginFlowAndWAFFallback(t *testing.T) {
	t.Parallel()
	pollStep := 0
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/udid":
			http.SetCookie(w, &http.Cookie{Name: "d_c0", Value: "qr_dc0|1", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "_xsrf", Value: "qr_xsrf", Path: "/"})
			_, _ = w.Write([]byte("qr_udid_val"))
		case "/api/v3/account/api/login/qrcode":
			if r.Header.Get("x-udid") == "" || r.Header.Get("x-xsrftoken") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"token":"qr_tok_1","link":"https://www.zhihu.com/account/scan/login/qr_tok_1","expires_at":1999999999}`))
		case "/api/v3/account/api/login/qrcode/qr_tok_1/scan_info":
			pollStep++
			switch pollStep {
			case 1:
				_, _ = w.Write([]byte(`{"status":0}`))
			case 2:
				_, _ = w.Write([]byte(`{"status":1}`))
			case 3:
				http.SetCookie(w, &http.Cookie{Name: "z_c0", Value: "qr_zc0_logged_in", Path: "/"})
				_, _ = w.Write([]byte(`{"access_token":"tok_ok"}`))
			default:
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":40352,"need_login":true}}`))
			}
		case "/api/v4/me":
			_, _ = w.Write([]byte(`{"id":"u_qr","url_token":"qr-user","name":"扫码用户"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()

	start, err := inst.QRSessionStart(ctx)
	if err != nil {
		t.Fatalf("QRSessionStart: %v", err)
	}
	if start.SessionID != "qr_tok_1" || !strings.Contains(start.QRURL, "qr_tok_1") {
		t.Fatalf("QRSessionStart = %+v", start)
	}

	p1, err := inst.QRSessionPoll(ctx, start.SessionID)
	if err != nil || p1.Status != "waiting" {
		t.Fatalf("poll 1 = %+v, err=%v", p1, err)
	}
	p2, err := inst.QRSessionPoll(ctx, start.SessionID)
	if err != nil || p2.Status != "scanned" {
		t.Fatalf("poll 2 = %+v, err=%v", p2, err)
	}
	p3, err := inst.QRSessionPoll(ctx, start.SessionID)
	if err != nil || p3.Status != "confirmed" || p3.Account != "扫码用户" {
		t.Fatalf("poll 3 = %+v, err=%v", p3, err)
	}
	p4, err := inst.QRSessionPoll(ctx, start.SessionID)
	if err != nil || p4.Status != "failed" || !strings.Contains(p4.Message, "导入 Cookie") {
		t.Fatalf("poll 4 (WAF 40352) = %+v, err=%v", p4, err)
	}
}

func TestZhihuMatchOpenAndURLResolution(t *testing.T) {
	t.Parallel()
	const (
		qID   = "2118024555562399668"
		aID   = "3456789012345678901"
		artID = "2098007719546451679"
		zvID  = "1800000000000000000"
		pinID = "1800000000000000001"
	)

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/questions/" + qID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"question","title":"MatchOpen 测试问题","detail":"<p>问题详情</p>","answer_count":1}`, qID)
		case "/api/v4/questions/" + qID + "/feeds":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"target":{"id":%s,"type":"answer","voteup_count":50,"content":"<p>问题下的高赞回答。</p>","question":{"id":%s,"title":"MatchOpen 测试问题"},"author":{"id":"u1","url_token":"a1","name":"答主一"}}}]}`, aID, qID)
		case "/api/v4/answers/" + aID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"answer","voteup_count":50,"content":"<p>单条回答正文。</p>","question":{"id":%s,"title":"MatchOpen 测试问题"},"author":{"id":"u1","url_token":"a1","name":"答主一"}}`, aID, qID)
		case "/api/articles/" + artID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"article","title":"MatchOpen 专栏文章","voteup_count":88,"author":{"id":"u2","url_token":"a2","name":"专栏作者"},"content":"<p>专栏文章正文。</p>"}`, artID)
		case "/api/v4/zvideos/" + zvID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"title":"MatchOpen 知乎视频","image_url":"https://picx.zhimg.com/zv.jpg","voteup_count":12,"author":{"id":"u3","url_token":"a3","name":"视频作者"},"video":{"video_id":%s,"duration":90,"playlist":{"hd":{"play_url":"https://vdn3.vzuu.com/HD/zv.mp4","format":"mp4"}}}}`, zvID, zvID)
		case "/api/v4/pins/" + pinID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"pin","created":1797734100,"like_count":9,"author":{"id":"u4","url_token":"a4","name":"想法作者"},"content":[{"type":"text","content":"<p>想法正文</p>"},{"type":"image","original_url":"https://picx.zhimg.com/pin.jpg","width":800,"height":600}]}`, pinID)
		default:
			if strings.HasPrefix(r.URL.Path, "/api/v4/questions/") {
				// Simulate 40352 on question probe for non-question IDs to ensure resolveBareId keeps probing.
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":40352,"need_login":true,"message":"请登录"}}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	m := inst.Manifest()
	ctx := context.Background()

	cases := []struct {
		name     string
		input    string
		wantID   string
		wantHost bool
	}{
		{"question url", "https://www.zhihu.com/question/" + qID, qID, true},
		{"answer url", "https://www.zhihu.com/question/" + qID + "/answer/" + aID, qID, true},
		{"zhuanlan url", "https://zhuanlan.zhihu.com/p/" + artID, artID, true},
		{"zvideo url", "https://www.zhihu.com/zvideo/" + zvID, zvID, true},
		{"pin url", "https://www.zhihu.com/pin/" + pinID, pinID, true},
		{"embedded video id", "video:1878927620781106668", "video:1878927620781106668", false},
	}
	for _, tc := range cases {
		itemID, rawURL, _, matched := m.MatchOpen(tc.input)
		if !matched || itemID != tc.wantID {
			t.Fatalf("%s: MatchOpen(%q) = (id=%q, raw=%q, matched=%v), want id=%q matched=true", tc.name, tc.input, itemID, rawURL, matched, tc.wantID)
		}
		if tc.wantHost && rawURL != tc.input {
			t.Fatalf("%s: rawURL = %q, want %q", tc.name, rawURL, tc.input)
		}
	}

	// Question bare ID from MatchOpen -> detail / allEpisodes / readChapter.
	qDet, err := inst.Detail(ctx, qID)
	if err != nil || qDet.Card.ID != "question:"+qID {
		t.Fatalf("Detail(bare question) = %+v, err=%v", qDet, err)
	}
	if eps, err := inst.AllEpisodes(ctx, qID); err != nil || len(eps) != 1 || eps[0].ID != "answer:"+aID {
		t.Fatalf("AllEpisodes(bare question) = %+v, err=%v", eps, err)
	}
	if ch, err := inst.ReadChapter(ctx, qID, ""); err != nil || !strings.Contains(strings.Join(ch.Paragraphs, "\n"), "问题下的高赞回答") {
		t.Fatalf("ReadChapter(bare question) = %+v, err=%v", ch, err)
	}

	// Full answer URL pasted into browseCatalog resolves directly to answer:<aID>.
	ansBrowse, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "https://www.zhihu.com/question/" + qID + "/answer/" + aID})
	if err != nil || len(ansBrowse.Cards) != 1 || ansBrowse.Cards[0].ID != "answer:"+aID {
		t.Fatalf("BrowseCatalog(answer url) = %+v, err=%v", ansBrowse, err)
	}

	// Zhuanlan bare ID from MatchOpen -> resolves past question 40352 to article:<artID>.
	artDet, err := inst.Detail(ctx, artID)
	if err != nil || artDet.Card.ID != "article:"+artID {
		t.Fatalf("Detail(bare article) = %+v, err=%v", artDet, err)
	}
	if eps, err := inst.AllEpisodes(ctx, artID); err != nil || len(eps) != 1 || eps[0].ID != "article:"+artID {
		t.Fatalf("AllEpisodes(bare article) = %+v, err=%v", eps, err)
	}
	if ch, err := inst.ReadChapter(ctx, artID, ""); err != nil || !strings.Contains(strings.Join(ch.Paragraphs, "\n"), "专栏文章正文") {
		t.Fatalf("ReadChapter(bare article) = %+v, err=%v", ch, err)
	}

	// ZVideo bare ID from MatchOpen -> detail / allEpisodes / resolveEpisode / fallback readChapter.
	zvDet, err := inst.Detail(ctx, zvID)
	if err != nil || zvDet.Card.ID != "zvideo:"+zvID || zvDet.Card.ContentKind != "video" {
		t.Fatalf("Detail(bare zvideo) = %+v, err=%v", zvDet, err)
	}
	if eps, err := inst.AllEpisodes(ctx, zvID); err != nil || len(eps) != 1 || eps[0].ID != "zvideo:"+zvID {
		t.Fatalf("AllEpisodes(bare zvideo) = %+v, err=%v", eps, err)
	}
	if res, err := inst.ResolveEpisode(ctx, zvID); err != nil || len(res.Lines) != 1 || res.Lines[0].URL != "https://vdn3.vzuu.com/HD/zv.mp4" {
		t.Fatalf("ResolveEpisode(bare zvideo) = %+v, err=%v", res, err)
	}
	if ch, err := inst.ReadChapter(ctx, zvID, ""); err != nil || ch.ItemID != "zvideo:"+zvID {
		t.Fatalf("ReadChapter(bare zvideo) = %+v, err=%v", ch, err)
	}

	// Pin bare ID from MatchOpen -> detail (gallery) / allEpisodes / readChapter.
	pinDet, err := inst.Detail(ctx, pinID)
	if err != nil || pinDet.Card.ID != "pin:"+pinID || pinDet.Card.ContentKind != ContentKindGallery {
		t.Fatalf("Detail(bare pin) = %+v, err=%v", pinDet, err)
	}
	if eps, err := inst.AllEpisodes(ctx, pinID); err != nil || len(eps) != 1 || eps[0].ID != "pin:"+pinID {
		t.Fatalf("AllEpisodes(bare pin) = %+v, err=%v", eps, err)
	}
	if ch, err := inst.ReadChapter(ctx, pinID, ""); err != nil || len(ch.Images) != 1 || !strings.Contains(strings.Join(ch.Paragraphs, "\n"), "想法正文") {
		t.Fatalf("ReadChapter(bare pin) = %+v, err=%v", ch, err)
	}
}

func TestZhihuBundleInstallAndVerify(t *testing.T) {
	t.Parallel()
	b, ok := BuiltinBundle("zhihu")
	if !ok {
		t.Fatal("BuiltinBundle(zhihu) missing")
	}
	if len(b.ManifestJSON) == 0 {
		t.Fatal("zhihu ManifestJSON empty")
	}
	for _, want := range []string{"plugin.ts", "api.ts", "sign.ts", "html.ts", "emojis.ts", "icon.svg", "icon.png"} {
		if len(b.Files[want]) == 0 {
			t.Fatalf("zhihu bundle missing %s", want)
		}
	}

	// Pack into a .mdp zip archive and load it back via BundleFromPath.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	addZipFile := func(name string, data []byte) {
		w, err := zw.Create("zhihu/" + name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	addZipFile("manifest.json", b.ManifestJSON)
	for name, data := range b.Files {
		addZipFile(name, data)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}

	mdpPath := filepath.Join(t.TempDir(), "zhihu-0.1.0.mdp")
	if err := os.WriteFile(mdpPath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write .mdp: %v", err)
	}
	fromArchive, err := BundleFromPath(mdpPath)
	if err != nil {
		t.Fatalf("BundleFromPath(.mdp): %v", err)
	}
	if fromArchive.ID != "zhihu" || len(fromArchive.Files) != len(b.Files) {
		t.Fatalf("loaded archive bundle mismatch: id=%q files=%d want=%d", fromArchive.ID, len(fromArchive.Files), len(b.Files))
	}

	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	profileDir := filepath.Join(t.TempDir(), "profile")
	reg, err := NewRegistry(RegistryOptions{PluginsDir: pluginsDir, ProfileDir: profileDir})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	m, err := reg.Install(fromArchive)
	if err != nil {
		t.Fatalf("Install(.mdp): %v", err)
	}
	if m.ID != "zhihu" || !m.HasCapability(CapReader) || !m.HasCapability(CapQRLogin) {
		t.Fatalf("installed manifest = %+v", m)
	}

	inst, err := reg.Open("zhihu")
	if err != nil {
		t.Fatalf("Open(zhihu): %v", err)
	}
	if _, ok := inst.(ChapterReader); !ok {
		t.Fatal("zhihu instance does not implement ChapterReader")
	}
	if _, ok := inst.(QRAuthenticator); !ok {
		t.Fatal("zhihu instance does not implement QRAuthenticator")
	}
	if _, ok := inst.(Commenter); !ok {
		t.Fatal("zhihu instance does not implement Commenter")
	}
	if _, ok := inst.(CommentPoster); !ok {
		t.Fatal("zhihu instance does not implement CommentPoster")
	}
	if _, ok := inst.(Interactor); !ok {
		t.Fatal("zhihu instance does not implement Interactor")
	}
	if _, ok := inst.(Profiler); !ok {
		t.Fatal("zhihu instance does not implement Profiler")
	}
	if _, ok := inst.(Emojier); !ok {
		t.Fatal("zhihu instance does not implement Emojier")
	}

	rep := Verify(context.Background(), inst, false)
	if !rep.OK {
		t.Fatalf("Verify(zhihu, probe=false) failed: %+v", rep)
	}
}

func TestZhihuFeedLayoutHotSearchGuestRecommendAndNoAvatarFallback(t *testing.T) {
	t.Parallel()
	const (
		bigQID   = "2118024555562399668"
		bigAID   = "2117923350311855754"
		bigArtID = "2098007719546451679"
	)

	var mu sync.Mutex
	failRecommendNeedLogin := false

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/me":
			_, _ = w.Write([]byte(`{"id":"u1","url_token":"alice","name":"测试用户"}`))
		case "/api/v3/feed/topstory/hot-list-web":
			var items []string
			for i := range 20 {
				qid := fmt.Sprintf("211802455556239%04d", 9600+i)
				items = append(items, fmt.Sprintf(
					`{"card_id":"Q_%s","feed_specific":{"answer_count":%d},"target":{"title_area":{"text":"热榜话题 %d"},"excerpt_area":{"text":"热榜摘要 %d"},"image_area":{"url":""},"metrics_area":{"text":"%d 万热度"},"link":{"url":"https://www.zhihu.com/question/%s"}}}`,
					qid, 381-i, i+1, i+1, 4813-i*10, qid,
				))
			}
			_, _ = w.Write([]byte(`{"data":[` + strings.Join(items, ",") + `]}`))
		case "/api/v3/feed/topstory/hot-lists/total":
			_, _ = fmt.Fprintf(w, `{"data":[{"card_id":"Q_%s","detail_text":"4813 万热度","target":{"id":%s,"type":"question","title":"登录热榜话题","excerpt":"热榜摘要","answer_count":381}}]}`, bigQID, bigQID)
		case "/api/v4/search/hot_search":
			var hs []string
			for i := range 12 {
				hs = append(hs, fmt.Sprintf(`{"query":"大家都在搜话题 %d","hot_show":"%d 万"}`, i+1, 531-i*10))
			}
			_, _ = w.Write([]byte(`{"hot_search_queries":[` + strings.Join(hs, ",") + `]}`))
		case "/api/v3/feed/topstory/recommend":
			if failRecommendNeedLogin {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":{"code":40352,"need_login":true,"message":"请登录"}}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"type":"feed","target":{"id":%s,"type":"answer","voteup_count":562,"comment_count":16,"excerpt_new":"纯文字回答摘要","question":{"id":%s,"title":"为什么不要把头像当封面？"},"author":{"id":"u1","url_token":"author-a","name":"答主甲","avatar_url":"https://pic1.zhimg.com/avatar-only.jpg"}}},{"type":"feed","target":{"id":%s,"type":"article","title":"纯文字专栏标题","voteup_count":88,"comment_count":9,"excerpt":"专栏摘要","author":{"id":"u2","url_token":"author-b","name":"作者乙","avatar_url":"https://pic1.zhimg.com/art-avatar.jpg"}}}]}`, bigAID, bigQID, bigArtID)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()

	// 1. Manifest layout & channel order match zhihu.com Web, 主页 after them.
	m := inst.Manifest()
	if m.Layout != LayoutFeed {
		t.Fatalf("zhihu manifest Layout = %q, want %q", m.Layout, LayoutFeed)
	}
	wantChans := []string{"follow", "recommend", "hot", "column", "pin", "zvideo", "me"}
	chans, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	if len(chans) != len(wantChans) {
		t.Fatalf("Channels len = %d, want %d", len(chans), len(wantChans))
	}
	for i, want := range wantChans {
		if chans[i].ID != want {
			t.Fatalf("Channels[%d].ID = %q, want %q", i, chans[i].ID, want)
		}
	}

	// 2. Guest recommend falls back cleanly to 15-per-page hot cards without login.
	guestRec, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 20})
	if err != nil {
		t.Fatalf("guest BrowseCatalog(recommend): %v", err)
	}
	if len(guestRec.Cards) != 15 || !guestRec.HasMore {
		t.Fatalf("guest recommend page 1 = len %d hasMore %v, want 15 true", len(guestRec.Cards), guestRec.HasMore)
	}
	if guestRec.Cards[0].Score != "381" {
		t.Fatalf("hot question answer count score = %q, want 381", guestRec.Cards[0].Score)
	}
	guestRec2, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 2, Limit: 20})
	if err != nil || len(guestRec2.Cards) != 5 || guestRec2.HasMore {
		t.Fatalf("guest recommend page 2 = len %d hasMore %v err=%v", len(guestRec2.Cards), guestRec2.HasMore, err)
	}

	// 3. Guest hot_search maps hot cards with short heat and 热/新 badges.
	guestHS, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "hot_search"}})
	if err != nil {
		t.Fatalf("guest hot_search: %v", err)
	}
	if len(guestHS.Cards) != 20 {
		t.Fatalf("guest hot_search len = %d, want 20", len(guestHS.Cards))
	}
	if guestHS.Cards[0].Remarks != "4813 万" || guestHS.Cards[0].Score != "热" || guestHS.Cards[3].Score != "新" {
		t.Fatalf("guest hot_search mapping = [0]:%+v [3]:%+v", guestHS.Cards[0], guestHS.Cards[3])
	}

	// 4. Signed-in recommend: no authorAvatar fallback on poster_url, question work_id, exact comment count score.
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}
	signedRec, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 12})
	if err != nil {
		t.Fatalf("signed BrowseCatalog(recommend): %v", err)
	}
	if len(signedRec.Cards) != 2 {
		t.Fatalf("signed recommend len = %d, want 2", len(signedRec.Cards))
	}
	ans := signedRec.Cards[0]
	if ans.ID != "answer:"+bigAID || ans.WorkID != "question:"+bigQID {
		t.Fatalf("answer IDs = id:%q work_id:%q", ans.ID, ans.WorkID)
	}
	if ans.PosterURL != "" {
		t.Fatalf("text-only answer must not fall back to authorAvatar for poster_url, got %q", ans.PosterURL)
	}
	if ans.AvatarURL != "https://pic1.zhimg.com/avatar-only.jpg" || ans.Score != "16" {
		t.Fatalf("answer avatar=%q score=%q", ans.AvatarURL, ans.Score)
	}
	art := signedRec.Cards[1]
	if art.PosterURL != "" {
		t.Fatalf("text-only article must not fall back to authorAvatar for poster_url, got %q", art.PosterURL)
	}
	if art.AvatarURL != "https://pic1.zhimg.com/art-avatar.jpg" || art.Score != "9" {
		t.Fatalf("article avatar=%q score=%q", art.AvatarURL, art.Score)
	}

	// 5. Signed-in hot_search uses /api/v4/search/hot_search.
	signedHS, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "hot_search"}})
	if err != nil || len(signedHS.Cards) != 12 {
		t.Fatalf("signed hot_search = len %d err=%v", len(signedHS.Cards), err)
	}
	if signedHS.Cards[0].ID != "search:大家都在搜话题 1" || signedHS.Cards[0].Score != "热" || signedHS.Cards[6].Score != "新" {
		t.Fatalf("signed hot_search badges = [0]:%+v [6]:%+v", signedHS.Cards[0], signedHS.Cards[6])
	}

	// 6. Signed-in recommend falls back cleanly when API returns need_login.
	mu.Lock()
	failRecommendNeedLogin = true
	mu.Unlock()
	fallbackRec, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 12})
	if err != nil || len(fallbackRec.Cards) == 0 {
		t.Fatalf("needLogin recommend fallback = len %d err=%v", len(fallbackRec.Cards), err)
	}
}

func TestZhihuEgoAlignmentsColumnFollowQuestionTopicsAndBody(t *testing.T) {
	t.Parallel()
	const (
		qID    = "2118024555562399668"
		aID    = "2117923350311855754"
		artID  = "2098007719546451679"
		colTok = "c_1987654321"
	)

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/me":
			_, _ = w.Write([]byte(`{"id":"u1","url_token":"alice","name":"测试用户"}`))
		case "/api/v3/moments":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"type":"feed","verb":"ANSWER_CREATE","action_text":"回答了问题","created_time":1797734469,"actors":[{"name":"曾加"}],"target":{"id":%s,"type":"answer","voteup_count":31,"comment_count":7,"excerpt":"存款 50 万买奶茶的思考。","question":{"id":%s,"title":"为什么有些人存款已经有 50 万了？"},"author":{"id":"u2","url_token":"zengjia","name":"曾加","headline":"个人理财专栏作者","avatar_url":"https://pic1.zhimg.com/z.jpg"}}}]}`, aID, qID)
		case "/api/v4/column/recommend/web":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true},"data":[{"id":"%s","url_token":"%s","type":"column","title":"物理碎碎念","intro":"面向知乎排版的学习笔记","image_url":"https://pic1.zhimg.com/col.jpg","articles_count":44,"followers":193,"voteup_count":9851,"author":{"id":"u3","url_token":"phys","name":"物理作者","headline":"物理学博士"}}]}`, colTok, colTok)
		case "/api/v4/columns/" + colTok + "/items":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true},"data":[{"id":%s,"type":"article","title":"专栏里的第一篇文章","excerpt":"专栏文章摘要","voteup_count":128,"comment_count":12,"author":{"id":"u3","url_token":"phys","name":"物理作者","headline":"物理学博士"}}]}`, artID)
		case "/api/v4/questions/" + qID:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"question","title":"测试主题问题","detail":"<p>问题详细说明。</p>","answer_count":436,"follower_count":1025,"visit_count":1754302,"comment_count":30,"topics":[{"id":"t1","name":"法律"},{"id":"t2","name":"健康"},{"id":"t3","name":"食品"}]}`, qID)
		case "/api/v4/questions/" + qID + "/feeds":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"target":{"id":%s,"type":"answer","voteup_count":6182,"comment_count":317,"created_time":1775000280,"excerpt":"沉肩坠肘，嘴角微翘。","content":"<p>沉肩坠肘，嘴角微翘。</p><p>就这八个字。</p>","question":{"id":%s,"title":"测试主题问题"},"author":{"id":"u4","url_token":"nanting","name":"南亭","headline":"只要能看完，就能瘦下来。"}}}]}`, aID, qID)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()

	// 1. Channel "pin" is titled "圈子" in both manifest and Channels().
	chans, err := inst.Channels(ctx)
	if err != nil {
		t.Fatalf("Channels: %v", err)
	}
	foundPin := false
	for _, ch := range chans {
		if ch.ID == "pin" {
			foundPin = true
			if ch.Title != "圈子" {
				t.Fatalf("pin channel title = %q, want 圈子", ch.Title)
			}
		}
	}
	if !foundPin {
		t.Fatal("missing pin channel")
	}

	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	// 2. Follow moments populate Card.Area (action verb header) and Card.Directors (author headline).
	followPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "follow", Page: 1, Limit: 10})
	if err != nil || len(followPage.Cards) != 1 {
		t.Fatalf("follow BrowseCatalog = %+v, err=%v", followPage, err)
	}
	fc := followPage.Cards[0]
	if !strings.Contains(fc.Area, "曾加 回答了问题") {
		t.Fatalf("follow card Area = %q, want action verb header", fc.Area)
	}
	if len(fc.Directors) != 1 || fc.Directors[0] != "个人理财专栏作者" {
		t.Fatalf("follow card Directors = %v, want author headline", fc.Directors)
	}

	// 3. Column cards map to list ("column:<token>") and drill down via /api/v4/columns/{token}/items.
	colPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "column", Page: 1, Limit: 10})
	if err != nil || len(colPage.Cards) != 1 {
		t.Fatalf("column BrowseCatalog = %+v, err=%v", colPage, err)
	}
	colCard := colPage.Cards[0]
	if colCard.ID != "column:"+colTok || colCard.ContentKind != ContentKindList {
		t.Fatalf("column card = id:%q kind:%q, want column:%s list", colCard.ID, colCard.ContentKind, colTok)
	}
	itemsPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": colCard.ID}, Page: 1, Limit: 10})
	if err != nil || len(itemsPage.Cards) != 1 || itemsPage.Cards[0].ID != "article:"+artID {
		t.Fatalf("column items drill-down = %+v, err=%v", itemsPage, err)
	}

	// 4. Question detail populates topics (Genres), follower/visit NumberBoard (EpisodeProgressText), and TotalEpisodeCount.
	qDet, err := inst.Detail(ctx, "question:"+qID)
	if err != nil {
		t.Fatalf("Detail(question): %v", err)
	}
	if len(qDet.Card.Genres) != 3 || qDet.Card.Genres[0] != "法律" || qDet.Card.Genres[2] != "食品" {
		t.Fatalf("question Genres = %v, want [法律 健康 食品]", qDet.Card.Genres)
	}
	if qDet.EpisodeProgressText != "关注者 1,025 · 被浏览 1,754,302" {
		t.Fatalf("question EpisodeProgressText = %q", qDet.EpisodeProgressText)
	}
	if qDet.TotalEpisodeCount != 436 {
		t.Fatalf("question TotalEpisodeCount = %d, want 436", qDet.TotalEpisodeCount)
	}

	// 5. ReadChapter(answer) returns pure body paragraphs (no duplicated header) + trailing "发布于 YYYY-MM-DD HH:MM".
	ch, err := inst.ReadChapter(ctx, "question:"+qID, "answer:"+aID)
	if err != nil {
		t.Fatalf("ReadChapter: %v", err)
	}
	if len(ch.Paragraphs) < 3 {
		t.Fatalf("unexpected paragraphs: %v", ch.Paragraphs)
	}
	if ch.Paragraphs[0] != "沉肩坠肘，嘴角微翘。" {
		t.Fatalf("first paragraph should be pure body without header, got %q", ch.Paragraphs[0])
	}
	lastPara := ch.Paragraphs[len(ch.Paragraphs)-1]
	if !strings.HasPrefix(lastPara, "发布于 ") {
		t.Fatalf("last paragraph should be publish timestamp, got %q", lastPara)
	}
}

type zhihuRoundTripFunc func(*http.Request) (*http.Response, error)

func (f zhihuRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestZhihuLiveGuestNeverHitsAnticrawlEndpoints(t *testing.T) {
	t.Parallel()
	const bigQID = "2118024555562399668"

	sub, err := fs.Sub(builtinFS, "builtin/zhihu")
	if err != nil {
		t.Fatalf("fs.Sub builtin/zhihu: %v", err)
	}
	m, err := readManifestFromFS(sub, true, "")
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	cp, err := compilePluginFS(m, sub)
	if err != nil {
		t.Fatalf("compile zhihu plugin: %v", err)
	}
	inst, err := newScriptInstance(m, RuntimeConfig{
		BaseURL:    "https://www.zhihu.com",
		ProfileDir: t.TempDir(),
	}, nil, cp)
	if err != nil {
		t.Fatalf("newScriptInstance: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })

	var mu sync.Mutex
	billboardHits := 0
	var forbiddenHits []string

	inst.net.client.Transport = zhihuRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		host := strings.ToLower(req.URL.Hostname())
		if host == "billboard-er.zhihu.com" && req.URL.Path == "/api/v3/feed/topstory/hot-list-web" {
			billboardHits++
			body := fmt.Sprintf(
				`{"data":[{"card_id":"Q_%s","feed_specific":{"answer_count":280},"target":{"title_area":{"text":"实时热榜测试问题"},"excerpt_area":{"text":"这是热榜摘要文本。"},"image_area":{"url":"https://pic1.zhimg.com/v2-hot.jpg"},"metrics_area":{"text":"4800 万热度"},"link":{"url":"https://www.zhihu.com/question/%s"}}}]}`,
				bigQID, bigQID,
			)
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		}
		forbiddenHits = append(forbiddenHits, req.Method+" "+req.URL.String())
		return &http.Response{
			StatusCode: http.StatusForbidden,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"error":{"code":40352,"need_login":true,"message":"anticrawl"}}`)),
			Request:    req,
		}, nil
	})

	ctx := context.Background()

	// Public guest flows work purely via billboard-er.zhihu.com.
	auth, err := inst.AuthStatus(ctx)
	if err != nil || auth.SignedIn || !auth.IsGuest {
		t.Fatalf("AuthStatus = %+v, err=%v", auth, err)
	}
	feed, err := inst.HomeFeed(ctx, "")
	if err != nil || len(feed.Sections) == 0 {
		t.Fatalf("HomeFeed: %+v, err=%v", feed, err)
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "hot", Page: 1, Limit: 20}); err != nil {
		t.Fatalf("BrowseCatalog(hot): %v", err)
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 20}); err != nil {
		t.Fatalf("BrowseCatalog(recommend): %v", err)
	}
	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "hot_search"}}); err != nil {
		t.Fatalf("BrowseCatalog(hot_search): %v", err)
	}

	// Opening cached hot question (canonical and bare ID) renders locally without touching www.zhihu.com/api/*.
	det, err := inst.Detail(ctx, "question:"+bigQID)
	if err != nil || det.Card.Title != "实时热榜测试问题" {
		t.Fatalf("Detail(question) = %+v, err=%v", det, err)
	}
	detBare, err := inst.Detail(ctx, bigQID)
	if err != nil || detBare.Card.ID != "question:"+bigQID {
		t.Fatalf("Detail(bare question) = %+v, err=%v", detBare, err)
	}
	eps, err := inst.AllEpisodes(ctx, "question:"+bigQID)
	if err != nil || len(eps) != 1 || eps[0].ID != "guest:"+bigQID {
		t.Fatalf("AllEpisodes(question) = %+v, err=%v", eps, err)
	}
	ch, err := inst.ReadChapter(ctx, "question:"+bigQID, "")
	if err != nil || !strings.Contains(strings.Join(ch.Paragraphs, "\n"), "这是热榜摘要文本。") {
		t.Fatalf("ReadChapter(question) = %+v, err=%v", ch, err)
	}

	// Suggest returns empty immediately without hitting /api/v4/search/suggest.
	sugs, err := inst.Suggest(ctx, "ai")
	if err != nil || len(sugs) != 0 {
		t.Fatalf("Suggest(guest) = %+v, err=%v", sugs, err)
	}

	// Every login-gated endpoint fails fast locally with zero HTTP traffic.
	mustFail := []struct {
		name string
		fn   func() error
	}{
		{"homeFeed recommend cursor", func() error {
			_, err := inst.HomeFeed(ctx, "https://www.zhihu.com/api/v3/feed/topstory/recommend?page=2")
			return err
		}},
		{"browse follow", func() error { _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "follow"}); return err }},
		{"browse column", func() error { _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "column"}); return err }},
		{"browse pin", func() error { _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "pin"}); return err }},
		{"browse zvideo", func() error { _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "zvideo"}); return err }},
		{"browse favlist", func() error { _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "favlist"}); return err }},
		{"browse 主页", func() error { _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "me"}); return err }},
		{"browse query", func() error { _, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "ai"}); return err }},
		{"browse user list", func() error {
			_, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "user:u1:alice"}})
			return err
		}},
		{"browse column list", func() error {
			_, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "column:c_123"}})
			return err
		}},
		{"browse favlist items", func() error {
			_, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "favlist:123"}})
			return err
		}},
		{"detail answer", func() error { _, err := inst.Detail(ctx, "answer:999888"); return err }},
		{"detail unknown bare", func() error { _, err := inst.Detail(ctx, "999888777"); return err }},
		{"allEpisodes article", func() error { _, err := inst.AllEpisodes(ctx, "article:999888"); return err }},
		{"readChapter article", func() error { _, err := inst.ReadChapter(ctx, "article:999888", ""); return err }},
		{"resolvePlayable zvideo", func() error { _, err := inst.ResolvePlayable(ctx, "zvideo:999888", ""); return err }},
		{"comments", func() error { _, err := inst.Comments(ctx, "question:"+bigQID, "", "", ""); return err }},
		{"postComment", func() error {
			_, err := inst.PostComment(ctx, CommentPostInput{WorkID: "question:" + bigQID, Text: "hi"})
			return err
		}},
		{"interact like", func() error { return inst.Interact(ctx, "question:"+bigQID, InteractLike, true) }},
		{"userProfile", func() error { _, err := inst.UserProfile(ctx, "user:u1:alice"); return err }},
	}
	for _, tc := range mustFail {
		if err := tc.fn(); err == nil {
			t.Fatalf("%s: expected need-login error in live guest mode, got nil", tc.name)
		}
	}

	mu.Lock()
	gotBillboard := billboardHits
	gotForbidden := append([]string(nil), forbiddenHits...)
	mu.Unlock()
	if gotBillboard == 0 {
		t.Fatal("expected billboard-er.zhihu.com to be queried at least once")
	}
	if len(gotForbidden) > 0 {
		t.Fatalf("live guest unexpectedly hit anticrawl endpoints: %v", gotForbidden)
	}
}

func TestZhihuEmojisAndCommentImages(t *testing.T) {
	t.Parallel()
	const bigAID = "2117923350311855754"

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/comment_v5/answers/" + bigAID + "/root_comment":
			_, _ = w.Write([]byte(`{
				"paging":{"is_end":true,"next":""},
				"data":[{
					"id":9001001,
					"content":"<p>太有意思了[飙泪笑]<a class=\"comment_img\" href=\"https://pic1.zhimg.com/v2-cm.jpg\">[查看图片]</a><a class=\"comment_sticker\" href=\"//pic2.zhimg.com/v2-stk.png\">[表情]</a></p>",
					"created_time":1797734469,
					"like_count":9,
					"child_comment_count":0,
					"author":{"id":"u1","url_token":"a1","name":"测试评论者"}
				}]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()

	// 1. Emojis() returns all 84+ official Zhihu stickers and aliases immediately.
	em, ok := any(inst).(Emojier)
	if !ok {
		t.Fatal("zhihu instance does not implement Emojier")
	}
	emojiMap, err := em.Emojis(ctx)
	if err != nil {
		t.Fatalf("Emojis(): %v", err)
	}
	if len(emojiMap) < 84 {
		t.Fatalf("Emojis() returned %d entries, want >= 84", len(emojiMap))
	}
	for _, key := range []string{"[飙泪笑]", "[捂脸]", "[doge]", "[思考]", "[吃瓜]", "[酷]", "[赞]", "[赞同]", "[爱心]", "[心]", "[笑哭]", "[破涕为笑]"} {
		if u := emojiMap[key]; !strings.HasPrefix(u, "https://") {
			t.Fatalf("emoji %q URL = %q, want https URL", key, u)
		}
	}

	// 2. Comments() extracts comment_img & comment_sticker links into Images and strips [查看图片]/[表情] from Text.
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}
	page, err := inst.Comments(ctx, "answer:"+bigAID, "", "", "")
	if err != nil {
		t.Fatalf("Comments(): %v", err)
	}
	if len(page.Comments) != 1 {
		t.Fatalf("Comments len = %d, want 1", len(page.Comments))
	}
	got := page.Comments[0]
	if got.Text != "太有意思了[飙泪笑]" {
		t.Fatalf("comment Text = %q, want %q", got.Text, "太有意思了[飙泪笑]")
	}
	if strings.Contains(got.Text, "[查看图片]") || strings.Contains(got.Text, "[表情]") {
		t.Fatalf("comment Text should strip media anchor labels: %q", got.Text)
	}
	if len(got.Images) != 2 || got.Images[0] != "https://pic1.zhimg.com/v2-cm.jpg" || got.Images[1] != "https://pic2.zhimg.com/v2-stk.png" {
		t.Fatalf("comment Images = %v, want [https://pic1.zhimg.com/v2-cm.jpg https://pic2.zhimg.com/v2-stk.png]", got.Images)
	}
}

func TestZhihuCommentSortLatestAndCommentLike(t *testing.T) {
	t.Parallel()
	const (
		bigAID = "2117923350311855754"
		bigCID = "1164006629912345678"
	)

	var mu sync.Mutex
	var gotOrderQueries []string
	var gotLikeMethods []string

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/comment_v5/answers/" + bigAID + "/root_comment":
			q := r.URL.Query()
			orderBy := q.Get("order_by")
			off := q.Get("offset")
			gotOrderQueries = append(gotOrderQueries, orderBy+":"+off)
			if orderBy == "ts" && off == "" {
				_, _ = fmt.Fprintf(w, `{"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v4/comment_v5/answers/%s/root_comment?order_by=ts&limit=10&offset=ts_page_2"},"data":[{"id":%s,"content":"最新评论第一页","created_time":1797735000,"like_count":1,"author":{"id":"u1","url_token":"a1","name":"最新用户"}}]}`, bigAID, bigCID)
				return
			}
			if orderBy == "ts" && off == "ts_page_2" {
				_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"id":%s,"content":"最新评论第二页","created_time":1797734900,"like_count":2,"author":{"id":"u2","url_token":"a2","name":"用户二"}}]}`, "1164006629912345679")
				return
			}
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v4/comment_v5/answers/%s/root_comment?order_by=score&limit=10&offset=score_page_2"},"data":[{"id":%s,"content":"默认高赞评论","created_time":1797734000,"like_count":99,"is_author":true,"top":true,"author":{"id":"u3","url_token":"a3","name":"答主"}}]}`, bigAID, bigCID)

		case "/api/v4/comments/" + bigCID + "/like":
			gotLikeMethods = append(gotLikeMethods, r.Method)
			_, _ = w.Write([]byte(`{"vote_count":4}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	// 1. Default sort ("") uses order_by=score and unprefixed cursor.
	pScore, err := inst.Comments(ctx, "answer:"+bigAID, "", "", "")
	if err != nil || len(pScore.Comments) != 1 || pScore.Cursor != "score_page_2" || !pScore.HasMore {
		t.Fatalf("default comments = %+v, err=%v", pScore, err)
	}
	if !pScore.Comments[0].IsAuthor || !pScore.Comments[0].Pinned {
		t.Fatalf("expected IsAuthor & Pinned on top comment: %+v", pScore.Comments[0])
	}

	// 2. Latest sort ("order:ts") uses order_by=ts and prefixes returned cursor with "order:ts:".
	pTs1, err := inst.Comments(ctx, "answer:"+bigAID, "order:ts", "", "")
	if err != nil || len(pTs1.Comments) != 1 || pTs1.Comments[0].Text != "最新评论第一页" || pTs1.Cursor != "order:ts:ts_page_2" || !pTs1.HasMore {
		t.Fatalf("latest page 1 = %+v, err=%v", pTs1, err)
	}

	// 3. Paginating with "order:ts:ts_page_2" passes offset=ts_page_2 with order_by=ts.
	pTs2, err := inst.Comments(ctx, "answer:"+bigAID, pTs1.Cursor, "", "")
	if err != nil || len(pTs2.Comments) != 1 || pTs2.Comments[0].Text != "最新评论第二页" || pTs2.HasMore {
		t.Fatalf("latest page 2 = %+v, err=%v", pTs2, err)
	}

	// 4. Comment like / unlike hits POST / DELETE /api/v4/comments/<id>/like.
	if err := inst.Interact(ctx, "comment:"+bigCID, InteractLike, true); err != nil {
		t.Fatalf("comment like: %v", err)
	}
	if err := inst.Interact(ctx, "comment:"+bigCID, InteractLike, false); err != nil {
		t.Fatalf("comment unlike: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	wantOrders := []string{"score:", "ts:", "ts:ts_page_2"}
	if strings.Join(gotOrderQueries, ",") != strings.Join(wantOrders, ",") {
		t.Fatalf("comment order queries = %v, want %v", gotOrderQueries, wantOrders)
	}
	wantLikes := []string{http.MethodPost, http.MethodDelete}
	if strings.Join(gotLikeMethods, ",") != strings.Join(wantLikes, ",") {
		t.Fatalf("comment like methods = %v, want %v", gotLikeMethods, wantLikes)
	}
}

func TestZhihuRecommendPrecachesFullContent(t *testing.T) {
	t.Parallel()
	const (
		bigQID = "1987654321098765432"
		bigAID = "1987654321098765499"
	)
	var answerDetailHits int
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/feed/topstory/recommend":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"type":"feed","target":{"id":%s,"type":"answer","voteup_count":42,"comment_count":3,"created_time":1797734469,"excerpt":"摘要","content":"<p>预缓存的完整回答正文。</p>","question":{"id":%s,"title":"预缓存测试问题"},"author":{"id":"u1","url_token":"a1","name":"答主"}}}]}`, bigAID, bigQID)
		case "/api/v4/answers/" + bigAID:
			answerDetailHits++
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	cat, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 10})
	if err != nil || len(cat.Cards) != 1 {
		t.Fatalf("BrowseCatalog(recommend) = %+v, err=%v", cat, err)
	}
	ch, err := inst.ReadChapter(ctx, "answer:"+bigAID, "")
	if err != nil {
		t.Fatalf("ReadChapter from precached recommend answer failed: %v", err)
	}
	if len(ch.Paragraphs) == 0 || ch.Paragraphs[0] != "预缓存的完整回答正文。" {
		t.Fatalf("ReadChapter paragraphs = %v, want precached body", ch.Paragraphs)
	}
	if answerDetailHits != 0 {
		t.Fatalf("expected 0 extra /api/v4/answers requests, got %d", answerDetailHits)
	}
}

func TestZhihuImageExtractionAcrossAllCategories(t *testing.T) {
	t.Parallel()
	const (
		qWithImg = "2118024555562390001"
		qImgOnly = "2118024555562390002"
		aID      = "2117923350311850001"
		pinArrID = "2111890485878980001"
		pinHtmID = "2111890485878980002"
		pinRepID = "2111890485878980003"
	)

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/questions/" + qWithImg:
			detailHTML := `<p>请问这个报错是什么原因？如图：</p><figure><noscript><img src="https://pic1.zhimg.com/v2-qbg1_b.png"/></noscript><img src="data:image/svg+xml;utf8,lazy" data-original="https://pic1.zhimg.com/v2-qbg1_r.png"/></figure><p><img src="https://link.zhihu.com/?target=https%3A//pic2.zhimg.com/v2-qbg2_r.jpg"/></p>`
			b, _ := json.Marshal(detailHTML)
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"question","title":"带配图的问题","detail":%s,"answer_count":1,"follower_count":12,"visit_count":340}`, qWithImg, string(b))

		case "/api/v4/questions/" + qImgOnly:
			detailHTML := `<figure><noscript><img src="https://pic3.zhimg.com/v2-qonly_noscript.jpg"/></noscript><img src="data:image/svg+xml;utf8,empty"/></figure>`
			b, _ := json.Marshal(detailHTML)
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"question","title":"纯图片背景问题","detail":%s,"answer_count":1}`, qImgOnly, string(b))

		case "/api/v4/questions/" + qWithImg + "/feeds", "/api/v4/questions/" + qImgOnly + "/feeds":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[{"target":{"id":%s,"type":"answer","voteup_count":10,"content":"<p>回答</p>","author":{"id":"u1","url_token":"a1","name":"答主"}}}]}`, aID)

		case "/api/v4/answers/" + aID:
			ansHTML := `<p>第一段说明</p>` +
				`<figure><noscript><img src="https://pic1.zhimg.com/v2-noscript-only.jpg"/></noscript><img src="data:image/svg+xml;utf8,placeholder"/></figure>` +
				`<figure><noscript><img src="https://pic1.zhimg.com/v2-dup_b.jpg"/></noscript><img src="data:image/svg+xml;utf8,placeholder" data-original="https://pic1.zhimg.com/v2-dup_r.jpg"/></figure>` +
				`<figure><img data-lazy-src="https://pic2.zhimg.com/v2-multi1.png"/><img src="https://link.zhihu.com/?target=https%3A//pic2.zhimg.com/v2-multi2.png"/><figcaption>双图对比</figcaption></figure>`
			b, _ := json.Marshal(ansHTML)
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"answer","voteup_count":99,"content":%s,"question":{"id":%s,"title":"带配图的问题"},"author":{"id":"u1","url_token":"a1","name":"答主"}}`, aID, string(b), qWithImg)

		case "/api/v4/rings/v1/root_tab/recommend_web":
			_, _ = fmt.Fprintf(w, `{"paging":{"is_end":true,"next":""},"data":[`+
				`{"target":{"id":%s,"type":"pin","author":{"id":"u1","url_token":"p1","name":"圈友甲"},"content":[{"type":"text","content":"<p>双图圈子</p>"},{"type":"image","original_url":"https://pic1.zhimg.com/v2-pin-a1_r.jpg","width":1200,"height":900},{"type":"image","url":"//pic1.zhimg.com/v2-pin-a2.jpg","width":900,"height":900}]}},`+
				`{"target":{"id":%s,"type":"pin","author":{"id":"u2","url_token":"p2","name":"圈友乙"},"excerpt_title":"HTML 圈子图片","content_html":"<p>HTML 圈子图片</p><img data-original=\"https://pic2.zhimg.com/v2-pin-html_r.png\"/>"}},`+
				`{"target":{"id":%s,"type":"pin","author":{"id":"u3","url_token":"p3","name":"转发者"},"content":[{"type":"text","content":"转发好图"}],"origin_pin":{"id":"999","author":{"name":"原作者"},"content":[{"type":"text","content":"原帖说明"},{"type":"image","original_url":"https://pic3.zhimg.com/v2-pin-origin_r.jpg","width":800,"height":600}]}}}`+
				`]}`, pinArrID, pinHtmID, pinRepID)

		case "/api/v4/comment_v5/answers/" + aID + "/root_comment":
			_, _ = w.Write([]byte(`{
				"paging":{"is_end":true,"next":""},
				"data":[
					{
						"id":"9101",
						"content":"<p>外链跳转图<a class=\"comment_img\" href=\"https://link.zhihu.com/?target=https%3A//pic1.zhimg.com/v2-cm-redir_r.jpg\">[查看图片]</a></p>",
						"created_time":1797734469,
						"author":{"id":"c1","url_token":"u1","name":"评论一"}
					},
					{
						"id":"9102",
						"content":"<p>嵌套 img 标签<a href=\"https://pic2.zhimg.com/v2-cm-low.jpg\"><img class=\"comment_image\" src=\"data:image/svg+xml,x\" data-original=\"https://pic2.zhimg.com/v2-cm-hd_r.png\"/></a><img src=\"//pic3.zhimg.com/v2-cm-gif.gif\"/></p>",
						"created_time":1797734470,
						"author":{"id":"c2","url_token":"u2","name":"评论二"}
					},
					{
						"id":"9103",
						"content":"结构化字段配图[图片]",
						"content_picture":{"original_url":"https://pic4.zhimg.com/v2-cm-struct_r.webp"},
						"created_time":1797734471,
						"author":{"id":"c3","url_token":"u3","name":"评论三"}
					}
				]
			}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst, _ := compileZhihu(t, mux)
	ctx := context.Background()
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	// 1. Question background detail extracts all images (including redirect-unwrapped URLs and image-only questions).
	qDet, err := inst.Detail(ctx, "question:"+qWithImg)
	if err != nil {
		t.Fatalf("Detail(qWithImg): %v", err)
	}
	if len(qDet.Images) != 2 || qDet.Images[0].URL != "https://pic1.zhimg.com/v2-qbg1_r.png" || qDet.Images[1].URL != "https://pic2.zhimg.com/v2-qbg2_r.jpg" {
		t.Fatalf("question Detail.Images = %+v", qDet.Images)
	}
	if len(qDet.Card.Media) != 2 {
		t.Fatalf("question Detail.Card.Media = %+v", qDet.Card.Media)
	}
	qOnlyDet, err := inst.Detail(ctx, "question:"+qImgOnly)
	if err != nil {
		t.Fatalf("Detail(qImgOnly): %v", err)
	}
	if len(qOnlyDet.Images) != 1 || qOnlyDet.Images[0].URL != "https://pic3.zhimg.com/v2-qonly_noscript.jpg" {
		t.Fatalf("image-only question Detail.Images = %+v", qOnlyDet.Images)
	}

	// 2. Answer chapter handles <noscript> fallback, avoids <noscript> duplication, and extracts multi-img <figure>.
	ansCh, err := inst.ReadChapter(ctx, "answer:"+aID, "")
	if err != nil {
		t.Fatalf("ReadChapter(answer): %v", err)
	}
	wantAnsImgs := []string{
		"https://pic1.zhimg.com/v2-noscript-only.jpg",
		"https://pic1.zhimg.com/v2-dup_r.jpg",
		"https://pic2.zhimg.com/v2-multi1.png",
		"https://pic2.zhimg.com/v2-multi2.png",
	}
	if len(ansCh.Images) != len(wantAnsImgs) {
		t.Fatalf("answer Images = %+v, want %v", ansCh.Images, wantAnsImgs)
	}
	for i, want := range wantAnsImgs {
		if ansCh.Images[i].URL != want {
			t.Fatalf("answer Images[%d] = %q, want %q", i, ansCh.Images[i].URL, want)
		}
	}

	// 3. 圈子 / 想法 (rings) populates CatalogCard.Media across content[], content_html, and reposted origin_pin.
	pinCat, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "pin", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("BrowseCatalog(pin): %v", err)
	}
	if len(pinCat.Cards) != 3 {
		t.Fatalf("pin cards len = %d, want 3", len(pinCat.Cards))
	}
	if len(pinCat.Cards[0].Media) != 2 || pinCat.Cards[0].Media[0].URL != "https://pic1.zhimg.com/v2-pin-a1_r.jpg" || pinCat.Cards[0].Media[1].URL != "https://pic1.zhimg.com/v2-pin-a2.jpg" {
		t.Fatalf("pin[0].Media = %+v", pinCat.Cards[0].Media)
	}
	if pinCat.Cards[1].ContentKind != ContentKindGallery || len(pinCat.Cards[1].Media) != 1 || pinCat.Cards[1].Media[0].URL != "https://pic2.zhimg.com/v2-pin-html_r.png" {
		t.Fatalf("pin[1] (content_html) = %+v", pinCat.Cards[1])
	}
	if pinCat.Cards[2].ContentKind != ContentKindGallery || len(pinCat.Cards[2].Media) != 1 || pinCat.Cards[2].Media[0].URL != "https://pic3.zhimg.com/v2-pin-origin_r.jpg" || !strings.Contains(pinCat.Cards[2].Description, "@原作者：原帖说明") {
		t.Fatalf("pin[2] (origin_pin) = %+v", pinCat.Cards[2])
	}

	// 4. Comments extract link.zhihu.com redirect images, nested <img class="comment_image">, standalone <img>, and structured content_picture.
	cmPage, err := inst.Comments(ctx, "answer:"+aID, "", "", "")
	if err != nil {
		t.Fatalf("Comments: %v", err)
	}
	if len(cmPage.Comments) != 3 {
		t.Fatalf("comments len = %d, want 3", len(cmPage.Comments))
	}
	if got := cmPage.Comments[0]; got.Text != "外链跳转图" || len(got.Images) != 1 || got.Images[0] != "https://pic1.zhimg.com/v2-cm-redir_r.jpg" {
		t.Fatalf("comment[0] = %+v", got)
	}
	if got := cmPage.Comments[1]; got.Text != "嵌套 img 标签" || len(got.Images) != 2 || got.Images[0] != "https://pic2.zhimg.com/v2-cm-hd_r.png" || got.Images[1] != "https://pic3.zhimg.com/v2-cm-gif.gif" {
		t.Fatalf("comment[1] = %+v", got)
	}
	if got := cmPage.Comments[2]; got.Text != "结构化字段配图" || len(got.Images) != 1 || got.Images[0] != "https://pic4.zhimg.com/v2-cm-struct_r.webp" {
		t.Fatalf("comment[2] = %+v", got)
	}
}

func TestZhihuAnswerDetailEnrichesParentQuestionMetadataAndFallback(t *testing.T) {
	t.Parallel()
	const (
		qInline   = "81000001"
		aInline   = "91000001"
		qFallback = "81000002"
		aFallback = "91000002"
	)
	var answerIncludes []string
	var qMetaHits int
	inst, _ := compileZhihu(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v4/answers/" + aInline:
			answerIncludes = append(answerIncludes, r.URL.Query().Get("include"))
			_, _ = w.Write([]byte(`{
				"id":` + aInline + `,
				"excerpt":"这是一条回答摘要",
				"content":"<p>回答正文内容。</p>",
				"voteup_count":288,
				"comment_count":52,
				"favlists_count":98,
				"created_time":1700000000,
				"author":{"id":"u1","name":"答主甲","url_token":"author-a","headline":"数据分析师","avatar_url":"https://pic1.zhimg.com/a.jpg"},
				"question":{
					"id":` + qInline + `,
					"title":"如何评价某项新技术？",
					"detail":"<p>问题背景说明第一行。</p><figure><img data-original=\"https://pic2.zhimg.com/q-bg.jpg\" src=\"https://pic2.zhimg.com/q-bg-small.jpg\"/></figure><p>问题补充第二行。</p>",
					"answer_count":1524,
					"follower_count":3988,
					"visit_count":120000,
					"topics":[{"name":"人工智能"},{"name":"大模型"}]
				},
				"relationship":{"voting":1,"is_favorited":true}
			}`))
		case "/api/v4/answers/" + aFallback:
			answerIncludes = append(answerIncludes, r.URL.Query().Get("include"))
			_, _ = w.Write([]byte(`{
				"id":` + aFallback + `,
				"excerpt":"回答二摘要",
				"content":"<p>回答二正文。</p>",
				"voteup_count":42,
				"comment_count":7,
				"created_time":1700000100,
				"author":{"id":"u2","name":"答主乙","url_token":"author-b","avatar_url":"https://pic1.zhimg.com/b.jpg"},
				"question":{"id":` + qFallback + `,"title":"缺失内联问题元数据测试"}
			}`))
		case "/api/v4/questions/" + qFallback:
			qMetaHits++
			_, _ = w.Write([]byte(`{
				"id":` + qFallback + `,
				"title":"缺失内联问题元数据测试",
				"detail":"<p>通过 fetchQuestionMeta 回退拿到的问题描述。</p>",
				"answer_count":312,
				"follower_count":980,
				"visit_count":45678,
				"topics":[{"name":"产品设计"}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	ctx := context.Background()

	// 1. Answer with inline enriched question metadata (no extra question round-trip needed).
	det1, err := inst.Detail(ctx, "answer:"+aInline)
	if err != nil {
		t.Fatalf("Detail(inline answer): %v", err)
	}
	if len(answerIncludes) == 0 || !strings.Contains(answerIncludes[0], "question.answer_count") || !strings.Contains(answerIncludes[0], "question.detail") {
		t.Fatalf("ANSWER_INCLUDE missing enriched question fields: %v", answerIncludes)
	}
	if det1.Card.WorkID != "question:"+qInline {
		t.Fatalf("det1.Card.WorkID = %q, want question:%s", det1.Card.WorkID, qInline)
	}
	if det1.TotalEpisodeCount != 1524 {
		t.Fatalf("det1.TotalEpisodeCount = %d, want 1524", det1.TotalEpisodeCount)
	}
	if det1.FollowerCount != 3988 {
		t.Fatalf("det1.FollowerCount = %d, want 3988", det1.FollowerCount)
	}
	if det1.EpisodeProgressText != "关注者 3,988 · 被浏览 120,000" {
		t.Fatalf("det1.EpisodeProgressText = %q", det1.EpisodeProgressText)
	}
	if !strings.Contains(det1.QuestionDesc, "问题背景说明第一行。") || !strings.Contains(det1.QuestionDesc, "问题补充第二行。") {
		t.Fatalf("det1.QuestionDesc = %q", det1.QuestionDesc)
	}
	if len(det1.QuestionImages) != 1 || det1.QuestionImages[0].URL != "https://pic2.zhimg.com/q-bg.jpg" {
		t.Fatalf("det1.QuestionImages = %+v", det1.QuestionImages)
	}
	if len(det1.Card.Genres) != 2 || det1.Card.Genres[0] != "人工智能" || det1.Card.Genres[1] != "大模型" {
		t.Fatalf("det1.Card.Genres = %+v", det1.Card.Genres)
	}

	// 2. Answer without inline question.detail / answer_count falls back to fetchQuestionMeta.
	det2, err := inst.Detail(ctx, "answer:"+aFallback)
	if err != nil {
		t.Fatalf("Detail(fallback answer): %v", err)
	}
	if qMetaHits != 1 {
		t.Fatalf("fetchQuestionMeta hits = %d, want 1", qMetaHits)
	}
	if det2.Card.WorkID != "question:"+qFallback {
		t.Fatalf("det2.Card.WorkID = %q, want question:%s", det2.Card.WorkID, qFallback)
	}
	if det2.TotalEpisodeCount != 312 {
		t.Fatalf("det2.TotalEpisodeCount = %d, want 312", det2.TotalEpisodeCount)
	}
	if det2.FollowerCount != 980 {
		t.Fatalf("det2.FollowerCount = %d, want 980", det2.FollowerCount)
	}
	if !strings.Contains(det2.QuestionDesc, "通过 fetchQuestionMeta 回退拿到的问题描述。") {
		t.Fatalf("det2.QuestionDesc = %q", det2.QuestionDesc)
	}
	if det2.EpisodeProgressText != "关注者 980 · 被浏览 45,678" {
		t.Fatalf("det2.EpisodeProgressText = %q", det2.EpisodeProgressText)
	}
}
