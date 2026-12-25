package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"

	"douyin/internal/plugin"
)

type pluginWebSign struct {
	gen       int
	cancel    context.CancelFunc
	view      *mygo.WebView
	session   *mygo.Session
	ephem     bool
	busy      bool
	failed    bool
	status    string
	err       string
	checkMu   *sync.Mutex
	completed *atomic.Bool
}

var (
	pluginWebSignAvailableFn   = mygo.WebViewAvailable
	pluginWebSignReadCookiesFn = func(s *mygo.Session, domain string) ([]mygo.Cookie, error) { return overseasCookies(s, domain) }
	pluginWebSignOpenBrowserFn = openExternalBrowser
	pluginWebSignPollInterval  = 750 * time.Millisecond
	pluginWebSignHeadlessPoll  = false
)

func webSignETLD1(rawHost string) (string, bool) {
	host := strings.ToLower(strings.TrimSpace(rawHost))
	if host == "" || net.ParseIP(host) != nil {
		return "", false
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil || ascii != host {
		return "", false
	}
	etld1, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil || etld1 == "" {
		return "", false
	}
	last := host[strings.LastIndexByte(host, '.')+1:]
	if last == "local" || last == "localhost" || last == "" || (last[0] >= '0' && last[0] <= '9') {
		return "", false
	}
	return etld1, true
}

func pluginWebSignSpec(m plugin.Manifest) (loginURL, domain string, ok bool) {
	if !m.HasCapability(plugin.CapCookieAuth) || m.HasCapability(plugin.CapWebLogin) || m.HasCapability(plugin.CapQRLogin) {
		return "", "", false
	}
	rawBase := strings.TrimSpace(m.Network.BaseURL)
	rawLogin := m.EffectiveLoginURL()
	if rawBase == "" || rawLogin == "" || strings.Contains(rawBase, `\`) || strings.Contains(rawLogin, `\`) {
		return "", "", false
	}
	baseU, err := url.Parse(rawBase)
	if err != nil || baseU.Scheme != "https" || baseU.User != nil || baseU.Opaque != "" || baseU.Host != baseU.Hostname() {
		return "", "", false
	}
	loginU, err := url.Parse(rawLogin)
	if err != nil || loginU.Scheme != "https" || loginU.User != nil || loginU.Opaque != "" || loginU.Host != loginU.Hostname() {
		return "", "", false
	}
	lowPath := strings.ToLower(loginU.Path)
	if strings.HasPrefix(lowPath, "/api/") || lowPath == "/api" {
		return "", "", false
	}
	baseDomain, ok := webSignETLD1(baseU.Hostname())
	if !ok {
		return "", "", false
	}
	loginDomain, ok := webSignETLD1(loginU.Hostname())
	if !ok || loginDomain != baseDomain {
		return "", "", false
	}
	return rawLogin, baseDomain, true
}

func pluginWebSignCapable(p *pluginApp) bool {
	if p == nil || p.inst == nil || !p.manifest.WebSignEnabled() {
		return false
	}
	_, _, ok := pluginWebSignSpec(p.manifest)
	return ok
}

func allowPluginWebSignPopup(rawURL, domain string) bool {
	return allowPluginWebSignPopupForManifest(plugin.Manifest{}, rawURL, domain)
}

func allowPluginWebSignPopupForManifest(m plugin.Manifest, rawURL, domain string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.EqualFold(trimmed, "about:blank") {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	domain = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain != "" && (host == domain || strings.HasSuffix(host, "."+domain)) {
		return true
	}
	for _, suffix := range m.ExtraPopupHosts() {
		if suffix == "" {
			continue
		}
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func isVolatileWebSignCookie(name string) bool {
	return (plugin.Manifest{}).IsVolatileAuthCookie(name)
}

func pluginWebSignCookieHeader(list []mygo.Cookie, now time.Time) (header, fp string) {
	return pluginWebSignCookieHeaderForManifest(plugin.Manifest{}, list, now)
}

func pluginWebSignCookieHeaderForManifest(m plugin.Manifest, list []mygo.Cookie, now time.Time) (header, fp string) {
	if len(list) == 0 {
		return "", ""
	}
	byName := make(map[string]string, len(list))
	for _, ck := range list {
		name := strings.TrimSpace(ck.Name)
		if name == "" || ck.Value == "" {
			continue
		}
		if !ck.Expires.IsZero() && !now.Before(ck.Expires) {
			continue
		}
		byName[name] = ck.Value
	}
	if len(byName) == 0 {
		return "", ""
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		names = append(names, name)
	}
	slices.Sort(names)
	parts := make([]string, 0, len(names))
	fpParts := make([]string, 0, len(names))
	for _, name := range names {
		pair := name + "=" + byName[name]
		parts = append(parts, pair)
		if !m.IsVolatileAuthCookie(name) {
			fpParts = append(fpParts, pair)
		}
	}
	header = strings.Join(parts, "; ")
	if len(fpParts) == 0 {
		return header, ""
	}
	sum := sha256.Sum256([]byte(strings.Join(fpParts, "; ")))
	return header, hex.EncodeToString(sum[:])
}

func (a *app) pluginStopWebSign(p *pluginApp) {
	if p == nil {
		return
	}
	if p.webSign.cancel != nil {
		p.webSign.cancel()
	}
	if p.webSign.view != nil {
		p.webSign.view.Destroy()
	}
	p.webSign = pluginWebSign{gen: p.webSign.gen + 1}
}

func (a *app) pluginStartWebSign(p *pluginApp) {
	if p == nil || p.inst == nil {
		return
	}
	loginURL, domain, ok := pluginWebSignSpec(p.manifest)
	if !ok {
		return
	}
	a.pluginStopWebSign(p)
	if !pluginWebSignAvailableFn() && !pluginWebSignHeadlessPoll {
		p.webSign.status = "当前环境不支持内置网页登录，请切换至导入 Cookie 或在浏览器登录"
		return
	}
	if a.win == nil && !pluginWebSignHeadlessPoll {
		p.webSign.status = "需要桌面窗口才能打开内置网页登录，请切换至导入 Cookie"
		return
	}

	gen := p.webSign.gen
	if a.win == nil {
		a.pluginCreateWebSign(p, loginURL, domain, gen)
		return
	}
	p.webSign.status = "正在准备网页登录…"
	a.post(func() {
		if !a.quitting && a.pluginAlive(p) && p.webSign.gen == gen && p.authOpen && !p.authByCookie {
			a.pluginCreateWebSign(p, loginURL, domain, gen)
		}
	})
}

func (a *app) pluginCreateWebSign(p *pluginApp, loginURL, domain string, gen int) {
	var (
		v        *mygo.WebView
		webSess  *mygo.Session
		ephem    bool
		pageOpts mygo.PageOptions
	)
	if a.win != nil {
		if !strings.EqualFold(strings.TrimSpace(p.manifest.Network.ProxyPolicy), "direct") && a.hostApp().overseas.upstream != nil {
			pageOpts, _ = a.hostApp().overseas.pageOptions()
		}
		if pageOpts.Session == nil {
			webSess = mygo.NewEphemeralSession()
			pageOpts.Session = webSess
			ephem = true
		} else {
			webSess = pageOpts.Session
		}
		if runtime.GOOS == "darwin" {
			pageOpts.UserAgentSuffix = safariUA
		}
		pageOpts = pluginUserAgentPageOptions(pageOpts, p.manifest.Network.UserAgent)
		var err error
		v, err = newWebView(a.win, mygo.WebViewOptions{
			URL:             "about:blank",
			Page:            pageOpts,
			BackgroundColor: onOff(pal.dark, "#1b1c23", "#ffffff"),
		})
		if a.quitting || !p.authOpen || p.webSign.gen != gen || !a.pluginAlive(p) {
			if v != nil {
				v.Destroy()
			}
			return
		}
		if err != nil {
			p.webSign.status = "打开内置网页登录失败，请切换至导入 Cookie 或在浏览器登录"
			p.webSign.err = err.Error()
			return
		}
		v.Page().SetAudioMuted(true)
	}

	ctx, cancel := context.WithCancel(context.Background())
	checkMu := &sync.Mutex{}
	completed := &atomic.Bool{}
	p.webSign.cancel = cancel
	p.webSign.view = v
	p.webSign.session = webSess
	p.webSign.ephem = ephem
	p.webSign.checkMu = checkMu
	p.webSign.completed = completed
	p.webSign.status = "正在准备网页登录…"
	live := func() bool {
		return ctx.Err() == nil && a.pluginAlive(p) && p.webSign.gen == gen && p.authOpen && !p.authByCookie
	}
	post := func(fn func()) {
		a.post(func() {
			if live() {
				fn()
			}
		})
	}

	manifest := p.manifest
	if v != nil {
		popupOpts := pageOpts
		v.Page().SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
			if !live() || !allowPluginWebSignPopupForManifest(manifest, req.URL, domain) {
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
				Title:  tl("网页登录"),
				Width:  pw,
				Height: ph,
				Page:   popupOpts,
			}
		})
		v.Page().OnDidFailLoad(func(e *mygo.LoadError) {
			if e == nil || e.URL == "about:blank" || e.Code == -999 {
				return
			}
			desc := e.Description
			post(func() {
				if !p.webSign.busy {
					p.webSign.failed = true
					p.webSign.status = "网页登录加载失败，请检查网络代理后重试，或切换至导入 Cookie"
					p.webSign.err = desc
				}
			})
		})
	}

	inst := p.inst
	readCookies := pluginWebSignReadCookiesFn
	pollInterval := pluginWebSignPollInterval
	if pollInterval <= 0 {
		pollInterval = 750 * time.Millisecond
	}

	go func() {
		if !ephem && webSess != nil {
			_ = clearWebCookies(webSess, domain)
		}
		var initialFP string
		if list, err := readCookies(webSess, domain); err == nil {
			_, initialFP = pluginWebSignCookieHeaderForManifest(manifest, list, time.Now())
		}
		if ctx.Err() != nil {
			return
		}
		ready := make(chan struct{})
		a.post(func() {
			defer close(ready)
			if !live() {
				return
			}
			p.webSign.failed = false
			p.webSign.err = ""
			p.webSign.status = "请在下方页面完成登录（支持密码、双重验证与第三方登录），成功后自动同步"
			if v != nil {
				_ = v.Page().LoadURL(loginURL)
			}
		})
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}

		tk := time.NewTicker(pollInterval)
		defer tk.Stop()
		var lastFailedFP string
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
			}
			if completed.Load() {
				return
			}
			list, err := readCookies(webSess, domain)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				continue
			}
			cookieStr, fp := pluginWebSignCookieHeaderForManifest(manifest, list, time.Now())
			if cookieStr == "" || fp == "" || fp == initialFP || fp == lastFailedFP {
				continue
			}

			checkMu.Lock()
			if completed.Load() || ctx.Err() != nil {
				checkMu.Unlock()
				return
			}
			if err := inst.ImportCookie(cookieStr); err != nil {
				checkMu.Unlock()
				lastFailedFP = fp
				continue
			}
			post(func() {
				p.webSign.busy = true
				p.webSign.status = "检测到登录凭证，正在验证账号…"
				p.webSign.err = ""
			})
			actx, acancel := context.WithTimeout(ctx, 10*time.Second)
			info, aerr := inst.AuthStatus(actx)
			acancel()
			if ctx.Err() != nil {
				checkMu.Unlock()
				return
			}
			if aerr == nil && info.SignedIn && !info.IsGuest {
				completed.Store(true)
				checkMu.Unlock()
				post(func() {
					a.pluginCompleteWebSign(p, info)
				})
				return
			}
			_ = inst.Logout(context.Background())
			checkMu.Unlock()
			lastFailedFP = fp
			post(func() {
				p.webSign.busy = false
				p.webSign.status = "登录状态尚未就绪，请继续在页面内完成验证"
			})
		}
	}()
}

func (a *app) pluginImportWebSignNow(p *pluginApp) {
	if p == nil || p.inst == nil || p.webSign.busy {
		return
	}
	_, domain, ok := pluginWebSignSpec(p.manifest)
	if !ok {
		return
	}
	p.webSign.busy = true
	p.webSign.err = ""
	p.webSign.status = "正在验证登录…"
	manifest := p.manifest
	inst := p.inst
	webSess := p.webSign.session
	gen := p.webSign.gen
	checkMu := p.webSign.checkMu
	completed := p.webSign.completed
	readCookies := pluginWebSignReadCookiesFn

	go func() {
		list, err := readCookies(webSess, domain)
		var cookieStr string
		if err == nil {
			cookieStr, _ = pluginWebSignCookieHeaderForManifest(manifest, list, time.Now())
		}
		var info plugin.AuthInfo
		var okAuth bool
		if cookieStr != "" {
			if checkMu != nil {
				checkMu.Lock()
			}
			if completed == nil || !completed.Load() {
				if ierr := inst.ImportCookie(cookieStr); ierr == nil {
					actx, acancel := context.WithTimeout(context.Background(), 10*time.Second)
					got, aerr := inst.AuthStatus(actx)
					acancel()
					if aerr == nil && got.SignedIn && !got.IsGuest {
						info = got
						okAuth = true
						if completed != nil {
							completed.Store(true)
						}
					} else {
						_ = inst.Logout(context.Background())
					}
				}
			}
			if checkMu != nil {
				checkMu.Unlock()
			}
		}
		a.post(func() {
			if !a.pluginAlive(p) || p.webSign.gen != gen || !p.authOpen || p.authByCookie {
				return
			}
			if okAuth {
				a.pluginCompleteWebSign(p, info)
				return
			}
			p.webSign.busy = false
			p.webSign.status = "尚未检测到登录态，请先在下方页面完成登录"
		})
	}()
}

func (a *app) pluginCompleteWebSign(p *pluginApp, info plugin.AuthInfo) {
	if p == nil {
		return
	}
	a.pluginStopWebSign(p)
	p.authOpen = false
	p.authChecked = true
	p.authTurned()
	p.authInfo = info
	p.authErr = ""
	account := pluginFirstNonEmpty(info.Nickname, info.UserID)
	label := p.displayLabel()
	if account != "" {
		a.toast = "已登录" + label + "：" + account
	} else {
		a.toast = "已登录" + label
	}
	pluginResetWaterfallForAuth(p)
	a.pluginEnsureLoadedFor(p)
	if !pluginIsWaterfall(p) {
		a.pluginLoadHomeFor(p, false)
	}
	a.pluginReopenFailedBook(p)
}

func (a *app) pluginSetWebSignByCookie(p *pluginApp, byCookie bool) {
	if p == nil {
		return
	}
	p.authByCookie = byCookie
	p.authErr = ""
	if byCookie {
		a.pluginStopWebSign(p)
	} else {
		a.pluginStartWebSign(p)
	}
}

func (a *app) pluginWebSignDialog(c *ui.Context, p *pluginApp) {
	prefix := "pl-" + p.id
	title := "登录" + p.displayLabel()
	var panelW, panelH, topPad float32
	switch {
	case p.authInfo.SignedIn:
		panelW, _, topPad = dialogSafeSize(c, 380, 260, 32, 48)
	case p.authByCookie:
		panelW, _, topPad = dialogSafeSize(c, 520, 420, 32, 48)
	default:
		panelW, panelH, topPad = dialogSafeSize(c, 960, 720, 20, 24)
	}

	ui.DialogBase(c.Key(prefix+"-websign-dialog"), &p.authOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.5))
		if topPad > 0 {
			back.Padding(topPad, 0, 16, 0)
		}
		panel.Width(panelW).Padding(20, 22, 24, 22).Gap(14).Radius(16).Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 24, 64, -12, pal.cardShadow).Label(tl(title))
		if !p.authInfo.SignedIn && !p.authByCookie && panelH > 0 {
			panel.Height(panelH)
		}
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			ui.Text(c, tl(title)).FontSize(16).FontWeight(boldWeight(700)).TextColor(pal.strong).Grow(1)
			if iconButton(c.Key(prefix+"-websign-close"), iconClose, 15, pal.muted, "关闭").Clicked() {
				p.authOpen = false
			}
		})
		if p.authInfo.SignedIn {
			ui.Column(c).Gap(12).AlignItems(ui.Center).Padding(12, 0).Children(func() {
				name := pluginFirstNonEmpty(p.authInfo.Nickname, p.authInfo.UserID)
				ui.Text(c, tl("已登录")).FontSize(13).TextColor(pal.muted)
				if name != "" {
					rawText(c, name).FontSize(16).FontWeight(boldWeight(700)).TextColor(pal.strong)
				}
				if ui.Button(c.Key(prefix+"-websign-logout"), tl("退出登录")).Disabled(p.logoutBusy).Clicked() {
					a.pluginLogoutFor(p)
				}
			})
			return
		}
		ui.Row(c).Justify(ui.Center).Children(func() {
			segmented(c, prefix+"-websign-way", "登录方式", onOff(p.authByCookie, "导入 Cookie", "网页登录"), []string{"网页登录", "导入 Cookie"}, func(v string) {
				a.pluginSetWebSignByCookie(p, v == "导入 Cookie")
			})
		})
		if p.authByCookie {
			dlgTheme := *c.Theme()
			dlgTheme.Background = pal.popover
			ui.Themed(c, &dlgTheme).FillWidth().Background(ui.Transparent).Children(func() {
				ui.Column(c).Gap(12).Children(func() {
					ui.Text(c, tl("在电脑浏览器登录"+p.displayLabel()+"网页版，按 F12 打开开发者工具「网络」，右键任一请求选「复制为 cURL」，或复制请求头里的 Cookie，粘贴到下面：")).
						FontSize(12).LineHeight(1.45).TextColor(pal.muted)
					a.pluginCookieFields(c, p, prefix, nil)
				})
			})
			return
		}

		loginURL, _, _ := pluginWebSignSpec(p.manifest)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			status := p.webSign.status
			if status == "" {
				status = "请在下方页面完成登录（支持密码、双重验证与第三方登录），成功后自动同步"
			}
			ui.Text(c, tl(status)).FontSize(12.5).TextColor(pal.muted).Grow(1).MaxLines(2)
			if p.webSign.view != nil {
				if ui.Button(c.Key(prefix+"-websign-refresh"), tl("刷新")).Disabled(p.webSign.busy).Clicked() {
					p.webSign.err = ""
					if p.webSign.failed {
						p.webSign.failed = false
						p.webSign.status = "正在重新加载登录页…"
						_ = p.webSign.view.Page().LoadURL(loginURL)
					} else {
						p.webSign.view.Page().Reload()
					}
				}
			}
			if ui.Button(c.Key(prefix+"-websign-check"), tl("检查登录")).Disabled(p.webSign.busy).Clicked() {
				a.pluginImportWebSignNow(p)
			}
			if loginURL != "" {
				if ui.Button(c.Key(prefix+"-websign-browser"), tl("浏览器打开")).Clicked() {
					if err := pluginWebSignOpenBrowserFn(loginURL); err != nil {
						p.webSign.err = err.Error()
					}
				}
			}
		})
		if p.webSign.err != "" {
			rawText(c, p.webSign.err).FontSize(12).TextColor(pal.accent).MaxLines(2)
		}
		if p.webSign.view != nil {
			ui.WebView(c.Key(prefix+"-websign-view"), p.webSign.view).FillWidth().Grow(1).MinHeight(0)
		} else {
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).Center().Padding(24).Radius(12).
				Background(pal.hover).Border(1, pal.hairline).Children(func() {
				status := p.webSign.status
				if status == "" {
					status = "正在准备网页登录…"
				}
				ui.Text(c, tl(status)).FontSize(13).TextColor(pal.muted).MaxLines(3)
			})
		}
	})
}
