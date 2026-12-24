package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// #1411: what real type-3 sites hand out as ids. 点我切源 lists films as
// msearch:###title###cover, which name a search rather than a film; 抠搜 and
// 盘她 answer a detail under an id of their own that they do not accept back.
func TestTVBoxSearchPlaceholderAndUnstableIDs1411(t *testing.T) {
	t.Parallel()
	const placeholder = "msearch:###三体###https://img.example/p.jpg"
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/engine/health" {
			io.WriteString(w, `{"status":"ok"}`)
			return
		}
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch site, method := req["siteKey"], req["method"]; {
		case site == "broken" && method == "searchContent":
			io.WriteString(w, `{"code":500,"error":"站点暂不可用"}`)
		case site == "wall" && method == "homeContent":
			fmt.Fprintf(w, `{"code":0,"data":{"class":[{"type_id":"1","type_name":"热播"}],"list":[{"vod_id":%q,"vod_name":"三体"}]}}`, placeholder)
		case site == "wall" && method == "searchContent":
			fmt.Fprintf(w, `{"code":0,"data":{"list":[{"vod_id":%q,"vod_name":"三体"}]}}`, placeholder)
		case site == "pan" && method == "searchContent":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"https://pan.example/s/9","vod_name":"三体","vod_year":"2023"}]}}`)
		case site == "pan" && method == "detailContent" && req["id"] == "https://pan.example/s/9":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"9","vod_name":"三体","vod_play_from":"夸父","vod_play_url":"第1集$x"}]}}`)
		default:
			io.WriteString(w, `{"code":500,"error":"站点未返回内容"}`)
		}
	}))
	defer engine.Close()
	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"spider":"./fm.jar","sites":[
			{"key":"wall","name":"片单","type":3,"api":"csp_Wall","searchable":1},
			{"key":"broken","name":"坏站","type":3,"api":"csp_Broken","searchable":1},
			{"key":"pan","name":"盘她","type":3,"api":"csp_Pan","searchable":1}]}`)
	}))
	defer sub.Close()
	c := startCore(t, Config{})
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.(*tvboxMode).SetExternalEngine(lan(engine.URL) + "/engine"); err != nil {
		t.Fatal(err)
	}
	var added struct{ Error Error }
	if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(sub.URL)}, &added); st != http.StatusOK {
		t.Fatalf("add sub: HTTP %d %+v", st, added.Error)
	}

	// The failing site and the wall's placeholder leave the real hit, which
	// names its site on every client.
	sec := c.searchMode(t.Context(), ModeTVBox, "三体", "", nil)
	if sec.Error != "" || len(sec.Items) != 1 || sec.Items[0].ID != "pan::https://pan.example/s/9" || sec.Items[0].Subtitle != "盘她 · 2023" {
		t.Fatalf("search = %+v, error %q", sec.Items, sec.Error)
	}

	// A wall's poster opens the film on a site that has it.
	page, err := a.Feed(t.Context(), FeedQuery{Channel: "library"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("library = %+v, %v", page.Items, err)
	}
	d, err := a.Detail(t.Context(), DetailQuery{ID: page.Items[0].ID})
	if err != nil {
		t.Fatalf("detail of %s: %v", page.Items[0].ID, err)
	}
	if d.Card.ID != "pan::https://pan.example/s/9" {
		t.Errorf("detail has id %s, which the site will not open again", d.Card.ID)
	}
}

// tvbox1411 is a core paired with a fake engine at another address, on a
// subscription with sites. post plays as a client that shows codes and opens
// folders (full) or as one that does neither.
func tvbox1411(t *testing.T, sites string, engine http.HandlerFunc) (*Core, func(full bool, method, path string, in, out any) int) {
	t.Helper()
	e := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/engine/health" {
			io.WriteString(w, `{"status":"ok"}`)
			return
		}
		engine(w, r)
	}))
	t.Cleanup(e.Close)
	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"spider":"./fm.jar","sites":[%s]}`, sites)
	}))
	t.Cleanup(sub.Close)
	c := startCore(t, Config{})
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.(*tvboxMode).SetExternalEngine(lan(e.URL) + "/engine"); err != nil {
		t.Fatal(err)
	}
	var added struct{ Error Error }
	if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(sub.URL)}, &added); st != http.StatusOK {
		t.Fatalf("add sub: HTTP %d %+v", st, added.Error)
	}
	return c, func(full bool, method, path string, in, out any) int {
		t.Helper()
		var body io.Reader
		if in != nil {
			b, _ := json.Marshal(in)
			body = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, c.Info().APIBaseURL+path, body)
		req.Header.Set("Authorization", "Bearer "+c.Info().Token)
		if full {
			req.Header.Set(tvboxHeader, "1")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}
}

// 光影, 瓜子 and 热播 send ordinary playlists through the engine's ad filter on
// 9978, which answers "upstream unavailable" as a playlist when the video host
// is gone. That is no netdisk to scan for: the next line plays, and with none
// the error names the host (#1411).
func TestTVBoxDeadLineGivesWayOrNamesItsHost1411(t *testing.T) {
	t.Parallel()
	const filter = "/engine/_loopback/9978/proxy"
	_, do := tvbox1411(t, `{"key":"hot","name":"热播","type":3,"api":"csp_Hot"}`, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == filter {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegURL")
			if strings.Contains(r.URL.Query().Get("url"), "dead.example") {
				io.WriteString(w, "upstream unavailable")
				return
			}
			io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\nhttp://127.0.0.1:9978/proxy?do=seg\n#EXT-X-ENDLIST\n")
			return
		}
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch {
		case req["method"] == "playerContent":
			fmt.Fprintf(w, `{"code":0,"data":{"parse":0,"url":"http://127.0.0.1:9978/proxy?do=m3u8&url=%s"}}`, url.QueryEscape(req["id"]))
		case req["id"] == "two":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"two","vod_name":"三体","vod_play_from":"ff$$$pan$$$lz",
				"vod_play_url":"第01集$https://dead.example/1.m3u8#第02集$https://dead.example/2.m3u8$$$第02集$pan/2$$$第2集$https://live.example/2.m3u8"}]}}`)
		case req["id"] == "one":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"one","vod_name":"三体","vod_play_from":"ff","vod_play_url":"第01集$https://dead.example/1.m3u8"}]}}`)
		default:
			io.WriteString(w, `{"code":500,"error":"未知错误","detail":"站点未返回内容（源方可能已关闭网盘在线模式）"}`)
		}
	})

	var s PlaySession
	if st := do(true, "POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: "hot::two", RouteID: "route-0", EpisodeIndex: 1}, &s); st != http.StatusOK {
		t.Fatalf("play with a line left: HTTP %d", st)
	}
	if len(s.Routes) != 3 || !s.Routes[2].Active || s.Routes[0].Active || s.CurrentEpisodeIndex != 0 || s.Subtitle != "第2集 · lz" {
		t.Errorf("session = %q, episode %d, routes %+v, want episode 2 on lz", s.Subtitle, s.CurrentEpisodeIndex, s.Routes)
	}
	for id, says := range map[string]string{"hot::one": "dead.example", "hot::gone": "没有返回影片内容"} {
		var env struct{ Error Error }
		if st := do(true, "POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: id}, &env); st == http.StatusOK ||
			!strings.Contains(env.Error.Message, says) || strings.Contains(env.Error.Message, "扫码") || strings.Contains(env.Error.Message, "网盘") {
			t.Errorf("%s: HTTP %d %+v, want it to say %q and nothing of a netdisk", id, st, env.Error, says)
		}
	}
}

// A spider shows its code once per run of the engine. After a missed one, a
// play brings a code up again through the config center's login list, and goes
// on once it is scanned; the dialogs it opened close (#1411).
func TestTVBoxMissedCodeComesUpAgain1411(t *testing.T) {
	swap(t, &tvboxScanPoll, 10*time.Millisecond)
	video := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "video") }))
	defer video.Close()
	var mu sync.Mutex
	changed := make(chan struct{})
	// The code just missed: its dismissal comes late, so the engine replays it as open.
	events := []string{`{"type":"show","seq":1,"dialog":{"id":1,"content":{"id":1,"kind":"image","png":"b2xk"}}}`}
	var closed []string
	scanned, actions := false, 0
	show := func(ev string) {
		events = append(events, fmt.Sprintf(ev, len(events)+1))
		close(changed)
		changed = make(chan struct{})
	}
	c, do := tvbox1411(t, `{"key":"wo","name":"玩偶","type":3,"api":"csp_WoGG"},{"key":"MDrive","name":"我的云盘┃配置","type":3,"api":"csp_MyDrive"}`, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		switch r.URL.Path {
		case "/engine/ui/events":
			after, _ := strconv.Atoi(r.URL.Query().Get("after"))
			for {
				mu.Lock()
				more, wait, n := events[min(after, len(events)):], changed, len(events)
				mu.Unlock()
				if len(more) > 0 {
					fmt.Fprintf(w, `{"cursor":%d,"events":[%s]}`, n, strings.Join(more, ","))
					return
				}
				select {
				case <-wait:
				case <-r.Context().Done():
					return
				}
			}
		case "/engine/ui/input":
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case req["type"] == "cancel":
				closed = append(closed, fmt.Sprint(req["dialog"]))
			case fmt.Sprint(req["dialog"], req["view"]) == "2 11": // 优汐, not 夸父
				show(`{"type":"show","seq":%d,"dialog":{"id":3,"content":{"id":1,"kind":"image","png":"bmV3"}}}`)
			}
			io.WriteString(w, `{}`)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		defer mu.Unlock()
		switch method := req["method"]; {
		case method == "action" && req["action"] == "LoginShow":
			actions++
			show(`{"type":"show","seq":%d,"dialog":{"id":2,"content":{"id":1,"kind":"group","children":[
				{"id":8,"kind":"button","text":"我的夸父- 未登录","clickable":true},{"id":11,"kind":"button","text":"我的优汐- 未登录","clickable":true}]}}}`)
			io.WriteString(w, `{"code":0,"data":"{}"}`)
		case method == "homeContent":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"x","vod_name":"登入自己网盘","action":"LoginShow"}]}}`)
		case method == "detailContent":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"7","vod_name":"三体","vod_play_from":"优汐智1","vod_play_url":"第1集$pan/7"}]}}`)
		case scanned:
			fmt.Fprintf(w, `{"code":0,"data":{"parse":0,"url":%q}}`, strings.Replace(video.URL, "127.0.0.1", "localhost.", 1)+"/7.mp4")
		default:
			io.WriteString(w, `{"code":0,"data":{"parse":0,"url":"","msg":"未扫码登录无法播放"}}`)
		}
	})
	req := PlayRequest{Source: ModeTVBox, ID: "wo::7"}

	// A client that shows no codes is not kept waiting for one.
	var env struct{ Error Error }
	if st := do(false, "POST", "/api/v1/play", req, &env); st == http.StatusOK || actions != 0 {
		t.Fatalf("a client without codes: HTTP %d, %d logins opened", st, actions)
	}

	got, stop := c.env.events.subscribe()
	defer stop()
	played := make(chan int, 1)
	go func() {
		var s PlaySession
		played <- do(true, "POST", "/api/v1/play", req, &s)
	}()
	next := func() TVBoxQR {
		for {
			select {
			case e := <-got:
				if e.Type == EvTVBoxQR {
					return e.Payload.(TVBoxQR)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no code came up")
			}
		}
	}
	for next().Image != "data:image/png;base64,bmV3" { // the new code, after the missed one
	}
	mu.Lock()
	scanned = true
	mu.Unlock()
	if qr := next(); qr.Image != "" {
		t.Fatalf("a scanned code stayed: %+v", qr)
	}
	if st := <-played; st != http.StatusOK {
		t.Fatalf("play after the scan: HTTP %d", st)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(closed, ",") != "3,2" {
		t.Errorf("closed dialogs %v, want the code's and the list's", closed)
	}
}

// 易搜 and 聚剧 answer a search with folders, which only a client that can open
// them gets, and which the folder: channel lists (#1411).
func TestTVBoxSearchFolders1411(t *testing.T) {
	t.Parallel()
	_, do := tvbox1411(t, `{"key":"pan","name":"易搜","type":3,"api":"csp_S","searchable":1}`, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch {
		case req["method"] == "searchContent":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"{\"baidu\":[1]}","vod_name":"三体的搜索有5条","vod_tag":"folder"}]}}`)
		case req["method"] == "categoryContent" && req["tid"] == `{"baidu":[1]}`:
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"https://pan.example/s/1","vod_name":"三体 4K"}]}}`)
		default:
			io.WriteString(w, `{"code":0,"data":{"class":[{"type_id":"1","type_name":"搜索"}],"list":[]}}`)
		}
	})
	search := func(full bool) []MediaCard {
		var r struct{ Sections []SearchSection }
		if st := do(full, "GET", "/api/v1/search?mode=tvbox&q="+url.QueryEscape("三体"), nil, &r); st != http.StatusOK || len(r.Sections) != 1 {
			t.Fatalf("search: HTTP %d %+v", st, r)
		}
		return r.Sections[0].Items
	}
	if items := search(false); len(items) != 0 {
		t.Errorf("a client that opens no folders got %+v", items)
	}
	items := search(true)
	if len(items) != 1 || items[0].Extra["folder"] != true || items[0].Badge != "文件夹" {
		t.Fatalf("search = %+v, want the folder", items)
	}
	var page FeedPage
	if st := do(true, "GET", "/api/v1/modes/tvbox/feed?channel="+url.QueryEscape("folder:"+items[0].ID), nil, &page); st != http.StatusOK ||
		len(page.Items) != 1 || page.Items[0].ID != "pan::https://pan.example/s/1" {
		t.Errorf("folder: HTTP %d %+v", st, page.Items)
	}
}
