// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestFQShelfCloudGroups(t *testing.T) {
	t.Parallel()
	const first = `"book_shelf_info":[{"book_id":"7100000000000000001","group_id":7100000000000000123},{"book_id":"7100000000000000002","group_id":"b","group_name":"推理"},{"book_id":"7100000000000000003"}],"group_data":[{"group_id":"7100000000000000123","group_name":"科幻"}]`
	const plain = `"book_shelf_info":[{"book_id":"7100000000000000001"},{"book_id":"7100000000000000002"},{"book_id":"7100000000000000003"}]`
	responses := []string{
		first,
		plain,
		`"book_shelf_info":[{"book_id":"7100000000000000001","group_id":"7100000000000000123","group_name":"未来世界"},{"book_id":"7100000000000000002","group_id":"7100000000000000123"},{"book_id":"7100000000000000003","group_id":0}]`,
		`"book_shelf_info":[{"book_id":"7100000000000000001","group_id":""},{"book_id":"7100000000000000002","group_id":"b","group_name":"推理"},{"book_id":"7100000000000000003"}]`,
		plain + `,"group_data":[]`,
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/reading/bookapi/bookshelf/info/v:version/":
			i := int(calls.Add(1)) - 1
			if r.Method != http.MethodGet || i >= len(responses) {
				t.Errorf("unexpected shelf request %s #%d", r.Method, i+1)
				http.Error(w, "unexpected", 400)
				return
			}
			fmt.Fprintf(w, `{"code":0,"data":{%s}}`, responses[i])
		case "/api/bookshelf/multidetail":
			io.WriteString(w, `{"code":0,"data":{"detail_list":[{"book_id":"7100000000000000001","book_name":"星海"},{"book_id":"7100000000000000002","book_name":"迷雾"},{"book_id":"7100000000000000003","book_name":"山川"}]}}`)
		case "/api/book/simple/info", "/reading/bookapi/read_history/list/v:version/":
			io.WriteString(w, `{"code":0,"data":{}}`)
		case "/service/2/device_register/":
			http.NotFound(w, r)
		default:
			if r.Method != http.MethodGet {
				t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a, tt := newFQTestApp(t, srv)
	f := a.ensureFQ()
	if _, err := f.svc.SetAuthCookieString("sessionid=test"); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	a.switchMode(modeFanqie)
	tt.Frame()
	waitFQ(t, a, tt, func() bool { return !f.shelfSync.syncing && len(f.shelf) == 3 }, "initial shelf")
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		waitFQ(t, a, tt, func() bool { return !f.shelfSync.syncing }, label)
	}
	check := func(a, b, c bool) {
		t.Helper()
		if tt.HasText("星海") != a || tt.HasText("迷雾") != b || tt.HasText("山川") != c {
			t.Fatalf("shelf after sync %d: %v", calls.Load(), tt.Texts())
		}
	}
	shot(t, tt, "1416-all.png")
	click("未分组")
	check(false, false, true)
	click("科幻")
	check(true, false, false)
	backup, err := a.fqExportShelfBytes()
	if err != nil {
		t.Fatal(err)
	}
	click("同步")
	check(true, false, false)
	click("同步")
	check(true, true, false)
	if !tt.HasText("未来世界") || tt.HasText("科幻") || tt.HasText("推理") {
		t.Fatalf("renamed group: %v", tt.Texts())
	}
	shot(t, tt, "1416-group.png")
	click("同步")
	check(true, true, true)
	click("推理")
	check(false, true, false)
	click("同步")
	check(true, true, true)
	if tt.HasText("推理") || tt.HasText("未分组") {
		t.Fatal("deleted last group still visible")
	}

	restore, view := newFQTestApp(t, nil)
	if _, _, err := restore.fqImportShelfBytes(backup); err != nil {
		t.Fatal(err)
	}
	restore.switchMode(modeFanqie)
	view.Frame()
	if err := view.Click("推理"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	if !view.HasText("迷雾") || view.HasText("星海") {
		t.Fatalf("restored shelf: %v", view.Texts())
	}
}
