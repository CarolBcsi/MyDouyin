package app

import (
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/fq"
	"douyin/internal/fq/tts"
)

const flowBook1534 = "7300000000000001534"

func flowItem1534(n int) string { return fmt.Sprintf("730000000000001534%d", n) }

// flowServer1534 serves a book whose chapter i+1 has paras[i] paragraphs, 甲1
// and on in the first, 乙1 in the second. A chapter of none is paid for, and
// one of -1 fails until fixed is set.
func flowServer1534(t *testing.T, fixed *atomic.Bool, paras ...int) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i, n := range paras {
			if r.URL.Path != "/reader/"+flowItem1534(i+1) {
				continue
			}
			if n < 0 {
				if fixed == nil || !fixed.Load() {
					break
				}
				n = 30
			}
			prev, next := "", ""
			if i > 0 {
				prev = flowItem1534(i)
			}
			if i+1 < len(paras) {
				next = flowItem1534(i + 2)
			}
			extra := map[string]any{"order": i + 1}
			if n == 0 {
				n, extra["needPay"], extra["isPaidStory"] = 1, 1, true
			}
			title := []string{"第一章 启程", "第二章 渡口", "第三章 归舟", "第四章 灯火"}[i]
			fmt.Fprint(w, fqReaderHTMLChapter(flowBook1534, flowItem1534(i+1), "长夜行", "墨客", title, prev, next,
				makeFQParagraphs(n, []string{"甲", "乙", "丙", "丁"}[i]), extra))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// shot1534 keeps what the window shows in $FQ_SHOTS, to look at.
func shot1534(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("FQ_SHOTS")
	if dir == "" {
		return
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func openFlow1534(t *testing.T, srv *httptest.Server, mode string, chapter int) (*app, *ui.Tester, *fqReaderState) {
	t.Helper()
	a, tt := newFQTestApp(t, srv)
	tt.SetSize(1280, 760)
	a.fqPageMode, a.fqPaperTheme = mode, "paper"
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, flowBook1534, flowItem1534(chapter), chapter)
	rd := &a.fq.reader
	waitFQ(t, a, tt, func() bool { return rd.chapter != nil && (rd.next == nil || !rd.next.loading) }, "the chapter and the next")
	tt.Frame()
	return a, tt, rd
}

func para1534(prefix string, n int) string { return "\u3000\u3000" + makeFQParagraphs(n, prefix)[n-1] }

// Scrolled past its end a chapter runs on into the next, which becomes the
// open one with nothing on screen moving, and back.
func TestFQScrollRunsOnIntoNextChapter1534(t *testing.T) {
	t.Parallel()
	a, tt, rd := openFlow1534(t, flowServer1534(t, nil, 20, 20, 20, 3), "scroll", 1)
	// wheel scrolls by dy and wants the paragraph it finds on screen to move
	// by as much, whichever chapter opened.
	wheel := func(dy float32) {
		t.Helper()
		var text string
		var before ui.Rect
		for _, s := range tt.Texts() {
			if r, _ := tt.Find(s); strings.HasPrefix(s, "\u3000\u3000") && r.Y-dy > 80 && r.Y-dy < 620 && r.Y > 80 && r.Y < 620 {
				text, before = s, r
				break
			}
		}
		left := rd.scroll.MaxY - rd.scroll.Y
		tt.Scroll(640, 380, 0, dy)
		tt.Frame()
		dy = min(dy, left)
		if after, ok := tt.Find(text); text != "" && (!ok || after.Y-(before.Y-dy) > 1.5 || after.Y-(before.Y-dy) < -1.5) {
			t.Fatalf("in %s, scrolled by %v, %.12q went from %v to %v (%v)", rd.itemID, dy, text, before.Y, after.Y, ok)
		}
	}
	scrollTo := func(item string, dy float32) {
		t.Helper()
		for range 200 {
			if rd.itemID == item {
				return
			}
			wheel(dy)
			waitFQ(t, a, tt, func() bool { return rd.next == nil || !rd.next.loading }, "the next chapter")
		}
		t.Fatalf("scrolled to %s at %v of %v, not to %s", rd.itemID, rd.scroll.Y, rd.scroll.MaxY, item)
	}

	for rd.scroll.Y+rd.viewportH < rd.chapterH+300 {
		wheel(60)
	}
	seam, ok1 := tt.Find("本章完")
	title, ok2 := tt.Find("第二章 渡口")
	if !ok1 || !ok2 || title.Y < seam.Y || title.Y > seam.Y+140 || rd.itemID != flowItem1534(1) {
		t.Fatalf("the end at %v (%v), chapter 2 at %v (%v), in %s", seam, ok1, title, ok2, rd.itemID)
	}
	if _, ok := tt.Find("下一章"); ok {
		t.Fatal("a button stands between the chapters")
	}
	shot1534(t, tt, "scroll-seam")

	scrollTo(flowItem1534(2), 60)
	if saved, ok := a.fq.svc.GetShelfItem(fq.BuiltinSourceID, flowBook1534); !ok || saved.LastItemID != flowItem1534(2) || saved.LastOrder != 2 {
		t.Fatalf("saved %+v", saved)
	}
	if rd.loading || rd.order != 2 || rd.currentParagraphIndex() != 0 || rd.currentScrollRatio() > 0.02 {
		t.Fatalf("chapter 2 opened loading=%v order=%d at %d, %v", rd.loading, rd.order, rd.currentParagraphIndex(), rd.currentScrollRatio())
	}

	// Back over the line, and on again.
	scrollTo(flowItem1534(1), -60)
	if p := rd.currentParagraphIndex(); p < 14 {
		t.Fatalf("back in chapter 1 at paragraph %d", p)
	}
	scrollTo(flowItem1534(2), 60)
	for range 8 {
		wheel(60)
	}
	at := rd.currentParagraphIndex()
	if at == 0 || rd.above == 0 {
		t.Fatalf("at paragraph %d with %v above", at, rd.above)
	}
	tt.Advance(fqProgressDebounce + 100*time.Millisecond)
	tt.Frame()
	if saved, _ := a.fq.svc.GetShelfItem(fq.BuiltinSourceID, flowBook1534); saved.LastItemID != flowItem1534(2) || saved.ParagraphIndex != at {
		t.Fatalf("saved %s at %d, reading at %d", saved.LastItemID, saved.ParagraphIndex, at)
	}

	// Through chapter 3 into the last, too short to fill the view.
	scrollTo(flowItem1534(3), 60)
	scrollTo(flowItem1534(4), 60)
	for range 20 {
		tt.Scroll(640, 380, 0, 60)
		tt.Frame()
	}
	if rd.itemID != flowItem1534(4) || !tt.HasText("已是最新章节") {
		t.Fatalf("at the book's end in %s: %q", rd.itemID, tt.Texts())
	}
	shot1534(t, tt, "scroll-book-end")

	// The keys still open a chapter from its start, and the mode still changes.
	tt.Key(0, ui.KeyLeft)
	waitFQ(t, a, tt, func() bool {
		return rd.itemID == flowItem1534(3) && rd.chapter != nil && rd.next != nil && !rd.next.loading
	}, "chapter 3")
	if rd.above != 0 || rd.scroll.Y != 0 {
		t.Fatalf("chapter 3 opened at %v with %v above", rd.scroll.Y, rd.above)
	}
	scrollTo(flowItem1534(4), 60)
	a.fqReaderSetPageMode(fqPageModePaged)
	for range 3 {
		tt.Frame()
	}
	if rd.itemID != flowItem1534(4) || rd.pageIdx != 0 || !tt.HasText(para1534("丁", 1)) {
		t.Fatalf("paged at %s, page %d", rd.itemID, rd.pageIdx)
	}
}

// Where the next chapter cannot follow, a quiet line says why and what to do.
func TestFQScrollEndWithoutNextChapter1534(t *testing.T) {
	t.Parallel()
	bottom := func(tt *ui.Tester, rd *fqReaderState) {
		rd.scroll.Y = rd.scroll.MaxY
		tt.Frame()
		tt.Frame()
	}
	t.Run("locked", func(t *testing.T) {
		a, tt, rd := openFlow1534(t, flowServer1534(t, nil, 20, 0), "scroll", 1)
		bottom(tt, rd)
		if rd.itemID != flowItem1534(1) || !tt.HasText("下一章未解锁") || tt.HasText("乙第1段") {
			t.Fatalf("in %s: %q", rd.itemID, tt.Texts())
		}
		shot1534(t, tt, "scroll-locked")
		if err := tt.Click("下一章"); err != nil {
			t.Fatal(err)
		}
		waitFQ(t, a, tt, func() bool { return rd.itemID == flowItem1534(2) && rd.chapter != nil }, "the locked chapter")
	})
	t.Run("failed", func(t *testing.T) {
		var fixed atomic.Bool
		a, tt, rd := openFlow1534(t, flowServer1534(t, &fixed, 20, -1), "scroll", 1)
		bottom(tt, rd)
		if !tt.HasText("下一章加载失败") {
			t.Fatalf("%q", tt.Texts())
		}
		shot1534(t, tt, "scroll-failed")
		tt.Wheel(640, 380, 0, 120)
		tt.Frame()
		if rd.itemID != flowItem1534(1) {
			t.Fatalf("scrolled into %s, which does not load", rd.itemID)
		}
		fixed.Store(true)
		if err := tt.Click("重试"); err != nil {
			t.Fatal(err)
		}
		waitFQ(t, a, tt, func() bool { return tt.HasText("乙第1段") }, "chapter 2 after 重试")
		if rd.itemID != flowItem1534(1) {
			t.Fatalf("重试 opened %s", rd.itemID)
		}
	})
}

// While a chapter is read aloud, scrolling to its end leaves it the open one.
func TestFQScrollKeepsListening1534(t *testing.T) {
	a, tt, rd := openFlow1534(t, flowServer1534(t, nil, 12, 20), "scroll", 1)
	defer a.fqTTSStop()
	installStubTTS(a, &stubTTSProvider{id: tts.ProviderSystem}, nil)
	a.fqTTSStartFromReader(0)
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Playing }, "read")
	for range 40 {
		tt.Scroll(640, 380, 0, 60)
		tt.Frame()
		if rd.scroll.Y >= rd.scroll.MaxY-2 {
			break // one more opens the next, as it always did (#432)
		}
	}
	if rd.itemID != flowItem1534(1) || !a.fq.tts.state.Active || tt.HasText("乙第1段") {
		t.Fatalf("in %s, listening %v", rd.itemID, a.fq.tts.state.Active)
	}
}

// Auto-reading goes over the line between chapters without stopping there.
func TestFQAutoReadRunsOn1534(t *testing.T) {
	t.Parallel()
	a, tt, rd := openFlow1534(t, flowServer1534(t, nil, 12, 20), "scroll", 1)
	a.fqAutoReadStart()
	a.fqAutoReadSetWPM(2000)
	tt.Frame()
	last := float32(-1)
	for range 1200 {
		tt.Advance(100 * time.Millisecond)
		if rd.scroll.Y < last {
			t.Fatalf("went back from %v to %v", last, rd.scroll.Y)
		}
		last = rd.scroll.Y
		if rd.itemID == flowItem1534(2) {
			break
		}
	}
	if rd.itemID != flowItem1534(2) || rd.loading || !rd.autoRead.active || rd.autoRead.paused {
		t.Fatalf("in %s, loading %v, auto-reading %v", rd.itemID, rd.loading, rd.autoRead.active)
	}
}

// dualPages1534 is how many paragraphs make a first chapter end on a left
// page, or on a right one.
func dualPages1534(t *testing.T, left bool) int {
	t.Helper()
	for n := 24; n < 60; n++ {
		_, _, rd := openFlow1534(t, flowServer1534(t, nil, n, 24), fqPageModeDouble, 1)
		if (rd.totalPages%2 == 1) == left && rd.totalPages > 2 {
			return n
		}
	}
	t.Fatal("no chapter ends there")
	return 0
}

// On the two-page spread the next chapter starts on the right page when one
// ends on the left, and turning on and back shows every page once.
func TestFQDualSpreadRunsOn1534(t *testing.T) {
	t.Parallel()
	for _, left := range []bool{true, false} {
		t.Run(fmt.Sprintf("ends left %v", left), func(t *testing.T) {
			n := dualPages1534(t, left)
			a, tt, rd := openFlow1534(t, flowServer1534(t, nil, n, 24, 24), fqPageModeDouble, 1)
			spread := func() (prose []string) {
				for _, s := range tt.Texts() {
					if strings.ContainsAny(s, "甲乙丙") && strings.Contains(s, "第") && strings.Contains(s, "段") {
						prose = append(prose, s)
					}
				}
				return prose
			}
			type page struct {
				item string
				text string
			}
			var seen []page
			onRight := false
			for rd.itemID != flowItem1534(3) && len(seen) < 40 {
				seen = append(seen, page{rd.itemID, strings.Join(spread(), "\n")})
				if r, ok := tt.Find("第二章 渡口"); ok && rd.itemID == flowItem1534(1) {
					for _, s := range tt.Texts() {
						if p, _ := tt.Find(s); strings.HasPrefix(s, "\u3000\u3000乙第1段") {
							onRight = r.X > 640 && p.X > 640
						}
					}
					shot1534(t, tt, "dual-right-page")
				}
				tt.Key(0, ui.KeyRight)
				tt.Frame()
				waitFQ(t, a, tt, func() bool { return rd.chapter != nil && (rd.next == nil || !rd.next.loading) }, "the turn")
			}
			if onRight != left {
				t.Fatalf("chapter 2 started on the right page: %v", onRight)
			}
			var all string
			for _, p := range seen {
				all += p.text + "\n"
			}
			for i, s := range append(makeFQParagraphs(n, "甲"), makeFQParagraphs(24, "乙")...) {
				if head := s[:strings.Index(s, "：")+3]; strings.Count(all, head) != 1 {
					t.Fatalf("paragraph %d, %q, shown %d times", i, head, strings.Count(all, head))
				}
			}

			// Back through chapter 2 to where chapter 1 was left.
			for range 40 {
				if rd.itemID == flowItem1534(1) {
					break
				}
				tt.Key(0, ui.KeyLeft)
				tt.Frame()
				waitFQ(t, a, tt, func() bool { return rd.chapter != nil && (rd.next == nil || !rd.next.loading) }, "the turn back")
			}
			var ones []page
			for _, p := range seen {
				if p.item == flowItem1534(1) {
					ones = append(ones, p)
				}
			}
			want := ones[len(ones)-1].text
			if left {
				want = ones[len(ones)-2].text // the last spread is chapter 2's first as well
			}
			if got := strings.Join(spread(), "\n"); rd.itemID != flowItem1534(1) || got != want {
				t.Fatalf("back in %s at page %d:\n%s\nwant\n%s", rd.itemID, rd.pageIdx, got, want)
			}

			tt.SetSize(1500, 900) // laid out anew, still in its place
			tt.Frame()
			tt.Frame()
			if rd.itemID != flowItem1534(1) || len(spread()) == 0 {
				t.Fatalf("resized to %s: %q", rd.itemID, tt.Texts())
			}
		})
	}
}

// A chapter whose next is locked, or that is the last, ends with a quiet line
// on the page facing its text, or in the middle of a spread of its own.
func TestFQDualSpreadEndWithoutNext1534(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		paras []int
		says  string
	}{
		"locked": {[]int{6, 0}, "下一章未解锁"},
		"last":   {[]int{6}, "已是最新章节"},
	} {
		t.Run(name, func(t *testing.T) {
			middle := false
			for n := 4; n < 40; n++ {
				tc.paras[0] = n
				_, tt, rd := openFlow1534(t, flowServer1534(t, nil, tc.paras...), fqPageModeDouble, 1)
				rd.pageIdx = (rd.totalPages - 1) / 2 * 2
				tt.Frame()
				end, ok := tt.Find("本章完")
				if !ok || !tt.HasText(tc.says) || rd.itemID != flowItem1534(1) {
					t.Fatalf("%d paragraphs, page %d of %d: %q", n, rd.pageIdx, rd.totalPages, tt.Texts())
				}
				if rd.totalPages%2 == 1 { // a spread of its own
					if end.X < 400 || end.X > 640 {
						t.Fatalf("%d paragraphs: the end at %v, not in the middle", n, end)
					}
					if !middle {
						shot1534(t, tt, "dual-end-middle-"+name)
					}
					middle = true
				} else if end.X < 640 {
					t.Fatalf("%d paragraphs: the end at %v, the right page left blank", n, end)
				}
				if n == 4 {
					shot1534(t, tt, "dual-end-facing-"+name)
				}
			}
			if !middle {
				t.Fatal("no chapter ended on a spread of its own")
			}
		})
	}
}
