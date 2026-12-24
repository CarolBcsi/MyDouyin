package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"douyin/internal/dy"
	"douyin/internal/tiktok"
)

// ttWeb is the on-demand same-origin WebView for TikTok API requests and login.
// Like web (web.go), it stays idle-collected after ttWebIdle so browsing costs
// zero browser memory once idle, and loads a lightweight TikTok page without
// auto-playing videos so TikTok's official security scripts supply X-Bogus /
// X-Gnarly / msToken and browser TLS identity.
type ttWeb struct {
	a           *app
	v           *mygo.WebView
	openFn      func(string) error // test hook overriding NewWebView
	layout      bool
	login       bool
	importOpen  bool
	importing   bool
	cookieDraft string
	importErr   string
	title       string
	idle        *time.Timer
	idleGen     int
	busy        int
	closed      bool
}

const (
	tiktokSignHome      = "https://www.tiktok.com/explore"
	tiktokLoginURL      = "https://www.tiktok.com/login"
	tiktokLoginEmailURL = "https://www.tiktok.com/login/phone-or-email/email"
	tiktokLoginQRURL    = "https://www.tiktok.com/login/qrcode"
	ttWebIdle           = 20 * time.Second
)

func (w *ttWeb) open(u string) error {
	if w.closed {
		return errors.New("窗口已关闭")
	}
	defer w.touch()
	if w.v != nil {
		if u != "" {
			return w.v.Page().LoadURL(u)
		}
		return nil
	}
	if w.openFn != nil {
		return w.openFn(u)
	}
	if w.a == nil || w.a.win == nil {
		return errors.New("窗口还没打开")
	}
	pageOpts, err := w.a.hostApp().overseas.pageOptions()
	if err != nil {
		return err
	}
	v, err := newWebView(w.a.win, mygo.WebViewOptions{
		URL:  u,
		Page: pageOpts,
	})
	if err != nil {
		return err
	}
	v.Page().SetAudioMuted(true)
	v.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if !w.layout || !allowTikTokPopup(req.URL) {
			return nil
		}
		pw, ph := req.Width, req.Height
		if pw < 360 || pw > 1200 {
			pw = 520
		}
		if ph < 420 || ph > 1000 {
			ph = 680
		}
		return &mygo.WindowOptions{
			Title:  tl("TikTok 登录"),
			Width:  pw,
			Height: ph,
			Page:   pageOpts,
		}
	})
	w.v = v
	return nil
}

// allowTikTokPopup permits OAuth and login popups (e.g. Google/Apple/LINE)
// to open in a related native window so window.opener postMessage callbacks
// complete inside the WebView instead of dropping in an external browser.
func allowTikTokPopup(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.EqualFold(trimmed, "about:blank") {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range []string{
		"tiktok.com",
		"google.com",
		"googleusercontent.com",
		"apple.com",
		"facebook.com",
		"twitter.com",
		"x.com",
		"line.me",
		"kakao.com",
		"vk.com",
	} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (w *ttWeb) touch() {
	w.idleGen++
	if w.idle != nil {
		w.idle.Stop()
		w.idle = nil
	}
	if w.v == nil || w.closed {
		return
	}
	gen := w.idleGen
	w.idle = time.AfterFunc(ttWebIdle, func() {
		w.a.post(func() { w.expire(gen) })
	})
}

func (w *ttWeb) expire(gen int) {
	if gen != w.idleGen || w.v == nil {
		return
	}
	if w.busy > 0 || w.layout {
		w.touch()
		return
	}
	w.destroy()
}

func (w *ttWeb) destroy() {
	if w.v != nil {
		w.v.Destroy()
		w.v = nil
	}
	w.touch()
}

func (w *ttWeb) warmIdle() bool {
	return w.v != nil && !w.closed && w.busy == 0 && !w.layout
}

func (w *ttWeb) use() func() {
	w.a.call(func() { w.busy++; w.touch() })
	return func() {
		w.a.call(func() {
			w.busy--
			w.touch()
		})
	}
}

const ttPageReadyJS = `
if (!location.hostname.endsWith("tiktok.com") || document.readyState === "loading") return "wait";
if (location.pathname.includes("/hk/")) return "reload";
for (const v of document.querySelectorAll("video")) { try { v.pause(); v.muted = true; } catch {} }
const isHooked = (fn) => typeof fn === "function" && !Function.prototype.toString.call(fn).includes("[native code]");
if (isHooked(window.fetch) || isHooked(XMLHttpRequest.prototype.open) || isHooked(XMLHttpRequest.prototype.send)) return "ready";
if (typeof window.byted_acrawler === "object" || typeof window.webmssdk === "object" || typeof window._SdkGlueInit === "function") return "sdk";
if (document.getElementById("__UNIVERSAL_DATA_FOR_REHYDRATION__")) return "ssr";
return "wait";
`

const ttSDKWaitTimeout = 8 * time.Second

func (w *ttWeb) signHomeURL() string {
	if w.a != nil && w.a.ttRegion != "" {
		if lang := regionDefaultLang(w.a.ttRegion); lang != "" {
			return tiktokSignHome + "?lang=" + url.QueryEscape(lang)
		}
	}
	return tiktokSignHome
}

func (w *ttWeb) page(ctx context.Context) (*mygo.Page, error) {
	var view *mygo.WebView
	var err error
	var homeURL string
	w.a.call(func() {
		homeURL = w.signHomeURL()
		if w.v == nil {
			err = w.open(homeURL)
		}
		if err == nil {
			w.touch()
			view = w.v
		}
	})
	if err != nil {
		return nil, err
	}
	if view == nil {
		return nil, context.Canceled
	}
	p := view.Page()
	startAt := time.Now()
	sdkSince := time.Time{}
	ssrSince := time.Time{}
	reloaded := false
	for {
		if view.IsDestroyed() {
			return nil, context.Canceled
		}
		state, evalErr := p.EvalContext(ctx, ttPageReadyJS)
		if evalErr == nil {
			if state == "reload" && !reloaded {
				reloaded = true
				w.a.call(func() {
					if w.v == view {
						_ = w.open(homeURL)
					}
				})
			}
			if state == "ready" {
				return p, nil
			}
			if state == "sdk" {
				if sdkSince.IsZero() {
					sdkSince = time.Now()
				}
				// Wait for TikTok's app bundle to invoke byted_acrawler.init and hook fetch/XHR.
				if time.Since(sdkSince) >= 2500*time.Millisecond || time.Since(startAt) >= ttSDKWaitTimeout {
					return p, nil
				}
			}
			if state == "ssr" {
				if ssrSince.IsZero() {
					ssrSince = time.Now()
				}
				// Give security SDK scripts a moment to hydrate after SSR document complete.
				if time.Since(ssrSince) >= 2000*time.Millisecond || time.Since(startAt) >= ttSDKWaitTimeout {
					return p, nil
				}
			}
		}
		poll := 150 * time.Millisecond
		if time.Since(startAt) < time.Second {
			poll = 80 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("TikTok 页面载入超时，请检查网络代理设置")
		case <-time.After(poll):
		}
	}
}

func (w *ttWeb) Eval(ctx context.Context, js string) ([]byte, error) {
	defer w.use()()
	p, err := w.page(ctx)
	if err != nil {
		return nil, err
	}
	v, err := p.EvalContext(ctx, "return JSON.stringify(await (async () => {\n"+js+"\n})())")
	s, _ := v.(string)
	return []byte(s), err
}

func (w *ttWeb) Load(ctx context.Context, u string, layout bool) error {
	defer w.use()()
	var err error
	w.a.call(func() {
		w.layout = layout
		err = w.open(u)
	})
	if err != nil {
		return err
	}
	_, err = w.page(ctx)
	return err
}

func (w *ttWeb) Cookies() ([]dy.Cookie, error) {
	s, err := w.a.overseasCookieSession()
	if err != nil {
		return nil, err
	}
	list, err := overseasCookies(s, "tiktok.com")
	return dyCookies(list), err
}

// A proxy change can replace the dialog while a login or captcha probe is in flight.
func (w *ttWeb) finishDialog(view *mygo.WebView, done func()) {
	w.a.post(func() {
		if w.v != view || !w.layout {
			return
		}
		w.layout, w.login, w.importOpen = false, false, false
		w.title = ""
		if done != nil {
			done()
		}
	})
}

// openTikTokLogin opens the TikTok login page inside the WebView and saves
// cookies once a session cookie appears.
func (a *app) openTikTokLogin() {
	if a.host != nil {
		a.host.showMain()
		a.host.openTikTokLogin()
		return
	}
	if a.win != nil {
		a.post(func() {
			if !a.quitting {
				a.openTikTokLoginPage()
			}
		})
		return
	}
	a.openTikTokLoginPage()
}

func (a *app) openTikTokLoginPage() {
	tt := a.ensureTikTokClient()
	if tt == nil {
		return
	}
	if err := a.ttWeb.open(tiktokLoginURL); err != nil {
		if !a.handleMissingWebView2(err, "登录 TikTok", a.openTikTokLogin) {
			a.toast = "TikTok 登录页打不开：" + err.Error()
		}
		return
	}
	a.ttWeb.title = "登录 TikTok"
	a.ttWeb.login = true
	a.ttWeb.importOpen = false
	a.ttWeb.importErr = ""
	a.ttWeb.layout = true
	a.toast = "请在 TikTok 登录页完成登录"
	view := a.ttWeb.v
	go func() {
		deadline := time.Now().Add(3 * time.Minute)
		for time.Now().Before(deadline) {
			time.Sleep(800 * time.Millisecond)
			var open bool
			a.call(func() { open = a.ttWeb.layout && a.ttWeb.v == view })
			if !open {
				return
			}
			cs, err := a.ttWeb.Cookies()
			if err != nil {
				continue
			}
			if tiktok.LoggedIn(cs) {
				if err := tt.SaveCookies(cs); err != nil {
					log.Printf("tiktok: save login cookies: %v", err)
					a.ttWeb.finishDialog(view, func() {
						a.toast = "保存 Cookie 失败：" + err.Error()
					})
					return
				}
				a.ttWeb.finishDialog(view, func() {
					if a.isTikTok() {
						a.signedIn = true
						if a.ttFeed != nil {
							a.refresh(a.ttFeed)
						}
					}
					a.loadTikTokAccount()
					a.toast = "TikTok 已登录"
				})
				return
			}
		}
		a.ttWeb.finishDialog(view, nil)
	}()
}

// importTikTokCookies parses browser-exported cookies (JSON, cURL, Cookie header,
// or Netscape format), persists them via the TikTok cookie store (DPAPI-protected
// on Windows), injects them into the active WebView2/WebKit cookie store
// (including HttpOnly cookies), and loads the account.
func (a *app) importTikTokCookies(raw string) {
	if a.ttWeb.importing {
		return
	}
	cs, err := tiktok.ParseImportedCookies(raw)
	if err != nil {
		a.ttWeb.importErr = err.Error()
		return
	}
	tt := a.ensureTikTokClient()
	if tt == nil {
		a.ttWeb.importErr = "TikTok 客户端未就绪"
		return
	}
	a.ttWeb.importing = true
	a.ttWeb.importErr = ""
	go func() {
		if err := tt.SaveCookies(cs); err != nil {
			log.Printf("tiktok: save imported cookies: %v", err)
			a.post(func() {
				a.ttWeb.importing = false
				a.ttWeb.importErr = "写入 Cookie 失败：" + err.Error()
				a.toast = "保存 Cookie 失败：" + err.Error()
			})
			return
		}
		s, firstErr := a.overseasCookieSession()
		if firstErr == nil {
			firstErr = writeWebCookies(s, tikTokWebCookies(cs))
		}
		a.post(func() {
			a.ttWeb.importing = false
			if firstErr != nil {
				a.ttWeb.importErr = "写入 Cookie 失败：" + firstErr.Error()
				return
			}
			a.ttWeb.layout = false
			a.ttWeb.login = false
			a.ttWeb.importOpen = false
			a.ttWeb.cookieDraft = ""
			a.ttWeb.importErr = ""
			a.ttWeb.title = ""
			a.ttWeb.destroy()
			if a.isTikTok() {
				a.signedIn = true
				if a.ttFeed != nil {
					a.refresh(a.ttFeed)
				}
			}
			a.loadTikTokAccount()
			a.toast = fmt.Sprintf("已导入 %d 条 TikTok Cookie，正在加载账号", len(cs))
		})
	}()
}

// verifyTikTok surfaces the TikTok WebView on the video page so the user can
// complete TikTok's captcha or login challenge, then retries the pending action.
func (a *app) verifyTikTok(videoID string, retry func()) {
	if a.ttWeb.layout {
		return
	}
	a.ensureTikTokClient()
	targetURL := a.ttWeb.signHomeURL()
	if videoID != "" {
		targetURL = tiktok.BaseURL + "/@/video/" + videoID
	}
	if err := a.ttWeb.open(targetURL); err != nil {
		if !a.handleMissingWebView2(err, "TikTok 验证", func() { a.verifyTikTok(videoID, retry) }) {
			a.toast = "TikTok 验证页打不开：" + err.Error()
		}
		return
	}
	a.ttWeb.title = "完成 TikTok 验证（通过后自动继续）"
	a.ttWeb.login = false
	a.ttWeb.layout = true
	a.toast = "请在页面中完成 TikTok 验证（按 Esc 可关闭）"
	view := a.ttWeb.v
	go func() {
		deadline := time.Now().Add(3 * time.Minute)
		// Wait briefly for the page and captcha widget to mount before probing.
		time.Sleep(2 * time.Second)
		for time.Now().Before(deadline) {
			var open bool
			a.call(func() { open = a.ttWeb.layout && a.ttWeb.v == view })
			if !open {
				return
			}
			if videoID != "" && a.tt != nil {
				probe := a.tt.Comments(videoID)
				if _, err := probe(); err == nil {
					a.tt.SyncCookies()
					a.ttWeb.finishDialog(view, func() {
						a.toast = "TikTok 验证已通过"
						if retry != nil {
							retry()
						}
					})
					return
				}
			}
			time.Sleep(1500 * time.Millisecond)
		}
		a.ttWeb.finishDialog(view, nil)
	}()
}

var _ dy.Web = (*ttWeb)(nil)
var _ = json.Marshal
