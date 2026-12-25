package plugin

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func cardIDs(cards []CatalogCard) []string {
	ids := make([]string, len(cards))
	for i, c := range cards {
		ids[i] = c.ID
	}
	return ids
}

// 主页 shows what the user voted up, found in their timeline past pages
// without a vote, and their 收藏夹 with everything in them (#1569).
func TestZhihuMyPage1569(t *testing.T) {
	t.Parallel()
	act := func(verb, kind string, id int) string {
		return fmt.Sprintf(`{"verb":%q,"created_time":1797734469,"target":{"id":%d,"type":%q,"title":"标题 %d","question":{"id":9,"title":"问题"},"author":{"name":"答主"},"content":"<p>正文 %d</p>"}}`, verb, id, kind, id, id)
	}
	timeline := [][]string{
		{act("ANSWER_CREATE", "answer", 1), act("QUESTION_FOLLOW", "question", 2)},
		{act("MEMBER_CREATE_ARTICLE", "article", 3)},
		{act("ANSWER_VOTE_UP", "answer", 11), act("ANSWER_CREATE", "answer", 4), act("MEMBER_VOTEUP_ARTICLE", "article", 12),
			act("ANSWER_VOTE_UP", "answer", 13), act("ANSWER_VOTE_UP", "answer", 14), act("ANSWER_VOTE_UP", "answer", 15)},
		{act("ANSWER_VOTE_UP", "answer", 16)},
	}
	const folder = 45
	answer := func(id int) string {
		return fmt.Sprintf(`{"id":%d,"type":"answer","excerpt":"摘要","content":"<p>正文 %d</p>","question":{"id":9,"title":"问题"},"author":{"name":"答主"}}`, id, id)
	}
	inst, _ := compileZhihu(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/v4/me":
			fmt.Fprint(w, `{"id":"u1","url_token":"alice","name":"测试员"}`)
		case "/api/v3/moments/alice/activities":
			at, _ := strconv.Atoi(q.Get("after_id"))
			fmt.Fprintf(w, `{"data":[%s],"paging":{"is_end":%t,"next":"https://www.zhihu.com/api/v3/moments/alice/activities?after_id=%d"}}`,
				strings.Join(timeline[at], ","), at == len(timeline)-1, at+1)
		case "/api/v4/members/alice/favlists":
			fmt.Fprint(w, `{"data":[{"id":77,"title":"读过的好文","item_count":45}],"paging":{"is_end":true}}`)
		case "/api/v4/collections/77/items":
			from, _ := strconv.Atoi(q.Get("offset"))
			n, _ := strconv.Atoi(q.Get("limit"))
			var items []string
			for id := from; id < min(from+n, folder); id++ {
				switch id {
				case 30: // an article names its column, and is not it
					items = append(items, `{"content":{"id":130,"type":"article","title":"文章","column":{"id":"c1","type":"column","title":"专栏"},"author":{"name":"答主"}}}`)
				case 31: // what the feeds drop as an ad stays: the user put it here
					items = append(items, `{"content":`+strings.Replace(answer(131), `{"id"`, `{"ad_info":{"id":1},"is_ad":true,"id"`, 1)+`}`)
				default:
					items = append(items, `{"content":`+answer(100+id)+`}`)
				}
			}
			fmt.Fprintf(w, `{"data":[%s],"paging":{"is_end":%t}}`, strings.Join(items, ","), from+n >= folder)
		case "/api/v4/answers/101":
			fmt.Fprint(w, answer(101))
		default:
			http.NotFound(w, r)
		}
	}))
	ctx := context.Background()

	if _, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "me"}); err == nil || !strings.Contains(err.Error(), "登录") {
		t.Fatalf("signed out, 主页 = %v, want to be asked to sign in", err)
	}
	if err := inst.ImportCookie(`z_c0="tok"; d_c0="dc0|1"`); err != nil {
		t.Fatal(err)
	}

	liked := BrowseQuery{Kind: "me", Limit: 15, Page: 1, Filters: map[string]string{"tab": "liked"}}
	first, err := inst.BrowseCatalog(ctx, liked)
	if want := []string{"answer:11", "article:12", "answer:13", "answer:14", "answer:15"}; err != nil || !slices.Equal(cardIDs(first.Cards), want) || !first.HasMore {
		t.Fatalf("赞同 = %v more %v, %v; want %v and more", cardIDs(first.Cards), first.HasMore, err, want)
	}
	if area := first.Cards[0].Area; !strings.HasPrefix(area, "测试员 赞同了回答") {
		t.Errorf("an answer the user voted up says %q", area)
	}
	liked.Page = 2
	second, err := inst.BrowseCatalog(ctx, liked)
	if err != nil || !slices.Equal(cardIDs(second.Cards), []string{"answer:16"}) || second.HasMore {
		t.Fatalf("赞同 page 2 = %v more %v, %v", cardIDs(second.Cards), second.HasMore, err)
	}

	saved, err := inst.BrowseCatalog(ctx, BrowseQuery{Kind: "me", Limit: 15, Filters: map[string]string{"tab": "saved"}})
	if err != nil || len(saved.Cards) != 1 || saved.Cards[0].ID != "favlist:77" || saved.Cards[0].Title != "读过的好文" {
		t.Fatalf("收藏 = %+v, %v", saved.Cards, err)
	}
	seen := map[string]bool{}
	for page, more := 1, true; more; page++ {
		res, err := inst.BrowseCatalog(ctx, BrowseQuery{Page: page, Limit: 24, Filters: map[string]string{"list": "favlist:77"}})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Cards {
			seen[c.ID] = true
		}
		more = res.HasMore
	}
	if len(seen) != folder || !seen["article:130"] || !seen["answer:131"] {
		t.Errorf("the folder lists %d of its %d: the article %v, the ad %v", len(seen), folder, seen["article:130"], seen["answer:131"])
	}

	// A phone or TV opens the folder's card as a work.
	det, err := inst.Detail(ctx, "favlist:77")
	if err != nil || det.Card.Title != "读过的好文" {
		t.Fatalf("Detail(folder) = %+v, %v", det.Card, err)
	}
	eps, err := inst.AllEpisodes(ctx, "favlist:77")
	if err != nil || len(eps) != folder {
		t.Fatalf("the folder opens with %d answers, %v", len(eps), err)
	}
	ch, err := inst.ReadChapter(ctx, "favlist:77", "answer:101")
	if err != nil || !slices.Contains(ch.Paragraphs, "正文 101") || ch.NextID != "answer:102" || ch.PrevID != "answer:100" {
		t.Fatalf("ReadChapter in the folder = %+v, %v", ch, err)
	}
}
