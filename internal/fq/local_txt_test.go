package fq

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"douyin/internal/epub/epubtest"
)

func importTXT(t *testing.T, s *Service, name, text string) (ShelfItem, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return s.ImportLocalBook(path, path)
}

func TestLocalEPUB(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	s, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	path := epubtest.Novel(t)
	it, err := s.ImportLocalBook(path, path)
	if err != nil || it.Title != "孤舟记" || it.Author != "林一" || it.ChapterTotal != 3 {
		t.Fatalf("import %+v %v", it, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	dir, err := s.Directory(ctx, it.SourceID, it.BookID, true)
	if err != nil || dir.Chapters[1].Title != "第二章 雨" {
		t.Fatalf("directory %+v %v", dir, err)
	}
	ch, err := s.Chapter(ctx, it.SourceID, it.BookID, "1", true)
	if err != nil || strings.Join(ch.Paragraphs, "|") != "风起 了，汉字|落叶。|风停了。" {
		t.Fatalf("chapter %+v %v", ch, err)
	}
	if data, ok, err := s.LocalCover(it.CoverURL); !ok || err != nil || string(data) != epubtest.PNG {
		t.Fatalf("cover %q %v %v", it.CoverURL, ok, err)
	}
	if _, ok, _ := s.LocalCover("https://example.com/a.png"); ok {
		t.Fatal("took a web cover for a local one")
	}

	// The shelf synced from another device lists books whose text is not here.
	if _, err := s.AddToShelf(ShelfItem{SourceID: LocalSourceID, BookID: strings.Repeat("a", 64), Title: "别处的书"}); err != nil {
		t.Fatal(err)
	}
	if got := s.ListShelf(); len(got) != 1 || got[0].BookID != it.BookID {
		t.Fatalf("shelf %+v", got)
	}
}

func TestLongTXTChapterKeepsItsTitle(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	s, err := NewService(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	it, err := importTXT(t, s, "长.txt", "第一卷\n第一章 夜\n"+strings.Repeat("雨", 7000)+"\n第二章 晨\n光")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := s.Directory(context.Background(), it.SourceID, it.BookID, false)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, ch := range dir.Chapters {
		titles = append(titles, ch.Title)
	}
	if got := strings.Join(titles, "|"); got != "第一卷|第一章 夜|第一章 夜（2）|第二章 晨" {
		t.Fatalf("titles %s", got)
	}
	if ch, err := s.Chapter(context.Background(), it.SourceID, it.BookID, "1", false); err != nil || len(ch.Paragraphs) != 1 {
		t.Fatalf("a volume heading reads as an empty chapter: %+v %v", ch, err)
	}
}

func TestTXTBooksOffline(t *testing.T) {
	cfg := DefaultConfig(t.TempDir())
	cfg.DisableOHG = true
	open := func() *Service {
		s, err := NewService(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	const text = "序章\r\n开场\r\n第一章 风\r\n夜色\r\n第2节 水\r\n江流\r\nChapter 3\r\n星光\r\n番外 一\r\n完结"
	gbk, err := simplifiedchinese.GBK.NewEncoder().String(text)
	if err != nil {
		t.Fatal(err)
	}
	gb18030, err := simplifiedchinese.GB18030.NewEncoder().String(text + "𠀀")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, tc := range []struct{ name, data, last string }{{"中文.TXT", "\ufeff" + text, "完结"}, {"简体.txt", gbk, "完结"}, {"扩展.txt", gb18030, "完结𠀀"}} {
		it, err := importTXT(t, s, tc.name, tc.data)
		if err != nil || it.ChapterTotal != 5 {
			t.Fatalf("%s: %+v %v", tc.name, it, err)
		}
		dir, err := s.Directory(ctx, it.SourceID, it.BookID, false)
		if err != nil || dir.Chapters[1].Title != "第一章 风" || dir.Chapters[3].Title != "Chapter 3" {
			t.Fatalf("directory %v %v", dir, err)
		}
		ch, err := s.Chapter(ctx, it.SourceID, it.BookID, dir.Chapters[4].ItemID, false)
		if err != nil || strings.Join(ch.Paragraphs, "") != tc.last || ch.PrevItemID != "4" {
			t.Fatalf("last chapter %v %v", ch, err)
		}
	}
	body := strings.Repeat("长文甲", 4500)
	it, err := importTXT(t, s, "无章.txt", body)
	if err != nil || it.ChapterTotal != 3 {
		t.Fatalf("fallback %+v %v", it, err)
	}
	it.LastItemID, it.LastOrder, it.ScrollOffset = "2", 2, 0.57
	if _, err = s.SetProgress(it); err != nil {
		t.Fatal(err)
	}
	if err = s.ClearCache(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = open()
	defer s.Close()
	saved, ok := s.GetShelfItem(it.SourceID, it.BookID)
	if !ok || saved.LastItemID != "2" || saved.ScrollOffset != 0.57 || !saved.InShelf {
		t.Fatalf("resume %+v", saved)
	}
	dir, err := s.Directory(ctx, it.SourceID, it.BookID, true)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, meta := range dir.Chapters {
		ch, err := s.Chapter(ctx, it.SourceID, it.BookID, meta.ItemID, false)
		if err != nil {
			t.Fatal(err)
		}
		got += strings.Join(ch.Paragraphs, "")
	}
	if got != body {
		t.Fatal("fallback split lost text")
	}
	if err := s.RemoveFromShelf(it.SourceID, it.BookID); err != nil || len(s.ListShelf()) != 3 {
		t.Fatalf("remove: %v", err)
	}
}
