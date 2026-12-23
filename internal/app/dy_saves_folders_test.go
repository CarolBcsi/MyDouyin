package app

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"douyin/internal/dy"
)

type savesFoldersWeb struct {
	mu          sync.Mutex
	foldersJSON string
	foldersErr  bool
	allJSON     string
	folderJSON  map[string]string
	requests    []string
}

func (w *savesFoldersWeb) client(t *testing.T) *dy.Client {
	t.Helper()
	tr := &http.Transport{}
	tr.RegisterProtocol("https", w)
	c, err := dy.NewAt(t.TempDir(), tr)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveCookies(nil); err != nil {
		t.Fatal(err)
	}
	return c
}

func (w *savesFoldersWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	q := r.URL.Query()
	var body string
	switch r.URL.Path {
	case "/aweme/v1/web/collects/list/":
		w.requests = append(w.requests, "folders:"+q.Get("cursor"))
		if w.foldersErr {
			body = `{"status_code":7}`
		} else {
			body = w.foldersJSON
		}
	case "/aweme/v1/web/aweme/listcollection/":
		w.requests = append(w.requests, "all")
		body = w.allJSON
	case "/aweme/v1/web/collects/video/list/":
		id := q.Get("collects_id")
		w.requests = append(w.requests, "folder:"+id+":"+q.Get("cursor"))
		body = w.folderJSON[id]
		if body == "" {
			body = `{"status_code":0,"aweme_list":[],"cursor":0,"has_more":0}`
		}
	default:
		return nil, fmt.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func newSavesFoldersApp(t *testing.T, web *savesFoldersWeb) (*app, *dy.Client) {
	t.Helper()
	c := web.client(t)
	a := withRoots(&app{
		pages:    []*page{stub("推荐", 1)},
		c:        c,
		signedIn: true,
		paused:   true,
		me:       dy.User{ID: "sec-me", Name: "我自己", Saves: 3},
		posted:   make(chan func(), 64),
	})
	saves := &page{title: "收藏", next: c.Collected(), grid: true, restart: c.Collected, covers: portraitCovers}
	a.mine = map[string]*page{
		"作品":   stub("作品", 1),
		"喜欢":   stub("喜欢", 1),
		"收藏":   saves,
		"观看历史": stub("观看历史", 1),
		"稍后再看": stub("稍后再看", 1),
	}
	for _, p := range a.mine {
		p.grid = true
	}
	a.mineTab = "作品"
	return a, c
}

// #1097: opening 我的收藏 loads 全部 plus the user's CollectFolders; clicking a
// folder filters to its videos, playing and stepping back stays in the folder,
// and clicking 全部 restores the full favorites list.
func TestDouyinSavesFolderFilter(t *testing.T) {
	t.Parallel()
	web := &savesFoldersWeb{
		foldersJSON: `{"status_code":0,"collects_list":[{"collects_id_str":"f1","collects_name":"旅行","total_number":2},{"collects_id_str":"f2","collects_name":"美食","total_number":1}],"has_more":false}`,
		allJSON:     `{"status_code":0,"aweme_list":[{"aweme_id":"all1","desc":"全部里的视频","author":{"nickname":"小甲"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?all1"]}}}],"cursor":10,"has_more":0}`,
		folderJSON: map[string]string{
			"f1": `{"status_code":0,"aweme_list":[{"aweme_id":"tr1","desc":"云南vlog","author":{"nickname":"阿木"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?tr1"]}}},{"aweme_id":"tr2","desc":"川西自驾","author":{"nickname":"小舟"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?tr2"]}}}],"cursor":20,"has_more":0}`,
			"f2": `{"status_code":0,"aweme_list":[{"aweme_id":"fd1","desc":"成都火锅","author":{"nickname":"吃货"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?fd1"]}}}],"cursor":20,"has_more":0}`,
		},
	}
	a, _ := newSavesFoldersApp(t, web)
	tt := newTester(a)

	a.showMine("收藏")
	tt.Frame()
	waitFor(t, a, tt, func() bool {
		return tt.HasText("全部") && tt.HasText("旅行") && tt.HasText("美食") && tt.HasText("全部里的视频")
	})
	if !tt.HasText("2") || !tt.HasText("1") {
		t.Fatalf("folder counts missing from screen: %q", tt.Texts())
	}

	// Switch to 旅行 folder.
	if err := tt.Click("旅行"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool {
		return tt.HasText("云南vlog") && tt.HasText("川西自驾")
	})
	if tt.HasText("全部里的视频") {
		t.Fatalf("all-favorites video still shown inside 旅行 folder: %q", tt.Texts())
	}

	// Click a video in the folder to play it, then step back to the folder grid.
	if err := tt.Click("云南vlog"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	p := a.mine["收藏"]
	if !p.playing || p.idx != 0 || p.list[0].v.ID != "tr1" {
		t.Fatalf("expected folder video playing: playing=%v idx=%d len=%d", p.playing, p.idx, len(p.list))
	}
	a.back()
	tt.Frame()
	if p.playing || p.savesFolders == nil || p.savesFolders.activeID != "f1" {
		t.Fatalf("expected return to 旅行 folder grid: playing=%v state=%+v", p.playing, p.savesFolders)
	}
	if !tt.HasText("云南vlog") || !tt.HasText("旅行") {
		t.Fatalf("folder grid not restored after back: %q", tt.Texts())
	}

	if err := tt.Click("搜索当前列表"); err != nil {
		t.Fatal(err)
	}
	tt.Type("小舟")
	if tt.HasText("云南vlog") || !tt.HasText("川西自驾") {
		t.Fatalf("folder search: %q", tt.Texts())
	}

	// Switching back to 全部 clears the previous folder's query.
	if err := tt.Click("全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return tt.HasText("全部里的视频") })
	if tt.HasText("云南vlog") || p.savesFolders.activeID != "" {
		t.Fatalf("expected 全部 restored: activeID=%q screen=%q", p.savesFolders.activeID, tt.Texts())
	}
}

// Refreshing 我的收藏 reloads both the folder list and current videos; if the
// previously selected folder disappeared, it falls back cleanly to 全部.
func TestDouyinSavesFolderRefreshAndDeletedFallback(t *testing.T) {
	t.Parallel()
	web := &savesFoldersWeb{
		foldersJSON: `{"status_code":0,"collects_list":[{"collects_id_str":"f1","collects_name":"旅行","total_number":1}],"has_more":false}`,
		allJSON:     `{"status_code":0,"aweme_list":[{"aweme_id":"all1","desc":"全部里的视频","author":{"nickname":"小甲"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?all1"]}}}],"cursor":10,"has_more":0}`,
		folderJSON: map[string]string{
			"f1": `{"status_code":0,"aweme_list":[{"aweme_id":"tr1","desc":"云南vlog","author":{"nickname":"阿木"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?tr1"]}}}],"cursor":20,"has_more":0}`,
		},
	}
	a, _ := newSavesFoldersApp(t, web)
	tt := newTester(a)

	a.showMine("收藏")
	tt.Frame()
	waitFor(t, a, tt, func() bool { return tt.HasText("旅行") && tt.HasText("全部里的视频") })
	if err := tt.Click("旅行"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return tt.HasText("云南vlog") })

	// Folder f1 is deleted remotely and f3 海边 is added; refresh should update bar and fall back to 全部.
	web.mu.Lock()
	web.foldersJSON = `{"status_code":0,"collects_list":[{"collects_id_str":"f3","collects_name":"海边","total_number":3}],"has_more":false}`
	web.mu.Unlock()

	a.refreshKey()
	waitFor(t, a, tt, func() bool {
		return tt.HasText("海边") && tt.HasText("全部里的视频") && !tt.HasText("旅行")
	})
	if got := a.mine["收藏"].savesFolders.activeID; got != "" {
		t.Fatalf("expected fallback to 全部 after active folder removed, got activeID=%q", got)
	}
}

// A transient folder load error shows a retry pill that recovers when clicked.
func TestDouyinSavesFolderErrorRetry(t *testing.T) {
	t.Parallel()
	web := &savesFoldersWeb{
		foldersErr: true,
		allJSON:    `{"status_code":0,"aweme_list":[{"aweme_id":"all1","desc":"全部里的视频","author":{"nickname":"小甲"},"video":{"play_addr":{"url_list":["https://cdn.example/aweme/v1/play/?all1"]}}}],"cursor":10,"has_more":0}`,
	}
	a, _ := newSavesFoldersApp(t, web)
	tt := newTester(a)

	a.showMine("收藏")
	tt.Frame()
	waitFor(t, a, tt, func() bool { return tt.HasText("收藏夹读取失败") && tt.HasText("重试") })

	web.mu.Lock()
	web.foldersErr = false
	web.foldersJSON = `{"status_code":0,"collects_list":[{"collects_id_str":"f1","collects_name":"旅行","total_number":2}],"has_more":false}`
	web.mu.Unlock()

	if err := tt.Click("重试"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return tt.HasText("旅行") && !tt.HasText("收藏夹读取失败") })
}

// Creating a folder via the hover picker invalidates the cached folder bar so
// revisiting 我的收藏 displays the new folder without a manual refresh.
func TestDouyinSavesFolderInvalidatedByPickerCreate(t *testing.T) {
	t.Parallel()
	pickerWeb := &collectFolderWeb{moveReply: `{"status_code":0}`}
	client := pickerWeb.client(t)
	feed := stub("推荐", 1)
	feed.list[0].v.ID = "71"
	saves := stub("收藏", 1)
	saves.grid = true
	a := withRoots(&app{
		pages:    []*page{feed},
		c:        client,
		signedIn: true,
		paused:   true,
		me:       dy.User{ID: "sec-me", Name: "我自己"},
		posted:   make(chan func(), 64),
	})
	a.mine = map[string]*page{"作品": stub("作品", 1), "收藏": saves}
	for _, p := range a.mine {
		p.grid = true
	}
	tt := newTester(a)

	// Visit 我的收藏 first so savesFolders is loaded and cached.
	a.showMine("收藏")
	tt.Frame()
	waitFor(t, a, tt, func() bool { return tt.HasText("旅行") })

	// Go back to 推荐 and create a new folder via the collect folder picker.
	a.backMine()
	tt.Frame()
	star, ok := tt.Find("收藏")
	if !ok {
		t.Fatal("播放页没有收藏按钮")
	}
	tt.Move(star.X+star.W/2, star.Y+star.H/2)
	tt.Advance(1100 * time.Millisecond)
	waitFor(t, a, tt, func() bool { return tt.HasText("新建") && !tt.HasText("正在读取收藏夹…") }) // 新建 takes no click until then
	for _, label := range []string{"新建", "收藏夹名称"} {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	tt.Type("海边")
	if err := tt.Click("确认新建"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return tt.HasText("海边") })
	if !saves.savesFolders.dirty {
		t.Fatal("creating a collect folder should mark savesFolders dirty")
	}
}
