// Copyright 2026 MyDouyin Authors
// SPDX-License-Identifier: Apache-2.0

// Package epubtest writes small EPUB books for tests.
package epubtest

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

const container = `<?xml version="1.0"?><container xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`

// Write makes name, in a new directory, a ZIP of the files given as pairs of
// path and content, with the container.xml that points at OEBPS/content.opf.
func Write(t testing.TB, name string, files ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	files = append([]string{"mimetype", "application/epub+zip", "META-INF/container.xml", container}, files...)
	for i := 0; i < len(files); i += 2 {
		w, err := zw.Create(files[i])
		if err == nil {
			_, err = w.Write([]byte(files[i+1]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// Novel is a book of three files whose table of contents lists two chapters:
// 第一章 goes on into a second file, and 第三章 is only in the spine.
func Novel(t testing.TB) string {
	return Write(t, "novel.epub",
		"OEBPS/content.opf", `<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="2.0">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>孤舟记</dc:title><dc:creator>林一</dc:creator><meta name="cover" content="img"/></metadata>
<manifest><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/><item id="img" href="cover.png" media-type="image/png"/>
<item id="a" href="text/a%20b.xhtml" media-type="application/xhtml+xml"/><item id="b" href="text/b.xhtml" media-type="application/xhtml+xml"/><item id="c" href="text/c.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine toc="ncx"><itemref idref="a"/><itemref idref="b"/><itemref idref="c"/></spine></package>`,
		"OEBPS/toc.ncx", `<?xml version="1.0"?><ncx xmlns="http://www.daisy.org/z3986/2005/ncx/"><navMap>
<navPoint><navLabel><text>第一卷</text></navLabel><content src="text/a%20b.xhtml"/>
<navPoint><navLabel><text>第一章 风</text></navLabel><content src="text/a%20b.xhtml"/></navPoint>
<navPoint><navLabel><text>第二章 雨</text></navLabel><content src="text/b.xhtml#two"/></navPoint></navPoint></navMap></ncx>`,
		"OEBPS/text/a b.xhtml", `<html><head><title/><script/></head><body><h1>第一章 风</h1><p>风起&nbsp;了，<ruby>汉<rt>hàn</rt></ruby>字<br/>落叶。</p></body></html>`,
		"OEBPS/text/b.xhtml", `<html><body><p>风停了。</p><h2 id="two">第二章 雨</h2><div>雨来了。</div></body></html>`,
		"OEBPS/text/c.xhtml", `<html><body><p>第三章 雪</p><p>雪落了。</p></body></html>`,
		"OEBPS/cover.png", PNG)
}

// PNG is a picture of one pixel.
const PNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82"
