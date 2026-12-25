package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
	"douyin/internal/fq/tts"
)

// #1537: while 番茄听书 reads, or is paused, a double click on the text reads
// on from that paragraph, in another chapter turned to as well. Without 听书
// a double click does what it did, and a click where it turns the page still
// turns it.
func TestFQDoubleClickReadsFrom1537(t *testing.T) {
	const bookID, ch1ID, ch2ID = "7300000000000001537", "7300000000000015371", "7300000000000015372"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch1ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch1ID, "长夜行", "墨客", "第一章", "", ch2ID, makeFQParagraphs(24, "甲"), nil))
		case "/reader/" + ch2ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch2ID, "长夜行", "墨客", "第二章", ch1ID, "", makeFQParagraphs(24, "乙"), nil))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	for _, tc := range []struct{ name, page, tap string }{
		{"scroll", "", fqTapTurnOff},
		{"paged", fqPageModePaged, fqTapTurnOff},
		{"two pages", fqPageModeDouble, fqTapTurnOff},
		{"paged, sides turn", fqPageModePaged, fqTapTurnLCR},
		{"two pages, sides turn", fqPageModeDouble, fqTapTurnLCR},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, tt := newFQTestApp(t, srv)
			defer a.fqTTSStop()
			installStubTTS(a, &stubTTSProvider{id: tts.ProviderSystem}, nil)
			tt.SetSize(1280, 760)
			a.fqPageMode, a.fqTapTurn = tc.page, tc.tap
			a.switchMode(modeFanqie)
			rd := &a.ensureFQ().reader
			open := func(id string, order int) {
				t.Helper()
				a.fqOpenChapter(fq.BuiltinSourceID, bookID, id, order)
				waitFQ(t, a, tt, func() bool { return rd.chapter != nil && rd.itemID == id }, "chapter")
				for range 4 {
					tt.Frame()
				}
			}
			// spot is on the text of paragraph n+1, in the window's middle third.
			spot := func(prefix string, n int) (float32, float32) {
				t.Helper()
				for _, s := range tt.Texts() {
					if strings.Contains(s, fmt.Sprintf("%s第%d段", prefix, n+1)) {
						r, _ := tt.Find(s)
						return max(r.X+4, min(r.X+r.W-4, 640)), r.Y + r.H/2
					}
				}
				t.Fatalf("no paragraph %d in %q", n, tt.Texts())
				return 0, 0
			}
			double := func(x, y float32) {
				tt.Advance(time.Second)
				tt.ClickAt(x, y)
				tt.Frame()
				tt.ClickAt(x, y)
				tt.Frame()
			}
			reads := func(id string, para int) {
				t.Helper()
				waitFQ(t, a, tt, func() bool {
					st := a.fq.tts.state
					return st.Playing && st.ItemID == id && st.ParaIdx == para
				}, fmt.Sprintf("read %s from %d", id, para))
				tt.Frame()
				if at, ok := a.fqTTSHighlightPara(a.fq, rd); !ok || at != para {
					t.Fatalf("highlights %d (%v), want %d", at, ok, para)
				}
			}

			open(ch1ID, 1)
			double(spot("甲", 2))
			if a.fq.tts.state.Active || a.fq.tts.engine != nil {
				t.Fatal("a double click without 听书 started it")
			}

			a.fqTTSStartFromReader(0)
			reads(ch1ID, 0)
			double(spot("甲", 2))
			reads(ch1ID, 2)
			if rd.chromeHidden {
				t.Fatal("the double click hid the bars")
			}
			a.fqTTSPause()
			waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Paused }, "pause")
			double(spot("甲", 1))
			reads(ch1ID, 1)
			double(spot("甲", 1)) // the one being read, from its start
			reads(ch1ID, 1)

			open(ch2ID, 2)
			if a.fq.tts.state.Active || !tt.HasText("听书已停止，双击正文可从该处继续朗读") {
				t.Fatalf("turned to chapter 2: active %v, shows %q", a.fq.tts.state.Active, tt.Texts())
			}
			double(spot("乙", 2))
			reads(ch2ID, 2)

			if tc.tap == fqTapTurnLCR { // two quick clicks at the side turn two pages
				at, step := rd.pageIdx, 1
				if tc.page == fqPageModeDouble {
					step = 2
				}
				double(1280*0.8, 400)
				if got := rd.pageIdx; got != min(at+2*step, max(0, rd.totalPages-1)/step*step) || a.fq.tts.state.ParaIdx != 2 {
					t.Fatalf("clicks at the side went from page %d to %d of %d, reading %d", at, got, rd.totalPages, a.fq.tts.state.ParaIdx)
				}
			}

			a.fqTTSStop()
			open(ch1ID, 1)
			double(spot("甲", 2))
			if a.fq.tts.state.Active {
				t.Fatal("a double click after 停止听书 started it again")
			}
		})
	}
}

// Dragging still selects text while 听书 reads, and after a scroll the double
// click lands on the paragraph under it.
func TestFQDoubleClickScrolled1537(t *testing.T) {
	const bookID, chID = "7300000000000001538", "7300000000000015381"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, fqReaderHTMLChapter(bookID, chID, "长夜行", "墨客", "第一章", "", "", makeFQParagraphs(40, "甲"), nil))
	}))
	defer srv.Close()
	a, tt := newFQTestApp(t, srv)
	defer a.fqTTSStop()
	installStubTTS(a, &stubTTSProvider{id: tts.ProviderSystem}, nil)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, chID, 1)
	rd := &a.fq.reader
	waitFQ(t, a, tt, func() bool { return rd.chapter != nil }, "chapter")
	tt.Frame()
	a.fqTTSStartFromReader(0)
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Playing }, "read")
	tt.Frame()
	rd.scroll.Y = rd.paraY[20] - 200
	tt.Frame()
	tt.Frame()
	r, ok := tt.Find(rd.indentedParas[20])
	if !ok {
		t.Fatal("paragraph 20 is not shown")
	}
	y := rd.scroll.Y
	tt.Advance(time.Second)
	tt.ClickAt(r.X+90, r.Y+12)
	tt.ClickAt(r.X+90, r.Y+12)
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Playing && a.fq.tts.state.ParaIdx == 20 }, "read from 20")
	if d := rd.scroll.Y - y; d < -30 || d > 30 {
		t.Fatalf("the page moved by %v", d)
	}

	tt.Advance(time.Second)
	r, _ = tt.Find(rd.indentedParas[21])
	tt.Press(r.X+60, r.Y+12)
	tt.Move(r.X+200, r.Y+12)
	tt.Release(r.X+200, r.Y+12)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyC)
	if a.fq.tts.state.ParaIdx != 20 {
		t.Fatalf("a drag moved 听书 to %d", a.fq.tts.state.ParaIdx)
	}
	if got := tt.Clipboard(); !strings.Contains(rd.trimmedParas[21], got) || got == "" {
		t.Fatalf("dragging selected %q", got)
	}
}
