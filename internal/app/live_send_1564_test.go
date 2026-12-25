package app

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
	livepkg "douyin/internal/live"
)

// #1564: a look the page never answers doesn't use up the wait, and a page
// that never gets there says what it lacked.
func TestAwaitLivePage1564(t *testing.T) {
	timeout, look, poll := livePageTimeout, livePageEvalTimeout, livePagePoll
	livePageTimeout, livePageEvalTimeout, livePagePoll = 400*time.Millisecond, 20*time.Millisecond, time.Millisecond
	t.Cleanup(func() { livePageTimeout, livePageEvalTimeout, livePagePoll = timeout, look, poll })

	looks := 0
	err := awaitLivePage(t.Context(), func(ctx context.Context, js string) (any, error) {
		if looks++; looks == 1 {
			<-ctx.Done() // navigating: the old document never answers
			return nil, ctx.Err()
		}
		if js != dy.LivePageCheck("123") {
			t.Errorf("asked %q", js)
		}
		return "ready", nil
	}, "123", false)
	if err != nil || looks != 2 {
		t.Fatalf("err = %v after %d looks, want ready on the second", err, looks)
	}

	for answer, want := range map[string]error{
		"state=complete bdms=undefined host=live.douyin.com pathMatch=true": errLivePageSigner,
		"state=loading bdms=undefined host=live.douyin.com pathMatch=true":  errLivePageLoad,
		"state=complete bdms=undefined host= pathMatch=false":               errLivePageLoad,
	} {
		if err := awaitLivePage(t.Context(), func(context.Context, string) (any, error) { return answer, nil }, "123", false); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", answer, err, want)
		}
	}
	gifts := func(_ context.Context, js string) (any, error) {
		if strings.Contains(js, "gifts-container") {
			return "gifts missing", nil
		}
		return "ready", nil
	}
	if err := awaitLivePage(t.Context(), gifts, "123", true); !errors.Is(err, errLivePageGifts) {
		t.Errorf("no gift bar: %v", err)
	}
}

// #1564: a 虎牙 message carries the cookies www.huya.com's page would send,
// not another Huya host's of the same name nor an expired one, whether the
// login was just saved or read back at the next start.
func TestHuyaChatSendsTheRoomPagesCookies1564(t *testing.T) {
	t.Parallel()
	env := newMyLiveTestEnv(t)
	a := env.a
	a.switchMode(modeLive)
	past, later := time.Now().Add(-time.Hour).Unix(), time.Now().Add(time.Hour).Unix()
	if err := a.liveSaveCookies(livepkg.PlatformHuya, []dy.Cookie{
		{Name: "udb_biztoken", Value: "other", Domain: "udblgn.huya.com"},
		{Name: "udb_biztoken", Value: "mine", Domain: ".huya.com", Expires: later},
		{Name: "yyuid", Value: "123", Domain: ".huya.com"},
		{Name: "udb_n", Value: "stale", Domain: ".huya.com", Expires: past},
		{Name: "guid", Value: "g", Domain: "www.huya.com"},
	}); err != nil {
		t.Fatal(err)
	}
	const want = "udb_biztoken=mine; yyuid=123; guid=g"
	if got := a.ml.huyaCookies(); got != want {
		t.Errorf("saved: %q, want %q", got, want)
	}
	a.ml.reloadDiskCookies(a)
	if got := a.ml.huyaCookies(); got != want {
		t.Errorf("read back: %q, want %q", got, want)
	}

	// A Cookie header saved as text, which names no hosts, is kept whole.
	if err := os.WriteFile(a.liveCookiePath(livepkg.PlatformHuya), []byte("yyuid=9; udb_n=x"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.ml.reloadDiskCookies(a)
	if got := a.ml.huyaCookies(); got != "yyuid=9; udb_n=x" {
		t.Errorf("text: %q", got)
	}
}
