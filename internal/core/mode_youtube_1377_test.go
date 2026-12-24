package core

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"douyin/internal/media"
	"douyin/internal/yt"
)

// nCompanion solves n as a paired desktop does, and nothing else: the TV
// client's stream needs no poToken.
type nCompanion struct{ signingCompanion }

func (nCompanion) YTPrepare(_ context.Context, req YTPrepare) (YTPrepared, error) {
	if req.OrigN == "" || req.PlayerJSURL == "" {
		return YTPrepared{}, errors.New("asked for more than n")
	}
	return YTPrepared{SolvedN: "solved-" + req.OrigN}, nil
}

// A TV synced with the desktop has its youtube-session.json, the TV login,
// and no web cookies. YouTube turns the anonymous visitor away as a bot on
// its network; the login plays, as SmartTube's does there (#1377, #1453).
func TestYTPlayUsesTheSyncedLoginWhenTheVisitorIsBotChecked(t *testing.T) {
	for _, tc := range []struct {
		name, session, tvAnswer string
		wantErr                 string // "" plays
	}{
		{"synced login", ytLoginFile("alice"), ytWatchOK, ""},
		{"login refused too", ytLoginFile("alice"), ytPlayerReload, "已登录的账号也没能通过"},
		{"no login", "", ytWatchOK, "请登录 YouTube 账号"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/watch":
					_, _ = w.Write([]byte(`<script>ytcfg.set({"INNERTUBE_CLIENT_VERSION":"2.20261201","STS":20437,"PLAYER_JS_URL":"/s/player/abc/base.js"});var ytInitialPlayerResponse = ` + ytWatchBot + `;</script>`))
				case r.URL.Path == "/youtubei/v1/player" && strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "):
					_, _ = w.Write([]byte(tc.tvAnswer))
				case r.URL.Path == "/youtubei/v1/player":
					_, _ = w.Write([]byte(ytWatchBot))
				case r.URL.Path == "/o/oauth2/token":
					_, _ = w.Write([]byte(`{"access_token":"tok","expires_in":3600}`))
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			swap(t, &newYTService, func(c yt.Config) yt.Service {
				c.HTTPClient, c.BaseURL, c.SponsorBlockURL = srv.Client(), srv.URL, srv.URL
				return yt.New(c)
			})
			c := startCore(t, Config{})
			if tc.session != "" {
				writeProfileFile(t, c, sessionFiles[ModeYouTube], tc.session)
			}
			a, err := c.mode(ModeYouTube)
			if err != nil {
				t.Fatal(err)
			}
			m := a.(*ytMode)
			var sabr *media.SABRSource
			m.stream = func(_ *PlayScope, _ context.Context, _ string, opts media.StreamOptions, _ bool) (string, error) {
				sabr = opts.SABR
				return "http://127.0.0.1/yt/stream.m3u8", nil
			}
			c.env.setOffload(nCompanion{})

			s, err := m.Play(t.Context(), nil, PlayRequest{Source: ModeYouTube, ID: "dQw4w9WgXcQ"})
			if tc.wantErr != "" {
				var ce *Error
				if !errors.As(err, &ce) || ce.Code != "youtube_verification" || !strings.Contains(ce.Message, tc.wantErr) {
					t.Fatalf("Play = %v, want youtube_verification saying %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.StreamURL == "" || s.Title != "Never Gonna Give You Up" || sabr == nil {
				t.Fatalf("Play = %+v", s)
			}
			u, _ := url.Parse(sabr.StreamingURL)
			if sabr.ClientNameID != 7 || !strings.HasPrefix(sabr.ClientVersion, "7.") || len(sabr.PoToken) != 0 || u.Query().Get("n") != "solved-ORIG" {
				t.Fatalf("SABR client %d %q, poToken %q, n %q, want the TV client's", sabr.ClientNameID, sabr.ClientVersion, sabr.PoToken, u.Query().Get("n"))
			}
			if tok, err := sabr.OnMintPo(t.Context()); err != nil || len(tok) != 0 {
				t.Fatalf("OnMintPo = %q, %v, want no web poToken for the TV client", tok, err)
			}
		})
	}
}
