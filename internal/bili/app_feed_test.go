package bili

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAVToBVKnownVectors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		aid  int64
		want string
	}{
		{0, ""},
		{-5, ""},
		{2, "BV1xx411c7mD"},
		{10001, "BV1bx411c7us"},
		{170001, "BV17x411w7KC"},
		{80433022, "BV1GJ411x7h7"},
		{113128474134855, "BV15j48e5Eds"},
	}
	for _, tc := range cases {
		if got := AVToBV(tc.aid); got != tc.want {
			t.Errorf("AVToBV(%d) = %q, want %q", tc.aid, got, tc.want)
		}
	}
}

func TestAuroraEIDKnownVectors(t *testing.T) {
	t.Parallel()
	if got := auroraEID(""); got != "" {
		t.Fatalf("auroraEID(\"\") = %q, want empty", got)
	}
	if got := auroraEID("0"); got != "" {
		t.Fatalf("auroraEID(\"0\") = %q, want empty", got)
	}
	if got := auroraEID("123456"); got != "UFYCQlQC" {
		t.Fatalf("auroraEID(\"123456\") = %q, want %q", got, "UFYCQlQC")
	}
	if got := auroraEID("1001"); got != "UFQBRw==" {
		t.Fatalf("auroraEID(\"1001\") = %q, want %q", got, "UFQBRw==")
	}
	// Verify wrap-around beyond 12-byte key length against exact s311.java XOR + StdBase64 formula.
	const key = "ad1va46a7lza"
	for _, mid := range []string{"546195", "111006506", "12345678901234"} {
		raw := make([]byte, len(mid))
		for i := range mid {
			raw[i] = mid[i] ^ key[i%len(key)]
		}
		want := base64.StdEncoding.EncodeToString(raw)
		if got := auroraEID(mid); got != want {
			t.Fatalf("auroraEID(%q) = %q, want %q", mid, got, want)
		}
	}
}

func TestAppRecommendSigningCookiesAndParsing(t *testing.T) {
	t.Parallel()
	var (
		gotHeaders http.Header
		gotQuery   string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/v2/feed/index":
			gotHeaders = r.Header.Clone()
			gotQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{
				"code": 0,
				"data": {
					"items": [
						{
							"card_goto": "banner",
							"idx": 1735689610,
							"hash": "BANNER_HASH_A",
							"title": "轮播广告跳过"
						},
						{
							"card_goto": "ad_av",
							"goto": "av",
							"param": "170001",
							"title": "商业推广跳过"
						},
						{
							"card_goto": "av",
							"goto": "av",
							"idx": 1735689605,
							"param": "80433022",
							"title": "App 推荐视频一",
							"cover": "//i0.hdslb.com/bfs/archive/cover1.jpg",
							"cover_left_text_1": "10.9万",
							"cover_left_text_2": "1.14万弹幕",
							"rcmd_reason_style": {"text": "超5万人点赞"},
							"args": {
								"aid": 80433022,
								"up_id": 546195,
								"up_name": "老番茄",
								"tid": 17,
								"tname": "单机游戏"
							},
							"player_args": {
								"aid": 80433022,
								"cid": 137649199,
								"duration": 213
							},
							"three_point_v2": [
								{"type": "watch_later", "title": "添加至稍后再看"},
								{
									"type": "dislike",
									"title": "不感兴趣",
									"reasons": [
										{"id": 1, "name": "恐怖血腥", "toast": "将减少相似内容推荐"},
										{"id": 3, "name": "频道:单机游戏", "toast": "将减少此类内容推荐"},
										{"id": 4, "name": "UP主:老番茄", "toast": "将不再推荐该UP主的视频"}
									]
								}
							]
						},
						{
							"goto": "av",
							"idx": 1735689601,
							"bvid": "BV1custom0001",
							"param": "2",
							"title": "带显式 BVID 视频",
							"cover": "http://i1.hdslb.com/bfs/archive/cover2.jpg",
							"cover_left_text_1": "8523观看",
							"cover_left_text_2": "--",
							"cover_right_text": "04:15",
							"rcmd_reason": "竖屏热播",
							"desc_button": {"text": "测试UP"},
							"args": {"up_id": 7788, "tid": 95, "tname": "数码"}
						}
					]
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Unix(1735689600, 0)
	c := New(Config{
		BaseURL:     srv.URL,
		AppBaseURL:  srv.URL,
		PassportURL: srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.nowFn = func() time.Time { return now }
	c.SetSession(Session{
		SESSDATA:          "SESS_APP_1",
		BiliJCT:           "CSRF_1",
		DedeUserID:        "9988",
		AccessKey:         "AK_APP_1",
		AppTokenExpiresAt: now.Add(time.Hour),
	})

	videos, err := c.AppRecommend(context.Background(), 1, true)
	if err != nil {
		t.Fatalf("AppRecommend: %v", err)
	}
	if gotUA := gotHeaders.Get("User-Agent"); gotUA != appFeedUA || !strings.Contains(gotUA, "BiliDroid/9.25.0") {
		t.Fatalf("unexpected User-Agent: %q", gotUA)
	}
	if gotCookie := gotHeaders.Get("Cookie"); gotCookie != "" {
		t.Fatalf("expected no Cookie header on /x/v2/feed/index, got %q", gotCookie)
	}
	gotBuvid := gotHeaders.Get("Buvid")
	if !strings.HasPrefix(gotBuvid, "XY") || len(gotBuvid) != 37 || gotBuvid != strings.ToUpper(gotBuvid) {
		t.Fatalf("invalid Buvid header: %q", gotBuvid)
	}
	gotFP := gotHeaders.Get("fp_local")
	if len(gotFP) != 64 || gotFP != strings.ToLower(gotFP) {
		t.Fatalf("invalid fp_local header: %q", gotFP)
	}
	if gotHeaders.Get("fp_remote") != gotFP {
		t.Fatalf("fp_remote = %q, want %q", gotHeaders.Get("fp_remote"), gotFP)
	}
	if wantDisp := gotBuvid + "-1735689600"; gotHeaders.Get("Display-ID") != wantDisp {
		t.Fatalf("Display-ID = %q, want %q", gotHeaders.Get("Display-ID"), wantDisp)
	}
	gotSessID := gotHeaders.Get("session_id")
	if len(gotSessID) != 8 || gotSessID != strings.ToLower(gotSessID) {
		t.Fatalf("invalid session_id header: %q", gotSessID)
	}
	if gotHeaders.Get("APP-KEY") != "android64" || gotHeaders.Get("ENV") != "prod" {
		t.Fatalf("APP-KEY=%q ENV=%q", gotHeaders.Get("APP-KEY"), gotHeaders.Get("ENV"))
	}
	if gotHeaders.Get("x-bili-mid") != "9988" {
		t.Fatalf("x-bili-mid = %q, want 9988", gotHeaders.Get("x-bili-mid"))
	}
	if wantEID := auroraEID("9988"); gotHeaders.Get("x-bili-aurora-eid") != wantEID {
		t.Fatalf("x-bili-aurora-eid = %q, want %q", gotHeaders.Get("x-bili-aurora-eid"), wantEID)
	}

	// Verify exact alphabetical parameter sorting and MD5 sign.
	baseQuery, signPart, ok := strings.Cut(gotQuery, "&sign=")
	if !ok || len(signPart) != 32 {
		t.Fatalf("missing or invalid sign in query %q", gotQuery)
	}
	sum := md5.Sum([]byte(baseQuery + tvAuthAppSec))
	if wantSign := hex.EncodeToString(sum[:]); signPart != wantSign {
		t.Fatalf("sign = %q, want %q (base=%q)", signPart, wantSign, baseQuery)
	}
	vals, err := url.ParseQuery(baseQuery)
	if err != nil {
		t.Fatalf("ParseQuery: %v", err)
	}
	wantParams := map[string]string{
		"access_key":   "AK_APP_1",
		"appkey":       tvAuthAppKey,
		"build":        "9250300",
		"c_locale":     "zh_CN",
		"channel":      "master",
		"column":       "1",
		"device_name":  "Pixel 7",
		"disable_rcmd": "0",
		"flush":        "0",
		"fnval":        "464",
		"fnver":        "0",
		"fourk":        "1",
		"guidance":     "0",
		"idx":          "0",
		"login_event":  "2",
		"mobi_app":     "android",
		"network":      "wifi",
		"open_event":   "cold",
		"platform":     "android",
		"pull":         "true",
		"qn":           "32",
		"recsys_mode":  "0",
		"s_locale":     "zh_CN",
		"ts":           "1735689600",
	}
	for k, want := range wantParams {
		if got := vals.Get(k); got != want {
			t.Fatalf("query param %s = %q, want %q (raw=%q)", k, got, want, baseQuery)
		}
	}

	if len(videos) != 2 {
		t.Fatalf("len(videos) = %d, want 2", len(videos))
	}
	v0 := videos[0]
	if v0.BVID != "BV1GJ411x7h7" || v0.AID != 80433022 || v0.CID != 137649199 {
		t.Fatalf("v0 IDs = (%q, %d, %d)", v0.BVID, v0.AID, v0.CID)
	}
	if v0.Duration != 213*time.Second || v0.Owner.MID != 546195 || v0.Owner.Name != "老番茄" {
		t.Fatalf("v0 meta = dur:%v owner:%+v", v0.Duration, v0.Owner)
	}
	if v0.TID != 17 || v0.TName != "单机游戏" || v0.RcmdReason != "超5万人点赞" {
		t.Fatalf("v0 tag/reason = (%d, %q, %q)", v0.TID, v0.TName, v0.RcmdReason)
	}
	if v0.Stat.View != 109000 || v0.Stat.Danmaku != 11400 {
		t.Fatalf("v0 stats = (%d, %d), want (109000, 11400)", v0.Stat.View, v0.Stat.Danmaku)
	}
	if len(v0.DislikeReasons) != 3 || v0.DislikeReasons[1].Name != "频道:单机游戏" {
		t.Fatalf("v0 DislikeReasons = %+v", v0.DislikeReasons)
	}

	v1 := videos[1]
	if v1.BVID != "BV1custom0001" || v1.Duration != (4*60+15)*time.Second || v1.Owner.Name != "测试UP" || v1.Stat.View != 8523 || v1.Stat.Danmaku != 0 {
		t.Fatalf("v1 = %+v", v1)
	}
}

func TestAppRecommendCursorAndFlushProgression(t *testing.T) {
	t.Parallel()
	type capturedReq struct {
		vals    url.Values
		headers http.Header
	}
	var (
		mu   sync.Mutex
		reqs []capturedReq
		step int
	)
	responses := []string{
		// 0: authed cold start
		`{"code":0,"data":{"items":[{"card_goto":"banner","idx":1700000100,"hash":"BANNER_H1"},{"card_goto":"av","goto":"av","idx":1700000090,"param":"80433022","title":"V1","args":{"aid":80433022}},{"card_goto":"av","goto":"av","idx":1700000050,"param":"2","title":"V2","args":{"aid":2}}]}}`,
		// 1: load more (idx=1700000050)
		`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","idx":1700000040,"param":"80433022","title":"V3","args":{"aid":80433022}},{"card_goto":"av","goto":"av","idx":1700000010,"param":"2","title":"V4","args":{"aid":2}}]}}`,
		// 2: pull refresh (idx=1700000100, banner_hash=BANNER_H1)
		`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","idx":1700000200,"param":"80433022","title":"V5","args":{"aid":80433022}}]}}`,
		// 3: second load more (bottomIdx preserved at 1700000010)
		`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","idx":1700000005,"param":"2","title":"V6","args":{"aid":2}}]}}`,
		// 4: guest cold start after logout
		`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","idx":1700000300,"param":"2","title":"Guest1","args":{"aid":2}}]}}`,
		// 5: guest-to-authed login change (flush=21)
		`{"code":0,"data":{"items":[{"card_goto":"av","goto":"av","idx":1700000400,"param":"80433022","title":"Authed2","args":{"aid":80433022}}]}}`,
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/v2/feed/index":
			signKey, signSec := appFeedSignKeys(r.URL.Query().Get("access_key"))
			vals := verifySignedQuery(t, r.URL.RawQuery, signKey, signSec)
			mu.Lock()
			idx := step
			step++
			reqs = append(reqs, capturedReq{vals: vals, headers: r.Header.Clone()})
			mu.Unlock()
			_, _ = w.Write([]byte(responses[idx]))
		case "/login/exit/v2":
			_, _ = w.Write([]byte(`{"code":0}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	now := time.Unix(1735689600, 0)
	c := New(Config{
		BaseURL:     srv.URL,
		AppBaseURL:  srv.URL,
		PassportURL: srv.URL,
		HTTPClient:  srv.Client(),
	})
	c.nowFn = func() time.Time { return now }
	c.SetSession(Session{
		SESSDATA:          "SESS_1",
		BiliJCT:           "CSRF_1",
		DedeUserID:        "1001",
		AccessKey:         "AK_1001",
		AppTokenExpiresAt: now.Add(time.Hour),
	})

	ctx := context.Background()
	if _, err := c.AppRecommend(ctx, 0, true); err != nil {
		t.Fatalf("cold start: %v", err)
	}
	if _, err := c.AppRecommend(ctx, 0, false); err != nil {
		t.Fatalf("load more 1: %v", err)
	}
	if _, err := c.AppRecommend(ctx, 0, true); err != nil {
		t.Fatalf("pull refresh: %v", err)
	}
	if _, err := c.AppRecommend(ctx, 0, false); err != nil {
		t.Fatalf("load more 2: %v", err)
	}
	if err := c.Logout(ctx); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := c.AppRecommend(ctx, 0, true); err != nil {
		t.Fatalf("guest cold start: %v", err)
	}
	c.SetSession(Session{
		SESSDATA:          "SESS_2",
		BiliJCT:           "CSRF_2",
		DedeUserID:        "2002",
		AccessKey:         "AK_2002",
		AppTokenExpiresAt: now.Add(time.Hour),
	})
	if _, err := c.AppRecommend(ctx, 0, true); err != nil {
		t.Fatalf("login change: %v", err)
	}

	if len(reqs) != 6 {
		t.Fatalf("got %d requests, want 6", len(reqs))
	}

	check := func(i int, wantIdx, wantPull, wantFlush, wantLogin, wantOpen, wantBanner, wantMID, wantEID string) {
		t.Helper()
		v := reqs[i].vals
		h := reqs[i].headers
		if v.Get("idx") != wantIdx || v.Get("pull") != wantPull || v.Get("flush") != wantFlush ||
			v.Get("login_event") != wantLogin || v.Get("open_event") != wantOpen || v.Get("banner_hash") != wantBanner {
			t.Fatalf("req[%d] params = idx:%q pull:%q flush:%q login_event:%q open_event:%q banner_hash:%q; want idx:%q pull:%q flush:%q login_event:%q open_event:%q banner_hash:%q",
				i, v.Get("idx"), v.Get("pull"), v.Get("flush"), v.Get("login_event"), v.Get("open_event"), v.Get("banner_hash"),
				wantIdx, wantPull, wantFlush, wantLogin, wantOpen, wantBanner)
		}
		if h.Get("x-bili-mid") != wantMID || h.Get("x-bili-aurora-eid") != wantEID || h.Get("Cookie") != "" {
			t.Fatalf("req[%d] headers = mid:%q eid:%q cookie:%q; want mid:%q eid:%q cookie:\"\"",
				i, h.Get("x-bili-mid"), h.Get("x-bili-aurora-eid"), h.Get("Cookie"), wantMID, wantEID)
		}
	}

	check(0, "0", "true", "0", "2", "cold", "", "1001", auroraEID("1001"))
	check(1, "1700000050", "false", "8", "0", "", "", "1001", auroraEID("1001"))
	check(2, "1700000100", "true", "6", "0", "", "BANNER_H1", "1001", auroraEID("1001"))
	check(3, "1700000010", "false", "8", "0", "", "", "1001", auroraEID("1001"))
	check(4, "0", "true", "0", "1", "cold", "", "0", "")
	check(5, "0", "true", "21", "2", "cold", "", "2002", auroraEID("2002"))
}

func TestDeviceFingerprintPersistence(t *testing.T) {
	t.Parallel()

	// 1. Existing bilibili-device.json with only buvid3/buvid4 is preserved when app_buvid/fp_local are added.
	dir1 := t.TempDir()
	devFile1 := filepath.Join(dir1, "bilibili-device.json")
	if err := os.WriteFile(devFile1, []byte(`{"buvid3":"LEGACY_B3","buvid4":"LEGACY_B4"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c1 := New(Config{ProfileDir: dir1})
	appBuvid1, fp1, sess1 := c1.ensureAppDevice()
	if !strings.HasPrefix(appBuvid1, "XY") || len(appBuvid1) != 37 || len(fp1) != 64 || len(sess1) != 8 {
		t.Fatalf("unexpected generated app device: buvid=%q fp=%q sess=%q", appBuvid1, fp1, sess1)
	}

	raw, err := os.ReadFile(devFile1)
	if err != nil {
		t.Fatal(err)
	}
	var fp deviceFingerprint
	if err := json.Unmarshal(raw, &fp); err != nil {
		t.Fatal(err)
	}
	if fp.Buvid3 != "LEGACY_B3" || fp.Buvid4 != "LEGACY_B4" || fp.AppBuvid != appBuvid1 || fp.FPLocal != fp1 {
		t.Fatalf("persisted device clobbered fields: %+v", fp)
	}

	// Reloading from disk preserves app_buvid, fp_local, buvid3, and buvid4.
	c1Reload := New(Config{ProfileDir: dir1})
	appBuvid1b, fp1b, _ := c1Reload.ensureAppDevice()
	if appBuvid1b != appBuvid1 || fp1b != fp1 || c1Reload.buvid3 != "LEGACY_B3" || c1Reload.buvid4 != "LEGACY_B4" {
		t.Fatalf("reloaded device mismatch: appBuvid=%q fp=%q b3=%q b4=%q", appBuvid1b, fp1b, c1Reload.buvid3, c1Reload.buvid4)
	}

	// 2. Generating app_buvid/fp_local BEFORE ensureBuvid does not lose them when buvid3/buvid4 arrive.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/frontend/finger/spi" {
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"SPI_B3","b_4":"SPI_B4"}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	dir2 := t.TempDir()
	c2 := New(Config{ProfileDir: dir2, BaseURL: srv.URL, HTTPClient: srv.Client()})
	appBuvid2, fp2, _ := c2.ensureAppDevice()
	b3, b4 := c2.ensureBuvid(context.Background())
	if b3 != "SPI_B3" || b4 != "SPI_B4" {
		t.Fatalf("ensureBuvid = (%q, %q)", b3, b4)
	}

	c2Reload := New(Config{ProfileDir: dir2})
	appBuvid2b, fp2b, _ := c2Reload.ensureAppDevice()
	if appBuvid2b != appBuvid2 || fp2b != fp2 || c2Reload.buvid3 != "SPI_B3" || c2Reload.buvid4 != "SPI_B4" {
		t.Fatalf("reverse-order persistence clobbered fields: appBuvid=%q fp=%q b3=%q b4=%q", appBuvid2b, fp2b, c2Reload.buvid3, c2Reload.buvid4)
	}
}

func TestSetAuthorBlockedAndUnblocked(t *testing.T) {
	t.Parallel()
	var acts []string
	var fids []string
	var csrfs []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/x/relation/modify":
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			acts = append(acts, r.Form.Get("act"))
			fids = append(fids, r.Form.Get("fid"))
			csrfs = append(csrfs, r.Form.Get("csrf"))
			_, _ = w.Write([]byte(`{"code":0,"message":"0"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client()})
	if err := c.SetAuthorBlocked(context.Background(), 12345, true); err == nil {
		t.Fatalf("expected error when signed out")
	}

	c.SetSession(Session{SESSDATA: "SESS", BiliJCT: "CSRF_TOK", DedeUserID: "1"})
	if err := c.SetAuthorBlocked(context.Background(), 12345, true); err != nil {
		t.Fatalf("block failed: %v", err)
	}
	if err := c.SetAuthorBlocked(context.Background(), 12345, false); err != nil {
		t.Fatalf("unblock failed: %v", err)
	}
	if len(acts) != 2 || acts[0] != "5" || acts[1] != "6" || fids[0] != "12345" || csrfs[0] != "CSRF_TOK" {
		t.Fatalf("unexpected relation/modify calls: acts=%v fids=%v csrfs=%v", acts, fids, csrfs)
	}
}
