package app

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// authorLiveApp plays the videos list gives, by a Douyin whose profiles are
// live or not as onAir says.
func authorLiveApp(t *testing.T, onAir *atomic.Bool, list func(*dy.Client) ([]dy.Video, error), body string) (*app, *ui.Tester, func() []string) {
	t.Helper()
	const owner = `{"id_str":"42","sec_uid":"sec-anchor","nickname":"主播甲","web_rid":"9001"}`
	c, asked := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/aweme/v1/web/tab/feed/", "/aweme/v1/web/aweme/related/":
			fmt.Fprint(w, body)
		case "/aweme/v1/web/user/profile/other/":
			id := r.URL.Query().Get("sec_user_id")
			if id == "sec-broken" {
				http.Error(w, "", http.StatusForbidden)
				return
			}
			if id == "sec-anchor" && onAir.Load() {
				fmt.Fprintf(w, `{"user":{"sec_uid":"sec-anchor","uid":"42","nickname":"主播甲","live_status":1,"room_id_str":"123","room_data":%q}}`, `{"id_str":"123","status":2,"owner":`+owner+`}`)
				return
			}
			fmt.Fprintf(w, `{"user":{"sec_uid":%q,"nickname":"作者","live_status":0}}`, id)
		case "/webcast/room/web/enter/":
			fmt.Fprint(w, `{"data":{"data":[{"id_str":"123","status":2,"title":"直播间","owner":`+owner+`,"stream_url":{"hls_pull_url":"https://example.test/live.m3u8"}}]}}`)
		default:
			http.NotFound(w, r)
		}
	})
	vs, err := list(c)
	if err != nil {
		t.Fatal(err)
	}
	p := &page{title: "推荐", done: true}
	for _, v := range vs {
		s := &slot{v: v}
		ready(t, s)
		p.list = append(p.list, s)
	}
	a := withRoots(&app{c: c, pages: []*page{p}, posted: make(chan func(), 32), openLive: func(context.Context, string, bool) (players, error) {
		vp, err := ui.NewVideoPlayer(still{})
		return players{vp: vp}, err
	}})
	now := time.Now()
	a.now = func() time.Time { return now }
	tt := newTester(a)
	tt.Move(300, 610) // the controls show
	tt.Frame()
	return a, tt, func() []string {
		var ids []string
		for _, u := range asked() {
			if u.Path == "/aweme/v1/web/user/profile/other/" {
				ids = append(ids, u.Query().Get("sec_user_id"))
			}
		}
		return slices.Compact(ids) // the client may ask again when refused
	}
}

func awemeBy(id, author, room string) string {
	return fmt.Sprintf(`{"aweme_id":%q,"author":{"nickname":"主播甲","sec_uid":%q%s},"video":{"play_addr":{"url_list":["https://x/aweme/v1/play/?id=%s"]}}}`, id, author, room, id)
}

func awemeReply(items ...string) string {
	return `{"status_code":0,"has_more":0,"aweme_list":[` + strings.Join(items, ",") + `]}`
}

// 推荐 says whose authors are live: the avatar shows it, moves, and opens the
// room; one off the air by then says so and keeps the video (#1385).
func TestLiveAuthorsAvatarOpensTheirRoom(t *testing.T) {
	t.Parallel()
	var onAir atomic.Bool
	onAir.Store(true)
	a, tt, asked := authorLiveApp(t, &onAir, func(c *dy.Client) ([]dy.Video, error) { return c.Feed() },
		awemeReply(awemeBy("v1", "sec-anchor", `,"room_id":7722125731014429450`), awemeBy("v2", "sec-anchor", `,"room_id":0`)))
	now := a.now()
	a.now = func() time.Time { return now.Add(time.Minute) }
	tt.Frame()
	if !tt.HasText("观看主播甲的直播") || !tt.HasText("直播") {
		t.Fatalf("no live avatar: %q", tt.Texts())
	}
	if ids := asked(); len(ids) != 0 {
		t.Fatalf("asked for profiles %q, which the feed made needless", ids)
	}

	stage := a.shownVideo()
	if err := tt.Click("观看主播甲的直播"); err != nil {
		t.Fatal(err)
	}
	drain(t, a, func() bool { return a.shownVideo() != stage })
	if v := a.shownVideo().v; v.Live == nil || v.Live.WebRID != "9001" {
		t.Fatalf("the avatar opened %+v, want room 9001", v)
	}
	a.back()
	tt.Move(300, 611)
	tt.Frame()
	var home string
	a.openAuthorFn = func(_ *page, _, id string) { home = id }
	if err := tt.Click("@主播甲"); err != nil || home != "sec-anchor" {
		t.Fatalf("the name opened %q (%v), want the author's page", home, err)
	}

	onAir.Store(false)
	a.now = func() time.Time { return now.Add(time.Hour) } // the feed's word is all there is again
	tt.Frame()
	if err := tt.Click("观看主播甲的直播"); err != nil {
		t.Fatal(err)
	}
	drain(t, a, func() bool { return a.toast != "" })
	tt.Frame()
	if !tt.HasText("主播已下播") || a.shownVideo() != stage {
		t.Fatalf("still on the video %v: %q", a.shownVideo() == stage, tt.Texts())
	}
	a.now = func() time.Time { return now.Add(3 * time.Hour) }
	tt.Frame()
	if tt.HasText("观看主播甲的直播") || !tt.HasText("TA的作品") {
		t.Fatalf("the avatar still shows them live: %q", tt.Texts())
	}
}

// Where the list does not say, only the video being watched has its author
// looked up, seldom, and not at all for a while after a refusal.
func TestAuthorLiveIsAskedSeldom(t *testing.T) {
	t.Parallel()
	var onAir atomic.Bool
	onAir.Store(true)
	a, tt, asked := authorLiveApp(t, &onAir, func(c *dy.Client) ([]dy.Video, error) { return c.Related("v0")() },
		awemeReply(awemeBy("v1", "sec-anchor", ""), awemeBy("v2", "sec-2", ""), awemeBy("v3", "sec-broken", ""), awemeBy("v4", "sec-4", "")))
	p, now := a.cur(), a.now()
	at := func(i int, after time.Duration, want ...string) {
		t.Helper()
		p.idx = i
		tt.Frame() // on the stage from now
		now = now.Add(after)
		a.now = func() time.Time { return now }
		tt.Frame()
		for deadline := time.Now().Add(2 * time.Second); len(asked()) < len(want) && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		time.Sleep(20 * time.Millisecond) // for one too many
		for len(a.posted) > 0 {
			(<-a.posted)()
		}
		tt.Frame()
		if got := asked(); !slices.Equal(got, want) {
			t.Fatalf("video %d after %v: asked for %q, want %q", i+1, after, got, want)
		}
	}
	a.now = func() time.Time { return now }
	at(0, time.Second)
	at(0, 3*time.Second, "sec-anchor")
	if !tt.HasText("观看主播甲的直播") {
		t.Fatalf("no live avatar: %q", tt.Texts())
	}
	at(1, 10*time.Second, "sec-anchor")
	at(0, 10*time.Second, "sec-anchor") // known
	at(1, 20*time.Second, "sec-anchor", "sec-2")
	a.paused = true
	at(2, time.Minute, "sec-anchor", "sec-2")
	a.paused = false
	at(2, time.Minute, "sec-anchor", "sec-2", "sec-broken")
	if a.toast != "" {
		t.Fatalf("a failed look says %q", a.toast)
	}
	at(3, 5*time.Minute, "sec-anchor", "sec-2", "sec-broken")
	at(3, 6*time.Minute, "sec-anchor", "sec-2", "sec-broken", "sec-4")
}

// The live avatar moves by repainting alone, and rests while the video is
// paused or the window is out of sight.
func TestLiveAvatarMotionRests(t *testing.T) {
	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "v1", Author: "主播甲", AuthorID: "sec-anchor", AuthorRoom: "123"}
	ready(t, p.list[0])
	a := withRoots(&app{pages: []*page{p}})
	builds := 0
	tt := ui.NewTester(func(c *ui.Context) {
		builds++
		ui.Box(c).Fill().Background(ui.RGB(0, 0, 0)).Children(func() { a.rail(c, p, p.list[0], 700, 1, true) })
	}, 200, 760)
	tt.Frame()
	moves := func() bool {
		before := slices.Clone(tt.Image().Pix)
		tt.Advance(400 * time.Millisecond)
		return !slices.Equal(before, tt.Image().Pix)
	}
	built := builds
	if !moves() || builds != built {
		t.Fatalf("playing: moves %v, view built %d more times", tt.FramePending(), builds-built)
	}
	tt.SetWindowHidden(true)
	if moves() {
		t.Error("moves in a hidden window")
	}
	tt.SetWindowHidden(false)
	a.paused = true
	tt.Frame()
	if moves() || tt.FramePending() {
		t.Error("moves while the video is paused")
	}
}
