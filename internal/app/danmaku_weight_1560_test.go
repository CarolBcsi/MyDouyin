package app

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
)

// 弹幕字体粗细: what was saved before, 500 or 700 or nothing, draws as it did;
// each weight picked in 设置 or in 弹幕设置 draws bullet comments in it, and is kept.
func TestDanmakuWeight1560(t *testing.T) {
	t.Parallel()
	for saved, want := range map[int]int{0: 700, 700: 700, 500: 500, 400: 400, 600: 600, 123: 700} {
		if got := normalizeDanmakuStyle(danmakuStyle{Weight: saved}).Weight; got != want {
			t.Errorf("saved %d draws in %d, want %d", saved, got, want)
		}
	}

	p := stub("推荐", 1)
	p.list[0].v = dy.Video{ID: "v", Author: "作者", Duration: time.Minute}
	ready(t, p.list[0])
	a := withRoots(&app{pages: []*page{p}})
	a.loadSettings(wave12TempSettings(t))
	a.volume = 0
	tt := newTester(a)
	tt.Frame()
	a.openSettings(settingsWatch)
	tt.Frame()
	tvClickScrolled(t, a, tt, "较粗")
	tt.Frame()
	if got := a.danmakuStyle().Weight; got != 600 {
		t.Fatalf("较粗 in 设置: %d", got)
	}
	a.settingsOpen = false
	tt.Frame()

	if err := tt.Click("弹幕设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, ch := range dmWeightChoices {
		if ch.val != a.danmakuStyle().Weight {
			if err := tt.Click("粗细：" + ch.label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}
		a.danmakuText("弹幕")
		if a.danmakuStyle().Weight != ch.val || a.dmShapes.get(emojiKey{text: "弹幕", size: dmSize, weight: ch.val}, dmStrokeThick) == nil {
			t.Fatalf("%s draws in %d", ch.label, a.danmakuStyle().Weight)
		}
	}
	if err := tt.Click("粗细：常规"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	flushTestSettings(t, a)
	raw, err := os.ReadFile(a.settingsFile)
	next := &app{}
	next.loadSettings(a.settingsFile)
	if err != nil || !strings.Contains(string(raw), fmt.Sprintf(`"danmakuWeight": %d`, 400)) || next.danmakuStyle().Weight != 400 {
		t.Fatalf("not kept: %v, read back %d", err, next.danmakuStyle().Weight)
	}
}
