package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// A site picked in 片库 that fails to load is not kept as the active one:
// 片库 opened again shows the site that worked, rather than the same error
// until the subscription is switched away and back (#1234).
func TestTVBoxLibraryFailedSiteNotKept1234(t *testing.T) {
	t.Parallel()
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/config.json":
			fmt.Fprintf(w, `{"sites":[{"key":"good","name":"好站","type":1,"api":%q},{"key":"bad","name":"坏站","type":1,"api":%q}]}`,
				"http://"+r.Host+"/good/", "http://"+r.Host+"/bad/")
		case "/good/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"class": []any{map[string]any{"type_id": "1", "type_name": "电影"}},
				"list":  []any{map[string]any{"vod_id": "42", "vod_name": "三体"}},
			})
		default:
			http.Error(w, "站点暂不可用", http.StatusInternalServerError)
		}
	}))
	defer sub.Close()
	c := startCore(t, Config{})
	if status := call(t, c, "POST", "/api/v1/tvbox/sources", TVSourceInput{Kind: "sub", URL: sub.URL + "/config.json"}, nil); status != http.StatusOK {
		t.Fatalf("adding the subscription: HTTP %d", status)
	}
	a, err := c.mode(ModeTVBox)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	if _, err := a.Feed(ctx, FeedQuery{Channel: "library"}); err != nil {
		t.Fatalf("片库 on 好站: %v", err)
	}
	if _, err := a.Feed(ctx, FeedQuery{Channel: "library", Filter: url.Values{"site": {"bad"}}}); err == nil {
		t.Fatal("坏站 loaded; want its error")
	}
	page, err := a.Feed(ctx, FeedQuery{Channel: "library"})
	if err != nil {
		t.Fatalf("片库 after 坏站 failed: %v, want 好站 again", err)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "good::42" {
		t.Fatalf("片库 after 坏站 failed: %+v, want 好站's 三体", page.Items)
	}
}
