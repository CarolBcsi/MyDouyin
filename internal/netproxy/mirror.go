package netproxy

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// releaseHost and releasePath name MyDouyin's release files. The host itself
// only redirects them to GitHub Releases (docs/_redirects), so GET requests for
// them skip it and go to whichever of these answers (#87, #446, #1317, #1200):
//
//  1. MYDOUYIN_RELEASE_BASE, when set
//  2. Optional extra mirrors from MYDOUYIN_RELEASE_MIRRORS (comma-separated base URLs)
//  3. GitHub itself
//  4. The mirrors in front of GitHub that the signed ReleaseIndex lists, or
//     defaultGitHubProxyMirrors while it cannot be read
//
// A mirror counts as answering once the file itself comes, after every
// redirect: github.com may be reachable where the host it sends downloads to
// is not.
const (
	releaseHost        = "mydouyin.pages.dev"
	legacyReleaseHost  = "dl.imclawd.tech"
	releasePath        = "/mydouyin/"
	pluginsHost        = "raw.githubusercontent.com"
	pluginsPath        = "/margbug01/mydouyin-plugins/main/"
	envReleaseBase     = "MYDOUYIN_RELEASE_BASE"
	envReleaseMirrors  = "MYDOUYIN_RELEASE_MIRRORS"
	smallStagger       = 2 * time.Second  // before the next mirror is asked too
	smallTimeout       = 20 * time.Second // for all of them, when the caller sets no deadline
	smallMaxBytes      = 4 << 20
	assetHeaderTimeout = 8 * time.Second
	mirrorCooldown     = 2 * time.Minute
	stickyMirrorTTL    = 10 * time.Minute
)

// assetStallTimeout is how long a download may bring nothing before it goes on
// from the next mirror. Tests shorten it.
var assetStallTimeout = 15 * time.Second

// A download that brings less than assetSlowRate bytes a second over
// assetSpeedWindow tries another mirror.
var (
	assetSpeedWindow = 6 * time.Second
	assetSlowRate    = float64(200 << 10)
)

func isReleaseHost(host string) bool {
	return host == releaseHost || host == legacyReleaseHost
}

// defaultGitHubProxyMirrors are mainland-China reachable reverse proxies for
// GitHub, for a client that has read no ReleaseIndex yet. They are not trusted:
// callers check the files they download, and releaseFile.runsCode tells the
// manifests that only the index vouches for.
// wget.la runs on a non-Cloudflare mainland OpenResty node so a Cloudflare-wide
// outage or ISP block still leaves a working no-proxy upgrade route.
var defaultGitHubProxyMirrors = []string{
	"https://wget.la/",
	"https://gh-proxy.org/",
	"https://gh-proxy.com/",
	"https://hk.gh-proxy.org/",
}

// releaseMirrors maps a file name prefix to the GitHub repository and release
// tag (empty means releases/latest) that carries the same file. Specific
// mobile prefixes must appear before the generic "mydouyin-" desktop prefix so
// mobile releases (--latest=false) never collide with desktop's releases/latest.
var releaseMirrors = []struct {
	prefix, repo, tag string
	exact             bool
}{
	{"mobile-latest.json", "margbug01/MyDouyin", "mobile-latest", true},
	{"mydouyin-tv-", "margbug01/MyDouyin", "mobile-latest", false},
	{"mydouyin-ios-", "margbug01/MyDouyin", "mobile-latest", false},
	{"companion-latest.json", "margbug01/MyDouyin", "", true},
	{"update-", "margbug01/MyDouyin", "", false},
	{"mydouyin-", "margbug01/MyDouyin", "", false},
	{"mydouyin_", "margbug01/MyDouyin", "", false},  // .deb
	{"SHA256SUMS", "margbug01/MyDouyin", "", false}, // the TV's legacy update check (#304)
	{"tvbox-engine", "margbug01/xiugou-tv", "", false},
}

// MirrorAttempt records one failed mirror try during a release fetch.
type MirrorAttempt struct {
	Mirror     string
	StatusCode int
	Err        error
}

// MirrorError is returned when every mirror in the release chain fails.
type MirrorError struct {
	Name     string
	Attempts []MirrorAttempt
}

func (e *MirrorError) Error() string {
	if e == nil || len(e.Attempts) == 0 {
		return "all release mirrors failed"
	}
	parts := make([]string, 0, len(e.Attempts))
	for _, a := range e.Attempts {
		switch {
		case a.Err != nil:
			parts = append(parts, fmt.Sprintf("%s: %v", a.Mirror, a.Err))
		case a.StatusCode > 0:
			parts = append(parts, fmt.Sprintf("%s: HTTP %d", a.Mirror, a.StatusCode))
		default:
			parts = append(parts, a.Mirror+": failed")
		}
	}
	return fmt.Sprintf("all %d release mirrors failed for %s (%s)", len(e.Attempts), e.Name, strings.Join(parts, "; "))
}

func (e *MirrorError) Unwrap() error {
	if e == nil {
		return nil
	}
	for i := len(e.Attempts) - 1; i >= 0; i-- {
		if e.Attempts[i].Err != nil {
			return e.Attempts[i].Err
		}
	}
	return nil
}

// AllNetworkErrors reports whether every attempted mirror failed with a
// transport error or 5xx status (no mirror returned a 4xx HTTP response).
func (e *MirrorError) AllNetworkErrors() bool {
	if e == nil || len(e.Attempts) == 0 {
		return false
	}
	for _, a := range e.Attempts {
		if a.Err == nil && a.StatusCode > 0 && a.StatusCode < http.StatusInternalServerError {
			return false
		}
	}
	return true
}

func (e *MirrorError) shortReason() string {
	var timeouts, netErrs, serverErrs int
	for _, a := range e.Attempts {
		if a.Err != nil {
			if isTimeoutError(a.Err) {
				timeouts++
			} else {
				netErrs++
			}
		} else if a.StatusCode >= http.StatusInternalServerError {
			serverErrs++
		}
	}
	switch {
	case timeouts > 0 && netErrs == 0 && serverErrs == 0:
		return "网络超时"
	case timeouts > 0 && netErrs > 0:
		return "连接超时或被拒"
	case netErrs > 0:
		return "网络连接失败"
	case serverErrs > 0:
		return "镜像服务暂不可用"
	default:
		return ""
	}
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded")
}

// IsAllMirrorsUnreachable reports whether err indicates that every mirror in
// the release chain failed with a transport/5xx error (not a 404).
func IsAllMirrorsUnreachable(err error) bool {
	var me *MirrorError
	return errors.As(err, &me) && me.AllNetworkErrors()
}

// FormatReleaseError turns a release-mirror exhaustion error into a concise,
// user-facing Chinese message while leaving non-mirror errors untouched.
func FormatReleaseError(err error) string {
	if err == nil {
		return ""
	}
	var me *MirrorError
	if !errors.As(err, &me) {
		return err.Error()
	}
	reason := me.shortReason()
	if reason == "" {
		return "所有更新源均不可达，请检查网络或配置代理后重试"
	}
	return "所有更新源均不可达（" + reason + "），请检查网络或配置代理后重试"
}

// ReleaseBaseURLs returns the places that serve a signed file of the site, such
// as hg-playback.json at defaultURL: those of MYDOUYIN_RELEASE_BASE and
// MYDOUYIN_RELEASE_MIRRORS, then siteFileURLs. Another URL is returned alone.
func ReleaseBaseURLs(defaultURL string) []string {
	defaultURL = strings.TrimSpace(defaultURL)
	if defaultURL == "" {
		return nil
	}
	u, err := url.Parse(defaultURL)
	if err != nil || !isReleaseHost(u.Host) || !strings.HasPrefix(u.Path, releasePath) || u.Path == releasePath {
		return []string{defaultURL}
	}
	name := strings.TrimPrefix(u.Path, releasePath)
	var out []string
	if base, ok := parseReleaseBase(os.Getenv(envReleaseBase)); ok {
		out = append(out, joinReleaseBase(base, name, u.RawQuery).String())
	}
	for _, base := range parseReleaseMirrors(os.Getenv(envReleaseMirrors)) {
		out = append(out, joinReleaseBase(base, name, u.RawQuery).String())
	}
	own, relayed := siteFileURLs(name)
	return append(append(out, own...), relayed...)
}

// WithReleaseMirror wraps rt so GET requests for release files, and for those of
// the official plugins, are answered by the first mirror that has them.
func WithReleaseMirror(rt http.RoundTripper) http.RoundTripper {
	m := newReleaseMirror(rt)
	m.index = &sharedIndex
	return m
}

func newReleaseMirror(rt http.RoundTripper) *releaseMirror {
	return &releaseMirror{
		rt:        rt,
		skipUntil: make(map[string]time.Time),
		now:       time.Now,
	}
}

// releaseFile is a file the mirrors carry.
type releaseFile struct {
	name   string   // as ReleaseIndex.Files and the bases have it
	github *url.URL // where GitHub has it
	cdn    *url.URL // where jsDelivr has it, for a plugin's
	small  bool     // read whole and checked, before anyone gets it
	sum    string   // its SHA-256 in hex, "" when nothing tells
	// runsCode is code, or a list naming code by its SHA-256, that nothing
	// signs but the index. The desktop's updates and Android's packages carry
	// their own signature.
	runsCode bool
}

type sumKey struct{}

// ExpectSHA256 has a plugin's package, asked for with ctx, be the file of that
// SHA-256 in hex, so that it may come from a mirror that is not ours.
func ExpectSHA256(ctx context.Context, sum string) context.Context {
	return context.WithValue(ctx, sumKey{}, sum)
}

func releaseFileOf(u *url.URL) (releaseFile, bool) {
	if gh := githubMirror(u); gh != nil {
		name := strings.TrimPrefix(u.Path, releasePath)
		engine := name == "tvbox-engine.json"
		return releaseFile{name: name, github: gh, small: engine || isMutableReleaseManifest(u), runsCode: engine}, true
	}
	if rel, ok := strings.CutPrefix(u.Path, pluginsPath); ok && u.Scheme == "https" && u.Host == pluginsHost {
		cdn := &url.URL{Scheme: "https", Host: "cdn.jsdelivr.net", Path: "/gh/margbug01/mydouyin-plugins@main/" + rel}
		return releaseFile{name: "plugins/" + rel, github: u, cdn: cdn, small: true, runsCode: true}, true
	}
	return releaseFile{}, false
}

type mirrorCandidate struct {
	id             string
	label          string
	url            *url.URL
	isDirectGitHub bool
	isGitHubProxy  bool
	foreign        bool // someone else's server, which could alter the file
}

type releaseMirror struct {
	rt          http.RoundTripper
	mu          sync.Mutex
	skipUntil   map[string]time.Time
	stickyID    string
	stickyUntil time.Time
	now         func() time.Time

	index *indexCache // nil reads no index
}

func (m *releaseMirror) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.Context().Err() != nil {
		return m.rt.RoundTrip(req)
	}
	f, ok := releaseFileOf(req.URL)
	if !ok {
		return m.rt.RoundTrip(req)
	}
	sum, _ := req.Context().Value(sumKey{}).(string)
	candidates := func(x *ReleaseIndex) []mirrorCandidate {
		if f.sum = sum; sum == "" && x != nil {
			f.sum = x.Files[f.name]
		}
		return m.orderCandidates(releaseCandidates(f, x, req.URL.RawQuery), m.now())
	}
	if !f.small {
		return m.fetchAsset(req, f, candidates(m.releaseIndex(req.Context())))
	}
	if m.index.fresh(m.now()) || ReleaseSource() != "" {
		return m.fetchSmall(req, &f, candidates(m.releaseIndex(req.Context())), nil, nil)
	}
	// Ours need no index: they are asked while it is read for the others.
	ours := slices.DeleteFunc(candidates(nil), func(c mirrorCandidate) bool { return c.foreign })
	index := make(chan *ReleaseIndex, 1)
	go func() { index <- m.releaseIndex(context.WithoutCancel(req.Context())) }()
	return m.fetchSmall(req, &f, ours, index, func(x *ReleaseIndex) []mirrorCandidate {
		return slices.DeleteFunc(candidates(x), func(c mirrorCandidate) bool { return !c.foreign })
	})
}

// get requests cand's copy, through its redirects, and gives up when the file
// has not begun to come within timeout, 0 for none.
func (m *releaseMirror) get(ctx context.Context, cand mirrorCandidate, header http.Header, timeout time.Duration) (*http.Response, error) {
	ctx, cancel := context.WithCancel(ctx)
	var timedOut atomic.Bool
	if timeout > 0 {
		timer := time.AfterFunc(timeout, func() {
			timedOut.Store(true)
			cancel()
		})
		defer timer.Stop()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cand.url.String(), nil)
	if err != nil {
		cancel()
		return nil, err
	}
	req.Header = header.Clone()
	resp, err := (&http.Client{Transport: m.rt}).Do(req)
	if err == nil && ctx.Err() != nil {
		resp.Body.Close()
		err = ctx.Err()
	}
	if err != nil {
		cancel()
		if timedOut.Load() {
			err = context.DeadlineExceeded
		}
		return nil, err
	}
	resp.Body = &cancelOnCloseBody{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// fetchSmall asks the mirrors for a small file, the next one joining in when
// the last fails or is slow, and answers with the first copy to come. One from
// someone else's server has to match f.sum. Of a file without one, or whose
// copies all differ, as while a release is being published, theirs is taken
// only when it does not runsCode. When index brings one, more tells the
// mirrors to ask besides cands.
func (m *releaseMirror) fetchSmall(req *http.Request, f *releaseFile, cands []mirrorCandidate, index <-chan *ReleaseIndex, more func(*ReleaseIndex) []mirrorCandidate) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), smallTimeout)
	defer cancel()
	header := req.Header.Clone()
	setNoCacheHeaders(&http.Request{Header: header})

	type answer struct {
		cand   mirrorCandidate
		status int
		body   []byte
		err    error
	}
	answers := make(chan answer) // whoever comes after the reply is told by ctx
	next, running := 0, map[string]mirrorCandidate{}
	skipProxies := false
	start := func() {
		for next < len(cands) {
			cand := cands[next]
			next++
			if skipProxies && cand.isGitHubProxy {
				continue
			}
			running[cand.id] = cand
			go func() {
				a := answer{cand: cand}
				resp, err := m.get(ctx, cand, header, 0)
				if err == nil {
					a.status = resp.StatusCode
					a.body, err = io.ReadAll(io.LimitReader(resp.Body, smallMaxBytes))
					resp.Body.Close()
				}
				a.err = err
				select {
				case answers <- a:
				case <-ctx.Done():
				}
			}()
			return
		}
	}
	reply := func(a answer) *http.Response {
		return &http.Response{
			Status: fmt.Sprintf("%d %s", a.status, http.StatusText(a.status)), StatusCode: a.status,
			Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
			Header:        http.Header{"Content-Type": {"application/octet-stream"}},
			Body:          io.NopCloser(bytes.NewReader(a.body)),
			ContentLength: int64(len(a.body)), Request: req,
		}
	}

	var (
		attempts []MirrorAttempt
		refused  *answer // a 4xx: the file is not there
		fallback *answer // not of f.sum, but it carries its own signature
	)
	start()
	for len(running) > 0 || index != nil {
		timer := time.NewTimer(attemptTimeout(ctx, smallStagger, countRemaining(cands[next:], skipProxies)+1))
		select {
		case a := <-answers:
			timer.Stop()
			delete(running, a.cand.id)
			switch {
			case a.err != nil:
				m.markFailed(a.cand.id, m.now())
				attempts = append(attempts, MirrorAttempt{Mirror: a.cand.label, Err: a.err})
			case a.status >= http.StatusBadRequest:
				attempts = append(attempts, MirrorAttempt{Mirror: a.cand.label, StatusCode: a.status})
				if a.status >= http.StatusInternalServerError {
					m.markFailed(a.cand.id, m.now())
				} else if refused == nil {
					refused = &a
				}
				// The mirrors would ask GitHub for the same URL.
				skipProxies = skipProxies || a.cand.isDirectGitHub && a.status == http.StatusNotFound
			default:
				if !a.cand.foreign || f.has(a.body) || f.sum == "" && !f.runsCode {
					m.markSuccess(a.cand.id, m.now())
					return reply(a), nil
				}
				attempts = append(attempts, MirrorAttempt{Mirror: a.cand.label, Err: errWrongSum})
				if !f.runsCode && fallback == nil {
					fallback = &a
				}
			}
			start()
		case x := <-index:
			timer.Stop()
			index = nil
			cands = append(cands, more(x)...)
			if len(running) == 0 {
				start()
			}
		case <-timer.C:
			start()
		case <-ctx.Done():
			timer.Stop()
			index = nil
			for _, cand := range running {
				attempts = append(attempts, MirrorAttempt{Mirror: cand.label, Err: ctx.Err()})
			}
			clear(running)
		}
	}
	if fallback != nil {
		return reply(*fallback), nil
	}
	err := &MirrorError{Name: f.name, Attempts: attempts}
	if refused != nil && !err.AllNetworkErrors() {
		return reply(*refused), nil
	}
	return nil, err
}

var errWrongSum = errors.New("not the file of the expected SHA-256")

func (f releaseFile) has(body []byte) bool {
	got := sha256.Sum256(body)
	return hex.EncodeToString(got[:]) == strings.ToLower(f.sum)
}

// fetchAsset opens a download at the first mirror it comes from; should it
// stop or crawl, resumingBody goes on at the others.
func (m *releaseMirror) fetchAsset(req *http.Request, f releaseFile, cands []mirrorCandidate) (*http.Response, error) {
	ctx := req.Context()
	var attempts []MirrorAttempt
	skipProxies := false
	for i, cand := range cands {
		if skipProxies && cand.isGitHubProxy {
			continue
		}
		left := countRemaining(cands[i+1:], skipProxies)
		resp, err := m.get(ctx, cand, req.Header, attemptTimeout(ctx, assetHeaderTimeout, left+1))
		if err != nil {
			if ctx.Err() == nil {
				m.markFailed(cand.id, m.now())
			}
			attempts = append(attempts, MirrorAttempt{Mirror: cand.label, Err: err})
			if ctx.Err() != nil {
				break
			}
			continue
		}
		if resp.StatusCode < http.StatusBadRequest {
			m.markSuccess(cand.id, m.now())
			if resp.StatusCode == http.StatusOK && resp.ContentLength > 0 {
				resp.Body = &resumingBody{m: m, ctx: ctx, header: req.Header, body: resp.Body, cand: cand, rest: cands[i+1:], total: resp.ContentLength}
			}
			return resp, nil
		}
		if cand.isDirectGitHub && resp.StatusCode == http.StatusNotFound {
			skipProxies = true // they would ask GitHub for the same URL
			left = countRemaining(cands[i+1:], true)
		}
		if left == 0 && resp.StatusCode < http.StatusInternalServerError {
			return resp, nil
		}
		resp.Body.Close()
		if resp.StatusCode >= http.StatusInternalServerError {
			m.markFailed(cand.id, m.now())
		}
		attempts = append(attempts, MirrorAttempt{Mirror: cand.label, StatusCode: resp.StatusCode})
	}
	return nil, &MirrorError{Name: f.name, Attempts: attempts}
}

// resumingBody is a download of a known size that goes on from another mirror
// when the one it comes from breaks off, sends nothing for assetStallTimeout or
// is slow: how fast they are differs a hundredfold, by the hour and the
// network. Once all are tried, the fastest one finishes. The caller checks the
// whole file, so a mirror with another one does no harm.
type resumingBody struct {
	m          *releaseMirror
	ctx        context.Context
	header     http.Header
	body       io.ReadCloser
	cand       mirrorCandidate
	rest       []mirrorCandidate // not tried yet
	slow       []slowMirror      // tried, the fastest first
	off, total int64

	since time.Time // when the speed was last looked at, and off then
	from  int64
	final bool // on the fastest: no more looking
}

type slowMirror struct {
	cand mirrorCandidate
	rate float64 // bytes a second
}

func (b *resumingBody) Read(p []byte) (int, error) {
	for {
		b.look()
		cancel := b.body.(*cancelOnCloseBody).cancel
		stall := time.AfterFunc(assetStallTimeout, cancel)
		n, err := b.body.Read(p)
		stall.Stop()
		b.off += int64(n)
		if n > 0 || err == nil {
			return n, nil
		}
		if b.off >= b.total || b.ctx.Err() != nil {
			return 0, err
		}
		b.m.markFailed(b.cand.id, b.m.now())
		for _, s := range b.slow { // better than none
			b.rest = append(b.rest, s.cand)
		}
		b.slow = nil
		if !b.goOn() {
			return 0, io.ErrUnexpectedEOF
		}
	}
}

// look moves the download on when it was slow since the last look.
func (b *resumingBody) look() {
	now := time.Now()
	if b.since.IsZero() {
		b.since, b.from = now, b.off
	}
	took := now.Sub(b.since)
	if b.final || took < assetSpeedWindow {
		return
	}
	rate := float64(b.off-b.from) / took.Seconds()
	b.since, b.from = now, b.off
	if rate >= assetSlowRate {
		return
	}
	was := slowMirror{b.cand, rate}
	if b.goOn() {
		b.slow = append(b.slow, was)
		slices.SortStableFunc(b.slow, func(x, y slowMirror) int { return cmp.Compare(y.rate, x.rate) })
		return
	}
	b.final = true // rest is used up
	if len(b.slow) > 0 && b.slow[0].rate > rate {
		b.rest = []mirrorCandidate{b.slow[0].cand}
		b.slow[0] = was
		b.goOn()
	}
}

// goOn continues the download at the next mirror of rest that can. Until one
// does, the present one stays.
func (b *resumingBody) goOn() bool {
	header := b.header.Clone()
	header.Set("Range", fmt.Sprintf("bytes=%d-", b.off))
	want := fmt.Sprintf("bytes %d-%d/%d", b.off, b.total-1, b.total)
	for len(b.rest) > 0 && b.ctx.Err() == nil {
		cand := b.rest[0]
		b.rest = b.rest[1:]
		resp, err := b.m.get(b.ctx, cand, header, assetHeaderTimeout)
		if err != nil {
			continue
		}
		if resp.StatusCode != http.StatusPartialContent || resp.Header.Get("Content-Range") != want {
			resp.Body.Close()
			continue
		}
		b.body.Close()
		b.body, b.cand = resp.Body, cand
		b.since, b.from = time.Now(), b.off
		b.m.markSuccess(cand.id, b.m.now())
		return true
	}
	return false
}

func (b *resumingBody) Close() error { return b.body.Close() }

func countRemaining(cands []mirrorCandidate, skipGitHubProxies bool) int {
	n := 0
	for _, c := range cands {
		if skipGitHubProxies && c.isGitHubProxy {
			continue
		}
		n++
	}
	return n
}

// attemptTimeout is limit, or less when remaining attempts have to share what
// is left of ctx's deadline.
func attemptTimeout(ctx context.Context, limit time.Duration, remaining int) time.Duration {
	deadline, ok := ctx.Deadline()
	if !ok {
		return limit
	}
	rem := max(time.Until(deadline), time.Millisecond)
	if remaining <= 1 {
		return rem
	}
	return min(limit, rem/time.Duration(remaining))
}

func (m *releaseMirror) orderCandidates(all []mirrorCandidate, now time.Time) []mirrorCandidate {
	m.mu.Lock()
	defer m.mu.Unlock()

	active := make([]mirrorCandidate, 0, len(all))
	for _, c := range all {
		if until, ok := m.skipUntil[c.id]; !ok || !now.Before(until) {
			active = append(active, c)
		}
	}
	if len(active) == 0 {
		// Every mirror is on cooldown (e.g. device was offline and is retrying).
		// Probe the canonical chain fresh so recovery works immediately.
		active = append(active, all...)
	}
	first := func(is func(mirrorCandidate) bool) {
		if i := slices.IndexFunc(active, is); i > 0 {
			c := active[i]
			copy(active[1:i+1], active[:i])
			active[0] = c
		}
	}
	if m.stickyID != "" && now.Before(m.stickyUntil) {
		first(func(c mirrorCandidate) bool { return c.id == m.stickyID })
	}
	if host := ReleaseSource(); host != "" {
		first(func(c mirrorCandidate) bool { return c.url.Host == host })
	}
	return active
}

func (m *releaseMirror) markSuccess(id string, now time.Time) {
	m.mu.Lock()
	delete(m.skipUntil, id)
	m.stickyID = id
	m.stickyUntil = now.Add(stickyMirrorTTL)
	m.mu.Unlock()
}

func (m *releaseMirror) markFailed(id string, now time.Time) {
	m.mu.Lock()
	m.skipUntil[id] = now.Add(mirrorCooldown)
	if m.stickyID == id {
		m.stickyID = ""
		m.stickyUntil = time.Time{}
	}
	m.mu.Unlock()
}

// releaseCandidates are the places to get f from, in the order to ask them.
func releaseCandidates(f releaseFile, x *ReleaseIndex, rawQuery string) []mirrorCandidate {
	var (
		cands []mirrorCandidate
		seen  = map[string]bool{}
	)
	add := func(c mirrorCandidate) {
		c.url.RawQuery = rawQuery
		if key := c.url.String(); !seen[key] {
			seen[key] = true
			c.label = c.url.Host
			cands = append(cands, c)
		}
	}
	if base, ok := parseReleaseBase(os.Getenv(envReleaseBase)); ok {
		add(mirrorCandidate{id: "primary", url: joinReleaseBase(base, f.name, "")})
	}
	for _, base := range parseReleaseMirrors(os.Getenv(envReleaseMirrors)) {
		add(mirrorCandidate{id: "env:" + base.String(), url: joinReleaseBase(base, f.name, "")})
	}
	gh := *f.github
	add(mirrorCandidate{id: "github", url: &gh, isDirectGitHub: true})
	if f.cdn != nil {
		add(mirrorCandidate{id: "jsdelivr", url: f.cdn})
	}
	mirrors := defaultGitHubProxyMirrors
	if x != nil {
		mirrors = x.Mirrors
		for _, raw := range x.Bases {
			if base, ok := parseReleaseBase(raw); ok {
				add(mirrorCandidate{id: "base:" + raw, url: joinReleaseBase(base, f.name, ""), foreign: true})
			}
		}
	}
	for _, prefix := range mirrors {
		if pu, ok := buildGitHubProxyURL(prefix, &gh); ok {
			add(mirrorCandidate{id: "ghproxy:" + prefix, url: pu, isGitHubProxy: true, foreign: true})
		}
	}
	return cands
}

// releaseSource is the host the user has release files come from first, "" to
// leave it to the app.
var releaseSource atomic.Pointer[string]

// ReleaseSources are the hosts SetReleaseSource may put first.
func ReleaseSources() []string {
	hosts := []string{"github.com"}
	for _, prefix := range defaultGitHubProxyMirrors {
		if u, err := url.Parse(prefix); err == nil {
			hosts = append(hosts, u.Host)
		}
	}
	return hosts
}

// SetReleaseSource has release files come from host first, the others standing
// in when it fails. "" and a host no longer known leave it to the app.
func SetReleaseSource(host string) {
	if !slices.Contains(ReleaseSources(), host) {
		host = ""
	}
	releaseSource.Store(&host)
}

// ReleaseSource is the host set with SetReleaseSource.
func ReleaseSource() string {
	if p := releaseSource.Load(); p != nil {
		return *p
	}
	return ""
}

// MirrorURL is an address of a release file to open outside the app: at the
// source the user chose, else at the first mirror, for whom GitHub fails.
func MirrorURL(name string) string {
	f, ok := releaseFileOf(&url.URL{Scheme: "https", Host: releaseHost, Path: releasePath + name})
	if !ok {
		return ReleasePage
	}
	link := ""
	for _, c := range releaseCandidates(f, sharedIndex.x.Load(), "") {
		if c.url.Host == ReleaseSource() {
			return c.url.String()
		}
		if link == "" && c.isGitHubProxy {
			link = c.url.String()
		}
	}
	return link
}

// ReleaseURL is raw, with the release host of versions up to 0.3.32, which is
// gone, replaced.
func ReleaseURL(raw string) string {
	if rest, ok := strings.CutPrefix(raw, "https://"+legacyReleaseHost+releasePath); ok {
		return "https://" + releaseHost + releasePath + rest
	}
	return raw
}

// ReleasePage is where a user downloads the app by hand.
const ReleasePage = "https://" + releaseHost + "/#install"

func parseReleaseBase(raw string) (*url.URL, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, false
	}
	u.RawQuery = ""
	u.Fragment = ""
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	return u, true
}

func parseReleaseMirrors(raw string) []*url.URL {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []*url.URL
	for _, part := range strings.Split(raw, ",") {
		if u, ok := parseReleaseBase(part); ok {
			out = append(out, u)
		}
	}
	return out
}

func joinReleaseBase(base *url.URL, name, rawQuery string) *url.URL {
	u := *base
	u.Path = base.Path + name
	u.RawQuery = rawQuery
	return &u
}

func buildGitHubProxyURL(prefix string, gh *url.URL) (*url.URL, bool) {
	if !strings.HasSuffix(prefix, "/") {
		prefix += "/"
	}
	u, err := url.Parse(prefix + gh.String())
	if err != nil || u.Host == "" {
		return nil, false
	}
	return u, true
}

func setNoCacheHeaders(req *http.Request) {
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Pragma", "no-cache")
}

func isMutableReleaseManifest(u *url.URL) bool {
	if !isReleaseHost(u.Host) || !strings.HasPrefix(u.Path, releasePath) {
		return false
	}
	name := strings.TrimPrefix(u.Path, releasePath)
	return name == "SHA256SUMS" ||
		name == "mobile-latest.json" || name == "companion-latest.json" ||
		(strings.HasPrefix(name, "update-") && strings.HasSuffix(name, ".json"))
}

type cancelOnCloseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelOnCloseBody) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

func githubMirror(u *url.URL) *url.URL {
	if !isReleaseHost(u.Host) || !strings.HasPrefix(u.Path, releasePath) {
		return nil
	}
	name := strings.TrimPrefix(u.Path, releasePath)
	if name == "" || strings.Contains(name, "/") {
		return nil
	}
	for _, m := range releaseMirrors {
		if m.exact {
			if name != m.prefix {
				continue
			}
		} else if !strings.HasPrefix(name, m.prefix) {
			continue
		}
		path := "/" + m.repo + "/releases/latest/download/" + name
		if m.tag != "" {
			path = "/" + m.repo + "/releases/download/" + m.tag + "/" + name
		}
		return &url.URL{Scheme: "https", Host: "github.com", Path: path}
	}
	return nil
}
