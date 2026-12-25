package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"

	"douyin/internal/netproxy"
	"douyin/internal/plugin"
	"douyin/internal/yt"

	"github.com/egoist/mygo/ui"
)

// A link in an open post or its comments shows what it leads to under the
// text: a post of a site whose plugin is installed as that plugin reads it,
// and a page of the sites below by its title and picture. Any other link stays
// a link. A stranger wrote it, and asking its host for a preview would tell
// that host who opened the post.

// embedPages are the sites whose pages give a title and a picture to a plain
// request. Those that refuse one (nytimes.com, reuters.com, medium.com) are
// left out.
var embedPages = []string{
	"github.com", "huggingface.co", "arxiv.org", "wikipedia.org",
	"store.steampowered.com", "steamcommunity.com", "twitch.tv",
	"bilibili.com", "vimeo.com", "streamable.com", "soundcloud.com",
	"bsky.app", "bbc.com", "bbc.co.uk", "cnn.com",
	"arstechnica.com", "theverge.com", "techcrunch.com",
}

// embedPictures serve pictures at an address that ends in the file's name.
var embedPictures = []string{"i.imgur.com", "i.redd.it", "pbs.twimg.com", "upload.wikimedia.org"}

const (
	linkEmbedTimeout  = 12 * time.Second
	linkEmbedRetry    = 5 * time.Minute // before one that failed is asked for again
	linkEmbedsKept    = 300
	linkEmbedMaxBytes = 1 << 20
)

// linkEmbed is what one link shows: a post or a page, neither while it loads
// and when there is nothing to show.
type linkEmbed struct {
	post *plugin.QuotedPost
	page *plugin.LinkCard
	at   time.Time
	busy bool
}

func (e *linkEmbed) ready() bool { return e.post != nil || e.page != nil }

// linkEmbed is what raw shows, asked for the first time it is needed.
func (a *app) linkEmbed(raw string) *linkEmbed {
	e := a.linkEmbeds[raw]
	if e != nil && (e.busy || e.ready() || time.Since(e.at) < linkEmbedRetry) {
		return e
	}
	load := a.linkEmbedLoader(raw)
	e = &linkEmbed{at: time.Now(), busy: load != nil}
	if a.linkEmbeds == nil || len(a.linkEmbeds) >= linkEmbedsKept {
		a.linkEmbeds = map[string]*linkEmbed{}
	}
	a.linkEmbeds[raw] = e
	if load == nil {
		return e
	}
	if a.linkEmbedSlots == nil {
		a.linkEmbedSlots = make(chan struct{}, 3)
	}
	slots := a.linkEmbedSlots
	go func() {
		slots <- struct{}{}
		ctx, cancel := context.WithTimeout(context.Background(), linkEmbedTimeout)
		post, page, err := load(ctx)
		cancel()
		<-slots
		a.post(func() {
			e.busy, e.at = false, time.Now()
			if err == nil {
				e.post, e.page = post, page
			}
		})
	}()
	return e
}

type linkEmbedLoad func(context.Context) (*plugin.QuotedPost, *plugin.LinkCard, error)

// linkEmbedPlugin is the installed plugin that shows raw, and raw's ID in it.
func (a *app) linkEmbedPlugin(raw string) (pluginID, itemID string) {
	if !a.linkNamesContent(raw) {
		return "", ""
	}
	pluginID, itemID, _, _, _ = a.matchPluginURL(raw)
	return pluginID, itemID
}

func (a *app) linkEmbedLoader(raw string) linkEmbedLoad {
	if id, item := a.linkEmbedPlugin(raw); item != "" {
		reg := a.pluginReg
		m, _ := reg.Manifest(id)
		return func(ctx context.Context) (*plugin.QuotedPost, *plugin.LinkCard, error) {
			inst, err := reg.Open(id)
			if err != nil {
				return nil, nil, err
			}
			d, err := inst.Detail(ctx, item)
			if err != nil {
				return nil, nil, err
			}
			post, page := embedOfDetail(m, item, raw, d)
			return post, page, nil
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	page := func(read func(context.Context, *http.Client) (*plugin.LinkCard, error)) linkEmbedLoad {
		client := a.linkEmbedClient()
		return func(ctx context.Context) (*plugin.QuotedPost, *plugin.LinkCard, error) {
			card, err := read(ctx, client)
			if err != nil {
				return nil, nil, err
			}
			card.Kind, card.URL, card.Domain = "link", raw, strings.TrimPrefix(host, "www.")
			return nil, card, nil
		}
	}
	oembed := func(endpoint, link string) linkEmbedLoad {
		return page(func(ctx context.Context, c *http.Client) (*plugin.LinkCard, error) {
			return readOEmbed(ctx, c, endpoint+"?format=json&url="+url.QueryEscape(link))
		})
	}
	switch {
	case embedHost(host, embedPictures):
		if !slices.Contains([]string{".jpg", ".jpeg", ".png", ".gif", ".webp"}, strings.ToLower(path.Ext(u.Path))) {
			return nil
		}
		return page(func(context.Context, *http.Client) (*plugin.LinkCard, error) {
			return &plugin.LinkCard{ImageURL: raw}, nil
		})
	case embedHost(host, []string{"youtube.com", "youtu.be"}):
		id := yt.ExtractVideoID(raw)
		if id == "" {
			return nil
		}
		return oembed("https://www.youtube.com/oembed", "https://www.youtube.com/watch?v="+id)
	case embedHost(host, []string{"tiktok.com"}) && strings.Contains(u.Path, "/video/"):
		return oembed("https://www.tiktok.com/oembed", raw)
	case host == "open.spotify.com":
		return oembed("https://open.spotify.com/oembed", raw)
	case embedHost(host, embedPages) && strings.Trim(u.Path, "/") != "":
		return page(func(ctx context.Context, c *http.Client) (*plugin.LinkCard, error) {
			return readPagePreview(ctx, c, raw)
		})
	}
	return nil
}

func embedHost(host string, sites []string) bool {
	return slices.ContainsFunc(sites, func(site string) bool { return hostMatchesDomain(host, site) })
}

func (a *app) linkEmbedClient() *http.Client {
	tr := a.linkEmbedTransport
	if tr == nil {
		var res netproxy.Resolver
		_ = res.Set(strings.TrimSpace(a.proxyURL))
		t := netproxy.NewTransport(res.Proxy)
		t.DisableKeepAlives = true // a client a link
		tr = t
	}
	return &http.Client{Transport: tr, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !embedHost(strings.ToLower(req.URL.Hostname()), embedPages) {
			return errors.New("link embed: redirected elsewhere")
		}
		return nil
	}}
}

func embedGet(ctx context.Context, c *http.Client, link string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", pluginWebUserAgent)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("link embed: HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func readOEmbed(ctx context.Context, c *http.Client, link string) (*plugin.LinkCard, error) {
	resp, err := embedGet(ctx, c, link)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var o struct {
		Title        string `json:"title"`
		AuthorName   string `json:"author_name"`
		ThumbnailURL string `json:"thumbnail_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, linkEmbedMaxBytes)).Decode(&o); err != nil {
		return nil, err
	}
	if o.Title == "" {
		return nil, errors.New("link embed: no title")
	}
	return &plugin.LinkCard{Title: o.Title, Description: o.AuthorName, ImageURL: o.ThumbnailURL, ImageAspect: 16.0 / 9}, nil
}

// readPagePreview reads the Open Graph tags in a page's head.
func readPagePreview(ctx context.Context, c *http.Client, link string) (*plugin.LinkCard, error) {
	resp, err := embedGet(ctx, c, link)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	tags := map[string]string{}
	z := html.NewTokenizer(io.LimitReader(resp.Body, linkEmbedMaxBytes))
read:
	for {
		switch z.Next() {
		case html.ErrorToken:
			break read
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if t.Data == "body" {
				break read
			}
			if t.Data != "meta" {
				continue
			}
			var name, content string
			for _, at := range t.Attr {
				switch at.Key {
				case "property", "name":
					name = strings.ToLower(at.Val)
				case "content":
					content = strings.TrimSpace(at.Val)
				}
			}
			if tags[name] == "" {
				tags[name] = content
			}
		}
	}
	card := &plugin.LinkCard{
		Title:       tags["og:title"],
		Description: pluginFirstNonEmpty(tags["og:description"], tags["description"]),
	}
	if card.Title == "" {
		return nil, errors.New("link embed: no title")
	}
	if img, err := resp.Request.URL.Parse(tags["og:image"]); err == nil && tags["og:image"] != "" {
		card.ImageURL = img.String()
	}
	return card, nil
}

// embedOfDetail is a plugin's post as another site's post quotes it, or a
// work of a plugin that has no posts by its title and cover.
func embedOfDetail(m plugin.Manifest, item, raw string, d plugin.WorkDetail) (*plugin.QuotedPost, *plugin.LinkCard) {
	card := d.Card
	if slices.ContainsFunc(card.Badges, func(b plugin.CardBadge) bool { return b.Text == "NSFW" }) {
		return nil, nil
	}
	label := pluginDisplayLabel(m)
	text := strings.TrimSpace(pluginFirstNonEmpty(d.Description, card.Description))
	title := strings.TrimSpace(card.Title)
	switch m.Layout {
	case plugin.LayoutTimeline, plugin.LayoutWaterfall, plugin.LayoutFeed:
	default:
		if title == "" {
			return nil, nil
		}
		return nil, &plugin.LinkCard{Kind: "link", URL: raw, Domain: label, Title: title, Description: text, ImageURL: card.PosterURL}
	}
	post := &plugin.QuotedPost{
		ID:                 item,
		AuthorHandle:       card.AuthorHandle,
		AuthorAvatar:       card.AvatarURL,
		AuthorVerified:     card.AuthorVerified,
		AuthorAvatarSquare: card.AuthorAvatarSquare,
		TimeText:           strings.TrimPrefix(card.TimeText+" · "+label, " · "),
		Text:               text,
		Playable:           card.Playable,
		PosterAspect:       card.PosterAspect,
	}
	if s := d.Social; s != nil {
		post.AuthorName = s.AuthorName
		post.AuthorAvatar = pluginFirstNonEmpty(post.AuthorAvatar, s.AuthorAvatar)
	}
	if len(card.Actors) > 0 {
		post.AuthorName = pluginFirstNonEmpty(card.Actors[0], post.AuthorName)
	}
	if strings.HasPrefix(card.Area, "r/") {
		post.AuthorName = card.Area
	}
	if m.ID != "twitter" && timelineHasDistinctTitle(title, text) {
		post.Text = title + "\n" + text
	} else if text == "" {
		post.Text = title
	}
	// Zhihu gives a post without a picture its writer's.
	if card.PosterURL != post.AuthorAvatar {
		post.PosterURL = card.PosterURL
	}
	if post.PosterURL == "" && len(card.Media) > 0 {
		post.PosterURL = card.Media[0].URL
	}
	if post.PosterURL == "" && len(d.Images) > 0 {
		post.PosterURL = d.Images[0].URL
	}
	if post.Text == "" && post.PosterURL == "" {
		return nil, nil
	}
	return post, nil
}

// timelineEmbedLinks are the links in text that may show more, at most n, but
// for those to the post self they stand in.
func (a *app) timelineEmbedLinks(text, self string, n int) []string {
	var out []string
	for _, m := range webURLSpans(text) {
		link := text[m[0]:m[1]]
		if slices.Contains(out, link) {
			continue
		}
		if _, item := a.linkEmbedPlugin(link); item != "" && strings.HasSuffix(self, item) {
			continue
		}
		if out = append(out, link); len(out) == n {
			break
		}
	}
	return out
}

// timelineTextIsEmbed reports whether text is one link and nothing more, whose
// card says it all.
func (a *app) timelineTextIsEmbed(text string, links []string) bool {
	return len(links) == 1 && strings.TrimSpace(text) == links[0] && a.linkEmbed(links[0]).ready()
}

// pluginTimelineEmbeds shows what links lead to. A post that has pictures of
// its own shows no others': most often they are the same ones.
func (a *app) pluginTimelineEmbeds(c *ui.Context, p *pluginApp, key string, links []string, hasMedia bool, mediaW float32, compact bool) {
	for i, link := range links {
		e := a.linkEmbed(link)
		k := fmt.Sprintf("%s:%d", key, i)
		switch {
		case e.post != nil:
			post := *e.post
			if hasMedia {
				post.PosterURL = ""
			}
			a.pluginTimelineQuotedCard(c, p, k, &post, link, mediaW, compact)
		case e.page != nil:
			a.pluginTimelineLinkCard(c, p, k, e.page, mediaW, compact || e.page.Title != "")
		}
	}
}
