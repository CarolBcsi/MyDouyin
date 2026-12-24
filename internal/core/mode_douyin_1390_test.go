package core

import (
	"fmt"
	"net/url"
	"slices"
	"testing"
	"time"

	"douyin/internal/dy"
)

// postsAPI is an author with a timeline of posts, the newest first, whose
// pages follow Douyin's: from a time down, and from a time up.
type postsAPI struct {
	fakeDYAPI
	pinned, posts []dy.Video
	reads         int
}

func (a *postsAPI) Profile(id string) (dy.User, error) { return dy.User{ID: id, Name: "作者"}, nil }

func (a *postsAPI) Posts(id string) dy.Pager[dy.Video] { return a.PostsFrom(id, 0) }

func (a *postsAPI) PostsFrom(_ string, cursor int64) dy.Pager[dy.Video] {
	at := 0
	if cursor != 0 {
		at = slices.IndexFunc(a.posts, func(v dy.Video) bool { return v.Created.UnixMilli() < cursor })
	}
	return func() ([]dy.Video, error) {
		a.reads++
		if at < 0 || at >= len(a.posts) {
			return nil, nil
		}
		page := a.posts[at:min(at+18, len(a.posts))]
		if at == 0 && cursor == 0 {
			page = append(slices.Clone(a.pinned), page...)
		}
		at += 18
		return page, nil
	}
}

func (a *postsAPI) PostsNewer(_ string, afterMs, _, _ int64) func() ([]dy.Video, bool, error) {
	end := slices.IndexFunc(a.posts, func(v dy.Video) bool { return v.Created.UnixMilli() <= afterMs })
	return func() ([]dy.Video, bool, error) {
		a.reads++
		from := max(end-12, 0)
		page := a.posts[from:end]
		end = from
		return page, end > 0, nil
	}
}

// The creator page opens at the video it was opened from, however far down,
// and reads on both ways (#1390).
func TestDouyinAuthorFeedAt(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	api := &postsAPI{pinned: []dy.Video{{ID: "pin", Pinned: true, Created: now.AddDate(-3, 0, 0), Author: "作者"}}}
	for i := range 600 {
		api.posts = append(api.posts, dy.Video{ID: fmt.Sprint("p", i), Author: "作者", Created: now.Add(-time.Duration(i) * time.Hour)})
	}
	m := newTestDYMode(t, api, true)
	m.fetchVideo = func(id string) (dy.Video, error) { return dy.Video{}, dy.ErrNeedLogin }
	m.videos.put("p500", api.posts[500])
	m.videos.put("pin", api.pinned[0])
	m.videos.put("deleted", dy.Video{ID: "deleted", Created: now.Add(-90*time.Hour - time.Minute)})
	feed := func(cursor, at string) FeedPage {
		t.Helper()
		p, err := m.Feed(t.Context(), FeedQuery{Channel: "author:sec", Cursor: cursor, Filter: url.Values{"at": {at}}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	p := feed("", "p500")
	if p.Hero == nil || p.Items[0].ID != "p500" || p.PrevCursor == "" || api.reads != 1 {
		t.Fatalf("opened at %s, prev %q, after %d reads; want p500 after one", p.Items[0].ID, p.PrevCursor, api.reads)
	}
	if older := feed(p.NextCursor, ""); older.Items[0].ID != "p518" {
		t.Fatalf("older page starts at %s, want p518", older.Items[0].ID)
	}
	newer := feed(p.PrevCursor, "")
	if first, last := newer.Items[0].ID, newer.Items[len(newer.Items)-1].ID; first != "p488" || last != "p499" || newer.PrevCursor == "" || newer.NextCursor != "" {
		t.Fatalf("newer page %s…%s, prev %q, next %q; want p488…p499 with more newer", first, last, newer.PrevCursor, newer.NextCursor)
	}

	for _, at := range []string{"pin", "deleted", "unknown", ""} {
		p := feed("", at)
		if len(p.Items) != 19 || p.Items[0].ID != "pin" || p.Items[1].ID != "p0" || p.PrevCursor != "" {
			t.Fatalf("at %q: %d items from %s, prev %q; want the newest page", at, len(p.Items), p.Items[0].ID, p.PrevCursor)
		}
	}
}
