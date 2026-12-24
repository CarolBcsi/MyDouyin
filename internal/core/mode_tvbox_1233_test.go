package core

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// On Docker Web and companion-paired clients (TVBoxLocalT3 == false),
// multi-site search must clamp its budget inside the caller's deadline and
// return all completed hits from fast sites instead of letting slow/hanging
// sites trigger the outer searchTimeout and discard every hit (#1233).
func TestTVBoxMultiSiteSearchPreservesFastHitsBeforeDeadline1233(t *testing.T) {
	t.Parallel()
	releaseHung := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseHung) }) }
	defer release()

	var healthCalls atomic.Int32
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/engine/health" {
			healthCalls.Add(1)
			io.WriteString(w, `{"status":"ok"}`)
			return
		}
		var req struct {
			SiteKey string `json:"siteKey"`
			Method  string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method != "searchContent" {
			io.WriteString(w, `{"code":0,"data":{"list":[]}}`)
			return
		}
		if strings.HasPrefix(req.SiteKey, "hang") {
			select {
			case <-r.Context().Done():
			case <-releaseHung:
			}
			return
		}
		fmt.Fprintf(w, `{"code":0,"data":{"list":[{"vod_id":"v-%s","vod_name":"三体(%s)"}]}}`, req.SiteKey, req.SiteKey)
	}))
	defer func() {
		release()
		engine.Close()
	}()

	cms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"list":[{"vod_id":"cms-1","vod_name":"三体(CMS)"}],"page":1,"pagecount":1}`)
	}))
	defer cms.Close()

	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }

	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"spider":"./fm.jar","sites":[
			{"key":"hang1","name":"卡顿站1","type":3,"api":"csp_Hang1","searchable":1},
			{"key":"fast1","name":"极速站1","type":3,"api":"csp_Fast1","searchable":1},
			{"key":"hang2","name":"卡顿站2","type":3,"api":"csp_Hang2","searchable":1},
			{"key":"fast2","name":"极速站2","type":3,"api":"csp_Fast2","searchable":1},
			{"key":"cms1","name":"CMS快站","type":1,"api":%q,"searchable":1}
		]}`, lan(cms.URL)+"/api.php/provide/vod/")
	}))
	defer sub.Close()

	c := startCore(t, Config{})
	if c.env.settings.Get().TVBoxLocalT3 {
		t.Fatal("expected TVBoxLocalT3=false by default (Docker Web / Companion T3 mode)")
	}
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

	// Simulate /api/v1/search's outer deadline (shorter than defaultSiteTimeout=8s
	// and tvboxSearchTimeout=15s) while two T3 sites hang past the deadline.
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	sec := c.searchMode(ctx, ModeTVBox, "三体", "", nil)
	if sec.Error != "" {
		t.Fatalf("expected completed hits without timeout error, got error=%q code=%q", sec.Error, sec.ErrorCode)
	}
	gotIDs := make([]string, 0, len(sec.Items))
	authors := map[string]string{}
	for _, it := range sec.Items {
		gotIDs = append(gotIDs, it.ID)
		authors[it.ID] = it.Author
	}
	for _, want := range []struct{ id, author string }{
		{"fast1::v-fast1", "极速站1"},
		{"fast2::v-fast2", "极速站2"},
		{"cms1::cms-1", "CMS快站"},
	} {
		if authors[want.id] != want.author {
			t.Errorf("missing or wrong hit %s (author=%q, want %q); got items=%v", want.id, authors[want.id], want.author, gotIDs)
		}
	}
	if n := healthCalls.Load(); n != 1 {
		t.Errorf("expected /health probe coalesced to 1 call across concurrent spider sites, got %d", n)
	}
	if len(sec.Filters) != 1 || sec.Filters[0].Key != "site" || len(sec.Filters[0].Options) != 6 {
		t.Fatalf("expected site filter group with 全部站点 + 5 sites, got %+v", sec.Filters)
	}
	if sec.Filters[0].Options[0].Value != "" || sec.Filters[0].Options[0].Label != "全部站点" {
		t.Fatalf("first option should be 全部站点, got %+v", sec.Filters[0].Options[0])
	}
}

// Site-filtered search (filter=site=<key>) exposes all searchable sites in
// SearchSection.Filters (active site first) and queries the chosen site
// directly—even when that site sits beyond tvboxSearchSites (#1233).
func TestTVBoxSearchSiteFilterReachesSitesPastMultiSiteCap1233(t *testing.T) {
	t.Parallel()
	const totalSearchable = tvboxSearchSites + 4

	var mu sync.Mutex
	queried := map[string]int{}
	engine := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/engine/health" {
			io.WriteString(w, `{"status":"ok"}`)
			return
		}
		var req struct {
			SiteKey string `json:"siteKey"`
			Method  string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Method == "homeContent" {
			fmt.Fprintf(w, `{"code":0,"data":{"class":[{"type_id":"1","type_name":"电影"}],"list":[{"vod_id":"h-%s","vod_name":"首页"}]}}`, req.SiteKey)
			return
		}
		if req.Method == "searchContent" {
			mu.Lock()
			queried[req.SiteKey]++
			mu.Unlock()
			fmt.Fprintf(w, `{"code":0,"data":{"list":[{"vod_id":"id-%s","vod_name":"流浪地球-%s"}]}}`, req.SiteKey, req.SiteKey)
			return
		}
		io.WriteString(w, `{"code":0,"data":{"list":[]}}`)
	}))
	defer engine.Close()

	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sites []map[string]any
		sites = append(sites, map[string]any{"key": "readonly", "name": "豆瓣推荐", "type": 3, "api": "csp_Douban", "searchable": 0})
		for i := 1; i <= totalSearchable; i++ {
			sites = append(sites, map[string]any{
				"key":        fmt.Sprintf("site%02d", i),
				"name":       fmt.Sprintf("站点%02d", i),
				"type":       3,
				"api":        fmt.Sprintf("csp_Site%02d", i),
				"searchable": 1,
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"spider": "./fm.jar", "sites": sites})
	}))
	defer sub.Close()

	lan := func(u string) string { return strings.Replace(u, "127.0.0.1", "localhost.", 1) }

	c := startCore(t, Config{})
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.(*tvboxMode).SetExternalEngine(lan(engine.URL) + "/engine"); err != nil {
		t.Fatal(err)
	}
	if st := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: lan(sub.URL)}, nil); st != http.StatusOK {
		t.Fatalf("add sub: HTTP %d", st)
	}

	// Pick site05 as the active 片库 site so it leads searchSites & Filters.
	if st := call(t, c, "GET", "/api/v1/modes/tvbox/feed?channel=library&filter="+url.QueryEscape("site=site05"), nil, nil); st != http.StatusOK {
		t.Fatalf("select active site05: HTTP %d", st)
	}

	// 1. Unfiltered multi-site search returns aggregated hits + full site filter list.
	var resp struct{ Sections []SearchSection }
	if st := call(t, c, "GET", "/api/v1/search?mode=tvbox&q="+url.QueryEscape("流浪地球"), nil, &resp); st != http.StatusOK {
		t.Fatalf("unfiltered search HTTP %d", st)
	}
	if len(resp.Sections) != 1 || resp.Sections[0].Error != "" {
		t.Fatalf("unfiltered sections: %+v", resp.Sections)
	}
	sec := resp.Sections[0]
	if len(sec.Items) != tvboxSearchSites {
		t.Fatalf("unfiltered items = %d, want %d", len(sec.Items), tvboxSearchSites)
	}
	if sec.Items[0].ID != "site05::id-site05" {
		t.Fatalf("expected active site05 hit first, got %s", sec.Items[0].ID)
	}
	if len(sec.Filters) != 1 || sec.Filters[0].Key != "site" {
		t.Fatalf("expected site filter group, got %+v", sec.Filters)
	}
	opts := sec.Filters[0].Options
	if len(opts) != 1+totalSearchable {
		t.Fatalf("expected 全部站点 + %d searchable sites, got %d options", totalSearchable, len(opts))
	}
	if opts[0].Value != "" || opts[1].Value != "site05" || opts[1].Label != "站点05（当前）" {
		t.Fatalf("unexpected leading filter options: %+v", opts[:2])
	}
	tailKey := fmt.Sprintf("site%02d", totalSearchable)
	if opts[len(opts)-1].Value != tailKey {
		t.Fatalf("expected tail site %s in filter options, got %+v", tailKey, opts[len(opts)-1])
	}
	mu.Lock()
	tailBefore := queried[tailKey]
	queried = map[string]int{}
	mu.Unlock()
	if tailBefore != 0 {
		t.Fatalf("tail site %s should be outside top-%d multi-site search, queried=%d", tailKey, tvboxSearchSites, tailBefore)
	}

	// 2. Site-filtered search reaches tailKey even though it is beyond tvboxSearchSites.
	var filtered struct{ Sections []SearchSection }
	qURL := "/api/v1/search?mode=tvbox&q=" + url.QueryEscape("流浪地球") + "&filter=" + url.QueryEscape("site="+tailKey)
	if st := call(t, c, "GET", qURL, nil, &filtered); st != http.StatusOK {
		t.Fatalf("filtered search HTTP %d", st)
	}
	if len(filtered.Sections) != 1 || filtered.Sections[0].Error != "" {
		t.Fatalf("filtered sections: %+v", filtered.Sections)
	}
	fsec := filtered.Sections[0]
	if len(fsec.Items) != 1 || fsec.Items[0].ID != tailKey+"::id-"+tailKey || fsec.Items[0].Author != fmt.Sprintf("站点%02d", totalSearchable) {
		t.Fatalf("unexpected filtered items: %+v", fsec.Items)
	}
	if len(fsec.Filters) != 1 || len(fsec.Filters[0].Options) != 1+totalSearchable {
		t.Fatalf("filtered search must preserve filter options: %+v", fsec.Filters)
	}
	mu.Lock()
	gotQueried := len(queried)
	tailCount := queried[tailKey]
	mu.Unlock()
	if gotQueried != 1 || tailCount != 1 {
		t.Fatalf("expected only %s queried once, got map=%v", tailKey, queried)
	}

	// 3. Filtering to an unsearchable or nonexistent site reports a clear section error.
	var bad struct{ Sections []SearchSection }
	if st := call(t, c, "GET", "/api/v1/search?mode=tvbox&q="+url.QueryEscape("流浪地球")+"&filter="+url.QueryEscape("site=readonly"), nil, &bad); st != http.StatusOK {
		t.Fatalf("readonly site HTTP %d", st)
	}
	if len(bad.Sections) != 1 || !strings.Contains(bad.Sections[0].Error, "不支持搜索") {
		t.Fatalf("expected unsupported search error for readonly site, got %+v", bad.Sections)
	}

	var missing struct{ Sections []SearchSection }
	if st := call(t, c, "GET", "/api/v1/search?mode=tvbox&q="+url.QueryEscape("流浪地球")+"&filter="+url.QueryEscape("site=nope"), nil, &missing); st != http.StatusOK {
		t.Fatalf("missing site HTTP %d", st)
	}
	if len(missing.Sections) != 1 || !strings.Contains(missing.Sections[0].Error, "没有站点") {
		t.Fatalf("expected not-found error for missing site, got %+v", missing.Sections)
	}
}
