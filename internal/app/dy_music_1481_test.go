package app

import (
	"errors"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

func shotMusic1481(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("MYDOUYIN_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func clickMusic1481(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %s: %v; screen %q", label, err, tt.Texts())
	}
}

func remix1481() dy.Music {
	return dy.Music{ID: "77", Title: "晚风 (Remix)", Author: "阿木", Duration: 71 * time.Second, URLs: []string{"https://a.example/77.mp3"}}
}

// The music of a video shows at its bottom right: heard alone, the video waits
// and plays on after; saved, it goes to the account, and back if Douyin
// refuses. 清屏 hides it, and the next video ends it.
func TestDyMusicOverTheVideo1481(t *testing.T) {
	t.Parallel()
	feed := stub("推荐", 2)
	for i, s := range feed.list {
		s.v = dy.Video{ID: string(rune('1' + i)), Author: "作者", Desc: "傍晚的海边", Music: remix1481(), Mix: dy.Mix{ID: "m1", Name: "海边日记", Episode: 2, Updated: 8}}
	}
	var tr fakeXMAudioTracker
	sent := make(chan bool, 4)
	var refuse error
	a := withRoots(&app{pages: []*page{feed}, signedIn: true, posted: make(chan func(), 16), openMusicTrack: tr.open,
		setMusicSaved: func(id string, on bool) error {
			if id != "77" {
				t.Errorf("saved %q", id)
			}
			sent <- on
			return refuse
		}})
	a.setVolume(1, false)
	tt := newTester(a)
	tt.Move(500, 400)
	tt.Frame()
	shotMusic1481(t, tt, "1481-video")
	chip, ok := tt.Find("晚风 (Remix) · 阿木")
	mix, mixOK := tt.Find("合集 · 海边日记 · 第2集，更新至第8集")
	more, _ := tt.Find("更多")
	if !ok || !mixOK || chip.X < mix.X+mix.W || chip.X+chip.W > more.X {
		t.Fatalf("music %+v, series %+v, rail %+v", chip, mix, more)
	}

	clickMusic1481(t, tt, "听配乐")
	waitFor(t, a, tt, func() bool { p := tr.last(); return p != nil && p.Playing() })
	if !a.paused || tr.last().url != "https://a.example/77.mp3" {
		t.Fatalf("video paused %v, opened %q", a.paused, tr.last().url)
	}
	clickMusic1481(t, tt, "停止听配乐")
	if a.paused || !tr.last().closed || a.dyMusic.now != nil {
		t.Fatalf("after stopping: paused %v, closed %v", a.paused, tr.last().closed)
	}
	clickMusic1481(t, tt, "听配乐")
	waitFor(t, a, tt, func() bool { return tr.last().Playing() })
	a.toggle() // the user plays the video: never both
	tt.Frame()
	if a.paused || !tr.last().closed {
		t.Fatalf("the video plays over its music: closed %v", tr.last().closed)
	}
	clickMusic1481(t, tt, "听配乐")
	waitFor(t, a, tt, func() bool { return tr.last().Playing() })
	a.step(1)
	tt.Frame()
	if !tr.last().closed {
		t.Fatal("the music goes on over the next video")
	}

	tt.Move(501, 400)
	clickMusic1481(t, tt, "收藏音乐")
	waitFor(t, a, tt, func() bool { return !a.dyMusic.busy["77"] })
	if on := <-sent; !on || !a.musicSaved(remix1481()) {
		t.Fatalf("sent %v", on)
	}
	refuse = errors.New("拒绝")
	clickMusic1481(t, tt, "取消收藏音乐")
	waitFor(t, a, tt, func() bool { return !a.dyMusic.busy["77"] })
	if on := <-sent; on || !a.musicSaved(remix1481()) || !tt.HasText("取消收藏音乐没成功：拒绝") {
		t.Fatalf("refused: sent %v, saved %v, screen %q", on, a.musicSaved(remix1481()), tt.Texts())
	}

	a.setClear(true)
	tt.Frame()
	if tt.HasText("晚风 (Remix) · 阿木") {
		t.Fatal("清屏 shows the music")
	}
}

// 我的收藏 › 音乐 lists the account's music and plays it on from one to the
// next, past one taken down, and stops as the page is left.
func TestDyMusicSavedList1481(t *testing.T) {
	t.Parallel()
	client := newDyDramaAppClient(t, func(r *http.Request) string {
		if r.URL.Path == "/aweme/v1/web/music/listcollection/" {
			return `{"status_code":0,"cursor":20,"has_more":0,"mc_list":[
				{"id_str":"1","title":"第一首","author":"甲","duration":60,"status":1,"play_url":{"url_list":["https://a.example/1.mp3"]}},
				{"id_str":"2","title":"没了的歌","author":"乙","duration":60,"status":0,"play_url":{"url_list":["https://a.example/2.mp3"]}},
				{"id_str":"3","title":"第三首","author":"丙","duration":200,"status":1,"play_url":{"url_list":["https://a.example/3.mp3"]}}]}`
		}
		return `{"status_code":0}`
	})
	var tr fakeXMAudioTracker
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, c: client, signedIn: true, me: dy.User{ID: "sec-me", Name: "我自己"},
		posted: make(chan func(), 64), openMusicTrack: tr.open, setMusicSaved: func(string, bool) error { return nil }})
	a.mine = map[string]*page{"作品": stub("作品", 1), "收藏": {title: "收藏", next: client.Collected(), grid: true, restart: client.Collected, covers: portraitCovers}}
	a.mine["作品"].grid = true
	a.setVolume(1, false)
	tt := newTester(a)
	a.showMine("收藏")
	tt.Frame()
	clickMusic1481(t, tt, "音乐")
	waitFor(t, a, tt, func() bool { return tt.HasText("第一首") && tt.HasText("已下架") && tt.HasText("第三首") })

	clickMusic1481(t, tt, "第一首")
	waitFor(t, a, tt, func() bool { p := tr.last(); return p != nil && p.Playing() })
	shotMusic1481(t, tt, "1481-list")
	first := tr.last()
	clickMusic1481(t, tt, "暂停音乐")
	if first.Playing() {
		t.Fatal("still plays once paused")
	}
	clickMusic1481(t, tt, "继续播放音乐")
	first.mu.Lock()
	first.ended = true
	first.mu.Unlock()
	waitFor(t, a, tt, func() bool { return tr.last().url == "https://a.example/3.mp3" && tr.last().Playing() })
	if !first.closed {
		t.Fatal("two at once")
	}
	clickMusic1481(t, tt, "上一首")
	waitFor(t, a, tt, func() bool { return tr.last().url == "https://a.example/1.mp3" && tr.last().Playing() })

	stuck := tr.last() // short of its end, never saying it ended
	stuck.Seek(stuck.Duration() - 100*time.Millisecond)
	waitFor(t, a, tt, func() bool { return tr.last().url == "https://a.example/3.mp3" && tr.last().Playing() })

	resume := a.pausePlayback() // 老板键
	if tr.last().Playing() || resume == nil {
		t.Fatal("老板键 leaves the music on")
	}
	resume()
	if !tr.last().Playing() {
		t.Fatal("not resumed")
	}
	clickMusic1481(t, tt, "全部")
	if !tr.last().closed || a.dyMusic.now != nil {
		t.Fatal("the music goes on off its page")
	}
}

// 单曲循环 plays a music again once it ends, in a list and over a video alike.
// 上一首 and 下一首 still change it, 顺序播放 goes on to the next, and the
// choice outlives a restart.
func TestDyMusicLoop1481(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	track := func(id, title string) dy.Music {
		return dy.Music{ID: id, Title: title, URLs: []string{"https://a.example/" + id + ".mp3"}}
	}
	feed := stub("推荐", 1)
	feed.list[0].v = dy.Video{ID: "1", Author: "作者", Desc: "傍晚的海边", Music: remix1481()}
	var tr fakeXMAudioTracker
	a := withRoots(&app{pages: []*page{feed}, posted: make(chan func(), 64), settingsFile: file, openMusicTrack: tr.open})
	stubOfflineServices(a)
	t.Cleanup(func() { stopSettingsSave(a) })
	a.dyMusicState().local = []dy.Music{track("1", "第一首"), track("2", "第二首")}
	a.setVolume(1, false)
	tt := newTester(a)
	plays := func(id string) func() bool {
		return func() bool {
			p := tr.last()
			return p != nil && p.url == "https://a.example/"+id+".mp3" && p.Playing()
		}
	}
	// again ends the music and waits for the same player to start over.
	again := func() {
		t.Helper()
		p := tr.last()
		p.Seek(30 * time.Second)
		p.setEnded(true)
		waitFor(t, a, tt, func() bool { return p.Playing() && !p.Ended() && p.Position() == 0 })
		if tr.last() != p || p.closed {
			t.Fatal("another music took over")
		}
	}

	a.openLocalMusic()
	tt.Frame()
	clickMusic1481(t, tt, "第一首")
	waitFor(t, a, tt, plays("1"))
	if !tt.HasText("顺序播放") {
		t.Fatalf("顺序播放 is not the default: %q", tt.Texts())
	}
	clickMusic1481(t, tt, "单曲循环")
	tt.Frame()
	if tt.HasText("顺序播放") || !tt.HasText("单曲循环") {
		t.Fatalf("the bar does not say 单曲循环: %q", tt.Texts())
	}
	shotMusic1481(t, tt, "1481-loop")
	again()
	again() // and is still watched

	// The toast of 单曲循环 may reach over 下一首 in a wide font: it goes first.
	tt.Move(600, 300)
	for range 10 {
		tt.Advance(time.Second)
		tt.Frame()
	}
	clickMusic1481(t, tt, "下一首")
	waitFor(t, a, tt, plays("2"))
	clickMusic1481(t, tt, "上一首")
	waitFor(t, a, tt, plays("1"))
	again()
	clickMusic1481(t, tt, "单曲循环")
	tr.last().setEnded(true)
	waitFor(t, a, tt, plays("2"))

	clickMusic1481(t, tt, "单曲循环")
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(file)
	if !next.dyMusic.loop {
		t.Fatal("单曲循环 is forgotten by a restart")
	}

	a.back()
	tt.Move(500, 400)
	tt.Frame()
	clickMusic1481(t, tt, "听配乐")
	waitFor(t, a, tt, plays("77"))
	shotMusic1481(t, tt, "1481-video-loop")
	again()
	clickMusic1481(t, tt, "单曲循环")
	tr.last().setEnded(true)
	waitFor(t, a, tt, func() bool { return a.dyMusic.now == nil })
	if a.paused {
		t.Fatal("the video does not go on after its music")
	}
}

// Signed out, music is kept on this computer, and the sidebar's 我的收藏 opens it.
func TestDyMusicVisitor1481(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	var tr fakeXMAudioTracker
	open := func() (*app, *ui.Tester) {
		a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 16), settingsFile: file, openMusicTrack: tr.open})
		return a, newTester(a)
	}
	a, _ := open()
	a.toggleMusicSaved(remix1481())
	a, tt := open()
	a.openDyMineFromDock("收藏", "登录后可查看我的收藏")
	tt.Frame()
	clickMusic1481(t, tt, "晚风 (Remix)")
	waitFor(t, a, tt, func() bool { p := tr.last(); return p != nil && p.Playing() })
	clickMusic1481(t, tt, "取消收藏音乐")
	a.back()
	tt.Frame()
	if !tr.last().closed {
		t.Fatal("the music goes on once the page is left")
	}
	if a, _ = open(); a.musicSaved(remix1481()) {
		t.Fatal("still saved after a restart")
	}
}
