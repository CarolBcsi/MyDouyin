package plugin

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"douyin/internal/netproxy"
)

// dongpianBehindProxy opens the bundled 懂片帝 on a host that does not resolve,
// so only a proxy reaches it, as on a phone whose network needs one.
func dongpianBehindProxy(t *testing.T, proxyURL string) Instance {
	t.Helper()
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	t.Cleanup(func() { _ = netproxy.SetRuntimeSystemProxy("") })
	reg, err := NewRegistry(RegistryOptions{PluginsDir: t.TempDir(), ProfileDir: t.TempDir(), ProxyURL: proxyURL})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	inst, err := reg.Open("dongpian")
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Reconfigure(RuntimeConfig{
		BaseURL:    "http://dongpian.invalid",
		ProfileDir: t.TempDir(),
		ProxyURL:   proxyURL,
		Direct:     inst.Manifest().DefaultDirect(proxyURL),
	}); err != nil {
		t.Fatal(err)
	}
	return inst
}

func deadProxyURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return "http://" + ln.Addr().String()
}

func dongpianDetailProxy(t *testing.T, hits *atomic.Int32) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"av_mengxiang","title":"梦响年代"}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestDongpianUsesSystemProxyWhenOverseasProxyIsDead(t *testing.T) {
	var hits atomic.Int32
	inst := dongpianBehindProxy(t, deadProxyURL(t))
	if err := netproxy.SetRuntimeSystemProxy(dongpianDetailProxy(t, &hits)); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second finds the overseas proxy already marked dead
		det, err := inst.Detail(context.Background(), "av_mengxiang")
		if err != nil {
			t.Fatalf("Detail with a dead overseas proxy and a live system one: %v", err)
		}
		if det.Card.Title != "梦响年代" {
			t.Fatalf("Detail = %+v", det)
		}
	}
	if hits.Load() != 2 {
		t.Fatalf("system proxy hits = %d, want 2", hits.Load())
	}
}

func TestDongpianPrefersLiveOverseasProxy(t *testing.T) {
	var overseas, system atomic.Int32
	inst := dongpianBehindProxy(t, dongpianDetailProxy(t, &overseas))
	if err := netproxy.SetRuntimeSystemProxy(dongpianDetailProxy(t, &system)); err != nil {
		t.Fatal(err)
	}
	if _, err := inst.Detail(context.Background(), "av_mengxiang"); err != nil {
		t.Fatal(err)
	}
	if overseas.Load() != 1 || system.Load() != 0 {
		t.Fatalf("overseas=%d system=%d, want 1 and 0", overseas.Load(), system.Load())
	}
}

func TestDongpianReportsFailureWhenNoRouteWorks(t *testing.T) {
	inst := dongpianBehindProxy(t, deadProxyURL(t))
	if err := netproxy.SetRuntimeSystemProxy(deadProxyURL(t)); err != nil {
		t.Fatal(err)
	}
	_, err := inst.Detail(context.Background(), "av_mengxiang")
	if err == nil || !strings.Contains(err.Error(), "dongpian.invalid") {
		t.Fatalf("err = %v, want the direct attempt's", err)
	}
}
