package plugin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// mediaServerPlugins are MyEmby and MyJellyfin, each signed in to its mock server as alice.
var mediaServerPlugins = []struct {
	id, password string
	open         func(t *testing.T) (Instance, string)
}{
	{"emby", "super_secret_pw_99!", func(t *testing.T) (Instance, string) {
		srv, _ := newMockEmbyServer(t, "")
		t.Cleanup(srv.Close)
		return openTestEmby(t, srv.URL, RegistryOptions{}), srv.URL
	}},
	{"jellyfin", "jf_secret_pw_99!", func(t *testing.T) (Instance, string) {
		srv, _ := newMockJellyfinServer(t, mockJellyfinOptions{})
		t.Cleanup(srv.Close)
		return openTestJellyfin(t, srv.URL, RegistryOptions{}), srv.URL
	}},
}

// A password or key left blank is the saved one on the server it was entered
// for, and is never sent to another server.
func TestMediaServerSecretsStayWithTheirServer(t *testing.T) {
	t.Parallel()
	for _, tc := range mediaServerPlugins {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var got strings.Builder
			other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/System/Info/Public") {
					io.WriteString(w, `{"ServerName":"Other","Version":"10.10.7","Id":"other"}`)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				got.WriteString(r.URL.String())
				_ = r.Header.Write(&got)
				_, _ = io.Copy(&got, r.Body)
				w.WriteHeader(http.StatusUnauthorized)
			}))
			defer other.Close()

			inst, home := tc.open(t)
			call := func(action string, payload map[string]string) error {
				_, err := inst.(Configurable).CallAction(context.Background(), action, payload)
				return err
			}
			signIn := func(server, mode, user string) error {
				return call("test_and_save", map[string]string{"server_url": server, "auth_mode": mode, "username": user})
			}

			if err := signIn(home+"/", "password", "alice"); err != nil {
				t.Fatalf("a blank password on the same server: %v", err)
			}
			if signIn(other.URL, "password", "alice") == nil {
				t.Fatal("the other server let alice in")
			}
			// Typed for home and saved field by field, then the address changes.
			for _, a := range [][2]string{{"set_password", "typed_pw"}, {"set_api_key", "typed_key"}, {"set_server_url", other.URL}} {
				if err := call(a[0], map[string]string{"value": a[1]}); err != nil {
					t.Fatalf("%s: %v", a[0], err)
				}
			}
			_ = signIn(other.URL, "password", "alice")
			if err := signIn(other.URL, "apikey", ""); err == nil || !strings.Contains(err.Error(), "API 密钥") {
				t.Fatalf("a blank key on the other server: %v, want to be asked for one", err)
			}

			mu.Lock()
			defer mu.Unlock()
			if got.Len() == 0 {
				t.Fatal("the other server was never asked")
			}
			for _, secret := range []string{tc.password, "typed_pw", "typed_key"} {
				if strings.Contains(got.String(), secret) {
					t.Errorf("the other server was sent %q", secret)
				}
			}
		})
	}
}

// Each transcoded line asks for its own size and bitrate, in the names both
// servers' master.m3u8 reads, and 最大码率 lowers it.
func TestMediaServerTranscodeLimits(t *testing.T) {
	t.Parallel()
	for _, tc := range mediaServerPlugins {
		t.Run(tc.id, func(t *testing.T) {
			t.Parallel()
			inst, _ := tc.open(t)
			ctx := context.Background()
			check := func(name, raw, width, height, bitrate string) {
				t.Helper()
				u, err := url.Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
				q := map[string]string{}
				for k, v := range u.Query() {
					k = strings.ToLower(k)
					if _, twice := q[k]; twice || len(v) != 1 {
						t.Errorf("%s names %s twice: %s", name, k, raw)
					}
					q[k] = v[0]
				}
				if q["maxwidth"] != width || q["maxheight"] != height || q["videobitrate"] != bitrate {
					t.Errorf("%s = %sx%s at %s, want %sx%s at %s", name, q["maxwidth"], q["maxheight"], q["videobitrate"], width, height, bitrate)
				}
			}
			for _, step := range []struct{ max, at1080, at720 string }{{"0", "20000000", "8000000"}, {"4000000", "4000000", "4000000"}} {
				if _, err := inst.(Configurable).CallAction(ctx, "set_max_bitrate", map[string]string{"value": step.max}); err != nil {
					t.Fatal(err)
				}
				st, err := inst.ResolvePlayable(ctx, "mov_dune", "")
				if err != nil {
					t.Fatal(err)
				}
				seen := 0
				for _, l := range st.Lines {
					switch {
					case strings.HasPrefix(l.ID, "hls1080:"):
						check(l.ID, l.URL, "1920", "1080", step.at1080)
						seen++
					case strings.HasPrefix(l.ID, "hls720:"):
						check(l.ID, l.URL, "1280", "720", step.at720)
						seen++
					}
				}
				if seen < 2 || len(st.AudioTracks) == 0 {
					t.Fatalf("%d transcoded lines, %d audio tracks", seen, len(st.AudioTracks))
				}
				check("audio track", st.AudioTracks[0].StreamURL, "1920", "1080", step.at1080)
			}
		})
	}
}
