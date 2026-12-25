package plugin

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

//go:embed builtin/*
var builtinFS embed.FS

// ErrUnsupported indicates a capability not implemented by a plugin.
var ErrUnsupported = errors.New("plugin: capability not supported")

// DefaultPluginsDir returns <configDir>/Douyin/plugins, or "" when configDir is empty.
func DefaultPluginsDir(configDir string) string {
	configDir = strings.TrimSpace(configDir)
	if configDir == "" {
		return ""
	}
	return filepath.Join(configDir, "Douyin", "plugins")
}

// BaseInstance provides default no-op / ErrUnsupported methods so custom or
// test plugin implementations can embed it and override only what they need.
type BaseInstance struct {
	M    Manifest
	Hist *HistoryStore
}

func (b *BaseInstance) ID() string                      { return b.M.ID }
func (b *BaseInstance) Manifest() Manifest              { return b.M }
func (b *BaseInstance) History() *HistoryStore          { return b.Hist }
func (b *BaseInstance) Reconfigure(RuntimeConfig) error { return nil }
func (b *BaseInstance) Channels(context.Context) ([]ChannelSpec, error) {
	return slices.Clone(b.M.Channels), nil
}
func (b *BaseInstance) HomeFeed(context.Context, string) (HomeFeed, error) {
	return HomeFeed{}, ErrUnsupported
}
func (b *BaseInstance) BrowseCatalog(context.Context, BrowseQuery) (BrowsePage, error) {
	return BrowsePage{}, ErrUnsupported
}
func (b *BaseInstance) Suggest(context.Context, string) ([]Suggestion, error) {
	return nil, nil
}
func (b *BaseInstance) ShortDramaFeed(context.Context, string, string, int) (ShortDramaFeed, error) {
	return ShortDramaFeed{}, ErrUnsupported
}
func (b *BaseInstance) WatchCalendar(context.Context, string) ([]CalendarDay, error) {
	return nil, ErrUnsupported
}
func (b *BaseInstance) Detail(context.Context, string) (WorkDetail, error) {
	return WorkDetail{}, ErrUnsupported
}
func (b *BaseInstance) Episodes(context.Context, string, int, int) (EpisodePage, error) {
	return EpisodePage{}, ErrUnsupported
}
func (b *BaseInstance) AllEpisodes(context.Context, string) ([]EpisodeItem, error) {
	return nil, ErrUnsupported
}
func (b *BaseInstance) ResolveEpisode(context.Context, string) (EpisodeResolve, error) {
	return EpisodeResolve{}, ErrUnsupported
}
func (b *BaseInstance) ResolveLine(context.Context, string) (LineOption, error) {
	return LineOption{}, ErrUnsupported
}
func (b *BaseInstance) ResolvePlayable(context.Context, string, string) (ResolvedStream, error) {
	return ResolvedStream{}, ErrUnsupported
}
func (b *BaseInstance) Danmaku(context.Context, DanmakuRequest) ([]DanmakuItem, error) {
	return nil, nil
}
func (b *BaseInstance) AISearch(context.Context, string, func(string)) (AISearchResult, error) {
	return AISearchResult{}, ErrUnsupported
}
func (b *BaseInstance) AuthStatus(context.Context) (AuthInfo, error) {
	return AuthInfo{}, nil
}
func (b *BaseInstance) ImportCookie(string) error    { return ErrUnsupported }
func (b *BaseInstance) Logout(context.Context) error { return nil }
func (b *BaseInstance) MediaClient() *http.Client    { return nil }
func (b *BaseInstance) Close() error {
	if b.Hist != nil {
		return b.Hist.Flush()
	}
	return nil
}

type builtinBundle struct {
	manifest Manifest
	compiled *compiledPlugin
}

var (
	builtinOnce    sync.Once
	builtinPlugins []builtinBundle
	builtinInitErr error

	builtinFactoriesMu sync.RWMutex
	builtinFactories   = map[string]Factory{}
)

// RegisterBuiltinFactory registers a native Go Factory override for a plugin ID
// (such as "comic"). When a plugin with that ID is instantiated via Registry or
// LoadDir, the registered native factory is used instead of newScriptInstance.
// Passing a nil factory removes any existing override for id.
func RegisterBuiltinFactory(id string, f Factory) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	builtinFactoriesMu.Lock()
	defer builtinFactoriesMu.Unlock()
	if f == nil {
		delete(builtinFactories, id)
		return
	}
	builtinFactories[id] = f
}

func lookupBuiltinFactory(id string) (Factory, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, false
	}
	builtinFactoriesMu.RLock()
	f, ok := builtinFactories[id]
	builtinFactoriesMu.RUnlock()
	return f, ok
}

// preinstalledBuiltins names embedded plugins that mount automatically on first
// launch. Other directories under builtin/ (such as radio) serve as official
// Plugin Market seed bundles installed on demand via SeedMarketItems/BuiltinBundle.
var preinstalledBuiltins = map[string]bool{
	"dongpian": true,
	"weread":   true,
}

func loadBuiltinPlugins() ([]builtinBundle, error) {
	builtinOnce.Do(func() {
		entries, err := fs.ReadDir(builtinFS, "builtin")
		if err != nil {
			builtinInitErr = err
			return
		}
		for _, de := range entries {
			if !de.IsDir() || strings.HasPrefix(de.Name(), ".") || !preinstalledBuiltins[de.Name()] {
				continue
			}
			sub, err := fs.Sub(builtinFS, "builtin/"+de.Name())
			if err != nil {
				builtinInitErr = err
				return
			}
			m, err := readManifestFromFS(sub, true, "")
			if err != nil {
				builtinInitErr = fmt.Errorf("plugin builtin/%s: %w", de.Name(), err)
				return
			}
			cp, err := compilePluginFS(m, sub)
			if err != nil {
				builtinInitErr = fmt.Errorf("plugin builtin/%s: %w", de.Name(), err)
				return
			}
			builtinPlugins = append(builtinPlugins, builtinBundle{
				manifest: m,
				compiled: cp,
			})
		}
	})
	return builtinPlugins, builtinInitErr
}

func readManifestFromFS(fsys fs.FS, builtin bool, sourceDir string) (Manifest, error) {
	raw, err := fs.ReadFile(fsys, "manifest.json")
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("invalid manifest.json: %w", err)
	}
	m.ID = strings.TrimSpace(m.ID)
	if m.ID == "" {
		return Manifest{}, errors.New("manifest id is required")
	}
	m.Builtin = builtin
	m.SourceDir = sourceDir
	if iconPath := strings.TrimSpace(m.Icon); iconPath != "" {
		if clean, err := cleanPluginRelPath(iconPath); err == nil {
			m.IconBytes, _ = fs.ReadFile(fsys, clean)
		}
	}
	if pngPath := strings.TrimSpace(m.IconPNG); pngPath != "" {
		if clean, err := cleanPluginRelPath(pngPath); err == nil {
			rawPNG, _ := fs.ReadFile(fsys, clean)
			m.PNGBytes = NormalizeIconPNG(rawPNG)
		}
	}
	for _, ch := range m.Channels {
		for _, rawPath := range []string{ch.Icon, ch.ActiveIcon} {
			p := strings.TrimSpace(rawPath)
			if p == "" {
				continue
			}
			clean, err := cleanPluginRelPath(p)
			if err != nil || !strings.HasSuffix(strings.ToLower(clean), ".svg") {
				continue
			}
			if _, exists := m.Icons[clean]; exists {
				if clean != p {
					m.Icons[p] = m.Icons[clean]
				}
				continue
			}
			if data, err := fs.ReadFile(fsys, clean); err == nil && len(data) > 0 {
				if m.Icons == nil {
					m.Icons = map[string][]byte{}
				}
				m.Icons[clean] = data
				if clean != p {
					m.Icons[p] = data
				}
			}
		}
	}
	return m, nil
}

func validatePluginID(id string) error {
	if id == "" {
		return errors.New("plugin: manifest id is required")
	}
	if strings.ContainsAny(id, `/\`) || id == "." || id == ".." || strings.HasPrefix(id, ".") {
		return fmt.Errorf("plugin: invalid plugin id %q", id)
	}
	return nil
}

type registeredEntry struct {
	manifest Manifest
	factory  Factory
}

// Registry discovers built-in and external plugins and lazily opens runtimes.
type Registry struct {
	mu      sync.Mutex
	opts    RegistryOptions
	order   []string
	entries map[string]registeredEntry
	custom  map[string]registeredEntry
	loaded  map[string]Instance
}

func NewRegistry(opts RegistryOptions) (*Registry, error) {
	opts.DevDirs = normalizeDevDirs(opts.DevDirs)
	r := &Registry{
		opts:    opts,
		entries: map[string]registeredEntry{},
		custom:  map[string]registeredEntry{},
		loaded:  map[string]Instance{},
	}
	if err := r.Reload(); err != nil {
		return nil, err
	}
	return r, nil
}

func cleanSingleDevDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(dir)
}

func normalizeDevDirs(dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(dirs))
	out := make([]string, 0, len(dirs))
	for _, raw := range dirs {
		d := cleanSingleDevDir(raw)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

func (r *Registry) RegisterCustom(m Manifest, f Factory) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := strings.TrimSpace(m.ID)
	if id == "" {
		return
	}
	if prev, ok := r.loaded[id]; ok {
		_ = prev.Close()
		delete(r.loaded, id)
	}
	entry := registeredEntry{manifest: m, factory: f}
	r.custom[id] = entry
	r.entries[id] = entry
	if !slices.Contains(r.order, id) {
		r.order = append(r.order, id)
	}
}

func (r *Registry) Reload() error {
	var builtins []builtinBundle
	if !r.opts.DisableBuiltin {
		var err error
		builtins, err = loadBuiltinPlugins()
		if err != nil {
			return err
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var nextOrder []string
	nextEntries := map[string]registeredEntry{}
	add := func(m Manifest, f Factory) {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			return
		}
		if !slices.Contains(nextOrder, id) {
			nextOrder = append(nextOrder, id)
		}
		nextEntries[id] = registeredEntry{manifest: m, factory: f}
	}

	uninstalled := readUninstalledBuiltins(r.opts.PluginsDir)
	builtinVersions := make(map[string]string, len(builtins))
	for _, b := range builtins {
		if uninstalled[b.manifest.ID] {
			continue
		}
		builtinVersions[b.manifest.ID] = strings.TrimSpace(b.manifest.Version)
		cp := b.compiled
		add(b.manifest, func(m Manifest, cfg RuntimeConfig, h *HistoryStore) (Instance, error) {
			if nf, ok := lookupBuiltinFactory(m.ID); ok {
				return nf(m, cfg, h)
			}
			return newScriptInstance(m, cfg, h, cp)
		})
	}

	if dir := strings.TrimSpace(r.opts.PluginsDir); dir != "" {
		if des, err := os.ReadDir(dir); err == nil {
			for _, de := range des {
				if !de.IsDir() || strings.HasPrefix(de.Name(), ".") {
					continue
				}
				pdir := filepath.Join(dir, de.Name())
				dirFS := os.DirFS(pdir)
				m, err := readManifestFromFS(dirFS, false, pdir)
				if err != nil {
					continue
				}
				if bVer, isBuiltin := builtinVersions[m.ID]; isBuiltin && bVer != "" && strings.TrimSpace(m.Version) != "" && CompareVersions(bVer, m.Version) > 0 {
					continue
				}
				if seedM, seedFS, ok := embeddedSeedPlugin(m.ID, pdir); ok &&
					strings.TrimSpace(seedM.Version) != "" && strings.TrimSpace(m.Version) != "" &&
					CompareVersions(seedM.Version, m.Version) > 0 {
					add(seedM, func(m Manifest, cfg RuntimeConfig, h *HistoryStore) (Instance, error) {
						if nf, ok := lookupBuiltinFactory(m.ID); ok {
							return nf(m, cfg, h)
						}
						cp, err := compilePluginFS(m, seedFS)
						if err != nil {
							return nil, err
						}
						return newScriptInstance(m, cfg, h, cp)
					})
					continue
				}
				srcDir := pdir
				add(m, func(m Manifest, cfg RuntimeConfig, h *HistoryStore) (Instance, error) {
					if nf, ok := lookupBuiltinFactory(m.ID); ok {
						return nf(m, cfg, h)
					}
					cp, err := compilePluginFS(m, os.DirFS(srcDir))
					if err != nil {
						return nil, err
					}
					return newScriptInstance(m, cfg, h, cp)
				})
			}
		}
	}

	for _, id := range r.order {
		if ce, ok := r.custom[id]; ok {
			add(ce.manifest, ce.factory)
		}
	}
	for _, ce := range r.custom {
		add(ce.manifest, ce.factory)
	}

	// DevDirs have highest precedence: they always override builtins,
	// embedded seeds, PluginsDir, and custom registrations regardless of version.
	for _, devDir := range normalizeDevDirs(r.opts.DevDirs) {
		dirFS := os.DirFS(devDir)
		m, err := readManifestFromFS(dirFS, false, devDir)
		if err != nil || validatePluginID(m.ID) != nil {
			continue
		}
		srcDir := devDir
		add(m, func(m Manifest, cfg RuntimeConfig, h *HistoryStore) (Instance, error) {
			cp, err := compilePluginFS(m, os.DirFS(srcDir))
			if err != nil {
				return nil, err
			}
			return newScriptInstance(m, cfg, h, cp)
		})
	}

	r.order = nextOrder
	r.entries = nextEntries
	return nil
}

// DevDirs returns a copy of the configured local development plugin directories.
func (r *Registry) DevDirs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.opts.DevDirs)
}

// SetDevDirs updates the registry's local development plugin directories and
// reloads entries so dev plugins take immediate precedence over builtins and
// installed seeds.
func (r *Registry) SetDevDirs(dirs []string) error {
	clean := normalizeDevDirs(dirs)
	r.mu.Lock()
	prevDev := make(map[string]bool, len(r.opts.DevDirs))
	for _, d := range r.opts.DevDirs {
		prevDev[d] = true
	}
	var toClose []Instance
	for id, inst := range r.loaded {
		if e, ok := r.entries[id]; ok && prevDev[e.manifest.SourceDir] {
			toClose = append(toClose, inst)
			delete(r.loaded, id)
		}
	}
	r.opts.DevDirs = clean
	r.mu.Unlock()

	for _, inst := range toClose {
		_ = inst.Close()
	}
	if err := r.Reload(); err != nil {
		return err
	}

	if len(clean) > 0 {
		newDev := make(map[string]bool, len(clean))
		for _, d := range clean {
			newDev[d] = true
		}
		r.mu.Lock()
		var overridden []Instance
		for id, inst := range r.loaded {
			if e, ok := r.entries[id]; ok && newDev[e.manifest.SourceDir] {
				overridden = append(overridden, inst)
				delete(r.loaded, id)
			}
		}
		r.mu.Unlock()
		for _, inst := range overridden {
			_ = inst.Close()
		}
	}
	return nil
}

// ReloadPluginDir re-reads manifest.json and recompiles the TS/JS module graph
// in memory before swapping the registry entry and closing any prior loaded
// instance for that plugin ID. If reading or compiling fails, the existing
// entry and running instance stay intact.
func (r *Registry) ReloadPluginDir(dir string) (Manifest, error) {
	dir = cleanSingleDevDir(dir)
	if dir == "" {
		return Manifest{}, errors.New("plugin: dev dir is empty")
	}
	dirFS := os.DirFS(dir)
	m, err := readManifestFromFS(dirFS, false, dir)
	if err != nil {
		return Manifest{}, fmt.Errorf("plugin dev reload %q: %w", dir, err)
	}
	if err := validatePluginID(m.ID); err != nil {
		return Manifest{}, err
	}
	cp, err := compilePluginFS(m, dirFS)
	if err != nil {
		return Manifest{}, fmt.Errorf("plugin %s: compile failed: %w", m.ID, err)
	}

	r.mu.Lock()
	entry := registeredEntry{
		manifest: m,
		factory: func(m Manifest, cfg RuntimeConfig, h *HistoryStore) (Instance, error) {
			return newScriptInstance(m, cfg, h, cp)
		},
	}
	if !slices.Contains(r.order, m.ID) {
		r.order = append(r.order, m.ID)
	}
	r.entries[m.ID] = entry
	prev := r.loaded[m.ID]
	delete(r.loaded, m.ID)
	r.mu.Unlock()

	if prev != nil {
		_ = prev.Close()
	}
	return m, nil
}

func (r *Registry) Manifests() []Manifest {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Manifest, 0, len(r.order))
	for _, id := range r.order {
		if e, ok := r.entries[id]; ok {
			out = append(out, e.manifest)
		}
	}
	return out
}

func (r *Registry) Manifest(id string) (Manifest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.entries[strings.TrimSpace(id)]
	return e.manifest, ok
}

func (r *Registry) FindByAlias(raw string) (Manifest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.order {
		if e, ok := r.entries[id]; ok && e.manifest.MatchesAlias(raw) {
			return e.manifest, true
		}
	}
	return Manifest{}, false
}

func (r *Registry) MatchOpen(text string) (pluginID, itemID, rawURL, searchQuery string, ok bool) {
	r.mu.Lock()
	manifests := make([]Manifest, 0, len(r.order))
	for _, id := range r.order {
		if e, exists := r.entries[id]; exists {
			manifests = append(manifests, e.manifest)
		}
	}
	r.mu.Unlock()
	for _, m := range manifests {
		if id, u, sq, matched := m.MatchOpen(text); matched {
			return m.ID, id, u, sq, true
		}
	}
	return "", "", "", "", false
}

func defaultDirectForManifest(m Manifest, proxyURL string) bool {
	return m.DefaultDirect(proxyURL)
}

func (r *Registry) defaultRuntimeConfig(m Manifest) RuntimeConfig {
	proxyURL := strings.TrimSpace(r.opts.ProxyURL)
	return RuntimeConfig{
		BaseURL:    m.Network.BaseURL,
		ProfileDir: r.opts.ProfileDir,
		ProxyURL:   proxyURL,
		Direct:     defaultDirectForManifest(m, proxyURL),
	}
}

func (r *Registry) newHistory(m Manifest, profileDir string) *HistoryStore {
	histPath := ""
	if strings.TrimSpace(profileDir) != "" {
		histPath = filepath.Join(profileDir, m.HistoryFileName())
	}
	h, err := NewHistoryStore(histPath)
	if err != nil {
		h, _ = NewHistoryStore("")
	}
	return h
}

func (r *Registry) Open(id string) (Instance, error) {
	id = strings.TrimSpace(id)
	r.mu.Lock()
	if inst, ok := r.loaded[id]; ok {
		r.mu.Unlock()
		return inst, nil
	}
	e, ok := r.entries[id]
	cfg := r.defaultRuntimeConfig(e.manifest)
	r.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("plugin %q not found", id)
	}
	hist := r.newHistory(e.manifest, cfg.ProfileDir)
	inst, err := e.factory(e.manifest, cfg, hist)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if existing, ok := r.loaded[id]; ok {
		r.mu.Unlock()
		_ = inst.Close()
		return existing, nil
	}
	r.loaded[id] = inst
	r.mu.Unlock()
	return inst, nil
}

func (r *Registry) Loaded(id string) Instance {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loaded[strings.TrimSpace(id)]
}

// IsConfiguredOrigin reports whether u matches a user-configured origin for
// pluginID. If the plugin instance is already open it queries its live
// OriginAuthorizer; otherwise, when the manifest enables AllowConfiguredOrigins,
// it checks <ProfileDir>/<pluginID>-origins.json.
func (r *Registry) IsConfiguredOrigin(pluginID string, u *url.URL) bool {
	if r == nil || u == nil {
		return false
	}
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return false
	}
	r.mu.Lock()
	inst := r.loaded[id]
	entry, hasEntry := r.entries[id]
	profileDir := strings.TrimSpace(r.opts.ProfileDir)
	r.mu.Unlock()

	if inst != nil {
		if auth, ok := inst.(OriginAuthorizer); ok {
			return auth.IsConfiguredOrigin(u)
		}
		return false
	}
	if !hasEntry || !entry.manifest.Network.AllowConfiguredOrigins || profileDir == "" {
		return false
	}
	origin, err := normalizeOriginURL(u)
	if err != nil {
		return false
	}
	return slices.Contains(readPersistedOrigins(profileDir, id), origin)
}

func (r *Registry) NewInstance(id string, cfg RuntimeConfig) (Instance, error) {
	r.mu.Lock()
	e, ok := r.entries[strings.TrimSpace(id)]
	r.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("plugin %q not found", id)
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = e.manifest.Network.BaseURL
	}
	hist := r.newHistory(e.manifest, cfg.ProfileDir)
	return e.factory(e.manifest, cfg, hist)
}

func (r *Registry) Install(b Bundle) (Manifest, error) {
	if strings.TrimSpace(r.opts.PluginsDir) == "" {
		return Manifest{}, errors.New("plugin: pluginsDir not configured")
	}
	if len(b.ManifestJSON) == 0 {
		return Manifest{}, errors.New("plugin: manifest.json is required")
	}
	var m Manifest
	if err := json.Unmarshal(b.ManifestJSON, &m); err != nil {
		return Manifest{}, fmt.Errorf("plugin: invalid manifest.json: %w", err)
	}
	m.ID = strings.TrimSpace(m.ID)
	if err := validatePluginID(m.ID); err != nil {
		return Manifest{}, err
	}
	if bid := strings.TrimSpace(b.ID); bid != "" && bid != m.ID {
		return Manifest{}, fmt.Errorf("plugin: bundle id %q does not match manifest id %q", bid, m.ID)
	}

	// Validate file paths and compile/link the TypeScript or JavaScript module graph
	// in memory before touching PluginsDir/<id>/.
	memFS, err := newBundleMemFS(b)
	if err != nil {
		return Manifest{}, err
	}
	if _, err := compilePluginFS(m, memFS); err != nil {
		return Manifest{}, fmt.Errorf("plugin %s: compile check failed: %w", m.ID, err)
	}

	dst := filepath.Join(r.opts.PluginsDir, m.ID)
	_ = os.RemoveAll(dst)
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return Manifest{}, err
	}
	if err := writeFileAtomic0600(filepath.Join(dst, "manifest.json"), b.ManifestJSON); err != nil {
		return Manifest{}, err
	}
	for name, content := range b.Files {
		clean, err := cleanPluginRelPath(name)
		if err != nil {
			return Manifest{}, err
		}
		if clean == "manifest.json" {
			continue
		}
		target := filepath.Join(dst, filepath.FromSlash(clean))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return Manifest{}, err
		}
		if err := writeFileAtomic0600(target, content); err != nil {
			return Manifest{}, err
		}
	}

	_ = markBuiltinInstalled(r.opts.PluginsDir, m.ID)

	r.mu.Lock()
	if prev, ok := r.loaded[m.ID]; ok {
		_ = prev.Close()
		delete(r.loaded, m.ID)
	}
	r.mu.Unlock()

	if err := r.Reload(); err != nil {
		return Manifest{}, err
	}
	got, ok := r.Manifest(m.ID)
	if !ok {
		return Manifest{}, fmt.Errorf("plugin %s: failed to reload installed manifest", m.ID)
	}
	return got, nil
}

// Uninstall removes an external plugin directory AND marks any built-in seed
// plugin of the same ID as uninstalled under PluginsDir/.uninstalled.json so
// users can freely uninstall and re-pull official plugins in the Plugin Market.
func (r *Registry) Uninstall(id string) error {
	id = strings.TrimSpace(id)
	if err := validatePluginID(id); err != nil {
		return err
	}
	if strings.TrimSpace(r.opts.PluginsDir) == "" {
		return errors.New("plugin: invalid plugin id or pluginsDir")
	}
	r.mu.Lock()
	delete(r.custom, id)
	if prev, ok := r.loaded[id]; ok {
		_ = prev.Close()
		delete(r.loaded, id)
	}
	r.mu.Unlock()
	if err := os.RemoveAll(filepath.Join(r.opts.PluginsDir, id)); err != nil {
		return err
	}
	if preinstalledBuiltins[id] {
		if err := markBuiltinUninstalled(r.opts.PluginsDir, id); err != nil {
			return err
		}
	}
	return r.Reload()
}

func uninstalledFilePath(pluginsDir string) string {
	pluginsDir = strings.TrimSpace(pluginsDir)
	if pluginsDir == "" {
		return ""
	}
	return filepath.Join(pluginsDir, ".uninstalled.json")
}

func readUninstalledBuiltins(pluginsDir string) map[string]bool {
	p := uninstalledFilePath(pluginsDir)
	if p == "" {
		return nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var ids []string
	if json.Unmarshal(raw, &ids) != nil {
		return nil
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out[id] = true
		}
	}
	return out
}

func markBuiltinUninstalled(pluginsDir, id string) error {
	p := uninstalledFilePath(pluginsDir)
	if p == "" {
		return nil
	}
	cur := readUninstalledBuiltins(pluginsDir)
	if cur == nil {
		cur = map[string]bool{}
	}
	cur[strings.TrimSpace(id)] = true
	return writeUninstalledSet(p, cur)
}

func markBuiltinInstalled(pluginsDir, id string) error {
	p := uninstalledFilePath(pluginsDir)
	if p == "" {
		return nil
	}
	cur := readUninstalledBuiltins(pluginsDir)
	if len(cur) == 0 || !cur[strings.TrimSpace(id)] {
		return nil
	}
	delete(cur, strings.TrimSpace(id))
	return writeUninstalledSet(p, cur)
}

func writeUninstalledSet(path string, set map[string]bool) error {
	if len(set) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	ids := make([]string, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	raw, err := json.MarshalIndent(ids, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic0600(path, raw)
}

// embeddedSeedPlugin loads an embedded builtin/<id> manifest and FS for any
// official seed plugin (preinstalled or on-demand market seed).
func embeddedSeedPlugin(id, sourceDir string) (Manifest, fs.FS, bool) {
	id = strings.TrimSpace(id)
	if id == "" || validatePluginID(id) != nil {
		return Manifest{}, nil, false
	}
	sub, err := fs.Sub(builtinFS, "builtin/"+id)
	if err != nil {
		return Manifest{}, nil, false
	}
	m, err := readManifestFromFS(sub, false, sourceDir)
	if err != nil {
		return Manifest{}, nil, false
	}
	return m, sub, true
}

// BuiltinBundle exports an embedded seed plugin as an installable Bundle.
func BuiltinBundle(id string) (Bundle, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Bundle{}, false
	}
	sub, err := fs.Sub(builtinFS, "builtin/"+id)
	if err != nil {
		return Bundle{}, false
	}
	mraw, err := fs.ReadFile(sub, "manifest.json")
	if err != nil {
		return Bundle{}, false
	}
	files := map[string][]byte{}
	_ = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() || p == "manifest.json" || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		if b, rerr := fs.ReadFile(sub, p); rerr == nil {
			files[p] = b
		}
		return nil
	})
	return Bundle{ID: id, ManifestJSON: mraw, Files: files}, true
}

func (r *Registry) Remove(id string) error {
	id = strings.TrimSpace(id)
	if err := validatePluginID(id); err != nil {
		return err
	}
	if strings.TrimSpace(r.opts.PluginsDir) == "" {
		return errors.New("plugin: invalid plugin id or pluginsDir")
	}
	r.mu.Lock()
	delete(r.custom, id)
	if prev, ok := r.loaded[id]; ok {
		_ = prev.Close()
		delete(r.loaded, id)
	}
	r.mu.Unlock()
	if err := os.RemoveAll(filepath.Join(r.opts.PluginsDir, id)); err != nil {
		return err
	}
	return r.Reload()
}

func (r *Registry) ExportExternal() ([]Bundle, error) {
	dir := strings.TrimSpace(r.opts.PluginsDir)
	if dir == "" {
		return nil, nil
	}
	des, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []Bundle
	for _, de := range des {
		if !de.IsDir() || strings.HasPrefix(de.Name(), ".") {
			continue
		}
		pdir := filepath.Join(dir, de.Name())
		mraw, err := os.ReadFile(filepath.Join(pdir, "manifest.json"))
		if err != nil {
			continue
		}
		files := map[string][]byte{}
		_ = filepath.WalkDir(pdir, func(path string, d fs.DirEntry, werr error) error {
			if werr != nil {
				return nil
			}
			if d.IsDir() {
				if path != pdir && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			rel, err := filepath.Rel(pdir, path)
			if err != nil {
				return nil
			}
			relSlash := filepath.ToSlash(rel)
			if relSlash == "manifest.json" {
				return nil
			}
			if b, err := os.ReadFile(path); err == nil {
				files[relSlash] = b
			}
			return nil
		})
		out = append(out, Bundle{ID: de.Name(), ManifestJSON: mraw, Files: files})
	}
	return out, nil
}

func (r *Registry) SetProxy(proxyURL string) error {
	proxyURL = strings.TrimSpace(proxyURL)
	r.mu.Lock()
	r.opts.ProxyURL = proxyURL
	loaded := make([]Instance, 0, len(r.loaded))
	for _, inst := range r.loaded {
		loaded = append(loaded, inst)
	}
	r.mu.Unlock()
	var firstErr error
	for _, inst := range loaded {
		m := inst.Manifest()
		cfg := RuntimeConfig{
			BaseURL:    m.Network.BaseURL,
			ProfileDir: r.opts.ProfileDir,
			ProxyURL:   proxyURL,
			Direct:     defaultDirectForManifest(m, proxyURL),
		}
		if err := inst.Reconfigure(cfg); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// NetworkChanged tells the open plugins that connections made so far may be
// dead: the app was suspended, or the device's network, VPN or proxy changed.
func (r *Registry) NetworkChanged() {
	r.mu.Lock()
	loaded := slices.Collect(maps.Values(r.loaded))
	r.mu.Unlock()
	for _, inst := range loaded {
		if n, ok := inst.(interface{ networkChanged() }); ok {
			n.networkChanged()
		}
	}
}

func (r *Registry) Close() error {
	r.mu.Lock()
	loaded := r.loaded
	r.loaded = map[string]Instance{}
	r.mu.Unlock()
	var firstErr error
	for _, inst := range loaded {
		if err := inst.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func LoadDir(dir string, cfg RuntimeConfig) (Instance, error) {
	dirFS := os.DirFS(dir)
	m, err := readManifestFromFS(dirFS, false, dir)
	if err != nil {
		return nil, err
	}
	cp, err := compilePluginFS(m, dirFS)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = m.Network.BaseURL
	}
	histPath := ""
	if strings.TrimSpace(cfg.ProfileDir) != "" && strings.TrimSpace(m.ID) != "" {
		histPath = filepath.Join(cfg.ProfileDir, m.HistoryFileName())
	}
	h, err := NewHistoryStore(histPath)
	if err != nil {
		h, _ = NewHistoryStore("")
	}
	if nf, ok := lookupBuiltinFactory(m.ID); ok {
		return nf(m, cfg, h)
	}
	return newScriptInstance(m, cfg, h, cp)
}

func Verify(ctx context.Context, inst Instance, probeNetwork bool) VerifyReport {
	rep := VerifyReport{PluginID: inst.ID(), OK: true}
	addStep := func(name string, fn func() (string, error)) {
		t0 := time.Now()
		detail, err := fn()
		st := VerifyStep{Name: name, OK: err == nil, DurationMs: time.Since(t0).Milliseconds(), Detail: detail}
		if err != nil {
			st.Error = err.Error()
			rep.OK = false
		}
		rep.Steps = append(rep.Steps, st)
	}
	m := inst.Manifest()
	addStep("manifest", func() (string, error) {
		if strings.TrimSpace(m.ID) == "" || strings.TrimSpace(m.Label) == "" {
			return "", errors.New("missing manifest id or label")
		}
		return m.ID + " (" + m.Label + ")", nil
	})
	addStep("channels", func() (string, error) {
		chs, err := inst.Channels(ctx)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d channels", len(chs)), nil
	})
	if probeNetwork {
		addStep("homeFeed", func() (string, error) {
			hf, err := inst.HomeFeed(ctx, "")
			if err != nil {
				if !m.HasCapability(CapHome) && errors.Is(err, ErrUnsupported) {
					return "unsupported (skipped)", nil
				}
				return "", err
			}
			return fmt.Sprintf("%d sections", len(hf.Sections)), nil
		})
		addStep("browseCatalog", func() (string, error) {
			bp, err := inst.BrowseCatalog(ctx, BrowseQuery{Page: 1, Limit: 6})
			if err != nil {
				if !m.HasCapability(CapCatalog) && errors.Is(err, ErrUnsupported) {
					return "unsupported (skipped)", nil
				}
				return "", err
			}
			return fmt.Sprintf("%d cards", len(bp.Cards)), nil
		})
	}
	return rep
}
