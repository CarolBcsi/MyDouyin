package plugin

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// xhsFollow1387 is xiaohongshu.com for someone who follows people, two to a
// page of the list.
type xhsFollow1387 struct {
	mu      sync.Mutex
	follows int
	down    bool
	hang    chan struct{} // the list answers once it is closed
	lists   []string      // the cursors asked for
	notes   []string      // the notes asked for
}

func (s *xhsFollow1387) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.hang != nil && strings.HasSuffix(r.URL.Path, "/followings/self") {
		<-s.hang
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	q := r.URL.Query()
	data := `{}`
	switch r.URL.Path {
	case "/api/sns/web/v2/user/me":
		data = `{"guest":true,"user_id":"g1"}`
		if strings.Contains(r.Header.Get("Cookie"), "web_session=s1") {
			data = `{"user_id":"u42","nickname":"me"}`
		}
	case "/api/sns/web/v1/user/followings/self":
		s.lists = append(s.lists, q.Get("cursor"))
		if s.down || q.Get("user_id") != "u42" || q.Get("tab_type") != "all" || q.Get("order") != "2" || r.Header.Get("X-S") == "" {
			_, _ = w.Write([]byte(`{"code":-1,"success":false,"msg":"列表坏了"}`))
			return
		}
		var from int
		_, _ = fmt.Sscanf(q.Get("cursor"), "c%d", &from)
		var users []string
		for i := from; i < min(from+2, s.follows); i++ {
			users = append(users, fmt.Sprintf(`{"user_id":"a%d","xsec_token":"T%d=","nickname":"博主%d","image":"https://sns-avatar-qc.xhscdn.com/a.jpg"}`, i, i, i))
		}
		data = fmt.Sprintf(`{"total":%d,"cursor":"c%d","has_more":%v,"user_list":[%s]}`, s.follows, from+2, from+2 < s.follows, strings.Join(users, ","))
	case "/api/sns/web/v1/user_posted":
		s.notes = append(s.notes, strings.Join([]string{q.Get("user_id"), q.Get("xsec_token"), q.Get("xsec_source"), q.Get("cursor")}, "|"))
		data = `{"cursor":"n2","has_more":true,"notes":[{"note_id":"66f000000000000000000009","xsec_token":"T=","type":"normal","display_title":"` + q.Get("user_id") + `的笔记","user":{"nickname":"x"}}]}`
	}
	_, _ = w.Write([]byte(`{"code":0,"success":true,"data":` + data + `}`))
}

func followTabs1387(t *testing.T, inst *scriptInstance) (ids []string, tabs []FilterOption) {
	t.Helper()
	specs, err := inst.Channels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range specs {
		ids = append(ids, sp.ID)
		if sp.ID == "follow" {
			tabs = sp.Filters[0].Options
			if sp.Filters[0].Key != "author" {
				t.Errorf("filter key = %q", sp.Filters[0].Key)
			}
		}
	}
	return ids, tabs
}

// #1387: 关注 has a tab for each person followed, which shows their notes, and
// asks a guest to sign in.
func TestXHSFollowChannel1387(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &xhsFollow1387{follows: 3}
	inst := openXHSAt(t, s)
	browse := func(author string, page int) (BrowsePage, error) {
		return inst.BrowseCatalog(ctx, BrowseQuery{Kind: "follow", Page: page, Filters: map[string]string{"author": author}})
	}

	if _, tabs := followTabs1387(t, inst); len(tabs) != 1 || tabs[0].Value != "" {
		t.Fatalf("a guest's tabs = %+v", tabs)
	}
	if _, err := browse("", 1); err == nil || !strings.Contains(err.Error(), "请先登录小红书") {
		t.Fatalf("a guest's 关注 = %v, want it to ask to sign in", err)
	}
	if len(s.lists) != 0 {
		t.Fatalf("a guest's list was asked for %d times", len(s.lists))
	}

	if err := inst.ImportCookie("a1=abc; web_session=s1"); err != nil {
		t.Fatal(err)
	}
	ids, tabs := followTabs1387(t, inst)
	if strings.Join(ids, ",") != "explore,follow,video,me" || len(tabs) != 3 || tabs[2] != (FilterOption{Value: "user:a2:T2=", Label: "博主2"}) {
		t.Fatalf("channels = %v, tabs = %+v", ids, tabs)
	}
	followTabs1387(t, inst)
	if got := strings.Join(s.lists, ","); got != ",c2" {
		t.Errorf("list cursors = %q, want each page once: the phones read the channels with every page of notes", got)
	}
	for page := 1; page <= 2; page++ {
		pg, err := browse(tabs[1].Value, page)
		if err != nil || len(pg.Cards) != 1 || pg.Cards[0].Title != "a1的笔记" || !pg.HasMore {
			t.Fatalf("page %d = %+v, %v", page, pg, err)
		}
	}
	if got := strings.Join(s.notes, ","); got != "a1|T1=|pc_followed|,a1|T1=|pc_followed|n2" {
		t.Errorf("notes asked for = %q", got)
	}

	// Following someone in the app reads the list again, of 30 at most.
	s.follows = 90
	if err := inst.Interact(ctx, "user:a9:T9=", InteractFollow, true); err != nil {
		t.Fatal(err)
	}
	if _, tabs = followTabs1387(t, inst); len(tabs) != 30 {
		t.Errorf("%d tabs of 90 followed, want 30", len(tabs))
	}
}

// #1387: a list that fails leaves the other channels, and 关注 says why.
func TestXHSFollowListFails1387(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := &xhsFollow1387{down: true}
	inst := openXHSAt(t, s)
	if err := inst.ImportCookie("a1=abc; web_session=s1"); err != nil {
		t.Fatal(err)
	}
	if ids, tabs := followTabs1387(t, inst); strings.Join(ids, ",") != "explore,follow,video,me" || len(tabs) != 1 {
		t.Fatalf("channels = %v, tabs = %+v", ids, tabs)
	}
	asked := len(s.lists)
	followTabs1387(t, inst)
	if len(s.lists) != asked {
		t.Error("the failing list was asked for again with the next page of the phones")
	}
	q := BrowseQuery{Kind: "follow", Page: 1}
	if _, err := inst.BrowseCatalog(ctx, q); err == nil {
		t.Error("关注 hid that the list failed")
	}
	s.down = false
	if _, err := inst.BrowseCatalog(ctx, q); err == nil || !strings.Contains(err.Error(), "还没有关注") {
		t.Errorf("following no one = %v", err)
	}
	s.follows = 1
	if err := inst.Interact(ctx, "user:a0:T0=", InteractFollow, true); err != nil {
		t.Fatal(err)
	}
	if pg, err := inst.BrowseCatalog(ctx, q); err != nil || len(pg.Cards) != 1 || pg.Cards[0].Title != "a0的笔记" {
		t.Errorf("once the list is back = %+v, %v", pg, err)
	}
}

// #1387: a list that never answers is given up, or 我 would go with it: the
// desktop waits 10 s for the channels. Most of the time here is for signing
// under the race detector.
func TestXHSFollowListHangs1387(t *testing.T) {
	t.Parallel()
	s := &xhsFollow1387{follows: 1, hang: make(chan struct{})}
	inst := openXHSAt(t, s)
	inst.testMaxTimeout = 200 * time.Millisecond
	t.Cleanup(func() { close(s.hang) })
	if err := inst.ImportCookie("a1=abc; web_session=s1"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if specs, err := inst.Channels(ctx); err != nil || len(specs) != 4 {
		t.Fatalf("channels = %+v, %v", specs, err)
	}
}
