package dy

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/sign"
)

func writeTestCookiesJSON(t *testing.T, dir string, cs []Cookie) {
	t.Helper()
	b, err := json.Marshal(cs)
	if err != nil {
		t.Fatalf("marshal cookies: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cookies.json"), b, 0o600); err != nil {
		t.Fatalf("write cookies.json: %v", err)
	}
}

func TestSearchLiveRefreshesStaleVerifyFpOnVerifyCheck(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	future := time.Now().Add(24 * time.Hour).Unix()
	writeTestCookiesJSON(t, dir, []Cookie{
		{Name: "sessionid", Value: "s_old", Expires: future},
		{Name: "s_v_web_id", Value: "verify_stale_fp", Expires: future},
	})

	okBody := liveSearchReply(`{"id_str":"9","status":2,"title":"巅峰赛","owner":{"nickname":"主播甲","sec_uid":"s9","web_rid":"12345"},"stream_url":{"hls_pull_url":"http://pull-hls.test/9.m3u8"}}`)
	verifyBody := `{"status_code":0,"data":[],"search_nil_info":{"search_nil_type":"verify_check"}}`

	var gotFPs, gotCookies []string
	c := &Client{
		configDir: dir,
		signer:    sign.New(ua),
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			fp := r.URL.Query().Get("verifyFp")
			gotFPs = append(gotFPs, fp)
			gotCookies = append(gotCookies, r.Header.Get("Cookie"))
			body := verifyBody
			if fp == "verify_fresh_fp" {
				body = okBody
			}
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
		})},
	}
	if err := c.ReloadCookies(); err != nil {
		t.Fatalf("initial ReloadCookies: %v", err)
	}

	// Simulate cookies.json updated on disk with a refreshed s_v_web_id and session.
	writeTestCookiesJSON(t, dir, []Cookie{
		{Name: "sessionid", Value: "s_fresh", Expires: future},
		{Name: "s_v_web_id", Value: "verify_fresh_fp", Expires: future},
	})

	vs, err := c.SearchLive("王者荣耀")()
	if err != nil {
		t.Fatalf("SearchLive should recover after cookie reload, got err=%v", err)
	}
	if len(vs) != 1 || vs[0].Live == nil || vs[0].Live.WebRID != "12345" {
		t.Fatalf("unexpected rooms: %+v", vs)
	}
	if len(gotFPs) != 2 || gotFPs[0] != "verify_stale_fp" || gotFPs[1] != "verify_fresh_fp" {
		t.Fatalf("expected 1 retry with refreshed verifyFp, got %v", gotFPs)
	}
	if !strings.Contains(gotCookies[1], "sessionid=s_fresh") || !strings.Contains(gotCookies[1], "s_v_web_id=verify_fresh_fp") {
		t.Fatalf("expected atomic Cookie+verifyFp reload on retry, got Cookie=%q", gotCookies[1])
	}
}

func TestSearchLivePreFlightReloadsMissingVerifyFp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	future := time.Now().Add(24 * time.Hour).Unix()
	writeTestCookiesJSON(t, dir, []Cookie{
		{Name: "sessionid", Value: "s1", Expires: future},
		{Name: "s_v_web_id", Value: "verify_disk_fp", Expires: future},
	})

	okBody := liveSearchReply(`{"id_str":"7","status":2,"title":"开播","owner":{"nickname":"主播乙","sec_uid":"s7","web_rid":"67890"},"stream_url":{"hls_pull_url":"http://pull-hls.test/7.m3u8"}}`)
	var gotFPs []string
	c := &Client{
		configDir: dir,
		signer:    sign.New(ua),
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			gotFPs = append(gotFPs, r.URL.Query().Get("verifyFp"))
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(okBody))}, nil
		})},
	}
	c.login.Store(&login{cookie: "sessionid=s1", signedIn: true})

	vs, err := c.SearchLive("游戏")()
	if err != nil || len(vs) != 1 {
		t.Fatalf("SearchLive failed: vs=%+v err=%v", vs, err)
	}
	if len(gotFPs) != 1 || gotFPs[0] != "verify_disk_fp" {
		t.Fatalf("expected pre-flight reload to use verify_disk_fp on first request, got %v", gotFPs)
	}
}

func TestSearchLiveVerifyCheckDoesNotRetryWhenCookiesUnchanged(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	future := time.Now().Add(24 * time.Hour).Unix()
	writeTestCookiesJSON(t, dir, []Cookie{
		{Name: "sessionid", Value: "s1", Expires: future},
		{Name: "s_v_web_id", Value: "verify_same_fp", Expires: future},
	})

	calls := 0
	c := &Client{
		configDir: dir,
		signer:    sign.New(ua),
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			calls++
			body := `{"status_code":0,"data":[],"search_nil_info":{"search_nil_type":"verify_check"}}`
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
		})},
	}
	if err := c.ReloadCookies(); err != nil {
		t.Fatalf("ReloadCookies: %v", err)
	}

	_, err := c.SearchLive("王者荣耀")()
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("expected ErrVerify, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected single request when cookies.json unchanged, got %d", calls)
	}
}

func TestCheckLoginAndLogoutNotPollutedByDiskVerifyFp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	future := time.Now().Add(24 * time.Hour).Unix()
	writeTestCookiesJSON(t, dir, []Cookie{
		{Name: "sessionid", Value: "disk_account", Expires: future},
		{Name: "s_v_web_id", Value: "verify_disk_account_fp", Expires: future},
	})

	var gotQuery, gotCookie string
	c := &Client{
		configDir: dir,
		signer:    sign.New(ua),
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			gotQuery = r.URL.RawQuery
			gotCookie = r.Header.Get("Cookie")
			if r.URL.Path == "/aweme/v1/web/user/profile/self/" {
				return &http.Response{
					StatusCode: 200,
					Status:     "200 OK",
					Body:       io.NopCloser(strings.NewReader(`{"status_code":0,"user":{"sec_uid":"MS4wLjAB"}}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: 200,
				Status:     "200 OK",
				Body:       io.NopCloser(strings.NewReader(`{"status_code":0,"data":[],"search_nil_info":{"search_nil_type":"verify_check"}}`)),
			}, nil
		})},
	}
	if err := c.ReloadCookies(); err != nil {
		t.Fatalf("ReloadCookies: %v", err)
	}

	// Explicit CheckLogin for another account without s_v_web_id must NEVER pick up disk's s_v_web_id.
	other := []Cookie{
		{Name: "sessionid", Value: "other_account"},
		{Name: "msToken", Value: "other_ms_token"},
	}
	ok, err := c.CheckLogin(other)
	if err != nil || !ok {
		t.Fatalf("CheckLogin(other): ok=%v err=%v", ok, err)
	}
	if strings.Contains(gotQuery, "verify_disk_account_fp") {
		t.Fatalf("CheckLogin polluted with disk s_v_web_id: query=%q", gotQuery)
	}
	if !strings.Contains(gotCookie, "sessionid=other_account") || strings.Contains(gotCookie, "disk_account") {
		t.Fatalf("CheckLogin sent wrong Cookie header: %q", gotCookie)
	}

	// After Logout, cookies.json is removed and SearchLive must not resurrect old disk s_v_web_id.
	if err := c.Logout(); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	c.login.Store(&login{cookie: "ttwid=anon_after_logout"})
	c.needAnon.Store(false)
	_, err = c.SearchLive("测试")()
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("expected ErrVerify after logout, got %v", err)
	}
	if strings.Contains(gotQuery, "verify_disk_account_fp") {
		t.Fatalf("SearchLive after Logout leaked old disk verifyFp: %q", gotQuery)
	}
}

func TestSearchLiveIgnoresExpiredVerifyFpInCookiesJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	future := time.Now().Add(24 * time.Hour).Unix()
	expired := time.Now().Add(-1 * time.Hour).Unix()
	writeTestCookiesJSON(t, dir, []Cookie{
		{Name: "sessionid", Value: "s1", Expires: future},
		{Name: "s_v_web_id", Value: "verify_expired_fp", Expires: expired},
	})

	var gotFPs []string
	c := &Client{
		configDir: dir,
		signer:    sign.New(ua),
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			gotFPs = append(gotFPs, r.URL.Query().Get("verifyFp"))
			body := `{"status_code":0,"data":[],"search_nil_info":{"search_nil_type":"verify_check"}}`
			return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
		})},
	}
	c.login.Store(&login{cookie: "sessionid=s1", signedIn: true})

	_, err := c.SearchLive("王者荣耀")()
	if !errors.Is(err, ErrVerify) {
		t.Fatalf("expected ErrVerify, got %v", err)
	}
	if len(gotFPs) != 1 {
		t.Fatalf("expected no retry when disk s_v_web_id is expired, got %d requests (%v)", len(gotFPs), gotFPs)
	}
	if gotFPs[0] == "verify_expired_fp" {
		t.Fatalf("resurrected expired s_v_web_id from cookies.json")
	}

	// All-expired cookies.json must not clobber an active anonymous ttwid.
	writeTestCookiesJSON(t, dir, []Cookie{
		{Name: "s_v_web_id", Value: "verify_expired_only", Expires: expired},
	})
	c.login.Store(&login{cookie: "ttwid=anon_keep"})
	c.needAnon.Store(false)
	_, _ = c.SearchLive("王者荣耀")()
	if got := c.cookies().cookie; got != "ttwid=anon_keep" {
		t.Fatalf("all-expired cookies.json clobbered active anonymous cookie: got %q", got)
	}
}

func TestLoginFromCookiesKeepsNonEmptyVerifyFpOverTrailingEmpty(t *testing.T) {
	t.Parallel()
	l := loginFromCookies([]Cookie{
		{Name: "sessionid", Value: "s1"},
		{Name: "s_v_web_id", Value: "verify_valid_fp"},
		{Name: "s_v_web_id", Value: ""},
	})
	if l.verifyFp != "verify_valid_fp" {
		t.Fatalf("expected non-empty verifyFp to survive trailing empty cookie, got %q", l.verifyFp)
	}
}

func TestSearchLiveHandlesMissingAndMalformedCookiesJSON(t *testing.T) {
	t.Parallel()
	okBody := liveSearchReply(`{"id_str":"11","status":2,"title":"正常直播","owner":{"nickname":"主播丙","sec_uid":"s11","web_rid":"99999"},"stream_url":{"hls_pull_url":"http://pull-hls.test/11.m3u8"}}`)

	for _, tc := range []struct {
		name    string
		content string // empty means do not create file
	}{
		{name: "missing", content: ""},
		{name: "malformed", content: "{not-valid-json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.content != "" {
				if err := os.WriteFile(filepath.Join(dir, "cookies.json"), []byte(tc.content), 0o600); err != nil {
					t.Fatalf("write cookies.json: %v", err)
				}
			}
			c := &Client{
				configDir: dir,
				signer:    sign.New(ua),
				http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(okBody))}, nil
				})},
			}
			c.login.Store(&login{cookie: "sessionid=s1", signedIn: true})

			vs, err := c.SearchLive("测试")()
			if err != nil || len(vs) != 1 || vs[0].Live == nil || vs[0].Live.WebRID != "99999" {
				t.Fatalf("SearchLive with %s cookies.json failed: vs=%+v err=%v", tc.name, vs, err)
			}
		})
	}
}
