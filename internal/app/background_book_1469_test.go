package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
	"douyin/internal/fq/tts"
	"douyin/internal/xm"
)

const (
	bgBookID  = "7300000000000001469"
	bgBookCh1 = "7300000000000146901"
	bgBookCh2 = "7300000000000146902"
)

// readingAloud is MyFanqie reading bgBookCh1's first paragraph aloud, with
// 喜马拉雅 there to switch to. end finishes the paragraph being read.
func readingAloud(t *testing.T) (a *app, tt *ui.Tester, svc *fakeXMService, tracker *fakeXMAudioTracker, end func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + bgBookCh1:
			fmt.Fprint(w, fqReaderHTMLChapter(bgBookID, bgBookCh1, "风起长林", "作者", "第一章", "", bgBookCh2, []string{"第一段。"}, nil))
		case "/reader/" + bgBookCh2:
			fmt.Fprint(w, fqReaderHTMLChapter(bgBookID, bgBookCh2, "风起长林", "作者", "第二章", bgBookCh1, "", []string{"甲段。", "乙段。", "丙段。"}, nil))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	a, tt = newFQTestApp(t, srv)
	newFQ := a.newFQService
	stubOfflineServices(a)
	svc, tracker = newFakeXMService(), &fakeXMAudioTracker{}
	a.newFQService, a.newXMService, a.openXMAudio = newFQ, func(xm.Config) xm.Service { return svc }, tracker.open
	a.volume = 0.8
	players := installStubTTS(a, &stubTTSProvider{id: tts.ProviderSystem}, nil)
	t.Cleanup(func() {
		a.fqClose()
		a.xmClose()
		a.biliClose()
	})

	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bgBookID, bgBookCh1, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter 1")
	a.fqTTSStartFromReader(0)
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Playing }, "reading aloud")
	return a, tt, svc, tracker, func() {
		players.mu.Lock()
		p := players.list[len(players.list)-1]
		players.mu.Unlock()
		p.triggerEnd()
	}
}

func playBili(a *app) {
	a.bili.stack = []*biliPage{{kind: biliPagePlayer}}
	a.bili.player = &biliPlayer{pl: players{vp: &fakeHGVideoPlayer{playing: true, pos: time.Second, dur: time.Hour}}}
}

func has(tt *ui.Tester, label string) bool {
	_, ok := tt.Access(label)
	return ok
}

// #1469: 番茄听书 goes on as another platform is browsed, chapter after
// chapter, with its place kept, and pauses once that platform plays.
func TestFanqieReadsOnBehindOtherModes(t *testing.T) {
	t.Parallel()
	a, tt, _, _, end := readingAloud(t)
	a.switchMode(modeBili)
	tt.Frame()
	if !a.fq.tts.state.Playing || a.fq.tts.state.Paused {
		t.Fatal("switching to MyBili stopped the audiobook")
	}
	if !has(tt, "暂停听书") || !has(tt, "回到番茄：第一章") {
		t.Fatalf("no sign of the audiobook in MyBili: %q", tt.Texts())
	}
	saveShot(t, tt, "1469-bili")

	end()
	waitFQ(t, a, tt, func() bool { st := a.fq.tts.state; return st.Playing && st.ItemID == bgBookCh2 }, "chapter 2 read behind MyBili")
	end()
	waitFQ(t, a, tt, func() bool { st := a.fq.tts.state; return st.Playing && st.ParaIdx == 1 }, "its second paragraph")
	if saved, ok := a.fq.shelfLookup(fq.BuiltinSourceID, bgBookID); !ok || saved.LastItemID != bgBookCh2 || saved.ParagraphIndex != 1 {
		t.Fatalf("saved place %+v, %v", saved, ok)
	}

	if label := trayLabels(a); !slices.Contains(label, "第二章") || !slices.Contains(label, tl("暂停")) {
		t.Fatalf("tray menu %q", label)
	}
	if s, ok := a.mediaSession(); !ok || !s.playing || s.title != "第二章" {
		t.Fatalf("media keys go to %+v, %v", s, ok)
	}

	playBili(a)
	waitFQ(t, a, tt, func() bool { tt.Frame(); return a.fq.tts.state.Paused }, "pause as MyBili plays")
	if has(tt, "继续听书") {
		t.Fatal("the audiobook offers to go on over a video that would pause it again")
	}
	a.bili.stack, a.bili.player = nil, nil
	tt.Frame()
	if err := tt.Click("继续听书"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Playing }, "resumed")

	if err := tt.Click("回到番茄：第二章"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.mode != modeFanqie || !tt.HasText("第 2 / 3 段") || has(tt, "关闭后台听书") {
		t.Fatalf("back in %v: %q", a.mode, tt.Texts())
	}

	a.switchMode(modeLive)
	tt.Frame()
	if err := tt.Click("关闭后台听书"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.fq.tts.state.Active || has(tt, "关闭后台听书") {
		t.Fatal("the audiobook went on after 关闭后台听书")
	}
}

func trayLabels(a *app) (labels []string) {
	for _, item := range a.trayMenuItems() {
		labels = append(labels, strings.TrimSpace(item.Label))
	}
	return labels
}

// By default 抖音, which plays as it opens, pauses 番茄听书 as it does 喜马拉雅.
func TestFanqieYieldsToDouyinByDefault(t *testing.T) {
	t.Parallel()
	a, tt, _, _, _ := readingAloud(t)
	a.switchMode(modeDouyin)
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Paused }, "pause for 抖音")
}

// With 听书时允许其他平台同时出声 on, neither audiobook pauses for 抖音 or a
// video, 老板键 silences both, and the two audiobooks still take turns.
func TestAudiobooksPlayAlongside(t *testing.T) {
	t.Parallel()
	a, tt, svc, tracker, _ := readingAloud(t)
	a.bookOverlap = true
	playing := func() bool { return a.fq.tts.state.Playing && !a.fq.tts.state.Paused }
	settle := func() {
		for range 3 {
			tt.Frame()
			for len(a.posted) > 0 {
				(<-a.posted)()
			}
		}
	}

	a.switchMode(modeDouyin)
	settle()
	if !playing() || !has(tt, "暂停听书") {
		t.Fatal("抖音 paused 番茄听书")
	}
	saveShot(t, tt, "1469-douyin")
	a.switchMode(modeBili)
	playBili(a)
	settle()
	if !playing() {
		t.Fatal("a B站 video paused 番茄听书")
	}

	resume := a.pausePlayback()
	settle()
	if playing() || !a.bili.player.paused {
		t.Fatal("老板键's pause left the audiobook or the video playing")
	}
	resume()
	settle()
	if !playing() || a.bili.player.paused {
		t.Fatal("resuming did not play both on")
	}
	a.bili.stack, a.bili.player = nil, nil

	aud := startXMQuotaPlayback(t, a, tt, svc, tracker, "90001")
	settle()
	if playing() || !aud.Playing() {
		t.Fatalf("番茄听书 playing %v, 喜马拉雅 playing %v", playing(), aud.Playing())
	}
	a.switchMode(modeDouyin)
	a.xmBgTick()
	settle()
	if !aud.Playing() || playing() || !has(tt, "回到喜马拉雅：第N集") {
		t.Fatalf("in 抖音 喜马拉雅 playing %v, 番茄听书 %v", aud.Playing(), playing())
	}
}

// In a tabbed window the audiobook keeps its tab, and the platform switched
// to opens beside it; with the setting off the tab is the platform's.
func TestAudiobookKeepsItsTab(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{false, true} {
		a := newBrowserOpenTestApp(t)
		a.bookOverlap = on
		a.switchMode(modeFanqie)
		tab := a.browserActiveTab()
		a.fq.tts.state = tts.State{Active: true, Playing: true}
		tabs := len(a.browser.tabs)
		a.switchMode(modeBili)
		if a.mode != modeBili {
			t.Fatalf("mode %v", a.mode)
		}
		kept := tab.mode == modeFanqie && tab.fq != nil && tab.fq.tts.state.Active && len(a.browser.tabs) == tabs+1
		if kept != on {
			t.Fatalf("setting %v: tab kept %v (%d tabs, was %d)", on, kept, len(a.browser.tabs), tabs)
		}
	}
}

func TestBookOverlapSetting(t *testing.T) {
	first := settingsApp(t, `{}`)
	if first.bookOverlap {
		t.Fatal("on at a first launch")
	}
	if b, err := json.Marshal(first.current()); err != nil || strings.Contains(string(b), "bookOverlap") {
		t.Fatalf("a first launch saves %s, %v", b, err)
	}
	if a := settingsApp(t, `{"bookOverlap":true}`); !a.bookOverlap || !a.current().BookOverlap || a.current().equal(first.current()) {
		t.Fatal("the setting is not kept")
	}

	for _, m := range []appMode{modeXimalaya, modeFanqie} {
		a, tt := allModesApp(t)
		tt.SetSize(1280, 1000)
		a.openModeSettings(m)
		tt.Frame()
		saveShot(t, tt, "1469-settings-"+m.String())
		a.settingsQuery = "同时出声"
		tt.Frame()
		if err := tt.Click("听书时允许其他平台同时出声开关"); err != nil || !a.bookOverlap {
			t.Fatalf("%v: clicking the switch: %v, on %v", m, err, a.bookOverlap)
		}
	}
}
