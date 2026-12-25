package app

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/xm"
)

const (
	xmQRPollInterval = 1500 * time.Millisecond
	xmWebLoginDomain = "ximalaya.com"
	xmWebLoginURL    = "https://passport.ximalaya.com/page/web/login"
)

var (
	xmWebViewAvailableFn = mygo.WebViewAvailable
	xmReadWebCookiesFn   = func() ([]mygo.Cookie, error) { return siteCookies(xmWebLoginDomain) }
	xmClearWebCookiesFn  = clearXimalayaWebCookies
)

type xmAuthTab uint8

const (
	xmAuthTabQR xmAuthTab = iota
	xmAuthTabWeb
	xmAuthTabCookie
)

type xmAuthState struct {
	open bool
	tab  xmAuthTab

	qrID           string
	qrBmp          *ui.Bitmap
	qrLoading      bool
	qrStatus       xm.QRStatus
	qrMsg          string
	qrErr          string
	qrGen          int
	qrCancel       context.CancelFunc
	qrPollInterval time.Duration

	webView   *mygo.WebView
	webStatus string
	webErr    string
	webBusy   bool
	webGen    int
	webCancel context.CancelFunc

	cookieInput string
	cookieBox   ui.Handle
	cookieBusy  bool
	cookieErr   string
	cookieGen   int
}

func clearXimalayaWebCookies() error {
	list, err := siteCookies(xmWebLoginDomain)
	if err != nil {
		return err
	}
	for _, ck := range list {
		if err := mygo.Cookies.Delete(ck); err != nil {
			return err
		}
	}
	return nil
}

func xmExtractWebAuthCookie(list []mygo.Cookie, now time.Time) (cookieStr, token string) {
	var rawTok, rawDev string
	for _, ck := range list {
		host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ck.Domain)), ".")
		if host != xmWebLoginDomain && !strings.HasSuffix(host, "."+xmWebLoginDomain) {
			continue
		}
		if !ck.Expires.IsZero() && !ck.Expires.After(now) {
			continue
		}
		name := strings.TrimSpace(ck.Name)
		if strings.Contains(name, "%") {
			if u, err := url.QueryUnescape(name); err == nil {
				name = u
			}
		}
		val := strings.TrimSpace(ck.Value)
		if val == "" {
			continue
		}
		switch name {
		case "1&_token", "_token":
			if _, tok, ok := xm.NormalizeToken(val); ok && rawTok == "" {
				rawTok = tok
			}
		case "1&_device":
			if rawDev == "" {
				rawDev = val
			}
		}
	}
	if rawTok == "" {
		return "", ""
	}
	if rawDev != "" {
		return fmt.Sprintf("1&_token=%s; 1&_device=%s", rawTok, rawDev), rawTok
	}
	return "1&_token=" + rawTok, rawTok
}

func (a *app) xmModalOpen() bool {
	if a.mode != modeXimalaya || a.xm == nil {
		return false
	}
	return a.xm.auth.open || a.xm.accountOpen
}

func (a *app) xmTopRight(c *ui.Context, nameW float32) {
	x := a.xm
	if x == nil {
		return
	}
	if x.signedIn {
		nick := xmFirstNonEmpty(x.session.Nickname, "已登录")
		btn := ui.ButtonBase(c.Key("xm-account")).Height(32).Padding(0, onOff(nameW > 0 || x.session.IsVIP, float32(11), 5), 0, 5).Gap(7).Radius(16).
			AlignItems(ui.Center).FocusRing(false).Label(rawStr(nick))
		on := x.accountOpen
		btn.Background(onOff(on || btn.Hovered(), pal.pillHoverBg, pal.pillBg)).
			Border(1, onOff(on || x.session.IsVIP, pal.accent.Alpha(0.55), pal.pillBorder)).Children(func() {
			a.xmAvatar(c, x, x.session.AvatarURL, nick, 22)
			if nameW > 0 {
				rawText(c, nick).FontSize(12.5).FontWeight(boldWeight(onOff(on, 600, 500))).TextColor(pal.text).SingleLine().MaxWidth(nameW)
			}
			if x.session.IsVIP {
				ui.Row(c).Height(16).PaddingX(5).Radius(4).AlignItems(ui.Center).Background(pal.accent.Alpha(0.16)).Children(func() {
					ui.Text(c, "VIP").FontSize(9.5).FontWeight(boldWeight(700)).TextColor(pal.accent).SingleLine()
				})
			}
		})
		if btn.Clicked() {
			x.accountOpen = !x.accountOpen
		}
		return
	}
	if x.svc != nil {
		btn := ui.ButtonBase(c.Key("xm-login")).Height(32).PaddingX(12).Gap(6).Radius(16).
			AlignItems(ui.Center).FocusRing(false).Label(tl("登录"))
		btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder).Children(func() {
			ui.Icon(c, iconUser).Size(14, 14).TextColor(pal.text)
			ui.Text(c, tl("登录")).FontSize(12.5).FontWeight(500).TextColor(pal.text)
		})
		if btn.Clicked() {
			a.xmOpenLogin()
		}
	}
}

func (a *app) xmOpenLogin() {
	x := a.ensureXM()
	if x == nil || x.svc == nil {
		return
	}
	x.accountOpen = false
	x.auth.open = true
	x.auth.cookieInput = ""
	x.auth.cookieErr = ""
	x.auth.tab = xmAuthTabQR
	a.xmCloseWebLogin()
	a.xmStartQR()
}

func (a *app) xmCloseLogin() {
	x := a.xm
	if x == nil {
		return
	}
	x.auth.open = false
	a.xmStopQR()
	a.xmCloseWebLogin()
	x.auth.cookieInput = ""
	x.auth.cookieErr = ""
	x.auth.cookieBusy = false
}

func (a *app) xmSwitchAuthTab(tab xmAuthTab) {
	x := a.xm
	if x == nil || x.auth.tab == tab {
		return
	}
	x.auth.tab = tab
	x.auth.cookieErr = ""
	switch tab {
	case xmAuthTabQR:
		a.xmCloseWebLogin()
		a.xmStartQR()
	case xmAuthTabWeb:
		a.xmStopQR()
		a.xmOpenWebLogin()
	case xmAuthTabCookie:
		a.xmStopQR()
		a.xmCloseWebLogin()
	}
}

func (a *app) xmStopQR() {
	if a.xm == nil {
		return
	}
	au := &a.xm.auth
	au.qrGen++
	if au.qrCancel != nil {
		au.qrCancel()
		au.qrCancel = nil
	}
	au.qrLoading = false
}

func (a *app) xmStartQR() {
	x := a.xm
	if x == nil || x.svc == nil {
		return
	}
	a.xmStopQR()
	au := &x.auth
	ctx, cancel := context.WithCancel(context.Background())
	au.qrCancel = cancel
	gen := au.qrGen
	au.qrLoading = true
	au.qrErr = ""
	au.qrID = ""
	au.qrBmp = nil
	au.qrStatus = xm.QRWaiting
	au.qrMsg = "正在生成登录二维码…"
	svc := x.svc

	go func() {
		gctx, gcancel := context.WithTimeout(ctx, xmRequestTimeout)
		qr, err := svc.QRStart(gctx)
		gcancel()
		var bmp *ui.Bitmap
		var decodeErr error
		if err == nil {
			bmp, decodeErr = ui.DecodeBitmap(qr.ImagePNG)
			if decodeErr != nil {
				err = decodeErr
			}
		}
		a.post(func() {
			if a.xm != x || au.qrGen != gen || !au.open || au.tab != xmAuthTabQR {
				return
			}
			au.qrLoading = false
			if err != nil {
				au.qrErr = err.Error()
				au.qrMsg = ""
				return
			}
			au.qrID = qr.ID
			au.qrBmp = bmp
			au.qrStatus = xm.QRWaiting
			au.qrMsg = "请使用喜马拉雅 App 扫码登录"
		})
		if err != nil {
			return
		}

		interval := au.qrPollInterval
		if interval <= 0 {
			interval = xmQRPollInterval
		}
		tk := time.NewTicker(interval)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			pctx, pcancel := context.WithTimeout(ctx, 12*time.Second)
			res, perr := svc.QRPoll(pctx, qr.ID)
			pcancel()
			if ctx.Err() != nil {
				return
			}
			if perr != nil {
				continue
			}
			done := res.Status == xm.QRExpired || res.Status == xm.QROK
			a.post(func() {
				if a.xm != x || au.qrGen != gen || !au.open || au.tab != xmAuthTabQR {
					return
				}
				au.qrStatus = res.Status
				if strings.TrimSpace(res.Message) != "" {
					au.qrMsg = res.Message
				}
				if res.Status == xm.QROK {
					a.xmOnLoginSuccess(res.Session)
				}
			})
			if done {
				return
			}
		}
	}()
}

func (a *app) xmCloseWebLogin() {
	if a.xm == nil {
		return
	}
	au := &a.xm.auth
	au.webGen++
	if au.webCancel != nil {
		au.webCancel()
		au.webCancel = nil
	}
	if au.webView != nil {
		au.webView.Destroy()
		au.webView = nil
	}
	au.webBusy = false
	au.webStatus = ""
	au.webErr = ""
}

func (a *app) xmOpenWebLogin() {
	x := a.xm
	if x == nil || x.svc == nil {
		return
	}
	a.xmCloseWebLogin()
	au := &x.auth
	if !xmWebViewAvailableFn() {
		au.webStatus = "当前环境不支持内置网页登录，请使用扫码或 Cookie 导入"
		return
	}
	if a.win == nil {
		au.webStatus = "需要桌面窗口才能打开内置网页视图"
		return
	}

	au.webStatus = "正在打开喜马拉雅网页登录…"
	v, err := newWebView(a.win, mygo.WebViewOptions{
		URL:             "about:blank",
		Page:            mygo.PageOptions{UserAgentSuffix: safariUA},
		BackgroundColor: onOff(pal.dark, "#1b1c23", "#ffffff"),
	})
	if err != nil {
		au.webStatus = "打开网页登录视图失败"
		au.webErr = err.Error()
		return
	}
	au.webView = v
	p := v.Page()
	p.SetAudioMuted(true)

	ctx, cancel := context.WithCancel(context.Background())
	au.webCancel = cancel
	gen := au.webGen
	live := func() bool {
		return ctx.Err() == nil && a.xm == x && au.webGen == gen && au.open && au.tab == xmAuthTabWeb
	}
	post := func(fn func()) {
		a.post(func() {
			if live() {
				fn()
			}
		})
	}
	p.OnDidFailLoad(func(e *mygo.LoadError) {
		if e == nil || e.URL == "about:blank" {
			return
		}
		desc := e.Description
		post(func() {
			au.webStatus = "网页登录加载失败"
			au.webErr = desc
		})
	})

	svc := x.svc
	readCookies, clearCookies := xmReadWebCookiesFn, xmClearWebCookiesFn
	go func() {
		var initialTok string
		if err := clearCookies(); err != nil {
			if list, rerr := readCookies(); rerr == nil {
				_, initialTok = xmExtractWebAuthCookie(list, time.Now())
			}
		}
		ready := make(chan struct{})
		post(func() {
			au.webStatus = "请在下方页面登录喜马拉雅，成功后将自动识别 1&_token"
			_ = p.LoadURL(xmWebLoginURL)
			close(ready)
		})
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}

		tk := time.NewTicker(1500 * time.Millisecond)
		defer tk.Stop()
		var lastFailedTok string
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			list, err := readCookies()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				continue
			}
			cookieStr, tok := xmExtractWebAuthCookie(list, time.Now())
			if tok == "" || tok == initialTok || tok == lastFailedTok {
				continue
			}
			post(func() {
				au.webBusy = true
				au.webStatus = "检测到登录凭证，正在验证账号…"
				au.webErr = ""
			})
			ictx, icancel := context.WithTimeout(ctx, xmRequestTimeout)
			sess, ierr := svc.ImportCookie(ictx, cookieStr)
			icancel()
			if ctx.Err() != nil {
				return
			}
			if ierr == nil {
				post(func() {
					au.webBusy = false
					a.xmOnLoginSuccess(sess)
				})
				return
			}
			lastFailedTok = tok
			errStr := ierr.Error()
			post(func() {
				au.webBusy = false
				au.webStatus = "登录凭证校验失败，请重新登录"
				au.webErr = errStr
			})
		}
	}()
}

func (a *app) xmImportWebViewCookiesNow() {
	x := a.xm
	if x == nil || x.svc == nil || x.auth.webBusy {
		return
	}
	au := &x.auth
	au.webBusy = true
	au.webErr = ""
	au.webStatus = "正在读取网页 Cookie…"
	gen := au.webGen
	svc := x.svc
	readCookies := xmReadWebCookiesFn
	go func() {
		list, err := readCookies()
		if err != nil {
			errStr := err.Error()
			a.post(func() {
				if a.xm != x || au.webGen != gen {
					return
				}
				au.webBusy = false
				au.webStatus = "读取网页 Cookie 失败"
				au.webErr = errStr
			})
			return
		}
		cookieStr, tok := xmExtractWebAuthCookie(list, time.Now())
		if tok == "" {
			a.post(func() {
				if a.xm != x || au.webGen != gen {
					return
				}
				au.webBusy = false
				au.webStatus = "尚未检测到 1&_token，请先在网页中完成登录"
			})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), xmRequestTimeout)
		sess, ierr := svc.ImportCookie(ctx, cookieStr)
		cancel()
		a.post(func() {
			if a.xm != x || au.webGen != gen {
				return
			}
			au.webBusy = false
			if ierr != nil {
				au.webStatus = "导入网页凭证失败"
				au.webErr = ierr.Error()
				return
			}
			a.xmOnLoginSuccess(sess)
		})
	}()
}

func (a *app) xmSubmitCookieImport() {
	x := a.ensureXM()
	if x == nil || x.svc == nil || x.auth.cookieBusy {
		return
	}
	au := &x.auth
	raw := strings.TrimSpace(au.cookieInput)
	if raw == "" {
		au.cookieErr = "请先粘贴 1&_token 或完整的喜马拉雅 Cookie"
		return
	}
	au.cookieBusy = true
	au.cookieErr = ""
	au.cookieGen++
	gen := au.cookieGen
	svc := x.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), xmRequestTimeout)
		sess, err := svc.ImportCookie(ctx, raw)
		cancel()
		a.post(func() {
			if a.xm != x || au.cookieGen != gen {
				return
			}
			au.cookieBusy = false
			if err != nil {
				au.cookieErr = err.Error()
				return
			}
			au.cookieInput = ""
			a.xmOnLoginSuccess(sess)
		})
	}()
}

func (a *app) xmOnLoginSuccess(sess xm.Session) {
	x := a.xm
	if x == nil {
		return
	}
	x.signedIn = true
	x.session = sess
	a.xmCloseLogin()
	nick := xmFirstNonEmpty(sess.Nickname, sess.UID, "喜马拉雅账号")
	a.toast = "已登录喜马拉雅：" + nick

	x.subsLoaded = false
	x.histLoaded = false
	if len(x.stack) == 0 && x.root == xmRootSub {
		a.xmEnsureSubLoaded(true)
	}
	if top := x.top(); top != nil && top.kind == xmPageDetail && top.detail != nil {
		a.xmLoadAlbumDetail(top.detail)
		a.xmLoadAlbumTracks(top.detail, top.detail.page, true)
	}
	if x.player.active && x.player.errMsg != "" && x.player.track.ID != "" {
		a.xmOpenTrackStream(x.player.album, x.player.track, x.player.resume, false)
	}
}

func (a *app) xmLogout() {
	x := a.xm
	if x == nil || x.svc == nil || x.logoutBusy {
		return
	}
	x.logoutBusy = true
	svc := x.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), xmRequestTimeout)
		_ = svc.Logout(ctx)
		cancel()
		a.post(func() {
			if a.xm != x {
				return
			}
			x.logoutBusy = false
			x.signedIn = false
			x.session = svc.CurrentSession()
			x.accountOpen = false
			x.subsLoaded = false
			x.histLoaded = false
			if len(x.stack) == 0 && x.root == xmRootSub {
				a.xmEnsureSubLoaded(true)
			}
			if a.win != nil && xmWebViewAvailableFn() {
				clearFn := xmClearWebCookiesFn
				go func() { _ = clearFn() }()
			}
			a.toast = "已退出喜马拉雅账号"
		})
	}()
}

func (a *app) xmDialogs(c *ui.Context) {
	a.xmLoginDialog(c)
	a.xmAccountDialog(c)
}

func (a *app) xmLoginDialog(c *ui.Context) {
	x := a.xm
	if a.mode != modeXimalaya || x == nil || !x.auth.open {
		return
	}
	au := &x.auth
	_, winH := c.Size()
	isWeb := au.tab == xmAuthTabWeb
	panelW := onOff[float32](isWeb, 540, 396)

	dlg := ui.DialogBase(c.Key("xm-login-dlg"), &au.open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.56))
		panel.Width(panelW).Padding(20, 22).Gap(14).Radius(18).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 20, 48, -12, pal.cardShadow).Label(tl("登录喜马拉雅"))
		if isWeb {
			panel.Height(min(600, max(440, winH-56)))
		}

		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Children(func() {
				if ximalayaLogo != nil {
					ui.Image(c, ximalayaLogo).Size(22, 22).Radius(6).Fit(ui.Cover)
				}
				ui.Text(c, tl("登录喜马拉雅")).FontSize(15.5).FontWeight(boldWeight(700)).TextColor(pal.strong)
			})
			if iconButton(c.Key("xm-login-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				a.xmCloseLogin()
			}
		})

		ui.Row(c.Key("xm-auth-tabs")).Padding(3).Gap(3).Radius(10).
			Background(onOff(pal.dark, ui.RGBA(0, 0, 0, 0.28), ui.RGBA(17, 20, 30, 0.06))).
			Border(1, pal.hairline).Children(func() {
			for _, tb := range []struct {
				id    xmAuthTab
				key   string
				label string
			}{
				{xmAuthTabQR, "qr", "扫码登录"},
				{xmAuthTabWeb, "web", "网页登录"},
				{xmAuthTabCookie, "cookie", "Cookie 导入"},
			} {
				tabID := tb.id
				on := au.tab == tabID
				b := ui.ButtonBase(c.Key("xm-auth-tab:" + tb.key)).Height(28).Radius(7).Grow(1).Center().
					FocusRing(false).AccessSelected(on).Label(tl(tb.label))
				switch {
				case on:
					b.Background(onOff(pal.dark, ui.Hex("#2c2e38"), ui.Hex("#ffffff")))
				case b.Hovered():
					b.Background(pal.hover)
				}
				b.Children(func() {
					ui.Text(c, tl(tb.label)).FontSize(12.5).FontWeight(boldWeight(onOff(on, 600, 500))).
						TextColor(onOff(on, pal.strong, pal.muted)).SingleLine()
				})
				if b.Clicked() {
					a.xmSwitchAuthTab(tabID)
				}
			}
		})

		switch au.tab {
		case xmAuthTabQR:
			a.xmLoginQRBody(c, au)
		case xmAuthTabWeb:
			a.xmLoginWebBody(c, au)
		case xmAuthTabCookie:
			a.xmLoginCookieBody(c, au)
		}
	})
	if dlg.Dismissed() {
		a.xmCloseLogin()
	}
}

func (a *app) xmLoginQRBody(c *ui.Context, au *xmAuthState) {
	ui.Column(c.Key("xm-qr-body")).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, tl("登录后同步云端订阅、收听进度，并解锁已购及 VIP 会员高音质音频")).
			FontSize(12).TextColor(pal.muted).TextAlign(ui.Center)

		ui.Box(c.Key("xm-qr-frame")).Size(216, 216).Padding(12).Radius(14).
			Background(white).Border(1, pal.hairline).Center().Children(func() {
			switch {
			case au.qrLoading:
				ui.Text(c, tl("正在生成二维码…")).FontSize(12.5).TextColor(ui.Hex("#555a66"))
			case au.qrErr != "":
				ui.Column(c).Gap(8).AlignItems(ui.Center).Children(func() {
					rawText(c, au.qrErr).FontSize(12).TextColor(ximalayaAccent).TextAlign(ui.Center).MaxLines(3)
					if ui.Button(c.Key("xm-qr-retry"), tl("重新获取")).Clicked() {
						a.xmStartQR()
					}
				})
			case au.qrBmp != nil:
				ui.Image(c, au.qrBmp).Size(192, 192).Fit(ui.Contain)
				if au.qrStatus == xm.QRExpired {
					ui.Column(c.Key("xm-qr-expired")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
						Background(ui.RGBA(0, 0, 0, 0.74)).Center().Gap(10).Children(func() {
						ui.Text(c, tl("二维码已过期")).FontSize(13).FontWeight(boldWeight(600)).TextColor(white)
						if ui.Button(c.Key("xm-qr-refresh"), tl("点击刷新")).Clicked() {
							a.xmStartQR()
						}
					})
				}
			default:
				ui.Text(c, tl("二维码准备中…")).FontSize(12.5).TextColor(ui.Hex("#555a66"))
			}
		})

		if au.qrMsg != "" {
			col := onOff(au.qrStatus == xm.QRExpired, ui.Hex("#ff9f43"), pal.muted)
			rawText(c, tl(au.qrMsg)).FontSize(12.5).TextColor(col).TextAlign(ui.Center)
		}

		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("xm-qr-reload"), tl("刷新二维码")).Disabled(au.qrLoading).Clicked() {
				a.xmStartQR()
			}
			if ui.Button(c.Key("xm-qr-cancel"), tl("取消")).Clicked() {
				a.xmCloseLogin()
			}
		})
	})
}

func (a *app) xmLoginWebBody(c *ui.Context, au *xmAuthState) {
	ui.Column(c.Key("xm-web-body")).Grow(1).MinHeight(0).Gap(10).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if au.webStatus != "" {
				ui.Text(c, tl(au.webStatus)).FontSize(12).TextColor(pal.muted).Grow(1).Shrink(1).MinWidth(0).MaxLines(2)
			} else {
				ui.Spacer(c)
			}
			if ui.Button(c.Key("xm-web-import"), tl(onOff(au.webBusy, "验证中…", "已完成登录，导入凭证"))).
				Disabled(au.webBusy || au.webView == nil).Clicked() {
				a.xmImportWebViewCookiesNow()
			}
		})
		if au.webErr != "" {
			rawText(c, au.webErr).FontSize(11.5).TextColor(pal.accent).MaxLines(2)
		}
		if au.webView != nil {
			ui.WebView(c.Key("xm-web-login-view"), au.webView).FillWidth().Grow(1)
		} else {
			ui.Column(c).FillWidth().Grow(1).Center().Padding(24).Radius(12).Background(pal.hover).Children(func() {
				ui.Text(c, tl(xmFirstNonEmpty(au.webStatus, "正在准备喜马拉雅网页登录…"))).
					FontSize(13).TextColor(pal.muted).TextAlign(ui.Center)
			})
		}
	})
}

func (a *app) xmLoginCookieBody(c *ui.Context, au *xmAuthState) {
	ui.Column(c.Key("xm-cookie-body")).Gap(12).Children(func() {
		ui.Text(c, tl("支持粘贴 1&_token=<uid>&<secret>、浏览器完整 Cookie 请求头或 JSON 导出内容")).
			FontSize(12).LineHeight(1.45).TextColor(pal.muted)

		focused := c.Focused(au.cookieBox)
		ui.Row(c.Key("xm-cookie-wrap")).Height(38).PaddingX(12).Radius(10).AlignItems(ui.Center).
			Background(onOff(focused, pal.searchFocus, pal.searchTint)).
			Border(1, onOff(focused, pal.focusBorder, pal.searchBorder)).Children(func() {
			in := ui.TextInputBase(c.Key("xm-cookie-input"), &au.cookieInput).Bind(&au.cookieBox).Grow(1).
				Placeholder(tl("1&_token=... 或完整 Cookie 字符串")).FontSize(13).Label(tl("喜马拉雅 Cookie 输入框"))
			if in.Submitted() && !in.Composing() {
				a.xmSubmitCookieImport()
			}
		})

		if au.cookieErr != "" {
			rawText(c, tl(au.cookieErr)).FontSize(12).TextColor(pal.accent).MaxLines(3)
		}

		ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			paste := ui.Button(c.Key("xm-cookie-paste"), tl("从剪贴板粘贴")).Disabled(au.cookieBusy)
			a.pasteButton(paste, mygo.Clipboard.ReadText, func(clip string) {
				au.cookieInput = strings.TrimSpace(clip)
				au.cookieErr = ""
			})
			if ui.Button(c.Key("xm-cookie-submit"), tl(onOff(au.cookieBusy, "导入中…", "导入并登录"))).
				Disabled(au.cookieBusy).Clicked() {
				a.xmSubmitCookieImport()
			}
		})
	})
}

func (a *app) xmAccountDialog(c *ui.Context) {
	x := a.xm
	if a.mode != modeXimalaya || x == nil || !x.accountOpen {
		return
	}
	sess := x.session
	nick := xmFirstNonEmpty(sess.Nickname, "喜马拉雅用户")
	ui.DialogBase(c.Key("xm-acc-dlg"), &x.accountOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(328).Padding(20, 22).Gap(14).Radius(16).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 18, 44, -10, pal.cardShadow).Label(tl("喜马拉雅账号"))

		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			a.xmAvatar(c, x, sess.AvatarURL, nick, 48)
			ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				rawText(c, nick).FontSize(15.5).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine()
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					if sess.IsVIP {
						ui.Row(c).Height(19).PaddingX(7).Radius(5).AlignItems(ui.Center).Background(pal.accent.Alpha(0.16)).Children(func() {
							ui.Text(c, tl("VIP 会员")).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
						})
					} else {
						ui.Text(c, tl("普通账号")).FontSize(11.5).TextColor(pal.muted).SingleLine()
					}
				})
			})
			if iconButton(c.Key("xm-acc-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				x.accountOpen = false
			}
		})

		ui.Box(c).Height(1).Background(pal.hairline)

		if sess.UID != "" {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("UID %s", sess.UID)).FontSize(12).TextColor(pal.faint)
			})
		}

		ui.Row(c).Gap(10).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("xm-acc-logout"), tl(onOff(x.logoutBusy, "退出中…", "退出登录"))).Disabled(x.logoutBusy).Clicked() {
				a.xmLogout()
			}
		})
	})
}
