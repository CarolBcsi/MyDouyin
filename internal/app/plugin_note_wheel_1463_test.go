package app

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

// noteWheelEnv is MyXHS showing the first of two notes, 三张图 with three
// pictures and 一张图 with one, on a clock the test moves.
func noteWheelEnv(t *testing.T, layout string) (*pluginTestEnv, *pluginApp, func(time.Duration)) {
	t.Helper()
	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("wheelnotes") })
	now := time.Now()
	env.a.now = func() time.Time { return now }
	_, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID:           "wheelnotes",
		ManifestJSON: fmt.Appendf(nil, `{"id":"wheelnotes","version":"1.0.0","name":"MyXHS","label":"小红书",%s"group":"video_community","entry":"plugin.ts","capabilities":["home","detail"],"channels":[{"id":"home","title":"发现","kind":"grid"}]}`, layout),
		Files: map[string][]byte{"plugin.ts": []byte(`
            const cards = [
                {id:"three", title:"三张图", content_kind:"gallery"},
                {id:"one", title:"一张图", content_kind:"gallery"}
            ];
            export function homeFeed() { return {sections:[{id:"feed", title:"发现", cards}]}; }
            export function browseCatalog() { return {cards, page:1, has_more:false}; }
            export function detail(id: string) {
                const images = [];
                for (let i = 0; i < (id === "three" ? 3 : 1); i++) images.push({url:"https://example.org/" + id + i});
                return {card: cards[id === "three" ? 0 : 1], description: "正文\n".repeat(200), images};
            }`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.a.switchMode(pluginMode("wheelnotes"))
	t.Cleanup(env.a.pluginsClose)
	env.wait(t, "the notes", func() bool { return env.tt.HasText("三张图") })
	p := env.a.activePlugin()
	p.img = newImages(func(string) ([]byte, error) { return pngBytes(60, 80), nil }, env.a.post)
	if err := env.tt.Click("三张图"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "the first picture", func() bool { return env.tt.HasText("1 / 3") })
	return env, p, func(d time.Duration) { now = now.Add(d) }
}

func TestNoteWheelStepsItsPictures1463(t *testing.T) {
	t.Parallel()
	env, p, pass := noteWheelEnv(t, `"layout":"waterfall",`)
	tt := env.tt
	picture, ok := tt.Find("查看原图")
	if !ok {
		t.Fatalf("no picture: %q", tt.Texts())
	}
	x, y := picture.X+picture.W/2, picture.Y+picture.H/2
	at := func(want string) {
		t.Helper()
		tt.Frame()
		g := p.top().gallery
		if got := fmt.Sprintf("%s %d", g.card.ID, g.index+1); got != want {
			t.Fatalf("shows %s, want %s", got, want)
		}
	}

	tt.Wheel(x, y, 0, 120)
	at("three 2")
	tt.Wheel(x, y, 0, 120) // the same spin's next notch
	at("three 2")
	pass(250 * time.Millisecond)
	tt.Wheel(x, y, 0, -120)
	at("three 1")

	pass(time.Second)
	for range 20 { // one swipe on a trackpad
		tt.Scroll(x, y, 0, 15)
		pass(10 * time.Millisecond)
	}
	at("three 2")

	// A spin goes no further than the last picture; the next leaves the note.
	pass(time.Second)
	for range 8 {
		tt.Wheel(x, y, 0, 120)
		tt.Frame()
		pass(250 * time.Millisecond)
	}
	at("three 3")
	pass(time.Second)
	tt.Wheel(x, y, 0, 120)
	env.wait(t, "the next note", func() bool { return p.top().gallery.card.ID == "one" && len(p.top().gallery.images) == 1 })
	pass(time.Second)
	tt.Wheel(x, y, 0, -120) // over a lone picture it steps notes as before
	env.wait(t, "the note before", func() bool { return tt.HasText("1 / 3") })
	pass(time.Second)
	tt.Wheel(x, y, 0, -120) // nothing is before the first of either
	at("three 1")

	// The text beside it scrolls, and leaves the picture alone.
	tt.Frame()
	body, ok := tt.Find("三张图")
	if !ok || body.X < picture.X+picture.W {
		t.Fatalf("the text is not beside the picture: %+v, picture %+v", body, picture)
	}
	pass(time.Second)
	tt.Wheel(body.X+20, body.Y+200, 0, 120)
	tt.Frame()
	tt.Advance(time.Second)
	if moved, ok := tt.Find("三张图"); ok && moved.H >= body.H { // clipped as it leaves the top
		t.Fatalf("the text did not scroll: %+v, was %+v", moved, body)
	}
	at("three 1")
}

// 画面滚轮 set to 调节音量 keeps the wheel on the volume, Alt on the pictures.
func TestNoteWheelKeepsTheVolumeChoice1463(t *testing.T) {
	t.Parallel()
	env, p, pass := noteWheelEnv(t, `"layout":"waterfall",`)
	env.a.volume = 0.5
	env.a.setPluginInputPref(p.id, pluginInputPrefs{Wheel: pluginInputVolume})
	env.tt.Frame()
	picture, _ := env.tt.Find("查看原图")
	x, y := picture.X+picture.W/2, picture.Y+picture.H/2
	env.tt.Wheel(x, y, 0, 120)
	if g := p.top().gallery; g.index != 0 || env.a.volume >= 0.5 {
		t.Fatalf("picture %d, volume %v: want the volume turned down", g.index+1, env.a.volume)
	}
	pass(time.Second)
	env.tt.HoldModifiers(ui.Alt)
	env.tt.Wheel(x, y, 0, 120)
	env.tt.HoldModifiers(0)
	if g := p.top().gallery; g.index != 1 {
		t.Fatalf("Alt + wheel shows picture %d, want 2", g.index+1)
	}
}

func TestGalleryWheelOutsideNoteLayout1463(t *testing.T) {
	t.Parallel()
	env, p, _ := noteWheelEnv(t, "")
	picture, _ := env.tt.Find("查看原图")
	env.tt.Wheel(picture.X+picture.W/2, picture.Y+picture.H/2, 0, 120)
	if g := p.top().gallery; g.index != 1 {
		t.Fatalf("shows picture %d, want 2", g.index+1)
	}
}

func TestPictureViewerWheelStepsAPost1463(t *testing.T) {
	t.Parallel()
	env, _, pass := noteWheelEnv(t, `"layout":"waterfall",`)
	tt, v := env.tt, &env.a.picViewer
	if err := tt.Click("查看原图"); err != nil {
		t.Fatal(err)
	}
	env.wait(t, "the viewer", func() bool { _, ok := tt.Find("切换图片缩放"); return ok })
	canvas, _ := tt.Find("切换图片缩放")
	x, y := canvas.X+canvas.W/2, canvas.Y+canvas.H/2
	wheel := func(dy float32, idx int, zoom float32) {
		t.Helper()
		pass(time.Second)
		tt.Wheel(x, y, 0, dy)
		tt.Frame()
		if v.idx != idx || v.zoom != zoom {
			t.Fatalf("picture %d at %v, want %d at %v", v.idx+1, v.zoom, idx+1, zoom)
		}
	}
	wheel(-120, 0, 1) // does not go round to the last
	wheel(120, 1, 1)
	tt.HoldModifiers(ui.Ctrl)
	wheel(-120, 1, 1.25)
	tt.HoldModifiers(0)
	wheel(-120, 1, 1.5) // zoomed in, it goes on zooming
	wheel(120, 1, 1.25)
	wheel(120, 1, 1)
	tt.Wheel(x, y, 0, 120) // the same spin out to the whole picture
	if v.idx != 1 {
		t.Fatal("zooming out went on to the next picture")
	}
	wheel(120, 2, 1)
	wheel(120, 2, 1) // nor from the last to the first
}
