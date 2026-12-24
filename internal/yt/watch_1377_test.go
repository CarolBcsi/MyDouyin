package yt

import (
	"strings"
	"testing"
	"time"
)

const pageYTCfg = `ytcfg.set({"INNERTUBE_CLIENT_VERSION":"2.20261201","STS":20400,"PLAYER_JS_URL":"/s/player/abc/base.js"});` +
	`var ytInitialData = {"contents":{"videoPrimaryInfoRenderer":{"title":{"simpleText":"From the page"}}}};`

// A TV has a TV login and no web cookies, and with a companion signing for
// it knows no signatureTimestamp but the watch page's (#1377, #1453).
func TestWatchPassesABotCheckedWatchPage(t *testing.T) {
	const page, player = " /watch", " /youtubei/v1/player"
	for _, tc := range []struct {
		name    string
		answers map[string]string
		off     bool // 播放时携带 YouTube 登录态
		plays   string
		title   string
		asked   []string
	}{
		{"/player plays anonymously", map[string]string{"anon /watch": playerLogin, "anon": playerPlays("anon", ""), "tv": playerPlays("tv", "")},
			false, "anon", "anon", []string{"anon" + page, "anon" + player}},
		{"the TV login plays", map[string]string{"anon": playerLogin, "tv": playerPlays("tv", "")},
			false, "tv", "From the page", []string{"anon" + page, "anon" + player, "tv" + player}},
		{"the TV login plays with an ad", map[string]string{"anon": playerLogin, "tv": playerPlays("tv", adSlot)},
			false, "tv", "From the page", []string{"anon" + page, "anon" + player, "tv" + player}},
		{"with the switch off too", map[string]string{"anon": playerReload, "tv": playerPlays("tv", "")},
			true, "tv", "From the page", []string{"anon" + page, "anon" + player, "tv" + player}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &loginYouTube{answers: tc.answers, ytcfg: pageYTCfg}
			c := f.client(t, Config{AnonymousFirst: func() bool { return tc.off }})
			c.session.OAuth = &oauthToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}
			// The second video is asked for as the first: the page's
			// signatureTimestamp does not move Watch off the page.
			for range 2 {
				ws := f.watch(t, c, tc.plays, tc.asked...)
				if ws.NeedSignIn || ws.TVClient != (tc.plays == "tv") || ws.Detail.Title != tc.title || !strings.HasSuffix(ws.PlayerJSURL, "/s/player/abc/base.js") || ws.Detail.DurationSec != 213 {
					t.Fatalf("session = %+v", ws)
				}
			}
		})
	}

	// The player script is known, as once the TV's own signer has run.
	f := &loginYouTube{answers: map[string]string{"anon": playerLogin, "tv": playerPlays("tv", "")}, ytcfg: pageYTCfg}
	c := f.client(t, Config{})
	c.session.OAuth = &oauthToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}
	c.SetSigning("https://www.youtube.com/s/player/abc/base.js", 20400)
	f.watch(t, c, "tv", "anon"+player, "anon"+page, "tv"+player)

	// A page without the signatureTimestamp leaves it to the player script,
	// read once.
	f = &loginYouTube{answers: map[string]string{"anon": playerLogin, "tv": playerPlays("tv", ""), "anon /s/player/abc/base.js": `a={signatureTimestamp:20400}`},
		ytcfg: strings.Replace(pageYTCfg, `"STS":20400,`, "", 1)}
	c = f.client(t, Config{})
	c.session.OAuth = &oauthToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}
	f.watch(t, c, "tv", "anon"+page, "anon /s/player/abc/base.js", "anon"+player, "tv"+player)
	f.watch(t, c, "tv", "anon"+page, "anon"+player, "tv"+player)

	// Refused every way, the answer is still the bot check.
	f = &loginYouTube{answers: map[string]string{"anon": playerLogin, "tv": playerReload}, ytcfg: pageYTCfg}
	c = f.client(t, Config{})
	c.session.OAuth = &oauthToken{AccessToken: "tok", ExpiresAt: time.Now().Add(time.Hour)}
	if ws, err := c.Watch(t.Context(), "dQw4w9WgXcQ"); err != nil || !ws.NeedSignIn || !strings.Contains(ws.PlayabilityErr, "机器人") {
		t.Fatalf("Watch = %+v, %v, want the bot check", ws, err)
	}
}
