package plugin

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"douyin/internal/netproxy"
)

func dialHostTo(t *testing.T, targetHost string, srv *httptest.Server) func(context.Context, string, string) (net.Conn, error) {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url %q: %v", srv.URL, err)
	}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		if host, _, splitErr := net.SplitHostPort(addr); splitErr == nil && strings.EqualFold(host, targetHost) {
			return d.DialContext(ctx, network, u.Host)
		}
		return d.DialContext(ctx, network, addr)
	}
}

func startForwardProxy(t *testing.T, onHit func()) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if onHit != nil {
			onHit()
		}
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"via":"proxy","echo":` + string(body) + `}`))
			return
		}
		_, _ = io.WriteString(w, "via-proxy")
	}))
	t.Cleanup(srv.Close)
	return srv, srv.URL
}

func TestSystemPolicyPluginFallsBackToDirectAfterProxyShutdown(t *testing.T) {
	t.Setenv("no_proxy", "*") // leave out the system proxy of the machine running this
	var directHits atomic.Int32
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"via":"direct","echo":` + string(body) + `}`))
			return
		}
		_, _ = io.WriteString(w, "via-direct")
	}))
	defer directSrv.Close()

	var proxyHits atomic.Int32
	proxySrv, proxyURL := startForwardProxy(t, func() { proxyHits.Add(1) })

	m := Manifest{
		ID: "dongpian",
		Network: NetworkPolicy{
			BaseURL:      "http://dongpian.example",
			ProxyPolicy:  "system",
			AllowedHosts: []string{"dongpian.example"},
		},
	}
	h, err := newPluginNetHost(m, RuntimeConfig{
		BaseURL:  "http://dongpian.example",
		ProxyURL: proxyURL,
		Direct:   m.DefaultDirect(proxyURL),
	}, nil)
	if err != nil {
		t.Fatalf("newPluginNetHost: %v", err)
	}
	defer h.close()
	h.deadProxyTTL = 60 * time.Millisecond
	dialFn := dialHostTo(t, "dongpian.example", directSrv)
	h.tr.DialContext = dialFn
	h.h1.DialContext = dialFn

	// 1. While the proxy is running, requests go through the proxy.
	resp, err := h.client.Get("http://dongpian.example/home")
	if err != nil {
		t.Fatalf("GET via live proxy: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "via-proxy" || proxyHits.Load() != 1 || directHits.Load() != 0 {
		t.Fatalf("before shutdown: body=%q proxyHits=%d directHits=%d", body, proxyHits.Load(), directHits.Load())
	}

	// 2. User quits the proxy software; the saved ProxyURL now refuses connections.
	proxySrv.Close()

	// GET API call must transparently fall back to direct.
	resp, err = h.client.Get("http://dongpian.example/home")
	if err != nil {
		t.Fatalf("GET after proxy shutdown failed: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "via-direct" {
		t.Fatalf("GET after proxy shutdown body = %q, want via-direct", body)
	}

	// POST with JSON body must also replay cleanly directly when proxy is refused.
	postReq, err := http.NewRequest(http.MethodPost, "http://dongpian.example/api/search", strings.NewReader(`{"q":"film"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err = h.client.Do(postReq)
	if err != nil {
		t.Fatalf("POST after proxy shutdown failed: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != `{"via":"direct","echo":{"q":"film"}}` {
		t.Fatalf("POST after proxy shutdown body = %q", body)
	}

	// MediaClient must also fall back to direct after proxy shutdown.
	resp, err = h.mediaClient.Get("http://dongpian.example/stream.m3u8")
	if err != nil {
		t.Fatalf("MediaClient GET after proxy shutdown failed: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "via-direct" {
		t.Fatalf("MediaClient body = %q, want via-direct", body)
	}
	if directHits.Load() != 3 {
		t.Fatalf("directHits = %d, want 3", directHits.Load())
	}

	// 3. When a new proxy is configured (or after deadProxyTTL expires), proxy resumes.
	var proxy2Hits atomic.Int32
	_, proxy2URL := startForwardProxy(t, func() { proxy2Hits.Add(1) })
	if err := h.applyConfig(RuntimeConfig{
		BaseURL:  "http://dongpian.example",
		ProxyURL: proxy2URL,
		Direct:   m.DefaultDirect(proxy2URL),
	}); err != nil {
		t.Fatalf("applyConfig: %v", err)
	}
	resp, err = h.client.Get("http://dongpian.example/home")
	if err != nil {
		t.Fatalf("GET via restarted proxy: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "via-proxy" || proxy2Hits.Load() != 1 {
		t.Fatalf("after proxy restart: body=%q proxy2Hits=%d", body, proxy2Hits.Load())
	}
}

func TestSystemPolicyPluginFallsBackFromStaleSystemProxyInJSFetch(t *testing.T) {
	t.Parallel()
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"sections":[{"id":"rec","title":"推荐","cards":[{"id":"v1","title":"直连成功"}]}]}`)
	}))
	defer directSrv.Close()

	// Allocate and immediately close a loopback listener to simulate an exited system proxy.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadProxy := "http://" + ln.Addr().String()
	_ = ln.Close()

	if err := netproxy.SetRuntimeSystemProxy(deadProxy); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = netproxy.SetRuntimeSystemProxy("") })

	m := Manifest{
		ID:    "dongpian_test_1305",
		Name:  "Dongpian1305",
		Entry: "plugin.ts",
		Network: NetworkPolicy{
			BaseURL:      "http://dongpian.example",
			ProxyPolicy:  "system",
			AllowedHosts: []string{"dongpian.example"},
		},
		Capabilities: []string{CapHome},
	}
	src := `export async function homeFeed(_cursor: string) {
		const resp = await fetch("http://dongpian.example/home");
		if (!resp.ok) throw new Error("http " + resp.status);
		return await resp.json();
	}`
	compiled, err := compilePluginFS(m, fstest.MapFS{
		"plugin.ts": &fstest.MapFile{Data: []byte(src)},
	})
	if err != nil {
		t.Fatalf("compilePluginFS: %v", err)
	}
	inst, err := newScriptInstance(m, RuntimeConfig{
		BaseURL: "http://dongpian.example",
		Direct:  m.DefaultDirect(""),
	}, nil, compiled)
	if err != nil {
		t.Fatalf("newScriptInstance: %v", err)
	}
	defer inst.Close()
	dialFn := dialHostTo(t, "dongpian.example", directSrv)
	inst.net.tr.DialContext = dialFn
	inst.net.h1.DialContext = dialFn

	feed, err := inst.HomeFeed(context.Background(), "")
	if err != nil {
		t.Fatalf("inst.HomeFeed with stale system proxy failed: %v", err)
	}
	if len(feed.Sections) != 1 || len(feed.Sections[0].Cards) != 1 || feed.Sections[0].Cards[0].Title != "直连成功" {
		t.Fatalf("unexpected HomeFeed: %+v", feed)
	}
}

func TestProxyPolicyPluginDoesNotSilentlyBypassDeadProxy(t *testing.T) {
	t.Parallel()
	var directHits atomic.Int32
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		directHits.Add(1)
		_, _ = io.WriteString(w, "should-not-hit")
	}))
	defer directSrv.Close()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadProxy := "http://" + ln.Addr().String()
	_ = ln.Close()

	m := Manifest{
		ID: "twitter",
		Network: NetworkPolicy{
			BaseURL:      "http://overseas.example",
			ProxyPolicy:  "proxy",
			AllowedHosts: []string{"overseas.example"},
		},
	}
	h, err := newPluginNetHost(m, RuntimeConfig{
		BaseURL:  "http://overseas.example",
		ProxyURL: deadProxy,
		Direct:   m.DefaultDirect(deadProxy),
	}, nil)
	if err != nil {
		t.Fatalf("newPluginNetHost: %v", err)
	}
	defer h.close()
	h.tr.DialContext = dialHostTo(t, "overseas.example", directSrv)

	if _, err := h.client.Get("http://overseas.example/timeline"); err == nil {
		t.Fatal("proxyPolicy=proxy must fail when proxy is unreachable instead of silently bypassing it")
	}
	if directHits.Load() != 0 {
		t.Fatalf("proxyPolicy=proxy hit direct server %d times, want 0", directHits.Load())
	}
}
