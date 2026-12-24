package bili

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCollectedFoldersAndVideos(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == "/x/frontend/finger/spi" {
			fmt.Fprint(w, `{"code":0,"data":{}}`)
			return
		}
		if r.Method != "GET" || q.Get("ps") != "20" || q.Get("platform") != "web" {
			t.Error("incorrect collection request")
		}
		var data string
		switch r.URL.Path + "/" + q.Get("pn") {
		case "/x/v3/fav/folder/collected/list/1":
			if q.Get("up_mid") != "77" {
				t.Error("wrong account")
			}
			data = `{"count":2,"list":[{"type":21,"id":"42","title":"合集","media_count":3,"cover":"//i0.hdslb.com/a.jpg","upper":{"mid":9,"name":"阿甲"}}]}`
		case "/x/v3/fav/folder/collected/list/2":
			data = `{"has_more":false,"list":[{"type":11,"id":42,"title":"订阅夹"}]}`
		case "/x/space/fav/season/list/1":
			if q.Get("season_id") != "42" || q.Get("mid") != "77" {
				t.Error("wrong season request")
			}
			data = `{"info":{"title":"合集","media_count":3},"medias":[{"id":1,"bvid":"BV1","title":"第一集","duration":9},{"id":2,"attr":9}]}`
		case "/x/space/fav/season/list/2":
			data = `{"info":{"media_count":3},"medias":[{"id":1,"bvid":"BV1"},{"id":3,"bv_id":"BV3","cid":33}]}`
		case "/x/v3/fav/resource/list/1":
			if q.Get("media_id") != "42" {
				t.Error("wrong subscription request")
			}
			data = `{"has_more":1,"medias":[{"id":5,"bvid":"BV5"}]}`
		case "/x/v3/fav/resource/list/2":
			data = `{"has_more":false,"medias":[{"id":6,"bvid":"BV6"}]}`
		default:
			t.Errorf("unexpected %s page %s", r.URL.Path, q.Get("pn"))
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, `{"code":0,"data":%s}`, data)
	}))
	defer srv.Close()
	c := New(Config{HTTPClient: srv.Client(), BaseURL: srv.URL})
	c.SetSession(Session{SESSDATA: "test", Account: Account{MID: 77}})
	fs, err := c.CollectedFolders(t.Context())
	if err != nil || len(fs) != 2 || !fs[0].Season || fs[0].Count != 3 || fs[0].Owner.Name != "阿甲" || fs[0].Cover != "https://i0.hdslb.com/a.jpg" || fs[1].Season {
		t.Fatalf("list: %+v %v", fs, err)
	}
	info, vs, err := c.CollectionVideos(t.Context(), fs[0])
	if err != nil || info.Title != "合集" || len(vs) != 2 || vs[0].BVID != "BV1" || vs[0].Duration != 9*time.Second || vs[1].CID != 33 || vs[1].BVID != "BV3" {
		t.Fatalf("season: %+v %+v %v", info, vs, err)
	}
	_, vs, err = c.CollectionVideos(t.Context(), fs[1])
	if err != nil || len(vs) != 2 || vs[0].BVID != "BV5" || vs[1].BVID != "BV6" {
		t.Fatalf("folder: %+v %v", vs, err)
	}
}

func TestSpaceCollections1470(t *testing.T) {
	const lists, season, series = "/x/polymer/web-space/seasons_series_list", "/x/polymer/web-space/seasons_archives_list", "/x/series/archives"
	c, req := pgcTestServer(t, map[string]string{
		lists: `{"code":0,"data":{"items_lists":{"page":{"page_num":1,"page_size":20,"total":2},
			"seasons_list":[{"meta":{"season_id":2046621,"mid":946974,"name":"合集·样片日记","title":"样片日记","total":26,"cover":"//archive.biliimg.com/c.jpg"}}],
			"series_list":[{"meta":{"series_id":88,"mid":946974,"name":"旧系列","total":1}}]}}}`,
		season: `{"code":0,"data":{"archives":[{"aid":238588630,"bvid":"BV1be41127ft","title":"第一集","duration":974,"stat":{"view":3334646}},{"aid":1,"bvid":"BV1second0001","title":"第二集"}],"page":{"total":2}}}`,
		series: `{"code":0,"data":{"archives":[{"aid":3,"bvid":"BV1series0001","title":"旧视频"}],"page":{"total":1}}}`,
	})
	c.wbiKey, c.wbiAt = "test", time.Now()
	cols, err := c.SpaceCollections(t.Context(), 946974)
	if err != nil || len(cols) != 2 {
		t.Fatalf("collections = %+v, %v", cols, err)
	}
	if got := cols[0]; got.ID != 2046621 || !got.Season || got.Title != "样片日记" || got.Count != 26 || got.Owner.MID != 946974 {
		t.Errorf("合集 = %+v", got)
	}
	if got := cols[1]; got.ID != 88 || got.Season || got.Title != "旧系列" {
		t.Errorf("系列 = %+v", got)
	}
	_, vs, err := c.SpaceCollectionVideos(t.Context(), cols[0])
	if err != nil || len(vs) != 2 || vs[0].BVID != "BV1be41127ft" || vs[0].Duration != 974*time.Second || vs[0].Owner.MID != 946974 || req(season).Get("season_id") != "2046621" {
		t.Errorf("合集 videos = %+v, %v, asked %v", vs, err, req(season))
	}
	_, vs, err = c.SpaceCollectionVideos(t.Context(), cols[1])
	if err != nil || len(vs) != 1 || vs[0].BVID != "BV1series0001" || req(series).Get("series_id") != "88" {
		t.Errorf("系列 videos = %+v, %v, asked %v", vs, err, req(series))
	}
}

func TestVideoSearchFilter1470(t *testing.T) {
	const path = "/x/web-interface/wbi/search/type"
	c, req := pgcTestServer(t, map[string]string{path: `{"code":0,"data":{"numPages":1,"result":[{"bvid":"BV1"}]}}`})
	c.wbiKey, c.wbiAt = "test", time.Now()
	if _, _, err := c.SearchFiltered(t.Context(), "Go", 1, SearchFilter{TID: 4, Duration: 2}); err != nil {
		t.Fatal(err)
	}
	if q := req(path); q.Get("tids") != "4" || q.Get("duration") != "2" || q.Get("order") != "totalrank" {
		t.Errorf("filtered search asked %v", q)
	}
	if _, _, err := c.Search(t.Context(), "Go", 1); err != nil {
		t.Fatal(err)
	}
	if q := req(path); q.Has("tids") || q.Has("duration") {
		t.Errorf("plain search asked %v", q)
	}
}
