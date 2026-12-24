package core

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"douyin/internal/yt"
)

// fakeYTAccountFeeds is fakeYTHiding with subscriptions of the account in use.
type fakeYTAccountFeeds struct{ *fakeYTHiding }

func (f *fakeYTAccountFeeds) Subscriptions(context.Context, string) (yt.FeedPage, error) {
	if a, _ := f.active(); a.ID == "dev-a" {
		return yt.FeedPage{Channels: []yt.SubChannel{{ID: "UCalice", Name: "Alice 的频道"}}}, nil
	}
	return yt.FeedPage{}, nil // Bob subscribes to nothing
}

func (f *fakeYTAccountFeeds) Logout() error { return f.RemoveAccount("dev-a") }

// What one account left in memory must not show under the next (#758).
func TestYouTubeAccountChangeForgetsTheOldAccount(t *testing.T) {
	const accounts = "/api/v1/auth/youtube/accounts/"
	for _, tc := range []struct {
		name, method, path string
		forgets            bool
	}{
		{"switch", "POST", accounts + "dev-b/switch", true},
		{"remove the one in use", "DELETE", accounts + "dev-a", true},
		{"log out", "POST", "/api/v1/auth/youtube/logout", true},
		{"remove another", "DELETE", accounts + "dev-b", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeYTAccountFeeds{&fakeYTHiding{fakeYTAccounts: &fakeYTAccounts{fakeYT: &fakeYT{ws: fakeWatch()}, saved: []yt.SavedAccount{
				{ID: "dev-a", Account: yt.Account{Name: "Alice"}, Active: true},
				{ID: "dev-b", Account: yt.Account{Name: "Bob"}},
			}}}}
			swap(t, &newYTService, func(yt.Config) yt.Service { return fake })
			c := startCore(t, Config{})

			filters := func() int {
				var p FeedPage
				call(t, c, "GET", "/api/v1/modes/youtube/feed?channel=subs", nil, &p)
				return len(p.Filters)
			}
			history := func() []string {
				var p FeedPage
				call(t, c, "GET", "/api/v1/modes/youtube/feed?channel=library", nil, &p)
				if len(p.Shelves) == 0 {
					return nil
				}
				return cardIDs(p.Shelves[0].Items)
			}
			if n := filters(); n != 2 {
				t.Fatalf("Alice's 订阅 has %d filters, want Shorts and 频道", n)
			}
			history()
			call(t, c, "DELETE", "/api/v1/hub/history?"+url.Values{"source": {"youtube"}, "id": {"seenseen001"}}.Encode(), nil, nil)
			if got := history(); !slices.Equal(got, []string{"seenseen002"}) {
				t.Fatalf("Alice's 观看记录 = %q", got)
			}

			if code := call(t, c, tc.method, tc.path, nil, nil); code != http.StatusOK && code != http.StatusNoContent {
				t.Fatalf("HTTP %d", code)
			}
			wantFilters, wantHistory := 2, []string{"seenseen002"}
			if tc.forgets { // Bob is in use now
				wantFilters, wantHistory = 1, []string{"seenseen001", "seenseen002"}
			}
			if n := filters(); n != wantFilters {
				t.Errorf("订阅 has %d filters, want %d", n, wantFilters)
			}
			if got := history(); !slices.Equal(got, wantHistory) {
				t.Errorf("观看记录 = %q, want %q", got, wantHistory)
			}
			if tc.name != "switch" {
				return
			}
			call(t, c, "POST", accounts+"dev-a/switch", nil, nil)
			if got := history(); !slices.Equal(got, []string{"seenseen002"}) {
				t.Errorf("back on Alice, 观看记录 = %q: what Alice removed is back", got)
			}
		})
	}
}

// Past its limit a token cache lets the oldest go, never the page just listed (#758).
func TestYouTubeTokensOutliveTheLimit(t *testing.T) {
	t.Parallel()
	m := &ytMode{}
	page := func(n int) []yt.Video {
		vs := make([]yt.Video, 30)
		for i := range vs {
			vs[i] = yt.Video{ID: fmt.Sprintf("v%d-%d", n, i), FeedbackToken: fmt.Sprintf("t%d-%d", n, i)}
		}
		return vs
	}
	const pages = 80 // 2400 cards
	for n := range pages {
		m.noteTokens(page(n))
		m.noteTokens(page(0)) // the home page, listed again
		for _, p := range []int{n, 0} {
			for _, v := range page(p) {
				if m.tokens.m[v.ID] != v.FeedbackToken {
					t.Fatalf("after page %d, %s has lost its token", n, v.ID)
				}
			}
		}
	}
	if n := len(m.tokens.m); n != 2000 || len(m.tokens.order) != n {
		t.Fatalf("%d tokens kept in an order of %d, want 2000", n, len(m.tokens.order))
	}
	if _, ok := m.tokens.m["v1-0"]; ok {
		t.Fatal("the oldest token is still kept")
	}

	for i := range 600 {
		m.noteComments(fmt.Sprint("v", i), "c")
		m.noteReplyToken(fmt.Sprint("r", i), "r")
	}
	if m.comments.m["v400"] == "" || m.comments.m["v399"] != "" {
		t.Errorf("comment tokens: the last 200 should stay, %d kept", len(m.comments.m))
	}
	if m.replies.m["r100"] == "" || m.replies.m["r99"] != "" {
		t.Errorf("reply tokens: the last 500 should stay, %d kept", len(m.replies.m))
	}
}
