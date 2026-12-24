package media

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// expiringCDN serves a DASH video whose addresses carry a ?sig=: refuse says
// how one it no longer takes is answered.
type expiringCDN struct {
	srv    *httptest.Server
	sig    atomic.Int32 // the signature taken now
	asks   atomic.Int32 // how often the service was asked for addresses
	refuse func(w http.ResponseWriter, r *http.Request)
	fail   error // the service's answer, when set
}

func (c *expiringCDN) addresses() DASHAddresses {
	u := func(kind string) []string {
		return []string{fmt.Sprintf("%s/%s?sig=%d", c.srv.URL, kind, c.sig.Load())}
	}
	return DASHAddresses{Video: u("v"), Audio: u("a")}
}

func newExpiringPlan(t *testing.T, accel bool, refuse func(w http.ResponseWriter, r *http.Request)) (*expiringCDN, *dashPlan) {
	t.Helper()
	video, vi, vx := buildBigDASHVideo(8, 300<<10)
	_, audio, _, _, ai, ax := buildSynthDASHFiles()
	c := &expiringCDN{refuse: refuse}
	v, _ := accelHost(t, video, func(w http.ResponseWriter, r *http.Request) bool { return c.gate(w, r) })
	a, _ := accelHost(t, audio, func(w http.ResponseWriter, r *http.Request) bool { return c.gate(w, r) })
	mux := http.NewServeMux()
	mux.Handle("/v", v.Config.Handler)
	mux.Handle("/a", a.Config.Handler)
	c.srv = httptest.NewServer(mux)
	t.Cleanup(c.srv.Close)
	first := c.addresses()
	src := &DASHSource{
		Video:          DASHTrack{URLs: first.Video, InitRange: vi, IndexRange: vx},
		Audio:          &DASHTrack{URLs: first.Audio, InitRange: ai, IndexRange: ax},
		ForceMuxedFMP4: true,
		Refresh: func(context.Context) (DASHAddresses, error) {
			c.asks.Add(1)
			return c.addresses(), c.fail
		},
	}
	if accel {
		src.Accel = NewDASHAccel(DASHAccelConfig{Nodes: map[string]DASHNodeStat{}})
		t.Cleanup(src.Accel.Close)
	}
	p, err := newDASHPlan(t.Context(), c.srv.Client(), src, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, p
}

func (c *expiringCDN) gate(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Query().Get("sig") == fmt.Sprint(c.sig.Load()) {
		return false
	}
	c.refuse(w, r)
	return true
}

func servePlan(p *dashPlan, ctx context.Context, leaf string) int {
	w := httptest.NewRecorder()
	p.serve(ctx, w, httptest.NewRequest("GET", "/"+leaf, nil).WithContext(ctx), leaf)
	return w.Code
}

func refuse403(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, "expired", http.StatusForbidden)
}

// #1427: a long video's addresses came to fail, and only opening it again
// brought new ones. The segment asked for next now comes from new addresses.
func TestDASHGoesOnWithNewAddressesOnceItsOwnFail(t *testing.T) {
	t.Parallel()
	for _, accel := range []bool{false, true} {
		t.Run(fmt.Sprintf("accel=%v", accel), func(t *testing.T) {
			c, p := newExpiringPlan(t, accel, refuse403)
			if code := servePlan(p, t.Context(), "vseg_0.m4s"); code != http.StatusOK || c.asks.Load() != 0 {
				t.Fatalf("before: HTTP %d, asked %d times", code, c.asks.Load())
			}
			c.sig.Add(1)
			// Picture and sound, which fail together, share one ask.
			codes := make(chan int, 2)
			for _, leaf := range []string{"vseg_4.m4s", "audio.ts"} {
				go func() { codes <- servePlan(p, t.Context(), leaf) }()
			}
			for range 2 {
				if code := <-codes; code != http.StatusOK {
					t.Fatalf("after the addresses failed: HTTP %d", code)
				}
			}
			if n := c.asks.Load(); n != 1 {
				t.Fatalf("asked for addresses %d times, want 1", n)
			}
		})
	}
}

// A service that has nothing better is not asked at each of the player's tries.
func TestDASHAsksForAddressesNoMoreThanEvery10s(t *testing.T) {
	t.Parallel()
	c, p := newExpiringPlan(t, false, refuse403)
	c.sig.Add(1)
	c.fail = errors.New("service down")
	for range 5 {
		if code := servePlan(p, t.Context(), "vseg_2.m4s"); code != http.StatusBadGateway {
			t.Fatalf("HTTP %d, want 502", code)
		}
	}
	if n := c.asks.Load(); n != 1 {
		t.Fatalf("asked %d times within 10 s", n)
	}
	c.fail = nil
	p.addresses.asked = time.Now().Add(-dashReaddressEvery)
	if code := servePlan(p, t.Context(), "vseg_2.m4s"); code != http.StatusOK || c.asks.Load() != 2 {
		t.Fatalf("10 s later: HTTP %d, asked %d times", code, c.asks.Load())
	}
}

// #1427: addresses may still work, but hang or trickle: the video slows down
// or shows a picture at a time without anything failing.
func TestDASHReplacesAddressesSlowerThanTheVideo(t *testing.T) {
	old := dashPaceMin
	dashPaceMin = 150 * time.Millisecond
	t.Cleanup(func() { dashPaceMin = old })
	for _, accel := range []bool{false, true} {
		t.Run(fmt.Sprintf("accel=%v", accel), func(t *testing.T) {
			t.Parallel()
			c, p := newExpiringPlan(t, accel, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
			p.video.sidx.Timescale *= 1000 // a subsegment plays 1 ms, so dashPaceMin counts
			c.sig.Add(1)
			ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
			defer cancel()
			if code := servePlan(p, ctx, "vseg_5.m4s"); code != http.StatusOK || c.asks.Load() != 1 {
				t.Fatalf("HTTP %d, asked %d times", code, c.asks.Load())
			}

			// New addresses no faster are not replaced again right away.
			c.sig.Add(1)
			ctx, cancel = context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			servePlan(p, ctx, "vseg_7.m4s")
			if n := c.asks.Load(); n != 1 {
				t.Fatalf("asked %d times within a minute", n)
			}
		})
	}
}
