package comic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"douyin/internal/plugin"
)

// ImageScheme prefixes internal comic image ticket URIs returned by PluginInstance
// so core/app can route them through the comic source's image pipeline.
const ImageScheme = "comic-img://"

// EncodeComicImageURI encodes an ImageTicket into a "comic-img://<ticket>" URI.
func EncodeComicImageURI(t ImageTicket) string {
	if strings.TrimSpace(t.SourceKey) == "" || strings.TrimSpace(t.ImageKey) == "" {
		return ""
	}
	enc := EncodeImageTicket(t)
	if enc == "" {
		return ""
	}
	return ImageScheme + enc
}

// DecodeComicImageURI decodes a "comic-img://<ticket>" URI back into an ImageTicket.
func DecodeComicImageURI(raw string) (ImageTicket, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(raw), ImageScheme)
	if !ok || rest == "" {
		return ImageTicket{}, false
	}
	t, err := DecodeImageTicket(rest)
	if err != nil {
		return ImageTicket{}, false
	}
	return t, true
}

// ManagerProvider is implemented by plugin instances that expose a native *comic.Manager.
type ManagerProvider interface {
	ComicManager() *Manager
}

// RegisterPlugin registers the native Go comic plugin factory under plugin ID "comic".
func RegisterPlugin() {
	plugin.RegisterBuiltinFactory("comic", newPluginInstance)
}

func init() {
	RegisterPlugin()
}

// SetRepoAllowLoopbackForTest permits loopback repository URLs in tests without
// relaxing private/metadata SSRF guards.
func (m *Manager) SetRepoAllowLoopbackForTest(allow bool) {
	if m != nil && m.repoNet != nil {
		m.repoNet.allowLoopbackForTest.Store(allow)
	}
}

// PluginInstance adapts *comic.Manager to plugin.Instance, plugin.ComicReader,
// plugin.Interactor, plugin.ImageFetcher, and ManagerProvider.
type PluginInstance struct {
	plugin.BaseInstance
	mgr *Manager
}

var (
	_ plugin.Instance     = (*PluginInstance)(nil)
	_ plugin.ComicReader  = (*PluginInstance)(nil)
	_ plugin.Interactor   = (*PluginInstance)(nil)
	_ plugin.ImageFetcher = (*PluginInstance)(nil)
	_ ManagerProvider     = (*PluginInstance)(nil)
)

func newPluginInstance(m plugin.Manifest, cfg plugin.RuntimeConfig, hist *plugin.HistoryStore) (plugin.Instance, error) {
	proxyURL := strings.TrimSpace(cfg.ProxyURL)
	if cfg.Direct {
		proxyURL = ""
	}
	return &PluginInstance{
		BaseInstance: plugin.BaseInstance{M: m, Hist: hist},
		mgr:          NewManager(cfg.ProfileDir, proxyURL),
	}, nil
}

// ComicManager returns the underlying comic.Manager owned by this plugin instance.
func (p *PluginInstance) ComicManager() *Manager {
	return p.mgr
}

// Reconfigure updates the manager's outbound proxy configuration.
func (p *PluginInstance) Reconfigure(cfg plugin.RuntimeConfig) error {
	if p.mgr == nil {
		return nil
	}
	proxyURL := strings.TrimSpace(cfg.ProxyURL)
	if cfg.Direct {
		proxyURL = ""
	}
	p.mgr.SetProxy(proxyURL)
	return nil
}

// Channels returns the comic channels with dynamic source filter options populated
// from currently enabled Venera comic sources.
func (p *PluginInstance) Channels(context.Context) ([]plugin.ChannelSpec, error) {
	enabled := p.mgr.EnabledSources()

	exploreOpts := make([]plugin.FilterOption, 0, len(enabled))
	categoryOpts := make([]plugin.FilterOption, 0, len(enabled))
	allOpts := make([]plugin.FilterOption, 0, len(enabled))
	for _, s := range enabled {
		opt := plugin.FilterOption{Value: s.Key, Label: firstNonEmpty(s.Name, s.Key)}
		allOpts = append(allOpts, opt)
		if s.HasExplore {
			exploreOpts = append(exploreOpts, opt)
		}
		if s.HasCategory {
			categoryOpts = append(categoryOpts, opt)
		}
	}
	if len(exploreOpts) == 0 {
		exploreOpts = allOpts
	}
	if len(categoryOpts) == 0 {
		categoryOpts = allOpts
	}

	var exploreFilters, categoryFilters []plugin.FilterGroup
	if len(exploreOpts) > 0 {
		exploreFilters = []plugin.FilterGroup{{
			Key:     "source",
			Label:   "漫画源",
			Options: exploreOpts,
		}}
	}
	if len(categoryOpts) > 0 {
		categoryFilters = []plugin.FilterGroup{{
			Key:     "source",
			Label:   "漫画源",
			Options: categoryOpts,
		}}
	}

	return []plugin.ChannelSpec{
		{ID: "shelf", Title: "书架", Kind: "shelves"},
		{ID: "explore", Title: "发现", Kind: "shelves", Filters: exploreFilters},
		{ID: "category", Title: "分类", Kind: "grid", Filters: categoryFilters},
	}, nil
}

// HomeFeed builds the unified comic home shelves: bookshelf first, followed by
// the first enabled source's explore feed (empty without error when no sources
// are installed yet).
func (p *PluginInstance) HomeFeed(ctx context.Context, cursor string) (plugin.HomeFeed, error) {
	var sections []plugin.FeedSection

	shelfEntries := p.mgr.Shelf()
	if len(shelfEntries) > 0 {
		cards := make([]plugin.CatalogCard, 0, len(shelfEntries))
		for _, e := range shelfEntries {
			cards = append(cards, shelfEntryToCatalogCard(e))
		}
		sections = append(sections, plugin.FeedSection{
			ID:    "shelf",
			Title: "追更书架",
			Cards: cards,
		})
	}

	enabled := p.mgr.EnabledSources()
	if len(enabled) == 0 {
		return plugin.HomeFeed{Sections: sections}, nil
	}

	src, ok := pickEnabledSource(enabled, "", func(s SourceMeta) bool { return s.HasExplore })
	if !ok {
		return plugin.HomeFeed{Sections: sections}, nil
	}

	page := 1
	if n, err := strconv.Atoi(strings.TrimSpace(cursor)); err == nil && n > 0 {
		page = n
	}

	// Build candidate list: try up to 3 enabled explore sources on page 1 so
	// one unreachable or WAF-blocked mirror does not blank out the Home page.
	candidates := make([]SourceMeta, 0, len(enabled))
	for _, s := range enabled {
		if s.HasExplore {
			candidates = append(candidates, s)
		}
	}
	if len(candidates) == 0 {
		candidates = append(candidates, src)
	}
	maxTry := 1
	if page == 1 && len(candidates) > 1 {
		maxTry = min(3, len(candidates))
	}

	var (
		chosen SourceMeta
		exp    ExplorePage
		err    error
	)
	for i := 0; i < maxTry; i++ {
		chosen = candidates[i]
		exp, err = p.mgr.Explore(ctx, chosen.Key, 0, page, cursor)
		if err == nil {
			break
		}
	}
	if err != nil {
		if len(sections) > 0 {
			return plugin.HomeFeed{Sections: sections}, nil
		}
		return plugin.HomeFeed{}, err
	}
	src = chosen

	for i, sh := range exp.Shelves {
		if len(sh.Items) == 0 {
			continue
		}
		title := firstNonEmpty(sh.Title, src.Name)
		sections = append(sections, plugin.FeedSection{
			ID:    fmt.Sprintf("explore-%s-%d", src.Key, i),
			Title: title,
			Cards: summariesToCatalogCards(sh.Items, src.Key),
		})
	}
	if len(exp.Items) > 0 {
		tabTitle := src.Name
		if len(src.ExploreTabs) > 0 && strings.TrimSpace(src.ExploreTabs[0].Title) != "" {
			tabTitle = src.ExploreTabs[0].Title
		}
		sections = append(sections, plugin.FeedSection{
			ID:    "explore-" + src.Key,
			Title: firstNonEmpty(tabTitle, src.Name, src.Key),
			Cards: summariesToCatalogCards(exp.Items, src.Key),
		})
	}

	out := plugin.HomeFeed{Sections: sections}
	if exp.HasMore {
		out.HasMore = true
		if exp.NextCursor != "" {
			out.NextCursor = exp.NextCursor
		} else {
			out.NextCursor = strconv.Itoa(page + 1)
		}
	} else if exp.MaxPage > 0 && page < exp.MaxPage {
		out.HasMore = true
		out.NextCursor = strconv.Itoa(page + 1)
	}
	return out, nil
}

// BrowseCatalog serves search, shelf, category, and explore catalog queries.
func (p *PluginInstance) BrowseCatalog(ctx context.Context, q plugin.BrowseQuery) (plugin.BrowsePage, error) {
	page := max(1, q.Page)

	if query := strings.TrimSpace(q.Query); query != "" {
		sourceKey := strings.TrimSpace(q.Filters["source"])
		sp, err := p.mgr.Search(ctx, query, sourceKey, page)
		if err != nil {
			return plugin.BrowsePage{}, err
		}
		return plugin.BrowsePage{
			Cards:   summariesToCatalogCards(sp.Items, sourceKey),
			Page:    page,
			HasMore: sp.HasMore || (sp.MaxPage > 0 && page < sp.MaxPage),
		}, nil
	}

	switch strings.ToLower(strings.TrimSpace(q.Kind)) {
	case "shelf":
		entries := p.mgr.Shelf()
		cards := make([]plugin.CatalogCard, 0, len(entries))
		for _, e := range entries {
			cards = append(cards, shelfEntryToCatalogCard(e))
		}
		return plugin.BrowsePage{Cards: cards, Page: 1, HasMore: false}, nil

	case "category":
		enabled := p.mgr.EnabledSources()
		src, ok := pickEnabledSource(enabled, q.Filters["source"], func(s SourceMeta) bool { return s.HasCategory })
		if !ok {
			return plugin.BrowsePage{Cards: []plugin.CatalogCard{}, Page: page}, nil
		}
		reqCat := firstNonEmpty(q.Filters["category"], q.Genre)
		cat := reqCat
		param := strings.TrimSpace(q.Filters["param"])
		var legacyOpts []string
		if rawOpts := strings.TrimSpace(q.Filters["options"]); rawOpts != "" {
			for _, part := range strings.Split(rawOpts, ",") {
				legacyOpts = append(legacyOpts, strings.TrimSpace(part))
			}
		}

		var options []string
		if cp, err := p.mgr.Categories(ctx, src.Key); err == nil {
			type flatCat struct {
				Category string
				Label    string
				Param    string
			}
			var flat []flatCat
			seen := make(map[string]bool)
			for _, part := range cp.Parts {
				for _, item := range part.Categories {
					itemCat := firstNonEmpty(item.Category, item.Label)
					if itemCat == "" || seen[itemCat] {
						continue
					}
					seen[itemCat] = true
					flat = append(flat, flatCat{
						Category: itemCat,
						Label:    firstNonEmpty(item.Label, item.Category),
						Param:    item.Param,
					})
				}
			}
			if len(flat) > 0 {
				if reqCat == "" {
					cat = flat[0].Category
					if flat[0].Param != "" {
						param = flat[0].Param
					}
				} else {
					for _, fc := range flat {
						if fc.Category == reqCat || fc.Label == reqCat {
							cat = fc.Category
							if param == "" && fc.Param != "" {
								param = fc.Param
							}
							break
						}
					}
				}
			}
			if len(cp.Filters) > 0 {
				visIdx := 0
				for _, f := range cp.Filters {
					if !categoryFilterVisibleFor(f, cat) {
						continue
					}
					optKey := fmt.Sprintf("opt%d", visIdx)
					var chosenVal string
					matchedOpt := false
					if raw, has := q.Filters[optKey]; has {
						v := strings.TrimSpace(raw)
						if filterHasOptionValue(f.Options, v) {
							chosenVal = v
							matchedOpt = true
						}
					}
					if !matchedOpt && visIdx < len(legacyOpts) && filterHasOptionValue(f.Options, legacyOpts[visIdx]) {
						chosenVal = legacyOpts[visIdx]
						matchedOpt = true
					}
					if !matchedOpt {
						chosenVal = defaultCategoryFilterValue(f)
					}
					options = append(options, chosenVal)
					visIdx++
				}
			}
		}
		if len(options) == 0 {
			for i := 0; ; i++ {
				optKey := fmt.Sprintf("opt%d", i)
				v, has := q.Filters[optKey]
				if !has {
					break
				}
				options = append(options, strings.TrimSpace(v))
			}
			if len(options) == 0 && len(legacyOpts) > 0 {
				options = legacyOpts
			}
		}
		if cat == "" {
			return plugin.BrowsePage{Cards: []plugin.CatalogCard{}, Page: page}, nil
		}
		sp, err := p.mgr.CategoryComics(ctx, src.Key, cat, param, options, page)
		if err != nil {
			return plugin.BrowsePage{}, err
		}
		return plugin.BrowsePage{
			Cards:   summariesToCatalogCards(sp.Items, src.Key),
			Page:    page,
			HasMore: sp.HasMore || (sp.MaxPage > 0 && page < sp.MaxPage),
		}, nil

	default: // "explore" or default
		enabled := p.mgr.EnabledSources()
		reqSource := strings.TrimSpace(q.Filters["source"])
		src, ok := pickEnabledSource(enabled, reqSource, func(s SourceMeta) bool { return s.HasExplore })
		if !ok {
			return plugin.BrowsePage{Cards: []plugin.CatalogCard{}, Page: page}, nil
		}
		rawTabIdx, _ := strconv.Atoi(strings.TrimSpace(q.Filters["tab"]))
		cursor := strings.TrimSpace(q.Filters["cursor"])

		candidates := []SourceMeta{src}
		if reqSource == "" && page == 1 {
			var exploreList []SourceMeta
			for _, s := range enabled {
				if s.HasExplore {
					exploreList = append(exploreList, s)
				}
			}
			if len(exploreList) > 1 {
				candidates = exploreList[:min(3, len(exploreList))]
			}
		}

		var (
			chosen SourceMeta
			exp    ExplorePage
			err    error
		)
		for _, cand := range candidates {
			tabIdx := rawTabIdx
			if tabIdx < 0 || (len(cand.ExploreTabs) > 0 && tabIdx >= len(cand.ExploreTabs)) {
				tabIdx = 0
			}
			chosen = cand
			exp, err = p.mgr.Explore(ctx, cand.Key, tabIdx, page, cursor)
			if err == nil {
				break
			}
		}
		if err != nil {
			return plugin.BrowsePage{}, err
		}
		var cards []plugin.CatalogCard
		for _, sh := range exp.Shelves {
			cards = append(cards, summariesToCatalogCards(sh.Items, chosen.Key)...)
		}
		cards = append(cards, summariesToCatalogCards(exp.Items, chosen.Key)...)
		return plugin.BrowsePage{
			Cards:   cards,
			Page:    page,
			HasMore: exp.HasMore || (exp.MaxPage > 0 && page < exp.MaxPage),
		}, nil
	}
}

// Detail loads comic details and maps them to plugin.WorkDetail with shelf status
// and recommended variants.
func (p *PluginInstance) Detail(ctx context.Context, compositeID string) (plugin.WorkDetail, error) {
	sourceKey, comicID, ok := DecodeComicID(compositeID)
	if !ok {
		return plugin.WorkDetail{}, fmt.Errorf("comic: invalid comic id %q", compositeID)
	}
	det, err := p.mgr.Detail(ctx, sourceKey, comicID)
	if err != nil {
		return plugin.WorkDetail{}, err
	}

	genres, actors := extractTagsAndAuthors(det)
	totalChapters := len(flattenChapters(det.Chapters))
	remarks := strings.TrimSpace(det.UpdateTime)
	if remarks == "" && totalChapters > 0 {
		remarks = fmt.Sprintf("共%d话", totalChapters)
	}

	card := summaryToCatalogCard(det.ComicSummary, sourceKey)
	card.ID = EncodeComicID(sourceKey, comicID)
	card.ContentKind = "comic"
	card.Genres = genres
	card.Actors = actors
	card.Remarks = remarks
	card.Description = firstNonEmpty(det.Description, det.ComicSummary.Description)

	variants := make([]plugin.SeasonVariant, 0, len(det.Recommend))
	for _, rec := range det.Recommend {
		if strings.TrimSpace(rec.ID) == "" {
			continue
		}
		rk := firstNonEmpty(rec.SourceKey, sourceKey)
		var poster string
		if strings.TrimSpace(rec.Cover) != "" {
			poster = EncodeComicImageURI(ImageTicket{
				SourceKey: rk,
				ComicID:   rec.ID,
				ImageKey:  rec.Cover,
				Thumb:     true,
			})
		}
		variants = append(variants, plugin.SeasonVariant{
			ID:        EncodeComicID(rk, rec.ID),
			Title:     firstNonEmpty(rec.Title, rec.ID),
			Remarks:   rec.Subtitle,
			PosterURL: poster,
		})
	}

	return plugin.WorkDetail{
		Card:                card,
		Description:         det.Description,
		CurrentEpisodeCount: totalChapters,
		TotalEpisodeCount:   totalChapters,
		EpisodeProgressText: det.UpdateTime,
		Variants:            variants,
		Tags:                buildDetailTagLinks(det, sourceKey, genres),
		Social: &plugin.NoteSocial{
			AuthorName: firstNonEmpty(actors...),
			Tags:       genres,
			Collected:  p.mgr.IsInShelf(sourceKey, comicID),
		},
	}, nil
}

// AllEpisodes flattens all chapter groups preserving source order and group track names.
func (p *PluginInstance) AllEpisodes(ctx context.Context, compositeID string) ([]plugin.EpisodeItem, error) {
	sourceKey, comicID, ok := DecodeComicID(compositeID)
	if !ok {
		return nil, fmt.Errorf("comic: invalid comic id %q", compositeID)
	}
	det, cached := p.mgr.getCachedDetail(sourceKey, comicID)
	if !cached {
		var err error
		det, err = p.mgr.Detail(ctx, sourceKey, comicID)
		if err != nil {
			return nil, err
		}
	}
	flat := flattenChapters(det.Chapters)
	out := make([]plugin.EpisodeItem, 0, len(flat))
	for i, ch := range flat {
		num := ch.Index + 1
		if num <= 0 {
			num = i + 1
		}
		out = append(out, plugin.EpisodeItem{
			ID:     ch.ID,
			Token:  ch.ID,
			Title:  firstNonEmpty(ch.Title, ch.ID),
			Track:  ch.Group,
			Number: num,
		})
	}
	return out, nil
}

// Episodes returns a paginated slice of AllEpisodes.
func (p *PluginInstance) Episodes(ctx context.Context, compositeID string, offset, limit int) (plugin.EpisodePage, error) {
	all, err := p.AllEpisodes(ctx, compositeID)
	if err != nil {
		return plugin.EpisodePage{}, err
	}
	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return plugin.EpisodePage{Episodes: []plugin.EpisodeItem{}, Offset: offset, Limit: limit, TotalCount: total}, nil
	}
	end := total
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return plugin.EpisodePage{
		Episodes:   all[offset:end],
		Offset:     offset,
		Limit:      limit,
		TotalCount: total,
		HasMore:    end < total,
	}, nil
}

// ComicChapter resolves a comic chapter's pages, encoding each page URL as a comic-img:// ticket URI.
func (p *PluginInstance) ComicChapter(ctx context.Context, compositeID, chapterID string) (plugin.ComicChapter, error) {
	sourceKey, comicID, ok := DecodeComicID(compositeID)
	if !ok {
		return plugin.ComicChapter{}, fmt.Errorf("comic: invalid comic id %q", compositeID)
	}
	chapterID = unwrapDuplicatePipeID(strings.TrimSpace(chapterID))
	if chapterID == "" {
		if prog, hasProg := p.mgr.GetProgress(sourceKey, comicID); hasProg && prog.ChapterID != "" {
			chapterID = prog.ChapterID
		}
	}
	if chapterID == "" {
		det, cached := p.mgr.getCachedDetail(sourceKey, comicID)
		if !cached {
			var err error
			det, err = p.mgr.Detail(ctx, sourceKey, comicID)
			if err != nil {
				return plugin.ComicChapter{}, err
			}
		}
		flat := flattenChapters(det.Chapters)
		if len(flat) == 0 {
			return plugin.ComicChapter{}, errors.New("comic: no chapters available")
		}
		chapterID = flat[0].ID
	}

	ch, err := p.mgr.ChapterPages(ctx, sourceKey, comicID, chapterID)
	if err != nil {
		return plugin.ComicChapter{}, err
	}

	pages := make([]plugin.ComicPage, 0, len(ch.Pages))
	for i, pg := range ch.Pages {
		idx := pg.Index
		if idx == 0 && i > 0 {
			idx = i
		}
		uri := EncodeComicImageURI(ImageTicket{
			SourceKey: sourceKey,
			ComicID:   comicID,
			ChapterID: ch.ChapterID,
			ImageKey:  pg.ImageKey,
			Thumb:     false,
		})
		pages = append(pages, plugin.ComicPage{
			Index:    idx,
			URL:      uri,
			Width:    pg.Width,
			Height:   pg.Height,
			ImageKey: pg.ImageKey,
		})
	}

	return plugin.ComicChapter{
		BookID:    EncodeComicID(sourceKey, comicID),
		BookTitle: ch.ComicTitle,
		ChapterID: ch.ChapterID,
		Title:     ch.Title,
		Index:     ch.Index,
		Total:     ch.Total,
		PrevID:    ch.PrevID,
		NextID:    ch.NextID,
		PageIndex: ch.PageIndex,
		Pages:     pages,
	}, nil
}

// SaveComicProgress persists reading progress in comic.Manager and mirrors it to HistoryStore.
func (p *PluginInstance) SaveComicProgress(_ context.Context, cp plugin.ComicProgress) error {
	sourceKey, comicID, ok := DecodeComicID(cp.BookID)
	if !ok {
		return fmt.Errorf("comic: invalid comic id %q", cp.BookID)
	}
	chapterID := unwrapDuplicatePipeID(strings.TrimSpace(cp.ChapterID))
	now := time.Now()

	if err := p.mgr.SaveProgress(ReadProgress{
		SourceKey:      sourceKey,
		ComicID:        comicID,
		ChapterID:      chapterID,
		ChapterTitle:   cp.ChapterTitle,
		ChapterIndex:   cp.ChapterIndex,
		PageIndex:      cp.PageIndex,
		TotalPages:     cp.TotalPages,
		ScrollFraction: cp.ScrollFraction,
		UpdatedAt:      now,
	}); err != nil {
		return err
	}

	if p.Hist != nil {
		compositeID := EncodeComicID(sourceKey, comicID)
		title := compositeID
		var posterURI string
		if det, ok := p.mgr.getCachedDetail(sourceKey, comicID); ok {
			title = firstNonEmpty(det.Title, title)
			if det.Cover != "" {
				posterURI = EncodeComicImageURI(ImageTicket{
					SourceKey: sourceKey,
					ComicID:   comicID,
					ImageKey:  det.Cover,
					Thumb:     true,
				})
			}
		} else {
			for _, se := range p.mgr.Shelf() {
				if se.SourceKey == sourceKey && se.ComicID == comicID {
					title = firstNonEmpty(se.Title, title)
					if se.Cover != "" {
						posterURI = EncodeComicImageURI(ImageTicket{
							SourceKey: sourceKey,
							ComicID:   comicID,
							ImageKey:  se.Cover,
							Thumb:     true,
						})
					}
					break
				}
			}
		}
		p.Hist.Put(plugin.HistoryEntry{
			VariantID:    compositeID,
			Title:        title,
			PosterURL:    posterURI,
			ContentKind:  "comic",
			Remarks:      cp.ChapterTitle,
			EpisodeID:    chapterID,
			EpisodeToken: chapterID,
			EpisodeNum:   max(cp.ChapterIndex+1, 1),
			EpisodeTitle: cp.ChapterTitle,
			PositionSec:  float64(cp.PageIndex),
			DurationSec:  float64(cp.TotalPages),
			UpdatedAt:    now.UTC(),
		})
		_ = p.Hist.Flush()
	}
	return nil
}

// Interact toggles bookshelf membership when action is plugin.InteractCollect.
func (p *PluginInstance) Interact(ctx context.Context, workID, action string, on bool) error {
	if action != plugin.InteractCollect {
		return plugin.ErrUnsupported
	}
	sourceKey, comicID, ok := DecodeComicID(workID)
	if !ok {
		return fmt.Errorf("comic: invalid comic id %q", workID)
	}
	if !on {
		return p.mgr.RemoveFromShelf(sourceKey, comicID)
	}

	entry := ShelfEntry{
		SourceKey: sourceKey,
		ComicID:   comicID,
		Title:     comicID,
	}
	det, cached := p.mgr.getCachedDetail(sourceKey, comicID)
	if !cached {
		if loaded, err := p.mgr.Detail(ctx, sourceKey, comicID); err == nil {
			det = loaded
			cached = true
		}
	}
	if cached {
		genres, actors := extractTagsAndAuthors(det)
		entry.Title = firstNonEmpty(det.Title, comicID)
		entry.Cover = det.Cover
		entry.Author = firstNonEmpty(actors...)
		entry.Tags = genres
		entry.TotalChapters = len(flattenChapters(det.Chapters))
		entry.LatestUpdateTime = det.UpdateTime
	}
	if prog, hasProg := p.mgr.GetProgress(sourceKey, comicID); hasProg {
		entry.resumeAt(prog)
	}
	return p.mgr.AddToShelf(entry)
}

// FetchImage resolves "comic-img://" URIs through the comic source's image pipeline.
func (p *PluginInstance) FetchImage(ctx context.Context, rawOrURI string) ([]byte, string, bool, error) {
	ticket, ok := DecodeComicImageURI(rawOrURI)
	if !ok {
		return nil, "", false, nil
	}
	data, ct, err := p.mgr.FetchImage(ctx, ticket)
	return data, ct, true, err
}

// Close shuts down the comic manager and flushes plugin history.
func (p *PluginInstance) Close() error {
	var mgrErr error
	if p.mgr != nil {
		mgrErr = p.mgr.Close()
	}
	baseErr := p.BaseInstance.Close()
	if mgrErr != nil {
		return mgrErr
	}
	return baseErr
}

func unwrapDuplicatePipeID(s string) string {
	if len(s) >= 3 && len(s)%2 == 1 {
		mid := len(s) / 2
		if s[mid] == '|' && s[:mid] == s[mid+1:] {
			return s[:mid]
		}
	}
	return s
}

func pickEnabledSource(enabled []SourceMeta, requestedKey string, prefer func(SourceMeta) bool) (SourceMeta, bool) {
	if len(enabled) == 0 {
		return SourceMeta{}, false
	}
	if k := strings.TrimSpace(requestedKey); k != "" {
		for _, s := range enabled {
			if s.Key == k {
				return s, true
			}
		}
	}
	if prefer != nil {
		for _, s := range enabled {
			if prefer(s) {
				return s, true
			}
		}
	}
	return enabled[0], true
}

func shelfEntryToCatalogCard(e ShelfEntry) plugin.CatalogCard {
	var poster string
	if strings.TrimSpace(e.Cover) != "" {
		poster = EncodeComicImageURI(ImageTicket{
			SourceKey: e.SourceKey,
			ComicID:   e.ComicID,
			ImageKey:  e.Cover,
			Thumb:     true,
		})
	}
	var remarks string
	switch {
	case e.HasUpdate && e.LastChapterTitle != "":
		remarks = "有更新 · " + e.LastChapterTitle
	case e.HasUpdate:
		remarks = "有更新"
	case e.LastChapterTitle != "" && e.LastPageIndex > 0:
		remarks = fmt.Sprintf("%s · P%d", e.LastChapterTitle, e.LastPageIndex+1)
	case e.LastChapterTitle != "":
		remarks = e.LastChapterTitle
	case e.TotalChapters > 0:
		remarks = fmt.Sprintf("共%d话", e.TotalChapters)
	}
	var actors []string
	if a := strings.TrimSpace(e.Author); a != "" {
		actors = []string{a}
	}
	return plugin.CatalogCard{
		ID:          EncodeComicID(e.SourceKey, e.ComicID),
		Title:       firstNonEmpty(e.Title, e.ComicID),
		ContentKind: "comic",
		PosterURL:   poster,
		Remarks:     remarks,
		Actors:      actors,
		Genres:      slices.Clone(e.Tags),
	}
}

func summariesToCatalogCards(items []ComicSummary, fallbackSource string) []plugin.CatalogCard {
	out := make([]plugin.CatalogCard, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.ID) == "" {
			continue
		}
		out = append(out, summaryToCatalogCard(it, fallbackSource))
	}
	return out
}

func summaryToCatalogCard(c ComicSummary, fallbackSource string) plugin.CatalogCard {
	srcKey := firstNonEmpty(c.SourceKey, fallbackSource)
	var poster string
	if strings.TrimSpace(c.Cover) != "" && srcKey != "" {
		poster = EncodeComicImageURI(ImageTicket{
			SourceKey: srcKey,
			ComicID:   c.ID,
			ImageKey:  c.Cover,
			Thumb:     true,
		})
	}
	var actors []string
	if sub := strings.TrimSpace(c.Subtitle); sub != "" {
		actors = []string{sub}
	}
	var score string
	if c.Stars > 0 {
		score = strconv.FormatFloat(c.Stars, 'f', 1, 64)
	}
	return plugin.CatalogCard{
		ID:          EncodeComicID(srcKey, c.ID),
		Title:       firstNonEmpty(c.Title, c.ID),
		ContentKind: "comic",
		PosterURL:   poster,
		Remarks:     c.Subtitle,
		Description: c.Description,
		Language:    c.Language,
		Score:       score,
		Actors:      actors,
		Genres:      slices.Clone(c.Tags),
	}
}

func isAuthorTagGroupKey(k string) bool {
	kl := strings.ToLower(strings.TrimSpace(k))
	return kl == "author" || kl == "authors" || kl == "artist" || kl == "artists" ||
		strings.Contains(k, "作者") || strings.Contains(k, "画师") || strings.Contains(k, "畫師")
}

func buildDetailTagLinks(det ComicDetail, sourceKey string, genres []string) []plugin.TagLink {
	var out []plugin.TagLink
	seen := map[string]bool{}
	add := func(link plugin.TagLink) {
		lbl := strings.TrimSpace(link.Label)
		if lbl == "" || seen[lbl] {
			return
		}
		seen[lbl] = true
		link.Label = lbl
		if link.SourceKey == "" {
			link.SourceKey = sourceKey
		}
		out = append(out, link)
	}
	for _, tl := range det.TagLinks {
		if isAuthorTagGroupKey(tl.Namespace) && tl.Action == "" && tl.Category == "" && tl.Query == "" && tl.URL == "" {
			continue
		}
		add(plugin.TagLink{
			Label:     tl.Label,
			Namespace: tl.Namespace,
			Action:    tl.Action,
			Query:     tl.Query,
			Category:  tl.Category,
			Param:     tl.Param,
			SourceKey: sourceKey,
			URL:       tl.URL,
		})
	}
	for _, g := range genres {
		add(plugin.TagLink{Label: g, SourceKey: sourceKey})
	}
	return out
}

func extractTagsAndAuthors(det ComicDetail) (genres []string, actors []string) {
	seenGenre := map[string]bool{}
	seenActor := map[string]bool{}
	addGenre := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || seenGenre[v] {
			return
		}
		seenGenre[v] = true
		genres = append(genres, v)
	}
	addActor := func(v string) {
		v = strings.TrimSpace(v)
		if v == "" || seenActor[v] {
			return
		}
		seenActor[v] = true
		actors = append(actors, v)
	}

	for _, t := range det.Tags {
		addGenre(t)
	}
	if len(det.TagGroups) > 0 {
		keys := make([]string, 0, len(det.TagGroups))
		for k := range det.TagGroups {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			kl := strings.ToLower(strings.TrimSpace(k))
			isAuthorKey := kl == "author" || kl == "authors" || kl == "artist" || kl == "artists" ||
				strings.Contains(k, "作者") || strings.Contains(k, "画师") || strings.Contains(k, "畫師")
			for _, v := range det.TagGroups[k] {
				if isAuthorKey {
					addActor(v)
				} else {
					addGenre(v)
				}
			}
		}
	}
	if len(actors) == 0 {
		if sub := strings.TrimSpace(det.Subtitle); sub != "" {
			addActor(sub)
		} else if up := strings.TrimSpace(det.Uploader); up != "" {
			addActor(up)
		}
	}
	return genres, actors
}

func categoryFilterVisibleFor(f CategoryFilter, activeCat string) bool {
	if len(f.Options) == 0 {
		return false
	}
	if activeCat == "" {
		return true
	}
	if len(f.ShowWhen) > 0 && !slices.Contains(f.ShowWhen, activeCat) {
		return false
	}
	if len(f.NotShowWhen) > 0 && slices.Contains(f.NotShowWhen, activeCat) {
		return false
	}
	return true
}

func filterHasOptionValue(opts []SettingOption, val string) bool {
	for _, o := range opts {
		if o.Value == val {
			return true
		}
	}
	return false
}

func defaultCategoryFilterValue(f CategoryFilter) string {
	if f.Default != "" && filterHasOptionValue(f.Options, f.Default) {
		return f.Default
	}
	if len(f.Options) > 0 {
		return f.Options[0].Value
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
