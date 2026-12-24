package epub_test

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"douyin/internal/epub"
	"douyin/internal/epub/epubtest"
)

func open(t *testing.T, path string) (*epub.Book, error) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	st, _ := f.Stat()
	return epub.Open(f, st.Size())
}

// outline prints a chapter a line, its title and then its blocks.
func outline(b *epub.Book) string {
	var sb strings.Builder
	for _, ch := range b.Chapters {
		sb.WriteString(ch.Title)
		for _, bl := range ch.Blocks {
			sb.WriteString("|" + bl.Text)
			if bl.Image != "" {
				sb.WriteString("@" + bl.Image)
			}
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func opf(meta string, items ...string) string {
	var manifest, spine string
	for i, it := range items {
		manifest += fmt.Sprintf(`<item id="i%d" %s/>`, i, it)
		if strings.Contains(it, "xhtml") {
			spine += fmt.Sprintf(`<itemref idref="i%d"/>`, i)
		}
	}
	return "<package><metadata>" + meta + "</metadata><manifest>" + manifest + "</manifest><spine>" + spine + "</spine></package>"
}

func TestNCXBook(t *testing.T) {
	b, err := open(t, epubtest.Novel(t))
	if err != nil {
		t.Fatal(err)
	}
	if b.Title != "孤舟记" || b.Author != "林一" || b.Cover != "OEBPS/cover.png" {
		t.Fatalf("metadata %q %q %q", b.Title, b.Author, b.Cover)
	}
	want := "第一章 风|第一章 风|风起 了，汉字|落叶。|风停了。\n第二章 雨|第二章 雨|雨来了。\n第三章 雪|第三章 雪|雪落了。\n"
	if got := outline(b); got != want {
		t.Fatalf("chapters:\n%s\nwant:\n%s", got, want)
	}
	if data, err := b.ReadFile(b.Cover); err != nil || string(data) != epubtest.PNG {
		t.Fatalf("cover %d bytes, %v", len(data), err)
	}
}

func TestEPUB3NavAndPictures(t *testing.T) {
	b, err := open(t, epubtest.Write(t, "b.epub",
		"OEBPS/content.opf", opf("<title>画</title>", `href="nav.xhtml" properties="nav"`, `href="cover.xhtml"`, `href="1.xhtml"`, `href="p/1.webp" properties="cover-image"`),
		"OEBPS/nav.xhtml", `<html xmlns:epub="x"><body><nav epub:type="landmarks"><a href="cover.xhtml">封面</a></nav><nav epub:type="toc"><ol><li><a href="1.xhtml">第1话</a></li></ol></nav></body></html>`,
		"OEBPS/cover.xhtml", `<html><body><svg xmlns:xlink="x"><image xlink:href="p/1.webp"/></svg></body></html>`,
		"OEBPS/1.xhtml", `<html><body><p>前<img src="p/1.webp"/>后</p><img src="missing.png"/></body></html>`,
		"OEBPS/p/1.webp", "x"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := outline(b), "卷首|@OEBPS/p/1.webp\n第1话|前后|@OEBPS/p/1.webp\n"; got != want || b.Cover != "OEBPS/p/1.webp" {
		t.Fatalf("chapters:\n%s\nwant:\n%s cover %q", got, want, b.Cover)
	}
}

func TestBookWithoutTOC(t *testing.T) {
	gbk, err := simplifiedchinese.GBK.NewEncoder().String(`<?xml version="1.0" encoding="gbk"?><html><body><h2>楔子</h2><p>开场</p></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := open(t, epubtest.Write(t, "b.epub",
		"OEBPS/content.opf", opf("", `href="1.xhtml"`, `href="2.xhtml"`),
		"OEBPS/1.xhtml", gbk,
		"OEBPS/2.xhtml", "<html><body><p>没有标题的一章</p></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := outline(b), "楔子|楔子|开场\n第2章|没有标题的一章\n"; got != want {
		t.Fatalf("chapters:\n%s\nwant:\n%s", got, want)
	}
}

func TestRefusedBooks(t *testing.T) {
	_, err := open(t, epubtest.Write(t, "b.epub",
		"META-INF/encryption.xml", `<encryption><EncryptedData><CipherData><CipherReference URI="OEBPS/1.xhtml"/></CipherData></EncryptedData></encryption>`,
		"OEBPS/content.opf", opf("", `href="1.xhtml"`), "OEBPS/1.xhtml", "\x00\x01"))
	if !errors.Is(err, epub.ErrEncrypted) {
		t.Fatalf("encrypted book: %v", err)
	}
	if _, err = open(t, epubtest.Write(t, "b.epub", "a.txt", "a")); !errors.Is(err, epub.ErrNotEPUB) {
		t.Fatalf("zip without a book: %v", err)
	}
}
