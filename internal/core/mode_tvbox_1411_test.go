package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// #1411: what real type-3 sites hand out as ids. 点我切源 lists films as
// msearch:###title###cover, which name a search rather than a film; 抠搜 and
// 盘她 answer a detail under an id of their own that they do not accept back.
func TestTVBoxSearchPlaceholderAndUnstableIDs1411(t *testing.T) {
	const placeholder = "msearch:###三体###https://img.example/p.jpg"
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/engine/health" {
			io.WriteString(w, `{"status":"ok"}`)
			return
		}
		var req map[string]string
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch site, method := req["siteKey"], req["method"]; {
		case site == "broken" && method == "searchContent":
			io.WriteString(w, `{"code":500,"error":"站点暂不可用"}`)
		case site == "wall" && method == "homeContent":
			fmt.Fprintf(w, `{"code":0,"data":{"class":[{"type_id":"1","type_name":"热播"}],"list":[{"vod_id":%q,"vod_name":"三体"}]}}`, placeholder)
		case site == "wall" && method == "searchContent":
			fmt.Fprintf(w, `{"code":0,"data":{"list":[{"vod_id":%q,"vod_name":"三体"}]}}`, placeholder)
		case site == "pan" && method == "searchContent":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"https://pan.example/s/9","vod_name":"三体","vod_year":"2023"}]}}`)
		case site == "pan" && method == "detailContent" && req["id"] == "https://pan.example/s/9":
			io.WriteString(w, `{"code":0,"data":{"list":[{"vod_id":"9","vod_name":"三体","vod_play_from":"夸父","vod_play_url":"第1集$x"}]}}`)
		default:
			io.WriteString(w, `{"code":500,"error":"站点未返回内容"}`)
		}
	}))
	defer engine.Close()
	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"spider":"./fm.jar","sites":[
			{"key":"wall","name":"片单","type":3,"api":"csp_Wall","searchable":1},
			{"key":"broken","name":"坏站","type":3,"api":"csp_Broken","searchable":1},
			{"key":"pan","name":"盘她","type":3,"api":"csp_Pan","searchable":1}]}`)
	}))
	defer sub.Close()
	c := startCore(t, Config{})
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.(*tvboxMode).SetExternalEngine(lan(engine.URL) + "/engine"); err != nil {
		t.Fatal(err)
	}
	var added struct{ Error Error }
	if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(sub.URL)}, &added); st != http.StatusOK {
		t.Fatalf("add sub: HTTP %d %+v", st, added.Error)
	}

	// The failing site and the wall's placeholder leave the real hit, which
	// names its site on every client.
	sec := c.searchMode(t.Context(), ModeTVBox, "三体", "", nil)
	if sec.Error != "" || len(sec.Items) != 1 || sec.Items[0].ID != "pan::https://pan.example/s/9" || sec.Items[0].Subtitle != "盘她 · 2023" {
		t.Fatalf("search = %+v, error %q", sec.Items, sec.Error)
	}

	// A wall's poster opens the film on a site that has it.
	page, err := a.Feed(t.Context(), FeedQuery{Channel: "library"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("library = %+v, %v", page.Items, err)
	}
	d, err := a.Detail(t.Context(), DetailQuery{ID: page.Items[0].ID})
	if err != nil {
		t.Fatalf("detail of %s: %v", page.Items[0].ID, err)
	}
	if d.Card.ID != "pan::https://pan.example/s/9" {
		t.Errorf("detail has id %s, which the site will not open again", d.Card.ID)
	}
}
