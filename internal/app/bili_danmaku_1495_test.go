package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"douyin/internal/bili"
)

func TestBiliDanmakuPaintsFallbackInBothLayouts1495(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/x/v1/dm/list.so" && r.URL.Query().Get("oid") == "3001" {
			fmt.Fprint(w, `<i><d p="9.5,5,25,65280,0,0,h,1">绿色弹幕测试</d></i>`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	client := bili.New(bili.Config{BaseURL: srv.URL})
	a, tt := newBiliPlayingApp(t, &stubBiliService{danmakuFn: client.Danmaku})
	a.now = tt.Now
	bp := a.bili.player
	waitUntil(t, a, tt, "video and danmaku", func() bool { return bp.pl.vp != nil && bp.dmLoaded })
	fp := bp.pl.vp.(*fakeHGVideoPlayer)
	fp.mu.Lock()
	fp.pos, fp.playing = 10*time.Second, true
	fp.mu.Unlock()
	bp.paused = false
	greenPixels := func() int {
		tt.Frame()
		img := tt.Image()
		n := 0
		for i := 0; i < len(img.Pix); i += 4 {
			if img.Pix[i] < 60 && img.Pix[i+1] > 140 && img.Pix[i+2] < 60 {
				n++
			}
		}
		return n
	}
	for _, layout := range []string{"classic", "immersive"} {
		a.biliWatchLayout = layout
		tt.Frame()
		// The floating top bar covers the first pinned lane until it hides.
		tt.Move(400, 300)
		tt.Advance(biliImmTopBarHideDelay + 300*time.Millisecond)
		on := greenPixels()
		a.biliShortcutDanmaku()
		off := greenPixels()
		a.biliShortcutDanmaku()
		if on < off+20 || greenPixels() < off+20 {
			t.Errorf("%s: green pixels with danmaku on=%d off=%d", layout, on, off)
		}
	}
}
