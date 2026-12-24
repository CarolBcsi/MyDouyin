package app

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
	"douyin/internal/media"
	"douyin/internal/plugin"
	"douyin/internal/rr"
	"douyin/internal/tvbox"
)

var errNoPreview = errors.New("no preview available")

func (a *app) previewPluginEpisode(p *pluginApp, pv *pluginHoverPreview, card plugin.CatalogCard) {
	inst := p.inst
	e, _ := p.hist.Get(card.ID)
	if a.incognito {
		e = plugin.HistoryEntry{}
	}
	a.loadHoverVideo(pv, func(ctx context.Context) (players, error) {
		tok := e.EpisodeToken
		if tok == "" && card.ContentKind == plugin.ContentKindEpisode {
			tok = card.ID
		}
		if tok == "" {
			page, err := inst.Episodes(ctx, card.ID, max(0, e.EpisodeNum-1), 1)
			eps := page.Episodes
			if (err != nil || len(eps) == 0) && ctx.Err() == nil {
				eps, err = inst.AllEpisodes(ctx, card.ID)
			}
			if err != nil || len(eps) == 0 {
				return players{}, errNoPreview
			}
			tok = eps[pluginMatchEpisodeIndex(eps, "", e.EpisodeNum)].Token
		}
		if tok == "" || ctx.Err() != nil {
			return players{}, errNoPreview
		}
		st, err := inst.ResolvePlayable(ctx, tok, e.ProviderID)
		if err != nil || st.StreamURL == "" || st.IsAudioOnly() || st.IsLiveStream() || ctx.Err() != nil {
			return players{}, errNoPreview
		}
		opts := media.StreamOptions{Client: inst.MediaClient(), Headers: st.Headers, FilterAds: true, OneReader: st.Transcoded}
		return a.openPluginResolvedStream(ctx, st.StreamURL, st.URLKind, false, false, opts, false)
	})
}

func (a *app) hgCoverPreview(c *ui.Context, h *hgApp, cover ui.Element, s hg.Series) {
	if h.svc == nil || s.IsUpcoming() {
		return
	}
	pv := a.hoverCover(c, cover, nil, s.ID, true, dramaHoverDelay)
	if pv == nil {
		return
	}
	svc, open := h.svc, a.hgOpener("480p", true)
	entry, _ := hgMergedProgress(h, s.ID)
	if a.incognito {
		entry = hg.WatchEntry{}
	}
	a.loadHoverVideo(pv, func(ctx context.Context) (players, error) {
		eps, err := svc.ListEpisodes(ctx, s.ID)
		if err != nil || len(eps) == 0 || ctx.Err() != nil {
			return players{}, errNoPreview
		}
		ep := eps[hgResumeEpisodeIndex(eps, entry)]
		o := open(ctx, ep, nil, nil, "", hgPlaybackStart{})
		return o.pl, o.err
	})
}

func (a *app) rrCoverPreview(c *ui.Context, r *rrApp, cover ui.Element, id string) {
	if r.svc == nil {
		return
	}
	pv := a.hoverCover(c, cover, nil, id, true, dramaHoverDelay)
	if pv == nil {
		return
	}
	svc, open := r.svc, a.openRRStream
	if open == nil {
		open = a.openHGStreamDefault
	}
	a.loadHoverVideo(pv, func(ctx context.Context) (players, error) {
		d, err := svc.DramaPage(ctx, id, "", true)
		if err != nil || ctx.Err() != nil {
			return players{}, errNoPreview
		}
		var pb rr.Playback
		if len(d.Trailers) > 0 && d.Trailers[0].URL != "" {
			pb.URL = d.Trailers[0].URL
		} else if d.AuthorityRestricted > 1 {
			return players{}, errNoPreview
		} else if d.InitialPlay != nil {
			pb = *d.InitialPlay
		} else if len(d.Episodes) > 0 {
			pb, err = svc.ResolvePlay(ctx, id, d.Episodes[0].SID, "", false)
		}
		if err != nil || pb.PlayRestricted > 1 || pb.URL == "" || ctx.Err() != nil {
			return players{}, errNoPreview
		}
		return open(ctx, pb.URL, media.StreamOptions{Headers: rrPlayerMergeHeaders(svc.MediaHeaders(), pb.Headers), Client: svc.MediaClient()}, false)
	})
}

func (a *app) tvCoverPreview(c *ui.Context, t *tvApp, cover ui.Element, v tvbox.Vod) {
	if t.svc == nil || v.ID == "" || v.Folder || v.SearchOnly() || strings.HasPrefix(v.SiteKey, tvRemotePrefix) {
		return
	}
	pv := a.hoverCover(c, cover, nil, v.SiteKey+"/"+v.ID, true, dramaHoverDelay)
	if pv == nil {
		return
	}
	site, ok := t.site(v.SiteKey)
	if !ok || site.Type == tvbox.SiteSpider {
		return
	}
	svc, open, filter := t.svc, a.openTVStream, t.state.AdsFiltered()
	if open == nil {
		open = openStreamPlayers
	}
	a.loadHoverVideo(pv, func(ctx context.Context) (players, error) {
		d, err := svc.Detail(ctx, site, v.ID)
		if err != nil || d == nil || len(d.Routes) == 0 || ctx.Err() != nil {
			return players{}, errNoPreview
		}
		route := d.Routes[tvbox.PickDefaultRoute(d.Routes, "")]
		if len(route.Episodes) == 0 {
			return players{}, errNoPreview
		}
		res, err := svc.Play(ctx, site, route.Flag, route.Episodes[0].URL)
		if err != nil || res == nil || res.NeedExternalHint != "" || !tvbox.IsDirectMediaURL(res.URL) || ctx.Err() != nil {
			return players{}, errNoPreview
		}
		return open(ctx, res.URL, media.StreamOptions{Client: svc.MediaClient(), Headers: res.Headers, FilterAds: filter, SplitAudio: true}, false, true)
	})
}
