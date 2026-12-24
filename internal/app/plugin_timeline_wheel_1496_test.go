package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"douyin/internal/plugin"
)

func TestTimelineWheelBesideColumn1496(t *testing.T) {
	t.Parallel()
	env := newPluginTestEnv(t)
	cards := make([]plugin.CatalogCard, 30)
	for i := range cards {
		cards[i] = plugin.CatalogCard{
			ID: fmt.Sprintf("t%d", i), Title: fmt.Sprintf("Post %d", i), ContentKind: plugin.ContentKindGallery,
			Description: strings.Repeat("A long post. ", 40), Actors: []string{"OpenAI"}, AuthorID: "OpenAI",
		}
	}
	registerFakeTimelineTwitter(t, env.a, &fakeTimelinePlugin{cardsByKey: map[string][]plugin.CatalogCard{"home:home": cards}})
	env.tt.SetSize(1700, 1200)
	env.a.switchMode(pluginMode("twitter"))
	p := env.a.activePlugin()
	env.wait(t, "timeline", func() bool { return p.wf.scroll.MaxY > 2000 })

	w := &p.tl.wheel
	feed, rail := w.feedBox, w.railBox
	scrolled := func(x, y, dy float32) float32 {
		t.Helper()
		before := p.wf.scroll.Y
		env.tt.Scroll(x, y, 0, dy)
		return p.wf.scroll.Y - before
	}
	mid := feed.Y + feed.H/2
	for _, at := range []struct {
		name string
		x, y float32
	}{
		{"left margin", feed.X - 60, mid},
		{"window's left edge", 4, feed.Y + feed.H - 10},
		{"right margin", 1690, mid},
		{"gap before the rail", (feed.X + feed.W + rail.X) / 2, mid},
		{"rail that fits", rail.X + 20, rail.Y + rail.H - 10},
		{"column header", feed.X + 200, feed.Y - 20},
		{"column", feed.X + 200, mid},
	} {
		if got := scrolled(at.x, at.y, 100); got != 100 {
			t.Errorf("%s: scrolled %v, want 100", at.name, got)
		}
		if got := scrolled(at.x, at.y, -100); got != -100 {
			t.Errorf("%s: scrolled back %v, want -100", at.name, got)
		}
	}

	// A mouse's notches add up, and turn at once.
	for range 3 {
		env.tt.Wheel(1690, mid, 0, 100)
	}
	env.tt.Advance(time.Second)
	env.tt.Frame()
	if p.wf.scroll.Y != 300 {
		t.Errorf("three notches scrolled to %v, want 300", p.wf.scroll.Y)
	}

	// A dialog keeps the wheel to itself.
	env.a.pluginOpenAuth(p)
	env.tt.Frame()
	for _, x := range []float32{4, feed.X - 60, 850, 1690} {
		if got := scrolled(x, mid, 100); got != 0 {
			t.Errorf("under a dialog, x=%v scrolled %v", x, got)
		}
	}
	env.a.pluginEscape()
	env.tt.Frame()
	if got := scrolled(1690, mid, 100); got != 100 {
		t.Errorf("after the dialog closed, scrolled %v", got)
	}

	// The rail scrolls itself once it does not fit, to its end and no further.
	env.tt.SetSize(1700, 420)
	env.tt.Frame()
	env.tt.Frame()
	rail = w.railBox
	if w.rail.MaxY <= 0 {
		t.Fatalf("rail fits at 420 high: %+v", rail)
	}
	for range 3 {
		if got := scrolled(rail.X+20, rail.Y+100, 400); got != 0 {
			t.Errorf("overflowing rail scrolled the timeline by %v", got)
		}
	}
	if w.rail.Y != w.rail.MaxY {
		t.Errorf("rail at %v of %v", w.rail.Y, w.rail.MaxY)
	}
	if got := scrolled(1690, 200, 100); got != 100 {
		t.Errorf("margin beside an overflowing rail scrolled %v", got)
	}
}
