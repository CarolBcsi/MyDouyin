package app

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/comic"
	"douyin/internal/plugin"
)

const comicInteractiveTimeout = 120 * time.Second

// Injectable seam for testing WebView availability in headless environments.
var comicWebViewAvailableFn = mygo.WebViewAvailable

type pluginComicWebModal struct {
	sourceKey  string
	sourceName string
	urlDraft   string
	urlBox     ui.Handle
	currentURL string
	session    *mygo.Session
	view       *mygo.WebView
	importing  bool
	status     string
	errText    string
	gen        int
	cancel     context.CancelFunc
	didNavOff  func()
}

type pluginComicPromptState struct {
	activeID   string
	inputDraft string
	inputBox   ui.Handle
	optScroll  ui.ScrollState
	imageURL   string
	imageBmp   *ui.Bitmap
	imageErr   string
}

type pluginComicSourcesState struct {
	scroll ui.ScrollState

	// Repository subscription state
	repoURLDraft   string
	repoURLBox     ui.Handle
	repoBusy       bool
	repoRefreshing string
	expandedRepos  map[string]bool

	// Direct .js installation state
	jsURLDraft     string
	jsURLBox       ui.Handle
	jsAllowLocal   bool
	installBusyKey string

	// Installed source settings & per-source network routing state
	settingsOpenKey    string
	settingInputDrafts map[string]string
	settingInputBoxes  map[string]ui.Handle
	netCustomEditing   map[string]bool
	netProxyDrafts     map[string]string
	netProxyBoxes      map[string]ui.Handle

	// Account / Cookie / WebView bypass state
	authOpenKey       string
	authAccountDraft  string
	authAccountBox    ui.Handle
	authPasswordDraft string
	authPasswordBox   ui.Handle
	authCookieDraft   string
	authCookieBox     ui.Handle
	authBusy          bool
	webModal          *pluginComicWebModal

	// Interactive prompt bridge (CAPTCHA / select dialogs)
	prompt    pluginComicPromptState
	noticeSeq uint64

	statusErr string
	statusMsg string
}

func (s *pluginComicSourcesState) inputFocused(c *ui.Context) bool {
	if s == nil {
		return false
	}
	if c.Focused(s.repoURLBox) || c.Focused(s.jsURLBox) ||
		c.Focused(s.authAccountBox) || c.Focused(s.authPasswordBox) || c.Focused(s.authCookieBox) ||
		c.Focused(s.prompt.inputBox) {
		return true
	}
	if s.webModal != nil && c.Focused(s.webModal.urlBox) {
		return true
	}
	for _, h := range s.settingInputBoxes {
		if c.Focused(h) {
			return true
		}
	}
	for _, h := range s.netProxyBoxes {
		if c.Focused(h) {
			return true
		}
	}
	return false
}

func (a *app) pluginComicTopRight(c *ui.Context, p *pluginApp) {
	if p == nil {
		return
	}
	prefix := "pl-" + p.id
	a.pluginComicLocalButton(c, p, prefix)
	// Check shelf updates button.
	updLbl := onOff(p.comic.checkingUpdates, "检查中…", "检查更新")
	updBtn := ui.ButtonBase(c.Key(prefix+"-comic-check-updates")).Height(32).PaddingX(11).Gap(5).Radius(16).
		AlignItems(ui.Center).FocusRing(false).Label(tl("检查更新")).Disabled(p.comic.checkingUpdates)
	updBtn.Background(onOff(updBtn.Hovered(), pal.pillHoverBg, pal.pillBg)).
		Border(1, pal.pillBorder).Children(func() {
		spinningRefresh(c, updBtn, iconRefresh, 13).TextColor(onOff(updBtn.Hovered(), pal.accent, pal.text))
		ui.Text(c, tl(updLbl)).FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine()
	})
	if updBtn.Clicked() {
		a.pluginComicCheckShelfUpdates(p)
	}

	// Comic source manager button.
	on := p.comic.sourcesOpen
	srcBtn := ui.ButtonBase(c.Key(prefix+"-comic-sources-btn")).Height(32).PaddingX(12).Gap(6).Radius(16).
		AlignItems(ui.Center).FocusRing(false).Label(tl("漫源管理"))
	srcBtn.Background(onOff(on || srcBtn.Hovered(), pal.pillHoverBg, pal.pillBg)).
		Border(1, onOff(on, pal.accent.Alpha(0.5), pal.pillBorder)).Children(func() {
		ui.Icon(c, iconLayers).Size(14, 14).TextColor(onOff(on, pal.accent, pal.text))
		ui.Text(c, tl("漫源管理")).FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine()
	})
	if srcBtn.Clicked() {
		p.comic.sourcesOpen = !p.comic.sourcesOpen
		if p.comic.sourcesOpen {
			p.comic.sources.statusErr = ""
		}
	}
}

func (a *app) pluginComicEmptyState(c *ui.Context, p *pluginApp) {
	if p == nil {
		return
	}
	prefix := "pl-" + p.id + "-comic-empty"
	mgr := pluginComicManager(p)
	title := "尚未安装漫源"
	if mgr != nil && len(mgr.Sources()) > 0 {
		if len(mgr.EnabledSources()) == 0 {
			title = "暂无已启用的漫源"
		} else {
			title = "暂无漫画内容"
		}
	}
	ui.Column(c.Key(prefix)).Padding(28, 28).Gap(12).Radius(14).AlignItems(ui.Center).
		Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
		ui.Icon(c, iconLayers).Size(28, 28).TextColor(pal.accent)
		ui.Text(c, tl(title)).FontSize(17).FontWeight(boldWeight(700)).TextColor(pal.strong)
		ui.Text(c, tl("添加 Venera 漫源仓库（index.json）或直接安装 .js 漫源脚本，即可聚合搜索、追更与阅读漫画。")).
			FontSize(13).LineHeight(1.5).TextColor(pal.muted)
		cta := ui.ButtonBase(c.Key(prefix+"-cta")).Height(36).PaddingX(18).Gap(6).Radius(10).
			AlignItems(ui.Center).FocusRing(false).Label(tl("打开漫源管理")).Background(pal.accent)
		cta.Children(func() {
			ui.Icon(c, iconPlus).Size(14, 14).TextColor(white)
			ui.Text(c, tl("打开漫源管理")).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(white).SingleLine()
		})
		if cta.Clicked() {
			p.comic.sourcesOpen = true
			p.comic.sources.statusErr = ""
		}
		if ui.Button(c.Key(prefix+"-local"), tl("导入本地漫画")).Disabled(p.comic.local.busy).Clicked() {
			p.comic.local.open = true
		}
	})
}

func (a *app) pluginComicRefreshViews(p *pluginApp) {
	if p == nil {
		return
	}
	a.pluginComicResetSourceCaches(p)
	p.homeGen++
	p.homeLoading = false
	p.homeLoaded = false
	p.homeErr = ""
	if p.catalog != nil {
		p.catalog.reset()
	}
	if p.top() == nil {
		switch p.root {
		case pluginRootCatalog:
			a.pluginLoadCatalogFor(p, false)
		default:
			a.pluginLoadHomeFor(p, false)
		}
	} else {
		a.pluginLoadHomeFor(p, false)
	}
}

func (a *app) pluginComicCheckShelfUpdates(p *pluginApp) {
	if p == nil || p.comic.checkingUpdates {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		a.toast = "漫画管理器未就绪"
		return
	}
	if len(mgr.Shelf()) == 0 {
		a.toast = "书架暂无漫画"
		return
	}
	p.comic.checkingUpdates = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		entries, err := mgr.CheckShelfUpdates(ctx)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			p.comic.checkingUpdates = false
			if err != nil {
				p.comic.sources.statusErr = err.Error()
				a.toast = "检查更新失败"
				return
			}
			updated := 0
			for _, e := range entries {
				if e.HasUpdate {
					updated++
				}
			}
			if updated > 0 {
				msg := fmt.Sprintf("检查更新完成，发现 %d 部漫画有新章节", updated)
				p.comic.sources.statusMsg = msg
				a.toast = msg
			} else {
				p.comic.sources.statusMsg = "检查更新完成，书架暂无新章节"
				a.toast = "检查更新完成，书架暂无新章节"
			}
			a.pluginLoadHomeFor(p, false)
		})
	}()
}

func (a *app) pluginComicAddRepo(p *pluginApp, rawURL string) {
	if p == nil || p.comic.sources.repoBusy {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		p.comic.sources.statusErr = "漫画管理器未就绪"
		return
	}
	u := strings.TrimSpace(rawURL)
	if u == "" {
		p.comic.sources.statusErr = "请输入漫源仓库地址"
		return
	}
	st := &p.comic.sources
	st.repoBusy = true
	st.statusErr = ""
	st.statusMsg = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		sub, err := mgr.AddRepo(ctx, u)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.repoBusy = false
			if err != nil {
				st.statusErr = err.Error()
				return
			}
			st.repoURLDraft = ""
			if st.expandedRepos == nil {
				st.expandedRepos = map[string]bool{}
			}
			st.expandedRepos[sub.URL] = true
			msg := fmt.Sprintf("已添加漫源仓库（发现 %d 个漫源）", len(sub.Sources))
			st.statusMsg = msg
			a.toast = msg
		})
	}()
}

func (a *app) pluginComicRefreshRepo(p *pluginApp, repoURL string) {
	if p == nil || p.comic.sources.repoRefreshing != "" {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	st := &p.comic.sources
	st.repoRefreshing = repoURL
	st.statusErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		sub, err := mgr.RefreshRepo(ctx, repoURL)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.repoRefreshing = ""
			if err != nil {
				st.statusErr = err.Error()
				return
			}
			st.statusMsg = fmt.Sprintf("仓库已刷新（%d 个漫源）", len(sub.Sources))
		})
	}()
}

func (a *app) pluginComicRemoveRepo(p *pluginApp, repoURL string) {
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	if err := mgr.RemoveRepo(repoURL); err != nil {
		p.comic.sources.statusErr = err.Error()
		return
	}
	delete(p.comic.sources.expandedRepos, repoURL)
	p.comic.sources.statusMsg = "已删除漫源仓库"
}

func (a *app) pluginComicInstallSourceURL(p *pluginApp, jsURL, repoURL string, allowLocal bool, busyKey string) {
	if p == nil || p.comic.sources.installBusyKey != "" {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		p.comic.sources.statusErr = "漫画管理器未就绪"
		return
	}
	u := strings.TrimSpace(jsURL)
	if u == "" {
		p.comic.sources.statusErr = "请输入 .js 漫源脚本地址"
		return
	}
	st := &p.comic.sources
	st.installBusyKey = busyKey
	st.statusErr = ""
	st.statusMsg = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		meta, err := mgr.InstallSourceFromURL(ctx, u, repoURL, allowLocal)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.installBusyKey = ""
			if err != nil {
				st.statusErr = err.Error()
				return
			}
			if repoURL == "" {
				st.jsURLDraft = ""
			}
			msg := fmt.Sprintf("已安装漫源：%s", pluginFirstNonEmpty(meta.Name, meta.Key))
			st.statusMsg = msg
			a.toast = msg
			a.pluginComicRefreshViews(p)
		})
	}()
}

func (a *app) pluginComicRemoveSource(p *pluginApp, key string) {
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	if err := mgr.RemoveSource(key); err != nil {
		p.comic.sources.statusErr = err.Error()
		return
	}
	if p.comic.sources.settingsOpenKey == key {
		p.comic.sources.settingsOpenKey = ""
	}
	if p.comic.sources.authOpenKey == key {
		p.comic.sources.authOpenKey = ""
	}
	if p.comic.sources.webModal != nil && p.comic.sources.webModal.sourceKey == key {
		a.pluginComicCloseWebModal(p)
	}
	delete(p.comic.sources.netCustomEditing, key)
	delete(p.comic.sources.netProxyDrafts, key)
	delete(p.comic.sources.netProxyBoxes, key)
	p.comic.sources.statusMsg = "已卸载漫源"
	a.toast = "已卸载漫源"
	a.pluginComicRefreshViews(p)
}

func comicSourceDisplayNetworkMode(s comic.SourceMeta, customEditing bool) string {
	if customEditing {
		return comic.NetworkModeCustom
	}
	switch strings.ToLower(strings.TrimSpace(s.NetworkMode)) {
	case comic.NetworkModeDirect:
		return comic.NetworkModeDirect
	case comic.NetworkModeCustom:
		return comic.NetworkModeCustom
	default:
		return comic.NetworkModeGlobal
	}
}

func (a *app) pluginComicSetSourceNetwork(mgr *comic.Manager, st *pluginComicSourcesState, key, mode, proxyURL string) bool {
	if mgr == nil || st == nil {
		return false
	}
	if err := mgr.SetSourceNetwork(key, mode, proxyURL); err != nil {
		st.statusErr = err.Error()
		st.statusMsg = ""
		return false
	}
	delete(st.netCustomEditing, key)
	if strings.EqualFold(strings.TrimSpace(mode), comic.NetworkModeCustom) {
		if st.netProxyDrafts == nil {
			st.netProxyDrafts = map[string]string{}
		}
		st.netProxyDrafts[key] = strings.TrimSpace(proxyURL)
	}
	st.statusErr = ""
	st.statusMsg = "已更新漫源网络路由"
	a.toast = "已更新漫源网络路由"
	return true
}

func comicNormalizeManualCookieInput(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	// Preserve Copy as cURL and multi-line HTTP headers intact so comic's
	// SourceImportWebCookies extracts both Cookie and User-Agent.
	if strings.HasPrefix(low, "curl ") || strings.HasPrefix(low, "curl\t") ||
		strings.HasPrefix(low, "curl.exe ") || strings.HasPrefix(low, "curl\n") || strings.HasPrefix(low, "curl\r") {
		return s
	}
	// Normalize JSON, fetch(), or Netscape cookies.txt exports via shared parser.
	if strings.HasPrefix(s, "[") || strings.HasPrefix(s, "{") ||
		strings.HasPrefix(low, "fetch(") || strings.HasPrefix(low, "await fetch(") {
		return pluginCookieFromInput(s)
	}
	if parsed, ok := parseNetscapeCookies(s, time.Now().Unix()); ok {
		return parsed
	}
	return s
}

func (a *app) pluginComicSourceLogin(p *pluginApp, key, account, password string) {
	if p == nil || p.comic.sources.authBusy {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	if strings.TrimSpace(account) == "" {
		p.comic.sources.statusErr = "请输入账号"
		return
	}
	st := &p.comic.sources
	st.authBusy = true
	st.statusErr = ""
	startNoticeSeq := st.noticeSeq
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), comicInteractiveTimeout)
		defer cancel()
		a.pluginComicWatchPrompts(ctx, p, mgr)
		err := mgr.SourceLogin(ctx, key, account, password)
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.authBusy = false
			if err != nil {
				st.statusErr = err.Error()
				a.pluginComicDrainNotices(p)
				return
			}
			st.authPasswordDraft = ""
			a.pluginComicDrainNotices(p)
			if st.noticeSeq == startNoticeSeq {
				st.statusMsg = "漫源账号登录成功"
				a.toast = "漫源账号登录成功"
			}
			a.pluginComicRefreshViews(p)
		})
	}()
}

func (a *app) pluginComicSourceImportCookies(p *pluginApp, key, pageURL, raw string) {
	if p == nil || p.comic.sources.authBusy {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	input := comicNormalizeManualCookieInput(raw)
	if input == "" {
		p.comic.sources.statusErr = "请先粘贴 Cookie 或 cURL 命令"
		return
	}
	st := &p.comic.sources
	st.authBusy = true
	st.statusErr = ""
	startNoticeSeq := st.noticeSeq
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), comicInteractiveTimeout)
		defer cancel()
		a.pluginComicWatchPrompts(ctx, p, mgr)
		err := mgr.SourceImportWebCookies(ctx, key, strings.TrimSpace(pageURL), input, "")
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.authBusy = false
			if err != nil {
				st.statusErr = err.Error()
				a.pluginComicDrainNotices(p)
				return
			}
			st.authCookieDraft = ""
			a.pluginComicDrainNotices(p)
			if st.noticeSeq == startNoticeSeq {
				st.statusMsg = "漫源 Cookie 导入成功"
				a.toast = "漫源 Cookie 导入成功"
			}
			a.pluginComicRefreshViews(p)
		})
	}()
}

func (a *app) pluginComicSourceLogout(p *pluginApp, key string) {
	if p == nil || p.comic.sources.authBusy {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return
	}
	st := &p.comic.sources
	st.authBusy = true
	st.statusErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := mgr.SourceLogout(ctx, key)
		cancel()
		a.post(func() {
			if !a.pluginAlive(p) {
				return
			}
			st.authBusy = false
			if err != nil {
				st.statusErr = err.Error()
				return
			}
			st.statusMsg = "已退出漫源账号"
			a.toast = "已退出漫源账号"
			a.pluginComicRefreshViews(p)
		})
	}()
}

func (a *app) pluginComicSourcesDialog(c *ui.Context, p *pluginApp) {
	if p == nil || !p.comic.sourcesOpen {
		return
	}
	mgr := pluginComicManager(p)
	st := &p.comic.sources
	prefix := "pl-" + p.id + "-cs"

	panelW, panelH, topPad := dialogSafeSize(c, 740, 680, 32, 48)
	ui.DialogBase(c.Key(prefix+"-dialog"), &p.comic.sourcesOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.5))
		if topPad > 0 {
			back.Padding(topPad, 0, 16, 0)
		}
		panel.Width(panelW).MaxHeight(panelH).Padding(18, 22).Gap(12).Radius(16).Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 24, 64, -12, pal.cardShadow).Label(tl("漫源管理"))
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).FillWidth().Background(ui.Transparent).Children(func() {
			var sources []comic.SourceMeta
			var repos []comic.RepoSubscription
			installedKeys := map[string]bool{}
			if mgr != nil {
				sources = mgr.Sources()
				repos = mgr.Repos()
				for _, s := range sources {
					installedKeys[s.Key] = true
				}
			}

			// Dialog header.
			ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, tl("漫源管理")).FontSize(17).FontWeight(boldWeight(700)).TextColor(pal.strong)
				ui.Text(c, tl(fmt.Sprintf("已安装 %d 个漫源", len(sources)))).FontSize(12).TextColor(pal.muted).Grow(1)
				if ui.Button(c.Key(prefix+"-check-upd"), tl(onOff(p.comic.checkingUpdates, "检查中…", "检查书架更新"))).
					Disabled(p.comic.checkingUpdates || mgr == nil).Clicked() {
					a.pluginComicCheckShelfUpdates(p)
				}
				if iconButton(c.Key(prefix+"-close"), iconClose, 15, pal.muted, "关闭").Clicked() {
					p.comic.sourcesOpen = false
				}
			})

			if st.statusErr != "" {
				ui.Row(c.Key(prefix+"-err")).Padding(10, 12).Radius(10).Background(pal.accent.Alpha(0.10)).
					Border(1, pal.accent.Alpha(0.35)).Children(func() {
					rawText(c, st.statusErr).FontSize(12.5).TextColor(pal.accent).MaxLines(3).Grow(1)
				})
			} else if st.statusMsg != "" {
				ui.Row(c.Key(prefix+"-msg")).Padding(8, 12).Radius(10).Background(pal.hover).
					Border(1, pal.hairline).Children(func() {
					ui.Text(c, tl(st.statusMsg)).FontSize(12.5).TextColor(pal.text).Grow(1)
				})
			}

			if mgr == nil {
				ui.Text(c, tl("漫画管理器未就绪")).FontSize(13).TextColor(pal.muted).Padding(16, 0)
				return
			}

			ui.Scroll(c.Key(prefix+"-scroll")).MaxHeight(max(260, panelH-110)).Gap(16).Padding(4, barGutter, 8, 0).
				TrackScroll(&st.scroll).Children(func() {
				// 1. Subscribed repositories (index.json).
				ui.Column(c.Key(prefix+"-repos-sec")).Padding(14, 16).Gap(10).Radius(12).
					Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
					ui.Text(c, tl("订阅漫源仓库 (index.json)")).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						in := ui.TextInput(c.Key(prefix+"-repo-url"), &st.repoURLDraft).Bind(&st.repoURLBox).
							Grow(1).Height(34).Placeholder(tl("输入 Venera 仓库 index.json 地址…")).Label(tl("漫源仓库地址"))
						if in.Submitted() && !st.repoBusy {
							a.pluginComicAddRepo(p, st.repoURLDraft)
						}
						if ui.Button(c.Key(prefix+"-repo-add"), tl(onOff(st.repoBusy, "添加中…", "添加仓库"))).
							Disabled(st.repoBusy).Clicked() {
							a.pluginComicAddRepo(p, st.repoURLDraft)
						}
					})

					for ri, repo := range repos {
						rp := repo
						expanded := st.expandedRepos[rp.URL]
						refreshing := st.repoRefreshing == rp.URL
						ui.Column(c.Key(fmt.Sprintf("%s-repo:%d", prefix, ri))).Padding(10, 12).Gap(8).Radius(10).
							Background(pal.hover).Border(1, pal.hairline).Children(func() {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
									ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
										rawText(c, pluginFirstNonEmpty(rp.Name, rp.URL)).FontSize(13.5).FontWeight(boldWeight(600)).TextColor(pal.strong).SingleLine()
										ui.Text(c, tl(fmt.Sprintf("%d 个漫源", len(rp.Sources)))).FontSize(11.5).TextColor(pal.muted).SingleLine()
									})
									rawText(c, rp.URL).FontSize(11.5).TextColor(pal.faint).SingleLine()
								})
								if ui.Button(c.Key(fmt.Sprintf("%s-repo-exp:%d", prefix, ri)), tl(onOff(expanded, "收起列表", "展开列表"))).Clicked() {
									if st.expandedRepos == nil {
										st.expandedRepos = map[string]bool{}
									}
									st.expandedRepos[rp.URL] = !expanded
								}
								if ui.Button(c.Key(fmt.Sprintf("%s-repo-ref:%d", prefix, ri)), tl(onOff(refreshing, "刷新中…", "刷新"))).
									Disabled(refreshing).Clicked() {
									a.pluginComicRefreshRepo(p, rp.URL)
								}
								if ui.Button(c.Key(fmt.Sprintf("%s-repo-del:%d", prefix, ri)), tl("删除")).Clicked() {
									a.pluginComicRemoveRepo(p, rp.URL)
								}
							})

							if expanded && len(rp.Sources) > 0 {
								ui.Column(c).Gap(6).Padding(4, 0, 0, 0).Children(func() {
									for si, entry := range rp.Sources {
										ent := entry
										isInstalled := installedKeys[ent.Key]
										busy := st.installBusyKey == ent.Key
										ui.Row(c.Key(fmt.Sprintf("%s-rent:%d:%d:%s", prefix, ri, si, ent.Key))).
											Padding(8, 10).Gap(10).Radius(8).AlignItems(ui.Center).
											Background(pal.popover).Border(1, pal.hairline).Children(func() {
											ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
												ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
													rawText(c, pluginFirstNonEmpty(ent.Name, ent.Key)).FontSize(13).FontWeight(boldWeight(600)).TextColor(pal.text).SingleLine()
													if ent.Version != "" {
														rawText(c, "v"+ent.Version).FontSize(11).TextColor(pal.faint).SingleLine()
													}
												})
												if ent.Description != "" {
													rawText(c, ent.Description).FontSize(11.5).TextColor(pal.muted).SingleLine()
												}
											})
											btnLbl := "安装"
											if busy {
												btnLbl = "安装中…"
											} else if isInstalled {
												btnLbl = "已安装"
											}
											if ui.Button(c.Key(fmt.Sprintf("%s-rent-inst:%d:%d", prefix, ri, si)), tl(btnLbl)).
												Disabled(busy || st.installBusyKey != "").Clicked() {
												a.pluginComicInstallSourceURL(p, ent.URL, rp.URL, false, ent.Key)
											}
										})
									}
								})
							}
						})
					}
				})

				// 2. Direct .js script install.
				ui.Column(c.Key(prefix+"-js-sec")).Padding(14, 16).Gap(10).Radius(12).
					Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
					ui.Text(c, tl("直接安装 .js 漫源脚本")).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						in := ui.TextInput(c.Key(prefix+"-js-url"), &st.jsURLDraft).Bind(&st.jsURLBox).
							Grow(1).Height(34).Placeholder(tl("输入 .js 漫源脚本地址…")).Label(tl("漫源脚本地址"))
						if in.Submitted() && st.installBusyKey == "" {
							a.pluginComicInstallSourceURL(p, st.jsURLDraft, "", st.jsAllowLocal, st.jsURLDraft)
						}
						installing := st.installBusyKey != "" && st.installBusyKey == st.jsURLDraft
						if ui.Button(c.Key(prefix+"-js-install"), tl(onOff(installing, "安装中…", "安装漫源"))).
							Disabled(st.installBusyKey != "").Clicked() {
							a.pluginComicInstallSourceURL(p, st.jsURLDraft, "", st.jsAllowLocal, st.jsURLDraft)
						}
					})
					ui.Checkbox(c.Key(prefix+"-js-local"), &st.jsAllowLocal, tl("允许访问局域网 (Komga/Kavita)"))
				})

				// 3. Installed comic sources list.
				ui.Column(c.Key(prefix+"-installed-sec")).Padding(14, 16).Gap(10).Radius(12).
					Background(pal.raised).Border(1, pal.cardBorder).Children(func() {
					ui.Text(c, tl("已安装漫源")).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong)
					if len(sources) == 0 {
						ui.Text(c, tl("暂未安装任何漫源，请先订阅仓库或输入 .js 脚本地址安装")).FontSize(12.5).TextColor(pal.muted)
					}
					for idx, src := range sources {
						s := src
						a.pluginComicInstalledSourceCard(c, p, mgr, st, prefix, idx, s)
					}
				})
			})
		})
	})
}

func (a *app) pluginComicInstalledSourceCard(
	c *ui.Context,
	p *pluginApp,
	mgr *comic.Manager,
	st *pluginComicSourcesState,
	prefix string,
	idx int,
	s comic.SourceMeta,
) {
	cardKey := fmt.Sprintf("%s-src:%d:%s", prefix, idx, s.Key)
	ui.Column(c.Key(cardKey)).Padding(12, 14).Gap(10).Radius(10).
		Background(pal.hover).Border(1, pal.hairline).Children(func() {
		// Top row: identity + enable/allowLocal/settings/account/uninstall actions.
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Column(c).Grow(1).Shrink(1).MinWidth(140).Gap(2).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					rawText(c, pluginFirstNonEmpty(s.Name, s.Key)).FontSize(14).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine()
					if s.Version != "" {
						rawText(c, "v"+s.Version).FontSize(11).TextColor(pal.faint).SingleLine()
					}
					if s.SignedIn {
						ui.Row(c).Height(18).PaddingX(6).Radius(9).AlignItems(ui.Center).Background(pal.accent.Alpha(0.14)).Children(func() {
							ui.Text(c, tl("已登录")).FontSize(10.5).FontWeight(boldWeight(600)).TextColor(pal.accent).SingleLine()
						})
					}
				})
				if s.Description != "" {
					rawText(c, s.Description).FontSize(11.5).TextColor(pal.muted).SingleLine()
				}
			})

			// Enable/disable switch.
			enabled := s.Enabled
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl(onOff(enabled, "已启用", "已停用"))).FontSize(11.5).TextColor(pal.muted).SingleLine()
				if ui.Switch(c.Key(cardKey+"-en"), &enabled).Label(tl("启用漫源")).Changed() {
					if err := mgr.SetSourceEnabled(s.Key, enabled); err != nil {
						st.statusErr = err.Error()
					} else {
						a.pluginComicRefreshViews(p)
					}
				}
			})

			// AllowLocal switch.
			allowLocal := s.AllowLocal
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, tl("局域网")).FontSize(11.5).TextColor(pal.muted).SingleLine()
				if ui.Switch(c.Key(cardKey+"-local"), &allowLocal).Label(tl("允许局域网访问")).Changed() {
					if err := mgr.SetSourceAllowLocal(s.Key, allowLocal); err != nil {
						st.statusErr = err.Error()
					}
				}
			})

			if ui.Button(c.Key(cardKey+"-set-btn"), tl("设置")).Clicked() {
				if st.settingsOpenKey == s.Key {
					st.settingsOpenKey = ""
				} else {
					st.settingsOpenKey = s.Key
					st.authOpenKey = ""
				}
			}

			authBtnLbl := onOff(s.HasAccount, "账号", "过盾 / Cookie")
			if ui.Button(c.Key(cardKey+"-auth-btn"), tl(authBtnLbl)).Clicked() {
				if st.authOpenKey == s.Key {
					st.authOpenKey = ""
				} else {
					st.authOpenKey = s.Key
					st.settingsOpenKey = ""
				}
			}

			if comicWebViewAvailableFn() {
				if ui.Button(c.Key(cardKey+"-web-btn"), tl("网页登录 / 过盾")).Clicked() {
					a.pluginComicOpenWebModal(p, s)
				}
			}

			if ui.Button(c.Key(cardKey+"-rm-btn"), tl("卸载")).Clicked() {
				a.pluginComicRemoveSource(p, s.Key)
			}
		})

		// Per-source network routing + dynamic SettingsSchema form.
		if st.settingsOpenKey == s.Key {
			a.pluginComicSourceSettingsForm(c, p, mgr, st, cardKey, s)
		}

		// Account / Cookie / cURL auth form (also available for non-account sources for Cloudflare bypass).
		if st.authOpenKey == s.Key {
			a.pluginComicSourceAuthForm(c, p, st, cardKey, s)
		}
	})
}

func (a *app) pluginComicSourceSettingsForm(
	c *ui.Context,
	p *pluginApp,
	mgr *comic.Manager,
	st *pluginComicSourcesState,
	cardKey string,
	s comic.SourceMeta,
) {
	ui.Column(c.Key(cardKey+"-settings")).Padding(10, 12).Gap(10).Radius(8).
		Background(pal.popover).Border(1, pal.hairline).Children(func() {
		// Per-source network routing configuration (top of settings panel).
		curNetMode := comicSourceDisplayNetworkMode(s, st.netCustomEditing[s.Key])
		ui.Column(c.Key(cardKey+"-net")).Gap(8).Children(func() {
			ui.Text(c, tl("网络路由")).FontSize(13).FontWeight(boldWeight(700)).TextColor(pal.strong)
			ui.Row(c).Gap(6).Wrap().Children(func() {
				for _, opt := range []struct {
					mode  string
					label string
				}{
					{comic.NetworkModeGlobal, "跟随全局"},
					{comic.NetworkModeDirect, "直连"},
					{comic.NetworkModeCustom, "自定义代理"},
				} {
					o := opt
					active := curNetMode == o.mode
					if a.pluginPill(c, cardKey+"-net-mode:"+o.mode, o.label, active) && !active {
						if o.mode == comic.NetworkModeCustom {
							if st.netCustomEditing == nil {
								st.netCustomEditing = map[string]bool{}
							}
							st.netCustomEditing[s.Key] = true
							st.statusErr = ""
						} else {
							a.pluginComicSetSourceNetwork(mgr, st, s.Key, o.mode, s.ProxyURL)
						}
					}
				}
			})

			if curNetMode == comic.NetworkModeCustom {
				if st.netProxyDrafts == nil {
					st.netProxyDrafts = map[string]string{}
				}
				if st.netProxyBoxes == nil {
					st.netProxyBoxes = map[string]ui.Handle{}
				}
				proxyDraft, exists := st.netProxyDrafts[s.Key]
				if !exists {
					proxyDraft = s.ProxyURL
					st.netProxyDrafts[s.Key] = proxyDraft
				}
				proxyBox := st.netProxyBoxes[s.Key]
				ui.Row(c.Key(cardKey+"-net-custom")).Gap(8).AlignItems(ui.Center).Children(func() {
					in := ui.TextInput(c.Key(cardKey+"-net-proxy"), &proxyDraft).Bind(&proxyBox).
						Grow(1).Height(32).Placeholder(tl("http://127.0.0.1:7890 或 socks5://...")).Label(tl("自定义代理地址"))
					st.netProxyDrafts[s.Key] = proxyDraft
					st.netProxyBoxes[s.Key] = proxyBox
					if in.Submitted() || ui.Button(c.Key(cardKey+"-net-save"), tl("保存")).Clicked() {
						a.pluginComicSetSourceNetwork(mgr, st, s.Key, comic.NetworkModeCustom, proxyDraft)
					}
				})
			}
		})

		if len(s.SettingsSchema) == 0 {
			return
		}
		ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
		ui.Text(c, tl("漫源设置")).FontSize(13).FontWeight(boldWeight(700)).TextColor(pal.strong)
		for fi, field := range s.SettingsSchema {
			f := field
			fKey := fmt.Sprintf("%s-sf:%d:%s", cardKey, fi, f.Key)
			curVal := s.Settings[f.Key]
			if curVal == nil {
				curVal = f.Default
			}
			label := pluginFirstNonEmpty(f.Title, f.Key)

			switch strings.ToLower(strings.TrimSpace(f.Type)) {
			case "switch":
				on, _ := curVal.(bool)
				ui.Row(c.Key(fKey)).AlignItems(ui.Center).Gap(10).Children(func() {
					rawText(c, label).FontSize(12.5).TextColor(pal.text).Grow(1)
					if ui.Switch(c.Key(fKey+"-sw"), &on).Label(rawStr(label)).Changed() {
						if err := mgr.SetSourceSetting(s.Key, f.Key, on); err != nil {
							st.statusErr = err.Error()
						} else {
							st.statusMsg = "已保存漫源设置"
						}
					}
				})

			case "select":
				curStr := fmt.Sprint(curVal)
				if curVal == nil {
					curStr = ""
				}
				ui.Column(c.Key(fKey)).Gap(6).Children(func() {
					rawText(c, label).FontSize(12.5).FontWeight(boldWeight(600)).TextColor(pal.text)
					ui.Row(c).Gap(6).Wrap().Children(func() {
						for oi, opt := range f.Options {
							o := opt
							active := curStr == o.Value
							optText := pluginFirstNonEmpty(o.Text, o.Value)
							btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt:%d", fKey, oi))).Height(28).PaddingX(10).Radius(14).
								Center().FocusRing(false).Label(rawStr(optText)).
								Background(onOff(active, pal.accent.Alpha(0.16), pal.pillBg)).
								Border(1, onOff(active, pal.accent.Alpha(0.45), pal.pillBorder))
							btn.Children(func() {
								rawText(c, optText).FontSize(12).FontWeight(boldWeight(onOff(active, 600, 500))).
									TextColor(onOff(active, pal.accent, pal.muted)).SingleLine()
							})
							if btn.Clicked() {
								if err := mgr.SetSourceSetting(s.Key, f.Key, o.Value); err != nil {
									st.statusErr = err.Error()
								} else {
									st.statusMsg = "已保存漫源设置"
								}
							}
						}
					})
				})

			case "callback":
				ui.Row(c.Key(fKey)).AlignItems(ui.Center).Gap(10).Children(func() {
					rawText(c, label).FontSize(12.5).TextColor(pal.text).Grow(1)
					if ui.Button(c.Key(fKey+"-run"), tl("执行")).Clicked() {
						st.statusErr = ""
						st.statusMsg = "正在执行漫源操作…"
						srcKey := s.Key
						cbKey := f.Key
						startNoticeSeq := st.noticeSeq
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), comicInteractiveTimeout)
							defer cancel()
							a.pluginComicWatchPrompts(ctx, p, mgr)
							err := mgr.RunSourceSettingCallback(ctx, srcKey, cbKey)
							a.post(func() {
								if !a.pluginAlive(p) {
									return
								}
								if err != nil {
									st.statusErr = err.Error()
									st.statusMsg = ""
									a.pluginComicDrainNotices(p)
								} else {
									st.statusErr = ""
									a.pluginComicDrainNotices(p)
									if st.noticeSeq == startNoticeSeq {
										st.statusMsg = "已执行漫源操作"
										a.toast = "已执行漫源操作"
									}
								}
							})
						}()
					}
				})

			default: // "input"
				draftKey := s.Key + ":" + f.Key
				if st.settingInputDrafts == nil {
					st.settingInputDrafts = map[string]string{}
				}
				if st.settingInputBoxes == nil {
					st.settingInputBoxes = map[string]ui.Handle{}
				}
				draft, exists := st.settingInputDrafts[draftKey]
				if !exists {
					if curVal != nil {
						draft = fmt.Sprint(curVal)
					}
					st.settingInputDrafts[draftKey] = draft
				}
				box := st.settingInputBoxes[draftKey]
				ui.Row(c.Key(fKey)).AlignItems(ui.Center).Gap(8).Children(func() {
					rawText(c, label).FontSize(12.5).TextColor(pal.text).MinWidth(90)
					in := ui.TextInput(c.Key(fKey+"-in"), &draft).Bind(&box).Grow(1).Height(32).Label(rawStr(label))
					st.settingInputDrafts[draftKey] = draft
					st.settingInputBoxes[draftKey] = box
					if in.Submitted() || ui.Button(c.Key(fKey+"-save"), tl("保存")).Clicked() {
						if err := mgr.SetSourceSetting(s.Key, f.Key, draft); err != nil {
							st.statusErr = err.Error()
						} else {
							st.statusMsg = "已保存漫源设置"
						}
					}
				})
			}
		}
	})
}

func (a *app) pluginComicSourceAuthForm(
	c *ui.Context,
	p *pluginApp,
	st *pluginComicSourcesState,
	cardKey string,
	s comic.SourceMeta,
) {
	pageURL := pluginFirstNonEmpty(s.WebLoginURL, s.SiteURL)
	ui.Column(c.Key(cardKey+"-auth")).Padding(10, 12).Gap(10).Radius(8).
		Background(pal.popover).Border(1, pal.hairline).Children(func() {
		if s.HasAccount {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, tl(onOff(s.SignedIn, "当前账号状态：已登录", "当前账号状态：未登录"))).
					FontSize(12.5).FontWeight(boldWeight(600)).TextColor(onOff(s.SignedIn, pal.accent, pal.text)).Grow(1)
				if s.SignedIn {
					if ui.Button(c.Key(cardKey+"-logout"), tl("退出账号")).Disabled(st.authBusy).Clicked() {
						a.pluginComicSourceLogout(p, s.Key)
					}
				}
			})
		}

		if s.HasAccountLogin {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.TextInput(c.Key(cardKey+"-acc"), &st.authAccountDraft).Bind(&st.authAccountBox).
					Grow(1).Height(32).Placeholder(tl("账号 / 用户名")).Label(tl("漫源账号"))
				in := ui.TextInput(c.Key(cardKey+"-pwd"), &st.authPasswordDraft).Bind(&st.authPasswordBox).
					Grow(1).Height(32).Placeholder(tl("密码")).Label(tl("漫源密码"))
				if in.Submitted() && !st.authBusy {
					a.pluginComicSourceLogin(p, s.Key, st.authAccountDraft, st.authPasswordDraft)
				}
				if ui.Button(c.Key(cardKey+"-login-btn"), tl("账号登录")).Disabled(st.authBusy).Clicked() {
					a.pluginComicSourceLogin(p, s.Key, st.authAccountDraft, st.authPasswordDraft)
				}
			})
		}

		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, tl("支持直接粘贴 Cookie 或浏览器 Copy as cURL（自动提取 Cookie 与 User-Agent）")).
				FontSize(11.5).TextColor(pal.muted)
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				in := ui.TextInput(c.Key(cardKey+"-ck"), &st.authCookieDraft).Bind(&st.authCookieBox).
					Grow(1).Height(32).Placeholder(tl("粘贴 Cookie 或 Copy as cURL…")).Label(tl("漫源 Cookie"))
				if in.Submitted() && !st.authBusy {
					a.pluginComicSourceImportCookies(p, s.Key, pageURL, st.authCookieDraft)
				}
				if ui.Button(c.Key(cardKey+"-ck-btn"), tl("导入 Cookie")).Disabled(st.authBusy).Clicked() {
					a.pluginComicSourceImportCookies(p, s.Key, pageURL, st.authCookieDraft)
				}
			})
		})
	})
}

func comicWebSessionName(profileDir, sourceKey string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(profileDir) + "\x00" + strings.TrimSpace(sourceKey)))
	return fmt.Sprintf("comic-web-%x", sum[:8])
}

func comicNormalizeWebURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u == nil || strings.TrimSpace(u.Host) == "" {
		return ""
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	return u.String()
}

func comicFormatWebCookies(items []mygo.Cookie, now time.Time) string {
	if len(items) == 0 {
		return ""
	}
	order := make([]string, 0, len(items))
	vals := make(map[string]string, len(items))
	for _, item := range items {
		name := strings.TrimSpace(item.Name)
		val := strings.TrimSpace(item.Value)
		if name == "" || val == "" {
			continue
		}
		if !item.Expires.IsZero() && !now.Before(item.Expires) {
			continue
		}
		if _, exists := vals[name]; !exists {
			order = append(order, name)
		}
		vals[name] = val
	}
	if len(order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+vals[name])
	}
	return strings.Join(parts, "; ")
}

func (a *app) pluginComicCloseWebModal(p *pluginApp) {
	if p == nil || p.comic.sources.webModal == nil {
		return
	}
	wm := p.comic.sources.webModal
	p.comic.sources.webModal = nil
	wm.gen++
	if wm.cancel != nil {
		wm.cancel()
		wm.cancel = nil
	}
	if wm.didNavOff != nil {
		wm.didNavOff()
		wm.didNavOff = nil
	}
	if wm.view != nil {
		wm.view.Destroy()
		wm.view = nil
	}
	wm.session = nil
	wm.importing = false
}

func (a *app) pluginComicOpenWebModal(p *pluginApp, s comic.SourceMeta) {
	if p == nil {
		return
	}
	st := &p.comic.sources
	if !comicWebViewAvailableFn() {
		st.statusErr = "当前环境不支持内置网页浏览"
		return
	}
	if a.win == nil {
		st.statusErr = "需要桌面窗口才能打开内置网页"
		return
	}
	a.pluginComicCloseWebModal(p)

	initURL := comicNormalizeWebURL(pluginFirstNonEmpty(s.WebLoginURL, s.SiteURL))
	sess := mygo.NewSession(comicWebSessionName(a.pluginProfileDir(), s.Key))
	st.statusErr = ""
	st.webModal = &pluginComicWebModal{
		sourceKey:  s.Key,
		sourceName: pluginFirstNonEmpty(s.Name, s.Key),
		urlDraft:   initURL,
		currentURL: initURL,
		session:    sess,
		status:     "在下方网页完成登录或人机验证后，点击右上角「导入当前 Cookie」",
	}
}

func (a *app) pluginComicWebModalNavigate(wm *pluginComicWebModal, rawURL string) {
	if wm == nil {
		return
	}
	target := comicNormalizeWebURL(rawURL)
	if target == "" {
		wm.errText = "请输入有效的 http:// 或 https:// 网址"
		return
	}
	wm.errText = ""
	wm.urlDraft = target
	wm.currentURL = target
	if wm.view != nil && wm.view.Page() != nil {
		if err := wm.view.Page().LoadURL(target); err != nil {
			wm.errText = err.Error()
		}
	}
}

func (a *app) pluginComicImportWebModalCookies(p *pluginApp, wm *pluginComicWebModal) {
	if p == nil || wm == nil || wm.importing || wm.session == nil {
		return
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		wm.errText = "漫画管理器未就绪"
		return
	}

	targetURL := ""
	if wm.view != nil && wm.view.Page() != nil {
		targetURL = comicNormalizeWebURL(wm.view.Page().URL())
	}
	if targetURL == "" {
		targetURL = comicNormalizeWebURL(pluginFirstNonEmpty(wm.currentURL, wm.urlDraft))
	}

	wm.importing = true
	wm.errText = ""
	wm.gen++
	gen := wm.gen
	ctx, cancel := context.WithTimeout(context.Background(), comicInteractiveTimeout)
	if wm.cancel != nil {
		wm.cancel()
	}
	wm.cancel = cancel

	sess := wm.session
	view := wm.view
	srcKey := wm.sourceKey
	startNoticeSeq := p.comic.sources.noticeSeq

	go func() {
		defer cancel()
		a.pluginComicWatchPrompts(ctx, p, mgr)

		var (
			cookies []mygo.Cookie
			listErr error
		)
		if targetURL != "" {
			cookies, listErr = sess.Cookies.List(mygo.CookieFilter{URL: targetURL})
		}
		if len(cookies) == 0 {
			allCookies, allErr := sess.Cookies.List(mygo.CookieFilter{})
			if allErr == nil && len(allCookies) > 0 {
				cookies = allCookies
				listErr = nil
			} else if listErr == nil {
				listErr = allErr
			}
		}

		cookieHeader := comicFormatWebCookies(cookies, time.Now())
		if cookieHeader == "" {
			errMsg := "当前页面未读取到可用 Cookie，请确认已完成登录或验证"
			if listErr != nil {
				errMsg = listErr.Error()
			}
			a.post(func() {
				if !a.pluginAlive(p) || p.comic.sources.webModal != wm || wm.gen != gen {
					return
				}
				wm.importing = false
				wm.cancel = nil
				wm.errText = errMsg
			})
			return
		}

		var userAgent string
		if view != nil && view.Page() != nil {
			evalCtx, evalCancel := context.WithTimeout(ctx, 3*time.Second)
			if res, err := view.Page().EvalContext(evalCtx, "navigator.userAgent"); err == nil {
				if uaStr, ok := res.(string); ok {
					userAgent = strings.TrimSpace(uaStr)
				}
			}
			evalCancel()
			if userAgent == "" {
				userAgent = strings.TrimSpace(view.Page().UserAgent())
			}
		}

		err := mgr.SourceImportWebCookies(ctx, srcKey, targetURL, cookieHeader, userAgent)
		a.post(func() {
			if !a.pluginAlive(p) || p.comic.sources.webModal != wm || wm.gen != gen {
				return
			}
			wm.importing = false
			wm.cancel = nil
			if err != nil {
				wm.errText = err.Error()
				a.pluginComicDrainNotices(p)
				return
			}
			a.pluginComicCloseWebModal(p)
			p.comic.sources.statusErr = ""
			a.pluginComicDrainNotices(p)
			if p.comic.sources.noticeSeq == startNoticeSeq {
				p.comic.sources.statusMsg = "漫源 Cookie 导入成功"
				a.toast = "漫源 Cookie 导入成功"
			}
			a.pluginComicRefreshViews(p)
		})
	}()
}

func (a *app) pluginComicWebModalDialog(c *ui.Context, p *pluginApp) {
	wm := p.comic.sources.webModal
	if wm == nil {
		return
	}
	open := true
	w, h, pad := dialogSafeSize(c, 1120, 780, 20, 24)
	key := "pl-" + p.id + "-comic-web-" + wm.sourceKey

	ui.DialogBase(c.Key(key), &open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.55))
		if pad > 0 {
			back.Padding(pad, 0, 12, 0)
		}
		panel.Width(w).Height(h).Radius(15).Clip().Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 24, 64, -12, pal.cardShadow).Label(tl("网页登录 / 过盾"))
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).Fill().Background(ui.Transparent).Children(func() {
			ui.Column(c).Fill().Children(func() {
				// Top address & action bar.
				ui.Row(c).FillWidth().Height(52).PaddingX(14).Gap(8).AlignItems(ui.Center).
					Border(1, pal.hairline).Children(func() {
					rawText(c, wm.sourceName).FontSize(13.5).FontWeight(boldWeight(700)).TextColor(pal.strong).SingleLine().MaxWidth(150)

					in := ui.TextInput(c.Key(key+"-url"), &wm.urlDraft).Bind(&wm.urlBox).
						Grow(1).MinWidth(140).Height(32).
						Placeholder(tl("输入漫画源网址或镜像域名…")).Label(tl("网页地址"))
					if in.Submitted() {
						a.pluginComicWebModalNavigate(wm, wm.urlDraft)
					}

					if ui.Button(c.Key(key+"-go"), tl("前往")).Clicked() {
						a.pluginComicWebModalNavigate(wm, wm.urlDraft)
					}

					impLbl := onOff(wm.importing, "导入中…", "导入当前 Cookie")
					if ui.Button(c.Key(key+"-import"), tl(impLbl)).Disabled(wm.importing).Clicked() {
						a.pluginComicImportWebModalCookies(p, wm)
					}

					if iconButton(c.Key(key+"-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
						open = false
					}
				})

				if !open {
					return
				}

				if wm.errText != "" {
					ui.Row(c.Key(key+"-err")).FillWidth().Padding(8, 14).Background(pal.accent.Alpha(0.10)).
						Border(1, pal.accent.Alpha(0.30)).Children(func() {
						if _, ok := enText[wm.errText]; ok {
							ui.Text(c, tl(wm.errText)).FontSize(12).TextColor(pal.accent).MaxLines(2).Grow(1)
						} else {
							rawText(c, wm.errText).FontSize(12).TextColor(pal.accent).MaxLines(2).Grow(1)
						}
					})
				} else if wm.status != "" {
					ui.Row(c.Key(key+"-status")).FillWidth().Padding(6, 14).Background(pal.hover).
						Border(1, pal.hairline).Children(func() {
						ui.Text(c, tl(wm.status)).FontSize(12).TextColor(pal.muted).SingleLine().Grow(1)
					})
				}

				if wm.view == nil && a.win != nil {
					startURL := wm.currentURL
					if startURL == "" {
						startURL = "about:blank"
					}
					pageOpts := pluginCookieWebPageOptions(mygo.PageOptions{
						Untrusted:  true,
						Session:    wm.session,
						ZoomFactor: min(1, max(0.5, float64(w)/1100)),
					}, runtime.GOOS, p.manifest.Network.UserAgent)
					bgColor := onOff(pal.dark, "#16181c", "#ffffff")
					view, err := newWebView(a.win, mygo.WebViewOptions{
						URL:             startURL,
						Page:            pageOpts,
						BackgroundColor: bgColor,
					})
					if err != nil {
						wm.errText = err.Error()
						a.toast = tl("无法打开内置网页")
						open = false
						return
					}
					wm.view = view
					if pg := view.Page(); pg != nil {
						pg.SetAudioMuted(true)
						pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
							if e == nil || e.URL == "" || strings.EqualFold(e.URL, "about:blank") {
								return
							}
							if comicNormalizeWebURL(e.URL) == "" {
								e.PreventDefault()
							}
						})
						pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
							if norm := comicNormalizeWebURL(req.URL); norm != "" {
								_ = pg.LoadURL(norm)
							}
							return nil
						})
						gen := wm.gen
						wm.didNavOff = pg.OnDidNavigate(func(nextURL string) {
							if norm := comicNormalizeWebURL(nextURL); norm != "" {
								a.post(func() {
									if a.pluginAlive(p) && p.comic.sources.webModal == wm && wm.gen == gen {
										wm.currentURL = norm
										wm.urlDraft = norm
									}
								})
							}
						})
					}
				}

				if wm.view != nil {
					ui.WebView(c.Key(key+"-view"), wm.view).FillWidth().Grow(1).MinHeight(0)
				}
			})
		})
	})

	if !open && p.comic.sources.webModal == wm {
		a.pluginComicCloseWebModal(p)
	}
}

func formatComicNotice(n comic.PromptNotice) string {
	title := strings.TrimSpace(n.Title)
	msg := strings.TrimSpace(n.Message)
	if title != "" && msg != "" {
		return title + ": " + msg
	}
	return pluginFirstNonEmpty(msg, title)
}

func (a *app) pluginComicDrainNotices(p *pluginApp) bool {
	if a == nil || p == nil {
		return false
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return false
	}
	notices := mgr.DrainNotices("")
	if len(notices) == 0 {
		return false
	}
	msg := formatComicNotice(notices[len(notices)-1])
	if msg == "" {
		return false
	}
	p.comic.sources.noticeSeq++
	a.toast = msg
	p.comic.sources.statusMsg = msg
	return true
}

func (a *app) pluginComicWatchPrompts(ctx context.Context, p *pluginApp, mgr *comic.Manager) {
	if a == nil || mgr == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		var lastPromptID string
		var lastNoticeID string
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				changed := false
				if ps := mgr.PendingPrompts(); len(ps) > 0 {
					if ps[0].ID != lastPromptID {
						lastPromptID = ps[0].ID
						changed = true
					}
				} else if lastPromptID != "" {
					lastPromptID = ""
					changed = true
				}
				if ns := mgr.PeekNotices(); len(ns) > 0 {
					if ns[len(ns)-1].ID != lastNoticeID {
						lastNoticeID = ns[len(ns)-1].ID
						changed = true
					}
				}
				if changed {
					a.post(func() {
						if a.pluginAlive(p) {
							a.pluginComicDrainNotices(p)
						}
					})
				}
			}
		}
	}()
}

func decodeComicDataURLBitmap(dataURL string) (*ui.Bitmap, error) {
	raw := strings.TrimSpace(dataURL)
	if raw == "" {
		return nil, errors.New("empty image data url")
	}
	if len(raw) < len("data:image/") || !strings.EqualFold(raw[:len("data:image/")], "data:image/") {
		return nil, errors.New("unsupported data url scheme")
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 0 {
		return nil, errors.New("malformed data url")
	}
	meta := strings.ToLower(raw[:comma])
	if !strings.Contains(meta, ";base64") {
		return nil, errors.New("data url must be base64 encoded")
	}
	payload := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		default:
			return r
		}
	}, raw[comma+1:])
	if payload == "" {
		return nil, errors.New("empty base64 image payload")
	}
	var (
		imgBytes []byte
		err      error
	)
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		imgBytes, err = enc.DecodeString(payload)
		if err == nil && len(imgBytes) > 0 {
			break
		}
	}
	if err != nil || len(imgBytes) == 0 {
		return nil, fmt.Errorf("decode base64 image: %w", err)
	}
	bmp, err := ui.DecodeBitmap(imgBytes)
	if err != nil {
		return nil, fmt.Errorf("decode bitmap: %w", err)
	}
	return bmp, nil
}

func (a *app) pluginComicHasPendingPrompt(p *pluginApp) bool {
	if p == nil || !p.hasCap(plugin.CapComicSources) {
		return false
	}
	mgr := pluginComicManager(p)
	return mgr != nil && len(mgr.PendingPrompts()) > 0
}

func (a *app) pluginComicCancelActivePrompt(p *pluginApp) bool {
	if p == nil || !p.hasCap(plugin.CapComicSources) {
		return false
	}
	mgr := pluginComicManager(p)
	if mgr == nil {
		return false
	}
	prompts := mgr.PendingPrompts()
	if len(prompts) == 0 {
		return false
	}
	_ = mgr.RespondPrompt(prompts[0].ID, comic.PromptReply{Cancelled: true})
	p.comic.sources.prompt = pluginComicPromptState{}
	return true
}

func (a *app) pluginComicDialogs(c *ui.Context, p *pluginApp) bool {
	if p == nil || !p.hasCap(plugin.CapComicSources) {
		return false
	}
	a.pluginComicDrainNotices(p)
	if mgr := pluginComicManager(p); mgr != nil {
		if prompts := mgr.PendingPrompts(); len(prompts) > 0 {
			a.pluginComicPromptDialog(c, p, mgr, prompts[0])
			return true
		}
	}
	if p.comic.sources.webModal != nil {
		a.pluginComicWebModalDialog(c, p)
		return true
	}
	if p.comic.sourcesOpen {
		a.pluginComicSourcesDialog(c, p)
		return true
	}
	return a.pluginComicLocalDialogs(c, p)
}

func (a *app) pluginComicPromptDialog(c *ui.Context, p *pluginApp, mgr *comic.Manager, req comic.PromptRequest) {
	ps := &p.comic.sources.prompt
	if ps.activeID != req.ID {
		ps.activeID = req.ID
		ps.inputDraft = ""
		ps.imageURL = req.ImageDataURL
		ps.imageBmp = nil
		ps.imageErr = ""
		if strings.TrimSpace(req.ImageDataURL) != "" {
			bmp, err := decodeComicDataURLBitmap(req.ImageDataURL)
			if err != nil {
				ps.imageErr = err.Error()
			} else {
				ps.imageBmp = bmp
			}
		}
	}

	open := true
	responded := false
	key := "pl-" + p.id + "-comic-prompt-" + req.ID
	panelW, panelH, topPad := dialogSafeSize(c, 460, 540, 32, 48)
	title := strings.TrimSpace(req.Title)

	ui.DialogBase(c.Key(key), &open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.56))
		if topPad > 0 {
			back.Padding(topPad, 0, 16, 0)
		}
		panel.Width(panelW).MaxHeight(panelH).Padding(18, 20).Gap(12).Radius(16).
			Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 24, 64, -12, pal.cardShadow).Label(tl("漫源交互"))
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).FillWidth().Background(ui.Transparent).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				// Header row.
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if title != "" {
						rawText(c, title).FontSize(16).FontWeight(boldWeight(700)).TextColor(pal.strong).Grow(1).Shrink(1).MinWidth(0)
					} else {
						ui.Text(c, tl("漫源交互")).FontSize(16).FontWeight(boldWeight(700)).TextColor(pal.strong).Grow(1)
					}
					if srcName := strings.TrimSpace(req.SourceName); srcName != "" {
						rawText(c, srcName).FontSize(11.5).TextColor(pal.muted).SingleLine()
					}
					if iconButton(c.Key(key+"-close"), iconClose, 15, pal.muted, "关闭").Clicked() {
						open = false
					}
				})

				// Optional message / retry error hint.
				if msg := strings.TrimSpace(req.Message); msg != "" {
					rawText(c, msg).FontSize(13).LineHeight(1.45).TextColor(pal.muted)
				}

				// Optional CAPTCHA image preview on white surface for dark-ink legibility.
				if strings.TrimSpace(req.ImageDataURL) != "" {
					if ps.imageBmp != nil {
						bw, bh := ps.imageBmp.Size()
						imgW := min(float32(360), max(float32(160), float32(bw)))
						imgH := float32(120)
						if bw > 0 && bh > 0 {
							imgH = min(float32(180), max(float32(64), imgW*float32(bh)/float32(bw)))
						}
						ui.Row(c.Key(key+"-img-wrap")).FillWidth().Padding(10, 12).Radius(10).Center().
							Background(ui.Hex("#ffffff")).Border(1, pal.hairline).Children(func() {
							ui.Image(c, ps.imageBmp).Width(imgW).Height(imgH).Fit(ui.Contain)
						})
					} else if ps.imageErr != "" {
						ui.Text(c, tl("验证码图片解码失败")).FontSize(12).TextColor(pal.accent)
					}
				}

				switch strings.ToLower(strings.TrimSpace(req.Kind)) {
				case "select":
					ui.Scroll(c.Key(key+"-opts")).FillWidth().MaxHeight(max(140, panelH-190)).Gap(6).
						TrackScroll(&ps.optScroll).Children(func() {
						for i, opt := range req.Options {
							idx := i
							optLbl := opt
							active := idx == req.InitialIndex
							btn := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt:%d", key, idx))).
								FillWidth().Height(36).PaddingX(12).Radius(9).AlignItems(ui.Center).
								FocusRing(false).Label(rawStr(optLbl)).
								Background(onOff(active, pal.accent.Alpha(0.16), pal.pillBg)).
								Border(1, onOff(active, pal.accent.Alpha(0.45), pal.pillBorder))
							btn.Children(func() {
								rawText(c, optLbl).FontSize(13).FontWeight(boldWeight(onOff(active, 600, 500))).
									TextColor(onOff(active, pal.accent, pal.text)).SingleLine().Shrink(1).MinWidth(0)
							})
							if btn.Clicked() {
								_ = mgr.RespondPrompt(req.ID, comic.PromptReply{Index: idx})
								*ps = pluginComicPromptState{}
								responded = true
							}
						}
					})
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						if ui.Button(c.Key(key+"-cancel"), tl("取消")).Clicked() {
							open = false
						}
					})

				default: // "input"
					in := ui.TextInput(c.Key(key+"-input"), &ps.inputDraft).Bind(&ps.inputBox).
						FillWidth().Height(36).Placeholder(tl("请输入内容或验证码…")).Label(tl("弹窗输入框"))
					submit := in.Submitted()
					ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
						if ui.Button(c.Key(key+"-cancel"), tl("取消")).Clicked() {
							open = false
						}
						if ui.Button(c.Key(key+"-submit"), tl("提交")).Clicked() {
							submit = true
						}
					})
					if submit {
						val := ps.inputDraft
						_ = mgr.RespondPrompt(req.ID, comic.PromptReply{Value: val})
						*ps = pluginComicPromptState{}
						responded = true
					}
				}
			})
		})
	})

	if !open && !responded {
		_ = mgr.RespondPrompt(req.ID, comic.PromptReply{Cancelled: true})
		*ps = pluginComicPromptState{}
	}
}

// comicSourceKeys returns keys of installed sources (used in tests and helpers).
func comicSourceKeys(sources []comic.SourceMeta) []string {
	out := make([]string, 0, len(sources))
	for _, s := range sources {
		if !slices.Contains(out, s.Key) {
			out = append(out, s.Key)
		}
	}
	return out
}
