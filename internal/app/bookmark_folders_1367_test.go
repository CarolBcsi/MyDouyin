package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
	"douyin/internal/hub"
	"douyin/internal/plugin"
)

func clickAll(t *testing.T, tt interface {
	Click(string) error
	Frame()
	Texts() []string
}, labels ...string) {
	t.Helper()
	for _, l := range labels {
		if err := tt.Click(l); err != nil {
			t.Fatalf("click %q: %v; texts=%q", l, err, tt.Texts())
		}
		tt.Frame()
	}
}

// A folder made from the picker takes works of several platforms; the folder,
// platform and 视频/图文 filters stack; removing and deleting keep the
// bookmarks (#1367).
func TestBookmarkFolders1367(t *testing.T) {
	a := newHubApp(t)
	hub.RegisterSource("xhs", "小红书")
	a.hub.SaveBookmark(hub.Item{Source: hub.Bili, ID: "BV1", Title: "B站视频", Duration: time.Minute})
	a.hub.SaveBookmark(hub.Item{Source: "xhs", ID: "n1", Title: "小红书图文", ContentKind: plugin.ContentKindGallery})
	a.hub.SaveBookmark(hub.Item{Source: hub.Douyin, ID: "1", Title: "抖音旧图文"})
	a.hub.SaveBookmark(hub.Item{Source: hub.Douyin, ID: "2", Title: "抖音视频", Duration: time.Minute})
	tt := newTester(a)
	tt.SetSize(1280, 820)
	a.openHubBookmarks()
	tt.Frame()
	shows := func(when string, want ...string) {
		t.Helper()
		for _, title := range []string{"B站视频", "小红书图文", "抖音旧图文", "抖音视频"} {
			if in := strings.Contains(strings.Join(want, "\n"), title); tt.HasText(title) != in {
				t.Fatalf("%s: %q shown = %v; texts=%q", when, title, !in, tt.Texts())
			}
		}
	}

	clickAll(t, tt, "选择本地收藏夹 B站视频", "收藏夹名称")
	tt.Type("a")
	tt.Frame()
	clickAll(t, tt, "确认") // the name typed is the folder meant
	if fs := a.hub.Folders(); len(fs) != 1 || fs[0].Name != "a" || len(fs[0].Items) != 1 {
		t.Fatalf("folders = %+v", fs)
	}
	for _, title := range []string{"小红书图文", "抖音旧图文"} {
		clickAll(t, tt, "选择本地收藏夹 "+title)
		id := a.hub.Folders()[0].ID
		if a.bookmarkPick.selected[id] {
			t.Fatal("the folder is checked for a work not in it")
		}
		a.bookmarkPick.selected[id] = true
		clickAll(t, tt, "确认")
	}

	clickAll(t, tt, "只看图文")
	shows("图文", "小红书图文", "抖音旧图文")
	clickAll(t, tt, "只看视频")
	shows("视频", "B站视频", "抖音视频")
	clickAll(t, tt, "a")
	shows("视频 in a", "B站视频")
	clickAll(t, tt, "只看图文", "抖音")
	shows("图文 of 抖音 in a", "抖音旧图文")

	clickAll(t, tt, "移出收藏夹 抖音旧图文")
	if n := a.hub.BookmarkCount(); n != 4 {
		t.Fatalf("taking a work out of a folder left %d bookmarks", n)
	}
	clickAll(t, tt, "重命名收藏夹")
	a.hubUI.folderName = "看完再看"
	clickAll(t, tt, "保存")
	if fs := a.hub.Folders(); fs[0].Name != "看完再看" || len(fs[0].Items) != 2 {
		t.Fatalf("renamed = %+v", fs)
	}
	clickAll(t, tt, "删除收藏夹", "确认删除", "全部类型")
	a.hubUI.bookmarkFilter = ""
	tt.Frame()
	if len(a.hub.Folders()) != 0 {
		t.Fatal("folder not deleted")
	}
	shows("after deleting the folder", "B站视频", "小红书图文", "抖音旧图文", "抖音视频")
}

// A work of a plugin that is not installed says so and stays on the panel,
// rather than being asked of 抖音.
func TestBookmarkOfMissingPlugin1367(t *testing.T) {
	a := newHubApp(t)
	a.hub.SaveBookmark(hub.Item{Source: "gone-plugin", ID: "n1", Title: "没有插件的笔记"})
	tt := newTester(a)
	tt.SetSize(1280, 820)
	a.openHubBookmarks()
	tt.Frame()
	clickAll(t, tt, "没有插件的笔记")
	if !a.hubUI.open || a.mode != modeDouyin {
		t.Fatalf("open=%v mode=%v", a.hubUI.open, a.mode)
	}
	if !tt.HasText("「gone-plugin」插件没有启用，在「设置 → 插件市场」安装后就能打开") {
		t.Fatalf("no explanation: %q", tt.Texts())
	}
}

func TestDouyinBookmarkKind1367(t *testing.T) {
	a := newHubApp(t)
	for _, tc := range []struct {
		v    dy.Video
		want string
	}{
		{dy.Video{ID: "v", PlayURL: "https://x/v.mp4", Duration: time.Second}, "video"},
		{dy.Video{ID: "p", AwemeType: 68, Album: &dy.PhotoAlbum{Photos: []dy.Photo{{URL: "https://x/1.jpg"}}}}, plugin.ContentKindGallery},
	} {
		s := &slot{v: tc.v}
		a.toggleDouyinLocalBookmark(s)
		if bm := a.hub.Bookmarks()[0]; bm.ID != tc.v.ID || bm.ContentKind != tc.want {
			t.Errorf("bookmark = %+v, want kind %q", bm, tc.want)
		}
		a.toggleDouyinLocalBookmark(s)
	}
}

// Renders 本地收藏 with folders; runs only with DY_HUB_SHOT=dir.
func TestBookmarkFoldersShot1367(t *testing.T) {
	dir := os.Getenv("DY_HUB_SHOT")
	if dir == "" {
		t.Skip("no DY_HUB_SHOT")
	}
	a := newHubApp(t)
	hub.RegisterSource("xhs", "小红书")
	items := []hub.Item{
		{Source: hub.Douyin, ID: "d1", Title: "猫猫大战扫地机器人，全程高能", Author: "喵星日常", Cover: "tall:#e07a5f", Duration: 45 * time.Second},
		{Source: hub.Bili, ID: "BV1", Title: "【4K】这可能是今年最好的动画短片，看完久久不能平静", Author: "动画研究所", Cover: "wide:#3d5a80", Duration: 12 * time.Minute, Progress: 3 * time.Minute},
		{Source: "xhs", ID: "n1", Title: "京都赏樱攻略：三天两夜怎么走", Author: "旅行家", Cover: "poster:#ef476f", ContentKind: "gallery"},
		{Source: hub.Douyin, ID: "d2", Title: "胶片里的老城", Author: "旅行日记", Cover: "tall:#457b9d", ContentKind: "gallery"},
		{Source: "gone-plugin", ID: "g1", Title: "插件卸载后留下的收藏", Author: "作者", Cover: "poster:#6d597a"},
		{Source: hub.YouTube, ID: "yt1", Title: "How CPUs work, explained simply", Author: "Tech Explained", Cover: "wide:#264653", Duration: 18 * time.Minute},
	}
	fa, _ := a.hub.CreateFolder("a")
	fb, _ := a.hub.CreateFolder("旅行")
	for _, n := range []string{"动画", "学习资料", "一个名字比较长的收藏夹看看会不会挤", "做饭"} {
		a.hub.CreateFolder(n)
	}
	for i, it := range items {
		a.hub.SetBookmarkFolders(it, map[int][]string{0: {fa.ID}, 1: {fa.ID}, 2: {fa.ID, fb.ID}, 3: {fa.ID, fb.ID}, 4: {fa.ID}}[i])
	}
	pics := make(chan func(), 64)
	a.img = newImages(fakeCover, func(fn func()) { pics <- fn })
	tt := newTester(a)
	for _, dark := range []bool{true, false} {
		a.orbit.theme = onOff(dark, "dark", "light")
		theme := onOff(dark, "dark", "light")
		for _, size := range []struct {
			name string
			w, h int
		}{{"wide", 1280, 820}, {"narrow", 760, 640}} {
			tt.SetSize(size.w, size.h)
			name := func(what string) string { return filepath.Join(dir, "1367-"+what+"-"+size.name+"-"+theme+".png") }
			a.openHubBookmarks()
			for _, src := range []hub.Source{hub.Bili, hub.YouTube} {
				*a.hubImages(src) = *newImages(fakeCover, func(fn func()) { pics <- fn })
			}
			a.hubUI.bookmarkFolder, a.hubUI.bookmarkKind = "", bookmarkAllKinds
			settle(tt, pics)
			shoot(t, tt, name("all"))
			a.hubUI.bookmarkFolder, a.hubUI.bookmarkKind = fa.ID, bookmarkGraphics
			settle(tt, pics)
			shoot(t, tt, name("folder-graphic"))
			a.hubUI.folderEdit = bookmarkFolderDelete
			settle(tt, pics)
			shoot(t, tt, name("delete"))
			a.hubUI.folderEdit = bookmarkFolderIdle
			a.openBookmarkPicker(items[2], nil)
			settle(tt, pics)
			shoot(t, tt, name("picker"))
			a.bookmarkPick.open = false
		}
	}
}

// B站's player saves its video to 本地收藏 without an account, in one click,
// and the folder beside the star opens the picker.
func TestBiliPlayerLocalBookmark1367(t *testing.T) {
	t.Parallel()
	a, tt := newBiliPlayingApp(t, &stubBiliService{})
	waitUntil(t, a, tt, "stream ready", func() bool { return a.bili.player != nil && a.bili.player.pl.vp != nil })
	l, err := hub.OpenLog("")
	if err != nil {
		t.Fatal(err)
	}
	a.hub = l
	tt.SetSize(1440, 900)
	tt.Frame()
	shot := func(name string) {
		if dir := os.Getenv("DY_HUB_SHOT"); dir != "" {
			tt.Frame()
			shoot(t, tt, filepath.Join(dir, "1367-bili-"+name+".png"))
		}
	}
	clickAll(t, tt, "加入本地收藏")
	bvid := a.bili.player.video.BVID
	if bms := a.hub.Bookmarks(); len(bms) != 1 || bms[0].Source != hub.Bili || bms[0].ID != bvid || bms[0].Title == "" {
		t.Fatalf("bookmarks = %+v, want %s", bms, bvid)
	}
	shot("wide")
	tt.Advance(6 * time.Second) // the toast, which lies over the bar, goes
	tt.Frame()
	clickAll(t, tt, "选择本地收藏夹")
	if !a.bookmarkPick.open || a.bookmarkPick.item.ID != bvid {
		t.Fatalf("picker = %+v", a.bookmarkPick)
	}
	shot("picker")
	a.bookmarkPick.open = false
	tt.SetSize(1060, 760)
	tt.Move(300, 300)
	shot("narrow")
	a.biliWatchLayout = "immersive"
	tt.SetSize(1280, 800)
	tt.Frame()
	clickAll(t, tt, "详情")
	shot("immersive")
}

// 抖音's 收藏 popover leads to the local folders, signed in or not.
func TestDouyinCollectPopoverLocalFolder1367(t *testing.T) {
	t.Parallel()
	p := stub("推荐", 1)
	p.list[0].v.ID = "dy-42"
	a := withRoots(&app{pages: []*page{p}, c: &dy.Client{}, paused: true})
	a.hub, _ = hub.OpenLog("")
	tt := newTester(a)
	tt.Frame()
	star, ok := tt.Find("收藏")
	if !ok {
		t.Fatal("no 收藏")
	}
	tt.Move(star.X+star.W/2, star.Y+star.H/2)
	tt.Advance(700 * time.Millisecond)
	tt.Frame()
	if dir := os.Getenv("DY_HUB_SHOT"); dir != "" {
		shoot(t, tt, filepath.Join(dir, "1367-douyin-popover.png"))
	}
	clickAll(t, tt, "加入本地收藏夹…")
	if !a.bookmarkPick.open || a.bookmarkPick.item.ID != "dy-42" {
		t.Fatalf("picker = %+v", a.bookmarkPick)
	}
}

// 清屏 hides the rail with its 收藏 and 更多, so the bar has the local
// folders too: signed out, for a video, a 图文 post and TikTok, wide or
// narrow (#1367).
func TestShortVideoBarLocalFolder1367(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		mode  appMode
		album bool
		src   hub.Source
	}{
		{"douyin", modeDouyin, false, hub.Douyin},
		{"douyin-album", modeDouyin, true, hub.Douyin},
		{"tiktok", modeTikTok, false, hub.TikTok},
	} {
		for _, w := range []int{520, 1500} {
			for _, clear := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s-%d-clear-%t", tc.name, w, clear), func(t *testing.T) {
					p := stub("推荐", 1)
					p.list[0].v.ID = "42"
					if tc.album {
						p.list[0].v = albumVideo("42", 3, "")
					}
					a := withRoots(&app{mode: tc.mode, pages: []*page{p}, paused: true, clear: clear, theater: true})
					a.hub, _ = hub.OpenLog("")
					tt := newTesterSized(a, w, 760)
					for range 3 {
						tt.Frame()
					}
					if _, rail := tt.Find("收藏"); rail == clear {
						t.Fatalf("the rail shows = %v", rail)
					}
					b, ok := tt.Find("选择本地收藏夹")
					if !ok || b.X < 0 || b.X+b.W > float32(w) {
						t.Fatalf("local folder button = %+v, %v", b, ok)
					}
					if dir := os.Getenv("DY_HUB_SHOT"); dir != "" {
						shoot(t, tt, filepath.Join(dir, fmt.Sprintf("1367-bar-%s-%d-%t.png", tc.name, w, clear)))
					}
					clickAll(t, tt, "选择本地收藏夹")
					if it := a.bookmarkPick.item; !a.bookmarkPick.open || it.ID != "42" || it.Source != tc.src {
						t.Fatalf("picker = %+v", a.bookmarkPick)
					}
					if dir := os.Getenv("DY_HUB_SHOT"); dir != "" && clear && w == 1500 {
						tt.Advance(300 * time.Millisecond)
						shoot(t, tt, filepath.Join(dir, fmt.Sprintf("1367-bar-%s-picker.png", tc.name)))
					}
				})
			}
		}
	}
}
