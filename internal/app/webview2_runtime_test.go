package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/tiktok"
)

var errSimulatedMissingWebView2 = errors.New("mygo: cannot create a web view: mygo: the Microsoft Edge WebView2 Runtime is not installed; get it from " + webview2DownloadURL)

func TestIsMissingWebView2Error(t *testing.T) {
	t.Parallel()
	for _, err := range []error{
		errSimulatedMissingWebView2,
		errors.New("mygo: the WebView2 Runtime registered at C:\\Program Files (x86)\\Microsoft\\EdgeWebView is missing or incomplete; reinstall it from " + webview2DownloadURL),
		errors.New("mygo: WEBVIEW2_BROWSER_EXECUTABLE_FOLDER=C:\\wv2 holds no WebView2 Runtime: no msedgewebview2.exe"),
	} {
		if !isMissingWebView2Error(err) {
			t.Errorf("isMissingWebView2Error(%q) = false, want true", err)
		}
	}
	for _, err := range []error{
		nil,
		errors.New("窗口还没打开"),
		errors.New("network timeout"),
	} {
		if isMissingWebView2Error(err) {
			t.Errorf("isMissingWebView2Error(%v) = true, want false", err)
		}
	}
}

func TestWebView2MissingDouyinLoginOpensGuidanceModalAndActions(t *testing.T) {
	a := settingsApp(t, `{}`)
	a.web.a = a
	attempts := 0
	a.web.openFn = func(string) error {
		attempts++
		return errSimulatedMissingWebView2
	}

	var openedURL, copiedText string
	var sessionImportOpened bool
	origOpen, origCopy, origSession := webview2OpenURLFn, webview2CopyTextFn, webview2OpenSessionFn
	t.Cleanup(func() {
		webview2OpenURLFn = origOpen
		webview2CopyTextFn = origCopy
		webview2OpenSessionFn = origSession
	})
	webview2OpenURLFn = func(u string) error { openedURL = u; return nil }
	webview2CopyTextFn = func(s string) error { copiedText = s; return nil }
	webview2OpenSessionFn = func(*app) { sessionImportOpened = true }

	a.openLogin()
	if a.toast != "" {
		t.Fatalf("expected no raw English toast on missing WebView2, got %q", a.toast)
	}
	if !a.webview2ModalOpen() {
		t.Fatal("expected WebView2 guidance modal to open")
	}

	tt := ui.NewTester(func(c *ui.Context) {
		a.webview2RuntimeDialog(c)
	}, 900, 640)
	texts := strings.Join(tt.Texts(), "\n")
	for _, want := range []string{
		"缺少 Microsoft Edge WebView2 运行时",
		webview2DownloadURL,
		"打开微软官方下载页",
		"复制下载链接",
		"导入加密登录会话",
		"我已安装，重新尝试",
		"关闭",
	} {
		if !strings.Contains(texts, want) {
			t.Fatalf("modal missing %q; texts:\n%s", want, texts)
		}
	}

	if err := tt.Click("打开微软官方下载页"); err != nil {
		t.Fatalf("click open download: %v", err)
	}
	if openedURL != webview2DownloadURL {
		t.Fatalf("openedURL = %q, want %q", openedURL, webview2DownloadURL)
	}
	if a.toast != "已在浏览器打开 WebView2 官方下载页" {
		t.Fatalf("toast after open download = %q", a.toast)
	}

	a.toast = ""
	if err := tt.Click("复制下载链接"); err != nil {
		t.Fatalf("click copy link: %v", err)
	}
	if copiedText != webview2DownloadURL {
		t.Fatalf("copiedText = %q, want %q", copiedText, webview2DownloadURL)
	}
	if a.toast != "已复制 WebView2 官方下载链接" {
		t.Fatalf("toast after copy = %q, want %q", a.toast, "已复制 WebView2 官方下载链接")
	}

	if err := tt.Click("我已安装，重新尝试"); err != nil {
		t.Fatalf("click retry: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("retry attempts = %d, want 2", attempts)
	}
	if !a.webview2ModalOpen() {
		t.Fatal("modal should reopen when runtime is still missing on retry")
	}

	if err := tt.Click("导入加密登录会话"); err != nil {
		t.Fatalf("click import session: %v", err)
	}
	if !sessionImportOpened {
		t.Fatal("expected encrypted session import picker to be triggered")
	}
	if a.webview2ModalOpen() {
		t.Fatal("WebView2 modal should close when switching to session import")
	}
}

func TestWebView2MissingTikTokLoginOpensGuidanceModalAndCloses(t *testing.T) {
	a := settingsApp(t, `{}`)
	a.tt = &tiktok.Client{}
	a.ttWeb.a = a
	a.ttWeb.openFn = func(string) error { return errSimulatedMissingWebView2 }

	a.openTikTokLogin()
	if a.toast != "" {
		t.Fatalf("expected no raw English toast on TikTok login, got %q", a.toast)
	}
	if !a.webview2ModalOpen() {
		t.Fatal("expected WebView2 modal to open on TikTok login")
	}
	if got := a.webview2State().actionLabel; got != "登录 TikTok" {
		t.Fatalf("actionLabel = %q, want %q", got, "登录 TikTok")
	}

	tt := ui.NewTester(func(c *ui.Context) {
		a.webview2RuntimeDialog(c)
	}, 900, 640)
	if err := tt.Click("关闭"); err != nil {
		t.Fatalf("click close: %v", err)
	}
	if a.webview2ModalOpen() {
		t.Fatal("expected modal to close on 关闭")
	}

	// Re-open via user-initiated Douyin verify and confirm Esc closes cleanly.
	a.web.a = a
	a.web.openFn = func(string) error { return errSimulatedMissingWebView2 }
	a.verify("/aweme/v1/web/comment/list/", nil)
	if !a.webview2ModalOpen() || a.webview2State().actionLabel != "抖音验证" {
		t.Fatalf("expected user verify to open WebView2 modal, open=%v label=%q", a.webview2ModalOpen(), a.webview2State().actionLabel)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if a.webview2ModalOpen() {
		t.Fatal("expected Esc to close WebView2 guidance modal")
	}
}

func TestWebView2BackgroundFailuresDoNotSpamToastsOrOpenModal(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	a := settingsApp(t, `{}`)
	a.now = func() time.Time { return now }
	a.web.a = a
	a.web.openFn = func(string) error { return errSimulatedMissingWebView2 }

	// Repeated automatic background verification attempts must not spam toasts
	// or hijack the screen with an unsolicited modal.
	for i := range 5 {
		now = now.Add(2 * time.Second)
		ok := a.verifyFor("feed-page", "/aweme/v1/web/tab/feed/", nil, nil)
		if ok {
			t.Fatalf("attempt %d: verifyFor returned true without WebView2", i)
		}
		if a.toast != "" {
			t.Fatalf("attempt %d: background verifyFor emitted toast %q", i, a.toast)
		}
		if a.webview2ModalOpen() {
			t.Fatalf("attempt %d: background verifyFor unexpectedly opened modal", i)
		}
	}
	st := a.webview2State()
	if st.bgLogCount != 1 || st.bgSuppressed != 4 {
		t.Fatalf("background dedup = (logged=%d, suppressed=%d), want (1, 4)", st.bgLogCount, st.bgSuppressed)
	}

	// Raw missing-WebView2 toast from any other desktop caller is intercepted
	// into the guidance modal on the same frame instead of flashing truncated English.
	a.toast = "打开内置登录页失败：" + errSimulatedMissingWebView2.Error()
	tt := ui.NewTester(func(c *ui.Context) {
		a.webview2RuntimeDialog(c)
	}, 900, 640)
	if a.toast != "" {
		t.Fatalf("expected intercepted raw toast to be cleared, got %q", a.toast)
	}
	if !a.webview2ModalOpen() {
		t.Fatal("expected intercepted toast to open WebView2 guidance modal")
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), "缺少 Microsoft Edge WebView2 运行时") {
		t.Fatal("expected guidance modal to render immediately on the same frame")
	}
}
