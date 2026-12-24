package hg

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/beilunyang/openhongguo/adapters/filestore"
	"github.com/beilunyang/openhongguo/sdk"
)

// #1504: every row 红果's 分类 page lists can be picked, those the SDK does
// not know (类型, 状态, 画风) too, and stays picked on the next page.
func TestShortFilterSendsEveryRow(t *testing.T) {
	type sent struct {
		Scene   string              `json:"req_scene"`
		Offset  int                 `json:"offset"`
		Seen    string              `json:"filter_ids"`
		Session string              `json:"session_id"`
		Items   map[string][]string `json:"select_items"`
	}
	var got []sent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		raw, _ := io.ReadAll(r.Body)
		switch {
		case strings.Contains(r.URL.Path, "device_register"):
			http.SetCookie(w, &http.Cookie{Name: "ttreq", Value: "ticket-ok"})
			_, _ = io.WriteString(w, `{"device_id":7100000000000001,"install_id":7200000000000001,"device_id_str":"7100000000000001","install_id_str":"7200000000000001"}`)
		case r.URL.Path == shortFilterPath:
			var body sent
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("body %s: %v", raw, err)
			}
			if stub := r.Header.Get("x-ss-stub"); stub != fmt.Sprintf("%X", md5.Sum(raw)) {
				t.Errorf("x-ss-stub = %q does not sign the body sent", stub)
			}
			if q := r.URL.Query(); len(q["ts"]) != 1 || len(q["_rticket"]) != 1 || q.Get("device_id") != "7100000000000001" {
				t.Errorf("query = %v", q)
			}
			got = append(got, body)
			if len(body.Items["category_dim_epoch"]) > 0 {
				_, _ = io.WriteString(w, `{"code":0,"data":{"has_more":false,"video_data":[]}}`)
				return
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"has_more":true,"next_offset":18,"session_id":"s1","video_data":[{"series_id":"7100000000000101","title":"全民兽岛","episode_cnt":60}]}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(Config{Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	c.sdk, err = sdk.NewClient(sdk.Options{
		Transport:          newSDKTransport(true),
		ProfileStore:       filestore.New(filepath.Join(t.TempDir(), defaultProfileFile)),
		APIOrigin:          srv.URL,
		RegisterOrigin:     srv.URL,
		DistributionOrigin: srv.URL,
		DeviceResets:       sdk.Int(0),
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	picked := map[string]string{
		"genre": "comic_series", "content_type": "content_type_1", "update_status": "update_status_1",
		"category_dim_art_style": "cate_5417", "category_dim_theme": "cate_5876", "sort": "",
	}
	page, err := c.ShortFilter(ctx, "comic_series", picked, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Title != "全民兽岛" || page.Cursor == "" {
		t.Fatalf("page = %+v", page)
	}
	if _, err := c.ShortFilter(ctx, "comic_series", picked, page.Cursor); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("sent %d requests, want 2", len(got))
	}
	want := map[string][]string{
		"genre": {"comic_series"}, "content_type": {"content_type_1"}, "update_status": {"update_status_1"},
		"category_dim_art_style": {"cate_5417"}, "category_dim_theme": {"cate_5876"},
	}
	for i, body := range got {
		for key, values := range body.Items {
			if len(values) == 0 {
				delete(body.Items, key)
			}
		}
		if body.Scene != "comic_series" || !reflect.DeepEqual(body.Items, want) {
			t.Errorf("request %d: scene %q, select_items %v, want %v", i, body.Scene, body.Items, want)
		}
	}
	if next := got[1]; next.Offset != 18 || next.Seen != "7100000000000101" || next.Session != "s1" {
		t.Errorf("next page asked for %+v", next)
	}

	// Picks nothing matches are an empty list, not an error.
	page, err = c.ShortFilter(ctx, "", map[string]string{"category_dim_epoch": "cate_5340"}, "")
	if err != nil || len(page.Items) != 0 || page.HasMore {
		t.Fatalf("no match: %+v, %v", page, err)
	}
}
