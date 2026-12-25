//go:build darwin

package app

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestPluginCookieWebKitNativeSafariUAAndSessionCookies(t *testing.T) {
	if testing.Short() {
		t.Skip("launches a native WKWebView")
	}
	t.Parallel()
	if os.Getenv("MYDOUYIN_WEBKIT_TEST_DIR") == "" {
		dir := t.TempDir()
		ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestPluginCookieWebKitNativeSafariUAAndSessionCookies$", "-test.v")
		cmd.Env = append(os.Environ(), "HOME="+dir, "CFFIXED_USER_HOME="+dir, "MYDOUYIN_WEBKIT_TEST_DIR="+dir)
		out, err := cmd.CombinedOutput()
		t.Logf("%s", out)
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	a := &app{}
	var (
		wv       *mygo.WebView
		sess     *mygo.Session
		pageOpts mygo.PageOptions
		popupCh  = make(chan *mygo.Window, 1)
		openErr  error
	)

	mygo.RunOnMain(func() {
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Hidden: true,
			Width:  960,
			Height: 680,
			Content: ui.View(func(c *ui.Context) {
				if wv != nil {
					ui.WebView(c.Key("tw-login-wv"), wv).Size(900, 620)
				}
			}),
		})
		sess = mygo.NewSession("plugin-cookie-login-twitter-test")
		pageOpts = pluginCookieWebPageOptions(mygo.PageOptions{Session: sess}, runtime.GOOS, "")
		wv, openErr = newWebView(a.win, mygo.WebViewOptions{
			URL:  "about:blank",
			Page: pageOpts,
		})
		if openErr != nil {
			return
		}
		wv.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
			existing := map[*mygo.Window]bool{}
			for _, w := range mygo.Windows() {
				existing[w] = true
			}
			go func() {
				time.Sleep(60 * time.Millisecond)
				mygo.RunOnMain(func() {
					for _, w := range mygo.Windows() {
						if w != nil && w != a.win && !existing[w] {
							select {
							case popupCh <- w:
							default:
							}
						}
					}
				})
			}()
			return &mygo.WindowOptions{
				Hidden: true,
				Width:  520,
				Height: 680,
				Page:   pageOpts,
			}
		})
		a.win.Invalidate()
	})
	if openErr != nil {
		t.Fatalf("NewWebView: %v", openErr)
	}
	defer mygo.RunOnMain(func() {
		if wv != nil {
			wv.Destroy()
		}
		if a.win != nil && !a.win.IsDestroyed() {
			a.win.Close()
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Main WebView reports genuine macOS Safari UA (no Chrome/133 override, no injected SchemaDataExtractor).
	uaRaw, err := wv.Page().EvalContext(ctx, "return JSON.stringify({ua: navigator.userAgent, hasStub: 'SchemaDataExtractor' in window});")
	if err != nil {
		t.Fatalf("eval main UA: %v", err)
	}
	uaInfo, _ := uaRaw.(string)
	t.Logf("main WebView info: %s", uaInfo)
	if strings.Contains(uaInfo, "Chrome/") || !strings.Contains(uaInfo, safariUA) || !strings.Contains(uaInfo, `"hasStub":false`) {
		t.Fatalf("unexpected main WebView environment: %s", uaInfo)
	}

	// 2. window.open() child OAuth popup inherits the exact same Safari UA and shared Session.
	mygo.RunOnMain(func() {
		wv.Page().LoadHTML(`<!doctype html><script>window.__pop = window.open('about:blank', 'oauth', 'width=500,height=640');</script>`, "https://x.com/")
	})
	var popup *mygo.Window
	select {
	case popup = <-popupCh:
	case <-time.After(5 * time.Second):
		t.Fatal("OAuth popup window was not created by window.open()")
	}
	defer mygo.RunOnMain(func() {
		if popup != nil && !popup.IsDestroyed() {
			popup.Close()
		}
	})

	popUARaw, err := popup.Page().EvalContext(ctx, "return navigator.userAgent;")
	if err != nil {
		t.Fatalf("eval popup UA: %v", err)
	}
	popUA, _ := popUARaw.(string)
	t.Logf("popup WebView UA: %s", popUA)
	if strings.Contains(popUA, "Chrome/") || !strings.Contains(popUA, safariUA) {
		t.Fatalf("popup UA did not inherit safariUA: %q", popUA)
	}

	// 3. HttpOnly auth_token + ct0 written to the shared WebKit Session are read cleanly via pluginReadLoginSessionCookies on macOS 27.2+.
	mygo.RunOnMain(func() {
		for _, ck := range []mygo.Cookie{
			{Name: "auth_token", Value: "wk_auth_999", Domain: ".x.com", Path: "/", Secure: true, HTTPOnly: true},
			{Name: "ct0", Value: "wk_csrf_888", Domain: ".x.com", Path: "/", Secure: true},
		} {
			if err := sess.Cookies.Set(ck); err != nil {
				t.Errorf("Cookies.Set(%s): %v", ck.Name, err)
			}
		}
	})
	gotCookies, err := pluginReadLoginSessionCookies(a, sess, []string{"x.com", "twitter.com"})
	if err != nil {
		t.Fatalf("pluginReadLoginSessionCookies: %v", err)
	}
	cookieStr, _ := pluginCollectSessionCookies(func(dom string) ([]mygo.Cookie, error) {
		if dom == "x.com" {
			return gotCookies, nil
		}
		return nil, nil
	}, []string{"x.com"}, time.Now())
	if !strings.Contains(cookieStr, "auth_token=wk_auth_999") || !strings.Contains(cookieStr, "ct0=wk_csrf_888") {
		t.Fatalf("expected HttpOnly auth_token and ct0 from real WKWebsiteDataStore, got %q", cookieStr)
	}
}
