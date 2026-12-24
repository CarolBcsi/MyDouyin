package app

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// guessWeb answers suggest_words with ten other 猜你想搜 words each time.
type guessWeb struct {
	mu      sync.Mutex
	guesses int
}

func (w *guessWeb) asked() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.guesses
}

func (w *guessWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	body := `{"status_code":0}`
	if r.URL.Path == "/aweme/v1/web/api/suggest_words/" && r.URL.Query().Get("business_id") == "10006" {
		w.mu.Lock()
		w.guesses++
		n := w.guesses
		w.mu.Unlock()
		var words []string
		for i := range 10 {
			words = append(words, fmt.Sprintf(`{"word":"猜词%d-%d"}`, n, i))
		}
		body = `{"data":[{"source":"inbox","type":"inbox","words":[` + strings.Join(words, ",") + `]}],"msg":"success"}`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func guessClient(t *testing.T, w *guessWeb) *dy.Client {
	t.Helper()
	tr := &http.Transport{}
	tr.RegisterProtocol("https", w)
	return guessClientOn(t, tr)
}

func guessClientOn(t *testing.T, tr *http.Transport) *dy.Client {
	t.Helper()
	c, err := dy.NewAt(t.TempDir(), tr)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SaveCookies(nil); err != nil {
		t.Fatal(err)
	}
	return c
}

// A signed-in 抖音's empty search box drops 猜你想搜 between 搜索历史 and
// 抖音热搜: asked for once, ten others at 换一换, a press on one searches
// for it. Its switch and 隐藏抖音热搜 hide each their own list (#1188).
func TestDouyinGuessSearch1188(t *testing.T) {
	t.Parallel()
	web := &guessWeb{}
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{mode: modeDouyin, pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 8)})
	a.loadSettings(file)
	a.c, a.signedIn = guessClient(t, web), true
	a.hot = []dy.Hot{{Word: "热搜置顶"}, {Word: "热搜第一", Value: 1000}}
	focus := false
	tt := ui.NewTester(func(c *ui.Context) {
		testViewMu.Lock()
		defer testViewMu.Unlock()
		a.view(c)
		if focus {
			c.Resolve(a.searchBox).Focus()
		}
	}, 1100, 760)
	tt.Frame()
	if web.asked() != 0 {
		t.Fatal("猜你想搜 asked for before the search box was focused")
	}
	focus = true
	tt.Frame()
	tt.Frame()
	drainPost(t, a)
	tt.Frame()
	guess, ok := tt.Find("猜你想搜")
	hot, hotOK := tt.Find("抖音热搜")
	if !ok || !hotOK || !tt.HasText("猜词1-0") || !tt.HasText("猜词1-9") {
		t.Fatalf("dropdown %q", tt.Texts())
	}
	if guess.Y >= hot.Y {
		t.Fatalf("猜你想搜 at %.0f is not above 抖音热搜 at %.0f", guess.Y, hot.Y)
	}
	tt.Frame()
	tt.Frame()
	if web.asked() != 1 {
		t.Fatalf("猜你想搜 asked for %d times while shown", web.asked())
	}

	if err := tt.Click("换一换猜你想搜"); err != nil {
		t.Fatal(err)
	}
	drainPost(t, a)
	tt.Frame()
	if web.asked() != 2 || !tt.HasText("猜词2-0") || tt.HasText("猜词1-0") {
		t.Fatalf("换一换: asked %d, %q", web.asked(), tt.Texts())
	}

	a.hideDouyinHot = true
	a.hot = nil
	tt.Frame()
	if !tt.HasText("猜词2-0") || tt.HasText("抖音热搜") {
		t.Fatalf("隐藏抖音热搜 alone: %q", tt.Texts())
	}

	if err := tt.Click("猜词2-3"); err != nil {
		t.Fatal(err)
	}
	if a.query != "猜词2-3" || a.cur().query != "猜词2-3" {
		t.Fatalf("a press searched for %q, page %q", a.query, a.cur().query)
	}
}

// Hidden, 猜你想搜 is neither shown nor asked for, 抖音热搜 stays, and the
// switch is kept across a restart apart from 隐藏抖音热搜 (#1188).
func TestHideDouyinGuessPersists1188(t *testing.T) {
	t.Parallel()
	web := &guessWeb{}
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{mode: modeDouyin, pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 8)})
	a.loadSettings(file)
	a.c, a.signedIn = guessClient(t, web), true
	a.hot = []dy.Hot{{Word: "热搜置顶"}}
	tt := newTesterSized(a, 1280, 820)
	a.openModeSettings(modeDouyin)
	tt.Frame()
	clickScrolled(t, tt, "隐藏抖音猜你想搜开关")
	tt.Frame()
	if !a.hideGuess || a.hideDouyinHot {
		t.Fatalf("after the switch: hideGuess=%v hideDouyinHot=%v", a.hideGuess, a.hideDouyinHot)
	}
	a.settingsOpen = false
	flushTestSettings(t, a)

	reloaded := withRoots(&app{mode: modeDouyin, pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 8)})
	reloaded.loadSettings(file)
	if !reloaded.hideGuess || reloaded.hideDouyinHot {
		t.Fatalf("reloaded hideGuess=%v hideDouyinHot=%v", reloaded.hideGuess, reloaded.hideDouyinHot)
	}
	reloaded.c, reloaded.signedIn = a.c, true
	reloaded.hot = []dy.Hot{{Word: "热搜置顶"}}
	focus := false
	view := ui.NewTester(func(c *ui.Context) {
		testViewMu.Lock()
		defer testViewMu.Unlock()
		reloaded.view(c)
		if focus {
			c.Resolve(reloaded.searchBox).Focus()
		}
	}, 1100, 760)
	view.Frame()
	focus = true
	view.Frame()
	view.Frame()
	if web.asked() != 0 || view.HasText("猜你想搜") || !view.HasText("抖音热搜") {
		t.Fatalf("hidden: asked %d, %q", web.asked(), view.Texts())
	}
}
