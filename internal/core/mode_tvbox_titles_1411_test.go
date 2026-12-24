package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

// titles1411 is a wall whose poster names 三体, and three sites that have it:
// 坏源 answers first and its detail fails, 好源 and 备源 play.
func titles1411(t *testing.T, dead map[string]bool) (*Core, func(full bool, method, path string, in, out any) int) {
	t.Helper()
	video := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if dead[strings.Split(r.URL.Path, "/")[1]] {
			http.Error(w, "gone", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		io.WriteString(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXTINF:4,\n1.ts\n#EXT-X-ENDLIST\n")
	}))
	t.Cleanup(video.Close)
	return tvbox1411(t, `
		{"key":"wall","name":"片单","type":3,"api":"csp_Wall","searchable":0},
		{"key":"bad","name":"坏源","type":3,"api":"csp_Bad","searchable":1},
		{"key":"good","name":"好源","type":3,"api":"csp_Good","searchable":1},
		{"key":"spare","name":"备源","type":3,"api":"csp_Spare","searchable":1}`, func(w http.ResponseWriter, r *http.Request) {
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		site := req["siteKey"]
		switch req["method"] {
		case "searchContent":
			if site != "bad" {
				time.Sleep(50 * time.Millisecond)
			}
			fmt.Fprintf(w, `{"code":0,"data":{"list":[{"vod_id":"1","vod_name":"三体","vod_remarks":"%s"},{"vod_id":"2","vod_name":"三体解说"}]}}`, site)
		case "detailContent":
			if site == "bad" || dead["detail"] {
				io.WriteString(w, `{"code":500,"error":"源站失效"}`)
				return
			}
			u := strings.Replace(video.URL, "127.0.0.1", "localhost.", 1) + "/" + site // no engine's loopback
			fmt.Fprintf(w, `{"code":0,"data":{"list":[{"vod_id":"1","vod_name":"三体","vod_play_from":"线路一","vod_play_url":"第1集$%s/1.m3u8#第2集$%s/2.m3u8"}]}}`, u, u)
		case "playerContent":
			fmt.Fprintf(w, `{"code":0,"data":{"parse":0,"url":%q}}`, req["id"])
		default:
			io.WriteString(w, `{"code":500,"error":"站点未返回内容"}`)
		}
	})
}

const title1411 = "search:site::三体"

func detail1411(t *testing.T, do func(bool, string, string, any, any) int, full bool, id string) (Detail, int, Error) {
	t.Helper()
	var out struct {
		Detail
		Error Error `json:"error"`
	}
	st := do(full, "GET", "/api/v1/modes/tvbox/detail?id="+url.QueryEscape(id), nil, &out)
	return out.Detail, st, out.Error
}

func sources1411(d Detail) string {
	var out []string
	for _, s := range d.Sources {
		out = append(out, s.Name+map[bool]string{true: "*"}[s.Active])
	}
	return strings.Join(out, " ")
}

// A poster several sites have opens on one that works and lists them all, and
// another of them opens from that list (#1411).
func TestTVBoxTitleListsItsSites1411(t *testing.T) {
	_, do := titles1411(t, nil)
	d, st, e := detail1411(t, do, true, title1411)
	if st != http.StatusOK || len(d.Routes) != 1 {
		t.Fatalf("detail: HTTP %d %+v, %d routes", st, e, len(d.Routes))
	}
	if d.Card.ID != "good::1" && d.Card.ID != "spare::1" {
		t.Fatalf("opened %s", d.Card.ID)
	}
	list := sources1411(d)
	if len(d.Sources) != 3 || strings.Count(list, "*") != 1 || !strings.Contains(list, "坏源") {
		t.Fatalf("sources = %q", list)
	}
	other := map[string]string{"good::1": "spare::1", "spare::1": "good::1"}[d.Card.ID]
	d, st, _ = detail1411(t, do, true, other)
	if st != http.StatusOK || d.Card.ID != other || len(d.Sources) != 3 || strings.Count(sources1411(d), "*") != 1 {
		t.Fatalf("the other source: HTTP %d, %s, %q", st, d.Card.ID, sources1411(d))
	}
	// The one that fails says so rather than opening another.
	if _, st, e = detail1411(t, do, true, "bad::1"); st == http.StatusOK || e.Message == "" {
		t.Fatalf("a failing source picked by hand: HTTP %d %+v", st, e)
	}
	// A film opened by itself has no list.
	_, do = titles1411(t, nil)
	if d, _, _ = detail1411(t, do, true, "good::1"); len(d.Sources) != 0 {
		t.Fatalf("a site's own film lists %q", sources1411(d))
	}
}

// With no site opening, a client that shows the list gets it with the reason;
// others get the error they know.
func TestTVBoxTitleWithNoSiteOpening1411(t *testing.T) {
	_, do := titles1411(t, map[string]bool{"detail": true})
	d, st, e := detail1411(t, do, true, title1411)
	if st != http.StatusOK || len(d.Sources) != 3 || len(d.Routes) != 0 || d.Notice == "" || d.Card.ID != title1411 {
		t.Fatalf("HTTP %d %+v: %+v", st, e, d)
	}
	if _, st, e = detail1411(t, do, false, title1411); st == http.StatusOK || e.Message == "" {
		t.Fatalf("a client without the list: HTTP %d %+v", st, e)
	}
}

// A player gets the other sites as routes: picking one plays the same episode
// there, and the next episode stays there. A site whose stream is gone gives
// way to another, unless it was picked by hand.
func TestTVBoxTitlePlaysFromAnotherSite1411(t *testing.T) {
	dead := map[string]bool{}
	_, do := titles1411(t, dead)
	type played struct {
		PlaySession
		Error Error `json:"error"`
	}
	play := func(req PlayRequest) (played, int) {
		t.Helper()
		req.Source = ModeTVBox
		var out played
		st := do(true, "POST", "/api/v1/play", req, &out)
		return out, st
	}
	active := func(s played) string {
		for _, r := range s.Routes {
			if r.Active {
				return r.ID
			}
		}
		t.Fatalf("no active route in %+v", s.Routes)
		return ""
	}
	s, st := play(PlayRequest{ID: title1411})
	if st != http.StatusOK || len(s.Routes) != 3 {
		t.Fatalf("play: HTTP %d %+v, routes %+v", st, s.Error, s.Routes)
	}
	other := map[string]string{"good::1": "spare::1", "spare::1": "good::1"}[s.ID]
	s, st = play(PlayRequest{ID: title1411, RouteID: "source:" + other, EpisodeIndex: 1})
	if st != http.StatusOK || s.ID != other || s.CurrentEpisodeIndex != 1 {
		t.Fatalf("picked %s: HTTP %d %+v, %s episode %d", other, st, s.Error, s.ID, s.CurrentEpisodeIndex)
	}
	if s, st = play(PlayRequest{ID: title1411, RouteID: active(s), EpisodeIndex: 0}); st != http.StatusOK || s.ID != other {
		t.Fatalf("the next episode left for %s: HTTP %d %+v", s.ID, st, s.Error)
	}

	gone := strings.TrimSuffix(other, "::1")
	dead[gone] = true
	if s, st = play(PlayRequest{ID: title1411, RouteID: "source:" + other}); st == http.StatusOK {
		t.Fatalf("a dead source picked by hand played %s", s.ID)
	}
	if s, st = play(PlayRequest{ID: other, EpisodeIndex: 1}); st != http.StatusOK || s.ID == other || s.CurrentEpisodeIndex != 1 {
		t.Fatalf("no other source took over: HTTP %d %+v, %s episode %d", st, s.Error, s.ID, s.CurrentEpisodeIndex)
	}
}
