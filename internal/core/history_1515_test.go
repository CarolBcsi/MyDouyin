package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/hub"
)

// historyBili is a signed-in B站 account with pages of watch history.
type historyBili struct {
	fakeBili
	pages [][]bili.HistoryItem
	err   error
}

func (f *historyBili) LoggedIn() bool { return true }
func (f *historyBili) History(_ context.Context, cur bili.HistoryCursor) (bili.HistoryPage, error) {
	if f.err != nil {
		return bili.HistoryPage{}, f.err
	}
	n := int(cur.Max)
	return bili.HistoryPage{Items: f.pages[n], Next: bili.HistoryCursor{Max: int64(n + 1)}, HasMore: n+1 < len(f.pages)}, nil
}

// #1515: 观看记录 lists what was watched in B站's own app, past a first page
// taken up by what this device played, with no other request before it; when
// B站 refuses, the answer says so and keeps this device's records.
func TestHistoryHasBilisOwnRecords(t *testing.T) {
	now := time.Now()
	record := func(id string, ago time.Duration) bili.HistoryItem {
		return bili.HistoryItem{Business: "archive", ViewAt: now.Add(-ago), Video: bili.Video{BVID: id, Title: id}}
	}
	fake := &historyBili{pages: make([][]bili.HistoryItem, 2)}
	var local []hub.Item
	for i := range 20 {
		id, ago := fmt.Sprintf("BVhere%d", i), time.Duration(i)*time.Minute
		fake.pages[0] = append(fake.pages[0], record(id, ago))
		local = append(local, hub.Item{Source: hub.Bili, ID: id, Title: id, WatchedAt: now.Add(-ago)})
	}
	fake.pages[1] = []bili.HistoryItem{record("BVelsewhere", time.Hour)}
	swap(t, &newBiliService, func(bili.Config) tvBiliService { return fake })

	c := startCore(t, Config{})
	if err := os.MkdirAll(c.env.profileDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.env.profileDir, "bilibili-session.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	c.env.hub.RecordBatch(local)
	get := func() (got historyResponse) {
		t.Helper()
		if st := call(t, c, "GET", "/api/v1/hub/history?mode=bili", nil, &got); st != 200 {
			t.Fatalf("history: HTTP %d", st)
		}
		return got
	}
	if got := get(); len(got.Items) != 21 || got.Items[20].ID != "BVelsewhere" || len(got.Failed) != 0 {
		t.Fatalf("%d records, failed %v; want this device's 20 and BVelsewhere", len(got.Items), got.Failed)
	}

	fake.err = errors.New("账号未登录")
	if got := get(); len(got.Items) != 20 || len(got.Failed) != 1 || got.Failed[0] != (historyFailure{ModeBili, "账号未登录"}) {
		t.Fatalf("refused: %d records, failed %v", len(got.Items), got.Failed)
	}
}
