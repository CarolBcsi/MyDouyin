package core

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"douyin/internal/media"
	"douyin/internal/tvbox"
)

// --- detail ---

func (t *tvboxMode) Detail(ctx context.Context, q DetailQuery) (Detail, error) {
	siteKey, vodID, err := splitTVBoxID(q.ID, q.SiteKey)
	if err != nil {
		return Detail{}, err
	}
	switch {
	case strings.HasPrefix(siteKey, tvboxLivePrefix):
		return t.liveDetail(ctx, siteKey, vodID)
	case strings.HasPrefix(siteKey, tvboxRemotePrefix):
		return t.diskDetail(strings.TrimPrefix(siteKey, tvboxRemotePrefix), vodID)
	}
	var site tvbox.Site
	var d *tvbox.VodDetail
	if strings.HasPrefix(siteKey, tvboxSearchPrefix) {
		site, vodID, d, err = t.openTitle(ctx, vodID)
	} else {
		site, vodID, d, err = t.openVod(ctx, tvboxID(siteKey, vodID))
	}
	if err != nil {
		return t.titleDetail(ctx, q.ID, err)
	}
	id := tvboxID(site.Key, vodID)
	t.openedTitle(id)
	title, _ := t.titleOf(id)
	v := d.Vod
	v.SiteKey, v.SiteName = site.Key, tvFirst(v.SiteName, site.Name)
	out := Detail{
		Card: t.vodCard(v), Description: v.Content, Tags: tvboxSplit(v.TypeName), Year: v.Year, Area: v.Area,
		Actors: tvboxSplit(v.Actor), Routes: tvboxRoutes(d.Routes), Related: []MediaCard{},
		CanCollect: true, Collected: t.store.IsFavorite(site.Key, vodID), Sources: title.sources(id),
	}
	ri, ei, pos := tvbox.PickDefaultRoute(d.Routes, ""), 0, 0
	if h, ok := t.store.LookupHistory(site.Key, vodID); ok {
		ri = tvbox.PickDefaultRoute(d.Routes, h.RouteFlag)
		if ri < len(d.Routes) && h.EpisodeIdx >= 0 && h.EpisodeIdx < len(d.Routes[ri].Episodes) {
			ei, pos = h.EpisodeIdx, int(h.Position.Seconds())
		}
	}
	if ri < len(out.Routes) {
		out.ResumeRouteID, out.ResumeEpisodeIndex, out.ResumePositionSec = out.Routes[ri].ID, ei, pos
		out.Card.TotalEpisodes = len(out.Routes[ri].Episodes)
	}
	return out, nil
}

// vodDetail is site's detail of vodID, kept a while: play asks for it again.
func (t *tvboxMode) vodDetail(ctx context.Context, site tvbox.Site, vodID string) (*tvbox.VodDetail, error) {
	key := tvboxID(site.Key, vodID)
	t.mu.Lock()
	c, ok := t.details[key]
	t.mu.Unlock()
	if ok && time.Since(c.at) < tvboxCacheTTL {
		return c.d, nil
	}
	ctx, cancel := context.WithTimeout(ctx, siteTimeout(site))
	defer cancel()
	relay := t.relayQR(site, "")
	d, err := t.svc.Detail(ctx, site, vodID)
	relay.stop()
	if err == nil && d == nil {
		err = tvbox.ErrNoPlayableURL
	}
	if err != nil {
		return nil, t.siteErr(site, err)
	}
	if len(d.Routes) == 0 || len(d.Routes[tvbox.PickDefaultRoute(d.Routes, "")].Episodes) == 0 {
		if site.Type == tvbox.SiteSpider {
			return nil, ErrUnsupported("片源未返回剧集。若是网盘资源，请在配置中心登录对应网盘后重试。")
		}
		return nil, ErrUnsupported("这部影片没有可播放的剧集")
	}
	t.mu.Lock()
	if len(t.details) >= tvboxDetailCache {
		var oldest string
		for k, v := range t.details {
			if oldest == "" || v.at.Before(t.details[oldest].at) {
				oldest = k
			}
		}
		delete(t.details, oldest)
	}
	t.details[key] = tvboxDetail{d: d, at: time.Now()}
	t.mu.Unlock()
	return d, nil
}

func tvboxSplit(s string) []string {
	out := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '，' || r == '/' || r == '、' || r == ' ' || r == '|'
	})
	if out == nil {
		return []string{}
	}
	return out
}

func tvboxRoutes(routes []tvbox.PlayRoute) []Route {
	out := make([]Route, 0, len(routes))
	for i, r := range routes {
		rt := Route{ID: "route-" + strconv.Itoa(i), Name: tvFirst(r.Flag, fmt.Sprintf("线路 %d", i+1)), Episodes: make([]Episode, 0, len(r.Episodes))}
		for j, ep := range r.Episodes {
			rt.Episodes = append(rt.Episodes, Episode{Index: j, ID: strconv.Itoa(j), Title: tvFirst(ep.Name, fmt.Sprintf("第%d集", j+1)), Extra: map[string]any{}})
		}
		out = append(out, rt)
	}
	return out
}

func (t *tvboxMode) diskDetail(libID, filePath string) (Detail, error) {
	lib, ok := t.library(libID)
	if !ok {
		return Detail{}, errNotFound("网盘已被移除")
	}
	card := t.diskCard(lib, filePath)
	out := Detail{
		Card: card, Tags: []string{}, Actors: []string{}, Related: []MediaCard{},
		Routes:        []Route{{ID: "route-0", Name: lib.Kind.Label(), Episodes: []Episode{{Index: 0, ID: "0", Title: path.Base(filePath), Extra: map[string]any{}}}}},
		ResumeRouteID: "route-0", CanCollect: true, Collected: t.store.IsFavorite(tvboxRemotePrefix+lib.ID, filePath),
	}
	if h, ok := t.store.LookupHistory(tvboxRemotePrefix+lib.ID, filePath); ok {
		out.ResumePositionSec = int(h.Position.Seconds())
	}
	return out, nil
}

func (t *tvboxMode) diskCard(lib tvbox.RemoteLibrary, filePath string) MediaCard {
	name := path.Base(filePath)
	return MediaCard{
		Source: ModeTVBox, ID: tvboxID(tvboxRemotePrefix+lib.ID, filePath), Title: strings.TrimSuffix(name, path.Ext(name)),
		Subtitle: lib.Name, Author: lib.Name, AuthorID: tvboxRemotePrefix + lib.ID, CoverFormat: "auto", Aspect: Aspect16x9,
		Extra: map[string]any{"sourceId": lib.ID, "path": filePath},
	}
}

func (t *tvboxMode) library(id string) (tvbox.RemoteLibrary, bool) {
	libs := t.store.LoadState().Libraries
	for _, l := range libs {
		if l.ID == id {
			return l, true
		}
	}
	if id == "" && len(libs) > 0 {
		return libs[0], true
	}
	return tvbox.RemoteLibrary{}, false
}

// --- play ---

func (t *tvboxMode) Play(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
	started := time.Now()
	id, line, elsewhere := cutSourceRoute(req.RouteID)
	if !elsewhere {
		id = req.ID
	}
	siteKey, vodID, err := splitTVBoxID(id, "")
	if err != nil {
		return PlaySession{}, err
	}
	switch {
	case strings.HasPrefix(siteKey, tvboxLivePrefix):
		return t.playLive(ctx, scope, req, siteKey, vodID)
	case strings.HasPrefix(siteKey, tvboxRemotePrefix):
		return t.playDisk(ctx, scope, strings.TrimPrefix(siteKey, tvboxRemotePrefix), vodID)
	}
	ei := req.EpisodeIndex
	if n, err := strconv.Atoi(req.EpisodeID); err == nil {
		ei = n
	}
	from, _ := t.titleOf(id)
	picked := elsewhere && line == "" // by hand just now: what it says is the answer
	var site tvbox.Site
	var d *tvbox.VodDetail
	if strings.HasPrefix(siteKey, tvboxSearchPrefix) {
		site, vodID, d, err = t.openTitle(ctx, vodID)
	} else {
		site, vodID, d, err = t.openVod(ctx, id)
	}
	var s PlaySession
	if err == nil {
		id = tvboxID(site.Key, vodID)
		if picked && from.active != "" && from.active != id {
			ei = t.sameTitleEpisode(from.active, d, t.lineOf(id, d, line), ei)
		}
		s, err = t.playVod(ctx, scope, site, vodID, d, line, ei, req.Quality, time.Now())
	}
	if err != nil {
		var none *tvboxTitleError
		if picked || errors.As(err, &none) {
			return PlaySession{}, err
		}
		other, ok := t.playElsewhere(ctx, scope, id, ei, started)
		if !ok {
			return PlaySession{}, err
		}
		s = other
	}
	t.openedTitle(s.ID)
	t.nameRoutes(&s, req.ID)
	return s, nil
}

// lineOf is the line of id's film a play takes: the one named, the one last
// watched, or the best.
func (t *tvboxMode) lineOf(id string, d *tvbox.VodDetail, line string) int {
	siteKey, vodID, _ := splitTVBoxID(id, "")
	hist, _ := t.store.LookupHistory(siteKey, vodID)
	return tvboxRouteIndex(d.Routes, line, hist.RouteFlag)
}

// playElsewhere plays episode ei of the film id, which did not open, on
// another site its title is on. A netdisk's line is left out, as in nextLine.
func (t *tvboxMode) playElsewhere(ctx context.Context, scope *PlayScope, id string, ei int, started time.Time) (PlaySession, bool) {
	title, ok := t.titleOf(id)
	if !ok || !title.named {
		return PlaySession{}, false
	}
	for _, v := range title.hits {
		other := vodCardID(v)
		if other == id {
			continue
		}
		if ctx.Err() != nil || time.Since(started) > tvboxLineBudget {
			break
		}
		site, vod, d, err := t.openVod(ctx, other)
		if err != nil {
			continue
		}
		ri := t.lineOf(other, d, "")
		if tvbox.NetdiskLine(d.Routes[ri].Flag) {
			continue
		}
		s, err := t.playVod(ctx, scope, site, vod, d, "", t.sameTitleEpisode(id, d, ri, ei), "", started)
		if err == nil {
			t.e.events.Emit(EvToast, map[string]string{"message": "原片源打不开，已换到「" + tvFirst(v.SiteName, site.Name) + "」", "level": "info"})
			return s, true
		}
	}
	return PlaySession{}, false
}

// nameRoutes lists the title's other sites after s's lines. A client asks for
// the next episode under the id it opened, asked, with the active route's: on
// another site than that, the route's id names the film too.
func (t *tvboxMode) nameRoutes(s *PlaySession, asked string) {
	if s.ID != asked {
		for i := range s.Routes {
			s.Routes[i].ID = tvboxSourceRoute + s.ID + "#" + s.Routes[i].ID
		}
	}
	title, _ := t.titleOf(s.ID)
	for _, src := range title.sources(s.ID) {
		if !src.Active {
			s.Routes = append(s.Routes, RouteRef{ID: tvboxSourceRoute + src.ID, Name: "片源 · " + src.Name})
		}
	}
}

// playVod plays episode ei of a site's film on line, or on the line last
// watched.
func (t *tvboxMode) playVod(ctx context.Context, scope *PlayScope, site tvbox.Site, vodID string, d *tvbox.VodDetail, line string, ei int, quality string, started time.Time) (PlaySession, error) {
	hist, seen := t.store.LookupHistory(site.Key, vodID)
	ri := tvboxRouteIndex(d.Routes, line, hist.RouteFlag)
	if ei < 0 || ei >= len(d.Routes[ri].Episodes) {
		return PlaySession{}, errBadRequest("这条线路没有第 " + strconv.Itoa(ei+1) + " 集")
	}
	res, ri, err := t.resolve(ctx, site, d.Routes, ri, ei)
	if err != nil {
		return PlaySession{}, err
	}
	if res.Message != "" {
		t.e.events.Emit(EvToast, map[string]string{"message": res.Message, "level": "info"})
	}
	route := d.Routes[ri]
	ep := route.Episodes[min(ei, len(route.Episodes)-1)]
	u, qualities, err := t.openStream(ctx, scope, res, quality)
	if err != nil {
		var alt *tvbox.PlayResult
		alt, ri, ei, u, qualities = t.nextLine(ctx, scope, site, d.Routes, ri, ei, started)
		if alt == nil {
			return PlaySession{}, err
		}
		res, route = alt, d.Routes[ri]
		ep = route.Episodes[ei]
		t.e.events.Emit(EvToast, map[string]string{"message": "原线路打不开，已换到「" + tvFirst(route.Flag, fmt.Sprintf("线路 %d", ri+1)) + "」", "level": "info"})
	}
	v := d.Vod
	s := PlaySession{
		ID: tvboxID(site.Key, vodID), Title: v.Title, Subtitle: tvJoin(ep.Name, route.Flag), Author: site.Name,
		Cover: t.e.ImageURL(ModeTVBox, v.CoverURL), AspectRatio: 16.0 / 9, StreamURL: u, StreamType: tvboxStreamType(u),
		Headers: map[string]string{}, Qualities: qualities, Episodes: tvboxRoutes([]tvbox.PlayRoute{route})[0].Episodes,
		CurrentEpisodeIndex: ei, Subtitles: t.subtitles(scope, res), Danmaku: DanmakuInfo{Mode: "vod"},
		Actions: PlayActions{CanCollect: true, Collected: t.store.IsFavorite(site.Key, vodID)},
	}
	for i, r := range d.Routes {
		s.Routes = append(s.Routes, RouteRef{ID: "route-" + strconv.Itoa(i), Name: tvFirst(r.Flag, fmt.Sprintf("线路 %d", i+1)), Active: i == ri})
	}
	if seen && hist.EpisodeIdx == ei && (hist.Duration == 0 || hist.Position < hist.Duration-15*time.Second) {
		s.ResumePositionSec = int(hist.Position.Seconds())
	}
	rule := t.store.GetSkipRule(site.Key, vodID)
	s.SkipIntroSec, s.SkipOutroSec = rule.IntroSec, rule.OutroSec
	t.remember(scope, tvboxSession{siteName: site.Name, flag: route.Flag, epName: ep.Name, title: v.Title, cover: v.CoverURL})
	return s, nil
}

// openStream exposes the picked quality of res to the client.
func (t *tvboxMode) openStream(ctx context.Context, scope *PlayScope, res *tvbox.PlayResult, quality string) (string, []Quality, error) {
	src, qualities := tvboxStream(res, quality)
	opts := media.StreamOptions{Headers: res.Headers, Client: t.svc.MediaClient(), FilterAds: t.store.LoadState().AdsFiltered()}
	u, err := scope.Stream(ctx, src, opts, true)
	if err != nil {
		return "", nil, t.streamErr(src, err)
	}
	return u, qualities, nil
}

// nextLine opens the same episode on another route once route ri's stream did
// not open, as the desktop's 自动换线路 does (#1064, #1411). Only routes with
// direct addresses are tried, as in resolve: a netdisk route could ask for a
// scan. The result is nil when none opens.
func (t *tvboxMode) nextLine(ctx context.Context, scope *PlayScope, site tvbox.Site, routes []tvbox.PlayRoute, ri, ei int, started time.Time) (*tvbox.PlayResult, int, int, string, []Quality) {
	for off := 1; off < len(routes); off++ {
		i := (ri + off) % len(routes)
		n := sameEpisode(routes[ri].Episodes, routes[i].Episodes, ei)
		if n < 0 || !tvbox.IsDirectMediaURL(routes[i].Episodes[n].URL) {
			continue
		}
		if ctx.Err() != nil || time.Since(started) > tvboxLineBudget {
			break
		}
		res, err := t.play(ctx, site, routes[i], n)
		if err != nil || res.URL == "" || res.Parse && !tvbox.IsDirectMediaURL(res.URL) {
			continue
		}
		if u, qualities, err := t.openStream(ctx, scope, res, ""); err == nil {
			return res, i, n, u, qualities
		}
	}
	return nil, ri, ei, "", nil
}

var tvboxEpisodeNumber = regexp.MustCompile(`\d+`)

// sameEpisode is where other has episode ei of eps, or -1. Routes may leave
// episodes out, so it goes by the name, or by the one number in it.
func sameEpisode(eps, other []tvbox.Episode, ei int) int {
	if ei >= len(eps) {
		return -1
	}
	if len(eps) == 1 && len(other) == 1 {
		return 0 // a film, 正片 on one route and HD on the next
	}
	key := func(name string) string {
		if n := tvboxEpisodeNumber.FindAllString(name, -1); len(n) == 1 {
			return strings.TrimLeft(n[0], "0")
		}
		return strings.TrimSpace(name)
	}
	want, found := key(eps[ei].Name), -1
	for i, ep := range other {
		if want == "" || key(ep.Name) != want {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = i
	}
	return found
}

// streamErr is why src, the stream a site handed out, did not open. A
// loopback address names a service on the machine whose Android source engine
// ran the site, such as a netdisk spider's proxy on 6677 (#312) or the ad
// filter on 9978 that ordinary playlists go through (#1411): with no engine
// here nothing serves it, and with a paired one the companion relays it, so
// its failure is the companion's or, behind it, the video host's.
func (t *tvboxMode) streamErr(src string, err error) error {
	port, loopback := tvbox.LoopbackPort(src)
	engine := t.svc.CompanionStatus().BaseURL
	_, localEngine := tvbox.LoopbackPort(engine)
	var dial *net.OpError
	switch {
	case !loopback || localEngine:
		return ErrUpstream(fmt.Errorf("视频流打不开：%w", err))
	case t.localOnly():
		return ErrUpstream(fmt.Errorf("本机 T3 片源的视频代理（端口 %s）没有取到视频，请重试或换一条线路：%w", port, err))
	case engine == "":
		return ErrNeedCompanion("这条线路的视频要由安卓源引擎在本机 127.0.0.1:" + port + " 提供，这台设备上没有安卓源引擎：" +
			"请在电脑上打开 MyDouyin 的客厅伴侣服务、开启安卓源引擎并与电视配对后再播，或到电脑端观看")
	case errors.As(err, &dial):
		return &Error{Status: http.StatusBadGateway, Code: "upstream", Action: ActionRetry,
			Message: "连不上已配对的伴侣：这条线路的视频要经电脑或 NAS 上的安卓源引擎转来，请确认伴侣正在运行、和这台设备在同一局域网后重试"}
	case errors.Is(err, media.ErrSourceForbidden):
		return &Error{Status: http.StatusBadGateway, Code: "upstream", Action: ActionRetry,
			Message: "伴侣没有放行这条线路的视频（端口 " + port + "）：请把电脑端或 Docker 伴侣升级到最新版后重试，还不行就换一条线路"}
	}
	from := ""
	if u, perr := url.Parse(src); perr == nil {
		if inner, perr := url.Parse(u.Query().Get("url")); perr == nil && inner.Hostname() != "" {
			from = " " + inner.Hostname()
		}
	}
	return &Error{Status: http.StatusBadGateway, Code: "upstream", Action: ActionRetry,
		Message: "这条线路的视频源" + from + " 现在打不开：伴侣的安卓源引擎（端口 " + port + "）没有取到视频，可能是源站失效，或伴侣所在的网络连不上它。换一条线路或换一个站点试试"}
}

// tvboxRouteIndex is the route asked for (route-N, or its flag), else the
// one last watched, else the best direct one.
func tvboxRouteIndex(routes []tvbox.PlayRoute, id, lastFlag string) int {
	if n, ok := strings.CutPrefix(id, "route-"); ok {
		if i, err := strconv.Atoi(n); err == nil && i >= 0 && i < len(routes) && len(routes[i].Episodes) > 0 {
			return i
		}
	}
	if id != "" {
		lastFlag = id
	}
	return tvbox.PickDefaultRoute(routes, lastFlag)
}

// resolve asks site for episode ei of route ri. A route whose address needs
// a web parse gives way, as on the desktop, to one with direct addresses.
func (t *tvboxMode) resolve(ctx context.Context, site tvbox.Site, routes []tvbox.PlayRoute, ri, ei int) (*tvbox.PlayResult, int, error) {
	res, err := t.play(ctx, site, routes[ri], ei)
	if err != nil {
		return nil, ri, err
	}
	if res.URL != "" && (!res.Parse || tvbox.IsDirectMediaURL(res.URL)) {
		return res, ri, nil
	}
	for i, r := range routes {
		if i != ri && len(r.Episodes) > 0 && tvbox.IsDirectMediaURL(r.Episodes[0].URL) {
			if alt, err := t.play(ctx, site, r, min(ei, len(r.Episodes)-1)); err == nil && alt.URL != "" {
				return alt, i, nil
			}
		}
	}
	if res.URL == "" {
		return nil, ri, tvboxErr(tvbox.ErrNoPlayableURL)
	}
	return nil, ri, tvboxErr(tvbox.ErrNeedWebSniff)
}

func (t *tvboxMode) play(ctx context.Context, site tvbox.Site, route tvbox.PlayRoute, ei int) (*tvbox.PlayResult, error) {
	pctx, cancel := context.WithTimeout(ctx, siteTimeout(site))
	defer cancel()
	relay, asked := t.relayQR(site, ""), time.Now()
	res, err := t.svc.Play(pctx, site, route.Flag, route.Episodes[ei].URL)
	relay.stop()
	scan := relay.shown.Load()
	// An answer this fast left nobody the time to scan, whatever code showed:
	// the engine replays the one just missed.
	if unscanned(err) && time.Since(asked) < tvboxCodeWait && fullTVBoxClient(ctx) {
		if r, e, ok := t.playAfterLogin(ctx, site, route, ei); ok {
			res, err, scan = r, e, true
		}
	}
	if err != nil && scan && ctx.Err() == nil {
		err = fmt.Errorf("%w: %w", tvbox.ErrNeedInteraction, err) // the code was left unscanned
	}
	if err == nil && res == nil {
		err = tvbox.ErrNoPlayableURL
	}
	if err != nil {
		return nil, t.siteErr(site, err)
	}
	return res, nil
}

// tvboxStream is the address to open, the quality picked by its index in
// res.Streams, and the qualities to pick from.
func tvboxStream(res *tvbox.PlayResult, quality string) (string, []Quality) {
	pick := 0
	if n, err := strconv.Atoi(quality); err == nil && n >= 0 && n < len(res.Streams) && res.Streams[n].URL != "" {
		pick = n
	}
	qs := make([]Quality, 0, len(res.Streams))
	for i, st := range res.Streams {
		qs = append(qs, Quality{ID: strconv.Itoa(i), Label: tvFirst(st.Label, fmt.Sprintf("画质 %d", i+1)), Active: i == pick})
	}
	if pick < len(res.Streams) && res.Streams[pick].URL != "" {
		return res.Streams[pick].URL, qs
	}
	return res.URL, qs
}

// tvboxStreamType is what the proxy serves, which its address's extension
// tells.
func tvboxStreamType(proxied string) string {
	p := proxied
	if u, err := url.Parse(proxied); err == nil {
		p = u.Path
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".m3u8":
		return "hls"
	case ".mpd":
		return "dash"
	}
	return "progressive"
}

// subtitles registers res's external tracks as WebVTT, whatever their
// format (the client parses SRT, VTT and ASS into cues).
func (t *tvboxMode) subtitles(scope *PlayScope, res *tvbox.PlayResult) []Subtitle {
	out := make([]Subtitle, 0, len(res.Subs))
	for i, track := range res.Subs {
		headers := res.Headers
		fetch := func(ctx context.Context) (string, error) {
			cues, err := t.svc.FetchSubtitle(ctx, track, headers)
			if err != nil {
				return "", ErrUpstream(err)
			}
			return tvboxVTT(cues), nil
		}
		out = append(out, Subtitle{
			ID: strconv.Itoa(i), Label: tvFirst(track.Name, track.Lang, fmt.Sprintf("字幕 %d", i+1)), Lang: track.Lang,
			URL: scope.Subtitle("vtt", fetch), Format: "vtt",
		})
	}
	return out
}

func tvboxVTT(cues []tvbox.SubtitleCue) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, c := range cues {
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", tvboxVTTTime(c.Start), tvboxVTTTime(c.End), c.Text)
	}
	return b.String()
}

func tvboxVTTTime(d time.Duration) string {
	ms := d.Milliseconds()
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3600000, ms/60000%60, ms/1000%60, ms%1000)
}

func (t *tvboxMode) playDisk(ctx context.Context, scope *PlayScope, libID, filePath string) (PlaySession, error) {
	lib, ok := t.library(libID)
	if !ok {
		return PlaySession{}, errNotFound("网盘已被移除")
	}
	rctx, cancel := context.WithTimeout(ctx, tvboxRequestTimeout)
	r, err := t.svc.PlayRemote(rctx, lib, filePath)
	cancel()
	if err != nil {
		return PlaySession{}, tvboxErr(err)
	}
	res := &tvbox.PlayResult{URL: r.URL, Headers: r.Headers, Subs: r.Subs}
	opts := media.StreamOptions{Headers: r.Headers, Client: t.svc.MediaClient(), FilterAds: t.store.LoadState().AdsFiltered()}
	u, err := scope.Stream(ctx, r.URL, opts, true)
	if err != nil {
		return PlaySession{}, ErrUpstream(fmt.Errorf("视频流打不开：%w", err))
	}
	card := t.diskCard(lib, filePath)
	key := tvboxRemotePrefix + lib.ID
	s := PlaySession{
		ID: card.ID, Title: card.Title, Subtitle: lib.Name, Author: lib.Name, AspectRatio: 16.0 / 9,
		StreamURL: u, StreamType: tvboxStreamType(u), Headers: map[string]string{}, Qualities: []Quality{},
		Routes: []RouteRef{{ID: "route-0", Name: lib.Kind.Label(), Active: true}}, Episodes: []Episode{},
		Subtitles: t.subtitles(scope, res), Danmaku: DanmakuInfo{Mode: "vod"},
		Actions: PlayActions{CanCollect: true, Collected: t.store.IsFavorite(key, filePath)},
	}
	if h, ok := t.store.LookupHistory(key, filePath); ok {
		s.ResumePositionSec = int(h.Position.Seconds())
	}
	rule := t.store.GetSkipRule(key, filePath)
	s.SkipIntroSec, s.SkipOutroSec = rule.IntroSec, rule.OutroSec
	t.remember(scope, tvboxSession{siteName: lib.Name, flag: lib.Kind.Label(), epName: path.Base(filePath), title: card.Title})
	return s, nil
}

// SetSkip keeps the intro and outro to skip in a film's episodes.
func (t *tvboxMode) SetSkip(in TVSkipRule) error {
	siteKey, vodID, err := splitTVBoxID(in.ID, "")
	if err != nil {
		return err
	}
	_, err = t.store.SetSkipRule(siteKey, vodID, tvbox.SkipRule{IntroSec: in.IntroSec, OutroSec: in.OutroSec})
	return err
}

func (t *tvboxMode) remember(scope *PlayScope, s tvboxSession) {
	t.mu.Lock()
	t.sessions[scope.id] = s
	t.mu.Unlock()
	scope.OnRelease(func() {
		t.mu.Lock()
		delete(t.sessions, scope.id)
		t.mu.Unlock()
	})
}

// Report keeps the TV's progress in MyTV's own history, which the desktop
// resumes from too.
func (t *tvboxMode) Report(_ context.Context, r ProgressReport) error {
	siteKey, vodID, err := splitTVBoxID(r.ID, "")
	if err != nil || strings.HasPrefix(siteKey, tvboxLivePrefix) || strings.HasPrefix(siteKey, tvboxSearchPrefix) {
		return nil
	}
	t.mu.Lock()
	s, streamed := t.sessions[r.SessionID]
	t.mu.Unlock()
	if !streamed { // a download plays no line: the one last streamed stays
		h, _ := t.store.LookupHistory(siteKey, vodID)
		s.flag, s.epName = h.RouteFlag, r.Card.Subtitle
	}
	return t.store.SaveHistory(tvbox.HistoryEntry{
		SiteKey: siteKey, SiteName: tvFirst(s.siteName, r.Card.Author), VodID: vodID,
		Title: tvFirst(s.title, r.Card.Title), CoverURL: tvFirst(s.cover, rawCover(r.Card.Cover)),
		RouteFlag: s.flag, EpisodeIdx: r.EpisodeIndex, EpisodeName: s.epName,
		Position: time.Duration(r.PositionSec) * time.Second, Duration: time.Duration(r.DurationSec) * time.Second,
		UpdatedAt: time.Now(),
	})
}

// Interact keeps favorites (collect) in MyTV's store.
func (t *tvboxMode) Interact(ctx context.Context, in Interaction) (PlayActions, error) {
	if in.Action != "collect" {
		return PlayActions{}, ErrUnsupported("MyTV 只能收藏")
	}
	siteKey, vodID, err := splitTVBoxID(in.ID, "")
	if err != nil {
		return PlayActions{}, err
	}
	if t.store.IsFavorite(siteKey, vodID) != in.On {
		e := tvbox.FavoriteEntry{SiteKey: siteKey, VodID: vodID, Title: vodID}
		t.mu.Lock()
		if c, ok := t.details[tvboxID(siteKey, vodID)]; ok {
			e.Title, e.CoverURL, e.Remarks, e.SiteName = c.d.Vod.Title, c.d.Vod.CoverURL, c.d.Vod.Remarks, c.d.Vod.SiteName
		}
		t.mu.Unlock()
		if _, err := t.store.ToggleFavorite(e); err != nil {
			return PlayActions{}, err
		}
	}
	return PlayActions{CanCollect: true, Collected: in.On}, nil
}
