package plugin

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/MoeForge/moejs/webapi"
	"github.com/andybalholm/brotli"
	"golang.org/x/net/http/httpproxy"

	"douyin/internal/netproxy"
)

var ignoredCookieAttrs = map[string]bool{
	"path":     true,
	"domain":   true,
	"expires":  true,
	"max-age":  true,
	"samesite": true,
	"httponly": true,
	"secure":   true,
	"priority": true,
}

type persistedCookie struct {
	Name       string    `json:"name"`
	Value      string    `json:"value"`
	Domain     string    `json:"domain,omitempty"`
	HostOnly   bool      `json:"host_only,omitempty"`
	Path       string    `json:"path,omitempty"`
	Expires    time.Time `json:"expires,omitempty"`
	HttpOnly   bool      `json:"http_only,omitempty"`
	Secure     bool      `json:"secure,omitempty"`
	FromImport bool      `json:"from_import,omitempty"`
}

type persistedSessionFile struct {
	// Legacy dongpian-session.json fields kept backward-compatible:
	Cookie          string            `json:"cookie,omitempty"`
	AnonymousID     string            `json:"anonymous_id,omitempty"`
	IsAuthenticated bool              `json:"is_authenticated,omitempty"`
	UserID          string            `json:"user_id,omitempty"`
	Nickname        string            `json:"nickname,omitempty"`
	Cookies         []persistedCookie `json:"cookies,omitempty"`
}

// sessionStore lazily manages session cookies in <ProfileDir>/<id>-session.json
// (or in memory when profileDir == ""), performing zero disk I/O until first use.
type sessionStore struct {
	mu          sync.Mutex
	pluginID    string
	fileName    string
	profileDir  string
	loaded      bool
	data        persistedSessionFile
	onAuthState func(isAuth bool)
}

func newSessionStore(m Manifest, profileDir string, onAuthState func(bool)) *sessionStore {
	return &sessionStore{
		pluginID:    strings.TrimSpace(m.ID),
		fileName:    m.SessionFileName(),
		profileDir:  strings.TrimSpace(profileDir),
		onAuthState: onAuthState,
	}
}

func (s *sessionStore) reconfigure(profileDir string) {
	newDir := strings.TrimSpace(profileDir)
	s.mu.Lock()
	if newDir != s.profileDir {
		s.profileDir = newDir
		s.loaded = false
		s.data = persistedSessionFile{}
	}
	s.mu.Unlock()
}

func (s *sessionStore) ensureLoadedLocked(defaultHost string) {
	if s.loaded {
		return
	}
	s.loaded = true
	if s.profileDir == "" || s.fileName == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.profileDir, s.fileName))
	if err != nil {
		return
	}
	var disk persistedSessionFile
	if json.Unmarshal(raw, &disk) != nil {
		return
	}
	disk.Cookie = strings.TrimSpace(disk.Cookie)
	if len(disk.Cookies) == 0 && disk.Cookie != "" {
		if strings.Contains(disk.Cookie, "=") {
			for _, ck := range parseRawCookiePairs(disk.Cookie, defaultHost, disk.IsAuthenticated) {
				disk.Cookies = append(disk.Cookies, ck)
			}
		} else if s.pluginID == "dongpian" {
			disk.Cookies = append(disk.Cookies, persistedCookie{
				Name:       "ai_movie_session",
				Value:      disk.Cookie,
				Domain:     defaultHost,
				Path:       "/",
				FromImport: disk.IsAuthenticated,
			})
		}
	}
	s.data = disk
	if s.onAuthState != nil {
		s.onAuthState(s.data.IsAuthenticated)
	}
}

func (s *sessionStore) saveLocked() error {
	if s.profileDir == "" || s.fileName == "" {
		return nil
	}
	path := filepath.Join(s.profileDir, s.fileName)
	if len(s.data.Cookies) == 0 && s.data.Cookie == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	// Keep legacy `cookie` field populated for dongpian profile compatibility.
	if s.pluginID == "dongpian" {
		s.data.Cookie = ""
		for _, ck := range s.data.Cookies {
			if ck.Name == "ai_movie_session" {
				s.data.Cookie = ck.Value
				break
			}
		}
	}
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic0600(path, raw)
}

func (s *sessionStore) isAuthenticated(defaultHost string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked(defaultHost)
	return s.data.IsAuthenticated
}

func (s *sessionStore) cookieHeader(u *url.URL, defaultHost string) string {
	if u == nil {
		return ""
	}
	now := time.Now()
	s.mu.Lock()
	s.ensureLoadedLocked(defaultHost)
	var parts []string
	seen := make(map[string]int, len(s.data.Cookies))
	for _, ck := range s.data.Cookies {
		if !ck.Expires.IsZero() && !now.Before(ck.Expires) {
			continue
		}
		if ck.Secure && !strings.EqualFold(u.Scheme, "https") && !isLoopbackHost(u.Hostname()) {
			continue
		}
		if !cookieDomainMatches(ck, u.Hostname(), defaultHost) {
			continue
		}
		if !cookiePathMatches(ck.Path, u.Path) {
			continue
		}
		pair := ck.Name + "=" + ck.Value
		if idx, ok := seen[ck.Name]; ok {
			parts[idx] = pair
		} else {
			seen[ck.Name] = len(parts)
			parts = append(parts, pair)
		}
	}
	s.mu.Unlock()
	return strings.Join(parts, "; ")
}

func (s *sessionStore) captureResponse(resp *http.Response, defaultHost string) {
	if resp == nil {
		return
	}
	setCookies := resp.Cookies()
	if len(setCookies) == 0 {
		return
	}
	reqHost := defaultHost
	reqPath := "/"
	if resp.Request != nil && resp.Request.URL != nil {
		if h := strings.ToLower(resp.Request.URL.Hostname()); h != "" {
			reqHost = h
		}
		if p := resp.Request.URL.Path; p != "" {
			reqPath = p
		}
	}
	now := time.Now()

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked(defaultHost)
	changed := false

	for _, sc := range setCookies {
		name := strings.TrimSpace(sc.Name)
		if name == "" {
			continue
		}
		domain := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(sc.Domain), "."))
		hostOnly := domain == ""
		if domain == "" {
			domain = reqHost
		}
		cpath := strings.TrimSpace(sc.Path)
		if cpath == "" {
			cpath = defaultCookiePath(reqPath)
		}
		val := strings.TrimSpace(sc.Value)
		expired := sc.MaxAge < 0 || (!sc.Expires.IsZero() && !now.Before(sc.Expires)) || val == ""
		var exp time.Time
		if sc.MaxAge > 0 {
			exp = now.Add(time.Duration(sc.MaxAge) * time.Second)
		} else if !sc.Expires.IsZero() {
			exp = sc.Expires
		}

		if expired {
			idx := slices.IndexFunc(s.data.Cookies, func(c persistedCookie) bool {
				return c.Name == name && c.Domain == domain && c.Path == cpath
			})
			if idx >= 0 {
				s.data.Cookies = slices.Delete(s.data.Cookies, idx, idx+1)
				changed = true
			}
			continue
		}
		if !hostOnly {
			before := len(s.data.Cookies)
			s.data.Cookies = slices.DeleteFunc(s.data.Cookies, func(c persistedCookie) bool {
				return c.Name == name && c.Domain != domain && strings.HasSuffix(c.Domain, "."+domain)
			})
			if len(s.data.Cookies) != before {
				changed = true
			}
		}
		idx := slices.IndexFunc(s.data.Cookies, func(c persistedCookie) bool {
			return c.Name == name && c.Domain == domain && c.Path == cpath
		})
		next := persistedCookie{
			Name:     name,
			Value:    val,
			Domain:   domain,
			HostOnly: hostOnly,
			Path:     cpath,
			Expires:  exp,
			HttpOnly: sc.HttpOnly,
			Secure:   sc.Secure,
		}
		if idx >= 0 {
			if s.data.Cookies[idx].Value != next.Value || !s.data.Cookies[idx].Expires.Equal(next.Expires) {
				next.FromImport = s.data.Cookies[idx].FromImport
				s.data.Cookies[idx] = next
				changed = true
			}
		} else {
			s.data.Cookies = append(s.data.Cookies, next)
			changed = true
		}
	}
	if changed {
		_ = s.saveLocked()
	}
}

func (s *sessionStore) importCookie(rawCookie string, targetHost string, defaultHost string) error {
	raw := strings.TrimSpace(rawCookie)
	if strings.HasPrefix(strings.ToLower(raw), "cookie:") {
		raw = strings.TrimSpace(raw[len("cookie:"):])
	}
	if raw == "" || strings.ContainsAny(raw, "\r\n") {
		return errors.New("plugin: invalid cookie value")
	}
	host := strings.ToLower(strings.TrimSpace(targetHost))
	if host == "" {
		host = defaultHost
	}
	parsed := parseRawCookiePairs(raw, host, true)
	if len(parsed) == 0 {
		return errors.New("plugin: cookie contains no valid key=value pairs")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureLoadedLocked(defaultHost)
	for _, ck := range parsed {
		// Remove existing cookies with the same name on this host regardless of narrower path (e.g. /v1 guest cookie),
		// and any parent-domain one the host would also receive: a Set-Cookie on .example.com must not ride along
		// with, or shadow, the value imported for api.example.com.
		s.data.Cookies = slices.DeleteFunc(s.data.Cookies, func(existing persistedCookie) bool {
			return existing.Name == ck.Name && (existing.Domain == "" || existing.Domain == host || existing.Domain == defaultHost ||
				!existing.HostOnly && strings.HasSuffix(host, "."+existing.Domain))
		})
		s.data.Cookies = append(s.data.Cookies, ck)
	}
	s.data.IsAuthenticated = true
	s.data.UserID = ""
	s.data.Nickname = ""
	if s.onAuthState != nil {
		s.onAuthState(true)
	}
	return s.saveLocked()
}

func (s *sessionStore) clear() error {
	s.mu.Lock()
	dir := s.profileDir
	file := s.fileName
	s.data = persistedSessionFile{}
	s.loaded = true
	onAuth := s.onAuthState
	s.mu.Unlock()

	if onAuth != nil {
		onAuth(false)
	}
	if dir != "" && file != "" {
		if err := os.Remove(filepath.Join(dir, file)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func parseRawCookiePairs(raw string, domain string, fromImport bool) []persistedCookie {
	var out []persistedCookie
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if k == "" || v == "" || ignoredCookieAttrs[strings.ToLower(k)] {
			continue
		}
		out = append(out, persistedCookie{
			Name:       k,
			Value:      v,
			Domain:     domain,
			Path:       "/",
			FromImport: fromImport,
		})
	}
	return out
}

func cookieDomainMatches(ck persistedCookie, reqHost, defaultHost string) bool {
	reqHost = strings.ToLower(strings.TrimSpace(reqHost))
	dom := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ck.Domain), "."))
	if dom == "" {
		return defaultHost == "" || reqHost == defaultHost
	}
	if reqHost == dom {
		return true
	}
	if !ck.HostOnly && strings.HasSuffix(reqHost, "."+dom) {
		return true
	}
	if ck.FromImport && reqHost == defaultHost && !strings.HasSuffix(dom, ".internal") {
		return true
	}
	return false
}

func cookiePathMatches(cookiePath, reqPath string) bool {
	if cookiePath == "" || cookiePath == "/" {
		return true
	}
	if reqPath == "" {
		reqPath = "/"
	}
	if reqPath == cookiePath {
		return true
	}
	if strings.HasPrefix(reqPath, cookiePath) {
		if strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/' {
			return true
		}
	}
	return false
}

func defaultCookiePath(reqPath string) string {
	if reqPath == "" || reqPath[0] != '/' {
		return "/"
	}
	idx := strings.LastIndexByte(reqPath, '/')
	if idx <= 0 {
		return "/"
	}
	return reqPath[:idx]
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return ip.Unmap().IsLoopback()
	}
	return false
}

type brotliReadCloser struct {
	br   *brotli.Reader
	body io.Closer
}

func (b *brotliReadCloser) Read(p []byte) (int, error) {
	return b.br.Read(p)
}

func (b *brotliReadCloser) Close() error {
	return b.body.Close()
}

const (
	defaultDeadProxyTTL    = 10 * time.Second
	maxReplayableBodyBytes = 2 << 20
)

// routeKey carries the *url.URL proxy a request must take, nil for none.
type routeKey struct{}

func withRoute(req *http.Request, px *url.URL) *http.Request {
	return req.WithContext(context.WithValue(req.Context(), routeKey{}, px))
}

func withBypassProxy(req *http.Request) *http.Request { return withRoute(req, nil) }

type pluginNetHost struct {
	webLogin     bool
	manifest     Manifest
	sessions     *sessionStore
	origins      *originStore
	tr           *http.Transport
	h1           *http.Transport // offers only http/1.1 in ALPN
	h1Hosts      sync.Map        // host -> struct{}: spoke HTTP/2 without announcing it
	client       *http.Client
	mediaClient  *http.Client
	deadProxyTTL time.Duration

	mu          sync.RWMutex
	web         *webBinding
	cfg         RuntimeConfig
	baseURL     string
	baseHost    string
	baseOrigin  string
	proxyURL    *url.URL
	allowFn     func(*http.Request) error
	lookupNetIP func(ctx context.Context, network, host string) ([]netip.Addr, error)
	deadProxies map[string]time.Time // proxy URL -> when to try it again
}

func newPluginNetHost(m Manifest, cfg RuntimeConfig, onAuthState func(bool)) (*pluginNetHost, error) {
	h := &pluginNetHost{
		webLogin:     m.HasCapability(CapWebLogin),
		manifest:     m,
		sessions:     newSessionStore(m, cfg.ProfileDir, onAuthState),
		origins:      newOriginStore(m.ID, cfg.ProfileDir),
		deadProxyTTL: defaultDeadProxyTTL,
	}
	if err := h.applyConfig(cfg); err != nil {
		return nil, err
	}
	h.tr = h.newTransport(false)
	h.h1 = h.newTransport(true)
	h.client = &http.Client{
		Transport:     &pluginRoundTripper{host: h},
		CheckRedirect: h.checkRedirect,
		Timeout:       2 * time.Minute,
	}
	h.mediaClient = &http.Client{
		Transport:     pluginMediaRoundTripper{host: h},
		CheckRedirect: h.checkMediaRedirect,
	}
	return h, nil
}

func (h *pluginNetHost) newTransport(forceH1 bool) *http.Transport {
	tr := netproxy.NewTransport(h.proxyFor)
	if h.manifest.Network.AllowConfiguredOrigins {
		tr.DialContext = h.safeDialContext
	}
	if forceH1 {
		tr.Protocols = new(http.Protocols)
		tr.Protocols.SetHTTP1(true)
		tr.TLSClientConfig = &tls.Config{NextProtos: []string{"http/1.1"}}
	}
	return tr
}

func (h *pluginNetHost) applyConfig(cfg RuntimeConfig) error {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(h.manifest.Network.BaseURL), "/")
	}
	var baseHost string
	if base != "" {
		if u, err := url.Parse(base); err == nil {
			baseHost = strings.ToLower(u.Hostname())
		}
	}

	var parsedProxy *url.URL
	if !cfg.Direct && strings.TrimSpace(cfg.ProxyURL) != "" {
		u, err := netproxy.Parse(cfg.ProxyURL)
		if err != nil {
			return err
		}
		parsedProxy = u
	}

	var allowFn func(*http.Request) error
	var baseOrigin string
	if h.manifest.Network.AllowConfiguredOrigins {
		allowed := make([]string, 0, len(h.manifest.Network.AllowedHosts))
		for _, ah := range h.manifest.Network.AllowedHosts {
			if t := strings.TrimSpace(ah); t != "" {
				allowed = append(allowed, t)
			}
		}
		if len(allowed) > 0 {
			allowFn = webapi.AllowHosts(allowed...)
		}
		if base != "" {
			if bo, err := normalizeOrigin(base); err == nil {
				baseOrigin = bo
			}
		}
	} else {
		allowed := make([]string, 0, len(h.manifest.Network.AllowedHosts)+1)
		for _, ah := range h.manifest.Network.AllowedHosts {
			if t := strings.TrimSpace(ah); t != "" {
				allowed = append(allowed, t)
			}
		}
		if baseHost != "" && !slices.ContainsFunc(allowed, func(s string) bool {
			return strings.EqualFold(s, baseHost) || s == "*"
		}) {
			allowed = append(allowed, baseHost)
		}
		allowFn = webapi.AllowHosts(allowed...)
	}

	h.sessions.reconfigure(cfg.ProfileDir)
	h.origins.reconfigure(cfg.ProfileDir)

	h.mu.Lock()
	if h.cfg.ProfileDir != cfg.ProfileDir || h.baseURL != base {
		h.detachWebLocked()
	}
	h.cfg = cfg
	h.cfg.BaseURL = base
	h.baseURL = base
	h.baseHost = baseHost
	h.baseOrigin = baseOrigin
	h.proxyURL = parsedProxy
	h.allowFn = allowFn
	h.deadProxies = nil
	h.mu.Unlock()

	h.closeIdleConnections()
	return nil
}

// networkChanged forgets what the previous network left behind: connections
// that no longer lead anywhere, and proxies that did not answer on it.
func (h *pluginNetHost) networkChanged() {
	h.mu.Lock()
	h.deadProxies = nil
	h.mu.Unlock()
	h.closeIdleConnections()
}

func (h *pluginNetHost) closeIdleConnections() {
	if h.tr != nil {
		h.tr.CloseIdleConnections()
	}
	if h.h1 != nil {
		h.h1.CloseIdleConnections()
	}
}

func (h *pluginNetHost) close() {
	h.mu.Lock()
	h.detachWebLocked()
	h.mu.Unlock()
	h.closeIdleConnections()
}

func (h *pluginNetHost) allowsDirectFallback() bool {
	policy := strings.ToLower(strings.TrimSpace(h.manifest.Network.ProxyPolicy))
	return policy == "system" || policy == ""
}

func (h *pluginNetHost) isProxyDead(px *url.URL) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return time.Now().Before(h.deadProxies[px.String()])
}

func (h *pluginNetHost) markProxyDead(px *url.URL) {
	ttl := h.deadProxyTTL
	if ttl <= 0 {
		ttl = defaultDeadProxyTTL
	}
	h.mu.Lock()
	if h.deadProxies == nil {
		h.deadProxies = map[string]time.Time{}
	}
	h.deadProxies[px.String()] = time.Now().Add(ttl)
	h.mu.Unlock()
	h.closeIdleConnections()
}

// routes lists the ways to send req, in the order to try them; nil is a direct
// connection. A "system" policy plugin (懂片帝) goes on from the overseas proxy
// set in the app to the system's: a phone often has the address of a proxy
// that runs on the computer, while its own VPN app serves the system proxy.
func (h *pluginNetHost) routes(req *http.Request) ([]*url.URL, error) {
	first, err := h.proxyFor(req)
	if err != nil || first == nil || !h.allowsDirectFallback() {
		return []*url.URL{first}, err
	}
	proxies := []*url.URL{first}
	if strings.EqualFold(strings.TrimSpace(h.manifest.Network.ProxyPolicy), "system") {
		if sys, err := ambientProxy(req.URL); err == nil && sys != nil && sys.String() != first.String() {
			proxies = append(proxies, sys)
		}
	}
	return append(slices.DeleteFunc(proxies, h.isProxyDead), nil), nil
}

// roundTrip sends req by the first of its routes that works. Without that, a
// proxy that went away after startup (proxy software quit, stale system proxy
// cache, saved overseas ProxyURL while the proxy is off) would fail every
// request until the app restarts (#1305).
func (h *pluginNetHost) roundTrip(req *http.Request) (*http.Response, error) {
	if _, pinned := req.Context().Value(routeKey{}).(*url.URL); pinned {
		return h.roundTripOnce(req)
	}
	routes, err := h.routes(req)
	if err != nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, err
	}
	if len(routes) == 1 {
		return h.roundTripOnce(withRoute(req, routes[0]))
	}
	req, err = ensureReplayableBody(req)
	if err != nil {
		return nil, err
	}
	// What to report: a dead proxy only when no route got any further.
	var failure error
	failedAtProxy := true
	for i, px := range routes {
		attempt := req
		if i > 0 {
			if attempt, err = cloneRequestForRetry(req); err != nil {
				return nil, failure
			}
		}
		resp, err := h.roundTripOnce(withRoute(attempt, px))
		if err == nil {
			return resp, nil
		}
		proxyDown := isProxyConnectError(err, px)
		if failedAtProxy {
			failure, failedAtProxy = err, proxyDown
		}
		if req.Context().Err() != nil {
			break
		}
		if proxyDown {
			h.markProxyDead(px)
			continue
		}
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			break
		}
		h.closeIdleConnections()
	}
	return nil, failure
}

// roundTripOnce sends req over HTTP/1.1 only to a host whose TLS endpoint
// switched to HTTP/2 when offered h2 in ALPN but never said so (#1109): Go
// then reads the server's SETTINGS frame as a status line ("malformed HTTP
// response \x00\x00…"), or the server's reset wipes it first and the read
// ends in EOF. A failure on a connection with no ALPN answer is the only sign
// left in the second case; such a connection was HTTP/1.1 already, so
// dropping h2 from the offer costs nothing.
func (h *pluginNetHost) roundTripOnce(req *http.Request) (*http.Response, error) {
	// "Connection: close" asks for a connection of the request's own, which
	// HTTP/2 does not give: it puts all requests to a host on one.
	if _, ok := h.h1Hosts.Load(req.URL.Host); ok || strings.EqualFold(req.Header.Get("Connection"), "close") {
		return h.h1.RoundTrip(req)
	}
	var noALPN atomic.Bool
	traced := req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			tc, ok := info.Conn.(*tls.Conn)
			noALPN.Store(ok && tc.ConnectionState().NegotiatedProtocol == "")
		},
	}))
	resp, err := h.tr.RoundTrip(traced)
	if err == nil || !noALPN.Load() {
		return resp, err
	}
	h.h1Hosts.Store(req.URL.Host, struct{}{})
	// HTTP/2 frames mean the server dropped the request unread (GOAWAY on
	// stream 0); after a bare EOF only a GET or HEAD is safe to send again.
	if req.Method != http.MethodGet && req.Method != http.MethodHead &&
		!strings.Contains(err.Error(), `malformed HTTP response "\x00\x00`) {
		return nil, err
	}
	retryReq, rerr := cloneRequestForRetry(req)
	if rerr != nil {
		return nil, err
	}
	return h.h1.RoundTrip(retryReq)
}

func ensureReplayableBody(req *http.Request) (*http.Request, error) {
	if req.Body == nil || req.Body == http.NoBody || req.GetBody != nil {
		return req, nil
	}
	if req.ContentLength < 0 || req.ContentLength > maxReplayableBodyBytes {
		return req, nil
	}
	raw, err := io.ReadAll(io.LimitReader(req.Body, maxReplayableBodyBytes+1))
	if err != nil {
		_ = req.Body.Close()
		return nil, err
	}
	cloned := req.Clone(req.Context())
	if len(raw) > maxReplayableBodyBytes {
		cloned.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), req.Body), req.Body}
		return cloned, nil
	}
	_ = req.Body.Close()
	cloned.Body = io.NopCloser(bytes.NewReader(raw))
	cloned.ContentLength = int64(len(raw))
	cloned.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(raw)), nil
	}
	return cloned, nil
}

func cloneRequestForRetry(req *http.Request) (*http.Request, error) {
	cloned := req.Clone(req.Context())
	if req.Body == nil || req.Body == http.NoBody {
		return cloned, nil
	}
	if req.GetBody == nil {
		return nil, errors.New("plugin: request body is not replayable")
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	cloned.Body = body
	return cloned, nil
}

func isProxyConnectError(err error, px *url.URL) bool {
	if err == nil || px == nil {
		return false
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if opErr.Op == "proxyconnect" {
			return true
		}
		if opErr.Op == "dial" && opErr.Addr != nil && proxyAddrMatches(opErr.Addr.String(), px) {
			return true
		}
	}
	msg := err.Error()
	return strings.Contains(msg, "proxyconnect") ||
		strings.Contains(msg, "socks connect") ||
		(px.Host != "" && strings.Contains(msg, "dial tcp "+px.Host))
}

func proxyAddrMatches(addr string, px *url.URL) bool {
	if px == nil || px.Host == "" {
		return false
	}
	if strings.EqualFold(addr, px.Host) {
		return true
	}
	ah, ap, err1 := net.SplitHostPort(addr)
	ph, pp, err2 := net.SplitHostPort(px.Host)
	if err1 != nil || err2 != nil || ap != pp {
		return false
	}
	return strings.EqualFold(ah, ph) || (isLoopbackHost(ah) && isLoopbackHost(ph))
}

type pluginMediaRoundTripper struct {
	host *pluginNetHost
}

func (rt pluginMediaRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt.host.manifest.Network.AllowConfiguredOrigins {
		if err := rt.host.allowRequest(req); err != nil {
			out, perr := rt.host.allowPublicMedia(req)
			if perr != nil {
				if req != nil && req.Body != nil {
					req.Body.Close()
				}
				return nil, err
			}
			req = out
		}
	}
	return rt.host.roundTrip(req)
}

// publicMediaHostKey carries the host of a publicMediaRequest to
// safeDialContext, which then dials only its public addresses.
type publicMediaHostKey struct{}

// publicMediaHeaders are all that a publicMediaRequest keeps.
var publicMediaHeaders = []string{
	"Accept", "Accept-Encoding", "Accept-Language", "If-Modified-Since",
	"If-None-Match", "If-Range", "Range", "User-Agent",
}

// allowPublicMedia lets the media client, and not the plugin's own fetch, reach
// an origin the user did not configure: a media server sends its streams to a
// CDN by redirect or in an HLS playlist (#1362). The server names the target,
// so it must be on the public internet. It returns the request to send.
func (h *pluginNetHost) allowPublicMedia(req *http.Request) (*http.Request, error) {
	if req == nil || req.URL == nil {
		return nil, fmt.Errorf("plugin %s: missing request url", h.manifest.ID)
	}
	if _, err := normalizeOriginURL(req.URL); err != nil {
		return nil, fmt.Errorf("plugin %s: %w", h.manifest.ID, err)
	}
	host := req.URL.Hostname()
	// The transport dials an international name in its ASCII form, which
	// safeDialContext would not know as this host.
	if IsLANOrTailscaleHost(host) || strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) {
		return nil, fmt.Errorf("plugin %s: %q is not a public media host", h.manifest.ID, host)
	}
	out := publicMediaRequest(req)
	if _, err := netip.ParseAddr(host); err == nil {
		return out, nil
	}
	// No top-level domain starts with a digit: this is an IPv4 address in a form
	// like 127.1 or 0x7f000001, which a proxy may read and reach the LAN by.
	labels := strings.TrimSuffix(host, ".")
	if tld := labels[strings.LastIndexByte(labels, '.')+1:]; tld == "" || tld[0] >= '0' && tld[0] <= '9' {
		return nil, fmt.Errorf("plugin %s: %q is not a public media host", h.manifest.ID, host)
	}
	addrs, err := h.lookupHostIPs(req.Context(), host)
	if err != nil {
		return out, nil // as in checkHostNotBlocked, left to the proxy or safeDialContext
	}
	public := publicAddrs(addrs)
	if len(public) == 0 || slices.ContainsFunc(addrs, IsMetadataOrBlockedAddr) {
		return nil, fmt.Errorf("plugin %s: %q has no public address", h.manifest.ID, host)
	}
	if len(public) < len(addrs) {
		// A proxy could pick the LAN address; safeDialContext does not.
		out = withBypassProxy(out)
	}
	return out, nil
}

func publicAddrs(addrs []netip.Addr) []netip.Addr {
	return slices.DeleteFunc(slices.Clone(addrs), func(a netip.Addr) bool { return IsLANOrTailscaleHost(a.String()) })
}

// publicMediaRequest is req without what is meant for the media server alone:
// its token headers, and the Referer a redirect adds, whose URL has the token.
func publicMediaRequest(req *http.Request) *http.Request {
	out := req.Clone(context.WithValue(req.Context(), publicMediaHostKey{}, req.URL.Hostname()))
	out.Host = ""
	out.Header = http.Header{}
	for _, k := range publicMediaHeaders {
		if v := req.Header.Values(k); len(v) > 0 {
			out.Header[k] = slices.Clone(v)
		}
	}
	return out
}

func (h *pluginNetHost) snapshotConfig() (baseURL, proxyURL, baseHost string, direct bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.baseURL, strings.TrimSpace(h.cfg.ProxyURL), h.baseHost, h.cfg.Direct
}

func (h *pluginNetHost) isConfiguredOrigin(u *url.URL) bool {
	if h == nil || !h.manifest.Network.AllowConfiguredOrigins || h.origins == nil || u == nil {
		return false
	}
	return h.origins.allowsURL(u)
}

func (h *pluginNetHost) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if h.manifest.Network.AllowConfiguredOrigins {
		return h.allowRequest(req)
	}
	return nil
}

func (h *pluginNetHost) checkMediaRedirect(req *http.Request, via []*http.Request) error {
	err := h.checkRedirect(req, via)
	if err != nil && len(via) < 10 {
		if _, perr := h.allowPublicMedia(req); perr == nil {
			return nil
		}
	}
	return err
}

func (h *pluginNetHost) lookupHostIPs(ctx context.Context, host string) ([]netip.Addr, error) {
	h.mu.RLock()
	fn := h.lookupNetIP
	h.mu.RUnlock()
	if fn == nil {
		fn = net.DefaultResolver.LookupNetIP
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return fn(ctx, "ip", host)
}

func (h *pluginNetHost) checkHostNotBlocked(ctx context.Context, host string) error {
	clean := strings.TrimSuffix(strings.TrimSpace(host), ".")
	clean = strings.TrimPrefix(clean, "[")
	clean = strings.TrimSuffix(clean, "]")
	if clean == "" {
		return fmt.Errorf("plugin %s: empty host", h.manifest.ID)
	}
	if ip, err := netip.ParseAddr(clean); err == nil {
		if IsMetadataOrBlockedAddr(ip) {
			return fmt.Errorf("plugin %s: address %s is blocked", h.manifest.ID, ip.String())
		}
		return nil
	}
	addrs, err := h.lookupHostIPs(ctx, clean)
	if err != nil {
		// Defer transient/proxy-only DNS lookup failures to proxy or safeDialContext.
		return nil
	}
	for _, a := range addrs {
		if IsMetadataOrBlockedAddr(a) {
			return fmt.Errorf("plugin %s: address %s for host %q is blocked", h.manifest.ID, a.String(), host)
		}
	}
	return nil
}

func (h *pluginNetHost) resolveAllowedAddrs(ctx context.Context, host string) ([]netip.Addr, error) {
	clean := strings.TrimSuffix(strings.TrimSpace(host), ".")
	clean = strings.TrimPrefix(clean, "[")
	clean = strings.TrimSuffix(clean, "]")
	if clean == "" {
		return nil, fmt.Errorf("plugin %s: empty host", h.manifest.ID)
	}
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(clean); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		var lerr error
		addrs, lerr = h.lookupHostIPs(ctx, clean)
		if lerr != nil {
			return nil, lerr
		}
	}
	if len(addrs) == 0 {
		return nil, fmt.Errorf("plugin %s: host %q resolved to no addresses", h.manifest.ID, host)
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if IsMetadataOrBlockedAddr(a) {
			return nil, fmt.Errorf("plugin %s: address %s for host %q is blocked", h.manifest.ID, a.String(), host)
		}
		out = append(out, a.Unmap())
	}
	return out, nil
}

func (h *pluginNetHost) safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	addrs, err := h.resolveAllowedAddrs(ctx, host)
	if err != nil {
		return nil, err
	}
	// Not the proxy's own host, which may well be on the LAN.
	if media, ok := ctx.Value(publicMediaHostKey{}).(string); ok && strings.EqualFold(media, host) {
		if addrs = publicAddrs(addrs); len(addrs) == 0 {
			return nil, fmt.Errorf("plugin %s: %q has no public address", h.manifest.ID, host)
		}
	}
	dialer := &net.Dialer{
		Timeout:   15 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	var lastErr error
	for _, ip := range addrs {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("plugin %s: no allowed address for %q", h.manifest.ID, host)
}

func (h *pluginNetHost) allowRequest(req *http.Request) error {
	if !h.manifest.Network.AllowConfiguredOrigins {
		h.mu.RLock()
		fn := h.allowFn
		h.mu.RUnlock()
		if fn == nil {
			return nil
		}
		return fn(req)
	}
	if req == nil || req.URL == nil {
		return fmt.Errorf("plugin %s: missing request url", h.manifest.ID)
	}
	origin, err := normalizeOriginURL(req.URL)
	if err != nil {
		return fmt.Errorf("plugin %s: %w", h.manifest.ID, err)
	}
	var hostHeaderHostname string
	if req.Host != "" && !strings.EqualFold(req.Host, req.URL.Host) {
		hostURL := &url.URL{Scheme: req.URL.Scheme, Host: req.Host}
		if _, herr := normalizeOriginURL(hostURL); herr != nil {
			return fmt.Errorf("plugin %s: invalid Host header %q: %w", h.manifest.ID, req.Host, herr)
		}
		hostHeaderHostname = hostURL.Hostname()
	}

	h.mu.RLock()
	fn := h.allowFn
	baseOrigin := h.baseOrigin
	h.mu.RUnlock()

	allowed := false
	if fn != nil && fn(req) == nil {
		allowed = true
	} else if baseOrigin != "" && origin == baseOrigin {
		if req.Host == "" || strings.EqualFold(req.Host, req.URL.Host) {
			allowed = true
		} else if ho, herr := normalizeOriginURL(&url.URL{Scheme: req.URL.Scheme, Host: req.Host}); herr == nil && ho == baseOrigin {
			allowed = true
		}
	} else if h.origins != nil && h.origins.allowsRequest(req) {
		allowed = true
	}
	if !allowed {
		return fmt.Errorf("plugin %s: origin %q is not authorized", h.manifest.ID, origin)
	}

	if err := h.checkHostNotBlocked(req.Context(), req.URL.Hostname()); err != nil {
		return err
	}
	if hostHeaderHostname != "" && !strings.EqualFold(hostHeaderHostname, req.URL.Hostname()) {
		if err := h.checkHostNotBlocked(req.Context(), hostHeaderHostname); err != nil {
			return err
		}
	}
	return nil
}

func (h *pluginNetHost) proxyFor(req *http.Request) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	if px, pinned := req.Context().Value(routeKey{}).(*url.URL); pinned {
		return px, nil
	}
	h.mu.RLock()
	direct := h.cfg.Direct
	override := h.proxyURL
	h.mu.RUnlock()

	if direct || IsLANOrTailscaleHost(req.URL.Hostname()) {
		return nil, nil
	}
	if override != nil {
		return override, nil
	}
	return ambientProxy(req.URL)
}

// ambientProxy is the environment's proxy for u, else the system's.
func ambientProxy(u *url.URL) (*url.URL, error) {
	envCfg := httpproxy.FromEnvironment()
	slot := &envCfg.HTTPProxy
	if strings.EqualFold(u.Scheme, "https") {
		slot = &envCfg.HTTPSProxy
	}
	if *slot == "" {
		if sys := netproxy.System(u.Scheme); sys != nil {
			*slot = sys.String()
		}
	}
	return envCfg.ProxyFunc()(u)
}

type pluginRoundTripper struct {
	host *pluginNetHost
}

func (rt *pluginRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if rt.host.manifest.Network.AllowConfiguredOrigins {
		if err := rt.host.allowRequest(req); err != nil {
			if req != nil && req.Body != nil {
				req.Body.Close()
			}
			return nil, err
		}
	} else if ip, err := netip.ParseAddr(req.URL.Hostname()); err == nil && IsMetadataOrBlockedAddr(ip) {
		// allowedHosts may be "*", for a source the user sets or one it redirects to.
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, fmt.Errorf("plugin %s: address %s is blocked", rt.host.manifest.ID, ip)
	}
	_, _, baseHost, _ := rt.host.snapshotConfig()
	outReq := req
	if web := rt.host.webSession(); web != nil {
		var err error
		outReq, err = web.request(req)
		if err != nil {
			if req.Body != nil {
				req.Body.Close()
			}
			return nil, err
		}
	} else if !rt.host.webLogin && req.Header.Get("Cookie") == "" && req.URL != nil {
		if cookies := rt.host.sessions.cookieHeader(req.URL, baseHost); cookies != "" {
			outReq = req.Clone(req.Context())
			outReq.Header.Set("Cookie", cookies)
		}
	}
	// Replaces the script's own, see NetworkPolicy.UserAgent.
	if ua := rt.host.manifest.Network.UserAgent; ua != "" && outReq.Header.Get("User-Agent") != ua {
		if outReq == req {
			outReq = req.Clone(req.Context())
		}
		outReq.Header.Set("User-Agent", ua)
	}
	if outReq.Header.Get("Accept-Encoding") == "" && outReq.Method != http.MethodHead && outReq.Header.Get("Range") == "" {
		if outReq == req {
			outReq = req.Clone(req.Context())
		}
		outReq.Header.Set("Accept-Encoding", "gzip, deflate, br")
	}

	resp, err := rt.host.roundTrip(outReq)
	if err != nil {
		return nil, err
	}
	if rt.host.webLogin {
		resp.Request = req
		resp.Header.Del("Set-Cookie")
		resp.Header.Del("Set-Cookie2")
	} else {
		rt.host.sessions.captureResponse(resp, baseHost)
	}

	if req.Method != http.MethodHead && resp.Body != nil &&
		resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusNotModified &&
		strings.EqualFold(strings.TrimSpace(resp.Header.Get("Content-Encoding")), "br") {
		origBody := resp.Body
		resp.Body = &brotliReadCloser{
			br:   brotli.NewReader(origBody),
			body: origBody,
		}
		resp.Header.Del("Content-Encoding")
		resp.Header.Del("Content-Length")
		resp.ContentLength = -1
		resp.Uncompressed = true
	}
	return resp, nil
}
