// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func compileZhihuWithProfile(t *testing.T, handler http.Handler, profileDir string) *scriptInstance {
	t.Helper()
	sub, err := fs.Sub(builtinFS, "builtin/zhihu")
	if err != nil {
		t.Fatalf("fs.Sub builtin/zhihu: %v", err)
	}
	m, err := readManifestFromFS(sub, true, "")
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	if !m.HasCapability(CapSettings) {
		t.Fatalf("zhihu manifest missing CapSettings capability: %v", m.Capabilities)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cp, err := compilePluginFS(m, sub)
	if err != nil {
		t.Fatalf("compile zhihu plugin: %v", err)
	}
	inst, err := newScriptInstance(m, RuntimeConfig{BaseURL: srv.URL, ProfileDir: profileDir}, nil, cp)
	if err != nil {
		t.Fatalf("newScriptInstance: %v", err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	return inst
}

func TestZhihuAdblockHardAdsAndAutoRefill(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	recommendFetches := 0
	followFetches := 0

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/v3/feed/topstory/recommend":
			recommendFetches++
			pageNum := r.URL.Query().Get("page_number")
			if pageNum == "2" {
				_, _ = w.Write([]byte(`{
					"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v3/feed/topstory/recommend?page_number=3"},
					"data":[
						{"type":"feed","target":{"id":9000001003,"type":"answer","voteup_count":50,"excerpt":"第二页正常回答 A","question":{"id":8000001003,"title":"第二页正常问题 A"},"author":{"id":"u3","url_token":"a3","name":"答主3"}}},
						{"type":"feed","target":{"id":9000001004,"type":"answer","voteup_count":60,"excerpt":"第二页正常回答 B","question":{"id":8000001004,"title":"第二页正常问题 B"},"author":{"id":"u4","url_token":"a4","name":"答主4"}}},
						{"type":"feed","target":{"id":9000001005,"type":"article","title":"第二页正常专栏 C","voteup_count":70,"excerpt":"专栏摘要","author":{"id":"u5","url_token":"a5","name":"作者5"}}}
					]
				}`))
				return
			}
			// Page 1: 5 different hard ads + only 2 clean items -> triggers auto-refill to page 2!
			_, _ = w.Write([]byte(`{
				"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v3/feed/topstory/recommend?page_number=2"},
				"data":[
					{"type":"feed_advert","ad_json":"{\"id\":101}","target":{"id":9000009001,"type":"answer","excerpt":"硬广一","question":{"id":8000009001,"title":"硬广一"}}},
					{"type":"feed","ad_info":{"ad_id":"202"},"target":{"id":9000009002,"type":"answer","excerpt":"硬广二","question":{"id":8000009002,"title":"硬广二"}}},
					{"type":"feed","feed_specific":{"is_ad":true},"target":{"id":9000009003,"type":"answer","excerpt":"硬广三","question":{"id":8000009003,"title":"硬广三"}}},
					{"type":"feed","badge":{"text":"商业推广"},"target":{"id":9000009004,"type":"article","title":"商业推广文章","excerpt":"推广"}},
					{"type":"feed","target":{"id":9000009005,"type":"answer","excerpt":"广告主回答","question":{"id":8000009005,"title":"品牌广告主"},"author":{"id":"ad1","name":"品牌官方号","is_advertiser":true}}},
					{"type":"feed","target":{"id":9000001001,"type":"answer","voteup_count":100,"excerpt":"第一页正常回答 1","question":{"id":8000001001,"title":"第一页正常问题 1"},"author":{"id":"u1","url_token":"a1","name":"答主1"}}},
					{"type":"feed","target":{"id":9000001002,"type":"answer","voteup_count":200,"excerpt":"第一页正常回答 2","question":{"id":8000001002,"title":"第一页正常问题 2"},"author":{"id":"u2","url_token":"a2","name":"答主2"}}}
				]
			}`))

		case "/api/v3/moments":
			followFetches++
			if r.URL.Query().Get("page") == "2" {
				_, _ = w.Write([]byte(`{
					"paging":{"is_end":true,"next":""},
					"data":[
						{"type":"feed","verb":"ANSWER_CREATE","actors":[{"name":"关注答主B"}],"target":{"id":9100002,"type":"answer","excerpt":"关注页第二页回答","question":{"id":8100002,"title":"关注问题 B"},"author":{"id":"f2","url_token":"f2","name":"关注答主B"}}},
						{"type":"feed","verb":"ANSWER_CREATE","actors":[{"name":"关注答主C"}],"target":{"id":9100003,"type":"answer","excerpt":"关注页第二页回答 C","question":{"id":8100003,"title":"关注问题 C"},"author":{"id":"f3","url_token":"f3","name":"关注答主C"}}}
					]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v3/moments?page=2"},
				"data":[
					{"type":"brand_card","brand_info":{"id":"b1"},"target":{"id":9100099,"type":"answer","question":{"id":8100099,"title":"关注流品牌特约"}}},
					{"type":"feed","verb":"ANSWER_CREATE","actors":[{"name":"关注答主A"}],"target":{"id":9100001,"type":"answer","excerpt":"关注页正常回答","question":{"id":8100001,"title":"关注问题 A"},"author":{"id":"f1","url_token":"f1","name":"关注答主A"}}}
				]
			}`))

		case "/api/v3/feed/topstory/hot-lists/total":
			_, _ = w.Write([]byte(`{
				"data":[
					{"card_id":"Q_7000001","detail_text":"3000 万热度","target":{"id":7000001,"type":"question","title":"正常热榜话题一","excerpt":"正常摘要","answer_count":120}},
					{"card_id":"Q_7000099","ad_json":"{\"slot\":3}","detail_text":"热推","target":{"id":7000099,"type":"question","title":"热榜硬广占位","excerpt":"品牌宣传","answer_count":5}},
					{"card_id":"A_888","detail_text":"品牌特约","target":{"title":"双十一大促主会场","link":{"url":"https://promo.example.com/campaign"}}},
					{"card_id":"Q_7000002","detail_text":"2000 万热度","target":{"id":7000002,"type":"question","title":"正常热榜话题二","excerpt":"正常摘要二","answer_count":88}}
				]
			}`))

		case "/api/v4/search_v3":
			_, _ = w.Write([]byte(`{
				"paging":{"is_end":true,"next":""},
				"data":[
					{"type":"search_advert","object":{"id":6000099,"type":"advert","title":"搜索竞价广告"}},
					{"type":"search_result","object":{"id":6000098,"type":"paid_column_ad","title":"推广付费专栏广告"}},
					{"type":"search_result","highlight":{"title":"Go 并发设计模式","description":"纯技术文章"},"object":{"id":6000001,"type":"article","title":"Go 并发设计模式","voteup_count":300,"author":{"name":"技术作者","url_token":"tech"}}}
				]
			}`))

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst := compileZhihuWithProfile(t, mux, t.TempDir())
	ctx := context.Background()
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	// 1. Recommend drops all 5 hard ads and auto-refills from page 2 (2 fetches -> 5 clean cards).
	recPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 12})
	if err != nil {
		t.Fatalf("BrowseCatalog(recommend): %v", err)
	}
	if len(recPage.Cards) != 5 {
		t.Fatalf("recommend clean cards = %d (%+v), want 5 after auto-refill", len(recPage.Cards), recPage.Cards)
	}
	if !recPage.HasMore {
		t.Fatal("recommend should keep HasMore=true from page 2 next cursor")
	}
	for _, c := range recPage.Cards {
		if strings.Contains(c.Title, "硬广") || strings.Contains(c.Title, "推广") || strings.Contains(c.Title, "广告") {
			t.Fatalf("hard ad leaked into recommend: %+v", c)
		}
	}
	mu.Lock()
	gotRecFetches := recommendFetches
	mu.Unlock()
	if gotRecFetches != 2 {
		t.Fatalf("recommend auto-refill fetches = %d, want 2", gotRecFetches)
	}

	// 2. Follow drops brand_card and auto-refills from page 2 (2 fetches -> 3 clean cards).
	followPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "follow", Page: 1, Limit: 12})
	if err != nil {
		t.Fatalf("BrowseCatalog(follow): %v", err)
	}
	if len(followPage.Cards) != 3 {
		t.Fatalf("follow clean cards = %d (%+v), want 3 after auto-refill", len(followPage.Cards), followPage.Cards)
	}
	mu.Lock()
	gotFollowFetches := followFetches
	mu.Unlock()
	if gotFollowFetches != 2 {
		t.Fatalf("follow auto-refill fetches = %d, want 2", gotFollowFetches)
	}

	// 3. Hot list drops ad_json & external promotional slots, preserving only real Zhihu questions.
	hotPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "hot", Page: 1, Limit: 20})
	if err != nil {
		t.Fatalf("BrowseCatalog(hot): %v", err)
	}
	if len(hotPage.Cards) != 2 || hotPage.Cards[0].ID != "question:7000001" || hotPage.Cards[1].ID != "question:7000002" {
		t.Fatalf("hot cards = %+v, want only 7000001 and 7000002", hotPage.Cards)
	}

	// 4. Search drops search_advert & paid_column_ad.
	searchPage, err := inst.BrowseCatalog(ctx, BrowseQuery{Query: "Go 并发", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("BrowseCatalog(search): %v", err)
	}
	if len(searchPage.Cards) != 1 || searchPage.Cards[0].ID != "article:6000001" {
		t.Fatalf("search cards = %+v, want only article:6000001", searchPage.Cards)
	}
}

func TestZhihuAdblockShillAnswersDropStripAndZeroFalsePositives(t *testing.T) {
	t.Parallel()
	const (
		qid        = "2118024555562399900"
		mcnAid     = "2117923350311859001"
		eduAid     = "2117923350311859002"
		comboAid   = "2117923350311859003"
		normalAid1 = "2117923350311859010"
		normalAid2 = "2117923350311859011"
		normalAid3 = "2117923350311859012"
	)

	mcnHTML := `<p>先聊聊选人体工学椅的三个核心参数。</p>` +
		`<figure><img data-original="https://pic1.zhimg.com/v2-chair-ergo-diagram.png" data-rawwidth="1000" data-rawheight="500"/><figcaption>腰托结构示意图</figcaption></figure>` +
		`<p>戳下方链接即可购买同款，领券立减 200 元：</p>` +
		`<a class="MCNLinkCard" data-mcn-id="mcn_888" data-za-detail-view-path-module="MCNLinkCard" href="https://link.zhihu.com/?target=https%3A%2F%2Fu.jd.com%2Fabc12345"><div class="MCNLinkCard-card"><img src="https://pic1.zhimg.com/v2-shill-product.jpg"/><span>某某大牌人体工学椅 京东返佣</span></div></a>` +
		`<figure class="RichText-Ecommerce"><a href="https://xg.zhihu.com/plugin/goods/999"><img src="https://pic1.zhimg.com/v2-shill-goods-fig.jpg"/></a></figure>` +
		`<p>预算有限也可以去线下门店试坐后再决定。</p>`

	eduHTML := `<p>入门编程建议先从官方教程和小型命令行项目做起。</p>` +
		`<figure><img data-original="https://pic1.zhimg.com/v2-study-roadmap.png" data-rawwidth="800" data-rawheight="400"/><figcaption>学习路线图</figcaption></figure>` +
		`<p>👇点击下方卡片，0元领取知乎知学堂 Python 实战训练营名额：</p>` +
		`<div class="RichText-EduCard" data-za-detail-view-path-module="EduCard"><div class="EduCard-inner"><div class="EduCard-thumb"><img src="https://pic1.zhimg.com/v2-edu-banner.jpg"/></div><a href="https://link.zhihu.com/?target=https%3A%2F%2Fwww.zhihu.com%2Fxen%2Fmarket%2Ftraining%2F666">0元领取 Python 训练营</a></div></div>` +
		`<p>坚持每天写 30 分钟代码效果最好。</p>`

	comboHTML := `<p>很多人问 AI 剪辑怎么学，名额有限限时免费领取体验课：</p>` +
		`<div class="RichText-LinkCardContainer"><a class="LinkCard" href="https://example.com/landing" data-text="限时免费体验课">点击卡片免费领课</a></div>`

	normalTechHTML := `<p>我平时主要写 Python 和 Go，买技术书一般在京东自营下单，第二天就能送到。</p>` +
		`<figure><img data-original="https://pic1.zhimg.com/v2-normal-bench.png" data-rawwidth="1200" data-rawheight="600"/><figcaption>Python 3.12 性能对比图</figcaption></figure>` +
		`<div class="RichText-LinkCardContainer"><a class="LinkCard" href="https://github.com/python/cpython" data-text="CPython 官方源码仓库">CPython 官方源码仓库</a></div>` +
		`<p>另外京东自营的售后体验确实省心，跟卖课软广完全无关。</p>`

	mustMarshal := func(s string) string {
		b, _ := json.Marshal(s)
		return string(b)
	}

	var mu sync.Mutex
	questionFeedCalls := 0

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/api/v3/feed/topstory/recommend":
			_, _ = fmt.Fprintf(w, `{
				"paging":{"is_end":true,"next":""},
				"data":[
					{"type":"feed","target":{"id":%s,"type":"answer","voteup_count":500,"excerpt":"带货回答","mcn_info":{"id":"m1"},"content":%s,"question":{"id":%s,"title":"怎么选电脑椅？"},"author":{"id":"u1","url_token":"shill1","name":"好物测评君"}}},
					{"type":"feed","target":{"id":%s,"type":"answer","voteup_count":420,"excerpt":"卖课回答","attachment":{"type":"edu"},"content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u2","url_token":"shill2","name":"知学堂导师"}}},
					{"type":"feed","target":{"id":%s,"type":"answer","voteup_count":888,"excerpt":"我平时主要写 Python，在京东自营买书体验不错","content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u3","url_token":"dev1","name":"普通程序员"}}}
				]
			}`, mcnAid, mustMarshal(mcnHTML), qid, eduAid, mustMarshal(eduHTML), qid, normalAid1, mustMarshal(normalTechHTML), qid)

		case "/api/v4/questions/" + qid + "/feeds":
			questionFeedCalls++
			if r.URL.Query().Get("page") == "2" {
				_, _ = fmt.Fprintf(w, `{
					"paging":{"is_end":true,"next":""},
					"data":[
						{"target":{"id":%s,"type":"answer","voteup_count":300,"excerpt":"第二页正常回答 2","content":"<p>第二页正常回答正文 2。</p>","question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u4","url_token":"dev2","name":"程序员二号"}}},
						{"target":{"id":%s,"type":"answer","voteup_count":250,"excerpt":"第二页正常回答 3","content":"<p>第二页正常回答正文 3。</p>","question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u5","url_token":"dev3","name":"程序员三号"}}}
					]
				}`, normalAid2, qid, normalAid3, qid)
				return
			}
			_, _ = fmt.Fprintf(w, `{
				"paging":{"is_end":false,"next":"https://www.zhihu.com/api/v4/questions/%s/feeds?page=2"},
				"data":[
					{"target":{"id":%s,"type":"answer","voteup_count":500,"excerpt":"带货摘要","content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u1","url_token":"shill1","name":"好物测评君"}}},
					{"target":{"id":%s,"type":"answer","voteup_count":420,"excerpt":"卖课摘要","content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u2","url_token":"shill2","name":"知学堂导师"}}},
					{"target":{"id":%s,"type":"answer","voteup_count":310,"excerpt":"训练营摘要","content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u6","url_token":"shill3","name":"体验课推广"}}},
					{"target":{"id":%s,"type":"answer","voteup_count":888,"excerpt":"我平时主要写 Python，在京东自营买书体验不错","content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u3","url_token":"dev1","name":"普通程序员"}}}
				]
			}`, qid, mcnAid, mustMarshal(mcnHTML), qid, eduAid, mustMarshal(eduHTML), qid, comboAid, mustMarshal(comboHTML), qid, normalAid1, mustMarshal(normalTechHTML), qid)

		case "/api/v4/answers/" + mcnAid:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"answer","voteup_count":500,"content":%s,"question":{"id":%s,"title":"怎么选电脑椅？"},"author":{"id":"u1","url_token":"shill1","name":"好物测评君"}}`, mcnAid, mustMarshal(mcnHTML), qid)

		case "/api/v4/answers/" + eduAid:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"answer","voteup_count":420,"content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u2","url_token":"shill2","name":"知学堂导师"}}`, eduAid, mustMarshal(eduHTML), qid)

		case "/api/v4/answers/" + normalAid1:
			_, _ = fmt.Fprintf(w, `{"id":%s,"type":"answer","voteup_count":888,"content":%s,"question":{"id":%s,"title":"如何自学 Python？"},"author":{"id":"u3","url_token":"dev1","name":"普通程序员"}}`, normalAid1, mustMarshal(normalTechHTML), qid)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	inst := compileZhihuWithProfile(t, mux, t.TempDir())
	ctx := context.Background()
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	// 1. Default mode ("drop_answer"): recommend drops MCN & Edu shill answers, keeps normal Python/JD answer untouched.
	rec, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("BrowseCatalog(recommend): %v", err)
	}
	if len(rec.Cards) != 1 || rec.Cards[0].ID != "answer:"+normalAid1 {
		t.Fatalf("recommend in drop_answer mode = %+v, want only normal answer %s", rec.Cards, normalAid1)
	}

	// 2. Default mode ("drop_answer"): question:<qid> catalog drops all 3 shill answers AND auto-refills page 2!
	qCat, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "question:" + qid}, Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("BrowseCatalog(question): %v", err)
	}
	if len(qCat.Cards) != 3 {
		t.Fatalf("question catalog in drop_answer mode = %d cards (%+v), want 3 (1 from p1 + 2 auto-refilled from p2)", len(qCat.Cards), qCat.Cards)
	}
	for _, c := range qCat.Cards {
		if c.ID == "answer:"+mcnAid || c.ID == "answer:"+eduAid || c.ID == "answer:"+comboAid {
			t.Fatalf("shill answer leaked into question catalog: %+v", c)
		}
	}
	mu.Lock()
	gotQFetches := questionFeedCalls
	mu.Unlock()
	if gotQFetches != 2 {
		t.Fatalf("question catalog auto-refill fetches = %d, want 2", gotQFetches)
	}

	// 3. AllEpisodes(question:<qid>) also drops all 3 shill answers in drop_answer mode.
	eps, err := inst.AllEpisodes(ctx, "question:"+qid)
	if err != nil {
		t.Fatalf("AllEpisodes(question): %v", err)
	}
	if len(eps) != 3 {
		t.Fatalf("AllEpisodes in drop_answer mode = %+v, want 3 clean answers", eps)
	}

	// 4. Zero false positives: ReadChapter on normal tech answer preserves all paragraphs, GitHub LinkCard, and diagram image.
	normCh, err := inst.ReadChapter(ctx, "answer:"+normalAid1, "")
	if err != nil {
		t.Fatalf("ReadChapter(normal): %v", err)
	}
	normText := strings.Join(normCh.Paragraphs, "\n")
	if !strings.Contains(normText, "Python") || !strings.Contains(normText, "京东自营") || !strings.Contains(normText, "CPython 官方源码仓库") {
		t.Fatalf("normal tech answer was altered:\n%s", normText)
	}
	if len(normCh.Images) != 1 || normCh.Images[0].URL != "https://pic1.zhimg.com/v2-normal-bench.png" {
		t.Fatalf("normal tech answer images = %+v, want v2-normal-bench.png", normCh.Images)
	}

	// 5. Switch to "strip_cards" via CallAction: answers stay in list, but ReadChapter strips MCN/Edu cards, product images, and CTA lines!
	res, err := inst.CallAction(ctx, "shill_answer_mode", map[string]string{"key": "shill_answer_mode", "value": "strip_cards"})
	if err != nil {
		t.Fatalf("CallAction(strip_cards): %v", err)
	}
	if !res.Reload || res.Schema == nil {
		t.Fatalf("expected reload=true & schema from CallAction, got %+v", res)
	}

	qCatStrip, err := inst.BrowseCatalog(ctx, BrowseQuery{Filters: map[string]string{"list": "question:" + qid}, Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("BrowseCatalog(question, strip_cards): %v", err)
	}
	if len(qCatStrip.Cards) != 4 {
		t.Fatalf("question catalog in strip_cards mode = %d cards, want all 4 page-1 answers kept", len(qCatStrip.Cards))
	}

	// ReadChapter on MCN answer: keeps normal body & diagram image, strips MCNLinkCard, ecommerce figure, product images, and CTA line!
	mcnCh, err := inst.ReadChapter(ctx, "answer:"+mcnAid, "")
	if err != nil {
		t.Fatalf("ReadChapter(mcn): %v", err)
	}
	mcnText := strings.Join(mcnCh.Paragraphs, "\n")
	if !strings.Contains(mcnText, "三个核心参数") || !strings.Contains(mcnText, "线下门店试坐") {
		t.Fatalf("MCN answer normal body paragraphs lost:\n%s", mcnText)
	}
	if strings.Contains(mcnText, "京东返佣") || strings.Contains(mcnText, "戳下方链接") {
		t.Fatalf("MCN card or CTA leaked into chapter text:\n%s", mcnText)
	}
	if len(mcnCh.Images) != 1 || mcnCh.Images[0].URL != "https://pic1.zhimg.com/v2-chair-ergo-diagram.png" {
		t.Fatalf("MCN answer images = %+v, want ONLY normal diagram (no product ad images)", mcnCh.Images)
	}

	// ReadChapter on Zhixuetang Edu answer: keeps normal body & roadmap image, strips nested RichText-EduCard, banner image, and CTA line!
	eduCh, err := inst.ReadChapter(ctx, "answer:"+eduAid, "")
	if err != nil {
		t.Fatalf("ReadChapter(edu): %v", err)
	}
	eduText := strings.Join(eduCh.Paragraphs, "\n")
	if !strings.Contains(eduText, "官方教程") || !strings.Contains(eduText, "每天写 30 分钟") {
		t.Fatalf("Edu answer normal body paragraphs lost:\n%s", eduText)
	}
	if strings.Contains(eduText, "0元领取") || strings.Contains(eduText, "点击下方卡片") || strings.Contains(eduText, "训练营") {
		t.Fatalf("Edu card or CTA leaked into chapter text:\n%s", eduText)
	}
	if len(eduCh.Images) != 1 || eduCh.Images[0].URL != "https://pic1.zhimg.com/v2-study-roadmap.png" {
		t.Fatalf("Edu answer images = %+v, want ONLY normal roadmap image (no edu banner)", eduCh.Images)
	}

	// 6. Switch to "off": ad cards are no longer stripped.
	if _, err := inst.CallAction(ctx, "shill_answer_mode", map[string]string{"key": "shill_answer_mode", "value": "off"}); err != nil {
		t.Fatalf("CallAction(off): %v", err)
	}
	eduOffCh, err := inst.ReadChapter(ctx, "answer:"+eduAid, "")
	if err != nil {
		t.Fatalf("ReadChapter(edu, off): %v", err)
	}
	if len(eduOffCh.Images) != 2 {
		t.Fatalf("in off mode expected both roadmap & edu banner images, got %+v", eduOffCh.Images)
	}
}

func TestZhihuAdblockSettingsSaltPaywallKeywordsAndStats(t *testing.T) {
	t.Parallel()
	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v3/feed/topstory/recommend":
			_, _ = w.Write([]byte(`{
				"paging":{"is_end":true,"next":""},
				"data":[
					{"type":"feed_advert","ad_json":"{\"id\":1}","target":{"id":9200099,"type":"answer","question":{"id":8200099,"title":"硬广"}}},
					{"type":"feed","target":{"id":9200001,"type":"answer","is_locked":true,"need_pay":true,"paid_info":{"is_paid":false},"excerpt":"未解锁盐选故事节选","content":"<p>盐选试读</p><div class=\"KMPaidCard\">开通盐选解锁</div>","question":{"id":8200001,"title":"盐选付费故事：深宫奇案"},"author":{"id":"s1","url_token":"salt1","name":"盐选故事会"}}},
					{"type":"feed","target":{"id":9200002,"type":"answer","excerpt":"教你做副业变现月入过万","question":{"id":8200002,"title":"普通人如何搞副业变现？"},"author":{"id":"s2","url_token":"mcn_guy","name":"某某MCN矩阵号"}}},
					{"type":"feed","target":{"id":9200003,"type":"answer","excerpt":"扎实聊一聊数据库索引原理","question":{"id":8200003,"title":"B+ 树为什么适合磁盘存储？"},"author":{"id":"s3","url_token":"db_eng","name":"数据库工程师"}}}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	profileDir := t.TempDir()
	inst := compileZhihuWithProfile(t, mux, profileDir)
	ctx := context.Background()
	if err := inst.ImportCookie(`z_c0="test_zc0"; d_c0="test_dc0|1"`); err != nil {
		t.Fatalf("ImportCookie: %v", err)
	}

	// 1. Initial SettingsSchema exposes all 5 declarative fields with exact defaults.
	schema, err := inst.SettingsSchema(ctx)
	if err != nil {
		t.Fatalf("SettingsSchema: %v", err)
	}
	if len(schema.Sections) != 1 || len(schema.Sections[0].Fields) != 5 {
		t.Fatalf("unexpected settings schema structure: %+v", schema)
	}
	fields := schema.Sections[0].Fields
	if fields[0].Key != "block_hard_ads" || !fields[0].BoolValue {
		t.Fatalf("block_hard_ads default = %+v", fields[0])
	}
	if fields[1].Key != "shill_answer_mode" || fields[1].Value != "drop_answer" || len(fields[1].Options) != 3 {
		t.Fatalf("shill_answer_mode default = %+v", fields[1])
	}
	if fields[2].Key != "block_salt_paywall" || fields[2].BoolValue {
		t.Fatalf("block_salt_paywall default = %+v", fields[2])
	}
	if fields[3].Key != "blocked_keywords" || fields[3].Value != "" {
		t.Fatalf("blocked_keywords default = %+v", fields[3])
	}
	if fields[4].Key != "reset_stats" || fields[4].Kind != SettingKindButton {
		t.Fatalf("reset_stats field = %+v", fields[4])
	}

	// 2. Default state: hard ad dropped (1 blocked), salt paywall KEPT (default false), keyword item KEPT -> 3 cards.
	p1, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("BrowseCatalog(1): %v", err)
	}
	if len(p1.Cards) != 3 {
		t.Fatalf("default recommend len = %d (%+v), want 3 (salt paywall kept by default)", len(p1.Cards), p1.Cards)
	}
	schemaAfter1, err := inst.SettingsSchema(ctx)
	if err != nil {
		t.Fatalf("SettingsSchema(after 1): %v", err)
	}
	if !strings.Contains(schemaAfter1.Sections[0].Description, "已累计过滤 1 条推广内容") {
		t.Fatalf("expected blockedCount=1 in schema description, got %q", schemaAfter1.Sections[0].Description)
	}

	// 3. Turn on block_salt_paywall + add blocked_keywords via CallAction.
	resSalt, err := inst.CallAction(ctx, "block_salt_paywall", map[string]string{"key": "block_salt_paywall", "value": "true"})
	if err != nil || !resSalt.Reload || resSalt.Schema == nil || !resSalt.Schema.Sections[0].Fields[2].BoolValue {
		t.Fatalf("CallAction(block_salt_paywall) = %+v, err=%v", resSalt, err)
	}
	resKw, err := inst.CallAction(ctx, "blocked_keywords", map[string]string{"key": "blocked_keywords", "value": "副业变现，某某MCN"})
	if err != nil || !resKw.Reload || resKw.Schema == nil || resKw.Schema.Sections[0].Fields[3].Value != "副业变现，某某MCN" {
		t.Fatalf("CallAction(blocked_keywords) = %+v, err=%v", resKw, err)
	}

	// 4. Recommend now drops hard ad + salt paywall + keyword match, leaving ONLY the clean DB answer!
	p2, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "recommend", Page: 1, Limit: 10})
	if err != nil {
		t.Fatalf("BrowseCatalog(2): %v", err)
	}
	if len(p2.Cards) != 1 || p2.Cards[0].ID != "answer:9200003" {
		t.Fatalf("recommend after salt+keywords = %+v, want only answer:9200003", p2.Cards)
	}

	// 5. Blocked counter incremented (1 from p1 + 3 from p2 = 4) and resets cleanly via reset_stats.
	schemaAfter2, err := inst.SettingsSchema(ctx)
	if err != nil {
		t.Fatalf("SettingsSchema(after 2): %v", err)
	}
	if !strings.Contains(schemaAfter2.Sections[0].Description, "已累计过滤 4 条推广内容") {
		t.Fatalf("expected blockedCount=4 in schema description, got %q", schemaAfter2.Sections[0].Description)
	}

	resReset, err := inst.CallAction(ctx, "reset_stats", map[string]string{"key": "reset_stats"})
	if err != nil || resReset.Schema == nil || !strings.Contains(resReset.Schema.Sections[0].Description, "已累计过滤 0 条推广内容") {
		t.Fatalf("CallAction(reset_stats) = %+v, err=%v", resReset, err)
	}

	// 6. Persistence across fresh instance reload sharing the same ProfileDir.
	inst2 := compileZhihuWithProfile(t, mux, profileDir)
	persisted, err := inst2.SettingsSchema(ctx)
	if err != nil {
		t.Fatalf("persisted SettingsSchema: %v", err)
	}
	if !persisted.Sections[0].Fields[2].BoolValue || persisted.Sections[0].Fields[3].Value != "副业变现，某某MCN" {
		t.Fatalf("settings did not persist across reload: %+v", persisted.Sections[0].Fields)
	}
}
