package core

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"douyin/internal/bili"
	"douyin/internal/comic"
	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/plugin"
)

const (
	pluginPageSize            = 24
	pluginShortPageSize       = 12
	pluginAISearchTimeout     = 6 * time.Second
	pluginCoreLiveOpenTimeout = 12 * time.Second

	// Aspect1x1 is the square card shape used by audio / radio stations.
	Aspect1x1 = "1:1"
)

var (
	pluginCoreDirectOnce sync.Once
	pluginCoreDirectInst *http.Client
)

func pluginCoreDirectClient() *http.Client {
	pluginCoreDirectOnce.Do(func() {
		pluginCoreDirectInst = &http.Client{
			Transport: &http.Transport{
				Proxy: nil,
				DialContext: (&net.Dialer{
					Timeout:   2500 * time.Millisecond,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 5 * time.Second,
				MaxIdleConns:          32,
				MaxIdleConnsPerHost:   16,
				IdleConnTimeout:       60 * time.Second,
			},
		}
	})
	return pluginCoreDirectInst
}

func isDomesticPluginMediaHost(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || host == "localhost" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return false
	}
	if host == "cn" || strings.HasSuffix(host, ".cn") {
		return true
	}
	for _, suf := range []string{
		"qingting.fm",
		"myalicdn.com",
		"hndt.com",
		"xmcdn.com",
		"ximalaya.com",
		"fm891.net",
		"alicdn.com",
	} {
		if host == suf || strings.HasSuffix(host, "."+suf) {
			return true
		}
	}
	return false
}

func isLoopbackPluginMediaURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func openPluginCoreStream(ctx context.Context, scope *PlayScope, rawURL string, headers map[string]string, base *http.Client, seekable bool) (string, error) {
	if seekable || isLoopbackPluginMediaURL(rawURL) {
		return scope.Stream(ctx, rawURL, media.StreamOptions{Headers: headers, Client: base}, seekable)
	}
	direct := pluginCoreDirectClient()
	var clients []*http.Client
	if isDomesticPluginMediaHost(rawURL) {
		clients = []*http.Client{direct}
		if base != nil && base != direct {
			clients = append(clients, base)
		}
	} else {
		clients = []*http.Client{base}
		if base != direct {
			clients = append(clients, direct)
		}
	}
	var lastErr error
	for _, cl := range clients {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		attemptCtx, cancel := context.WithTimeout(ctx, pluginCoreLiveOpenTimeout)
		su, err := scope.Stream(attemptCtx, rawURL, media.StreamOptions{Headers: headers, Client: cl}, false)
		cancel()
		if err == nil {
			return su, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// PluginInfo summarizes an installed or built-in plugin on GET /api/v1/plugins.
type PluginInfo struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Label        string   `json:"label"`
	Version      string   `json:"version,omitempty"`
	Group        string   `json:"group"`
	AccentColor  string   `json:"accentColor"`
	IsVertical   bool     `json:"isVertical,omitempty"`
	Builtin      bool     `json:"builtin"`
	Capabilities []string `json:"capabilities"`
	IconURL      string   `json:"iconUrl,omitempty"`
	Layout       string   `json:"layout,omitempty"`
}

func toPluginInfo(m plugin.Manifest) PluginInfo {
	caps := slices.Clone(m.Capabilities)
	if caps == nil {
		caps = []string{}
	}
	iconURL := ""
	if len(m.PNGBytes) > 0 || len(m.IconBytes) > 0 {
		iconURL = "/api/v1/modes/" + m.ID + "/icon"
	}
	name := strings.TrimSpace(m.Name)
	label := strings.TrimSpace(m.Label)
	if name == "" {
		name = label
	}
	if label == "" {
		label = name
	}
	return PluginInfo{
		ID:           m.ID,
		Name:         name,
		Label:        label,
		Version:      m.Version,
		Group:        m.EffectiveGroup(),
		AccentColor:  m.EffectiveAccent(),
		IsVertical:   m.IsVertical,
		Builtin:      m.Builtin,
		Capabilities: caps,
		IconURL:      iconURL,
		Layout:       m.Layout,
	}
}

type pluginWorkBundle struct {
	Detail   plugin.WorkDetail
	Episodes []plugin.EpisodeItem
}

type pluginPlayMeta struct {
	counts       plugin.EpisodeCounts
	title        string
	posterURL    string
	contentKind  string
	kindLabel    string
	remarks      string
	episodeID    string
	episodeToken string
	episodeKey   string // plugin.EpisodeItem.HistoryKey, which episodeID, the stream's, may differ from
	episodeNum   int
	episodeTitle string
	providerID   string
	isLive       bool
}

type pluginPlaySession struct {
	variantID     string
	episodeID     string
	episodeToken  string
	playSessionID string
	mediaSourceID string
	lastPosSec    float64
	lastDurSec    float64
	stopped       bool
	isLive        bool
}

type pluginMode struct {
	base
	e    *env
	reg  *plugin.Registry
	mode Mode
	inst plugin.Instance

	bundles *adaptCache[pluginWorkBundle]
	danmaku *adaptCache[[]plugin.DanmakuItem]

	mu           sync.Mutex
	activePlays  map[string]pluginPlayMeta
	playSessions map[string]*pluginPlaySession
	private      map[string]ReadProgress // where books were read to in 无痕模式, by book
}

func newPluginMode(e *env, reg *plugin.Registry, id string) (adapter, error) {
	if reg == nil {
		return nil, errors.New("plugin registry not initialized")
	}
	inst, err := reg.Open(id)
	if err != nil {
		return nil, err
	}
	return &pluginMode{
		e:            e,
		reg:          reg,
		mode:         Mode(id),
		inst:         inst,
		bundles:      newAdaptCache[pluginWorkBundle](24),
		danmaku:      newAdaptCache[[]plugin.DanmakuItem](8),
		activePlays:  map[string]pluginPlayMeta{},
		playSessions: map[string]*pluginPlaySession{},
	}, nil
}

func (p *pluginMode) manifest() plugin.Manifest {
	if p.reg != nil {
		if m, ok := p.reg.Manifest(string(p.mode)); ok {
			return m
		}
	}
	return p.inst.Manifest()
}

func (p *pluginMode) hist() *plugin.HistoryStore {
	return p.inst.History()
}

func (p *pluginMode) label() string {
	m := p.manifest()
	return adaptFirst(m.Label, m.Name, string(p.mode))
}

func (p *pluginMode) Info(ctx context.Context) ModeInfo {
	m := p.manifest()
	return ModeInfo{
		Ready:      true,
		SignedIn:   p.Auth(ctx).SignedIn,
		NeedsLogin: false,
		NeedsProxy: strings.EqualFold(strings.TrimSpace(m.Network.ProxyPolicy), "proxy") && noOverseasProxy(p.e),
	}
}

func (p *pluginMode) SetProxy(raw string) error {
	proxyURL := strings.TrimSpace(raw)
	m := p.manifest()
	return p.inst.Reconfigure(plugin.RuntimeConfig{
		BaseURL:    m.Network.BaseURL,
		ProfileDir: p.e.profileDir,
		ProxyURL:   proxyURL,
		Direct:     m.DefaultDirect(proxyURL),
	})
}

func (p *pluginMode) Trim() {
	p.bundles.clear()
	p.danmaku.clear()
	p.mu.Lock()
	clear(p.activePlays)
	p.mu.Unlock()
}

func (p *pluginMode) Close() {
	if h := p.hist(); h != nil {
		_ = h.Flush()
	}
}

func (p *pluginMode) channelSpecs(ctx context.Context) ([]plugin.ChannelSpec, error) {
	specs, err := p.inst.Channels(ctx)
	if err != nil && !errors.Is(err, plugin.ErrUnsupported) {
		return nil, err
	}
	if len(specs) == 0 {
		specs = p.manifest().Channels
	}
	return specs, nil
}

func (p *pluginMode) Channels(ctx context.Context) ([]ChannelTab, error) {
	specs, err := p.channelSpecs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ChannelTab, 0, len(specs))
	for _, sp := range specs {
		kind := strings.TrimSpace(sp.Kind)
		if kind == "" {
			kind = "grid"
		} else if kind == "calendar" {
			kind = "shelves"
		}
		out = append(out, ChannelTab{
			ID:    sp.ID,
			Title: adaptFirst(sp.Title, sp.ID),
			Kind:  kind,
		})
	}
	if p.mode == "radio" {
		out = slices.Insert(out, min(1, len(out)), ChannelTab{ID: "mine", Title: "我的电台", Kind: "shelves"})
	}
	return out, nil
}

func (p *pluginMode) Feed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	if p.mode == "radio" && q.Channel == "mine" {
		return p.radioLibrary(ctx)
	}
	if id, ok := strings.CutPrefix(q.Channel, "author:"); ok {
		return p.authorFeed(ctx, id, q)
	}
	specs, err := p.channelSpecs(ctx)
	if err != nil {
		return FeedPage{}, err
	}
	chID := strings.TrimSpace(q.Channel)
	var chosen *plugin.ChannelSpec
	if chID == "" {
		if len(specs) > 0 {
			chosen = &specs[0]
		} else {
			return p.homeFeed(ctx, q.Cursor)
		}
	} else {
		for i := range specs {
			if specs[i].ID == chID {
				chosen = &specs[i]
				break
			}
		}
		if chosen == nil {
			if len(specs) == 0 && chID == "home" {
				return p.homeFeed(ctx, q.Cursor)
			}
			return FeedPage{}, errNotFound("未知频道：" + q.Channel)
		}
	}

	switch {
	case chosen.ID == "calendar" || chosen.Kind == "calendar":
		return p.calendarFeed(ctx, q)
	case (chosen.Kind == "short_feed" || chosen.ID == "short") && p.isSocialFeedLayout():
		return p.waterfallVideoFeed(ctx, *chosen, q)
	case chosen.Kind == "short_feed" || chosen.ID == "short":
		return p.shortFeed(ctx, q)
	case chosen.ID == "explore" && p.manifest().HasCapability(plugin.CapComic):
		if mp, ok := p.inst.(comic.ManagerProvider); ok {
			return p.comicExploreFeed(ctx, mp.ComicManager(), *chosen, q)
		}
		return p.catalogFeed(ctx, *chosen, q)
	case chosen.ID == "category" && p.manifest().HasCapability(plugin.CapComic):
		if mp, ok := p.inst.(comic.ManagerProvider); ok {
			return p.comicCategoryFeed(ctx, mp.ComicManager(), *chosen, q)
		}
		return p.catalogFeed(ctx, *chosen, q)
	case chosen.Kind == "shelves" || (chosen.ID == "home" && !p.isSocialFeedLayout()):
		return p.homeFeed(ctx, q.Cursor)
	default:
		return p.catalogFeed(ctx, *chosen, q)
	}
}

func (p *pluginMode) isSocialFeedLayout() bool {
	l := p.manifest().Layout
	return l == plugin.LayoutWaterfall || l == plugin.LayoutTimeline
}

func (p *pluginMode) isTimelineLayout() bool {
	return p.manifest().Layout == plugin.LayoutTimeline
}

func (p *pluginMode) isArticleFeedLayout() bool {
	return p.manifest().Layout == plugin.LayoutFeed
}

func (p *pluginMode) isAudioPlugin() bool {
	return p.manifest().IsAudio()
}

func (p *pluginMode) cardAspect(contentKind string) string {
	kind := strings.ToLower(strings.TrimSpace(contentKind))
	if kind == "short_drama" || p.manifest().IsVertical {
		return Aspect9x16
	}
	if kind == "radio" || p.isAudioPlugin() {
		return Aspect1x1
	}
	// A TV channel's poster is its wide logo frame.
	if kind == "tv_live" {
		return Aspect16x9
	}
	// A note community's covers are portrait; each card's own shape rides in posterAspect.
	if p.manifest().Layout == plugin.LayoutWaterfall {
		return Aspect3x4
	}
	if p.manifest().Layout == plugin.LayoutTimeline || p.isArticleFeedLayout() {
		return Aspect16x9
	}
	return Aspect2x3
}

func (p *pluginMode) homeFeed(ctx context.Context, cursor string) (FeedPage, error) {
	hf, err := p.inst.HomeFeed(ctx, cursor)
	if err != nil {
		return FeedPage{}, err
	}
	var out FeedPage
	for _, sec := range hf.Sections {
		// TV opens works only; a list card (a reader plugin's category) has no page there.
		sec.Cards = slices.DeleteFunc(slices.Clone(sec.Cards), func(c plugin.CatalogCard) bool { return c.ContentKind == plugin.ContentKindList })
		if len(sec.Cards) == 0 {
			continue
		}
		shelfAspect := p.cardAspect(sec.Cards[0].ContentKind)
		out.Shelves = append(out.Shelves, Shelf{
			ID:     adaptFirst(sec.ID, sec.Title),
			Title:  adaptFirst(sec.Title, sec.ID),
			Aspect: shelfAspect,
			Items:  p.catalogCards(sec.Cards),
		})
	}
	// A cursor that leads to itself is the end: the same page would come again.
	if hf.HasMore && hf.NextCursor != "" && hf.NextCursor != cursor {
		out.NextCursor = hf.NextCursor
		out.HasMore = true
	}
	return out, nil
}

func (p *pluginMode) shortFeed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	defaultSort := "latest"
	if opts := p.manifest().ShortSortOptions; len(opts) > 0 && strings.TrimSpace(opts[0].Value) != "" {
		defaultSort = strings.TrimSpace(opts[0].Value)
	}
	sortBy := adaptFirst(q.Filter.Get("sort"), defaultSort)
	sf, err := p.inst.ShortDramaFeed(ctx, sortBy, q.Cursor, pluginShortPageSize)
	if err != nil {
		return FeedPage{}, err
	}
	items := make([]MediaCard, 0, len(sf.Items))
	for _, it := range sf.Items {
		id := adaptFirst(it.Card.ID, it.Entry.Token)
		if id == "" {
			continue
		}
		rawCoverURL := p.posterURL(it.Card)
		items = append(items, MediaCard{
			Source:      p.mode,
			ID:          id,
			Title:       adaptFirst(it.Card.Title, it.Entry.DisplayName, id),
			Subtitle:    adaptFirst(it.Card.Remarks, it.Entry.DisplayName, pluginCardMeta(it.Card)),
			Author:      strings.Join(it.Card.Actors, " / "),
			Cover:       p.e.ImageURL(p.mode, rawCoverURL),
			CoverFormat: "auto",
			Aspect:      Aspect9x16,
			Badge:       adaptFirst(it.Card.Remarks, "短剧"),
			Score:       it.Card.Score,
			IsVertical:  true,
			Extra: map[string]any{
				"contentKind":  "short_drama",
				"token":        it.Entry.Token,
				"episodeId":    it.Entry.EpisodeID,
				"episodeTitle": it.Entry.DisplayName,
				"providerId":   it.Entry.ProviderID,
				"title":        it.Card.Title,
				"cover":        rawCoverURL,
			},
		})
	}
	out := FeedPage{Items: items}
	if sf.HasMore && sf.NextCursor != "" {
		out.NextCursor = sf.NextCursor
		out.HasMore = true
	}
	return out, nil
}

// waterfallVideoFeed is a note community's 视频 channel (#1100). The desktop's
// waterfall loads every channel through browseCatalog, where MyXHS falls back
// to the videos of 推荐 when the site hands a visitor an empty video feed; the
// shortDramaFeed hook has no fallback and left the phone's tab empty. Photo
// notes have no stream for the swipe player.
func (p *pluginMode) waterfallVideoFeed(ctx context.Context, spec plugin.ChannelSpec, q FeedQuery) (FeedPage, error) {
	pg, err := p.catalogFeed(ctx, spec, q)
	if err != nil {
		return FeedPage{}, err
	}
	pg.Filters = nil
	pg.Items = slices.DeleteFunc(pg.Items, func(c MediaCard) bool { return c.Extra["contentKind"] == plugin.ContentKindGallery })
	for i := range pg.Items {
		pg.Items[i].IsVertical = true
		pg.Items[i].Aspect = Aspect9x16
	}
	return pg, nil
}

func defaultPluginBrowseFilters() []FilterGroup {
	return []FilterGroup{
		{
			Key:   "sort",
			Label: "排序",
			Options: []FilterOption{
				{Value: "trending", Label: "近期热播"},
				{Value: "heat_desc", Label: "最高热度"},
				{Value: "updated_desc", Label: "最近更新"},
				{Value: "year_desc", Label: "最新年份"},
			},
		},
		{
			Key:   "area",
			Label: "地区",
			Options: []FilterOption{
				{Value: "", Label: "全部"},
				{Value: "中国大陆", Label: "中国大陆"},
				{Value: "中国香港", Label: "中国香港"},
				{Value: "中国台湾", Label: "中国台湾"},
				{Value: "美国", Label: "美国"},
				{Value: "日本", Label: "日本"},
				{Value: "韩国", Label: "韩国"},
				{Value: "英国", Label: "英国"},
			},
		},
		{
			Key:   "year",
			Label: "年份",
			Options: []FilterOption{
				{Value: "", Label: "全部"},
				{Value: "2026", Label: "2026"},
				{Value: "2025", Label: "2025"},
				{Value: "2024", Label: "2024"},
				{Value: "2023", Label: "2023"},
				{Value: "2022", Label: "2022"},
			},
		},
	}
}

func convertPluginFilters(in []plugin.FilterGroup) []FilterGroup {
	out := make([]FilterGroup, 0, len(in))
	for _, g := range in {
		opts := make([]FilterOption, 0, len(g.Options))
		for _, o := range g.Options {
			opts = append(opts, FilterOption{Value: o.Value, Label: o.Label})
		}
		out = append(out, FilterGroup{Key: g.Key, Label: g.Label, Options: opts})
	}
	return out
}

func pluginFilterVal(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "全部" {
		return ""
	}
	return v
}

func (p *pluginMode) catalogFiltersFor(spec plugin.ChannelSpec) []FilterGroup {
	if len(spec.Filters) > 0 {
		return convertPluginFilters(spec.Filters)
	}
	if p.manifest().HasCapability(plugin.CapComic) {
		return nil
	}
	if m := p.manifest(); len(m.CatalogFilters) > 0 {
		groups := convertPluginFilters(m.CatalogFilters)
		if spec.ID != "" && spec.ID != "catalog" {
			// When the channel tab itself selects a fixed content kind (such as
			// "movie" or "series"), omit the redundant "kind" filter group.
			filtered := make([]FilterGroup, 0, len(groups))
			for _, g := range groups {
				if g.Key == "kind" && slices.ContainsFunc(g.Options, func(o FilterOption) bool { return o.Value == spec.ID }) {
					continue
				}
				filtered = append(filtered, g)
			}
			return filtered
		}
		return groups
	}
	return defaultPluginBrowseFilters()
}

func (p *pluginMode) catalogFeed(ctx context.Context, spec plugin.ChannelSpec, q FeedQuery) (FeedPage, error) {
	page := max(1, adaptAtoi(q.Cursor))
	var filterMap map[string]string
	if len(q.Filter) > 0 {
		filterMap = make(map[string]string, len(q.Filter))
		for k := range q.Filter {
			if v := pluginFilterVal(q.Filter.Get(k)); v != "" {
				filterMap[k] = v
			}
		}
	}
	browseKind := spec.ID
	if browseKind == "catalog" {
		browseKind = pluginFilterVal(q.Filter.Get("kind"))
	}
	pg, err := p.inst.BrowseCatalog(ctx, plugin.BrowseQuery{
		Kind:    browseKind,
		Genre:   pluginFilterVal(q.Filter.Get("genre")),
		Area:    pluginFilterVal(q.Filter.Get("area")),
		Year:    pluginFilterVal(q.Filter.Get("year")),
		Sort:    adaptFirst(q.Filter.Get("sort"), "trending"),
		Page:    page,
		Limit:   pluginPageSize,
		Filters: filterMap,
	})
	if err != nil {
		return FeedPage{}, err
	}
	out := FeedPage{
		Filters: p.catalogFiltersFor(spec),
		Items:   p.catalogCards(pg.Cards),
	}
	if pg.HasMore {
		out.NextCursor = strconv.Itoa(page + 1)
		out.HasMore = true
	}
	return out, nil
}

func (p *pluginMode) calendarFeed(ctx context.Context, q FeedQuery) (FeedPage, error) {
	defaultKind := "all"
	if ks := p.manifest().CalendarKinds; len(ks) > 0 && strings.TrimSpace(ks[0].Value) != "" {
		defaultKind = strings.TrimSpace(ks[0].Value)
	}
	kind := adaptFirst(q.Filter.Get("kind"), defaultKind)
	days, err := p.inst.WatchCalendar(ctx, kind)
	if err != nil {
		return FeedPage{}, err
	}
	var out FeedPage
	for _, day := range days {
		if len(day.Cards) == 0 {
			continue
		}
		out.Shelves = append(out.Shelves, Shelf{
			ID:     adaptFirst(day.Day, day.Label),
			Title:  adaptFirst(day.Label, day.Day),
			Aspect: Aspect2x3,
			Items:  p.catalogCards(day.Cards),
		})
	}
	return out, nil
}

func (p *pluginMode) catalogCards(cs []plugin.CatalogCard) []MediaCard {
	out := make([]MediaCard, 0, len(cs))
	for _, c := range cs {
		if c.ID != "" {
			out = append(out, p.catalogCard(c))
		}
	}
	return out
}

func pluginCardMeta(c plugin.CatalogCard) string {
	var parts []string
	if c.KindLabel != "" {
		parts = append(parts, c.KindLabel)
	}
	if c.Year > 0 {
		parts = append(parts, strconv.Itoa(c.Year))
	}
	if a := strings.TrimSpace(c.Area); a != "" {
		parts = append(parts, a)
	}
	if len(c.Genres) > 0 {
		parts = append(parts, strings.Join(c.Genres[:min(2, len(c.Genres))], "/"))
	}
	return strings.Join(parts, " · ")
}

func (p *pluginMode) comicImageURL(ticket string) string {
	ticket = strings.TrimSpace(ticket)
	if ticket == "" {
		return ""
	}
	q := url.Values{"ticket": {ticket}}
	if p.e != nil && p.e.token != "" {
		q.Set("token", p.e.token)
	}
	base := ""
	if p.e != nil {
		base = p.e.apiBase
	}
	return base + "/api/v1/modes/" + string(p.mode) + "/comic/image?" + q.Encode()
}

func (p *pluginMode) posterURL(card plugin.CatalogCard) string {
	return adaptFirst(p.e.posters.Bind(string(p.mode), card), card.BackdropURL)
}

func (p *pluginMode) mediaImageURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if ticket, ok := strings.CutPrefix(raw, comic.ImageScheme); ok {
		return p.comicImageURL(ticket)
	}
	return p.e.ImageURL(p.mode, raw)
}

func (p *pluginMode) Image(ctx context.Context, rawURL string) ([]byte, string, bool, error) {
	if f, ok := p.inst.(plugin.ImageFetcher); ok {
		return f.FetchImage(ctx, rawURL)
	}
	return nil, "", false, nil
}

func (p *pluginMode) catalogCard(c plugin.CatalogCard) MediaCard {
	isVert := c.ContentKind == "short_drama" || p.manifest().IsVertical
	aspect := p.cardAspect(c.ContentKind)
	kind := strings.ToLower(strings.TrimSpace(c.ContentKind))
	isFeed := p.isArticleFeedLayout()
	var author string
	if isFeed {
		if len(c.Actors) > 0 {
			author = strings.Join(c.Actors[:min(3, len(c.Actors))], " / ")
		}
		if author == "" && c.Social != nil {
			author = strings.TrimSpace(c.Social.AuthorName)
		}
		if author == "" {
			author = strings.Join(c.Directors, " / ")
		}
	} else {
		author = strings.Join(c.Directors, " / ")
		if author == "" && len(c.Actors) > 0 {
			author = strings.Join(c.Actors[:min(3, len(c.Actors))], " / ")
		}
	}
	subtitle := adaptFirst(pluginCardMeta(c), c.Remarks)
	if isFeed {
		subtitle = adaptFirst(c.Remarks, pluginCardMeta(c))
	}
	rawCoverURL := p.posterURL(c)
	card := MediaCard{
		Source:      p.mode,
		ID:          c.ID,
		Title:       c.Title,
		Subtitle:    subtitle,
		Author:      author,
		AuthorID:    c.AuthorID,
		Cover:       p.mediaImageURL(rawCoverURL),
		CoverFormat: "auto",
		Aspect:      aspect,
		Badge:       c.Remarks,
		Score:       c.Score,
		IsLive:      kind == "tv_live" || kind == "radio" || plugin.IsLiveURLKind(kind),
		IsVertical:  isVert,
		Extra: map[string]any{
			"contentKind": c.ContentKind,
			"workId":      c.WorkID,
		},
	}
	if c.AuthorToken != "" {
		card.Extra["authorToken"] = c.AuthorToken
	}
	if c.PosterAspect > 0 {
		card.Extra["posterAspect"] = c.PosterAspect
	}
	// A note community's heat is the note's likes, which its waterfall shows.
	if c.HeatValue > 0 && p.isSocialFeedLayout() {
		card.Extra["likeCount"] = int64(c.HeatValue)
	}
	if isFeed {
		if headline := strings.TrimSpace(strings.Join(c.Directors, " / ")); headline != "" && headline != author {
			card.Extra["authorHeadline"] = headline
		}
		if excerpt := strings.TrimSpace(c.Description); excerpt != "" {
			card.Extra["excerpt"] = excerpt
		}
		if moment := strings.TrimSpace(c.Area); moment != "" {
			card.Extra["moment"] = moment
		}
		likes := int64(c.HeatValue)
		if likes <= 0 && c.Social != nil && c.Social.Likes > 0 {
			likes = c.Social.Likes
		}
		if likes > 0 {
			card.Extra["likeCount"] = likes
			card.Extra["upvoteCount"] = likes
		}
		if c.Social != nil && c.Social.Collects > 0 {
			card.Extra["collectCount"] = c.Social.Collects
		}
		if parsedCount, err := strconv.ParseInt(strings.TrimSpace(c.Score), 10, 64); err == nil && parsedCount > 0 {
			if kind == "question" {
				card.Extra["answerCount"] = parsedCount
			} else {
				card.Extra["commentCount"] = parsedCount
			}
		}
		if c.Social != nil && c.Social.Comments > 0 {
			card.Extra["commentCount"] = c.Social.Comments
		}
	}
	if c.AvatarURL != "" {
		card.Extra["authorAvatar"] = p.mediaImageURL(c.AvatarURL)
	}
	if p.isTimelineLayout() {
		p.populateTimelineCardExtra(&card, c)
	}
	if c.DurationSec > 0 {
		card.DurationSec = int(c.DurationSec)
		card.ProgressSec = int(c.PositionSec)
	} else if c.ProgressPercent > 0 && c.ProgressPercent < 100 {
		card.DurationSec = 1000
		card.ProgressSec = int(c.ProgressPercent * 10)
	}
	if c.ProgressPercent > 0 {
		card.Extra["progressPercent"] = c.ProgressPercent
	}
	if c.Watched {
		card.Extra["watched"] = true
	}
	return card
}

func (p *pluginMode) populateTimelineCardExtra(card *MediaCard, c plugin.CatalogCard) {
	if card.Extra == nil {
		card.Extra = map[string]any{}
	}
	if c.AuthorHandle != "" {
		card.Extra["authorHandle"] = c.AuthorHandle
	}
	if c.AuthorVerified != "" {
		card.Extra["authorVerified"] = c.AuthorVerified
	}
	if c.AuthorAvatarSquare {
		card.Extra["authorAvatarSquare"] = true
	}
	if c.RepostedBy != "" {
		card.Extra["repostedBy"] = c.RepostedBy
	}
	if c.Pinned {
		card.Extra["pinned"] = true
	}
	if t := strings.TrimSpace(c.TimeText); t != "" {
		card.Extra["pubTime"] = t
	}
	if ft := strings.TrimSpace(c.Description); ft != "" {
		card.Extra["fullText"] = ft
	}
	if c.Translation != nil && strings.TrimSpace(c.Translation.Text) != "" {
		card.Extra["translation"] = timelineTranslationMap(c.Translation)
	}
	if c.Translatable {
		card.Extra["translatable"] = true
	}
	if c.Playable {
		card.Extra["playable"] = true
	}
	if len(c.Media) > 0 {
		mediaList := make([]map[string]any, 0, len(c.Media))
		for _, m := range c.Media {
			u := p.mediaImageURL(m.URL)
			if u == "" {
				continue
			}
			item := map[string]any{"url": u}
			if m.Width > 0 {
				item["width"] = m.Width
			}
			if m.Height > 0 {
				item["height"] = m.Height
			}
			mediaList = append(mediaList, item)
		}
		if len(mediaList) > 0 {
			card.Extra["media"] = mediaList
		}
	}
	if lc := c.LinkCard; lc != nil && (lc.URL != "" || lc.Title != "" || lc.Domain != "" || lc.ImageURL != "") {
		m := map[string]any{}
		if lc.Kind != "" {
			m["kind"] = lc.Kind
		}
		if lc.URL != "" {
			m["url"] = lc.URL
		}
		if lc.Domain != "" {
			m["domain"] = lc.Domain
		}
		if lc.Title != "" {
			m["title"] = lc.Title
		}
		if lc.Description != "" {
			m["description"] = lc.Description
		}
		if lc.ImageURL != "" {
			m["thumbUrl"] = p.mediaImageURL(lc.ImageURL)
		}
		if lc.ImageAspect > 0 {
			m["imageAspect"] = lc.ImageAspect
		}
		card.Extra["linkCard"] = m
	}
	if q := c.Quoted; q != nil && q.ID != "" {
		qm := map[string]any{"id": q.ID}
		if q.AuthorID != "" {
			qm["authorId"] = q.AuthorID
		}
		if q.AuthorToken != "" {
			qm["authorToken"] = q.AuthorToken
		}
		if q.AuthorName != "" {
			qm["authorName"] = q.AuthorName
		}
		if q.AuthorHandle != "" {
			qm["authorHandle"] = q.AuthorHandle
		}
		if q.AuthorAvatar != "" {
			qm["authorAvatar"] = p.mediaImageURL(q.AuthorAvatar)
		}
		if q.AuthorVerified != "" {
			qm["authorVerified"] = q.AuthorVerified
		}
		if q.AuthorAvatarSquare {
			qm["authorAvatarSquare"] = true
		}
		if q.TimeText != "" {
			qm["timeText"] = q.TimeText
		}
		if q.Text != "" {
			qm["text"] = q.Text
		}
		if q.PosterURL != "" {
			qm["posterUrl"] = p.mediaImageURL(q.PosterURL)
		}
		if q.PosterAspect > 0 {
			qm["posterAspect"] = q.PosterAspect
		}
		if q.Playable {
			qm["playable"] = true
		}
		if q.Translation != nil && strings.TrimSpace(q.Translation.Text) != "" {
			qm["translation"] = timelineTranslationMap(q.Translation)
		}
		if q.Translatable {
			qm["translatable"] = true
		}
		card.Extra["quoted"] = qm
	}
	if s := c.Social; s != nil {
		p.mergeTimelineSocialExtra(card, s)
	}
}

func (p *pluginMode) mergeTimelineSocialExtra(card *MediaCard, s *plugin.NoteSocial) {
	if s == nil {
		return
	}
	if card.Author == "" && s.AuthorName != "" {
		card.Author = s.AuthorName
	}
	if card.AuthorID == "" && s.AuthorID != "" {
		card.AuthorID = s.AuthorID
	}
	if s.AuthorHandle != "" && card.Extra["authorHandle"] == nil {
		card.Extra["authorHandle"] = s.AuthorHandle
	}
	if s.AuthorVerified != "" && card.Extra["authorVerified"] == nil {
		card.Extra["authorVerified"] = s.AuthorVerified
	}
	if s.AuthorAvatarSquare {
		card.Extra["authorAvatarSquare"] = true
	}
	if s.AuthorAvatar != "" && card.Extra["authorAvatar"] == nil {
		card.Extra["authorAvatar"] = p.mediaImageURL(s.AuthorAvatar)
	}
	if s.AuthorToken != "" && card.Extra["authorToken"] == nil {
		card.Extra["authorToken"] = s.AuthorToken
	}
	if s.TimeText != "" && card.Extra["pubTime"] == nil {
		card.Extra["pubTime"] = s.TimeText
	}
	if s.Likes > 0 {
		card.Extra["likeCount"] = s.Likes
	}
	if s.Comments > 0 {
		card.Extra["commentCount"] = s.Comments
	}
	if s.Shares > 0 {
		card.Extra["repostCount"] = s.Shares
	}
	if s.Views > 0 {
		card.Extra["viewCount"] = s.Views
	}
	if s.Collects > 0 {
		card.Extra["collectCount"] = s.Collects
	}
	if s.Liked {
		card.Extra["liked"] = true
	}
	if s.Collected {
		card.Extra["collected"] = true
	}
	if s.Reposted {
		card.Extra["reposted"] = true
	}
	if s.Following {
		card.Extra["following"] = true
	}
}

func timelineTranslationMap(tr *plugin.PostTranslation) map[string]any {
	m := map[string]any{"text": strings.TrimSpace(tr.Text)}
	if tr.SourceLang != "" {
		m["sourceLang"] = tr.SourceLang
	}
	if tr.Provider != "" {
		m["provider"] = tr.Provider
	}
	return m
}

func encodePluginEpisodeID(token, epID string) string {
	token = strings.TrimSpace(token)
	epID = strings.TrimSpace(epID)
	switch {
	case token != "" && epID != "":
		return token + "|" + epID
	case token != "":
		return token
	case epID != "":
		return "|" + epID
	default:
		return ""
	}
}

func decodePluginEpisodeID(raw string) (token, epID string) {
	s := strings.TrimSpace(raw)
	if tok, eid, ok := strings.Cut(s, "|"); ok {
		return strings.TrimSpace(tok), strings.TrimSpace(eid)
	}
	return s, ""
}

func (p *pluginMode) loadBundle(ctx context.Context, variantID string) (pluginWorkBundle, error) {
	variantID = strings.TrimSpace(variantID)
	if variantID == "" {
		return pluginWorkBundle{}, errBadRequest("缺少 id")
	}
	if cached, ok := p.bundles.get(variantID); ok {
		return cached, nil
	}
	var (
		wg     sync.WaitGroup
		det    plugin.WorkDetail
		eps    []plugin.EpisodeItem
		detErr error
		epsErr error
	)
	wg.Add(2)
	go func() { defer wg.Done(); det, detErr = p.inst.Detail(ctx, variantID) }()
	go func() { defer wg.Done(); eps, epsErr = p.inst.AllEpisodes(ctx, variantID) }()
	wg.Wait()
	if detErr != nil && epsErr != nil {
		return pluginWorkBundle{}, detErr
	}
	if det.Card.ID == "" {
		det.Card.ID = variantID
	}
	bundle := pluginWorkBundle{Detail: det, Episodes: eps}
	if len(eps) > 0 {
		p.bundles.put(variantID, bundle)
	}
	return bundle, nil
}

// pluginCardEpisode is the index in eps of the episode the card id itself stands
// for (plugin.ContentKindEpisode), or -1 when id is a whole work's.
func pluginCardEpisode(eps []plugin.EpisodeItem, id string) int {
	return slices.IndexFunc(eps, func(e plugin.EpisodeItem) bool { return id != "" && e.ID == id })
}

// pluginEpisodes is a work's episodes, those of watched marked as the plugin
// itself marks others.
func pluginEpisodes(items []plugin.EpisodeItem, watched map[string]bool) []Episode {
	out := make([]Episode, 0, len(items))
	for i, ep := range items {
		title := strings.TrimSpace(ep.Title)
		if title == "" {
			title = plugin.EpisodeRef{Number: max(ep.Number, i+1)}.Short()
		}
		extra := map[string]any{
			"token":     ep.Token,
			"episodeId": ep.ID,
		}
		// For a button and a tile, where the whole title does not fit.
		if e, ok := plugin.ParseEpisodeRef(title); ok {
			extra["episodeLabel"], extra["shortTitle"] = e.Unnamed(), e.Short()
		}
		if ep.PositionSec > 0 {
			extra["positionSec"] = ep.PositionSec
		}
		if ep.ProgressPercent > 0 {
			extra["progressPercent"] = ep.ProgressPercent
		}
		out = append(out, Episode{
			Index:       i,
			ID:          encodePluginEpisodeID(ep.Token, ep.ID),
			Title:       title,
			DurationSec: int(ep.DurationSec),
			Watched:     ep.Watched || watched[ep.HistoryKey()],
			Extra:       extra,
		})
	}
	return out
}

func (p *pluginMode) routeSpecs() []plugin.RouteSpec {
	if rs := p.manifest().Routes; len(rs) > 0 {
		return rs
	}
	return []plugin.RouteSpec{{ID: "auto", Name: "智能优选", ProviderID: ""}}
}

func (p *pluginMode) buildRoutes(eps []Episode) []Route {
	specs := p.routeSpecs()
	routes := make([]Route, 0, len(specs))
	for _, sp := range specs {
		routes = append(routes, Route{
			ID:       sp.ID,
			Name:     adaptFirst(sp.Name, sp.ID),
			Episodes: eps,
		})
	}
	return routes
}

func (p *pluginMode) buildRoutesForEpisodes(rawEps []plugin.EpisodeItem, eps []Episode) []Route {
	if len(p.manifest().Routes) == 0 && len(rawEps) == len(eps) && len(rawEps) > 0 {
		var order []string
		grouped := map[string][]Episode{}
		for i, raw := range rawEps {
			track := strings.TrimSpace(raw.Track)
			if track == "" {
				continue
			}
			if _, exists := grouped[track]; !exists {
				order = append(order, track)
			}
			ep := eps[i]
			ep.Index = len(grouped[track])
			grouped[track] = append(grouped[track], ep)
		}
		if len(order) > 1 || (len(order) == 1 && p.manifest().HasCapability(plugin.CapComic)) {
			routes := make([]Route, 0, len(order))
			for idx, track := range order {
				routes = append(routes, Route{
					ID:       fmt.Sprintf("group-%d", idx),
					Name:     track,
					Episodes: grouped[track],
				})
			}
			return routes
		}
	}
	return p.buildRoutes(eps)
}

func (p *pluginMode) findRoute(routeID string) plugin.RouteSpec {
	routeID = strings.TrimSpace(routeID)
	specs := p.routeSpecs()
	for _, sp := range specs {
		if sp.ID == routeID {
			return sp
		}
	}
	return specs[0]
}

func (p *pluginMode) routeIDForProvider(providerID string) string {
	providerID = strings.TrimSpace(providerID)
	specs := p.routeSpecs()
	if providerID == "" {
		return specs[0].ID
	}
	for _, sp := range specs {
		if sp.ProviderID != "" && sp.ProviderID == providerID {
			return sp.ID
		}
	}
	if strings.HasPrefix(providerID, "official-") || strings.HasPrefix(providerID, "byte") {
		return specs[0].ID
	}
	for _, sp := range specs {
		if sp.ID == "direct" {
			return "direct"
		}
	}
	return specs[0].ID
}

// activeRouteID is the route to mark as playing: the one asked for while what
// opened is its line, else the one naming that line, else none. ResolvePlayable
// goes on to another line when the asked one fails, and a quality picked is a
// line too: marking the asked route all the same left it, playing nothing of
// its own, the one a client would not switch to (#1516).
func (p *pluginMode) activeRouteID(asked plugin.RouteSpec, quality string, res plugin.ResolvedStream) string {
	specs := p.routeSpecs()
	// MyCCTV's routes go by names of its own, which no line carries.
	named := slices.ContainsFunc(specs, func(sp plugin.RouteSpec) bool {
		return sp.ProviderID == "direct" || sp.ProviderID != "" && slices.ContainsFunc(res.Lines, func(l plugin.LineOption) bool {
			return strings.EqualFold(sp.ProviderID, l.ProviderID)
		})
	})
	if quality == "" && asked.ProviderID == "" || res.ProviderID == "" || !named {
		return asked.ID
	}
	for _, sp := range append([]plugin.RouteSpec{asked}, specs...) {
		if sp.ProviderID != "" && strings.EqualFold(sp.ProviderID, res.ProviderID) ||
			sp.ProviderID == "direct" && isPluginDirectLine(res.ProviderID, res.Lines) {
			return sp.ID
		}
	}
	return ""
}

func (p *pluginMode) routeRefs(activeRouteID string) []RouteRef {
	specs := p.routeSpecs()
	out := make([]RouteRef, 0, len(specs))
	for _, sp := range specs {
		out = append(out, RouteRef{
			ID:     sp.ID,
			Name:   adaptFirst(sp.Name, sp.ID),
			Active: sp.ID == activeRouteID,
		})
	}
	return out
}

func (p *pluginMode) Detail(ctx context.Context, q DetailQuery) (Detail, error) {
	bundle, err := p.loadBundle(ctx, q.ID)
	if err != nil {
		return Detail{}, err
	}
	det := bundle.Detail
	eps := pluginEpisodes(bundle.Episodes, p.watchedEpisodes(det.Card.ID))
	card := p.catalogCard(det.Card)
	totalEps := max(det.TotalEpisodeCount, det.CurrentEpisodeCount, len(eps))
	card.TotalEpisodes = totalEps
	if det.EpisodeProgressText != "" && card.Badge == "" {
		card.Badge = det.EpisodeProgressText
	}

	tags := slices.Clone(det.Card.Genres)
	if l := det.Card.KindLabel; l != "" && !slices.Contains(tags, l) {
		tags = slices.Insert(tags, 0, l)
	}
	if det.EpisodeProgressText != "" && !slices.Contains(tags, det.EpisodeProgressText) {
		tags = append(tags, det.EpisodeProgressText)
	}
	year := ""
	if det.Card.Year > 0 {
		year = strconv.Itoa(det.Card.Year)
	}

	relAspect := p.cardAspect(det.Card.ContentKind)
	related := make([]MediaCard, 0, len(det.Variants))
	for _, v := range det.Variants {
		if v.ID == "" || v.ID == det.Card.ID {
			continue
		}
		related = append(related, MediaCard{
			Source:      p.mode,
			ID:          v.ID,
			Title:       adaptFirst(v.Title, det.Card.Title, v.ID),
			Subtitle:    adaptFirst(v.Remarks, v.Season),
			Cover:       p.mediaImageURL(adaptFirst(v.PosterURL, p.posterURL(det.Card))),
			CoverFormat: "auto",
			Aspect:      relAspect,
			Badge:       adaptFirst(v.Season, "同系列"),
			IsVertical:  p.manifest().IsVertical,
			Extra:       map[string]any{},
		})
	}

	routes := p.buildRoutesForEpisodes(bundle.Episodes, eps)
	resumeRoute := p.routeSpecs()[0].ID
	if len(routes) > 0 {
		resumeRoute = routes[0].ID
	}
	cardEp := pluginCardEpisode(bundle.Episodes, det.Card.ID)
	resumeEpIdx := max(cardEp, 0)
	resumePos := 0
	if hStore := p.hist(); hStore != nil {
		if h, ok := hStore.Get(det.Card.ID); ok {
			resumePos = resumeSec(int(h.PositionSec), int(h.DurationSec))
			if len(p.manifest().Routes) > 0 {
				resumeRoute = p.routeIDForProvider(h.ProviderID)
			}
			if i := slices.IndexFunc(bundle.Episodes, func(e plugin.EpisodeItem) bool {
				return (h.EpisodeID != "" && e.ID == h.EpisodeID) || (h.EpisodeToken != "" && e.Token == h.EpisodeToken)
			}); i >= 0 {
				resumeEpIdx = i
			} else if h.EpisodeNum > 0 && len(bundle.Episodes) > 0 {
				resumeEpIdx = min(h.EpisodeNum-1, len(bundle.Episodes)-1)
			}
		}
	}
	if resumePos == 0 {
		for i, ep := range bundle.Episodes {
			if cardEp >= 0 && i != resumeEpIdx {
				continue
			}
			if ep.PositionSec > 0 && !ep.Watched {
				if pos := resumeSec(int(ep.PositionSec), int(ep.DurationSec)); pos > 0 {
					resumeEpIdx = i
					resumePos = pos
					break
				}
			}
		}
		if resumePos == 0 && det.Card.PositionSec > 0 && !det.Card.Watched {
			if pos := resumeSec(int(det.Card.PositionSec), int(det.Card.DurationSec)); pos > 0 {
				resumePos = pos
			}
		}
	}
	if len(p.manifest().Routes) == 0 && len(routes) > 1 && resumeEpIdx < len(eps) {
		// Routes are seasons here, each counting its episodes from 0.
		for _, rt := range routes {
			if i := slices.IndexFunc(rt.Episodes, func(e Episode) bool { return e.ID == eps[resumeEpIdx].ID }); i >= 0 {
				resumeRoute, resumeEpIdx = rt.ID, i
				break
			}
		}
	}
	if mp, ok := p.inst.(comic.ManagerProvider); ok {
		if sourceKey, comicID, ok := comic.DecodeComicID(det.Card.ID); ok {
			if prog, hasProg := mp.ComicManager().GetProgress(sourceKey, comicID); hasProg && prog.ChapterID != "" {
				for _, rt := range routes {
					for j, ep := range rt.Episodes {
						if pluginExtraString(ep.Extra, "episodeId") == prog.ChapterID ||
							pluginExtraString(ep.Extra, "token") == prog.ChapterID ||
							ep.ID == prog.ChapterID {
							resumeRoute = rt.ID
							resumeEpIdx = j
							break
						}
					}
				}
			}
		}
	}

	description := pluginDetailDescription(det)
	out := Detail{
		Description:        description,
		Year:               year,
		Area:               det.Card.Area,
		Actors:             det.Card.Actors,
		Routes:             routes,
		ResumeRouteID:      resumeRoute,
		ResumeEpisodeIndex: resumeEpIdx,
		ResumePositionSec:  resumePos,
		Related:            related,
	}
	if s := det.Social; s != nil {
		card.Author = adaptFirst(card.Author, s.AuthorName)
		card.AuthorID = adaptFirst(card.AuthorID, s.AuthorID)
		for _, tag := range s.Tags {
			if tag = strings.TrimSpace(tag); tag != "" && !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
		// The note page's bar opens on the site's counts and the viewer's own like.
		card.Extra["likeCount"], card.Extra["collectCount"], card.Extra["commentCount"] = s.Likes, s.Collects, s.Comments
		if p.isArticleFeedLayout() && s.Likes > 0 {
			card.Extra["upvoteCount"] = s.Likes
		}
		if s.TimeText != "" {
			card.Extra["pubTime"] = s.TimeText
		}
		if s.Location != "" {
			card.Extra["location"] = s.Location
		}
		if s.AuthorAvatar != "" && card.Extra["authorAvatar"] == nil {
			card.Extra["authorAvatar"] = p.e.ImageURL(p.mode, s.AuthorAvatar)
		}
		if s.AuthorToken != "" && card.Extra["authorToken"] == nil {
			card.Extra["authorToken"] = s.AuthorToken
		}
		if p.manifest().HasCapability(plugin.CapInteract) {
			card.Extra["liked"] = s.Liked
			out.CanFollow, out.Followed = s.AuthorID != "", s.Following
		}
	}
	if p.isTimelineLayout() {
		if ft := strings.TrimSpace(det.Description); ft != "" {
			card.Extra["fullText"] = ft
		}
		if det.Translation != nil && strings.TrimSpace(det.Translation.Text) != "" {
			card.Extra["translation"] = timelineTranslationMap(det.Translation)
		}
		if len(det.Images) > 0 {
			mediaList := make([]map[string]any, 0, len(det.Images))
			for _, img := range det.Images {
				u := p.mediaImageURL(img.URL)
				if u == "" {
					continue
				}
				item := map[string]any{"url": u}
				if img.Width > 0 {
					item["width"] = img.Width
				}
				if img.Height > 0 {
					item["height"] = img.Height
				}
				mediaList = append(mediaList, item)
			}
			if len(mediaList) > 0 {
				card.Extra["media"] = mediaList
			}
		}
		if det.Social != nil {
			p.mergeTimelineSocialExtra(&card, det.Social)
			card.Extra["liked"] = det.Social.Liked
			card.Extra["collected"] = det.Social.Collected
			card.Extra["reposted"] = det.Social.Reposted
			card.Extra["following"] = det.Social.Following
		}
	}
	if p.isArticleFeedLayout() {
		kind := strings.ToLower(strings.TrimSpace(det.Card.ContentKind))
		hasParentQuestion := strings.HasPrefix(strings.ToLower(strings.TrimSpace(det.Card.WorkID)), "question:")
		if totalEps > 0 && (kind == "question" || (kind == "answer" && (det.TotalEpisodeCount > 1 || (hasParentQuestion && det.TotalEpisodeCount > 0)))) {
			card.Extra["answerCount"] = totalEps
		}
		if det.FollowerCount > 0 {
			card.Extra["followerCount"] = det.FollowerCount
		}
		if det.EpisodeProgressText != "" {
			card.Extra["progressText"] = det.EpisodeProgressText
		}
		qDesc := strings.TrimSpace(det.QuestionDesc)
		if qDesc == "" && kind == "question" {
			qDesc = strings.TrimSpace(det.Description)
		}
		if qDesc != "" {
			card.Extra["questionDesc"] = qDesc
		}
		rawQImgs := det.QuestionImages
		if len(rawQImgs) == 0 && kind == "question" {
			if len(det.Images) > 0 {
				rawQImgs = det.Images
			} else if len(det.Card.Media) > 0 {
				rawQImgs = det.Card.Media
			}
		}
		if len(rawQImgs) > 0 {
			qImgURLs := make([]string, 0, len(rawQImgs))
			for _, img := range rawQImgs {
				if u := p.mediaImageURL(img.URL); u != "" {
					qImgURLs = append(qImgURLs, u)
				}
			}
			if len(qImgURLs) > 0 {
				card.Extra["questionImages"] = qImgURLs
			}
		}
	}
	if p.manifest().HasCapability(plugin.CapInteract) {
		out.CanCollect = true
		if det.Social != nil {
			out.Collected = det.Social.Collected
		}
	}
	if strings.EqualFold(det.Card.ContentKind, plugin.ContentKindGallery) || len(det.Images) > 0 {
		out.PostBody = p.galleryPostBody(det)
	}
	out.Card, out.Tags = card, tags
	return out, nil
}

func pluginDetailDescription(det plugin.WorkDetail) string {
	synopsis := adaptFirst(det.Description, det.Card.Description)
	tr := det.Translation
	if tr == nil || strings.TrimSpace(tr.Text) == "" {
		tr = det.Card.Translation
	}
	if tr != nil {
		if t := strings.TrimSpace(tr.Text); t != "" && t != synopsis {
			if synopsis != "" {
				synopsis = t + "\n\n" + synopsis
			} else {
				synopsis = t
			}
		}
	}
	if q := det.Card.Quoted; q != nil {
		qText := strings.TrimSpace(q.Text)
		if q.Translation != nil {
			if qt := strings.TrimSpace(q.Translation.Text); qt != "" {
				qText = qt
			}
		}
		if qText != "" && !strings.Contains(synopsis, qText) {
			who := adaptFirst(q.AuthorHandle, q.AuthorName, "user")
			quoteLine := "引用 " + who + ": " + qText
			if synopsis != "" {
				synopsis += "\n\n" + quoteLine
			} else {
				synopsis = quoteLine
			}
		}
	}
	return synopsis
}

// galleryPostBody is a photo note as the post reader (Web player.js, Android
// DynamicPostDialog) draws it: each picture an image block indexing Images,
// then the text, a paragraph per line.
func (p *pluginMode) galleryPostBody(det plugin.WorkDetail) *bili.PostBody {
	body := &bili.PostBody{Title: det.Card.Title, Blocks: []bili.PostBlock{}}
	for _, img := range det.Images {
		u := p.e.ImageURL(p.mode, strings.TrimSpace(img.URL))
		if u == "" {
			continue
		}
		block := bili.PostBlock{Kind: "image", ImageIndex: len(body.Images)}
		if img.Width > 0 && img.Height > 0 {
			block.Ratio = float32(img.Width) / float32(img.Height)
		}
		body.Images = append(body.Images, u)
		body.Blocks = append(body.Blocks, block)
	}
	for _, line := range strings.Split(pluginDetailDescription(det), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			body.Blocks = append(body.Blocks, bili.PostBlock{Kind: "paragraph", Runs: []bili.PostRun{{Text: line}}})
		}
	}
	return body
}

func pluginExtraString(extra map[string]any, key string) string {
	if extra == nil {
		return ""
	}
	v, ok := extra[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func pluginURLStreamType(streamURL string) string {
	u, err := url.Parse(strings.TrimSpace(streamURL))
	if err != nil {
		return ""
	}
	lp := strings.ToLower(u.Path)
	switch {
	case strings.HasSuffix(lp, ".m3u8"):
		return "hls"
	case strings.HasSuffix(lp, ".mpd"):
		return "dash"
	case strings.HasSuffix(lp, ".mp3"):
		return "mp3"
	case strings.HasSuffix(lp, ".aac"):
		return "aac"
	case strings.HasSuffix(lp, ".m4a"):
		return "m4a"
	case strings.HasSuffix(lp, ".flv"):
		return "flv"
	default:
		return ""
	}
}

func pluginStreamType(urlKind, streamURL string) string {
	switch strings.ToLower(strings.TrimSpace(urlKind)) {
	case "m3u8", "hls", "live_hls":
		return "hls"
	case "dash", "mpd":
		return "dash"
	case "mp3":
		return "mp3"
	case "aac":
		return "aac"
	case "m4a":
		return "m4a"
	case "flv":
		return "flv"
	case "mp4":
		if adaptStreamType(streamURL) == "hls" {
			return "hls"
		}
		return "mp4"
	case "live_audio", "audio_live", "audio", "ogg", "flac":
		if t := pluginURLStreamType(streamURL); t != "" {
			return t
		}
		return "progressive"
	case "live":
		if t := pluginURLStreamType(streamURL); t != "" {
			return t
		}
		return ""
	default:
		if t := pluginURLStreamType(streamURL); t != "" {
			return t
		}
		return adaptStreamType(streamURL)
	}
}

func pluginQualities(res plugin.ResolvedStream) []Quality {
	seen := map[string]bool{}
	var out []Quality
	for _, l := range res.Lines {
		id := strings.TrimSpace(l.ProviderID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, Quality{
			ID:     id,
			Label:  adaptFirst(l.Label, l.Quality, id),
			Active: id == res.ProviderID,
		})
	}
	if len(out) == 0 && res.ProviderID != "" {
		out = append(out, Quality{
			ID:     res.ProviderID,
			Label:  adaptFirst(res.Label, res.ProviderID),
			Active: true,
		})
	}
	return out
}

func (p *pluginMode) danmakuEndpoint(variantID, realEpID string, epIdx int) string {
	targetID := variantID
	if realEpID != "" {
		targetID = variantID + "|" + realEpID
	}
	return "/api/v1/danmaku?" + url.Values{
		"source": {string(p.mode)},
		"id":     {targetID},
		"ep":     {strconv.Itoa(epIdx)},
	}.Encode()
}

func (p *pluginMode) supportsDanmaku() bool {
	m := p.manifest()
	return len(m.Capabilities) == 0 || m.HasCapability(plugin.CapDanmaku)
}

func (p *pluginMode) resolveStream(ctx context.Context, token, preferredProvider string) (plugin.ResolvedStream, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return plugin.ResolvedStream{}, errBadRequest("缺少剧集播放凭证")
	}
	if preferredProvider == "direct" {
		res, err := p.inst.ResolvePlayable(ctx, token, "direct")
		if err == nil {
			if isPluginDirectLine(res.ProviderID, res.Lines) && res.StreamURL != "" {
				return res, nil
			}
			if dl, ok := pickPluginDirectLine(res.Lines); ok {
				res.StreamURL = dl.URL
				res.URLKind = adaptFirst(dl.URLKind, "m3u8")
				res.ProviderID = dl.ProviderID
				res.Label = dl.Label
				return res, nil
			}
			if res.StreamURL != "" {
				return res, nil
			}
		}
		if epRes, eerr := p.inst.ResolveEpisode(ctx, token); eerr == nil {
			if dl, ok := pickPluginDirectLine(epRes.Lines); ok {
				return plugin.ResolvedStream{
					StreamURL:        dl.URL,
					URLKind:          adaptFirst(dl.URLKind, "m3u8"),
					ProviderID:       dl.ProviderID,
					Label:            dl.Label,
					EpisodeID:        epRes.EpisodeID,
					EpisodeToken:     adaptFirst(epRes.EpisodeToken, token),
					DisplayName:      epRes.DisplayName,
					NextEpisodeToken: epRes.NextEpisodeToken,
					Lines:            epRes.Lines,
				}, nil
			}
		}
		if err != nil {
			return plugin.ResolvedStream{}, err
		}
	}
	res, err := p.inst.ResolvePlayable(ctx, token, preferredProvider)
	if err != nil {
		return plugin.ResolvedStream{}, err
	}
	if strings.TrimSpace(res.StreamURL) == "" {
		return plugin.ResolvedStream{}, ErrUpstream(errors.New("未返回可播放的视频地址"))
	}
	return res, nil
}

func pluginAudioTracks(tracks []plugin.AudioTrack, selectedID string) []Quality {
	if len(tracks) <= 1 {
		return nil
	}
	selectedID = strings.TrimSpace(selectedID)
	out := make([]Quality, len(tracks))
	activeIdx := -1
	defaultIdx := -1
	for i, tr := range tracks {
		id := strings.TrimSpace(tr.ID)
		if id == "" {
			if tr.Index > 0 {
				id = strconv.Itoa(tr.Index)
			} else {
				id = strconv.Itoa(i)
			}
		}
		out[i] = Quality{
			ID:    id,
			Label: adaptFirst(tr.Label, tr.Lang, id),
		}
		if selectedID != "" && id == selectedID && activeIdx < 0 {
			activeIdx = i
		}
		if tr.Default && defaultIdx < 0 {
			defaultIdx = i
		}
	}
	if activeIdx < 0 {
		if defaultIdx >= 0 {
			activeIdx = defaultIdx
		} else {
			activeIdx = 0
		}
	}
	out[activeIdx].Active = true
	return out
}

const maxPluginSubtitleBytes = 16 << 20

var assOverrideTagRe = regexp.MustCompile(`\{[^}]*\}`)

func assTimeToVTT(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return "", false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	m, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || h < 0 || m < 0 || m >= 60 {
		return "", false
	}
	secPart := strings.ReplaceAll(strings.TrimSpace(parts[2]), ",", ".")
	secStr, fracStr, hasFrac := strings.Cut(secPart, ".")
	sec, err3 := strconv.Atoi(strings.TrimSpace(secStr))
	if err3 != nil || sec < 0 || sec >= 60 {
		return "", false
	}
	ms := 0
	if hasFrac {
		fracStr = strings.TrimSpace(fracStr)
		switch {
		case len(fracStr) == 1:
			if v, err := strconv.Atoi(fracStr); err == nil && v >= 0 {
				ms = v * 100
			}
		case len(fracStr) == 2:
			if v, err := strconv.Atoi(fracStr); err == nil && v >= 0 {
				ms = v * 10
			}
		case len(fracStr) >= 3:
			if v, err := strconv.Atoi(fracStr[:3]); err == nil && v >= 0 {
				ms = v
			}
		}
	}
	return fmt.Sprintf("%02d:%02d:%02d.%03d", h, m, sec, ms), true
}

func convertASSToVTT(raw string) string {
	text := strings.TrimPrefix(raw, "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	var b strings.Builder
	b.WriteString("WEBVTT\n\n")

	hasSections := false
	inEvents := false
	startIdx, endIdx, textIdx, numFields := 1, 2, 9, 10

	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, ";") {
			continue
		}
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			hasSections = true
			inEvents = strings.EqualFold(trimmed, "[events]")
			continue
		}
		if hasSections && !inEvents {
			continue
		}
		if len(trimmed) >= 7 && strings.EqualFold(trimmed[:7], "format:") {
			cols := strings.Split(trimmed[7:], ",")
			sIdx, eIdx, tIdx := -1, -1, -1
			for i, col := range cols {
				switch strings.ToLower(strings.TrimSpace(col)) {
				case "start":
					sIdx = i
				case "end":
					eIdx = i
				case "text":
					tIdx = i
				}
			}
			if sIdx >= 0 && eIdx >= 0 && tIdx >= 0 {
				startIdx, endIdx, textIdx, numFields = sIdx, eIdx, tIdx, len(cols)
			}
			continue
		}
		if len(trimmed) < 9 || !strings.EqualFold(trimmed[:9], "dialogue:") {
			continue
		}
		rest := strings.TrimSpace(trimmed[9:])
		var parts []string
		if textIdx == numFields-1 {
			parts = strings.SplitN(rest, ",", numFields)
		} else {
			parts = strings.Split(rest, ",")
		}
		if len(parts) <= max(startIdx, endIdx, textIdx) {
			continue
		}
		start, ok1 := assTimeToVTT(parts[startIdx])
		end, ok2 := assTimeToVTT(parts[endIdx])
		if !ok1 || !ok2 {
			continue
		}
		cue := assOverrideTagRe.ReplaceAllString(parts[textIdx], "")
		cue = strings.ReplaceAll(cue, `\N`, "\n")
		cue = strings.ReplaceAll(cue, `\n`, "\n")
		cue = strings.ReplaceAll(cue, `\h`, " ")
		cue = strings.TrimSpace(cue)
		if cue == "" {
			continue
		}
		b.WriteString(start)
		b.WriteString(" --> ")
		b.WriteString(end)
		b.WriteByte('\n')
		b.WriteString(cue)
		b.WriteString("\n\n")
	}
	return b.String()
}

func detectPluginSubtitleFormat(sub plugin.SubtitleTrack) (inFmt, outFmt string) {
	f := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(sub.Format)), ".")
	if f == "" {
		if u, err := url.Parse(strings.TrimSpace(sub.URL)); err == nil {
			lp := strings.ToLower(u.Path)
			switch {
			case strings.HasSuffix(lp, ".srt"):
				f = "srt"
			case strings.HasSuffix(lp, ".ass"):
				f = "ass"
			case strings.HasSuffix(lp, ".ssa"):
				f = "ssa"
			case strings.HasSuffix(lp, ".vtt"):
				f = "vtt"
			}
		}
	}
	switch f {
	case "srt", "subrip":
		return "srt", "srt"
	case "ass", "ssa":
		return "ass", "vtt"
	case "vtt", "webvtt":
		return "vtt", "vtt"
	default:
		return f, "vtt"
	}
}

func looksLikeASSSubtitle(raw string) bool {
	s := strings.TrimPrefix(raw, "\uFEFF")
	return strings.Contains(s, "[Events]") || strings.Contains(s, "[Script Info]") || strings.Contains(s, "Dialogue:")
}

func (p *pluginMode) pluginSubtitles(scope *PlayScope, res plugin.ResolvedStream) []Subtitle {
	if scope == nil || len(res.Subtitles) == 0 {
		return nil
	}
	ordered := slices.Clone(res.Subtitles)
	slices.SortStableFunc(ordered, func(a, b plugin.SubtitleTrack) int {
		switch {
		case a.Default && !b.Default:
			return -1
		case !a.Default && b.Default:
			return 1
		default:
			return 0
		}
	})
	out := make([]Subtitle, 0, len(ordered))
	for i, sub := range ordered {
		subURL := strings.TrimSpace(sub.URL)
		if subURL == "" {
			continue
		}
		inFmt, outFmt := detectPluginSubtitleFormat(sub)
		mergedHeaders := map[string]string{}
		for k, v := range res.Headers {
			mergedHeaders[k] = v
		}
		for k, v := range sub.Headers {
			mergedHeaders[k] = v
		}
		targetURL := subURL
		srcFmt := inFmt
		fetchFn := func(ctx context.Context) (string, error) {
			cl := p.inst.MediaClient()
			if cl == nil {
				cl = pluginCoreDirectClient()
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
			if err != nil {
				return "", errBadRequest("字幕地址无效：" + err.Error())
			}
			for k, v := range mergedHeaders {
				req.Header.Set(k, v)
			}
			resp, err := cl.Do(req)
			if err != nil {
				return "", ErrUpstream(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return "", ErrUpstream(fmt.Errorf("字幕加载失败：%s", resp.Status))
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, maxPluginSubtitleBytes))
			if err != nil {
				return "", ErrUpstream(err)
			}
			raw := strings.TrimPrefix(string(data), "\uFEFF")
			if srcFmt == "ass" || srcFmt == "ssa" || (srcFmt == "" && looksLikeASSSubtitle(raw)) {
				return convertASSToVTT(raw), nil
			}
			return raw, nil
		}
		out = append(out, Subtitle{
			ID:     adaptFirst(sub.ID, fmt.Sprintf("sub-%d", i)),
			Label:  adaptFirst(sub.Label, sub.Lang, sub.ID, fmt.Sprintf("字幕 %d", i+1)),
			Lang:   sub.Lang,
			URL:    scope.Subtitle(outFmt, fetchFn),
			Format: outFmt,
		})
	}
	return out
}

func (p *pluginMode) resolveAndOpenStream(ctx context.Context, scope *PlayScope, token, preferredProvider, audioTrack string) (plugin.ResolvedStream, string, error) {
	audioTrack = strings.TrimSpace(audioTrack)
	resolvePref := preferredProvider
	if resolvePref == "" && audioTrack != "" {
		resolvePref = audioTrack
	}
	res, err := p.resolveStream(ctx, token, resolvePref)
	if err != nil {
		return plugin.ResolvedStream{}, "", err
	}
	if audioTrack != "" {
		for _, tr := range res.AudioTracks {
			if strings.TrimSpace(tr.ID) == audioTrack && strings.TrimSpace(tr.StreamURL) != "" {
				res.StreamURL = strings.TrimSpace(tr.StreamURL)
				break
			}
		}
	}
	mc := p.inst.MediaClient()
	seekable := !res.IsLiveStream()
	streamURL, err := openPluginCoreStream(ctx, scope, res.StreamURL, res.Headers, mc, seekable)
	if err == nil || preferredProvider != "" || audioTrack != "" || ctx.Err() != nil {
		return res, streamURL, err
	}

	triedURL := strings.TrimSpace(res.StreamURL)
	triedProvider := strings.TrimSpace(res.ProviderID)
	triedLabel := strings.TrimSpace(res.Label)
	maxAttempts := 3
	if !seekable {
		maxAttempts = 5
	}
	attempts := 0
	for _, ln := range res.Lines {
		if ctx.Err() != nil || attempts >= maxAttempts {
			break
		}
		if triedProvider != "" && strings.EqualFold(strings.TrimSpace(ln.ProviderID), triedProvider) && ln.ResolveRequired {
			if triedLabel == "" || strings.TrimSpace(ln.Label) == "" || strings.EqualFold(strings.TrimSpace(ln.Label), triedLabel) {
				continue
			}
		}
		cand := ln
		if ln.ResolveRequired {
			ticket := strings.TrimPrefix(strings.TrimSpace(ln.URL), "resolve://")
			if ticket == "" {
				continue
			}
			attempts++
			resolved, rerr := p.inst.ResolveLine(ctx, ticket)
			if rerr != nil || strings.TrimSpace(resolved.URL) == "" {
				continue
			}
			if resolved.ProviderID == "" {
				resolved.ProviderID = ln.ProviderID
			}
			if resolved.Label == "" {
				resolved.Label = ln.Label
			}
			cand = resolved
		} else {
			if strings.TrimSpace(cand.URL) == "" || strings.TrimSpace(cand.URL) == triedURL {
				continue
			}
			attempts++
		}
		candSeekable := seekable && !cand.IsLiveStream()
		su, serr := openPluginCoreStream(ctx, scope, cand.URL, res.Headers, mc, candSeekable)
		if serr == nil {
			res.StreamURL = cand.URL
			if cand.URLKind != "" {
				res.URLKind = cand.URLKind
			}
			if cand.IsLiveStream() {
				res.IsLive = true
			}
			if cand.ProviderID != "" {
				res.ProviderID = cand.ProviderID
			}
			if cand.Label != "" {
				res.Label = cand.Label
			}
			return res, su, nil
		}
	}
	return res, "", err
}

func isPluginDirectLine(providerID string, lines []plugin.LineOption) bool {
	if providerID == "direct" {
		return true
	}
	for _, l := range lines {
		if l.ProviderID == providerID && !l.ResolveRequired && l.URL != "" {
			return true
		}
	}
	return false
}

func pickPluginDirectLine(lines []plugin.LineOption) (plugin.LineOption, bool) {
	for _, l := range lines {
		if !l.ResolveRequired && strings.TrimSpace(l.URL) != "" {
			return l, true
		}
	}
	return plugin.LineOption{}, false
}

func (p *pluginMode) rememberPlay(variantID string, meta pluginPlayMeta) {
	if variantID == "" {
		return
	}
	p.mu.Lock()
	p.activePlays[variantID] = meta
	p.mu.Unlock()
}

// watchedEpisodes is the work's episodes played through, by HistoryKey.
func (p *pluginMode) watchedEpisodes(variantID string) map[string]bool {
	h, _ := p.hist().Get(variantID)
	return h.Watched
}

// resumePosition is where the episode goes on from, by the newer of the plugin's own
// history and the shared one when either was last on this episode.
func (p *pluginMode) resumePosition(variantID, episodeID, token string, epIdx int) int {
	var pos, dur int
	var at time.Time
	wantNum := epIdx + 1

	if hStore := p.hist(); hStore != nil {
		if h, ok := hStore.Get(variantID); ok {
			sameEp := (episodeID != "" && h.EpisodeID == episodeID) ||
				(token != "" && h.EpisodeToken == token) ||
				(h.EpisodeNum == wantNum)
			if sameEp {
				pos, dur, at = int(h.PositionSec), int(h.DurationSec), h.UpdatedAt
			}
		}
	}
	if p.e != nil && p.e.hub != nil {
		if it, ok := p.e.hub.Get(hub.Source(p.mode), variantID); ok && !it.Live {
			sameEp := it.Episode == 0 || it.Episode == wantNum
			if sameEp && (at.IsZero() || it.WatchedAt.After(at)) {
				pos, dur = int(it.Progress.Seconds()), int(it.Duration.Seconds())
			}
		}
	}
	return resumeSec(pos, dur)
}

func (p *pluginMode) emitPlayProgressAsync(ev plugin.PlayProgressEvent) {
	if p.e != nil && p.e.hub != nil && p.e.hub.Paused() {
		return
	}
	if !p.manifest().HasCapability(plugin.CapPlayProgress) {
		return
	}
	rep, ok := p.inst.(plugin.PlayProgressReporter)
	if !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = rep.ReportPlayProgress(ctx, ev)
	}()
}

func (p *pluginMode) startPlayProgressSession(scope *PlayScope, variantID, epID, epToken string, res plugin.ResolvedStream, resumePos, durSec int, isLive bool) {
	if scope == nil || !p.manifest().HasCapability(plugin.CapPlayProgress) {
		return
	}
	if _, ok := p.inst.(plugin.PlayProgressReporter); !ok {
		return
	}
	posSec := float64(resumePos)
	durationSec := float64(durSec)
	if isLive {
		posSec = 0
		durationSec = 0
	}
	sessID := scope.id
	st := &pluginPlaySession{
		variantID:     variantID,
		episodeID:     epID,
		episodeToken:  epToken,
		playSessionID: res.PlaySessionID,
		mediaSourceID: res.MediaSourceID,
		lastPosSec:    posSec,
		lastDurSec:    durationSec,
		isLive:        isLive,
	}
	p.mu.Lock()
	if p.playSessions == nil {
		p.playSessions = map[string]*pluginPlaySession{}
	}
	p.playSessions[sessID] = st
	p.mu.Unlock()

	p.emitPlayProgressAsync(plugin.PlayProgressEvent{
		Event:         plugin.PlayEventStart,
		WorkID:        variantID,
		EpisodeID:     epID,
		EpisodeToken:  epToken,
		PositionSec:   posSec,
		DurationSec:   durationSec,
		PlaySessionID: res.PlaySessionID,
		MediaSourceID: res.MediaSourceID,
	})

	scope.OnRelease(func() {
		p.mu.Lock()
		cur := p.playSessions[sessID]
		delete(p.playSessions, sessID)
		if cur == nil || cur.stopped {
			p.mu.Unlock()
			return
		}
		cur.stopped = true
		ev := plugin.PlayProgressEvent{
			Event:         plugin.PlayEventStop,
			WorkID:        cur.variantID,
			EpisodeID:     cur.episodeID,
			EpisodeToken:  cur.episodeToken,
			PositionSec:   cur.lastPosSec,
			DurationSec:   cur.lastDurSec,
			PlaySessionID: cur.playSessionID,
			MediaSourceID: cur.mediaSourceID,
		}
		p.mu.Unlock()
		p.emitPlayProgressAsync(ev)
	})
}

func (p *pluginMode) Play(ctx context.Context, scope *PlayScope, req PlayRequest) (PlaySession, error) {
	routeSpec := p.findRoute(req.RouteID)
	preferredProvider := adaptFirst(strings.TrimSpace(req.Quality), routeSpec.ProviderID)

	tokFromEp, epIDFromEp := decodePluginEpisodeID(req.EpisodeID)
	tokFromExtra := pluginExtraString(req.Extra, "token")
	epIDFromExtra := pluginExtraString(req.Extra, "episodeId")

	if tokFromEp == "" && req.EpisodeIndex == 0 && tokFromExtra != "" {
		if preferredProvider == "" {
			preferredProvider = pluginExtraString(req.Extra, "providerId")
		}
		res, streamURL, err := p.resolveAndOpenStream(ctx, scope, tokFromExtra, preferredProvider, req.AudioTrack)
		if err != nil {
			return PlaySession{}, err
		}
		variantID := adaptFirst(req.ID, tokFromExtra)
		realEpID := adaptFirst(res.EpisodeID, epIDFromExtra)
		title := adaptFirst(pluginExtraString(req.Extra, "title"), res.DisplayName, variantID)
		epTitle := adaptFirst(res.DisplayName, pluginExtraString(req.Extra, "episodeTitle"), "第1集")
		rawCoverURL := pluginExtraString(req.Extra, "cover")

		isLive := res.IsLiveStream()
		p.rememberPlay(variantID, pluginPlayMeta{
			title:        title,
			posterURL:    rawCoverURL,
			contentKind:  "short_drama",
			episodeID:    realEpID,
			episodeToken: tokFromExtra,
			episodeKey:   plugin.EpisodeItem{ID: epIDFromExtra, Token: tokFromExtra}.HistoryKey(),
			episodeNum:   1,
			episodeTitle: epTitle,
			providerID:   res.ProviderID,
			isLive:       isLive,
		})

		resumePos := 0
		if !isLive {
			resumePos = p.resumePosition(variantID, realEpID, tokFromExtra, 0)
			if resumePos == 0 && res.ResumePositionSec > 0 {
				resumePos = resumeSec(int(res.ResumePositionSec), int(res.DurationSec))
			}
		}
		sess := PlaySession{
			ID:                variantID,
			Title:             title,
			Subtitle:          epTitle,
			Cover:             p.e.ImageURL(p.mode, rawCoverURL),
			IsLive:            isLive,
			IsVertical:        true,
			AspectRatio:       9.0 / 16.0,
			StreamURL:         streamURL,
			StreamType:        pluginStreamType(res.URLKind, res.StreamURL),
			DurationSec:       int(res.DurationSec),
			ResumePositionSec: resumePos,
			Qualities:         pluginQualities(res),
			AudioTracks:       pluginAudioTracks(res.AudioTracks, req.AudioTrack),
			Routes:            p.routeRefs(p.activeRouteID(routeSpec, strings.TrimSpace(req.Quality), res)),
			Episodes:          []Episode{},
			Subtitles:         p.pluginSubtitles(scope, res),
		}
		if realEpID != "" && p.supportsDanmaku() {
			sess.Danmaku = DanmakuInfo{
				Supported: true,
				Mode:      "vod",
				Endpoint:  p.danmakuEndpoint(variantID, realEpID, 0),
			}
		}
		p.startPlayProgressSession(scope, variantID, realEpID, tokFromExtra, res, resumePos, sess.DurationSec, isLive)
		return sess, nil
	}

	variantID := strings.TrimSpace(req.ID)
	if tokFromEp == "" && strings.Contains(variantID, "|") {
		tokFromEp, epIDFromEp = decodePluginEpisodeID(variantID)
	}

	bundle, bundleErr := p.loadBundle(ctx, variantID)
	if bundleErr != nil && tokFromEp == "" {
		return PlaySession{}, bundleErr
	}

	var (
		idx     = max(req.EpisodeIndex, 0)
		token   = tokFromEp
		epID    = epIDFromEp
		epTitle string
		eps     []Episode
	)
	if len(bundle.Episodes) > 0 {
		eps = pluginEpisodes(bundle.Episodes, p.watchedEpisodes(variantID))
		if token != "" || epID != "" {
			if i := slices.IndexFunc(bundle.Episodes, func(e plugin.EpisodeItem) bool {
				return (token != "" && e.Token == token) || (epID != "" && e.ID == epID)
			}); i >= 0 {
				idx = i
			}
		} else if req.EpisodeIndex == 0 {
			idx = max(pluginCardEpisode(bundle.Episodes, variantID), 0)
		}
		idx = min(max(idx, 0), len(bundle.Episodes)-1)
		chosen := bundle.Episodes[idx]
		token = adaptFirst(token, chosen.Token)
		epID = adaptFirst(epID, chosen.ID)
		epTitle = eps[idx].Title
	}
	if token == "" {
		return PlaySession{}, ErrUpstream(errors.New("未获取到剧集播放凭证"))
	}

	res, streamURL, err := p.resolveAndOpenStream(ctx, scope, token, preferredProvider, req.AudioTrack)
	if err != nil {
		return PlaySession{}, err
	}

	card := bundle.Detail.Card
	realEpID := adaptFirst(res.EpisodeID, epID)
	title := adaptFirst(card.Title, res.DisplayName, variantID)
	subtitle := adaptFirst(epTitle, res.DisplayName)
	rawCoverURL := p.posterURL(card)
	isVert := card.ContentKind == "short_drama" || p.manifest().IsVertical
	aspectRatio := 16.0 / 9.0
	if isVert {
		aspectRatio = 9.0 / 16.0
	}
	author := strings.Join(card.Directors, " / ")
	if author == "" && len(card.Actors) > 0 {
		author = strings.Join(card.Actors[:min(3, len(card.Actors))], " / ")
	}

	isLive := res.IsLiveStream()
	p.rememberPlay(variantID, pluginPlayMeta{
		title:        title,
		posterURL:    rawCoverURL,
		counts:       plugin.EpisodeCounts{Current: bundle.Detail.CurrentEpisodeCount, Total: bundle.Detail.TotalEpisodeCount},
		contentKind:  card.ContentKind,
		kindLabel:    card.KindLabel,
		remarks:      card.Remarks,
		episodeID:    realEpID,
		episodeToken: token,
		episodeKey:   plugin.EpisodeItem{ID: epID, Token: token}.HistoryKey(),
		episodeNum:   idx + 1,
		episodeTitle: subtitle,
		providerID:   res.ProviderID,
		isLive:       isLive,
	})

	resumePos := 0
	if !isLive {
		resumePos = p.resumePosition(variantID, realEpID, token, idx)
		if resumePos == 0 && res.ResumePositionSec > 0 {
			resumePos = resumeSec(int(res.ResumePositionSec), int(res.DurationSec))
		}
	}
	sess := PlaySession{
		ID:                  variantID,
		Title:               title,
		Subtitle:            subtitle,
		Author:              author,
		Cover:               p.e.ImageURL(p.mode, rawCoverURL),
		IsLive:              isLive,
		IsVertical:          isVert,
		AspectRatio:         aspectRatio,
		StreamURL:           streamURL,
		StreamType:          pluginStreamType(res.URLKind, res.StreamURL),
		DurationSec:         int(res.DurationSec),
		ResumePositionSec:   resumePos,
		Qualities:           pluginQualities(res),
		AudioTracks:         pluginAudioTracks(res.AudioTracks, req.AudioTrack),
		Routes:              p.routeRefs(p.activeRouteID(routeSpec, strings.TrimSpace(req.Quality), res)),
		Episodes:            eps,
		CurrentEpisodeIndex: idx,
		Subtitles:           p.pluginSubtitles(scope, res),
	}
	if isLive {
		sess.Description = adaptFirst(bundle.Detail.Description, card.Description)
		sess.Subtitle = adaptFirst(card.Remarks, subtitle)
	}
	if s := bundle.Detail.Social; s != nil {
		sess.Author = adaptFirst(s.AuthorName, author)
		sess.AuthorID, sess.AuthorToken = s.AuthorID, s.AuthorToken
		sess.AuthorAvatar = p.e.ImageURL(p.mode, s.AuthorAvatar)
		sess.Actions = p.noteActions(*s)
		// The note's own text: a phone's swipe player has no detail page to read it on (#1484).
		if text := pluginDetailDescription(bundle.Detail); text != title {
			sess.Description = text
		}
		sess.PubTime, sess.IPLabel = s.TimeText, s.Location
	}
	if p.mode == "radio" {
		sess.Actions = PlayActions{CanCollect: true, Collected: p.e.hub.IsBookmarked(hubSource(p.mode), variantID)}
	}
	if realEpID != "" && p.supportsDanmaku() {
		sess.Danmaku = DanmakuInfo{
			Supported: true,
			Mode:      "vod",
			Endpoint:  p.danmakuEndpoint(variantID, realEpID, idx),
		}
	}
	if idx+1 < len(eps) {
		next := p.catalogCard(card)
		next.Episode = idx + 2
		next.Subtitle = eps[idx+1].Title
		sess.NextCard = &next
	}
	p.startPlayProgressSession(scope, variantID, realEpID, token, res, resumePos, sess.DurationSec, isLive)
	return sess, nil
}

func (p *pluginMode) danmakuRequest(ctx context.Context, workID, epID string) plugin.DanmakuRequest {
	req := plugin.DanmakuRequest{EpisodeID: epID}
	if workID == "" {
		return req
	}
	bundle, err := p.loadBundle(ctx, workID)
	if err != nil {
		return req // the plugin's own danmaku needs only the id
	}
	req.Title, req.ContentKind = bundle.Detail.Card.Title, bundle.Detail.Card.ContentKind
	if i := pluginCardEpisode(bundle.Episodes, epID); i >= 0 {
		req.EpisodeNumber = cmp.Or(bundle.Episodes[i].Number, i+1)
	}
	return req
}

func (p *pluginMode) Danmaku(ctx context.Context, id string, ep, seg int) ([]DanmakuItem, error) {
	if !p.supportsDanmaku() {
		return []DanmakuItem{}, nil
	}
	if seg < 0 || seg > int((1<<63-1)/adaptDanmakuSeg)-1 {
		return []DanmakuItem{}, nil
	}
	var workID, realEpID string
	if vid, eid, ok := strings.Cut(strings.TrimSpace(id), "|"); ok && strings.TrimSpace(eid) != "" {
		workID, realEpID = strings.TrimSpace(vid), strings.TrimSpace(eid)
	} else if eid, ok := strings.CutPrefix(strings.TrimSpace(id), "ep:"); ok && strings.TrimSpace(eid) != "" {
		realEpID = strings.TrimSpace(eid)
	} else {
		bundle, err := p.loadBundle(ctx, id)
		if err != nil {
			return nil, err
		}
		if ep < 0 || ep >= len(bundle.Episodes) {
			return nil, errBadRequest("没有这一集")
		}
		workID, realEpID = strings.TrimSpace(id), bundle.Episodes[ep].ID
	}
	if realEpID == "" {
		return []DanmakuItem{}, nil
	}
	all, ok := p.danmaku.get(realEpID)
	if !ok {
		var err error
		if all, err = p.inst.Danmaku(ctx, p.danmakuRequest(ctx, workID, realEpID)); err != nil {
			if errors.Is(err, plugin.ErrUnsupported) {
				return []DanmakuItem{}, nil
			}
			return nil, err
		}
		p.danmaku.put(realEpID, all)
	}
	fromSec := (time.Duration(seg) * adaptDanmakuSeg).Seconds()
	toSec := (time.Duration(seg+1) * adaptDanmakuSeg).Seconds()
	out := []DanmakuItem{}
	for _, it := range all {
		text := strings.TrimSpace(it.Text)
		sec := it.TimeMs / 1000.0
		if text == "" || sec < fromSec || sec >= toSec {
			continue
		}
		mode := it.Mode
		if mode != 4 && mode != 5 {
			mode = 1
		}
		out = append(out, DanmakuItem{
			TimeSec: sec,
			Text:    text,
			Color:   adaptColor(it.Color),
			Mode:    mode,
			Size:    25,
		})
	}
	slices.SortStableFunc(out, func(a, b DanmakuItem) int {
		switch {
		case a.TimeSec < b.TimeSec:
			return -1
		case a.TimeSec > b.TimeSec:
			return 1
		default:
			return 0
		}
	})
	return out, nil
}

func (p *pluginMode) Search(ctx context.Context, q, cursor string) (SearchSection, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return SearchSection{Items: []MediaCard{}}, nil
	}
	page := max(1, adaptAtoi(cursor))
	pg, err := p.inst.BrowseCatalog(ctx, plugin.BrowseQuery{
		Query: q,
		Page:  page,
		Limit: pluginPageSize,
	})
	cards := p.catalogCards(pg.Cards)
	seen := make(map[string]bool, len(cards))
	for _, c := range cards {
		seen[c.ID] = true
	}

	if page == 1 && p.manifest().HasCapability(plugin.CapAISearch) && (len(cards) < 3 || utf8.RuneCountInString(q) >= 10) {
		aiCtx, cancel := context.WithTimeout(ctx, pluginAISearchTimeout)
		aiRes, aiErr := p.inst.AISearch(aiCtx, q, nil)
		cancel()
		if aiErr == nil {
			snippet := pluginAnswerSnippet(aiRes.Answer, 48)
			for _, ac := range aiRes.Cards {
				if ac.ID == "" || seen[ac.ID] {
					continue
				}
				seen[ac.ID] = true
				mc := p.catalogCard(ac)
				mc.Badge = "AI找片"
				if snippet != "" {
					if mc.Subtitle == "" {
						mc.Subtitle = snippet
					} else {
						mc.Subtitle = mc.Subtitle + " · " + snippet
					}
				}
				cards = append(cards, mc)
			}
		}
	}

	if err != nil && len(cards) == 0 {
		return SearchSection{}, err
	}
	var nextCursor string
	if pg.HasMore {
		nextCursor = strconv.Itoa(page + 1)
	}
	return SearchSection{
		Items:      adaptCards(cards),
		NextCursor: nextCursor,
	}, nil
}

func (p *pluginMode) aiSearch(ctx context.Context, prompt string) (string, []MediaCard, error) {
	res, err := p.inst.AISearch(ctx, prompt, nil)
	if err != nil {
		return "", nil, err
	}
	return res.Answer, adaptCards(p.catalogCards(res.Cards)), nil
}

func pluginAnswerSnippet(answer string, maxRunes int) string {
	flat := strings.Join(strings.Fields(strings.TrimSpace(answer)), " ")
	if flat == "" || maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(flat) <= maxRunes {
		return flat
	}
	runes := []rune(flat)
	return string(runes[:maxRunes]) + "…"
}

func (p *pluginMode) Suggest(ctx context.Context, q string) ([]string, error) {
	items, err := p.inst.Suggest(ctx, strings.TrimSpace(q))
	if err != nil {
		if errors.Is(err, plugin.ErrUnsupported) {
			return nil, nil
		}
		return nil, err
	}
	return pluginSuggestionLabels(items), nil
}

func (p *pluginMode) Hot(ctx context.Context) ([]string, error) {
	items, err := p.inst.Suggest(ctx, "")
	if err != nil {
		if errors.Is(err, plugin.ErrUnsupported) {
			return nil, nil
		}
		return nil, err
	}
	return pluginSuggestionLabels(items), nil
}

func pluginSuggestionLabels(items []plugin.Suggestion) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		label := strings.TrimSpace(it.Label)
		if label != "" && !slices.Contains(out, label) {
			out = append(out, label)
		}
	}
	return out
}

func (p *pluginMode) Report(_ context.Context, r ProgressReport) error {
	variantID := adaptFirst(r.ID, r.Card.ID)
	if variantID == "" || r.PositionSec < 0 {
		return nil
	}
	epNum := max(r.EpisodeIndex+1, 1)

	var progressEv *plugin.PlayProgressEvent
	p.mu.Lock()
	meta := p.activePlays[variantID]
	if st := p.playSessions[strings.TrimSpace(r.SessionID)]; st != nil {
		if !st.isLive {
			st.lastPosSec = float64(r.PositionSec)
			if r.DurationSec > 0 {
				st.lastDurSec = float64(r.DurationSec)
			}
		}
		evKind := plugin.PlayEventProgress
		if r.Finished {
			if st.stopped {
				evKind = ""
			} else {
				st.stopped = true
				evKind = plugin.PlayEventStop
			}
		}
		if evKind != "" {
			progressEv = &plugin.PlayProgressEvent{
				Event:         evKind,
				WorkID:        adaptFirst(st.variantID, variantID),
				EpisodeID:     st.episodeID,
				EpisodeToken:  st.episodeToken,
				PositionSec:   st.lastPosSec,
				DurationSec:   st.lastDurSec,
				PlaySessionID: st.playSessionID,
				MediaSourceID: st.mediaSourceID,
			}
		}
	} else {
		reqTok, reqEpID := decodePluginEpisodeID(r.EpisodeID)
		posSec := float64(r.PositionSec)
		durSec := float64(r.DurationSec)
		if meta.isLive {
			posSec = 0
			durSec = 0
		}
		evKind := plugin.PlayEventProgress
		if r.Finished {
			evKind = plugin.PlayEventStop
		}
		progressEv = &plugin.PlayProgressEvent{
			Event:        evKind,
			WorkID:       variantID,
			EpisodeID:    adaptFirst(reqEpID, meta.episodeID),
			EpisodeToken: adaptFirst(reqTok, meta.episodeToken),
			PositionSec:  posSec,
			DurationSec:  durSec,
		}
	}
	p.mu.Unlock()

	if progressEv != nil {
		p.emitPlayProgressAsync(*progressEv)
	}

	hStore := p.hist()
	if hStore == nil {
		return nil
	}

	prev, _ := hStore.Get(variantID)
	var epID, epToken, epKey, epTitle, providerID string
	if meta.episodeNum == epNum {
		epKey = meta.episodeKey
		epID = meta.episodeID
		epToken = meta.episodeToken
		epTitle = meta.episodeTitle
		providerID = meta.providerID
	}
	if (epID == "" || epToken == "") && p.bundles != nil {
		if b, ok := p.bundles.get(variantID); ok && r.EpisodeIndex >= 0 && r.EpisodeIndex < len(b.Episodes) {
			ep := b.Episodes[r.EpisodeIndex]
			epKey = adaptFirst(epKey, ep.HistoryKey())
			epID = adaptFirst(epID, ep.ID)
			epToken = adaptFirst(epToken, ep.Token)
			epTitle = adaptFirst(epTitle, ep.Title)
		}
	}
	if prev.EpisodeNum == epNum {
		epID = adaptFirst(epID, prev.EpisodeID)
		epToken = adaptFirst(epToken, prev.EpisodeToken)
		epTitle = adaptFirst(epTitle, prev.EpisodeTitle)
	}
	providerID = adaptFirst(providerID, meta.providerID, prev.ProviderID)

	posSec := float64(r.PositionSec)
	durSec := float64(r.DurationSec)
	if meta.isLive {
		posSec = 0
		durSec = 0
	}
	var watched map[string]bool
	if epKey != "" && !meta.isLive && (r.Finished || plugin.PlayedThrough(posSec, durSec)) {
		watched = map[string]bool{epKey: true}
	}
	hStore.Put(plugin.HistoryEntry{
		VariantID:    variantID,
		Title:        adaptFirst(r.Card.Title, meta.title, prev.Title, variantID),
		PosterURL:    adaptFirst(rawCover(r.Card.Cover), meta.posterURL, prev.PosterURL),
		ContentKind:  adaptFirst(meta.contentKind, prev.ContentKind),
		KindLabel:    adaptFirst(meta.kindLabel, prev.KindLabel),
		Remarks:      adaptFirst(r.Card.Badge, meta.remarks, prev.Remarks),
		EpisodeID:    epID,
		EpisodeToken: epToken,
		EpisodeNum:   epNum,
		EpisodeTitle: epTitle,
		ProviderID:   providerID,
		PositionSec:  posSec,
		DurationSec:  durSec,
		UpdatedAt:    time.Now().UTC(),
		Watched:      watched,
		Counts:       meta.counts,
	})
	return hStore.Flush()
}

func (p *pluginMode) Recent(context.Context) ([]hub.Item, error) {
	hStore := p.hist()
	if hStore == nil {
		return nil, nil
	}
	entries := hStore.List()
	out := make([]hub.Item, 0, len(entries))
	for _, e := range entries {
		if e.VariantID == "" {
			continue
		}
		out = append(out, hub.Item{
			Source:       hub.Source(p.mode),
			ID:           e.VariantID,
			Episode:      max(e.EpisodeNum, 1),
			EpisodeTitle: e.EpisodeText(),
			Title:        e.Title,
			Cover:        e.PosterURL,
			ContentKind:  e.ContentKind,
			Duration:     time.Duration(e.DurationSec * float64(time.Second)),
			Progress:     time.Duration(e.PositionSec * float64(time.Second)),
			WatchedAt:    e.UpdatedAt,
		})
	}
	return out, nil
}

func (p *pluginMode) Auth(ctx context.Context) AuthState {
	actx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	st, err := p.inst.AuthStatus(actx)
	signedIn := err == nil && st.SignedIn
	account := ""
	if signedIn {
		account = adaptFirst(st.Nickname, st.UserID)
	}
	m := p.manifest()
	canImport := len(m.Capabilities) == 0 || m.HasCapability(plugin.CapCookieAuth)
	canQR := m.HasCapability(plugin.CapQRLogin)
	if _, ok := p.inst.(plugin.QRAuthenticator); !ok {
		canQR = false
	}
	return AuthState{
		SignedIn:  signedIn,
		Account:   account,
		CanQR:     canQR,
		CanImport: canImport,
	}
}

func (p *pluginMode) QRStart(ctx context.Context) (QRStart, error) {
	qa, ok := p.inst.(plugin.QRAuthenticator)
	if !ok || !p.manifest().HasCapability(plugin.CapQRLogin) {
		return QRStart{}, ErrUnsupported(p.label() + "不支持直接扫码登录，请用手机扫码助手导入 Cookie，或在左侧「桌面伴侣」一键同步电脑登录")
	}
	s, err := qa.QRSessionStart(ctx)
	if err != nil {
		return QRStart{}, err
	}
	return QRStart{
		SessionID:       s.SessionID,
		QRURL:           s.QRURL,
		ExpiresInSec:    s.ExpiresInSec,
		PollIntervalSec: s.PollIntervalSec,
		Hint:            adaptFirst(s.Hint, "打开"+p.label()+" App 扫码登录"),
	}, nil
}

func (p *pluginMode) QRPoll(ctx context.Context, sessionID string) (QRPoll, error) {
	qa, ok := p.inst.(plugin.QRAuthenticator)
	if !ok || !p.manifest().HasCapability(plugin.CapQRLogin) {
		return QRPoll{}, ErrUnsupported(p.label() + "不支持扫码登录")
	}
	r, err := qa.QRSessionPoll(ctx, sessionID)
	if err != nil {
		return QRPoll{}, err
	}
	switch strings.ToLower(strings.TrimSpace(r.Status)) {
	case QRConfirmed:
		return QRPoll{Status: QRConfirmed, Account: r.Account, Message: r.Message}, nil
	case QRScanned:
		return QRPoll{Status: QRScanned, Message: adaptFirst(r.Message, "已扫码，请在手机上确认")}, nil
	case QRExpired:
		return QRPoll{Status: QRExpired, Message: adaptFirst(r.Message, "二维码已过期，请刷新")}, nil
	case QRFailed:
		return QRPoll{Status: QRFailed, Message: adaptFirst(r.Message, "扫码登录失败")}, nil
	default:
		return QRPoll{Status: QRWaiting, Message: adaptFirst(r.Message, "等待扫码…")}, nil
	}
}

func (p *pluginMode) ImportAuth(ctx context.Context, raw []byte) (AuthState, error) {
	if m := p.manifest(); len(m.Capabilities) > 0 && !m.HasCapability(plugin.CapCookieAuth) {
		return AuthState{}, ErrUnsupported(p.label() + "不支持导入 Cookie 登录")
	}
	cookieStr, err := extractPluginCookie(raw)
	if err != nil {
		return AuthState{}, errBadRequest(err.Error())
	}
	if err := p.inst.ImportCookie(cookieStr); err != nil {
		if errors.Is(err, plugin.ErrUnsupported) {
			return AuthState{}, ErrUnsupported(p.label() + "不支持导入 Cookie 登录")
		}
		return AuthState{}, errBadRequest("导入" + p.label() + " Cookie 失败：" + err.Error())
	}
	p.Trim()
	return p.Auth(ctx), nil
}

var (
	pluginCurlCookieFlagSingleRe   = regexp.MustCompile(`(?i)(?:^|\s)(?:-b|--cookie)\s+\$?'([^']*)'`)
	pluginCurlCookieFlagDoubleRe   = regexp.MustCompile(`(?i)(?:^|\s)(?:-b|--cookie)\s+"((?:\\.|[^"\\])*)"`)
	pluginCurlCookieHeaderSingleRe = regexp.MustCompile(`(?i)(?:^|\s)(?:-H|--header)\s+\$?'cookie\s*:\s*([^']*)'`)
	pluginCurlCookieHeaderDoubleRe = regexp.MustCompile(`(?i)(?:^|\s)(?:-H|--header)\s+"cookie\s*:\s*((?:\\.|[^"\\])*)"`)
	pluginFetchCookieDoubleRe      = regexp.MustCompile(`(?i)(?:^|[\s,{])["']?cookie["']?\s*:\s*"((?:\\.|[^"\\])*)"`)
	pluginFetchCookieSingleRe      = regexp.MustCompile(`(?i)(?:^|[\s,{])["']?cookie["']?\s*:\s*'((?:\\.|[^'\\])*)'`)
)

type pluginCookieKV struct {
	Name           string          `json:"name"`
	Value          string          `json:"value"`
	Expires        json.RawMessage `json:"expires"`
	ExpirationDate json.RawMessage `json:"expirationDate"`
}

func parsePluginCookieExpSec(raw json.RawMessage) float64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	if strings.HasPrefix(s, `"`) {
		var str string
		if json.Unmarshal(raw, &str) == nil {
			s = strings.TrimSpace(str)
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return v
}

func joinPluginCookieKVs(items []pluginCookieKV, nowSec float64) string {
	order := make([]string, 0, len(items))
	vals := make(map[string]string, len(items))
	for _, c := range items {
		exp := parsePluginCookieExpSec(c.ExpirationDate)
		if exp == 0 {
			exp = parsePluginCookieExpSec(c.Expires)
		}
		if exp > 0 && exp <= nowSec {
			continue
		}
		k, v := strings.TrimSpace(c.Name), strings.TrimSpace(c.Value)
		if k == "" || v == "" {
			continue
		}
		if _, exists := vals[k]; !exists {
			order = append(order, k)
		}
		vals[k] = v
	}
	if len(order) == 0 {
		return ""
	}
	pairs := make([]string, 0, len(order))
	for _, k := range order {
		pairs = append(pairs, k+"="+vals[k])
	}
	return strings.Join(pairs, "; ")
}

func unescapePluginCmdCurl(s string) string {
	s = strings.ReplaceAll(s, "^\r\n", " ")
	s = strings.ReplaceAll(s, "^\n", " ")
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '^' && i+1 < len(s) {
			i++
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func unescapePluginJSString(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case '"', '\'', '\\':
				i++
				b.WriteByte(s[i])
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func looksLikePluginCurl(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(low, "curl ") ||
		strings.HasPrefix(low, "curl\t") ||
		strings.HasPrefix(low, "curl.exe ") ||
		strings.HasPrefix(low, "curl.exe\t")
}

func extractPluginCurlCookie(s string) string {
	flat := s
	if strings.Contains(flat, "^\r\n") || strings.Contains(flat, "^\n") || strings.Contains(flat, `^"`) {
		flat = unescapePluginCmdCurl(flat)
	}
	flat = strings.ReplaceAll(flat, "\\\r\n", " ")
	flat = strings.ReplaceAll(flat, "\\\n", " ")

	if m := pluginCurlCookieFlagSingleRe.FindStringSubmatch(flat); len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	if m := pluginCurlCookieFlagDoubleRe.FindStringSubmatch(flat); len(m) > 1 {
		return strings.TrimSpace(unescapePluginJSString(m[1]))
	}
	if m := pluginCurlCookieHeaderSingleRe.FindStringSubmatch(flat); len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	if m := pluginCurlCookieHeaderDoubleRe.FindStringSubmatch(flat); len(m) > 1 {
		return strings.TrimSpace(unescapePluginJSString(m[1]))
	}
	return ""
}

func looksLikePluginFetch(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if strings.HasPrefix(low, "await ") {
		low = strings.TrimSpace(low[len("await "):])
	}
	if !strings.HasPrefix(low, "fetch") {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(low[len("fetch"):]), "(")
}

func extractPluginFetchCookie(s string) string {
	if m := pluginFetchCookieDoubleRe.FindStringSubmatch(s); len(m) > 1 {
		return strings.TrimSpace(unescapePluginJSString(m[1]))
	}
	if m := pluginFetchCookieSingleRe.FindStringSubmatch(s); len(m) > 1 {
		return strings.TrimSpace(unescapePluginJSString(m[1]))
	}
	return ""
}

func looksLikePluginNetscape(s string) bool {
	if strings.Contains(s, "# Netscape HTTP Cookie File") || strings.Contains(s, "# HTTP Cookie File") {
		return true
	}
	for _, rawLine := range strings.Split(s, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if len(line) >= len("#httponly_") && strings.EqualFold(line[:len("#httponly_")], "#httponly_") {
			line = line[len("#httponly_"):]
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		return strings.Count(line, "\t") >= 6
	}
	return false
}

func parsePluginNetscapeCookies(s string, nowSec float64) string {
	var order []string
	vals := map[string]string{}
	for _, rawLine := range strings.Split(s, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if len(line) >= len("#httponly_") && strings.EqualFold(line[:len("#httponly_")], "#httponly_") {
			line = line[len("#httponly_"):]
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 7 {
			continue
		}
		if expStr := strings.TrimSpace(parts[4]); expStr != "" {
			if expF, err := strconv.ParseFloat(expStr, 64); err == nil && expF > 0 && expF <= nowSec {
				continue
			}
		}
		name := strings.TrimSpace(parts[5])
		val := strings.TrimSpace(strings.Join(parts[6:], "\t"))
		if name == "" || val == "" {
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
	pairs := make([]string, 0, len(order))
	for _, name := range order {
		pairs = append(pairs, name+"="+vals[name])
	}
	return strings.Join(pairs, "; ")
}

func extractPluginCookie(raw []byte) (string, error) {
	return extractPluginCookieDepth(raw, 0)
}

func extractPluginCookieDepth(raw []byte, depth int) (string, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return "", errors.New("缺少 Cookie 内容")
	}
	var asStr string
	if json.Unmarshal([]byte(trimmed), &asStr) == nil {
		trimmed = strings.TrimSpace(asStr)
		if trimmed == "" {
			return "", errors.New("缺少 Cookie 内容")
		}
	}
	nowSec := float64(time.Now().Unix())

	if looksLikePluginCurl(trimmed) {
		extracted := extractPluginCurlCookie(trimmed)
		if extracted == "" {
			return "", errors.New("未在 cURL 命令中找到 Cookie")
		}
		return extracted, nil
	}
	if looksLikePluginFetch(trimmed) {
		extracted := extractPluginFetchCookie(trimmed)
		if extracted == "" {
			return "", errors.New("未在 fetch 代码中找到 Cookie")
		}
		return extracted, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []pluginCookieKV
		if err := json.Unmarshal([]byte(trimmed), &arr); err != nil {
			return "", errors.New("Cookie JSON 数组格式无效")
		}
		out := joinPluginCookieKVs(arr, nowSec)
		if out == "" {
			return "", errors.New("Cookie 数组里没有有效的键值")
		}
		return out, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj struct {
			Cookie  string           `json:"cookie"`
			Cookies []pluginCookieKV `json:"cookies"`
		}
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			if c := strings.TrimSpace(obj.Cookie); c != "" {
				if depth < 2 {
					return extractPluginCookieDepth([]byte(c), depth+1)
				}
				return c, nil
			}
			if len(obj.Cookies) > 0 {
				if out := joinPluginCookieKVs(obj.Cookies, nowSec); out != "" {
					return out, nil
				}
			}
		}
		var flat map[string]string
		if json.Unmarshal([]byte(trimmed), &flat) == nil && len(flat) > 0 {
			var pairs []string
			for _, k := range slices.Sorted(maps.Keys(flat)) {
				kk, vv := strings.TrimSpace(k), strings.TrimSpace(flat[k])
				if kk != "" && vv != "" {
					pairs = append(pairs, kk+"="+vv)
				}
			}
			if len(pairs) > 0 {
				return strings.Join(pairs, "; "), nil
			}
		}
		return "", errors.New("Cookie JSON 对象里缺少 cookie 字段")
	}
	if looksLikePluginNetscape(trimmed) {
		out := parsePluginNetscapeCookies(trimmed, nowSec)
		if out == "" {
			return "", errors.New("cookies.txt 中没有有效的未过期 Cookie")
		}
		return out, nil
	}
	return trimmed, nil
}

func (p *pluginMode) Logout(ctx context.Context) error {
	p.Trim()
	return p.inst.Logout(ctx)
}

// modeIcon serves GET /api/v1/modes/{mode}/icon.
func (c *Core) modeIcon(w http.ResponseWriter, r *http.Request) {
	pm, ok := c.pluginManifest(Mode(strings.TrimSpace(r.PathValue("mode"))))
	if !ok {
		writeError(w, errNotFound("图标不存在"))
		return
	}
	switch {
	case len(pm.PNGBytes) > 0:
		writeImage(w, "image/png", pm.PNGBytes)
	case len(pm.IconBytes) > 0:
		writeImage(w, "image/svg+xml", pm.IconBytes)
	default:
		writeError(w, errNotFound("图标不存在"))
	}
}

// modeAISearch serves POST /api/v1/modes/{mode}/ai_search.
func (c *Core) modeAISearch(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	pm, ok := a.(*pluginMode)
	if !ok || !pm.manifest().HasCapability(plugin.CapAISearch) {
		return nil, ErrUnsupported(c.modeMetaOf(m).Label + "不支持 AI 智能找片")
	}
	var body struct {
		Prompt string `json:"prompt"`
		Query  string `json:"query"`
	}
	if err := decodeBody(r, &body); err != nil {
		return nil, err
	}
	prompt := adaptFirst(strings.TrimSpace(body.Prompt), strings.TrimSpace(body.Query))
	if prompt == "" {
		return nil, errBadRequest("缺少 prompt")
	}
	answer, items, err := pm.aiSearch(r.Context(), prompt)
	if err != nil {
		return nil, err
	}
	return map[string]any{"answer": answer, "items": items}, nil
}

func toPluginSettingsWire(in plugin.SettingsSchema) PluginSettingsWire {
	sections := make([]PluginSettingsSectionWire, 0, len(in.Sections))
	for _, sec := range in.Sections {
		fields := make([]PluginSettingFieldWire, 0, len(sec.Fields))
		for _, f := range sec.Fields {
			val := f.Value
			hasSecret := f.HasSecret
			if strings.EqualFold(strings.TrimSpace(f.Kind), plugin.SettingKindPassword) {
				if val != "" {
					hasSecret = true
				}
				val = ""
			}
			var opts []FilterOption
			if len(f.Options) > 0 {
				opts = make([]FilterOption, len(f.Options))
				for i, o := range f.Options {
					opts[i] = FilterOption{Value: o.Value, Label: o.Label}
				}
			}
			var items []PluginSettingListItemWire
			if len(f.Items) > 0 {
				items = make([]PluginSettingListItemWire, len(f.Items))
				for i, it := range f.Items {
					items[i] = PluginSettingListItemWire{
						ID:        it.ID,
						Title:     it.Title,
						Subtitle:  it.Subtitle,
						Badge:     it.Badge,
						Enabled:   it.Enabled,
						HasToggle: it.HasToggle,
						Removable: it.Removable,
					}
				}
			}
			fields = append(fields, PluginSettingFieldWire{
				Key:         f.Key,
				Kind:        f.Kind,
				Label:       f.Label,
				Description: f.Description,
				Placeholder: f.Placeholder,
				Value:       val,
				HasSecret:   hasSecret,
				Badge:       f.Badge,
				BoolValue:   f.BoolValue,
				Options:     opts,
				ActionID:    f.ActionID,
				ButtonLabel: f.ButtonLabel,
				Items:       items,
			})
		}
		sections = append(sections, PluginSettingsSectionWire{
			ID:          sec.ID,
			Title:       sec.Title,
			Description: sec.Description,
			Fields:      fields,
		})
	}
	return PluginSettingsWire{
		Title:      in.Title,
		Status:     in.Status,
		StatusTone: in.StatusTone,
		Sections:   sections,
	}
}

func toPluginSettingActionResultWire(res plugin.ActionResult, inst plugin.Instance) PluginSettingActionResultWire {
	out := PluginSettingActionResultWire{
		Message: plugin.ScrubSecrets(inst, res.Message),
		Reload:  res.Reload,
	}
	if res.Schema != nil {
		sw := toPluginSettingsWire(*res.Schema)
		out.Schema = &sw
	}
	return out
}

func scrubPluginErr(inst plugin.Instance, err error, unsupportedMsg string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, plugin.ErrUnsupported) {
		return ErrUnsupported(unsupportedMsg)
	}
	var ce *Error
	if errors.As(err, &ce) {
		cp := *ce
		cp.Message = plugin.ScrubSecrets(inst, cp.Message)
		return &cp
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New(plugin.ScrubSecrets(inst, err.Error()))
}

func (c *Core) configurablePluginMode(m Mode, a adapter) (*pluginMode, plugin.Configurable, error) {
	pm, ok := a.(*pluginMode)
	if !ok || !pm.manifest().HasCapability(plugin.CapSettings) {
		return nil, nil, ErrUnsupported(c.modeMetaOf(m).Label + "不支持插件设置")
	}
	cfg, ok := pm.inst.(plugin.Configurable)
	if !ok {
		return nil, nil, ErrUnsupported(c.modeMetaOf(m).Label + "不支持插件设置")
	}
	return pm, cfg, nil
}

func (c *Core) getPluginSettings(ctx context.Context, m Mode, a adapter) (PluginSettingsWire, error) {
	pm, cfg, err := c.configurablePluginMode(m, a)
	if err != nil {
		return PluginSettingsWire{}, err
	}
	schema, err := cfg.SettingsSchema(ctx)
	if err != nil {
		return PluginSettingsWire{}, scrubPluginErr(pm.inst, err, c.modeMetaOf(m).Label+"不支持插件设置")
	}
	return toPluginSettingsWire(schema), nil
}

func (c *Core) callPluginSettingAction(ctx context.Context, m Mode, a adapter, actionID string, payload map[string]string) (PluginSettingActionResultWire, error) {
	pm, cfg, err := c.configurablePluginMode(m, a)
	if err != nil {
		return PluginSettingActionResultWire{}, err
	}
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return PluginSettingActionResultWire{}, errBadRequest("缺少 actionId")
	}
	res, err := cfg.CallAction(ctx, actionID, payload)
	if err != nil {
		return PluginSettingActionResultWire{}, scrubPluginErr(pm.inst, err, c.modeMetaOf(m).Label+"不支持插件设置")
	}
	if res.Reload {
		pm.Trim()
		c.env.events.Emit(EvPluginSettingsUpdated, map[string]any{"mode": m, "reload": true})
		c.emitAuth(ctx, m, pm)
	}
	return toPluginSettingActionResultWire(res, pm.inst), nil
}

// modePluginSettings serves GET /api/v1/modes/{mode}/settings.
func (c *Core) modePluginSettings(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	return c.getPluginSettings(r.Context(), m, a)
}

// modePluginSettingAction serves POST /api/v1/modes/{mode}/settings/action.
func (c *Core) modePluginSettingAction(r *http.Request) (any, error) {
	m, a, err := c.pathMode(r)
	if err != nil {
		return nil, err
	}
	var req PluginSettingActionRequest
	if err := decodeBody(r, &req); err != nil {
		return nil, err
	}
	return c.callPluginSettingAction(r.Context(), m, a, req.ActionID, req.Payload)
}

// listPlugins serves GET /api/v1/plugins.
func (c *Core) listPlugins(*http.Request) (any, error) {
	c.syncPluginModes()
	var list []PluginInfo
	if c.plugins != nil {
		for _, m := range c.plugins.Manifests() {
			list = append(list, toPluginInfo(m))
		}
	}
	if list == nil {
		list = []PluginInfo{}
	}
	return map[string]any{"plugins": list}, nil
}

// installPlugin serves POST /api/v1/plugins.
func (c *Core) installPlugin(r *http.Request) (any, error) {
	if c.plugins == nil {
		return nil, ErrUnsupported("插件注册表未启用")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		return nil, errBadRequest("请求没有传完：" + err.Error())
	}
	bundle, err := decodePluginBundle(raw)
	if err != nil {
		return nil, errBadRequest(err.Error())
	}
	info, err := c.installBundle(bundle)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "plugin": info}, nil
}

func (c *Core) installBundle(bundle plugin.Bundle) (PluginInfo, error) {
	c.profileMu.Lock()
	defer c.profileMu.Unlock()
	before := c.allModes()
	m, err := c.plugins.Install(bundle)
	if err != nil {
		return PluginInfo{}, errBadRequest(err.Error())
	}
	c.syncPluginModes()
	if slices.Contains(before, Mode(m.ID)) {
		// An update keeps whether the user shows or hides it.
		c.env.settings.updateAllModes(c.allModes())
	} else if err := c.env.settings.installed(Mode(m.ID), c.allModes()); err != nil {
		return PluginInfo{}, err
	}
	return toPluginInfo(m), nil
}

// removePlugin serves DELETE /api/v1/plugins/{id}.
func (c *Core) removePlugin(r *http.Request) (any, error) {
	if c.plugins == nil {
		return nil, ErrUnsupported("插件注册表未启用")
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, errBadRequest("缺少插件 id")
	}
	c.profileMu.Lock()
	defer c.profileMu.Unlock()
	if _, ok := c.plugins.Manifest(id); !ok {
		return nil, errNotFound("未知插件：" + id)
	}
	if l := c.lazyModeOf(Mode(id)); l != nil {
		l.reset()
	}
	if err := c.plugins.Uninstall(id); err != nil {
		return nil, errBadRequest(err.Error())
	}
	c.syncPluginModes()
	c.env.settings.updateAllModes(c.allModes())
	return map[string]bool{"ok": true}, nil
}

// verifyPlugin serves POST /api/v1/plugins/{id}/verify.
func (c *Core) verifyPlugin(r *http.Request) (any, error) {
	if c.plugins == nil {
		return nil, ErrUnsupported("插件注册表未启用")
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return nil, errBadRequest("缺少插件 id")
	}
	probeNetwork := r.URL.Query().Get("probeNetwork") == "true"
	var body struct {
		ProbeNetwork *bool `json:"probeNetwork"`
	}
	if raw, _ := io.ReadAll(io.LimitReader(r.Body, 4096)); len(bytesTrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, errBadRequest("请求格式不对：" + err.Error())
		}
		if body.ProbeNetwork != nil {
			probeNetwork = *body.ProbeNetwork
		}
	}
	inst, err := c.plugins.Open(id)
	if err != nil {
		return nil, errNotFound("未知插件：" + id)
	}
	return plugin.Verify(r.Context(), inst, probeNetwork), nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func decodePluginBundle(raw []byte) (plugin.Bundle, error) {
	var b plugin.Bundle
	if err := json.Unmarshal(raw, &b); err == nil && len(bytesTrimSpace(b.ManifestJSON)) > 0 && json.Valid(b.ManifestJSON) {
		return b, nil
	}
	var flex struct {
		ID           string                     `json:"id"`
		ManifestJSON json.RawMessage            `json:"manifestJson"`
		Manifest     json.RawMessage            `json:"manifest"`
		Files        map[string]json.RawMessage `json:"files"`
	}
	if err := json.Unmarshal(raw, &flex); err != nil {
		return plugin.Bundle{}, fmt.Errorf("插件包 JSON 格式无效：%w", err)
	}
	mraw := bytesTrimSpace(flex.ManifestJSON)
	if len(mraw) == 0 {
		mraw = bytesTrimSpace(flex.Manifest)
	}
	if len(mraw) == 0 {
		return plugin.Bundle{}, errors.New("缺少 manifestJson")
	}
	var manifestBytes []byte
	if mraw[0] == '{' {
		manifestBytes = mraw
	} else {
		var s string
		if err := json.Unmarshal(mraw, &s); err != nil {
			return plugin.Bundle{}, errors.New("manifestJson 格式无效")
		}
		trimmed := strings.TrimSpace(s)
		if strings.HasPrefix(trimmed, "{") {
			manifestBytes = []byte(trimmed)
		} else if dec, err := base64.StdEncoding.DecodeString(trimmed); err == nil && json.Valid(dec) {
			manifestBytes = dec
		} else {
			return plugin.Bundle{}, errors.New("manifestJson 不是合法的 JSON")
		}
	}
	files := make(map[string][]byte, len(flex.Files))
	for name, val := range flex.Files {
		var b64 []byte
		if json.Unmarshal(val, &b64) == nil {
			files[name] = b64
			continue
		}
		var s string
		if err := json.Unmarshal(val, &s); err != nil {
			return plugin.Bundle{}, fmt.Errorf("文件 %q 内容格式无效", name)
		}
		files[name] = []byte(s)
	}
	return plugin.Bundle{
		ID:           strings.TrimSpace(flex.ID),
		ManifestJSON: manifestBytes,
		Files:        files,
	}, nil
}

// --- reader capability (manifest "reader") ---

// chapterReader exposes the instance when it implements plugin.ChapterReader.
func (p *pluginMode) chapterReader() (plugin.ChapterReader, error) {
	r, ok := p.inst.(plugin.ChapterReader)
	if !ok {
		return nil, ErrUnsupported("该插件不支持章节阅读")
	}
	return r, nil
}

// Chapter reads one text chapter through the plugin's readChapter hook.
func (p *pluginMode) Chapter(ctx context.Context, bookID, itemID string) (ReadChapter, error) {
	r, err := p.chapterReader()
	if err != nil {
		return ReadChapter{}, err
	}
	// The reader's 目录 is the detail's episodes, whose ids are token|chapter:
	// the plugin knows a chapter by the part after the bar (#1104).
	if _, epID := decodePluginEpisodeID(itemID); epID != "" {
		itemID = epID
	}
	place, private := p.privatePlace(bookID)
	if private && itemID == "" {
		itemID = place.ItemID
	}
	cc, err := r.ReadChapter(ctx, bookID, itemID)
	if err != nil {
		return ReadChapter{}, err
	}
	if private { // not the site's record, which the reading has moved on from
		cc.Paragraph = 0
		if place.ItemID == cc.ItemID && place.Paragraph < len(cc.Paragraphs) {
			cc.Paragraph = max(0, place.Paragraph)
		}
	}
	// The clients here draw no picture inside the text (U+FFFC, a rare
	// character set as an image), which would show as a box; a picture
	// standing in a paragraph of its own they draw at the reading width.
	paras := make([]string, len(cc.Paragraphs))
	for i, s := range cc.Paragraphs {
		paras[i] = strings.ReplaceAll(s, "\uFFFC", "")
	}
	var images []ReadImage
	for _, img := range cc.Images {
		if img.Inline || img.Index < 0 || img.Index >= len(paras) {
			continue
		}
		if u := p.e.readerImageURL(p.mode, strings.TrimSpace(img.URL)); u != "" {
			images = append(images, ReadImage{Index: img.Index, URL: u, Ratio: img.Ratio})
		}
	}
	return ReadChapter{
		BookID: cc.BookID, ItemID: cc.ItemID, Title: cc.Title,
		Paragraphs: paras, Locked: cc.Locked, Notice: cc.Notice,
		Index: cc.Index, Total: cc.Total, PrevID: cc.PrevID, NextID: cc.NextID,
		Paragraph: cc.Paragraph, Images: images,
	}, nil
}

// privatePlace is where bookID was read to in this 无痕模式, if it was.
func (p *pluginMode) privatePlace(bookID string) (ReadProgress, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.e.hub.Paused() {
		p.private = nil
	}
	rp, ok := p.private[bookID]
	return rp, ok
}

// SaveProgress uploads the reading position through the plugin hook. In
// 无痕模式 the site hears nothing and the place is only remembered here (#1151).
func (p *pluginMode) SaveProgress(ctx context.Context, rp ReadProgress) error {
	r, err := p.chapterReader()
	if err != nil {
		return err
	}
	if p.e.hub.Paused() {
		if _, epID := decodePluginEpisodeID(rp.ItemID); epID != "" {
			rp.ItemID = epID
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.private == nil {
			p.private = map[string]ReadProgress{}
		}
		p.private[rp.BookID] = rp
		return nil
	}
	return r.SaveChapterProgress(ctx, plugin.ChapterProgress{
		BookID: rp.BookID, ItemID: rp.ItemID, Paragraph: rp.Paragraph, Offset: rp.Offset,
	})
}

// --- social capabilities (manifest "comments", "comment_post", emojis hook) ---

// pluginUnsupported answers a hook the plugin does not export (a script
// runtime implements every optional interface) as unsupported, not as an
// upstream failure.
func pluginUnsupported(err error, msg string) error {
	if errors.Is(err, plugin.ErrUnsupported) {
		return ErrUnsupported(msg)
	}
	return err
}

func (p *pluginMode) commenter() (plugin.Commenter, error) {
	cm, ok := p.inst.(plugin.Commenter)
	if !ok || !p.manifest().HasCapability(plugin.CapComments) {
		return nil, ErrUnsupported(p.label() + "没有评论")
	}
	return cm, nil
}

func (p *pluginMode) commentPoster() (plugin.CommentPoster, bool) {
	cp, ok := p.inst.(plugin.CommentPoster)
	return cp, ok && p.manifest().HasCapability(plugin.CapCommentPost)
}

func (p *pluginMode) proxyImages(raw []string) []string {
	var out []string
	for _, u := range raw {
		if proxied := p.e.ImageURL(p.mode, strings.TrimSpace(u)); proxied != "" {
			out = append(out, proxied)
		}
	}
	return out
}

func (p *pluginMode) comment(c plugin.CommentItem) Comment {
	out := Comment{
		ID: c.ID, Author: c.Author, Avatar: p.e.ImageURL(p.mode, c.Avatar), Text: c.Text,
		TimeText: c.TimeText, Location: c.Location, LikeCount: c.LikeCount, Liked: c.Liked,
		ReplyCount: c.ReplyCount, Pinned: c.Pinned, IsAuthor: c.IsAuthor, Images: p.proxyImages(c.Images),
	}
	for _, r := range c.Replies {
		out.Replies = append(out.Replies, CommentReply{
			ID: r.ID, Author: r.Author, Avatar: p.e.ImageURL(p.mode, r.Avatar), ReplyTo: r.ReplyTo,
			Text: r.Text, TimeText: r.TimeText, Location: r.Location, LikeCount: r.LikeCount,
			Liked: r.Liked, Images: p.proxyImages(r.Images),
		})
	}
	return out
}

func (p *pluginMode) Comments(ctx context.Context, id, cursor string) (CommentPage, error) {
	cm, err := p.commenter()
	if err != nil {
		return CommentPage{}, err
	}
	page, err := cm.Comments(ctx, id, cursor, "", "")
	if err != nil {
		return CommentPage{}, pluginUnsupported(err, p.label()+"没有评论")
	}
	_, canPost := p.commentPoster()
	out := CommentPage{
		Items: make([]Comment, 0, len(page.Comments)), NextCursor: page.Cursor,
		HasMore: page.HasMore && page.Cursor != "", CanPost: canPost,
	}
	for _, c := range page.Comments {
		out.Items = append(out.Items, p.comment(c))
	}
	return out, nil
}

// CommentReplies pages the replies under root comment replyID; the cursor is
// the plugin's reply cursor.
func (p *pluginMode) CommentReplies(ctx context.Context, id, replyID, cursor string) (CommentPage, error) {
	cm, err := p.commenter()
	if err != nil {
		return CommentPage{}, err
	}
	page, err := cm.Comments(ctx, id, "", replyID, cursor)
	if err != nil {
		return CommentPage{}, pluginUnsupported(err, p.label()+"没有评论")
	}
	_, canPost := p.commentPoster()
	out := CommentPage{
		Items: make([]Comment, 0, len(page.Replies)), NextCursor: page.ReplyCursor,
		HasMore: page.ReplyHasMore && page.ReplyCursor != "", CanPost: canPost,
	}
	for _, r := range page.Replies {
		c := p.comment(r.CommentItem)
		c.ReplyTo = r.ReplyTo
		out.Items = append(out.Items, c)
	}
	return out, nil
}

// PostComment comments on work req.ID; a reply targets ReplyToReplyID, or the
// thread's root ReplyID when it answers the root itself.
func (p *pluginMode) PostComment(ctx context.Context, req CommentPostRequest) (Comment, error) {
	msg := p.label() + "暂不支持发表评论"
	cp, ok := p.commentPoster()
	if !ok {
		return Comment{}, ErrUnsupported(msg)
	}
	c, err := cp.PostComment(ctx, plugin.CommentPostInput{
		WorkID: req.ID, Text: req.Text, TargetCommentID: adaptFirst(req.ReplyToReplyID, req.ReplyID),
	})
	if err != nil {
		return Comment{}, pluginUnsupported(err, msg)
	}
	return p.comment(c), nil
}

// Emotes is the site's emoji names as one panel tab, in name order.
func (p *pluginMode) Emotes(ctx context.Context) ([]EmotePackage, error) {
	msg := p.label() + "没有表情面板"
	em, ok := p.inst.(plugin.Emojier)
	if !ok {
		return nil, ErrUnsupported(msg)
	}
	pics, err := em.Emojis(ctx)
	if err != nil {
		return nil, pluginUnsupported(err, msg)
	}
	if len(pics) == 0 {
		return []EmotePackage{}, nil
	}
	pkg := EmotePackage{ID: string(p.mode), Title: p.label(), Emotes: make([]Emote, 0, len(pics))}
	for _, name := range slices.Sorted(maps.Keys(pics)) {
		pkg.Emotes = append(pkg.Emotes, Emote{Text: name, URL: p.e.ImageURL(p.mode, pics[name])})
	}
	return []EmotePackage{pkg}, nil
}

// noteActions is a social note's like / collect / follow bar.
func (p *pluginMode) noteActions(s plugin.NoteSocial) PlayActions {
	can := p.manifest().HasCapability(plugin.CapInteract)
	return PlayActions{
		CanLike: can, Liked: s.Liked, LikeCount: s.Likes,
		CanCollect: can, Collected: s.Collected, FavoriteCount: s.Collects,
		CanFollow: can && s.AuthorID != "", Followed: s.Following,
		ShareCount: s.Shares, CommentCount: s.Comments,
	}
}

// Interact likes or collects a work, or follows its author: from a work page
// the plugin finds the author of work in.ID, from a creator page (id "",
// author:<id> or user:<id>) it is given user:<id>.
func (p *pluginMode) Interact(ctx context.Context, in Interaction) (PlayActions, error) {
	if p.mode == "radio" && in.Action == plugin.InteractCollect {
		return p.collectStation(strings.TrimSpace(in.ID), in.On)
	}
	msg := p.label() + "不支持互动"
	ia, ok := p.inst.(plugin.Interactor)
	if !ok || !p.manifest().HasCapability(plugin.CapInteract) {
		return PlayActions{}, ErrUnsupported(msg)
	}
	switch in.Action {
	case plugin.InteractLike, plugin.InteractCollect, plugin.InteractFollow, plugin.InteractRepost, plugin.InteractWatched:
	default:
		return PlayActions{}, ErrUnsupported(p.label() + "不支持这个操作：" + in.Action)
	}
	id := strings.TrimSpace(in.ID)
	if in.Action == plugin.InteractFollow && (id == "" || strings.HasPrefix(id, "author:") || strings.HasPrefix(id, "user:")) {
		uid := strings.TrimSpace(in.AuthorID)
		if uid == "" {
			_, rest, _ := strings.Cut(id, ":")
			uid, _, _ = strings.Cut(rest, ":")
		}
		if uid == "" {
			return PlayActions{}, errBadRequest("缺少作者 ID")
		}
		if err := ia.Interact(ctx, plugin.UserList(plugin.NoteUser{ID: uid}), in.Action, in.On); err != nil {
			return PlayActions{}, pluginUnsupported(err, msg)
		}
		return PlayActions{CanFollow: true, Followed: in.On}, nil
	}
	if id == "" {
		return PlayActions{}, errBadRequest("缺少 id")
	}
	if err := ia.Interact(ctx, id, in.Action, in.On); err != nil {
		return PlayActions{}, pluginUnsupported(err, msg)
	}
	return p.noteActions(p.noteSocialAfter(ctx, id, in)), nil
}

// noteSocialAfter is work id's social state once in took: the plugin's fresh
// detail (it drops its own cache on interact), else the cached one, with in
// applied over a site that has not caught up yet. A cached bundle keeps it.
func (p *pluginMode) noteSocialAfter(ctx context.Context, id string, in Interaction) plugin.NoteSocial {
	var s plugin.NoteSocial
	b, cached := p.bundles.get(id)
	if cached && b.Detail.Social != nil {
		s = *b.Detail.Social
	}
	if det, err := p.inst.Detail(ctx, id); err == nil && det.Social != nil {
		s = *det.Social
	}
	s.AuthorID = adaptFirst(s.AuthorID, in.AuthorID)
	switch in.Action {
	case plugin.InteractLike:
		s.Likes, s.Liked = recount(s.Likes, s.Liked, in.On), in.On
	case plugin.InteractCollect:
		s.Collects, s.Collected = recount(s.Collects, s.Collected, in.On), in.On
	case plugin.InteractRepost:
		s.Shares, s.Reposted = recount(s.Shares, s.Reposted, in.On), in.On
	case plugin.InteractFollow:
		s.Following = in.On
	case plugin.InteractWatched:
		if cached {
			b.Detail.Card.Watched = in.On
		}
	}
	if cached {
		b.Detail.Social = &s
		p.bundles.put(id, b)
	}
	return s
}

// recount is count after its flag goes from was to on.
func recount(count int64, was, on bool) int64 {
	switch {
	case on && !was:
		return count + 1
	case was && !on && count > 0:
		return count - 1
	}
	return count
}

// authorFeed is a creator's page (author:<id>, or author:<id>:<token> with
// the site's token, also taken from filter token): their works through the
// plugin's UserList, headed on the first page by their profile.
func (p *pluginMode) authorFeed(ctx context.Context, rawID string, q FeedQuery) (FeedPage, error) {
	authorID, token, _ := strings.Cut(strings.TrimSpace(rawID), ":")
	if authorID = strings.TrimSpace(authorID); authorID == "" {
		return FeedPage{}, errBadRequest("缺少作者 ID")
	}
	token = adaptFirst(q.Filter.Get("token"), token)
	page := max(1, adaptAtoi(q.Cursor))
	var (
		prof    plugin.UserProfile
		profErr error
		wg      sync.WaitGroup
	)
	if pr, ok := p.inst.(plugin.Profiler); ok && page == 1 {
		wg.Add(1)
		go func() { defer wg.Done(); prof, profErr = pr.UserProfile(ctx, authorID) }()
	}
	list := plugin.UserList(plugin.NoteUser{ID: authorID, Token: token})
	// tab=video is a timeline author's videos alone, out of their media posts; tab=post is every post (#1402).
	// A client that names no tab gets every post and no tabs, as before.
	tab := q.Filter.Get("tab")
	videos := p.isTimelineLayout() && tab == "video"
	if videos {
		list = "user_media:" + strings.TrimPrefix(list, "user:")
	}
	pg, err := p.inst.BrowseCatalog(ctx, plugin.BrowseQuery{
		Page: page, Limit: pluginPageSize,
		Filters: map[string]string{"list": list},
	})
	wg.Wait()
	out := FeedPage{Items: p.catalogCards(pg.Cards)}
	if videos {
		out.Items = slices.DeleteFunc(out.Items, func(c MediaCard) bool { return c.Extra["playable"] != true })
	}
	if p.isTimelineLayout() && tab != "" {
		out.Filters = []FilterGroup{{Key: "tab", Label: "内容", Options: []FilterOption{{Value: "video", Label: "视频"}, {Value: "post", Label: "全部帖子"}}}}
	}
	if pg.HasMore {
		out.NextCursor, out.HasMore = strconv.Itoa(page+1), true
	}
	if page > 1 {
		return out, err
	}
	canFollow := p.manifest().HasCapability(plugin.CapInteract)
	switch {
	case profErr == nil && prof.Name != "":
		sub := adaptFirst(prof.Desc, joinNonEmpty(" · ", biliCount(prof.Fans, "粉丝"), prof.Location))
		out.Hero = authorHero(p.e, p.mode, authorID, prof.Name, prof.Avatar, sub,
			creatorExtra(prof.Following, canFollow, prof.Desc, prof.Fans, prof.Liked, 0))
	case err == nil && len(pg.Cards) > 0:
		c := pg.Cards[0]
		out.Hero = authorHero(p.e, p.mode, authorID, adaptFirst(c.Actors...), c.AvatarURL, "",
			creatorExtra(false, canFollow, "", 0, 0, 0))
	case err == nil && !errors.Is(profErr, plugin.ErrUnsupported):
		err = profErr
	}
	if err != nil && out.Hero == nil {
		return FeedPage{}, err
	}
	return out, nil
}
