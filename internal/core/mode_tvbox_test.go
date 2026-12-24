package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/netproxy"
	"douyin/internal/tvbox"
)

// fakeTVBox is a subscription with one CMS JSON site and one live
// playlist, all served from srv.
func fakeTVBox(t *testing.T, episodeCount int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	base := srv.URL
	episodes := make([]string, episodeCount)
	for i := range episodes {
		episodes[i] = fmt.Sprintf("第%d集$%s/v/%d.m3u8", i+1, base, i+1)
	}
	vod := func(withPlay bool) map[string]any {
		v := map[string]any{"vod_id": "42", "vod_name": "三体", "vod_pic": base + "/pic.jpg", "vod_remarks": fmt.Sprintf("全%d集", episodeCount), "vod_year": "2026", "type_name": "科幻"}
		if withPlay {
			v["vod_play_from"] = "m3u8线路"
			v["vod_play_url"] = strings.Join(episodes, "#")
			v["vod_content"] = "地球往事"
		}
		return v
	}
	mux.HandleFunc("/config.json", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"sites":[{"key":"cms","name":"测试站","type":1,"api":%q,"searchable":1}],"lives":[{"name":"测试直播","url":%q}]}`,
			base+"/api.php/provide/vod/", base+"/live.m3u")
	})
	mux.HandleFunc("/api.php/provide/vod/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var body map[string]any
		switch {
		case q.Get("ac") == "":
			body = map[string]any{
				"class":   []any{map[string]any{"type_id": "1", "type_name": "电影"}},
				"filters": map[string]any{"1": []any{map[string]any{"key": "year", "name": "年份", "value": []any{map[string]any{"n": "2026", "v": "2026"}}}}},
				"list":    []any{vod(false)},
			}
		case q.Get("ids") != "":
			body = map[string]any{"list": []any{vod(true)}}
		default: // a category page or a search
			body = map[string]any{"list": []any{vod(false)}, "page": 1, "pagecount": 1}
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	playlist := "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\n" + base + "/seg.ts\n#EXT-X-ENDLIST\n"
	mux.HandleFunc("/v/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		io.WriteString(w, playlist)
	})
	mux.HandleFunc("/live.m3u", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1 group-title=\"央视\",CCTV-1\n%s/live/1.m3u8\n", base)
	})
	mux.HandleFunc("/live/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:4,\n"+base+"/seg.ts\n")
	})
	return srv
}

type apiClient struct {
	t    *testing.T
	base string
	tok  string
}

func (a apiClient) do(method, path string, in, out any) {
	a.t.Helper()
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, a.base+path, body)
	req.Header.Set("Authorization", "Bearer "+a.tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		a.t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			a.t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
}

func TestTVBoxSubscriptionToPlayback(t *testing.T) {
	t.Parallel()
	srv := fakeTVBox(t, 2)
	c, err := Start(t.TempDir(), t.TempDir(), Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	api := apiClient{t: t, base: c.Info().APIBaseURL, tok: c.Info().Token}

	// 发现's Douban shelves would leave the machine: one stands in.
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	a.(*tvboxMode).discover = func(_ context.Context, catID string, _ int, _ string) ([]tvbox.DiscoverItem, bool, error) {
		if catID != "movie_hot" {
			return nil, false, fmt.Errorf("offline")
		}
		return []tvbox.DiscoverItem{{Source: "douban", Title: "三体"}}, false, nil
	}

	var added TVSourceAdded
	api.do("POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: srv.URL + "/config.json"}, &added)
	if added.Kind != "sub" || added.ID == "" {
		t.Fatalf("added %+v", added)
	}

	var disc FeedPage
	api.do("GET", "/api/v1/modes/tvbox/feed?channel=discover", nil, &disc)
	shelves := map[string]Shelf{}
	for _, s := range disc.Shelves {
		shelves[s.ID] = s
	}
	if h := shelves["home"]; len(h.Items) != 1 || h.Items[0].ID != "cms::42" {
		t.Fatalf("site shelf %+v", h)
	}
	if d := shelves["disc-movie_hot"]; len(d.Items) != 1 {
		t.Fatalf("discover shelf %+v", d)
	}

	var lib FeedPage
	api.do("GET", "/api/v1/modes/tvbox/feed?channel=library&filter="+url.QueryEscape("type=1&year=2026"), nil, &lib)
	if len(lib.Items) != 1 || lib.Items[0].Title != "三体" {
		t.Fatalf("library items %+v", lib.Items)
	}
	if len(lib.Filters) != 3 || lib.Filters[2].Key != "year" {
		t.Fatalf("library filters %+v", lib.Filters)
	}

	// A Douban card opens by finding its title on the sites.
	var d Detail
	api.do("GET", "/api/v1/modes/tvbox/detail?id="+url.QueryEscape(shelves["disc-movie_hot"].Items[0].ID), nil, &d)
	if d.Card.ID != "cms::42" || len(d.Routes) != 1 || len(d.Routes[0].Episodes) != 2 || d.Description != "地球往事" {
		t.Fatalf("detail %+v", d)
	}

	// A route is a TVBox site's line, not a definition: the preferred one leaves it alone.
	api.do("PUT", "/api/v1/settings", map[string]any{"preferredQuality": "720P"}, nil)
	var s PlaySession
	api.do("POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: "cms::42", RouteID: d.Routes[0].ID, EpisodeIndex: 1}, &s)
	if s.StreamType != "hls" || !strings.HasPrefix(s.StreamURL, "http://127.0.0.1:") || s.CurrentEpisodeIndex != 1 {
		t.Fatalf("session %+v", s)
	}
	resp, err := http.Get(s.StreamURL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.HasPrefix(string(body), "#EXTM3U") {
		t.Fatalf("stream served %q", body)
	}

	// Progress lands in MyTV's history, which the detail resumes from.
	api.do("POST", "/api/v1/play/progress", ProgressReport{SessionID: s.SessionID, Source: ModeTVBox, ID: "cms::42", EpisodeIndex: 1, PositionSec: 100, DurationSec: 2000}, nil)
	deadline := time.Now().Add(5 * time.Second)
	for {
		api.do("GET", "/api/v1/modes/tvbox/detail?id=cms::42", nil, &d)
		if d.ResumeEpisodeIndex == 1 && d.ResumePositionSec == 100 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("resume %d@%d", d.ResumeEpisodeIndex, d.ResumePositionSec)
		}
		time.Sleep(50 * time.Millisecond)
	}

	var found struct{ Sections []SearchSection }
	api.do("GET", "/api/v1/search?mode=tvbox&q="+url.QueryEscape("三体"), nil, &found)
	if len(found.Sections) != 1 || found.Sections[0].Error != "" || len(found.Sections[0].Items) == 0 || found.Sections[0].Items[0].ID != "cms::42" {
		t.Fatalf("search %+v", found.Sections)
	}

	var live struct {
		Groups []tvboxGroupView `json:"groups"`
	}
	api.do("GET", "/api/v1/tvbox/live/groups", nil, &live)
	if len(live.Groups) != 1 || live.Groups[0].Name != "央视" || len(live.Groups[0].Channels) != 1 {
		t.Fatalf("live groups %+v", live.Groups)
	}
	var ls PlaySession
	api.do("POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: live.Groups[0].Channels[0].ID}, &ls)
	if !ls.IsLive || ls.StreamType != "hls" || ls.Title != "CCTV-1" {
		t.Fatalf("live session %+v", ls)
	}
}

// A site whose film plays from a loopback address, as a netdisk spider's
// proxy on 6677 does (#312), fails in words of where that address lives:
// with no Android source engine the TV asks for the desktop; with a paired
// desktop the failure is the desktop's.
func TestTVBoxLoopbackStreamSaysWhereItShouldComeFrom(t *testing.T) {
	t.Parallel()
	closed := func() string {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		return strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	}
	play := "http://127.0.0.1:" + closed() + "/proxy/play/%E5%A4%B8%E7%88%B6%E5%8E%9F/Papeles.2025.1080p.mp4"
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/config.json" {
			fmt.Fprintf(w, `{"sites":[{"key":"cms","name":"夸父原","type":1,"api":%q}]}`, "http://"+r.Host+"/api.php/provide/vod/")
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"list": []any{map[string]any{
			"vod_id": "42", "vod_name": "巴拿马文件", "vod_play_from": "夸父原", "vod_play_url": "正片$" + play,
		}}})
	}))
	defer sub.Close()
	// The desktop's relay refuses the port, as one whose engine never handed it out.
	desktop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not handed out", http.StatusForbidden)
	}))
	defer desktop.Close()
	// "localhost." reaches this machine without reading as loopback, so the TV
	// treats it as another machine on the LAN, and connects to it without a proxy.
	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }

	c := startCore(t, Config{})
	var added struct{ Error Error }
	if status := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(sub.URL) + "/config.json"}, &added); status != http.StatusOK {
		t.Fatalf("adding the subscription: HTTP %d %+v", status, added.Error)
	}
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, engine, action, says string
	}{
		{"no engine", "", ActionCompanion, "这台设备上没有安卓源引擎"},
		{"desktop refuses", lan(desktop.URL) + "/engine", ActionRetry, "伴侣没有放行这条线路的视频"},
		{"desktop away", "http://localhost.:" + closed() + "/engine", ActionRetry, "连不上已配对的伴侣"},
	} {
		if err := a.(*tvboxMode).SetExternalEngine(tc.engine); err != nil {
			t.Fatal(err)
		}
		var env struct{ Error Error }
		status := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: "cms::42"}, &env)
		if status == http.StatusOK || env.Error.Action != tc.action || !strings.Contains(env.Error.Message, tc.says) ||
			strings.Contains(env.Error.Message, "connection refused") {
			t.Errorf("%s: HTTP %d %+v, want action %s saying %q", tc.name, status, env.Error, tc.action, tc.says)
		}
	}
}

// A netdisk spider on a paired desktop's engine that gave up waiting for a
// QR scan asks for another try, or the desktop for what is not a code (#312).
func TestTVBoxSpiderThatGaveUpWaitingForAScanAsksToRetry(t *testing.T) {
	t.Parallel()
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/engine/health" {
			io.WriteString(w, `{"status":"ok"}`)
			return
		}
		var call struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&call)
		if call.Method == "playerContent" {
			io.WriteString(w, `{"code":1,"stage":"interaction","error":"等待扫码超时"}`)
			return
		}
		io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"7","vod_name":"巴拿马文件","vod_play_from":"夸父智","vod_play_url":"正片$pan/7"}]}}`)
	}))
	defer engine.Close()
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"sites":[{"key":"kf","name":"夸父智","type":3,"api":"csp_KuaFu"}]}`)
	}))
	defer sub.Close()
	// "localhost." is the desktop on the LAN, as in the test above.
	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }

	c := startCore(t, Config{})
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.(*tvboxMode).SetExternalEngine(lan(engine.URL) + "/engine"); err != nil {
		t.Fatal(err)
	}
	var added struct{ Error Error }
	if status := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(sub.URL)}, &added); status != http.StatusOK {
		t.Fatalf("adding the subscription: HTTP %d %+v", status, added.Error)
	}
	var env struct{ Error Error }
	status := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: "kf::7"}, &env)
	if status == http.StatusOK || env.Error.Action != ActionRetry || !strings.Contains(env.Error.Message, "在 30 秒内用对应的网盘 App 扫码") {
		t.Fatalf("HTTP %d %+v, want the user asked to scan", status, env.Error)
	}
}

// A netdisk spider on a paired engine waits for a QR scan while the play
// request is open (#1411). The code reaches the client as an event, goes away
// once scanned, and the same request then plays. Left unscanned, the error
// says so.
func TestTVBoxNetdiskQRReachesTheClientAndPlaysOnceScanned(t *testing.T) {
	t.Parallel()
	video := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "video") }))
	defer video.Close()
	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }
	const png = "iVBORw0KGgo="
	scanned := make(chan struct{})
	asked := make(chan struct{})
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/engine/health":
			io.WriteString(w, `{"status":"ok"}`)
			return
		case "/engine/ui/events":
			after, _ := strconv.Atoi(r.URL.Query().Get("after"))
			switch {
			case after == 0: // an earlier dialog, over by now
				io.WriteString(w, `{"cursor":2,"events":[{"type":"show","seq":1,"dialog":{"id":1,"content":{"id":2,"kind":"image","png":"b2xk"}}},{"type":"dismiss","seq":2,"id":1}]}`)
			case after == 2:
				select {
				case <-asked:
				case <-r.Context().Done():
					return
				}
				fmt.Fprintf(w, `{"cursor":4,"events":[{"type":"toast","seq":3,"text":"网盘源需使用夸克APP扫码登录"},{"type":"show","seq":4,"dialog":{"id":3,"content":{"id":4,"kind":"group","children":[{"id":5,"kind":"image","png":%q}]}}}]}`, png)
			case after == 4:
				select {
				case <-scanned:
				case <-r.Context().Done():
					return
				}
				io.WriteString(w, `{"cursor":5,"events":[{"type":"dismiss","seq":5,"id":3}]}`)
			default:
				<-r.Context().Done()
			}
			return
		}
		var call map[string]string
		_ = json.NewDecoder(r.Body).Decode(&call)
		switch {
		case call["method"] != "playerContent":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"7","vod_name":"巴拿马文件","vod_play_from":"夸父智","vod_play_url":"正片$pan/7#超时$pan/8"}]}}`)
		case call["id"] == "pan/8":
			io.WriteString(w, `{"code":0,"data":{"parse":0,"url":"","msg":"未扫码登录无法观看"}}`)
		default:
			close(asked)
			<-scanned
			fmt.Fprintf(w, `{"code":0,"data":{"parse":0,"url":%q}}`, lan(video.URL)+"/7.mp4")
		}
	}))
	defer engine.Close()
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"sites":[{"key":"kf","name":"夸父智","type":3,"api":"csp_KuaFu"}]}`)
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
	if status := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(sub.URL)}, &added); status != http.StatusOK {
		t.Fatalf("adding the subscription: HTTP %d %+v", status, added.Error)
	}
	events, stop := c.env.events.subscribe()
	defer stop()
	next := func() TVBoxQR {
		t.Helper()
		for {
			select {
			case e := <-events:
				if e.Type == EvTVBoxQR {
					return e.Payload.(TVBoxQR)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no QR event")
			}
		}
	}

	played := make(chan int, 1)
	go func() {
		var s struct{ Error Error }
		played <- call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: "kf::7"}, &s)
	}()
	if qr := next(); qr.Image != "data:image/png;base64,"+png || qr.Message != "网盘源需使用夸克APP扫码登录" {
		t.Fatalf("QR = %+v", qr)
	}
	close(scanned)
	if qr := next(); qr.Image != "" {
		t.Fatalf("a scanned QR stayed: %+v", qr)
	}
	if status := <-played; status != http.StatusOK {
		t.Fatalf("play after the scan: HTTP %d", status)
	}

	var env struct{ Error Error }
	status := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: "kf::7", EpisodeIndex: 1}, &env)
	if status == http.StatusOK || env.Error.Action != ActionRetry || !strings.Contains(env.Error.Message, "扫码") {
		t.Fatalf("unscanned: HTTP %d %+v", status, env.Error)
	}
}

// Pure type-3 JAR spider subscriptions (e.g. 肥猫 / 摸鱼儿) explain why search
// cannot run without an Android source engine, distinguish unpaired vs paired
// desktop states, search normally once an external engine is connected, and
// leave genuinely unsearchable non-T3 subscriptions unchanged (#369).
func TestTVBoxSearchGuidesMissingAndroidSourceEngine(t *testing.T) {
	t.Parallel()
	t3Sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"sites":[{"key":"fm","name":"肥猫","type":3,"api":"csp_FeiMao","searchable":1}]}`)
	}))
	defer t3Sub.Close()

	unsearchableSub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"sites":[{"key":"cms","name":"只读站","type":1,"api":%q,"searchable":0}]}`, "http://"+r.Host+"/api.php/provide/vod/")
	}))
	defer unsearchableSub.Close()

	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/engine/health" {
			io.WriteString(w, `{"status":"ok"}`)
			return
		}
		var req struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "searchContent" {
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"99","vod_name":"三体"}]}}`)
			return
		}
		io.WriteString(w, `{"code":0,"data":{"list":[]}}`)
	}))
	defer engine.Close()

	brokenDesktop := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "电脑端没有安卓源引擎", http.StatusNotFound)
	}))
	defer brokenDesktop.Close()

	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }

	t.Run("pure T3 unpaired asks to pair companion", func(t *testing.T) {
		c := startCore(t, Config{})
		var added struct{ Error Error }
		if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(t3Sub.URL)}, &added); st != http.StatusOK {
			t.Fatalf("add sub: HTTP %d %+v", st, added.Error)
		}
		a, err := c.mode(ModeTVBox)
		if err != nil {
			t.Fatal(err)
		}
		_, err = a.Search(context.Background(), "三体", "")
		var ce *Error
		if !errors.As(err, &ce) || ce.Code != "need_companion" || ce.Action != ActionCompanion || !strings.Contains(ce.Message, "桌面伴侣") {
			t.Fatalf("Search err = %v (%+v), want need_companion guiding to companion", err, ce)
		}
		var found struct{ Sections []SearchSection }
		if st := call(t, c, "GET", "/api/v1/search?mode=tvbox&q="+url.QueryEscape("三体"), nil, &found); st != http.StatusOK {
			t.Fatalf("search HTTP %d", st)
		}
		if len(found.Sections) != 1 || !strings.Contains(found.Sections[0].Error, "安卓源引擎") || !strings.Contains(found.Sections[0].Error, "桌面伴侣") {
			t.Fatalf("sections = %+v", found.Sections)
		}
	})

	t.Run("pure T3 paired without engine guides to check desktop engine", func(t *testing.T) {
		c := startCore(t, Config{})
		c.env.paired = func() bool { return true }
		var added struct{ Error Error }
		if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(t3Sub.URL)}, &added); st != http.StatusOK {
			t.Fatalf("add sub: HTTP %d %+v", st, added.Error)
		}
		a, err := c.mode(ModeTVBox)
		if err != nil {
			t.Fatal(err)
		}
		// Case 1: paired, external engine URL not configured yet (type-3 skipped during load).
		_, err = a.Search(context.Background(), "三体", "")
		var ce *Error
		if !errors.As(err, &ce) || ce.Code != "need_companion" || ce.Action != ActionCompanion || !strings.Contains(ce.Message, "确认已配对的电脑在线") {
			t.Fatalf("paired/no-url Search err = %v (%+v), want desktop engine check hint", err, ce)
		}
		// Case 2: paired, external engine URL configured but desktop lacks engine or is offline.
		if err := a.(*tvboxMode).SetExternalEngine(lan(brokenDesktop.URL) + "/engine"); err != nil {
			t.Fatal(err)
		}
		_, err = a.Search(context.Background(), "三体", "")
		ce = nil
		if !errors.As(err, &ce) || ce.Code != "need_companion" || ce.Action != ActionCompanion || !strings.Contains(ce.Message, "确认已配对的电脑在线") {
			t.Fatalf("paired/broken-engine Search err = %v (%+v), want desktop engine check hint", err, ce)
		}
	})

	t.Run("pure T3 with external engine searches normally", func(t *testing.T) {
		c := startCore(t, Config{})
		a, err := c.mode(ModeTVBox)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.(*tvboxMode).SetExternalEngine(lan(engine.URL) + "/engine"); err != nil {
			t.Fatal(err)
		}
		var added struct{ Error Error }
		if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(t3Sub.URL)}, &added); st != http.StatusOK {
			t.Fatalf("add sub: HTTP %d %+v", st, added.Error)
		}
		var found struct{ Sections []SearchSection }
		if st := call(t, c, "GET", "/api/v1/search?mode=tvbox&q="+url.QueryEscape("三体"), nil, &found); st != http.StatusOK {
			t.Fatalf("search HTTP %d", st)
		}
		if len(found.Sections) != 1 || found.Sections[0].Error != "" || len(found.Sections[0].Items) != 1 || found.Sections[0].Items[0].ID != "fm::99" {
			t.Fatalf("sections = %+v", found.Sections)
		}
	})

	t.Run("truly unsearchable non-T3 subscription keeps original error", func(t *testing.T) {
		c := startCore(t, Config{})
		var added struct{ Error Error }
		if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(unsearchableSub.URL)}, &added); st != http.StatusOK {
			t.Fatalf("add sub: HTTP %d %+v", st, added.Error)
		}
		a, err := c.mode(ModeTVBox)
		if err != nil {
			t.Fatal(err)
		}
		_, err = a.Search(context.Background(), "三体", "")
		var ce *Error
		if !errors.As(err, &ce) || ce.Code != "unsupported" || ce.Message != "这个订阅没有能搜索的站点" {
			t.Fatalf("Search err = %v (%+v), want unsupported original error", err, ce)
		}
	})
}

func TestTVBoxLiveCustomUserAgent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var mu sync.Mutex
	wantUA := "AptvPlayer/1.4.10"
	playlistHits := 0
	streamHits := 0
	var lastPlaylistUA, lastStreamUA string

	mux := http.NewServeMux()
	var base string
	mux.HandleFunc("/live.m3u", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		playlistHits++
		lastPlaylistUA = r.Header.Get("User-Agent")
		expect := wantUA
		mu.Unlock()
		if r.Header.Get("User-Agent") != expect {
			http.Error(w, "bad playlist ua: "+r.Header.Get("User-Agent"), http.StatusForbidden)
			return
		}
		fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1 group-title=\"央视\",CCTV-1\n%s/stream/1.m3u8\n", base)
	})
	mux.HandleFunc("/stream/1.m3u8", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		streamHits++
		lastStreamUA = r.Header.Get("User-Agent")
		expect := wantUA
		mu.Unlock()
		if r.Header.Get("User-Agent") != expect {
			http.Error(w, "bad stream ua: "+r.Header.Get("User-Agent"), http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:4,\n"+base+"/stream/seg.ts\n")
	})
	mux.HandleFunc("/stream/seg.ts", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "tsdata")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	base = srv.URL

	c, err := Start(t.TempDir(), t.TempDir(), Config{EnableRemoteWeb: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	api := apiClient{t: t, base: c.Info().APIBaseURL, tok: c.Info().Token}

	// Phone remote HTML includes the optional User-Agent input.
	remoteResp, err := http.Get(c.Info().RemoteWebURL)
	if err != nil {
		t.Fatalf("GET remote web: %v", err)
	}
	remoteBody, _ := io.ReadAll(remoteResp.Body)
	remoteResp.Body.Close()
	if !strings.Contains(string(remoteBody), `id="sua"`) || !strings.Contains(string(remoteBody), `userAgent`) {
		t.Fatalf("remote.html missing custom User-Agent input")
	}

	// Add live source with custom UA via API.
	var added TVSourceAdded
	api.do("POST", "/api/v1/tvbox/sources", TVSourceInput{
		Kind:      "live",
		Name:      "定制UA直播",
		URL:       base + "/live.m3u",
		UserAgent: "AptvPlayer/1.4.10",
	}, &added)
	if added.Kind != "live" || added.Name != "定制UA直播" {
		t.Fatalf("added = %+v", added)
	}

	// Sources API exposes userAgent.
	var sources struct {
		Lives []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			URL       string `json:"url"`
			UserAgent string `json:"userAgent"`
		} `json:"lives"`
	}
	api.do("GET", "/api/v1/tvbox/sources", nil, &sources)
	if len(sources.Lives) != 1 || sources.Lives[0].UserAgent != "AptvPlayer/1.4.10" {
		t.Fatalf("sources.Lives = %+v", sources.Lives)
	}

	// LiveGroups returns channel; Play forwards custom UA to upstream stream.
	var groups struct {
		Groups []struct {
			Name     string `json:"name"`
			Channels []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"channels"`
		} `json:"groups"`
	}
	api.do("GET", "/api/v1/tvbox/live/groups", nil, &groups)
	if len(groups.Groups) != 1 || len(groups.Groups[0].Channels) != 1 {
		t.Fatalf("groups = %+v", groups)
	}
	chID := groups.Groups[0].Channels[0].ID

	var sess PlaySession
	api.do("POST", "/api/v1/play", PlayRequest{Source: ModeTVBox, ID: chID}, &sess)
	streamResp, err := http.Get(sess.StreamURL)
	if err != nil {
		t.Fatalf("GET proxied live stream: %v", err)
	}
	streamBody, _ := io.ReadAll(streamResp.Body)
	streamResp.Body.Close()
	if streamResp.StatusCode != http.StatusOK || !strings.Contains(string(streamBody), "#EXTM3U") {
		t.Fatalf("stream response = %d %q", streamResp.StatusCode, string(streamBody))
	}

	mu.Lock()
	gotPlUA, gotStUA, hits1 := lastPlaylistUA, lastStreamUA, playlistHits
	mu.Unlock()
	if gotPlUA != "AptvPlayer/1.4.10" || gotStUA != "AptvPlayer/1.4.10" || streamHits == 0 {
		t.Fatalf("upstream UAs playlist=%q stream=%q streamHits=%d", gotPlUA, gotStUA, streamHits)
	}

	// Updating the live source UA invalidates cache and sends the new UA.
	mu.Lock()
	wantUA = "UpdatedLiveUA/2.0"
	mu.Unlock()
	api.do("POST", "/api/v1/tvbox/sources", TVSourceInput{
		Kind:      "live",
		Name:      "定制UA直播",
		URL:       base + "/live.m3u",
		UserAgent: "UpdatedLiveUA/2.0",
	}, &added)
	mu.Lock()
	gotPlUA2, hits2 := lastPlaylistUA, playlistHits
	mu.Unlock()
	if gotPlUA2 != "UpdatedLiveUA/2.0" || hits2 <= hits1 {
		t.Fatalf("cache did not invalidate on UA change: lastPlaylistUA=%q hits=%d->%d", gotPlUA2, hits1, hits2)
	}
}

// MyTV defaults to direct connections even when the global YouTube/TikTok proxy
// or Android's runtime system proxy is active, and opts in live when
// tvboxUseProxy is toggled via /api/v1/settings (#494).
func TestTVBoxProxyDefaultsDirectAndOptInUpdatesLive(t *testing.T) {
	var proxy1Hits, proxy2Hits atomic.Int32
	proxy1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy1Hits.Add(1)
		io.WriteString(w, `{"sites":[{"key":"p1","name":"代理1站点","type":1,"api":"http://203.0.113.1/api"}]}`)
	}))
	defer proxy1.Close()

	proxy2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy2Hits.Add(1)
		io.WriteString(w, `{"sites":[{"key":"p2","name":"代理2站点","type":1,"api":"http://203.0.113.1/api"}]}`)
	}))
	defer proxy2.Close()

	t.Setenv("HTTP_PROXY", proxy1.URL)
	t.Setenv("HTTPS_PROXY", proxy1.URL)
	t.Setenv("NO_PROXY", "")
	t.Cleanup(func() { _ = netproxy.SetRuntimeSystemProxy("") })

	c := startCore(t, Config{SystemProxy: proxy1.URL})

	// Default settings keep tvboxUseProxy=false.
	var s Settings
	if st := call(t, c, "GET", "/api/v1/settings", nil, &s); st != http.StatusOK || s.TVBoxUseProxy {
		t.Fatalf("initial settings: status=%d tvboxUseProxy=%v, want false", st, s.TVBoxUseProxy)
	}

	// Setting the global overseas proxy (for YouTube/TikTok) must NOT route MyTV through it.
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"proxyUrl": proxy1.URL}, &s); st != http.StatusOK || s.ProxyURL != proxy1.URL || s.TVBoxUseProxy {
		t.Fatalf("set global proxy: status=%d s=%+v", st, s)
	}

	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	tv := a.(*tvboxMode)

	// External address (not in isDirectHost) with short timeout must NOT touch proxy1 while tvboxUseProxy=false.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, addErr := tv.AddSource(ctx, TVSourceInput{Kind: "sub", Name: "外网源", URL: "http://203.0.113.1/config.json"})
	cancel()
	if addErr == nil {
		t.Fatalf("expected direct request to unroutable test IP to fail without proxy, proxy1Hits=%d", proxy1Hits.Load())
	}
	if proxy1Hits.Load() != 0 {
		t.Fatalf("MyTV hit proxy1 (%d times) while tvboxUseProxy=false", proxy1Hits.Load())
	}

	// Changing proxyUrl while tvboxUseProxy=false still keeps MyTV direct.
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"proxyUrl": proxy2.URL}, &s); st != http.StatusOK {
		t.Fatalf("update global proxy: status=%d", st)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, _ = tv.AddSource(ctx, TVSourceInput{Kind: "sub", Name: "外网源", URL: "http://203.0.113.1/config.json"})
	cancel()
	if proxy1Hits.Load() != 0 || proxy2Hits.Load() != 0 {
		t.Fatalf("MyTV hit proxy while tvboxUseProxy=false: p1=%d p2=%d", proxy1Hits.Load(), proxy2Hits.Load())
	}

	// Enabling tvboxUseProxy routes MyTV through the active proxyUrl (proxy2) live.
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"tvboxUseProxy": true}, &s); st != http.StatusOK || !s.TVBoxUseProxy {
		t.Fatalf("enable tvboxUseProxy: status=%d s=%+v", st, s)
	}
	var added TVSourceAdded
	if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", Name: "代理源", URL: "http://203.0.113.1/config.json"}, &added); st != http.StatusOK {
		t.Fatalf("add source with tvboxUseProxy=true: status=%d", st)
	}
	if proxy2Hits.Load() != 1 || proxy1Hits.Load() != 0 {
		t.Fatalf("after enabling tvboxUseProxy, hits p1=%d p2=%d, want p1=0 p2=1", proxy1Hits.Load(), proxy2Hits.Load())
	}

	// Updating proxyUrl while tvboxUseProxy=true switches MyTV to proxy1 live.
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"proxyUrl": proxy1.URL}, &s); st != http.StatusOK {
		t.Fatalf("switch proxyUrl: status=%d", st)
	}
	if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", Name: "代理源1", URL: "http://203.0.113.1/config.json"}, &added); st != http.StatusOK {
		t.Fatalf("add source after proxy switch: status=%d", st)
	}
	if proxy1Hits.Load() != 1 || proxy2Hits.Load() != 1 {
		t.Fatalf("after switching proxyUrl, hits p1=%d p2=%d, want p1=1 p2=1", proxy1Hits.Load(), proxy2Hits.Load())
	}

	// Clearing proxyUrl while tvboxUseProxy=true falls back to Android's runtime system proxy.
	if st := call(t, c, "POST", "/api/v1/native/proxy", map[string]string{"proxyUrl": proxy2.URL}, nil); st != http.StatusOK {
		t.Fatalf("native/proxy: status=%d", st)
	}
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"proxyUrl": ""}, &s); st != http.StatusOK || s.ProxyURL != "" || !s.TVBoxUseProxy {
		t.Fatalf("clear proxyUrl: status=%d s=%+v", st, s)
	}
	if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", Name: "系统代理源", URL: "http://203.0.113.1/config.json"}, &added); st != http.StatusOK {
		t.Fatalf("add source via runtime system proxy: status=%d", st)
	}
	if proxy2Hits.Load() != 2 {
		t.Fatalf("runtime system proxy fallback proxy2Hits=%d, want 2", proxy2Hits.Load())
	}

	// Disabling tvboxUseProxy reverts MyTV back to direct even while runtime system proxy stays set.
	if st := call(t, c, "PUT", "/api/v1/settings", map[string]any{"tvboxUseProxy": false}, &s); st != http.StatusOK || s.TVBoxUseProxy {
		t.Fatalf("disable tvboxUseProxy: status=%d s=%+v", st, s)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	_, addErr = tv.AddSource(ctx, TVSourceInput{Kind: "sub", Name: "直连验证", URL: "http://203.0.113.1/config.json"})
	cancel()
	if addErr == nil {
		t.Fatalf("expected direct request after disabling tvboxUseProxy to bypass runtime proxy")
	}
	if proxy1Hits.Load() != 1 || proxy2Hits.Load() != 2 {
		t.Fatalf("after disabling tvboxUseProxy, hits p1=%d p2=%d, want unchanged 1/2", proxy1Hits.Load(), proxy2Hits.Load())
	}
}
