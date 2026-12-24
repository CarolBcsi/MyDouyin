package app

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	livepkg "douyin/internal/live"
)

func TestLiveHotBrowseAndPlay1494(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	hot := func(p livepkg.Platform, from, n int) (rooms []livepkg.SearchRoom) {
		for i := from; i < from+n; i++ {
			rooms = append(rooms, livepkg.SearchRoom{
				Platform: p, RoomID: fmt.Sprint(1000 + i), Title: fmt.Sprintf("房间标题%d", i), Anchor: fmt.Sprintf("%s主播%d", livePlatformLabel(p), i),
				Category: "英雄联盟", Cover: fmt.Sprintf("https://cover/%d", i%5), Online: 5160729, State: livepkg.StateLive,
			})
		}
		return rooms
	}
	var failing error
	env.backend.hotFn = func(p livepkg.Platform) dy.Pager[livepkg.SearchRoom] {
		page := 0
		return func() ([]livepkg.SearchRoom, error) {
			if failing != nil {
				return nil, failing
			}
			page++
			switch {
			case p == livepkg.PlatformBili:
				return nil, nil
			case page > 2:
				return nil, nil
			}
			return hot(onOff(p == "", livepkg.PlatformHuya, p), page*20-20, 20), nil
		}
	}
	env.backend.plans["huya:1001"] = livepkg.StreamPlan{
		Platform: livepkg.PlatformHuya, RoomID: "1001", State: livepkg.StateLive, FlvURL: "https://al.flv.huya.com/src/1001.flv",
	}
	env.a.switchMode(modeLive)
	env.settle()
	click := func(label string) {
		t.Helper()
		if err := env.tt.Click(label); err != nil {
			t.Fatalf("%s: %v in %q", label, err, env.tt.Texts())
		}
		env.settle()
	}

	// From an empty pane to a popular room, without typing anything.
	click("逛逛热门直播")
	l := env.a.ml
	for i := range 5 {
		img := image.NewRGBA(image.Rect(0, 0, 160, 90))
		draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{uint8(40 * i), 90, uint8(200 - 30*i), 255}), image.Point{}, draw.Src)
		l.img.m[fmt.Sprintf("https://cover/%d", i)] = &picture{bmp: ui.NewBitmap(img)}
	}
	env.settle()
	if !env.tt.HasText("虎牙主播0") {
		t.Fatalf("no popular rooms: %q", env.tt.Texts())
	}
	click("虎牙主播1")
	if p := env.lastPlayer(); p == nil || p.url != "https://al.flv.huya.com/src/1001.flv" {
		t.Fatalf("clicking a popular room played %+v", p)
	}
	if out := os.Getenv("LIVE_HOT_PNG"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		_ = png.Encode(f, env.tt.Image())
		f.Close()
	}

	// The end of the list brings the next page, then says it is over.
	for range 12 {
		env.tt.Scroll(150, 600, 0, 2000)
		env.settle()
	}
	if len(l.hot.rooms) != 40 || !env.tt.HasText("虎牙主播39") || !env.tt.HasText("没有更多了") {
		t.Fatalf("%d rooms at the end: %q", len(l.hot.rooms), env.tt.Texts())
	}

	// The filter's platform is the list's.
	click("斗鱼")
	if !env.tt.HasText("斗鱼主播0") || env.tt.HasText("虎牙主播0") {
		t.Fatalf("斗鱼: %q", env.tt.Texts())
	}
	click("B站")
	if !env.tt.HasText("暂时没有热门直播") {
		t.Fatalf("empty: %q", env.tt.Texts())
	}

	failing = errors.New("dial tcp: refused")
	click("Twitch")
	if !env.tt.HasText("热门直播加载失败") || !env.tt.HasText("连不上该平台，请检查设置里的海外代理") {
		t.Fatalf("failed: %q", env.tt.Texts())
	}
	failing = nil
	click("重试")
	if !env.tt.HasText("Twitch主播0") {
		t.Fatalf("after 重试: %q", env.tt.Texts())
	}

	click("我的订阅")
	if env.tt.HasText("Twitch主播0") || !env.tt.HasText("开播 0/0") {
		t.Fatalf("back at the subscriptions: %q", env.tt.Texts())
	}
}
