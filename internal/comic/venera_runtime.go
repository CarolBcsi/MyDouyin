package comic

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"

	"douyin/internal/atomicfile"
	"douyin/internal/plugin"
)

//go:embed venera_init.js
var veneraInitJS string

const (
	comicMemoryLimit    = 48 << 20
	comicMaxDecode      = 16 << 20
	comicMaxNodes       = 600_000
	comicMaxIdlePool    = 6
	comicIdleWorkerTTL  = 45 * time.Second
	webUserAgentDataKey = "__mydouyin_web_ua"
)

var (
	veneraInitScript *moejs.Script
	rethrowHelperJS  *moejs.Script
	comicDecodeOpts  = moejs.DecodeOptions{
		MaxBytes: comicMaxDecode,
		MaxNodes: comicMaxNodes,
	}

	reClassExtendsSource = regexp.MustCompile(`\bclass\s+([A-Za-z_$][A-Za-z0-9_$]*)\s+extends\s+ComicSource\b`)
	reVarClassExtends    = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*=\s*class(?:\s+[A-Za-z_$][A-Za-z0-9_$]*)?\s+extends\s+ComicSource\b`)
	reExportDefaultClass = regexp.MustCompile(`(?m)^\s*export\s+default\s+(class\b)`)
	reExportClass        = regexp.MustCompile(`(?m)^\s*export\s+(class\b)`)
	reScriptHTTPSURL     = regexp.MustCompile("https://[A-Za-z0-9._-]+(?::\\d+)?(?:/[^\\s\"'`<>)}\\]\\\\]*)?")
	reScriptHTTPURL      = regexp.MustCompile("http://[A-Za-z0-9._-]+(?::\\d+)?(?:/[^\\s\"'`<>)}\\]\\\\]*)?")
)

func init() {
	var err error
	veneraInitScript, err = moejs.CompileScript("venera_init.js", veneraInitJS)
	if err != nil {
		panic(fmt.Sprintf("comic: compile venera_init.js: %v", err))
	}
	rethrowHelperJS, err = moejs.CompileScript("comic_rethrow.js", `(function(e){ throw e; })`)
	if err != nil {
		panic(fmt.Sprintf("comic: compile rethrow helper: %v", err))
	}
}

type veneraWorker struct {
	rt        *moejs.Runtime
	loop      *eventloop.Loop
	bridgeVal moejs.Value
	rethrowFn moejs.Value
	html      *htmlStore
	callCtx   context.Context
	idleAt    time.Time
}

func (w *veneraWorker) close() {
	if w == nil {
		return
	}
	if w.html != nil {
		w.html.reset()
	}
	if w.loop != nil {
		w.loop.Terminate()
	}
	if w.rt != nil {
		w.rt.ClearInterrupt()
		w.rt.ReleaseCallData()
	}
}

// VeneraSource runs a single Venera-compatible .js ComicSource plugin inside
// pooled pure-Go moejs workers with isolated storage, settings, and HTTP state.
type VeneraSource struct {
	scriptName     string
	compiledScript *moejs.Script
	profileDir     string

	net     *comicNetClient
	prompts atomic.Pointer[PromptBroker]

	metaMu           sync.RWMutex
	meta             SourceMeta
	hasImageLoad     bool
	hasThumbnailLoad bool

	storeMu      sync.Mutex
	dataPath     string
	settingsPath string
	kvData       map[string]any
	settings     map[string]any

	poolMu    sync.Mutex
	idle      []*veneraWorker
	idleTimer *time.Timer
	idleGen   uint64
	idleTTL   time.Duration
	closed    bool
}

// NewVeneraSource compiles and initializes a Venera JS ComicSource script.
func NewVeneraSource(script, sourceURL, repoURL, profileDir, proxyURL string, allowLocal, enabled bool) (*VeneraSource, error) {
	return newVeneraSource(script, sourceURL, repoURL, profileDir, proxyURL, allowLocal, enabled, nil)
}

func newVeneraSource(script, sourceURL, repoURL, profileDir, proxyURL string, allowLocal, enabled bool, prompts *PromptBroker) (*VeneraSource, error) {
	prepared, err := prepareVeneraScript(script)
	if err != nil {
		return nil, err
	}
	compiled, err := moejs.CompileScript("venera_source.js", prepared)
	if err != nil {
		return nil, fmt.Errorf("comic: compile source script: %w", err)
	}

	s := &VeneraSource{
		scriptName:     "venera_source.js",
		compiledScript: compiled,
		profileDir:     strings.TrimSpace(profileDir),
		kvData:         make(map[string]any),
		settings:       make(map[string]any),
		net:            newComicNetClient("", "", proxyURL, allowLocal),
	}
	if prompts != nil {
		s.prompts.Store(prompts)
	}

	// Probe metadata on a bootstrap worker before binding disk files (we need source.key first).
	w, err := s.newWorker()
	if err != nil {
		s.net.Close()
		return nil, err
	}

	var metaPayload struct {
		SourceMeta
		SiteCandidates []string `json:"siteCandidates"`
	}
	if err := s.callBridgeIntoOnWorker(context.Background(), w, "meta", nil, &metaPayload); err != nil {
		w.close()
		s.net.Close()
		return nil, fmt.Errorf("comic: read source meta: %w", err)
	}
	meta := metaPayload.SourceMeta
	meta.Key = strings.TrimSpace(meta.Key)
	if meta.Key == "" {
		w.close()
		s.net.Close()
		return nil, errors.New("comic: source script missing non-empty key")
	}
	if err := validateSourceKey(meta.Key); err != nil {
		w.close()
		s.net.Close()
		return nil, err
	}
	if meta.Name == "" {
		meta.Name = meta.Key
	}
	if sourceURL != "" && meta.URL == "" {
		meta.URL = sourceURL
	}
	meta.SiteURL = deriveSiteURL(meta.WebLoginURL, metaPayload.SiteCandidates, script)
	meta.RepoURL = repoURL
	meta.Enabled = enabled
	meta.AllowLocal = allowLocal

	// Now bind persisted storage & cookies keyed by meta.Key.
	s.net.Close()
	s.net = newComicNetClient(s.profileDir, meta.Key, proxyURL, allowLocal)
	if s.profileDir != "" {
		safe := safeKeyFilePart(meta.Key)
		s.dataPath = filepath.Join(s.profileDir, "comic-data-"+safe+".json")
		s.settingsPath = filepath.Join(s.profileDir, "comic-settings-"+safe+".json")
		s.loadDiskState()
	}

	// Fill default setting values in memory (without overwriting saved ones) and restore saved web UA.
	s.storeMu.Lock()
	for _, f := range meta.SettingsSchema {
		if _, exists := s.settings[f.Key]; !exists && f.Default != nil {
			s.settings[f.Key] = f.Default
		}
	}
	if savedUA, ok := s.kvData[webUserAgentDataKey].(string); ok && strings.TrimSpace(savedUA) != "" {
		s.net.SetWebUserAgent(savedUA)
	}
	meta.Settings = cloneAnyMap(s.settings)
	s.storeMu.Unlock()
	meta.SignedIn = s.isSignedIn()

	s.metaMu.Lock()
	s.meta = meta
	s.metaMu.Unlock()

	// Run source.init() once with real storage/settings/cookies bound.
	// Real Venera sources (e.g. copy_manga, jm, komga) often probe mirrors or
	// servers inside init(), so bound it tightly and treat network/init errors
	// as non-fatal so the source still loads and remains configurable.
	s.runWorkerInit(w)
	var hooks struct {
		HasImageLoad     bool `json:"hasImageLoad"`
		HasThumbnailLoad bool `json:"hasThumbnailLoad"`
	}
	if err := s.callBridgeIntoOnWorker(context.Background(), w, "imageHooks", nil, &hooks); err == nil {
		s.hasImageLoad = hooks.HasImageLoad
		s.hasThumbnailLoad = hooks.HasThumbnailLoad
	} else {
		s.hasImageLoad = true
		s.hasThumbnailLoad = true
	}
	s.releaseWorker(w, false)
	return s, nil
}

const sourceInitTimeout = 3 * time.Second

func (s *VeneraSource) runWorkerInit(w *veneraWorker) {
	if w == nil {
		return
	}
	initCtx, cancel := context.WithTimeout(context.Background(), sourceInitTimeout)
	defer cancel()
	_, _ = s.callBridgeOnWorker(initCtx, w, "init", nil)
	w.rt.ClearInterrupt()
	w.rt.ReleaseCallData()
}

func validateSourceKey(key string) error {
	if key == "" || len(key) > 128 {
		return fmt.Errorf("comic: invalid source key %q", key)
	}
	if key == LocalSourceKey {
		return fmt.Errorf("comic: source key %q is reserved", key)
	}
	if strings.ContainsAny(key, "/\\\x00") || strings.Contains(key, "..") {
		return fmt.Errorf("comic: unsafe source key %q", key)
	}
	return nil
}

// prepareVeneraScript strips optional ES module export keywords and appends a
// registration call in the same lexical scope so top-level `class X extends ComicSource`
// declarations run unmodified.
func prepareVeneraScript(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", errors.New("comic: empty source script")
	}
	cleaned := strings.TrimPrefix(raw, "\ufeff")
	cleaned = reExportDefaultClass.ReplaceAllString(cleaned, "$1")
	cleaned = reExportClass.ReplaceAllString(cleaned, "$1")

	className := findComicSourceClassName(cleaned)
	var footer string
	if className != "" {
		footer = fmt.Sprintf("\n;__veneraRegisterSource(typeof %s !== 'undefined' ? %s : null);\n", className, className)
	} else {
		footer = "\n;__veneraRegisterSource(null);\n"
	}
	return cleaned + footer, nil
}

// findComicSourceClassName locates `class Foo extends ComicSource` outside JS comments.
func findComicSourceClassName(src string) string {
	stripped := stripJSComments(src)
	if m := reClassExtendsSource.FindStringSubmatch(stripped); len(m) >= 2 {
		return m[1]
	}
	if m := reVarClassExtends.FindStringSubmatch(stripped); len(m) >= 2 {
		return m[1]
	}
	return ""
}

func stripJSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	n := len(src)
	inSingle, inDouble, inTemplate := false, false, false
	for i := 0; i < n; i++ {
		ch := src[i]
		if inSingle {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < n {
				i++
				b.WriteByte(src[i])
			} else if ch == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < n {
				i++
				b.WriteByte(src[i])
			} else if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inTemplate {
			b.WriteByte(ch)
			if ch == '\\' && i+1 < n {
				i++
				b.WriteByte(src[i])
			} else if ch == '`' {
				inTemplate = false
			}
			continue
		}
		if ch == '/' && i+1 < n && src[i+1] == '/' {
			for i < n && src[i] != '\n' {
				i++
			}
			if i < n {
				b.WriteByte('\n')
			}
			continue
		}
		if ch == '/' && i+1 < n && src[i+1] == '*' {
			i += 2
			for i+1 < n && !(src[i] == '*' && src[i+1] == '/') {
				i++
			}
			i++
			b.WriteByte(' ')
			continue
		}
		switch ch {
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '`':
			inTemplate = true
		}
		b.WriteByte(ch)
	}
	return b.String()
}

func (s *VeneraSource) loadDiskState() {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	if s.dataPath != "" {
		if raw, err := os.ReadFile(s.dataPath); err == nil {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil && m != nil {
				s.kvData = m
			}
		}
	}
	if s.settingsPath != "" {
		if raw, err := os.ReadFile(s.settingsPath); err == nil {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil && m != nil {
				s.settings = m
			}
		}
	}
}

func (s *VeneraSource) saveDataLocked() {
	if s.dataPath == "" {
		return
	}
	b, err := json.MarshalIndent(s.kvData, "", "  ")
	if err == nil {
		_ = atomicfile.Write(s.dataPath, b, 0o600)
	}
}

func (s *VeneraSource) saveSettingsLocked() {
	if s.settingsPath == "" {
		return
	}
	b, err := json.MarshalIndent(s.settings, "", "  ")
	if err == nil {
		_ = atomicfile.Write(s.settingsPath, b, 0o600)
	}
}

func (s *VeneraSource) isSignedIn() bool {
	s.storeMu.Lock()
	if v, ok := s.kvData["__signed_in"].(bool); ok {
		s.storeMu.Unlock()
		return v
	}
	s.storeMu.Unlock()
	return s.net != nil && s.net.cookies != nil && s.net.cookies.HasCookies()
}

// SetPromptBroker attaches a PromptBroker to handle UI.showInputDialog /
// UI.showSelectDialog / UI.showMessage / UI.showDialog calls from JS workers.
func (s *VeneraSource) SetPromptBroker(b *PromptBroker) {
	s.prompts.Store(b)
}

// SetNetworkMeta records the source's configured networkMode and proxyUrl on Meta().
func (s *VeneraSource) SetNetworkMeta(networkMode, proxyURL string) {
	s.metaMu.Lock()
	s.meta.NetworkMode = strings.TrimSpace(networkMode)
	s.meta.ProxyURL = strings.TrimSpace(proxyURL)
	s.metaMu.Unlock()
}

// SetWebUserAgent updates and persists the fallback browser User-Agent used
// for Cloudflare-protected sources when scripts do not set an explicit UA.
func (s *VeneraSource) SetWebUserAgent(ua string) {
	ua = strings.TrimSpace(ua)
	s.net.SetWebUserAgent(ua)
	s.storeMu.Lock()
	if ua == "" {
		delete(s.kvData, webUserAgentDataKey)
	} else {
		s.kvData[webUserAgentDataKey] = ua
	}
	s.saveDataLocked()
	s.storeMu.Unlock()
}

// Meta returns a snapshot of the source's metadata, settings, and login status.
func (s *VeneraSource) Meta() SourceMeta {
	s.metaMu.RLock()
	m := s.meta
	s.metaMu.RUnlock()

	s.storeMu.Lock()
	m.Settings = cloneAnyMap(s.settings)
	s.storeMu.Unlock()

	m.AllowLocal = s.net.AllowLocal()
	m.SignedIn = s.isSignedIn()
	return m
}

func (s *VeneraSource) SetEnabled(enabled bool) {
	s.metaMu.Lock()
	s.meta.Enabled = enabled
	s.metaMu.Unlock()
}

func (s *VeneraSource) SetAllowLocal(allow bool) {
	s.net.SetAllowLocal(allow)
	s.metaMu.Lock()
	s.meta.AllowLocal = allow
	s.metaMu.Unlock()
}

func (s *VeneraSource) SetProxy(proxyURL string) error {
	return s.net.SetProxy(proxyURL)
}

func (s *VeneraSource) SetSetting(key string, val any) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("comic: empty setting key")
	}
	s.storeMu.Lock()
	if val == nil {
		delete(s.settings, key)
	} else {
		s.settings[key] = val
	}
	s.saveSettingsLocked()
	s.storeMu.Unlock()
	return nil
}

func (s *VeneraSource) workerIdleTTL() time.Duration {
	if s.idleTTL > 0 {
		return s.idleTTL
	}
	return comicIdleWorkerTTL
}

func (s *VeneraSource) stopIdleTimerLocked() {
	s.idleGen++
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
}

func (s *VeneraSource) armIdleTimerLocked(delay time.Duration) {
	s.stopIdleTimerLocked()
	if s.closed || len(s.idle) == 0 {
		return
	}
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	gen := s.idleGen
	s.idleTimer = time.AfterFunc(delay, func() {
		s.evictIdleWorkers(gen)
	})
}

func (s *VeneraSource) evictIdleWorkers(gen uint64) {
	s.poolMu.Lock()
	if s.closed || gen != s.idleGen {
		s.poolMu.Unlock()
		return
	}
	s.idleTimer = nil
	if len(s.idle) == 0 {
		s.poolMu.Unlock()
		return
	}
	now := time.Now()
	ttl := s.workerIdleTTL()
	cut := 0
	for cut < len(s.idle) && now.Sub(s.idle[cut].idleAt) >= ttl {
		cut++
	}
	var evict []*veneraWorker
	if cut > 0 {
		evict = append(evict, s.idle[:cut]...)
		remaining := copy(s.idle, s.idle[cut:])
		for i := remaining; i < len(s.idle); i++ {
			s.idle[i] = nil
		}
		s.idle = s.idle[:remaining]
	}
	if len(s.idle) > 0 {
		s.armIdleTimerLocked(ttl - now.Sub(s.idle[0].idleAt))
	}
	s.poolMu.Unlock()

	for _, w := range evict {
		w.close()
	}
}

func (s *VeneraSource) Close() error {
	s.poolMu.Lock()
	s.closed = true
	s.stopIdleTimerLocked()
	workers := s.idle
	s.idle = nil
	s.poolMu.Unlock()

	for _, w := range workers {
		w.close()
	}
	if s.net != nil {
		s.net.Close()
	}
	return nil
}

func (s *VeneraSource) acquireWorker() (*veneraWorker, error) {
	s.poolMu.Lock()
	if s.closed {
		s.poolMu.Unlock()
		return nil, errors.New("comic: source closed")
	}
	if n := len(s.idle); n > 0 {
		w := s.idle[n-1]
		s.idle[n-1] = nil
		s.idle = s.idle[:n-1]
		if len(s.idle) == 0 {
			s.stopIdleTimerLocked()
		}
		s.poolMu.Unlock()
		return w, nil
	}
	s.poolMu.Unlock()
	w, err := s.newWorker()
	if err != nil {
		return nil, err
	}
	s.runWorkerInit(w)
	return w, nil
}

func (s *VeneraSource) releaseWorker(w *veneraWorker, poisoned bool) {
	if w == nil {
		return
	}
	if w.html != nil {
		w.html.reset()
	}
	w.rt.ClearInterrupt()
	w.rt.ReleaseCallData()
	if poisoned {
		w.close()
		return
	}
	s.poolMu.Lock()
	if s.closed || len(s.idle) >= comicMaxIdlePool {
		s.poolMu.Unlock()
		w.close()
		return
	}
	w.idleAt = time.Now()
	s.idle = append(s.idle, w)
	if s.idleTimer == nil {
		s.armIdleTimerLocked(s.workerIdleTTL())
	}
	s.poolMu.Unlock()
}

func (s *VeneraSource) newWorker() (*veneraWorker, error) {
	plugin.WarmSharedIntrinsics()
	rt := moejs.NewRuntime(moejs.Options{
		MemoryLimit: comicMemoryLimit,
	})
	loop, err := eventloop.New(rt, eventloop.Options{})
	if err != nil {
		return nil, err
	}
	w := &veneraWorker{
		rt:   rt,
		loop: loop,
		html: newHTMLStore(),
	}
	if err := rt.SetGlobal("sendMessage", moejs.NativeFunc(func(r *moejs.Realm, _ moejs.Value, args []moejs.Value) (moejs.Value, error) {
		return s.handleSendMessage(w, r, args)
	})); err != nil {
		w.close()
		return nil, err
	}
	rethrow, err := rt.RunScript(rethrowHelperJS)
	if err != nil {
		w.close()
		return nil, err
	}
	w.rethrowFn = rethrow

	loadErr := loop.Run(func(rt *moejs.Runtime) error {
		if _, err := rt.RunScript(veneraInitScript); err != nil {
			return err
		}
		if _, err := rt.RunScript(s.compiledScript); err != nil {
			return err
		}
		bv, err := rt.RunScript(mustCompileBridgeGetter())
		if err != nil {
			return err
		}
		w.bridgeVal = bv
		return nil
	})
	if loadErr != nil {
		w.close()
		return nil, formatJSError(loadErr)
	}
	rt.ClearInterrupt()
	rt.ReleaseCallData()
	return w, nil
}

var (
	bridgeGetterOnce   sync.Once
	bridgeGetterScript *moejs.Script
)

func mustCompileBridgeGetter() *moejs.Script {
	bridgeGetterOnce.Do(func() {
		var err error
		bridgeGetterScript, err = moejs.CompileScript("bridge_getter.js", `__veneraBridge`)
		if err != nil {
			panic(err)
		}
	})
	return bridgeGetterScript
}

func (s *VeneraSource) handleSendMessage(w *veneraWorker, r *moejs.Realm, args []moejs.Value) (moejs.Value, error) {
	if len(args) == 0 {
		return moejs.Undefined(), errors.New("sendMessage: missing message object")
	}
	raw, err := w.rt.ToGoWith(args[0], comicDecodeOpts)
	if err != nil {
		return moejs.Undefined(), err
	}
	msg, ok := raw.(map[string]any)
	if !ok {
		return moejs.Undefined(), errors.New("sendMessage: argument must be an object")
	}
	method, _ := msg["method"].(string)

	switch method {
	case "html":
		res, herr := w.html.handleMessage(msg)
		if herr != nil {
			return moejs.Undefined(), herr
		}
		return r.FromGo(res)

	case "convert":
		res, cerr := handleConvertMessage(msg)
		if cerr != nil {
			return moejs.Undefined(), cerr
		}
		return r.FromGo(res)

	case "http", "http_bytes":
		httpMethod, _ := msg["http_method"].(string)
		rawURL, _ := msg["url"].(string)
		headers := extractStringMap(msg["headers"])
		data := msg["data"]
		wantBytes := method == "http_bytes"

		ctx := w.callCtx
		if ctx == nil {
			ctx = context.Background()
		}
		maxSize := int64(defaultMaxTextBodyBytes)
		if wantBytes {
			maxSize = defaultMaxImageBodyBytes
		}
		p, settle := w.loop.NewPromise()
		go func() {
			resp, rerr := s.net.doRequest(ctx, httpMethod, rawURL, headers, data, maxSize)
			settle(func(rt *moejs.Runtime) (moejs.Value, error) {
				if rerr != nil {
					return moejs.Undefined(), rerr
				}
				if wantBytes {
					return rt.FromGo(map[string]any{
						"status":  resp.Status,
						"headers": resp.Headers,
						"bytes":   resp.Body,
					})
				}
				return rt.FromGo(map[string]any{
					"status":  resp.Status,
					"headers": resp.Headers,
					"body":    string(resp.Body),
				})
			})
		}()
		return p, nil

	case "cookie":
		fn, _ := msg["function"].(string)
		rawURL, _ := msg["url"].(string)
		switch fn {
		case "set":
			var items []CookieItem
			if arr, ok := msg["cookies"].([]any); ok {
				for _, elem := range arr {
					if cm, ok := elem.(map[string]any); ok {
						items = append(items, CookieItem{
							Name:   stringifyAny(cm["name"]),
							Value:  stringifyAny(cm["value"]),
							Domain: stringifyAny(cm["domain"]),
							Path:   stringifyAny(cm["path"]),
						})
					}
				}
			}
			if err := s.net.cookies.SetCookies(rawURL, items); err != nil {
				return moejs.Undefined(), err
			}
			return moejs.Undefined(), nil
		case "get":
			got := s.net.cookies.GetCookies(rawURL)
			out := make([]map[string]any, 0, len(got))
			for _, ck := range got {
				out = append(out, map[string]any{
					"name":   ck.Name,
					"value":  ck.Value,
					"domain": ck.Domain,
					"path":   ck.Path,
				})
			}
			return r.FromGo(out)
		case "delete":
			if err := s.net.cookies.DeleteCookies(rawURL); err != nil {
				return moejs.Undefined(), err
			}
			return moejs.Undefined(), nil
		default:
			return moejs.Undefined(), fmt.Errorf("cookie: unknown function %q", fn)
		}

	case "load_setting":
		key, _ := msg["key"].(string)
		s.storeMu.Lock()
		val, ok := s.settings[key]
		s.storeMu.Unlock()
		if !ok {
			return moejs.Undefined(), nil
		}
		return r.FromGo(val)

	case "save_setting":
		key, _ := msg["key"].(string)
		if key != "" {
			s.storeMu.Lock()
			if msg["value"] == nil {
				delete(s.settings, key)
			} else {
				s.settings[key] = msg["value"]
			}
			s.saveSettingsLocked()
			s.storeMu.Unlock()
		}
		return moejs.Undefined(), nil

	case "load_data":
		key, _ := msg["key"].(string)
		s.storeMu.Lock()
		val, ok := s.kvData[key]
		s.storeMu.Unlock()
		if !ok {
			return moejs.Undefined(), nil
		}
		return r.FromGo(val)

	case "save_data":
		key, _ := msg["key"].(string)
		if key != "" {
			s.storeMu.Lock()
			s.kvData[key] = msg["data"]
			s.saveDataLocked()
			s.storeMu.Unlock()
		}
		return moejs.Undefined(), nil

	case "delete_data":
		key, _ := msg["key"].(string)
		if key != "" {
			s.storeMu.Lock()
			delete(s.kvData, key)
			s.saveDataLocked()
			s.storeMu.Unlock()
		}
		return moejs.Undefined(), nil

	case "is_logged":
		return r.FromGo(s.isSignedIn())

	case "uuid":
		return moejs.String(generateUUIDv4()), nil

	case "ui":
		action, _ := msg["action"].(string)
		broker := s.prompts.Load()
		meta := s.Meta()
		switch action {
		case "message":
			if broker != nil {
				broker.PushNotice(meta.Key, "", stringifyAny(msg["message"]))
			}
			return moejs.Undefined(), nil
		case "dialog":
			if broker != nil {
				broker.PushNotice(meta.Key, stringifyAny(msg["title"]), stringifyAny(msg["message"]))
			}
			return moejs.Undefined(), nil
		case "input", "select":
			if broker == nil {
				return r.FromGo(map[string]any{"cancelled": true})
			}
			ctx := w.callCtx
			if ctx == nil {
				ctx = context.Background()
			}
			req := PromptRequest{
				SourceKey:  meta.Key,
				SourceName: meta.Name,
				Kind:       action,
				Title:      stringifyAny(msg["title"]),
				Message:    stringifyAny(msg["message"]),
			}
			if action == "input" {
				req.ImageDataURL = buildPromptImageDataURL(stringifyAny(msg["imageBase64"]))
			} else {
				if rawOpts, ok := msg["options"].([]any); ok {
					opts := make([]string, 0, len(rawOpts))
					for _, o := range rawOpts {
						opts = append(opts, stringifyAny(o))
					}
					req.Options = opts
				}
				req.InitialIndex = asInt(msg["initialIndex"])
			}
			p, settle := w.loop.NewPromise()
			go func() {
				reply, aerr := broker.Ask(ctx, req)
				settle(func(rt *moejs.Runtime) (moejs.Value, error) {
					if aerr != nil {
						return moejs.Undefined(), aerr
					}
					if action == "input" {
						return rt.FromGo(map[string]any{
							"cancelled": reply.Cancelled,
							"value":     reply.Value,
						})
					}
					return rt.FromGo(map[string]any{
						"cancelled": reply.Cancelled,
						"index":     reply.Index,
					})
				})
			}()
			return p, nil
		default:
			return moejs.Undefined(), fmt.Errorf("ui: unknown action %q", action)
		}

	case "log":
		// Headless runtime accepts logs silently.
		return moejs.Undefined(), nil

	default:
		return moejs.Undefined(), fmt.Errorf("sendMessage: unknown method %q", method)
	}
}

func (s *VeneraSource) callBridgeInto(ctx context.Context, method string, args []any, out any) error {
	w, err := s.acquireWorker()
	if err != nil {
		return err
	}
	err = s.callBridgeIntoOnWorker(ctx, w, method, args, out)
	s.releaseWorker(w, isPoisonErr(err))
	return err
}

func (s *VeneraSource) callBridgeIntoOnWorker(ctx context.Context, w *veneraWorker, method string, args []any, out any) error {
	val, err := s.callBridgeOnWorker(ctx, w, method, args)
	if err != nil {
		return err
	}
	if out == nil || val == nil {
		return nil
	}
	b, err := json.Marshal(val)
	if err != nil {
		return fmt.Errorf("comic: marshal bridge result for %s: %w", method, err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("comic: unmarshal bridge result for %s: %w", method, err)
	}
	return nil
}

func (s *VeneraSource) callBridgeOnWorker(ctx context.Context, w *veneraWorker, method string, args []any) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	callCtx, cancel := context.WithCancelCause(ctx)
	w.callCtx = callCtx
	defer func() {
		w.callCtx = nil
		if w.html != nil {
			w.html.reset()
		}
	}()

	interruptDone := make(chan struct{})
	stopInterrupt := context.AfterFunc(callCtx, func() {
		defer close(interruptDone)
		cause := context.Cause(callCtx)
		if cause == nil {
			cause = callCtx.Err()
		}
		w.loop.Interrupt(cause)
	})

	var (
		retVal moejs.Value
		hasRet bool
	)
	removeRoots := w.rt.AddLiveRoots(func(add func(moejs.Value)) {
		if hasRet {
			add(retVal)
		}
	})

	runErr := w.loop.Run(func(rt *moejs.Runtime) error {
		fn, err := rt.Get(w.bridgeVal, method)
		if err != nil {
			return err
		}
		jsArgs := make([]moejs.Value, len(args))
		for i, a := range args {
			v, ferr := rt.FromGo(a)
			if ferr != nil {
				return ferr
			}
			jsArgs[i] = v
		}
		v, cerr := rt.CallFunction(fn, w.bridgeVal, jsArgs...)
		if cerr != nil {
			return cerr
		}
		retVal = v
		hasRet = true
		return nil
	})

	removeRoots()
	if !stopInterrupt() {
		<-interruptDone
	}
	cancel(nil)

	if runErr != nil {
		hasRet = false
		retVal = moejs.Undefined()
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		return nil, formatJSError(runErr)
	}

	finalVal := retVal
	if state, pres, isPromise := moejs.PromiseResult(retVal); isPromise {
		switch state {
		case moejs.PromiseFulfilled:
			finalVal = pres
		case moejs.PromiseRejected:
			_, rerr := w.rt.CallFunction(w.rethrowFn, moejs.Undefined(), pres)
			if rerr == nil {
				rerr = errors.New("comic: promise rejected")
			}
			hasRet = false
			retVal = moejs.Undefined()
			if ctx.Err() != nil {
				return nil, context.Cause(ctx)
			}
			return nil, formatJSError(rerr)
		default:
			hasRet = false
			retVal = moejs.Undefined()
			if ctx.Err() != nil {
				return nil, context.Cause(ctx)
			}
			return nil, errors.New("comic: async hook returned unsettled promise")
		}
	}

	var goOut any
	var decodeErr error
	if !finalVal.IsNullish() {
		goOut, decodeErr = w.rt.ToGoWith(finalVal, comicDecodeOpts)
	}
	hasRet = false
	retVal = moejs.Undefined()
	if decodeErr != nil {
		return nil, formatJSError(decodeErr)
	}
	return goOut, nil
}

// Explore loads an explore tab from the source.
func (s *VeneraSource) Explore(ctx context.Context, tabIdx, page int, cursor string) (ExplorePage, error) {
	if page <= 0 {
		page = 1
	}
	var res ExplorePage
	if err := s.callBridgeInto(ctx, "explore", []any{tabIdx, page, cursor}, &res); err != nil {
		return ExplorePage{}, err
	}
	key := s.Meta().Key
	for i := range res.Items {
		res.Items[i].SourceKey = key
	}
	for i := range res.Shelves {
		for j := range res.Shelves[i].Items {
			res.Shelves[i].Items[j].SourceKey = key
		}
	}
	return res, nil
}

// Categories returns the source's category sections and filter options.
func (s *VeneraSource) Categories(ctx context.Context) (CategoryPage, error) {
	var res CategoryPage
	if err := s.callBridgeInto(ctx, "categories", nil, &res); err != nil {
		return CategoryPage{}, err
	}
	return res, nil
}

// CategoryComics lists comics matching a category and filter options.
func (s *VeneraSource) CategoryComics(ctx context.Context, category, param string, options []string, page int) (SearchPage, error) {
	if page <= 0 {
		page = 1
	}
	if options == nil {
		options = []string{}
	}
	var res SearchPage
	if err := s.callBridgeInto(ctx, "categoryComics", []any{category, param, options, page}, &res); err != nil {
		return SearchPage{}, err
	}
	key := s.Meta().Key
	for i := range res.Items {
		res.Items[i].SourceKey = key
	}
	return res, nil
}

// Search searches this source for comics matching keyword.
func (s *VeneraSource) Search(ctx context.Context, keyword string, options []string, page int, cursor string) (SearchPage, error) {
	if page <= 0 {
		page = 1
	}
	if options == nil {
		options = []string{}
	}
	var res SearchPage
	if err := s.callBridgeInto(ctx, "search", []any{keyword, options, page, cursor}, &res); err != nil {
		return SearchPage{}, err
	}
	key := s.Meta().Key
	for i := range res.Items {
		res.Items[i].SourceKey = key
	}
	return res, nil
}

// LoadInfo loads full comic details and normalizes all chapter groups and indices.
func (s *VeneraSource) LoadInfo(ctx context.Context, comicID string) (ComicDetail, error) {
	var res ComicDetail
	if err := s.callBridgeInto(ctx, "loadInfo", []any{comicID}, &res); err != nil {
		return ComicDetail{}, err
	}
	key := s.Meta().Key
	res.SourceKey = key
	if res.ID == "" {
		res.ID = comicID
	}
	for i := range res.Recommend {
		res.Recommend[i].SourceKey = key
	}
	idx := 0
	for gi := range res.Chapters {
		groupTitle := res.Chapters[gi].Title
		for ci := range res.Chapters[gi].Chapters {
			res.Chapters[gi].Chapters[ci].Group = groupTitle
			res.Chapters[gi].Chapters[ci].Index = idx
			idx++
		}
	}
	return res, nil
}

// LoadEp returns the ordered list of page image keys for a chapter.
func (s *VeneraSource) LoadEp(ctx context.Context, comicID, epID string) ([]ComicPage, error) {
	var raw struct {
		Images []string `json:"images"`
	}
	if err := s.callBridgeInto(ctx, "loadEp", []any{comicID, epID}, &raw); err != nil {
		return nil, err
	}
	pages := make([]ComicPage, len(raw.Images))
	for i, imgKey := range raw.Images {
		p := ComicPage{
			Index:    i,
			ImageKey: imgKey,
		}
		if strings.HasPrefix(imgKey, "http://") || strings.HasPrefix(imgKey, "https://") {
			p.URL = imgKey
		}
		pages[i] = p
	}
	return pages, nil
}

// Login authenticates with account credentials and marks the source signed in.
func (s *VeneraSource) Login(ctx context.Context, account, password string) error {
	if err := s.callBridgeInto(ctx, "login", []any{account, password}, nil); err != nil {
		return err
	}
	s.storeMu.Lock()
	s.kvData["__signed_in"] = true
	s.saveDataLocked()
	s.storeMu.Unlock()
	return nil
}

// ImportWebCookies imports raw cookies, multi-line Cookie headers, or a
// Copy-as-cURL snippet into the source's CookieJar (seeding both target host
// and registrable root domain for CDN subdomains), optionally persists a
// matching browser User-Agent, and refreshes SignedIn when the source defines
// an account validator. Sources without an account block still succeed so
// Cloudflare cf_clearance bypasses work universally.
func (s *VeneraSource) ImportWebCookies(ctx context.Context, pageURL, rawCookieOrCurl, userAgent string) error {
	items, extractedUA, extractedURL, err := parseCookieOrCurlInput(rawCookieOrCurl)
	if err != nil {
		return err
	}
	effectiveUA := firstNonEmpty(userAgent, extractedUA)
	if effectiveUA != "" {
		s.SetWebUserAgent(effectiveUA)
	}
	meta := s.Meta()
	targetURL := firstNonEmpty(pageURL, extractedURL, meta.SiteURL, meta.WebLoginURL, meta.URL)
	if err := s.net.cookies.ImportItemsWithRootDomain(targetURL, items); err != nil {
		return err
	}
	if !meta.HasAccount {
		return nil
	}

	vals := make([]string, 0, len(items))
	cookieMap := make(map[string]string, len(items))
	for _, it := range items {
		vals = append(vals, it.Value)
		cookieMap[it.Name] = it.Value
	}
	var checkRes struct {
		Checked bool   `json:"checked"`
		Valid   bool   `json:"valid"`
		Kind    string `json:"kind"`
	}
	if err := s.callBridgeInto(ctx, "checkWebCookies", []any{targetURL, vals, cookieMap}, &checkRes); err != nil {
		s.storeMu.Lock()
		s.kvData["__signed_in"] = false
		s.saveDataLocked()
		s.storeMu.Unlock()
		return nil
	}
	if checkRes.Checked {
		s.storeMu.Lock()
		s.kvData["__signed_in"] = checkRes.Valid
		s.saveDataLocked()
		s.storeMu.Unlock()
	}
	return nil
}

// ImportCookies imports raw cookies or cURL input by delegating to ImportWebCookies.
func (s *VeneraSource) ImportCookies(ctx context.Context, rawCookies string) error {
	return s.ImportWebCookies(ctx, "", rawCookies, "")
}

func buildPromptImageDataURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "data:image/") {
		return raw
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		b, err = base64.RawStdEncoding.DecodeString(raw)
		if err != nil {
			return ""
		}
	}
	if len(b) == 0 {
		return ""
	}
	mime := detectImageContentType(b, "image/png")
	if !strings.HasPrefix(mime, "image/") {
		mime = "image/png"
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
}

func deriveSiteURL(webLoginURL string, candidates []string, rawScript string) string {
	if u := normalizeWebLoginSiteURL(webLoginURL); u != "" {
		return u
	}
	for _, cand := range candidates {
		if u := normalizeBusinessOriginURL(cand); u != "" {
			return u
		}
	}
	stripped := stripJSComments(rawScript)
	for _, match := range reScriptHTTPSURL.FindAllString(stripped, -1) {
		if u := normalizeBusinessOriginURL(match); u != "" {
			return u
		}
	}
	for _, match := range reScriptHTTPURL.FindAllString(stripped, -1) {
		if u := normalizeBusinessOriginURL(match); u != "" {
			return u
		}
	}
	return ""
}

func normalizeWebLoginSiteURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme != "http" && scheme != "https") || strings.TrimSpace(u.Hostname()) == "" {
		return ""
	}
	return raw
}

func normalizeBusinessOriginURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n${}<>") {
		return ""
	}
	if strings.HasPrefix(s, "//") {
		s = "https:" + s
	} else if !strings.Contains(s, "://") {
		if !strings.Contains(s, ".") || strings.HasPrefix(s, "/") || strings.HasPrefix(s, ".") {
			return ""
		}
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u == nil {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" || strings.ContainsAny(host, "${}") {
		return ""
	}
	if isScriptHostingDomain(host) {
		return ""
	}
	lowerPath := strings.ToLower(strings.TrimSpace(u.Path))
	if strings.HasSuffix(lowerPath, ".js") || strings.HasSuffix(lowerPath, ".mjs") || strings.HasSuffix(lowerPath, ".json") {
		return ""
	}
	return scheme + "://" + u.Host
}

func isScriptHostingDomain(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	blocked := []string{
		"github.com",
		"githubusercontent.com",
		"jsdelivr.net",
		"gitee.com",
		"gitlab.com",
		"ghproxy.com",
		"ghproxy.net",
		"gitmirror.com",
		"w3.org",
		"mozilla.org",
		"schema.org",
		"creativecommons.org",
		"opensource.org",
		"apache.org",
		"spdx.org",
	}
	for _, dom := range blocked {
		if h == dom || strings.HasSuffix(h, "."+dom) {
			return true
		}
	}
	return false
}

// RunSettingCallback executes a Venera settings[key].callback() button action
// (such as domain speed tests or API refresh actions in copy_manga/jm/happy).
func (s *VeneraSource) RunSettingCallback(ctx context.Context, settingKey string) error {
	settingKey = strings.TrimSpace(settingKey)
	if settingKey == "" {
		return errors.New("comic: empty setting key")
	}
	return s.callBridgeInto(ctx, "runSettingCallback", []any{settingKey}, nil)
}

// Logout invokes account.logout, clears stored cookies, and clears signed-in state.
func (s *VeneraSource) Logout(ctx context.Context) error {
	err := s.callBridgeInto(ctx, "logout", nil, nil)
	_ = s.net.cookies.Clear()
	s.storeMu.Lock()
	delete(s.kvData, "__signed_in")
	s.saveDataLocked()
	s.storeMu.Unlock()
	return err
}

func isPoisonErr(err error) bool {
	if err == nil {
		return false
	}
	var ie *moejs.InterruptedError
	var internalErr *moejs.InternalError
	return errors.As(err, &ie) || errors.As(err, &internalErr) || errors.Is(err, moejs.ErrMemoryLimit)
}

func formatJSError(err error) error {
	if err == nil {
		return nil
	}
	var exc *moejs.Exception
	if errors.As(err, &exc) {
		if unwrapped := exc.Unwrap(); unwrapped != nil {
			return unwrapped
		}
		if msg := strings.TrimSpace(exc.Message()); msg != "" {
			return errors.New(msg)
		}
	}
	return err
}

func extractStringMap(v any) map[string]string {
	out := make(map[string]string)
	m, ok := v.(map[string]any)
	if !ok {
		return out
	}
	for k, val := range m {
		if val != nil {
			out[k] = stringifyAny(val)
		}
	}
	return out
}

func cloneAnyMap(src map[string]any) map[string]any {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func generateUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
