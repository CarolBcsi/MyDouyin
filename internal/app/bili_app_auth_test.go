package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/bili"
)

func newTestBiliAppAuthServer(t *testing.T) (*httptest.Server, *bili.Client, func() []string) {
	t.Helper()
	var (
		mu          sync.Mutex
		feedQueries []string
		pollCount   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck := r.Header.Get("Cookie")
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3_UI_APP","b_4":"B4_UI_APP"}}`))
		case "/x/web-interface/nav":
			switch {
			case strings.Contains(ck, "SESSDATA=SESS_U1"):
				_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":1001,"uname":"普通一号","level_info":{"current_level":4},"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
			case strings.Contains(ck, "SESSDATA=SESS_U2"):
				_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":2002,"uname":"备用二号","level_info":{"current_level":5},"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
			default:
				_, _ = w.Write([]byte(`{"code":-101,"data":{"isLogin":false,"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
			}
		case "/x/passport-login/web/cookie/info":
			_, _ = w.Write([]byte(`{"code":0,"data":{"refresh":false}}`))
		case "/x/passport-login/web/qrcode/generate":
			_, _ = w.Write([]byte(`{"code":0,"data":{"url":"https://passport.bilibili.com/scan?k=WEB_QR","qrcode_key":"WEB_QR"}}`))
		case "/x/passport-login/web/qrcode/poll":
			_, _ = w.Write([]byte(`{"code":0,"data":{"code":86101,"message":"未扫码"}}`))
		case "/x/passport-tv-login/qrcode/auth_code":
			_, _ = w.Write([]byte(`{"code":0,"data":{"url":"https://passport.snm0516.aisee.tv/h5/auth?auth_code=TV_AUTH_1","auth_code":"TV_AUTH_1"}}`))
		case "/x/passport-tv-login/qrcode/poll":
			mu.Lock()
			pollCount++
			n := pollCount
			mu.Unlock()
			if n == 1 {
				_, _ = w.Write([]byte(`{"code":86090,"message":"已扫码未确认"}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"code": 0,
				"data": {
					"mid": 1001,
					"access_token": "AK_UI_1001",
					"refresh_token": "RT_UI_1001",
					"expires_in": 15552000,
					"cookie_info": {
						"cookies": [
							{"name": "SESSDATA", "value": "SESS_U1"},
							{"name": "bili_jct", "value": "CSRF_U1"},
							{"name": "DedeUserID", "value": "1001"}
						]
					}
				}
			}`))
		case "/x/v2/feed/index":
			mu.Lock()
			feedQueries = append(feedQueries, r.URL.RawQuery)
			mu.Unlock()
			title := "游客模式默认推荐"
			bvid := "BV1guest0001"
			if r.URL.Query().Get("access_key") == "AK_UI_1001" {
				title = "已授权个性化推荐内容"
				bvid = "BV1auth00001"
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","bvid":"` + bvid + `","title":"` + title + `","args":{"aid":101,"up_id":55,"up_name":"测试UP"},"player_args":{"aid":101,"cid":201,"duration":120}}]}}`))
		case "/x/web-interface/wbi/index/top/feed/rcmd":
			_, _ = w.Write([]byte(`{"code":0,"data":{"item":[{"id":2,"bvid":"BV1web000001","cid":202,"title":"网页端推荐内容","duration":90,"owner":{"mid":66,"name":"网页UP"}}]}}`))
		case "/x/web-interface/wbi/search/square":
			_, _ = w.Write([]byte(`{"code":0,"data":{"trending":{"list":[]}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := bili.New(bili.Config{
		ProfileDir:  t.TempDir(),
		HTTPClient:  srv.Client(),
		BaseURL:     srv.URL,
		AppBaseURL:  srv.URL,
		PassportURL: srv.URL,
		WebURL:      srv.URL,
	})
	getQueries := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), feedQueries...)
	}
	return srv, c, getQueries
}

func TestBiliHomepageAppAuthPromptDismissAndOneClickQRAuthorize(t *testing.T) {
	t.Parallel()
	_, client, getQueries := newTestBiliAppAuthServer(t)
	client.SetSession(bili.Session{
		SESSDATA:   "SESS_U2",
		BiliJCT:    "CSRF_U2",
		DedeUserID: "2002",
		Account:    bili.Account{MID: 2002, Name: "备用二号"},
	})
	client.SetSession(bili.Session{
		SESSDATA:   "SESS_U1",
		BiliJCT:    "CSRF_U1",
		DedeUserID: "1001",
		Account:    bili.Account{MID: 1001, Name: "普通一号"},
	})

	a, tt, _ := newBiliTestApp(t, client)
	tt.SetSize(1600, 960)
	a.switchMode(modeBili)
	b := a.ensureBili()
	b.qrPollInterval = 10 * time.Millisecond

	waitUntil(t, a, tt, "guest App feed and auth prompt visible", func() bool {
		return tt.HasText("游客模式默认推荐") && tt.HasText("扫码开启个性化推荐")
	})

	// Switching to 网页推荐 hides the App auth prompt; switching back shows it again.
	if err := tt.Click("网页推荐"); err != nil {
		t.Fatalf("click 网页推荐: %v", err)
	}
	waitUntil(t, a, tt, "web feed loaded without App auth prompt", func() bool {
		return tt.HasText("网页端推荐内容") && !tt.HasText("扫码开启个性化推荐")
	})
	if err := tt.Click("App 推荐"); err != nil {
		t.Fatalf("click App 推荐: %v", err)
	}
	waitUntil(t, a, tt, "App auth prompt restored", func() bool {
		return tt.HasText("扫码开启个性化推荐")
	})

	// Dismissing hides the prompt for account 1001, but switching to account 2002 shows it for 2002.
	if err := tt.Click("暂不提示"); err != nil {
		t.Fatalf("click 暂不提示: %v", err)
	}
	tt.Frame()
	if tt.HasText("扫码开启个性化推荐") {
		t.Fatal("expected App auth prompt hidden after dismiss")
	}
	a.biliSwitchAccount("2002")
	tt.Frame()
	if !tt.HasText("扫码开启个性化推荐") {
		t.Fatalf("expected App auth prompt shown for other unauthorized account 2002; texts=%q", tt.Texts())
	}

	// Open account dialog for unauthorized account 2002 -> shows APP 授权 action, then close and use 1-click homepage CTA.
	if err := tt.Click("备用二号"); err != nil {
		t.Fatalf("open account dialog: %v", err)
	}
	tt.Frame()
	if !tt.HasText("扫码授权后可开启个性化 App 推荐") || !tt.HasText("APP 授权") {
		t.Fatalf("account dialog missing App auth prompt; texts=%q", tt.Texts())
	}
	b.accountOpen = false
	tt.Frame()

	// Click 1-click CTA on homepage banner -> opens login dialog directly on APP 授权 tab.
	if err := tt.Click("扫码开启个性化推荐"); err != nil {
		t.Fatalf("click 扫码开启个性化推荐: %v", err)
	}
	tt.Frame()
	if !b.loginOpen || biliLoginStateOf(b).tab != biliAuthTabAppQR {
		t.Fatalf("expected login dialog open on biliAuthTabAppQR, got open=%v tab=%v", b.loginOpen, biliLoginStateOf(b).tab)
	}

	// Poll completes -> modal closes, HasAppAuth becomes true, banner stays gone, and AppRecommend reloads with access_key.
	waitUntil(t, a, tt, "personalized App feed loaded after QR auth", func() bool {
		return !b.loginOpen && client.HasAppAuth() && tt.HasText("已授权个性化推荐内容") && !tt.HasText("扫码开启个性化推荐")
	})

	qs := getQueries()
	var sawAuthedQuery bool
	for _, q := range qs {
		if strings.Contains(q, "access_key=AK_UI_1001") {
			sawAuthedQuery = true
			break
		}
	}
	if !sawAuthedQuery {
		t.Fatalf("expected /x/v2/feed/index called with access_key=AK_UI_1001, got queries=%v", qs)
	}

	// Re-open account dialog: should now display APP 已授权 badge instead of prompt.
	if err := tt.Click("普通一号"); err != nil {
		t.Fatalf("re-open account dialog: %v", err)
	}
	tt.Frame()
	if !tt.HasText("APP 已授权") || tt.HasText("扫码授权后可开启个性化 App 推荐") {
		t.Fatalf("expected APP 已授权 badge in account dialog; texts=%q", tt.Texts())
	}
}

func TestBiliLoginModalAppAuthTabDirectSignInAndEnglishI18n(t *testing.T) {
	_, client, _ := newTestBiliAppAuthServer(t)

	a, tt, _ := newBiliTestApp(t, client)
	tt.SetSize(1600, 960)
	a.switchMode(modeBili)
	b := a.ensureBili()
	b.qrPollInterval = 10 * time.Millisecond

	waitUntil(t, a, tt, "signed-out guest feed loaded without banner", func() bool {
		return tt.HasText("游客模式默认推荐")
	})
	if tt.HasText("扫码开启个性化推荐") {
		t.Fatal("signed-out user should not see web-cookie-only App auth prompt")
	}

	// Open login dialog and switch to APP 授权 tab -> single scan signs in + authorizes App feed.
	a.biliOpenLogin()
	tt.Frame()
	if !tt.HasText("APP 授权") {
		t.Fatalf("login dialog missing APP 授权 tab; texts=%q", tt.Texts())
	}
	if err := tt.Click("APP 授权"); err != nil {
		t.Fatalf("click APP 授权 tab: %v", err)
	}
	waitUntil(t, a, tt, "signed in and personalized via APP 授权 tab", func() bool {
		return !b.loginOpen && b.signedIn && b.account.MID == 1001 && client.HasAppAuth() && tt.HasText("已授权个性化推荐内容")
	})

	// Verify English i18n templates render cleanly.
	setUILang(langEnglish)
	t.Cleanup(func() { setUILang("") })
	if got := tl("已开启个性化 App 推荐：普通一号"); got != "Personalized App feed enabled: 普通一号" {
		t.Fatalf("English App auth toast = %q", got)
	}
	if got := tl("扫码开启个性化推荐"); got != "Scan to personalize" {
		t.Fatalf("English App auth CTA = %q", got)
	}
}

type stubAppAuthBiliService struct {
	*stubBiliService
	hasAppAuth atomic.Bool
}

func (s *stubAppAuthBiliService) HasAppAuth() bool {
	return s.hasAppAuth.Load()
}

func (s *stubAppAuthBiliService) AppQRGenerate(context.Context) (bili.QRCode, error) {
	return bili.QRCode{URL: "https://passport.snm0516.aisee.tv/h5/auth?auth_code=STUB", Key: "STUB"}, nil
}

func (s *stubAppAuthBiliService) AppQRPoll(context.Context, string) (bili.QRPollResult, error) {
	return bili.QRPollResult{Status: bili.QRWaiting, Message: "等待扫码"}, nil
}

func makeTestBiliVideos(prefix string, count int, baseID int64, upName string) []bili.Video {
	out := make([]bili.Video, count)
	for i := range count {
		id := baseID + int64(i)
		out[i] = bili.Video{
			AID:   id,
			BVID:  fmt.Sprintf("BV1t%08d", id),
			CID:   1000 + id,
			Title: fmt.Sprintf("%s_%d", prefix, i+1),
			Owner: bili.Author{MID: 55, Name: upName},
		}
	}
	return out
}

func TestBiliAppRecommendPassesZeroIdxAndPullSemantics(t *testing.T) {
	t.Parallel()
	type appRecCall struct {
		idx  int
		pull bool
	}
	var (
		mu    sync.Mutex
		calls []appRecCall
		seq   int
	)
	svc := &stubBiliService{
		appRecommendFn: func(_ context.Context, idx int, pull bool) ([]bili.Video, error) {
			mu.Lock()
			calls = append(calls, appRecCall{idx: idx, pull: pull})
			seq++
			n := seq
			mu.Unlock()
			return makeTestBiliVideos(fmt.Sprintf("App推荐批次%d", n), 60, int64(n*100), "测试UP"), nil
		},
	}

	callSnapshot := func() []appRecCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]appRecCall(nil), calls...)
	}

	a, tt, _ := newBiliTestApp(t, svc)
	tt.SetSize(1600, 960)
	a.switchMode(modeBili)

	// 1. Initial load -> idx=0, pull=true
	waitUntil(t, a, tt, "initial App recommend loaded", func() bool {
		return tt.HasText("App推荐批次1_1") && !a.bili.homeList(0).loading
	})
	afterInit := callSnapshot()
	if len(afterInit) == 0 || afterInit[0] != (appRecCall{idx: 0, pull: true}) {
		t.Fatalf("initial AppRecommend call = %+v, want first call {idx:0 pull:true}", afterInit)
	}

	// 2. Explicit load more -> idx=0, pull=false
	beforeMore1 := len(a.bili.homeList(0).items)
	callsBeforeMore1 := len(callSnapshot())
	a.biliLoadHome(0, false)
	waitUntil(t, a, tt, "load-more App recommend appended", func() bool {
		return len(a.bili.homeList(0).items) > beforeMore1 && !a.bili.homeList(0).loading
	})
	afterMore1 := callSnapshot()
	if len(afterMore1) <= callsBeforeMore1 || afterMore1[callsBeforeMore1] != (appRecCall{idx: 0, pull: false}) {
		t.Fatalf("load-more AppRecommend call = %+v (from %d), want {idx:0 pull:false}", afterMore1, callsBeforeMore1)
	}

	// 3. Refresh (换一换) -> idx=0, pull=true
	callsBeforeRefresh := len(callSnapshot())
	a.biliRefreshHome(0)
	waitUntil(t, a, tt, "refresh App recommend loaded", func() bool {
		return !tt.HasText("App推荐批次1_1") && len(a.bili.homeList(0).items) > 0 && !a.bili.homeList(0).loading
	})
	afterRefresh := callSnapshot()
	if len(afterRefresh) <= callsBeforeRefresh || afterRefresh[callsBeforeRefresh] != (appRecCall{idx: 0, pull: true}) {
		t.Fatalf("refresh AppRecommend call = %+v (from %d), want {idx:0 pull:true}", afterRefresh, callsBeforeRefresh)
	}

	// 4. Explicit load more after refresh -> idx=0, pull=false
	beforeMore2 := len(a.bili.homeList(0).items)
	callsBeforeMore2 := len(callSnapshot())
	a.biliLoadHome(0, false)
	waitUntil(t, a, tt, "second load-more App recommend appended", func() bool {
		return len(a.bili.homeList(0).items) > beforeMore2 && !a.bili.homeList(0).loading
	})
	allCalls := callSnapshot()
	if len(allCalls) <= callsBeforeMore2 || allCalls[callsBeforeMore2] != (appRecCall{idx: 0, pull: false}) {
		t.Fatalf("second load-more AppRecommend call = %+v (from %d), want {idx:0 pull:false}", allCalls, callsBeforeMore2)
	}
	for i, c := range allCalls {
		if c.idx != 0 {
			t.Fatalf("AppRecommend call[%d] passed non-zero idx=%d (all=%+v)", i, c.idx, allCalls)
		}
	}
}

func TestBiliStartupCookieRefreshReloadsAppRecommend(t *testing.T) {
	t.Parallel()
	type appRecCall struct {
		idx  int
		pull bool
	}
	var (
		mu       sync.Mutex
		calls    []appRecCall
		rotated  atomic.Bool
		allowRef = make(chan struct{})
		once     sync.Once
	)
	t.Cleanup(func() { once.Do(func() { close(allowRef) }) })

	base := &stubBiliService{
		loggedIn: true,
		account:  bili.Account{MID: 1001, Name: "普通一号"},
		refreshCookieFn: func(ctx context.Context) (bool, error) {
			select {
			case <-allowRef:
			case <-ctx.Done():
				return false, ctx.Err()
			}
			rotated.Store(true)
			return true, nil
		},
	}
	svc := &stubAppAuthBiliService{stubBiliService: base}
	base.appRecommendFn = func(_ context.Context, idx int, pull bool) ([]bili.Video, error) {
		mu.Lock()
		calls = append(calls, appRecCall{idx: idx, pull: pull})
		mu.Unlock()
		if !rotated.Load() {
			return makeTestBiliVideos("游客模式初始推荐", 60, 100, "游客UP"), nil
		}
		// Simulate AppRecommend deriving access_key once Web cookies are refreshed.
		svc.hasAppAuth.Store(true)
		return makeTestBiliVideos("刷新Cookie后个性化推荐", 60, 200, "专属UP"), nil
	}

	a, tt, _ := newBiliTestApp(t, svc)
	tt.SetSize(1600, 960)
	a.switchMode(modeBili)

	waitUntil(t, a, tt, "initial guest feed loaded before cookie refresh", func() bool {
		return tt.HasText("游客模式初始推荐_1") && tt.HasText("扫码开启个性化推荐") && !a.bili.homeList(0).loading
	})
	mu.Lock()
	callsBeforeRefresh := len(calls)
	mu.Unlock()

	once.Do(func() { close(allowRef) })

	waitUntil(t, a, tt, "personalized feed auto-reloaded after startup cookie refresh", func() bool {
		return svc.HasAppAuth() &&
			tt.HasText("刷新Cookie后个性化推荐_1") &&
			!tt.HasText("游客模式初始推荐_1") &&
			!tt.HasText("扫码开启个性化推荐")
	})

	mu.Lock()
	got := append([]appRecCall(nil), calls...)
	mu.Unlock()
	if callsBeforeRefresh == 0 || len(got) <= callsBeforeRefresh {
		t.Fatalf("expected post-refresh AppRecommend reload after %d initial calls, got %+v", callsBeforeRefresh, got)
	}
	if got[callsBeforeRefresh] != (appRecCall{idx: 0, pull: true}) {
		t.Fatalf("post-refresh AppRecommend call = %+v, want {idx:0 pull:true} (all=%+v)", got[callsBeforeRefresh], got)
	}
	for i, c := range got {
		if c.idx != 0 {
			t.Fatalf("AppRecommend call[%d] passed non-zero idx=%d (all=%+v)", i, c.idx, got)
		}
	}
}
