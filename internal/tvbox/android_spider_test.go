package tvbox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"
)

func TestAndroidSpiderDesktopPriority(t *testing.T) {
	ctx := context.Background()
	c := newCompanionClient(t, Config{})
	if _, err := c.Home(ctx, spiderSite); !errors.Is(err, ErrUnsupportedType3) {
		t.Fatalf("default: %v", err)
	}
	desktop := newFakeCompanion(t)
	c.ConfigureCompanion("", "", desktop.srv.URL)
	online, calls := true, 0
	c.SetAndroidSpider(func(ctx context.Context, path string, params any) (json.RawMessage, error) {
		if path != "/spider/call" {
			t.Fatalf("unexpected %s", path)
		}
		p := params.(map[string]string)
		ms, _ := strconv.Atoi(p["timeoutMs"])
		if ms <= 15000 || ms >= 40000 || p["rpcId"] == "" || p["jar"] != spiderSite.Jar || p["wd"] != "电影" {
			t.Fatalf("call: %v", p)
		}
		calls++
		return json.RawMessage(`{"code":0,"data":"{\"list\":[{\"vod_id\":\"local\",\"vod_name\":\"电影\"}]}"}`), nil
	}, func() bool { return online })
	search := func(want string) {
		t.Helper()
		got, err := c.Search(ctx, spiderSite, "电影", 1)
		if err != nil || len(got.Items) != 1 || got.Items[0].ID != want {
			t.Fatalf("want %s: %v, %v", want, got, err)
		}
	}
	search("s1")
	bad := spiderSite
	bad.Key = "broken"
	if _, err := c.Search(ctx, bad, "电影", 1); err == nil || calls != 0 {
		t.Fatalf("desktop error replayed: %v, calls %d", err, calls)
	}
	online = false
	search("local")
	online = true
	search("s1")
	desktop.srv.Close()
	search("local") // previously healthy desktop disappeared
	missing := httptest.NewServer(http.NotFoundHandler())
	defer missing.Close()
	c.ConfigureCompanion("", "", missing.URL)
	search("local")
	if calls != 3 {
		t.Fatal(calls)
	}
}

// The device's reason survives to the caller, and a JAR still loading does
// not keep the next call away.
func TestAndroidSpiderKeepsFailureReason(t *testing.T) {
	c := newCompanionClient(t, Config{ProxyURL: "socks5://127.0.0.1:1080", ProxyMode: ProxyEnabled})
	reply, calls := `{"code":1,"stage":"loading","error":"loading"}`, 0
	c.SetAndroidSpider(func(_ context.Context, _ string, params any) (json.RawMessage, error) {
		calls++
		if p := params.(map[string]string)["proxy"]; p != "socks5://127.0.0.1:1080" {
			t.Errorf("proxy %q", p)
		}
		return json.RawMessage(reply), nil
	}, func() bool { return false })
	site := spiderSite
	site.Jar = "https://example.org/spider.jar;md5;"
	home := func(stage, reason string) {
		t.Helper()
		_, err := c.Home(context.Background(), site)
		var why *AndroidSpiderError
		if !errors.Is(err, ErrUnsupportedType3) || !errors.As(err, &why) || why.Stage != stage || why.Reason != reason {
			t.Fatalf("want %s %s: %v", stage, reason, err)
		}
	}
	home("loading", "loading")
	if works, failed := c.AndroidSite(site); works || failed {
		t.Fatalf("loading site: works %v, failed %v", works, failed)
	}
	reply = `{"code":1,"stage":"init","error":"java.lang.NoSuchMethodError"}`
	home("init", "java.lang.NoSuchMethodError")
	before := calls
	home("init", "java.lang.NoSuchMethodError") // remembered, not run again
	if calls != before {
		t.Fatalf("failed site ran again")
	}
}

// A paired desktop that is offline must not be sent the loopback streams the
// device's own engine serves.
func TestAndroidSpiderLoopbackStaysOnDevice(t *testing.T) {
	c := newCompanionClient(t, Config{})
	c.ConfigureCompanion("", "", "http://192.168.1.9:8080/engine")
	relayed := func(raw string) bool {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return c.companion().relayURL(u) != nil
	}
	const plain, own = "http://127.0.0.1:9978/proxy?do=x", "http://127.0.0.1:9978/proxy?mdt3=1&do=x"
	if !relayed(plain) {
		t.Fatal("desktop's stream not relayed")
	}
	online := true
	c.SetAndroidSpider(func(context.Context, string, any) (json.RawMessage, error) { return nil, nil }, func() bool { return online })
	if !relayed(plain) || relayed(own) {
		t.Fatal("online desktop: want only its own streams relayed")
	}
	if online = false; relayed(plain) {
		t.Fatal("stream sent to an offline desktop")
	}
}

func TestAndroidSpiderCancelDoesNotBlacklistSite(t *testing.T) {
	c := newCompanionClient(t, Config{})
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	cancelled := make(chan string, 1)
	var id string
	c.SetAndroidSpider(func(ctx context.Context, path string, params any) (json.RawMessage, error) {
		p := params.(map[string]string)
		if path == "/spider/cancel" {
			cancelled <- p["rpcId"]
			return nil, nil
		}
		id = p["rpcId"]
		stop()
		<-ctx.Done()
		return nil, ctx.Err()
	}, func() bool { return false })
	if _, err := c.Home(ctx, spiderSite); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case got := <-cancelled:
		if got != id || id == "" {
			t.Fatal("cancel id mismatch")
		}
	case <-time.After(time.Second):
		t.Fatal("no cancellation")
	}
	if _, failed := c.AndroidSite(spiderSite); failed {
		t.Fatal("cancelled site was marked unsupported")
	}
}
