package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"douyin/internal/tvbox"
)

// One title on several sites (#1411). A card of 发现, or of a site that only
// lists posters, names a title: TVBox then offers every site that has it. So
// do Detail.Sources and, in a player, the routes after a session's own.

const (
	tvboxTitleBudget = 30 * time.Second // for a detail; clients wait 45 s
	tvboxTitleCache  = 32

	// tvboxSourceRoute starts the id of a route on another site than the
	// request's: source:<card id>, with #route-N for one of its lines.
	tvboxSourceRoute = "source:"
)

var (
	// tvboxTitleGrace is how long after the first site has the title the
	// others may still answer. The first one's detail loads meanwhile.
	tvboxTitleGrace = 3 * time.Second
	// tvboxTitleHedge is how long a site's detail may take before the next
	// site is asked too.
	tvboxTitleHedge = 6 * time.Second
)

// tvboxTitle is the sites a title was found on, in the order they answered.
type tvboxTitle struct {
	hits   []tvbox.Vod
	named  bool   // they are the title's own films, not the nearest there were
	active string // card id of the one opened
	at     time.Time
}

func vodCardID(v tvbox.Vod) string { return tvboxID(v.SiteKey, v.ID) }

// titleOf is the title id was found under, id being a site's film or the
// title's own card.
func (t *tvboxMode) titleOf(id string) (tvboxTitle, bool) {
	key := ""
	if k, title, ok := strings.Cut(id, "::"); ok && strings.HasPrefix(k, tvboxSearchPrefix) {
		key = tvbox.NormalizeTitle(title)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, m := range t.titles {
		if time.Since(m.at) < tvboxCacheTTL && (k == key || key == "" && slices.ContainsFunc(m.hits, func(v tvbox.Vod) bool { return vodCardID(v) == id })) {
			return m, true
		}
	}
	return tvboxTitle{}, false
}

func (t *tvboxMode) keepTitle(title string, m tvboxTitle) {
	m.at = time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.titles) >= tvboxTitleCache {
		var oldest string
		for k, v := range t.titles {
			if oldest == "" || v.at.Before(t.titles[oldest].at) {
				oldest = k
			}
		}
		delete(t.titles, oldest)
	}
	t.titles[tvbox.NormalizeTitle(title)] = m
}

// openedTitle notes that the title id belongs to now plays from id.
func (t *tvboxMode) openedTitle(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, m := range t.titles {
		if slices.ContainsFunc(m.hits, func(v tvbox.Vod) bool { return vodCardID(v) == id }) {
			m.active = id
			t.titles[k] = m
		}
	}
}

// sources lists the sites that have the title of id, none if only one does.
func (m tvboxTitle) sources(id string) []MediaSource {
	if len(m.hits) < 2 {
		return nil
	}
	out := make([]MediaSource, len(m.hits))
	for i, v := range m.hits {
		out[i] = MediaSource{ID: vodCardID(v), Name: tvFirst(v.SiteName, v.SiteKey), Note: tvFirst(v.Remarks, v.Year), Active: vodCardID(v) == id}
	}
	return out
}

// tvboxTitleError is that none of the sites a title was found on opened.
type tvboxTitleError struct {
	title tvboxTitle
	err   error
}

func (e *tvboxTitleError) Error() string { return e.err.Error() }
func (e *tvboxTitleError) Unwrap() error { return e.err }

// openTitle finds title on the subscription's sites and opens it on the first
// whose detail loads, one watched before first. Films named so are all that
// count where there are any; else the first hits stand in, as they always did.
func (t *tvboxMode) openTitle(ctx context.Context, title string) (tvbox.Site, string, *tvbox.VodDetail, error) {
	if m, ok := t.titleOf(tvboxSearchPrefix + "::" + title); ok && m.active != "" {
		if site, id, d, err := t.openVod(ctx, m.active); err == nil {
			return site, id, d, nil
		}
	}
	cfg, err := t.vodConfig(ctx)
	if err != nil {
		return tvbox.Site{}, "", nil, err
	}
	if cfg == nil {
		return tvbox.Site{}, "", nil, errTVBoxNoSource()
	}
	ctx, cancel := context.WithTimeout(ctx, tvboxTitleBudget)
	defer cancel()
	searchCtx, stopSearch := context.WithTimeout(ctx, tvboxSearchTimeout)
	defer stopSearch()

	sites := t.searchSites(cfg)
	hits := make(chan []tvbox.Vod, len(sites)) // one send a site
	go func() {
		defer close(hits)
		t.svc.SearchSites(searchCtx, sites, title, func(h tvbox.SearchHit) {
			for i := range h.Items {
				h.Items[i].SiteKey = tvFirst(h.Items[i].SiteKey, h.SiteKey)
				h.Items[i].SiteName = tvFirst(h.Items[i].SiteName, h.SiteName)
			}
			hits <- h.Items
		})
	}()

	type attempt struct {
		id   string
		site tvbox.Site
		vod  string
		d    *tvbox.VodDetail
		err  error
	}
	var (
		want         = tvbox.NormalizeTitle(title)
		named, other []tvbox.Vod
		seen         = map[string]bool{}
		tried        = map[string]bool{}
		attempts     = make(chan attempt) // unread ones end with ctx
		running      int
		opened       *attempt
		firstErr     error
		grace, hedge <-chan time.Time
		late         bool // the others had their time
		found        = (<-chan []tvbox.Vod)(hits)
	)
	// try opens the next site not tried yet, if any.
	try := func() {
		films := named
		if len(films) == 0 && found == nil {
			films = other
		}
		next := -1
		for i, v := range films {
			if tried[vodCardID(v)] {
				continue
			}
			if _, watched := t.store.LookupHistory(v.SiteKey, v.ID); watched {
				next = i
				break
			}
			if next < 0 {
				next = i
			}
		}
		if next < 0 {
			return
		}
		id := vodCardID(films[next])
		tried[id] = true
		running++
		hedge = time.After(tvboxTitleHedge)
		go func() {
			a := attempt{id: id}
			a.site, a.vod, a.d, a.err = t.openVod(ctx, id)
			select {
			case attempts <- a:
			case <-ctx.Done():
			}
		}()
	}
	for {
		if opened != nil && (found == nil || late) || opened == nil && found == nil && running == 0 || ctx.Err() != nil {
			break
		}
		select {
		case items, more := <-found:
			if !more {
				found = nil
			}
			for _, v := range items {
				if v.SearchOnly() || v.Action != "" || v.Folder || seen[vodCardID(v)] {
					continue
				}
				seen[vodCardID(v)] = true
				if tvbox.NormalizeTitle(v.Title) == want {
					named = append(named, v)
				} else if len(other) < tvboxSearchSites {
					other = append(other, v)
				}
			}
			if grace == nil && len(named) > 0 {
				grace = time.After(tvboxTitleGrace)
			}
			if opened == nil && running == 0 {
				try()
			}
		case a := <-attempts:
			running--
			switch {
			case opened != nil:
			case a.err == nil:
				opened = &a
			default:
				firstErr = tvFirstErr(firstErr, a.err)
				try()
			}
		case <-hedge:
			if opened == nil {
				try()
			}
		case <-grace:
			late = true
		case <-ctx.Done():
		}
	}
	m := tvboxTitle{hits: named, named: len(named) > 0}
	if !m.named {
		m.hits = other
		for i, v := range m.hits { // of another name: the list has to tell
			m.hits[i].SiteName = tvJoin(v.Title, v.SiteName)
		}
	}
	if len(m.hits) == 0 {
		if _, skipped := t.searchDiagnostics(cfg); len(skipped) > 0 && len(sites) == 0 {
			return tvbox.Site{}, "", nil, t.engineError(cfg.Sites, cfg.Diag.SkippedDex, true)
		}
		return tvbox.Site{}, "", nil, errNotFound("片源里没有找到「" + title + "」")
	}
	if opened == nil {
		t.keepTitle(title, m)
		return tvbox.Site{}, "", nil, &tvboxTitleError{title: m, err: tvFirstErr(firstErr, tvboxErr(context.DeadlineExceeded))}
	}
	m.active = opened.id
	t.keepTitle(title, m)
	return opened.site, opened.vod, opened.d, nil
}

func tvFirstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// openVod is the site and detail of a film's card id.
func (t *tvboxMode) openVod(ctx context.Context, id string) (tvbox.Site, string, *tvbox.VodDetail, error) {
	siteKey, vod, err := splitTVBoxID(id, "")
	if err != nil {
		return tvbox.Site{}, "", nil, err
	}
	site, err := t.site(ctx, siteKey)
	if err != nil {
		return tvbox.Site{}, "", nil, err
	}
	d, err := t.vodDetail(ctx, site, vod)
	return site, vod, d, err
}

// titleDetail is the page of a title none of whose sites opened: the sites,
// to pick one by hand, and why. Only for clients that show them.
func (t *tvboxMode) titleDetail(ctx context.Context, card string, err error) (Detail, error) {
	var none *tvboxTitleError
	if !errors.As(err, &none) || !fullTVBoxClient(ctx) || len(none.title.hits) < 2 {
		return Detail{}, err
	}
	v := none.title.hits[0]
	c := t.vodCard(v)
	c.ID, c.Author, c.AuthorID, c.Extra = card, "", "", map[string]any{}
	return Detail{
		Card: c, Tags: []string{}, Year: v.Year, Area: v.Area, Actors: []string{}, Routes: []Route{}, Related: []MediaCard{},
		Sources: none.title.sources(""), Notice: fmt.Sprintf("自动试过的片源都没有打开（%s）。可以选一个片源再试", none.err),
	}, nil
}

// cutSourceRoute splits the id of a route on another site into the film's card
// id and the line there, "" for the site's own choice.
func cutSourceRoute(route string) (id, line string, ok bool) {
	rest, ok := strings.CutPrefix(route, tvboxSourceRoute)
	if !ok {
		return "", route, false
	}
	if i := strings.LastIndex(rest, "#route-"); i >= 0 {
		return rest[:i], rest[i+1:], true
	}
	return rest, "", true
}

// sameTitleEpisode is where episode ei of from, as last watched, is in to's
// line ri: by its name, else by its place.
func (t *tvboxMode) sameTitleEpisode(fromID string, to *tvbox.VodDetail, ri, ei int) int {
	t.mu.Lock()
	from, ok := t.details[fromID]
	t.mu.Unlock()
	if ok {
		siteKey, vod, _ := splitTVBoxID(fromID, "")
		hist, _ := t.store.LookupHistory(siteKey, vod)
		eps := from.d.Routes[tvboxRouteIndex(from.d.Routes, "", hist.RouteFlag)].Episodes
		if n := sameEpisode(eps, to.Routes[ri].Episodes, ei); n >= 0 {
			return n
		}
	}
	return ei
}
