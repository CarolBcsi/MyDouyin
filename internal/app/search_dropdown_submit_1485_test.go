package app

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
)

// Enter in a mode's search box closes the dropdown under it, which covered
// the results, and a press on the box opens it again (#1485).
func TestSearchEnterClosesDropdown1485(t *testing.T) {
	const everywhere = "在所有来源中搜索「猫猫」"
	for _, tc := range []struct {
		name, box string
		mode      appMode
	}{
		{"douyin", "搜索", modeDouyin},
		{"hongguo", "搜索", modeHongguo},
		{"bili", "搜索", modeBili},
		{"youtube", "搜索 YouTube", modeYouTube},
		{"renren", "搜索人人视频", modeRenren},
		{"fanqie", "搜索番茄小说", modeFanqie},
		{"ximalaya", "搜索喜马拉雅", modeXimalaya},
		{"plugin", "搜索懂片帝", pluginMode("dongpian")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newHubApp(t)
			a.c = guessClient(t, &guessWeb{})
			t.Cleanup(func() {
				a.pluginsClose()
				a.fqClose()
				a.hgClose()
				a.biliClose()
				a.rrClose()
			})
			a.hub.RecordSearch("狗狗", hub.Douyin) // without words, 抖音's dropdown needs a recent search to show
			tt := newTester(a)
			tt.SetSize(1280, 820)
			a.switchMode(tc.mode)
			tt.Frame()
			if tc.mode == modeHongguo { // 引力场 has a popover of its own
				a.hgSelectRoot(hgRootDiscover)
				tt.Frame()
			}
			if err := tt.Click(tc.box); err != nil {
				t.Fatalf("%v: %q", err, tt.Texts())
			}
			tt.Type("猫猫")
			tt.Frame()
			if !tt.HasText(everywhere) {
				t.Fatalf("no dropdown while typing %q (box focused %v): %q", a.query, tt.Focused(tc.box), tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if got := a.hub.Searches(1); len(got) != 1 || got[0].Text != "猫猫" {
				t.Fatalf("Enter searched %+v", got)
			}
			if tt.HasText(everywhere) || tt.Focused(tc.box) {
				t.Fatalf("after Enter: dropdown %v, box focused %v", tt.HasText(everywhere), tt.Focused(tc.box))
			}
			if err := tt.Click(tc.box); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText(everywhere) {
				t.Fatalf("a press on the box did not open the dropdown again: %q", tt.Texts())
			}
		})
	}
}

// heldSuggest answers Douyin's suggestions once released.
type heldSuggest struct {
	asked, release, answered chan struct{}
}

func (w *heldSuggest) RoundTrip(r *http.Request) (*http.Response, error) {
	body := `{"status_code":0}`
	if strings.Contains(r.URL.Path, "/search/sug/") {
		w.asked <- struct{}{}
		<-w.release
		body = `{"status_code":0,"sug_list":[{"content":"猫猫跳舞"}]}`
		defer func() { w.answered <- struct{}{} }()
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// Suggestions that come after Enter leave the dropdown closed.
func TestLateSuggestionsLeaveDropdownClosed1485(t *testing.T) {
	web := &heldSuggest{make(chan struct{}, 1), make(chan struct{}), make(chan struct{}, 1)}
	tr := &http.Transport{}
	tr.RegisterProtocol("https", web)
	a := newHubApp(t)
	a.c = guessClientOn(t, tr)
	tt := newTester(a)
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Type("猫猫")
	tt.Frame()
	<-web.asked
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	close(web.release)
	<-web.answered
	for late := time.After(200 * time.Millisecond); late != nil; {
		select {
		case fn := <-a.posted:
			fn()
		case <-late:
			late = nil
		}
		tt.Frame()
	}
	if tt.HasText("猫猫跳舞") || tt.HasText("在所有来源中搜索「猫猫」") || a.sugFor != "" {
		t.Fatalf("late suggestions for %q: %q", a.sugFor, tt.Texts())
	}
}

// Picking one of 喜马拉雅's hot words closes the dropdown, as a pick does in
// every other mode.
func TestXMHotWordClosesDropdown1485(t *testing.T) {
	a, tt, _, _ := newXMTestApp(t, nil)
	a.switchMode(modeXimalaya)
	tt.Frame()
	a.xm.hotWords = []string{"三体广播剧"}
	for _, typed := range []string{"", "三体"} {
		a.query, a.xm.stack = typed, nil
		tt.Frame()
		if err := tt.Click("搜索喜马拉雅"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click("三体广播剧"); err != nil {
			t.Fatalf("typed %q: %v", typed, err)
		}
		tt.Frame()
		if a.query != "三体广播剧" || tt.Focused("搜索喜马拉雅") {
			t.Fatalf("typed %q: query %q, box still focused %v", typed, a.query, tt.Focused("搜索喜马拉雅"))
		}
	}
}
