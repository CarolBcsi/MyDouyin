package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/plugin"
)

// Over a post's video the wheel scrolls the post unless 画面滚轮 says
// 调节音量, and Alt does the other of the two.
func TestTwitterVideoWheel1539(t *testing.T) {
	t.Parallel()
	settingsFile := wave12TempSettings(t)
	env := newPluginTestEnv(t)
	env.a.loadSettings(settingsFile)
	card := plugin.CatalogCard{ID: "vid-1", Title: "Inline video", Description: "A post with a video.", Playable: true, PosterAspect: 16.0 / 9.0, Actors: []string{"Demo"}, AuthorID: "demo"}
	registerFakeTimelineTwitter(t, env.a, &fakeTimelinePlugin{
		details: map[string]plugin.WorkDetail{"vid-1": {Card: card, Description: card.Description}},
		videoLines: []plugin.LineOption{
			{ID: "720", ProviderID: "720", Label: "720p MP4", URL: "http://127.0.0.1:1/720.mp4", URLKind: "mp4"},
			{ID: "480", ProviderID: "480", Label: "480p MP4", URL: "http://127.0.0.1:1/480.mp4", URLKind: "mp4"},
		},
	})
	env.tt.SetSize(1280, 620)
	env.a.switchMode(pluginMode("twitter"))
	p := env.a.activePlugin()
	env.tt.Frame()
	env.a.pluginOpenCardFor(p, card)
	env.wait(t, "the post's video", func() bool { return p.player != nil && env.tt.HasText("720p MP4") })

	// turn gives the wheel a turn over the middle of the video, from the top
	// of the post, and answers how far the post and the sound went.
	turn := func(mods ui.Modifiers) (scrolled float32, volume float64) {
		t.Helper()
		env.tt.Advance(time.Second)
		p.tl.detailScroll.Y, env.a.volume = 0, 0.5
		env.tt.Frame()
		pills, ok := env.tt.Find("720p MP4")
		if !ok || p.tl.detailScroll.MaxY < 60 {
			t.Fatalf("pills %v, post scrolls by %v", ok, p.tl.detailScroll.MaxY)
		}
		env.tt.HoldModifiers(mods)
		env.tt.Scroll(p.tl.wheel.reader.X+p.tl.wheel.reader.W/2, pills.Y-160, 0, 60)
		env.tt.HoldModifiers(0)
		env.tt.Frame()
		return p.tl.detailScroll.Y, env.a.volume
	}
	check := func(name string, mods ui.Modifiers, scrolls bool) {
		t.Helper()
		y, vol := turn(mods)
		if scrolls && (y != 60 || vol != 0.5) || !scrolls && (y != 0 || vol >= 0.5) {
			t.Errorf("%s: post at %v, volume %v; want scrolling %v", name, y, vol, scrolls)
		}
	}
	check("by default", 0, true)
	check("by default with Alt", ui.Alt, false)

	env.a.setPluginInputPref(p.id, pluginInputPrefs{Wheel: pluginInputVolume})
	check("调节音量", 0, false)
	check("调节音量 with Alt", ui.Alt, true)

	env.a.setPluginInputPref(p.id, pluginInputPrefs{Wheel: pluginInputScroll})
	check("滚动界面", 0, true)
	if env.a.theater = true; env.a.pluginEffectiveWheelMode(p) != pluginInputVolume {
		t.Error("网页全屏 has no page to scroll: want the volume")
	}
	env.a.theater = false

	flushTestSettings(t, env.a)
	next := &app{}
	next.loadSettings(settingsFile)
	if got := next.pluginInputPref(p.id).Wheel; got != pluginInputScroll {
		t.Errorf("reloaded wheel choice %q", got)
	}
	env.a.openSettings(settingsKeys)
	env.a.settingsKeyQuery = "滚动界面"
	env.tt.Frame()
	if !env.tt.HasText(pluginTimelineWheelNote) || !env.tt.HasText("滚动界面") {
		t.Error("快捷键 does not offer 滚动界面 for a timeline plugin")
	}
}
