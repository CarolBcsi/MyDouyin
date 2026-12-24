package app

import (
	"testing"

	"douyin/internal/fq"
)

func TestFQShelfUpdateDot1319(t *testing.T) {
	t.Parallel()
	const id = "7319000000000000001"
	srv := fqAutoReadTestServer(t, id, map[string]string{
		"/api/reader/directory/detail": `{"code":0,"data":{"chapterListWithVolume":[[{"itemId":"101","title":"第一章"},{"itemId":"102","title":"第二章"}]]}}`,
		"/page/" + id:                  `<script>window.__INITIAL_STATE__={"page":{"bookId":"7319000000000000001","bookName":"连载书","creationStatus":"1","chapterTotal":2}};</script>`,
	})
	a, tt := newFQTestApp(t, srv)
	f := a.ensureFQ()
	if _, err := f.svc.AddToShelf(fq.ShelfItem{BookID: id, Title: "连载书", ChapterTotal: 1}); err != nil {
		t.Fatal(err)
	}
	a.switchMode(modeFanqie)
	a.fqSelectRoot(fqRootShelf)
	waitFQ(t, a, tt, func() bool { _, ok := tt.Find("有更新"); return ok }, "new chapter dot")
	if err := tt.Click("连载书"); err != nil {
		t.Fatal(err)
	}
	waitFQ(t, a, tt, func() bool { return tt.HasText("第二章") }, "updated directory")
	a.fqPop()
	tt.Frame()
	if _, ok := tt.Find("有更新"); ok || f.shelf[0].HasUpdate {
		t.Fatal("update still visible after opening the directory")
	}
}
