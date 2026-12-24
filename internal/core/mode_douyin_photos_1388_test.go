package core

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
)

// A 图文 post is listed and played for a client that says it shows them, its
// music or silence for its sound; to any other it is not there, and it stays
// out of the history they share (#1388).
func TestDouyinPhotoPosts(t *testing.T) {
	t.Parallel()
	music := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader([]byte("ID3music")))
	}))
	defer music.Close()
	c := startCore(t, Config{})
	post := func(id, song string) dy.Video {
		return dy.Video{ID: id, Desc: id, AuthorID: "sec", Album: &dy.PhotoAlbum{MusicURL: song, Photos: []dy.Photo{
			{URL: "https://p3.douyinpic.com/" + id + "-1.vvic", FallbackURL: "https://p3.douyinpic.com/" + id + "-1.jpeg", W: 1080, H: 1440}, {URL: "https://p3.douyinpic.com/" + id + "-2.webp"},
		}}}
	}
	clip, song, quiet := dy.Video{ID: "clip", Desc: "clip"}, post("song", music.URL+"/m.mp3"), post("quiet", "")
	all := []dy.Video{song, clip, quiet}
	signInTestDY(t, c.env.profileDir)
	a, err := c.modeLocked(ModeDouyin)
	if err != nil {
		t.Fatal(err)
	}
	a.(*dyMode).testAPI = &fakeDYAPI{
		recommend: all, appPages: [][]dy.Video{all}, picksPages: map[int][][]dy.Video{0: {all}}, followPages: [][]dy.Video{all},
		historyPages: [][]dy.Video{all}, selfUser: dy.User{ID: "me"}, likedPages: map[string][][]dy.Video{"me": {all}},
		collectedPages: [][]dy.Video{all}, watchLaterPages: [][]dy.Video{all}, videoPages: [][]dy.Video{all},
		postPages: map[string][][]dy.Video{"sec": {all}}, profiles: map[string]dy.User{"sec": {ID: "sec"}},
	}

	ask := func(photos bool, method, path string, in, out any) int {
		t.Helper()
		body, _ := json.Marshal(in)
		req, _ := http.NewRequest(method, c.Info().APIBaseURL+path, bytes.NewReader(body))
		req.Close = true
		req.Header.Set("Authorization", "Bearer "+c.Info().Token)
		if photos {
			req.Header.Set(photosHeader, "1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}()
		if out != nil && resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return resp.StatusCode
	}
	for _, path := range []string{
		"recommend", "app", "picks", "follow", "history", "author:sec", "mine&filter=tab%3Dlikes",
		"mine&filter=tab%3Dcollect", "mine&filter=tab%3Dwatch_later", "search",
	} {
		for _, photos := range []bool{true, false} {
			var cards []MediaCard
			if path == "search" {
				var got struct{ Sections []SearchSection }
				ask(photos, "GET", "/api/v1/search?mode=douyin&q=x", nil, &got)
				for _, s := range got.Sections {
					cards = append(cards, s.Items...)
				}
			} else {
				var got FeedPage
				ask(photos, "GET", "/api/v1/modes/douyin/feed?channel="+path, nil, &got)
				cards = got.Items
			}
			var ids []string
			for _, card := range cards {
				ids = append(ids, card.ID)
				if card.ID == "song" && (card.Badge != "图文 2" || card.Extra["photoCount"] != float64(2)) {
					t.Fatalf("%s: photo card %+v", path, card)
				}
			}
			want := []string{"clip"}
			if photos {
				want = []string{"song", "clip", "quiet"}
			}
			if !slices.Equal(ids, want) {
				t.Errorf("%s, photos %v: %v, want %v", path, photos, ids, want)
			}
		}
	}

	if code := ask(false, "POST", "/api/v1/play", PlayRequest{Source: ModeDouyin, ID: "song"}, nil); code == http.StatusOK {
		t.Fatal("played a photo post for a client that shows none")
	}
	for id, want := range map[string]string{"song": "ID3music", "quiet": "RIFF"} {
		var s PlaySession
		if code := ask(true, "POST", "/api/v1/play", PlayRequest{Source: ModeDouyin, ID: id}, &s); code != http.StatusOK {
			t.Fatalf("play %s: HTTP %d", id, code)
		}
		if len(s.Photos) != 2 || !strings.Contains(s.Photos[0].URL, "-1.jpeg") || s.Photos[0].Width != 1080 || !s.IsVertical || s.Danmaku.Supported {
			t.Fatalf("session of %s: %+v", id, s)
		}
		resp, err := http.Get(s.StreamURL)
		if err != nil {
			t.Fatal(err)
		}
		sound, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !bytes.HasPrefix(sound, []byte(want)) {
			t.Fatalf("sound of %s: HTTP %d, %d bytes", id, resp.StatusCode, len(sound))
		}
		ask(true, "POST", "/api/v1/play/progress", ProgressReport{Source: ModeDouyin, ID: id, SessionID: s.SessionID, Card: MediaCard{ID: id, Source: ModeDouyin, Title: id}}, nil)
	}
	if got := c.env.hub.Recent(0); len(got) != 0 {
		t.Fatalf("history shared with TVs: %+v", got)
	}
}

// Everyone in 关注 is followed (#267), on a page read on to as well: a TV's
// first page of nothing but 图文 posts leaves the next one's videos so.
func TestDouyinFollowFeedPastAnEmptyPageIsFollowed(t *testing.T) {
	t.Parallel()
	clips := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader([]byte("....ftypisom")))
	}))
	defer clips.Close()
	c := startCore(t, Config{})
	signInTestDY(t, c.env.profileDir)
	a, err := c.modeLocked(ModeDouyin)
	if err != nil {
		t.Fatal(err)
	}
	a.(*dyMode).testAPI = &fakeDYAPI{followPages: [][]dy.Video{
		{{ID: "photos", AuthorID: "sec", Album: &dy.PhotoAlbum{Photos: []dy.Photo{{URL: "https://p3.douyinpic.com/1.jpeg"}}}}},
		{{ID: "clip", AuthorID: "sec", PlayURL: clips.URL + "/v.mp4"}},
	}}
	var page FeedPage
	if code := call(t, c, "GET", "/api/v1/modes/douyin/feed?channel=follow", nil, &page); code != http.StatusOK || len(page.Items) != 1 || page.Items[0].ID != "clip" {
		t.Fatalf("关注: HTTP %d, %+v", code, page.Items)
	}
	var s PlaySession
	if code := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeDouyin, ID: "clip"}, &s); code != http.StatusOK || !s.Actions.Followed {
		t.Fatalf("play: HTTP %d, followed %v", code, s.Actions.Followed)
	}
}
