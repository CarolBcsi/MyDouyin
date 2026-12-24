package livehub

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"douyin/internal/live"
)

// hotUpstream answers the hot lists as the platforms do (seen 2026-12-24).
type hotUpstream struct {
	twitchDown bool
	huyaDown   bool
	twitch     int
}

func (u *hotUpstream) RoundTrip(r *http.Request) (*http.Response, error) {
	code, body := http.StatusOK, ""
	switch url := r.URL.String(); {
	case strings.HasPrefix(url, "https://live.huya.com/liveHttpUI/getLiveList") && u.huyaDown:
		code = http.StatusBadGateway
	case url == "https://live.huya.com/liveHttpUI/getLiveList?iGid=0&iPageNo=1":
		body = `{"vList":[{"lProfileRoom":998,"sNick":"楚河","sIntroduction":"新主播","sGameFullName":"主机游戏","sScreenshot":"http://live-cover.msstatic.com/a.jpg","sAvatar180":"","lTotalCount":5160729},
			{"lProfileRoom":0,"sNick":"no room"},{"lProfileRoom":11342412,"sNick":"阿福","sIntroduction":"","sRoomName":"上分"}],"iPageNo":1,"iTotalPage":2}`
	case url == "https://live.huya.com/liveHttpUI/getLiveList?iGid=0&iPageNo=2":
		body = `{"vList":[{"lProfileRoom":11342412,"sNick":"阿福"},{"lProfileRoom":7,"sNick":"七"}],"iPageNo":2,"iTotalPage":2}`
	case strings.HasSuffix(url, "/gapi/rkc/directory/mixListV1/0_0/1"):
		body = `{"code":0,"msg":"success","data":{"rl":[{"type":1,"rid":12821,"rn":"许嵩","nn":"白鲨","c2name":"穿越火线","rs16":"https://rpic.douyucdn.cn/a","ol":2386751},{"type":2,"rid":5}]}}`
	case strings.Contains(url, "/gapi/rkc/directory/mixListV1/0_0/"):
		body = `{"code":1,"msg":"请求参数不合法","data":""}`
	case r.URL.Host == "gql.twitch.tv":
		u.twitch++
		body = `{"data":{"streams":{"edges":[{"node":{"broadcaster":{"login":"Strogo","displayName":"StRoGo","stream":{"title":"bo3","viewersCount":23144}}}}]}}}`
		if u.twitchDown {
			body = `{"errors":[{"message":"failed integrity check"}],"data":{"streams":null}}`
		}
	default:
		code = http.StatusNotFound
	}
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func newHotHub(t *testing.T, u *hotUpstream) *Hub {
	t.Helper()
	h, err := New(Config{HTTPClient: &http.Client{Transport: u}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func hotIDs(rooms []live.SearchRoom) string {
	var ids []string
	for _, r := range rooms {
		ids = append(ids, string(r.Platform)+":"+r.RoomID)
	}
	return strings.Join(ids, " ")
}

func TestHotPagesOnePlatformWithoutRepeats(t *testing.T) {
	for _, tc := range []struct {
		platform live.Platform
		pages    []string
	}{
		{live.PlatformHuya, []string{"huya:998 huya:11342412", "huya:7", "", ""}},
		{live.PlatformDouyu, []string{"douyu:12821", "", ""}},
		{live.PlatformTwitch, []string{"twitch:strogo", ""}},
	} {
		next := newHotHub(t, &hotUpstream{}).Hot(t.Context(), tc.platform)
		for i, want := range tc.pages {
			rooms, err := next()
			if got := hotIDs(rooms); err != nil || got != want {
				t.Errorf("%s page %d = %q, %v; want %q", tc.platform, i+1, got, err, want)
			}
		}
	}

	rooms, _ := newHotHub(t, &hotUpstream{}).Hot(t.Context(), live.PlatformHuya)()
	want := live.SearchRoom{
		Platform: live.PlatformHuya, RoomID: "998", Title: "新主播", Anchor: "楚河", Category: "主机游戏",
		Cover: "https://live-cover.msstatic.com/a.jpg", Online: 5160729, State: live.StateLive,
	}
	if rooms[0] != want {
		t.Errorf("huya room = %+v, want %+v", rooms[0], want)
	}
	if rooms[1].Title != "上分" {
		t.Errorf("untitled room = %+v", rooms[1])
	}
}

func TestHotRetriesTheFailedPage(t *testing.T) {
	u := &hotUpstream{huyaDown: true}
	next := newHotHub(t, u).Hot(t.Context(), live.PlatformHuya)
	if _, err := next(); err == nil {
		t.Fatal("no error from a failing Huya")
	}
	u.huyaDown = false
	if rooms, err := next(); err != nil || hotIDs(rooms) != "huya:998 huya:11342412" {
		t.Fatalf("retry = %q, %v", hotIDs(rooms), err)
	}
}

func TestHotEveryPlatform(t *testing.T) {
	u := &hotUpstream{twitchDown: true}
	h := newHotHub(t, u)
	rooms, err := h.Hot(t.Context(), "")()
	if err != nil || hotIDs(rooms) != "huya:998 douyu:12821 huya:11342412" {
		t.Fatalf("with Twitch down = %q, %v", hotIDs(rooms), err)
	}
	if _, err := h.Hot(t.Context(), "")(); err != nil || u.twitch != 1 {
		t.Fatalf("Twitch asked %d times, %v; it was just out of reach", u.twitch, err)
	}
	u.twitchDown = false
	if rooms, err := h.Hot(t.Context(), live.PlatformTwitch)(); err != nil || len(rooms) != 1 {
		t.Fatalf("Twitch alone = %v, %v", rooms, err)
	}
	if rooms, _ := h.Hot(t.Context(), "")(); hotIDs(rooms) != "huya:998 douyu:12821 twitch:strogo huya:11342412" {
		t.Fatalf("with Twitch back = %q", hotIDs(rooms))
	}
}
