package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"douyin/internal/bili"
)

func newTestBiliMultiAccountServer(t *testing.T) (*httptest.Server, *bili.Client) {
	t.Helper()
	var (
		mu       sync.Mutex
		qrPolled int
	)
	const vipPlayData = `{
		"quality": 120,
		"timelength": 120000,
		"accept_quality": [120, 112, 80, 64],
		"accept_description": ["超清 4K", "高清 1080P+", "高清 1080P", "高清 720P"],
		"dash": {
			"duration": 120,
			"video": [
				{"id": 120, "baseUrl": "https://upos-sz.bilivideo.com/4k.m4s", "bandwidth": 8000000, "codecs": "avc1.640033", "codecid": 7, "width": 3840, "height": 2160, "SegmentBase": {"Initialization": "0-999", "indexRange": "1000-1999"}},
				{"id": 112, "baseUrl": "https://upos-sz.bilivideo.com/1080pplus.m4s", "bandwidth": 4000000, "codecs": "avc1.640028", "codecid": 7, "width": 1920, "height": 1080, "SegmentBase": {"Initialization": "0-999", "indexRange": "1000-1999"}},
				{"id": 80,  "baseUrl": "https://upos-sz.bilivideo.com/1080p.m4s", "bandwidth": 2000000, "codecs": "avc1.640028", "codecid": 7, "width": 1920, "height": 1080, "SegmentBase": {"Initialization": "0-999", "indexRange": "1000-1999"}}
			],
			"audio": [
				{"id": 30280, "baseUrl": "https://upos-sz.bilivideo.com/audio.m4s", "bandwidth": 192000, "codecs": "mp4a.40.2", "SegmentBase": {"Initialization": "0-500", "indexRange": "501-999"}}
			]
		}
	}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ck := r.Header.Get("Cookie")
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3_UI","b_4":"B4_UI"}}`))
		case "/x/web-interface/nav":
			switch {
			case strings.Contains(ck, "SESSDATA=SESS_VIP"):
				_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":2002,"uname":"大会员大号","money":88.5,"vipType":2,"vipStatus":1,"level_info":{"current_level":6},"vip_label":{"text":"年度大会员"},"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
			case strings.Contains(ck, "SESSDATA=SESS_THIRD"):
				_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":3003,"uname":"三号测试","money":5.0,"vipType":0,"vipStatus":0,"level_info":{"current_level":3},"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
			case strings.Contains(ck, "SESSDATA=SESS_NORM"):
				_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":1001,"uname":"日常小号","money":10.0,"vipType":0,"vipStatus":0,"level_info":{"current_level":4},"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
			default:
				_, _ = w.Write([]byte(`{"code":-101,"data":{"isLogin":false,"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
			}
		case "/x/passport-login/web/cookie/info":
			_, _ = w.Write([]byte(`{"code":0,"data":{"refresh":false}}`))
		case "/x/passport-login/web/qrcode/generate":
			_, _ = w.Write([]byte(`{"code":0,"data":{"url":"https://passport.bilibili.com/scan?k=QR_ADD_3","qrcode_key":"QR_ADD_3"}}`))
		case "/x/passport-login/web/qrcode/poll":
			mu.Lock()
			qrPolled++
			mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "SESSDATA", Value: "SESS_THIRD"})
			http.SetCookie(w, &http.Cookie{Name: "bili_jct", Value: "CSRF_THIRD"})
			http.SetCookie(w, &http.Cookie{Name: "DedeUserID", Value: "3003"})
			_, _ = w.Write([]byte(`{"code":0,"data":{"code":0,"url":"https://www.bilibili.com/?DedeUserID=3003","refresh_token":"REF_THIRD"}}`))
		case "/x/web-interface/wbi/index/top/feed/rcmd":
			_, _ = w.Write([]byte(`{"code":0,"data":{"item":[{"id":1,"bvid":"BV1vip4k0001","cid":111,"title":"4K 测试样片","duration":120,"owner":{"mid":9,"name":"演示UP"}}]}}`))
		case "/x/web-interface/wbi/search/square":
			_, _ = w.Write([]byte(`{"code":0,"data":{"trending":{"list":[]}}}`))
		case "/x/web-interface/wbi/view":
			_, _ = w.Write([]byte(`{"code":0,"data":{"aid":1,"bvid":"BV1vip4k0001","cid":111,"title":"4K 测试样片","duration":120,"owner":{"mid":9,"name":"演示UP"},"pages":[{"cid":111,"page":1,"part":"P1","duration":120}]}}`))
		case "/x/web-interface/view/detail/tag", "/x/web-interface/archive/related", "/x/v2/reply/wbi/main", "/x/player/wbi/v2", "/x/web-interface/archive/has/like", "/x/web-interface/archive/coins", "/x/v2/fav/video/favoured", "/x/relation":
			_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
		case "/x/player/wbi/playurl":
			if strings.Contains(ck, "SESSDATA=SESS_VIP") {
				_, _ = w.Write([]byte(`{"code":0,"data":` + vipPlayData + `}`))
			} else {
				_, _ = w.Write([]byte(`{"code":0,"data":{"quality":80,"timelength":120000,"accept_quality":[120,112,80,64],"accept_description":["超清 4K","高清 1080P+","高清 1080P","高清 720P"],"dash":{"duration":120,"video":[{"id":80,"baseUrl":"https://upos-sz.bilivideo.com/1080p.m4s","bandwidth":2000000,"codecs":"avc1.640028","codecid":7,"width":1920,"height":1080,"SegmentBase":{"Initialization":"0-999","indexRange":"1000-1999"}}],"audio":[{"id":30280,"baseUrl":"https://upos-sz.bilivideo.com/audio.m4s","bandwidth":192000,"codecs":"mp4a.40.2","SegmentBase":{"Initialization":"0-500","indexRange":"501-999"}}]}}}`))
			}
		case "/x/v2/dm/web/seg.so":
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := bili.New(bili.Config{
		ProfileDir:  t.TempDir(),
		HTTPClient:  srv.Client(),
		BaseURL:     srv.URL,
		PassportURL: srv.URL,
		WebURL:      srv.URL,
	})
	c.SetSession(bili.Session{
		SESSDATA:   "SESS_VIP",
		BiliJCT:    "CSRF_VIP",
		DedeUserID: "2002",
		Account:    bili.Account{MID: 2002, Name: "大会员大号", Level: 6, VIPType: 2, VIPStatus: 1, VIPLabel: "年度大会员", Coins: 88.5},
	})
	c.SetSession(bili.Session{
		SESSDATA:   "SESS_NORM",
		BiliJCT:    "CSRF_NORM",
		DedeUserID: "1001",
		Account:    bili.Account{MID: 1001, Name: "日常小号", Level: 4, VIPType: 0, VIPStatus: 0, Coins: 10.0},
	})
	return srv, c
}

func TestBiliAccountPanelSwitchAddRemoveAndVIPHint(t *testing.T) {
	t.Parallel()
	_, client := newTestBiliMultiAccountServer(t)
	a, tt, _ := newBiliTestApp(t, client)
	a.mode = modeBili
	b := a.ensureBili()
	b.qrPollInterval = 10 * time.Millisecond
	tt.Frame()

	waitUntil(t, a, tt, "active normal account shown", func() bool {
		return b.signedIn && b.account.Name == "日常小号" && tt.HasText("日常小号")
	})

	// Open account dialog from the top-bar account button.
	if err := tt.Click("日常小号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !b.accountOpen {
		t.Fatal("account dialog did not open")
	}
	for _, want := range []string{
		"已保存账号",
		"大会员大号",
		"年度大会员",
		"当前使用",
		"高清视频流将自动优先使用大会员账号 大会员大号",
		"+ 添加账号",
		"退出当前账号",
	} {
		if !tt.HasText(want) {
			t.Fatalf("account dialog missing %q; texts=%q", want, tt.Texts())
		}
	}

	// Click "+ 添加账号" -> opens QR modal without logging out existing accounts, scans 3rd account.
	if err := tt.Click("+ 添加账号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !b.loginOpen || !b.signedIn {
		t.Fatalf("expected loginOpen=true and signedIn=true when adding account; loginOpen=%v signedIn=%v", b.loginOpen, b.signedIn)
	}
	waitUntil(t, a, tt, "3rd account added via QR", func() bool {
		return !b.loginOpen && b.account.MID == 3003 && len(client.Accounts()) == 3
	})

	// Open account dialog again and switch to 大会员大号.
	if err := tt.Click("三号测试"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("切换 大会员大号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if b.account.MID != 2002 || client.CurrentAccount().MID != 2002 {
		t.Fatalf("after switch, app account=%+v client account=%+v, want 2002", b.account, client.CurrentAccount())
	}
	if b.accountOpen {
		t.Fatal("expected account dialog closed after switching account")
	}

	// Re-open dialog as VIP account: VIP borrowing hint should NOT appear; remove 三号测试.
	if err := tt.Click("大会员大号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("高清视频流将自动优先使用大会员账号") {
		t.Fatal("VIP account should not show borrowed VIP hint")
	}
	if err := tt.Click("移除 三号测试"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := len(client.Accounts()); got != 2 {
		t.Fatalf("after removing 三号测试, saved accounts = %d, want 2", got)
	}
	if b.account.MID != 2002 {
		t.Fatalf("removing inactive account changed active account to %+v", b.account)
	}
}

func TestBiliPlayerQualityMenuShowsBorrowedVIPAndSelects4K(t *testing.T) {
	_, client := newTestBiliMultiAccountServer(t)
	a, tt, _ := newBiliTestApp(t, client)
	a.mode = modeBili
	b := a.ensureBili()
	tt.Frame()

	waitUntil(t, a, tt, "normal account signed in", func() bool {
		return b.signedIn && b.account.MID == 1001
	})

	a.biliOpenVideo(bili.Video{AID: 1, BVID: "BV1vip4k0001", CID: 111, Title: "4K 测试样片"})
	waitUntil(t, a, tt, "4K stream loaded via borrowed VIP", func() bool {
		return b.player != nil && b.player.pl.vp != nil && b.player.pb.Quality == 120
	})

	if b.player.pb.VIPProviderName != "大会员大号" || b.player.pb.VIPProviderMID != 2002 {
		t.Fatalf("player playback provider = %q(%d), want 大会员大号(2002)", b.player.pb.VIPProviderName, b.player.pb.VIPProviderMID)
	}

	// Open the quality selector menu and verify the borrowed VIP banner appears.
	if err := tt.Click("清晰度：4K"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !b.player.qualityOpen {
		t.Fatal("quality menu did not open")
	}
	if !tt.HasText("正在使用大会员账号 大会员大号 的清晰度") {
		t.Fatalf("quality menu missing VIP provider hint; texts=%q", tt.Texts())
	}

	// Switching to 1080P+ (112) must succeed without a VIP paywall rejection.
	if err := tt.Click("高清 1080P+"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "quality switched to 1080P+", func() bool {
		return b.player != nil && b.player.pb.Quality == 112 && b.player.pb.VIPProviderName == "大会员大号"
	})
	if strings.Contains(a.toast, "需 B 站大会员") {
		t.Fatalf("unexpected VIP rejection toast: %q", a.toast)
	}

	// Verify English i18n template rendering for the new dynamic VIP hints.
	setUILang(langEnglish)
	t.Cleanup(func() { setUILang("") })
	if got := tl("正在使用大会员账号 大会员大号 的清晰度"); got != "Using quality from Big VIP account 大会员大号" {
		t.Fatalf("English VIP quality hint = %q", got)
	}
	if got := tl("高清视频流将自动优先使用大会员账号 大会员大号"); got != "HD streams automatically prefer Big VIP account 大会员大号" {
		t.Fatalf("English VIP account hint = %q", got)
	}
}

func TestBiliLoginDialogCookieImportAndMultiAccount(t *testing.T) {
	_, client := newTestBiliMultiAccountServer(t)
	a, tt, _ := newBiliTestApp(t, client)
	a.mode = modeBili
	b := a.ensureBili()
	b.qrPollInterval = time.Hour
	tt.Frame()

	waitUntil(t, a, tt, "active normal account shown", func() bool {
		return b.signedIn && b.account.MID == 1001 && tt.HasText("日常小号")
	})

	// Open account dialog and trigger "+ 添加账号".
	if err := tt.Click("日常小号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("+ 添加账号"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !b.loginOpen {
		t.Fatal("expected login dialog open")
	}
	for _, tab := range []string{"扫码登录", "网页登录", "Cookie 登录"} {
		if !tt.HasText(tab) {
			t.Fatalf("login dialog missing tab %q; texts=%q", tab, tt.Texts())
		}
	}

	origWebAvail := biliWebViewAvailableFn
	t.Cleanup(func() { biliWebViewAvailableFn = origWebAvail })
	biliWebViewAvailableFn = func() bool { return false }
	if err := tt.Click("网页登录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("当前环境不支持内置网页登录，请切换至 Cookie 登录或扫码登录") {
		t.Fatalf("expected no-webview login fallback; texts=%q", tt.Texts())
	}
	if err := tt.Click("返回扫码登录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	biliWebViewAvailableFn = func() bool { return true }
	if err := tt.Click("网页登录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("需要桌面窗口才能打开内置网页登录，请切换至 Cookie 登录或扫码登录") {
		t.Fatalf("expected headless web login fallback; texts=%q", tt.Texts())
	}
	if err := tt.Click("改用 Cookie 登录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("粘贴包含 SESSDATA 与 bili_jct 的 Cookie（支持 Header 或 JSON 格式）") {
		t.Fatalf("expected Cookie login hint; texts=%q", tt.Texts())
	}

	origClip := biliReadClipboardFn
	t.Cleanup(func() { biliReadClipboardFn = origClip })
	var clipVal string
	biliReadClipboardFn = func() string { return clipVal }

	// 1. Missing SESSDATA surfaces clear validation error without disturbing existing accounts.
	clipVal = "bili_jct=ONLY_CSRF; DedeUserID=3003"
	if err := tt.Click("粘贴"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "cookie pasted", func() bool { return biliLoginStateOf(b).cookieInput == clipVal })
	if err := tt.Click("导入并验证"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "missing SESSDATA error shown", func() bool {
		return tt.HasText("未在 Cookie 中找到 SESSDATA，请检查粘贴内容")
	})
	if !b.loginOpen || len(client.Accounts()) != 2 || b.account.MID != 1001 {
		t.Fatalf("missing SESSDATA corrupted state: loginOpen=%v accounts=%d mid=%d", b.loginOpen, len(client.Accounts()), b.account.MID)
	}

	// 2. Expired SESSDATA rejected by /nav surfaces clear error and preserves existing accounts.
	clipVal = "SESSDATA=EXPIRED_TOKEN; bili_jct=BAD_CSRF"
	if err := tt.Click("粘贴"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "cookie pasted", func() bool { return biliLoginStateOf(b).cookieInput == clipVal })
	if err := tt.Click("导入并验证"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "expired cookie error shown", func() bool {
		return tt.HasText("Cookie 无效或已过期，请重新获取并包含有效的 SESSDATA")
	})
	if !b.loginOpen || len(client.Accounts()) != 2 || b.account.MID != 1001 {
		t.Fatalf("expired cookie corrupted state: loginOpen=%v accounts=%d mid=%d", b.loginOpen, len(client.Accounts()), b.account.MID)
	}

	// 3. Valid Cookie header adds and activates 3rd account while keeping previous 2 saved accounts.
	clipVal = "Cookie: SESSDATA=SESS_THIRD; bili_jct=CSRF_THIRD; DedeUserID=3003; ac_time_value=AC_THIRD"
	if err := tt.Click("粘贴"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, a, tt, "cookie pasted", func() bool { return biliLoginStateOf(b).cookieInput == clipVal })
	if err := tt.Click("导入并验证"); err != nil {
		t.Fatal(err)
	}
	var sawToast bool
	waitUntil(t, a, tt, "3rd account imported via Cookie", func() bool {
		if a.toast == "已登录 B 站：三号测试" || tt.HasText("已登录 B 站：三号测试") {
			sawToast = true
		}
		return !b.loginOpen && b.signedIn && b.account.MID == 3003 && b.account.Name == "三号测试"
	})
	if !sawToast {
		t.Fatalf("expected login success toast %q", "已登录 B 站：三号测试")
	}
	accs := client.Accounts()
	if len(accs) != 3 {
		t.Fatalf("saved accounts len = %d, want 3 (existing accounts must be preserved)", len(accs))
	}
	var found3 bool
	for _, acc := range accs {
		if acc.MID == "3003" {
			found3 = true
			if !acc.Active || acc.Session.BiliJCT != "CSRF_THIRD" || acc.Session.RefreshToken != "AC_THIRD" {
				t.Fatalf("imported saved account 3003 = %+v", acc)
			}
		}
	}
	if !found3 {
		t.Fatalf("account 3003 missing from saved accounts: %+v", accs)
	}
}

func TestBiliExtractWebCookies(t *testing.T) {
	t.Parallel()
	now := time.Now()
	list := []mygo.Cookie{
		{Name: "SESSDATA", Value: "OTHER", Domain: ".example.com"},
		{Name: "SESSDATA", Value: "EXPIRED", Domain: ".bilibili.com", Expires: now.Add(-time.Minute)},
		{Name: "SESSDATA", Value: "SUB_SESS", Domain: "passport.bilibili.com", Expires: now.Add(time.Hour)},
		{Name: "SESSDATA", Value: "ROOT_SESS", Domain: ".bilibili.com", Expires: now.Add(time.Hour)},
		{Name: "bili_jct", Value: "ROOT_CSRF", Domain: ".bilibili.com"},
		{Name: "DedeUserID", Value: "4242", Domain: ".bilibili.com"},
	}
	cookieStr, sess := biliExtractWebCookies(list, "AC_FROM_LS", now)
	if sess != "ROOT_SESS" {
		t.Fatalf("sess = %q, want ROOT_SESS", sess)
	}
	for _, want := range []string{"SESSDATA=ROOT_SESS", "bili_jct=ROOT_CSRF", "DedeUserID=4242", "ac_time_value=AC_FROM_LS"} {
		if !strings.Contains(cookieStr, want) {
			t.Fatalf("cookieStr %q missing %q", cookieStr, want)
		}
	}
	if gotStr, gotSess := biliExtractWebCookies([]mygo.Cookie{{Name: "bili_jct", Value: "ONLY", Domain: ".bilibili.com"}}, "", now); gotStr != "" || gotSess != "" {
		t.Fatalf("expected empty result without SESSDATA, got %q %q", gotStr, gotSess)
	}
}
