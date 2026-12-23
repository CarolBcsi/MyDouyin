package hub

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func openTestLog(t *testing.T, path string) *Log {
	t.Helper()
	l, err := OpenLog(path)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A folder holds works of any platform, a work can be in several, and
// deleting a folder leaves its works bookmarked (#1367).
func TestFoldersHoldWorksAcrossSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	l := openTestLog(t, path)
	a, err := l.CreateFolder(" a ")
	if err != nil || a.Name != "a" {
		t.Fatalf("create = %+v, %v", a, err)
	}
	b, err := l.CreateFolder("b")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "  ", "A"} {
		if _, err := l.CreateFolder(name); err == nil {
			t.Errorf("folder %q created", name)
		}
	}
	if err := l.RenameFolder(b.ID, "a"); err == nil {
		t.Error("renamed to a name in use")
	}

	dy := Item{Source: Douyin, ID: "1", Title: "抖音"}
	bl := Item{Source: Bili, ID: "BV1", Title: "B站"}
	xhs := Item{Source: "xhs", ID: "n1", Title: "笔记", ContentKind: "gallery"}
	l.SaveBookmark(dy)
	l.SetBookmarkFolders(dy, []string{a.ID, b.ID})
	l.SetBookmarkFolders(bl, []string{a.ID}) // not bookmarked before
	l.SetBookmarkFolders(xhs, []string{a.ID})
	l.SetBookmarkFolders(dy, []string{b.ID}) // out of a, still in b
	if err := l.RenameFolder(b.ID, "看完再看"); err != nil {
		t.Fatal(err)
	}
	// The phone's contract writes a bookmark whole and knows no folders.
	l.SaveBookmark(Item{Source: Bili, ID: "BV1", Title: "B站，改了标题"})
	if err := l.Flush(); err != nil {
		t.Fatal(err)
	}

	l = openTestLog(t, path)
	fs := l.Folders()
	if len(fs) != 2 || len(fs[0].Items) != 2 || !fs[0].Has(bl) || !fs[0].Has(xhs) ||
		fs[1].Name != "看完再看" || len(fs[1].Items) != 1 || !fs[1].Has(dy) {
		t.Fatalf("reopened folders = %+v", fs)
	}
	if !l.DeleteFolder(a.ID) || l.BookmarkCount() != 3 {
		t.Fatalf("deleting a folder left %d bookmarks, want 3", l.BookmarkCount())
	}
	l.RemoveBookmark(Douyin, "1")
	if fs := l.Folders(); len(fs) != 1 || len(fs[0].Items) != 0 {
		t.Fatalf("a work no longer bookmarked stays in its folder: %+v", fs)
	}
}

// A file from before folders reads as it is, and the version before folders
// still finds every bookmark in a file that has them.
func TestFoldersFileReadsBothWays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.json")
	old := `{"version":1,"watched":[],"bookmarks":[{"src":"douyin","id":"1","title":"旧收藏","dur":9000000000,"savedAt":"2026-12-22T00:00:00Z"}]}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	l := openTestLog(t, path)
	if l.BookmarkCount() != 1 || len(l.Folders()) != 0 {
		t.Fatalf("old file: %d bookmarks, folders %+v", l.BookmarkCount(), l.Folders())
	}
	f, err := l.CreateFolder("a")
	if err != nil {
		t.Fatal(err)
	}
	l.SetBookmarkFolders(l.Bookmarks()[0], []string{f.ID})
	if err := l.Flush(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var before struct { // logFile as #1195 shipped it
		Version   int    `json:"version"`
		Bookmarks []Item `json:"bookmarks"`
	}
	if err := json.Unmarshal(data, &before); err != nil || before.Version != 1 || len(before.Bookmarks) != 1 || before.Bookmarks[0].Title != "旧收藏" {
		t.Fatalf("as the version before reads it: %+v, %v", before, err)
	}
}

func TestGraphic(t *testing.T) {
	for _, tc := range []struct {
		it   Item
		want bool
	}{
		{Item{Source: "xhs", ContentKind: "gallery"}, true},
		{Item{Source: "xhs"}, false}, // the plugin marks only picture notes
		{Item{Source: "comic", ContentKind: "comic"}, true},
		{Item{Source: "zhihu", ContentKind: "answer"}, true},
		{Item{Source: "zhihu", ContentKind: "video"}, false},
		{Item{Source: Fanqie}, true},
		{Item{Source: Bili, Duration: time.Minute}, false},
		{Item{Source: Bili}, false},
		// Bookmarks from before the kind was kept: only a 图文 post has no length.
		{Item{Source: Douyin}, true},
		{Item{Source: Douyin, Duration: time.Second}, false},
		{Item{Source: Douyin, ContentKind: "video"}, false},
		{Item{Source: Douyin, Live: true}, false},
		{Item{Source: "radio", ContentKind: "radio", Live: true}, false},
	} {
		if got := tc.it.Graphic(); got != tc.want {
			t.Errorf("%+v: Graphic = %v", tc.it, got)
		}
	}
}

// Playing a bookmark saved without a kind tells which it is.
func TestRecordFillsBookmarkKind(t *testing.T) {
	l := openTestLog(t, "")
	l.SaveBookmark(Item{Source: Douyin, ID: "1", Duration: time.Second})
	l.Record(Item{Source: Douyin, ID: "1", ContentKind: "gallery"})
	if bm := l.Bookmarks()[0]; !bm.Graphic() {
		t.Fatalf("bookmark = %+v", bm)
	}
}
