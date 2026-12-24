package yt

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	signedCookie = "SAPISID=abc; __Secure-3PAPISID=third; LOGIN_INFO=xyz"
	adSlot       = `,"adSlots":[{"adSlotRenderer":{"adSlotMetadata":{"triggerEvent":"SLOT_TRIGGER_EVENT_BEFORE_CONTENT"}}}]`
)

// playerPlays is a player answer whose stream is named after who asked.
func playerPlays(who, extra string) string {
	return `{"playabilityStatus":{"status":"OK"},"videoDetails":{"videoId":"dQw4w9WgXcQ","title":"` + who + `","lengthSeconds":"213"},` +
		`"streamingData":{"serverAbrStreamingUrl":"https://rr1.googlevideo.com/videoplayback?who=` + who + `","adaptiveFormats":[{"itag":137,"mimeType":"video/mp4; codecs=\"avc1.640028\"","height":1080}]},` +
		`"playerConfig":{"mediaCommonConfig":{"mediaUstreamerRequestConfig":{"videoPlaybackUstreamerConfig":"AQID"}}}` + extra + `}`
}

// loginYouTube answers playback requests by who asks: "web" with the web
// sign-in's cookies, "tv" with the TV login's token, "anon" otherwise.
type loginYouTube struct {
	answers map[string]string // by who, or "who /path" for one path alone; "401" is that HTTP status
	ytcfg   string            // the watch page's ytcfg.set call
	asked   []string          // who asked, and for what
	last    http.Header
}

func (f *loginYouTube) client(t *testing.T, cfg Config) *Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := "anon"
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			who = "tv"
		} else if strings.Contains(r.Header.Get("Cookie"), "SAPISID") {
			who = "web"
		}
		f.asked, f.last = append(f.asked, who+" "+r.URL.Path), r.Header.Clone()
		if who == "web" {
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) == nil && getPath(body, "context", "client", "visitorData") != nil {
				t.Error("the anonymous visitor's visitorData went out with the account's cookies")
			}
		}
		answer, ok := f.answers[who+" "+r.URL.Path]
		if !ok {
			answer = f.answers[who]
		}
		switch {
		case strings.HasPrefix(answer, "401"):
			http.Error(w, "no", http.StatusUnauthorized)
		case r.URL.Path == "/watch":
			_, _ = w.Write([]byte(`<script>` + f.ytcfg + `var ytInitialPlayerResponse = ` + answer + `;</script>`))
		default:
			_, _ = w.Write([]byte(answer))
		}
	}))
	t.Cleanup(srv.Close)
	cfg.HTTPClient, cfg.BaseURL = srv.Client(), srv.URL
	return New(cfg)
}

func (f *loginYouTube) watch(t *testing.T, c *Client, wantWho string, wantAsked ...string) *WatchSession {
	t.Helper()
	f.asked = nil
	ws, err := c.Watch(t.Context(), "dQw4w9WgXcQ")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(ws.ServerABRURL, "who="+wantWho) || ws.PlayabilityErr != "" {
		t.Fatalf("plays %q (%q), want the %s stream; asked %q", ws.ServerABRURL, ws.PlayabilityErr, wantWho, f.asked)
	}
	if got, want := strings.Join(f.asked, ", "), strings.Join(wantAsked, ", "); got != want {
		t.Fatalf("asked %s, want %s", got, want)
	}
	return ws
}

func webSignedIn() string { return signedCookie }

func TestWatchPlaysAsTheWebSignInFirst(t *testing.T) {
	f := &loginYouTube{answers: map[string]string{"web": playerPlays("web", ""), "anon": playerPlays("anon", adSlot)}}
	c := f.client(t, Config{WebCookies: webSignedIn})
	now := time.Unix(1_800_000_000, 0)
	c.nowFn = func() time.Time { return now }
	c.visitorData = "anonymous-visitor"

	f.watch(t, c, "web", "web /watch") // before the player script is known
	c.SetSigning("https://www.youtube.com/s/player/abc/base.js", 20437)
	if ws := f.watch(t, c, "web", "web /youtubei/v1/player"); !ws.SignedIn || ws.SABRClient() != 1 {
		t.Fatalf("SignedIn=%v SABR client %d, want the web client signed in", ws.SignedIn, ws.SABRClient())
	}
	hash := func(sid string) string {
		sum := sha1.Sum([]byte("1800000000 " + sid + " https://www.youtube.com"))
		return "1800000000_" + hex.EncodeToString(sum[:])
	}
	if got, want := f.last.Get("Authorization"), "SAPISIDHASH "+hash("abc")+" SAPISID3PHASH "+hash("third"); got != want {
		t.Fatalf("Authorization = %q, want %q", got, want)
	}
	if f.last.Get("Cookie") != signedCookie || f.last.Get("X-Origin") != "https://www.youtube.com" || f.last.Get("X-Goog-Visitor-Id") != "" {
		t.Fatalf("signed-in headers = %v", f.last)
	}
	for k, v := range c.MediaHeaders() {
		if strings.Contains(v, "abc") || k == "Cookie" {
			t.Fatalf("the sign-in leaked into the media headers: %s", k)
		}
	}
}

func TestWatchFallsBackToAnonymousWhenTheSignInFails(t *testing.T) {
	const player, watch = " /youtubei/v1/player", " /watch"
	for name, refusal := range map[string]string{"HTTP 401": "401", "bot check": playerLogin, "damaged": `{`} {
		t.Run(name, func(t *testing.T) {
			f := &loginYouTube{answers: map[string]string{"web": refusal, "anon": playerPlays("anon", "")}}
			c := f.client(t, Config{WebCookies: webSignedIn})
			now := time.Now()
			c.nowFn = func() time.Time { return now }

			f.watch(t, c, "anon", "web"+watch, "anon"+watch)
			c.SetSigning("https://www.youtube.com/s/player/abc/base.js", 20437)
			f.watch(t, c, "anon", "anon"+player) // the refusal is remembered
			now = now.Add(accountPause + time.Second)
			f.watch(t, c, "anon", "web"+player, "anon"+player)
		})
	}
}

func TestWatchStaysAnonymousWithoutTheSwitchOrASignIn(t *testing.T) {
	off := func() bool { return true }
	for name, cfg := range map[string]Config{
		"switched off": {WebCookies: webSignedIn, AnonymousFirst: off},
		"no sign-in":   {WebCookies: func() string { return "" }},
	} {
		t.Run(name, func(t *testing.T) {
			f := &loginYouTube{answers: map[string]string{"web": playerPlays("web", ""), "tv": playerPlays("tv", ""), "anon": playerPlays("anon", adSlot)}}
			c := f.client(t, cfg)
			if name == "switched off" {
				c.session.OAuth = &oauthToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}
			}
			f.watch(t, c, "anon", "anon /watch")
			c.SetSigning("https://www.youtube.com/s/player/abc/base.js", 20437)
			f.watch(t, c, "anon", "anon /youtubei/v1/player")
		})
	}
	// Off, the sign-in still answers a bot check, as before the switch.
	f := &loginYouTube{answers: map[string]string{"web": playerPlays("web", ""), "anon": playerLogin}}
	f.watch(t, f.client(t, Config{WebCookies: webSignedIn, AnonymousFirst: off}), "web", "anon /watch", "web /watch")
}

// A TV login is all most accounts have: it takes over only where it spares
// the anonymous answer's ad.
func TestWatchTakesTheTVLoginsStreamWhenItHasNoPreroll(t *testing.T) {
	const player = " /youtubei/v1/player"
	drm := strings.Replace(playerPlays("tv", ""), `"itag":137,`, `"itag":137,"drmFamilies":["WIDEVINE"],`, 1)
	placement := `,"adPlacements":[{"adPlacementRenderer":{"config":{"adPlacementConfig":{"kind":"AD_PLACEMENT_KIND_START"}}}}]`
	for _, tc := range []struct {
		name, anon, tv, plays string
		first, second         []string
	}{
		{"Premium", playerPlays("anon", adSlot), playerPlays("tv", ""), "tv", []string{"anon" + player, "tv" + player}, []string{"anon" + player, "tv" + player}},
		{"ads for the account too", playerPlays("anon", adSlot), playerPlays("tv", placement), "anon", []string{"anon" + player, "tv" + player}, []string{"anon" + player}},
		{"TV client refused", playerPlays("anon", adSlot), playerReload, "anon", []string{"anon" + player, "tv" + player}, []string{"anon" + player}},
		{"DRM only", playerPlays("anon", adSlot), drm, "anon", []string{"anon" + player, "tv" + player}, []string{"anon" + player}},
		{"no ad", playerPlays("anon", ""), playerPlays("tv", ""), "anon", []string{"anon" + player}, []string{"anon" + player}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &loginYouTube{answers: map[string]string{"anon": tc.anon, "tv": tc.tv}}
			c := f.client(t, Config{})
			c.session.OAuth = &oauthToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}
			c.SetSigning("https://www.youtube.com/s/player/abc/base.js", 20437)

			ws := f.watch(t, c, tc.plays, tc.first...)
			if wantClient := map[string]int{"tv": 7, "anon": 1}[tc.plays]; ws.SABRClient() != wantClient || ws.Detail.Title != "anon" || ws.PlayerJSURL == "" {
				t.Fatalf("SABR client %d title %q js %q, want client %d with the anonymous answer's details", ws.SABRClient(), ws.Detail.Title, ws.PlayerJSURL, wantClient)
			}
			f.watch(t, c, tc.plays, tc.second...)
		})
	}
}

// A stream refused as it opens is the account's fault: the next try is
// anonymous. One that has played for hours has only expired.
func TestRenewGoesAnonymousAfterAnAccountsStreamIsTurnedAway(t *testing.T) {
	for _, tc := range []struct {
		after time.Duration
		plays string
	}{{10 * time.Second, "anon"}, {6 * time.Hour, "web"}} {
		f := &loginYouTube{answers: map[string]string{"web": playerPlays("web", ""), "anon": playerPlays("anon", "")}}
		c := f.client(t, Config{WebCookies: webSignedIn})
		c.SetSigning("https://www.youtube.com/s/player/abc/base.js", 20437)
		now := time.Now()
		c.nowFn = func() time.Time { return now }
		ws := f.watch(t, c, "web", "web /youtubei/v1/player")
		now = now.Add(tc.after)
		ws, err := Renew(t.Context(), c, ws)
		if err != nil || !strings.HasSuffix(ws.ServerABRURL, "who="+tc.plays) {
			t.Fatalf("after %v: %q, %v, want the %s stream", tc.after, ws.ServerABRURL, err, tc.plays)
		}
	}
}
