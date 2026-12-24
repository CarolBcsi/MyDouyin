package dy

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/sign"
)

func TestSearchUsersEnrichesStaleOfflineLiveStatusFromProfile(t *testing.T) {
	t.Parallel()
	var discoverHits, profileHits atomic.Int32
	c := &Client{
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/aweme/v1/web/discover/search/":
				discoverHits.Add(1)
				// Search index lags 10+ minutes behind live start and still reports live_status=0.
				body := `{"status_code":0,"has_more":0,"user_list":[{"user_info":{"sec_uid":"sec-fresh","uid":"501","nickname":"刚开播主播","unique_id":"fresh_live","live_status":0}}]}`
				return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
			case "/aweme/v1/web/user/profile/other/":
				profileHits.Add(1)
				if got := r.URL.Query().Get("sec_user_id"); got != "sec-fresh" {
					t.Errorf("unexpected profile sec_user_id=%q", got)
				}
				// Real-time profile reports live_status=1 with numeric web_rid and omitted status (0).
				body := `{"status_code":0,"user":{"sec_uid":"sec-fresh","uid":"501","nickname":"刚开播主播","unique_id":"fresh_live","live_status":1,"room_id_str":"990011","room_data":"{\"id_str\":\"990011\",\"title\":\"刚开播聊天\",\"owner\":{\"id_str\":\"501\",\"nickname\":\"刚开播主播\",\"sec_uid\":\"sec-fresh\",\"web_rid\":887766}}"}}`
				return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
			default:
				return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})},
		signer: sign.New(ua),
	}
	c.login.Store(&login{cookie: "sessionid=s"})

	users, err := c.SearchUsers("刚开播主播")
	if err != nil {
		t.Fatalf("SearchUsers: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("users len = %d, want 1", len(users))
	}
	u := users[0]
	if u.Live == nil || u.Live.Live == nil {
		t.Fatalf("expected real-time live status from profile, got %+v", u)
	}
	if u.Live.Live.WebRID != "887766" || u.Live.Live.RoomID != "990011" {
		t.Fatalf("live room = %+v, want web_rid=887766 room_id=990011", u.Live.Live)
	}
	if discoverHits.Load() != 1 || profileHits.Load() != 1 {
		t.Fatalf("hits discover=%d profile=%d, want 1 and 1", discoverHits.Load(), profileHits.Load())
	}
}

func TestSearchUsersLiveProbeBoundedAndPrioritizesMatch(t *testing.T) {
	t.Parallel()
	var profileHits, inFlight, maxInFlight atomic.Int32
	var probedMatch, probedAlreadyLive atomic.Bool

	c := &Client{
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/aweme/v1/web/discover/search/":
				// Index 0 is already live (must NOT be probed).
				// Indices 1..4 are generic offline hits.
				// Index 5 is the exact keyword match with stale live_status=0 (MUST be prioritized and probed).
				// Indices 6..7 are extra offline hits beyond searchLiveProbeMax.
				body := `{"status_code":0,"has_more":0,"user_list":[
					{"user_info":{"sec_uid":"sec-already-live","uid":"1","nickname":"已开播","live_status":1,"room_id_str":"10","room_data":"{\"id_str\":\"10\",\"status\":2,\"owner\":{\"web_rid\":\"w10\"}}"}},
					{"user_info":{"sec_uid":"sec-1","uid":"2","nickname":"路人一","live_status":0}},
					{"user_info":{"sec_uid":"sec-2","uid":"3","nickname":"路人二","live_status":0}},
					{"user_info":{"sec_uid":"sec-3","uid":"4","nickname":"路人三","live_status":0}},
					{"user_info":{"sec_uid":"sec-4","uid":"5","nickname":"路人四","live_status":0}},
					{"user_info":{"sec_uid":"sec-target","uid":"6","nickname":"目标主播","unique_id":"target_anchor","live_status":0}},
					{"user_info":{"sec_uid":"sec-6","uid":"7","nickname":"路人六","live_status":0}},
					{"user_info":{"sec_uid":"sec-7","uid":"8","nickname":"路人七","live_status":0}}
				]}`
				return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
			case "/aweme/v1/web/user/profile/other/":
				cur := inFlight.Add(1)
				for {
					prev := maxInFlight.Load()
					if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer inFlight.Add(-1)
				profileHits.Add(1)
				time.Sleep(15 * time.Millisecond)

				sec := r.URL.Query().Get("sec_user_id")
				if sec == "sec-already-live" {
					probedAlreadyLive.Store(true)
				}
				if sec == "sec-target" {
					probedMatch.Store(true)
					body := `{"status_code":0,"user":{"sec_uid":"sec-target","uid":"6","nickname":"目标主播","live_status":1,"room_id_str":"606","room_data":"{\"id_str\":\"606\",\"status\":2,\"title\":\"目标直播间\",\"owner\":{\"id_str\":\"6\",\"nickname\":\"目标主播\",\"sec_uid\":\"sec-target\",\"web_rid\":\"w606\"}}"}}`
					return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
				}
				body := fmt.Sprintf(`{"status_code":0,"user":{"sec_uid":%q,"nickname":"路人","live_status":0}}`, sec)
				return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
			default:
				return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})},
		signer: sign.New(ua),
	}
	c.login.Store(&login{cookie: "sessionid=s"})

	users, err := c.SearchUsers("目标主播")
	if err != nil {
		t.Fatalf("SearchUsers: %v", err)
	}
	if probedAlreadyLive.Load() {
		t.Fatal("already-live account should not be probed")
	}
	if !probedMatch.Load() {
		t.Fatal("exact keyword match at index 5 was not prioritized for live probe")
	}
	if users[5].Live == nil || users[5].Live.Live.WebRID != "w606" {
		t.Fatalf("target user live = %+v, want web_rid=w606", users[5].Live)
	}
	if got := profileHits.Load(); got > searchLiveProbeMax {
		t.Fatalf("profile probe count = %d, want <= %d", got, searchLiveProbeMax)
	}
	if got := maxInFlight.Load(); got > searchLiveProbeConcurrency {
		t.Fatalf("max concurrent profile probes = %d, want <= %d", got, searchLiveProbeConcurrency)
	}
}

func TestProfileLiveReflowFallbackWhenRoomDataOmitted(t *testing.T) {
	t.Parallel()
	c := &Client{
		http: &http.Client{Transport: funcRT(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.URL.Path == "/aweme/v1/web/user/profile/other/":
				// live_status=1 + room_id_str present, but room_data omitted.
				body := `{"status_code":0,"user":{"sec_uid":"sec-reflow","uid":"77","nickname":"无RoomData主播","live_status":1,"room_id_str":"776655"}}`
				return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
			case strings.HasPrefix(r.URL.String(), liveReflowURL):
				if got := r.URL.Query().Get("room_id"); got != "776655" {
					t.Errorf("reflow room_id = %q, want 776655", got)
				}
				body := `{"status_code":0,"data":{"room":{"id_str":"776655","status":2,"title":"刚开播房间","owner":{"id_str":"77","nickname":"无RoomData主播","sec_uid":"sec-reflow","web_rid":"w776655"}}}}`
				return &http.Response{StatusCode: 200, Status: "200 OK", Body: io.NopCloser(strings.NewReader(body))}, nil
			default:
				return &http.Response{StatusCode: 404, Status: "404 Not Found", Body: io.NopCloser(strings.NewReader(""))}, nil
			}
		})},
		signer: sign.New(ua),
	}
	c.login.Store(&login{cookie: "sessionid=s"})

	u, err := c.Profile("sec-reflow")
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if u.Live == nil || u.Live.Live == nil {
		t.Fatalf("expected live room from reflow fallback, got %+v", u)
	}
	if u.Live.Live.WebRID != "w776655" || u.Live.Live.RoomID != "776655" {
		t.Fatalf("live room = %+v, want web_rid=w776655 room_id=776655", u.Live.Live)
	}
}
