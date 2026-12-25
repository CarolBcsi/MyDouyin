package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
)

const pipThroughAcc = "Ctrl+Alt+X"

// #1523: 红果's 小窗 has 鼠标穿透 in its bar. On, the bar is out of the way
// and Ctrl + Alt + X, taken from other apps only while 小窗 is open, turns it
// off again.
func TestPipThrough1523Hongguo(t *testing.T) {
	t.Parallel()
	svc := &playerStubHGService{resolveFn: func(_ context.Context, id string) (hg.Playback, error) {
		return hg.Playback{EpisodeID: id, Duration: time.Minute, ExpiresAt: time.Now().Add(time.Hour),
			Streams: []hg.Stream{{Definition: "720p", Codec: "h264", URL: "https://cdn.example/" + id + ".mp4"}}}, nil
	}}
	a, tt, _, _ := newHGPlayerTestEnv(t, svc, time.Minute)
	host := newFakeGlobalShortcutHost()
	a.globalKeys = host
	a.switchMode(modeHongguo)
	a.hgOpenPlayer(hg.Series{ID: "through", Title: "穿透短剧"}, []hg.Episode{{ID: "1", Index: 1}, {ID: "2", Index: 2}}, 0)
	hp := a.hg.player
	waitUntil(t, a, tt, "first episode", func() bool { return hp.pl.vp != nil && !hp.loading })
	if len(host.callbacks) != 0 {
		t.Fatalf("a key taken before 小窗 opened: %v", host.callbacks)
	}

	a.setPip(true)
	key := host.callbacks[pipThroughAcc]
	if key == nil {
		t.Fatalf("小窗 open without %s: %v", pipThroughAcc, host.callbacks)
	}
	pt := newPipTester(a, 480, 270)
	pt.Move(240, 100)
	pt.Frame()
	shot(t, pt, "pip-through-button.png")
	if err := pt.Click(a.pipThroughLabel()); err != nil {
		t.Fatalf("%v; shown %q", err, pt.Texts())
	}
	pt.Frame()
	if _, bar := pt.Find("回到主窗口"); !a.pipThrough.on || bar || !pt.HasText("鼠标穿透已开启，按 "+a.bound(actPipThrough).name+" 恢复") {
		t.Fatalf("鼠标穿透 clicked: on %v, bar still there %v, shown %q", a.pipThrough.on, bar, pt.Texts())
	}
	shot(t, pt, "pip-through-on.png")
	tt.Frame()
	if _, ok := tt.Find("关闭鼠标穿透"); !ok {
		t.Fatalf("no way back in the main window: %q", tt.Texts())
	}

	key()
	pt.Frame()
	if _, bar := pt.Find("回到主窗口"); a.pipThrough.on || !bar || !pt.HasText("鼠标穿透已关闭") {
		t.Fatalf("%s again: on %v, bar %v, shown %q", pipThroughAcc, a.pipThrough.on, bar, pt.Texts())
	}

	key()
	a.setPip(false)
	if a.pipThrough.on || len(host.callbacks) != 0 {
		t.Fatalf("小窗 closed: still on %v, keys %v", a.pipThrough.on, host.callbacks)
	}
	a.setPip(true)
	if a.pipThrough.on || host.callbacks[pipThroughAcc] == nil {
		t.Fatalf("the next 小窗: on %v, keys %v; want it taking the mouse, with its key", a.pipThrough.on, host.callbacks)
	}
}

// #1523: 鼠标穿透 is never on without a key to turn it off.
func TestPipThrough1523NeedsItsKey(t *testing.T) {
	t.Parallel()
	host := newFakeGlobalShortcutHost()
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}, globalKeys: host})
	ready(t, a.feed.list[0])
	a.setKeyBindings(defaultBindings)
	host.reject[pipThroughAcc] = true
	a.setPip(true)
	pt := newPipTester(a, 480, 270)
	a.togglePipThrough()
	pt.Frame()
	if a.pipThrough.on || !pt.HasText("穿透快捷键被别的程序占用，先换一个") || a.keyNote(actPipThrough) != "这个键被别的程序占用了，换一个" {
		t.Fatalf("key held by another app: on %v, note %q, shown %q", a.pipThrough.on, a.keyNote(actPipThrough), pt.Texts())
	}

	delete(host.reject, pipThroughAcc) // the other app quit
	a.togglePipThrough()
	if !a.pipThrough.on || host.callbacks[pipThroughAcc] == nil {
		t.Fatalf("key free again: on %v, keys %v", a.pipThrough.on, host.callbacks)
	}

	a.bindKey(actPipThrough, 0, keyCombo{ui.Ctrl | ui.Alt, ui.KeyT})
	if !a.pipThrough.on || host.callbacks["Ctrl+Alt+T"] == nil || host.callbacks[pipThroughAcc] != nil {
		t.Fatalf("key changed while on: on %v, keys %v", a.pipThrough.on, host.callbacks)
	}
	a.unbindKey(actPipThrough, 0)
	if a.pipThrough.on || len(host.callbacks) != 0 {
		t.Fatalf("key taken away while on: on %v, keys %v", a.pipThrough.on, host.callbacks)
	}
	a.togglePipThrough()
	pt.Frame()
	if a.pipThrough.on || !pt.HasText("先给「小窗鼠标穿透」设快捷键") {
		t.Fatalf("no key: on %v, shown %q", a.pipThrough.on, pt.Texts())
	}
}

// #1523: a Ctrl + Alt + X someone already gave 老板键 stays 老板键's, and
// 交换 between the two works with 小窗 open.
func TestPipThrough1523YieldsToAKeySetBefore(t *testing.T) {
	t.Parallel()
	b := resolveKeys(map[string]string{"boss": pipThroughAcc})
	if got := b[actBoss].combos; len(got) != 1 || len(b[actPipThrough].combos) != 0 {
		t.Fatalf("老板键 %v, 小窗鼠标穿透 %v", got, b[actPipThrough].combos)
	}

	host := newFakeGlobalShortcutHost()
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}, globalKeys: host})
	a.setKeyBindings(defaultBindings)
	a.bindKey(actBoss, 0, keyCombo{ui.Ctrl | ui.Alt, ui.KeyB})
	a.setPip(true)
	a.bindKey(actBoss, 0, keyCombo{ui.Ctrl | ui.Alt, ui.KeyX})
	if a.bossErr != "" || a.bossAcc != pipThroughAcc || a.pipThrough.acc != "Ctrl+Alt+B" {
		t.Fatalf("交换: 老板键 %q (%s), 小窗鼠标穿透 %q (%s); keys %s", a.bossAcc, a.bossErr, a.pipThrough.acc, a.pipThrough.keyErr, fmt.Sprint(host.callbacks))
	}
}
