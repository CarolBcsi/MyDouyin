package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
)

// hgAccountCapsule is the top-right 登录 pill, or the signed-in account's.
func (a *app) hgAccountCapsule(c *ui.Context, nameW float32) {
	h := a.hg
	if a.hgAccount() == nil {
		return
	}
	au := &h.auth
	if au.signedIn {
		name := hgFirstNonEmpty(au.account.Name, "红果账号")
		btn := ui.ButtonBase(c.Key("hg-account")).Height(32).Padding(0, onOff(nameW > 0, float32(11), 5), 0, 5).Gap(7).Radius(16).
			AlignItems(ui.Center).FocusRing(false).Label(tl(name))
		on := au.accountOpen
		btn.Background(onOff(on || btn.Hovered(), pal.pillHoverBg, pal.pillBg)).
			Border(1, onOff(on, pal.accent.Alpha(0.5), pal.pillBorder)).Children(func() {
			a.hgAvatar(c, h, au.account.AvatarURL, name, 22)
			if nameW > 0 {
				ui.Text(c, tl(name)).FontSize(12.5).FontWeight(boldWeight(onOff(on, 600, 500))).TextColor(pal.text).SingleLine().MaxWidth(nameW)
			}
		})
		if btn.Clicked() {
			au.accountOpen = !au.accountOpen
		}
		return
	}
	btn := ui.ButtonBase(c.Key("hg-login")).Height(32).PaddingX(12).Gap(6).Radius(16).
		AlignItems(ui.Center).FocusRing(false).Label(tl("登录"))
	btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder).Children(func() {
		ui.Icon(c, iconUser).Size(14, 14).TextColor(pal.text)
		ui.Text(c, tl("登录")).FontSize(12.5).FontWeight(500).TextColor(pal.text)
	})
	if btn.Clicked() {
		a.hgOpenLogin()
	}
}

// hgLoginDialog offers native QR login and the official web login.
func (a *app) hgLoginDialog(c *ui.Context) {
	h := a.hg
	if h == nil || !h.auth.loginOpen {
		return
	}
	au := &h.auth
	dlg := ui.DialogBase(c.Key("hg-login"), &au.loginOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.56))
		panel.Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 20, 48, -12, pal.cardShadow).Label(tl("登录红果短剧"))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Children(func() {
				if hongguoLogo != nil {
					ui.Image(c, hongguoLogo).Size(22, 22).Radius(6).Fit(ui.Cover)
				}
				ui.Text(c, tl("登录红果短剧")).FontSize(15.5).FontWeight(boldWeight(700)).TextColor(pal.strong)
			})
			if iconButton(c.Key("hg-login-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				a.hgCloseLogin()
			}
		})
		ui.Row(c.Key("hg-login-tabs")).FillWidth().Padding(3).Gap(4).Radius(10).
			Background(pal.hover).Border(1, pal.hairline).Children(func() {
			seg := func(key, label string, tab hgLoginMode) {
				active := au.loginMode == tab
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
				if btn.Clicked() {
					a.hgSwitchLoginMode(tab)
				}
			}
			seg("hg-login-tab-qr", "扫码登录", hgLoginQR)
			seg("hg-login-tab-web", "手机号 / 网页登录", hgLoginWeb)
		})
		if !au.loginOpen {
			return
		}
		if au.loginMode == hgLoginWeb {
			w, h := c.Size()
			panel.Width(min(920, max(360, w-48))).Height(min(720, max(420, h-48))).
				Padding(14, 16).Gap(10).Radius(16).Clip()
			a.hgWebLoginBody(c, au)
		} else {
			panel.Width(356).Padding(22, 24).Gap(14).Radius(18).AlignItems(ui.Center)
			a.hgQRLoginBody(c, au)
		}
	})
	if dlg.Dismissed() {
		a.hgCloseLogin()
	}
}

func (a *app) hgWebLoginBody(c *ui.Context, au *hgAuth) {
	ui.Text(c, tl("支持手机号短信验证码（含 +60 / +852 等海外区号）与滑块验证，登录成功后自动关闭")).
		FontSize(12).TextColor(pal.muted)
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		if au.webView != nil {
			ui.Text(c, tl(au.webStatus)).FontSize(12.5).TextColor(pal.muted).Grow(1).Shrink(1).MinWidth(0)
		} else {
			ui.Box(c).Grow(1)
		}
		busy := au.webPhase == hgWebPreparing || au.webPhase == hgWebVerifying
		if ui.Button(c.Key("hg-web-login-reload"), tl("刷新")).Disabled(busy).Clicked() {
			a.hgReloadWebLogin()
		}
	})
	if au.webErr != "" {
		ui.Text(c, tl(au.webErr)).FontSize(12).TextColor(pal.accent).MaxLines(3)
	}
	if au.webView != nil {
		ui.WebView(c.Key("hg-web-login-view"), au.webView).FillWidth().Grow(1)
	} else {
		ui.Column(c).FillWidth().Grow(1).Center().Padding(24).Radius(10).Background(pal.hover).Children(func() {
			ui.Text(c, tl(au.webStatus)).FontSize(13).TextColor(pal.muted).TextAlign(ui.Center)
		})
	}
}

func (a *app) hgQRLoginBody(c *ui.Context, au *hgAuth) {
	ui.Text(c, tl("登录后双向同步追剧、观看进度（含回传官方 App）和预约")).FontSize(12).TextColor(pal.muted).TextAlign(ui.Center)
	ui.Box(c.Key("hg-qr-frame")).Size(216, 216).Padding(12).Radius(14).
		Background(white).Border(1, pal.hairline).Center().Children(func() {
		switch {
		case au.qrLoading:
			ui.Text(c, tl("正在生成二维码…")).FontSize(12.5).TextColor(ui.Hex("#555a66"))
		case au.qrErr != "" && au.qrBmp == nil:
			ui.Column(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl(au.qrErr)).FontSize(12).TextColor(pal.accent).TextAlign(ui.Center).MaxLines(3)
				if ui.Button(c.Key("hg-qr-retry"), tl("重新获取")).Clicked() {
					a.hgStartQR()
				}
			})
		case au.qrBmp != nil:
			ui.Image(c, au.qrBmp).Size(192, 192).Fit(ui.Contain)
			if au.qrStatus == hg.QRExpired {
				ui.Column(c.Key("hg-qr-expired")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
					Background(ui.RGBA(0, 0, 0, 0.74)).Center().Gap(10).Padding(12).Children(func() {
					ui.Text(c, tl(hgFirstNonEmpty(au.qrErr, "二维码已过期"))).FontSize(13).FontWeight(boldWeight(600)).TextColor(white).TextAlign(ui.Center).MaxLines(4)
					if ui.Button(c.Key("hg-qr-refresh"), tl("刷新二维码")).Clicked() {
						a.hgStartQR()
					}
				})
			}
		}
	})
	if au.qrMsg != "" {
		col := pal.muted
		switch au.qrStatus {
		case hg.QRScanned, hg.QRConfirmed:
			col = pal.accent
		case hg.QRExpired:
			col = ui.Hex("#ff9f43")
		}
		ui.Text(c, tl(au.qrMsg)).FontSize(13).FontWeight(boldWeight(onOff(au.qrStatus == hg.QRScanned, 600, 500))).TextColor(col).TextAlign(ui.Center)
	}
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		if ui.Button(c.Key("hg-qr-reload"), tl("刷新二维码")).Disabled(au.qrLoading || au.qrStatus == hg.QRConfirmed).Clicked() {
			a.hgStartQR()
		}
		if ui.Button(c.Key("hg-qr-cancel"), tl("取消")).Clicked() {
			a.hgCloseLogin()
		}
	})
}

// hgAccountDialog shows the signed-in account with refresh and logout.
func (a *app) hgAccountDialog(c *ui.Context) {
	h := a.hg
	if h == nil || !h.auth.accountOpen {
		return
	}
	au := &h.auth
	ui.DialogBase(c.Key("hg-acc"), &au.accountOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(320).Padding(20, 22).Gap(14).Radius(16).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 18, 44, -10, pal.cardShadow).Label(tl("红果账号"))
		name := hgFirstNonEmpty(au.account.Name, "红果用户")
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			a.hgAvatar(c, h, au.account.AvatarURL, name, 48)
			ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, tl(name)).FontSize(15.5).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine()
				ui.Text(c, tl(hgCloudSummary(au))).FontSize(12).TextColor(pal.faint).SingleLine()
			})
			if iconButton(c.Key("hg-acc-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				au.accountOpen = false
			}
		})
		if msg := hgFirstNonEmpty(au.profileErr, au.histErr, au.favErr, au.resvErr, hgReportCooldownText(au.api)); msg != "" {
			ui.Text(c, tl(msg)).FontSize(12).TextColor(ui.Hex("#ff9f43")).MaxLines(3)
		}
		ui.Box(c).Height(1).Background(pal.hairline)
		ui.Row(c).Gap(10).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			busy := au.histLoading || au.favLoading || au.resvLoading || au.profileLoading
			if ui.Button(c.Key("hg-acc-refresh"), tl(onOff(busy, "同步中…", "刷新云端数据"))).Disabled(busy).Clicked() {
				a.hgRefreshCloud()
			}
			if ui.Button(c.Key("hg-acc-logout"), tl("退出登录")).Clicked() {
				a.hgLogout()
			}
		})
	})
}

func hgReportCooldownText(api hgAccountAPI) string {
	type cooldownReporter interface {
		ReportCooldownRemaining() time.Duration
	}
	cr, ok := api.(cooldownReporter)
	if !ok {
		return ""
	}
	rem := cr.ReportCooldownRemaining()
	if rem <= 0 {
		return ""
	}
	secs := int((rem + time.Second - 1) / time.Second)
	if secs >= 60 {
		return fmt.Sprintf("进度同步正在限流冷却，约 %d 分钟后自动重试", (secs+59)/60)
	}
	return fmt.Sprintf("进度同步正在限流冷却，约 %d 秒后自动重试", secs)
}

func hgCloudSummary(au *hgAuth) string {
	if !au.histLoaded && !au.favLoaded {
		return onOff(au.histLoading || au.favLoading, "正在同步云端数据…", "云端数据未同步")
	}
	return fmt.Sprintf("云端追剧 %d · 观看记录 %d · 预约 %d", len(au.favs), len(au.hist), len(au.resvUpcoming)+len(au.resvOnline))
}

// hgAccountSettingsRow is the 红果账号 row of the settings.
func (a *app) hgAccountSettingsRow(c *ui.Context, row func(label, note string, control func())) {
	if a.hg == nil {
		row("红果账号", "进入 MyHongguo 后可扫码或手机号登录", func() {})
		return
	}
	if a.hgAccount() == nil {
		row("红果账号", "需要可写的配置目录", func() {})
		return
	}
	au := &a.hg.auth
	who := "没登录，使用匿名设备"
	if au.signedIn {
		who = hgFirstNonEmpty(au.account.Name, "已登录")
	}
	row("红果账号", who, func() {
		if !au.signedIn {
			if ui.Button(c.Key("hg-settings-login"), tl("登录")).Clicked() {
				a.settingsOpen = false
				a.hgOpenLogin()
			}
		} else if ui.Button(c.Key("hg-settings-logout"), tl("退出登录")).Clicked() {
			a.hgLogout()
		}
	})
}
