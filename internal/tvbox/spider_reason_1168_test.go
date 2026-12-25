package tvbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const (
	pendingReply = `{"code":-1,"stage":"init","error":"站点暂不可用","detail":"站点组件尚未就绪，请稍后重试"}`
	nativeReply  = `{"code":-1,"stage":"runtime_unsupported","error":"站点暂不可用","detail":"Fish 原生库版本尚未验证，无法解密配置"}`
	homeReply    = `{"class":[{"type_id":"1","type_name":"电影"}],"list":[{"vod_id":"1","vod_name":"片"}]}`
)

// spiderEngine is a paired engine whose /spider/call answers with call.
func spiderEngine(t *testing.T, call func(r *http.Request, site string) (string, error)) *Client {
	c := newCompanionClient(t, Config{})
	c.ConfigureCompanion("", "", "http://companion.test")
	c.companionHTTP().Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		data := `{"status":"ok","code":0}`
		if r.URL.Path == "/spider/call" {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				return nil, err
			}
			var err error
			if data, err = call(r, body["siteKey"]); err != nil {
				return nil, err
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(data))}, nil
	})
	return c
}

// A home page given up on while being retried says what the engine had said,
// and one the engine gave up on is a timeout (#1168).
func TestSpiderDeadlineKeepsTheReason(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := spiderEngine(t, func(r *http.Request, _ string) (string, error) {
			if calls++; calls == 1 {
				return pendingReply, nil
			}
			<-r.Context().Done()
			return "", r.Context().Err()
		})
		_, err := c.Home(t.Context(), spiderSite)
		if err == nil || !strings.Contains(err.Error(), "尚未就绪") || calls != 2 {
			t.Fatalf("after %d calls: %v", calls, err)
		}

		c = spiderEngine(t, func(*http.Request, string) (string, error) { return `{"code":-2,"error":"timeout"}`, nil })
		if _, err := c.Home(t.Context(), spiderSite); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("the engine's own timeout: %v", err)
		}
	})
}

// A spider the engine logged as unsupported says so soon, though it calls
// itself merely not ready (#1168).
func TestSpiderPendingOnAnUnsupportedNativeLibrary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		c := spiderEngine(t, func(*http.Request, string) (string, error) { calls++; return pendingReply, nil })
		p := &companionProc{}
		p.appendLog("[FishNative] Fish 原生库版本尚未验证，无法解密配置")
		m := c.companion()
		m.proc = p
		start := time.Now()
		_, err := c.Home(t.Context(), spiderSite)
		m.proc = nil
		if err == nil || !strings.Contains(err.Error(), "原生库版本尚未验证") || !strings.Contains(err.Error(), "换用其他源") || strings.Contains(err.Error(), "尚未就绪") {
			t.Fatal(err)
		}
		if took := time.Since(start); calls != 1+spiderPendingMaxRetries || took > 10*time.Second {
			t.Fatalf("%d calls in %s", calls, took)
		}
	})
}

// 一键测速 waits for the sites' shared JAR instead of cutting its loading off
// at 5 s, over and over, and tells failures from timeouts (#1168).
func TestProbeSitesSharingAColdJar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var loaded atomic.Bool
		c := spiderEngine(t, func(r *http.Request, site string) (string, error) {
			if !loaded.Load() {
				select { // the engine drops a load whose caller hangs up
				case <-time.After(20 * time.Second):
					loaded.Store(true)
				case <-r.Context().Done():
					return "", r.Context().Err()
				}
			}
			switch site {
			case "fish":
				return nativeReply, nil
			case "slow":
				<-r.Context().Done()
				return "", r.Context().Err()
			}
			data, _ := json.Marshal(homeReply)
			return `{"code":0,"data":` + string(data) + `}`, nil
		})
		var sites []Site
		for _, key := range []string{"good", "fish", "slow"} {
			s := spiderSite
			s.Key, s.Name = key, key
			sites = append(sites, s)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		got := c.ProbeSites(ctx, sites, nil)
		if p := got[0]; !p.OK || p.LatencyMs > 1000 {
			t.Errorf("good = %+v", p)
		}
		if p := got[1]; p.OK || p.Failure != ProbeError || !strings.HasPrefix(p.Err, "站点暂不可用（Fish 原生库版本尚未验证") {
			t.Errorf("fish = %+v", p)
		}
		if p := got[2]; p.OK || p.Failure != ProbeTimeout {
			t.Errorf("slow = %+v", p)
		}

		// The test ending early leaves the JAR loading for the next one.
		loaded.Store(false)
		short, stop := context.WithTimeout(t.Context(), 12*time.Second)
		defer stop()
		for _, p := range c.ProbeSites(short, sites[:2], nil) {
			if p.OK || p.Failure == ProbeError {
				t.Errorf("before the JAR loaded: %+v", p)
			}
		}
		time.Sleep(9 * time.Second)
		if !loaded.Load() {
			t.Error("the JAR stopped loading with the test")
		}
	})
}
