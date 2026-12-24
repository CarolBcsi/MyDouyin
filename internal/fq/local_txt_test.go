package fq

import (
	"context"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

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
		it, err := s.ImportTXT(tc.name, []byte(tc.data))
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
	it, err := s.ImportTXT("无章.txt", []byte(body))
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
