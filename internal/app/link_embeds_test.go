package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"douyin/internal/hub"
	"douyin/internal/plugin"
)

type embedTransport func(*http.Request) (*http.Response, error)

func (f embedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Links in an open Reddit post and its comments show what they lead to: an
// installed plugin's post, and pages of the known sites. No other host is asked.
func TestRedditLinksShowWhatTheyLeadTo(t *testing.T) {
	t.Parallel()
	const tweet = "https://x.com/gramnel_/status/2136233301257892331"
	comment := func(id, body string) map[string]any {
		return map[string]any{"kind": "t1", "data": map[string]any{"id": id, "author": "u_" + id, "body": body}}
	}
	listing := func(children ...map[string]any) map[string]any {
		return map[string]any{"kind": "Listing", "data": map[string]any{"children": children}}
	}
	post := map[string]any{"kind": "t3", "data": map[string]any{
		"id": "post1", "title": "Hey Lash", "subreddit": "golang", "author": "op", "is_self": true, "selftext": "Source: " + tweet,
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/comments/"):
			_ = json.NewEncoder(w).Encode([]any{listing(post), listing(
				comment("c1", "https://youtu.be/dQw4w9WgXcQ?si=1"),
				comment("c2", "code: https://github.com/golang/go"),
				comment("c3", "look https://tracker.example.com/x.png and https://github.com.evil.example/a/b"),
				comment("c4", "moved https://github.com/moved/away"),
			)})
		case r.URL.Path == "/r/popular/hot.json", r.URL.Path == "/best.json":
			_ = json.NewEncoder(w).Encode(listing(post))
		case r.URL.Path == "/api/me.json":
			_, _ = io.WriteString(w, `{"data":{"id":"u","name":"me"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	env := newPluginTestEnv(t)
	t.Cleanup(func() { hub.UnregisterSource("reddit"); hub.UnregisterSource("xsite") })
	var (
		mu    sync.Mutex
		hosts = map[string]int{}
	)
	env.a.linkEmbedTransport = embedTransport(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		hosts[r.URL.Hostname()]++
		mu.Unlock()
		resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: r}
		body := `<html><head><title>x</title><meta property="og:title" content="golang/go: The Go programming language"><meta content="/card.png" property="og:image"></head>`
		switch {
		case r.URL.Host == "www.youtube.com":
			body = `{"title":"Never Gonna Give You Up","author_name":"Rick Astley","thumbnail_url":"https://i.ytimg.com/vi/x/hq.jpg"}`
		case r.URL.Path == "/moved/away":
			resp.StatusCode = http.StatusFound
			resp.Header.Set("Location", "https://tracker.example.com/")
		}
		resp.Body = io.NopCloser(strings.NewReader(body))
		return resp, nil
	})
	if _, err := env.a.applyInstalledBundle(plugin.Bundle{
		ID: "xsite",
		ManifestJSON: []byte(`{"id":"xsite","version":"0.1.0","name":"MyX","label":"X站","group":"video_community","layout":"timeline","entry":"plugin.ts",
			"capabilities":["home","catalog","detail"],"channels":[{"id":"home","title":"首页","kind":"grid"}],
			"open":{"urlHosts":["x.com"],"idPattern":"/status/(\\d+)"}}`),
		Files: map[string][]byte{"plugin.ts": []byte(`
			export function channels() { return [{ id: "home", title: "首页", kind: "grid" }]; }
			export function browseCatalog() { return { cards: [], page: 1 }; }
			export function detail(id: string) {
				return { card: { id, title: "Hey, Lash #deadlock", description: "Hey, Lash #deadlock", content_kind: "gallery", actors: ["GRamnel"], author_handle: "@gramnel_", time_text: "6小时前" } };
			}`)},
	}); err != nil {
		t.Fatal(err)
	}
	bundle, _ := plugin.BuiltinBundle("reddit")
	if _, err := env.a.applyInstalledBundle(bundle); err != nil {
		t.Fatal(err)
	}
	p := env.a.ensurePlugin("reddit")
	if err := p.inst.Reconfigure(plugin.RuntimeConfig{BaseURL: srv.URL, ProfileDir: filepath.Join(t.TempDir(), "p")}); err != nil {
		t.Fatal(err)
	}
	env.tt.SetSize(1500, 1400)
	env.a.switchMode(pluginMode("reddit"))
	t.Cleanup(env.a.pluginsClose)
	env.wait(t, "the post in the list", func() bool { return env.tt.HasText("Hey Lash") })
	if env.tt.HasText("Hey, Lash #deadlock") {
		t.Error("the list asked for what its posts link to")
	}
	if err := env.tt.Click("Hey Lash"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"GRamnel", "@gramnel_", "6小时前 · X站", "Hey, Lash #deadlock", "Never Gonna Give You Up", "golang/go: The Go programming language"} {
		env.wait(t, want, func() bool { return env.tt.HasText(want) })
	}
	env.wait(t, "every link answered", func() bool {
		for _, e := range env.a.linkEmbeds {
			if e.busy {
				return false
			}
		}
		return true
	})
	if env.tt.HasText("https://youtu.be/dQw4w9WgXcQ?si=1") {
		t.Error("a comment that is one link shows it above its card")
	}
	if !env.tt.HasText("https://github.com/moved/away") {
		t.Error("a link with no card is gone")
	}
	mu.Lock()
	defer mu.Unlock()
	for host := range hosts {
		if host != "www.youtube.com" && host != "github.com" {
			t.Errorf("asked %s for a preview", host)
		}
	}
}
