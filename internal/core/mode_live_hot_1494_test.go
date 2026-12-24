package core

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"douyin/internal/bili"
	"douyin/internal/netproxy"
)

func TestLiveHotChannels1494(t *testing.T) {
	var twitchDown atomic.Bool
	swap(t, &newBiliService, func(bili.Config) tvBiliService { return &fakeLiveBili{} })
	swap(t, &newLiveHTTPClient, func(*netproxy.Resolver) *http.Client {
		return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body := ""
			switch u := r.URL.String(); {
			case strings.HasSuffix(u, "getLiveList?iGid=0&iPageNo=1"):
				body = `{"vList":[{"lProfileRoom":998,"sNick":"楚河","sIntroduction":"新主播","sGameFullName":"主机游戏","sScreenshot":"https://live-cover.msstatic.com/a.jpg","lTotalCount":5160729}],"iTotalPage":2}`
			case strings.HasSuffix(u, "getLiveList?iGid=0&iPageNo=2"):
				body = `{"vList":[{"lProfileRoom":7,"sNick":"七"}],"iTotalPage":2}`
			case strings.HasSuffix(u, "/mixListV1/0_0/1"):
				body = `{"code":0,"data":{"rl":[{"type":1,"rid":12821,"rn":"许嵩","nn":"白鲨"}]}}`
			case r.URL.Host == "gql.twitch.tv":
				if twitchDown.Load() {
					return nil, errors.New("connection refused")
				}
				raw, _ := io.ReadAll(r.Body)
				if strings.Contains(string(raw), "searchFor") {
					body = `{"data":{"searchFor":{"channels":{"items":[{"login":"shroud","displayName":"shroud","stream":{"title":"fps"}}]}}}}`
				} else {
					body = `{"data":{"streams":{"edges":[{"node":{"broadcaster":{"login":"strogo","displayName":"StRoGo","stream":{"title":"bo3","viewersCount":23144}}}}]}}}`
				}
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}
	})
	c := startCore(t, Config{})

	var tabs struct {
		Channels []ChannelTab `json:"channels"`
	}
	call(t, c, "GET", "/api/v1/modes/live/channels", nil, &tabs)
	for _, want := range []string{"twitch", "rec_huya", "rec_douyu", "rec_bili", "rec_dy", "rec_twitch"} {
		if !slices.ContainsFunc(tabs.Channels, func(ch ChannelTab) bool { return ch.ID == want && ch.Kind == "live" }) {
			t.Errorf("no channel %q in %+v", want, tabs.Channels)
		}
	}

	feed := func(channel, cursor string) FeedPage {
		t.Helper()
		var page FeedPage
		if code := call(t, c, "GET", "/api/v1/modes/live/feed?channel="+channel+"&cursor="+url.QueryEscape(cursor), nil, &page); code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", channel, code)
		}
		return page
	}
	page := feed("rec_huya", "")
	if len(page.Items) != 1 || !page.HasMore {
		t.Fatalf("rec_huya = %+v", page)
	}
	card := page.Items[0]
	if card.ID != "huya:998" || !card.IsLive || card.Author != "楚河" || card.Badge != "[虎牙] 直播中" || card.Extra["group"] != "虎牙热门" || !strings.Contains(card.Cover, "source=live") {
		t.Errorf("card = %+v", card)
	}
	page = feed("rec_huya", page.NextCursor)
	if len(page.Items) != 1 || page.Items[0].ID != "huya:7" {
		t.Fatalf("page 2 = %+v", page)
	}
	if page = feed("rec_huya", page.NextCursor); len(page.Items) != 0 || page.HasMore {
		t.Errorf("after the last page = %+v", page)
	}
	if page = feed("rec_douyu", ""); len(page.Items) != 1 || page.Items[0].ID != "douyu:12821" {
		t.Errorf("rec_douyu = %+v", page)
	}
	if page = feed("rec_twitch", ""); len(page.Items) != 1 || page.Items[0].ID != "twitch:strogo" {
		t.Errorf("rec_twitch = %+v", page)
	}

	// Twitch is searched with no proxy set too: the TV may reach it by a VPN.
	var found searchPage
	call(t, c, "GET", "/api/v1/search?mode=live&q=shroud", nil, &found)
	if len(found.Sections) != 1 || !slices.ContainsFunc(found.Sections[0].Items, func(m MediaCard) bool { return m.ID == "twitch:shroud" }) {
		t.Errorf("search = %+v", found)
	}

	twitchDown.Store(true)
	var failed struct {
		Error Error `json:"error"`
	}
	if code := call(t, c, "GET", "/api/v1/modes/live/feed?channel=rec_twitch", nil, &failed); code != http.StatusBadGateway || failed.Error.Code != "need_proxy" {
		t.Errorf("Twitch out of reach: HTTP %d %+v", code, failed)
	}
}
