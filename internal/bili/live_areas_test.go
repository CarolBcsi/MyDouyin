package bili

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLiveAreas(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch q := r.URL.Query(); r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/room/v1/Area/getList":
			_, _ = w.Write([]byte(`{"code":0,"data":[{"id":2,"name":"网游","list":[{"id":"0","name":"全部网游"},{"id":"86","name":"英雄联盟"},{"id":"88","name":"穿越火线"}]},{"id":13,"name":"赛事","list":[]}]}`))
		case "/room/v3/area/getRoomList":
			if q.Get("parent_area_id") != "2" || q.Get("area_id") != "86" || q.Get("page_size") != "30" {
				t.Errorf("unexpected query %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"count":31,"list":[{"roomid":545068,"uid":8739477,"title":"韩服","uname":"笑笑","online":511805,"cover":"","system_cover":"http://i0.hdslb.com/k.jpg","area_name":"英雄联盟","parent_name":"网游"}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := New(Config{HTTPClient: srv.Client(), BaseURL: srv.URL, LiveBaseURL: srv.URL})

	groups, err := c.LiveAreas(t.Context())
	if err != nil || len(groups) != 2 || groups[0].Name != "网游" || len(groups[0].Areas) != 2 || groups[0].Areas[0] != (LiveArea{86, "英雄联盟"}) {
		t.Fatalf("LiveAreas: %+v err=%v", groups, err)
	}
	rooms, more, err := c.LiveAreaRooms(t.Context(), 2, 86, 1)
	if err != nil || !more || len(rooms) != 1 || rooms[0].RoomID != 545068 || rooms[0].LiveStatus != 1 || rooms[0].AreaName != "英雄联盟" || rooms[0].Cover != "https://i0.hdslb.com/k.jpg" {
		t.Fatalf("LiveAreaRooms: %+v more=%v err=%v", rooms, more, err)
	}
	if _, more, err = c.LiveAreaRooms(t.Context(), 2, 86, 2); err != nil || more {
		t.Fatalf("the last page says more=%v err=%v", more, err)
	}
}
