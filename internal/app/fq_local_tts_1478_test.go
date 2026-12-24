package app

import (
	"os"
	"path/filepath"
	"testing"

	"douyin/internal/fq/tts"
	"douyin/internal/xm"
)

// #1478: an imported book reads aloud in the system voice even with 番茄's own
// voices chosen, which know no such book, and goes on to the next chapter
// behind another mode, where the badge pauses it.
func TestLocalBookReadsAloudBehindOtherModes(t *testing.T) {
	t.Parallel()
	a, tt := newFQTestApp(t, nil)
	newFQ := a.newFQService
	stubOfflineServices(a)
	svc := newFakeXMService()
	a.newFQService, a.newXMService = newFQ, func(xm.Config) xm.Service { return svc }
	a.volume = 0.8
	players := installStubTTS(a, &stubTTSProvider{id: tts.ProviderSystem}, nil)
	t.Cleanup(func() {
		a.fqClose()
		a.xmClose()
	})
	a.fqTTS.provider, a.fqTTS.fallbackSystemOff = tts.ProviderFanqie, true

	a.switchMode(modeFanqie)
	path := filepath.Join(t.TempDir(), "孤舟.txt")
	if err := os.WriteFile(path, []byte("第一章 夜\n夜雨\n第二章 晨\n晨光"), 0o600); err != nil {
		t.Fatal(err)
	}
	it, err := a.fq.svc.ImportLocalBook(path, path)
	if err != nil {
		t.Fatal(err)
	}
	a.fqOpenChapter(it.SourceID, it.BookID, "1", 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "chapter 1")
	if err := tt.Click("听书"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Playing }, "reading aloud")
	if st := a.fq.tts.state; st.UsingFallback || st.ErrMsg != "" {
		t.Fatalf("fell back to the system voice: %+v", st)
	}

	a.switchMode(modeXimalaya)
	tt.Frame()
	players.mu.Lock()
	last := players.list[len(players.list)-1]
	players.mu.Unlock()
	last.triggerEnd()
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.ItemID == "2" && a.fq.tts.state.Playing }, "chapter 2 behind 喜马拉雅")
	if err := tt.Click("暂停听书"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return a.fq.tts.state.Paused }, "paused from the badge")
}
