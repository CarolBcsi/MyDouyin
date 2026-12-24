package app

import (
	"os"
	"strings"
	"testing"
)

// #1193: MyLive's 全部弹幕 starts on, and stays as the user last left it
// across a restart: in MyLive and in a MyLive tab opened then.
func TestMyLiveAllDanmakuKept1193(t *testing.T) {
	t.Parallel()
	first := newMyLiveTestEnv(t)
	first.a.switchMode(modeLive)
	first.settle()
	if !first.a.ml.danmakuOn {
		t.Fatal("全部弹幕 off on a first launch")
	}
	if err := first.tt.Click(tl("全部弹幕")); err != nil {
		t.Fatal(err)
	}
	first.settle()
	if first.a.ml.danmakuOn {
		t.Fatal("全部弹幕 still on after its click")
	}
	flushTestSettings(t, first.a)
	file := first.a.settingsFile
	if b, err := os.ReadFile(file); err != nil || !strings.Contains(string(b), `"liveDanmakuOff": true`) {
		t.Fatalf("settings.json does not keep 全部弹幕 off: %s %v", b, err)
	}

	restarted := func() *myLiveTestEnv {
		env := newMyLiveTestEnv(t)
		env.a.loadSettings(file)
		env.a.switchMode(modeLive)
		env.settle()
		return env
	}
	second := restarted()
	if second.a.ml.danmakuOn {
		t.Fatal("全部弹幕 back on after a restart")
	}
	second.a.setBrowserMode(true)
	if tab := second.a.openModeBrowserTab(modeLive, false); tab.ml == nil || tab.ml.danmakuOn {
		t.Fatal("a MyLive tab opened after the restart shows 全部弹幕 on")
	}

	second.a.liveSetAllDanmaku(true)
	flushTestSettings(t, second.a)
	if third := restarted(); !third.a.ml.danmakuOn {
		t.Fatal("全部弹幕 turned on again came back off")
	}
}
