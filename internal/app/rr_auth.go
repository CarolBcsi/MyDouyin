package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	qrcode "github.com/skip2/go-qrcode"

	"douyin/internal/rr"
)

const (
	rrQRPollInterval       = 2 * time.Second
	rrCaptchaPollInterval  = 200 * time.Millisecond
	rrWebLoginPollInterval = 450 * time.Millisecond
	rrSMSCountdownSeconds  = 60
)

// rrCheckAuth validates any persisted Renren Video session on entry to MyRenren.
func (a *app) rrCheckAuth() {
	r := a.rr
	if r == nil || r.svc == nil || r.authChecked {
		return
	}
	r.authChecked = true
	r.signedIn = r.svc.LoggedIn()
	r.account = r.svc.CurrentAccount()

	svc := r.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rrRequestTimeout)
		acc, ok, err := svc.Profile(ctx)
		cancel()
		if err != nil {
			return
		}
		a.post(func() {
			if a.rr != r {
				return
			}
			r.signedIn = ok
			r.account = acc
			if ok && len(r.stack) == 0 && r.root == rrRootMine {
				a.rrEnsureMineLoaded()
			}
		})
	}()
}

// rrOpenLogin opens the Renren Video login modal on native SMS sign-in by default,
// with Android QR scan and automatic in-app WebView login as zero-copy-paste options.
func (a *app) rrOpenLogin() {
	r := a.ensureRR()
	if r == nil || r.svc == nil {
		return
	}
	a.rrStopQR()
	a.rrCloseCaptcha()
	a.rrCloseWebLogin()
	r.accountOpen = false
	r.loginOpen = true
	r.loginMode = rrLoginSMS
	r.smsErr = ""
	r.smsInfo = ""
	r.qrErr = ""
}

func (a *app) rrCloseLogin() {
	r := a.rr
	if r == nil {
		return
	}
	r.loginOpen = false
	a.rrStopQR()
	a.rrStopSMSCountdown()
	a.rrCloseCaptcha()
	a.rrCloseWebLogin()
	r.smsSending = false
	r.smsLoggingIn = false
}

func (a *app) rrStopQR() {
	r := a.rr
	if r == nil {
		return
	}
	r.qrGen++
	if r.qrCancel != nil {
		r.qrCancel()
		r.qrCancel = nil
	}
	r.qrLoading = false
}

func (a *app) rrStartQR() {
	r := a.rr
	if r == nil || r.svc == nil {
		return
	}
	a.rrStopQR()
	ctx, cancel := context.WithCancel(context.Background())
	r.qrCancel = cancel
	r.qrGen++
	gen := r.qrGen
	r.qrLoading = true
	r.qrErr = ""
	r.qrMark = ""
	r.qrBmp = nil
	r.qrStatus = rr.QRWaiting
	r.qrMsg = "正在生成登录二维码…"
	svc := r.svc
	overrideInterval := r.qrPollInterval

	go func() {
		gctx, gcancel := context.WithTimeout(ctx, rrRequestTimeout)
		qr, err := svc.QRStart(gctx)
		gcancel()
		var bmp *ui.Bitmap
		if err == nil && qr.Content != "" {
			if pngBytes, perr := qrcode.Encode(qr.Content, qrcode.High, 256); perr == nil {
				if decoded, derr := ui.DecodeBitmap(pngBytes); derr == nil {
					bmp = decoded
				}
			}
		}
		a.post(func() {
			if a.rr != r || r.qrGen != gen || !r.loginOpen {
				return
			}
			r.qrLoading = false
			if err != nil {
				r.qrErr = err.Error()
				r.qrMsg = ""
				return
			}
			r.qrMark = qr.Mark
			r.qrBmp = bmp
			r.qrStatus = rr.QRWaiting
			r.qrMsg = "等待使用人人视频安卓版扫码确认…"
		})
		if err != nil {
			return
		}

		pollInterval := overrideInterval
		if pollInterval <= 0 {
			pollInterval = rrQRPollInterval
		}
		tk := time.NewTicker(pollInterval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			pctx, pcancel := context.WithTimeout(ctx, 12*time.Second)
			res, perr := svc.QRPoll(pctx, qr.Mark)
			pcancel()
			if ctx.Err() != nil {
				return
			}
			if perr != nil {
				if errors.Is(perr, rr.ErrQRExpired) {
					res = rr.QRPollResult{Status: rr.QRExpired, Message: "二维码已过期，请点击刷新"}
				} else {
					continue
				}
			}
			done := res.Status == rr.QRExpired || res.Status == rr.QRSuccess
			a.post(func() {
				if a.rr != r || r.qrGen != gen || !r.loginOpen {
					return
				}
				r.qrStatus = res.Status
				if res.Message != "" {
					r.qrMsg = res.Message
				}
				if res.Status == rr.QRSuccess {
					a.rrOnLoginSuccess(res.Account)
				}
			})
			if done {
				return
			}
		}
	}()
}

// --- Native SMS login + embedded Shumei slider captcha ---

func rrCleanMobile(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if ch := raw[i]; ch >= '0' && ch <= '9' {
			b.WriteByte(ch)
		}
	}
	s := b.String()
	if len(s) == 13 && strings.HasPrefix(s, "86") {
		s = s[2:]
	}
	return s
}

func rrValidMobile(mobile string) bool {
	return len(mobile) == 11 && mobile[0] == '1'
}

func rrCleanSMSCode(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if ch := raw[i]; ch >= '0' && ch <= '9' {
			b.WriteByte(ch)
		}
	}
	return b.String()
}

func (a *app) rrStopSMSCountdown() {
	r := a.rr
	if r == nil {
		return
	}
	r.smsTimerGen++
	if r.smsTimer != nil {
		r.smsTimer.Stop()
		r.smsTimer = nil
	}
	r.smsCountdown = 0
}

func (a *app) rrStartSMSCountdown(sec int) {
	r := a.rr
	if r == nil || sec <= 0 {
		return
	}
	a.rrStopSMSCountdown()
	r.smsCountdown = sec
	gen := r.smsTimerGen
	var schedule func()
	schedule = func() {
		r.smsTimer = time.AfterFunc(time.Second, func() {
			a.post(func() {
				if a.rr != r || r.smsTimerGen != gen || !r.loginOpen {
					return
				}
				r.smsCountdown--
				if r.smsCountdown <= 0 {
					r.smsCountdown = 0
					r.smsTimer = nil
					return
				}
				schedule()
			})
		})
	}
	schedule()
}

func (a *app) rrSendSMS(rid string) {
	r := a.rr
	if r == nil || r.svc == nil || r.smsSending {
		return
	}
	if rid == "" && r.smsCountdown > 0 {
		return
	}
	mobile := rrCleanMobile(r.mobileDraft)
	if !rrValidMobile(mobile) {
		r.smsErr = "请输入正确的 11 位中国大陆手机号"
		r.smsInfo = ""
		return
	}
	r.mobileDraft = mobile
	r.smsSending = true
	r.smsErr = ""
	if rid != "" {
		r.smsInfo = "滑块校验通过，正在发送验证码…"
	} else {
		r.smsInfo = "正在发送短信验证码…"
	}
	svc := r.svc

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rrRequestTimeout)
		err := svc.SendSMSCode(ctx, mobile, rid)
		cancel()
		a.post(func() {
			if a.rr != r || !r.loginOpen {
				return
			}
			r.smsSending = false
			switch {
			case err == nil:
				a.rrCloseCaptcha()
				r.smsErr = ""
				r.smsInfo = "验证码已发送，请查收短信"
				a.rrStartSMSCountdown(rrSMSCountdownSeconds)
				a.toast = "短信验证码已发送"
			case errors.Is(err, rr.ErrCaptchaRequired):
				r.smsErr = ""
				r.smsInfo = "请完成下方安全滑块验证，验证通过后自动发送短信"
				a.rrOpenCaptcha()
			case errors.Is(err, rr.ErrCaptchaInvalid):
				r.smsErr = "安全校验未通过，请重新滑动验证"
				r.smsInfo = ""
				a.rrOpenCaptcha()
			default:
				r.smsErr = err.Error()
				r.smsInfo = ""
			}
		})
	}()
}

func (a *app) rrSubmitSMSLogin() {
	r := a.rr
	if r == nil || r.svc == nil || r.smsLoggingIn {
		return
	}
	mobile := rrCleanMobile(r.mobileDraft)
	if !rrValidMobile(mobile) {
		r.smsErr = "请输入正确的 11 位中国大陆手机号"
		return
	}
	code := rrCleanSMSCode(r.smsCodeDraft)
	if len(code) < 4 || len(code) > 8 {
		r.smsErr = "请输入短信验证码"
		return
	}
	r.mobileDraft = mobile
	r.smsCodeDraft = code
	r.smsLoggingIn = true
	r.smsErr = ""
	svc := r.svc

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rrRequestTimeout)
		acc, err := svc.LoginWithSMS(ctx, mobile, code)
		cancel()
		a.post(func() {
			if a.rr != r {
				return
			}
			r.smsLoggingIn = false
			if err != nil {
				r.smsErr = err.Error()
				return
			}
			r.mobileDraft = ""
			r.smsCodeDraft = ""
			r.smsErr = ""
			r.smsInfo = ""
			a.rrOnLoginSuccess(acc)
		})
	}()
}

func rrWebViewPageOptions() mygo.PageOptions {
	opts := mygo.PageOptions{}
	if runtime.GOOS == "darwin" {
		opts.UserAgentSuffix = safariUA
	}
	return opts
}

// rrShumeiHTML hosts Shumei's official interactive embed slider inside the login
// dialog so the human user completes verification directly when SMS requires it.
func rrShumeiHTML(dark bool) string {
	bg := "#ffffff"
	fg := "#555a66"
	if dark {
		bg = "#1b1c23"
		fg = "#b2b6c2"
	}
	return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<style>
  html, body {
    margin: 0;
    padding: 0;
    width: 100%;
    height: 100%;
    overflow: hidden;
    background: ` + bg + `;
    color: ` + fg + `;
    font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Microsoft YaHei", sans-serif;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  #wrap {
    width: 300px;
    min-height: 210px;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
  }
  #hint {
    font-size: 12px;
    opacity: 0.78;
    text-align: center;
    padding: 12px 0;
  }
  #shumeis {
    width: 300px;
  }
</style>
</head>
<body>
<div id="wrap">
  <div id="hint">正在加载安全滑块…</div>
  <div id="shumeis"></div>
</div>
<script>
(function () {
  window.__rrCaptchaResult = "";
  function report(obj) {
    try { window.__rrCaptchaResult = JSON.stringify(obj); } catch (e) {}
  }
  function makeUUID() {
    var chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz";
    var out = "";
    var arr = new Uint8Array(32);
    if (window.crypto && window.crypto.getRandomValues) {
      window.crypto.getRandomValues(arr);
      for (var i = 0; i < 32; i++) out += chars[arr[i] % chars.length];
    } else {
      for (var i = 0; i < 32; i++) out += chars[Math.floor(Math.random() * chars.length)];
    }
    return out;
  }
  function mount() {
    if (typeof window.initSMCaptcha !== "function") {
      report({ err: "安全校验组件加载失败，可改用应用内网页登录" });
      return;
    }
    try {
      window.initSMCaptcha({
        organization: "j3f8txRjLqjmexEDzGph",
        appId: "web_applet",
        product: "embed",
        appendTo: "shumeis",
        width: 300,
        captchaUuid: makeUUID()
      }, function (instance) {
        if (!instance) {
          report({ err: "安全校验初始化失败，请点击刷新重试" });
          return;
        }
        if (typeof instance.onReady === "function") {
          instance.onReady(function () {
            var h = document.getElementById("hint");
            if (h) h.style.display = "none";
          });
        }
        if (typeof instance.onSuccess === "function") {
          instance.onSuccess(function (data) {
            if (data && data.pass && data.rid) {
              report({ rid: String(data.rid) });
            }
          });
        }
        if (typeof instance.onError === "function") {
          instance.onError(function (err) {
            var msg = (err && (err.message || err.msg)) ? String(err.message || err.msg) : "安全校验加载失败";
            report({ err: msg });
          });
        }
      });
    } catch (e) {
      report({ err: (e && e.message) ? String(e.message) : "安全校验初始化异常" });
    }
  }
  var s = document.createElement("script");
  s.src = "https://castatic.fengkongcloud.cn/pr/v1.0.4/smcp.min.js";
  s.async = true;
  s.onload = mount;
  s.onerror = function () {
    report({ err: "无法加载安全校验组件，请检查网络或改用应用内网页登录" });
  };
  document.head.appendChild(s);
})();
</script>
</body>
</html>`
}

func (a *app) rrCloseCaptcha() {
	r := a.rr
	if r == nil {
		return
	}
	r.captchaOpen = false
	r.captchaErr = ""
	r.captchaGen++
	if r.captchaCancel != nil {
		r.captchaCancel()
		r.captchaCancel = nil
	}
	if r.captchaWeb != nil {
		r.captchaWeb.Destroy()
		r.captchaWeb = nil
	}
}

func (a *app) rrOpenCaptcha() {
	r := a.rr
	if r == nil {
		return
	}
	a.rrCloseCaptcha()
	r.captchaOpen = true
	r.captchaErr = ""
	if a.win == nil {
		return
	}
	v, err := newWebView(a.win, mygo.WebViewOptions{
		URL:  "about:blank",
		Page: rrWebViewPageOptions(),
	})
	if err != nil {
		r.captchaErr = "无法打开安全校验滑块：" + err.Error()
		return
	}
	v.Page().SetAudioMuted(true)
	_ = v.SetBackgroundColor(onOff(pal.dark, "#1b1c23", "#ffffff"))
	v.Page().LoadHTML(rrShumeiHTML(pal.dark), rr.DefaultWebReferer)

	ctx, cancel := context.WithCancel(context.Background())
	r.captchaWeb = v
	r.captchaCancel = cancel
	r.captchaGen++
	gen := r.captchaGen

	go func() {
		tk := time.NewTicker(rrCaptchaPollInterval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			if v.IsDestroyed() {
				return
			}
			ectx, ecancel := context.WithTimeout(ctx, 2*time.Second)
			val, eerr := v.Page().EvalContext(ectx, `return window.__rrCaptchaResult || ""`)
			ecancel()
			if ctx.Err() != nil {
				return
			}
			if eerr != nil {
				continue
			}
			raw, _ := val.(string)
			raw = strings.TrimSpace(raw)
			if raw == "" {
				continue
			}
			var res struct {
				RID string `json:"rid"`
				Err string `json:"err"`
			}
			if json.Unmarshal([]byte(raw), &res) != nil {
				continue
			}
			if res.RID != "" {
				rid := strings.TrimSpace(res.RID)
				a.post(func() {
					if a.rr != r || r.captchaGen != gen || !r.loginOpen {
						return
					}
					a.rrCloseCaptcha()
					a.rrSendSMS(rid)
				})
				return
			}
			if res.Err != "" {
				errMsg := res.Err
				a.post(func() {
					if a.rr != r || r.captchaGen != gen || !r.loginOpen {
						return
					}
					r.captchaErr = errMsg
				})
				return
			}
		}
	}()
}

// --- Zero-copy-paste in-app WebView login fallback ---

// rrExtractWebToken extracts the raw auth token from mh.yichengwlkj.com's
// localStorage "token" value (JSON {"value": "...", "exp": <ms>} or raw string).
func rrExtractWebToken(raw string) string {
	return rrExtractWebTokenAt(raw, time.Now())
}

func rrExtractWebTokenAt(raw string, now time.Time) string {
	s := strings.TrimSpace(raw)
	if s == "" || s == "null" || s == "undefined" {
		return ""
	}
	if strings.HasPrefix(s, "{") {
		var box struct {
			Value string `json:"value"`
			Token string `json:"token"`
			Exp   int64  `json:"exp"`
		}
		if json.Unmarshal([]byte(s), &box) == nil {
			if box.Exp > 0 && now.UnixMilli() > box.Exp {
				return ""
			}
			s = rrFirstNonEmpty(box.Value, box.Token)
		}
	}
	s = strings.Trim(strings.TrimSpace(s), `"'`)
	if len(s) > 7 && strings.EqualFold(s[:7], "bearer ") {
		s = strings.TrimSpace(s[7:])
	}
	return strings.Trim(strings.TrimSpace(s), `"'`)
}

func (a *app) rrCloseWebLogin() {
	r := a.rr
	if r == nil {
		return
	}
	r.webLoginGen++
	if r.webLoginCancel != nil {
		r.webLoginCancel()
		r.webLoginCancel = nil
	}
	if r.webLogin != nil {
		r.webLogin.Destroy()
		r.webLogin = nil
	}
	r.webLoginSaving = false
	r.webLoginErr = ""
	r.webLoginStatus = ""
}

func (a *app) rrOpenWebLogin() {
	r := a.rr
	if r == nil || r.svc == nil {
		return
	}
	a.rrStopQR()
	a.rrCloseCaptcha()
	a.rrCloseWebLogin()
	r.loginMode = rrLoginWeb
	r.webLoginStatus = "请在下方页面完成登录，成功后自动保存"
	r.webLoginErr = ""
	if a.win == nil {
		return
	}
	v, err := newWebView(a.win, mygo.WebViewOptions{
		URL:  rr.WebLoginURL,
		Page: rrWebViewPageOptions(),
	})
	if err != nil {
		r.webLoginErr = "无法打开应用内登录页：" + err.Error()
		return
	}
	v.Page().SetAudioMuted(true)
	_ = v.SetBackgroundColor(onOff(pal.dark, "#1b1c23", "#ffffff"))

	ctx, cancel := context.WithCancel(context.Background())
	r.webLogin = v
	r.webLoginCancel = cancel
	r.webLoginGen++
	gen := r.webLoginGen
	svc := r.svc
	interval := r.webLoginPollInterval
	if interval <= 0 {
		interval = rrWebLoginPollInterval
	}

	go func() {
		tk := time.NewTicker(interval)
		defer tk.Stop()
		clearedStale := false
		lastFailedTok := ""
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			if v.IsDestroyed() {
				return
			}
			p := v.Page()
			curURL := p.URL()
			if !strings.HasPrefix(curURL, "https://mh.yichengwlkj.com") || p.IsLoading() {
				continue
			}
			if !clearedStale {
				ectx, ecancel := context.WithTimeout(ctx, 2*time.Second)
				val, eerr := p.EvalContext(ectx, `
if (localStorage.getItem("token") || sessionStorage.getItem("token")) {
  localStorage.removeItem("token");
  sessionStorage.removeItem("token");
  location.reload();
  return "reloaded";
}
return "clean";`)
				ecancel()
				if ctx.Err() != nil {
					return
				}
				if eerr != nil {
					continue
				}
				clearedStale = true
				if s, _ := val.(string); s == "reloaded" {
					continue
				}
			}

			ectx, ecancel := context.WithTimeout(ctx, 2*time.Second)
			val, eerr := p.EvalContext(ectx, `return localStorage.getItem("token") || sessionStorage.getItem("token") || ""`)
			ecancel()
			if ctx.Err() != nil {
				return
			}
			if eerr != nil {
				continue
			}
			raw, _ := val.(string)
			tok := rrExtractWebToken(raw)
			if tok == "" || tok == lastFailedTok {
				continue
			}

			a.post(func() {
				if a.rr != r || r.webLoginGen != gen || !r.loginOpen {
					return
				}
				r.webLoginSaving = true
				r.webLoginErr = ""
				r.webLoginStatus = "已检测到登录，正在同步账号…"
			})

			sctx, scancel := context.WithTimeout(ctx, rrRequestTimeout)
			acc, serr := svc.SaveToken(sctx, tok)
			scancel()
			if ctx.Err() != nil {
				return
			}
			if serr != nil {
				lastFailedTok = tok
				cctx, ccancel := context.WithTimeout(ctx, 2*time.Second)
				_, _ = p.EvalContext(cctx, `localStorage.removeItem("token"); sessionStorage.removeItem("token"); return ""`)
				ccancel()
				errMsg := serr.Error()
				a.post(func() {
					if a.rr != r || r.webLoginGen != gen || !r.loginOpen {
						return
					}
					r.webLoginSaving = false
					r.webLoginErr = errMsg
					r.webLoginStatus = "同步失败，请重新在下方登录"
				})
				continue
			}

			a.post(func() {
				if a.rr != r || r.webLoginGen != gen || !r.loginOpen {
					return
				}
				a.rrOnLoginSuccess(acc)
			})
			return
		}
	}()
}

// --- Shared login completion & logout ---

func (a *app) rrOnLoginSuccess(acc rr.Account) {
	r := a.rr
	if r == nil {
		return
	}
	r.authChecked = true
	r.signedIn = true
	r.account = acc
	a.rrCloseLogin()
	name := rrFirstNonEmpty(acc.Nickname, "已就绪")
	a.toast = "已登录人人视频：" + name
	r.resetMine()
	if len(r.stack) == 0 && r.root == rrRootMine {
		a.rrEnsureMineLoaded()
	}
	if top := r.top(); top != nil && top.kind == rrPagePlayer && r.player != nil {
		rp := r.player
		a.rrOpenDramaAt(rp.drama, rp.currentEpisodeSID(), rp.currentEpisodeNo(), rp.currentPos())
	}
}

func (a *app) rrLogout() {
	r := a.rr
	if r == nil || r.svc == nil || r.logoutBusy {
		return
	}
	r.logoutBusy = true
	svc := r.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), rrRequestTimeout)
		_ = svc.Logout(ctx)
		cancel()
		a.post(func() {
			if a.rr != r {
				return
			}
			r.logoutBusy = false
			r.signedIn = false
			r.account = rr.Account{}
			r.accountOpen = false
			r.resetMine()
			a.toast = "已退出人人视频账号"
		})
	}()
}

func (a *app) rrModalOpen() bool {
	if a.mode != modeRenren || a.rr == nil {
		return false
	}
	return a.rr.loginOpen || a.rr.accountOpen
}

// --- Login & account modal views ---

// rrLoginDialog renders the Renren Video login modal: native SMS verification
// (with inline Shumei slider when triggered), Android App QR scan, and an
// automatic in-app WebView login fallback with zero copy-paste.
func (a *app) rrLoginDialog(c *ui.Context) {
	r := a.rr
	if a.mode != modeRenren || r == nil || !r.loginOpen {
		return
	}
	open := r.loginOpen
	ui.DialogBase(c.Key("rr-login"), &open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.56))
		if r.loginMode == rrLoginWeb {
			w, h := c.Size()
			panel.Width(min(880, w-48)).Height(min(640, h-48)).Radius(16).Clip().
				Background(pal.popover).Border(1, pal.popoverBd).
				Shadow(0, 20, 48, -12, pal.cardShadow).Label(tl("登录人人视频"))
			dlgTheme := *c.Theme()
			dlgTheme.Background = pal.popover
			ui.Themed(c, &dlgTheme).Fill().Background(ui.Transparent).Children(func() {
				ui.Row(c.Key("rr-weblogin-bar")).FillWidth().Height(52).PaddingX(16).Gap(10).AlignItems(ui.Center).Children(func() {
					backBtn := ui.ButtonBase(c.Key("rr-weblogin-back")).Height(30).PaddingX(10).Radius(8).
						Center().Gap(4).FocusRing(false).Label(tl("返回手机号登录"))
					backBtn.Background(onOff(backBtn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
					backBtn.Children(func() {
						ui.Icon(c, iconBack).Size(13, 13).TextColor(pal.text)
						ui.Text(c, tl("返回")).FontSize(12).FontWeight(500).TextColor(pal.text).SingleLine()
					})
					if backBtn.Clicked() {
						a.rrCloseWebLogin()
						r.loginMode = rrLoginSMS
					}

					status := r.webLoginStatus
					statusColor := pal.strong
					if r.webLoginErr != "" {
						status = r.webLoginErr
						statusColor = pal.accent
					} else if status == "" {
						status = "请在下方页面完成登录，成功后自动保存"
					}
					ui.Text(c, tl(status)).FontSize(13).FontWeight(boldWeight(600)).TextColor(statusColor).SingleLine().Grow(1).Shrink(1).MinWidth(0)

					if r.webLogin != nil && ui.Button(c.Key("rr-weblogin-reload"), tl("刷新")).Disabled(r.webLoginSaving).Clicked() {
						r.webLoginErr = ""
						r.webLogin.Page().Reload()
					}
					if iconButton(c.Key("rr-weblogin-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
						open = false
					}
				})
				ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
				if r.webLogin != nil {
					ui.WebView(c.Key("rr-web-login-view"), r.webLogin).Grow(1)
				} else {
					ui.Column(c).Grow(1).Center().Padding(24).Gap(8).Children(func() {
						msg := rrFirstNonEmpty(r.webLoginErr, "正在准备应用内登录页…")
						ui.Text(c, tl(msg)).FontSize(13).TextColor(pal.muted).TextAlign(ui.Center)
					})
				}
			})
			return
		}

		panel.Width(404).Padding(22, 24).Gap(14).Radius(18).
			AlignItems(ui.Center).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 20, 48, -12, pal.cardShadow).Label(tl("登录人人视频"))
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).FillWidth().AlignItems(ui.Center).Gap(14).Background(ui.Transparent).Children(func() {
			// Header
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Children(func() {
					if bmp := a.brandLogo(); bmp != nil {
						ui.Image(c, bmp).Size(22, 22).Radius(6).Fit(ui.Cover)
					}
					ui.Text(c, tl("登录人人视频")).FontSize(15.5).FontWeight(boldWeight(700)).TextColor(pal.strong)
				})
				if iconButton(c.Key("rr-login-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
					open = false
				}
			})

			// Mode switcher: native SMS login (default) vs Android QR scan
			ui.Row(c.Key("rr-login-tabs")).FillWidth().Padding(3).Gap(4).Radius(10).
				Background(pal.hover).Border(1, pal.hairline).Children(func() {
				seg := func(key, label string, active bool) bool {
					btn := ui.ButtonBase(c.Key(key)).Grow(1).Basis(0).Height(30).Radius(8).
						Center().FocusRing(false).Label(tl(label))
					if active {
						btn.Background(pal.popover).Border(1, pal.hairline)
					} else if btn.Hovered() {
						btn.Background(pal.press)
					}
					btn.Children(func() {
						ui.Text(c, tl(label)).FontSize(12.5).FontWeight(boldWeight(onOff(active, 600, 500))).
							TextColor(onOff(active, pal.accent, pal.muted)).SingleLine()
					})
					return btn.Clicked()
				}
				if seg("rr-tab-sms", "手机号登录", r.loginMode == rrLoginSMS) && r.loginMode != rrLoginSMS {
					a.rrStopQR()
					r.loginMode = rrLoginSMS
					r.smsErr = ""
				}
				if seg("rr-tab-qr", "安卓扫码登录", r.loginMode == rrLoginQR) && r.loginMode != rrLoginQR {
					a.rrCloseCaptcha()
					r.loginMode = rrLoginQR
					if (r.qrBmp == nil && !r.qrLoading) || r.qrStatus == rr.QRExpired {
						a.rrStartQR()
					}
				}
			})

			if r.loginMode == rrLoginQR {
				a.rrLoginQRBody(c, r, &open)
				return
			}
			a.rrLoginSMSBody(c, r)
		})
	})
	if !open {
		a.rrCloseLogin()
	}
}

func (a *app) rrLoginSMSBody(c *ui.Context, r *rrApp) {
	ui.Text(c, tl("登录后解锁高清画质、同步云端观看历史与我的收藏")).
		FontSize(12).TextColor(pal.muted).TextAlign(ui.Center)

	ui.Column(c.Key("rr-sms-form")).FillWidth().Gap(10).Children(func() {
		// Mobile row
		ui.Row(c.Key("rr-sms-mobile-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Height(38).PaddingX(11).Radius(8).Center().
				Background(pal.hover).Border(1, pal.hairline).Children(func() {
				ui.Text(c, "+86").FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.text)
			})
			in := ui.TextInput(c.Key("rr-sms-mobile"), &r.mobileDraft).Bind(&r.mobileBox).
				Grow(1).Height(38).Placeholder(tl("请输入 11 位手机号")).Label(tl("手机号"))
			if in.Submitted() {
				if strings.TrimSpace(r.smsCodeDraft) != "" {
					a.rrSubmitSMSLogin()
				} else {
					a.rrSendSMS("")
				}
			}
		})

		// Code row + send button
		ui.Row(c.Key("rr-sms-code-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			in := ui.TextInput(c.Key("rr-sms-code"), &r.smsCodeDraft).Bind(&r.smsCodeBox).
				Grow(1).Height(38).Placeholder(tl("请输入短信验证码")).Label(tl("短信验证码"))
			if in.Submitted() {
				a.rrSubmitSMSLogin()
			}
			sendLabel := "获取验证码"
			if r.smsSending {
				sendLabel = "发送中…"
			} else if r.smsCountdown > 0 {
				sendLabel = fmt.Sprintf("%ds 后重试", r.smsCountdown)
			}
			sendDisabled := r.smsSending || r.smsCountdown > 0 || r.smsLoggingIn
			sendBtn := ui.ButtonBase(c.Key("rr-sms-send")).Width(112).Height(38).Radius(8).
				Center().FocusRing(false).Disabled(sendDisabled).Label(tl(sendLabel))
			sendBtn.Background(onOff(sendBtn.Hovered() && !sendDisabled, pal.pillHoverBg, pal.pillBg)).
				Border(1, pal.pillBorder)
			sendBtn.Children(func() {
				col := onOff(sendDisabled, pal.faint, pal.accent)
				ui.Text(c, tl(sendLabel)).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(col).SingleLine()
			})
			if sendBtn.Clicked() {
				a.rrSendSMS("")
			}
		})

		// Inline Shumei slider verification (appears only when server requests it)
		if r.captchaOpen {
			ui.Column(c.Key("rr-captcha-box")).FillWidth().Padding(10).Gap(8).Radius(12).
				AlignItems(ui.Center).Background(pal.hover).Border(1, pal.hairline).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, tl("安全滑块验证")).FontSize(12).FontWeight(boldWeight(600)).TextColor(pal.text).Grow(1)
					reloadBtn := ui.ButtonBase(c.Key("rr-captcha-reload")).Height(24).PaddingX(8).Radius(6).
						Center().FocusRing(false).Label(tl("刷新滑块"))
					reloadBtn.Background(onOff(reloadBtn.Hovered(), pal.press, ui.Transparent))
					reloadBtn.Children(func() {
						ui.Text(c, tl("刷新滑块")).FontSize(11.5).FontWeight(500).TextColor(pal.accent)
					})
					if reloadBtn.Clicked() {
						a.rrOpenCaptcha()
					}
				})
				switch {
				case r.captchaErr != "":
					ui.Column(c).FillWidth().Padding(14, 8).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, tl(r.captchaErr)).FontSize(12).TextColor(pal.accent).TextAlign(ui.Center).MaxLines(3)
						if ui.Button(c.Key("rr-captcha-retry"), tl("重新加载滑块")).Clicked() {
							a.rrOpenCaptcha()
						}
					})
				case r.captchaWeb != nil:
					ui.WebView(c.Key("rr-captcha-web"), r.captchaWeb).Size(328, 248).Radius(8)
				default:
					ui.Text(c, tl("请完成安全滑块验证…")).FontSize(12).TextColor(pal.muted).TextAlign(ui.Center)
				}
			})
		}

		if r.smsErr != "" {
			ui.Text(c, tl(r.smsErr)).FontSize(12).TextColor(pal.accent).MaxLines(3)
		} else if r.smsInfo != "" {
			ui.Text(c, tl(r.smsInfo)).FontSize(12).TextColor(pal.muted).MaxLines(2)
		}

		submitLabel := onOff(r.smsLoggingIn, "登录中…", "登录")
		submitBtn := ui.ButtonBase(c.Key("rr-sms-submit")).FillWidth().Height(40).Radius(10).
			Center().FocusRing(false).Disabled(r.smsLoggingIn).Label(tl(submitLabel))
		submitBtn.Background(onOff(submitBtn.Hovered() && !r.smsLoggingIn, pal.accent.Alpha(0.88), pal.accent))
		submitBtn.Children(func() {
			ui.Text(c, tl(submitLabel)).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(white)
		})
		if submitBtn.Clicked() {
			a.rrSubmitSMSLogin()
		}
	})

	ui.Row(c.Key("rr-web-fallback-row")).Gap(4).AlignItems(ui.Center).Children(func() {
		ui.Text(c, tl("收不到短信或滑块异常？")).FontSize(11.5).TextColor(pal.faint)
		link := ui.ButtonBase(c.Key("rr-open-weblogin")).Padding(2, 4).Radius(6).FocusRing(false).Label(tl("应用内网页登录"))
		if link.Hovered() {
			link.Background(pal.hover)
		}
		link.Children(func() {
			ui.Text(c, tl("应用内网页登录")).FontSize(11.5).FontWeight(boldWeight(600)).TextColor(pal.accent)
		})
		if link.Clicked() {
			a.rrOpenWebLogin()
		}
	})
}

func (a *app) rrLoginQRBody(c *ui.Context, r *rrApp, open *bool) {
	ui.Text(c, tl("使用人人视频安卓版在「我的」页扫码登录")).
		FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.text).TextAlign(ui.Center)
	ui.Text(c, tl("登录后可解锁更高清晰度、同步云端观看历史与我的收藏")).
		FontSize(11.5).TextColor(pal.muted).TextAlign(ui.Center)

	// Crisp white QR frame with quiet zone
	ui.Box(c.Key("rr-qr-frame")).Size(216, 216).Padding(12).Radius(14).
		Background(white).Border(1, pal.hairline).Center().Children(func() {
		switch {
		case r.qrLoading:
			ui.Text(c, tl("正在生成二维码…")).FontSize(12.5).TextColor(ui.Hex("#555a66"))
		case r.qrErr != "":
			ui.Column(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl(r.qrErr)).FontSize(12).TextColor(pal.accent).TextAlign(ui.Center).MaxLines(3)
				if ui.Button(c.Key("rr-qr-retry"), tl("重新获取")).Clicked() {
					a.rrStartQR()
				}
			})
		case r.qrBmp != nil:
			ui.Image(c, r.qrBmp).Size(192, 192).Fit(ui.Contain)
			if r.qrStatus == rr.QRExpired {
				ui.Column(c.Key("rr-qr-expired")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
					Background(ui.RGBA(0, 0, 0, 0.74)).Center().Gap(10).Children(func() {
					ui.Text(c, tl("二维码已过期")).FontSize(13).FontWeight(boldWeight(600)).TextColor(white)
					if ui.Button(c.Key("rr-qr-refresh"), tl("点击刷新")).Clicked() {
						a.rrStartQR()
					}
				})
			}
		default:
			ui.Text(c, tl("二维码准备中…")).FontSize(12.5).TextColor(ui.Hex("#555a66"))
		}
	})

	if r.qrMsg != "" {
		col := pal.muted
		weight := 500
		if r.qrStatus == rr.QRExpired {
			col = ui.Hex("#ff9f43")
			weight = 600
		}
		ui.Text(c, tl(r.qrMsg)).FontSize(12.5).FontWeight(boldWeight(weight)).TextColor(col).TextAlign(ui.Center)
	}

	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		if ui.Button(c.Key("rr-qr-reload"), tl("刷新二维码")).Disabled(r.qrLoading).Clicked() {
			a.rrStartQR()
		}
		if ui.Button(c.Key("rr-qr-cancel"), tl("取消")).Clicked() {
			*open = false
		}
	})

	ui.Text(c, tl("iOS 或未安装安卓端？可切换上方「手机号登录」")).
		FontSize(11).TextColor(pal.faint).TextAlign(ui.Center)
}

// rrAccountDialog shows the signed-in Renren Video profile, VIP status, library
// shortcuts, and logout action.
func (a *app) rrAccountDialog(c *ui.Context) {
	r := a.rr
	if a.mode != modeRenren || r == nil || !r.accountOpen {
		return
	}
	acc := r.account
	ui.DialogBase(c.Key("rr-acc"), &r.accountOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(332).Padding(20, 22).Gap(14).Radius(16).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 18, 44, -10, pal.cardShadow).Label(tl("人人视频账号"))
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).FillWidth().AlignItems(ui.Stretch).Gap(14).Background(ui.Transparent).Children(func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				a.rrAvatar(c, r, acc.Avatar, acc.Nickname, 48)
				ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, tl(rrFirstNonEmpty(acc.Nickname, "人人视频用户"))).FontSize(15.5).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine()
					ui.Row(c).Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
						if acc.Level > 0 {
							ui.Row(c).Height(18).PaddingX(6).Radius(4).AlignItems(ui.Center).Background(pal.hover).Children(func() {
								ui.Text(c, fmt.Sprintf("LV%d", acc.Level)).FontSize(10.5).FontWeight(boldWeight(700)).TextColor(pal.text)
							})
						}
						if acc.IsVIP {
							vipTxt := "VIP 会员"
							if !acc.VIPEndAt.IsZero() {
								vipTxt = "VIP · 至 " + acc.VIPEndAt.Format("2006-01-02")
							}
							ui.Row(c).Height(18).PaddingX(6).Radius(4).AlignItems(ui.Center).Background(pal.accent.Alpha(0.16)).Children(func() {
								ui.Text(c, tl(vipTxt)).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
							})
						} else {
							ui.Row(c).Height(18).PaddingX(6).Radius(4).AlignItems(ui.Center).Background(pal.hover).Children(func() {
								ui.Text(c, tl("普通用户")).FontSize(10.5).FontWeight(500).TextColor(pal.muted).SingleLine()
							})
						}
					})
				})
				if iconButton(c.Key("rr-acc-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
					r.accountOpen = false
				}
			})

			if acc.ID != "" || acc.Mobile != "" {
				var meta []string
				if acc.ID != "" {
					meta = append(meta, "ID "+acc.ID)
				}
				if acc.Mobile != "" {
					meta = append(meta, acc.Mobile)
				}
				ui.Text(c, tl(strings.Join(meta, " · "))).FontSize(12).TextColor(pal.faint).SingleLine()
			}

			ui.Box(c).Height(1).Background(pal.hairline)

			// Quick links to watch history & favorites
			ui.Row(c.Key("rr-acc-links")).Gap(8).Children(func() {
				quickBtn := func(key string, icon *ui.SVG, label string) bool {
					b := ui.ButtonBase(c.Key(key)).Grow(1).Basis(0).Height(36).Radius(10).
						Center().Gap(6).FocusRing(false).Label(tl(label))
					b.Background(onOff(b.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder)
					b.Children(func() {
						ui.Icon(c, icon).Size(14, 14).TextColor(onOff(b.Hovered(), pal.accent, pal.text))
						ui.Text(c, tl(label)).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(onOff(b.Hovered(), pal.accent, pal.text)).SingleLine()
					})
					return b.Clicked()
				}
				if quickBtn("rr-acc-hist", iconHistory, "观看历史") {
					r.accountOpen = false
					a.rrOpenMineTab(0)
				}
				if quickBtn("rr-acc-fav", iconHeart, "我的收藏") {
					r.accountOpen = false
					a.rrOpenMineTab(1)
				}
			})

			ui.Row(c).Gap(10).Justify(ui.End).AlignItems(ui.Center).Children(func() {
				if ui.Button(c.Key("rr-acc-logout"), tl(onOff(r.logoutBusy, "退出中…", "退出登录"))).Disabled(r.logoutBusy).Clicked() {
					a.rrLogout()
				}
			})
		})
	})
}
