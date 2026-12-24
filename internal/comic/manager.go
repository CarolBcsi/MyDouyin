package comic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"douyin/internal/atomicfile"
)

const maxDetailCacheEntries = 64

type persistedSourceRecord struct {
	Key         string `json:"key"`
	SourceURL   string `json:"sourceUrl,omitempty"`
	RepoURL     string `json:"repoUrl,omitempty"`
	Enabled     bool   `json:"enabled"`
	AllowLocal  bool   `json:"allowLocal,omitempty"`
	NetworkMode string `json:"networkMode,omitempty"`
	ProxyURL    string `json:"proxyUrl,omitempty"`
}

type cachedDetailEntry struct {
	key    string
	detail ComicDetail
	at     time.Time
}

type detailInFlight struct {
	done   chan struct{}
	detail ComicDetail
	err    error
}

// Manager coordinates subscribed Venera repositories, installed ComicSource
// runtimes, multi-source search, bookshelf entries, and reading progress.
type Manager struct {
	profileDir string
	repoNet    *comicNetClient
	prompts    *PromptBroker

	mu           sync.RWMutex
	proxyURL     string
	repos        []RepoSubscription
	order        []string
	records      map[string]persistedSourceRecord
	sources      map[string]*VeneraSource
	shelf        []ShelfEntry
	progress     map[string]ReadProgress
	detailLRU    []cachedDetailEntry
	detailFlight map[string]*detailInFlight
}

// NewManager creates a comic Manager backed by profileDir (which may be empty
// for an in-memory manager) and loads any persisted repositories, sources,
// bookshelf entries, and reading progress.
func NewManager(profileDir, proxyURL string) *Manager {
	m := &Manager{
		profileDir:   strings.TrimSpace(profileDir),
		proxyURL:     strings.TrimSpace(proxyURL),
		repoNet:      newComicNetClient("", "", proxyURL, false),
		prompts:      NewPromptBroker(),
		records:      make(map[string]persistedSourceRecord),
		sources:      make(map[string]*VeneraSource),
		progress:     make(map[string]ReadProgress),
		detailFlight: make(map[string]*detailInFlight),
	}
	if m.profileDir != "" {
		m.loadPersisted()
	}
	return m
}

func (m *Manager) loadPersisted() {
	if raw, err := os.ReadFile(filepath.Join(m.profileDir, "comic-repos.json")); err == nil {
		var repos []RepoSubscription
		if json.Unmarshal(raw, &repos) == nil {
			m.repos = repos
		}
	}
	if raw, err := os.ReadFile(filepath.Join(m.profileDir, "comic-shelf.json")); err == nil {
		var shelf []ShelfEntry
		if json.Unmarshal(raw, &shelf) == nil {
			m.shelf = shelf
		}
	}
	if raw, err := os.ReadFile(filepath.Join(m.profileDir, "comic-progress.json")); err == nil {
		var prog map[string]ReadProgress
		if json.Unmarshal(raw, &prog) == nil && prog != nil {
			m.progress = prog
		}
	}
	if raw, err := os.ReadFile(filepath.Join(m.profileDir, "comic-sources.json")); err == nil {
		var recs []persistedSourceRecord
		if json.Unmarshal(raw, &recs) == nil {
			for _, rec := range recs {
				if rec.Key == "" || validateSourceKey(rec.Key) != nil {
					continue
				}
				jsPath := m.sourceScriptPath(rec.Key)
				jsBytes, rerr := os.ReadFile(jsPath)
				if rerr != nil {
					continue
				}
				effProxy := resolveEffectiveProxy(m.proxyURL, rec.NetworkMode, rec.ProxyURL)
				src, serr := newVeneraSource(string(jsBytes), rec.SourceURL, rec.RepoURL, m.profileDir, effProxy, rec.AllowLocal, rec.Enabled, m.prompts)
				if serr != nil {
					continue
				}
				src.SetNetworkMeta(rec.NetworkMode, rec.ProxyURL)
				m.records[rec.Key] = rec
				m.sources[rec.Key] = src
				m.order = append(m.order, rec.Key)
			}
		}
	}
}

func (m *Manager) sourceScriptPath(key string) string {
	return filepath.Join(m.profileDir, "comic-sources", safeKeyFilePart(key)+".js")
}

func (m *Manager) saveReposLocked() error {
	if m.profileDir == "" {
		return nil
	}
	b, err := json.MarshalIndent(m.repos, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(m.profileDir, "comic-repos.json"), b, 0o600)
}

func (m *Manager) saveSourcesLocked() error {
	if m.profileDir == "" {
		return nil
	}
	recs := make([]persistedSourceRecord, 0, len(m.order))
	for _, k := range m.order {
		if r, ok := m.records[k]; ok {
			recs = append(recs, r)
		}
	}
	b, err := json.MarshalIndent(recs, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(m.profileDir, "comic-sources.json"), b, 0o600)
}

func (m *Manager) saveShelfLocked() error {
	if m.profileDir == "" {
		return nil
	}
	b, err := json.MarshalIndent(m.shelf, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(m.profileDir, "comic-shelf.json"), b, 0o600)
}

func (m *Manager) saveProgressLocked() error {
	if m.profileDir == "" {
		return nil
	}
	b, err := json.MarshalIndent(m.progress, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(m.profileDir, "comic-progress.json"), b, 0o600)
}

func resolveEffectiveProxy(globalProxy, networkMode, customProxy string) string {
	switch strings.ToLower(strings.TrimSpace(networkMode)) {
	case NetworkModeDirect:
		return NetworkModeDirect
	case NetworkModeCustom:
		return strings.TrimSpace(customProxy)
	default:
		return strings.TrimSpace(globalProxy)
	}
}

// effectiveProxyFor returns the proxy argument passed to comicNetClient.SetProxy
// for the given per-source networkMode and customProxy.
func (m *Manager) effectiveProxyFor(networkMode, customProxy string) string {
	m.mu.RLock()
	globalProxy := m.proxyURL
	m.mu.RUnlock()
	return resolveEffectiveProxy(globalProxy, networkMode, customProxy)
}

// SetProxy updates the global proxy URL for repo fetches and installed sources
// that follow global routing (networkMode == "" || "global"), preserving
// independent "direct" and "custom" source routes.
func (m *Manager) SetProxy(proxyURL string) {
	proxyURL = strings.TrimSpace(proxyURL)
	_ = m.repoNet.SetProxy(proxyURL)

	m.mu.Lock()
	m.proxyURL = proxyURL
	srcs := make([]*VeneraSource, 0, len(m.sources))
	for key, s := range m.sources {
		rec := m.records[key]
		if isGlobalNetworkMode(rec.NetworkMode) {
			srcs = append(srcs, s)
		}
	}
	m.mu.Unlock()

	for _, s := range srcs {
		_ = s.SetProxy(proxyURL)
	}
}

// SetSourceNetwork configures an installed source's independent network mode
// ("" / "global", "direct", or "custom") and optional custom proxy URL.
func (m *Manager) SetSourceNetwork(key, networkMode, proxyURL string) error {
	normMode, err := normalizeNetworkMode(networkMode)
	if err != nil {
		return err
	}
	trimmedProxy := strings.TrimSpace(proxyURL)
	if normMode == NetworkModeCustom {
		if trimmedProxy == "" {
			return fmt.Errorf("%w: custom networkMode requires proxyUrl", ErrInvalidNetworkConfig)
		}
		if err := validateComicProxyURL(trimmedProxy); err != nil {
			return err
		}
	} else if trimmedProxy != "" {
		if err := validateComicProxyURL(trimmedProxy); err != nil {
			return err
		}
	}

	m.mu.Lock()
	src, ok := m.sources[key]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("comic: source %q not found", key)
	}
	effProxy := resolveEffectiveProxy(m.proxyURL, normMode, trimmedProxy)
	if err := src.SetProxy(effProxy); err != nil {
		m.mu.Unlock()
		return err
	}
	rec := m.records[key]
	rec.NetworkMode = normMode
	rec.ProxyURL = trimmedProxy
	m.records[key] = rec
	src.SetNetworkMeta(normMode, trimmedProxy)
	saveErr := m.saveSourcesLocked()
	m.mu.Unlock()
	return saveErr
}

// Repos returns a copy of all subscribed repositories.
func (m *Manager) Repos() []RepoSubscription {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]RepoSubscription, len(m.repos))
	for i, r := range m.repos {
		cp := r
		cp.Sources = append([]RepoSourceEntry(nil), r.Sources...)
		out[i] = cp
	}
	return out
}

// AddRepo fetches a venera-configs index.json URL and subscribes to it.
func (m *Manager) AddRepo(ctx context.Context, rawURL string) (RepoSubscription, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return RepoSubscription{}, errors.New("comic: empty repo url")
	}
	sub, err := m.fetchRepoIndex(ctx, rawURL)
	if err != nil {
		return RepoSubscription{}, err
	}
	m.mu.Lock()
	idx := slices.IndexFunc(m.repos, func(r RepoSubscription) bool { return r.URL == rawURL })
	if idx >= 0 {
		m.repos[idx] = sub
	} else {
		m.repos = append(m.repos, sub)
	}
	saveErr := m.saveReposLocked()
	m.mu.Unlock()
	if saveErr != nil {
		return RepoSubscription{}, saveErr
	}
	return sub, nil
}

// RefreshRepo re-fetches a subscribed repository's index.json.
func (m *Manager) RefreshRepo(ctx context.Context, rawURL string) (RepoSubscription, error) {
	return m.AddRepo(ctx, rawURL)
}

// RemoveRepo removes a repository subscription by URL.
func (m *Manager) RemoveRepo(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	m.mu.Lock()
	m.repos = slices.DeleteFunc(m.repos, func(r RepoSubscription) bool { return r.URL == rawURL })
	err := m.saveReposLocked()
	m.mu.Unlock()
	return err
}

func (m *Manager) fetchRepoIndex(ctx context.Context, rawURL string) (RepoSubscription, error) {
	resp, err := m.repoNet.doRequest(ctx, "GET", rawURL, nil, nil, defaultMaxTextBodyBytes)
	if err != nil {
		return RepoSubscription{}, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return RepoSubscription{}, fmt.Errorf("comic: fetch repo %s: HTTP %d", rawURL, resp.Status)
	}

	var (
		name    string
		entries []RepoSourceEntry
	)
	trimmed := strings.TrimSpace(string(resp.Body))
	if strings.HasPrefix(trimmed, "[") {
		if err := json.Unmarshal(resp.Body, &entries); err != nil {
			return RepoSubscription{}, fmt.Errorf("comic: parse repo index array: %w", err)
		}
	} else {
		var wrapper struct {
			Name    string            `json:"name"`
			Sources []RepoSourceEntry `json:"sources"`
			Items   []RepoSourceEntry `json:"items"`
		}
		if err := json.Unmarshal(resp.Body, &wrapper); err != nil {
			return RepoSubscription{}, fmt.Errorf("comic: parse repo index object: %w", err)
		}
		name = wrapper.Name
		entries = wrapper.Sources
		if len(entries) == 0 {
			entries = wrapper.Items
		}
	}

	baseU, _ := url.Parse(rawURL)
	if name == "" && baseU != nil {
		name = deriveRepoName(baseU)
	}
	for i := range entries {
		if entries[i].URL == "" && entries[i].FileName != "" && baseU != nil {
			if ref, err := url.Parse(entries[i].FileName); err == nil {
				entries[i].URL = baseU.ResolveReference(ref).String()
			}
		}
		if entries[i].Key == "" && entries[i].FileName != "" {
			entries[i].Key = strings.TrimSuffix(path.Base(entries[i].FileName), path.Ext(entries[i].FileName))
		}
		if entries[i].Name == "" {
			entries[i].Name = entries[i].Key
		}
	}

	return RepoSubscription{
		URL:       rawURL,
		Name:      name,
		UpdatedAt: time.Now(),
		Sources:   entries,
	}, nil
}

func deriveRepoName(u *url.URL) string {
	dir := strings.Trim(path.Dir(u.Path), "/")
	if dir != "" && dir != "." {
		parts := strings.Split(dir, "/")
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
		return parts[0]
	}
	return u.Host
}

// Sources returns metadata for all installed comic sources in registration order.
func (m *Manager) Sources() []SourceMeta {
	m.mu.RLock()
	order := append([]string(nil), m.order...)
	srcs := make([]*VeneraSource, 0, len(order))
	for _, k := range order {
		if s := m.sources[k]; s != nil {
			srcs = append(srcs, s)
		}
	}
	m.mu.RUnlock()

	out := make([]SourceMeta, 0, len(srcs))
	for _, s := range srcs {
		out = append(out, s.Meta())
	}
	return out
}

// EnabledSources returns metadata for all currently enabled comic sources.
func (m *Manager) EnabledSources() []SourceMeta {
	all := m.Sources()
	out := make([]SourceMeta, 0, len(all))
	for _, s := range all {
		if s.Enabled {
			out = append(out, s)
		}
	}
	return out
}

// InstallSourceFromURL downloads a Venera .js script from jsURL and installs it.
func (m *Manager) InstallSourceFromURL(ctx context.Context, jsURL, repoURL string, allowLocal bool) (SourceMeta, error) {
	jsURL = strings.TrimSpace(jsURL)
	if jsURL == "" {
		return SourceMeta{}, errors.New("comic: empty source script url")
	}
	m.mu.RLock()
	proxyURL := m.proxyURL
	allowTestLoop := m.repoNet.allowLoopbackForTest.Load()
	m.mu.RUnlock()

	fetcher := newComicNetClient("", "", proxyURL, allowLocal)
	fetcher.allowLoopbackForTest.Store(allowTestLoop)
	defer fetcher.Close()

	resp, err := fetcher.doRequest(ctx, "GET", jsURL, nil, nil, defaultMaxTextBodyBytes)
	if err != nil {
		return SourceMeta{}, err
	}
	if resp.Status < 200 || resp.Status >= 300 {
		return SourceMeta{}, fmt.Errorf("comic: fetch source %s: HTTP %d", jsURL, resp.Status)
	}
	return m.InstallSourceScript(string(resp.Body), jsURL, repoURL, allowLocal)
}

// InstallSourceScript compiles, validates, persists, and activates a Venera .js script.
func (m *Manager) InstallSourceScript(script, sourceURL, repoURL string, allowLocal bool) (SourceMeta, error) {
	m.mu.RLock()
	proxyURL := m.proxyURL
	m.mu.RUnlock()

	src, err := newVeneraSource(script, sourceURL, repoURL, m.profileDir, proxyURL, allowLocal, true, m.prompts)
	if err != nil {
		return SourceMeta{}, err
	}
	meta := src.Meta()

	if m.profileDir != "" {
		if err := atomicfile.Write(m.sourceScriptPath(meta.Key), []byte(script), 0o600); err != nil {
			_ = src.Close()
			return SourceMeta{}, err
		}
	}

	m.mu.Lock()
	old := m.sources[meta.Key]
	prevRec, hadPrev := m.records[meta.Key]
	nextRec := persistedSourceRecord{
		Key:        meta.Key,
		SourceURL:  sourceURL,
		RepoURL:    repoURL,
		Enabled:    true,
		AllowLocal: allowLocal,
	}
	if hadPrev {
		nextRec.NetworkMode = prevRec.NetworkMode
		nextRec.ProxyURL = prevRec.ProxyURL
		effProxy := resolveEffectiveProxy(m.proxyURL, nextRec.NetworkMode, nextRec.ProxyURL)
		_ = src.SetProxy(effProxy)
		src.SetNetworkMeta(nextRec.NetworkMode, nextRec.ProxyURL)
		meta = src.Meta()
	}
	m.sources[meta.Key] = src
	m.records[meta.Key] = nextRec
	if !slices.Contains(m.order, meta.Key) {
		m.order = append(m.order, meta.Key)
	}
	saveErr := m.saveSourcesLocked()
	m.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	if saveErr != nil {
		return SourceMeta{}, saveErr
	}
	return meta, nil
}

// SetSourceEnabled enables or disables an installed source.
func (m *Manager) SetSourceEnabled(key string, enabled bool) error {
	m.mu.Lock()
	src, ok := m.sources[key]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("comic: source %q not found", key)
	}
	rec := m.records[key]
	rec.Enabled = enabled
	m.records[key] = rec
	src.SetEnabled(enabled)
	err := m.saveSourcesLocked()
	m.mu.Unlock()
	return err
}

// SetSourceAllowLocal updates whether a source is permitted to reach local/private IPs.
func (m *Manager) SetSourceAllowLocal(key string, allowLocal bool) error {
	m.mu.Lock()
	src, ok := m.sources[key]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("comic: source %q not found", key)
	}
	rec := m.records[key]
	rec.AllowLocal = allowLocal
	m.records[key] = rec
	src.SetAllowLocal(allowLocal)
	err := m.saveSourcesLocked()
	m.mu.Unlock()
	return err
}

// SetSourceSetting updates a persisted setting value for an installed source.
func (m *Manager) SetSourceSetting(key, settingKey string, val any) error {
	src, err := m.sourceByKey(key)
	if err != nil {
		return err
	}
	return src.SetSetting(settingKey, val)
}

// RunSourceSettingCallback invokes a Venera settings[settingKey].callback() action.
func (m *Manager) RunSourceSettingCallback(ctx context.Context, key, settingKey string) error {
	src, err := m.sourceByKey(key)
	if err != nil {
		return err
	}
	return src.RunSettingCallback(ctx, settingKey)
}

// RemoveSource closes and deletes an installed source and its script file.
func (m *Manager) RemoveSource(key string) error {
	m.CancelPromptsForSource(key)
	m.mu.Lock()
	src := m.sources[key]
	delete(m.sources, key)
	delete(m.records, key)
	m.order = slices.DeleteFunc(m.order, func(k string) bool { return k == key })
	saveErr := m.saveSourcesLocked()
	m.mu.Unlock()

	if src != nil {
		_ = src.Close()
	}
	if m.profileDir != "" && key != "" && validateSourceKey(key) == nil {
		safe := safeKeyFilePart(key)
		_ = os.Remove(m.sourceScriptPath(key))
		_ = os.Remove(filepath.Join(m.profileDir, "comic-data-"+safe+".json"))
		_ = os.Remove(filepath.Join(m.profileDir, "comic-settings-"+safe+".json"))
		_ = os.Remove(filepath.Join(m.profileDir, "comic-cookies-"+safe+".json"))
	}
	return saveErr
}

func (m *Manager) sourceByKey(key string) (*VeneraSource, error) {
	m.mu.RLock()
	src := m.sources[key]
	m.mu.RUnlock()
	if src == nil {
		return nil, fmt.Errorf("comic: source %q not found", key)
	}
	return src, nil
}

// SourceLogin runs account.login on the named source.
func (m *Manager) SourceLogin(ctx context.Context, key, account, password string) error {
	src, err := m.sourceByKey(key)
	if err != nil {
		return err
	}
	return src.Login(ctx, account, password)
}

// SourceImportWebCookies imports cookies (raw pairs, multi-line Cookie header,
// or Copy as cURL) and optional browser User-Agent into the named source.
func (m *Manager) SourceImportWebCookies(ctx context.Context, key, pageURL, rawCookieOrCurl, userAgent string) error {
	src, err := m.sourceByKey(key)
	if err != nil {
		return err
	}
	return src.ImportWebCookies(ctx, pageURL, rawCookieOrCurl, userAgent)
}

// SourceImportCookies imports raw cookies or cURL input into the named source.
func (m *Manager) SourceImportCookies(ctx context.Context, key, raw string) error {
	return m.SourceImportWebCookies(ctx, key, "", raw, "")
}

// PendingPrompts returns all interactive UI prompts currently awaiting user input.
func (m *Manager) PendingPrompts() []PromptRequest {
	return m.prompts.Pending()
}

// RespondPrompt answers a pending UI prompt by ID.
func (m *Manager) RespondPrompt(id string, reply PromptReply) error {
	return m.prompts.Respond(id, reply)
}

// DrainNotices removes and returns queued UI notices for sourceKey (or all notices when empty).
func (m *Manager) DrainNotices(sourceKey string) []PromptNotice {
	return m.prompts.DrainNotices(sourceKey)
}

// PeekNotices returns queued UI notices without removing them.
func (m *Manager) PeekNotices() []PromptNotice {
	return m.prompts.PeekNotices()
}

// CancelPromptsForSource cancels all pending interactive prompts for sourceKey (or all if empty).
func (m *Manager) CancelPromptsForSource(sourceKey string) {
	m.prompts.CancelForSource(sourceKey)
}

// SourceLogout logs out and clears cookies for the named source.
func (m *Manager) SourceLogout(ctx context.Context, key string) error {
	src, err := m.sourceByKey(key)
	if err != nil {
		return err
	}
	return src.Logout(ctx)
}

// Explore loads an explore tab from a specific source.
func (m *Manager) Explore(ctx context.Context, sourceKey string, tabIdx, page int, cursor string) (ExplorePage, error) {
	src, err := m.sourceByKey(sourceKey)
	if err != nil {
		return ExplorePage{}, err
	}
	return src.Explore(ctx, tabIdx, page, cursor)
}

// Categories returns category sections and filters for a specific source.
func (m *Manager) Categories(ctx context.Context, sourceKey string) (CategoryPage, error) {
	src, err := m.sourceByKey(sourceKey)
	if err != nil {
		return CategoryPage{}, err
	}
	return src.Categories(ctx)
}

// CategoryComics lists comics for a category in a specific source.
func (m *Manager) CategoryComics(ctx context.Context, sourceKey, category, param string, options []string, page int) (SearchPage, error) {
	src, err := m.sourceByKey(sourceKey)
	if err != nil {
		return SearchPage{}, err
	}
	return src.CategoryComics(ctx, category, param, options, page)
}

// Search searches a single source when sourceKey != "", or fans out
// concurrently across all enabled searchable sources when sourceKey == "".
func (m *Manager) Search(ctx context.Context, query, sourceKey string, page int) (SearchPage, error) {
	if page <= 0 {
		page = 1
	}
	if sourceKey != "" {
		src, err := m.sourceByKey(sourceKey)
		if err != nil {
			return SearchPage{}, err
		}
		return src.Search(ctx, query, nil, page, "")
	}

	m.mu.RLock()
	var targets []*VeneraSource
	for _, k := range m.order {
		src := m.sources[k]
		if src == nil {
			continue
		}
		meta := src.Meta()
		if meta.Enabled && meta.HasSearch {
			targets = append(targets, src)
		}
	}
	m.mu.RUnlock()

	if len(targets) == 0 {
		return SearchPage{Items: []ComicSummary{}}, nil
	}

	type result struct {
		page SearchPage
		err  error
	}
	results := make([]result, len(targets))
	var wg sync.WaitGroup
	for i, src := range targets {
		wg.Add(1)
		go func(idx int, s *VeneraSource) {
			defer wg.Done()
			p, err := s.Search(ctx, query, nil, page, "")
			results[idx] = result{page: p, err: err}
		}(i, src)
	}
	wg.Wait()

	merged := SearchPage{Items: []ComicSummary{}}
	var firstErr error
	succeeded := 0
	for _, r := range results {
		if r.err != nil {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		succeeded++
		merged.Items = append(merged.Items, r.page.Items...)
		if r.page.HasMore {
			merged.HasMore = true
		}
		if r.page.MaxPage > merged.MaxPage {
			merged.MaxPage = r.page.MaxPage
		}
	}
	if succeeded == 0 && firstErr != nil {
		return SearchPage{}, firstErr
	}
	return merged, nil
}

// Detail loads comic details, coalescing concurrent in-flight requests for the
// same (sourceKey, comicID), and caches the result for subsequent navigation.
func (m *Manager) Detail(ctx context.Context, sourceKey, comicID string) (ComicDetail, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if sourceKey == LocalSourceKey {
		return m.localDetail(comicID)
	}
	src, err := m.sourceByKey(sourceKey)
	if err != nil {
		return ComicDetail{}, err
	}
	ck := EncodeComicID(sourceKey, comicID)

	for {
		m.mu.Lock()
		if existing, ok := m.detailFlight[ck]; ok {
			m.mu.Unlock()
			select {
			case <-existing.done:
				if existing.err != nil && errors.Is(existing.err, context.Canceled) && ctx.Err() == nil {
					continue
				}
				return existing.detail, existing.err
			case <-ctx.Done():
				return ComicDetail{}, ctx.Err()
			}
		}
		if m.detailFlight == nil {
			m.detailFlight = make(map[string]*detailInFlight)
		}
		call := &detailInFlight{done: make(chan struct{})}
		m.detailFlight[ck] = call
		m.mu.Unlock()

		return m.runDetailFlight(ctx, src, ck, comicID, call)
	}
}

func (m *Manager) runDetailFlight(ctx context.Context, src *VeneraSource, ck, comicID string, call *detailInFlight) (detail ComicDetail, err error) {
	defer func() {
		call.detail = detail
		call.err = err
		m.mu.Lock()
		if m.detailFlight[ck] == call {
			delete(m.detailFlight, ck)
		}
		m.mu.Unlock()
		close(call.done)
	}()

	detail, err = src.LoadInfo(ctx, comicID)
	if err == nil {
		m.putCachedDetail(detail)
	}
	return detail, err
}

func (m *Manager) putCachedDetail(d ComicDetail) {
	ck := EncodeComicID(d.SourceKey, d.ID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if idx := slices.IndexFunc(m.detailLRU, func(e cachedDetailEntry) bool { return e.key == ck }); idx >= 0 {
		m.detailLRU = slices.Delete(m.detailLRU, idx, idx+1)
	} else if len(m.detailLRU) >= maxDetailCacheEntries {
		m.detailLRU = slices.Delete(m.detailLRU, 0, 1)
	}
	m.detailLRU = append(m.detailLRU, cachedDetailEntry{key: ck, detail: d, at: time.Now()})
}

func (m *Manager) getCachedDetail(sourceKey, comicID string) (ComicDetail, bool) {
	ck := EncodeComicID(sourceKey, comicID)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := len(m.detailLRU) - 1; i >= 0; i-- {
		if m.detailLRU[i].key == ck {
			return m.detailLRU[i].detail, true
		}
	}
	return ComicDetail{}, false
}

// ChapterPages loads page image keys for a chapter and populates navigation metadata.
func (m *Manager) ChapterPages(ctx context.Context, sourceKey, comicID, chapterID string) (ComicChapter, error) {
	var pages []ComicPage
	var err error
	if sourceKey == LocalSourceKey {
		pages, err = m.localPages(comicID, chapterID)
	} else if src, serr := m.sourceByKey(sourceKey); serr != nil {
		err = serr
	} else {
		pages, err = src.LoadEp(ctx, comicID, chapterID)
	}
	if err != nil {
		return ComicChapter{}, err
	}

	ch := ComicChapter{
		SourceKey: sourceKey,
		ComicID:   comicID,
		ChapterID: chapterID,
		Pages:     pages,
	}

	detail, ok := m.getCachedDetail(sourceKey, comicID)
	if !ok {
		if loaded, derr := m.Detail(ctx, sourceKey, comicID); derr == nil {
			detail = loaded
			ok = true
		}
	}
	if ok {
		ch.ComicTitle = detail.Title
		flat := flattenChapters(detail.Chapters)
		ch.Total = len(flat)
		for i, item := range flat {
			if item.ID == chapterID {
				ch.Title = item.Title
				ch.Index = i
				if i > 0 {
					ch.PrevID = flat[i-1].ID
				}
				if i+1 < len(flat) {
					ch.NextID = flat[i+1].ID
				}
				break
			}
		}
	}
	if prog, hasProg := m.GetProgress(sourceKey, comicID); hasProg && prog.ChapterID == chapterID {
		ch.PageIndex = prog.PageIndex
	}
	return ch, nil
}

func flattenChapters(groups []ChapterGroup) []ChapterItem {
	var out []ChapterItem
	for _, g := range groups {
		out = append(out, g.Chapters...)
	}
	return out
}

// FetchImage fetches and processes an image using the target source's image pipeline.
func (m *Manager) FetchImage(ctx context.Context, ticket ImageTicket) ([]byte, string, error) {
	if ticket.SourceKey == LocalSourceKey {
		return m.localImage(ticket)
	}
	src, err := m.sourceByKey(ticket.SourceKey)
	if err != nil {
		return nil, "", err
	}
	return src.FetchImage(ctx, ticket)
}

// FetchImageByTicket decodes an encoded ImageTicket and fetches the image.
func (m *Manager) FetchImageByTicket(ctx context.Context, encodedTicket string) ([]byte, string, error) {
	ticket, err := DecodeImageTicket(encodedTicket)
	if err != nil {
		return nil, "", err
	}
	return m.FetchImage(ctx, ticket)
}

// Shelf returns a copy of all comics on the user's bookshelf, but the local
// ones another device imported: the shelf syncs, their files do not.
func (m *Manager) Shelf() []ShelfEntry {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ShelfEntry, 0, len(m.shelf))
	for _, e := range m.shelf {
		if e.SourceKey == LocalSourceKey && !m.hasLocal(e.ComicID) {
			continue
		}
		cp := e
		cp.Tags = append([]string(nil), e.Tags...)
		out = append(out, cp)
	}
	return out
}

// AddToShelf adds or updates a comic on the user's bookshelf.
func (m *Manager) AddToShelf(entry ShelfEntry) error {
	if entry.SourceKey == "" || entry.ComicID == "" {
		return errors.New("comic: shelf entry missing sourceKey or comicId")
	}
	now := time.Now()
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = now
	}
	if entry.AddedAt.IsZero() {
		entry.AddedAt = now
	}
	m.mu.Lock()
	idx := slices.IndexFunc(m.shelf, func(e ShelfEntry) bool {
		return e.SourceKey == entry.SourceKey && e.ComicID == entry.ComicID
	})
	if idx >= 0 {
		if entry.AddedAt.Equal(now) && !m.shelf[idx].AddedAt.IsZero() {
			entry.AddedAt = m.shelf[idx].AddedAt
		}
		m.shelf[idx] = entry
	} else {
		m.shelf = append(m.shelf, entry)
	}
	err := m.saveShelfLocked()
	m.mu.Unlock()
	return err
}

// RemoveFromShelf deletes a comic from the user's bookshelf, and with it the
// copy a local one was imported as.
func (m *Manager) RemoveFromShelf(sourceKey, comicID string) error {
	m.mu.Lock()
	m.shelf = slices.DeleteFunc(m.shelf, func(e ShelfEntry) bool {
		return e.SourceKey == sourceKey && e.ComicID == comicID
	})
	err := m.saveShelfLocked()
	m.mu.Unlock()
	if err == nil && sourceKey == LocalSourceKey && m.hasLocal(comicID) {
		err = os.Remove(m.localPath(comicID))
	}
	return err
}

// IsInShelf reports whether a comic is currently saved on the bookshelf.
func (m *Manager) IsInShelf(sourceKey, comicID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.ContainsFunc(m.shelf, func(e ShelfEntry) bool {
		return e.SourceKey == sourceKey && e.ComicID == comicID
	})
}

// CheckShelfUpdates refreshes chapter counts / update timestamps for all
// shelved comics whose sources are installed and enabled.
func (m *Manager) CheckShelfUpdates(ctx context.Context) ([]ShelfEntry, error) {
	entries := m.Shelf()
	if len(entries) == 0 {
		return entries, nil
	}

	type updateResult struct {
		idx    int
		detail ComicDetail
		ok     bool
	}
	results := make([]updateResult, len(entries))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup

	for i, entry := range entries {
		src, err := m.sourceByKey(entry.SourceKey)
		if err != nil || !src.Meta().Enabled {
			continue
		}
		wg.Add(1)
		go func(idx int, s *VeneraSource, e ShelfEntry) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			d, derr := s.LoadInfo(ctx, e.ComicID)
			if derr != nil {
				return
			}
			m.putCachedDetail(d)
			results[idx] = updateResult{idx: idx, detail: d, ok: true}
		}(i, src, entry)
	}
	wg.Wait()

	now := time.Now()
	m.mu.Lock()
	for _, r := range results {
		if !r.ok {
			continue
		}
		target := entries[r.idx]
		si := slices.IndexFunc(m.shelf, func(e ShelfEntry) bool {
			return e.SourceKey == target.SourceKey && e.ComicID == target.ComicID
		})
		if si < 0 {
			continue
		}
		cur := m.shelf[si]
		totalCh := len(flattenChapters(r.detail.Chapters))
		if (cur.TotalChapters > 0 && totalCh > cur.TotalChapters) ||
			(cur.LatestUpdateTime != "" && r.detail.UpdateTime != "" && r.detail.UpdateTime != cur.LatestUpdateTime) {
			cur.HasUpdate = true
		}
		if totalCh > 0 {
			cur.TotalChapters = totalCh
		}
		if r.detail.UpdateTime != "" {
			cur.LatestUpdateTime = r.detail.UpdateTime
		}
		if r.detail.Title != "" {
			cur.Title = r.detail.Title
		}
		if r.detail.Cover != "" {
			cur.Cover = r.detail.Cover
		}
		cur.UpdatedAt = now
		m.shelf[si] = cur
	}
	saveErr := m.saveShelfLocked()
	m.mu.Unlock()
	if saveErr != nil {
		return nil, saveErr
	}
	return m.Shelf(), nil
}

// SaveProgress persists a user's reading position and mirrors it onto the
// bookshelf entry if the comic is shelved.
func (m *Manager) SaveProgress(p ReadProgress) error {
	if p.SourceKey == "" || p.ComicID == "" {
		return errors.New("comic: progress missing sourceKey or comicId")
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = time.Now()
	}
	ck := EncodeComicID(p.SourceKey, p.ComicID)

	m.mu.Lock()
	m.progress[ck] = p
	progErr := m.saveProgressLocked()

	var shelfErr error
	if idx := slices.IndexFunc(m.shelf, func(e ShelfEntry) bool {
		return e.SourceKey == p.SourceKey && e.ComicID == p.ComicID
	}); idx >= 0 {
		m.shelf[idx].LastChapterID = p.ChapterID
		m.shelf[idx].LastChapterTitle = p.ChapterTitle
		m.shelf[idx].LastChapterIndex = p.ChapterIndex
		m.shelf[idx].LastPageIndex = p.PageIndex
		m.shelf[idx].HasUpdate = false
		m.shelf[idx].UpdatedAt = p.UpdatedAt
		shelfErr = m.saveShelfLocked()
	}
	m.mu.Unlock()
	if progErr != nil {
		return progErr
	}
	return shelfErr
}

// GetProgress retrieves the saved reading position for a comic.
func (m *Manager) GetProgress(sourceKey, comicID string) (ReadProgress, bool) {
	ck := EncodeComicID(sourceKey, comicID)
	m.mu.RLock()
	p, ok := m.progress[ck]
	m.mu.RUnlock()
	return p, ok
}

// Close shuts down all active source runtimes and HTTP transports.
func (m *Manager) Close() error {
	m.CancelPromptsForSource("")
	m.mu.Lock()
	srcs := make([]*VeneraSource, 0, len(m.sources))
	for _, s := range m.sources {
		srcs = append(srcs, s)
	}
	m.sources = make(map[string]*VeneraSource)
	m.mu.Unlock()

	for _, s := range srcs {
		_ = s.Close()
	}
	if m.repoNet != nil {
		m.repoNet.Close()
	}
	return nil
}
