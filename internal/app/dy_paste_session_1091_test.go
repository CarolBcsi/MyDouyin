package app

import (
	"bytes"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

type dyPasteMockRT func(*http.Request) (*http.Response, error)

func (f dyPasteMockRT) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newDyPasteTestClient(t *testing.T, body string) *dy.Client {
	t.Helper()
	tr := &http.Transport{}
	tr.RegisterProtocol("https", dyPasteMockRT(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	}))
	c, err := dy.NewAt(t.TempDir(), tr)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDyPasteParseCookiesFormats(t *testing.T) {
	t.Parallel()
	// Raw Cookie header with prefix, newlines, and later duplicate override.
	cs, err := parseDouyinPastedCookies("Cookie: ttwid=abc%3D1;\r\n sessionid=sess_old; msToken=tok99; sessionid=sess_new;\n")
	if err != nil || dy.SessionOf(cs) != "sess_new" || len(cs) != 3 {
		t.Fatalf("raw header: cs=%+v err=%v", cs, err)
	}
	// Multiline HTTP request headers.
	cs, err = parseDouyinPastedCookies("GET /aweme/v1/web/user/profile/self/ HTTP/2\nHost: www.douyin.com\nCookie: sessionid=sess_hdr_77; s_v_web_id=v1\nUser-Agent: UA\n")
	if err != nil || dy.SessionOf(cs) != "sess_hdr_77" || len(cs) != 2 {
		t.Fatalf("multiline headers: cs=%+v err=%v", cs, err)
	}
	// Cookie-Editor JSON array (filters unrelated domains, keeps metadata).
	cs, err = parseDouyinPastedCookies(`[{"name":"sessionid","value":"sess_json_1","domain":".douyin.com","path":"/","expirationDate":1900000000.5,"secure":true,"httpOnly":true},{"name":"ttwid","value":"tw_1","domain":"www.douyin.com"},{"name":"PREF","value":"x","domain":".google.com"}]`)
	if err != nil || len(cs) != 2 || cs[0].Expires != 1900000000 || !cs[0].Secure || !cs[0].HTTPOnly || cs[1].Domain != "www.douyin.com" {
		t.Fatalf("json array: cs=%+v err=%v", cs, err)
	}
	// Wrapper JSON object and Copy as cURL.
	if cs, err := parseDouyinPastedCookies(`{"cookies":[{"name":"sessionid","value":"sess_wrap_2"}]}`); err != nil || dy.SessionOf(cs) != "sess_wrap_2" {
		t.Fatalf("wrapper json: cs=%+v err=%v", cs, err)
	}
	if cs, err := parseDouyinPastedCookies(`curl 'https://www.douyin.com/' -H 'cookie: sessionid=sess_curl_9; ttwid=t9'`); err != nil || dy.SessionOf(cs) != "sess_curl_9" {
		t.Fatalf("curl: cs=%+v err=%v", cs, err)
	}
	for _, tc := range []struct{ raw, want string }{
		{"   \n\t ", "请先粘贴"},
		{"[{bad json", "JSON Cookie 格式无效"},
		{"just some random text", "未能解析出有效"},
		{"ttwid=abc; msToken=xyz", "缺少 sessionid"},
	} {
		if _, err := parseDouyinPastedCookies(tc.raw); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("raw=%q: err=%v, want %q", tc.raw, err, tc.want)
		}
	}
}

func waitDyPasteCondition(t *testing.T, a *app, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(giveUp); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for len(a.posted) > 0 {
			(<-a.posted)()
		}
		if check() {
			return
		}
	}
	t.Fatal("timed out waiting for Douyin Cookie paste login condition")
}

func TestDyPasteLoginPanelFlowAndSecretSafety(t *testing.T) {
	client := newDyPasteTestClient(t, `{"status_code":0,"user":{"sec_uid":"sec_paste_1","uid":"10001","nickname":"测试火山号"}}`)
	a := &app{c: client, posted: make(chan func(), 32), loginOpen: true, login: login{status: "二维码载入中…"}}
	a.web.a = a

	origCheck, origWebWrite, origClip := dyPasteCheckLoginFn, dyPasteWriteWebCookiesFn, dyPasteReadClipboardFn
	t.Cleanup(func() {
		dyPasteCheckLoginFn, dyPasteWriteWebCookiesFn, dyPasteReadClipboardFn = origCheck, origWebWrite, origClip
	})
	const secretVal = "SUPER_SECRET_SESSION_TOKEN_DO_NOT_LOG"
	var logBuf bytes.Buffer
	origLogOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origLogOut) })

	tt := ui.NewTester(func(c *ui.Context) { a.loginPanel(c) }, 960, 700)
	tt.Frame()
	if err := tt.Click("Cookie 登录"); err != nil {
		t.Fatalf("click Cookie 登录: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Cookie 登录抖音") || !tt.HasText("验证并登录") {
		t.Fatalf("paste form not shown: %q", tt.Texts())
	}

	// Unauthenticated cookie rejected without saving or leaking secret.
	dyPasteCheckLoginFn = func(_ *dy.Client, _ []dy.Cookie) (bool, error) { return false, nil }
	dyPasteReadClipboardFn = func() string { return "Cookie: sessionid=" + secretVal + "; ttwid=tw1" }
	if err := tt.Click("从剪贴板粘贴"); err != nil {
		t.Fatal(err)
	}
	waitDyPasteCondition(t, a, func() bool { return a.dyPasteState().draft != "" })
	tt.Frame()
	if err := tt.Click("验证并登录"); err != nil {
		t.Fatal(err)
	}
	waitDyPasteCondition(t, a, func() bool {
		return !a.dyPasteState().busy && strings.Contains(a.dyPasteState().errText, "无效或已过期")
	})
	if a.signedIn || client.SignedIn() {
		t.Fatalf("unauthenticated cookies must not be saved")
	}

	// Verify error surfaces message without logging secret.
	dyPasteCheckLoginFn = func(_ *dy.Client, _ []dy.Cookie) (bool, error) { return false, dy.ErrVerify }
	a.submitDyPasteSession("sessionid=" + secretVal)
	waitDyPasteCondition(t, a, func() bool {
		return !a.dyPasteState().busy && strings.Contains(a.dyPasteState().errText, "安全验证")
	})

	// Valid JSON cookies verify via real client.CheckLogin, persist, sync web cookies, and wipe draft.
	var syncedSession string
	var syncedCookies []mygo.Cookie
	dyPasteCheckLoginFn = func(c *dy.Client, cs []dy.Cookie) (bool, error) { return c.CheckLogin(cs) }
	dyPasteWriteWebCookiesFn = func(_ *app, session string, cs []mygo.Cookie) error {
		syncedSession, syncedCookies = session, cs
		return nil
	}
	a.submitDyPasteSession(`[{"name":"sessionid","value":"` + secretVal + `","domain":".douyin.com","path":"/","httpOnly":true,"secure":true}]`)
	waitDyPasteCondition(t, a, func() bool { return a.signedIn && !a.loginOpen })
	if !client.SignedIn() || dy.SessionOf(client.CurrentCookies()) != secretVal || a.dyPasteState().draft != "" || a.toast != "已通过 Cookie 登录" {
		t.Fatalf("post-login state mismatch: signedIn=%v toast=%q draft=%q", client.SignedIn(), a.toast, a.dyPasteState().draft)
	}
	if syncedSession != "" || len(syncedCookies) != 1 || syncedCookies[0].Name != "sessionid" {
		t.Fatalf("unexpected web sync: session=%q cookies=%+v", syncedSession, syncedCookies)
	}
	if strings.Contains(logBuf.String(), secretVal) {
		t.Fatalf("raw cookie value leaked into logs: %q", logBuf.String())
	}
}

func TestDyPasteAccountSwitcherAddsNewSession(t *testing.T) {
	client := newDyPasteTestClient(t, `{"status_code":0,"user":{"sec_uid":"sec_new","uid":"10002","nickname":"新号"}}`)
	if err := client.SaveCookies([]dy.Cookie{{Name: "sessionid", Value: "existing_sess", Domain: ".douyin.com", Path: "/"}}); err != nil {
		t.Fatal(err)
	}
	a := &app{
		c: client, posted: make(chan func(), 32), signedIn: true,
		me:       dy.User{ID: "sec_old", Name: "旧号"},
		accounts: dy.Accounts{Current: "", List: []dy.Account{{Session: "", SecUID: "sec_old", Name: "旧号"}}},
	}
	a.web.a = a
	origCheck := dyPasteCheckLoginFn
	t.Cleanup(func() { dyPasteCheckLoginFn = origCheck })

	tt := ui.NewTester(func(c *ui.Context) { a.accountSwitcher(c); a.dyPasteDialog(c) }, 960, 700)
	tt.Frame()
	if err := tt.Click("Cookie 登录"); err != nil {
		t.Fatalf("click Cookie 登录: %v", err)
	}
	tt.Frame()
	if !a.dyPasteState().open || !a.dyPasteState().newAccount {
		t.Fatalf("expected standalone newAccount paste dialog, got %+v", a.dyPasteState())
	}

	dyPasteCheckLoginFn = func(_ *dy.Client, _ []dy.Cookie) (bool, error) { return false, errors.New("network down") }
	a.submitDyPasteSession("sessionid=new_account_sess")
	waitDyPasteCondition(t, a, func() bool { return !a.dyPasteState().busy && a.dyPasteState().errText != "" })
	if a.accounts.Current != "" || dy.SessionOf(client.CurrentCookies()) != "existing_sess" {
		t.Fatalf("failed validation mutated existing account")
	}

	dyPasteCheckLoginFn = func(_ *dy.Client, _ []dy.Cookie) (bool, error) { return true, nil }
	a.submitDyPasteSession("sessionid=new_account_sess")
	waitDyPasteCondition(t, a, func() bool { return !a.dyPasteState().open && a.accounts.Current != "" })
	if !strings.HasPrefix(a.accounts.Current, "douyin-account-") || dy.SessionOf(client.CurrentCookies()) != "new_account_sess" {
		t.Fatalf("unexpected account switch: current=%q", a.accounts.Current)
	}
}
