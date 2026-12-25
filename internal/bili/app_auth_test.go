package bili

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func verifySignedQuery(t *testing.T, raw, wantAppKey, appSec string) url.Values {
	t.Helper()
	base, gotSign, ok := strings.Cut(raw, "&sign=")
	if !ok || len(gotSign) != 32 {
		t.Fatalf("missing or invalid sign in %q", raw)
	}
	sum := md5.Sum([]byte(base + appSec))
	if wantSign := hex.EncodeToString(sum[:]); gotSign != wantSign {
		t.Fatalf("sign = %q, want %q (base=%q)", gotSign, wantSign, base)
	}
	vals, err := url.ParseQuery(base)
	if err != nil {
		t.Fatalf("ParseQuery(%q): %v", base, err)
	}
	if got := vals.Get("appkey"); got != wantAppKey {
		t.Fatalf("appkey = %q, want %q", got, wantAppKey)
	}
	return vals
}

func TestAppQRAuthFlowSigningAndCookies(t *testing.T) {
	t.Parallel()
	var (
		mu         sync.Mutex
		pollRound  int
		genBody    string
		pollBodies []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3_TV","b_4":"B4_TV"}}`))
		case "/x/passport-tv-login/qrcode/auth_code":
			if r.Method != http.MethodPost {
				t.Errorf("auth_code method = %s, want POST", r.Method)
			}
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			genBody = string(b)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"code":0,"message":"0","data":{"url":"https://passport.snm0516.aisee.tv/h5/auth?auth_code=AUTH_CODE_1","auth_code":"AUTH_CODE_1"}}`))
		case "/x/passport-tv-login/qrcode/poll":
			if r.Method != http.MethodPost {
				t.Errorf("poll method = %s, want POST", r.Method)
			}
			b, _ := io.ReadAll(r.Body)
			mu.Lock()
			pollRound++
			round := pollRound
			pollBodies = append(pollBodies, string(b))
			mu.Unlock()
			switch round {
			case 1:
				_, _ = w.Write([]byte(`{"code":86039,"message":"二维码尚未确认"}`))
			case 2:
				_, _ = w.Write([]byte(`{"code":86090,"message":"二维码已扫码未确认"}`))
			case 3:
				_, _ = w.Write([]byte(`{"code":86038,"message":"二维码已失效"}`))
			default:
				_, _ = w.Write([]byte(`{
					"code": 0,
					"message": "0",
					"data": {
						"mid": 2002,
						"access_token": "APP_AK_2002",
						"refresh_token": "APP_RT_2002",
						"expires_in": 15552000,
						"token_info": {
							"mid": 2002,
							"access_token": "APP_AK_2002",
							"refresh_token": "APP_RT_2002",
							"expires_in": 15552000
						},
						"cookie_info": {
							"cookies": [
								{"name": "SESSDATA", "value": "SESS_TV_2002"},
								{"name": "bili_jct", "value": "CSRF_TV_2002"},
								{"name": "DedeUserID", "value": "2002"},
								{"name": "DedeUserID__ckMd5", "value": "MD5_TV_2002"},
								{"name": "sid", "value": "SID_TV_2002"}
							]
						}
					}
				}`))
			}
		case "/x/web-interface/nav":
			if strings.Contains(r.Header.Get("Cookie"), "SESSDATA=SESS_TV_2002") {
				_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":2002,"uname":"电视扫码号","level_info":{"current_level":6},"vipType":2,"vipStatus":1,"vip_label":{"text":"年度大会员"}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":-101,"data":{"isLogin":false}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Unix(1735689600, 0)
	c := New(Config{
		ProfileDir:  dir,
		BaseURL:     srv.URL,
		PassportURL: srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.nowFn = func() time.Time { return now }

	ctx := context.Background()
	qr, err := c.AppQRGenerate(ctx)
	if err != nil {
		t.Fatalf("AppQRGenerate: %v", err)
	}
	if qr.Key != "AUTH_CODE_1" || !strings.Contains(qr.URL, "AUTH_CODE_1") {
		t.Fatalf("unexpected QR: %+v", qr)
	}
	genVals := verifySignedQuery(t, genBody, tvAuthAppKey, tvAuthAppSec)
	if genVals.Get("local_id") != "0" || genVals.Get("ts") != "1735689600" {
		t.Fatalf("unexpected auth_code params: %v", genVals)
	}

	r1, err := c.AppQRPoll(ctx, qr.Key)
	if err != nil || r1.Status != QRWaiting {
		t.Fatalf("poll 1 = %+v, err=%v", r1, err)
	}
	r2, err := c.AppQRPoll(ctx, qr.Key)
	if err != nil || r2.Status != QRScanned {
		t.Fatalf("poll 2 = %+v, err=%v", r2, err)
	}
	r3, err := c.AppQRPoll(ctx, qr.Key)
	if err != nil || r3.Status != QRExpired {
		t.Fatalf("poll 3 = %+v, err=%v", r3, err)
	}
	r4, err := c.AppQRPoll(ctx, qr.Key)
	if err != nil || r4.Status != QRSuccess {
		t.Fatalf("poll 4 = %+v, err=%v", r4, err)
	}
	if r4.Account.MID != 2002 || r4.Account.Name != "电视扫码号" {
		t.Fatalf("poll 4 account = %+v", r4.Account)
	}
	if !c.LoggedIn() || !c.HasAppAuth() {
		t.Fatalf("expected LoggedIn=%v HasAppAuth=%v", c.LoggedIn(), c.HasAppAuth())
	}

	mu.Lock()
	firstPollBody := pollBodies[0]
	mu.Unlock()
	pollVals := verifySignedQuery(t, firstPollBody, tvAuthAppKey, tvAuthAppSec)
	if pollVals.Get("auth_code") != "AUTH_CODE_1" || pollVals.Get("local_id") != "0" {
		t.Fatalf("unexpected poll params: %v", pollVals)
	}

	// Reload from disk and confirm access_key, app_refresh_token, and expiry persisted.
	reloaded := New(Config{ProfileDir: dir})
	reloaded.nowFn = func() time.Time { return now.Add(time.Hour) }
	if !reloaded.HasAppAuth() {
		t.Fatal("reloaded client lost HasAppAuth()")
	}
	accs := reloaded.Accounts()
	if len(accs) != 1 || accs[0].Session.AccessKey != "APP_AK_2002" || accs[0].Session.AppRefreshToken != "APP_RT_2002" {
		t.Fatalf("unexpected reloaded accounts: %+v", accs)
	}
	wantExp := now.Add(15552000 * time.Second)
	if !accs[0].Session.AppTokenExpiresAt.Equal(wantExp) {
		t.Fatalf("AppTokenExpiresAt = %v, want %v", accs[0].Session.AppTokenExpiresAt, wantExp)
	}
}

func TestAppQRAuthorizeExistingWebAccountWithoutReturnedCookies(t *testing.T) {
	t.Parallel()
	var pollMID int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/passport-tv-login/qrcode/poll":
			if pollMID == 1001 {
				_, _ = w.Write([]byte(`{"code":0,"data":{"mid":1001,"access_token":"AK_ONLY_1001","refresh_token":"RT_ONLY_1001","expires_in":3600}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"mid":9999,"access_token":"AK_OTHER_9999","refresh_token":"RT_9999","expires_in":3600}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		ProfileDir:  t.TempDir(),
		BaseURL:     srv.URL,
		PassportURL: srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.SetSession(Session{
		SESSDATA:     "SESS_WEB_1001",
		BiliJCT:      "CSRF_WEB_1001",
		DedeUserID:   "1001",
		RefreshToken: "WEB_AC_TIME_1001",
		Account:      Account{MID: 1001, Name: "网页已登录号"},
	})

	// Scanning a different account without returned Web cookies must fail cleanly without corrupting account 1001.
	pollMID = 9999
	if _, err := c.AppQRPoll(context.Background(), "CODE_OTHER"); err == nil {
		t.Fatal("expected error when token-only poll returns mismatched MID")
	}
	if c.HasAppAuth() || c.CurrentAccount().MID != 1001 {
		t.Fatalf("mismatched poll corrupted active state: hasApp=%v acc=%+v", c.HasAppAuth(), c.CurrentAccount())
	}

	// Scanning matching account 1001 attaches access_key while preserving Web cookies & web RefreshToken.
	pollMID = 1001
	res, err := c.AppQRPoll(context.Background(), "CODE_MATCH")
	if err != nil || res.Status != QRSuccess {
		t.Fatalf("AppQRPoll matching MID: res=%+v err=%v", res, err)
	}
	if !c.HasAppAuth() {
		t.Fatal("expected HasAppAuth() == true after matching token-only poll")
	}
	accs := c.Accounts()
	if len(accs) != 1 || accs[0].Session.SESSDATA != "SESS_WEB_1001" || accs[0].Session.RefreshToken != "WEB_AC_TIME_1001" || accs[0].Session.AccessKey != "AK_ONLY_1001" {
		t.Fatalf("unexpected account session after attach: %+v", accs)
	}
}

func TestMultiAccountAccessKeySwitchPersistenceAndCookieRefresh(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3_MA","b_4":"B4_MA"}}`))
		case "/x/passport-login/web/cookie/info":
			_, _ = w.Write([]byte(`{"code":0,"data":{"refresh":true,"timestamp":1735000000000}}`))
		case "/x/passport-login/web/cookie/refresh":
			http.SetCookie(w, &http.Cookie{Name: "SESSDATA", Value: "SESS_A_ROTATED"})
			http.SetCookie(w, &http.Cookie{Name: "bili_jct", Value: "CSRF_A_ROTATED"})
			_, _ = w.Write([]byte(`{"code":0,"data":{"refresh_token":"WEB_REF_A_NEW"}}`))
		case "/x/passport-login/web/confirm/refresh":
			_, _ = w.Write([]byte(`{"code":0}`))
		default:
			if strings.HasPrefix(r.URL.Path, "/correspond/1/") {
				_, _ = w.Write([]byte(`<html><body><div id="1-name">R_CSRF_A</div></body></html>`))
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Unix(1735689600, 0)
	c := New(Config{
		ProfileDir:  dir,
		BaseURL:     srv.URL,
		PassportURL: srv.URL,
		WebURL:      srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.nowFn = func() time.Time { return now }

	// Account A has an access_key; Account B has Web cookies only.
	c.SetSession(Session{
		SESSDATA:          "SESS_A",
		BiliJCT:           "CSRF_A",
		DedeUserID:        "1001",
		RefreshToken:      "WEB_REF_A",
		AccessKey:         "AK_ACCOUNT_A",
		AppRefreshToken:   "ART_ACCOUNT_A",
		AppTokenExpiresAt: now.Add(24 * time.Hour),
		Account:           Account{MID: 1001, Name: "账号A"},
	})
	c.SetSession(Session{
		SESSDATA:   "SESS_B",
		BiliJCT:    "CSRF_B",
		DedeUserID: "2002",
		Account:    Account{MID: 2002, Name: "账号B"},
	})

	if c.HasAppAuth() {
		t.Fatal("Account B should not have AppAuth")
	}

	// Switch to Account A -> gains Account A's access_key.
	if err := c.SwitchAccount("1001"); err != nil {
		t.Fatalf("SwitchAccount(1001): %v", err)
	}
	if !c.HasAppAuth() || c.appAccessKey() != "AK_ACCOUNT_A" {
		t.Fatalf("Account A access_key = %q, want AK_ACCOUNT_A", c.appAccessKey())
	}

	// Web cookie refresh on Account A must preserve Account A's access_key.
	refreshed, err := c.CheckAndRefreshCookie(context.Background())
	if err != nil || !refreshed {
		t.Fatalf("CheckAndRefreshCookie = (%v, %v)", refreshed, err)
	}
	if !c.HasAppAuth() || c.appAccessKey() != "AK_ACCOUNT_A" {
		t.Fatalf("cookie refresh wiped access_key: has=%v ak=%q", c.HasAppAuth(), c.appAccessKey())
	}

	// Switch back to Account B, then reload from disk -> each account retains its own access_key state.
	if err := c.SwitchAccount("2002"); err != nil {
		t.Fatalf("SwitchAccount(2002): %v", err)
	}
	c2 := New(Config{ProfileDir: dir})
	c2.nowFn = func() time.Time { return now.Add(time.Hour) }
	if c2.HasAppAuth() {
		t.Fatal("reloaded active Account B should not have AppAuth")
	}
	if err := c2.SwitchAccount("1001"); err != nil {
		t.Fatalf("reloaded SwitchAccount(1001): %v", err)
	}
	if !c2.HasAppAuth() || c2.appAccessKey() != "AK_ACCOUNT_A" {
		t.Fatalf("reloaded Account A lost access_key: has=%v ak=%q", c2.HasAppAuth(), c2.appAccessKey())
	}
}

func TestAppRecommendSignsAccessKeyAndHandlesExpiredTokenGracefully(t *testing.T) {
	t.Parallel()
	var (
		mu      sync.Mutex
		queries []string
		headers []http.Header
		reject  bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3_FEED","b_4":"B4_FEED"}}`))
		case "/x/v2/feed/index":
			mu.Lock()
			queries = append(queries, r.URL.RawQuery)
			headers = append(headers, r.Header.Clone())
			shouldReject := reject
			mu.Unlock()
			if shouldReject && r.URL.Query().Get("access_key") != "" {
				_, _ = w.Write([]byte(`{"code":-658,"message":"Token 过期"}`))
				return
			}
			title := "游客推荐视频"
			if r.URL.Query().Get("access_key") == "AK_PERSONAL_1" {
				title = "个性化已授权视频"
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","idx":1735689610,"param":"80433022","title":"` + title + `","args":{"aid":80433022,"up_id":546195,"up_name":"老番茄"},"player_args":{"aid":80433022,"cid":137649199,"duration":180}}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	now := time.Unix(1735689600, 0)
	c := New(Config{
		ProfileDir:  dir,
		BaseURL:     srv.URL,
		AppBaseURL:  srv.URL,
		PassportURL: srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.nowFn = func() time.Time { return now }
	c.SetSession(Session{
		SESSDATA:          "SESS_KEEP",
		BiliJCT:           "CSRF_KEEP",
		DedeUserID:        "1001",
		AccessKey:         "AK_PERSONAL_1",
		AppRefreshToken:   "RT_1",
		AppTokenExpiresAt: now.Add(2 * time.Hour),
		Account:           Account{MID: 1001, Name: "测试号"},
	})

	// 1. Authorized request includes access_key BEFORE signing and authed routing headers.
	videos, err := c.AppRecommend(context.Background(), 1, true)
	if err != nil {
		t.Fatalf("AppRecommend(authed): %v", err)
	}
	if len(videos) != 1 || videos[0].Title != "个性化已授权视频" {
		t.Fatalf("unexpected videos: %+v", videos)
	}
	mu.Lock()
	q0 := queries[0]
	h0 := headers[0]
	mu.Unlock()
	if !strings.HasPrefix(q0, "access_key=AK_PERSONAL_1&appkey="+tvAuthAppKey) {
		t.Fatalf("expected access_key sorted first before tvAuthAppKey in %q", q0)
	}
	vals0 := verifySignedQuery(t, q0, tvAuthAppKey, tvAuthAppSec)
	if vals0.Get("access_key") != "AK_PERSONAL_1" {
		t.Fatalf("access_key = %q", vals0.Get("access_key"))
	}
	if h0.Get("x-bili-mid") != "1001" || h0.Get("x-bili-aurora-eid") != auroraEID("1001") || h0.Get("Cookie") != "" {
		t.Fatalf("authed headers mismatch: mid=%q eid=%q cookie=%q", h0.Get("x-bili-mid"), h0.Get("x-bili-aurora-eid"), h0.Get("Cookie"))
	}

	// 2. Server rejects access_key with -658: clears ONLY access_key, keeps Web session, retries once as guest with consistent guest headers.
	mu.Lock()
	reject = true
	queries = nil
	headers = nil
	mu.Unlock()

	videos2, err := c.AppRecommend(context.Background(), 2, false)
	if err != nil {
		t.Fatalf("AppRecommend(expired fallback): %v", err)
	}
	if len(videos2) != 1 || videos2[0].Title != "游客推荐视频" {
		t.Fatalf("expected seamless fallback video, got %+v", videos2)
	}
	mu.Lock()
	gotQ := append([]string(nil), queries...)
	gotH := append([]http.Header(nil), headers...)
	mu.Unlock()
	if len(gotQ) != 2 {
		t.Fatalf("expected 2 requests (with expired access_key, then retry without), got %d: %v", len(gotQ), gotQ)
	}
	if !strings.Contains(gotQ[0], "access_key=AK_PERSONAL_1") {
		t.Fatalf("first attempt missing access_key: %q", gotQ[0])
	}
	if strings.Contains(gotQ[1], "access_key=") {
		t.Fatalf("retry attempt must omit access_key: %q", gotQ[1])
	}
	retryVals := verifySignedQuery(t, gotQ[1], appFeedKey, appFeedSec)
	if retryVals.Get("login_event") != "1" || retryVals.Get("open_event") != "cold" || retryVals.Get("flush") != "0" {
		t.Fatalf("guest retry params = login_event:%q open_event:%q flush:%q", retryVals.Get("login_event"), retryVals.Get("open_event"), retryVals.Get("flush"))
	}
	if gotH[1].Get("x-bili-mid") != "0" || gotH[1].Get("x-bili-aurora-eid") != "" || gotH[1].Get("Cookie") != "" {
		t.Fatalf("guest fallback headers mismatch: mid=%q eid=%q cookie=%q", gotH[1].Get("x-bili-mid"), gotH[1].Get("x-bili-aurora-eid"), gotH[1].Get("Cookie"))
	}

	if c.HasAppAuth() {
		t.Fatal("expected expired access_key to be cleared after -658")
	}
	if !c.LoggedIn() || c.CurrentAccount().MID != 1001 {
		t.Fatalf("Web session must remain intact after clearing expired access_key: loggedIn=%v acc=%+v", c.LoggedIn(), c.CurrentAccount())
	}

	// Confirm cleared access_key persisted to disk while Web cookies remain persisted.
	cReload := New(Config{ProfileDir: dir})
	if !cReload.LoggedIn() || cReload.HasAppAuth() {
		t.Fatalf("reloaded state after token clear: loggedIn=%v hasAppAuth=%v", cReload.LoggedIn(), cReload.HasAppAuth())
	}
}

// A Web login from before App auth existed gets its access_key without another
// QR scan, and keeps its own Web cookies.
func TestAppRecommendDerivesAccessKeyFromWebLogin(t *testing.T) {
	t.Parallel()
	var (
		authCodes     atomic.Int32
		mu            sync.Mutex
		confirmOrigin string
	)
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/passport-tv-login/qrcode/auth_code":
			authCodes.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{"url":"https://example.invalid/h5?auth_code=AC1","auth_code":"AC1"}}`))
		case "/x/passport-tv-login/h5/qrcode/confirm":
			mu.Lock()
			confirmOrigin = r.Header.Get("Origin")
			mu.Unlock()
			_ = r.ParseForm()
			if r.PostForm.Get("auth_code") != "AC1" || r.PostForm.Get("csrf") != "CSRF_WEB" || !strings.Contains(r.Header.Get("Cookie"), "SESSDATA=SESS_WEB") {
				_, _ = w.Write([]byte(`{"code":-101,"message":"账号未登录"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"message":"OK"}`))
		case "/x/passport-tv-login/qrcode/poll":
			_, _ = w.Write([]byte(`{"code":0,"data":{"token_info":{"mid":1001,"access_token":"AK_DERIVED","refresh_token":"RT","expires_in":15552000},"cookie_info":{"cookies":[{"name":"SESSDATA","value":"SESS_TV"},{"name":"bili_jct","value":"CSRF_TV"}]}}}`))
		case "/x/v2/feed/index":
			title := "游客推荐视频"
			if r.URL.Query().Get("access_key") == "AK_DERIVED" {
				title = "个性化推荐视频"
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","title":"` + title + `","args":{"aid":80433022,"up_id":546195,"up_name":"老番茄"},"avatar":{"cover":"https://i0.hdslb.com/bfs/face/a.jpg"}}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	c := New(Config{ProfileDir: t.TempDir(), BaseURL: srv.URL, AppBaseURL: srv.URL, PassportURL: srv.URL, HTTPClient: srv.Client()})
	c.SetSession(Session{SESSDATA: "SESS_WEB", BiliJCT: "CSRF_WEB", DedeUserID: "1001", RefreshToken: "WEB_RT", Account: Account{MID: 1001, Name: "老用户"}})

	for range 2 {
		videos, err := c.AppRecommend(context.Background(), 0, true)
		if err != nil {
			t.Fatalf("AppRecommend: %v", err)
		}
		if len(videos) != 1 || videos[0].Title != "个性化推荐视频" || videos[0].Owner.Avatar == "" {
			t.Fatalf("want a personalized card with an UP avatar, got %+v", videos)
		}
	}
	if n := authCodes.Load(); n != 1 {
		t.Fatalf("access_key should be derived once and reused, auth codes requested: %d", n)
	}
	mu.Lock()
	gotOrigin := confirmOrigin
	mu.Unlock()
	if gotOrigin != srvURL {
		t.Fatalf("h5/qrcode/confirm Origin = %q, want %q", gotOrigin, srvURL)
	}
	accs := c.Accounts()
	if !c.HasAppAuth() || len(accs) != 1 || accs[0].Session.SESSDATA != "SESS_WEB" || accs[0].Session.RefreshToken != "WEB_RT" {
		t.Fatalf("Web cookies must stay as they were: hasApp=%v accounts=%+v", c.HasAppAuth(), accs)
	}
}

func TestAppAuthCooldownResetAfterCookieRefreshAndExpiredToken(t *testing.T) {
	t.Parallel()
	var (
		authCodes     atomic.Int32
		mu            sync.Mutex
		confirmOrigin string
		feedReqs      []url.Values
		derivedCount  int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3_CR","b_4":"B4_CR"}}`))
		case "/x/passport-login/web/cookie/info":
			_, _ = w.Write([]byte(`{"code":0,"data":{"refresh":true,"timestamp":1735000000000}}`))
		case "/x/passport-login/web/cookie/refresh":
			http.SetCookie(w, &http.Cookie{Name: "SESSDATA", Value: "SESS_NEW"})
			http.SetCookie(w, &http.Cookie{Name: "bili_jct", Value: "CSRF_NEW"})
			_, _ = w.Write([]byte(`{"code":0,"data":{"refresh_token":"WEB_RT_NEW"}}`))
		case "/x/passport-login/web/confirm/refresh":
			_, _ = w.Write([]byte(`{"code":0}`))
		case "/x/passport-tv-login/qrcode/auth_code":
			authCodes.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{"url":"https://example.invalid/h5?auth_code=AC_CR","auth_code":"AC_CR"}}`))
		case "/x/passport-tv-login/h5/qrcode/confirm":
			mu.Lock()
			confirmOrigin = r.Header.Get("Origin")
			mu.Unlock()
			if !strings.Contains(r.Header.Get("Cookie"), "SESSDATA=SESS_NEW") {
				_, _ = w.Write([]byte(`{"code":-101,"message":"old cookie"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"message":"OK"}`))
		case "/x/passport-tv-login/qrcode/poll":
			mu.Lock()
			derivedCount++
			n := derivedCount
			mu.Unlock()
			tok := "AK_FRESH_1"
			if n >= 2 {
				tok = "AK_RE_DERIVED"
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"token_info":{"mid":1001,"access_token":"` + tok + `","refresh_token":"RT","expires_in":15552000}}}`))
		case "/x/v2/feed/index":
			signKey, signSec := appFeedSignKeys(r.URL.Query().Get("access_key"))
			vals := verifySignedQuery(t, r.URL.RawQuery, signKey, signSec)
			mu.Lock()
			feedReqs = append(feedReqs, vals)
			mu.Unlock()
			if vals.Get("access_key") == "AK_STALE" {
				_, _ = w.Write([]byte(`{"code":-658,"message":"token expired"}`))
				return
			}
			title := "游客视频"
			if ak := vals.Get("access_key"); ak != "" {
				title = "授权视频:" + ak
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","idx":1735689610,"param":"80433022","title":"` + title + `","args":{"aid":80433022}}]}}`))
		default:
			if strings.HasPrefix(r.URL.Path, "/correspond/1/") {
				_, _ = w.Write([]byte(`<html><body><div id="1-name">R_CSRF</div></body></html>`))
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Unix(1735689600, 0)
	c := New(Config{
		ProfileDir:  t.TempDir(),
		BaseURL:     srv.URL,
		AppBaseURL:  srv.URL,
		PassportURL: srv.URL,
		WebURL:      srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.nowFn = func() time.Time { return now }
	c.SetSession(Session{
		SESSDATA:     "SESS_OLD",
		BiliJCT:      "CSRF_OLD",
		DedeUserID:   "1001",
		RefreshToken: "WEB_RT_OLD",
		Account:      Account{MID: 1001, Name: "测试号"},
	})

	ctx := context.Background()
	// 1. Initial call with old cookie fails derivation and enters 10-minute cooldown.
	v1, err := c.AppRecommend(ctx, 0, true)
	if err != nil || len(v1) != 1 || v1[0].Title != "游客视频" {
		t.Fatalf("first AppRecommend = %+v, err=%v", v1, err)
	}
	if authCodes.Load() != 1 {
		t.Fatalf("authCodes after first attempt = %d, want 1", authCodes.Load())
	}
	// Immediate second call respects cooldown (no extra auth_code call).
	if _, err := c.AppRecommend(ctx, 0, false); err != nil {
		t.Fatalf("second AppRecommend: %v", err)
	}
	if authCodes.Load() != 1 {
		t.Fatalf("cooldown should prevent immediate retry, authCodes = %d", authCodes.Load())
	}

	// 2. CheckAndRefreshCookie rotates cookies and clears the appAuth cooldown.
	refreshed, err := c.CheckAndRefreshCookie(ctx)
	if err != nil || !refreshed {
		t.Fatalf("CheckAndRefreshCookie = (%v, %v)", refreshed, err)
	}
	v3, err := c.AppRecommend(ctx, 0, true)
	if err != nil || len(v3) != 1 || v3[0].Title != "授权视频:AK_FRESH_1" {
		t.Fatalf("post-refresh AppRecommend = %+v, err=%v", v3, err)
	}
	if authCodes.Load() != 2 {
		t.Fatalf("expected immediate re-derivation after cookie refresh, authCodes = %d", authCodes.Load())
	}
	mu.Lock()
	gotOrigin := confirmOrigin
	postRefreshReq := feedReqs[len(feedReqs)-1]
	mu.Unlock()
	if gotOrigin != srv.URL {
		t.Fatalf("h5/qrcode/confirm Origin = %q, want %q", gotOrigin, srv.URL)
	}
	if postRefreshReq.Get("flush") != "21" || postRefreshReq.Get("login_event") != "2" {
		t.Fatalf("expected LOGIN_CHANGE after guest->authed recovery, got flush=%q login_event=%q", postRefreshReq.Get("flush"), postRefreshReq.Get("login_event"))
	}

	// 3. Cached expired token (-658) resets stale cooldown and re-derives once.
	c.mu.Lock()
	c.session.AccessKey = "AK_STALE"
	c.mu.Unlock()
	c.appAuthMu.Lock()
	c.appAuthMID = "1001"
	c.appAuthAt = now
	c.appAuthMu.Unlock()

	v4, err := c.AppRecommend(ctx, 0, true)
	if err != nil || len(v4) != 1 || v4[0].Title != "授权视频:AK_RE_DERIVED" {
		t.Fatalf("expired cached token recovery = %+v, err=%v", v4, err)
	}
	if authCodes.Load() != 3 {
		t.Fatalf("expected immediate re-derivation after cached token -658, authCodes = %d", authCodes.Load())
	}
}
