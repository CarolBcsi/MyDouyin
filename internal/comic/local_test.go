package comic

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/text/encoding/simplifiedchinese"

	"douyin/internal/epub/epubtest"
	"douyin/internal/plugin"
)

// webpPage is a lossless WebP picture of one pixel.
var webpPage, _ = base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")

func putFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func chapterTitles(t *testing.T, m *Manager, e ShelfEntry) string {
	t.Helper()
	d, err := m.Detail(context.Background(), e.SourceKey, e.ComicID)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, ch := range flattenChapters(d.Chapters) {
		titles = append(titles, ch.Title)
	}
	return strings.Join(titles, "|")
}

func TestLocalFolderComic(t *testing.T) {
	ctx, profile := context.Background(), t.TempDir()
	src := filepath.Join(t.TempDir(), "长夜")
	var bmpPage bytes.Buffer
	if err := bmp.Encode(&bmpPage, image.NewRGBA(image.Rect(0, 0, 3, 2))); err != nil {
		t.Fatal(err)
	}
	putFile(t, filepath.Join(src, "cover.png"), []byte(epubtest.PNG))
	putFile(t, filepath.Join(src, "第十话", "1.webp"), webpPage)
	putFile(t, filepath.Join(src, "第二话", "10.webp"), webpPage)
	putFile(t, filepath.Join(src, "第二话", "2.BMP"), bmpPage.Bytes())
	putFile(t, filepath.Join(src, "第二话", "1.png"), []byte(epubtest.PNG))
	putFile(t, filepath.Join(src, "第二话", "._1.png"), []byte("resource fork"))
	putFile(t, filepath.Join(src, "第二话", "3.jpg"), []byte("broken"))

	m := NewManager(profile, "")
	e, skipped, err := m.ImportLocal(ctx, src)
	if err != nil || skipped != 1 || e.Title != "长夜" || e.TotalChapters != 2 {
		t.Fatalf("import %+v, %d skipped, %v", e, skipped, err)
	}
	if err := os.RemoveAll(src); err != nil {
		t.Fatal(err)
	}
	if got := chapterTitles(t, m, e); got != "第二话|第十话" {
		t.Fatalf("chapters %s", got)
	}

	// The reader goes through the plugin instance, on every platform.
	p := &PluginInstance{BaseInstance: plugin.BaseInstance{}, mgr: m}
	book := EncodeComicID(e.SourceKey, e.ComicID)
	ch, err := p.ComicChapter(ctx, book, "")
	if err != nil || len(ch.Pages) != 3 || ch.NextID != "2" {
		t.Fatalf("chapter %+v %v", ch, err)
	}
	var types []string
	for _, pg := range ch.Pages {
		data, ct, ok, err := p.FetchImage(ctx, pg.URL)
		if err != nil || !ok {
			t.Fatalf("page %d: %v", pg.Index, err)
		}
		if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("page %d does not decode: %v", pg.Index, err)
		}
		types = append(types, ct)
	}
	if got := strings.Join(types, " "); got != "image/png image/png image/webp" || ch.Pages[1].Width != 3 {
		t.Fatalf("pages %s, second %+v", got, ch.Pages[1])
	}

	if err := p.SaveComicProgress(ctx, plugin.ComicProgress{BookID: book, ChapterID: "2", ChapterTitle: "第十话", ChapterIndex: 1, TotalPages: 1}); err != nil {
		t.Fatal(err)
	}
	m = NewManager(profile, "")
	if got := m.Shelf(); len(got) != 1 || got[0].LastChapterID != "2" {
		t.Fatalf("shelf after restart %+v", got)
	}
	if ch, err = (&PluginInstance{mgr: m}).ComicChapter(ctx, book, ""); err != nil || ch.ChapterID != "2" {
		t.Fatalf("resume at %q: %v", ch.ChapterID, err)
	}

	if err := m.RemoveFromShelf(e.SourceKey, e.ComicID); err != nil || len(m.Shelf()) != 0 {
		t.Fatalf("remove: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(profile, "comic-local", "*")); len(left) != 0 {
		t.Fatalf("left behind %v", left)
	}
	// A shelf synced from a device that has the comic.
	if err := m.AddToShelf(e); err != nil || len(m.Shelf()) != 0 {
		t.Fatalf("lists a comic that is not here: %v", err)
	}
}

func TestLocalZipComic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "合集.cbz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, name := range []string{"合集/卷10/1.webp", "合集/卷2/1.webp", "__MACOSX/合集/卷2/1.webp", "合集/说明.txt"} {
		gbk, err := simplifiedchinese.GBK.NewEncoder().String(name)
		if err != nil {
			t.Fatal(err)
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: gbk, NonUTF8: true})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(webpPage)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	m := NewManager(t.TempDir(), "")
	e, _, err := m.ImportLocal(context.Background(), path)
	if err != nil || e.Title != "合集" {
		t.Fatalf("import %+v %v", e, err)
	}
	if got := chapterTitles(t, m, e); got != "卷2|卷10" {
		t.Fatalf("chapters %s", got)
	}
}

func TestLocalEPUBComic(t *testing.T) {
	m := NewManager(t.TempDir(), "")
	comic := epubtest.Write(t, "画.epub",
		"OEBPS/content.opf", `<package><metadata><title>画集</title><creator>林一</creator></metadata><manifest><item id="a" href="a.xhtml"/><item id="b" href="b.xhtml"/></manifest><spine><itemref idref="b"/><itemref idref="a"/></spine></package>`,
		"OEBPS/a.xhtml", `<html><body><img src="1.webp"/></body></html>`,
		"OEBPS/b.xhtml", `<html><body><img src="2.png"/></body></html>`,
		"OEBPS/1.webp", string(webpPage), "OEBPS/2.png", epubtest.PNG)
	e, _, err := m.ImportLocal(context.Background(), comic)
	if err != nil || e.Title != "画集" || e.Author != "林一" {
		t.Fatalf("import %+v %v", e, err)
	}
	ch, err := m.ChapterPages(context.Background(), e.SourceKey, e.ComicID, "1")
	if err != nil || ch.Title != "全一卷" || len(ch.Pages) != 2 || !strings.HasSuffix(ch.Pages[0].ImageKey, ".png") {
		t.Fatalf("pages in reading order: %+v %v", ch, err)
	}
	if _, _, err := m.ImportLocal(context.Background(), epubtest.Novel(t)); err == nil {
		t.Fatal("imported a novel as a comic")
	}
}

func TestNaturalOrder(t *testing.T) {
	want := []string{"1.webp", "2.webp", "02b.webp", "10.webp", "a1", "a01b", "A2", "第一卷", "第二卷", "第三卷", "第十卷", "第十二卷", "第二十卷", "第一百零一卷"}
	got := slices.Clone(want)
	slices.Reverse(got)
	slices.SortFunc(got, naturalCompare)
	if !slices.Equal(got, want) {
		t.Fatalf("order %q", got)
	}
}
