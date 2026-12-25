package tvbox

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// NativeSpiderRPC carries the companion protocol on the app's private WebSocket.
type NativeSpiderRPC func(context.Context, string, any) (json.RawMessage, error)

const (
	// androidCallLimit leaves a phone time to download a 4-10 MB JAR and load
	// its DEX, inside the app's own 45 s read timeout.
	androidCallLimit = 40 * time.Second
	// androidSearchLimit bounds one site of a search. A JAR still loading then
	// goes on loading on the device for the next call.
	androidSearchLimit = 15 * time.Second
	// androidProxyParam is in the loopback URLs the device's engine serves
	// itself (LocalSpider.kt), as opposed to those of a paired engine.
	androidProxyParam = "mdt3"
)

// AndroidSpiderError is why the device's own DEX engine did not run a site.
type AndroidSpiderError struct {
	Stage  string // where it stopped: loading, init, call, timeout, quarantine, process, ...
	Reason string // the exception's class, or what was wrong with the JAR
}

func (e *AndroidSpiderError) Error() string {
	msg := ErrUnsupportedType3.Error() + " (android " + e.Stage
	if e.Reason != "" && e.Reason != e.Stage {
		msg += ": " + e.Reason
	}
	return msg + ")"
}

func (e *AndroidSpiderError) Is(target error) bool { return target == ErrUnsupportedType3 }

type androidSpider struct {
	rpc    NativeSpiderRPC
	online func() bool
	proxy  func(*http.Request) (*url.URL, error)
	mu     sync.Mutex
	closed bool
	sites  map[[4]string]androidResult
}

type androidResult struct {
	err   *AndroidSpiderError // nil when the site worked
	until time.Time           // no further call before then
}

// DexSpider reports whether a type-3 site names a Java spider class in a
// JAR, the only kind an Android DEX engine runs; a script path or URL api
// (drpy .js, .py) needs the desktop engine.
func DexSpider(api, jar string) bool {
	api = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(api), "csp_"), "com.github.catvod.spider.")
	return strings.TrimSpace(jar) != "" && api != "" && !strings.ContainsAny(api, "./:?#")
}

func androidKey(s Site) [4]string { return [4]string{s.Jar, s.API, s.Key, s.Ext} }

// SetAndroidSpider installs a fallback without changing the desktop endpoint.
// Removing it cancels active calls and drops the native class loader cache.
func (c *Client) SetAndroidSpider(rpc NativeSpiderRPC, online func() bool) {
	m := c.companion()
	m.mu.Lock()
	old := m.android
	m.android = nil
	if rpc != nil {
		m.android = &androidSpider{rpc: rpc, online: online, proxy: c.proxyFor, sites: make(map[[4]string]androidResult)}
	}
	m.mu.Unlock()
	if old != nil {
		old.mu.Lock()
		old.closed = true
		old.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), companionCancelWait)
		defer cancel()
		_, _ = old.rpc(ctx, "/spider/reset", struct{}{})
	}
}

func (c *Client) androidSpider() *androidSpider {
	m := c.companion()
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.android
}

// AndroidSite reports only observed results. Unknown sites are still candidates.
func (c *Client) AndroidSite(s Site) (works, needsDesktop bool) {
	if s.Type != SiteSpider {
		return false, false
	}
	m := c.companion()
	m.mu.Lock()
	a, healthy := m.android, m.extHealthy
	m.mu.Unlock()
	if a == nil || healthy && a.online() {
		return false, false
	}
	return a.result(s)
}

// AndroidFailure is why s last failed on the device's own engine, or nil.
func (c *Client) AndroidFailure(s Site) *AndroidSpiderError {
	a := c.androidSpider()
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sites[androidKey(s)].err
}

func (a *androidSpider) result(s Site) (works, failed bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, seen := a.sites[androidKey(s)]
	return seen && r.err == nil, r.err != nil && time.Now().Before(r.until)
}

// jarProxy is the proxy MyTV's settings give the JAR's download, or "".
func (a *androidSpider) jarProxy(jar string) string {
	ref, _, _ := strings.Cut(jar, ";")
	req, err := http.NewRequest(http.MethodGet, strings.TrimSpace(ref), nil)
	if err != nil {
		return ""
	}
	if u, err := a.proxy(req); err == nil && u != nil {
		return u.String()
	}
	return ""
}

func (a *androidSpider) call(ctx context.Context, site Site, method string, fields map[string]string) ([]byte, error) {
	a.mu.Lock()
	last, closed := a.sites[androidKey(site)], a.closed
	a.mu.Unlock()
	if last.err != nil && time.Now().Before(last.until) {
		return nil, last.err
	}
	ctx, cancel := context.WithTimeout(ctx, androidCallLimit)
	defer cancel()
	deadline, _ := ctx.Deadline()
	id := newRPCID()
	if closed || ctx.Err() != nil {
		return nil, ErrUnsupportedType3
	}
	// The device gives up first, so that its reply can tell a JAR still
	// loading from a spider that hangs.
	remain := time.Until(deadline)
	params := spiderParams(site, method, fields, id, remain-min(remain/10, 500*time.Millisecond))
	params["proxy"] = a.jarProxy(site.Jar)
	data, err := a.rpc(ctx, "/spider/call", params)
	if ctx.Err() != nil {
		go func() {
			stop, done := context.WithTimeout(context.Background(), companionCancelWait)
			defer done()
			_, _ = a.rpc(stop, "/spider/cancel", map[string]string{"rpcId": id})
		}()
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, ctx.Err()
		}
	} else if err != nil {
		// A reconnecting bridge says nothing about the JAR.
		log.Printf("tvbox: local T3 %s %s: %v", site.Name, method, err)
		return nil, &AndroidSpiderError{Stage: "bridge", Reason: err.Error()}
	}
	var rep spiderReply
	var failed *AndroidSpiderError
	switch {
	case err != nil:
		failed = &AndroidSpiderError{Stage: "timeout"}
	case json.Unmarshal(data, &rep) != nil:
		failed = &AndroidSpiderError{Stage: "reply"}
	case rep.Code.v != 0 || len(rep.Data) == 0:
		failed = &AndroidSpiderError{Stage: firstNonEmpty(string(rep.Stage), "reply"), Reason: string(rep.Error)}
	}
	until := time.Now().Add(time.Minute)
	if failed != nil {
		log.Printf("tvbox: local T3 %s %s: %v", site.Name, method, failed)
		switch failed.Stage {
		case "busy", "cancel", "loading": // not the site's doing: the next call may work
			until = time.Time{}
		}
	}
	a.mu.Lock()
	if len(a.sites) >= 512 {
		clear(a.sites)
	}
	a.sites[androidKey(site)] = androidResult{failed, until}
	a.mu.Unlock()
	if failed != nil {
		return nil, failed
	}
	return rep.payload(site)
}
