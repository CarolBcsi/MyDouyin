package app

import (
	"fmt"
	"testing"

	"douyin/internal/fq"
)

// tocBook1502 is a book of n chapters in two volumes parted at chapter 150.
func tocBook1502(n int) *fqDetailState {
	d := newFQDetailState(fq.BookSummary{BookID: "7300000000000001502", SourceID: fq.BuiltinSourceID, Title: "长篇"})
	d.detail = &fq.BookDetail{BookSummary: d.summary}
	var chs []fq.ChapterMeta
	for i := 1; i <= n; i++ {
		chs = append(chs, fq.ChapterMeta{ItemID: fmt.Sprintf("c%d", i), Title: fmt.Sprintf("第%d章", i), Order: i,
			VolumeName: onOff(i <= 150, "卷一", "卷二")})
	}
	d.applyVolumes(nil, chs)
	return d
}

func TestFQTOCSectionsInDetail1502(t *testing.T) {
	t.Parallel()
	a, tt := newFQTestApp(t, nil)
	a.switchMode(modeFanqie)
	f := a.ensureFQ()
	d := tocBook1502(250)
	if _, err := f.svc.AddToShelf(fq.ShelfItem{BookID: d.bookID, SourceID: d.sourceID, Title: "长篇", InShelf: true, LastItemID: "c205", LastOrder: 205}); err != nil {
		t.Fatal(err)
	}
	f.reloadLocal()
	f.push(&fqPage{kind: fqPageDetail, title: "长篇", detail: d})
	tt.Frame()
	tt.Frame()
	if d.section != 2 || !tt.HasText("第201章") || tt.HasText("第1章") {
		t.Fatalf("detail opened on section %d, want the last-read chapter's; texts=%q", d.section, tt.Texts())
	}

	if err := tt.Click("101-200"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if d.section != 1 || !tt.HasText("第101章") || tt.HasText("第201章") {
		t.Fatalf("101-200 shows section %d; texts=%q", d.section, tt.Texts())
	}

	d.tocList.ScrollToEnd()
	tt.Frame()
	tt.Frame()
	if err := tt.Click("下一段 201-250"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if d.section != 2 || !tt.HasText("第201章") {
		t.Fatalf("next section left the page on section %d; texts=%q", d.section, tt.Texts())
	}

	// Back from reading another chapter, the page is on that one's section.
	a.fqRecordReadProgress(d.sourceID, d.bookID, "c20", "第20章", 20, 0, 0)
	tt.Frame()
	tt.Frame()
	if d.section != 0 {
		t.Fatalf("after reading chapter 20 the page is on section %d", d.section)
	}

	f.top().detail = tocBook1502(100)
	tt.Frame()
	tt.Frame()
	if tt.HasText("1-100") {
		t.Fatal("a book of one section shows the section strip")
	}
}

func TestFQTOCSectionsInReader1502(t *testing.T) {
	t.Parallel()
	a, tt := newFQTestApp(t, nil)
	a.switchMode(modeFanqie)
	f := a.ensureFQ()
	toc := tocBook1502(250)
	rd := &f.reader
	rd.sourceID, rd.bookID, rd.itemID, rd.order = toc.sourceID, toc.bookID, "c120", 120
	rd.chapter = &fq.ChapterContent{BookID: toc.bookID, ItemID: "c120", Title: "第120章", Paragraphs: []string{"正文。"}}
	rd.trimmedParas = []string{"正文。"}
	rd.toc = toc
	f.push(&fqPage{kind: fqPageReader, title: "长篇"})
	tt.Frame()
	toc.collapsed[0] = true

	a.fqReaderOpenTOC()
	tt.Frame()
	tt.Frame()
	if toc.section != 1 || !tt.HasText("第122章") {
		t.Fatalf("drawer opened on section %d, want the current chapter's; texts=%q", toc.section, tt.Texts())
	}
	if err := tt.Click("201-250"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.HasText("第201章") || tt.HasText("第122章") {
		t.Fatalf("201-250 shows %q", tt.Texts())
	}
	if err := tt.Click("正序"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if toc.section != 2 || !tt.HasText("第250章") {
		t.Fatalf("倒序 shows section %d; texts=%q", toc.section, tt.Texts())
	}
	if err := tt.Click("定位当前"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if toc.section != 1 || !tt.HasText("第122章") {
		t.Fatalf("定位当前 shows section %d; texts=%q", toc.section, tt.Texts())
	}
}
